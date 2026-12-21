package session

import (
	"context"
	"sync"
	"time"

	"gide/internal/lsp"
	"gide/internal/viewmodel"
)

// G7 (ADR-0016) sinks the *ownership* of the language-server diagnostics into the
// session: one poller, one owner of the diagnostics facts, one projection for
// both adapters. The rules (PollStale, PollInterval, Revisions, Cache,
// ViewDiagnostics) already lived here since ADR-0014 stage 2.3; what lived in the
// TUI was the loop that drives them.
//
// The split that matters, mirroring G6's git split:
//   - the session owns the *read* (diagnostics polling, the staleness decision,
//     the accepted-batch cache and its renderer projection), because both
//     adapters need the same facts and the GUI cannot hold a service process at
//     all (lint rule 8);
//   - the adapter still owns the *interaction* (activation and its failure modal,
//     build diagnostics, the editor paint), and it owns the *threading* of its own
//     UI: it pushes "the document I show now" through SetCurrentDocument, and the
//     poller only ever compares against that pushed value.
//
// The poller is a single goroutine created by the Host and stopped by Close; an
// inert poller (no activator, or the Java module off) starts nothing, which is the
// same discipline as GitPoller's "non-repository pays no goroutine".

// LSPPoller polls the injected language server for diagnostics of the document
// the adapter currently shows, and keeps the newest accepted batch. It is owned
// by a Host (host.lsp) and its zero value is inert.
//
// It deliberately does NOT activate: activation is a one-shot interactive action
// whose failure pops a modal, so it stays in the adapter's startup path.
//
// It also deliberately does NOT gate on the activation state: the TUI's
// long-standing poll loop fetched diagnostics whatever the server reported (only
// its didOpen/didChange feed was Ready-gated), and a server that publishes a
// batch while still Importing must have it accepted. Gating here would strand
// those batches, so the poller mirrors the state but fetches regardless.
type LSPPoller struct {
	activator Activator
	documents *Documents
	revisions *Revisions
	root      string

	// current is the document the adapter last pushed through SetCurrentDocument.
	// The poller reads it (never the adapter's editor) so the staleness decision
	// compares the batch it took against what the adapter shows *now*.
	mu      sync.Mutex
	current Snapshot

	state   lsp.ActivationState
	stateMu sync.Mutex
	// stateChan is closed once per observed activation-state change, the same
	// level-signal pattern as diagnosticsChan. The TUI's status bar mirrors it
	// after G7b removes its own poll loop.
	stateChan chan struct{}

	// diagnostics holds the newest accepted projected batch. The raw batch lives
	// in revisions.Cache() so the TUI's build+LSP merge reads one shared cache;
	// the projected form is the GUI's read-side mirror.
	diagnostics     []viewmodel.Diagnostic
	diagnosticsRev  uint64
	diagnosticsMu   sync.RWMutex
	diagnosticsChan chan struct{}
}

// NewLSPPoller builds a poller. A nil activator yields an inert poller: the Host
// then reports LSPOff everywhere and starts no goroutine. revisions and
// documents may be nil, in which case the poller creates its own (an adapter
// that shares them with navigation passes them in).
func NewLSPPoller(activator Activator, documents *Documents, revisions *Revisions, root string) *LSPPoller {
	if documents == nil {
		documents = NewDocuments(nil)
	}
	if revisions == nil {
		revisions = &Revisions{}
	}
	return &LSPPoller{
		activator:       activator,
		documents:       documents,
		revisions:       revisions,
		root:            root,
		state:           lsp.NotChecked,
		stateChan:       make(chan struct{}),
		diagnosticsChan: make(chan struct{}),
	}
}

// SetCurrentDocument records "the document the adapter shows now". The adapter
// calls it from its UI thread on every edit and document switch (the TUI does it
// in its change/opened handlers); the poller compares a batch against this value
// to decide staleness. The revision is read from the shared Revisions counter at
// push time, so an edit and the push that follows it stay in order.
func (p *LSPPoller) SetCurrentDocument(path, text string) {
	if p == nil {
		return
	}
	revision := p.revisions.Revision()
	p.mu.Lock()
	p.current = Snapshot{Path: path, Text: text, Revision: revision}
	p.mu.Unlock()
}

