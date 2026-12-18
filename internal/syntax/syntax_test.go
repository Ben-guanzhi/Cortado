package syntax

import "testing"

// TestTokenVocabularyStable pins the wire/config contract (ADR-0012 §4): token
// values are keys in config.json's themeColors and are consumed by two front
// ends, so renaming one must fail here first.
func TestTokenVocabularyStable(t *testing.T) {
	want := []Token{
		"background", "foreground", "keyword", "string", "comment", "annotation",
		"success", "warning", "error", "muted", "selection",
	}
	got := Names()
	if len(got) != len(want) {
		t.Fatalf("vocabulary size = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("token[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestBuiltInPalettesCoverVocabulary(t *testing.T) {
	for name, palette := range map[string]Palette{"Light": Light(), "Dark": Dark(), "IDEA": IDEA()} {
		for _, token := range Names() {
			spec, ok := palette[token]
			if !ok {
				t.Fatalf("%s palette is missing %q", name, token)
			}
			if _, err := ParseSpec(spec); err != nil {
				t.Fatalf("%s palette has an invalid spec for %q: %v", name, token, err)
			}
		}
	}
}

// TestDarkKeepsBasicColorNames guards the renderer contract: the default theme
// must keep naming the 16 basic colours by name, because tcell renders those as
// terminal palette indexes rather than truecolour.
func TestDarkKeepsBasicColorNames(t *testing.T) {
	dark := Dark()
	if got := dark[Error]; got != "red" {
		t.Fatalf("dark error = %q, want the name \"red\"", got)
	}
	if got := dark[Background]; got != "black" {
		t.Fatalf("dark background = %q, want \"black\"", got)
	}
}

func TestParseSpec(t *testing.T) {
	cases := []struct {
		spec string
		want string
		ok   bool
	}{
		{"#123abc", "#123abc", true},
		{"#ABCDEF", "#abcdef", true},
		{"  #123abc  ", "#123abc", true},
		{"Red", "red", true},
		{"skyblue", "skyblue", true},
		{"#12345", "", false},
		{"#12ZZ00", "", false},
		{"not-a-color", "", false},
		{"#", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, err := ParseSpec(tc.spec)
		if tc.ok {
			if err != nil {
				t.Fatalf("ParseSpec(%q) error: %v", tc.spec, err)
			}
			if got != tc.want {
				t.Fatalf("ParseSpec(%q) = %q, want %q", tc.spec, got, tc.want)
			}
			continue
		}
		if err == nil {
			t.Fatalf("ParseSpec(%q) accepted an invalid spec", tc.spec)
		}
	}
}

func TestRGBOf(t *testing.T) {
	if got, err := RGBOf("red"); err != nil || got != RGB(0xFF0000) {
		t.Fatalf("RGBOf(red) = %#06x, %v", uint32(got), err)
	}
	if got, err := RGBOf("#123abc"); err != nil || got != RGB(0x123ABC) {
		t.Fatalf("RGBOf(#123abc) = %#06x, %v", uint32(got), err)
	}
	if _, err := RGBOf("not-a-color"); err == nil {
		t.Fatal("RGBOf accepted an invalid spec")
	}
}

func TestResolve(t *testing.T) {
	palette, name, err := Resolve("light", map[string]string{"keyword": "#123ABC", "background": "black"})
	if err != nil {
		t.Fatal(err)
	}
	if name != "Light" {
		t.Fatalf("canonical name = %q", name)
	}
	if got := palette[Keyword]; got != "#123abc" {
		t.Fatalf("keyword = %q", got)
	}
	if got := palette[Background]; got != "black" {
		t.Fatalf("background = %q", got)
	}
	if _, _, err := Resolve("missing", nil); err == nil {
		t.Fatal("unknown theme accepted")
	}
	if _, _, err := Resolve("Dark", map[string]string{"unknown": "#FFFFFF"}); err == nil {
		t.Fatal("unknown token accepted")
	}
	if _, _, err := Resolve("Dark", map[string]string{"keyword": "#12ZZ00"}); err == nil {
		t.Fatal("invalid hex accepted")
	}
}

// TestBuiltInPalettesAreIndependent guards against a shared map leaking an
// override into the next Resolve call.
func TestBuiltInPalettesAreIndependent(t *testing.T) {
	first := Dark()
	first[Background] = "#123456"
	if Dark()[Background] != "black" {
		t.Fatal("built-in palette maps are shared")
	}
}
