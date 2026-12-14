package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"gide/internal/ui/editor"
)

// runWaitEditor edits a single file and exits when the user saves it
// (Ctrl+S) or discards and leaves (Esc). It is the mode used as a Git
// editor: `git config core.editor "gide --wait"` then `gide --wait FILE`.
func runWaitEditor(ctx context.Context, path string) error {
	component := editor.New()
	if err := component.Open(ctx, path); err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	screen, err := tcell.NewScreen()
	if err != nil {
		return fmt.Errorf("start editor screen: %w", err)
	}
	application := tview.NewApplication()
	application.SetScreen(screen)
	application.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyCtrlS:
			if err := component.Save(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "gide: %v\n", err)
				return nil
			}
			application.Stop()
			return nil
		case tcell.KeyEsc:
			// Unsaved changes are discarded; Git treats editor exit as
			// abort, which matches the Esc semantics.
			application.Stop()
			return nil
		}
		return event
	})
	application.SetRoot(component.Primitive(), true)
	if err := application.Run(); err != nil && !errors.Is(err, context.Canceled) {
		_ = component.Close(ctx)
		return fmt.Errorf("run editor: %w", err)
	}
	_ = component.Close(ctx)
	screen.Fini()
	return nil
}

// stdinToTempFile writes the piped stdin content to a temporary file and
// returns its path; it backs `gide -`.
func stdinToTempFile(reader io.Reader) (string, error) {
	data, err := io.ReadAll(reader)
	if err != nil {
		return "", fmt.Errorf("read stdin: %w", err)
	}
	if len(data) == 0 {
		return "", errors.New("gide: stdin is empty")
	}
	file, err := os.CreateTemp("", "gide-stdin-*")
	if err != nil {
		return "", fmt.Errorf("create temporary file: %w", err)
	}
	path := file.Name()
	if _, err := file.Write(data); err != nil {
		file.Close()
		os.Remove(path)
		return "", fmt.Errorf("write temporary file: %w", err)
	}
	if err := file.Close(); err != nil {
		os.Remove(path)
		return "", fmt.Errorf("close temporary file: %w", err)
	}
	return path, nil
}
