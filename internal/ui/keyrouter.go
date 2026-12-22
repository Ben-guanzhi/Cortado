package ui

import (
	"context"
	"errors"
	"strings"

	"github.com/gdamore/tcell/v2"

	"gide/internal/event"
	"gide/internal/keymap"
)

type Action = keymap.Action

const (
	Save                = keymap.Save
	Close               = keymap.Close
	Push                = keymap.Push
	Pull                = keymap.Pull
	GotoDefinition      = keymap.GotoDefinition
	Completion          = keymap.Completion
	SearchReplace       = keymap.SearchReplace
	ToggleTree          = keymap.ToggleTree
	Commit              = keymap.Commit
	SwitchBranch        = keymap.SwitchBranch
	History             = keymap.History
	StageResolved       = keymap.StageResolved
	Build               = keymap.Build
	ResolveDependencies = keymap.ResolveDependencies
	Run                 = keymap.Run
	Stop                = keymap.Stop
	ClearConsole        = keymap.ClearConsole
	NewProject          = keymap.NewProject
	CycleTheme          = keymap.CycleTheme
	RecentProjects      = keymap.RecentProjects
	SearchEverywhere    = keymap.SearchEverywhere
	StashPush           = keymap.StashPush
	StashList           = keymap.StashList
	ReconnectRemote     = keymap.ReconnectRemote
	HistoryGraph        = keymap.HistoryGraph
	Worktrees           = keymap.Worktrees
)

type Key struct {
	Key       tcell.Key
	Rune      rune
	Modifiers tcell.ModMask
}

type KeyRouter struct {
	bus      *event.Bus
	bindings map[Key]Action
	actions  map[Action]keymap.Binding
}

var errActionBusNotConfigured = errors.New("UI action bus is not configured")

func NewKeyRouter(bus *event.Bus) *KeyRouter {
	router := &KeyRouter{bus: bus}
	router.SetBindings(nil)
	return router
}

func (r *KeyRouter) SetBindings(custom map[string]string) error {
	actions, err := keymap.Resolve(custom)
	if err != nil {
		return err
	}
	bindings := make(map[Key]Action, len(actions)*2)
	for action, binding := range actions {
		binding, err = keymap.Parse(binding.String())
		if err != nil {
			return err
		}
		if binding.Key == tcell.KeyRune && binding.Modifiers&tcell.ModShift == 0 && binding.Rune >= 'A' && binding.Rune <= 'Z' {
			binding.Rune += 'a' - 'A'
		}
		keys := []Key{{Key: binding.Key, Rune: binding.Rune, Modifiers: binding.Modifiers}}
		if binding.Key == tcell.KeyRune {
			key := string(binding.Rune)
			if binding.Modifiers&tcell.ModShift == 0 && key >= "A" && key <= "Z" {
				key = strings.ToLower(key)
			}
			if control, ok := controlKey(strings.ToLower(key)); ok {
				keys = append(keys,
					Key{Key: control, Modifiers: binding.Modifiers &^ tcell.ModCtrl},
					Key{Key: control, Modifiers: binding.Modifiers | tcell.ModCtrl},
				)
			}
			if binding.Modifiers&tcell.ModShift != 0 {
				shifted := key
				if len(key) == 1 && key[0] >= 'a' && key[0] <= 'z' {
					shifted = strings.ToUpper(key)
				}
				if shifted != key {
					keys = append(keys, Key{Key: tcell.KeyRune, Rune: []rune(shifted)[0], Modifiers: binding.Modifiers})
				}
			}
		}
		for _, key := range keys {
			bindings[key] = action
		}
	}
	r.actions = actions
	r.bindings = bindings
	return nil
}

func (r *KeyRouter) Route(ctx context.Context, key *tcell.EventKey) (*tcell.EventKey, error) {
	if r.bus == nil {
		return key, errActionBusNotConfigured
	}
	action, ok := r.binding(key)
	if !ok {
		return key, nil
	}
	if err := r.bus.Publish(ctx, event.Event{Type: event.ActionRequested, Payload: action}); err != nil {
		return key, err
	}
	return nil, nil
}

func (r *KeyRouter) binding(key *tcell.EventKey) (Action, bool) {
	if key == nil {
		return "", false
	}
	if action, ok := r.bindings[Key{Key: key.Key(), Modifiers: key.Modifiers()}]; ok {
		return action, true
	}
	action, ok := r.bindings[Key{Key: tcell.KeyRune, Rune: key.Rune(), Modifiers: key.Modifiers()}]
	return action, ok
}

func controlKey(value string) (tcell.Key, bool) {
	keys := map[string]tcell.Key{
		"a": tcell.KeyCtrlA, "b": tcell.KeyCtrlB, "c": tcell.KeyCtrlC, "d": tcell.KeyCtrlD,
		"e": tcell.KeyCtrlE, "f": tcell.KeyCtrlF, "g": tcell.KeyCtrlG, "h": tcell.KeyCtrlH,
		"i": tcell.KeyCtrlI, "j": tcell.KeyCtrlJ, "k": tcell.KeyCtrlK, "l": tcell.KeyCtrlL,
		"m": tcell.KeyCtrlM, "n": tcell.KeyCtrlN, "o": tcell.KeyCtrlO, "p": tcell.KeyCtrlP,
		"q": tcell.KeyCtrlQ, "r": tcell.KeyCtrlR, "s": tcell.KeyCtrlS, "t": tcell.KeyCtrlT,
		"u": tcell.KeyCtrlU, "v": tcell.KeyCtrlV, "w": tcell.KeyCtrlW, "x": tcell.KeyCtrlX,
		"y": tcell.KeyCtrlY, "z": tcell.KeyCtrlZ,
	}
	key, ok := keys[value]
	return key, ok
}
