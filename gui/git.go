package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gide/internal/core/session"
)

// gitLocalSource is the GUI's read-only door into the working tree. It exists
// because lint rule 8 keeps internal/git out of gui/, but the session's git
// poller (G6) needs a status source to fill Frame.Git.
//
// The adapter deliberately shells out to the *same* git binary the TUI uses
// rather than linking internal/git: the GUI module stays dependency-free of the
// parent's service packages, and `git status --porcelain` is the exact fact the
// poller projects. os/exec is exempt here because it is the only process the
// GUI spawns and it is the repository's own CLI, not a service package.
type gitLocalSource struct {
	root string
}

// newGitStatusSource returns nil when root is not a repository: the Host then
// reports the zero GitStatus and starts no poll goroutine at all.
func newGitStatusSource(root string) session.GitStatusSource {
	if !isGitRepository(root) {
		return nil
	}
	return gitLocalSource{root: root}
}

// isGitRepository is a cheap probe: .git exists as a directory or a file
// (worktrees and submodules use the file form).
func isGitRepository(root string) bool {
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		return true
	}
	return false
}

// gitStatusTimeout bounds one status read. A wedged repository (a hung hook, a
// locked index) must not pin the poll goroutine forever; the poller records the
// failure and keeps the previous snapshot.
const gitStatusTimeout = 10 * time.Second

func (s gitLocalSource) Status(ctx context.Context, _ string) (session.RepositoryStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, gitStatusTimeout)
	defer cancel()
	out, err := runGitStatus(ctx, s.root)
	if err != nil {
		return session.RepositoryStatus{}, err
	}
	return parsePorcelainStatus(out), nil
}

func runGitStatus(ctx context.Context, root string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "status", "--porcelain=1", "--branch")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// parsedStatus is the local shape of one `git status --porcelain` read. It
// mirrors git.RepositoryStatus's *fields* without importing the package: the
// session's GitStatusView turns it into the viewmodel contract.
type parsedStatus struct {
	Branch string
	Ahead  int
	Behind int
	Files  []parsedFile
}

type parsedFile struct {
	Path string
	Kind string
}

// parsePorcelainStatus turns `git status --porcelain=1 --branch` into parsedStatus.
// The branch line is "## main...origin/main" (no remote: "## main"); ahead/behind
// are the counts in the trailing bracket. File lines are "XY path"; the kind
// spelling matches session.ChangeKindLabel so both adapters agree.
func parsePorcelainStatus(output string) session.RepositoryStatus {
	status := session.RepositoryStatus{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			parseBranchLine(line[3:], &status)
			continue
		}
		if len(line) < 4 {
			continue
		}
		kind := porcelainKind(line[0], line[1])
		if kind == "" {
			continue
		}
		status.Files = append(status.Files, session.FileChange{Path: line[3:], Kind: kind})
	}
	return status
}

func parseBranchLine(rest string, status *session.RepositoryStatus) {
	branch := rest
	if i := strings.IndexByte(rest, ' '); i >= 0 {
		branch = rest[:i]
	}
	status.Branch = branch
	// "## main...origin/main [ahead 1, behind 2]": counts live in brackets.
	open := strings.IndexByte(rest, '[')
	if open < 0 {
		return
	}
	if ahead := strings.Index(rest[open:], "ahead "); ahead >= 0 {
		status.Ahead = parseCount(rest[open+ahead+len("ahead "):])
	}
	if behind := strings.Index(rest[open:], "behind "); behind >= 0 {
		status.Behind = parseCount(rest[open+behind+len("behind "):])
	}
}

func porcelainKind(staged, worktree byte) string {
	switch {
	case staged == 'U' || worktree == 'U':
		return "conflict"
	case staged != ' ' && staged != '?':
		return "staged"
	case worktree == '?':
		return "untracked"
	case worktree != ' ':
		return "modified"
	default:
		return ""
	}
}

func parseCount(s string) int {
	if end := strings.IndexAny(s, ",] "); end >= 0 {
		s = s[:end]
	}
	count, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0
	}
	return count
}
