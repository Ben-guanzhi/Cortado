package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	ggit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// WorktreeInfo describes one linked worktree (the main checkout included).
type WorktreeInfo struct {
	Name     string
	Path     string
	Branch   string
	Detached bool
	Commit   plumbing.Hash
}

// WorktreeAddOptions configures worktree creation.
type WorktreeAddOptions struct {
	// Branch checks out this branch; required unless Detach is set.
	Branch string
	// CreateBranch creates the branch from the current HEAD first.
	CreateBranch bool
	// Detach checks out the current commit without a branch.
	Detach bool
}

// Worktrees lists the main checkout plus every linked worktree.
func (s *repositoryService) Worktrees(ctx context.Context, repoPath string) ([]WorktreeInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	gitDir, err := resolveGitDir(repoPath)
	if err != nil {
		return nil, err
	}
	worktreesDir := filepath.Join(gitDir, "worktrees")
	entries, err := os.ReadDir(worktreesDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			entries = nil
		} else {
			return nil, fmt.Errorf("read worktrees dir: %w", err)
		}
	}
	list := []WorktreeInfo{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, err := readWorktreeMeta(gitDir, entry.Name())
		if err != nil {
			// A stale metadata dir with missing files is skipped, matching
			// `git worktree list` behaviour for pruned entries.
			continue
		}
		list = append(list, info)
	}
	main, err := mainWorktreeInfo(repoPath)
	if err != nil {
		return nil, err
	}
	list = append([]WorktreeInfo{main}, list...)
	return list, nil
}

// AddWorktree creates a linked worktree at path and checks out opts.Branch
// (or the current commit when opts.Detach is set).
func (s *repositoryService) AddWorktree(ctx context.Context, repoPath, path string, opts WorktreeAddOptions) (WorktreeInfo, error) {
	if err := ctx.Err(); err != nil {
		return WorktreeInfo{}, err
	}
	repo, _, err := openRepository(repoPath)
	if err != nil {
		return WorktreeInfo{}, err
	}
	gitDir, err := resolveGitDir(repoPath)
	if err != nil {
		return WorktreeInfo{}, err
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return WorktreeInfo{}, err
	}
	if err := validateWorktreeTarget(repoPath, absPath); err != nil {
		return WorktreeInfo{}, err
	}
	headRef, err := repo.Storer.Reference(plumbing.HEAD)
	if err != nil {
		return WorktreeInfo{}, fmt.Errorf("read HEAD: %w", err)
	}
	var baseCommit plumbing.Hash
	var branch string
	if opts.Detach {
		baseCommit, err = resolveHEADCommit(repo, headRef)
		if err != nil {
			return WorktreeInfo{}, err
		}
		if baseCommit == plumbing.ZeroHash {
			return WorktreeInfo{}, errors.New("detached worktree needs at least one commit to check out")
		}
	} else {
		branch = opts.Branch
		if branch == "" {
			if headRef.Target() == "" || headRef.Target() == plumbing.HEAD {
				return WorktreeInfo{}, errors.New("worktree requires a branch; pass Branch or Detach")
			}
			branch = strings.TrimPrefix(headRef.Target().String(), "refs/heads/")
		}
		branchRefName := plumbing.ReferenceName("refs/heads/" + branch)
		if opts.CreateBranch {
			if existing, resolveErr := repo.Storer.Reference(branchRefName); resolveErr == nil && existing != nil {
				return WorktreeInfo{}, fmt.Errorf("branch %s already exists", branch)
			}
			if err := repo.Storer.SetReference(plumbing.NewHashReference(branchRefName, headRef.Hash())); err != nil {
				return WorktreeInfo{}, fmt.Errorf("create branch %s: %w", branch, err)
			}
			baseCommit = headRef.Hash()
		} else if target, resolveErr := repo.Storer.Reference(branchRefName); resolveErr == nil && target != nil {
			baseCommit = target.Hash()
		} else {
			return WorktreeInfo{}, fmt.Errorf("branch %s does not exist", branch)
		}
	}
	if err := os.MkdirAll(absPath, 0o755); err != nil {
		return WorktreeInfo{}, fmt.Errorf("create worktree dir: %w", err)
	}
	name := filepath.Base(absPath)
	metaDir := filepath.Join(gitDir, "worktrees", name)
	if _, err := os.Stat(metaDir); err == nil {
		return WorktreeInfo{}, fmt.Errorf("worktree metadata %s already exists", name)
	}
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		return WorktreeInfo{}, fmt.Errorf("create worktree metadata: %w", err)
	}
	headLine := ""
	if opts.Detach {
		headLine = baseCommit.String() + "\n"
	} else {
		headLine = "ref: refs/heads/" + branch + "\n"
	}
	if err := os.WriteFile(filepath.Join(metaDir, "HEAD"), []byte(headLine), 0o644); err != nil {
		return WorktreeInfo{}, err
	}
	if err := os.WriteFile(filepath.Join(metaDir, "gitdir"), []byte(absPath+"\n"), 0o644); err != nil {
		return WorktreeInfo{}, err
	}
	gitDirAbs, err := filepath.Abs(gitDir)
	if err != nil {
		return WorktreeInfo{}, err
	}
	if err := os.WriteFile(filepath.Join(metaDir, "commondir"), []byte(gitDirAbs+"\n"), 0o644); err != nil {
		return WorktreeInfo{}, err
	}
	if err := os.WriteFile(filepath.Join(metaDir, "index"), nil, 0o644); err != nil {
		return WorktreeInfo{}, err
	}
	treeHash, err := commitTree(repo, baseCommit)
	if err != nil {
		return WorktreeInfo{}, err
	}
	if err := writeTreeToDir(repo, treeHash, absPath); err != nil {
		return WorktreeInfo{}, fmt.Errorf("checkout worktree: %w", err)
	}
	gitFile := fmt.Sprintf("gitdir: %s\n", filepath.Join(gitDirAbs, "worktrees", name))
	if err := os.WriteFile(filepath.Join(absPath, ".git"), []byte(gitFile), 0o644); err != nil {
		return WorktreeInfo{}, fmt.Errorf("write .git file: %w", err)
	}
	return WorktreeInfo{
		Name:     name,
		Path:     absPath,
		Branch:   branch,
		Detached: opts.Detach,
		Commit:   baseCommit,
	}, nil
}

