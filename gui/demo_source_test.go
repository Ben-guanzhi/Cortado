package main

import (
	"fmt"

	"gide/internal/viewmodel"
)

// demoSource is a fixture now, not a production path (G4): it keeps the seam
// tests honest by being a second implementation of Source that is deliberately
// not sessionSource, and it gives the render tests a 200k-line buffer to prove
// the adapter only ever asks for one screen.
type demoSource struct {
	path     string
	language string
	total    int

	viewport viewmodel.Viewport
	theme    viewmodel.Theme
	layout   viewmodel.Layout
	tree     viewmodel.Tree
	hasTree  bool
}

func newDemoSource() *demoSource {
	return &demoSource{
		path:     "src/main/java/demo/DemoApplication.java",
		language: "java",
		total:    200000,
		layout:   viewmodel.Layout{TreeOpen: true},
	}
}

// Document hands out one screen of a 200k-line stand-in buffer and never the
// whole thing.
func (s *demoSource) Document(first, rows int) viewmodel.Document {
	if rows < 1 {
		rows = 1
	}
	if first < 0 {
		first = 0
	}
	lines := make([]string, 0, rows)
	for i := 0; i < rows; i++ {
		lines = append(lines, s.line(first+i+1))
	}
	return viewmodel.Document{
		Path:      s.path,
		Language:  s.language,
		Dirty:     false,
		FirstLine: first + 1,
		Lines:     lines,
		Total:     s.total,
	}
}

// line renders buffer line number n (1-based). The pattern is deterministic so a
// reviewer can tell from the screen which buffer line is on top.
func (s *demoSource) line(n int) string {
	index := n - 1
	switch {
	case index%7 == 0:
		return fmt.Sprintf("%6d  // 中文注释：第 %d 行，面向 Spring Boot 的终端 IDE", n, n)
	case index%5 == 0:
		return fmt.Sprintf("%6d      return service.load(\"订单\");", n)
	default:
		return fmt.Sprintf("%6d      var value = compute(%d);", n, index)
	}
}

// Tree is the file-tree demo: the shape the project walk produces (pre-order,
// Depth, Expanded), with one collapsed folder and one changed file so the fold
// markers and the git marker are both visible.
func (s *demoSource) Tree() viewmodel.Tree {
	return viewmodel.Tree{
		Root: "cortado",
		Open: true,
		Nodes: []viewmodel.FileNode{
			{Name: "src", Path: "src", Dir: true, Expanded: true},
			{Name: "main", Path: "src/main", Dir: true, Expanded: true, Depth: 1},
			{Name: "java", Path: "src/main/java", Dir: true, Expanded: true, Depth: 2},
			{Name: "demo", Path: "src/main/java/demo", Dir: true, Expanded: true, Depth: 3},
			{Name: "DemoApplication.java", Path: s.path, Depth: 4, Changed: true},
			{Name: "resources", Path: "src/main/resources", Dir: true, Depth: 2},
			{Name: "application.properties", Path: "src/main/resources/application.properties", Depth: 3},
			{Name: "test", Path: "src/test", Dir: true, Depth: 1},
			{Name: "DemoApplicationTests.java", Path: "src/test/DemoApplicationTests.java", Depth: 2},
			{Name: "pom.xml", Path: "pom.xml"},
			{Name: "README.md", Path: "README.md"},
		},
		Cursor: 4,
	}
}

// Theme defaults to dark and echoes whatever the adapter wrote, which is the
// same write/echo shape sessionSource has.
func (s *demoSource) Theme() viewmodel.Theme {
	if s.theme.Name == "" {
		return viewmodel.Theme{Name: "dark"}
	}
	return s.theme
}

func (s *demoSource) Status() viewmodel.Status {
	return viewmodel.Status{
		Project: "cortado",
		Branch:  "feat/p1-on-demand-lsp-and-editor-core",
		Dirty:   true,
		Path:    s.path,
		Line:    1,
		Column:  9,
		Message: "gui adapter — viewmodel only",
	}
}

func (s *demoSource) Total() int { return s.total }

func (s *demoSource) Layout() viewmodel.Layout { return s.layout }

func (s *demoSource) Viewport() viewmodel.Viewport { return s.viewport }

func (s *demoSource) SetViewport(v viewmodel.Viewport) { s.viewport = v.Clamp(s.total) }

func (s *demoSource) SetTheme(theme viewmodel.Theme) { s.theme = theme }

func (s *demoSource) SetLayout(layout viewmodel.Layout) { s.layout = layout }

func (s *demoSource) SetTree(tree viewmodel.Tree) {
	s.tree, s.hasTree = tree, true
}

// Open is a no-op: the demo has one file, so a tree click has nothing to load.
func (s *demoSource) Open(string) error { return nil }

// Frame is the whole snapshot in one value. The viewport inside it is whatever
// the source last accepted, which is what an adapter reads to start from.
func (s *demoSource) Frame() viewmodel.Frame {
	tree := s.Tree()
	if s.hasTree {
		tree = s.tree
	}
	return viewmodel.Frame{
		Project:  viewmodel.Project{Name: "cortado", Root: "/demo"},
		Document: s.Document(s.viewport.FirstLine, visibleRows),
		Status:   s.Status(),
		Tree:     tree,
		Theme:    s.Theme(),
		Layout:   s.layout,
		Git:      s.GitStatus(),
		Viewport: s.viewport,
	}
}

// Window implements Source: exactly the requested screen, never the buffer.
func (s *demoSource) Window(first, rows int) viewmodel.Document {
	return s.Document(first, rows)
}

// GitStatus is the demo's working-tree summary: one changed file, no divergence.
func (s *demoSource) GitStatus() viewmodel.GitStatus {
	return viewmodel.GitStatus{
		Branch:   "feat/p1-on-demand-lsp-and-editor-core",
		Modified: 1,
		Changed:  []viewmodel.ChangedFile{{Path: s.path, Kind: "modified"}},
	}
}
