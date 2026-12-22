package main

import (
	"image"
	"image/color"
	"unicode/utf8"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	editorcore "gide/internal/editor-core"
	"gide/internal/syntax"
	"gide/internal/viewmodel"
)

// pane is the focus tag of the code pane. The pane owns navigation keys; the
// input editor owns text/IME keys. Which one is focused is the only thing that
// decides who sees an arrow key, so the two never fight over it.
type paneTag struct{}

// treeTag is the focus tag of the file tree. The tree keeps its own focus so its
// arrows move the selection instead of the code viewport; the adapter only
// swaps which tag holds focus (Tab), never the data.
type treeTag struct{}

// ui holds the adapter's view state. Everything drawn comes from frame, the
// single viewmodel snapshot for this frame; the fields below are either that
// snapshot, its resolution (pal), or genuinely local input state (input,
// clickers) that no other adapter sees.
type ui struct {
	// frame is the whole contract snapshot. Reading it as one value is the point:
	// the bar, the tree and the code pane cannot disagree about which document is
	// open the way three separate getters could.
	frame viewmodel.Frame

	// pal is frame.Theme resolved to bytes; it is rebuilt whenever the theme
	// changes, never mutated per token at a paint site.
	pal palette

	// input is the IME surface. Until core/session exposes an editable buffer,
	// this is where composition can be exercised: the committed text stays
	// local view state.
	input widget.Editor
	click widget.Clickable

	treeHeader widget.Clickable

	// treeRows holds one clickable per painted row, grown as the window grows.
	// Reusing them keeps a scroll from reallocating every row op each frame.
	treeRows []widget.Clickable

	// lastLayout is this frame's responsive decision, computed once so the key
	// handler and the painter agree.
	lastLayout layoutSpec

	// hl colours the code pane when a grammar matches the open file. It is nil for
	// a path with no grammar, which paints plain text.
	hl   *highlighter
	lang editorcore.Language
	// spans is this frame's token batch, nil when nothing could be coloured.
	spans *viewmodel.Highlighted

	// sink writes view state back to the source (viewport, theme, layout, tree
	// selection). Those values are contract state (viewmodel.Frame includes
	// them); this field only owns the write path, and is zero until main() binds
	// it (headless tests leave it unbound, which keeps them single-adapter).
	sink sourceSink

	pane  paneTag
	treeF treeTag
	quit  bool
	first bool
	rows  int // visible rows the last frame measured, for the next request
}

func newUI(frame viewmodel.Frame) *ui {
	u := &ui{frame: frame, first: true}
	u.refreshPalette()
	// A frame whose viewport was never written starts at the top of its window.
	if u.frame.Viewport.FirstLine == 0 && u.frame.Document.FirstLine > 1 {
		u.frame.Viewport.FirstLine = u.frame.Document.FirstLine - 1
		u.frame.Viewport.Cursor = u.frame.Document.FirstLine - 1
	}
	u.frame.Viewport = u.frame.Viewport.Clamp(u.frame.Document.Total)
	u.input.SingleLine = true
	u.input.InputHint = key.HintText
	return u
}

// applyFrame is the one place that asks the source for state. It takes a
// snapshot, adopts the shared viewport it echoes back, and narrows the document
// to the window the viewport covers.
//
// Calling it once per frame is what keeps the bar, the tree and the code pane on
// the same document; asking separately would let them disagree mid-draw.
func (u *ui) applyFrame(source Source, rows int) {
	u.frame = source.Frame()
	if rows > 0 {
		u.rows = rows
	}
	if u.rows > 0 {
		u.frame.Viewport.Rows = u.rows
	}
	first, count := u.frame.Viewport.Clamp(u.frame.Document.Total).Visible(u.frame.Document.Total)
	u.frame.Viewport = u.frame.Viewport.Clamp(u.frame.Document.Total)
	u.frame.Document = source.Window(first, count)
	u.refreshPalette()
	u.refreshHighlight()
}

