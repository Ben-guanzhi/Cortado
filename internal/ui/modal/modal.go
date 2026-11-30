package modal

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const pageName = "modal"

func Confirm(ctx context.Context, title, message, confirmLabel string, callback func(bool)) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var once sync.Once
	finish := func(result bool) {
		once.Do(func() {
			if ctx.Err() != nil {
				callback(false)
				return
			}
			callback(result)
		})
	}
	form := tview.NewForm().
		AddButton(tview.Escape(confirmLabel), func() { finish(true) }).
		AddButton("Cancel", func() { finish(false) })
	form.SetBorder(true).SetTitle(title)

	text := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true).
		SetText(tview.Escape(message))
	frame := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(text, 0, 2, false).
		AddItem(form, 0, 1, true)
	frame.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if ctx.Err() != nil {
			finish(false)
			return nil
		}
		if event.Key() == tcell.KeyEscape {
			finish(false)
			return nil
		}
		return event
	})
	return frame, nil
}

func Input(
	ctx context.Context,
	title, label, initial string,
	validate func(string) error,
	callback func(string, error),
) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var once sync.Once
	input := tview.NewInputField().
		SetLabel(tview.Escape(label) + ": ").
		SetText(initial)
	errorText := tview.NewTextView().SetDynamicColors(true).SetWrap(false)

	finish := func(value string, err error) {
		once.Do(func() { callback(value, err) })
	}
	cancelInput := func() {
		err := ctx.Err()
		if err == nil {
			err = context.Canceled
		}
		finish("", err)
	}
	submit := func() {
		if err := ctx.Err(); err != nil {
			finish("", err)
			return
		}
		value := input.GetText()
		if validate != nil {
			if err := validate(value); err != nil {
				errorText.SetText("[red]" + tview.Escape(err.Error()) + "[-]")
				return
			}
		}
		finish(value, nil)
	}
	input.SetChangedFunc(func(string) { errorText.SetText("") })
	input.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEnter {
			submit()
		}
	})

	content := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(input, 0, 1, true).
		AddItem(errorText, 1, 0, false)
	form := tview.NewForm().
		AddButton("Submit", submit).
		AddButton("Cancel", cancelInput)
	form.SetBorder(true).SetTitle(title)
	frame := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(content, 0, 1, true).
		AddItem(form, 0, 1, false)
	frame.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if ctx.Err() != nil {
			cancelInput()
			return nil
		}
		if event.Key() == tcell.KeyEscape {
			cancelInput()
			return nil
		}
		return event
	})
	return frame, nil
}

func Error(ctx context.Context, title string, err error, callback func()) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var once sync.Once
	finish := func() { once.Do(callback) }
	text := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true).
		SetScrollable(true).
		SetText(tview.Escape(err.Error()))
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

type SearchCallbacks struct {
	FindNext   func(string, bool) bool
	Replace    func(string, string, bool) bool
	ReplaceAll func(string, string, bool) int
	Close      func()
}

func Choice(ctx context.Context, title, message string, labels []string, callback func(int)) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(labels) == 0 {
		return nil, errors.New("choice requires at least one label")
	}
	var once sync.Once
	finish := func(index int) {
		once.Do(func() {
			if ctx.Err() != nil {
				callback(-1)
				return
			}
			callback(index)
		})
	}
	form := tview.NewForm()
	for index, label := range labels {
		index := index
		form.AddButton(tview.Escape(label), func() { finish(index) })
	}
	form.SetBorder(true).SetTitle(title)
	text := tview.NewTextView().SetDynamicColors(true).SetWrap(true).SetText(tview.Escape(message))
	frame := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(text, 0, 2, false).
		AddItem(form, 0, 1, true)
	frame.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if ctx.Err() != nil {
			finish(-1)
			return nil
		}
		if event.Key() == tcell.KeyEscape {
			finish(-1)
			return nil
		}
		return event
	})
	return frame, nil
}

