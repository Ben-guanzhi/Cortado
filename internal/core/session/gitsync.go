package session

import (
	"context"
	"sync"
	"time"

	"gide/internal/viewmodel"
)

// G6 (ADR-0015 amendment) moves the *read* side of git into the session: one
// poller, one owner of the working-tree facts, one projection for both adapters.
//
// The split that matters:
//   - the session owns the read (status polling, the projected snapshot, the
//     staleness decision), because both adapters need the same numbers and the
//     GUI cannot hold a service process at all (lint rule 8);
//   - the adapter still owns the *writes* (commit/push/pull/stash/checkout) and
//     their error UX, because those are interaction, not state, and the TUI's
//     modal flow is already wired to them.
//
// The poller is a single goroutine created by Start and stopped by Close; both
// adapters keep using it through the same two calls (RefreshGit reads, GitStatus
// snapshots), so a repository can never be polled at two rates.

// RepositoryStatus is the session's own view of one status read. It mirrors the
// fields of internal/git.RepositoryStatus without importing that package: the
// GUI adapter must not link the service package (lint rule 8), and a poller that
// depends on the session's own type can be fed by *any* source -- the TUI's
// git.Service, the GUI's `git status` shell-out, or a test fake.
//
// Kind is the lower-case spelling session.ChangeKindLabel uses ("modified",
// "staged", "untracked", "deleted", "conflict"); unknown values are kept
// verbatim so a state that does not exist yet still renders.
type RepositoryStatus struct {
	Branch string
	Ahead  int
	Behind int
	Files  []FileChange
}

// FileChange is one working-tree entry.
type FileChange struct {
	Path string
	Kind string
}

// GitStatusSource is the slice of git.Service the poller needs: reading the
// status. Everything else (commit, push, stash, worktrees) is interaction and
// stays with the adapter, which owns its error UX. Naming the slice here keeps
// the poller usable by anything that can read a status, including a test fake.
type GitStatusSource interface {
	Status(context.Context, string) (RepositoryStatus, error)
}

// GitPoller polls a git repository's status and keeps the newest projected
// snapshot. It is owned by a Host (host.git) and its zero value is inert: the
// Host only starts it when HostOptions.Git is set.
type GitPoller struct {
	service  GitStatusSource
	repoPath string

	mu       sync.Mutex
	status   viewmodel.GitStatus
	err      error
	revision uint64

	// changed is closed whenever a successful poll updates the snapshot. A
	// renderer that must not block (the GUI's window loop) watches it and
	// re-requests a frame; a poll that returns no new facts leaves it open, so
	// a quiet repository costs nothing.
	changed chan struct{}
}

// NewGitPoller builds a poller for repoPath. An empty service or path yields an
// inert poller: RefreshGit/GitStatus behave like "not a repository" instead of
// panicking, which is what a Host without git configured looks like.
func NewGitPoller(service GitStatusSource, repoPath string) *GitPoller {
	return &GitPoller{service: service, repoPath: repoPath, changed: make(chan struct{})}
}

// DefaultGitPollInterval is how often the poller re-reads the status. The TUI
// has always used two seconds (internal/ui defaultGitPollInterval); keeping one
// constant here means both adapters sample the repository at the same rate.
const DefaultGitPollInterval = 2 * time.Second

// RefreshGit reads the status once and updates the snapshot. A failure is
// recorded and left in place: a transient git error (index lock, network) must
// not blank the branch, exactly like Host.Refresh keeps the old tree.
func (p *GitPoller) RefreshGit(ctx context.Context) error {
	if p == nil || p.service == nil || p.repoPath == "" {
		return nil
	}
	status, err := p.service.Status(ctx, p.repoPath)
	if err != nil {
		p.mu.Lock()
		p.err = err
		p.mu.Unlock()
		return err
	}
	p.mu.Lock()
	p.status = projectStatus(status)
	p.err = nil
	p.revision++
	p.mu.Unlock()
	p.signalChanged()
	return nil
}

// GitStatus is the newest successful projection. Before the first successful
// poll it is the zero value, which is the honest "nothing known yet".
func (p *GitPoller) GitStatus() viewmodel.GitStatus {
	if p == nil {
		return viewmodel.GitStatus{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status
}

// GitStatusRevision counts successful status polls. A renderer caches its
// projected rows and rebuilds only when this value changes; it is the git
// counterpart of Host.Revision for the file set.
func (p *GitPoller) GitStatusRevision() uint64 {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.revision
}

// GitErr is the last status failure, nil once a poll succeeds. Adapters surface
// it as a notice; it never overwrites a good snapshot.
func (p *GitPoller) GitErr() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

// GitChanged is closed once per successful poll that changed the snapshot. A
// consumer reads it like a level signal: read returns immediately while a change
// is pending; the poller hands out a fresh channel so the next read waits for
// the *next* change. It never closes on failure.
//
// The lock is held only to swap the channel; the close happens outside it so a
// poller that is mid-signal cannot block a reader (and vice versa).
func (p *GitPoller) GitChanged() <-chan struct{} {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	changed := p.changed
	p.mu.Unlock()
	return changed
}

func (p *GitPoller) signalChanged() {
	fresh := make(chan struct{})
	p.mu.Lock()
	previous := p.changed
	// The pending probe and the swap are one critical section: reading
	// p.changed outside the lock races a concurrent RefreshGit's swap
	// (go test -race caught exactly that). Holding the lock also makes the
	// decision "is a signal already pending?" atomic with the swap itself.
	pending := false
	select {
	case <-previous:
		pending = true
	default:
	}
	if !pending {
		p.changed = fresh
	}
	p.mu.Unlock()
	if !pending {
		close(previous)
	}
}

// StartGit begins the poll loop. It runs one RefreshGit immediately so the first
// frame after Start already has real facts, then ticks at interval. The loop
// exits when ctx is cancelled; callers must arrange for that (the Host derives
// ctx from Start and cancels it in Close).
//
// An inert poller (no service or no repo path) starts nothing: a project that is
// not a repository must not pay for a goroutine.
func (p *GitPoller) StartGit(ctx context.Context, interval time.Duration) {
	if p == nil || p.service == nil || p.repoPath == "" {
		return
	}
	if interval <= 0 {
		interval = DefaultGitPollInterval
	}
	go func() {
		_ = p.RefreshGit(ctx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = p.RefreshGit(ctx)
			}
		}
	}()
}

// projectStatus turns one status read into the renderer-neutral snapshot.
//
// Paths are kept exactly as the source reports them (repo-relative) because that
// is what a tree lookup uses. The Kind spelling is already the contract's
// (session.FileChange carries it), so the projection is a copy, not a mapping.
func projectStatus(status RepositoryStatus) viewmodel.GitStatus {
	projection := viewmodel.GitStatus{
		Branch:   status.Branch,
		Ahead:    status.Ahead,
		Behind:   status.Behind,
		Modified: len(status.Files),
		Changed:  make([]viewmodel.ChangedFile, 0, len(status.Files)),
	}
	for _, change := range status.Files {
		projection.Changed = append(projection.Changed, viewmodel.ChangedFile{
			Path: change.Path,
			Kind: change.Kind,
		})
	}
	return projection
}
