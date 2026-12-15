package keymap

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
)

type Action string

const (
	Save                Action = "Save"
	Close               Action = "Close"
	Push                Action = "Push"
	Pull                Action = "Pull"
	GotoDefinition      Action = "GotoDefinition"
	Completion          Action = "Completion"
	SearchReplace       Action = "SearchReplace"
	ToggleTree          Action = "ToggleTree"
	Commit              Action = "Commit"
	SwitchBranch        Action = "SwitchBranch"
	History             Action = "History"
	StageResolved       Action = "StageResolved"
	Build               Action = "Build"
	ResolveDependencies Action = "ResolveDependencies"
	Run                 Action = "Run"
	Stop                Action = "Stop"
	ClearConsole        Action = "ClearConsole"
	NewProject          Action = "NewProject"
	CycleTheme          Action = "CycleTheme"
	RecentProjects      Action = "RecentProjects"
	SearchEverywhere    Action = "SearchEverywhere"
	StashPush           Action = "StashPush"
	StashList           Action = "StashList"
	ReconnectRemote     Action = "ReconnectRemote"
	HistoryGraph        Action = "HistoryGraph"
	Worktrees           Action = "Worktrees"
)

func (a Action) String() string {
	labels := map[Action]string{
		Save: "Save", Close: "Close", Push: "Push", Pull: "Pull",
		GotoDefinition: "Go to definition", Completion: "Completion",
		SearchReplace: "Search and replace", ToggleTree: "Toggle file tree",
		Commit: "Git commit", SwitchBranch: "Switch Git branch", History: "Git history",
		StageResolved: "Stage resolved conflicts", Build: "Build project",
		ResolveDependencies: "Resolve project dependencies", Run: "Run Spring Boot application",
		Stop: "Stop Spring Boot application", ClearConsole: "Clear run console",
		NewProject: "New Spring Boot project", CycleTheme: "Cycle color theme",
		RecentProjects: "Recent projects", SearchEverywhere: "Search everywhere",
		StashPush: "Stash changes", StashList: "Stash manager",
		ReconnectRemote: "Reconnect remote server",
		HistoryGraph:    "Commit graph",
		Worktrees:       "Worktree manager",
	}
	if label, ok := labels[a]; ok {
		return label
	}
	return "Unknown"
}

func Actions() []Action {
	return []Action{Save, Close, Push, Pull, GotoDefinition, Completion, SearchReplace, ToggleTree,
		Commit, SwitchBranch, History, StageResolved, Build, ResolveDependencies, Run, Stop,
		ClearConsole, NewProject, CycleTheme, RecentProjects, SearchEverywhere,
		StashPush, StashList, HistoryGraph, Worktrees, ReconnectRemote}
}

type Binding struct {
	Key       tcell.Key
	Rune      rune
	Modifiers tcell.ModMask
}

func (b Binding) String() string {
	parts := make([]string, 0, 4)
	if b.Key >= tcell.KeyCtrlA && b.Key <= tcell.KeyCtrlZ && b.Modifiers&tcell.ModCtrl == 0 {
		parts = append(parts, "Ctrl")
	}
	if b.Modifiers&tcell.ModCtrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if b.Modifiers&tcell.ModShift != 0 {
		parts = append(parts, "Shift")
	}
	if b.Modifiers&tcell.ModAlt != 0 {
		parts = append(parts, "Alt")
	}
	if b.Modifiers&tcell.ModMeta != 0 {
		parts = append(parts, "Meta")
	}
	keys := map[tcell.Key]string{
		tcell.KeyCtrlA: "A", tcell.KeyCtrlB: "B", tcell.KeyCtrlC: "C", tcell.KeyCtrlD: "D", tcell.KeyCtrlE: "E", tcell.KeyCtrlF: "F", tcell.KeyCtrlG: "G", tcell.KeyCtrlH: "H", tcell.KeyCtrlJ: "J", tcell.KeyCtrlK: "K", tcell.KeyCtrlL: "L", tcell.KeyCtrlN: "N", tcell.KeyCtrlO: "O", tcell.KeyCtrlP: "P", tcell.KeyCtrlQ: "Q", tcell.KeyCtrlR: "R", tcell.KeyCtrlS: "S", tcell.KeyCtrlT: "T", tcell.KeyCtrlU: "U", tcell.KeyCtrlV: "V", tcell.KeyCtrlW: "W", tcell.KeyCtrlX: "X", tcell.KeyCtrlY: "Y", tcell.KeyCtrlZ: "Z",
		tcell.KeyF1: "F1", tcell.KeyF2: "F2", tcell.KeyF3: "F3", tcell.KeyF4: "F4", tcell.KeyF5: "F5", tcell.KeyF6: "F6", tcell.KeyF7: "F7", tcell.KeyF8: "F8", tcell.KeyF9: "F9", tcell.KeyF10: "F10", tcell.KeyF11: "F11", tcell.KeyF12: "F12", tcell.KeyCtrlSpace: "Space", tcell.KeyEnter: "Enter", tcell.KeyTab: "Tab", tcell.KeyEscape: "Esc",
	}
	if b.Key == tcell.KeyRune {
		parts = append(parts, string(b.Rune))
	} else if name, ok := keys[b.Key]; ok {
		parts = append(parts, name)
	} else {
		parts = append(parts, fmt.Sprintf("Key(%d)", b.Key))
	}
	result := ""
	for index, part := range parts {
		if index > 0 {
			result += "+"
		}
		result += part
	}
	return result
}

