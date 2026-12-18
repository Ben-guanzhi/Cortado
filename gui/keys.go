package main

import "gioui.org/io/key"

// intent is the GUI's whole navigation vocabulary. It is intentionally NOT
// keymap.Action: keymap is the TUI's business-action table (Save, Build, Push…)
// and it lives behind tcell. The adapter must not grow a second action enum, so
// this list only covers what a renderer may do on its own: move the viewport and
// quit the process. Anything that would touch a service belongs in the core and
// arrives as a viewmodel change, never as a key handler here (ADR-0012 §2).
type intent int

const (
	intentNone intent = iota
	intentLineUp
	intentLineDown
	intentPageUp
	intentPageDown
	intentTop
	intentBottom
	intentQuit
	intentThemeNext
	intentThemePrev
	intentTreeDown
	intentTreeUp
	intentTreeToggle
	intentFocusNext
	intentToggleTree
)

// keyIntent maps a key event to a viewport intent. Pure: no widgets, no cgo, no
// services — which is what makes it testable without opening a window.
//
// Ctrl+Q is matched through ModShortcut, so it is Cmd+Q on Apple platforms the
// same way the TUI's keymap treats its shortcut modifier.
func keyIntent(ev key.Event) intent {
	if ev.State != key.Press {
		return intentNone
	}
	switch {
	case ev.Name == "Q" && ev.Modifiers.Contain(key.ModShortcut):
		return intentQuit
	case ev.Name == key.NameF10 && ev.Modifiers == 0:
		return intentThemeNext
	case ev.Name == key.NameF10 && ev.Modifiers == key.ModShift:
		return intentThemePrev
	case ev.Name == key.NameUpArrow && ev.Modifiers == 0:
		return intentLineUp
	case ev.Name == key.NameDownArrow && ev.Modifiers == 0:
		return intentLineDown
	case ev.Name == key.NamePageUp && ev.Modifiers == 0:
		return intentPageUp
	case ev.Name == key.NamePageDown && ev.Modifiers == 0:
		return intentPageDown
	case ev.Name == key.NameHome && ev.Modifiers == 0:
		return intentTop
	case ev.Name == key.NameEnd && ev.Modifiers == 0:
		return intentBottom
	}
	return intentNone
}

// treeIntent maps a key to a tree-local action, but only when the tree has focus.
// It is separate from keyIntent because ↑/↓ mean "move the tree selection" there
// and "scroll the code pane" here: one key, two owners, decided by focus rather
// than by the key itself.
func treeIntent(ev key.Event) intent {
	if ev.State != key.Press {
		return intentNone
	}
	switch {
	case ev.Name == key.NameUpArrow && ev.Modifiers == 0:
		return intentTreeUp
	case ev.Name == key.NameDownArrow && ev.Modifiers == 0:
		return intentTreeDown
	case (ev.Name == key.NameEnter || ev.Name == key.NameReturn) && ev.Modifiers == 0:
		return intentTreeToggle
	case ev.Name == key.NameTab && ev.Modifiers == 0:
		return intentFocusNext
	case ev.Name == "B" && ev.Modifiers.Contain(key.ModShortcut):
		return intentToggleTree
	}
	return intentNone
}