// refreshHighlight re-colours the current window, and rebuilds the highlighter
// when the open file changed language. Rebuilding is the only place a parser is
// created, so switching files cannot leak one.
func (u *ui) refreshHighlight() {
	path := u.frame.Document.Path
	language := editorcore.Language(u.frame.Document.Language)
	if language == "" {
		language = editorcore.LanguageForPath(path)
	}
	if u.hl == nil || u.lang != language {
		u.hl.close()
		u.hl = newHighlighter(path)
		u.lang = language
	}
	u.spans = u.hl.highlight(u.frame.Document)
}

// refreshPalette rebuilds pal from the contract theme. Everything colour-related
// goes through here, so a theme switch is one call and the whole frame repaints
// from the same token -> spec -> bytes path as the first frame.
func (u *ui) refreshPalette() {
	u.pal = resolvePalette(u.frame.Theme)
}

// filters are the pane's keyboard interests. The FocusFilter makes the tag a
// legal focus target (Gio only keeps focus on a focusable handler) and delivers
// FocusEvents; Ctrl+Q is declared with Focus: nil, which by Gio's own matching
// rule means "any focus", so it quits while the IME surface is typing.
//
// Navigation keys are only registered while the pane owns the keyboard. Gio
// routes an event to the first handler that asks for it, and this code runs
// before the widgets are laid out, so a registered arrow filter would swallow
// the key before widget.Editor could move its caret.
func (u *ui) filters(inputFocused, treeFocused bool) []event.Filter {
	filters := []event.Filter{
		key.FocusFilter{Target: &u.pane},
		key.FocusFilter{Target: &u.treeF},
		key.Filter{Name: key.NameEscape},
		key.Filter{Name: key.NameTab},
		key.Filter{Name: key.NameReturn},
		key.Filter{Name: key.NameEnter},
		key.Filter{Name: key.NameF10},
		key.Filter{Name: key.NameF10, Required: key.ModShift},
		key.Filter{Name: "B", Required: key.ModShortcut},
		key.Filter{Focus: nil, Name: "Q", Required: key.ModShortcut},
	}
	if inputFocused {
		return filters
	}
	if treeFocused {
		// The tree consumes Enter/Return itself; registering them here would
		// steal the toggle before the tree handler sees it.
		return append(filters,
			key.Filter{Name: key.NameUpArrow},
			key.Filter{Name: key.NameDownArrow},
		)
	}
	return append(filters,
		key.Filter{Name: key.NameUpArrow},
		key.Filter{Name: key.NameDownArrow},
		key.Filter{Name: key.NamePageUp},
		key.Filter{Name: key.NamePageDown},
		key.Filter{Name: key.NameHome},
		key.Filter{Name: key.NameEnd},
	)
}

