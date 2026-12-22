package ui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/protocol"

	"gide/internal/core/session"
	"gide/internal/event"
)

// adapterGolden is the contract both adapters assert against (ADR-0015 G5, A7).
// The TUI and the GUI open the same project and must report the same facts:
// one path spelling, one 1-based cursor position, one dirty flag, one git count.
type adapterGolden struct {
	Session struct {
		File         string `json:"file"`
		Content      string `json:"content"`
		Language     string `json:"language"`
		Total        int    `json:"total"`
		FirstLine    string `json:"firstLine"`
		Branch       string `json:"branch"`
		CursorLine   int    `json:"cursorLine"`
		CursorColumn int    `json:"cursorColumn"`
		Dirty        bool   `json:"dirty"`
		Modified     int    `json:"modified"`
	} `json:"session"`
	Diagnostics struct {
		Text  string `json:"text"`
		Cases []struct {
			Line             int    `json:"line"`
			Character        int    `json:"character"`
			Severity         int    `json:"severity"`
			Message          string `json:"message"`
			WantLine         int    `json:"wantLine"`
			WantColumn       int    `json:"wantColumn"`
			WantCoreSeverity int    `json:"wantCoreSeverity"`
			WantViewSeverity string `json:"wantViewSeverity"`
		} `json:"cases"`
	} `json:"diagnostics"`
}

func readAdapterGolden(t *testing.T) adapterGolden {
	t.Helper()
	path := filepath.Join("..", "viewmodel", "testdata", "adapters-golden.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	var golden adapterGolden
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatalf("decode golden: %v", err)
	}
	return golden
}

// TestTUIMatchesTheAdapterGolden is the TUI half of A7: the same facts the GUI
// test asserts, read from the real headless IDE (real Host buffer, real editor
// component) rather than from a mock.
func TestTUIMatchesTheAdapterGolden(t *testing.T) {
	golden := readAdapterGolden(t)
	root := t.TempDir()
	path := filepath.Join(root, filepath.FromSlash(golden.Session.File))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(golden.Session.Content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pom.xml"), []byte("<project/>"), 0o644); err != nil {
		t.Fatal(err)
	}

	application, _ := simulationIDEApplication(t)
	bus := event.New(16)
	defer bus.Close(context.Background())
	ide := newIDE("spring-app", bus, application, WithProjectRoot(root))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)

	var openErr error
	if err := ide.terminal.queueUpdate(ctx, func() { openErr = ide.activeEditor.Open(ctx, path) }); err != nil {
		t.Fatal(err)
	}
	if openErr != nil {
		t.Fatalf("Open: %v", openErr)
	}
	waitForState(t, ide, func() bool { return ide.activeEditor.Path() == path })

	if err := ide.terminal.queueUpdate(ctx, func() {
		if got := ide.statusState.Branch; got != golden.Session.Branch {
			t.Errorf("status branch = %q, want %q", got, golden.Session.Branch)
		}
		if got := ide.statusState.Line; got != golden.Session.CursorLine {
			t.Errorf("status line = %d, want %d", got, golden.Session.CursorLine)
		}
		if got := ide.statusState.Column; got != golden.Session.CursorColumn {
			t.Errorf("status column = %d, want %d", got, golden.Session.CursorColumn)
		}
		if got := ide.statusState.Dirty; got != golden.Session.Dirty {
			t.Errorf("status dirty = %v, want %v", got, golden.Session.Dirty)
		}
		if got := ide.statusState.Modified; got != golden.Session.Modified {
			t.Errorf("status modified = %d, want %d", got, golden.Session.Modified)
		}
		if got := session.RelativePath(root, ide.activeEditor.Path()); got != golden.Session.File {
			t.Errorf("document path = %q, want %q", got, golden.Session.File)
		}
		if got := strings.TrimSuffix(ide.activeEditor.Text(), "\n"); got != strings.TrimSuffix(golden.Session.Content, "\n") {
			t.Errorf("editor text = %q, want the golden content", got)
		}
		buffer := ide.host.Buffer()
		if got := buffer.Text(); got != golden.Session.Content {
			t.Errorf("buffer text = %q, want %q", got, golden.Session.Content)
		}
		if got := buffer.Total(); got != golden.Session.Total {
			t.Errorf("total = %d, want %d", got, golden.Session.Total)
		}
		if got := buffer.Language(); got != golden.Session.Language {
			t.Errorf("language = %q, want %q", got, golden.Session.Language)
		}
	}); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-result:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("IDE exited with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("IDE did not stop after cancel")
	}
}

// TestTUIFoldsInfoAndHintTheSameWayBothAdaptersDecode is the diagnostics half:
// positions must agree with ViewDiagnostics (the GUI's projection), and the one
// intentional divergence -- editor-core has only error/warning -- is pinned.
func TestTUIFoldsInfoAndHintTheSameWayBothAdaptersDecode(t *testing.T) {
	golden := readAdapterGolden(t)
	batch := make([]protocol.Diagnostic, 0, len(golden.Diagnostics.Cases))
	for _, item := range golden.Diagnostics.Cases {
		batch = append(batch, protocol.Diagnostic{
			Range:    protocol.Range{Start: protocol.Position{Line: uint32(item.Line), Character: uint32(item.Character)}},
			Severity: protocol.DiagnosticSeverity(item.Severity),
			Message:  item.Message,
		})
	}
	got := convertDiagnostics(batch, golden.Diagnostics.Text)
	if len(got) != len(golden.Diagnostics.Cases) {
		t.Fatalf("converted %d diagnostics, want %d", len(got), len(golden.Diagnostics.Cases))
	}
	for index, item := range golden.Diagnostics.Cases {
		if got[index].Line != item.WantLine || got[index].Column != item.WantColumn {
			t.Errorf("case %d position = %d:%d, want %d:%d", index, got[index].Line, got[index].Column, item.WantLine, item.WantColumn)
		}
		if int(got[index].Severity) != item.WantCoreSeverity {
			t.Errorf("case %d severity = %d, want %d", index, got[index].Severity, item.WantCoreSeverity)
		}
		if got[index].Message != item.Message {
			t.Errorf("case %d message = %q, want %q", index, got[index].Message, item.Message)
		}
	}
}
