package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.lsp.dev/protocol"

	"gide/internal/core/project"
	core "gide/internal/editor-core"
	"gide/internal/lsp"
	"gide/internal/viewmodel"
)

// ErrCloseTimeout is returned by Close when a resource did not finish shutting
// down inside CloseTimeout (ADR-0015 §6). Exiting must not hang on a wedged
// language server, so Close gives up and reports instead of blocking forever.
var ErrCloseTimeout = errors.New("session close timed out")

// CloseTimeout bounds the whole Close sequence. Three seconds is the budget the
// proposal named; it is a bound on *waiting*, not on the work itself.
const CloseTimeout = 3 * time.Second

// HostState is the session's lifecycle phase. The zero value is HostOpening, so a
// Host that was constructed but never started reports "opening" rather than a
// phase that never happened.
type HostState int

const (
	// HostOpening is the phase before Start has run.
	HostOpening HostState = iota
	// HostReady means Start returned and the session is serving frames.
	HostReady
	// HostClosing means Close has begun; Frame still returns the last snapshot so
	// a renderer mid-paint does not see a half-torn-down session.
	HostClosing
	// HostClosed is terminal: Close has returned.
	HostClosed
	// HostFailed means Start failed. The error is in Start's return value; the
	// state exists so a caller polling State() can tell "not yet" from "broken".
	HostFailed
)

// String is the spelling a status line or a log uses. The wording is contract:
// both adapters show it, so a rename is a breaking change (ADR-0012 §4).
func (s HostState) String() string {
	switch s {
	case HostOpening:
		return "opening"
	case HostReady:
		return "ready"
	case HostClosing:
		return "closing"
	case HostClosed:
		return "closed"
	case HostFailed:
		return "failed"
	}
	return "unknown"
}

// Host is the session facade (ADR-0015 §3). It owns a project's file set and its
// lifecycle, and it produces the read-only snapshot a renderer draws.
//
// G2 scope, deliberately narrow: the file set and the lifecycle. Document I/O,
// Window and diagnostics stay in the adapters until G3 — putting them here now
// would mean moving code that only the TUI exercises, which is exactly the
// "change internal/ui in G2" the proposal forbids.
//
// A Host is safe for concurrent use: the renderer goroutine calls Frame(), the
// lifecycle owner calls Start/Close, and a poller may call Refresh.
type Host struct {
	mu sync.RWMutex
	// closeMu serialises the whole Close sequence. Without it two concurrent
	// callers both saw "not closed", both ran the shutdown work, and both closed
	// the same done channel -- a panic at the one moment the process is exiting.
	// Close is a shutdown path, so blocking the second caller is the right trade.
	closeMu sync.Mutex

	state   HostState
	root    string
	tree    FileTree
	err     error
	started time.Time

	// source supplies the file set. Swapped in tests; production uses the disk.
	source project.Source
	// buffer is the single open document (G3). It starts empty and is driven by
	// OpenDocument/SaveDocument; the TUI injects it into its editor component so
	// the widget and the session share one text.
	buffer *Buffer
	// revision increments whenever the file set is replaced, so a renderer that
	// projects Tree into rows can cache the result and rebuild only on change.
	revision uint64
	// theme is the palette selection both adapters share (G1b's neutral type).
	// The Host owns it because Frame is one snapshot: an adapter writes it, the
	// core echoes it back, and a second adapter would see the same choice.
	theme viewmodel.Theme
	// viewport is the accepted scroll/selection position of the open buffer. The
	// adapter writes (only it knows how many rows fit), the Host clamps against
	// the buffer's real total and echoes, which is the ownership ADR-0015 fixed.
	viewport viewmodel.Viewport
	// closeFn runs the shutdown work Close waits for. Empty in G2 because there is
	// nothing to shut down yet; G3 fills it in (didClose, LSP process, WaitGroup).
	closeFn func(context.Context) error
	// git polls the working-tree status for both adapters (G6). Nil when the
	// project is not a repository or the git module is off; every read path then
	// reports the zero GitStatus, which is the honest "nothing known yet".
	git         *GitPoller
	gitInterval time.Duration
	// lsp polls the language server's diagnostics for both adapters (G7). Nil
	// when the Java module is off; every read path then reports the zero
	// diagnostics and the LSPOff state, which is the honest "nothing known yet".
	lsp        *LSPPoller
	lspStarted bool

	// cancel stops anything started with the session's own context.
	cancel context.CancelFunc
	// sessionCtx is the context work handed to Close. It is derived from Start's
	// context with WithoutCancel, so it outlives the caller's shutdown signal and
	// Close can cancel exactly what Start started.
	sessionCtx context.Context
	// done is closed when shutdown work finishes, so Close can wait with a bound.
	done chan struct{}
}

