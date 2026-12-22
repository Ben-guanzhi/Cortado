// Package theme is the TUI's colour adapter: it resolves the shared colour specs
// (internal/syntax) into tcell colours.
//
// The vocabulary itself does NOT live here any more — it moved to
// internal/syntax so that headless packages (editor-core, config) no longer
// reach into internal/ui. This package keeps the historical exported API
// (Token, Theme, Light, Dark, IDEA, Default, Resolve, ParseColor) so call sites
// and the view layer are unchanged.
//
// Resolution deliberately goes through tcell.GetColor for colour names: tcell
// renders the 16 basic names as terminal palette indexes (ColorRed == 9) and
// extended names as truecolour. Building truecolour from RGB would silently
// change what the terminal draws, so the spec stays a string until here.
package theme

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"

	"gide/internal/syntax"
)

// Token aliases the shared vocabulary. Because it is a type alias, values are
// interchangeable with syntax.Token and every existing call site keeps working.
type Token = syntax.Token

// Token constants are re-exported so the TUI layer keeps its historical
// `theme.Keyword` spelling while the definition lives in internal/syntax.
const (
	Background = syntax.Background
	Foreground = syntax.Foreground
	Keyword    = syntax.Keyword
	String     = syntax.String
	Comment    = syntax.Comment
	Annotation = syntax.Annotation
	Success    = syntax.Success
	Warning    = syntax.Warning
	Error      = syntax.Error
	Muted      = syntax.Muted
	Selection  = syntax.Selection
)

type Theme struct {
	Name   string
	Colors map[Token]tcell.Color
}

func Light() Theme { return mustFromPalette("Light", syntax.Light()) }

func Dark() Theme { return mustFromPalette("Dark", syntax.Dark()) }

func IDEA() Theme { return mustFromPalette("IDEA", syntax.IDEA()) }

func Default() Theme { return Dark() }

// Resolve selects a built-in theme, applies overrides, and returns tcell colours.
// Validation (unknown theme, unknown token, bad colour spec) happens in
// internal/syntax and is shared with the config layer.
func Resolve(name string, overrides map[string]string) (Theme, error) {
	palette, canonical, err := syntax.Resolve(name, overrides)
	if err != nil {
		return Theme{}, err
	}
	return fromPalette(canonical, palette)
}

// ParseColor parses "#rrggbb" or a supported colour name into a tcell colour.
func ParseColor(value string) (tcell.Color, error) {
	return resolveSpec(value)
}

func fromPalette(name string, palette syntax.Palette) (Theme, error) {
	colors := make(map[Token]tcell.Color, len(palette))
	for token, spec := range palette {
		color, err := resolveSpec(spec)
		if err != nil {
			return Theme{}, err
		}
		colors[token] = color
	}
	return Theme{Name: name, Colors: colors}, nil
}

// mustFromPalette is only used by the built-in palettes, whose specs are
// compile-time constants and covered by internal/syntax tests.
func mustFromPalette(name string, palette syntax.Palette) Theme {
	theme, err := fromPalette(name, palette)
	if err != nil {
		panic("theme: built-in palette is invalid: " + err.Error())
	}
	return theme
}

func resolveSpec(spec string) (tcell.Color, error) {
	normalized, err := syntax.ParseSpec(spec)
	if err != nil {
		return tcell.ColorDefault, err
	}
	if strings.HasPrefix(normalized, "#") {
		rgb, err := syntax.RGBOf(normalized)
		if err != nil {
			return tcell.ColorDefault, err
		}
		return tcell.NewHexColor(int32(rgb.Uint32())), nil
	}
	color := tcell.GetColor(normalized)
	if color == tcell.ColorDefault {
		return tcell.ColorDefault, fmt.Errorf("invalid color %q", spec)
	}
	return color, nil
}