// CurrentDocument is the last pushed snapshot. Exposed for tests and for an
// adapter that wants to confirm what the poller will compare against.
func (p *LSPPoller) CurrentDocument() Snapshot {
	if p == nil {
		return Snapshot{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current
}

// LSPState is the last activation state the poller observed. The poller is a
// *reader* of the server's state, not its driver: activation happens in the
// adapter, and this mirrors whatever the server reports.
func (p *LSPPoller) LSPState() lsp.ActivationState {
	if p == nil {
		return lsp.NotChecked
	}
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	return p.state
}

// LSPChanged is closed once per observed activation-state change. Like
// DiagnosticsChanged it is a level signal: read returns immediately while a
// change is pending, and the poller hands out a fresh channel so the next read
// waits for the *next* change.
func (p *LSPPoller) LSPChanged() <-chan struct{} {
	if p == nil {
		return nil
	}
	p.stateMu.Lock()
	changed := p.stateChan
	p.stateMu.Unlock()
	return changed
}

// Diagnostics is the newest accepted batch projected for renderers (the GUI's
// Frame.Diagnostics). Empty until a batch is accepted.
func (p *LSPPoller) Diagnostics() []viewmodel.Diagnostic {
	if p == nil {
		return nil
	}
	p.diagnosticsMu.RLock()
	defer p.diagnosticsMu.RUnlock()
	return p.diagnostics
}

// DiagnosticsRevision counts accepted batches. A renderer caches its projected
// markers and rebuilds only when this changes; the batch itself is not safe to
// compare cheaply.
func (p *LSPPoller) DiagnosticsRevision() uint64 {
	if p == nil {
		return 0
	}
	p.diagnosticsMu.RLock()
	defer p.diagnosticsMu.RUnlock()
	return p.diagnosticsRev
}

// DiagnosticsChanged is closed once per accepted batch. It is a level signal,
// exactly like GitChanged: read returns immediately while a change is pending,
// and the poller hands out a fresh channel so the next read waits for the *next*
// batch. A poll that yields nothing new leaves it open.
func (p *LSPPoller) DiagnosticsChanged() <-chan struct{} {
	if p == nil {
		return nil
	}
	p.diagnosticsMu.RLock()
	changed := p.diagnosticsChan
	p.diagnosticsMu.RUnlock()
	return changed
}

// pollOnce is one tick of the loop. It is a pure function of the pushed
// snapshot and the server, so it is testable without a ticker, a window or a
// goroutine: every stale/duplicate/accepted path is a direct call.
func (p *LSPPoller) pollOnce(ctx context.Context) {
	if p == nil || p.activator == nil {
		return
	}
	state := p.activator.ActivationState()
	p.stateMu.Lock()
	changed := state != p.state
	p.state = state
	p.stateMu.Unlock()
	if changed {
		p.signalStateChanged()
	}
	// No activation-state gate: see the type comment. The poller fetches whatever
	// the server currently has, the same contract the TUI's old loop had.
	taken := p.CurrentDocument()
	if taken.Path == "" {
		return
	}
	// Feed the server what the adapter shows, so didOpen/didChange keep up with
	// the buffer. Documents.Sync orders concurrent calls and drops superseded
	// snapshots, so this is safe alongside navigation's own requests.
	_ = p.documents.Sync(ctx, taken.Path, taken.Text)
	raw := p.activator.Diagnostics(DocumentURI(taken.Path))
	if PollStale(taken, p.CurrentDocument()) || len(raw) == 0 {
		return
	}
	accepted := p.revisions.Cache().Accept(taken.Path, taken.Revision, raw)
	if !accepted {
		return
	}
	projected := ViewDiagnostics(p.root, DocumentURI(taken.Path), raw, taken.Text)
	p.diagnosticsMu.Lock()
	p.diagnostics = projected
	p.diagnosticsRev++
	p.diagnosticsMu.Unlock()
	p.signalDiagnosticsChanged()
}

func (p *LSPPoller) signalStateChanged() {
	fresh := make(chan struct{})
	p.stateMu.Lock()
	previous := p.stateChan
	pending := false
	select {
	case <-previous:
		pending = true
	default:
	}
	if !pending {
		p.stateChan = fresh
	}
	p.stateMu.Unlock()
	if !pending {
		close(previous)
	}
}

func (p *LSPPoller) signalDiagnosticsChanged() {
	fresh := make(chan struct{})
	p.diagnosticsMu.Lock()
	previous := p.diagnosticsChan
	// The pending probe and the swap are one critical section (the same reasoning
	// as GitPoller.signalChanged): reading the channel outside the lock races a
	// concurrent poll's swap.
	pending := false
	select {
	case <-previous:
		pending = true
	default:
	}
	if !pending {
		p.diagnosticsChan = fresh
	}
	p.diagnosticsMu.Unlock()
	if !pending {
		close(previous)
	}
}

// StartLSP begins the poll loop on ctx. The loop exits when ctx is cancelled;
// the Host derives ctx from Start and cancels it in Close (or the adapter owns
// ctx through StartLSPPoller).
//
// An inert poller (no activator) starts nothing: a project with the Java module
// off must not pay for a goroutine.
func (p *LSPPoller) StartLSP(ctx context.Context, interval time.Duration) {
	if p == nil || p.activator == nil {
		return
	}
	if interval <= 0 {
		interval = PollInterval
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				p.pollOnce(ctx)
			}
		}
	}()
}
