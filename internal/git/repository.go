package git

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	ggit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

const (
	RemoteOperationTimeout = 30 * time.Second
	MaxHistory             = 50
)

var (
	ErrIdentityNotConfigured = errors.New("Git identity is not configured; set global user.name and user.email")
	ErrNoStagedChanges       = errors.New("no staged changes to commit")
	ErrWorktreeDirty         = errors.New("worktree contains uncommitted changes; commit or discard them before switching branches")
	ErrConflicts             = errors.New("Git conflicts detected; resolve them in the editor, then stage the files with Git Add")
)

type repositoryService struct {
	progress ProgressHandler
}

func NewService(progress ProgressHandler) Service {
	return &repositoryService{progress: progress}
}

func (s *repositoryService) Init(ctx context.Context, repoPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := ggit.PlainInit(repoPath, false)
	if err != nil {
		return fmt.Errorf("initialize Git repository: %w", err)
	}
	return nil
}

func (s *repositoryService) Status(ctx context.Context, repoPath string) (RepositoryStatus, error) {
	if err := ctx.Err(); err != nil {
		return RepositoryStatus{}, err
	}
	repo, worktree, err := openRepository(repoPath)
	if err != nil {
		return RepositoryStatus{}, err
	}
	status, err := worktree.Status()
	if err != nil {
		return RepositoryStatus{}, fmt.Errorf("read Git status: %w", err)
	}
	result := RepositoryStatus{Branch: currentBranch(repo)}
	for name, file := range status {
		if file.Staging == ggit.Unmodified && file.Worktree == ggit.Unmodified {
			continue
		}
		result.Files = append(result.Files, FileChange{Path: name, Kind: changeKind(file)})
	}
	sort.Slice(result.Files, func(i, j int) bool { return result.Files[i].Path < result.Files[j].Path })
	if head, err := repo.Head(); err == nil && head.Name().IsBranch() {
		tracking := plumbing.NewRemoteReferenceName("origin", head.Name().Short())
		if remote, err := repo.Remote("origin"); err == nil {
			for _, refspec := range remote.Config().Fetch {
				if refspec.Match(head.Name()) {
					tracking = refspec.Dst(head.Name())
					break
				}
			}
		}
		if remoteHead, err := repo.Reference(tracking, true); err == nil {
			result.Ahead, result.Behind = aheadBehind(repo, head.Hash(), remoteHead.Hash())
		}
	}
	return result, nil
}

func (s *repositoryService) Stage(ctx context.Context, repoPath string, paths ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("no files selected")
	}
	_, worktree, err := openRepository(repoPath)
	if err != nil {
		return err
	}
	for _, name := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := validateWorktreePath(name); err != nil {
			return err
		}
		if _, err := worktree.Add(filepath.ToSlash(name)); err != nil {
			return fmt.Errorf("stage %q: %w", name, err)
		}
	}
	return nil
}

func (s *repositoryService) Commit(ctx context.Context, repoPath string, options CommitOptions) (plumbing.Hash, error) {
	if err := ctx.Err(); err != nil {
		return plumbing.ZeroHash, err
	}
	message := strings.TrimSpace(options.Message)
	if message == "" {
		return plumbing.ZeroHash, errors.New("commit message is required")
	}
	repo, worktree, err := openRepository(repoPath)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	status, err := worktree.Status()
	if err != nil {
		return plumbing.ZeroHash, fmt.Errorf("read Git status: %w", err)
	}
	staged := false
	for _, file := range status {
		if file.Staging != ggit.Unmodified && file.Staging != ggit.Untracked {
			staged = true
			break
		}
	}
	if !staged {
		return plumbing.ZeroHash, ErrNoStagedChanges
	}
	author := options.Author
	if author.Name == "" || author.Email == "" {
		cfg, configErr := repo.ConfigScoped(config.GlobalScope)
		if configErr != nil {
			return plumbing.ZeroHash, fmt.Errorf("read Git identity: %w", configErr)
		}
		if author.Name == "" {
			author.Name = cfg.User.Name
		}
		if author.Email == "" {
			author.Email = cfg.User.Email
		}
		if strings.TrimSpace(author.Name) == "" || strings.TrimSpace(author.Email) == "" {
			return plumbing.ZeroHash, ErrIdentityNotConfigured
		}
	}
	if author.When.IsZero() {
		author.When = time.Now()
	}
	hash, err := worktree.Commit(message, &ggit.CommitOptions{Author: &author})
	if err != nil {
		return plumbing.ZeroHash, fmt.Errorf("create Git commit: %w", err)
	}
	return hash, nil
}

func (s *repositoryService) Push(ctx context.Context, repoPath, remote string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	remote, err := normalizeRemote(remote)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, RemoteOperationTimeout)
	defer cancel()
	repo, _, err := openRepository(repoPath)
	if err != nil {
		return err
	}
	s.notify("Push", "connecting to "+remote)
	progress := s.newProgressWriter("Push")
	err = repo.PushContext(ctx, &ggit.PushOptions{RemoteName: remote, Progress: progress})
	progress.flush()
	if errors.Is(err, ggit.NoErrAlreadyUpToDate) {
		s.notify("Push", "already up to date")
		return nil
	}
	if err != nil {
		return fmt.Errorf("push to %q (use SSH or cached HTTPS credentials): %w", remote, err)
	}
	s.notify("Push", "completed")
	return nil
}