// handleKeys drains key events and folds them into the viewport. It is the only
// place the adapter touches view state, and it touches nothing else: no LSP, no
// git, no config, no file IO.
func (u *ui) handleKeys(gtx layout.Context) {
	for {
		inputFocused := gtx.Focused(&u.input)
		treeFocused := gtx.Focused(&u.treeF)
		ev, ok := gtx.Event(u.filters(inputFocused, treeFocused)...)
		if !ok {
			return
		}
		switch ev := ev.(type) {
		case key.FocusEvent:
			// Losing and regaining focus needs no state: the viewport is the
			// truth either way, so a refocus resumes exactly where it stopped.
			continue
		case key.Event:
			// Esc hands the keyboard back to the code pane. It only means
			// something while another owner has it.
			if ev.Name == key.NameEscape && ev.State == key.Press && (inputFocused || treeFocused) {
				gtx.Execute(key.FocusCmd{Tag: &u.pane})
				continue
			}
			// Tab cycles pane -> tree -> pane. Gio only moves focus on its own
			// Tab handling when no handler claims the key, so this keeps the
			// order explicit and testable.
			if ev.Name == key.NameTab && ev.State == key.Press && ev.Modifiers == 0 && !inputFocused {
				var next event.Tag = &u.treeF
				if treeFocused || !u.lastLayout.ShowTree {
					next = &u.pane
				}
				gtx.Execute(key.FocusCmd{Tag: next})
				continue
			}
			if intent := treeIntent(ev); intent == intentToggleTree {
				u.frame.Layout.TreeOpen = !u.frame.Layout.TreeOpen
				u.sink.setLayout(u.frame.Layout)
				if !u.frame.Layout.TreeOpen && treeFocused {
					gtx.Execute(key.FocusCmd{Tag: &u.pane})
				}
				continue
			}
			// Ownership first: with the tree focused, ↑/↓/Enter mean tree actions,
			// even though the same keys are in the pane's vocabulary. Resolving the
			// global intent first would let the pane steal them.
			intent := intentNone
			if treeFocused {
				intent = treeIntent(ev)
			}
			if intent == intentNone {
				intent = keyIntent(ev)
			}
			if intent == intentNone {
				continue
			}
			// Ctrl+Q always quits, whatever holds focus.
			if intent == intentQuit {
				u.quit = true
				continue
			}
			// F10 belongs to the adapter, not to the text being composed: cycling
			// a palette never edits a buffer, so it stays live while IME has focus.
			if intent == intentThemeNext || intent == intentThemePrev {
				step := 1
				if intent == intentThemePrev {
					step = -1
				}
				u.frame.Theme = u.frame.Theme.Cycle(step)
				u.sink.setTheme(u.frame.Theme)
				u.refreshPalette()
				continue
			}
			// While the IME surface is focused nothing else may consume keys.
			if inputFocused {
				continue
			}
			// Tree navigation owns ↑/↓ and Enter while the tree has focus; the
			// code pane keeps them otherwise. Same key, decided by focus.
			if treeFocused {
				u.applyTree(intent)
				continue
			}
			u.apply(intent)
		}
	}
}

// applyTree is the tree's whole input vocabulary: move the selection, open a
// file, toggle a directory. It writes only viewmodel.Tree plus the one session
// call an open needs; it never touches a service itself.
func (u *ui) applyTree(intent intent) {
	switch intent {
	case intentTreeUp:
		u.frame.Tree = u.frame.Tree.Move(-1)
	case intentTreeDown:
		u.frame.Tree = u.frame.Tree.Move(1)
	case intentTreeToggle:
		node, ok := u.frame.Tree.Selected()
		if !ok {
			return
		}
		if node.Dir {
			u.frame.Tree = u.frame.Tree.Toggle()
		} else {
			// Enter on a file opens it, which is the one thing the tree can do
			// beyond moving the selection.
			u.sink.open(node.Path)
			return
		}
	}
	u.sink.setTree(u.frame.Tree)
}

func (u *ui) apply(intent intent) {
	total := u.frame.Document.Total
	switch intent {
	case intentLineUp:
		u.frame.Viewport = u.frame.Viewport.Move(-1, total)
	case intentLineDown:
		u.frame.Viewport = u.frame.Viewport.Move(1, total)
	case intentPageUp:
		u.frame.Viewport = u.frame.Viewport.Page(-1, total)
	case intentPageDown:
		u.frame.Viewport = u.frame.Viewport.Page(1, total)
	case intentTop:
		u.frame.Viewport = u.frame.Viewport.Top(total)
	case intentBottom:
		u.frame.Viewport = u.frame.Viewport.Bottom(total)
	default:
		return
	}
	u.publishViewport()
}

// publishViewport writes the shared viewport back to the source. The viewport is
// contract state (viewmodel.Frame includes it), so the core must see every move;
// the echo it returns is authoritative, because the core may clamp differently
// once the real buffer (not the demo's fixed total) is behind it.
func (u *ui) publishViewport() {
	if accepted := u.sink.push(u.frame.Viewport); accepted != (viewmodel.Viewport{}) {
		u.frame.Viewport = accepted
	}
}

