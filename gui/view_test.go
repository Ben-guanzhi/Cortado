package main

import (
	"strings"
	"testing"

	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	"gide/internal/syntax"
	"gide/internal/viewmodel"
)

// headless builds a ui plus a real Gio input router, which is enough to drive
// the event plumbing without a window: the router is where focus and key
// delivery actually live.
func headless(t *testing.T) (*ui, *input.Router, layout.Context) {
	t.Helper()
	u := newUI(sampleFrame())
	u.frame.Viewport.Rows = 10

	var router input.Router
	ops := new(op.Ops)
	gtx := layout.Context{Ops: ops, Source: router.Source()}
	return u, &router, gtx
}

// sampleFrame is the smallest legal snapshot a headless test can draw: one
// document window, 100 buffer lines, no project. Tests that care about a field
// overwrite it on the returned ui.
func sampleFrame() viewmodel.Frame {
	return viewmodel.Frame{
		Document: viewmodel.Document{Path: "a.java", Total: 100, FirstLine: 1, Lines: make([]string, 20)},
		Layout:   viewmodel.Layout{TreeOpen: true},
	}
}

// frame runs one draw so the focus op and the router agree, then flushes.
//
// The real widget.Editor registers its own FocusFilter and event.Op when it is
// laid out; headless there is no layout, so the two calls that make the input
// surface a legal focus target are made here explicitly.
func frame(t *testing.T, u *ui, router *input.Router, gtx layout.Context) layout.Context {
	t.Helper()
	gtx.Event(key.FocusFilter{Target: &u.pane})
	event.Op(gtx.Ops, &u.pane)
	gtx.Event(key.FocusFilter{Target: &u.treeF})
	event.Op(gtx.Ops, &u.treeF)
	gtx.Event(key.FocusFilter{Target: &u.input})
	event.Op(gtx.Ops, &u.input)
	u.handleKeys(gtx)
	router.Frame(gtx.Ops)
	gtx.Ops.Reset()
	return gtx
}

// TestPaneScrollsWhenFocused is the "按键后可见滚动" acceptance: ↓/PgDn/End move
// the viewport exactly as the pure viewmodel arithmetic says, and the window the
// pane paints follows it.
func TestPaneScrollsWhenFocused(t *testing.T) {
	u, router, gtx := headless(t)
	gtx.Execute(key.FocusCmd{Tag: &u.pane})
	gtx = frame(t, u, router, gtx)

	queue := func(ev key.Event) {
		router.Queue(ev)
		gtx = frame(t, u, router, gtx)
	}

	queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	if u.frame.Viewport.Cursor != 1 {
		t.Fatalf("after ↓ cursor = %d, want 1", u.frame.Viewport.Cursor)
	}
	queue(key.Event{Name: key.NamePageDown, State: key.Press})
	if u.frame.Viewport.Cursor != 11 {
		t.Fatalf("after PgDn cursor = %d, want 11", u.frame.Viewport.Cursor)
	}
	queue(key.Event{Name: key.NameEnd, State: key.Press})
	if u.frame.Viewport.Cursor != 99 || u.frame.Viewport.FirstLine != 90 {
		t.Fatalf("after End viewport = %+v, want cursor 99 first 90", u.frame.Viewport)
	}
	first, rows := u.frame.Viewport.Visible(u.frame.Document.Total)
	u.frame.Document = viewmodel.Document{Path: "a.java", Total: 100, FirstLine: first + 1, Lines: make([]string, rows)}
	lines := u.windowLines()
	if len(lines) != rows {
		t.Fatalf("window lines = %d, want %d", len(lines), rows)
	}
}

// TestInputFocusKeepsArrowsForTheEditor proves the adapter does not swallow keys
// it does not own: with the IME surface focused, ↑ must leave the pane alone so
// widget.Editor can move its caret.
func TestInputFocusKeepsArrowsForTheEditor(t *testing.T) {
	u, router, gtx := headless(t)
	gtx.Execute(key.FocusCmd{Tag: &u.input})
	gtx = frame(t, u, router, gtx)
	if !gtx.Focused(&u.input) {
		t.Fatal("input surface did not take focus")
	}

	router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	gtx = frame(t, u, router, gtx)
	if u.frame.Viewport.Cursor != 0 {
		t.Fatalf("input focused: cursor = %d, want 0 (pane must not scroll)", u.frame.Viewport.Cursor)
	}

	// Esc gives it back, and arrows work again. The focus change takes effect on
	// the next router frame (that is how Gio routes FocusCmd), so settle once
	// before posting the arrow.
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	gtx = frame(t, u, router, gtx)
	if !gtx.Focused(&u.pane) {
		t.Fatal("Esc did not return focus to the pane")
	}
	gtx = frame(t, u, router, gtx)
	router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	gtx = frame(t, u, router, gtx)
	if u.frame.Viewport.Cursor != 1 {
		t.Fatalf("after Esc cursor = %d, want 1", u.frame.Viewport.Cursor)
	}
}

