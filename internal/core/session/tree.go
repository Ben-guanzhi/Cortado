package session

import (
	"path"
	"sort"
	"strings"

	"gide/internal/viewmodel"
)

// FileTree is the project file set a front end draws (ADR-0015 G2). It is built
// from the *file* list `project.Files` returns, which contains regular files and
// no directories: the directory rows are synthesised from path prefixes.
//
// It is deliberately not a live tree primitive. The TUI still owns its tview
// tree; this is the headless half both adapters can share, and the GUI's
// rendering code is the first real consumer.
//
// Nodes() is pure and lock-free, so both adapters and any golden test agree
// without coordinating.
type FileTree struct {
	root  string
	paths []string // project-relative slash paths
}

// BuildTree takes a file list and a root. The list is copied and sorted, so a
// caller that mutates its slice afterwards cannot change the tree underneath it.
func BuildTree(root string, files []string) FileTree {
	sorted := append([]string(nil), files...)
	sort.Strings(sorted)
	return FileTree{root: root, paths: sorted}
}

// Root reports the project root this tree was built from.
func (t FileTree) Root() string { return t.root }

// Nodes flattens the file set into pre-order rows: one per directory and one per
// file, directories before their contents. Expansion defaults to true, because a
// collapsed root on first paint would hide the project.
func (t FileTree) Nodes() []viewmodel.FileNode {
	var rows []viewmodel.FileNode
	// dirs maps a directory path to its row index, so the second file under the
	// same directory reuses the row instead of emitting it twice.
	dirs := make(map[string]int)
	appendDir := func(dirPath string, depth int) int {
		if index, seen := dirs[dirPath]; seen {
			return index
		}
		dirs[dirPath] = len(rows)
		rows = append(rows, viewmodel.FileNode{
			Name:     baseName(dirPath),
			Path:     dirPath,
			Depth:    depth,
			Dir:      true,
			Expanded: true,
		})
		return len(rows) - 1
	}
	for _, file := range t.paths {
		file = path.Clean(file)
		if file == "." || file == "" {
			continue
		}
		segments := splitSegments(file)
		if len(segments) == 0 {
			// Nothing but separators: "/", "//". There is no leaf to name a row
			// after, so the entry is dropped rather than rendered as a blank row.
			continue
		}
		// Emit the missing ancestors, outermost first. The last segment is the
		// file itself, so it stops one short.
		prefix := ""
		for index, segment := range segments[:len(segments)-1] {
			if prefix == "" {
				prefix = segment
			} else {
				prefix += "/" + segment
			}
			appendDir(prefix, index)
		}
		rows = append(rows, viewmodel.FileNode{
			Name:  baseName(file),
			Path:  file,
			Depth: len(segments) - 1,
		})
	}
	return rows
}

// View projects the tree into the form a renderer draws. expanded and cursor come
// from the caller's UI state rather than from this type: collapse state is
// per-window, so it cannot live in the core's file set.
func (t FileTree) View(expanded map[string]bool, cursor int, open bool) viewmodel.Tree {
	rows := t.Nodes()
	if expanded != nil {
		for i := range rows {
			if !rows[i].Dir {
				continue
			}
			if value, ok := expanded[rows[i].Path]; ok {
				rows[i].Expanded = value
			}
		}
	}
	if cursor < 0 || cursor >= len(rows) {
		cursor = 0
	}
	return viewmodel.Tree{
		Root:   RootName(t.root),
		Nodes:  rows,
		Cursor: cursor,
		Open:   open,
	}
}

// RootName is the tree header: the basename of the root, falling back to the root
// itself when there is nothing to base it on (a drive root, or ""). ui/filetree
// does the same fallback with filepath.Base, so both adapters label the tree
// identically.
//
// A root is always a native filesystem path, so separators are normalised before
// the basename is taken: on Windows `C:\w\cortado` used to come back whole,
// because path.Base only splits on "/". A remote root already arrives in slash
// form and passes through unchanged.
func RootName(root string) string {
	name := path.Base(slashPath(root))
	if name == "." || name == "/" || name == "" {
		return root
	}
	return name
}

// splitSegments splits a slash path into its non-empty segments, so a leading or
// doubled separator does not invent an empty row name.
func splitSegments(slashPath string) []string {
	raw := strings.Split(slashPath, "/")
	segments := make([]string, 0, len(raw))
	for _, segment := range raw {
		if segment != "" && segment != "." {
			segments = append(segments, segment)
		}
	}
	return segments
}

// baseName is the display name of a slash path: its last segment. Native
// separators are folded first, so a Windows path handed over by an adapter still
// names its leaf.
func baseName(name string) string {
	if segments := splitSegments(slashPath(name)); len(segments) > 0 {
		return segments[len(segments)-1]
	}
	return name
}

// slashPath folds Windows separators to slashes. It runs on every platform on
// purpose: the core must name a Windows root the same way whether it is compiled
// for Windows or for a remote client.
func slashPath(value string) string {
	return strings.ReplaceAll(value, `\`, "/")
}
