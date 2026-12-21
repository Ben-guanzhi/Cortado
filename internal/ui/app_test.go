package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"gide/internal/event"
	editorui "gide/internal/ui/editor"
	"gide/internal/viewmodel"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestIDELayout(t *testing.T) {
	ide := newIDE("spring-app", event.New(8), tview.NewApplication())
	if got := ide.title.GetText(false); !strings.Contains(got, "spring-app") || !strings.Contains(got, "Welcome") {
		t.Fatalf("title = %q", got)
	}
	if got := ide.body.GetItemCount(); got != 3 {
		t.Fatalf("body items = %d, want 3", got)
	}
	if ide.body.GetItem(0) != ide.fileTree || ide.body.GetItem(1) != ide.editor || ide.body.GetItem(2) != ide.spacer {
		t.Fatal("file tree, editor, and spacer are not in the expected columns")
	}
	_, main := ide.pages.GetFrontPage()
	root := main.(*tview.Flex)
	if got := root.GetItemCount(); got != 4 {
		t.Fatalf("root items = %d, want 4", got)
	}
	if root.GetItem(0) != ide.title || root.GetItem(2).(*tview.TextView).GetTitle() != " ■ STOPPED " || root.GetItem(3) != ide.status.Primitive() {
		t.Fatal("title, console, or status bar is missing")
	}
}

