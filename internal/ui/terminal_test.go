package ui

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestTerminalRunCancellation(t *testing.T) {
	application := simulationApplication(t)
	terminal := newTerminal(application)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- terminal.Run(ctx) }()
	waitForRunning(t, terminal)
	cancel()
	if err := receiveResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context canceled", err)
	}
	if err := terminal.Close(context.Background()); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
}

func TestTerminalStop(t *testing.T) {
	application := simulationApplication(t)
	terminal := newTerminal(application)
	result := make(chan error, 1)
	go func() { result <- terminal.Run(context.Background()) }()
	waitForRunning(t, terminal)
	application.Stop()
	if err := receiveResult(t, result); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestTerminalClose(t *testing.T) {
	application := simulationApplication(t)
	terminal := newTerminal(application)
	result := make(chan error, 1)
	go func() { result <- terminal.Run(context.Background()) }()
	waitForRunning(t, terminal)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := terminal.Close(ctx); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := receiveResult(t, result); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestTerminalRejectsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	terminal := newTerminal(tview.NewApplication())
	if err := terminal.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context canceled", err)
	}
}

func simulationApplication(t *testing.T) *tview.Application {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	application := tview.NewApplication().SetScreen(screen)
	application.SetRoot(tview.NewTextView().SetText("GoIDE"), true)
	return application
}

func waitForRunning(t *testing.T, terminal *terminal) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		terminal.mu.Lock()
		running := terminal.running
		ready := terminal.ready
		terminal.mu.Unlock()
		if running {
			select {
			case <-ready:
				return
			default:
			}
		}
		runtime.Gosched()
	}
	t.Fatal("timed out waiting for terminal UI to start")
}

func receiveResult(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for terminal UI")
		return nil
	}
}
