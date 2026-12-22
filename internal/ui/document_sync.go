package ui

import (
	"go.lsp.dev/protocol"

	"gide/internal/core/session"
	editorui "gide/internal/ui/editor"
)

// syncDocument hands the current editor snapshot to the headless session state
// machine off the UI goroutine (ADR-0014). Ordering between concurrent
// snapshots is the session's job, not the adapter's.
func (a *IDE) syncDocument(component *editorui.Component) {
	if a.documents == nil || a.inputCtx.Err() != nil {
		return
	}
	path, text := "", ""
	if component != nil {
		path, text = component.Path(), component.Text()
	}
	ctx := a.inputCtx
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		_ = a.documents.Sync(ctx, path, text)
	}()
}

// The two helpers below are the adapter's local names for the shared
// conversions; the implementation lives in internal/core/session so the GUI
// adapter uses exactly the same UTF-16 rules.

func lspPosition(text string, position editorui.Position) protocol.Position {
	return session.PositionAt(text, position)
}

func utf16ColumnToCharacter(text string, line, column int) int {
	return session.CharacterColumn(text, line, column)
}
