package statusbar

import (
	"gide/internal/ui/theme"
	"gide/internal/viewmodel"
	"github.com/rivo/tview"
)

// Status is the TUI status bar's state. It is an alias of the renderer-neutral
// viewmodel.Status (ADR-0018 G8c): the two parallel structs are gone, so a field
// added to the contract is automatically visible here and the TUI can no longer
// drift from the GUI on status shape. The TUI keeps the statusbar.Status name as
// its local vocabulary; viewmodel stays the single definition.
type Status = viewmodel.Status

type StatusBar interface {
	SetStatus(Status)
	SetTheme(theme.Theme)
	Primitive() tview.Primitive
}
