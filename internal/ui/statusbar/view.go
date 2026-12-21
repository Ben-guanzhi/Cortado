package statusbar

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rivo/tview"

	"gide/internal/ui/theme"
)

type view struct {
	text   *tview.TextView
	colors theme.Theme
	status Status
}

func New() StatusBar {
	text := tview.NewTextView().SetDynamicColors(true).SetWrap(false).SetScrollable(false)
	bar := &view{text: text, colors: theme.Default()}
	bar.SetStatus(Status{Line: 1, Column: 1, LSPLabel: "Not connected", Build: "Idle"})
	return bar
}

func (v *view) SetStatus(status Status) {
	v.status = status
	if status.Branch == "" {
		status.Branch = "-"
	}
	if status.Line == 0 {
		status.Line = 1
	}
	if status.Column == 0 {
		status.Column = 1
	}
	// G8c (ADR-0018): the display spelling is the shared LSPLabel; the coarse
	// LSPState enum stays the branch value for renderers. An unset label falls
	// back to the renderer's own "not connected yet" wording.
	if status.LSPLabel == "" {
		status.LSPLabel = "Not connected"
	}
	if status.Build == "" {
		status.Build = "Idle"
	}
	if status.Run == "" {
		status.Run = "STOPPED"
	}
	color := func(token theme.Token) string { return "[" + colorTag(v.colors, token) + "]" }
	var text strings.Builder
	text.WriteString(color(theme.Success) + "分支:" + tview.Escape(status.Branch))
	text.WriteString("[-] " + color(theme.Warning) + "修改:" + strconv.Itoa(status.Modified) + "[-] ")
	if status.Dirty {
		text.WriteString(color(theme.Warning) + "*[-] ")
	}
	if status.Ahead > 0 || status.Behind > 0 {
		text.WriteString(color(theme.Warning) + "↑" + strconv.Itoa(status.Ahead) + " ↓" + strconv.Itoa(status.Behind) + "[-] ")
	}
	text.WriteString(color(theme.Keyword) + "Ln " + strconv.Itoa(status.Line) + ", Col " + strconv.Itoa(status.Column) + "[-] ")
	// G8c (ADR-0018): the display text is the shared LSPLabel. stateColor/stateLabel
	// map every ActivationLabel wording to the same token they mapped from the
	// coarse enum before (Ready→success, Failed→error, the transient phases→warning,
	// off/not-connected→error), so this is behaviour-identical; the coarse LSP field
	// stays the branch value for renderers that need it.
	text.WriteString(color(stateColor(status.LSPLabel)) + "JDT-LS " + tview.Escape(stateLabel(status.LSPLabel)) + "[-] ")
	text.WriteString(color(stateColor(status.Build)) + "Build " + tview.Escape(stateLabel(status.Build)) + "[-] ")
	text.WriteString(color(stateColor(status.Run)) + "Run " + tview.Escape(stateLabel(status.Run)) + "[-]")
	if status.Message != "" {
		text.WriteString(" " + color(theme.Error) + tview.Escape(status.Message) + "[-]")
	}
	v.text.SetText(text.String())
}

func (v *view) SetTheme(colors theme.Theme) {
	v.colors = colors
	v.text.SetTextColor(colors.Colors[theme.Foreground]).SetBackgroundColor(colors.Colors[theme.Background])
	v.SetStatus(v.status)
}

func (v *view) Primitive() tview.Primitive { return v.text }

func colorTag(colors theme.Theme, token theme.Token) string {
	return fmt.Sprintf("#%06X", uint32(colors.Colors[token].Hex())&0xffffff)
}

func stateColor(state string) theme.Token {
	state = strings.ToLower(state)
	switch {
	case strings.Contains(state, "ready"), strings.Contains(state, "success"), strings.Contains(state, "idle"), strings.Contains(state, "running"):
		return theme.Success
	case strings.Contains(state, "starting"), strings.Contains(state, "stopping"), strings.Contains(state, "connecting"), strings.Contains(state, "building"), strings.Contains(state, "pending"), strings.Contains(state, "checking"), strings.Contains(state, "importing"), strings.Contains(state, "activating"):
		return theme.Warning
	case strings.Contains(state, "stopped"), strings.Contains(state, "canceled"):
		return theme.Muted
	default:
		return theme.Error
	}
}

func stateLabel(state string) string {
	trimmed := strings.TrimSpace(state)
	if strings.HasPrefix(trimmed, "✓") || strings.HasPrefix(trimmed, "✗") || strings.HasPrefix(trimmed, "…") {
		return state
	}
	switch stateColor(state) {
	case theme.Muted:
		return "■ " + state
	case theme.Success:
		return "✓ " + state
	case theme.Warning:
		return "… " + state
	default:
		return "✗ " + state
	}
}

var _ StatusBar = (*view)(nil)
