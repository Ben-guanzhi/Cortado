package session

import (
	"context"
	"sync"
	"testing"
	"time"

	"go.lsp.dev/protocol"

	"gide/internal/lsp"
)

// pollFake is the core-side replica of the TUI's fakeLanguageServer
// (ADR-0016 G7d): it serves canned diagnostics per document and can run a hook
// while a "request" is in flight, so a test can simulate the adapter editing the
// buffer mid-poll. The existing fakeActivator (activator_test.go) is the
// minimal activation-only fake; this one adds the diagnostics surface the poller
// consumes.
type pollFake struct {
	mu          sync.Mutex
	state       lsp.ActivationState
	diagnostics map[protocol.DocumentURI][]protocol.Diagnostic
	// onDiagnostics, when set, runs inside Diagnostics.
	onDiagnostics func()
}

func newPollFake(state lsp.ActivationState) *pollFake {
	return &pollFake{state: state, diagnostics: make(map[protocol.DocumentURI][]protocol.Diagnostic)}
}

func (f *pollFake) Activate(context.Context) error { return nil }

func (f *pollFake) ActivationState() lsp.ActivationState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func (f *pollFake) ActivationError() error { return nil }

func (f *pollFake) Diagnostics(document protocol.DocumentURI) []protocol.Diagnostic {
	if f.onDiagnostics != nil {
		f.onDiagnostics()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]protocol.Diagnostic(nil), f.diagnostics[document]...)
}

func (f *pollFake) setDiagnostics(document protocol.DocumentURI, diagnostics []protocol.Diagnostic) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.diagnostics[document] = diagnostics
}

func (f *pollFake) setState(state lsp.ActivationState) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = state
}

// docSink records the didOpen/didChange/didClose traffic the poller drives
// through Documents.
type docSink struct {
	mu  sync.Mutex
	ops []string
}

func (d *docSink) DidOpen(_ context.Context, document lsp.Document) error {
	d.mu.Lock()
	d.ops = append(d.ops, "open")
	d.mu.Unlock()
	return nil
}

func (d *docSink) DidChangeContent(_ context.Context, _ protocol.DocumentURI, _ int32, _ []lsp.ContentChange) error {
	d.mu.Lock()
	d.ops = append(d.ops, "change")
	d.mu.Unlock()
	return nil
}

func (d *docSink) DidClose(_ context.Context, _ protocol.DocumentURI) error {
	d.mu.Lock()
	d.ops = append(d.ops, "close")
	d.mu.Unlock()
	return nil
}

func waitForChange(t *testing.T, changed <-chan struct{}) {
	t.Helper()
	select {
	case <-changed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the level signal")
	}
}

// TestLSPPollerAcceptsReadyBatch pins the happy path: once the server is Ready,
// a pushed document is synced to the server and the batch is accepted into both
// the raw cache (the TUI's merge reads it) and the projected form (the GUI's
// Frame.Diagnostics reads it), with the level signal closed exactly once.
func TestLSPPollerAcceptsReadyBatch(t *testing.T) {
	activator := newPollFake(lsp.Ready)
	path := "/w/App.java"
	batch := []protocol.Diagnostic{{
		Range:    protocol.Range{Start: protocol.Position{Line: 0, Character: 2}},
		Severity: protocol.DiagnosticSeverityError,
		Message:  "unexpected token",
	}}
	activator.setDiagnostics(DocumentURI(path), batch)
	sink := &docSink{}
	documents := NewDocuments(sink)
	revisions := &Revisions{}
	poller := NewLSPPoller(activator, documents, revisions, "/w")
	poller.SetCurrentDocument(path, "class App {}\n")
	// The level signal is captured before the event fires: a consumer that is
	// already watching is woken when the batch lands (same pattern as the TUI's
	// git mirror).
	changed := poller.DiagnosticsChanged()

	poller.pollOnce(context.Background())

	if len(sink.ops) == 0 || sink.ops[0] != "open" {
		t.Fatalf("server traffic = %v, want didOpen first", sink.ops)
	}
	if got := poller.DiagnosticsRevision(); got != 1 {
		t.Fatalf("diagnostics revision = %d, want 1", got)
	}
	diagnostics := poller.Diagnostics()
	if len(diagnostics) != 1 || diagnostics[0].Message != "unexpected token" || diagnostics[0].Line != 1 || diagnostics[0].Column != 3 {
		t.Fatalf("projected diagnostics = %#v", diagnostics)
	}
	waitForChange(t, changed)
	// The raw cache is the TUI's read path (build+LSP merge); it must see the
	// same batch the projector saw.
	serverPath, raw := revisions.Cache().Server()
	if serverPath != path || len(raw) != 1 || raw[0].Message != "unexpected token" {
		t.Fatalf("cache = (%q, %#v)", serverPath, raw)
	}
	// A second identical poll is a no-op: no new revision, no new signal.
	poller.pollOnce(context.Background())
	if got := poller.DiagnosticsRevision(); got != 1 {
		t.Fatalf("duplicate batch changed revision to %d, want 1", got)
	}
}

