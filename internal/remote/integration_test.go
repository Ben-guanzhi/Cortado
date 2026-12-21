package remote

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	ggit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"

	"gide/internal/git"
	"gide/internal/lsp"
	"gide/internal/remoteproto"
	"gide/internal/remoteserver"
)

// newRemoteFixture wires one gide-server per session spawn (real child
// process handle kept for crash simulation) against protocol clients over
// in-memory pipes, and returns the reconnectable session plus a temp
// project containing one committed file.
func newRemoteFixture(t *testing.T) (*Session, string, func(), func()) {
	t.Helper()
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "hello.txt"), []byte("hello remote\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := initGitRepository(project); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	releases := make([]func(), 0, 2)
	var crash func()
	session := NewSession(func(ctx context.Context) (*Client, error) {
		// client -> server (server reads), server -> client (client reads).
		clientToServerR, clientToServerW, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		serverToClientR, serverToClientW, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		server, err := remoteserver.New(project, serverToClientW)
		if err != nil {
			return nil, err
		}
		done := make(chan error, 1)
		go func() {
			done <- server.Serve(ctx, clientToServerR, serverToClientW)
		}()
		client, err := Open(ctx, "unused", project, withStreams(clientToServerW, serverToClientR))
		if err != nil {
			return nil, err
		}
		release := func() {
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
		// crash simulates a dead server process: the write end of the
		// server->client pipe closes without a shutdown notification,
		// exactly like a killed child (P3-3 disconnect path).
		simulatedCrash := func() {
			_ = serverToClientW.Close()
		}
		mu.Lock()
		releases = append(releases, release)
		crash = simulatedCrash
		mu.Unlock()
		return client, nil
	})
	if err := session.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	cleanup := func() {
		if err := session.Close(); err != nil {
			t.Log(err)
		}
		mu.Lock()
		releases := append([]func(){}, releases...)
		mu.Unlock()
		for _, release := range releases {
			release()
		}
	}
	return session, project, cleanup, func() {
		mu.Lock()
		defer mu.Unlock()
		if crash != nil {
			crash()
		}
	}
}

// TestRemoteFileRoundtrip covers remote.file.read/write/list/stat through
// one protocol round trip each, plus the path sandbox.
func TestRemoteFileRoundtrip(t *testing.T) {
	session, project, cleanup, _ := newRemoteFixture(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	file := filepath.Join(project, "hello.txt")
	content, err := NewFileAccess(session).Read(ctx, file)
	if err != nil || string(content) != "hello remote\n" {
		t.Fatalf("read = %q, %v", content, err)
	}
	info, err := NewFileAccess(session).Stat(ctx, file)
	if err != nil || !info.Exists || info.IsDir {
		t.Fatalf("stat = %+v, %v", info, err)
	}
	if err := NewFileAccess(session).Write(ctx, file, []byte("rewritten\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	content, err = NewFileAccess(session).Read(ctx, file)
	if err != nil || string(content) != "rewritten\n" {
		t.Fatalf("read after write = %q, %v", content, err)
	}
	files, err := NewFileLister(session).List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(files) != 1 || files[0] != "hello.txt" {
		t.Fatalf("list = %v", files)
	}
	// Protocol sandbox: escaping the project root is rejected (1003).
	if _, err := NewFileAccess(session).Read(ctx, "../../gide.go"); err == nil {
		t.Fatal("path escape must be rejected")
	}
}

// TestRemoteGitRoundtrip covers status/stage/commit/log/stash/worktrees.
func TestRemoteGitRoundtrip(t *testing.T) {
	session, project, cleanup, _ := newRemoteFixture(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	service := NewGitService(session, nil)
	status, err := service.Status(ctx, "project")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.Branch == "" {
		t.Fatal("status branch is empty")
	}
	// Modify the file so the next commit has staged changes.
	if err := NewFileAccess(session).Write(ctx, filepath.Join(project, "hello.txt"), []byte("changed\n")); err != nil {
		t.Fatalf("modify: %v", err)
	}
	if err := service.Stage(ctx, "project", "hello.txt"); err != nil {
		t.Fatalf("stage: %v", err)
	}
	// Explicit author: CI runners have no global git identity, and
	// repositoryService.Commit falls back to global config when Author is empty.
	sig := object.Signature{Name: "Remote Test", Email: "remote@example.com", When: time.Unix(1700000001, 0)}
	hash, err := service.Commit(ctx, "project", git.CommitOptions{Message: "second", Author: sig})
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
	if err := NewFileAccess(session).Write(ctx, filepath.Join(project, "hello.txt"), []byte("dirty\n")); err != nil {
		t.Fatalf("modify again: %v", err)
	}
	if err := service.Stage(ctx, "project", "hello.txt"); err != nil {
		t.Fatalf("stage again: %v", err)
	}
	// Explicit author: CI runners have no global git identity, and
	// stashIdentity falls back to global config when Author is empty.
	stashSig := object.Signature{Name: "Remote Test", Email: "remote@example.com", When: time.Unix(1700000002, 0)}
	if _, err := service.Stash(ctx, "project", git.StashOptions{Author: stashSig}); err != nil {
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

// TestRemoteWorktreePathValidation covers handler-side hardening: the
// checkout path must be non-empty and must not be the project root itself
// (that would clobber the server's own working tree). Relative paths
// resolve against the project root; sibling checkouts stay allowed.
func TestRemoteWorktreePathValidation(t *testing.T) {
	session, project, cleanup, _ := newRemoteFixture(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	service := NewGitService(session, nil)

	if _, err := service.AddWorktree(ctx, "project", "", git.WorktreeAddOptions{}); err == nil {
		t.Fatal("empty worktree path must be rejected")
	}
	if _, err := service.AddWorktree(ctx, "project", project, git.WorktreeAddOptions{}); err == nil {
		t.Fatal("worktree path equal to the project root must be rejected")
	}

	// A relative path resolves against the project root (sibling checkout).
	worktree, err := service.AddWorktree(ctx, "project", "../wt-valid", git.WorktreeAddOptions{CreateBranch: true, Branch: "topic"})
	if err != nil {
		t.Fatalf("sibling worktree add: %v", err)
	}
	if worktree.Path == "" {
		t.Fatal("worktree path is empty")
	}
	if err := service.RemoveWorktree(ctx, "project", worktree.Name, false); err != nil {
		t.Fatalf("remove worktree: %v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(project, "..", "wt-valid"))
	if len(matches) != 0 {
		t.Fatalf("worktree directory left behind: %v", matches)
	}
}

// TestRemoteLSPNonJavaProject covers lazy activation: a project without
// Java content never starts a language server, and document sync is
// rejected with a protocol error instead of a nil dereference.
func TestRemoteLSPNonJavaProject(t *testing.T) {
	session, _, cleanup, _ := newRemoteFixture(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	languageServer := NewLanguageServer(session)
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
	session, _, cleanup, _ := newRemoteFixture(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := session.Call(ctx, remoteproto.MethodLSPActivate, nil); err != nil {
		t.Fatalf("call after handshake: %v", err)
	}
}

// TestRemoteReconnect covers disconnection detection and reconnection
// (P3-3): a crashed server is reported once through Disconnected, calls
// fail with a typed error while down, and a reconnect swaps in a fresh
// client so the very same adapters keep working.
func TestRemoteReconnect(t *testing.T) {
	session, project, cleanup, crash := newRemoteFixture(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	file := filepath.Join(project, "hello.txt")
	access := NewFileAccess(session)
	if _, err := access.Read(ctx, file); err != nil {
		t.Fatalf("read before crash: %v", err)
	}

	// Simulate a crashed server: the server pipe closes without a clean
	// shutdown notification.
	crash()
	select {
	case <-session.Disconnected():
	case <-time.After(5 * time.Second):
		t.Fatal("no disconnect reported")
	}

	// While disconnected every adapter call is a typed error, not a hang.
	if _, err := access.Read(ctx, file); err != ErrSessionDisconnected {
		t.Fatalf("read while down = %v, want ErrSessionDisconnected", err)
	}

	if err := session.Reconnect(ctx); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	content, err := access.Read(ctx, file)
	if err != nil || string(content) != "hello remote\n" {
		t.Fatalf("read after reconnect = %q, %v", content, err)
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
	// Explicit author: CI runners have no global git identity, and go-git
	// refuses a commit without one ("author field is required").
	sig := object.Signature{Name: "Remote Test", Email: "remote@example.com", When: time.Unix(1700000000, 0)}
	_, err = worktree.Commit("initial", &ggit.CommitOptions{Author: &sig})
	return err
}
