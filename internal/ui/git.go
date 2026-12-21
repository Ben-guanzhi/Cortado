package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"gide/internal/core/session"
	"gide/internal/event"
	"gide/internal/git"
	"gide/internal/ui/modal"
	"gide/internal/viewmodel"
)

type gitOptions struct {
	service  git.Service
	path     string
	interval time.Duration
}

type gitTaskResult struct {
	operation string
	err       error
}

func (a *IDE) startGit() {
	if a.gitOptions.service == nil || a.gitOptions.path == "" {
		return
	}
	// G6: the session owns the status *read*. The IDE wires the same service
	// into the Host it already owns, so the poll goroutine lives there and the
	// GUI can read the same facts; the adapter keeps only the event consumer
	// (writes, modals, tree markers) and the post-operation refresh.
	a.workers.Add(1)
	ready := make(chan struct{})
	go func() {
		defer a.workers.Done()
		a.consumeGitEvents(a.inputCtx, ready)
	}()
	<-ready
	a.startGitPolling()
}

// startGitPolling hands the status read to the session and mirrors the Host's
// snapshot onto the UI. The first read happens synchronously here so the first
// frame after Run already has facts (the Host's own Start does the same for the
// file set); afterwards the Host's poller updates the snapshot and the mirror
// wakes on GitChanged.
func (a *IDE) startGitPolling() {
	if a.host == nil || a.gitOptions.service == nil {
		return
	}
	// The TUI never calls Host.Start (it owns its own event loop), so the
	// poller is started here on a context that lives as long as the IDE: Close
	// cancels it through the Host's shutdown work.
	if err := a.host.StartGitPoller(a.inputCtx); err != nil {
		a.setGitNoticeNow(err.Error())
		return
	}
	// The first read is synchronous, exactly as the old pollGit did before the
	// first tick: callers (and tests) may inspect the first frame's git facts
	// right after Run without waiting for the poll goroutine's first pass.
	status, err := a.hostGitStatus(a.inputCtx)
	if err != nil {
		if a.inputCtx.Err() == nil {
			a.setGitNoticeNow(err.Error())
		}
	} else {
		_ = a.router.bus.Publish(a.inputCtx, event.Event{Type: event.GitStatusChanged, Payload: status})
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		a.mirrorGitStatus(a.inputCtx)
	}()
}

// mirrorGitStatus wakes on every successful status change and copies the
// snapshot onto the UI thread. It exits when the session context is cancelled,
// which Close does; a cancelled mirror is not an error.
func (a *IDE) mirrorGitStatus(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.host.GitChanged():
		}
		status := gitStatusFromProjection(a.host.GitStatus())
		// The mirror starts before terminal.Run flips running, so a plain
		// queueUpdate would fail once at startup and kill the mirror for the
		// whole session; queueUpdateWhenRunning retries until the UI is up.
		if err := a.terminal.queueUpdateWhenRunning(ctx, func() {
			a.applyGitStatus(ctx, status)
		}); err != nil {
			return
		}
	}
}

func (a *IDE) consumeGitEvents(ctx context.Context, ready chan<- struct{}) {
	subscription, err := a.router.bus.Subscribe(ctx, event.FileSaved, event.GitStatusChanged, event.GitOperationProgress)
	close(ready)
	if err != nil {
		return
	}
	defer subscription.Unsubscribe()
	for {
		select {
		case <-ctx.Done():
			return
		case notification, ok := <-subscription.Events:
			if !ok {
				return
			}
			switch notification.Type {
			case event.FileSaved:
				a.refreshGit(ctx)
			case event.GitStatusChanged:
				switch payload := notification.Payload.(type) {
				case git.RepositoryStatus:
					// Same startup race as the mirror: the first status is
					// published before terminal.Run flips running, and losing
					// the consumer here would freeze git state for the session.
					if err := a.terminal.queueUpdateWhenRunning(ctx, func() { a.applyGitStatus(ctx, payload) }); err != nil {
						return
					}
				case statusError:
					a.setGitNotice(payload.Error())
				case git.OperationProgress:
					a.setGitNotice(payload.Operation + ": " + payload.Message)
				}
			}
		}
	}
}

