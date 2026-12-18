// Package session is the headless editing session shared by both adapters
// (ADR-0014): which document the LSP client tracks, how caret positions map to
// the wire protocol, and which diagnostics belong to the current revision.
// It never imports internal/ui, tview or tcell — the TUI and the GUI both drive
// it, they just render the result differently.
package session

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"gide/internal/lsp"
)

// Server is the slice of internal/lsp the document state machine needs. The
// concrete client satisfies it; a fake satisfies it in tests.
type Server interface {
	DidOpen(context.Context, lsp.Document) error
	DidChangeContent(context.Context, protocol.DocumentURI, int32, []lsp.ContentChange) error
	DidClose(context.Context, protocol.DocumentURI) error
}

// Documents owns the didOpen / didChange / didClose state for the single
// document the language server keeps open. All transitions are serialised by
// one mutex, and concurrent Sync calls are ordered: a call that a newer Sync
// has already superseded while waiting for the lock is dropped, which is the
// generation guard the TUI used to hand-roll inline.
type Documents struct {
	mu      sync.Mutex
	server  Server
	path    string
	version int32
	text    string
	pending atomic.Uint64
}

// NewDocuments binds the state machine to a server handle. A nil server is
// allowed: every transition becomes a no-op, which is the "Java off" case.
func NewDocuments(server Server) *Documents {
	return &Documents{server: server}
}

// Sync applies one editor snapshot. Calls may come from several goroutines;
// only the newest pending snapshot is applied.
func (d *Documents) Sync(ctx context.Context, path, text string) error {
	if d == nil || d.server == nil {
		return nil
	}
	ticket := d.pending.Add(1)
	d.mu.Lock()
	defer d.mu.Unlock()
	if ticket != d.pending.Load() {
		return nil
	}
	return d.apply(ctx, path, text)
}

// Ensure guarantees the document is open with text and returns once the
// server has been told, which is what a request (completion/definition) needs
// before it can ask for symbols at a caret position.
func (d *Documents) Ensure(ctx context.Context, path, text string) error {
	if d == nil || d.server == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.apply(ctx, path, text)
}

// Do ensures the document is open and runs fn while holding the state lock, so
// two in-flight requests cannot interleave their didOpen/didChange exchange.
// fn is skipped when the caller has no server or the ensure step fails.
func (d *Documents) Do(ctx context.Context, path, text string, fn func() error) error {
	if d == nil || d.server == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.apply(ctx, path, text); err != nil {
		return err
	}
	return fn()
}

func (d *Documents) apply(ctx context.Context, path, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.path == path && (path == "" || d.text == text) {
		return nil
	}
	if d.path != "" && d.path != path {
		if err := d.server.DidClose(ctx, protocol.DocumentURI(uri.File(d.path))); err != nil && !errors.Is(err, lsp.ErrDocumentNotOpen) && !errors.Is(err, lsp.ErrNotConnected) {
			return err
		}
		d.path = ""
		d.version = 0
		d.text = ""
	}
	if path == "" {
		return nil
	}
	documentURI := protocol.DocumentURI(uri.File(path))
	if d.path == path {
		version := d.version + 1
		if err := d.server.DidChangeContent(ctx, documentURI, version, []lsp.ContentChange{{Text: text}}); err != nil {
			return err
		}
		d.version = version
	} else {
		document := lsp.Document{URI: documentURI, LanguageID: LanguageID(path), Version: 1, Text: text}
		if err := d.server.DidOpen(ctx, document); err != nil {
			return err
		}
		d.path = path
		d.version = 1
	}
	d.text = text
	return nil
}
