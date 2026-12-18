package session

import (
	"context"
	"errors"
	"testing"

	"go.lsp.dev/protocol"

	"gide/internal/lsp"
)

// errFakeStartup stands in for a language-server start-up failure in the tests
// that only need a non-nil error, not a particular one.
var errFakeStartup = errors.New("fake startup failure")

// fakeActivator is the smallest Activator the tests need. Every field is a value
// the caller controls, so a test states the world in one place.
type fakeActivator struct {
	state       lsp.ActivationState
	err         error
	activateErr error
	activated   bool
}

func (f *fakeActivator) Activate(ctx context.Context) error {
	f.activated = true
	return f.activateErr
}

func (f *fakeActivator) ActivationState() lsp.ActivationState { return f.state }
func (f *fakeActivator) ActivationError() error               { return f.err }

func (f *fakeActivator) Diagnostics(protocol.DocumentURI) []protocol.Diagnostic { return nil }

// TestActivateTreatsCancellationAsSuccess is the rule that keeps a shutdown from
// raising an error dialog: ctx cancellation comes back with no error, while a real
// start-up failure comes back with both the state and the error.
func TestActivateTreatsCancellationAsSuccess(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	server := &fakeActivator{state: lsp.Ready, activateErr: context.Canceled}
	result, err := Activate(cancelled, server)
	if err != nil {
		t.Fatalf("Activate with a cancelled context = %v, want nil (a shutdown is not a failure)", err)
	}
	if result.Err != nil {
		t.Fatalf("result.Err = %v, want nil", result.Err)
	}
	if !server.activated {
		t.Fatal("the server was never asked to activate")
	}
}

// TestActivateReportsFailureThroughBothChannels pins why the result carries a state
// and an error: the adapter paints "Failed" *and* shows a modal, so both halves
// have to survive the call.
func TestActivateReportsFailureThroughBothChannels(t *testing.T) {
	failure := &fakeActivator{state: lsp.Failed, err: errFakeStartup}
	result, err := Activate(context.Background(), failure)
	if err == nil {
		t.Fatal("a failed activation returned no error")
	}
	if result.State != lsp.Failed {
		t.Fatalf("result.State = %v, want Failed", result.State)
	}
	if result.Err == nil {
		t.Fatal("result.Err = nil, want the failure for the modal")
	}
	// A server that reports Failed without an error still surfaces the state, which
	// is how the status bar reaches "Failed" when the client swallows the cause.
	silent := &fakeActivator{state: lsp.Failed}
	state, stateErr := Activate(context.Background(), silent)
	if stateErr != nil {
		t.Fatalf("a Failed state with no error = %v, want nil", stateErr)
	}
	if state.State != lsp.Failed {
		t.Fatalf("state = %v, want Failed", state.State)
	}
}

// TestActivateNilServerIsNoOp covers the "Java off" path.
func TestActivateNilServerIsNoOp(t *testing.T) {
	result, err := Activate(context.Background(), nil)
	if err != nil || result.State != 0 || result.Err != nil {
		t.Fatalf("Activate(nil) = %+v, %v", result, err)
	}
}

// TestPollStaleDropsEveryKindOfChange covers the three ways a batch can stop
// describing the buffer: nothing open, the document switched, or it was edited.
// This is the check the TUI used to hand-roll inline.
func TestPollStaleDropsEveryKindOfChange(t *testing.T) {
	taken := Snapshot{Path: "/w/A.java", Text: "class A {}", Revision: 1}

	// Nothing was open when the batch was taken: it can never apply.
	if !PollStale(Snapshot{}, taken) {
		t.Fatal("a batch taken with no document open was considered valid")
	}
	// The document switched mid-request.
	if !PollStale(taken, Snapshot{Path: "/w/B.java", Revision: 1}) {
		t.Fatal("a switch to another document was not detected")
	}
	// The same document was edited.
	if !PollStale(taken, Snapshot{Path: "/w/A.java", Text: "class A { /* edited */ }", Revision: 2}) {
		t.Fatal("an edit was not detected")
	}
	// Unchanged: the batch is still valid.
	if PollStale(taken, Snapshot{Path: "/w/A.java", Text: "class A {}", Revision: 1}) {
		t.Fatal("an unchanged buffer marked its batch stale")
	}
}

// TestPollStaleIgnoresTextEditsThatDidNotBumpTheRevision is the honesty check on
// the contract: Text is carried for the Sync call, not for staleness. A caller
// that edits without bumping the revision would look valid, and the fixture says
// so out loud rather than pretending the comparison covers it.
func TestPollStaleIgnoresTextEditsThatDidNotBumpTheRevision(t *testing.T) {
	taken := Snapshot{Path: "/w/A.java", Text: "class A {}", Revision: 1}
	if PollStale(taken, Snapshot{Path: "/w/A.java", Text: "totally different", Revision: 1}) {
		t.Fatal("PollStale compared Text; the revision is the only edit signal")
	}
}

// TestDocumentURIHasSchemeAndName is the host-independent floor: the URI must be
// absolute and carry the file name, without hard-coding a drive letter.
func TestDocumentURIHasSchemeAndName(t *testing.T) {
	first := DocumentURI("/w/A.java")
	if got := string(first); len(got) < len("file://") || got[:7] != "file://" {
		t.Fatalf("DocumentURI = %q, want a file:// scheme", got)
	}
	if second := DocumentURI("/w/A.java"); second != first {
		t.Fatal("DocumentURI is not deterministic")
	}
	if DocumentURI("/w/B.java") == first {
		t.Fatal("two paths produced the same URI")
	}
}

// TestActivationLabelCoversEveryStartupState pins the wording both adapters show.
func TestActivationLabelCoversEveryStartupState(t *testing.T) {
	cases := map[lsp.ActivationState]string{
		lsp.NotChecked:       "Not checked",
		lsp.CheckingJava:     "Checking Java",
		lsp.Starting:         "Starting",
		lsp.Importing:        "Importing workspace",
		lsp.ActivatingSpring: "Activating Spring",
		lsp.Ready:            "Ready",
		lsp.Failed:           "Failed",
	}
	for state, want := range cases {
		if got := ActivationLabel(state); got != want {
			t.Errorf("ActivationLabel(%d) = %q, want %q", state, got, want)
		}
	}
	// An unknown future state must still print something a user can read.
	if got := ActivationLabel(lsp.ActivationState(99)); got == "" {
		t.Error("an unknown activation state rendered empty")
	}
}
