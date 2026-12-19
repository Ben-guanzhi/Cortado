package main

import (
	"strings"
	"testing"

	"gioui.org/io/key"
	"gioui.org/layout"

	"gide/internal/viewmodel"
)

// The seam tests (G0 acceptance, extended by G1a): the window loop must talk to
// Source, never to a concrete demo type. These are the proof that swapping the
// implementation in G4 is all that changes.

// fakeSource is a second implementation, deliberately not demoSource: if main.go
// ever depends on demoSource again, this file stops compiling against the test
// that swaps it.
type fakeSource struct {
	total      int
	frames     int                  // one entry per Frame call
	windows    []viewmodel.Viewport // one entry per Window call
	writes     []viewmodel.Viewport // one entry per SetViewport call
	viewport   viewmodel.Viewport
	closePref  viewmodel.Layout
	opened     []string
	themes     []viewmodel.Theme
	layouts    []viewmodel.Layout
	trees      []viewmodel.Tree
	tree       viewmodel.Tree
	frameTheme viewmodel.Theme
}

func (f *fakeSource) Frame() viewmodel.Frame {
	f.frames++
	theme := viewmodel.Theme{Name: "light"}
	if f.frameTheme.Name != "" {
		theme = f.frameTheme
	}
	tree := viewmodel.Tree{Root: "fake"}
	if f.tree.Root != "" {
		tree = f.tree
	}
	return viewmodel.Frame{
		Project:  viewmodel.Project{Name: "fake", Root: "/fake"},
		Document: f.window(0, 1),
		Status:   viewmodel.Status{Branch: "main", Path: "real.java", LSP: viewmodel.LSPReady, Modified: 1},
		Tree:     tree,
		Theme:    theme,
		Layout:   f.closePref,
		Viewport: f.viewport,
		Git:      viewmodel.GitStatus{Branch: "main", Changed: []viewmodel.ChangedFile{{Path: "real.java", Kind: "modified"}}},
	}
}

func (f *fakeSource) Window(first, rows int) viewmodel.Document {
	f.windows = append(f.windows, viewmodel.Viewport{FirstLine: first, Rows: rows})
	return f.window(first, rows)
}

func (f *fakeSource) window(first, rows int) viewmodel.Document {
	if rows < 1 {
		rows = 1
	}
	lines := make([]string, rows)
	for i := range lines {
		lines[i] = "real line"
	}
	return viewmodel.Document{Path: "real.java", FirstLine: first + 1, Lines: lines, Total: f.total}
}

// SetViewport implements the shared-position protocol: it clamps like the real
// core would and records every write.
func (f *fakeSource) SetViewport(v viewmodel.Viewport) {
	f.writes = append(f.writes, v)
	f.viewport = v.Clamp(f.total)
}

// The other write paths are recorded the same way, so a test can assert that a
// keystroke went through the seam rather than only mutating the local frame.
func (f *fakeSource) Open(path string) error {
	f.opened = append(f.opened, path)
	return nil
}

func (f *fakeSource) SetTheme(theme viewmodel.Theme) {
	f.themes = append(f.themes, theme)
	f.frameTheme = theme
}

func (f *fakeSource) SetLayout(layout viewmodel.Layout) {
	f.layouts = append(f.layouts, layout)
	f.closePref = layout
}

func (f *fakeSource) SetTree(tree viewmodel.Tree) {
	f.trees = append(f.trees, tree)
	f.tree = tree
}

// TestSourceIsSwappable is the seam test: build a ui from the fake exactly the
// way main.go builds it from the demo, and assert nothing demo-specific leaked.
func TestSourceIsSwappable(t *testing.T) {
	var source Source = &fakeSource{total: 5000, closePref: viewmodel.Layout{TreeOpen: false}}
	u := newUI(source.Frame())
	u.sink = sourceSink{source: source}
	u.applyFrame(source, visibleRows)

	if u.frame.Document.Path != "real.java" {
		t.Fatalf("document path = %q, want the fake's", u.frame.Document.Path)
	}
	if u.frame.Theme.Selected() != "light" {
		t.Fatalf("theme = %q, want light", u.frame.Theme.Selected())
	}
	if u.frame.Tree.Root != "fake" {
		t.Fatalf("tree root = %q", u.frame.Tree.Root)
	}
	if u.frame.Layout.TreeOpen {
		t.Fatal("layout preference was not taken from the source")
	}
	// The new V4/V6 fields must arrive in the same snapshot.
	if u.frame.Status.LSP != viewmodel.LSPReady {
		t.Fatalf("LSP state = %q", u.frame.Status.LSP)
	}
	if u.frame.Git.Branch != "main" {
		t.Fatalf("git branch = %q", u.frame.Git.Branch)
	}
}

