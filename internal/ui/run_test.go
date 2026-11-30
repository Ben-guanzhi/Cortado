package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"gide/internal/event"
	"gide/internal/spring"
)

func TestIDERunConsoleStopAndExitWorkflow(t *testing.T) {
	project := t.TempDir()
	source := filepath.Join(project, "src", "main", "java", "com", "example", "App.java")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("package com.example;\n@SpringBootApplication\npublic class App {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := spring.NewJSONConfigStore(filepath.Join(project, ".cortado", "run-configs.json"))
	if err := store.Save(context.Background(), []spring.RunConfig{{Name: "Local", MainClass: "com.example.App", Environment: map[string]string{}}}); err != nil {
		t.Fatal(err)
	}
	bus := event.New(32)
	defer bus.Close(context.Background())
	runner := &blockingUIRunner{bus: bus, started: make(chan spring.RunConfig, 1), stop: make(chan struct{}), done: make(chan struct{})}
	application, screen := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application, WithRunner(runner, store, project))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)

	screen.InjectKey(tcell.KeyCtrlR, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return ide.presenter.IsActive() })
	if err := ide.terminal.queueUpdate(ctx, func() {
		_, page := ide.pages.GetFrontPage()
		frame := page.(*tview.Flex)
		list := frame.GetItem(0).(*tview.List)
		list.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case config := <-runner.started:
		if config.Name != "Local" || config.MainClass != "com.example.App" {
			t.Fatalf("run config = %#v", config)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run configuration was not dispatched")
	}
	waitForState(t, ide, func() bool { return ide.statusState.Run == "RUNNING" && !ide.presenter.IsActive() })
	if err := bus.Publish(ctx, event.Event{Type: event.RunOutput, Payload: "application started"}); err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(ctx, event.Event{Type: event.RunOutput, Payload: "listening on 8080"}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool {
		return strings.Contains(ide.runConsole.Primitive().(*tview.TextView).GetText(false), "listening on 8080")
	})
	screen.InjectKey(tcell.KeyCtrlL, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return ide.runConsole.Primitive().(*tview.TextView).GetText(false) == "" })

	screen.InjectKey(tcell.KeyCtrlC, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return ide.statusState.Run == "STOPPED" })
	select {
	case <-runner.done:
	case <-time.After(2 * time.Second):
		t.Fatal("runner was not stopped")
	}
	ide.terminal.mu.Lock()
	running := ide.terminal.running
	ide.terminal.mu.Unlock()
	if !running {
		t.Fatal("Ctrl+C closed the IDE instead of stopping the application")
	}
	screen.InjectKey(tcell.KeyCtrlC, 0, tcell.ModNone)
	if err := receiveResult(t, result); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

type blockingUIRunner struct {
	mu      sync.Mutex
	state   spring.RunState
	bus     *event.Bus
	started chan spring.RunConfig
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
}

func (r *blockingUIRunner) Run(ctx context.Context, config spring.RunConfig) error {
	r.setState(spring.Starting)
	r.setState(spring.Running)
	r.started <- config
	select {
	case <-r.stop:
	case <-ctx.Done():
	}
	r.setState(spring.Stopped)
	close(r.done)
	return nil
}

func (r *blockingUIRunner) Stop(context.Context) error {
	r.setState(spring.Stopping)
	r.once.Do(func() { close(r.stop) })
	select {
	case <-r.done:
	case <-time.After(2 * time.Second):
		return context.DeadlineExceeded
	}
	return nil
}

func (r *blockingUIRunner) State() spring.RunState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

func (r *blockingUIRunner) Close(ctx context.Context) error { return r.Stop(ctx) }

func (r *blockingUIRunner) setState(state spring.RunState) {
	r.mu.Lock()
	r.state = state
	r.mu.Unlock()
	_ = r.bus.Publish(context.Background(), event.Event{Type: event.RunStateChanged, Payload: state})
}

var _ spring.Runner = (*blockingUIRunner)(nil)
