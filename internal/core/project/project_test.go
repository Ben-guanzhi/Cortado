package project

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestFilesSkipsVendorTreesAndSorts pins the two properties the Search
// Everywhere ranking depends on: build output never pollutes the index, and
// the slice order is stable across runs (ADR-0014 moved this out of
// internal/ui, so the behaviour must stay byte-identical).
func TestFilesSkipsVendorTreesAndSorts(t *testing.T) {
	root := t.TempDir()
	write := func(relative string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", relative, err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("write %s: %v", relative, err)
		}
	}
	write("src/main/java/App.java")
	write("src/main/resources/application.yml")
	write("pom.xml")
	write("target/classes/App.class")
	write("node_modules/left-pad/index.js")
	write(".git/config")

	files, err := Files(context.Background(), root)
	if err != nil {
		t.Fatalf("Files: %v", err)
	}
	want := []string{
		"pom.xml",
		"src/main/java/App.java",
		"src/main/resources/application.yml",
	}
	if len(files) != len(want) {
		t.Fatalf("files = %v, want %v", files, want)
	}
	for i, value := range want {
		if files[i] != value {
			t.Fatalf("files[%d] = %q, want %q (full: %v)", i, files[i], value, files)
		}
	}
}

// TestFilesNonDirectoryRoot is the gide-with-a-file case: no files, no error.
func TestFilesNonDirectoryRoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Single.java")
	if err := os.WriteFile(path, []byte("class Single {}"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	files, err := Files(context.Background(), path)
	if err != nil {
		t.Fatalf("Files: %v", err)
	}
	if len(files) != 0 {
		t.Fatalf("files = %v, want none", files)
	}
}

// TestFilesHonoursCancellation guards the walk against running after shutdown.
func TestFilesHonoursCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Files(ctx, t.TempDir()); err == nil {
		t.Fatal("Files with a cancelled context returned no error")
	}
}

// TestFilesRejectsMissingRoot keeps the failure mode the UI relied on: a
// deleted project directory surfaces as an error, not an empty index.
func TestFilesRejectsMissingRoot(t *testing.T) {
	if _, err := Files(context.Background(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected an error for a missing root")
	}
}

// TestLocalSourceMatchesFiles keeps the Source wrapper and the free function
// from drifting apart.
func TestLocalSourceMatchesFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	viaSource, err := NewLocalSource(root).List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	viaFiles, err := Files(context.Background(), root)
	if err != nil {
		t.Fatalf("Files: %v", err)
	}
	if len(viaSource) != 1 || len(viaFiles) != 1 || viaSource[0] != viaFiles[0] {
		t.Fatalf("source = %v, files = %v", viaSource, viaFiles)
	}
}
