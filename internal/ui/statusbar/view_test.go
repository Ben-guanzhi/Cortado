package statusbar

import (
	"strings"
	"testing"

	"github.com/rivo/tview"

	"gide/internal/ui/theme"
)

func TestSetStatus(t *testing.T) {
	bar := New().(*view)
	bar.SetStatus(Status{
		Branch:   "feature/ui",
		Modified: 3,
		Line:     12,
		Column:   8,
		// G8c (ADR-0018): the bar renders the LSP segment from LSPLabel.
		LSPLabel: "Ready",
		Build:    "Idle",
		Message:  "Saved",
	})
	got := bar.text.GetText(false)
	for _, want := range []string{
		"[#90EE90]分支:feature/ui[-]",
		"[#FFFF00]修改:3[-]",
		"[#87CEEB]Ln 12, Col 8[-]",
		"[#90EE90]JDT-LS ✓ Ready[-]",
		"[#90EE90]Build ✓ Idle[-]",
		"[#FF0000]Saved[-]",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("status = %q, want segment %q", got, want)
		}
	}
}

func TestStateIndicators(t *testing.T) {
	tests := []struct {
		state string
		color theme.Token
		label string
	}{
		{state: "Ready", color: theme.Success, label: "✓ Ready"},
		{state: "Checking Java", color: theme.Warning, label: "… Checking Java"},
		{state: "Importing workspace", color: theme.Warning, label: "… Importing workspace"},
		{state: "Activating Spring", color: theme.Warning, label: "… Activating Spring"},
		{state: "Connecting", color: theme.Warning, label: "… Connecting"},
		{state: "Failed", color: theme.Error, label: "✗ Failed"},
		{state: "✓ Ready", color: theme.Success, label: "✓ Ready"},
	}
	for _, test := range tests {
		t.Run(test.state, func(t *testing.T) {
			if got := stateColor(test.state); got != test.color {
				t.Fatalf("stateColor() = %q, want %q", got, test.color)
			}
			if got := stateLabel(test.state); got != test.label {
				t.Fatalf("stateLabel() = %q, want %q", got, test.label)
			}
		})
	}
}

func TestSetStatusEscapesUserTextAndDefaults(t *testing.T) {
	bar := New().(*view)
	bar.SetStatus(Status{Branch: "main[red]", Message: "bad[blue]"})
	got := bar.text.GetText(false)
	if !strings.Contains(got, "分支:"+tview.Escape("main[red]")) {
		t.Fatalf("branch was not escaped: %q", got)
	}
	if !strings.Contains(got, tview.Escape("bad[blue]")) {
		t.Fatalf("notice was not escaped: %q", got)
	}
	for _, want := range []string{"修改:0", "Ln 1, Col 1", "JDT-LS ✗ Not connected", "Build ✓ Idle"} {
		if !strings.Contains(got, want) {
			t.Fatalf("default status = %q, want %q", got, want)
		}
	}
}

// TestDirtyIsNotTheGitCount pins the split ADR-0015 G5 made: Modified is the
// number of changed files, Dirty is the unsaved buffer. Before the split, editing
// a file in a project without a repository claimed "修改:1".
func TestDirtyIsNotTheGitCount(t *testing.T) {
	bar := New().(*view)
	bar.SetStatus(Status{Branch: "main", Dirty: true, Modified: 2})
	got := bar.text.GetText(false)
	if !strings.Contains(got, "修改:2") {
		t.Fatalf("status = %q, want the git count untouched by the dirty flag", got)
	}
	if !strings.Contains(got, "[#FFFF00]*[-]") {
		t.Fatalf("status = %q, want a dirty marker", got)
	}

	bar.SetStatus(Status{Branch: "main", Dirty: false, Modified: 0})
	got = bar.text.GetText(false)
	if strings.Contains(got, "[#FFFF00]*[-]") {
		t.Fatalf("clean status = %q, must not show a dirty marker", got)
	}
}