func SearchReplace(ctx context.Context, title string, callbacks SearchCallbacks) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	find := tview.NewInputField().SetLabel("Find: ")
	replace := tview.NewInputField().SetLabel("Replace: ")
	caseSensitive := tview.NewCheckbox().SetLabel("Case sensitive: ")
	info := tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	var once sync.Once
	closeModal := func() {
		once.Do(callbacks.Close)
	}
	findNext := func() bool {
		query := find.GetText()
		if query == "" {
			info.SetText("[yellow]Enter text to find.[-]")
			return false
		}
		if callbacks.FindNext(query, caseSensitive.IsChecked()) {
			info.SetText("[green]Match selected.[-]")
			return true
		}
		info.SetText("[yellow]No match found.[-]")
		return false
	}
	replaceCurrent := func() bool {
		query := find.GetText()
		if query == "" {
			info.SetText("[yellow]Enter text to find.[-]")
			return false
		}
		if callbacks.Replace(query, replace.GetText(), caseSensitive.IsChecked()) {
			info.SetText("[green]Replaced current match.[-]")
			closeModal()
			return true
		}
		info.SetText("[yellow]Select a matching occurrence first.[-]")
		return false
	}
	replaceAll := func() {
		query := find.GetText()
		if query == "" {
			info.SetText("[yellow]Enter text to find.[-]")
			return
		}
		count := callbacks.ReplaceAll(query, replace.GetText(), caseSensitive.IsChecked())
		info.SetText("[green]Replaced " + strconv.Itoa(count) + " occurrence(s).[-]")
		closeModal()
	}
	find.SetChangedFunc(func(string) { info.SetText("") })
	replace.SetChangedFunc(func(string) { info.SetText("") })
	find.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEnter {
			findNext()
		}
	})
	replace.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEnter {
			replaceCurrent()
		}
	})
	fields := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(find, 0, 1, true).
		AddItem(replace, 0, 1, true)
	content := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(fields, 1, 0, true).
		AddItem(caseSensitive, 1, 0, false).
		AddItem(info, 1, 0, false)
	form := tview.NewForm().
		AddButton("Find Next", func() { findNext() }).
		AddButton("Replace", func() { replaceCurrent() }).
		AddButton("Replace All", replaceAll).
		AddButton("Close", closeModal)
	form.SetBorder(true).SetTitle(title)
	frame := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(content, 0, 1, true).
		AddItem(form, 6, 0, false)
	frame.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if ctx.Err() != nil {
			closeModal()
			return nil
		}
		if event.Key() == tcell.KeyEscape {
			closeModal()
			return nil
		}
		return event
	})
	return frame, nil
}

func Selection(ctx context.Context, title string, labels, descriptions []string, callback func(int)) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(labels) == 0 {
		return nil, errors.New("selection requires at least one item")
	}
	list := tview.NewList().ShowSecondaryText(false)
	for index, label := range labels {
		text := tview.Escape(label)
		if index < len(descriptions) && descriptions[index] != "" {
			text += "  " + tview.Escape(descriptions[index])
		}
		list.AddItem(text, "", 0, nil)
	}
	list.SetBorder(true).SetTitle(title)
	var once sync.Once
	finish := func(index int) {
		once.Do(func() { callback(index) })
	}
	list.SetSelectedFunc(func(int, string, string, rune) { finish(list.GetCurrentItem()) })
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if ctx.Err() != nil {
			finish(-1)
			return nil
		}
		if event.Key() == tcell.KeyEscape {
			finish(-1)
			return nil
		}
		return event
	})
	height := min(len(labels)+2, 20)
	width := 100
	for _, label := range labels {
		width = max(width, len([]rune(label))+4)
	}
	frame := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexColumn).
			AddItem(nil, 0, 1, false).
			AddItem(list, width, height, true).
			AddItem(nil, 0, 1, false), 0, 0, false).
		AddItem(nil, 0, 1, false)
	return frame, nil
}

type Presenter struct {
	application   *tview.Application
	pages         *tview.Pages
	previousPage  string
	previousFocus tview.Primitive
	active        bool
}

func NewPresenter(application *tview.Application, pages *tview.Pages) *Presenter {
	return &Presenter{application: application, pages: pages}
}

func (p *Presenter) Show(ctx context.Context, primitive tview.Primitive) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.active {
		return errors.New("a modal is already open")
	}
	p.previousPage, _ = p.pages.GetFrontPage()
	p.previousFocus = p.application.GetFocus()
	p.pages.AddPage(pageName, primitive, true, true)
	p.pages.SwitchToPage(pageName)
	p.application.SetFocus(primitive)
	p.active = true
	return nil
}

func (p *Presenter) IsActive() bool {
	return p.active
}

func (p *Presenter) Close() {
	if !p.active {
		return
	}
	p.pages.RemovePage(pageName)
	p.active = false
	if p.pages.HasPage(p.previousPage) {
		p.pages.SwitchToPage(p.previousPage)
	} else if names := p.pages.GetPageNames(true); len(names) > 0 {
		p.pages.SwitchToPage(names[0])
	}
	p.application.SetFocus(p.previousFocus)
}
