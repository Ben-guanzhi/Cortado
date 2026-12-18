package ui

import (
	"context"
	"errors"
	"time"

	"go.lsp.dev/protocol"

	"gide/internal/core/session"
	"gide/internal/lsp"
	"gide/internal/ui/editor"
	"gide/internal/ui/modal"
)

// languagePoller adapts the IDE to the *staleness rules* the headless core owns
// (ADR-0014 stage 2.3): the adapter still owns the editor (it knows which document
// is active), but "is this result still about the text I have now?" is answered by
// one implementation both adapters share.
type languagePoller struct {
	ide *IDE
}

func (p languagePoller) Sync(ctx context.Context, path, text string) error {
	if p.ide.documents == nil {
		return nil
	}
	return p.ide.documents.Sync(ctx, path, text)
}

// Active reports the active document as seen on the UI goroutine. It is used for
// the *decision*: the poll takes a snapshot here, asks the server, re-reads, and
// hands both to session.PollStale.
func (p languagePoller) Active() session.Snapshot {
	path := p.ide.activeEditor.Path()
	if path == "" {
		return session.Snapshot{}
	}
	return session.Snapshot{
		Path:     path,
		Text:     p.ide.activeEditor.Text(),
		Revision: p.ide.revisions.Revision(),
	}
}

func (p languagePoller) Accept(path string, revision uint64, diagnostics []protocol.Diagnostic) bool {
	return p.ide.revisions.Cache().Accept(path, revision, diagnostics)
}

func (a *IDE) activateLanguageServer(ctx context.Context) {
	result, err := session.Activate(ctx, a.languageServer)
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	_ = a.terminal.queueUpdate(ctx, func() {
		a.applyLSPState(result.State)
		a.setNotice(err)
		if a.presenter.IsActive() {
			return
		}
		primitive, modalErr := modal.Error(ctx, "JDT-LS startup failed", err, a.presenter.Close)
		if modalErr != nil {
			return
		}
		_ = a.presenter.Show(ctx, primitive)
	})
}

func (a *IDE) pollLanguageServer(ctx context.Context) {
	ticker := time.NewTicker(session.PollInterval)
	defer ticker.Stop()
	poller := languagePoller{ide: a}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state := a.languageServer.ActivationState()
			if state == lsp.Ready {
				if err := a.terminal.queueUpdate(ctx, func() { a.syncDocument(a.activeEditor) }); err != nil {
					return
				}
			}
			// Take the snapshot on the UI thread: the TUI has a single-threaded view,
			// so Path/Text/Revision must be read together. Everything below compares
			// against that snapshot, which is how an edit or a document switch during
			// the request drops the batch (the rules live in session.PollStale).
			var snapshot session.Snapshot
			if err := a.terminal.queueUpdate(ctx, func() {
				snapshot = poller.Active()
			}); err != nil {
				return
			}
			var diagnostics []protocol.Diagnostic
			if snapshot.Path != "" {
				diagnostics = a.languageServer.Diagnostics(session.DocumentURI(snapshot.Path))
			}
			if err := a.terminal.queueUpdate(ctx, func() {
				a.applyLSPState(state)
				if session.PollStale(snapshot, poller.Active()) || len(diagnostics) == 0 {
					return
				}
				if !poller.Accept(snapshot.Path, snapshot.Revision, diagnostics) {
					return
				}
				a.refreshEditorDiagnostics(snapshot.Path)
			}); err != nil {
				return
			}
		}
	}
}

func (a *IDE) applyLSPState(state lsp.ActivationState) {
	a.statusState.LSP = activationLabel(state)
	a.status.SetStatus(a.statusState)
}

// activationLabel is the adapter's local name for the shared wording (ADR-0014
// stage 2.3): the rules live in internal/core/session so the GUI renders exactly
// the same status text.
func activationLabel(state lsp.ActivationState) string {
	return session.ActivationLabel(state)
}

// convertDiagnostics is the adapter's local name for the shared translation
// (ADR-0014): the rules live in internal/core/session so the GUI adapter
// renders exactly the same positions and severities.
func convertDiagnostics(diagnostics []protocol.Diagnostic, text string) []editor.Diagnostic {
	return session.ConvertDiagnostics(diagnostics, text)
}
