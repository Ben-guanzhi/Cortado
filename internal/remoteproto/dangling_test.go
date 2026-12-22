package remoteproto

import (
	"os"
	"path/filepath"
	"testing"
)

// A dangling symlink inside the root pointing outside must be rejected:
// EvalSymlinks fails on dangling links (their target does not exist), so the
// containment re-check must still catch the escape via the link's target.
func TestResolvePathDanglingSymlink(t *testing.T) {
	root := t.TempDir()
	// Target does not exist -> the link is dangling once created.
	nonexistent := filepath.Join(t.TempDir(), "does-not-exist")
	link := filepath.Join(root, "dangling")
	if err := os.Symlink(nonexistent, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if _, err := ResolvePath(root, link); err == nil {
		t.Fatal("dangling symlink escape accepted")
	}
}

// A dangling symlink inside the root pointing inside must be allowed, so the
// check does not reject legitimate links whose target has not been created.
func TestResolvePathDanglingSymlinkInside(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "target-does-not-exist-yet")
	link := filepath.Join(root, "dangling")
	if err := os.Symlink(inside, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if _, err := ResolvePath(root, link); err != nil {
		t.Fatalf("inside dangling symlink rejected: %v", err)
	}
}
