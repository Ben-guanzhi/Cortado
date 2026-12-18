package main

import (
	"image/color"
	"testing"

	"gide/internal/syntax"
	"gide/internal/viewmodel"
)

// TestPaletteComesFromSyntax is the "颜色来自 syntax" acceptance in test form: no
// value in this module may be a literal, so every byte has to equal what
// syntax.RGBOf returns for the shared spec — for every built-in theme, not just
// the default one.
func TestPaletteComesFromSyntax(t *testing.T) {
	for _, name := range (viewmodel.Theme{}).List() {
		specs, canonical, err := syntax.Resolve(name, nil)
		if err != nil {
			t.Fatalf("theme %q does not resolve: %v", name, err)
		}
		p := resolvePalette(viewmodel.Theme{Name: name})
		if p.name != canonical {
			t.Errorf("%s: palette name = %q, want canonical %q", name, p.name, canonical)
		}
		for _, token := range syntax.Names() {
			rgb, err := syntax.RGBOf(specs[token])
			if err != nil {
				t.Fatalf("%s/%s: spec %q does not resolve: %v", name, token, specs[token], err)
			}
			value := rgb.Uint32()
			want := color.NRGBA{R: uint8(value >> 16), G: uint8(value >> 8), B: uint8(value), A: 0xFF}
			if got := p.rgb(token); got != want {
				t.Errorf("%s/%s = %#v, want %#v from %q", name, token, got, want, specs[token])
			}
			if p.spec(token) != specs[token] {
				t.Errorf("%s/%s spec = %q, want %q", name, token, p.spec(token), specs[token])
			}
		}
	}
}

// TestThemeSwitchChangesEveryDistinctToken pins that a switch is not cosmetic
// only on the background: the built-in palettes disagree on the tokens the body
// actually paints, so a regression to "always dark" fails here.
func TestThemeSwitchChangesEveryDistinctToken(t *testing.T) {
	dark := resolvePalette(viewmodel.Theme{Name: "dark"})
	light := resolvePalette(viewmodel.Theme{Name: "light"})
	idea := resolvePalette(viewmodel.Theme{Name: "idea"})

	if dark.bg == light.bg || dark.bg == idea.bg || light.bg == idea.bg {
		t.Fatal("backgrounds are not distinct across dark/light/idea")
	}
	if dark.fg == light.fg {
		t.Fatal("foreground did not change between dark and light")
	}
	// IDEA is truecolour, the others are terminal names, so the specs must differ
	// as strings even where the bytes happen to match.
	if dark.spec(syntax.Keyword) == idea.spec(syntax.Keyword) {
		t.Fatalf("IDEA keyword spec = %q, want a truecolour spec", idea.spec(syntax.Keyword))
	}
}

// TestBadThemeFallsBackToDefault keeps a hand-edited config from painting the
// window invisible: the palette stays usable and says so.
func TestBadThemeFallsBackToDefault(t *testing.T) {
	p := resolvePalette(viewmodel.Theme{Name: "solarized"})
	if !p.fallback {
		t.Fatal("unknown theme did not set the fallback flag")
	}
	if p.name != "Dark" || p.bg != resolvePalette(viewmodel.Theme{}).bg {
		t.Fatalf("fallback palette = %+v, want the default Dark", p)
	}
}

// TestOverridesReachTheRenderer proves config overrides flow through the same
// path: an override is a spec, so syntax validates it and the GUI sees bytes.
func TestOverridesReachTheRenderer(t *testing.T) {
	p := resolvePalette(viewmodel.Theme{
		Name:      "dark",
		Overrides: map[string]string{"keyword": "#ff0000"},
	})
	if got, want := p.keyword, (color.NRGBA{R: 0xFF, A: 0xFF}); got != want {
		t.Fatalf("keyword = %#v, want %#v", got, want)
	}
	if p.spec(syntax.Keyword) != "#ff0000" {
		t.Fatalf("keyword spec = %q", p.spec(syntax.Keyword))
	}
	// An invalid override must not reach a paint op either.
	bad := resolvePalette(viewmodel.Theme{Name: "dark", Overrides: map[string]string{"keyword": "notacolour"}})
	if !bad.fallback {
		t.Fatal("invalid override did not fall back")
	}
}
