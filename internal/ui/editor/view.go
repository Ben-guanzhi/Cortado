package editor

import (
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"gide/internal/ui/theme"
)

// Primitive is the tview widget handle exposed by the view adapter. The
// logic layer references this alias only, keeping tview out of every other
// editor file (boundary lint enforces it).
type Primitive = tview.Primitive

type editorView struct {
	*tview.Box
	area      *tview.TextArea
	component *Component
	colors    theme.Theme
	loading   bool
}

type syntaxScreen struct {
	tcell.Screen
	view   *editorView
	innerX int
	innerY int
}

func newEditorView(component *Component) *editorView {
	colors := theme.Default()
	base := tcell.StyleDefault.Foreground(colors.Colors[theme.Foreground]).Background(colors.Colors[theme.Background])
	area := tview.NewTextArea().
		SetWrap(false).
		SetTextStyle(base).
		SetSelectedStyle(base.Background(tcell.ColorDarkSlateGray))
	view := &editorView{
		Box:       tview.NewBox(),
		area:      area,
		component: component,
		colors:    colors,
	}
	view.SetBorder(true).SetTitle("Editor")
	view.SetBackgroundColor(colors.Colors[theme.Background])
	area.SetChangedFunc(func() {
		if !view.loading {
			component.textChanged()
		}
	})
	area.SetMovedFunc(func() {
		if !view.loading {
			component.cursorMoved()
		}
	})
	return view
}

func (v *editorView) SetTheme(colors theme.Theme) {
	v.colors = colors
	base := tcell.StyleDefault.Foreground(colors.Colors[theme.Foreground]).Background(colors.Colors[theme.Background])
	v.SetBackgroundColor(colors.Colors[theme.Background]).SetBorderColor(colors.Colors[theme.Foreground]).SetTitleColor(colors.Colors[theme.Keyword])
	v.area.SetTextStyle(base).SetSelectedStyle(base.Background(colors.Colors[theme.Selection]))
}

func (v *editorView) SetTitle(title string) *editorView {
	v.Box.SetTitle(title)
	return v
}

func (v *editorView) Focus(delegate func(p tview.Primitive)) {
	v.area.Focus(delegate)
}

func (v *editorView) Blur() {
	v.area.Blur()
}

func (v *editorView) HasFocus() bool {
	return v.area.HasFocus()
}

func (v *editorView) InputHandler() func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
	return func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
		if event.Key() == tcell.KeyTab && event.Modifiers() == tcell.ModNone {
			_, start, end := v.area.GetSelection()
			v.area.Replace(start, end, "  ")
			return
		}
		v.area.InputHandler()(event, setFocus)
	}
}

func (v *editorView) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	return func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (bool, tview.Primitive) {
		return v.area.MouseHandler()(action, event, func(tview.Primitive) { setFocus(v) })
	}
}

func (v *editorView) PasteHandler() func(text string, setFocus func(p tview.Primitive)) {
	return func(text string, setFocus func(p tview.Primitive)) {
		v.area.PasteHandler()(text, func(tview.Primitive) { setFocus(v) })
		v.component.textChanged()
	}
}

func (v *editorView) Draw(screen tcell.Screen) {
	v.Box.DrawForSubclass(screen, v)
	x, y, width, height := v.GetInnerRect()
	if width <= 0 || height <= 0 {
		return
	}
	lineCount := strings.Count(v.area.GetText(), "\n") + 1
	digits := len(strconv.Itoa(lineCount))
	if digits < 2 {
		digits = 2
	}
	gutterWidth := digits + 4
	if gutterWidth > width {
		gutterWidth = width
	}
	areaWidth := width - gutterWidth
	v.area.SetRect(x+gutterWidth, y, areaWidth, height)

	base := tcell.StyleDefault.Foreground(v.colors.Colors[theme.Foreground]).Background(v.colors.Colors[theme.Background])
	current := base.Background(tcell.ColorDarkBlue)
	_, _, cursorRow, _ := v.area.GetCursor()
	if cursorRow < 0 {
		cursorRow = 0
	}
	rowOffset, _ := v.area.GetOffset()
	if cursorRow-rowOffset >= 0 && cursorRow-rowOffset < height {
		for column := 0; column < areaWidth; column++ {
			screen.SetContent(x+gutterWidth+column, y+cursorRow-rowOffset, ' ', nil, current)
		}
	}

	innerX, innerY, _, _ := v.area.GetInnerRect()
	proxy := &syntaxScreen{Screen: screen, view: v, innerX: innerX, innerY: innerY}
	v.area.Draw(proxy)
	rowOffset, _ = v.area.GetOffset()

	v.component.mu.RLock()
	diagnostics := append([]Diagnostic(nil), v.component.diagnostics...)
	v.component.mu.RUnlock()
	severityByLine := make(map[int]Severity, len(diagnostics))
	for _, diagnostic := range diagnostics {
		currentSeverity, exists := severityByLine[diagnostic.Line]
		if !exists || diagnostic.Severity < currentSeverity {
			severityByLine[diagnostic.Line] = diagnostic.Severity
		}
	}
	for screenRow := 0; screenRow < height; screenRow++ {
		line := rowOffset + screenRow + 1
		style := base
		if line-1 == cursorRow {
			style = current
		}
		for column := 0; column < gutterWidth; column++ {
			screen.SetContent(x+column, y+screenRow, ' ', nil, style)
		}
		if line > lineCount {
			continue
		}
		number := strconv.Itoa(line)
		numberX := x + digits - len(number)
		for index, character := range number {
			screen.SetContent(numberX+index, y+screenRow, character, nil, style)
		}
		switch severityByLine[line] {
		case SeverityError:
			screen.SetContent(x+digits+1, y+screenRow, 'E', nil, style.Foreground(v.colors.Colors[theme.Error]))
			screen.SetContent(x+digits+2, y+screenRow, ' ', nil, style.Foreground(v.colors.Colors[theme.Error]))
		case SeverityWarning:
			screen.SetContent(x+digits+1, y+screenRow, 'W', nil, style.Foreground(v.colors.Colors[theme.Warning]))
			screen.SetContent(x+digits+2, y+screenRow, ' ', nil, style.Foreground(v.colors.Colors[theme.Warning]))
		}
	}
}

func (s *syntaxScreen) SetContent(x, y int, primary rune, combining []rune, style tcell.Style) {
	if primary != 0 && x >= s.innerX && y >= s.innerY {
		rowOffset, columnOffset := s.view.area.GetOffset()
		row := rowOffset + y - s.innerY
		column := columnOffset + x - s.innerX
		s.view.component.mu.RLock()
		var line highlightLine
		if row >= 0 && row < len(s.view.component.highlightLines) {
			line = s.view.component.highlightLines[row]
		}
		s.view.component.mu.RUnlock()
		if column >= 0 && column < len(line.Cells) {
			cluster := line.Clusters[line.Cells[column]]
			if color, exists := s.view.colors.Colors[cluster.Token]; exists {
				style = style.Foreground(color)
			}
		}
		_, _, cursorRow, _ := s.view.area.GetCursor()
		_, background, _ := style.Decompose()
		if row == cursorRow && background == s.view.colors.Colors[theme.Background] {
			style = style.Background(tcell.ColorDarkBlue)
		}
	}
	s.Screen.SetContent(x, y, primary, combining, style)
}
