package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/layout"

	"go.lsp.dev/protocol"

	"gide/internal/core/session"
)

// adapterGolden mirrors internal/ui/consistency_test.go: both modules assert the
// same file (ADR-0015 G5, A7), so an adapter that invents its own path spelling,
// base, or dirty semantics fails on its own side of the contract.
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
	data, err := os.ReadFile(filepath.Join("..", "internal", "viewmodel", "testdata", "adapters-golden.json"))
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	var golden adapterGolden
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatalf("decode golden: %v", err)
	}
	return golden
}

// TestGUIAdapterMatchesTheGolden is the GUI half of A7: the same project and file
// the TUI test opens, seen through sessionSource.Frame.
func TestGUIAdapterMatchesTheGolden(t *testing.T) {
	golden := readAdapterGolden(t)
	root := writeProject(t, map[string]string{
		"pom.xml":           "<project/>",
		golden.Session.File: golden.Session.Content,
	})
	source, err := newSessionSource(context.Background(), root)
	if err != nil {
		t.Fatalf("newSessionSource: %v", err)
	}
	t.Cleanup(func() { _ = source.Close(context.Background()) })

	if err := source.Open(golden.Session.File); err != nil {
		t.Fatalf("Open: %v", err)
	}
	frame := source.Frame()

	if frame.Status.Branch != golden.Session.Branch {
		t.Errorf("status branch = %q, want %q", frame.Status.Branch, golden.Session.Branch)
	}
	if frame.Status.Line != golden.Session.CursorLine {
		t.Errorf("status line = %d, want %d", frame.Status.Line, golden.Session.CursorLine)
	}
	if frame.Status.Column != golden.Session.CursorColumn {
		t.Errorf("status column = %d, want %d", frame.Status.Column, golden.Session.CursorColumn)
	}
	if frame.Status.Dirty != golden.Session.Dirty {
		t.Errorf("status dirty = %v, want %v", frame.Status.Dirty, golden.Session.Dirty)
	}
	if frame.Status.Modified != golden.Session.Modified {
		t.Errorf("status modified = %d, want %d", frame.Status.Modified, golden.Session.Modified)
	}
	if frame.Document.Path != golden.Session.File {
		t.Errorf("document path = %q, want %q", frame.Document.Path, golden.Session.File)
	}
	if frame.Document.Language != golden.Session.Language {
		t.Errorf("language = %q, want %q", frame.Document.Language, golden.Session.Language)
	}
	if frame.Document.Total != golden.Session.Total {
		t.Errorf("total = %d, want %d", frame.Document.Total, golden.Session.Total)
	}
	if len(frame.Document.Lines) == 0 || frame.Document.Lines[0] != golden.Session.FirstLine {
		t.Errorf("first drawn line = %v, want %q", frame.Document.Lines, golden.Session.FirstLine)
	}

	// The window the renderer paints is the whole fixture: no line is invented
	// and no trailing empty line is dropped.
	window := source.Window(0, golden.Session.Total)
	if got := strings.Join(window.Lines, "\n"); got != golden.Session.Content {
		t.Errorf("window = %q, want the golden content", got)
	}

	// Branch spelling is the shared one: the TUI's "-" for "no repository", not a
	// blank the GUI silently starts its bar with.
	if bar := newUI(frame).statusBarText(layout.Context{}); !strings.HasPrefix(bar, "-") {
		t.Errorf("status bar %q does not spell the missing branch as \"-\"", bar)
	}
}

// TestGUIDiagnosticsProjectTheGoldenPositions is the GUI half of the diagnostics
// fixture: identical UTF-16 -> column conversion and the contract's four levels.
func TestGUIDiagnosticsProjectTheGoldenPositions(t *testing.T) {
	golden := readAdapterGolden(t)
	root := t.TempDir()
	full := filepath.Join(root, filepath.FromSlash(golden.Session.File))
	uri := protocol.DocumentURI("file:///" + filepath.ToSlash(full))
	batch := make([]protocol.Diagnostic, 0, len(golden.Diagnostics.Cases))
	for _, item := range golden.Diagnostics.Cases {
		batch = append(batch, protocol.Diagnostic{
			Range:    protocol.Range{Start: protocol.Position{Line: uint32(item.Line), Character: uint32(item.Character)}},
			Severity: protocol.DiagnosticSeverity(item.Severity),
			Message:  item.Message,
		})
	}
	got := session.ViewDiagnostics(root, uri, batch, golden.Diagnostics.Text)
	if len(got) != len(golden.Diagnostics.Cases) {
		t.Fatalf("projected %d diagnostics, want %d", len(got), len(golden.Diagnostics.Cases))
	}
	wantPath := filepath.ToSlash(filepath.Join("src", "main", "App.java"))
	for index, item := range golden.Diagnostics.Cases {
		if got[index].Path != wantPath {
			t.Errorf("case %d path = %q, want %q", index, got[index].Path, wantPath)
		}
		if got[index].Line != item.WantLine || got[index].Column != item.WantColumn {
			t.Errorf("case %d position = %d:%d, want %d:%d", index, got[index].Line, got[index].Column, item.WantLine, item.WantColumn)
		}
		if got[index].Severity.String() != item.WantViewSeverity {
			t.Errorf("case %d severity = %s, want %s", index, got[index].Severity, item.WantViewSeverity)
		}
		if got[index].Message != item.Message {
			t.Errorf("case %d message = %q, want %q", index, got[index].Message, item.Message)
		}
	}
}

// The golden also pins the one intentional divergence: editor-core collapses
// Information/Hint into Warning, so the TUI's core severity for those cases is 2
// while the GUI keeps the original level. This assertion documents that mapping
// in one place instead of leaving it folklore.
func TestAdapterSeverityGapIsOnlyInfoAndHint(t *testing.T) {
	golden := readAdapterGolden(t)
	for _, item := range golden.Diagnostics.Cases {
		want := item.WantCoreSeverity
		if item.WantViewSeverity == "info" || item.WantViewSeverity == "hint" {
			want = 2
		} else if item.WantViewSeverity == "error" {
			want = 1
		}
		if want != item.WantCoreSeverity {
			t.Errorf("%s: golden core severity = %d, want %d", item.WantViewSeverity, item.WantCoreSeverity, want)
		}
	}
}
