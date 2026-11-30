package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ggit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func newTestRepository(t *testing.T) (*ggit.Repository, string) {
	t.Helper()
	path := t.TempDir()
	repo, err := ggit.PlainInit(path, false)
	if err != nil {
		t.Fatal(err)
	}
	return repo, path
}

func writeRepositoryFile(t *testing.T, path, name, content string) {
	t.Helper()
	filename := filepath.Join(path, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func testSignature() object.Signature {
	return object.Signature{Name: "Test User", Email: "test@example.com", When: time.Unix(1700000000, 0)}
}

func commitTestFile(t *testing.T, repo *ggit.Repository, path, name, content, message string) plumbing.Hash {
	t.Helper()
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	writeRepositoryFile(t, path, name, content)
	if _, err := worktree.Add(name); err != nil {
		t.Fatal(err)
	}
	hash, err := worktree.Commit(message, &ggit.CommitOptions{Author: &object.Signature{Name: "Test User", Email: "test@example.com", When: time.Unix(1700000000, 0)}})
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestServiceStatusStageCommitAndLog(t *testing.T) {
	repo, path := newTestRepository(t)
	commitTestFile(t, repo, path, "src/App.java", "class App {}", "initial")
	service := NewService(nil)
	ctx := context.Background()
	writeRepositoryFile(t, path, "src/App.java", "class App { int value; }")
	writeRepositoryFile(t, path, "src/New.java", "class New {}")
	writeRepositoryFile(t, path, "README.md", "new")
	if _, err := service.Commit(ctx, path, CommitOptions{Message: "   "}); err == nil {
		t.Fatal("empty commit message was accepted")
	}
	if _, err := service.Commit(ctx, path, CommitOptions{Message: "nothing staged", Author: testSignature()}); !errors.Is(err, ErrNoStagedChanges) {
		t.Fatalf("unstaged commit error = %v", err)
	}
	status, err := service.Status(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if status.Branch != "master" || len(status.Files) != 3 {
		t.Fatalf("status = %#v", status)
	}
	if err := service.Stage(ctx, path, "src/App.java", "src/New.java", "README.md"); err != nil {
		t.Fatal(err)
	}
	hash, err := service.Commit(ctx, path, CommitOptions{Message: "add features", Author: testSignature()})
	if err != nil {
		t.Fatal(err)
	}
	status, err = service.Status(ctx, path)
	if err != nil || len(status.Files) != 0 {
		t.Fatalf("status after commit = %#v, %v", status, err)
	}
	commits, err := service.Log(ctx, path, 5)
	if err != nil || len(commits) != 2 || commits[0].Hash != hash || commits[0].Message != "add features" {
		t.Fatalf("log = %#v, %v", commits, err)
	}
}

func TestServiceMapsDeletedAndRejectsUnsafeStagePaths(t *testing.T) {
	repo, path := newTestRepository(t)
	commitTestFile(t, repo, path, "old.java", "class Old {}", "initial")
	service := NewService(nil)
	if err := os.Remove(filepath.Join(path, "old.java")); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(context.Background(), path)
	if err != nil || len(status.Files) != 1 || status.Files[0].Kind != Deleted {
		t.Fatalf("deleted status = %#v, %v", status, err)
	}
	if err := service.Stage(context.Background(), path, "old.java"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../outside", "/absolute", "."} {
		if err := service.Stage(context.Background(), path, name); err == nil {
			t.Fatalf("unsafe path %q was accepted", name)
		}
	}
}

func TestServiceRequiresConfiguredIdentity(t *testing.T) {
	repo, path := newTestRepository(t)
	commitTestFile(t, repo, path, "App.java", "class App {}", "initial")
	writeRepositoryFile(t, path, "App.java", "class App { int value; }")
	service := NewService(nil)
	if err := service.Stage(context.Background(), path, "App.java"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg, err := repo.Config()
	if err != nil {
		t.Fatal(err)
	}
	cfg.User.Name = ""
	cfg.User.Email = ""
	if err := repo.SetConfig(cfg); err != nil {
		t.Fatal(err)
	}
	_, err = service.Commit(context.Background(), path, CommitOptions{Message: "missing identity"})
	if !errors.Is(err, ErrIdentityNotConfigured) || !strings.Contains(err.Error(), "user.name") || !strings.Contains(err.Error(), "user.email") {
		t.Fatalf("identity error = %v", err)
	}
}

func TestServicePushPullAndAheadBehind(t *testing.T) {
	seed, seedPath := newTestRepository(t)
	initialHash := commitTestFile(t, seed, seedPath, "App.java", "class App {}", "initial")
	remotePath := t.TempDir()
	if _, err := ggit.PlainInit(remotePath, true); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{remotePath}}); err != nil {
		t.Fatal(err)
	}
	service := NewService(nil)
	ctx := context.Background()
	if err := service.Push(ctx, seedPath, "origin"); err != nil {
		t.Fatal(err)
	}
	if err := service.Push(ctx, seedPath, "origin"); err != nil {
		t.Fatalf("up-to-date push: %v", err)
	}
	clonePath := t.TempDir()
	clone, err := ggit.PlainClone(clonePath, false, &ggit.CloneOptions{URL: remotePath})
	if err != nil {
		t.Fatal(err)
	}
	commitTestFile(t, seed, seedPath, "App.java", "class App { int value; }", "second")
	if err := service.Push(ctx, seedPath, "origin"); err != nil {
		t.Fatal(err)
	}
	if err := service.Pull(ctx, clonePath, "origin"); err != nil {
		t.Fatal(err)
	}
	cloneWorktree, err := clone.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if err := cloneWorktree.Reset(&ggit.ResetOptions{Commit: initialHash, Mode: ggit.HardReset}); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(ctx, clonePath)
	if err != nil || status.Behind != 1 || status.Ahead != 0 {
		t.Fatalf("behind status = %#v, %v", status, err)
	}
	if err := service.Pull(ctx, clonePath, "origin"); err != nil {
		t.Fatal(err)
	}
	if err := service.Pull(ctx, clonePath, "origin"); err != nil {
		t.Fatalf("up-to-date pull: %v", err)
	}
	clone, err = ggit.PlainOpen(clonePath)
	if err != nil {
		t.Fatal(err)
	}
	commitTestFile(t, clone, clonePath, "App.java", "class App { int local; }", "local")
	status, err = service.Status(ctx, clonePath)
	if err != nil || status.Ahead != 1 || status.Behind != 0 {
		t.Fatalf("ahead status = %#v, %v", status, err)
	}
}

func TestServiceCheckoutBlocksDirtyWorktreeAndTracksRemoteBranch(t *testing.T) {
	repo, path := newTestRepository(t)
	commitTestFile(t, repo, path, "App.java", "class App {}", "initial")
	service := NewService(nil)
	writeRepositoryFile(t, path, "App.java", "class App { int value; }")
	if err := service.Checkout(context.Background(), path, "feature", true); !errors.Is(err, ErrWorktreeDirty) {
		t.Fatalf("dirty checkout error = %v", err)
	}
	worktree, _ := repo.Worktree()
	if err := worktree.Reset(&ggit.ResetOptions{Mode: ggit.HardReset}); err != nil {
		t.Fatal(err)
	}
	remotePath := t.TempDir()
	if _, err := ggit.PlainClone(remotePath, true, &ggit.CloneOptions{URL: path}); err != nil {
		t.Fatal(err)
	}
	writerPath := t.TempDir()
	remoteRepo, err := ggit.PlainClone(writerPath, false, &ggit.CloneOptions{URL: remotePath})
	if err != nil {
		t.Fatal(err)
	}
	remoteWorktree, err := remoteRepo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if err := remoteWorktree.Checkout(&ggit.CheckoutOptions{Branch: plumbing.NewBranchReferenceName("feature"), Create: true}); err != nil {
		t.Fatal(err)
	}
	commitTestFile(t, remoteRepo, writerPath, "Feature.java", "class Feature {}", "feature")
	if err := remoteRepo.Push(&ggit.PushOptions{RemoteName: "origin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{remotePath}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.Fetch(&ggit.FetchOptions{RemoteName: "origin"}); err != nil {
		t.Fatal(err)
	}
	branches, err := service.Branches(context.Background(), path, false)
	if err != nil || len(branches) < 1 || branches[0].Name != "master" || !branches[0].Current {
		t.Fatalf("local branches = %#v, %v", branches, err)
	}
	if err := service.Checkout(context.Background(), path, "origin/feature", false); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(context.Background(), path)
	if err != nil || status.Branch != "feature" {
		t.Fatalf("checkout status = %#v, %v", status, err)
	}
}

func TestProgressWriterFlushesTrailingLine(t *testing.T) {
	var messages []string
	service := NewService(func(progress OperationProgress) {
		messages = append(messages, progress.Operation+": "+progress.Message)
	}).(*repositoryService)
	writer := service.newProgressWriter("Push")
	if _, err := writer.Write([]byte("first line\nlast line")); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0] != "Push: first line" {
		t.Fatalf("messages before flush = %#v", messages)
	}
	writer.flush()
	writer.flush()
	if len(messages) != 2 || messages[1] != "Push: last line" {
		t.Fatalf("messages after flush = %#v", messages)
	}
}

func TestServiceHonorsCanceledNetworkOperation(t *testing.T) {
	_, path := newTestRepository(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := NewService(nil).Push(ctx, path, "origin"); !errors.Is(err, context.Canceled) {
		t.Fatalf("push cancellation = %v", err)
	}
}