// TestLSPPollerDropsStaleBatch pins the staleness rule: a batch taken for one
// revision must not overwrite the cache after the adapter edited or switched
// documents. This is the failure mode ADR-0014 stage 2.3 moved into core.
//
// The race is simulated at the one point the poller itself creates: between
// reading the snapshot and accepting the batch. The fake's onDiagnostics hook
// edits the buffer while the "request" is in flight, exactly like the TUI's edit
// handler landing mid-poll.
func TestLSPPollerDropsStaleBatch(t *testing.T) {
	activator := newPollFake(lsp.Ready)
	path := "/w/App.java"
	activator.setDiagnostics(DocumentURI(path), []protocol.Diagnostic{{
		Range:    protocol.Range{Start: protocol.Position{Line: 0, Character: 0}},
		Severity: protocol.DiagnosticSeverityWarning,
		Message:  "stale",
	}})
	documents := NewDocuments(nil)
	revisions := &Revisions{}
	poller := NewLSPPoller(activator, documents, revisions, "/w")
	poller.SetCurrentDocument(path, "class App {}\n")

	activator.onDiagnostics = func() {
		// The adapter edited while the request was in flight.
		revisions.Bump()
		poller.SetCurrentDocument(path, "class AppX {}\n")
	}

	poller.pollOnce(context.Background())
	if got := poller.DiagnosticsRevision(); got != 0 {
		t.Fatalf("stale batch was accepted (revision %d), want none", got)
	}
	if serverPath, _ := revisions.Cache().Server(); serverPath == path {
		t.Fatal("cache holds a batch for a stale revision")
	}
}

// TestLSPPollerSwitchedDocumentDropsBatch pins the other staleness arm: a batch
// for the document the adapter *was* showing must not land after a switch.
func TestLSPPollerSwitchedDocumentDropsBatch(t *testing.T) {
	activator := newPollFake(lsp.Ready)
	activator.setDiagnostics(DocumentURI("/w/A.java"), []protocol.Diagnostic{{
		Range:    protocol.Range{Start: protocol.Position{Line: 0, Character: 0}},
		Severity: protocol.DiagnosticSeverityError,
		Message:  "old document",
	}})
	documents := NewDocuments(nil)
	revisions := &Revisions{}
	poller := NewLSPPoller(activator, documents, revisions, "/w")
	poller.SetCurrentDocument("/w/A.java", "class A {}\n")
	// The adapter switched documents between the push and the poll.
	poller.SetCurrentDocument("/w/B.java", "class B {}\n")

	poller.pollOnce(context.Background())
	if got := poller.DiagnosticsRevision(); got != 0 {
		t.Fatalf("batch for the switched-away document was accepted (revision %d), want none", got)
	}
}

// TestLSPPollerFetchesRegardlessOfActivationState pins the G7 contract: the poller
// mirrors the activation state but does NOT gate fetching on it. The TUI's old
// loop fetched diagnostics whatever the server reported (only its didOpen /
// didChange feed was Ready-gated), and a server that publishes a batch while
// still Importing must have it accepted -- gating here would strand those
// batches. It also pins that a state change is reported as a level signal.
func TestLSPPollerFetchesRegardlessOfActivationState(t *testing.T) {
	activator := newPollFake(lsp.Importing)
	path := "/w/App.java"
	activator.setDiagnostics(DocumentURI(path), []protocol.Diagnostic{{
		Range:    protocol.Range{Start: protocol.Position{Line: 0, Character: 0}},
		Severity: protocol.DiagnosticSeverityError,
		Message:  "importing batch",
	}})
	documents := NewDocuments(nil)
	poller := NewLSPPoller(activator, documents, nil, "/w")
	poller.SetCurrentDocument(path, "class App {}\n")
	stateChanged := poller.LSPChanged()

	poller.pollOnce(context.Background())
	if got := poller.LSPState(); got != lsp.Importing {
		t.Fatalf("observed state = %v, want Importing", got)
	}
	if got := poller.DiagnosticsRevision(); got != 1 {
		t.Fatalf("batch accepted while Importing (revision %d), want 1", got)
	}

	activator.setState(lsp.Ready)
	poller.pollOnce(context.Background())
	waitForChange(t, stateChanged)
	if got := poller.LSPState(); got != lsp.Ready {
		t.Fatalf("observed state = %v, want Ready", got)
	}
	// The batch is identical, so the second poll dedups and does not repaint.
	if got := poller.DiagnosticsRevision(); got != 1 {
		t.Fatalf("identical batch repainted (revision %d), want 1", got)
	}
}