func (a *IDE) refreshGit(ctx context.Context) {
	if a.gitOptions.service == nil {
		return
	}
	// G6: the read goes through the session's poller so the Host owns the fact
	// and the GUI sees the same snapshot. A failure is published as a notice
	// (the Host keeps the previous snapshot), a success as a status event that
	// the mirror applies on the UI thread.
	status, err := a.hostGitStatus(ctx)
	if err != nil {
		if ctx.Err() == nil {
			_ = a.router.bus.Publish(ctx, event.Event{Type: event.GitStatusChanged, Payload: statusError{err}})
		}
		return
	}
	_ = a.router.bus.Publish(ctx, event.Event{Type: event.GitStatusChanged, Payload: status})
}

// hostGitStatus reads the status through the Host's poller and returns the
// session's own projection. Without a Host (no project root) it falls back to
// the adapter's service so the old call sites keep working.
func (a *IDE) hostGitStatus(ctx context.Context) (git.RepositoryStatus, error) {
	if a.host != nil {
		if err := a.host.RefreshGit(ctx); err != nil {
			return git.RepositoryStatus{}, err
		}
		return gitStatusFromProjection(a.host.GitStatus()), nil
	}
	return a.gitOptions.service.Status(ctx, a.gitOptions.path)
}

// gitStatusFromProjection turns the session's renderer-neutral snapshot back
// into the git shape the event bus carries, because the remote server and the
// event contract still speak git.RepositoryStatus.
func gitStatusFromProjection(status viewmodel.GitStatus) git.RepositoryStatus {
	result := git.RepositoryStatus{Branch: status.Branch, Ahead: status.Ahead, Behind: status.Behind}
	for _, change := range status.Changed {
		result.Files = append(result.Files, git.FileChange{Path: change.Path, Kind: changeKindFromLabel(change.Kind)})
	}
	return result
}

func changeKindFromLabel(kind string) git.ChangeKind {
	switch kind {
	case "staged":
		return git.Staged
	case "untracked":
		return git.Untracked
	case "deleted":
		return git.Deleted
	case "conflict":
		return git.Conflict
	default:
		return git.Modified
	}
}

type statusError struct{ error }

// gitStatusAdapter translates between the session's own status type and
// git.Service, so the IDE can hand its git service to the Host without the
// service package leaking into the session (lint rule 5/8).
type gitStatusAdapter struct {
	service git.Service
}

func (g gitStatusAdapter) Status(ctx context.Context, repoPath string) (session.RepositoryStatus, error) {
	status, err := g.service.Status(ctx, repoPath)
	if err != nil {
		return session.RepositoryStatus{}, err
	}
	return session.RepositoryStatus{
		Branch: status.Branch,
		Ahead:  status.Ahead,
		Behind: status.Behind,
		Files:  adaptFileChanges(status.Files),
	}, nil
}

func adaptFileChanges(changes []git.FileChange) []session.FileChange {
	result := make([]session.FileChange, 0, len(changes))
	for _, change := range changes {
		result = append(result, session.FileChange{Path: change.Path, Kind: changeKindLabel(change.Kind)})
	}
	return result
}

func changeKindLabel(kind git.ChangeKind) string {
	switch kind {
	case git.Staged:
		return "staged"
	case git.Untracked:
		return "untracked"
	case git.Deleted:
		return "deleted"
	case git.Conflict:
		return "conflict"
	default:
		return "modified"
	}
}

func (a *IDE) applyGitStatus(ctx context.Context, status git.RepositoryStatus) {
	// G8b (ADR-0017): the status-bar counts come straight from the Host's
	// projection -- the single source the GUI reads too -- instead of being
	// recomputed from the git shape the event bus carries. The event payload is
	// only used for what the projection does not carry (the tree's file list and
	// conflict detection); both always agree because the projection is what the
	// event was built from. With no Host the event is the only fact, so the
	// payload stands in for it.
	if a.host != nil {
		projection := a.host.GitStatus()
		a.statusState.Branch = projection.Branch
		a.statusState.Modified = projection.Modified
		a.statusState.Ahead = projection.Ahead
		a.statusState.Behind = projection.Behind
	} else {
		a.statusState.Branch = status.Branch
		a.statusState.Modified = len(status.Files)
		a.statusState.Ahead = status.Ahead
		a.statusState.Behind = status.Behind
	}
	if err := a.fileTreeView.SetGitChanges(ctx, status.Files); err != nil {
		a.setNotice(err)
		return
	}
	for _, change := range status.Files {
		if change.Kind == git.Conflict {
			a.showGitError(fmt.Errorf("%w: %s; resolve it in the editor, then press Ctrl+Shift+G to stage", git.ErrConflicts, change.Path))
			break
		}
	}
	a.status.SetStatus(a.statusState)
}