// TestCtrlQQuitsFromAnyFocus is the "Ctrl+Q 正常退出" acceptance. The scroll
// position must not change on the way out.
func TestCtrlQQuitsFromAnyFocus(t *testing.T) {
	for _, focusInput := range []bool{false, true} {
		u, router, gtx := headless(t)
		var tag event.Tag = &u.pane
		if focusInput {
			tag = &u.input
		}
		gtx.Execute(key.FocusCmd{Tag: tag})
		gtx = frame(t, u, router, gtx)

		router.Queue(key.Event{Name: "Q", Modifiers: key.ModShortcut, State: key.Press})
		gtx = frame(t, u, router, gtx)
		if !u.quit {
			t.Fatalf("inputFocused=%v: Ctrl+Q did not set quit", focusInput)
		}
		if u.frame.Viewport.Cursor != 0 {
			t.Fatalf("inputFocused=%v: Ctrl+Q moved the viewport", focusInput)
		}
	}

}

// TestIMEEditReachesTheEditor proves the pane does not consume IME edits that
// belong to the input surface: a committed composition must arrive at
// widget.Editor untouched, which is the whole point of the focus split.
func TestIMEEditReachesTheEditor(t *testing.T) {
	u, router, gtx := headless(t)

	gtx.Execute(key.FocusCmd{Tag: &u.input})
	gtx = frame(t, u, router, gtx)

	router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: "中文输入"})
	event.Op(gtx.Ops, &u.input)
	u.handleKeys(gtx)
	for {
		if _, ok := u.input.Update(gtx); !ok {
			break
		}
	}
	router.Frame(gtx.Ops)
	gtx.Ops.Reset()

	if got := u.input.Text(); got != "中文输入" {
		t.Fatalf("editor text = %q, want the committed composition", got)
	}
	if u.frame.Viewport.Cursor != 0 {
		t.Fatal("IME commit moved the code pane")
	}
}

// TestStatusBarComesFromViewmodelAndViewport is the "状态来自 viewmodel"
// acceptance: branch/path/column come from viewmodel.Status, and the only local
// contribution is the line number the shared Viewport derives.
func TestStatusBarComesFromViewmodelAndViewport(t *testing.T) {
	doc := viewmodel.Document{Path: "a.java", Total: 100, FirstLine: 1, Lines: make([]string, 10)}
	frame := sampleFrame()
	frame.Document = doc
	frame.Status = viewmodel.Status{
		Branch: "main", Dirty: true, Path: "src/a.java", Column: 7, Message: "saved",
	}
	u := newUI(frame)
	u.frame.Viewport = viewmodel.Viewport{Rows: 10}.Move(4, doc.Total)

	bar := u.statusBarText(layout.Context{})
	for _, want := range []string{"main", "●", "src/a.java", "5:7", "saved"} {
		if !strings.Contains(bar, want) {
			t.Errorf("status bar %q missing %q", bar, want)
		}
	}
}

// TestThemeSwitchRepaints is the "切换后重绘生效" acceptance at the state level:
// one key event changes the contract theme, the resolved palette follows, and
// the window background the next frame fills is the new one — not the old one
// cached somewhere.
func TestThemeSwitchRepaints(t *testing.T) {
	u, router, gtx := headless(t)
	gtx.Execute(key.FocusCmd{Tag: &u.pane})
	gtx = frame(t, u, router, gtx)

	darkBg := u.pal.bg
	router.Queue(key.Event{Name: key.NameF10, State: key.Press})
	gtx = frame(t, u, router, gtx)

	if u.frame.Theme.Selected() != "light" {
		t.Fatalf("after F10 theme = %q, want light", u.frame.Theme.Selected())
	}
	if u.pal.name != "Light" {
		t.Fatalf("palette name = %q, want Light", u.pal.name)
	}
	if u.pal.bg == darkBg {
		t.Fatal("background did not change; the frame would repaint the old palette")
	}
	// Shift+F10 walks back.
	router.Queue(key.Event{Name: key.NameF10, Modifiers: key.ModShift, State: key.Press})
	gtx = frame(t, u, router, gtx)
	if u.frame.Theme.Selected() != "dark" || u.pal.bg != darkBg {
		t.Fatalf("after shift+F10 theme = %q bg = %#v", u.frame.Theme.Selected(), u.pal.bg)
	}
	// Cycling never touches the buffer position.
	if u.frame.Viewport.Cursor != 0 {
		t.Fatalf("theme switch moved the cursor to %d", u.frame.Viewport.Cursor)
	}
}