// TestFrameAsksForOneWindowOnly pins the property the proposal elevates to a
// contract: the adapter asks for a window, never the whole buffer, and it takes
// exactly one snapshot per frame.
func TestFrameAsksForOneWindowOnly(t *testing.T) {
	fake := &fakeSource{total: 200000}
	var source Source = fake
	u := newUI(source.Frame())
	u.sink = sourceSink{source: source}

	fake.frames, fake.windows = 0, nil
	u.applyFrame(source, visibleRows)

	if fake.frames != 1 {
		t.Fatalf("Frame called %d times, want exactly 1 per frame", fake.frames)
	}
	if len(fake.windows) != 1 {
		t.Fatalf("Window called %d times, want 1 per frame", len(fake.windows))
	}
	requested := fake.windows[0]
	if requested.Rows <= 0 || requested.Rows > visibleRows {
		t.Fatalf("rows = %d, want 1..%d (one screen)", requested.Rows, visibleRows)
	}
	doc := u.frame.Document
	if len(doc.Lines) != requested.Rows {
		t.Fatalf("len(Lines) = %d, want %d", len(doc.Lines), requested.Rows)
	}
	if doc.Total != 200000 {
		t.Fatalf("Total = %d, want 200000 (the source's, not the window's)", doc.Total)
	}
}

// TestDemoSourceImplementsSourceContract keeps the demo honest while it is still
// the production implementation: window shape, totals and non-empty snapshot.
func TestDemoSourceImplementsSourceContract(t *testing.T) {
	var source Source = newDemoSource()
	frame := source.Frame()
	if frame.Document.Total != 200000 {
		t.Fatalf("demo Total = %d", frame.Document.Total)
	}
	if frame.Status.Project == "" || frame.Theme.Selected() == "" || frame.Tree.Root == "" {
		t.Fatal("demo snapshot has an empty contract value")
	}
	if frame.Project.Name == "" || frame.Project.Root == "" {
		t.Fatal("demo snapshot has no project identity")
	}
	if got := source.Window(100, 40); got.FirstLine != 101 || len(got.Lines) != 40 {
		t.Fatalf("demo window = FirstLine %d, %d lines", got.FirstLine, len(got.Lines))
	}
	if got := source.Window(0, 0); len(got.Lines) != 1 {
		t.Fatalf("zero rows returned %d lines, want 1", len(got.Lines))
	}
}

// TestViewportWriteIsClampedAndEchoed is the decision made on 2026-12-16 in test
// form: Frame includes Viewport, the adapter is the only writer, and the core's
// clamp (not the adapter's arithmetic) is authoritative.
func TestViewportWriteIsClampedAndEchoed(t *testing.T) {
	fake := &fakeSource{total: 100}
	sink := sourceSink{source: fake}

	// The adapter believes it is far past the end; the core clamps.
	accepted := sink.push(viewmodel.Viewport{FirstLine: 5000, Cursor: 9000, Rows: 10})
	if accepted.Cursor != 99 || accepted.FirstLine != 90 {
		t.Fatalf("accepted = %+v, want cursor 99 first 90", accepted)
	}
	if len(fake.writes) != 1 {
		t.Fatalf("writes = %d, want 1", len(fake.writes))
	}
	if got := fake.Frame().Viewport; got != accepted {
		t.Fatalf("echo = %+v, want %+v", got, accepted)
	}

	// A second push sees the accepted value as its starting point, which is the
	// round trip an adapter uses to trust the position.
	accepted = sink.push(accepted.Move(-1, fake.total))
	if accepted.Cursor != 98 {
		t.Fatalf("after move cursor = %d, want 98", accepted.Cursor)
	}

	// A nil sink (headless tests without a source) must be a no-op, not a panic.
	var none sourceSink
	if got := none.push(viewmodel.Viewport{Cursor: 3, Rows: 5}); got.Cursor != 3 {
		t.Fatalf("nil sink changed the viewport to %+v", got)
	}
}