func (a *IDE) showGitError(err error) {
	a.setGitNoticeNow(err.Error())
	if errors.Is(err, context.Canceled) || a.presenter.IsActive() {
		a.setNotice(err)
		return
	}
	primitive, modalErr := modal.Error(a.inputCtx, "Git error", err, a.presenter.Close)
	if modalErr != nil {
		a.setNotice(modalErr)
		return
	}
	if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
		a.setNotice(err)
	}
}

func (a *IDE) showCommit() {
	if !a.requireGit() {
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		status, err := a.gitOptions.service.Status(a.inputCtx, a.gitOptions.path)
		if err != nil {
			a.finishGitTask("Commit", err)
			return
		}
		paths := make([]string, 0, len(status.Files))
		for _, change := range status.Files {
			if change.Kind != git.Conflict {
				paths = append(paths, change.Path)
			}
		}
		history, err := a.gitOptions.service.Log(a.inputCtx, a.gitOptions.path, 5)
		if err != nil {
			a.finishGitTask("Commit", err)
			return
		}
		messages := make([]string, 0, len(history))
		for _, commit := range history {
			messages = append(messages, commit.Message)
		}
		err = a.terminal.queueUpdate(a.inputCtx, func() {
			primitive, modalErr := modal.Commit(a.inputCtx, paths, messages, func(selection modal.CommitSelection, callbackErr error) {
				a.presenter.Close()
				if callbackErr != nil {
					if !errors.Is(callbackErr, context.Canceled) {
						a.setNotice(callbackErr)
					}
					return
				}
				a.runGitTask("Commit", func(ctx context.Context) error {
					if err := a.gitOptions.service.Stage(ctx, a.gitOptions.path, selection.Paths...); err != nil {
						return err
					}
					hash, err := a.gitOptions.service.Commit(ctx, a.gitOptions.path, git.CommitOptions{Message: selection.Message})
					if err == nil {
						a.setGitNotice(fmt.Sprintf("Committed %s", hash.String()[:7]))
					}
					return err
				})
			})
			if modalErr != nil {
				a.setNotice(modalErr)
				return
			}
			if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
				a.setNotice(err)
			}
		})
		if err != nil && a.inputCtx.Err() == nil {
			a.setGitNotice(err.Error())
		}
	}()
}

func (a *IDE) showBranches() {
	if !a.requireGit() {
		return
	}
	a.setGitNoticeNow("Loading branches…")
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		branches, err := a.gitOptions.service.Branches(a.inputCtx, a.gitOptions.path, true)
		if err != nil {
			a.finishGitTask("Switch branch", err)
			return
		}
		choices := make([]modal.BranchChoice, 0, len(branches))
		for _, branch := range branches {
			choices = append(choices, modal.BranchChoice{Name: branch.Name, Remote: branch.Remote})
		}
		err = a.terminal.queueUpdate(a.inputCtx, func() {
			primitive, modalErr := modal.Branches(a.inputCtx, a.statusState.Branch, choices, func(choice modal.BranchChoice, callbackErr error) {
				a.presenter.Close()
				if callbackErr != nil {
					if !errors.Is(callbackErr, context.Canceled) {
						a.setNotice(callbackErr)
					}
					return
				}
				target := choice.Name
				if choice.Remote != "" {
					target = choice.Remote + "/" + choice.Name
				}
				a.runGitTask("Switch branch", func(ctx context.Context) error {
					return a.gitOptions.service.Checkout(ctx, a.gitOptions.path, target, false)
				})
			})
			if modalErr != nil {
				a.setNotice(modalErr)
				return
			}
			if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
				a.setNotice(err)
			}
		})
		if err != nil && a.inputCtx.Err() == nil {
			a.setGitNotice(err.Error())
		}
	}()
}