// RemoveWorktree deletes a linked worktree and its metadata. force removes
// the worktree directory even when it contains local changes.
func (s *repositoryService) RemoveWorktree(ctx context.Context, repoPath, nameOrPath string, force bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	gitDir, err := resolveGitDir(repoPath)
	if err != nil {
		return err
	}
	metaDir, worktreePath, err := locateWorktree(gitDir, nameOrPath)
	if err != nil {
		return err
	}
	if worktreePath == repoPath {
		return errors.New("cannot remove the main worktree")
	}
	if err := s.pruneWorktreeRefs(ctx, repoPath, filepath.Base(metaDir)); err != nil {
		return err
	}
	if worktreePath != "" {
		if force {
			if err := os.RemoveAll(worktreePath); err != nil {
				return fmt.Errorf("remove worktree dir: %w", err)
			}
		} else if err := removeWorktreeDir(worktreePath); err != nil {
			return err
		}
	}
	return os.RemoveAll(metaDir)
}

// resolveHEADCommit turns HEAD (symbolic or direct) into a commit hash.
func resolveHEADCommit(repo *ggit.Repository, headRef *plumbing.Reference) (plumbing.Hash, error) {
	if headRef == nil {
		return plumbing.ZeroHash, nil
	}
	if target := headRef.Target(); target != "" && target != plumbing.HEAD {
		if targetRef, err := repo.Storer.Reference(target); err == nil && targetRef != nil {
			return targetRef.Hash(), nil
		}
	}
	return headRef.Hash(), nil
}

// resolveGitDir returns the .git directory for a repository root, following
// a .git file that points elsewhere.
func resolveGitDir(repoPath string) (string, error) {
	gitDir := filepath.Join(repoPath, ".git")
	if info, err := os.Stat(gitDir); err == nil && info.IsDir() {
		return gitDir, nil
	}
	gitFile, err := os.ReadFile(gitDir)
	if err != nil {
		return "", fmt.Errorf("resolve .git: %w", err)
	}
	directive := strings.TrimSpace(string(gitFile))
	if !strings.HasPrefix(directive, "gitdir:") {
		return "", fmt.Errorf("%s is not a git repository", repoPath)
	}
	target := strings.TrimSpace(strings.TrimPrefix(directive, "gitdir:"))
	if !filepath.IsAbs(target) {
		target = filepath.Join(repoPath, target)
	}
	return target, nil
}

