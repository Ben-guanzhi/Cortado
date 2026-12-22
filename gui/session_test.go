package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"gide/internal/viewmodel"
)

// These tests are the G4 acceptance in code: the renderer draws a real project
// on disk, opens a real file through the session buffer, and its view writes
// round-trip through the same Frame it paints.

func writeProject(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", name, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return root
}

func newTestSession(t *testing.T) *sessionSource {
	t.Helper()
	root := writeProject(t, map[string]string{
		"pom.xml":            "<project/>",
		"src/main/App.java":  "class App {\n    int value = 1;\n}\n",
		"src/main/Util.java": "class Util {}\n",
	})
	source, err := newSessionSource(context.Background(), root)
	if err != nil {
		t.Fatalf("newSessionSource: %v", err)
	}
	t.Cleanup(func() { _ = source.Close(context.Background()) })
	return source
}

func TestSessionSourceServesTheRealProject(t *testing.T) {
	source := newTestSession(t)
	frame := source.Frame()

	if frame.Project.Name != filepath.Base(source.root) {
		t.Fatalf("project name = %q, want %q", frame.Project.Name, filepath.Base(source.root))
	}
	if frame.Document.Total != 0 || frame.Document.Path != "" {
		t.Fatalf("document before Open = %+v, want empty", frame.Document)
	}
	paths := make(map[string]bool)
	for _, node := range frame.Tree.Nodes {
		paths[node.Path] = true
	}
	for _, want := range []string{"pom.xml", "src", "src/main", "src/main/App.java", "src/main/Util.java"} {
		if !paths[want] {
			t.Errorf("tree is missing %q in %v", want, paths)
		}
	}

	// The projected tree is cached by file-set revision: two frames in a row
	// share the row slice instead of rebuilding it at 60 Hz.
	again := source.Frame()
	if len(again.Tree.Nodes) == 0 || &again.Tree.Nodes[0] != &frame.Tree.Nodes[0] {
		t.Fatal("tree was rebuilt without a file-set change")
	}
}

func TestSessionSourceOpensAndWindowsTheFile(t *testing.T) {
	source := newTestSession(t)
	if err := source.Open("src/main/App.java"); err != nil {
		t.Fatalf("Open: %v", err)
	}
	frame := source.Frame()
	if frame.Document.Path != "src/main/App.java" {
		t.Fatalf("document path = %q, want the project-relative path", frame.Document.Path)
	}
	// Four lines: the file ends with a newline, so the empty tail is a real
	// buffer line (the same rule the TUI's buffer follows).
	if frame.Document.Total != 4 {
		t.Fatalf("total = %d, want 4", frame.Document.Total)
	}
	if frame.Document.Language != "java" {
		t.Fatalf("language = %q, want java", frame.Document.Language)
	}
	if got := frame.Document.Lines[0]; got != "class App {" {
		t.Fatalf("first line = %q", got)
	}
	if frame.Status.Path != "src/main/App.java" || frame.Status.Line != 1 {
		t.Fatalf("status = %+v", frame.Status)
	}

	window := source.Window(1, 2)
	if len(window.Lines) != 2 || window.Lines[0] != "    int value = 1;" || window.FirstLine != 2 {
		t.Fatalf("window = %+v", window)
	}
}

func TestSessionSourceClampsAndEchoesViewport(t *testing.T) {
	source := newTestSession(t)
	if err := source.Open("src/main/App.java"); err != nil {
		t.Fatalf("Open: %v", err)
	}
	source.SetViewport(viewmodel.Viewport{FirstLine: 500, Cursor: 900, Rows: 2})
	frame := source.Frame()
	if frame.Viewport.Cursor != 3 || frame.Viewport.FirstLine != 2 || frame.Viewport.Rows != 2 {
		t.Fatalf("accepted viewport = %+v, want the buffer's bounds", frame.Viewport)
	}
	if first, rows := frame.Viewport.Visible(frame.Document.Total); first != 2 || rows != 2 {
		t.Fatalf("visible = (%d,%d)", first, rows)
	}

	// Opening another file resets the position but keeps the measured rows.
	if err := source.Open("src/main/Util.java"); err != nil {
		t.Fatalf("second Open: %v", err)
	}
	frame = source.Frame()
	if frame.Viewport != (viewmodel.Viewport{Rows: 2}) {
		t.Fatalf("viewport after Open = %+v, want top with rows 2", frame.Viewport)
	}
}

