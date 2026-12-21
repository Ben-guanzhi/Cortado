package ui

import (
	"context"
	"errors"
	"testing"
	"time"

	"gide/internal/event"
	"gide/internal/git"
)

// TestRefreshRemoteStateAfterReconnect proves the P3-3 post-reconnect
// refresh: git status is pulled proactively (it failed with
// ErrSessionDisconnected across the disconnect window) and the stale
// disconnect notice is cleared, without any user action.
func TestRefreshRemoteStateAfterReconnect(t *testing.T) {
	_, path := newUIRepository(t)
	writeUIFile(t, path, "App.java", "class App { int value; }\n") // dirty worktree
	bus := event.New(32)
	defer bus.Close(context.Background())
	application, _ := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application, WithGitService(git.NewService(nil), path), WithGitPollInterval(time.Hour))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	// Let the initial status land so the assertion below is deterministic.
	waitForState(t, ide, func() bool { return ide.statusState.Modified == 1 })

	// Simulate the disconnect window end: stale notice must be replaced. The
	// write goes through the UI queue like every production setNotice caller:
	// statusState is UI-thread state and the race detector caught the direct
	// write racing the git mirror's applyGitStatus.
	if err := ide.terminal.queueUpdate(ctx, func() {
		ide.setNotice(errors.New("remote server disconnected — Ctrl+Shift+R reconnects"))
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return ide.statusState.Message != "" })

	ide.refreshRemoteState(ctx)
	waitForState(t, ide, func() bool {
		return ide.statusState.Message == "" && ide.statusState.Modified == 1
	})
	if ide.statusState.Branch == "" {
		t.Fatalf("branch not refreshed after reconnect: %+v", ide.statusState)
	}
	select {
	case err := <-result:
		t.Fatalf("IDE exited during refresh: %v", err)
	default:
	}
}
