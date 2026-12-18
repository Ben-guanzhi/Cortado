package session

import (
	"context"
	"errors"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"gide/internal/lsp"
)

// Activator is the slice of the language server the activation loop needs. The
// TUI's LanguageServer interface satisfies it structurally, and a test fake
// satisfies it too. Naming the slice here — instead of importing internal/lsp's
// client type — is what keeps core/session free of the process-spawning side.
type Activator interface {
	Activate(context.Context) error
	ActivationState() lsp.ActivationState
	ActivationError() error
	Diagnostics(protocol.DocumentURI) []protocol.Diagnostic
}

// PollInterval is how often each adapter samples the language server for
// diagnostics (ADR-0014 stage 2.3). It lives in the core rather than in an
// adapter because both front ends must sample at the same rate: a GUI polling at
// a different interval would show diagnostics a beat out of step with the TUI's,
// and "which one is right" would have no answer.
const PollInterval = 200 * time.Millisecond

// Snapshot is one read of "what the adapter is showing". Path, Text and Revision
// travel together on purpose: a poll result is only valid for the exact buffer it
// was taken for, so reading them separately would let a document switch hide
// between two reads.
type Snapshot struct {
	Path     string
	Text     string
	Revision uint64
}

// DocumentURI is the wire form of a path. It is exported because both adapters
// build request URIs, and a disagreement here would make the GUI navigate to a
// file the TUI cannot find.
func DocumentURI(path string) protocol.DocumentURI {
	return protocol.DocumentURI(uri.File(path))
}

// ActivationResult is what one activation attempt produced. The state is
// reported as a value alongside the error because the adapter must react twice
// to one failure: paint the "Failed" label *and* raise a modal. Collapsing the
// two would force the caller to re-derive the state from the error text.
type ActivationResult struct {
	State lsp.ActivationState
	Err   error
}

// Activate runs the language server to completion and reports the outcome.
//
// A cancellation is not a failure: the adapter is shutting down, so it must not
// pop an error dialog on the way out. That rule is the whole reason this is a
// function with a returned result rather than a bare error the caller greps.
func Activate(ctx context.Context, server Activator) (ActivationResult, error) {
	if server == nil {
		return ActivationResult{}, nil
	}
	err := server.Activate(ctx)
	state := server.ActivationState()
	if err == nil && state == lsp.Failed {
		err = server.ActivationError()
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		return ActivationResult{State: lsp.Failed, Err: err}, err
	}
	return ActivationResult{State: state}, nil
}

// ActivationLabel spells an activation state for a status bar. The wording is
// what both adapters show, so it lives here rather than being invented twice
// (ADR-0014 stage 2.3 moved it out of internal/ui).
//
// It is deliberately *not* viewmodel.LSPState: that is the coarse four-value
// phase a renderer branches on ("off/activating/ready/failed"), while this is
// the fine-grained progress text a status bar prints. Collapsing them would lose
// "Importing workspace" — the state users actually wait through on a cold start.
func ActivationLabel(state lsp.ActivationState) string {
	switch state {
	case lsp.NotChecked:
		return "Not checked"
	case lsp.CheckingJava:
		return "Checking Java"
	case lsp.Starting:
		return "Starting"
	case lsp.Importing:
		return "Importing workspace"
	case lsp.ActivatingSpring:
		return "Activating Spring"
	case lsp.Ready:
		return "Ready"
	case lsp.Failed:
		return "Failed"
	default:
		return "Not checked"
	}
}

// PollStale reports whether a batch taken for `taken` may still describe the
// buffer the adapter now shows `current`.
//
// It compares all three fields on purpose. An empty path means "nothing open",
// a different path means the document switched mid-request, and a different
// revision means it was edited. Getting this wrong paints squiggles for text the
// user has already changed — the failure mode that made the TUI hand-roll this
// check inline (ADR-0014 stage 2.3).
//
// A pure function, not a poll: the loop stays in the adapter because only it knows
// how to hop onto its own thread, and a predicate is testable without a ticker, a
// window or a goroutine.
func PollStale(taken, current Snapshot) bool {
	if taken.Path == "" {
		return true
	}
	return taken.Path != current.Path || taken.Revision != current.Revision
}