func (a *IDE) showHistory() {
	if !a.requireGit() {
		return
	}
	a.setGitNoticeNow("Loading history…")
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		commits, err := a.gitOptions.service.Log(a.inputCtx, a.gitOptions.path, git.MaxHistory)
		if err != nil {
			a.finishGitTask("History", err)
			return
		}
		if err := a.terminal.queueUpdate(a.inputCtx, func() {
			a.history.Clear()
			a.history.SetCell(0, 0, tview.NewTableCell("Hash").SetSelectable(false).SetAttributes(tcell.AttrBold))
			a.history.SetCell(0, 1, tview.NewTableCell("Author").SetSelectable(false).SetAttributes(tcell.AttrBold))
			a.history.SetCell(0, 2, tview.NewTableCell("Message").SetSelectable(false).SetAttributes(tcell.AttrBold).SetExpansion(1))
			for row, commit := range commits {
				a.history.SetCell(row+1, 0, tview.NewTableCell(commit.Hash.String()[:7]))
				a.history.SetCell(row+1, 1, tview.NewTableCell(tview.Escape(commit.Author)))
				a.history.SetCell(row+1, 2, tview.NewTableCell(tview.Escape(strings.TrimSpace(commit.Message))).SetExpansion(1))
			}
			a.setBottomPanel(a.history)
			a.setGitNoticeNow(fmt.Sprintf("History: %d commits", len(commits)))
		}); err != nil && a.inputCtx.Err() == nil {
			a.setGitNotice(err.Error())
		}
	}()
}

func (a *IDE) runRemote(operation string) {
	if !a.requireGit() {
		return
	}
	a.runGitTask(operation, func(ctx context.Context) error {
		if operation == "Push" {
			return a.gitOptions.service.Push(ctx, a.gitOptions.path, "origin")
		}
		return a.gitOptions.service.Pull(ctx, a.gitOptions.path, "origin")
	})
}

func (a *IDE) stageResolved() {
	if !a.requireGit() {
		return
	}
	a.runGitTask("Stage resolved", func(ctx context.Context) error {
		status, err := a.gitOptions.service.Status(ctx, a.gitOptions.path)
		if err != nil {
			return err
		}
		var paths []string
		for _, change := range status.Files {
			if change.Kind == git.Conflict {
				paths = append(paths, change.Path)
			}
		}
		if len(paths) == 0 {
			return errors.New("no unresolved conflicts to stage")
		}
		return a.gitOptions.service.Stage(ctx, a.gitOptions.path, paths...)
	})
}

func (a *IDE) requireGit() bool {
	if a.gitOptions.service == nil || a.gitOptions.path == "" {
		a.setNotice(errors.New("open a Git repository to use Git operations"))
		return false
	}
	return true
}

func (a *IDE) runGitTask(operation string, task func(context.Context) error) {
	if a.gitBusy {
		a.setNotice(errors.New("another Git operation is in progress"))
		return
	}
	a.gitBusy = true
	a.setGitNoticeNow(operation + " in progress…")
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		ctx, cancel := context.WithTimeout(a.inputCtx, git.RemoteOperationTimeout)
		defer cancel()
		err := task(ctx)
		refreshCtx, refreshCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer refreshCancel()
		a.refreshGit(refreshCtx)
		result := gitTaskResult{operation: operation, err: err}
		if queueErr := a.terminal.queueUpdate(a.inputCtx, func() {
			a.gitBusy = false
			if result.err != nil {
				a.showGitError(result.err)
			} else if operation != "Commit" && operation != "Push" && operation != "Pull" {
				a.setGitNoticeNow(operation + " completed")
			}
		}); queueErr != nil {
			return
		}
	}()
}

func (a *IDE) finishGitTask(operation string, err error) {
	result := gitTaskResult{operation: operation, err: err}
	_ = a.terminal.queueUpdate(a.inputCtx, func() {
		if result.err != nil {
			a.showGitError(result.err)
		}
	})
}

func (a *IDE) setGitNoticeNow(message string) {
	a.statusState.Message = message
	a.status.SetStatus(a.statusState)
}

