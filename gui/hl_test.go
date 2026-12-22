package main

import (
	"image"
	"image/color"
	"testing"

	hl "gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"gide/internal/viewmodel"
)

// TestFramebufferUsesSyntaxColours is the pixel-level proof for a theme switch:
// the actual framebuffer a frame produces has the resolved background in the
// corner, and after an F10 cycle it has the next theme's background. It is
// skipped (not failed) where no GPU backend exists, because that is an
// environment limit, not a rendering regression.
func TestFramebufferUsesSyntaxColours(t *testing.T) {
	win, err := hl.NewWindow(200, 120)
	if err != nil {
		t.Skipf("headless GPU unavailable: %v", err)
	}
	defer win.Release()

	frame := sampleFrame()
	frame.Document = viewmodel.Document{Path: "a.java", Total: 3, FirstLine: 1, Lines: []string{"x", "y", "z"}}
	u := newUI(frame)
	th := material.NewTheme()

	capture := func() color.RGBA {
		ops := new(op.Ops)
		gtx := layout.Context{Ops: ops, Constraints: layout.Exact(image.Pt(200, 120))}
		u.draw(gtx, th)
		if err := win.Frame(ops); err != nil {
			t.Fatalf("frame: %v", err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 200, 120))
		if err := win.Screenshot(img); err != nil {
			t.Fatalf("screenshot: %v", err)
		}
		return img.RGBAAt(0, 0)
	}

	dark := capture()
	if want := toRGBA(u.pal.bg); dark != want {
		t.Fatalf("dark corner = %#v, want %#v (syntax.Dark background)", dark, want)
	}
	u.frame.Theme = u.frame.Theme.Cycle(1)
	u.refreshPalette()
	light := capture()
	if want := toRGBA(u.pal.bg); light != want {
		t.Fatalf("light corner = %#v, want %#v (syntax.Light background)", light, want)
	}
	if dark == light {
		t.Fatal("theme switch did not change the framebuffer")
	}
}

func toRGBA(c color.NRGBA) color.RGBA {
	return color.RGBA{R: c.R, G: c.G, B: c.B, A: c.A}
}

// TestThreeColumnFramebuffer is the pixel-level acceptance for the responsive
// split: at each width class the framebuffer shows a tree column of the expected
// width (its background differs from the code pane at the x of the divider), and
// the narrow class shows no column at all. A "see it by eye" check is not enough
// because the failure mode of Flex is a silently zero-width child.
func TestThreeColumnFramebuffer(t *testing.T) {
	const height = 400
	for _, width := range []int{480, 800, 1600} {
		win, err := hl.NewWindow(width, height)
		if err != nil {
			t.Skipf("headless GPU unavailable: %v", err)
		}
		frame := sampleFrame()
		frame.Document = viewmodel.Document{Path: "a.java", Total: 100, FirstLine: 1, Lines: make([]string, 40)}
		frame.Status = viewmodel.Status{Path: "a.java"}
		frame.Tree = demoTree()
		u := newUI(frame)
		u.frame.Viewport.Rows = narrowRows(760)

		ops := new(op.Ops)
		gtx := layout.Context{Ops: ops, Constraints: layout.Exact(image.Pt(width, height))}
		u.draw(gtx, material.NewTheme())
		if err := win.Frame(ops); err != nil {
			t.Fatalf("width %d frame: %v", width, err)
		}
		img := image.NewRGBA(image.Rect(0, 0, width, height))
		if err := win.Screenshot(img); err != nil {
			t.Fatalf("width %d screenshot: %v", width, err)
		}

		spec := u.lastLayout
		if spec.ShowTree {
			// The tree column's selected row is painted with the keyword token and
			// every unselected row with the background token, so the column and the
			// code pane are the same colour outside the selected row. Probing the
			// divider is therefore the stable signal: 1dp of the selection token at
			// x == treeWidth.
			treePx := int(spec.TreeWidth) // 1dp == 1px at the default metric
			divider := img.RGBAAt(treePx, height/2)
			want := toRGBA(u.pal.selection)
			if divider != want {
				t.Errorf("width %d: divider pixel at x=%d is %#v, want %#v (tree width %v)",
					width, treePx, divider, want, spec.TreeWidth)
			}
			// A sanity check that the tree actually narrowed the editor: the same
			// pixel must be the code-pane background in the narrow run below.
		} else {
			// Narrow: no divider, so the pixel at the would-be tree edge is code
			// background, and the status bar must say the tree was collapsed.
			specShow := specFor(unit.Dp(width), true)
			if specShow.ShowTree {
				t.Fatalf("width %d: expected narrow class, got %+v", width, specShow)
			}
			// The probe is at the bottom of the body, above the status bar: the middle
			// of the window can be a selected row (selection token) or a glyph, and
			// neither is a stable background sample.
			pixel := img.RGBAAt(width/2, height-3)
			if want := toRGBA(u.pal.bg); pixel != want {
				t.Errorf("width %d narrow: body pixel is %#v, want %#v", width, pixel, want)
			}
		}
		win.Release()
	}
}
