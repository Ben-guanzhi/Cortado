package filetree

import (
	"context"

	"github.com/rivo/tview"

	"gide/internal/git"
	"gide/internal/ui/theme"
)

type FileTree interface {
	SetRoot(ctx context.Context, root string) error
	Refresh(ctx context.Context) error
	SetGitChanges(context.Context, []git.FileChange) error
	Primitive() tview.Primitive
	SetTheme(theme.Theme)
}