// HostOptions configures a Host. Zero value means "walk the disk".
type HostOptions struct {
	// Source overrides the file-set source. Nil means project.NewLocalSource(root).
	Source project.Source
	// Files overrides document I/O. Nil means local disk; remote mode injects its
	// file proxy so OpenDocument/SaveDocument go through the remote server.
	Files core.FileAccess
	// Git is the working-tree status source (G6). Nil means the project is not a
	// repository (or the git module is off): the Host then reports the zero
	// GitStatus everywhere and never polls. An adapter that wants git passes the
	// service the TUI also uses, so one poller serves both front ends.
	Git GitStatusSource
	// GitInterval overrides the status poll interval. Zero means
	// DefaultGitPollInterval.
	GitInterval time.Duration
	// GitRepoPath overrides the directory the status poller reads. Empty means
	// the Host root; an adapter whose service watches a different path (the TUI's
	// git service can point at a worktree or a remote mirror) says so here, so
	// there is exactly one entry point that can hand the poller a service.
	GitRepoPath string
	// LSP is the diagnostics source (G7). Nil means the Java module is off: the
	// Host then reports the zero diagnostics everywhere, the LSPOff state, and
	// never polls. An adapter that wants LSP diagnostics passes the server the
	// TUI also drives, so one poller serves both front ends. The concrete value
	// must satisfy Activator; the TUI's LanguageServer does structurally.
	LSP Activator
	// LSPDocuments optionally reuses a Documents the adapter already built (the
	// TUI shares it with navigation requests). Nil means the Host creates one
	// bound to LSP.
	LSPDocuments *Documents
	// LSPRevisions optionally reuses a Revisions the adapter already holds (the
	// TUI's navigation staleness reads the same counter). Nil means the Host
	// creates one.
	LSPRevisions *Revisions
	// CloseWork runs during Close, before the timeout is applied. It is where G3
	// hangs didClose / process shutdown / WaitGroup waits.
	CloseWork func(context.Context) error
}

// NewHost builds a Host for root without starting it. Start does the work, so a
// caller can construct the whole wiring before the event loop runs.
//
// An empty root is legal: it yields an empty tree and a Ready host, which is what
// "gide with no project open" looks like. A root that cannot be read is *not* an
// error here — Start reports it, because construction should not fail on I/O.
func NewHost(root string, options HostOptions) *Host {
	repoPath := root
	if options.GitRepoPath != "" {
		repoPath = options.GitRepoPath
	}
	return &Host{
		state:       HostOpening,
		root:        root,
		source:      options.Source,
		closeFn:     options.CloseWork,
		git:         NewGitPoller(options.Git, repoPath),
		gitInterval: options.GitInterval,
		lsp:         NewLSPPoller(options.LSP, options.LSPDocuments, options.LSPRevisions, root),
		done:        make(chan struct{}),
		buffer:      NewBuffer(options.Files),
	}
}