// windowLines returns the buffer lines the pane should paint, honouring the
// model's window (Document.Lines may already be a slice of the buffer) so a
// huge file still costs only one screen of work.
func (u *ui) windowLines() []string {
	if u.frame.Document.Empty() {
		return nil
	}
	first, rows := u.frame.Viewport.Visible(u.frame.Document.Total)
	base := u.frame.Document.FirstLine - 1 // Document.Lines[0] is this buffer line
	start := first - base
	if start < 0 {
		start = 0
	}
	if start > len(u.frame.Document.Lines) {
		start = len(u.frame.Document.Lines)
	}
	end := start + rows
	if end > len(u.frame.Document.Lines) {
		end = len(u.frame.Document.Lines)
	}
	return u.frame.Document.Lines[start:end]
}

func (u *ui) draw(gtx layout.Context, th *material.Theme) layout.Dimensions {
	if u.first {
		u.first = false
		// Nothing is focused on the first frame; the code pane is the default
		// owner so the window is navigable without a click.
		gtx.Execute(key.FocusCmd{Tag: &u.pane})
	}
	// One responsive decision per frame, from the content width only. It is
	// stored so the key handler (Tab, narrow fallback) sees the same answer the
	// painter used instead of recomputing it with a different rounding.
	u.lastLayout = specFor(contentWidth(gtx), u.frame.Layout.TreeOpen)
	u.handleKeys(gtx)
	// Both focusable tags are declared every frame; without the op Gio drops
	// focus to nil on the next frame.
	event.Op(gtx.Ops, &u.pane)
	event.Op(gtx.Ops, &u.treeF)

	paint.Fill(gtx.Ops, u.pal.bg)

	header := labelText(u.frame.Document.Path, u.frame.Document.Language, u.frame.Document.Total)
	bar := u.statusBarText(gtx)

	// Three columns: [tree][editor] over the shared bottom bars. The tree is
	// Rigid (its width is the responsive decision) and the editor is Flexed, so
	// a resize gives all the extra width to the code, never the tree.
	body := layout.Flex{Axis: layout.Horizontal}.Layout
	columns := func(gtx layout.Context) layout.Dimensions {
		if !u.lastLayout.ShowTree {
			return u.codePane(th)(gtx)
		}
		return body(gtx,
			layout.Rigid(u.treeColumn(th)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				// A 1dp rule keeps the columns legible on a dark palette where
				// the tree and the code share a background.
				size := image.Point{X: gtx.Dp(1), Y: gtx.Constraints.Max.Y}
				gtx.Constraints = layout.Exact(size)
				paint.FillShape(gtx.Ops, u.pal.selection, clip.Rect(image.Rectangle{Max: size}).Op())
				return layout.Dimensions{Size: size}
			}),
			layout.Flexed(1, u.codePane(th)),
		)
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(padded(label(th, unit.Sp(14), header, u.pal.muted))),
		layout.Flexed(1, columns),
		layout.Rigid(padded(u.inputBar(th))),
		layout.Rigid(padded(u.swatches(th))),
		layout.Rigid(padded(label(th, unit.Sp(12), bar, u.pal.keyword))),
	)
}

