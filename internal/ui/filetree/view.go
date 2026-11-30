package filetree

import (
	"context"
	"path/filepath"

	"gide/internal/git"
	"gide/internal/ui/theme"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type view struct {
	tree    *tview.TreeView
	changes map[string]git.ChangeKind
	colors  theme.Theme
}

func New(projectName string) FileTree {
	if projectName == "" {
		projectName = "Project"
	}
	tree := tview.NewTreeView()
	rootNode := tview.NewTreeNode(projectName)
	tree.SetRoot(rootNode).
		SetCurrentNode(rootNode).
		SetTopLevel(0)
	tree.SetBorder(true).SetTitle("Files")
	return &view{tree: tree, changes: make(map[string]git.ChangeKind), colors: theme.Default()}
}

func (v *view) SetRoot(ctx context.Context, root string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name := filepath.Base(root)
	if name == "." || name == string(filepath.Separator) || name == "" {
		name = root
	}
	rootNode := tview.NewTreeNode(name)
	v.tree.SetRoot(rootNode).SetCurrentNode(rootNode)
	return nil
}

func (v *view) Refresh(ctx context.Context) error {
	return ctx.Err()
}

func (v *view) SetGitChanges(ctx context.Context, changes []git.FileChange) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	v.changes = make(map[string]git.ChangeKind, len(changes))
	root := v.tree.GetRoot()
	if root == nil {
		return nil
	}
	root.ClearChildren()
	for _, change := range changes {
		v.changes[change.Path] = change.Kind
		prefix, color := changeMarker(change.Kind, v.colors)
		node := tview.NewTreeNode(prefix + filepath.Base(change.Path)).SetReference("git-change")
		node.SetColor(color)
		node.SetReference(change.Path)
		root.AddChild(node)
	}
	return nil
}

func changeMarker(kind git.ChangeKind, colors theme.Theme) (string, tcell.Color) {
	switch kind {
	case git.Conflict, git.Deleted:
		return "[!] ", colors.Colors[theme.Error]
	case git.Staged:
		return "[S] ", colors.Colors[theme.Warning]
	case git.Untracked:
		return "[U] ", colors.Colors[theme.Error]
	default:
		return "[M] ", colors.Colors[theme.Success]
	}
}

func (v *view) SetTheme(colors theme.Theme) {
	v.colors = colors
	v.tree.SetBackgroundColor(colors.Colors[theme.Background]).SetBorderColor(colors.Colors[theme.Foreground]).SetTitleColor(colors.Colors[theme.Keyword])
	if root := v.tree.GetRoot(); root != nil {
		root.SetColor(colors.Colors[theme.Foreground])
		for _, child := range root.GetChildren() {
			path, ok := child.GetReference().(string)
			if ok {
				_, color := changeMarker(v.changes[path], colors)
				child.SetColor(color)
			}
		}
	}
}

func (v *view) Primitive() tview.Primitive {
	return v.tree
}

var _ FileTree = (*view)(nil)
