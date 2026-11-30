package theme

import "testing"

func TestBuiltInThemesAreIndependent(t *testing.T) {
	for _, resolve := range []func() Theme{Dark, Light, IDEA} {
		colors := resolve()
		if colors.Name == "" {
			t.Fatal("theme has no name")
		}
		for _, token := range []Token{Background, Foreground, Keyword, String, Comment, Annotation, Success, Warning, Error, Muted, Selection} {
			if colors.Colors[token] == 0 {
				t.Fatalf("%s theme is missing %s", colors.Name, token)
			}
		}
		colors.Colors[Background] = 123
		if resolve().Colors[Background] == 123 {
			t.Fatal("built-in theme maps are shared")
		}
	}
}

func TestResolveAppliesValidatedOverrides(t *testing.T) {
	colors, err := Resolve("light", map[string]string{"keyword": "#123ABC", "background": "black"})
	if err != nil {
		t.Fatal(err)
	}
	if colors.Name != "Light" {
		t.Fatalf("theme = %s", colors.Name)
	}
	if got := colors.Colors[Keyword].Hex(); got != 0x123abc {
		t.Fatalf("keyword = %#x", got)
	}
	if _, err := Resolve("missing", nil); err == nil {
		t.Fatal("unknown theme accepted")
	}
	if _, err := Resolve("Dark", map[string]string{"unknown": "#FFFFFF"}); err == nil {
		t.Fatal("unknown token accepted")
	}
	if _, err := Resolve("Dark", map[string]string{"keyword": "#12ZZ00"}); err == nil {
		t.Fatal("invalid hex accepted")
	}
	if _, err := ParseColor("not-a-color"); err == nil {
		t.Fatal("invalid named color accepted")
	}
}