func TestSessionSourceEchoesThemeLayoutAndTree(t *testing.T) {
	source := newTestSession(t)
	source.SetTheme(viewmodel.Theme{Name: "light"})
	source.SetLayout(viewmodel.Layout{TreeOpen: false})
	if frame := source.Frame(); frame.Theme.Selected() != "light" || frame.Layout.TreeOpen {
		t.Fatalf("frame = theme %q layout %+v", frame.Theme.Selected(), frame.Layout)
	}

	frame := source.Frame()
	collapsed := false
	tree := frame.Tree
	for i := range tree.Nodes {
		if tree.Nodes[i].Path == "src/main" {
			tree.Cursor = i
			tree.Nodes[i].Expanded = false
			collapsed = true
		}
	}
	if !collapsed {
		t.Fatal("tree has no src/main directory row")
	}
	source.SetTree(tree)
	echoed := source.Frame().Tree
	if echoed.Cursor != tree.Cursor {
		t.Fatalf("cursor = %d, want %d", echoed.Cursor, tree.Cursor)
	}
	if node, ok := echoed.Selected(); !ok || node.Expanded {
		t.Fatalf("selected node = %+v, want the collapsed directory", node)
	}
}

// TestEnterOnATreeFileOpensItInTheWindow is the adapter-side acceptance: the key
// path (applyTree -> sourceSink -> Host.OpenDocument) must change what the next
// frame paints, not just a local field.
func TestEnterOnATreeFileOpensItInTheWindow(t *testing.T) {
	source := newTestSession(t)
	u := newUI(source.Frame())
	u.sink = sourceSink{source: source}
	u.applyFrame(source, 10)

	index := -1
	for i, node := range u.frame.Tree.Nodes {
		if node.Path == "src/main/App.java" {
			index = i
		}
	}
	if index < 0 {
		t.Fatal("tree has no App.java row")
	}
	u.frame.Tree.Cursor = index
	u.applyTree(intentTreeToggle)

	u.applyFrame(source, 10)
	if u.frame.Document.Path != "src/main/App.java" {
		t.Fatalf("document after Enter = %q", u.frame.Document.Path)
	}
	if u.frame.Document.Total != 4 || u.frame.Document.Lines[0] != "class App {" {
		t.Fatalf("window = %+v", u.frame.Document)
	}
}

// TestSessionSourceReportsLSPOffWithoutAClient pins the G7c projection: with no
// LSP activator injected (the GUI has no client yet) the frame reports the
// honest zero -- LSPOff and an empty diagnostics batch -- and still opens files.
// When a client is injected later, only the injection changes; this contract is
// what a renderer must keep working across that change.
func TestSessionSourceReportsLSPOffWithoutAClient(t *testing.T) {
	source := newTestSession(t)
	frame := source.Frame()
	if frame.Status.LSP != viewmodel.LSPOff {
		t.Fatalf("LSP state = %q, want off with no client", frame.Status.LSP)
	}
	if len(frame.Diagnostics) != 0 {
		t.Fatalf("diagnostics = %+v, want empty with no client", frame.Diagnostics)
	}
	if err := source.Open("src/main/App.java"); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if frame := source.Frame(); frame.Status.LSP != viewmodel.LSPOff || len(frame.Diagnostics) != 0 {
		t.Fatalf("after Open: LSP %q diagnostics %+v", frame.Status.LSP, frame.Diagnostics)
	}
}

func TestSessionSourceCloseIsIdempotent(t *testing.T) {
	source := newTestSession(t)
	if err := source.Close(context.Background()); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := source.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}