func (a *IDE) setGitNotice(message string) {
	_ = a.terminal.queueUpdate(a.inputCtx, func() { a.setGitNoticeNow(message) })
}

// showWorktrees manages linked git worktrees.
func (a *IDE) showWorktrees() {
	if !a.requireGit() {
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		worktrees, err := a.gitOptions.service.Worktrees(a.inputCtx, a.gitOptions.path)
		if err != nil {
			a.finishGitTask("Worktrees", err)
			return
		}
		entries := make([]modal.WorktreeEntry, 0, len(worktrees))
		for _, worktree := range worktrees {
			entries = append(entries, modal.WorktreeEntry{
				Name:     worktree.Name,
				Path:     worktree.Path,
				Branch:   worktree.Branch,
				Detached: worktree.Detached,
			})
		}
		err = a.terminal.queueUpdate(a.inputCtx, func() {
			a.openWorktreesModal(entries)
		})
		if err != nil && a.inputCtx.Err() == nil {
			a.setGitNotice(err.Error())
		}
	}()
}

// openWorktreesModal shows the worktree manager; remove refreshes the list.
func (a *IDE) openWorktreesModal(entries []modal.WorktreeEntry) {
	primitive, modalErr := modal.Worktrees(a.inputCtx, entries, func(index int, action string, callbackErr error) {
		a.presenter.Close()
		if callbackErr != nil {
			if !errors.Is(callbackErr, context.Canceled) {
				a.setNotice(callbackErr)
			}
			return
		}
		switch action {
		case "add":
			a.showWorktreeAdd()
		case "remove":
			a.runGitTask("Remove worktree", func(ctx context.Context) error {
				if err := a.gitOptions.service.RemoveWorktree(ctx, a.gitOptions.path, entries[index].Name, false); err != nil {
					return err
				}
				a.setGitNotice(fmt.Sprintf("Removed worktree %s", entries[index].Name))
				return a.refreshWorktrees()
			})
		}
	})
	if modalErr != nil {
		a.setNotice(modalErr)
		return
	}
	a.presenter.Show(a.inputCtx, primitive)
}

// showWorktreeAdd prompts for a path and creates the linked worktree.
func (a *IDE) showWorktreeAdd() {
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		err := a.terminal.queueUpdate(a.inputCtx, func() {
			primitive, modalErr := modal.WorktreeAddPrompt(a.inputCtx, func(path string, callbackErr error) {
				a.presenter.Close()
				if callbackErr != nil {
					if !errors.Is(callbackErr, context.Canceled) {
						a.setNotice(callbackErr)
					}
					return
				}
				if path == "" {
					return
				}
				a.runGitTask("Add worktree", func(ctx context.Context) error {
					if _, err := a.gitOptions.service.AddWorktree(ctx, a.gitOptions.path, path, git.WorktreeAddOptions{}); err != nil {
						return err
					}
					a.setGitNotice(fmt.Sprintf("Added worktree at %s", path))
					return a.refreshWorktrees()
				})
			})
			if modalErr != nil {
				a.setNotice(modalErr)
				return
			}
			a.presenter.Show(a.inputCtx, primitive)
		})
		if err != nil && a.inputCtx.Err() == nil {
			a.setGitNotice(err.Error())
		}
	}()
}

// refreshWorktrees reloads the worktree manager after a mutation.
func (a *IDE) refreshWorktrees() error {
	worktrees, err := a.gitOptions.service.Worktrees(a.inputCtx, a.gitOptions.path)
	if err != nil {
		return err
	}
	entries := make([]modal.WorktreeEntry, 0, len(worktrees))
	for _, worktree := range worktrees {
		entries = append(entries, modal.WorktreeEntry{
			Name:     worktree.Name,
			Path:     worktree.Path,
			Branch:   worktree.Branch,
			Detached: worktree.Detached,
		})
	}
	err = a.terminal.queueUpdate(a.inputCtx, func() {
		a.openWorktreesModal(entries)
	})
	return err
}