// treeColumn is the left column: a header row plus the rows of
// viewmodel.Tree.Visible() that fit, scrolled to keep the cursor in view.
//
// Scrolling is pure: treeWindow() decides which rows to paint from the cursor and
// the visible height, so a key press and a click scroll identically and the
// contract (internal/viewmodel.Tree) stays the only source of truth. Hidden
// descendants are never built, so a collapsed directory costs nothing to paint.
func (u *ui) treeColumn(th *material.Theme) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		size := image.Point{X: gtx.Dp(u.lastLayout.TreeWidth), Y: gtx.Constraints.Max.Y}
		gtx.Constraints = layout.Exact(size)
		defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
		paint.FillShape(gtx.Ops, u.pal.bg, clip.Rect(image.Rectangle{Max: size}).Op())

		rowHeight := gtx.Dp(layoutTreeRow)
		if rowHeight <= 0 {
			rowHeight = 1
		}

		// Header: its own click target, so clicking it focuses the tree without
		// selecting a row (there is none).
		header := u.frame.Tree.Root
		if header == "" {
			header = "files"
		}
		headerStyle := u.treeRow(th, false, u.treeRowLabel(th, 0, "", header, u.pal.comment))
		if u.treeHeader.Clicked(gtx) {
			gtx.Execute(key.FocusCmd{Tag: &u.treeF})
		}
		headerBox := u.treeHeader.Layout(gtx, headerStyle)

		// Rows: the window, then the clicks on it.
		visible := u.frame.Tree.Visible()
		window := treeWindow(visible, u.frame.Tree.Cursor, (size.Y-headerBox.Size.Y)/rowHeight)
		changed := u.changedPaths()

		children := make([]layout.FlexChild, 0, window.count+1)
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return headerBox
		}))
		for position := range window.count {
			position := position
			index := visible[window.first+position]
			node := u.frame.Tree.Nodes[index]
			indent, marker := treeRowText(node)
			selected := index == u.frame.Tree.Cursor
			dirty := node.Changed
			if _, ok := changed[node.Path]; ok {
				dirty = true
			}
			colour := u.pal.fg
			switch {
			case selected:
				// A selected row inverts (background token behind foreground text)
				// instead of tinting, so it stays legible in every built-in
				// palette without a second colour decision.
				colour = u.pal.bg
			case node.Dir:
				colour = u.pal.keyword
			case dirty:
				colour = u.pal.warning
			}
			row := u.treeRow(th, selected, u.treeRowLabel(th, indent, marker, node.Name, colour))
			if position >= len(u.treeRows) {
				u.treeRows = append(u.treeRows, widget.Clickable{})
			}
			clickable := &u.treeRows[position]
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				// A click selects the row and focuses the tree; a directory row
				// also toggles, which is what Enter does on the keyboard.
				if clickable.Clicked(gtx) {
					u.frame.Tree.Cursor = index
					gtx.Execute(key.FocusCmd{Tag: &u.treeF})
					if node.Dir {
						u.frame.Tree = u.frame.Tree.Toggle()
					} else {
						u.sink.open(node.Path)
					}
					u.sink.setTree(u.frame.Tree)
				}
				return row(gtx)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
}

// changedPaths indexes the git snapshot by path. A tree with many rows would
// otherwise be O(rows x changes) per frame.
func (u *ui) changedPaths() map[string]bool {
	if len(u.frame.Git.Changed) == 0 {
		return nil
	}
	index := make(map[string]bool, len(u.frame.Git.Changed))
	for _, file := range u.frame.Git.Changed {
		index[file.Path] = true
	}
	return index
}

// treeRowLabel is one row's text with its indent and fold marker.
func (u *ui) treeRowLabel(th *material.Theme, indent int, marker, name string, colour color.NRGBA) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		left := treePad + treeIndent*unit.Dp(float32(indent))
		return layout.Inset{Left: left, Right: treePad}.Layout(gtx, label(th, unit.Sp(13), marker+name, colour))
	}
}

// treeRow gives every row the same height (layoutTreeRow) so the tree keeps a
// steady rhythm while the window is resized, and paints the selection background
// behind the selected one using the keyword token rather than a new colour.
func (u *ui) treeRow(th *material.Theme, selected bool, content layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		size := image.Point{X: gtx.Constraints.Max.X, Y: gtx.Dp(layoutTreeRow)}
		if !selected {
			gtx.Constraints = layout.Exact(size)
			content(gtx)
			return layout.Dimensions{Size: size}
		}
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(size)
				paint.FillShape(gtx.Ops, u.pal.keyword, clip.Rect(image.Rectangle{Max: size}).Op())
				return layout.Dimensions{Size: size}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(size)
				return content(gtx)
			}),
		)
	}
}

// swatches draws one block per token of the vocabulary, in canonical order, then
// the theme name. It is the visible proof that every colour on screen comes from
// internal/syntax: the strip is painted from the same palette the body uses, and
// a theme switch changes it in the same frame as everything else.
func (u *ui) swatches(th *material.Theme) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, len(syntax.Names())+1)
		children = append(children, layout.Rigid(label(th, unit.Sp(12), u.pal.name+"  ", u.pal.muted)))
		for _, token := range syntax.Names() {
			token := token
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					size := gtx.Dp(unit.Dp(16))
					gtx.Constraints = layout.Exact(image.Pt(size*len(tokenLabel(token)), size))
					paint.FillShape(gtx.Ops, u.pal.rgb(token), clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Op())
					return layout.Dimensions{Size: gtx.Constraints.Max}
				})
			}))
		}
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
	}
}