func Defaults() map[string]Binding {
	bindings := make(map[string]Binding)
	add := func(action Action, key tcell.Key, modifiers tcell.ModMask, rune ...rune) {
		binding := Binding{Key: key, Modifiers: modifiers}
		if len(rune) > 0 {
			binding.Key = tcell.KeyRune
			binding.Rune = rune[0]
		}
		bindings[string(action)] = binding
	}
	add(Save, tcell.KeyCtrlS, 0)
	add(Close, tcell.KeyCtrlW, 0)
	add(Push, tcell.KeyCtrlP, 0)
	add(Pull, tcell.KeyCtrlP, tcell.ModShift)
	add(GotoDefinition, tcell.KeyF3, 0)
	add(Completion, tcell.KeyCtrlSpace, 0)
	add(SearchReplace, tcell.KeyCtrlF, 0)
	add(ToggleTree, tcell.KeyCtrlB, 0)
	add(Commit, tcell.KeyCtrlG, 0)
	add(SwitchBranch, tcell.KeyCtrlB, tcell.ModShift)
	add(History, tcell.KeyCtrlH, 0)
	add(StageResolved, tcell.KeyCtrlG, tcell.ModShift)
	add(Build, tcell.KeyF9, tcell.ModCtrl)
	add(ResolveDependencies, tcell.KeyF9, tcell.ModCtrl|tcell.ModShift)
	add(Run, tcell.KeyCtrlR, 0)
	add(Stop, tcell.KeyCtrlC, 0)
	add(ClearConsole, tcell.KeyCtrlL, 0)
	add(NewProject, tcell.KeyCtrlN, 0)
	add(CycleTheme, tcell.KeyF10, 0)
	add(RecentProjects, tcell.KeyCtrlO, 0)
	add(SearchEverywhere, tcell.KeyCtrlE, 0)
	add(StashPush, 0, tcell.ModCtrl|tcell.ModShift, 's')
	add(StashList, 0, tcell.ModCtrl|tcell.ModShift, 'd')
	add(HistoryGraph, 0, tcell.ModCtrl|tcell.ModShift, 'h')
	add(Worktrees, 0, tcell.ModCtrl|tcell.ModShift, 'w')
	add(ReconnectRemote, 0, tcell.ModCtrl|tcell.ModShift, 'r')
	return bindings
}

func Resolve(custom map[string]string) (map[Action]Binding, error) {
	defaults := Defaults()
	for action := range custom {
		if _, ok := defaults[action]; !ok {
			return nil, fmt.Errorf("unknown keymap action %q", action)
		}
	}
	resolved := make(map[Action]Binding, len(defaults))
	used := make(map[Binding]Action, len(defaults))
	for _, action := range Actions() {
		var err error
		binding := defaults[string(action)]
		value := binding.String()
		if override, ok := custom[string(action)]; ok {
			value = override
		}
		binding, err = Parse(value)
		if err != nil {
			return nil, err
		}
		if previous, ok := used[binding]; ok && previous != action {
			return nil, fmt.Errorf("key %s is assigned to both %s and %s", value, previous, action)
		}
		used[binding] = action
		resolved[action] = binding
	}
	return resolved, nil
}

func Parse(value string) (Binding, error) {
	parts := strings.Split(strings.TrimSpace(value), "+")
	if strings.TrimSpace(value) == "" {
		return Binding{}, fmt.Errorf("invalid empty key")
	}
	binding := Binding{Key: tcell.KeyRune}
	for i, part := range parts {
		part = strings.TrimSpace(part)
		switch strings.ToLower(part) {
		case "ctrl", "control":
			binding.Modifiers |= tcell.ModCtrl
		case "shift":
			binding.Modifiers |= tcell.ModShift
		case "alt", "option":
			binding.Modifiers |= tcell.ModAlt
		case "meta", "super":
			binding.Modifiers |= tcell.ModMeta
		default:
			if i == len(parts)-1 {
				key, ok := parseKey(part)
				if !ok {
					return Binding{}, fmt.Errorf("unknown key %q", part)
				}
				binding.Key = key
				if key == tcell.KeyRune {
					runes := []rune(part)
					if len(runes) != 1 {
						return Binding{}, fmt.Errorf("invalid character key %q", part)
					}
					binding.Rune = runes[0]
				}
				continue
			}
			return Binding{}, fmt.Errorf("invalid key modifier %q", part)
		}
	}
	return binding, nil
}

func parseKey(value string) (tcell.Key, bool) {
	keys := map[string]tcell.Key{
		"f1": tcell.KeyF1, "f2": tcell.KeyF2, "f3": tcell.KeyF3, "f4": tcell.KeyF4,
		"f5": tcell.KeyF5, "f6": tcell.KeyF6, "f7": tcell.KeyF7, "f8": tcell.KeyF8,
		"f9": tcell.KeyF9, "f10": tcell.KeyF10, "f11": tcell.KeyF11, "f12": tcell.KeyF12,
		"enter": tcell.KeyEnter, "tab": tcell.KeyTab, "backtab": tcell.KeyBacktab,
		"esc": tcell.KeyEscape, "escape": tcell.KeyEscape, "space": tcell.KeyCtrlSpace,
		"ctrl+space": tcell.KeyCtrlSpace, "up": tcell.KeyUp, "down": tcell.KeyDown,
		"left": tcell.KeyLeft, "right": tcell.KeyRight, "home": tcell.KeyHome,
		"end": tcell.KeyEnd, "pgup": tcell.KeyPgUp, "pgdn": tcell.KeyPgDn,
		"delete": tcell.KeyDelete, "backspace": tcell.KeyBackspace, "insert": tcell.KeyInsert,
	}
	if key, ok := keys[strings.ToLower(value)]; ok {
		return key, true
	}
	return tcell.KeyRune, len([]rune(value)) == 1
}