// Start reads the project file set and moves the host to Ready.
//
// A walk failure is recorded and reported, but it does not leave the host unusable:
// the session still serves an empty tree and the error, so the UI can show "no
// files" plus the reason instead of dying. That is the same tolerance
// project.Files already has for a non-directory root.
func (h *Host) Start(ctx context.Context) error {
	if h == nil {
		return errors.New("session: nil host")
	}
	h.mu.Lock()
	if h.state != HostOpening {
		state, err := h.state, h.err
		h.mu.Unlock()
		return fmt.Errorf("session: Start called in state %s: %w", state, err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		h.state = HostFailed
		h.err = ctxErr
		h.mu.Unlock()
		return ctxErr
	}
	// The session's own context: Close cancels it, which stops a walk that is still
	// running while shutdown begins.
	sessionCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	h.cancel = cancel
	h.sessionCtx = sessionCtx
	h.mu.Unlock()

	source := h.source
	if source == nil {
		source = project.NewLocalSource(h.root)
	}
	files, err := source.List(sessionCtx)

	h.mu.Lock()
	h.err = err
	h.started = time.Now()
	if err != nil {
		// Cancellation during shutdown is not a failure worth keeping: the state is
		// Closing/Closed by then, and the error would outlive the session.
		if errors.Is(err, context.Canceled) && h.state != HostOpening {
			h.mu.Unlock()
			cancel()
			return err
		}
		h.state = HostFailed
		h.tree = BuildTree(h.root, nil)
		h.revision++
		h.mu.Unlock()
		cancel()
		return err
	}
	h.tree = BuildTree(h.root, files)
	h.revision++
	if h.state == HostOpening {
		h.state = HostReady
	}
	git, gitInterval := h.git, h.gitInterval
	lspPoller, startLSP := h.lsp, !h.lspStarted
	h.lspStarted = true
	h.mu.Unlock()
	// The git poller gets the session context, so Close cancels it; the first
	// RefreshGit runs here so the first frame after Start already has facts.
	//
	// The poller is inert without a source, so a non-repository project starts no
	// goroutine at all (the goroutine discipline: every goroutine has an exit path,
	// and this one never exists).
	if git != nil {
		git.StartGit(sessionCtx, gitInterval)
	}
	// Same discipline for the diagnostics poller (G7): inert without an activator,
	// so a project with the Java module off starts no goroutine.
	if startLSP {
		lspPoller.StartLSP(sessionCtx, PollInterval)
	}
	return nil
}

// Close runs the shutdown work once and moves the host to Closed.
//
// It is idempotent: a second Close returns the first one's outcome without running
// the work again, because "close" is often called from two places (the action
// handler and the teardown path) and running shutdown twice is how a process gets
// killed twice.
//
// The work runs under a CloseTimeout bound. On timeout Close reports
// ErrCloseTimeout and still marks the host closed — a wedged child process must not
// be able to hold the editor open.
func (h *Host) Close(ctx context.Context) error {
	if h == nil {
		return nil
	}
	h.closeMu.Lock()
	defer h.closeMu.Unlock()
	h.mu.Lock()
	if h.state == HostClosed {
		err := h.err
		h.mu.Unlock()
		return err
	}
	h.state = HostClosing
	cancel, work, done, sessionCtx := h.cancel, h.closeFn, h.done, h.sessionCtx
	h.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	var err error
	if work != nil {
		// The work is handed the *session* context, cancelled just above, so a worker
		// that respects ctx sees the shutdown immediately. Close's own ctx only bounds
		// how long we wait.
		err = h.runWork(ctx, sessionCtx, work, done)
	} else {
		// Nothing to run: close the done channel so a waiter is not left blocked.
		close(done)
	}

	h.mu.Lock()
	h.state = HostClosed
	// A worker that ignored cancellation keeps running after Close returns; the
	// bound is what stops it from living forever, and ErrCloseTimeout is how the
	// caller learns that happened rather than assuming a clean shutdown.
	if errors.Is(err, ErrCloseTimeout) {
		h.err = err
	}
	h.mu.Unlock()
	return err
}

// runWork applies the CloseTimeout bound and makes sure it actually bounds
// something.
//
// Two contexts have distinct jobs, and conflating them was a real bug: bound is the
// caller's deadline (how long Close waits), session is the shutdown signal handed
// to the worker. On timeout the worker's context is *also* cancelled, because a
// bound that only stops waiting leaks the goroutine it gave up on.
func (h *Host) runWork(bound, session context.Context, work func(context.Context) error, done chan struct{}) error {
	waitCtx := bound
	timed := false
	if _, hasDeadline := bound.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(bound, CloseTimeout)
		defer cancel()
		timed = true
	}
	if session == nil {
		// Start never ran, so there is no session context to cancel; the caller's
		// context is the only signal available.
		session = bound
	}
	// The worker gets its own cancellable context derived from the session one, so
	// giving up on it does not disturb anything else that shares the session.
	workCtx, stopWork := context.WithCancel(session)
	defer stopWork()

	errCh := make(chan error, 1)
	go func() {
		errCh <- work(workCtx)
		close(done)
	}()
	select {
	case err := <-errCh:
		return err
	case <-waitCtx.Done():
		if timed {
			stopWork()
		}
		return fmt.Errorf("%w after %s", ErrCloseTimeout, CloseTimeout)
	}
}

