package statusbar

import (
	"gide/internal/ui/theme"
	"github.com/rivo/tview"
)

type Status struct {
	Branch   string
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