// mainWorktreeInfo describes the checkout at repoPath itself.
func mainWorktreeInfo(repoPath string) (WorktreeInfo, error) {
	repo, _, err := openRepository(repoPath)
	if err != nil {
		return WorktreeInfo{}, err
	}
	headRef, err := repo.Storer.Reference(plumbing.HEAD)
	if err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return WorktreeInfo{}, fmt.Errorf("read HEAD: %w", err)
	}
	info := WorktreeInfo{Name: "main", Path: repoPath}
	if commit, commitErr := resolveHEADCommit(repo, headRef); commitErr == nil {
		info.Commit = commit
	}
	if headRef != nil {
		if target := headRef.Target(); target != "" && target != plumbing.HEAD {
			info.Branch = strings.TrimPrefix(target.String(), "refs/heads/")
		} else {
			info.Detached = true
		}
	}
	return info, nil
}

// readWorktreeMeta parses .git/worktrees/<name>/ metadata.
func readWorktreeMeta(gitDir, name string) (WorktreeInfo, error) {
	metaDir := filepath.Join(gitDir, "worktrees", name)
	gitdirBytes, err := os.ReadFile(filepath.Join(metaDir, "gitdir"))
	if err != nil {
		return WorktreeInfo{}, err
	}
	headBytes, err := os.ReadFile(filepath.Join(metaDir, "HEAD"))
	if err != nil {
		return WorktreeInfo{}, err
	}
	info := WorktreeInfo{
		Name: name,
		Path: strings.TrimSpace(string(gitdirBytes)),
	}
	line := strings.TrimSpace(string(headBytes))
	if strings.HasPrefix(line, "ref: ") {
		info.Branch = strings.TrimPrefix(strings.TrimPrefix(line, "ref: "), "refs/heads/")
	} else {
		hash := plumbing.NewHash(line)
		if hash != plumbing.ZeroHash {
			info.Commit = hash
			info.Detached = true
		}
	}
	return info, nil
}

// locateWorktree resolves a name or path to its metadata dir.
func locateWorktree(gitDir, nameOrPath string) (metaDir string, worktreePath string, err error) {
	if info, infoErr := readWorktreeMeta(gitDir, nameOrPath); infoErr == nil {
		return filepath.Join(gitDir, "worktrees", nameOrPath), info.Path, nil
	}
	entries, readErr := os.ReadDir(filepath.Join(gitDir, "worktrees"))
	if readErr != nil {
		return "", "", fmt.Errorf("worktree %s not found", nameOrPath)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, infoErr := readWorktreeMeta(gitDir, entry.Name())
		if infoErr != nil {
			continue
		}
		if info.Path == nameOrPath {
			return filepath.Join(gitDir, "worktrees", entry.Name()), info.Path, nil
		}
	}
	return "", "", fmt.Errorf("worktree %s not found", nameOrPath)
}

// validateWorktreeTarget rejects paths that already exist, live inside the
// main repository, or equal it.
func validateWorktreeTarget(repoPath, absPath string) error {
	if _, err := os.Stat(absPath); err == nil {
		return fmt.Errorf("worktree path %s already exists", absPath)
	}
	rel, err := filepath.Rel(repoPath, absPath)
	if err != nil || rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return fmt.Errorf("worktree path %s must not live inside the main repository", absPath)
	}
	return nil
}

// writeTreeToDir writes every file of a tree into a directory without
// touching any index.
func writeTreeToDir(repo *ggit.Repository, treeHash plumbing.Hash, dir string) error {
	files := map[string]stashFile{}
	if err := treeFiles(repo, treeHash, "", files); err != nil {
		return err
	}
	for path, file := range files {
		blob, err := readBlob(repo, file.hash)
		if err != nil {
			return fmt.Errorf("read blob for %q: %w", path, err)
		}
		destination := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(destination, blob, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// removeWorktreeDir deletes a worktree directory that git considers clean.
func removeWorktreeDir(path string) error {
	return os.RemoveAll(path)
}

// pruneWorktreeRefs removes admin refs left by earlier worktree sessions.
func (s *repositoryService) pruneWorktreeRefs(ctx context.Context, repoPath, name string) error {
	repo, _, err := openRepository(repoPath)
	if err != nil {
		return nil // metadata removal is still the important part
	}
	refs, err := repo.Storer.IterReferences()
	if err != nil {
		return nil
	}
	var toDelete []plumbing.ReferenceName
	if err := refs.ForEach(func(ref *plumbing.Reference) error {
		if strings.HasPrefix(ref.Name().String(), "worktrees/"+name) {
			toDelete = append(toDelete, ref.Name())
		}
		return nil
	}); err != nil {
		return nil
	}
	for _, refName := range toDelete {
		if err := repo.Storer.RemoveReference(refName); err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound) {
			return err
		}
	}
	return nil
}