// tokenLabel is the short tag a swatch stands for, so a reviewer can map a block
// back to a token without opening the source.
func tokenLabel(token syntax.Token) string {
	switch token {
	case syntax.Background:
		return "bg"
	case syntax.Foreground:
		return "fg"
	case syntax.Keyword:
		return "kw"
	case syntax.String:
		return "str"
	case syntax.Comment:
		return "cm"
	case syntax.Annotation:
		return "an"
	case syntax.Success:
		return "ok"
	case syntax.Warning:
		return "wr"
	case syntax.Error:
		return "err"
	case syntax.Muted:
		return "mu"
	case syntax.Selection:
		return "sel"
	}
	return "?"
}

// codePane paints exactly the viewport's window and clips it, so the pane never
// scrolls independently of the model (no second source of truth).
func (u *ui) codePane(th *material.Theme) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		// Clicking the body takes focus back from the input surface.
		for u.click.Clicked(gtx) {
			gtx.Execute(key.FocusCmd{Tag: &u.pane})
		}
		return u.click.Layout(gtx, u.paneBody(th))
	}
}

func (u *ui) paneBody(th *material.Theme) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		lines := u.windowLines()
		size := image.Rectangle{Max: gtx.Constraints.Max}
		defer clip.Rect(size).Push(gtx.Ops).Pop()
		gtx.Constraints.Min = image.Point{}
		gtx.Constraints.Max.X = size.Max.X
		paint.Fill(gtx.Ops, u.pal.bg)

		first, _ := u.frame.Viewport.Visible(u.frame.Document.Total)
		children := make([]layout.FlexChild, 0, len(lines))
		for i := range lines {
			index := i
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(1), Bottom: unit.Dp(1)}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions {
						row := first + index
						selected := row == u.frame.Viewport.Cursor
						number := gutter(row + 1)
						text := truncate(lines[index], 200)
						if selected {
							paint.FillShape(gtx.Ops, u.pal.selection, clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Op())
						}
						return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
							layout.Rigid(label(th, unit.Sp(13), number, u.pal.muted)),
							layout.Flexed(1, u.lineLabel(th, row, text)),
						)
					})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
}

// lineLabel paints one code line, coloured per span when the highlight batch
// covers this buffer line. It falls back to a single foreground run otherwise, so
// a file with no grammar looks exactly like it did before highlighting.
func (u *ui) lineLabel(th *material.Theme, row int, text string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		spans := u.spansAt(row)
		if len(spans) <= 1 {
			return label(th, unit.Sp(13), text, u.pal.fg)(gtx)
		}
		children := make([]layout.FlexChild, 0, len(spans))
		for _, span := range spans {
			span := span
			children = append(children, layout.Rigid(label(th, unit.Sp(13), span.Text, tokenColour(u.pal, span.Token))))
		}
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
	}
}

// spansAt returns the spans of buffer line n, or none when the batch does not
// cover the window (a stale batch must never be painted).
func (u *ui) spansAt(row int) []viewmodel.Span {
	if u.spans == nil || !u.spans.Covers(u.frame.Document) {
		return nil
	}
	return u.spans.LineFor(row)
}

// inputBar is the IME surface. It is deliberately one line: this stage wires
// composition and commit, not editing (that needs core/session).
func (u *ui) inputBar(th *material.Theme) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		style := material.Editor(th, &u.input, "输入法演示：点这里聚焦，Esc 退回代码区")
		style.TextSize = unit.Sp(14)
		style.Color = u.pal.fg
		style.HintColor = u.pal.muted
		style.SelectionColor = u.pal.selection
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
			layout.Rigid(label(th, unit.Sp(12), "IME ", u.pal.comment)),
			layout.Flexed(1, style.Layout),
		)
	}
}

