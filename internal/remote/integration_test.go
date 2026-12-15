package remote

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ggit "github.com/go-git/go-git/v5"

	"gide/internal/git"
	"gide/internal/lsp"
	"gide/internal/remoteproto"
	"gide/internal/remoteserver"
)

// newRemoteFixture wires one gide-server process against one protocol
// client over in-memory pipes and returns both ends plus a temp project
// containing one committed file. done reports server exit.
func newRemoteFixture(t *testing.T) (*Client, chan error, string, func()) {
	t.Helper()
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "hello.txt"), []byte("hello remote\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := initGitRepository(project); err != nil {
		t.Fatal(err)
	}

	// client -> server (server reads), server -> client (client reads).
	clientToServerR, clientToServerW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	serverToClientR, serverToClientW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	server, err := remoteserver.New(project, serverToClientW)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- server.Serve(context.Background(), clientToServerR, serverToClientW)
	}()

	client, err := Open(context.Background(), "unused", project, withStreams(clientToServerW, serverToClientR))
	if err != nil {
		t.Fatal(err)
	}
	cleanup := func() {
		if err := client.Close(); err != nil {
			t.Log(err)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Log("server did not exit in time")
		}
		if err := server.Close(context.Background()); err != nil {
			t.Log(err)
		}
	}
	return client, done, project, cleanup
}

// TestRemoteFileRoundtrip covers remote.file.read/write/list/stat through
// one protocol round trip each, plus the path sandbox.
func TestRemoteFileRoundtrip(t *testing.T) {
	client, _, project, cleanup := newRemoteFixture(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	file := filepath.Join(project, "hello.txt")
	content, err := NewFileAccess(client).Read(ctx, file)
	if err != nil || string(content) != "hello remote\n" {
		t.Fatalf("read = %q, %v", content, err)
	}
	info, err := NewFileAccess(client).Stat(ctx, file)
	if err != nil || !info.Exists || info.IsDir {
		t.Fatalf("stat = %+v, %v", info, err)
	}
	if err := NewFileAccess(client).Write(ctx, file, []byte("rewritten\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	content, err = NewFileAccess(client).Read(ctx, file)
	if err != nil || string(content) != "rewritten\n" {
		t.Fatalf("read after write = %q, %v", content, err)
	}
	files, err := NewFileLister(client).List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(files) != 1 || files[0] != "hello.txt" {
		t.Fatalf("list = %v", files)
	}
	// Protocol sandbox: escaping the project root is rejected (1003).
	if _, err := NewFileAccess(client).Read(ctx, "../../gide.go"); err == nil {
		t.Fatal("path escape must be rejected")
	}
}

// TestRemoteGitRoundtrip covers status/stage/commit/log/stash/worktrees.
func TestRemoteGitRoundtrip(t *testing.T) {
	client, _, project, cleanup := newRemoteFixture(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	service := NewGitService(client, nil)
	status, err := service.Status(ctx, "project")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.Branch == "" {
		t.Fatal("status branch is empty")
	}
	// Modify the file so the next commit has staged changes.
	if err := NewFileAccess(client).Write(ctx, filepath.Join(project, "hello.txt"), []byte("changed\n")); err != nil {
		t.Fatalf("modify: %v", err)
	}
	if err := service.Stage(ctx, "project", "hello.txt"); err != nil {
		t.Fatalf("stage: %v", err)
	}
	hash, err := service.Commit(ctx, "project", git.CommitOptions{Message: "second"})
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if hash.String() == "0000000000000000000000000000000000000000" {
		t.Fatal("commit returned the zero hash")
	}
	commits, err := service.Log(ctx, "project", 5)
	if err != nil {
		t.Fatalf("log: %v", err)
	}
	if len(commits) < 1 || commits[0].Message != "second" {
		t.Fatalf("log = %+v", commits)
	}
	if commits[0].Time.IsZero() {
		t.Fatal("commit time is zero")
	}
	// Stash needs dirty state: modify again before stashing.
	if err := NewFileAccess(client).Write(ctx, filepath.Join(project, "hello.txt"), []byte("dirty\n")); err != nil {
		t.Fatalf("modify again: %v", err)
	}
	if err := service.Stage(ctx, "project", "hello.txt"); err != nil {
		t.Fatalf("stage again: %v", err)
	}
	if _, err := service.Stash(ctx, "project", git.StashOptions{}); err != nil {
		t.Fatalf("stash: %v", err)
	}
	stashes, err := service.Stashes(ctx, "project")
	if err != nil || len(stashes) != 1 {
		t.Fatalf("stashes = %+v, %v", stashes, err)
	}
	if err := service.StashPop(ctx, "project", 0); err != nil {
		t.Fatalf("stash pop: %v", err)
	}
	worktrees, err := service.Worktrees(ctx, "project")
	if err != nil || len(worktrees) != 1 {
		t.Fatalf("worktrees = %+v, %v", worktrees, err)
	}
	if _, err := service.AddWorktree(ctx, "project", filepath.Join(project, "..", "wt"), git.WorktreeAddOptions{CreateBranch: true, Branch: "topic"}); err != nil {
		t.Fatalf("add worktree: %v", err)
	}
	worktrees, err = service.Worktrees(ctx, "project")
	if err != nil || len(worktrees) != 2 {
		t.Fatalf("worktrees after add = %+v, %v", worktrees, err)
	}
	if err := service.RemoveWorktree(ctx, "project", filepath.Join(project, "..", "wt"), false); err != nil {
		t.Fatalf("remove worktree: %v", err)
	}
	// Unsupported operations report a typed error, not a crash.
	if err := service.Push(ctx, "project", "origin"); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("push = %v", err)
	}
}

// TestRemoteLSPNonJavaProject covers lazy activation: a project without
// Java content never starts a language server, and document sync is
// rejected with a protocol error instead of a nil dereference.
func TestRemoteLSPNonJavaProject(t *testing.T) {
	client, _, _, cleanup := newRemoteFixture(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	languageServer := NewLanguageServer(client)
	if err := languageServer.Activate(ctx); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if state := languageServer.ActivationState(); state != lsp.NotChecked {
		t.Fatalf("activation state = %v, want not-checked", state)
	}
	if err := languageServer.DidOpen(ctx, lsp.Document{
		URI: "file:///tmp/hello.txt", LanguageID: "java", Version: 1, Text: "class A {}\n",
	}); err == nil {
		t.Fatal("didOpen on a non-Java project must fail")
	}
}

// TestRemoteVersionHandshake verifies the handshake reports a usable
// protocol version for a client that speaks v1.
func TestRemoteVersionHandshake(t *testing.T) {
	client, _, _, cleanup := newRemoteFixture(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := client.Call(ctx, remoteproto.MethodLSPActivate, nil); err != nil {
		t.Fatalf("call after handshake: %v", err)
	}
}

// initGitRepository creates a repository in dir with one committed file.
func initGitRepository(dir string) error {
	repo, err := ggit.PlainInit(dir, false)
	if err != nil {
		return err
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return err
	}
	if _, err := worktree.Add("hello.txt"); err != nil {
		return err
	}
	_, err = worktree.Commit("initial", &ggit.CommitOptions{})
	return err
}
