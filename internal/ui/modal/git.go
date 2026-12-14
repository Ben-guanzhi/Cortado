package modal

import (
	"context"
	"errors"
	"fmt"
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

// StashEntry is one row of the stash manager.
type StashEntry struct {
	Index   int
	Message string
	Branch  string
	When    string
}

// StashList renders the stash chain. Enter pops, 'a' applies, 'd' drops.
func StashList(ctx context.Context, entries []StashEntry, callback func(index int, action string, err error)) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.New("no stashes; press Ctrl+Shift+S to create one")
	}
	var once sync.Once
	finish := func(index int, action string, err error) { once.Do(func() { callback(index, action, err) }) }
	list := tview.NewList().ShowSecondaryText(true)
	for _, entry := range entries {
		secondary := entry.Branch
		if secondary != "" && entry.When != "" {
			secondary += " · " + entry.When
		} else if entry.When != "" {
			secondary = entry.When
		}
		list.AddItem(fmt.Sprintf("stash@{%d}", entry.Index), secondary, 0, nil)
	}
	list.SetBorder(true).SetTitle("Stashes")
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEnter:
			finish(entryIndex(list, entries), "pop", nil)
			return nil
		case tcell.KeyRune:
			switch event.Rune() {
			case 'a':
				finish(entryIndex(list, entries), "apply", nil)
				return nil
			case 'd':
				finish(entryIndex(list, entries), "drop", nil)
				return nil
			}
		case tcell.KeyEsc:
			finish(-1, "", context.Canceled)
			return nil
		}
		return event
	})
	return list, nil
}

func entryIndex[T any](list *tview.List, entries []T) int {
	index := list.GetCurrentItem()
	if index < 0 || index >= len(entries) {
		return -1
	}
	return index
}

// StashPushSelection carries the push options chosen in the StashPush modal.
type StashPushSelection struct {
	Message          string
	IncludeUntracked bool
}

// StashPush collects a stash message plus the untracked-files toggle.
// WorktreeEntry is one linked worktree shown in the manager.
type WorktreeEntry struct {
	Name     string
	Path     string
	Branch   string
	Detached bool
}

// Worktrees lists linked worktrees. 'a' adds, 'd' removes the selection.
func Worktrees(ctx context.Context, entries []WorktreeEntry, callback func(index int, action string, err error)) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.New("no linked worktrees; press 'a' to add one")
	}
	var once sync.Once
	finish := func(index int, action string, err error) { once.Do(func() { callback(index, action, err) }) }
	list := tview.NewList().ShowSecondaryText(true)
	for _, entry := range entries {
		branch := entry.Branch
		if entry.Detached {
			branch = "(detached)"
		}
		list.AddItem(entry.Name, fmt.Sprintf("%s · %s", branch, entry.Path), 0, nil)
	}
	list.SetBorder(true).SetTitle("Worktrees")
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyRune:
			switch event.Rune() {
			case 'a':
				finish(-1, "add", nil)
				return nil
			case 'd':
				finish(entryIndex(list, entries), "remove", nil)
				return nil
			}
		case tcell.KeyEsc:
			finish(-1, "", context.Canceled)
			return nil
		}
		return event
	})
	return list, nil
}

// WorktreeAddPrompt collects the target path for a new linked worktree.
func WorktreeAddPrompt(ctx context.Context, callback func(path string, err error)) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var once sync.Once
	finish := func(path string, err error) { once.Do(func() { callback(path, err) }) }
	field := tview.NewInputField().SetLabel("Path").SetFieldTextColor(tcell.ColorWhite)
	field.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEnter:
			path := strings.TrimSpace(field.GetText())
			if path == "" {
				return nil
			}
			finish(path, nil)
			return nil
		case tcell.KeyEsc:
			finish("", context.Canceled)
			return nil
		}
		return event
	})
	return field, nil
}

func StashPush(ctx context.Context, callback func(StashPushSelection, error)) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var once sync.Once
	finish := func(result StashPushSelection, err error) { once.Do(func() { callback(result, err) }) }
	message := tview.NewInputField().SetLabel("Message (empty = WIP on <branch>)  [u] untracked: off")
	message.SetFieldWidth(60)
	message.SetBorder(true).SetTitle("Stash")
	includeUntracked := false
	setLabel := func() {
		state := "off"
		if includeUntracked {
			state = "on"
		}
		message.SetLabel(fmt.Sprintf("Message (empty = WIP on <branch>)  [u] untracked: %s", state))
	}
	setLabel()
	message.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyRune && event.Rune() == 'u' && event.Modifiers()&tcell.ModCtrl == 0 {
			includeUntracked = !includeUntracked
			setLabel()
			return nil
		}
		return event
	})
	message.SetDoneFunc(func(key tcell.Key) {
		switch key {
		case tcell.KeyEnter:
			text := strings.TrimSpace(message.GetText())
			if err := ctx.Err(); err != nil {
				finish(StashPushSelection{}, err)
				return
			}
			finish(StashPushSelection{Message: text, IncludeUntracked: includeUntracked}, nil)
		case tcell.KeyEsc:
			finish(StashPushSelection{}, context.Canceled)
		}
	})
	return message, nil
}
