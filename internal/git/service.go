package git

import (
	"context"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

type ChangeKind uint8

const (
	Modified ChangeKind = iota + 1
	Staged
	Untracked
	Deleted
	Conflict
)

type FileChange struct {
	Path string
	Kind ChangeKind
}

type RepositoryStatus struct {
	Branch string
	Ahead  int
	Behind int
	Files  []FileChange
}

type CommitOptions struct {
	Message string
	Author  object.Signature
}

type CommitInfo struct {
	Hash    plumbing.Hash
	Author  string
	Message string
	Time    time.Time
	Parents []plumbing.Hash
}

type BranchInfo struct {
	Name    string
	Remote  string
	Hash    plumbing.Hash
	Current bool
}

type OperationProgress struct {
	Operation string
	Message   string
}

type ProgressHandler func(OperationProgress)

type Service interface {
	Init(ctx context.Context, repoPath string) error
	Status(ctx context.Context, repoPath string) (RepositoryStatus, error)
	Stage(ctx context.Context, repoPath string, paths ...string) error
	Commit(ctx context.Context, repoPath string, options CommitOptions) (plumbing.Hash, error)
	Push(ctx context.Context, repoPath, remote string) error
	Pull(ctx context.Context, repoPath, remote string) error
	Checkout(ctx context.Context, repoPath, branch string, create bool) error
	Branches(ctx context.Context, repoPath string, includeRemote bool) ([]BranchInfo, error)
	Log(ctx context.Context, repoPath string, limit int) ([]CommitInfo, error)
	Stashes(ctx context.Context, repoPath string) ([]StashInfo, error)
	Stash(ctx context.Context, repoPath string, opts StashOptions) (plumbing.Hash, error)
	StashApply(ctx context.Context, repoPath string, index int) error
	StashPop(ctx context.Context, repoPath string, index int) error
	StashDrop(ctx context.Context, repoPath string, index int) error
	Worktrees(ctx context.Context, repoPath string) ([]WorktreeInfo, error)
	AddWorktree(ctx context.Context, repoPath, path string, opts WorktreeAddOptions) (WorktreeInfo, error)
	RemoveWorktree(ctx context.Context, repoPath, nameOrPath string, force bool) error
}
