package main

import (
	"testing"

	"gioui.org/io/key"
)

// keyIntent is pure, so the whole navigation vocabulary is pinned without
// opening a window. Every case here is a key the README promises to work.
func TestKeyIntent(t *testing.T) {
	cases := []struct {
		name string
		ev   key.Event
		want intent
	}{
		{"up", key.Event{Name: key.NameUpArrow, State: key.Press}, intentLineUp},
		{"down", key.Event{Name: key.NameDownArrow, State: key.Press}, intentLineDown},
		{"pgup", key.Event{Name: key.NamePageUp, State: key.Press}, intentPageUp},
		{"pgdn", key.Event{Name: key.NamePageDown, State: key.Press}, intentPageDown},
		{"home", key.Event{Name: key.NameHome, State: key.Press}, intentTop},
		{"end", key.Event{Name: key.NameEnd, State: key.Press}, intentBottom},
		{"ctrl+q", key.Event{Name: "Q", Modifiers: key.ModShortcut, State: key.Press}, intentQuit},
		// A bare "Q" is text, not a command: the pane must not quit on a letter
		// the user meant to type.
		{"q", key.Event{Name: "Q", State: key.Press}, intentNone},
		// Key release must not move the viewport a second time.
		{"up release", key.Event{Name: key.NameUpArrow, State: key.Release}, intentNone},
		// Shift+arrow is a selection gesture the editor owns, not pane scrolling.
		{"shift+up", key.Event{Name: key.NameUpArrow, Modifiers: key.ModShift, State: key.Press}, intentNone},
		{"other", key.Event{Name: "A", State: key.Press}, intentNone},
	}
	for _, tc := range cases {
		if got := keyIntent(tc.ev); got != tc.want {
			t.Errorf("%s: keyIntent = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestThemeKeysCycle is the theme-switch acceptance in test form: F10 steps
// forward, Shift+F10 backward, and neither collides with anything else.
func TestThemeKeysCycle(t *testing.T) {
	cases := []struct {
		name string
		ev   key.Event
		want intent
	}{
		{"F10", key.Event{Name: key.NameF10, State: key.Press}, intentThemeNext},
		{"shift+F10", key.Event{Name: key.NameF10, Modifiers: key.ModShift, State: key.Press}, intentThemePrev},
		{"F10 release", key.Event{Name: key.NameF10, State: key.Release}, intentNone},
		{"ctrl+F10 (unknown modifier)", key.Event{Name: key.NameF10, Modifiers: key.ModCtrl, State: key.Press}, intentNone},
	}
	for _, tc := range cases {
		if got := keyIntent(tc.ev); got != tc.want {
			t.Errorf("%s: keyIntent = %v, want %v", tc.name, got, tc.want)
		}
	}
}