// TestLSPPollerInertWithoutActivator is the "Java off" discipline: no activator
// means no goroutine, no polls, and the honest zero reads everywhere.
func TestLSPPollerInertWithoutActivator(t *testing.T) {
	poller := NewLSPPoller(nil, nil, nil, "/w")
	poller.SetCurrentDocument("/w/App.java", "class App {}\n")
	poller.StartLSP(context.Background(), 10*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	if got := poller.DiagnosticsRevision(); got != 0 {
		t.Fatalf("inert poller produced revision %d, want 0", got)
	}
	if got := poller.LSPState(); got != lsp.NotChecked {
		t.Fatalf("inert poller state = %v, want NotChecked", got)
	}
}

// TestLSPPollerNilSafety is the same nil-receiver discipline as the rest of the
// session package: every read path survives a nil receiver.
func TestLSPPollerNilSafety(t *testing.T) {
	var poller *LSPPoller
	poller.SetCurrentDocument("/w/App.java", "x")
	poller.StartLSP(context.Background(), time.Millisecond)
	if got := poller.Diagnostics(); got != nil {
		t.Fatalf("nil Diagnostics = %#v", got)
	}
	if got := poller.DiagnosticsRevision(); got != 0 {
		t.Fatalf("nil DiagnosticsRevision = %d", got)
	}
	if got := poller.LSPState(); got != lsp.NotChecked {
		t.Fatalf("nil LSPState = %v", got)
	}
	if poller.LSPChanged() != nil || poller.DiagnosticsChanged() != nil {
		t.Fatal("nil poller must serve nil channels")
	}
}

// TestHostLSPPollerWiring covers the Host-level contract: the injected activator
// is polled through the shared Revisions, StartLSPPoller is idempotent, and the
// host reports the ready state.
func TestHostLSPPollerWiring(t *testing.T) {
	activator := newPollFake(lsp.Ready)
	path := "/w/App.java"
	activator.setDiagnostics(DocumentURI(path), []protocol.Diagnostic{{
		Range:    protocol.Range{Start: protocol.Position{Line: 0, Character: 0}},
		Severity: protocol.DiagnosticSeverityError,
		Message:  "wired",
	}})
	revisions := &Revisions{}
	host := NewHost("/w", HostOptions{
		Source:       &fakeSource{files: []string{"App.java"}},
		LSP:          activator,
		LSPRevisions: revisions,
	})
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer host.Close(context.Background())

	host.SetCurrentDocument(path, "class App {}\n")
	// StartLSPPoller is idempotent: Start already started the loop.
	if err := host.StartLSPPoller(context.Background()); err != nil {
		t.Fatalf("StartLSPPoller: %v", err)
	}
	if err := host.StartLSPPoller(context.Background()); err != nil {
		t.Fatalf("second StartLSPPoller: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for host.LSPDiagnosticsRevision() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := len(host.LSPDiagnostics()); got != 1 {
		t.Fatalf("host diagnostics = %d, want 1", got)
	}
	if got := host.LSPState(); got != "ready" {
		t.Fatalf("host LSPState = %q, want ready", got)
	}
	if host.LSPRevisions() != revisions {
		t.Fatal("host did not reuse the injected Revisions")
	}
}

// TestHostLSPOffIsHonest is the Java-off host: no activator, so LSPOff, no
// diagnostics, and StartLSPPoller is a no-op that does not error.
func TestHostLSPOffIsHonest(t *testing.T) {
	host := NewHost("/w", HostOptions{Source: &fakeSource{files: []string{"a.txt"}}})
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer host.Close(context.Background())
	if got := host.LSPState(); got != "off" {
		t.Fatalf("LSPState = %q, want off", got)
	}
	if got := host.LSPDiagnostics(); got != nil {
		t.Fatalf("diagnostics = %#v, want nil", got)
	}
	if err := host.StartLSPPoller(context.Background()); err != nil {
		t.Fatalf("StartLSPPoller with no LSP: %v", err)
	}
}

