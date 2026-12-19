package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeSource is a project.Source that never touches the disk, so the lifecycle
// tests can state exactly which files a project has.
type fakeSource struct {
	files []string
	err   error
	calls int
}

func (s *fakeSource) List(context.Context) ([]string, error) {
	s.calls++
	return s.files, s.err
}

// TestHostStartServesTheFileSet is the G2 promise: after Start, the host can hand
// out a tree built from the project's real file list, with no window involved.
func TestHostStartServesTheFileSet(t *testing.T) {
	host := NewHost("/w/cortado", HostOptions{
		Source: &fakeSource{files: []string{"pom.xml", "src/main/App.java"}},
	})
	if got := host.State(); got != HostOpening {
		t.Fatalf("state before Start = %s, want %s", got, HostOpening)
	}
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := host.State(); got != HostReady {
		t.Fatalf("state after Start = %s, want %s", got, HostReady)
	}
	if got := host.Project(); got.Name != "cortado" || got.Root == "" {
		t.Fatalf("Project = %+v, want name cortado and a resolved root", got)
	}
	nodes := host.Tree().Nodes()
	if len(nodes) == 0 {
		t.Fatal("Start produced an empty tree")
	}
	// The root directory row is synthesised from the path prefix.
	found := false
	for _, node := range nodes {
		if node.Dir && node.Path == "src" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no src directory row in %v", nodes)
	}
}

// TestHostStartFailureIsReportedButNotFatal pins the tolerance decision: a walk
// failure leaves a usable host serving an empty tree plus the error, so the UI can
// explain itself instead of dying. project.Files already tolerates a non-directory
// root the same way.
func TestHostStartFailureIsReportedButNotFatal(t *testing.T) {
	host := NewHost("/w/missing", HostOptions{Source: &fakeSource{err: errors.New("disk on fire")}})
	err := host.Start(context.Background())
	if err == nil {
		t.Fatal("Start swallowed the failure")
	}
	if got := host.State(); got != HostFailed {
		t.Fatalf("state = %s, want %s", got, HostFailed)
	}
	if host.Err() == nil {
		t.Fatal("Err() lost the failure")
	}
	// Still drawable: empty, but not a nil dereference.
	if got := host.Tree().Nodes(); len(got) != 0 {
		t.Fatalf("failed Start left %v", got)
	}
	if got := host.Project().Name; got != "missing" {
		t.Fatalf("Project.Name = %q, want missing", got)
	}
}

// TestHostStartRejectsDoubleStart keeps a second Start from re-reading the disk
// behind a renderer's back, which would swap the tree mid-paint.
func TestHostStartRejectsDoubleStart(t *testing.T) {
	source := &fakeSource{files: []string{"a.txt"}}
	host := NewHost("/w", HostOptions{Source: source})
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	calls := source.calls
	if err := host.Start(context.Background()); err == nil {
		t.Fatal("second Start returned no error")
	}
	if source.calls != calls {
		t.Fatalf("second Start re-read the source (%d -> %d)", calls, source.calls)
	}
	if got := host.State(); got != HostReady {
		t.Fatalf("state after a rejected Start = %s, want it to stay ready", got)
	}
}

// TestHostStartHonoursACancelledContext is the shutdown-during-startup case:
// nothing is read, and the host ends up failed rather than mysteriously ready.
func TestHostStartHonoursACancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	source := &fakeSource{files: []string{"a.txt"}}
	host := NewHost("/w", HostOptions{Source: source})
	if err := host.Start(ctx); err == nil {
		t.Fatal("Start with a cancelled context returned no error")
	}
	if source.calls != 0 {
		t.Fatalf("Start read the source %d times after cancellation", source.calls)
	}
	if got := host.State(); got != HostFailed {
		t.Fatalf("state = %s, want %s", got, HostFailed)
	}
}

// TestHostCloseIsIdempotent is the property that keeps teardown safe: the action
// handler and the shutdown path both call Close, and running shutdown twice is how
// a child process gets killed twice.
func TestHostCloseIsIdempotent(t *testing.T) {
	var runs int
	host := NewHost("/w", HostOptions{
		Source: &fakeSource{files: []string{"a.txt"}},
		CloseWork: func(context.Context) error {
			runs++
			return nil
		},
	})
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := host.Close(context.Background()); err != nil {
			t.Fatalf("Close %d: %v", i, err)
		}
	}
	if runs != 1 {
		t.Fatalf("CloseWork ran %d times, want 1", runs)
	}
	if got := host.State(); got != HostClosed {
		t.Fatalf("state = %s, want %s", got, HostClosed)
	}
}