func (s *repositoryService) Pull(ctx context.Context, repoPath, remote string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	remote, err := normalizeRemote(remote)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, RemoteOperationTimeout)
	defer cancel()
	_, worktree, err := openRepository(repoPath)
	if err != nil {
		return err
	}
	s.notify("Pull", "connecting to "+remote)
	progress := s.newProgressWriter("Pull")
	err = worktree.PullContext(ctx, &ggit.PullOptions{RemoteName: remote, Progress: progress})
	progress.flush()
	if errors.Is(err, ggit.NoErrAlreadyUpToDate) {
		s.notify("Pull", "already up to date")
		return nil
	}
	if err != nil {
		status, statusErr := worktree.Status()
		if statusErr == nil {
			var conflicts []string
			for name, file := range status {
				if changeKind(file) == Conflict {
					conflicts = append(conflicts, name)
				}
			}
			if len(conflicts) > 0 {
				return fmt.Errorf("%w: %s", ErrConflicts, strings.Join(conflicts, ", "))
			}
		}
		return fmt.Errorf("pull from %q (use SSH or cached HTTPS credentials): %w", remote, err)
	}
	s.notify("Pull", "completed")
	return nil
}

func (s *repositoryService) Checkout(ctx context.Context, repoPath, branch string, create bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return errors.New("branch name is required")
	}
	repo, worktree, err := openRepository(repoPath)
	if err != nil {
		return err
	}
	status, err := worktree.Status()
	if err != nil {
		return fmt.Errorf("read Git status: %w", err)
	}
	if !status.IsClean() {
		return ErrWorktreeDirty
	}
	checkout := &ggit.CheckoutOptions{Branch: plumbing.NewBranchReferenceName(branch), Create: create}
	if !create && strings.Contains(branch, "/") {
		if _, err := repo.Reference(plumbing.NewBranchReferenceName(branch), true); err == nil {
			return worktree.Checkout(checkout)
		}
		parts := strings.SplitN(branch, "/", 2)
		remoteRef := plumbing.NewRemoteReferenceName(parts[0], parts[1])
		if ref, err := repo.Reference(remoteRef, true); err == nil {
			checkout.Create = true
			checkout.Hash = ref.Hash()
			checkout.Branch = plumbing.NewBranchReferenceName(parts[1])
		}
	}
	if err := worktree.Checkout(checkout); err != nil {
		return fmt.Errorf("checkout branch %q: %w", branch, err)
	}
	return nil
}

func (s *repositoryService) Branches(ctx context.Context, repoPath string, includeRemote bool) ([]BranchInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	repo, _, err := openRepository(repoPath)
	if err != nil {
		return nil, err
	}
	current := currentBranch(repo)
	iter, err := repo.Branches()
	if err != nil {
		return nil, fmt.Errorf("list local branches: %w", err)
	}
	var branches []BranchInfo
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := ref.Name().Short()
		branches = append(branches, BranchInfo{Name: name, Hash: ref.Hash(), Current: name == current})
		return nil
	})
	iter.Close()
	if err != nil {
		return nil, err
	}
	if includeRemote {
		ctx, cancel := context.WithTimeout(ctx, RemoteOperationTimeout)
		defer cancel()
		remotes, err := repo.Remotes()
		if err != nil {
			return nil, err
		}
		for _, remote := range remotes {
			refs, listErr := remote.ListContext(ctx, &ggit.ListOptions{})
			if listErr != nil {
				return nil, fmt.Errorf("list remote branches on %q: %w", remote.Config().Name, listErr)
			}
			for _, ref := range refs {
				if ref.Name().IsBranch() && ref.Name() != plumbing.HEAD {
					branches = append(branches, BranchInfo{Name: ref.Name().Short(), Remote: remote.Config().Name, Hash: ref.Hash()})
				}
			}
		}
	}
	sort.Slice(branches, func(i, j int) bool {
		if branches[i].Current != branches[j].Current {
			return branches[i].Current
		}
		return branches[i].Name < branches[j].Name
	})
	return branches, nil
}

func (s *repositoryService) Log(ctx context.Context, repoPath string, limit int) ([]CommitInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > MaxHistory {
		limit = MaxHistory
	}
	repo, _, err := openRepository(repoPath)
	if err != nil {
		return nil, err
	}
	iter, err := repo.Log(&ggit.LogOptions{Order: ggit.LogOrderCommitterTime})
	if err != nil {
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("read Git history: %w", err)
	}
	defer iter.Close()
	commits := make([]CommitInfo, 0, limit)
	for len(commits) < limit {
		commit, nextErr := iter.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return nil, fmt.Errorf("read Git history: %w", nextErr)
		}
		commits = append(commits, CommitInfo{Hash: commit.Hash, Author: commit.Author.Name, Message: commit.Message, Time: commit.Committer.When, Parents: parentHashes(commit)})
	}
	return commits, nil
}

