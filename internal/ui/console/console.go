package console

import (
	"context"
	"strings"
	"sync"

	"github.com/rivo/tview"

	"gide/internal/spring"
	"gide/internal/ui/theme"
)

const DefaultCapacity = 5000

type Console interface {
	WriteLine(ctx context.Context, line string) error
	WriteLines(ctx context.Context, lines []string) error
	Clear(ctx context.Context) error
	SetState(ctx context.Context, state spring.RunState) error
	SetTheme(theme.Theme)
	Primitive() tview.Primitive
}

type view struct {
	mu       sync.Mutex
	text     *tview.TextView
	lines    []string
	capacity int
	colors   theme.Theme
	state    spring.RunState
}

func New(capacity int) Console {
	if capacity <= 0 {
		capacity = DefaultCapacity
	}
	text := tview.NewTextView().
		SetDynamicColors(false).
		SetWrap(false).
		SetScrollable(true)
	console := &view{text: text, capacity: capacity, colors: theme.Default(), state: spring.Stopped}
	console.SetTheme(console.colors)
	console.SetState(context.Background(), spring.Stopped)
	return console
}

func NewPlaceholder() Console {
	return New(DefaultCapacity)
}

func (v *view) WriteLine(ctx context.Context, line string) error {
	return v.WriteLines(ctx, []string{line})
}

func (v *view) WriteLines(ctx context.Context, lines []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, line := range lines {
		v.lines = append(v.lines, strings.TrimSuffix(line, "\r"))
	}
	if excess := len(v.lines) - v.capacity; excess > 0 {
		kept := make([]string, v.capacity)
		copy(kept, v.lines[excess:])
		v.lines = kept
	}
	v.render()
	return nil
}

func (v *view) Clear(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.lines = nil
	v.render()
	return nil
}

func (v *view) SetState(ctx context.Context, state spring.RunState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.state = state
	v.renderState()
	return nil
}

func (v *view) SetTheme(colors theme.Theme) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.colors = colors
	v.text.SetTextColor(colors.Colors[theme.Foreground]).SetBackgroundColor(colors.Colors[theme.Background]).SetBorderColor(colors.Colors[theme.Foreground])
	v.renderState()
}

func (v *view) renderState() {
	mark := "■"
	color := v.colors.Colors[theme.Muted]
	switch v.state {
	case spring.Starting, spring.Stopping:
		mark = "…"
		color = v.colors.Colors[theme.Warning]
	case spring.Running:
		mark = "●"
		color = v.colors.Colors[theme.Success]
	case spring.Failed:
		mark = "✗"
		color = v.colors.Colors[theme.Error]
	}
	v.text.SetTitle(" " + mark + " " + v.state.String() + " ").SetTitleColor(color)
}

func (v *view) render() {
	v.text.SetText(strings.Join(v.lines, "\n"))
	v.text.ScrollToEnd()
}

func (v *view) Primitive() tview.Primitive {
	return v.text
}

var _ Console = (*view)(nil)