// TestHostCloseBoundsAWedgedWorker is the reason CloseTimeout exists: a language
// server that will not die must not be able to hold the editor open. Close reports
// ErrCloseTimeout and still marks the host closed.
// TestHostCloseCancelsTheWorkerIsTheCommonCase: a worker that respects its context
// returns immediately, and Close reports that cancellation rather than a timeout.
// Pinned separately from the timeout test below, because a worker honouring the
// shutdown signal is the *expected* outcome, not a failure.
func TestHostCloseCancelsAWorkerThatRespectsItsContext(t *testing.T) {
	host := NewHost("/w", HostOptions{
		Source: &fakeSource{files: []string{"a.txt"}},
		CloseWork: func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(5 * time.Second):
				t.Error("CloseWork was never cancelled")
				return nil
			}
		},
	})
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	start := time.Now()
	err := host.Close(context.Background())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Close error = %v, want context.Canceled from the cancelled worker", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Close took %s; a cooperative worker should not make us wait", elapsed)
	}
	if got := host.State(); got != HostClosed {
		t.Fatalf("state = %s, want %s", got, HostClosed)
	}
}

// TestHostCloseBoundsAWedgedWorker covers the case the timeout exists for: a worker
// that ignores its context entirely (a child process that will not die). Close waits
// CloseTimeout, reports ErrCloseTimeout, and still marks the host closed.
func TestHostCloseBoundsAWedgedWorker(t *testing.T) {
	host := NewHost("/w", HostOptions{
		Source: &fakeSource{files: []string{"a.txt"}},
		// Deliberately ignores ctx: this is the wedged-worker case.
		CloseWork: func(context.Context) error {
			time.Sleep(CloseTimeout + 2*time.Second)
			return nil
		},
	})
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	start := time.Now()
	err := host.Close(context.Background())
	elapsed := time.Since(start)

	if !errors.Is(err, ErrCloseTimeout) {
		t.Fatalf("Close error = %v, want ErrCloseTimeout", err)
	}
	// The bound must actually have been applied: returning early would mean the
	// timeout is decorative, and running to completion would mean it is absent.
	if elapsed < CloseTimeout {
		t.Fatalf("Close returned after %s, before the %s bound", elapsed, CloseTimeout)
	}
	if elapsed > CloseTimeout+2*time.Second {
		t.Fatalf("Close took %s, want it bounded by %s", elapsed, CloseTimeout)
	}
	if got := host.State(); got != HostClosed {
		t.Fatalf("state after a timeout = %s, want %s (a wedged child must not hold the editor)", got, HostClosed)
	}
	// A timeout is a real failure, so it is remembered rather than swallowed.
	if !errors.Is(host.Err(), ErrCloseTimeout) {
		t.Fatalf("Err() = %v, want ErrCloseTimeout", host.Err())
	}
}

// TestHostCloseKeepsACallersDeadline is the inverse of the bound above: a caller
// that already set a tighter deadline keeps it, so Close does not silently widen it
// to 3s.
func TestHostCloseKeepsACallersDeadline(t *testing.T) {
	host := NewHost("/w", HostOptions{
		Source: &fakeSource{files: []string{"a.txt"}},
		CloseWork: func(context.Context) error {
			time.Sleep(CloseTimeout + 2*time.Second)
			return nil
		},
	})
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := host.Close(ctx); !errors.Is(err, ErrCloseTimeout) {
		t.Fatalf("Close error = %v, want ErrCloseTimeout", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Close took %s, want it to honour the caller's 50ms deadline", elapsed)
	}
}

// TestHostCloseStopsTheSessionContext is what a G3 poller will rely on: closing the
// host cancels the context its work was started with.
func TestHostCloseStopsTheSessionContext(t *testing.T) {
	seen := make(chan struct{})
	host := NewHost("/w", HostOptions{
		Source: &fakeSource{files: []string{"a.txt"}},
		CloseWork: func(ctx context.Context) error {
			// Record that the context Close handed us is already cancelled.
			if ctx.Err() == nil {
				close(seen)
			}
			return nil
		},
	})
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := host.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case <-seen:
		t.Fatal("CloseWork saw a live context; Close did not cancel the session")
	default:
	}
}

