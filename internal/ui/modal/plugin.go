package modal

import (
	"context"
	"sync"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Output shows plugin command output in a scrollable read-only box.
// ESC or the Close button dismisses it.
func Output(ctx context.Context, title, body string, callback func()) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var once sync.Once
	finish := func() { once.Do(callback) }
	text := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true).
		SetScrollable(true).
		SetText(tview.Escape(body))
	form := tview.NewForm().AddButton("Close", finish)
	form.SetBorder(true).SetTitle(title)
	frame := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(text, 0, 3, false).
		AddItem(form, 3, 0, true)
	frame.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if ctx.Err() != nil || event.Key() == tcell.KeyEscape {
			finish()
			return nil
		}
		return event
	})
	return frame, nil
}
