package modal

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type CommitSelection struct {
	Paths   []string
	Message string
}

func Commit(ctx context.Context, paths, history []string, callback func(CommitSelection, error)) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, errors.New("no changed files to commit")
	}
	var once sync.Once
	finish := func(result CommitSelection, err error) { once.Do(func() { callback(result, err) }) }
	cancel := func() {
		err := ctx.Err()
		if err == nil {
			err = context.Canceled
		}
		finish(CommitSelection{}, err)
	}
	files := tview.NewList().ShowSecondaryText(false)
	selected := make([]bool, len(paths))
	for index, path := range paths {
		selected[index] = true
		files.AddItem("[x] "+tview.Escape(path), "", 0, nil)
	}
	files.SetSelectedFunc(func(index int, _, _ string, _ rune) {
		if index < 0 || index >= len(selected) {
			return
		}
		selected[index] = !selected[index]
		mark := "[ ]"
		if selected[index] {
			mark = "[x]"
		}
		files.SetItemText(index, mark+" "+tview.Escape(paths[index]), "")
	})
	message := tview.NewInputField().SetLabel("Message: ")
	info := tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	message.SetChangedFunc(func(string) { info.SetText("") })
	submit := func() {
		text := strings.TrimSpace(message.GetText())
		if text == "" {
			info.SetText("[red]Commit message is required.[-]")
			return
		}
		var chosen []string
		for index, path := range paths {
			if selected[index] {
				chosen = append(chosen, path)
			}
		}
		if len(chosen) == 0 {
			info.SetText("[red]Select at least one file.[-]")
			return
		}
		finish(CommitSelection{Paths: chosen, Message: text}, nil)
	}
	message.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEnter {
			submit()
		}
	})
	recent := tview.NewList().ShowSecondaryText(false)
	if len(history) == 0 {
		recent.AddItem("No recent commits", "", 0, nil)
	} else {
		for index, item := range history {
			item := item
			recent.AddItem(tview.Escape(item), "", 0, func() { message.SetText(item) })
			if index >= 4 {
				break
			}
		}
	}
	left := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(files, 0, 3, true).
		AddItem(recent, 0, 2, false)
	left.SetBorder(true).SetTitle("Files (Enter toggles) / Recent messages")
	form := tview.NewForm().AddButton("Commit", submit).AddButton("Cancel", cancel)
	form.SetBorder(true).SetTitle("Commit")
	content := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(left, 0, 1, true).
		AddItem(message, 1, 0, false).
		AddItem(info, 1, 0, false).
		AddItem(form, 3, 0, false)
	content.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if ctx.Err() != nil || event.Key() == tcell.KeyEscape {
			cancel()
			return nil
		}
		return event
	})
	return content, nil
}

type BranchChoice struct {
	Name   string
	Remote string
}

func Branches(ctx context.Context, current string, branches []BranchChoice, callback func(BranchChoice, error)) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(branches) == 0 {
		return nil, errors.New("no branches available")
	}
	var once sync.Once
	finish := func(choice BranchChoice, err error) { once.Do(func() { callback(choice, err) }) }
	cancel := func() {
		err := ctx.Err()
		if err == nil {
			err = context.Canceled
		}
		finish(BranchChoice{}, err)
	}
	list := tview.NewList().ShowSecondaryText(true)
	for _, branch := range branches {
		branch := branch
		name := branch.Name
		if branch.Remote != "" {
			name = branch.Remote + "/" + branch.Name
		}
		if name == current {
			name += " (current)"
		}
		list.AddItem(tview.Escape(name), tview.Escape(branch.Remote), 0, func() { finish(branch, nil) })
	}
	list.SetBorder(true).SetTitle("Switch branch")
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if ctx.Err() != nil || event.Key() == tcell.KeyEscape {
			cancel()
			return nil
		}
		return event
	})
	return list, nil
}
