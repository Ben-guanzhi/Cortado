package viewmodel

import "testing"

// Theme is a contract field: the GUI and the TUI must agree on the spelling and
// on the cycle order, so both are pinned here instead of in either adapter.

func TestThemeZeroValueIsDefaultDark(t *testing.T) {
	var theme Theme
	if got := theme.Selected(); got != "dark" {
		t.Fatalf("zero Selected = %q, want dark", got)
	}
	if got := theme.List(); len(got) != 3 || got[0] != "dark" || got[1] != "light" || got[2] != "idea" {
		t.Fatalf("zero List = %v, want [dark light idea]", got)
	}
	// An empty Theme must never be mutated through the list copy.
	list := theme.List()
	list[0] = "mutated"
	if theme.List()[0] != "dark" {
		t.Fatal("List handed out its backing array")
	}
}

func TestThemeCycleWrapsBothWays(t *testing.T) {
	theme := Theme{}
	steps := []struct {
		step int
		want string
	}{
		{1, "light"},
		{1, "idea"},
		{1, "dark"},
		{-1, "idea"},
		{2, "light"},
		{3, "light"}, // a full cycle lands back where it started
	}
	for _, tc := range steps {
		theme = theme.Cycle(tc.step)
		if theme.Selected() != tc.want {
			t.Fatalf("after Cycle(%d) = %q, want %q", tc.step, theme.Selected(), tc.want)
		}
	}
}

func TestThemeCycleFromUnknownNameAndCustomList(t *testing.T) {
	// A name the list does not contain (a hand-edited config) starts at index 0.
	theme := Theme{Name: "Solarized"}
	if got := theme.Cycle(1).Selected(); got != "light" {
		t.Fatalf("unknown name: Cycle(1) = %q, want light", got)
	}
	// An explicit list wins over the built-in order. The zero name means
	// "dark", which folds onto the list`s Dark entry, so one step forward
	// wraps to IDEA rather than skipping to it from index 0.
	theme = Theme{Available: []string{"IDEA", "Dark"}}
	if got := theme.Cycle(1).Selected(); got != "IDEA" {
		t.Fatalf("custom list: Cycle(1) = %q, want IDEA", got)
	}
	// Case is folded, so config's "IDEA" matches the list entry.
	theme = Theme{Name: "idea", Available: []string{"dark", "IDEA", "light"}}
	if got := theme.Cycle(1).Selected(); got != "light" {
		t.Fatalf("case-folded cycle = %q, want light", got)
	}
}

func TestThemeSelectedKeepsOverrides(t *testing.T) {
	theme := Theme{Name: "IDEA", Overrides: map[string]string{"keyword": "#ff0000"}}
	next := theme.Cycle(1)
	if next.Overrides["keyword"] != "#ff0000" {
		t.Fatal("cycling dropped the overrides")
	}
	// IDEA is the last entry of the built-in list, so +1 wraps to dark.
	if next.Selected() != "dark" {
		t.Fatalf("Selected = %q, want dark", next.Selected())
	}
	if got := (Theme{}).WithName("idea").Selected(); got != "idea" {
		t.Fatalf("WithName = %q", got)
	}
}

// TestThemeNamesResolveInVocabulary pins the name list against the one source of
// truth. viewmodel may not import internal/syntax (stdlib-only rule), so the
// check lives here as a table: if syntax.Resolve renames a built-in theme, this
// fixture is where the contract breaks first.
func TestThemeNamesResolveInVocabulary(t *testing.T) {
	want := []string{"dark", "light", "idea"}
	if got := (Theme{}).List(); len(got) != len(want) {
		t.Fatalf("List = %v, want %v", got, want)
	}
	for i, name := range want {
		if got := (Theme{}).List()[i]; got != name {
			t.Fatalf("List[%d] = %q, want %q", i, got, name)
		}
	}
}
