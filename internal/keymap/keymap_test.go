package keymap

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestResolveDefaults(t *testing.T) {
	bindings, err := Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(bindings) != len(Actions()) {
		t.Fatalf("bindings = %d", len(bindings))
	}
	if bindings[Save].Modifiers&tcell.ModCtrl == 0 {
		t.Fatal("Save is not Ctrl")
	}
}

func TestResolveRejectsConflictsAndUnknownActions(t *testing.T) {
	if _, err := Resolve(map[string]string{"Save": "Ctrl+G"}); err == nil || !strings.Contains(err.Error(), "both") {
		t.Fatalf("conflict error = %v", err)
	}
	if _, err := Resolve(map[string]string{"Unknown": "Ctrl+X"}); err == nil {
		t.Fatal("unknown action accepted")
	}
	if _, err := Resolve(map[string]string{"Save": "Ctrl+NotAKey"}); err == nil {
		t.Fatal("unknown key accepted")
	}
}

func TestResolveCustomBinding(t *testing.T) {
	bindings, err := Resolve(map[string]string{"Save": "Ctrl+Shift+F2"})
	if err != nil {
		t.Fatal(err)
	}
	binding := bindings[Save]
	if binding.Key != tcell.KeyF2 || binding.Modifiers != tcell.ModCtrl|tcell.ModShift {
		t.Fatalf("binding = %#v", binding)
	}
}

func TestSearchEverywhereBindingDefaultsToCtrlE(t *testing.T) {
	bindings, err := Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	binding, ok := bindings[SearchEverywhere]
	if !ok {
		t.Fatal("SearchEverywhere has no default binding")
	}
	// Resolve round-trips through Parse, so Ctrl+E arrives as rune+E+Ctrl;
	// the router lowercases it and registers the KeyCtrlE alias.
	if binding.Key != tcell.KeyRune || (binding.Rune != 'e' && binding.Rune != 'E') || binding.Modifiers&tcell.ModCtrl == 0 {
		t.Fatalf("SearchEverywhere binding = %s, want Ctrl+E", binding.String())
	}
	if !containsAction(Actions(), SearchEverywhere) {
		t.Fatal("SearchEverywhere is missing from Actions")
	}
}

func containsAction(actions []Action, target Action) bool {
	for _, action := range actions {
		if action == target {
			return true
		}
	}
	return false
}
