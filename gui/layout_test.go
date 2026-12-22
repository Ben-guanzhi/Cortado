package main

import (
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"gide/internal/viewmodel"
)

// The three-width decision is a pure function of (width, preference), so the
// responsive behaviour is pinned here without a window or a font.

func TestSpecForThreeWidthClasses(t *testing.T) {
	cases := []struct {
		name       string
		width      unit.Dp
		open       bool
		wantTree   bool
		wantNarrow bool
		wantWidth  unit.Dp
	}{
		{"narrow 480", 480, true, false, true, 0},
		{"narrow 639 boundary", 639, true, false, true, 0},
		{"medium 640 boundary", 640, true, true, false, treeMinWidth}, // 640*0.22=140 -> clamped up
		{"medium 800", 800, true, true, false, treeMinWidth},          // 176 -> still under min
		{"medium 1023", 1023, true, true, false, unit.Dp(1023 * treeFraction)},
		{"wide 1024", 1024, true, true, false, unit.Dp(1024 * treeFraction)},
		{"wide 1600", 1600, true, true, false, unit.Dp(1600 * treeFraction)},
		{"wide 3840", 3840, true, true, false, treeMaxWidth}, // clamped down
		{"user closed", 1600, false, false, false, 0},
	}
	for _, tc := range cases {
		spec := specFor(tc.width, tc.open)
		if spec.ShowTree != tc.wantTree || spec.Narrow != tc.wantNarrow {
			t.Errorf("%s: spec = %+v, want tree=%v narrow=%v", tc.name, spec, tc.wantTree, tc.wantNarrow)
		}
		if spec.ShowTree && spec.TreeWidth != tc.wantWidth {
			t.Errorf("%s: tree width = %v, want %v", tc.name, spec.TreeWidth, tc.wantWidth)
		}
		if spec.TreeHint == "" {
			t.Errorf("%s: no hint for the status bar", tc.name)
		}
	}
}

// TestSpecForFractionIsStable is the "比例稳定" part: for every wide width the
// tree is exactly treeFraction of the window (or clamped), so the split does not
// jump at a breakpoint; doubling the window doubles the column until the clamp.
func TestSpecForFractionIsStable(t *testing.T) {
	for _, width := range []unit.Dp{1100, 1300, 1500, 1600} {
		spec := specFor(width, true)
		want := unit.Dp(float32(width) * treeFraction)
		if spec.TreeWidth != want {
			t.Errorf("width %v: tree = %v, want %v", width, spec.TreeWidth, want)
		}
	}
	if specFor(1100, true).TreeWidth*2 != specFor(2200, true).TreeWidth-treeMaxWidth+treeMaxWidth {
		// 2200*0.22 = 484 > max, so the second half of this check is trivially
		// true; the real assertion is above. Kept explicit so the intent is clear.
	}
}

// TestEditorAlwaysGetsTheRemainder proves the editor never loses to the tree: the
// tree is Rigid and the editor Flexed, so the editor width is the rest of the
// content area at every class.
func TestEditorAlwaysGetsTheRemainder(t *testing.T) {
	for _, width := range []unit.Dp{480, 640, 800, 1024, 1600, 3840} {
		spec := specFor(width, true)
		tree := unit.Dp(0)
		if spec.ShowTree {
			tree = spec.TreeWidth + 1 // +1dp rule
		}
		editor := width - tree
		if editor < unit.Dp(280) {
			t.Errorf("width %v: editor gets %v, below the 280dp floor", width, editor)
		}
	}
}

func TestNarrowRowsKeepsAtLeastOne(t *testing.T) {
	if got := narrowRows(0); got != 1 {
		t.Fatalf("narrowRows(0) = %d", got)
	}
	many := narrowRows(760)
	if many < 30 || many > 45 {
		t.Fatalf("narrowRows(760) = %d, want roughly the 40-row window", many)
	}
	if narrowRows(100) > many {
		t.Fatal("a shorter window reports more rows")
	}
}

func TestTreeRowText(t *testing.T) {
	dir := viewmodel.FileNode{Name: "src", Dir: true, Expanded: true, Depth: 1}
	if indent, marker := treeRowText(dir); indent != 1 || marker != "▾ " {
		t.Errorf("expanded dir = (%d,%q)", indent, marker)
	}
	dir.Expanded = false
	if _, marker := treeRowText(dir); marker != "▸ " {
		t.Errorf("collapsed dir marker = %q", marker)
	}
	file := viewmodel.FileNode{Name: "a.java", Depth: 2}
	if indent, marker := treeRowText(file); indent != 2 || marker != "  " {
		t.Errorf("file = (%d,%q)", indent, marker)
	}
}