// GitIntervalOr returns the configured git poll interval, or fallback when none
// was set. It is a Host method because the fallback belongs to the session, not
// to whichever adapter happens to call Start.
func (h *Host) GitIntervalOr(fallback time.Duration) time.Duration {
	if h == nil {
		return fallback
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.gitInterval <= 0 {
		return fallback
	}
	return h.gitInterval
}

// State reports the lifecycle phase. It never blocks on I/O.
func (h *Host) State() HostState {
	if h == nil {
		return HostClosed
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.state
}

// Root reports the project root.
func (h *Host) Root() string {
	if h == nil {
		return ""
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.root
}

// Project is the renderer-facing project identity: the tree header name plus the
// absolute root. viewmodel.Project is a contract type, so both adapters read the
// same shape.
func (h *Host) Project() viewmodel.Project {
	root := h.Root()
	return viewmodel.Project{Name: RootName(root), Root: absRoot(root)}
}

// Err reports the failure Start hit, if any. A nil error with a Ready host is the
// normal case.
func (h *Host) Err() error {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.err
}

// Tree is the current file-set projection. Collapse state is *not* in here: it is
// per-window UI state, so callers pass it to FileTree.View.
func (h *Host) Tree() FileTree {
	if h == nil {
		return FileTree{}
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.tree
}

// Revision counts file-set replacements. A renderer caches its projected tree
// rows and rebuilds only when this value changes; the file list itself is not
// safe to compare cheaply.
func (h *Host) Revision() uint64 {
	if h == nil {
		return 0
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.revision
}

// Theme is the shared palette selection. The zero value means "the default
// built-in theme", which is what an adapter that has no config yet reports.
func (h *Host) Theme() viewmodel.Theme {
	if h == nil {
		return viewmodel.Theme{}
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.theme
}

// SetTheme records the adapter's palette choice and returns what the session
// accepted. The value is the neutral contract type, so a TUI/GUI switch cannot
// leak tcell colours through the session.
func (h *Host) SetTheme(theme viewmodel.Theme) viewmodel.Theme {
	if h == nil {
		return viewmodel.Theme{}
	}
	h.mu.Lock()
	h.theme = theme
	h.mu.Unlock()
	return theme
}

// Viewport is the accepted scroll/selection position. It is empty until the
// adapter writes one, which is the honest state for "nothing has been measured".
func (h *Host) Viewport() viewmodel.Viewport {
	if h == nil {
		return viewmodel.Viewport{}
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.viewport
}

// SetViewport clamps the adapter's position against the open buffer and returns
// the accepted value. When no document is open the position is zeroed but the row
// count is kept: Rows is a measurement the adapter owns, not scroll state.
func (h *Host) SetViewport(v viewmodel.Viewport) viewmodel.Viewport {
	if h == nil {
		return viewmodel.Viewport{}
	}
	total := 0
	if h.buffer != nil {
		total = h.buffer.Total()
	}
	if total == 0 {
		v = viewmodel.Viewport{Rows: v.Rows}
	} else {
		v = v.Clamp(total)
	}
	h.mu.Lock()
	h.viewport = v
	h.mu.Unlock()
	return v
}

// Refresh re-reads the file set. It is the hook a filesystem watcher or a
// "reload project" action calls; a no-op error result leaves the old tree in place
// rather than blanking the window on a transient failure.
func (h *Host) Refresh(ctx context.Context) error {
	if h == nil {
		return errors.New("session: nil host")
	}
	h.mu.RLock()
	state := h.state
	h.mu.RUnlock()
	if state != HostReady {
		return fmt.Errorf("session: Refresh in state %s", state)
	}
	root := h.Root()
	source := h.source
	if source == nil {
		source = project.NewLocalSource(root)
	}
	files, err := source.List(ctx)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.tree = BuildTree(root, files)
	h.revision++
	h.mu.Unlock()
	return nil
}

// Buffer is the open document. The TUI injects it into its editor component
// (ADR-0015 G3) so the widget is a view of this text rather than a second copy;
// the GUI reaches the same document through OpenDocument/Window.
func (h *Host) Buffer() *Buffer {
	if h == nil {
		return nil
	}
	return h.buffer
}

// OpenDocument reads path into the session buffer and reports its identity. It
// is the G3 replacement for the adapter doing the read itself.
//
// The path is compared in cleaned form because the TUI hands out the path from a
// tree row (slash-separated) while the component may hold a native one.
func (h *Host) OpenDocument(ctx context.Context, path string) (viewmodel.DocumentRef, error) {
	if h == nil || h.buffer == nil {
		return viewmodel.DocumentRef{}, errors.New("session: nil host")
	}
	return h.buffer.Open(ctx, path)
}

// SaveDocument writes the open document. A non-empty path must be the open one;
// the session has one document, so "save as" is not silently accepted as a
// second buffer. The check lives here so both adapters get the same answer.
func (h *Host) SaveDocument(ctx context.Context, path string) error {
	if h == nil || h.buffer == nil {
		return errors.New("session: nil host")
	}
	if path != "" && !samePath(h.buffer.Path(), path) {
		return fmt.Errorf("session: %s is not the open document", path)
	}
	return h.buffer.Save(ctx)
}

// CloseDocument forgets the document without saving it. An empty path closes
// whatever is open, which is what the TUI's close-editor action needs.
func (h *Host) CloseDocument(ctx context.Context, path string) error {
	if h == nil || h.buffer == nil {
		return errors.New("session: nil host")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if path != "" && !samePath(h.buffer.Path(), path) {
		return fmt.Errorf("session: %s is not the open document", path)
	}
	h.buffer.Reset()
	return nil
}

// SetDocumentText is the renderer -> session direction: the widget changed, so
// the shared text changes with it. A renderer that forgets this call would let
// the next Save persist stale text, which is why the TUI component calls it from
// its single change path.
func (h *Host) SetDocumentText(text string) bool {
	if h == nil || h.buffer == nil {
		return false
	}
	return h.buffer.SetText(text)
}

// ApplyEdit applies one range replacement to the open document (ADR-0019 G9).
// It is the GUI's write path: the adapter knows the caret and the key it got,
// never the whole buffer, so it sends an edit instead of a new text snapshot.
func (h *Host) ApplyEdit(edit viewmodel.TextEdit) (bool, error) {
	if h == nil || h.buffer == nil {
		return false, errors.New("session: nil host")
	}
	return h.buffer.ApplyEdit(edit)
}

// Window projects the open document into [first, first+rows). A path that is not
// the open document yields the zero Document: a stale window must never paint.
func (h *Host) Window(path string, first, rows int) viewmodel.Document {
	if h == nil || h.buffer == nil {
		return viewmodel.Document{}
	}
	if path != "" && !samePath(h.buffer.Path(), path) {
		return viewmodel.Document{}
	}
	return h.buffer.Window(first, rows)
}

// Document is the open document's identity, the value an adapter publishes or
// compares without asking for text.
func (h *Host) Document() viewmodel.DocumentRef {
	if h == nil || h.buffer == nil {
		return viewmodel.DocumentRef{}
	}
	return h.buffer.Ref()
}

// Diagnostics projects one server batch for the open document (P2). A batch that
// belongs to another document is still projected (with that document's path), so
// a renderer showing markers for a file it is not editing does not lose them.
func (h *Host) Diagnostics(uri protocol.DocumentURI, diagnostics []protocol.Diagnostic) []viewmodel.Diagnostic {
	text := ""
	if h != nil && h.buffer != nil && samePath(h.buffer.Path(), uri.Filename()) {
		text = h.buffer.Text()
	}
	return ViewDiagnostics(h.Root(), uri, diagnostics, text)
}

// GitStatus is the newest working-tree snapshot. The zero value is returned when
// no git source was configured or no poll has succeeded yet; it is the honest
// "nothing known yet", not an error.
func (h *Host) GitStatus() viewmodel.GitStatus {
	if h == nil {
		return viewmodel.GitStatus{}
	}
	return h.git.GitStatus()
}

// GitRevision counts successful status polls. Adapters cache their projected
// rows and rebuild only when this changes, mirroring Revision for the file set.
func (h *Host) GitRevision() uint64 {
	if h == nil {
		return 0
	}
	return h.git.GitStatusRevision()
}

// GitErr is the last status failure, nil after a successful poll.
func (h *Host) GitErr() error {
	if h == nil {
		return nil
	}
	return h.git.GitErr()
}

// GitChanged is closed once per successful poll that changed the snapshot.
func (h *Host) GitChanged() <-chan struct{} {
	if h == nil {
		return nil
	}
	return h.git.GitChanged()
}

// RefreshGit reads the status once. It is the hook an operation uses to pull the
// new facts in right after a commit/push/pull, and what a "reload git state"
// action calls. A failed read keeps the previous snapshot.
func (h *Host) RefreshGit(ctx context.Context) error {
	if h == nil {
		return nil
	}
	return h.git.RefreshGit(ctx)
}

// StartGitPoller starts the status poll loop on an adapter-owned context. Start
// already starts it for a Host that was started through Start; this is the entry
// point for an adapter that owns its own event loop (the TUI) and never calls
// Start. It returns an error only when the host is nil or already closed.
func (h *Host) StartGitPoller(ctx context.Context) error {
	if h == nil {
		return errors.New("session: nil host")
	}
	h.mu.RLock()
	state, git, interval := h.state, h.git, h.gitInterval
	h.mu.RUnlock()
	if state == HostClosed || state == HostClosing {
		return fmt.Errorf("session: StartGitPoller in state %s", state)
	}
	if git == nil {
		return nil
	}
	git.StartGit(ctx, interval)
	return nil
}

// StartLSPPoller starts the diagnostics poll loop on an adapter-owned context.
// Start already starts it for a Host that was started through Start; this is the
// entry point for an adapter that owns its own event loop (the TUI) and never
// calls Start. It is idempotent: a second call is a no-op, because "start the
// poller" is often wired from two places (Run and a module toggle) and two
// loops would poll the same server at the same rate twice.
//
// It returns an error only when the host is nil or already closed. With no LSP
// configured it is a no-op (the Java-off case), mirroring StartGitPoller.
func (h *Host) StartLSPPoller(ctx context.Context) error {
	if h == nil {
		return errors.New("session: nil host")
	}
	h.mu.Lock()
	if h.state == HostClosed || h.state == HostClosing {
		state := h.state
		h.mu.Unlock()
		return fmt.Errorf("session: StartLSPPoller in state %s", state)
	}
	if h.lspStarted || h.lsp == nil || h.lsp.activator == nil {
		h.lspStarted = true
		h.mu.Unlock()
		return nil
	}
	h.lspStarted = true
	lsp := h.lsp
	h.mu.Unlock()
	lsp.StartLSP(ctx, PollInterval)
	return nil
}

// LSPDiagnostics is the newest accepted batch, projected for renderers (the
// GUI's Frame.Diagnostics). It is empty when no LSP is configured or no batch
// has been accepted yet — the honest "nothing known yet", not an error.
func (h *Host) LSPDiagnostics() []viewmodel.Diagnostic {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	lsp := h.lsp
	h.mu.RUnlock()
	return lsp.Diagnostics()
}

// LSPDiagnosticsRevision counts accepted batches. A renderer caches its
// projected markers and rebuilds only when this changes; the batch itself is
// not safe to compare cheaply.
func (h *Host) LSPDiagnosticsRevision() uint64 {
	if h == nil {
		return 0
	}
	h.mu.RLock()
	lsp := h.lsp
	h.mu.RUnlock()
	if lsp == nil {
		return 0
	}
	return lsp.DiagnosticsRevision()
}

// LSPDiagnosticsChanged is closed once per accepted batch, the level signal an
// adapter's event mirror watches (the same pattern as GitChanged).
func (h *Host) LSPDiagnosticsChanged() <-chan struct{} {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	lsp := h.lsp
	h.mu.RUnlock()
	return lsp.DiagnosticsChanged()
}

// LSPState is the coarse renderer-facing language-server phase (off / activating
// / ready / failed). It is the value a renderer branches on; the fine-grained
// progress text is ActivationLabel(LSPActivationState()).
func (h *Host) LSPState() viewmodel.LSPState {
	if h == nil || h.lsp == nil || h.lsp.activator == nil {
		return viewmodel.LSPOff
	}
	switch h.lsp.LSPState() {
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

// LSPActivationState is the fine-grained activation state, spelled for status
// bars via ActivationLabel. Adapters that show "Importing workspace" use this;
// renderers that only branch use LSPState.
func (h *Host) LSPActivationState() lsp.ActivationState {
	if h == nil || h.lsp == nil {
		return lsp.NotChecked
	}
	return h.lsp.LSPState()
}

// LSPLabel is the one spelling of the language-server phase a status bar shows,
// shared by both adapters (ADR-0017 G8a). With an activator it is the fine
// ActivationLabel ("Importing workspace", "Failed", ...); without one -- a
// project with the Java module off -- it is the shared "Java off" wording. The
// coarse phase to branch on is LSPState; this is the text to display.
func (h *Host) LSPLabel() string {
	if h == nil || h.lsp == nil || h.lsp.activator == nil {
		return "Java off"
	}
	return ActivationLabel(h.lsp.LSPState())
}

// LSPChanged is closed once per observed activation-state change. An adapter's
// event mirror watches it to repaint the status label (the TUI after G7b).
func (h *Host) LSPChanged() <-chan struct{} {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	lsp := h.lsp
	h.mu.RUnlock()
	return lsp.LSPChanged()
}

// SetCurrentDocument tells the session which document the adapter shows now, so
// the diagnostics poller can judge staleness against it (ADR-0016: the adapter
// pushes, the core never reaches into the editor). The adapter calls it from its
// UI thread on every edit and document switch.
func (h *Host) SetCurrentDocument(path, text string) {
	if h == nil {
		return
	}
	h.mu.RLock()
	lsp := h.lsp
	h.mu.RUnlock()
	lsp.SetCurrentDocument(path, text)
}

// LSPRevisions exposes the shared revision counter and diagnostic cache, so an
// adapter that reads the raw batch (the TUI's build+LSP merge) reads the same
// cache the poller writes.
func (h *Host) LSPRevisions() *Revisions {
	if h == nil || h.lsp == nil {
		return nil
	}
	return h.lsp.revisions
}

// samePath compares two paths the way the adapters do: cleaned, case-folded on
// Windows, native separators.
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// absRoot resolves the root for display. An empty root stays empty, because
// viewmodel.Project uses "" for "nothing open" and "." would be a lie.
func absRoot(root string) string {
	if root == "" {
		return ""
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return root
	}
	return absolute
}
