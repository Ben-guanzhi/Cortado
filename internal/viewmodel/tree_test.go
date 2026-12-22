package viewmodel

import "testing"

// sampleTree builds the shape every other test uses:
//
//	src/            (dir, expanded)
//	  main/         (dir, expanded)
//	    App.java    (file)
//	  util/         (dir, collapsed)
//	    Io.java     (file, hidden)
//	pom.xml         (file)
//
// Expectations are written against this shape, so keep the helper and the reply
// in sync if it changes.
func sampleTree() Tree {
	return Tree{
		Root: "cortado",
		Open: true,
		Nodes: []FileNode{
			{Name: "src", Path: "src", Dir: true, Expanded: true},
			{Name: "main", Path: "src/main", Dir: true, Expanded: true, Depth: 1},
			{Name: "App.java", Path: "src/main/App.java", Depth: 2},
			{Name: "util", Path: "src/util", Dir: true, Depth: 1},
			{Name: "Io.java", Path: "src/util/Io.java", Depth: 2},
			{Name: "pom.xml", Path: "pom.xml"},
		},
	}
}

func paths(t Tree, indices []int) []string {
	result := make([]string, 0, len(indices))
	for _, i := range indices {
		result = append(result, t.Nodes[i].Path)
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

func TestTreeVisibleHidesCollapsedSubtree(t *testing.T) {
	tree := sampleTree()
	want := []string{"src", "src/main", "src/main/App.java", "src/util", "pom.xml"}
	if got := paths(tree, tree.Visible()); !sameStrings(got, want) {
		t.Fatalf("visible = %v, want %v", got, want)
	}
	// Collapsing the root hides everything below it, root row included in view.
	tree.Nodes[0].Expanded = false
	if got := paths(tree, tree.Visible()); !sameStrings(got, []string{"src", "pom.xml"}) {
		t.Fatalf("collapsed root visible = %v", got)
	}
}

func TestTreeMoveStaysInsideVisibleRows(t *testing.T) {
	tree := sampleTree()
	tree = tree.Move(1)
	if got, _ := tree.Selected(); got.Path != "src/main" {
		t.Fatalf("cursor = %q, want src/main", got.Path)
	}
	// Walking down must skip the hidden Io.java and land on pom.xml.
	for i := 0; i < 10; i++ {
		tree = tree.Move(1)
	}
	if got, _ := tree.Selected(); got.Path != "pom.xml" {
		t.Fatalf("bottom cursor = %q, want pom.xml", got.Path)
	}
	for i := 0; i < 10; i++ {
		tree = tree.Move(-1)
	}
	if got, _ := tree.Selected(); got.Path != "src" {
		t.Fatalf("top cursor = %q, want src", got.Path)
	}
}

func TestTreeToggleOnlyAffectsDirectoriesAndCopies(t *testing.T) {
	tree := sampleTree()
	original := tree
	tree.Cursor = 2 // App.java, a file
	if got := tree.Toggle(); got.Cursor != 2 || got.Nodes[2].Expanded {
		t.Fatal("toggling a file changed state")
	}
	tree.Cursor = 3 // src/util
	opened := tree.Toggle()
	if !opened.Nodes[3].Expanded {
		t.Fatal("util did not expand")
	}
	if original.Nodes[3].Expanded {
		t.Fatal("Toggle mutated the receiver's slice")
	}
	if got := paths(opened, opened.Visible()); !sameStrings(got, []string{"src", "src/main", "src/main/App.java", "src/util", "src/util/Io.java", "pom.xml"}) {
		t.Fatalf("expanded visible = %v", got)
	}
}

func TestTreePositionSurvivesHiddenCursor(t *testing.T) {
	tree := sampleTree()
	tree.Cursor = 4 // Io.java, hidden by the collapsed util
	if got := tree.Position(); got != 0 {
		t.Fatalf("hidden cursor position = %d, want 0", got)
	}
	// Moving from a hidden cursor is defined (starts at the top), never a panic.
	if got, _ := tree.Move(1).Selected(); got.Path != "src/main" {
		t.Fatalf("move from hidden = %q, want src/main", got.Path)
	}
}

func TestTreeCollapseAncestorsAndSelectPath(t *testing.T) {
	tree := sampleTree()
	tree = tree.CollapseAncestors()
	for _, node := range tree.Nodes {
		if node.Dir && node.Expanded {
			t.Fatalf("%q still expanded after CollapseAncestors", node.Path)
		}
	}
	tree = tree.SelectPath("pom.xml")
	if got, _ := tree.Selected(); got.Path != "pom.xml" {
		t.Fatalf("SelectPath cursor = %q", got.Path)
	}
	tree = tree.SelectPath("missing.java")
	if got, _ := tree.Selected(); got.Path != "pom.xml" {
		t.Fatalf("SelectPath on a missing path moved the cursor to %q", got.Path)
	}
}

func TestTreeRowCountAndZeroValue(t *testing.T) {
	var empty Tree
	if empty.RowCount() != 0 || empty.Visible() != nil {
		t.Fatal("zero Tree is not empty")
	}
	if _, ok := empty.Selected(); ok {
		t.Fatal("zero Tree has a selection")
	}
	if empty = empty.Move(1).Toggle().CollapseAncestors(); empty.RowCount() != 0 {
		t.Fatal("zero Tree gained rows")
	}
	if got := sampleTree().RowCount(); got != 5 {
		t.Fatalf("RowCount = %d, want 5", got)
	}
}