// parentHashes collects the parent hashes of a commit.
func parentHashes(commit *object.Commit) []plumbing.Hash {
	hashes := make([]plumbing.Hash, 0, commit.NumParents())
	iter := commit.Parents()
	if iter == nil {
		return hashes
	}
	for {
		parent, err := iter.Next()
		if err != nil {
			break
		}
		hashes = append(hashes, parent.Hash)
	}
	iter.Close()
	return hashes
}

func openRepository(path string) (*ggit.Repository, *ggit.Worktree, error) {
	repo, err := ggit.PlainOpenWithOptions(path, &ggit.PlainOpenOptions{DetectDotGit: true})
	if err != nil {
		return nil, nil, fmt.Errorf("open Git repository at %q: %w", path, err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return nil, nil, fmt.Errorf("open Git worktree: %w", err)
	}
	return repo, worktree, nil
}

func currentBranch(repo *ggit.Repository) string {
	head, err := repo.Head()
	if err == nil && head.Name().IsBranch() {
		return head.Name().Short()
	}
	if ref, err := repo.Reference(plumbing.HEAD, false); err == nil && ref.Name().IsBranch() {
		return ref.Name().Short()
	}
	return "HEAD"
}

func changeKind(file *ggit.FileStatus) ChangeKind {
	if file.Staging == ggit.UpdatedButUnmerged || file.Worktree == ggit.UpdatedButUnmerged {
		return Conflict
	}
	if file.Staging == ggit.Added || file.Staging == ggit.Modified || file.Staging == ggit.Renamed || file.Staging == ggit.Copied {
		return Staged
	}
	if file.Worktree == ggit.Untracked || file.Staging == ggit.Untracked {
		return Untracked
	}
	if file.Worktree == ggit.Deleted || file.Staging == ggit.Deleted {
		return Deleted
	}
	return Modified
}

func aheadBehind(repo *ggit.Repository, local, remote plumbing.Hash) (ahead, behind int) {
	if local == remote {
		return 0, 0
	}
	localCommit, err := repo.CommitObject(local)
	if err != nil {
		return 0, 0
	}
	remoteCommit, err := repo.CommitObject(remote)
	if err != nil {
		return 0, 0
	}
	if ancestor, _ := localCommit.IsAncestor(remoteCommit); ancestor {
		behind = reachableCount(repo, remote, local)
		return 0, behind
	}
	if ancestor, _ := remoteCommit.IsAncestor(localCommit); ancestor {
		ahead = reachableCount(repo, local, remote)
		return ahead, 0
	}
	return 0, 0
}

func reachableCount(repo *ggit.Repository, from, until plumbing.Hash) int {
	seen := map[plumbing.Hash]struct{}{until: {}}
	queue := []plumbing.Hash{from}
	count := 0
	for len(queue) > 0 {
		hash := queue[0]
		queue = queue[1:]
		if _, ok := seen[hash]; ok {
			continue
		}
		seen[hash] = struct{}{}
		commit, err := repo.CommitObject(hash)
		if err != nil {
			return 0
		}
		count++
		queue = append(queue, commit.ParentHashes...)
	}
	return count
}

func normalizeRemote(remote string) (string, error) {
	if remote == "" {
		return "origin", nil
	}
	if strings.TrimSpace(remote) == "" {
		return "", errors.New("remote name is invalid")
	}
	return remote, nil
}

func validateWorktreePath(name string) error {
	if name == "" || filepath.IsAbs(name) || filepath.VolumeName(name) != "" {
		return fmt.Errorf("invalid worktree path %q", name)
	}
	cleaned := filepath.Clean(name)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path %q is outside the worktree", name)
	}
	return nil
}

type progressWriter struct {
	mu        sync.Mutex
	pending   strings.Builder
	handler   ProgressHandler
	operation string
}

func (s *repositoryService) newProgressWriter(operation string) *progressWriter {
	return &progressWriter{handler: s.progress, operation: operation}
}

func (w *progressWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	message := strings.TrimSpace(w.pending.String())
	w.pending.Reset()
	if message != "" && w.handler != nil {
		w.handler(OperationProgress{Operation: w.operation, Message: message})
	}
}

func (w *progressWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending.Write(data)
	for {
		text := w.pending.String()
		index := strings.LastIndexByte(text, '\n')
		if index < 0 {
			break
		}
		message := strings.TrimSpace(text[:index])
		w.pending.Reset()
		w.pending.WriteString(text[index+1:])
		if message != "" && w.handler != nil {
			w.handler(OperationProgress{Operation: w.operation, Message: message})
		}
	}
	return len(data), nil
}

func (s *repositoryService) notify(operation, message string) {
	if s.progress != nil {
		s.progress(OperationProgress{Operation: operation, Message: message})
	}
}

var _ Service = (*repositoryService)(nil)
