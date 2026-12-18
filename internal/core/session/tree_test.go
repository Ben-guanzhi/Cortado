package session

import (
	"strings"
	"testing"

	"gide/internal/viewmodel"
)

// treeFixture is the shape the tree tests read against. It is the same shape
// viewmodel/tree_test.go uses, so a renderer bug shows up the same way in both
// packages.
//
//	pom.xml
//	src/main/java/App.java
//	src/main/resources/application.yml
//	src/util/Io.java
func treeFixture() FileTree {
	return BuildTree("/w/cortado", []string{
		"pom.xml",
		"src/main/java/App.java",
		"src/main/resources/application.yml",
		"src/util/Io.java",
	})
}

func pathsOf(nodes []viewmodel.FileNode) []string {
	result := make([]string, 0, len(nodes))
	for _, node := range nodes {
		result = append(result, node.Path)
	}
	return result
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestNodesIsPreOrderWithSynthesisedDirectories pins the two properties the
// renderer depends on: directories exist even though the file list has none, and
// the order is pre-order (a directory row precedes everything inside it).
func TestNodesIsPreOrderWithSynthesisedDirectories(t *testing.T) {
	nodes := treeFixture().Nodes()
	want := []string{
		"pom.xml",
		"src",
		"src/main",
		"src/main/java",
		"src/main/java/App.java",
		"src/main/resources",
		"src/main/resources/application.yml",
		"src/util",
		"src/util/Io.java",
	}
	// The list is sorted by path, so "pom.xml" comes first and every src/* row is
	// contiguous. Exact order matters: the GUI indents by Depth and the collapse
	// logic uses Depth comparisons, so a wrong order hides the wrong subtree.
	if got := pathsOf(nodes); !sameStrings(got, want) {
		t.Fatalf("nodes = %v\nwant      %v", got, want)
	}
}

// TestNodesDepthMatchesPath is the indent contract: Depth is the number of
// separators in the path, so the renderer's indent equals the real nesting.
func TestNodesDepthMatchesPath(t *testing.T) {
	for _, node := range treeFixture().Nodes() {
		want := 0
		for _, character := range node.Path {
			if character == '/' {
				want++
			}
		}
		if node.Depth != want {
			t.Fatalf("%q depth = %d, want %d", node.Path, node.Depth, want)
		}
	}
}

// TestNodesMarksDirectoriesAndNames pins the two fields a row's rendering reads:
// Dir decides whether Enter toggles it, Name is what gets painted (never a path).
func TestNodesMarksDirectoriesAndNames(t *testing.T) {
	nodes := treeFixture().Nodes()
	byPath := make(map[string]viewmodel.FileNode, len(nodes))
	for _, node := range nodes {
		byPath[node.Path] = node
	}
	if dir, ok := byPath["src/main"]; !ok || !dir.Dir {
		t.Fatalf("src/main is not a directory: %+v", dir)
	}
	if file, ok := byPath["src/main/java/App.java"]; !ok || file.Dir {
		t.Fatalf("App.java is marked as a directory: %+v", file)
	}
	for _, node := range nodes {
		if node.Name == "" {
			t.Fatalf("%q has an empty display name", node.Path)
		}
		// The name is what gets painted; a separator in it would mean the row is
		// showing its path instead of its leaf.
		if strings.ContainsAny(node.Name, "/\\") {
			t.Fatalf("%q shows a path (%q) instead of its leaf name", node.Path, node.Name)
		}
		if node.Dir && !node.Expanded {
			t.Fatalf("%q starts collapsed; the tree would open empty", node.Path)
		}
	}
}

// TestNodesIsPure pins that the same input always yields the same tree, and that
// BuildTree does not alias the caller's slice: a caller that sorts or appends
// afterwards must not change the tree underneath it.
func TestNodesIsPure(t *testing.T) {
	files := []string{"b.txt", "a.txt"}
	tree := BuildTree("/w", files)

	first := tree.Nodes()
	second := tree.Nodes()
	if !sameStrings(pathsOf(first), pathsOf(second)) {
		t.Fatalf("Nodes is not reproducible: %v then %v", pathsOf(first), pathsOf(second))
	}
	// Sorted, not input order.
	if got := pathsOf(first); !sameStrings(got, []string{"a.txt", "b.txt"}) {
		t.Fatalf("nodes = %v, want sorted", got)
	}

	// Mutating the caller's slice must not reach the tree.
	files[0] = "zzz.txt"
	files = append(files, "yyy.txt")
	if got := pathsOf(tree.Nodes()); !sameStrings(got, []string{"a.txt", "b.txt"}) {
		t.Fatalf("tree changed with the caller's slice: %v", got)
	}
}

// TestViewAppliesCollapseStateWithoutTouchingTheFileSet is the ownership line G2
// draws: collapse state is per-window UI state, so View applies it to a copy and
// the underlying FileTree stays untouched.
func TestViewAppliesCollapseStateWithoutTouchingTheFileSet(t *testing.T) {
	tree := treeFixture()
	before := tree.Nodes()

	view := tree.View(map[string]bool{"src/main": false}, 0, true)
	visible := view.Visible()
	// Collapsing src/main hides App.java and application.yml but keeps src,
	// src/main and src/util.
	want := []string{"pom.xml", "src", "src/main", "src/util", "src/util/Io.java"}
	if got := pathsOf(visibleRows(view, visible)); !sameStrings(got, want) {
		t.Fatalf("visible = %v\nwant      %v", got, want)
	}

	// The file set itself is unchanged, and the next View without overrides is
	// expanded again.
	if after := tree.Nodes(); !sameStrings(pathsOf(before), pathsOf(after)) {
		t.Fatalf("View mutated the tree: %v then %v", pathsOf(before), pathsOf(after))
	}
	if fresh := tree.View(nil, 0, true); fresh.Nodes[0].Path != "pom.xml" {
		t.Fatalf("fresh view root = %q, want pom.xml", fresh.Nodes[0].Path)
	}
}

// TestViewClampsCursor keeps a stale cursor (from a tree that has since shrunk)
// from indexing outside Nodes, which would panic the renderer.
func TestViewClampsCursor(t *testing.T) {
	tree := treeFixture()
	for _, cursor := range []int{-5, 0, 99} {
		view := tree.View(nil, cursor, true)
		if view.Cursor < 0 || view.Cursor >= len(view.Nodes) {
			t.Fatalf("cursor %d projected to %d, out of range %d", cursor, view.Cursor, len(view.Nodes))
		}
		if _, ok := view.Selected(); !ok {
			t.Fatalf("cursor %d projected to an unselectable row", cursor)
		}
	}
	// cursor 0 is the only sane default for both a negative and an oversized ask.
	if got := tree.View(nil, -1, true).Cursor; got != 0 {
		t.Fatalf("negative cursor = %d, want 0", got)
	}
	if got := tree.View(nil, 99, true).Cursor; got != 0 {
		t.Fatalf("oversized cursor = %d, want 0", got)
	}
}

// TestViewRootHeaderMatchesTheTUI keeps the tree title identical across adapters.
// ui/filetree uses filepath.Base (host-aware); this uses path.Base (slash-only),
// so the two agree on every slash-separated root and on the fallback cases. A
// Windows drive root is the documented exception: the core keeps the raw root
// rather than guessing at separators (see RootName).
func TestViewRootHeaderMatchesTheTUI(t *testing.T) {
	cases := map[string]string{
		"/w/cortado": "cortado",
		"/":          "/",
		"":           "",
		"w/cortado":  "cortado",
		"src":        "src",
		".":          ".",
	}
	for root, want := range cases {
		if got := RootName(root); got != want {
			t.Errorf("RootName(%q) = %q, want %q", root, got, want)
		}
		if got := BuildTree(root, nil).View(nil, 0, true).Root; got != want {
			t.Errorf("View.Root for %q = %q, want %q", root, got, want)
		}
	}
	// A native Windows root names its leaf: the GUI passes os.Args through
	// filepath.Abs, and the tree header must not be the whole drive path. This
	// used to pass the root through untouched; the G4 GUI test caught it.
	windows := `C:\w\cortado`
	if got := RootName(windows); got != "cortado" {
		t.Errorf("RootName of a backslash root = %q, want cortado", got)
	}
}

// TestEmptyTreeIsDrawable covers the "gide opened a single file" and "root is not
// a directory" cases: project.Files returns nothing and no error, so the tree has
// to render as empty rather than panic or claim a root row.
func TestEmptyTreeIsDrawable(t *testing.T) {
	empty := BuildTree("/w", nil)
	if got := empty.Nodes(); len(got) != 0 {
		t.Fatalf("nodes = %v, want none", got)
	}
	view := empty.View(nil, 0, true)
	if view.RowCount() != 0 || view.Visible() != nil {
		t.Fatalf("empty view = %+v", view)
	}
	if view.Root != "w" {
		t.Fatalf("root header = %q, want w", view.Root)
	}
	// Entries that clean away to nothing are dropped, not rendered as blank rows.
	// This found a real bug: path.Clean("//") is "/", which survived the guard and
	// produced a row with an empty name.
	if got := BuildTree("/w", []string{"", ".", "//", "/.", "/./"}).Nodes(); len(got) != 0 {
		t.Fatalf("junk paths produced %v", pathsOf(got))
	}
	// Junk mixed with a real file keeps the real one.
	mixed := BuildTree("/w", []string{"//", "a.txt"}).Nodes()
	if len(mixed) != 1 || mixed[0].Path != "a.txt" {
		t.Fatalf("mixed list = %v", pathsOf(mixed))
	}
}

// visibleRows is a tiny helper so the collapse test reads as "which paths are
// drawn" rather than as index arithmetic.
func visibleRows(tree viewmodel.Tree, indices []int) []viewmodel.FileNode {
	rows := make([]viewmodel.FileNode, 0, len(indices))
	for _, index := range indices {
		rows = append(rows, tree.Nodes[index])
	}
	return rows
}
