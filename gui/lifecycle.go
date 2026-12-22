package main

import (
	"context"
	"fmt"
	"os"

	"gide/internal/core/session"
)

// closeSession runs the session's bounded shutdown before the process exits
// (ADR-0015 §6). Both exit paths go through it: the DestroyEvent handler and the
// Ctrl+Q path, so a wedged worker cannot be skipped by taking the other route.
//
// Close reports ErrCloseTimeout instead of blocking forever, and a failed close
// is printed rather than swallowed: a leak is worth seeing in the terminal that
// launched the GUI.
func closeSession(source Source) {
	closer, ok := source.(interface {
		Close(context.Context) error
	})
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), session.CloseTimeout)
	defer cancel()
	if err := closer.Close(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "gui: close:", err)
	}
}
