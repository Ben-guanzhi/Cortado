// Package syntax holds the editor's syntax vocabulary: the token set that every
// renderer colours by, plus the built-in palettes.
//
// It deliberately has **no view dependencies**: no tview, no tcell, and no
// import of the internal/ui tree.
//
// A palette stores a colour *spec* per token — either a colour name ("red",
// "skyblue") or "#rrggbb" — not a renderer-specific colour value. That matters:
// tcell encodes the 16 basic names as terminal palette indexes (ColorRed == 9)
// but extended names as truecolour, so only the renderer can resolve a spec
// without changing what was drawn before. A GUI renderer resolves the same spec
// to its own colour type.
package syntax

import (
	"fmt"
	"strings"
)

// Token is a semantic role in the editor, not a colour. Values are part of the
// core contract: `themeColors` in config.json is keyed by them, so renaming one
// is a breaking change (ADR-0012 §4).
type Token string

const (
	Background Token = "background"
	Foreground Token = "foreground"
	Keyword    Token = "keyword"
	String     Token = "string"
	Comment    Token = "comment"
	Annotation Token = "annotation"
	Success    Token = "success"
	Warning    Token = "warning"
	Error      Token = "error"
	Muted      Token = "muted"
	Selection  Token = "selection"
)

// Names returns the vocabulary in the canonical order.
func Names() []Token {
	return []Token{
		Background, Foreground, Keyword, String, Comment, Annotation,
		Success, Warning, Error, Muted, Selection,
	}
}

// Palette maps every token to a colour spec. Built-ins are returned by value so
// a caller can mutate its copy without poisoning the next one.
type Palette map[Token]string

// Light is the light palette. Specs are exactly the colour names the TUI used
// before the vocabulary moved here, so terminal palette indexes are preserved.
func Light() Palette {
	return Palette{
		Background: "white", Foreground: "black",
		Keyword: "blue", String: "darkgreen", Comment: "gray",
		Annotation: "darkgoldenrod", Success: "darkgreen",
		Warning: "darkorange", Error: "red", Muted: "gray",
		Selection: "lightskyblue",
	}
}

// Dark is the default palette.
func Dark() Palette {
	return Palette{
		Background: "black", Foreground: "white",
		Keyword: "skyblue", String: "lightgreen", Comment: "gray",
		Annotation: "yellow", Success: "lightgreen",
		Warning: "yellow", Error: "red", Muted: "gray",
		Selection: "darkslategray",
	}
}

// IDEA mimics the IntelliJ dark scheme; it is defined in truecolour hex.
func IDEA() Palette {
	return Palette{
		Background: "#2b2b2b", Foreground: "#cccccc",
		Keyword: "#cc7832", String: "#6a8759", Comment: "#808080",
		Annotation: "#bbb529", Success: "#629755",
		Warning: "#ffc66d", Error: "#ff5555", Muted: "#808080",
		Selection: "#21421f",
	}
}

// Default is the palette used when config says nothing.
func Default() Palette { return Dark() }

// Resolve selects a built-in palette by name, applies validated overrides, and
// reports the canonical display name ("Dark", "Light", "IDEA").
//
// Overrides are keyed by token; unknown tokens and unparsable specs are rejected
// here so a bad config.json never reaches a renderer.
func Resolve(name string, overrides map[string]string) (Palette, string, error) {
	var palette Palette
	var canonical string
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "dark":
		palette, canonical = Dark(), "Dark"
	case "light":
		palette, canonical = Light(), "Light"
	case "idea":
		palette, canonical = IDEA(), "IDEA"
	default:
		return nil, "", fmt.Errorf("unknown theme %q (choose Dark, Light, or IDEA)", name)
	}

	for key, value := range overrides {
		token := Token(strings.ToLower(strings.TrimSpace(key)))
		if _, ok := palette[token]; !ok {
			return nil, "", fmt.Errorf("unknown theme token %q", key)
		}
		spec, err := ParseSpec(value)
		if err != nil {
			return nil, "", fmt.Errorf("theme token %q: %w", key, err)
		}
		palette[token] = spec
	}
	return palette, canonical, nil
}
