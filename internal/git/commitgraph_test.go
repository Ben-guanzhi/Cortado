package git

import (
	"context"
	"os"
	"strings"
	"testing"

	ggit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

func TestRenderCommitGraphLinear(t *testing.T) {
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
	if _, err := worktree.Commit("first", &ggit.CommitOptions{Author: &sig}); err != nil {
		t.Fatal(err)
	}
	writeRepositoryFile(t, path, "a.txt", "two")
	if _, err := worktree.Add("a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := worktree.Commit("second", &ggit.CommitOptions{Author: &sig}); err != nil {
		t.Fatal(err)
	}

	commits, err := (&repositoryService{}).Log(context.Background(), path, MaxHistory)
	if err != nil {
		t.Fatal(err)
	}
	rendered := RenderCommitGraph(commits)
	lines := strings.Split(rendered, "\n")
	if len(lines) != 2 {
		t.Fatalf("rendered lines = %d:\n%s", len(lines), rendered)
	}
	for index, line := range lines {
		if !strings.HasPrefix(line, "* ") {
			t.Fatalf("linear line %d %q should start with '* '", index, line)
		}
	}
	if !strings.Contains(lines[0], "second") || !strings.Contains(lines[1], "first") {
		t.Fatalf("linear graph out of order:\n%s", rendered)
	}
}

func TestRenderCommitGraphMerge(t *testing.T) {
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
	base, err := worktree.Commit("base", &ggit.CommitOptions{Author: &sig})
	if err != nil {
		t.Fatal(err)
	}
	// Side branch: side branch off base, one commit.
	if err := repo.Storer.SetReference(plumbing.NewHashReference(plumbing.ReferenceName("refs/heads/side"), base), ); err != nil {
		t.Fatal(err)
	}
	if err := worktree.Checkout(&ggit.CheckoutOptions{Branch: "refs/heads/side", Force: true}); err != nil {
		t.Fatal(err)
	}
	writeRepositoryFile(t, path, "a.txt", "side")
	if _, err := worktree.Add("a.txt"); err != nil {
		t.Fatal(err)
	}
	side, err := worktree.Commit("side one", &ggit.CommitOptions{Author: &sig})
	if err != nil {
		t.Fatal(err)
	}
	// Master: one commit, then merge the side branch.
	if err := worktree.Checkout(&ggit.CheckoutOptions{Branch: "refs/heads/master", Force: true}); err != nil {
		t.Fatal(err)
	}
	writeRepositoryFile(t, path, "b.txt", "master")
	if _, err := worktree.Add("b.txt"); err != nil {
		t.Fatal(err)
	}
	master, err := worktree.Commit("master one", &ggit.CommitOptions{Author: &sig})
	if err != nil {
		t.Fatal(err)
	}
	writeRepositoryFile(t, path, "merge.txt", "merged")
	if _, err := worktree.Add("merge.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := worktree.Commit("merge commit", &ggit.CommitOptions{
		Author:  &sig,
		Parents: []plumbing.Hash{master, side},
	}); err != nil {
		t.Fatal(err)
	}

	commits, err := (&repositoryService{}).Log(context.Background(), path, MaxHistory)
	if err != nil {
		t.Fatal(err)
	}
	rendered := RenderCommitGraph(commits)
	if err := os.WriteFile("D:/tmp/g2.txt", []byte(rendered), 0o644); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rendered, "merge commit") {
		t.Fatalf("merge commit missing:\n%s", rendered)
	}
	if !strings.Contains(rendered, "\\") {
		t.Fatalf("merge connector missing:\n%s", rendered)
	}
	if !strings.Contains(rendered, "side one") || !strings.Contains(rendered, "master one") {
		t.Fatalf("branch commits missing:\n%s", rendered)
	}
	lines := strings.Split(rendered, "\n")
	if len(lines) < 5 {
		t.Fatalf("expected merge graph with connector rows, got %d lines:\n%s", len(lines), rendered)
	}
}