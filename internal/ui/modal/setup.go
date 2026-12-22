package modal

import (
	"context"
	"fmt"
	"sync"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// SetupSelections carries the first-run choices made in the setup modal.
type SetupSelections struct {
	Theme    string
	Language string
	Modules  map[string]bool
}

// SetupModals lists the first-run preferences: theme, language and the
// module switches. Keys cycle the value of the focused row; Enter applies.
func Setup(ctx context.Context, current SetupSelections, callback func(SetupSelections, error)) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	selections := current
	if selections.Theme == "" {
		selections.Theme = "Dark"
	}
	if selections.Language == "" {
		selections.Language = "en"
	}
	if selections.Modules == nil {
		selections.Modules = map[string]bool{"terminal": true, "git": true, "jdtls": true}
	}
	var once sync.Once
	finish := func(selections SetupSelections, err error) { once.Do(func() { callback(selections, err) }) }
	themes := []string{"Dark", "Light", "IDEA"}
	languages := []string{"en", "zh"}
	moduleOrder := []string{"git", "jdtls", "terminal"}

	render := func() string {
		return fmt.Sprintf("Theme: %s", selections.Theme)
	}
	list := tview.NewList()
	list.ShowSecondaryText(false)
	list.SetBorder(true).SetTitle("First-run setup")
	refresh := func() {
		list.Clear()
		list.AddItem(render(), "", 0, nil)
		list.AddItem(fmt.Sprintf("Language: %s", selections.Language), "", 0, nil)
		for _, name := range moduleOrder {
			state := "enabled"
			if !selections.Modules[name] {
				state = "disabled"
			}
			list.AddItem(fmt.Sprintf("%s: %s", titleFor(name), state), "", 0, nil)
		}
		list.AddItem("Start", "Enter", 0, nil)
		list.SetSelectedFunc(func(index int, _ string, _ string, _ rune) {
			finish(selections, nil)
		})
	}
	refresh()

	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyRune:
			switch event.Rune() {
			case 't':
				selections.Theme = themes[(indexOf(themes, selections.Theme)+1)%len(themes)]
				refresh()
				return nil
			case 'l':
				selections.Language = languages[(indexOf(languages, selections.Language)+1)%len(languages)]
				refresh()
				return nil
			case 'g', 'j', 'r':
				selections.Modules[toggleKey(event.Rune())] = !selections.Modules[toggleKey(event.Rune())]
				refresh()
				return nil
			}
		case tcell.KeyEsc:
			finish(selections, context.Canceled)
			return nil
		}
		return event
	})
	return list, nil
}

func titleFor(module string) string {
	switch module {
	case "git":
		return "Git"
	case "jdtls":
		return "JDT-LS"
	default:
		return "Terminal"
	}
}

func toggleKey(runeValue rune) string {
	switch runeValue {
	case 'g':
		return "git"
	case 'j':
		return "jdtls"
	default:
		return "terminal"
	}
}

func indexOf(values []string, value string) int {
	for index, candidate := range values {
		if candidate == value {
			return index
		}
	}
	return 0
}
