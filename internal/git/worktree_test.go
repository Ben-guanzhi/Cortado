package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ggit "github.com/go-git/go-git/v5"
)

func TestWorktreeAddListAndRemove(t *testing.T) {
	repo, path := newTestRepository(t)
	sig := testSignature()
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	writeRepositoryFile(t, path, "src/App.java", "class App {}")
	if _, err := worktree.Add("src/App.java"); err != nil {
		t.Fatal(err)
	}
	if _, err := worktree.Commit("initial", &ggit.CommitOptions{Author: &sig}); err != nil {
		t.Fatal(err)
	}

	service := NewService(nil)
	ctx := context.Background()

	list, err := service.Worktrees(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Branch != "master" {
		t.Fatalf("initial worktrees = %+v", list)
	}

	target := filepath.Join(t.TempDir(), "wip")
	info, err := service.AddWorktree(ctx, path, target, WorktreeAddOptions{Branch: "master"})
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "wip" || info.Branch != "master" {
		t.Fatalf("add info = %+v", info)
	}
	gitFile, err := os.ReadFile(filepath.Join(target, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(gitFile), "gitdir: ") {
		t.Fatalf("worktree .git file = %q", gitFile)
	}
	content, err := os.ReadFile(filepath.Join(target, "src", "App.java"))
	if err != nil || strings.TrimSpace(string(content)) != "class App {}" {
		t.Fatalf("worktree content = %q, %v", content, err)
	}

	list, err = service.Worktrees(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[1].Path != target {
		t.Fatalf("worktrees after add = %+v", list)
	}

	if err := service.RemoveWorktree(ctx, path, target, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("worktree dir still exists: %v", err)
	}
	list, err = service.Worktrees(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("worktrees after remove = %+v", list)
	}
}

func TestWorktreeCreateBranchAndDetach(t *testing.T) {
	repo, path := newTestRepository(t)
	sig := testSignature()
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	writeRepositoryFile(t, path, "a.txt", "one")
	if _, err := worktree.Add("a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := worktree.Commit("initial", &ggit.CommitOptions{Author: &sig}); err != nil {
		t.Fatal(err)
	}

	service := NewService(nil)
	ctx := context.Background()

	// Create a new branch from HEAD in a fresh worktree.
	target := filepath.Join(t.TempDir(), "feature")
	if _, err := service.AddWorktree(ctx, path, target, WorktreeAddOptions{Branch: "feature", CreateBranch: true}); err != nil {
		t.Fatal(err)
	}
	list, err := service.Worktrees(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, info := range list {
		if info.Branch == "feature" {
			found = true
		}
	}
	if !found {
		t.Fatalf("feature branch missing from %+v", list)
	}

	if _, err := service.AddWorktree(ctx, path, filepath.Join(t.TempDir(), "detached"), WorktreeAddOptions{Detach: true}); err != nil {
		t.Fatal(err)
	}
	list, err = service.Worktrees(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	detached := 0
	for _, info := range list {
		if info.Detached {
			detached++
		}
	}
	if detached != 1 {
		t.Fatalf("detached worktrees = %d in %+v", detached, list)
	}
}

func TestWorktreeRejectsBadTargets(t *testing.T) {
	repo, path := newTestRepository(t)
	sig := testSignature()
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	writeRepositoryFile(t, path, "a.txt", "one")
	if _, err := worktree.Add("a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := worktree.Commit("initial", &ggit.CommitOptions{Author: &sig}); err != nil {
		t.Fatal(err)
	}

	service := NewService(nil)
	ctx := context.Background()

	if _, err := service.AddWorktree(ctx, path, path, WorktreeAddOptions{Branch: "master"}); err == nil {
		t.Fatal("expected error adding worktree inside the main repo")
	}
	if _, err := service.AddWorktree(ctx, path, filepath.Join(path, "sub"), WorktreeAddOptions{Branch: "master"}); err == nil {
		t.Fatal("expected error adding worktree inside the main repo subdir")
	}
	if _, err := service.AddWorktree(ctx, path, filepath.Join(t.TempDir(), "new-branch"), WorktreeAddOptions{Branch: "nope"}); err == nil {
		t.Fatal("expected error for missing branch")
	}
	if err := service.RemoveWorktree(ctx, path, path, false); err == nil {
		t.Fatal("expected error removing the main worktree")
	}
	if err := service.RemoveWorktree(ctx, path, "does-not-exist", false); err == nil {
		t.Fatal("expected error removing unknown worktree")
	}
}

func TestWorktreeRemoveUnknownKeepsMainHealthy(t *testing.T) {
	repo, path := newTestRepository(t)
	sig := testSignature()
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	writeRepositoryFile(t, path, "a.txt", "one")
	if _, err := worktree.Add("a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := worktree.Commit("initial", &ggit.CommitOptions{Author: &sig}); err != nil {
		t.Fatal(err)
	}
	if err := (&repositoryService{}).RemoveWorktree(context.Background(), path, "ghost", false); err == nil {
		t.Fatal("expected error for unknown worktree")
	}
	if _, err := repo.Worktree(); err != nil {
		t.Fatalf("main worktree broken after failed remove: %v", err)
	}
}
