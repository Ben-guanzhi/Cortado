package viewmodel

// FileNode is one row of the project file tree a front end draws. The tree is a
// flat list with a Depth per node rather than a nested struct, because that is
// what a renderer actually needs (indent = Depth, no recursion at paint time) and
// what makes "hide the children of a collapsed folder" pure arithmetic.
//
// It carries no file contents, no handle and no callback: opening a file is the
// core's job, the adapter only reports "the user asked for this row".
type FileNode struct {
	Name     string // display name, no path separators
	Path     string // project-relative slash path, the identity of the node
	Depth    int    // 0 for root-level entries
	Dir      bool   // a directory (toggleable)
	Expanded bool   // directories only; ignored for files
	Changed  bool   // git: the file has uncommitted changes
}

// Tree is the file-tree state of the window: the flattened nodes, which one is
// selected, and the collapse flags. Both adapters draw the same struct; the TUI
// will read it once the tree primitive moves out of internal/ui.
//
// The zero value is an empty tree, which every method below tolerates.
type Tree struct {
	Root   string     // project name or root path, shown as the tree header
	Nodes  []FileNode // pre-order flattening of the whole tree (all depths)
	Cursor int        // index into Nodes, i.e. the selected row
	Open   bool       // the user's preference for showing the tree at all
}

// Visible returns the indices of Nodes the tree should draw right now: every
// node whose ancestors are all expanded. A collapsed directory hides itself's
// descendants but not the directory row (so it can be re-opened).
func (t Tree) Visible() []int {
	if len(t.Nodes) == 0 {
		return nil
	}
	index := make([]int, 0, len(t.Nodes))
	// hiddenFrom is the Depth of the collapsed ancestor currently hiding rows,
	// or -1 when nothing is hidden. Depth comparisons are enough because Nodes is
	// a pre-order flattening: a node belongs to the collapsed subtree exactly
	// while its Depth is greater than the collapsed node's Depth.
	hiddenDepth := -1
	for i, node := range t.Nodes {
		if hiddenDepth >= 0 {
			if node.Depth > hiddenDepth {
				continue
			}
			hiddenDepth = -1
		}
		index = append(index, i)
		if node.Dir && !node.Expanded {
			hiddenDepth = node.Depth
		}
	}
	return index
}

// Position returns where the cursor sits inside Visible(), or 0 when the cursor
// is not visible (a node hidden by a collapse).
func (t Tree) Position() int {
	visible := t.Visible()
	for position, index := range visible {
		if index == t.Cursor {
			return position
		}
	}
	return 0
}

// Selected returns the node the cursor is on.
func (t Tree) Selected() (FileNode, bool) {
	if t.Cursor < 0 || t.Cursor >= len(t.Nodes) {
		return FileNode{}, false
	}
	return t.Nodes[t.Cursor], true
}

// Move shifts the selection by delta visible rows (↑/↓). It never leaves the
// visible set, so a collapsed folder cannot be "walked into" blindly.
func (t Tree) Move(delta int) Tree {
	visible := t.Visible()
	if len(visible) == 0 {
		return t
	}
	position := t.Position() + delta
	if position < 0 {
		position = 0
	}
	if position >= len(visible) {
		position = len(visible) - 1
	}
	t.Cursor = visible[position]
	return t
}

// Toggle expands or collapses the directory under the cursor (Enter / click).
// Files are not toggleable, so selecting one is a no-op. The returned Tree is a
// copy: a caller that keeps an old value cannot see half-applied state.
//
// Toggling only ever touches the node the cursor is on, so collapsing cannot hide
// the cursor itself; this is the same rule the TUI tree follows.
func (t Tree) Toggle() Tree {
	node, ok := t.Selected()
	if !ok || !node.Dir {
		return t
	}
	nodes := append([]FileNode(nil), t.Nodes...)
	nodes[t.Cursor].Expanded = !nodes[t.Cursor].Expanded
	t.Nodes = nodes
	return t
}

// CollapseAncestors folds every expanded directory around the cursor, then keeps
// the cursor on the nearest visible ancestor. It is what the narrow-window
// fallback does: the tree shrinks to one level and the selection stays meaningful.
func (t Tree) CollapseAncestors() Tree {
	nodes := append([]FileNode(nil), t.Nodes...)
	for i := range nodes {
		if nodes[i].Dir {
			nodes[i].Expanded = false
		}
	}
	t.Nodes = nodes
	if t.Cursor < 0 || t.Cursor >= len(nodes) {
		t.Cursor = 0
	}
	return t
}

// SelectPath puts the cursor on the first node with this path (used when the core
// reports which file it opened). An unknown path leaves the tree alone.
func (t Tree) SelectPath(path string) Tree {
	for i, node := range t.Nodes {
		if node.Path == path {
			t.Cursor = i
			return t
		}
	}
	return t
}

// RowCount is a convenience for a renderer that needs the visible length before
// it has drawn anything.
func (t Tree) RowCount() int { return len(t.Visible()) }