// TestKeyboardScrollPublishesToSource proves the ui actually goes through the
// seam on a real key event, not just in the helper.
func TestKeyboardScrollPublishesToSource(t *testing.T) {
	u, router, gtx := headless(t)
	fake := &fakeSource{total: 100}
	u.sink = sourceSink{source: fake}
	gtx.Execute(key.FocusCmd{Tag: &u.pane})
	gtx = frame(t, u, router, gtx)

	router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	gtx = frame(t, u, router, gtx)

	if len(fake.writes) != 1 {
		t.Fatalf("SetViewport calls = %d, want 1 after ↓", len(fake.writes))
	}
	if got := fake.writes[0]; got.Cursor != 1 || got.Rows != u.frame.Viewport.Rows {
		t.Fatalf("published viewport = %+v", got)
	}
}

// TestThemeSwitchSurvivesSnapshot is the G1a regression that matters most: the
// theme now lives inside the snapshot that is replaced every frame, so a switch
// must be visible until the source says otherwise (the demo has no session to
// disagree with, which is exactly the G4 risk).
func TestThemeSwitchSurvivesSnapshot(t *testing.T) {
	u, router, gtx := headless(t)
	gtx.Execute(key.FocusCmd{Tag: &u.pane})
	gtx = frame(t, u, router, gtx)

	if got := u.frame.Theme.Selected(); got != "dark" {
		// An unset name resolves to the default, so the frame starts dark even
		// though Frame.Theme.Name is empty.
		t.Fatalf("sample frame theme = %q, want the default dark", got)
	}
	if u.frame.Theme.Name != "" {
		t.Fatalf("sample frame set a theme name explicitly: %q", u.frame.Theme.Name)
	}
	router.Queue(key.Event{Name: key.NameF10, State: key.Press})
	gtx = frame(t, u, router, gtx)
	if u.frame.Theme.Selected() != "light" {
		t.Fatalf("after F10 theme = %q, want light", u.frame.Theme.Selected())
	}
	if u.pal.name != "Light" {
		t.Fatalf("palette = %q, want Light", u.pal.name)
	}
}

// TestStatusAndGitReachTheBar is the proof that V4/V6 are not dead fields: the
// snapshot's LSP state, divergence and modified count must appear in the status
// bar the next frame draws.
func TestStatusAndGitReachTheBar(t *testing.T) {
	frame := sampleFrame()
	frame.Status = viewmodel.Status{
		Branch: "main", Path: "a.java", Line: 1, Column: 1,
		LSP: viewmodel.LSPReady, LSPLabel: "Ready", Modified: 3,
	}
	frame.Git = viewmodel.GitStatus{
		Branch: "main", Ahead: 2, Behind: 1, Modified: 3,
		Changed: []viewmodel.ChangedFile{
			{Path: "a.java", Kind: "modified"},
			{Path: "b.java", Kind: "conflict"},
		},
	}
	u := newUI(frame)

	bar := u.statusBarText(layout.Context{})
	for _, want := range []string{"main", "Ready", "↑2", "↓1", "3 changed", "1 conflicts"} {
		if !strings.Contains(bar, want) {
			t.Errorf("status bar %q missing %q", bar, want)
		}
	}
}

// TestGitSnapshotMarksTreeRows keeps the tree and the bar on the same source of
// truth: a path listed in Frame.Git.Changed must be treated as dirty even when
// FileNode.Changed says nothing (that is what a real session produces).
func TestGitSnapshotMarksTreeRows(t *testing.T) {
	frame := sampleFrame()
	frame.Tree = viewmodel.Tree{
		Nodes: []viewmodel.FileNode{
			{Name: "a.java", Path: "a.java"}, // Changed: false on purpose
			{Name: "b.java", Path: "b.java", Changed: true},
		},
		Cursor: 0,
	}
	frame.Git = viewmodel.GitStatus{
		Branch:   "main",
		Modified: 2,
		Changed:  []viewmodel.ChangedFile{{Path: "a.java", Kind: "modified"}},
	}
	u := newUI(frame)

	index := u.changedPaths()
	if !index["a.java"] {
		t.Fatal("git snapshot did not mark a.java")
	}
	if index["b.java"] {
		t.Fatal("git snapshot invented a change for b.java")
	}
	if len(u.changedPaths()) != 1 {
		t.Fatalf("index = %v", u.changedPaths())
	}
	// An empty snapshot must not allocate or claim anything.
	empty := newUI(sampleFrame())
	if empty.changedPaths() != nil {
		t.Fatal("empty git snapshot returned a non-nil index")
	}
}
