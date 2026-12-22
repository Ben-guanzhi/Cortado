package main

import (
	"image/color"

	"gide/internal/syntax"
	"gide/internal/viewmodel"
)

// palette is the GUI side of the colour contract: every token of the shared
// vocabulary (internal/syntax) resolved to the bytes a paint op wants.
//
// It deliberately owns NO colour value. The TUI resolves the same specs through
// tcell (palette indexes for the 16 basic names, truecolour for hex); the GUI has
// no terminal palette, so it always takes syntax.RGBOf. Both sides start from the
// identical spec string, which is what makes "same source" checkable.
type palette struct {
	name string

	bg         color.NRGBA
	fg         color.NRGBA
	keyword    color.NRGBA
	stringLit  color.NRGBA
	comment    color.NRGBA
	annotation color.NRGBA
	success    color.NRGBA
	warning    color.NRGBA
	danger     color.NRGBA
	muted      color.NRGBA
	selection  color.NRGBA

	// specs keeps the resolved spec per token so the palette strip can show the
	// provenance and the test can prove the bytes came from syntax.
	specs map[syntax.Token]string

	// fallback is set when the requested theme did not resolve and the default
	// was used instead. The status bar shows it rather than silently lying.
	fallback bool
}

// byteOf converts a shared RGB to the renderer's colour type.
func byteOf(rgb syntax.RGB) color.NRGBA {
	value := rgb.Uint32()
	return color.NRGBA{R: uint8(value >> 16), G: uint8(value >> 8), B: uint8(value), A: 0xFF}
}

// resolvePalette turns a viewmodel.Theme into bytes. Validation and override
// application happen in syntax.Resolve, so an unknown theme or a bad spec never
// reaches a paint op: the previous/default palette is used and fallback is set.
func resolvePalette(theme viewmodel.Theme) palette {
	specs, canonical, err := syntax.Resolve(theme.Selected(), theme.Overrides)
	if err != nil {
		// The contract says a bad name must not paint the window invisible, so
		// fall back to the default palette and report it in the status bar.
		specs, canonical = syntax.Dark(), "Dark"
		fallback := true
		p := buildPalette(specs, canonical)
		p.fallback = fallback
		return p
	}
	return buildPalette(specs, canonical)
}

func buildPalette(specs syntax.Palette, canonical string) palette {
	p := palette{name: canonical, specs: make(map[syntax.Token]string, len(specs))}
	for _, token := range syntax.Names() {
		spec, ok := specs[token]
		if !ok {
			// The vocabulary is closed and every built-in palette covers it, so a
			// missing token is a compiler-level mistake, not user input.
			spec = "#ffffff"
		}
		p.specs[token] = spec
		rgb, err := syntax.RGBOf(spec)
		if err != nil {
			rgb = syntax.RGB(0xFFFFFF)
		}
		p.set(token, byteOf(rgb))
	}
	return p
}

func (p *palette) set(token syntax.Token, value color.NRGBA) {
	switch token {
	case syntax.Background:
		p.bg = value
	case syntax.Foreground:
		p.fg = value
	case syntax.Keyword:
		p.keyword = value
	case syntax.String:
		p.stringLit = value
	case syntax.Comment:
		p.comment = value
	case syntax.Annotation:
		p.annotation = value
	case syntax.Success:
		p.success = value
	case syntax.Warning:
		p.warning = value
	case syntax.Error:
		p.danger = value
	case syntax.Muted:
		p.muted = value
	case syntax.Selection:
		p.selection = value
	}
}

// rgb returns the resolved colour for a token, or opaque white for a token this
// adapter does not paint. Used by the palette strip and the tests.
func (p palette) rgb(token syntax.Token) color.NRGBA {
	switch token {
	case syntax.Background:
		return p.bg
	case syntax.Foreground:
		return p.fg
	case syntax.Keyword:
		return p.keyword
	case syntax.String:
		return p.stringLit
	case syntax.Comment:
		return p.comment
	case syntax.Annotation:
		return p.annotation
	case syntax.Success:
		return p.success
	case syntax.Warning:
		return p.warning
	case syntax.Error:
		return p.danger
	case syntax.Muted:
		return p.muted
	case syntax.Selection:
		return p.selection
	}
	return color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
}

// spec returns the resolved spec for a token (the string the TUI also consumes).
func (p palette) spec(token syntax.Token) string { return p.specs[token] }
