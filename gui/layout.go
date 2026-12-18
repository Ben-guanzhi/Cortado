package main

import (
	"gioui.org/layout"
	"gioui.org/unit"

	"gide/internal/viewmodel"
)

// Layout metrics live here and nowhere else, so a size budget can be measured or
// tuned without hunting through widget callbacks. All values are in Dp; the
// ratios are unitless on purpose (a window resized to 2x keeps the same split).
const (
	// treeFraction is the share of the *content* width the file tree takes when
	// the window is wide. The TUI tree panel is 25% of the terminal width, so
	// both adapters land on the same proportion.
	treeFraction = 0.22

	// treeMinWidth keeps file names readable; treeMaxWidth stops a 4K window from
	// handing the tree half the screen.
	treeMinWidth = unit.Dp(200)
	treeMaxWidth = unit.Dp(360)

	// Breakpoints. Below narrowWidth the tree is collapsed to a one-line strip
	// (the editor needs the room); between narrow and wide the tree is shown at
	// treeFraction but never wider than treeMaxWidth.
	narrowWidth = unit.Dp(640)
	wideWidth   = unit.Dp(1024)

	// Fixed rows.
	headerHeight = unit.Dp(22)
	statusHeight = unit.Dp(20)
	swatchHeight = unit.Dp(18)

	// layoutTreeRow is one tree row height; the code pane uses the same rhythm.
	layoutTreeRow = unit.Dp(19)

	// Gutter/indent for one tree level and one status-bar segment.
	treeIndent = unit.Dp(12)
	treePad    = unit.Dp(6)
)

// layoutSpec is the result of the responsive decision: everything draw() needs to
// know about width, computed once per frame by a pure function so it can be
// tested at 320/800/1600 dp without opening a window.
type layoutSpec struct {
	Narrow    bool // collapsed tree, reduced chrome
	ShowTree  bool // the tree column is drawn at all
	TreeWidth unit.Dp
	TreeHint  string // why the width is what it is, shown in the status bar
}

// specFor computes the layout for a content width in Dp. It is deliberately a
// function of width and the user's open/closed preference only: no aspect ratio,
// no DPI, so a resize that keeps the same logical width keeps the same layout.
func specFor(width unit.Dp, treeOpen bool) layoutSpec {
	spec := layoutSpec{Narrow: width < narrowWidth}
	if !treeOpen {
		spec.TreeHint = "tree hidden"
		return spec
	}
	if spec.Narrow {
		// Narrow fallback: no column at all. A 200dp tree in a 500dp window would
		// leave the editor under 300dp, which is worse than no tree; the user can
		// still open it by widening the window or pressing Ctrl+B.
		spec.TreeHint = "tree collapsed (narrow)"
		return spec
	}
	spec.ShowTree = true
	widthDp := unit.Dp(float32(width) * treeFraction)
	if widthDp < treeMinWidth {
		widthDp = treeMinWidth
	}
	if widthDp > treeMaxWidth {
		widthDp = treeMaxWidth
	}
	// A medium window uses the same fraction; the clamp is what keeps the editor
	// usable, so the split stays "stable" rather than jumping at a breakpoint.
	spec.TreeWidth = widthDp
	// The hint quotes the constant instead of a hard-coded "22%", so retuning
	// treeFraction cannot leave a stale number on the status bar.
	percent := itoa(int(treeFraction*100)) + "%"
	if width < wideWidth {
		spec.TreeHint = "tree " + percent + " (medium)"
	} else {
		spec.TreeHint = "tree " + percent + " (wide)"
	}
	return spec
}

// narrowRows is how many body rows a window of this height can show once the
// chrome is subtracted. It keeps the "40 visible rows" guarantee honest: the GUI
// paints whatever the viewport says, and this is what the demo source sizes to.
func narrowRows(height unit.Dp) int {
	body := height - headerHeight - statusHeight
	if body < 1 {
		return 1
	}
	// 13sp line + 2dp padding per row, mirroring paneBody.
	const rowHeight = unit.Dp(19)
	rows := int(body / rowHeight)
	if rows < 1 {
		rows = 1
	}
	return rows
}

// treeRowText is the label of one tree row: indentation plus a fold marker. Pure
// so the indentation can be asserted without a font.
func treeRowText(node viewmodel.FileNode) (indent int, marker string) {
	indent = node.Depth
	switch {
	case node.Dir && node.Expanded:
		marker = "▾ "
	case node.Dir:
		marker = "▸ "
	default:
		marker = "  "
	}
	return indent, marker
}

// contentWidth is the window width in Dp. A zero metric (a headless test that
// never set one) falls back to 1dp per pixel instead of dividing by zero.
func contentWidth(gtx layout.Context) unit.Dp {
	ppdp := gtx.Metric.PxPerDp
	if ppdp == 0 {
		ppdp = 1
	}
	return unit.Dp(float32(gtx.Constraints.Max.X) / ppdp)
}

// treeWindow is the tree's scroll arithmetic: of the visible row indices, which
// ones fit in `capacity` lines given the cursor position. It is a pure function
// of (rows, cursor, capacity) so a key press and a click scroll identically and
// the internal/viewmodel.Tree cursor stays the single source of truth.
//
// `position` is the cursor's index inside rows. capacity < 0 means "not measured
// yet" and paints everything, which is what a headless test sees.
func treeWindow(rows []int, position, capacity int) (window struct{ first, count int }) {
	if len(rows) == 0 {
		return window
	}
	if capacity < 0 {
		capacity = len(rows)
	}
	if position < 0 {
		position = 0
	}
	if position >= len(rows) {
		position = len(rows) - 1
	}
	switch {
	case capacity >= len(rows):
		return struct{ first, count int }{0, len(rows)}
	case position < capacity/2:
		// Cursor in the top half: scroll to the top.
		return struct{ first, count int }{0, capacity}
	case position+capacity/2 >= len(rows)-1:
		// Cursor in the bottom half: end-aligned window.
		first := len(rows) - capacity
		if first < 0 {
			first = 0
		}
		return struct{ first, count int }{first, capacity}
	default:
		// Cursor in the middle: centre it.
		first := position - capacity/2
		return struct{ first, count int }{first, capacity}
	}
}
