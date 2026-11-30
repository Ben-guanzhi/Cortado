package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	ggit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/rivo/tview"

	"gide/internal/event"
	"gide/internal/git"
)

func TestGitCommitHistoryBranchAndRemoteWorkflow(t *testing.T) {
	repo, path := newUIRepository(t)
	remotePath := t.TempDir()
	if _, err := ggit.PlainInit(remotePath, true); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{remotePath}}); err != nil {
		t.Fatal(err)
	}
	base := git.NewService(nil)
	if err := base.Push(context.Background(), path, "origin"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Push(&ggit.PushOptions{RemoteName: "origin", RefSpecs: []config.RefSpec{config.RefSpec("refs/heads/master:refs/heads/feature")}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.Fetch(&ggit.FetchOptions{RemoteName: "origin"}); err != nil && err != ggit.NoErrAlreadyUpToDate {
		t.Fatal(err)
	}
	writeUIFile(t, path, "App.java", "class App { int value; }\n")
	writeUIFile(t, path, "New.java", "class New {}\n")

	remote := &blockingUIRemote{Service: base, started: make(chan string, 1), release: make(chan struct{}), pulled: make(chan string, 1)}
	bus := event.New(32)
	defer bus.Close(context.Background())
	application, screen := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application, WithGitService(remote, path), WithGitPollInterval(time.Hour))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	waitForState(t, ide, func() bool { return ide.statusState.Modified == 2 })

	screen.InjectKey(tcell.KeyCtrlG, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return ide.presenter.IsActive() })
	var commitModal tview.Primitive
	waitForState(t, ide, func() bool {
		_, page := ide.pages.GetFrontPage()
		commitModal = page
		return page != ide.pages
	})
	if err := ide.terminal.queueUpdate(ctx, func() {
		frame := commitModal.(*tview.Flex)
		files := frame.GetItem(0).(*tview.Flex).GetItem(0).(*tview.List)
		first, _ := files.GetItemText(0)
		second, _ := files.GetItemText(1)
		if !strings.HasPrefix(first, "[x]") || !strings.HasPrefix(second, "[x]") {
			t.Error("changed files are not selected by default")
		}
		frame.GetItem(1).(*tview.InputField).SetText("add features")
		frame.GetItem(3).(*tview.Form).GetButton(0).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return !ide.gitBusy && ide.statusState.Modified == 0 && !ide.presenter.IsActive() })
	commits, err := base.Log(context.Background(), path, 5)
	if err != nil || len(commits) != 2 || commits[0].Message != "add features" {
		t.Fatalf("commits after UI submit = %#v, %v", commits, err)
	}

	publishUIAction(t, ide, ctx, History)
	waitForState(t, ide, func() bool { return ide.bottomPanel == ide.history && ide.history.GetRowCount() == 3 })
	publishUIAction(t, ide, ctx, SwitchBranch)
	waitForState(t, ide, func() bool { return ide.presenter.IsActive() })
	var branchModal tview.Primitive
	waitForState(t, ide, func() bool {
		_, page := ide.pages.GetFrontPage()
		branchModal = page
		return page != ide.pages
	})
	if err := ide.terminal.queueUpdate(ctx, func() {
		list := branchModal.(*tview.List)
		list.SetCurrentItem(1)
		list.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return ide.statusState.Branch == "feature" && !ide.gitBusy })

	publishUIAction(t, ide, ctx, Push)
	receiveUIValue(t, remote.started, "push did not start asynchronously")
	if err := ide.terminal.queueUpdate(ctx, func() {
		if !ide.gitBusy {
			t.Error("UI did not remain responsive during push")
		}
	}); err != nil {
		t.Fatal(err)
	}
	remote.release <- struct{}{}
	waitForState(t, ide, func() bool { return !ide.gitBusy })
	publishUIAction(t, ide, ctx, Pull)
	receiveUIValue(t, remote.pulled, "pull was not dispatched")
	waitForState(t, ide, func() bool { return !ide.gitBusy })

	publishUIAction(t, ide, ctx, Push)
	receiveUIValue(t, remote.started, "canceled push did not start")
	cancel()
	if err := receiveResult(t, result); err != context.Canceled {
		t.Fatalf("Run() during network cancellation = %v", err)
	}
}

