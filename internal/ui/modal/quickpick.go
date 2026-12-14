package modal

import (
	"context"
	"strings"
	"sync"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// QuickPickEntry is one selectable row: a title plus an optional detail line.
type QuickPickEntry struct {
	Main   string
	Detail string
}

// QuickPick shows a single-input search box (Search Everywhere style): typing
// filters entries live; Enter picks the highlighted entry, Esc cancels. The
// callback receives the picked entry and its index into entries, or a zero
// entry with index -1 when cancelled.
func QuickPick(ctx context.Context, title string, entries []QuickPickEntry, onPick func(QuickPickEntry, int)) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	input := tview.NewInputField()
	list := tview.NewList().ShowSecondaryText(true).SetHighlightFullLine(true)

	var once sync.Once
	pick := func(index int) {
		once.Do(func() {
			if ctx.Err() != nil {
				onPick(QuickPickEntry{}, -1)
				return
			}
			if index < 0 || index >= len(entries) {
				onPick(QuickPickEntry{}, -1)
				return
			}
			onPick(entries[index], index)
		})
	}
	visible := make([]int, 0, len(entries))
	render := func(query string) {
		list.Clear()
		visible = visible[:0]
		needle := strings.ToLower(query)
		for index, entry := range entries {
			if needle != "" && !strings.Contains(strings.ToLower(entry.Main), needle) &&
				(entry.Detail == "" || !strings.Contains(strings.ToLower(entry.Detail), needle)) {
				continue
			}
			main := entry.Main
			if entry.Detail != "" {
				main += "  " + entry.Detail
			}
			list.AddItem(main, "", 0, nil)
			visible = append(visible, index)
			if len(visible) >= maxQuickPickItems {
				break
			}
		}
		list.SetSelectedFunc(func(selectedIndex int, _, _ string, _ rune) {
			if selectedIndex >= 0 && selectedIndex < len(visible) {
				pick(visible[selectedIndex])
			} else {
				pick(-1)
			}
		})
		if len(visible) > 0 {
			list.SetCurrentItem(0)
		}
	}
	render("")
	input.SetChangedFunc(render)
	input.SetDoneFunc(func(key tcell.Key) {
		if key != tcell.KeyEnter {
			return
		}
		if len(visible) == 0 {
			pick(-1)
			return
		}
		current := list.GetCurrentItem()
		if current < 0 || current >= len(visible) {
			current = 0
		}
		pick(visible[current])
	})
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			pick(-1)
			return nil
		}
		return event
	})
	frame := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(input, 1, 0, true).
		AddItem(list, 0, 1, false)
	content := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(frame, 0, 1, true)
	window := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 1, 0, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexColumn).
			AddItem(nil, 1, 0, false).
			AddItem(content, 80, 20, true).
			AddItem(nil, 1, 0, false), 0, 1, false).
		AddItem(nil, 1, 0, false)
	window.SetBorder(true).SetTitle(title)
	window.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			pick(-1)
			return nil
		}
		return event
	})
	return window, nil
}

const maxQuickPickItems = 100
