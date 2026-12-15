package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"gide/internal/event"
	"gide/internal/git"
	editorui "gide/internal/ui/editor"
	"gide/internal/ui/modal"
)

const defaultGitPollInterval = 2 * time.Second

type gitOptions struct {
	service  git.Service
	path     string
	interval time.Duration
}

// WithFileSource overrides the Search Everywhere file source (remote mode
// injects a protocol-backed source).
func WithFileSource(source FileSource) Option {
	return func(ide *IDE) { ide.fileSource = source }
}

// WithFileAccess overrides editor file I/O (remote mode injects a protocol
// proxy).
func WithFileAccess(access editorui.FileAccess) Option {
	return func(ide *IDE) { ide.files = access }
}

func WithGitService(service git.Service, repoPath string) Option {
	return func(ide *IDE) {
		ide.gitOptions.service = service
		ide.gitOptions.path = repoPath
	}
}

func WithGitPollInterval(interval time.Duration) Option {
	return func(ide *IDE) {
		if interval > 0 {
			ide.gitOptions.interval = interval
		}
	}
}

type gitTaskResult struct {
	operation string
	err       error
}

func (a *IDE) startGit() {
	if a.gitOptions.service == nil || a.gitOptions.path == "" {
		return
	}
	interval := a.gitOptions.interval
	if interval == 0 {
		interval = defaultGitPollInterval
	}
	a.workers.Add(2)
	ready := make(chan struct{})
	go func() {
		defer a.workers.Done()
		a.consumeGitEvents(a.inputCtx, ready)
	}()
	<-ready
	go func() {
		defer a.workers.Done()
		a.pollGit(a.inputCtx, interval)
	}()
}

func (a *IDE) pollGit(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		a.refreshGit(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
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
					if err := a.terminal.queueUpdate(ctx, func() { a.applyGitStatus(ctx, payload) }); err != nil {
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
	status, err := a.gitOptions.service.Status(ctx, a.gitOptions.path)
	if err != nil {
		if ctx.Err() == nil {
			_ = a.router.bus.Publish(ctx, event.Event{Type: event.GitStatusChanged, Payload: statusError{err}})
		}
		return
	}
	_ = a.router.bus.Publish(ctx, event.Event{Type: event.GitStatusChanged, Payload: status})
}

type statusError struct{ error }

func (a *IDE) applyGitStatus(ctx context.Context, status git.RepositoryStatus) {
	a.statusState.Branch = status.Branch
	a.statusState.Modified = len(status.Files)
	a.statusState.Ahead = status.Ahead
	a.statusState.Behind = status.Behind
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
	a.statusState.Notice = message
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
