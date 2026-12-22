package ui

import (
	"context"
	"errors"

	"go.lsp.dev/protocol"

	"gide/internal/core/session"
	"gide/internal/lsp"
	"gide/internal/ui/editor"
	"gide/internal/ui/modal"
	"gide/internal/viewmodel"
)

// G7 (ADR-0016): the adapter no longer owns a diagnostics poll loop. The Host's
// LSPPoller drives the server, judges staleness against the snapshot pushed
// through SetCurrentDocument, and publishes the accepted batch. What stays in the
// adapter is the *interaction*: activation (with its failure modal) and the status
// bar / editor paint, mirrored below off the poller's level signals.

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

// mirrorLSP wakes on the Host poller's two level signals and copies the facts
// onto the UI thread: an activation-state change repaints the status label, and
// an accepted diagnostics batch repaints the editor's squiggles. It exits when
// the session context is cancelled, which Run does; a cancelled mirror is not an
// error.
//
// queueUpdateWhenRunning is deliberate: the mirror starts before terminal.Run
// flips running, and the poller can publish within its first 200ms tick, so a
// plain queueUpdate would fail once at startup and kill the mirror for the whole
// session (the same startup race the git mirror solves).
func (a *IDE) mirrorLSP(ctx context.Context) {
	for {
		// Block on either level signal, then rebuild *both* facts from the Host.
		// The poller publishes state and diagnostics from the same pollOnce, so both
		// channels can close within one tick. A handler that repaints only the fact
		// whose channel woke would orphan the other: the loop re-captures a *fresh*
		// channel pair, the still-pending closed one is gone, and that repaint never
		// happens -- the exact swallow that left the status label stale and the
		// squiggles unpainted (ADR-0016 G7). Rebuilding from current facts on every
		// wake makes the repaint independent of which channel fired, and a signal
		// that closes during the rebuild is still seen by the next select.
		stateCh := a.host.LSPChanged()
		diagCh := a.host.LSPDiagnosticsChanged()
		select {
		case <-ctx.Done():
			return
		case <-stateCh:
		case <-diagCh:
		}
		if err := a.terminal.queueUpdateWhenRunning(ctx, func() {
			a.applyLSPState(a.host.LSPActivationState())
			a.refreshEditorDiagnostics(a.activeEditor.Path())
		}); err != nil {
			return
		}
	}
}

func (a *IDE) applyLSPState(state lsp.ActivationState) {
	// G8a (ADR-0017): the display spelling is the shared ActivationLabel wording
	// (the one Host.LSPLabel uses). The state passed in is the authoritative one:
	// activateLanguageServer supplies session.Activate's result (which normalises a
	// failed activation to Failed even when the server itself still reports the
	// pre-failure phase), the startup path supplies the live server state, and the
	// mirror supplies the Host's current state. Reading the poller's cached label
	// here instead would show the stale initial phase the instant activation fails,
	// before the poller's first tick observes it.
	//
	// G8c (ADR-0018): statusbar.Status is now viewmodel.Status, so the fine label
	// goes in LSPLabel (what the bar prints) and the coarse phase in LSP (the
	// branch value). Both are derived from the same authoritative state, so the
	// display and the branch never disagree.
	a.statusState.LSPLabel = session.ActivationLabel(state)
	a.statusState.LSP = lspStateOf(state)
	a.status.SetStatus(a.statusState)
}

// lspStateOf maps a fine activation state to the coarse viewmodel.LSPState the
// status bar branches on. It mirrors Host.LSPState so the TUI and the GUI agree;
// the Host owns the same mapping for its own read surface.
func lspStateOf(state lsp.ActivationState) viewmodel.LSPState {
	switch state {
	case lsp.Ready:
		return viewmodel.LSPReady
	case lsp.Failed:
		return viewmodel.LSPFailed
	case lsp.NotChecked:
		return viewmodel.LSPOff
	default:
		return viewmodel.LSPActivating
	}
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