func TestIDEFirstFrameUnder300ms(t *testing.T) {
	bus := event.New(8)
	defer bus.Close(context.Background())
	application, _ := simulationIDEApplication(t)
	started := time.Now()
	ide := newIDE("spring-app", bus, application)
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	elapsed := time.Since(started)
	if elapsed >= 300*time.Millisecond {
		t.Fatalf("first frame took %s; target is less than 300ms", elapsed)
	}
	cancel()
	if err := receiveResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestIDECtrlBRoutesThroughEventBus(t *testing.T) {
	bus := event.New(8)
	defer bus.Close(context.Background())
	application, screen := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application)
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)

	waitForBodyItems(t, ide, 3)
	screen.InjectKey(tcell.KeyCtrlB, 0, tcell.ModNone)
	waitForBodyItems(t, ide, 1)
	waitForState(t, ide, func() bool { return ide.application.GetFocus() == ide.editor })

	screen.InjectKey(tcell.KeyCtrlB, 0, tcell.ModNone)
	waitForBodyItems(t, ide, 3)
	waitForState(t, ide, func() bool { return ide.application.GetFocus() == ide.fileTree })
	if err := ide.Run(context.Background()); !errors.Is(err, errUIAlreadyStarted) {
		t.Fatalf("second Run() error = %v", err)
	}

	cancel()
	if err := receiveResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestIDECtrlCStopsAfterQueuedUpdates(t *testing.T) {
	bus := event.New(64)
	defer bus.Close(context.Background())
	application, screen := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application)
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	result := make(chan error, 1)
	go func() { result <- ide.Run(context.Background()) }()
	waitForRunning(t, ide.terminal)
	for index := 0; index < 32; index++ {
		if err := bus.Publish(context.Background(), event.Event{Type: event.ActionRequested, Payload: ToggleTree}); err != nil {
			t.Fatal(err)
		}
	}
	screen.InjectKey(tcell.KeyCtrlC, 0, tcell.ModNone)
	if err := receiveResult(t, result); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestIDEConsumesBusinessActionsWithoutRunningThem(t *testing.T) {
	bus := event.New(8)
	defer bus.Close(context.Background())
	application, _ := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application)
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)

	if err := bus.Publish(ctx, event.Event{Type: event.ActionRequested, Payload: Save}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return ide.statusState.Message == "no file is open" })
	cancel()
	if err := receiveResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestIDEEditorSaveSearchDiagnosticsAndCloseConfirmation(t *testing.T) {
	bus := event.New(16)
	defer bus.Close(context.Background())
	saved, err := bus.Subscribe(context.Background(), event.FileSaved)
	if err != nil {
		t.Fatal(err)
	}
	defer saved.Unsubscribe()
	path := filepath.Join(t.TempDir(), "Demo.java")
	if err := os.WriteFile(path, []byte("class Demo {}\nString value = \"x\";\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	application, screen := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application)
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)

	openDone := false
	var openErr error
	if err := ide.terminal.queueUpdate(ctx, func() {
		openErr = ide.activeEditor.Open(ctx, path)
		openDone = true
		application.SetFocus(ide.editor)
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return openDone })
	if openErr != nil {
		t.Fatal(openErr)
	}
	waitForState(t, ide, func() bool { return strings.Contains(ide.title.GetText(false), "Demo.java") })

	editDone := false
	if err := ide.terminal.queueUpdate(ctx, func() {
		found := ide.activeEditor.Find("Demo", true)
		replaced := found && ide.activeEditor.ReplaceCurrent("Demo", "Saved", true)
		editDone = replaced
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return editDone })
	if err := bus.Publish(ctx, event.Event{Type: event.ActionRequested, Payload: Save}); err != nil {
		t.Fatal(err)
	}
	select {
	case notification := <-saved.Events:
		if notification.Payload != path {
			t.Fatalf("saved payload = %#v", notification.Payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("save action did not publish FileSaved")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "class Saved") {
		t.Fatalf("saved content = %q", content)
	}
	stateDone := false
	var title string
	var dirty bool
	if err := ide.terminal.queueUpdate(ctx, func() {
		title = ide.title.GetText(false)
		dirty = ide.activeEditor.IsDirty()
		stateDone = true
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return stateDone })
	if !strings.Contains(title, "Demo.java") || dirty {
		t.Fatalf("title = %q, dirty = %v", title, dirty)
	}

	selectDone := false
	if err := ide.terminal.queueUpdate(ctx, func() {
		ide.activeEditor.Select(2, 3)
		selectDone = true
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return selectDone && ide.statusState.Line == 2 && ide.statusState.Column == 3 })
	if err := ide.terminal.queueUpdate(ctx, func() {
		ide.activeEditor.SetDiagnostics([]editorui.Diagnostic{{Line: 2, Severity: editorui.SeverityWarning, Message: "unused value"}})
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return ide.statusState.Message == "unused value" })

	screen.InjectKey(tcell.KeyCtrlF, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return ide.presenter.IsActive() })
	screen.InjectKey(tcell.KeyEscape, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return !ide.presenter.IsActive() })

	dirtyDone := false
	if err := ide.terminal.queueUpdate(ctx, func() {
		found := ide.activeEditor.Find("Saved", true)
		dirtyDone = found && ide.activeEditor.ReplaceCurrent("Saved", "Changed", true)
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return dirtyDone && ide.activeEditor.IsDirty() })
	screen.InjectKey(tcell.KeyCtrlW, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return ide.presenter.IsActive() })
	screen.InjectKey(tcell.KeyEscape, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return !ide.presenter.IsActive() && ide.activeEditor.IsDirty() })

	screen.InjectKey(tcell.KeyCtrlW, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return ide.presenter.IsActive() })
	screen.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitForState(t, ide, func() bool {
		return !ide.presenter.IsActive() && ide.activeEditor.Path() == "" && strings.Contains(ide.title.GetText(false), "Welcome")
	})
	content, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "class Changed") {
		t.Fatalf("close-save content = %q", content)
	}

	cancel()
	if err := receiveResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestIDECancellationWithQueuedActions(t *testing.T) {
	bus := event.New(64)
	defer bus.Close(context.Background())
	application, _ := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application)
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	for index := 0; index < 32; index++ {
		if err := bus.Publish(ctx, event.Event{Type: event.ActionRequested, Payload: ToggleTree}); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	if err := receiveResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestIDERequiresEventBus(t *testing.T) {
	ide := newIDE("spring-app", nil, tview.NewApplication())
	if err := ide.Run(context.Background()); !errors.Is(err, errActionBusNotConfigured) {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestTerminalQueueUpdateRejectsStoppedUI(t *testing.T) {
	application, _ := simulationIDEApplication(t)
	application.SetRoot(tview.NewTextView().SetText("test"), true)
	terminal := newTerminal(application)
	result := make(chan error, 1)
	go func() { result <- terminal.Run(context.Background()) }()
	waitForRunning(t, terminal)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := terminal.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := receiveResult(t, result); err != nil {
		t.Fatal(err)
	}
	if err := terminal.queueUpdate(context.Background(), func() {}); !errors.Is(err, errUINotRunning) {
		t.Fatalf("queueUpdate() error = %v", err)
	}
}

func simulationIDEApplication(t *testing.T) (*tview.Application, tcell.SimulationScreen) {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	return tview.NewApplication().SetScreen(screen), screen
}

func waitForBodyItems(t *testing.T, ide *IDE, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		got := 0
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := ide.terminal.queueUpdate(ctx, func() { got = ide.body.GetItemCount() })
		cancel()
		if err == nil && got == want {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("timed out waiting for %d body items", want)
}

func waitForState(t *testing.T, ide *IDE, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		ok := false
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := ide.terminal.queueUpdate(ctx, func() { ok = condition() })
		cancel()
		if err == nil && ok {
			return
		}
		runtime.Gosched()
	}
	t.Fatal("timed out waiting for UI state")
}

func TestIDEWithoutLanguageServerShowsOffStatus(t *testing.T) {
	bus := event.New(8)
	defer bus.Close(context.Background())
	application, _ := simulationIDEApplication(t)
	ide := newIDE("go-app", bus, application)
	// G8c (ADR-0018): the display spelling is LSPLabel; the coarse phase the
	// renderers branch on is LSP. A project with no language server is LSPOff
	// and reads "Java off", the same wording the GUI shows.
	if got := ide.statusState.LSPLabel; got != "Java off" {
		t.Fatalf("LSP label = %q, want %q", got, "Java off")
	}
	if ide.statusState.LSP != viewmodel.LSPOff {
		t.Fatalf("LSP phase = %q, want %q", ide.statusState.LSP, viewmodel.LSPOff)
	}
}