func TestGitConflictStatusAndStageResolved(t *testing.T) {
	service := &conflictUIService{staged: make(chan []string, 1)}
	bus := event.New(16)
	defer bus.Close(context.Background())
	application, _ := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application, WithGitService(service, "repo"), WithGitPollInterval(time.Hour))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	waitForState(t, ide, func() bool { return ide.presenter.IsActive() && ide.statusState.Modified == 1 })
	if err := ide.terminal.queueUpdate(ctx, func() {
		_, page := ide.pages.GetFrontPage()
		if !strings.Contains(page.(*tview.Flex).GetItem(0).(*tview.TextView).GetText(false), "Ctrl+Shift+G") {
			t.Error("conflict instructions are missing")
		}
		children := ide.fileTree.(*tview.TreeView).GetRoot().GetChildren()
		if len(children) != 1 || children[0].GetColor() != tcell.ColorRed {
			t.Error("conflict file is not marked red")
		}
		ide.presenter.Close()
	}); err != nil {
		t.Fatal(err)
	}
	publishUIAction(t, ide, ctx, StageResolved)
	paths := receiveUIValue(t, service.staged, "conflicts were not staged")
	if len(paths) != 1 || paths[0] != "src/App.java" {
		t.Fatalf("staged paths = %#v", paths)
	}
	cancel()
	if err := receiveResult(t, result); err != context.Canceled {
		t.Fatalf("Run() error = %v", err)
	}
}

func newUIRepository(t *testing.T) (*ggit.Repository, string) {
	t.Helper()
	path := t.TempDir()
	repo, err := ggit.PlainInit(path, false)
	if err != nil {
		t.Fatal(err)
	}
	writeUIFile(t, path, "App.java", "class App {}\n")
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := worktree.Add("App.java"); err != nil {
		t.Fatal(err)
	}
	if _, err := worktree.Commit("initial", &ggit.CommitOptions{Author: &object.Signature{Name: "UI Test", Email: "ui@example.com", When: time.Unix(1700000000, 0)}}); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user]\n\tname = UI Test\n\temail = ui@example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo, path
}

func writeUIFile(t *testing.T, path, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(path, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func publishUIAction(t *testing.T, ide *IDE, ctx context.Context, action Action) {
	t.Helper()
	if err := ide.router.bus.Publish(ctx, event.Event{Type: event.ActionRequested, Payload: action}); err != nil {
		t.Fatal(err)
	}
}

func receiveUIValue[T any](t *testing.T, values <-chan T, message string) T {
	t.Helper()
	select {
	case value := <-values:
		return value
	case <-time.After(2 * time.Second):
		t.Fatal(message)
		var zero T
		return zero
	}
}

type blockingUIRemote struct {
	git.Service
	started chan string
	release chan struct{}
	pulled  chan string
}

func (s *blockingUIRemote) Push(ctx context.Context, _, remote string) error {
	s.started <- remote
	select {
	case <-s.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *blockingUIRemote) Pull(ctx context.Context, _, remote string) error {
	select {
	case s.pulled <- remote:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type conflictUIService struct {
	git.Service
	staged chan []string
}

func (s *conflictUIService) Status(context.Context, string) (git.RepositoryStatus, error) {
	return git.RepositoryStatus{Branch: "master", Files: []git.FileChange{{Path: "src/App.java", Kind: git.Conflict}}}, nil
}

func (s *conflictUIService) Stage(ctx context.Context, _ string, paths ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.staged <- append([]string(nil), paths...)
	return nil
}