// TestThemeSwitchWhileIMEHasFocus proves F10 is not swallowed by the input
// surface (the filters() branch that drops navigation keys must not drop F10).
func TestThemeSwitchWhileIMEHasFocus(t *testing.T) {
	u, router, gtx := headless(t)
	gtx.Execute(key.FocusCmd{Tag: &u.input})
	gtx = frame(t, u, router, gtx)

	router.Queue(key.Event{Name: key.NameF10, State: key.Press})
	gtx = frame(t, u, router, gtx)
	if u.frame.Theme.Selected() != "light" {
		t.Fatalf("F10 with IME focused: theme = %q, want light", u.frame.Theme.Selected())
	}
}

// TestSwatchOrderFollowsVocabulary keeps the strip and the contract aligned: a
// token added to internal/syntax shows up without editing this adapter.
func TestSwatchOrderFollowsVocabulary(t *testing.T) {
	names := syntax.Names()
	if len(names) != 11 {
		t.Fatalf("vocabulary size = %d, update the expectations if this is intended", len(names))
	}
	for _, token := range names {
		if tokenLabel(token) == "?" {
			t.Errorf("token %q has no swatch label", token)
		}
	}
}

// TestTreeFocusOwnsArrowsAndEnter is the two-owner rule in test form: with the
// tree focused, ↓ moves the tree selection and Enter toggles a folder; the code
// viewport must not move. Tab hands focus back and ↑/↓ scroll the code again.
func TestTreeFocusOwnsArrowsAndEnter(t *testing.T) {
	u, router, gtx := headless(t)
	u.frame.Tree = viewmodel.Tree{
		Root: "cortado",
		Open: true,
		Nodes: []viewmodel.FileNode{
			{Name: "src", Path: "src", Dir: true, Expanded: true},
			{Name: "a.java", Path: "a.java", Depth: 1},
			{Name: "b.java", Path: "b.java", Depth: 1},
		},
	}
	gtx.Execute(key.FocusCmd{Tag: &u.treeF})
	gtx = frame(t, u, router, gtx)
	if !gtx.Focused(&u.treeF) {
		t.Fatal("tree did not take focus")
	}

	router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	gtx = frame(t, u, router, gtx)
	if u.frame.Tree.Cursor != 1 {
		t.Fatalf("tree cursor = %d, want 1", u.frame.Tree.Cursor)
	}
	if u.frame.Viewport.Cursor != 0 {
		t.Fatalf("code viewport moved to %d while the tree had focus", u.frame.Viewport.Cursor)
	}

	// Enter on a file is a no-op: the folder above it must stay expanded.
	router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	gtx = frame(t, u, router, gtx)
	if !u.frame.Tree.Nodes[0].Expanded {
		t.Fatal("Enter on a file collapsed an unrelated directory")
	}
	// Moving up to the directory and pressing Enter does collapse it.
	router.Queue(key.Event{Name: key.NameUpArrow, State: key.Press})
	gtx = frame(t, u, router, gtx)
	router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	gtx = frame(t, u, router, gtx)
	if u.frame.Tree.Nodes[0].Expanded {
		t.Fatal("Enter on the directory did not collapse it")
	}
	if u.frame.Tree.RowCount() != 1 {
		t.Fatalf("collapsed tree shows %d rows, want 1", u.frame.Tree.RowCount())
	}

	// Tab with the tree focused returns to the code pane.
	router.Queue(key.Event{Name: key.NameTab, State: key.Press})
	gtx = frame(t, u, router, gtx)
	gtx = frame(t, u, router, gtx)
	if !gtx.Focused(&u.pane) {
		t.Fatal("Tab did not return focus to the code pane")
	}
	router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	gtx = frame(t, u, router, gtx)
	if u.frame.Viewport.Cursor != 1 {
		t.Fatalf("after Tab, code cursor = %d, want 1", u.frame.Viewport.Cursor)
	}
}
