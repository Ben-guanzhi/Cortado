package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gide/internal/app"
	"gide/internal/config"
	"gide/internal/event"
	"gide/internal/git"
	"gide/internal/remote"
	"gide/internal/remoteserver"
	"gide/internal/ui"
)

// runServer implements the `gide server <root>` subcommand: the remote
// development endpoint (docs/spec/remote-protocol.md). It speaks the v0.1
// protocol on stdio and exits when the client disconnects.
func runServer(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: gide server <project-root>")
	}
	root, err := resolveProjectPath(args[0])
	if err != nil {
		return err
	}
	server, err := remoteserver.New(root, stdout)
	if err != nil {
		return err
	}
	lifecycle := app.NewLifecycle(
		app.NamedService{Name: "gide-server", Service: server},
	)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGracePeriod)
		defer cancel()
		_ = lifecycle.Close(shutdownCtx)
	}()
	if err := server.Serve(ctx, os.Stdin, stdout); err != nil {
		return fmt.Errorf("gide-server: %w", err)
	}
	return nil
}

// runRemoteSession implements `gide --remote <path>` and the remote branch
// of the recent-project picker: the desktop UI runs locally while file
// tree / LSP / Git operations are proxied to a gide-server child process
// (ADR-0008). The session is reconnectable (P3-3): a crashed server is
// reported to the UI and Ctrl+Shift+R swaps in a fresh child behind the
// same adapters; connection info (this path as a remote project) is
// recorded in the configuration so reopening reconnects automatically.
func runRemoteSession(ctx context.Context, remoteRoot string, settingsStore config.Store, settings config.Config, newUI func(string, *event.Bus, ...ui.Option) ui.App) error {
	absoluteRoot, err := filepath.Abs(remoteRoot)
	if err != nil {
		return fmt.Errorf("resolve remote project path: %w", err)
	}
	executable, executableErr := os.Executable()
	if executableErr != nil {
		return fmt.Errorf("locate gide binary: %w", executableErr)
	}
	session := remote.NewSession(func(spawnCtx context.Context) (*remote.Client, error) {
		return remote.Open(spawnCtx, executable, absoluteRoot)
	})
	if err := session.Run(ctx); err != nil {
		return err
	}
	lifecycle := app.NewLifecycle(
		app.NamedService{Name: "remote session", Service: &remoteLifecycle{session: session}},
	)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGracePeriod)
		defer cancel()
		err := lifecycle.Close(shutdownCtx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gide: %v\n", err)
		}
	}()

	bus := event.New(64)

	languageServer := remote.NewLanguageServer(session)
	gitService := remote.NewGitService(session, func(progress git.OperationProgress) {
		_ = bus.Publish(ctx, event.Event{Type: event.GitOperationProgress, Payload: progress})
	})
	uiOptions := []ui.Option{
		ui.WithLanguageServer(languageServer),
		ui.WithProjectRoot(absoluteRoot),
		ui.WithGitService(gitService, absoluteRoot),
		ui.WithFileAccess(remote.NewFileAccess(session)),
		ui.WithFileSource(remote.NewFileLister(session)),
		ui.WithRemoteSession(session),
		ui.WithRunner(nil, nil, absoluteRoot),
		ui.WithBuilder(nil, absoluteRoot, errors.New("build is not available in remote mode")),
		ui.WithProjectInitializer(nil, absoluteRoot),
	}
	userInterface := newUI(filepath.Base(absoluteRoot), bus, uiOptions...)
	// A remote project opened from the recent picker is terminal for this
	// invocation (mirroring the --remote flag): run one session, then exit.
	runErr := userInterface.Run(ctx)
	return runErr
}

// remoteLifecycle adapts the remote session to app.Service for shutdown
// ordering (shut down the UI first, then the server process).
type remoteLifecycle struct {
	session *remote.Session
}

func (r *remoteLifecycle) Close(ctx context.Context) error {
	return r.session.Close()
}
