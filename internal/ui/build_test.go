package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"gide/internal/build"
	"gide/internal/core/session"
	"gide/internal/event"
	"gide/internal/lsp"
	"gide/internal/spring"
	editorui "gide/internal/ui/editor"
)

func TestIDEBuildMergesCompilerAndLanguageServerDiagnostics(t *testing.T) {
	project := t.TempDir()
	source := filepath.Join(project, "src", "main", "java", "com", "example", "App.java")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("class App {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	server := &fakeLanguageServer{}
	server.setState(lsp.Ready)
	server.setDiagnostics(protocol.DocumentURI(uri.File(source)), []protocol.Diagnostic{{
		Range: protocol.Range{Start: protocol.Position{Line: 0, Character: 3}}, Severity: protocol.DiagnosticSeverityWarning, Message: "language server warning",
	}})
	builder := &fakeBuilder{tool: build.Maven, compile: func(_ context.Context, output build.OutputHandler) error {
		output(build.BuildOutput{
			Line: "[INFO] Compiling Demo.java", Phase: "Compiling", Progress: 0.5,
			Diagnostic: &build.Diagnostic{File: filepath.Join("src", "main", "java", "com", "example", "App.java"), Line: 1, Column: 2, Severity: build.Error, Message: "compiler error"},
		})
		return nil
	}}
	bus := event.New(32)
	defer bus.Close(context.Background())
	application, screen := simulationIDEApplication(t)
	runner := &staticUIRunner{state: spring.Running}
	ide := newIDE("spring-app", bus, application,
		WithBuilder(builder, project, nil),
		WithLanguageServer(server),
		WithRunner(runner, nil, project),
	)
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	if err := ide.terminal.queueUpdate(ctx, func() {
		if err := ide.activeEditor.Open(ctx, source); err != nil {
			t.Error(err)
		}
		ide.applyRunState(spring.Running)
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return len(ide.activeEditor.Diagnostics()) == 1 })

	screen.InjectKey(tcell.KeyF9, 0, tcell.ModCtrl)
	waitForState(t, ide, func() bool { return ide.buildStatus.State == build.BuildSucceeded })
	waitForState(t, ide, func() bool {
		return len(ide.activeEditor.Diagnostics()) == 2 && strings.Contains(ide.buildConsole.Primitive().(*tview.TextView).GetText(false), "Compiling Demo.java")
	})
	if ide.statusState.Build != "Success" || ide.statusState.Run != "RUNNING" {
		t.Fatalf("build and run states = %#v", ide.statusState)
	}
	if strings.Contains(ide.runConsole.Primitive().(*tview.TextView).GetText(false), "Compiling Demo.java") {
		t.Fatal("build output leaked into the run console")
	}
	merged := ide.activeEditor.Diagnostics()
	messages := []string{merged[0].Message, merged[1].Message}
	if !strings.Contains(strings.Join(messages, ","), "compiler error") || !strings.Contains(strings.Join(messages, ","), "language server warning") {
		t.Fatalf("merged diagnostics = %#v", merged)
	}

	cancel()
	if err := receiveResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestIDEBuildCancellationDoesNotExitUI(t *testing.T) {
	project := t.TempDir()
	started := make(chan struct{})
	builder := &fakeBuilder{tool: build.Gradle, compile: func(ctx context.Context, _ build.OutputHandler) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}}
	bus := event.New(8)
	defer bus.Close(context.Background())
	application, screen := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application, WithBuilder(builder, project, nil))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)

	screen.InjectKey(tcell.KeyF9, 0, tcell.ModCtrl)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("build was not started")
	}
	screen.InjectKey(tcell.KeyCtrlC, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return ide.buildStatus.State == build.BuildCanceled && !ide.buildBusy })
	select {
	case err := <-result:
		t.Fatalf("Ctrl+C exited the UI instead of canceling the build: %v", err)
	default:
	}
	cancel()
	if err := receiveResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestIDEBuildReportsMissingTool(t *testing.T) {
	ide := newIDE("spring-app", event.New(1), tview.NewApplication(), WithBuilder(nil, t.TempDir(), errors.New("install Maven")))
	ide.startBuild(false)
	if ide.statusState.Message != "install Maven" || ide.buildBusy {
		t.Fatalf("status = %#v, busy = %v", ide.statusState, ide.buildBusy)
	}
}

// TestBuildDiagnosticsAreDeduplicated now exercises the shared implementation:
// the rule lives in internal/core/session (ADR-0014 stage 2.3) so both adapters
// dedupe identically. This test stays as the adapter-side proof that the forward
// is wired, and the core package owns the behavioural fixtures.
func TestBuildDiagnosticsAreDeduplicated(t *testing.T) {
	value := editorui.Diagnostic{Line: 2, Column: 1, Severity: editorui.SeverityError, Message: "error"}
	if got := session.MergeDiagnostics([]editorui.Diagnostic{value, value}); len(got) != 1 {
		t.Fatalf("merged diagnostics = %#v", got)
	}
}

type fakeBuilder struct {
	tool    build.Tool
	compile func(context.Context, build.OutputHandler) error
	resolve func(context.Context, build.OutputHandler) ([]build.Dependency, error)
}

func (b *fakeBuilder) Tool() build.Tool { return b.tool }
func (b *fakeBuilder) Compile(ctx context.Context, output build.OutputHandler) error {
	return b.compile(ctx, output)
}
func (b *fakeBuilder) Resolve(ctx context.Context, output build.OutputHandler) ([]build.Dependency, error) {
	return b.resolve(ctx, output)
}

type staticUIRunner struct{ state spring.RunState }

func (r *staticUIRunner) Run(context.Context, spring.RunConfig) error { return nil }
func (r *staticUIRunner) Stop(context.Context) error                  { return nil }
func (r *staticUIRunner) State() spring.RunState                      { return r.state }
func (r *staticUIRunner) Close(context.Context) error                 { return nil }