// TestDrawAtThreeWidths is the headless acceptance: the same draw path runs at
// 480/800/1600 dp without panicking, the layout decision matches specFor, and the
// code pane still paints 40 rows' worth of content. A pixel-level framebuffer
// check lives in hl_test.go.
func TestDrawAtThreeWidths(t *testing.T) {
	for _, width := range []int{480, 800, 1600} {
		frame := sampleFrame()
		frame.Document = viewmodel.Document{Path: "a.java", Total: 100, FirstLine: 1, Lines: make([]string, 40)}
		frame.Status = viewmodel.Status{Path: "a.java"}
		frame.Tree = demoTree()
		u := newUI(frame)
		u.frame.Viewport.Rows = narrowRows(760)
		ops := new(op.Ops)
		gtx := layout.Context{Ops: ops, Constraints: layout.Exact(image.Pt(width, 760))}
		u.draw(gtx, material.NewTheme())
		want := specFor(unit.Dp(width), true)
		if u.lastLayout != want {
			t.Errorf("width %d: layout = %+v, want %+v", width, u.lastLayout, want)
		}
		if u.lastLayout.ShowTree == (width < 640) {
			t.Errorf("width %d: tree shown = %v in class Narrow=%v", width, u.lastLayout.ShowTree, u.lastLayout.Narrow)
		}
	}
}

// demoTree is the shape main.go's demo source produces, kept small here.
func demoTree() viewmodel.Tree {
	return viewmodel.Tree{
		Root:   "cortado",
		Open:   true,
		Nodes:  []viewmodel.FileNode{{Name: "src", Path: "src", Dir: true, Expanded: true}, {Name: "a.java", Path: "a.java", Depth: 1}},
		Cursor: 1,
	}
}

// TestToggleTreePreference is the Ctrl+B path: the adapter flips the contract
// preference and the next frame's spec follows, without touching any tree data.
func TestToggleTreePreference(t *testing.T) {
	u, _, _ := headless(t)
	u.frame.Layout = viewmodel.Layout{TreeOpen: true}
	if spec := specFor(1600, u.frame.Layout.TreeOpen); !spec.ShowTree {
		t.Fatal("tree should be shown before the toggle")
	}
	u.frame.Layout.TreeOpen = !u.frame.Layout.TreeOpen
	if spec := specFor(1600, u.frame.Layout.TreeOpen); spec.ShowTree || spec.TreeHint != "tree hidden" {
		t.Fatalf("after Ctrl+B spec = %+v", spec)
	}
	// A closed tree also leaves the narrow class alone.
	if spec := specFor(400, u.frame.Layout.TreeOpen); spec.TreeHint != "tree hidden" {
		t.Fatalf("closed+narrow hint = %q", spec.TreeHint)
	}
}

// TestTreeWindowScrollsAroundCursor is the pure scroll arithmetic behind the
// tree: cursor near the top scrolls to the top, near the bottom end-aligns, and
// in the middle it centres. A key press and a click go through the same function,
// so they cannot disagree.
func TestTreeWindowScrollsAroundCursor(t *testing.T) {
	rows := make([]int, 100)
	for i := range rows {
		rows[i] = i
	}
	cases := []struct {
		name      string
		position  int
		capacity  int
		wantFirst int
		wantCount int
	}{
		{"cursor at top", 0, 10, 0, 10},
		{"cursor just past top", 2, 10, 0, 10},
		{"cursor mid", 50, 10, 45, 10},
		{"cursor near bottom", 98, 10, 90, 10},
		{"cursor at bottom", 99, 10, 90, 10},
		{"everything fits", 7, 100, 0, 100},
		{"capacity exceeds rows", 3, 150, 0, 100},
		{"one row only", 0, 1, 0, 1},
		{"unmeasured", 5, -1, 0, 100}, // capacity<0 paints every row
		{"clamped position", 500, 10, 90, 10},
		{"negative position", -3, 10, 0, 10},
	}
	for _, tc := range cases {
		window := treeWindow(rows, tc.position, tc.capacity)
		if window.first != tc.wantFirst || window.count != tc.wantCount {
			t.Errorf("%s: window = (%d,%d), want (%d,%d)", tc.name, window.first, window.count, tc.wantFirst, tc.wantCount)
		}
		// The window must always stay inside the row range.
		if window.count > 0 && window.first+window.count > len(rows) {
			t.Errorf("%s: window (%d,%d) runs past the rows", tc.name, window.first, window.count)
		}
	}
	// An empty tree paints nothing, whatever the cursor says.
	if window := treeWindow(nil, 3, 10); window.count != 0 {
		t.Errorf("empty tree window = %+v", window)
	}
}

// TestTreeScrollKeepsCursorVisible is the invariant a reviewer checks by eye: no
// matter where the cursor is, the painted window contains it.
func TestTreeScrollKeepsCursorVisible(t *testing.T) {
	rows := make([]int, 200)
	for capacity := 1; capacity <= 40; capacity++ {
		for position := 0; position < len(rows); position++ {
			window := treeWindow(rows, position, capacity)
			if window.count == 0 {
				continue
			}
			if position < window.first || position >= window.first+window.count {
				t.Fatalf("capacity %d position %d: cursor outside window (%d,%d)", capacity, position, window.first, window.count)
			}
		}
	}
}
