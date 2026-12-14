package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
)

func TestStashSavesAndPopRestores(t *testing.T) {
	repo, path := newTestRepository(t)
	commitTestFile(t, repo, path, "src/App.java", "class App {}", "initial")
	service := NewService(nil)
	ctx := context.Background()

	writeRepositoryFile(t, path, "src/App.java", "class App { int value; }")
	writeRepositoryFile(t, path, "src/New.java", "class New {}")

	hash, err := service.Stash(ctx, path, StashOptions{Author: testSignature()})
	if err != nil {
		t.Fatal(err)
	}
	if hash == plumbing.ZeroHash {
		t.Fatal("stash produced no commit")
	}
	// The worktree must be clean apart from the still-untracked file.
	status, err := service.Status(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Files) != 1 || status.Files[0].Path != "src/New.java" {
		t.Fatalf("status after stash = %#v, want only untracked src/New.java", status.Files)
	}
	if content, readErr := os.ReadFile(filepath.Join(path, "src", "App.java")); readErr != nil || string(content) != "class App {}" {
		t.Fatalf("worktree was not reset after stash: %q, %v", content, readErr)
	}

	infos, err := service.Stashes(ctx, path)
	if err != nil || len(infos) != 1 {
		t.Fatalf("stashes = %#v, %v", infos, err)
	}
	if infos[0].Message != "WIP on master" {
		t.Fatalf("stash message = %q", infos[0].Message)
	}

	if err := service.StashPop(ctx, path, 0); err != nil {
		t.Fatal(err)
	}
	status, err = service.Status(ctx, path)
	if err != nil || len(status.Files) != 2 {
		t.Fatalf("status after pop = %#v, %v", status, err)
	}
	infos, err = service.Stashes(ctx, path)
	if err != nil || len(infos) != 0 {
		t.Fatalf("stashes after pop = %#v, %v", infos, err)
	}
}

func TestStashChainPopOlderAndDrop(t *testing.T) {
	repo, path := newTestRepository(t)
	commitTestFile(t, repo, path, "a.txt", "one", "initial")
	service := NewService(nil)
	ctx := context.Background()

	writeRepositoryFile(t, path, "a.txt", "two")
	if _, err := service.Stash(ctx, path, StashOptions{Message: "first wip", Author: testSignature()}); err != nil {
		t.Fatal(err)
	}
	writeRepositoryFile(t, path, "a.txt", "three")
	if _, err := service.Stash(ctx, path, StashOptions{Message: "second wip", Author: testSignature()}); err != nil {
		t.Fatal(err)
	}

	infos, err := service.Stashes(ctx, path)
	if err != nil || len(infos) != 2 {
		t.Fatalf("stashes = %#v, %v", infos, err)
	}
	if infos[0].Message != "second wip" || infos[1].Message != "first wip" {
		t.Fatalf("stash order = %q then %q, want newest first", infos[0].Message, infos[1].Message)
	}

	// Popping the older entry restores "two" and drops only that entry.
	if err := service.StashPop(ctx, path, 1); err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(filepath.Join(path, "a.txt")); string(content) != "two" {
		t.Fatalf("content after older pop = %q, want two", content)
	}
	infos, err = service.Stashes(ctx, path)
	if err != nil || len(infos) != 1 || infos[0].Message != "second wip" {
		t.Fatalf("stashes after older pop = %#v, %v", infos, err)
	}

	if err := service.StashDrop(ctx, path, 0); err != nil {
		t.Fatal(err)
	}
	// refs/stash is gone entirely after dropping the last entry.
	infos, err = service.Stashes(ctx, path)
	if err != nil || len(infos) != 0 {
		t.Fatalf("stashes after final drop = %#v, %v", infos, err)
	}
}

func TestStashRejectsCleanWorktreeAndBadIndex(t *testing.T) {
	repo, path := newTestRepository(t)
	commitTestFile(t, repo, path, "a.txt", "one", "initial")
	service := NewService(nil)
	ctx := context.Background()

	if _, err := service.Stash(ctx, path, StashOptions{Author: testSignature()}); err == nil {
		t.Fatal("stash on a clean worktree must fail")
	} else if !strings.Contains(err.Error(), "nothing to stash") {
		t.Fatalf("clean stash error = %v, want nothing-to-stash", err)
	}
	status, err := service.Status(ctx, path)
	if err != nil || len(status.Files) != 0 {
		t.Fatalf("status = %#v, %v", status, err)
	}

	if err := service.StashPop(ctx, path, 0); !errors.Is(err, ErrInvalidStashIndex) {
		t.Fatalf("pop on missing stash = %v, want ErrInvalidStashIndex", err)
	}
	if _, err := service.Stashes(ctx, path); err != nil {
		t.Fatalf("stashes on empty repo = %v", err)
	}
}

func TestStashIncludesUntracked(t *testing.T) {
	repo, path := newTestRepository(t)
	commitTestFile(t, repo, path, "a.txt", "one", "initial")
	service := NewService(nil)
	ctx := context.Background()

	writeRepositoryFile(t, path, "a.txt", "two")
	writeRepositoryFile(t, path, "new.txt", "fresh")
	if _, err := service.Stash(ctx, path, StashOptions{IncludeUntracked: true, Author: testSignature()}); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(ctx, path)
	if err != nil || len(status.Files) != 0 {
		t.Fatalf("status after untracked stash = %#v, %v", status, err)
	}
	if err := service.StashPop(ctx, path, 0); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.txt", "new.txt"} {
		if _, err := os.Stat(filepath.Join(path, name)); err != nil {
			t.Fatalf("%s missing after pop: %v", name, err)
		}
	}
}