// TestHostRefreshSwapsTheTreeAndRefusesWhenNotReady covers the reload hook: a
// successful refresh replaces the file set, a failed one keeps the old tree (a
// transient error must not blank the window), and a non-Ready host refuses.
func TestHostRefreshSwapsTheTreeAndRefusesWhenNotReady(t *testing.T) {
	source := &fakeSource{files: []string{"a.txt"}}
	host := NewHost("/w", HostOptions{Source: source})

	// Not started yet.
	if err := host.Refresh(context.Background()); err == nil {
		t.Fatal("Refresh on an unstarted host returned no error")
	}

	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	source.files = []string{"a.txt", "b/c.txt"}
	if err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if got := len(host.Tree().Nodes()); got != 3 {
		t.Fatalf("after refresh nodes = %d, want 3 (a.txt + b + c.txt)", got)
	}

	source.err = fmt.Errorf("transient")
	if err := host.Refresh(context.Background()); err == nil {
		t.Fatal("a failed Refresh returned no error")
	}
	if got := len(host.Tree().Nodes()); got != 3 {
		t.Fatalf("a failed Refresh changed the tree to %d nodes, want it kept at 3", got)
	}
	if err := host.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := host.Refresh(context.Background()); err == nil {
		t.Fatal("Refresh after Close returned no error")
	}
}

// TestHostIsConcurrencySafe runs the renderer's read path against the lifecycle
// owner's writes. The point is the race detector: Frame/State/Tree are called from
// a goroutine while Start and Close run on another.
func TestHostIsConcurrencySafe(t *testing.T) {
	host := NewHost("/w", HostOptions{Source: &fakeSource{files: []string{"a/b.txt"}}})
	var wg sync.WaitGroup
	stop := make(chan struct{})

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = host.State()
			_ = host.Project()
			_ = host.Tree().Nodes()
			_ = host.Err()
			_ = host.Root()
		}
	}()

	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if err := host.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	close(stop)
	wg.Wait()

	// After Close the accessors stay callable and report the terminal state.
	if got := host.State(); got != HostClosed {
		t.Fatalf("state = %s, want %s", got, HostClosed)
	}
}

// TestHostNilSafety keeps a nil facade from panicking: adapters hold a Host in a
// field that may legitimately be nil before the first project opens.
func TestHostNilSafety(t *testing.T) {
	var host *Host
	if err := host.Start(context.Background()); err == nil {
		t.Fatal("nil Start returned no error")
	}
	if err := host.Close(context.Background()); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
	if got := host.State(); got != HostClosed {
		t.Fatalf("nil State = %s, want %s", got, HostClosed)
	}
	if got := host.Root(); got != "" {
		t.Fatalf("nil Root = %q", got)
	}
	if got := host.Project(); got.Name != "" || got.Root != "" {
		t.Fatalf("nil Project = %+v", got)
	}
	if got := host.Tree().Nodes(); len(got) != 0 {
		t.Fatalf("nil Tree produced %v", got)
	}
	if err := host.Refresh(context.Background()); err == nil {
		t.Fatal("nil Refresh returned no error")
	}
}

