package remoteproto

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ResolvePath validates one path parameter against the project root and
// returns the canonical absolute path (spec §7.1, the sandbox):
//
//   - empty and relative paths are rejected (all protocol paths are project
//     root absolute);
//   - the path must lexically stay inside the root, so ".." traversal and
//     absolute paths outside the root are rejected even before any file is
//     touched;
//   - when the target exists, symlinks are resolved and the resolved target
//     must still be inside the root; dangling symlinks are checked against
//     their link target too, since the OS resolves the link on write/read.
//
// The returned path is safe to hand to file operations on behalf of the
// protocol client.
func ResolvePath(root, path string) (string, error) {
	if path == "" {
		return "", errors.New("empty path")
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("path %q must be absolute (project-root relative paths are not accepted)", path)
	}

	rootResolved := resolveExisting(root)
	target := filepath.Clean(path)

	if !inside(rootResolved, target) {
		return "", fmt.Errorf("path %q escapes project root %q", path, root)
	}
	// Re-check with symlinks resolved when the target exists, so a symlink
	// pointing outside the root is caught too. EvalSymlinks fails on
	// dangling links (their target does not exist), which is exactly an
	// escape vector: the OS resolves the link on write/read. Check the
	// dangling link's target for containment.
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		if !inside(rootResolved, resolved) {
			return "", fmt.Errorf("path %q (via symlink) escapes project root %q", path, root)
		}
		target = resolved
	} else if os.IsNotExist(err) {
		if linkTarget, lerr := os.Readlink(target); lerr == nil {
			if !filepath.IsAbs(linkTarget) {
				linkTarget = filepath.Join(filepath.Dir(target), linkTarget)
			}
			linkTarget = filepath.Clean(linkTarget)
			if !inside(rootResolved, linkTarget) {
				return "", fmt.Errorf("path %q (dangling symlink) escapes project root %q", path, root)
			}
		}
	}
	return target, nil
}

// ResolvePaths validates every element of a "paths" parameter.
func ResolvePaths(root string, paths []string) ([]string, error) {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		resolved, err := ResolvePath(root, p)
		if err != nil {
			return nil, err
		}
		out = append(out, resolved)
	}
	return out, nil
}

// inside reports whether target lies inside root (both absolute, cleaned).
func inside(root, target string) bool {
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

// resolveExisting resolves root's symlinks when the root exists, so the
// containment check compares against the real location of the project.
func resolveExisting(root string) string {
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(root)
}