// showCommitGraph renders a simplified git log --graph view in the bottom panel.
func (a *IDE) showCommitGraph() {
	if !a.requireGit() {
		return
	}
	a.setGitNoticeNow("Loading commit graph…")
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		commits, err := a.gitOptions.service.Log(a.inputCtx, a.gitOptions.path, git.MaxHistory)
		if err != nil {
			a.finishGitTask("Commit graph", err)
			return
		}
		if err := a.terminal.queueUpdate(a.inputCtx, func() {
			a.graph.SetText(git.RenderCommitGraph(commits))
			a.setBottomPanel(a.graph)
			a.setGitNoticeNow(fmt.Sprintf("Commit graph: %d commits", len(commits)))
		}); err != nil && a.inputCtx.Err() == nil {
			a.setGitNotice(err.Error())
		}
	}()
}

func (a *IDE) setBottomPanel(panel tview.Primitive) {
	if a.bottomPanel == panel {
		return
	}
	_, rootItem := a.pages.GetFrontPage()
	root, ok := rootItem.(*tview.Flex)
	if !ok {
		return
	}
	root.Clear()
	root.AddItem(a.title, 1, 0, false).
		AddItem(a.body, 0, 1, a.treeVisible).
		AddItem(panel, 6, 0, false).
		AddItem(a.status.Primitive(), 1, 0, false)
	a.bottomPanel = panel
	if panel == a.history {
		if box, ok := panel.(*tview.Table); ok {
			box.SetBorder(true).SetTitle("Git History — Ctrl+H refreshes")
		}
	}
}

func (a *IDE) showStashList() {
	if !a.requireGit() {
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		stashes, err := a.gitOptions.service.Stashes(a.inputCtx, a.gitOptions.path)
		if err != nil {
			a.finishGitTask("Stashes", err)
			return
		}
		entries := make([]modal.StashEntry, 0, len(stashes))
		for _, stash := range stashes {
			entries = append(entries, modal.StashEntry{
				Index:   stash.Index,
				Message: stash.Message,
				Branch:  stash.Branch,
				When:    stash.Time.Format("2006-01-02 15:04"),
			})
		}
		err = a.terminal.queueUpdate(a.inputCtx, func() {
			primitive, modalErr := modal.StashList(a.inputCtx, entries, func(index int, action string, callbackErr error) {
				a.presenter.Close()
				if callbackErr != nil {
					if !errors.Is(callbackErr, context.Canceled) {
						a.setNotice(callbackErr)
					}
					return
				}
				if index < 0 {
					return
				}
				a.runGitTask(action, func(ctx context.Context) error {
					switch action {
					case "pop":
						if err := a.gitOptions.service.StashPop(ctx, a.gitOptions.path, index); err != nil {
							return err
						}
						a.setGitNotice(fmt.Sprintf("Restored stash@{%d}", index))
					case "apply":
						if err := a.gitOptions.service.StashApply(ctx, a.gitOptions.path, index); err != nil {
							return err
						}
						a.setGitNotice(fmt.Sprintf("Applied stash@{%d}", index))
					case "drop":
						if err := a.gitOptions.service.StashDrop(ctx, a.gitOptions.path, index); err != nil {
							return err
						}
						a.setGitNotice(fmt.Sprintf("Dropped stash@{%d}", index))
					}
					return nil
				})
			})
			if modalErr != nil {
				a.setNotice(modalErr)
				return
			}
			if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
				a.setNotice(err)
			}
		})
		if err != nil && a.inputCtx.Err() == nil {
			a.setGitNotice(err.Error())
		}
	}()
}

func (a *IDE) showStashPush() {
	if !a.requireGit() {
		return
	}
	primitive, modalErr := modal.StashPush(a.inputCtx, func(selection modal.StashPushSelection, callbackErr error) {
		a.presenter.Close()
		if callbackErr != nil {
			if !errors.Is(callbackErr, context.Canceled) {
				a.setNotice(callbackErr)
			}
			return
		}
		a.runGitTask("Stash", func(ctx context.Context) error {
			hash, err := a.gitOptions.service.Stash(ctx, a.gitOptions.path, git.StashOptions{
				Message:          selection.Message,
				IncludeUntracked: selection.IncludeUntracked,
			})
			if err != nil {
				return err
			}
			a.setGitNotice(fmt.Sprintf("Stashed %s", hash.String()[:7]))
			return nil
		})
	})
	if modalErr != nil {
		a.setNotice(modalErr)
		return
	}
	if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
		a.setNotice(err)
	}
}