// TestHostWalksTheRealDisk is the one test that does not use a fake: it proves the
// default source is wired to project.Files, so G2 is not "a facade over nothing".
func TestHostWalksTheRealDisk(t *testing.T) {
	root := t.TempDir()
	write := func(relative string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	write("src/main/java/App.java")
	write("pom.xml")
	write("target/classes/App.class") // must be skipped

	host := NewHost(root, HostOptions{})
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	paths := make(map[string]bool)
	for _, node := range host.Tree().Nodes() {
		paths[node.Path] = true
	}
	if !paths["pom.xml"] || !paths["src/main/java/App.java"] {
		t.Fatalf("tree missing real files: %v", paths)
	}
	if paths["target"] {
		t.Fatal("the walk did not skip target/")
	}
}

// TestHostStateSpellingIsStable pins the phase strings, because both adapters show
// them and a rename is a breaking change.
func TestHostStateSpellingIsStable(t *testing.T) {
	cases := map[HostState]string{
		HostOpening: "opening",
		HostReady:   "ready",
		HostClosing: "closing",
		HostClosed:  "closed",
		HostFailed:  "failed",
	}
	for state, want := range cases {
		if got := state.String(); got != want {
			t.Errorf("HostState(%d) = %q, want %q", int(state), got, want)
		}
	}
	if got := HostState(99).String(); got != "unknown" {
		t.Errorf("unknown state = %q, want unknown", got)
	}
	// The zero value must be Opening, not something that never happened.
	var zero HostState
	if zero != HostOpening {
		t.Fatalf("zero HostState = %d, want HostOpening", int(zero))
	}
}

// TestHostStartCancelsTheWalkOnClose covers the race the session context exists
// for: Start is walking, Close arrives, and the walk must stop rather than finish
// into a host that is already closing.
func TestHostStartCancelsTheWalkOnClose(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	source := &blockingSource{started: started, release: release}
	host := NewHost("/w", HostOptions{Source: source})

	errs := make(chan error, 1)
	go func() { errs <- host.Start(context.Background()) }()

	<-started
	if err := host.Close(context.Background()); err != nil {
		t.Fatalf("Close during Start: %v", err)
	}
	close(release)

	select {
	case err := <-errs:
		// Either the cancellation surfaced, or the walk finished and Close's state
		// won. What must not happen is a panic or a host stuck in Opening.
		_ = err
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after Close cancelled the walk")
	}
	if got := host.State(); got != HostClosed {
		t.Fatalf("state = %s, want %s", got, HostClosed)
	}
}

// blockingSource stands in for a slow disk walk.
type blockingSource struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *blockingSource) List(ctx context.Context) ([]string, error) {
	s.once.Do(func() { close(s.started) })
	select {
	case <-s.release:
		return []string{"a.txt"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// TestHostCloseIsSafeUnderConcurrentCallers is the shutdown race ADR-0015 §6
// warns about: Close is reached from two paths at once (the action handler and
// the teardown). Before closeMu, both callers saw "not closed", both ran the
// shutdown work, and both closed the same done channel -- a panic at exit.
func TestHostCloseIsSafeUnderConcurrentCallers(t *testing.T) {
	var runs atomic.Int32
	host := NewHost("/w", HostOptions{
		Source: &fakeSource{files: []string{"a.txt"}},
		CloseWork: func(context.Context) error {
			runs.Add(1)
			time.Sleep(20 * time.Millisecond)
			return nil
		},
	})
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	var callers sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		callers.Add(1)
		go func(index int) {
			defer callers.Done()
			errs[index] = host.Close(context.Background())
		}(i)
	}
	callers.Wait()

	if got := runs.Load(); got != 1 {
		t.Fatalf("CloseWork ran %d times under concurrent Close, want 1", got)
	}
	for index, err := range errs {
		if err != nil {
			t.Fatalf("Close caller %d returned %v, want nil", index, err)
		}
	}
	if got := host.State(); got != HostClosed {
		t.Fatalf("state = %s, want %s", got, HostClosed)
	}
}

// TestHostServesFramesWhileClosing pins the other half of the shutdown contract:
// a renderer mid-paint during Close must read the last snapshot, not a half-torn
// one, and must not race the close work.
func TestHostServesFramesWhileClosing(t *testing.T) {
	host := NewHost("/w", HostOptions{
		Source: &fakeSource{files: []string{"a.txt", "b.txt"}},
		CloseWork: func(context.Context) error {
			time.Sleep(20 * time.Millisecond)
			return nil
		},
	})
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	stop := make(chan struct{})
	var readers sync.WaitGroup
	readers.Add(1)
	go func() {
		defer readers.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = host.Tree()
				_ = host.Project()
				_ = host.Document()
				_ = host.State()
			}
		}
	}()

	if err := host.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	close(stop)
	readers.Wait()

	if got := host.State(); got != HostClosed {
		t.Fatalf("state = %s, want %s", got, HostClosed)
	}
	// The snapshot is still readable after the close: a frame in flight is legal.
	if got := host.Tree().Root(); got == "" {
		t.Fatalf("tree root emptied after Close; a closing host must keep its last snapshot")
	}
}
