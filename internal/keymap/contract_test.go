package keymap

import "testing"

// TestActionIDsAreStable pins the Action contract (ADR-0012 §4). Action ids are
// persisted in config.json's keymap map and are dispatched by every front end,
// so renaming or dropping one is a breaking change and must fail here first.
func TestActionIDsAreStable(t *testing.T) {
	want := []Action{
		"Save", "Close", "Push", "Pull", "GotoDefinition", "Completion",
		"SearchReplace", "ToggleTree", "Commit", "SwitchBranch", "History",
		"StageResolved", "Build", "ResolveDependencies", "Run", "Stop",
		"ClearConsole", "NewProject", "CycleTheme", "RecentProjects",
		"SearchEverywhere", "StashPush", "StashList", "ReconnectRemote",
		"HistoryGraph", "Worktrees",
	}

	got := Actions()
	if len(got) != len(want) {
		t.Fatalf("Actions() has %d entries, want %d", len(got), len(want))
	}
	seen := make(map[Action]bool, len(got))
	for _, action := range got {
		if seen[action] {
			t.Fatalf("duplicate action %q", action)
		}
		seen[action] = true
	}
	for _, action := range want {
		if !seen[action] {
			t.Fatalf("Actions() is missing %q", action)
		}
	}
}

// TestEveryActionHasALabel guards the command-palette surface: an action without
// a label would render as "Unknown" in both front ends.
func TestEveryActionHasALabel(t *testing.T) {
	for _, action := range Actions() {
		if label := action.String(); label == "" || label == "Unknown" {
			t.Fatalf("action %q has no label", action)
		}
	}
}
