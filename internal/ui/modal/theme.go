package modal

import (
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"gide/internal/ui/theme"
)

func ApplyTheme(primitive tview.Primitive, colors theme.Theme) {
	applyPrimitive(primitive, colors, true)
}

func applyPrimitive(primitive tview.Primitive, colors theme.Theme, root bool) {
	if primitive == nil {
		return
	}
	if styled, ok := primitive.(interface{ SetBackgroundColor(tcell.Color) }); ok {
		styled.SetBackgroundColor(colors.Colors[theme.Background])
	}
	switch value := primitive.(type) {
	case *tview.Flex:
		for index := 0; index < value.GetItemCount(); index++ {
			item := value.GetItem(index)
			applyPrimitive(item, colors, false)
		}
	case *tview.TextView:
		value.SetTextColor(colors.Colors[theme.Foreground])
		if root {
			value.SetBorderColor(colors.Colors[theme.Foreground])
		}
	case *tview.Form:
		value.SetButtonBackgroundColor(colors.Colors[theme.Background]).SetButtonTextColor(colors.Colors[theme.Foreground]).
			SetLabelColor(colors.Colors[theme.Foreground]).SetFieldBackgroundColor(colors.Colors[theme.Background]).
			SetFieldTextColor(colors.Colors[theme.Foreground])
		if root {
			value.SetBorderColor(colors.Colors[theme.Foreground]).SetTitleColor(colors.Colors[theme.Keyword])
		}
	case *tview.InputField:
		value.SetFieldBackgroundColor(colors.Colors[theme.Background]).SetFieldTextColor(colors.Colors[theme.Foreground]).
			SetLabelColor(colors.Colors[theme.Foreground]).SetPlaceholderTextColor(colors.Colors[theme.Muted])
	case *tview.List:
		value.SetMainTextColor(colors.Colors[theme.Foreground]).SetSelectedTextColor(colors.Colors[theme.Background]).
			SetSelectedBackgroundColor(colors.Colors[theme.Selection])
	case *tview.Table:
		value.SetSelectedStyle(tcell.StyleDefault.Background(colors.Colors[theme.Selection]).Foreground(colors.Colors[theme.Foreground]))
	case *tview.TreeView:
		value.SetBackgroundColor(colors.Colors[theme.Background]).SetTitleColor(colors.Colors[theme.Keyword])
	}
}