func (u *ui) statusBarText(gtx layout.Context) string {
	total := u.frame.Document.Total
	if total < 1 {
		total = 1
	}
	line := u.frame.Viewport.Line(total)
	branch := u.frame.Status.Branch
	if branch == "" {
		// Fall back to the git snapshot: a frame from core/session fills Git
		// before Status, and showing an empty branch would look like "no repo".
		branch = u.frame.Git.Branch
	}
	if branch == "" {
		// The TUI's status bar spells "no repository" as "-", and both adapters
		// show the same fact, so the GUI does not invent a different blank.
		branch = "-"
	}
	text := branch + dirtyMark(u.frame.Status.Dirty) + "  " + u.frame.Status.Path +
		"  " + itoa(line) + ":" + itoa(u.frame.Status.Column)
	// LSP, ahead/behind and the modified count are only shown once the source
	// reports them; an unwired frame (today's demo before G4) stays quiet rather
	// than printing a stray "off". G8a (ADR-0017): the display spelling is the
	// shared Host.LSPLabel ("Java off", "Importing workspace", ...), the same text
	// the TUI shows; the coarse LSP field stays the branch value for renderers.
	if u.frame.Status.LSPLabel != "" {
		text += "  ·  " + u.frame.Status.LSPLabel
	}
	if u.frame.Git.Ahead > 0 || u.frame.Git.Behind > 0 {
		text += "  ·  ↑" + itoa(u.frame.Git.Ahead) + " ↓" + itoa(u.frame.Git.Behind)
	}
	if modified := u.frame.Status.Modified; modified > 0 {
		text += "  ·  " + itoa(modified) + " changed"
	}
	if conflicts := u.frame.Git.Count(); conflicts > 0 {
		text += "  ·  " + itoa(conflicts) + " conflicts"
	}
	text += "  ·  theme " + u.pal.name
	if u.pal.fallback {
		text += " (unknown " + u.frame.Theme.Selected() + ", using default)"
	}
	if u.frame.Status.Message != "" {
		text += "  " + u.frame.Status.Message
	}
	if hint := focusHint(gtx, u); hint != "" {
		text += "  ·  " + hint
	}
	if u.lastLayout.TreeHint != "" {
		text += "  ·  " + u.lastLayout.TreeHint
	}
	return text
}

// focusHint reports which owner currently holds the keyboard, so a reviewer can
// see focus management instead of guessing at it.
func focusHint(gtx layout.Context, u *ui) string {
	switch {
	case gtx.Focused(&u.input):
		return "IME focused: arrows edit text, Esc returns, Ctrl+Q quits"
	case gtx.Focused(&u.pane):
		return "pane focused: ↑/↓ PgUp/PgDn Home/End, Ctrl+Q quits"
	}
	return "no focus"
}

func labelText(path, language string, total int) string {
	if language == "" {
		language = "text"
	}
	return path + "  ·  " + language + "  ·  " + itoa(total) + " lines"
}

func label(th *material.Theme, size unit.Sp, value string, c color.NRGBA) layout.Widget {
	style := material.Label(th, size, value)
	style.Color = c
	style.Shaper = th.Shaper
	style.Font.Typeface = th.Face
	return style.Layout
}

func padded(child layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, child)
	}
}

func gutter(line int) string {
	value := itoa(line)
	for len(value) < 6 {
		value = " " + value
	}
	return value + "  "
}

func dirtyMark(dirty bool) string {
	if dirty {
		return " ●"
	}
	return ""
}

func truncate(line string, limit int) string {
	if len(line) <= limit {
		return line
	}
	// Cut on a rune boundary so a Chinese line does not end in a broken byte.
	cut := line[:limit]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	var digits [20]byte
	i := len(digits)
	for value > 0 {
		i--
		digits[i] = byte('0' + value%10)
		value /= 10
	}
	if negative {
		i--
		digits[i] = '-'
	}
	return string(digits[i:])
}
