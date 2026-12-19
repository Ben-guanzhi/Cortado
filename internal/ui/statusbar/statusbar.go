package statusbar

import (
	"gide/internal/ui/theme"
	"github.com/rivo/tview"
)

type Status struct {
	Branch string
	// Dirty is the open buffer's unsaved state. It used to share Modified with
	// the git count, so editing a file in a repo-less project claimed "修改:1";
	// the two facts are now separate, matching viewmodel.Status.
	Dirty    bool
	Modified int
	Line     int
	Column   int
	LSP      string
	Build    string
	Run      string
	Ahead    int
	Behind   int
	Notice   string
}

type StatusBar interface {
	SetStatus(Status)
	SetTheme(theme.Theme)
	Primitive() tview.Primitive
}
