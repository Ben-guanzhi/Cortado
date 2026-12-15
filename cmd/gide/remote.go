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

// runRemoteSession implements `gide --remote <path>`: the desktop UI runs
// locally while file tree / LSP / Git operations are proxied to a gide-server
// child process spawned for the project (ADR-0008).
func runRemoteSession(ctx context.Context, remoteRoot string, settingsStore config.Store, settings config.Config, newUI func(string, *event.Bus, ...ui.Option) ui.App) error {
	absoluteRoot, err := filepath.Abs(remoteRoot)
	if err != nil {
		return fmt.Errorf("resolve remote project path: %w", err)
	}
	executable, executableErr := os.Executable()
	if executableErr != nil {
		return fmt.Errorf("locate gide binary: %w", executableErr)
	}
	client, err := remote.Open(ctx, executable, absoluteRoot)
	if err != nil {
		return err
	}
	lifecycle := app.NewLifecycle(
		app.NamedService{Name: "remote server", Service: &remoteLifecycle{client: client}},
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
	projectEvents, subscribeErr := bus.Subscribe(context.Background(), event.ProjectOpened)
	if subscribeErr != nil {
		return subscribeErr
	}
	defer projectEvents.Unsubscribe()

	languageServer := remote.NewLanguageServer(client)
	gitService := remote.NewGitService(client, func(progress git.OperationProgress) {
		_ = bus.Publish(ctx, event.Event{Type: event.GitOperationProgress, Payload: progress})
	})
	uiOptions := []ui.Option{
		ui.WithLanguageServer(languageServer),
		ui.WithProjectRoot(absoluteRoot),
		ui.WithGitService(gitService, absoluteRoot),
		ui.WithFileAccess(remote.NewFileAccess(client)),
		ui.WithFileSource(remote.NewFileLister(client)),
		ui.WithRunner(nil, nil, absoluteRoot),
		ui.WithBuilder(nil, absoluteRoot, errors.New("build is not available in remote mode")),
		ui.WithProjectInitializer(nil, absoluteRoot),
	}
	userInterface := newUI(filepath.Base(absoluteRoot), bus, uiOptions...)
	runErr := userInterface.Run(ctx)
	select {
	case notification := <-projectEvents.Events:
		path, ok := notification.Payload.(string)
		if !ok || path == "" {
			return errors.Join(runErr, errors.New("project open event has no path"))
		}
	default:
	}
	return runErr
}

// remoteLifecycle adapts the protocol client to app.Service for shutdown
// ordering (shut down the UI first, then the server process).
type remoteLifecycle struct {
	client *remote.Client
}

func (r *remoteLifecycle) Close(ctx context.Context) error {
	return r.client.Close()
}
