package core

import (
	"context"
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"gide/internal/ui/theme"
)

func tokenAtOffset(result HighlightResult, source string, offset int) theme.Token {
	row := strings.Count(source[:offset], "\n")
	lineStart := strings.LastIndex(source[:offset], "\n") + 1
	text := source[lineStart:]
	if newline := strings.IndexByte(text, '\n'); newline >= 0 {
		text = text[:newline]
	}
	localOffset := offset - lineStart
	graphemes := uniseg.NewGraphemes(text)
	cluster := 0
	for graphemes.Next() {
		from, to := graphemes.Positions()
		if localOffset >= from && localOffset < to {
			return result.Lines[row].Clusters[cluster].Token
		}
		cluster++
	}
	return ""
}

func TestHighlighterLanguages(t *testing.T) {
	tests := []struct {
		name     string
		language Language
		source   string
		tokens   map[string]theme.Token
	}{
		{
			name: "java", language: LanguageJava,
			source: "@Override\nclass Demo { String s = \"x\"; // note\nboolean ok = true; }",
			tokens: map[string]theme.Token{"Override": theme.Annotation, "class": theme.Keyword, "\"x\"": theme.String, "note": theme.Comment, "true": theme.Keyword},
		},
		{
			name: "yaml", language: LanguageYAML,
			source: "# note\nname: \"demo\"\nenabled: true\ncount: 2",
			tokens: map[string]theme.Token{"note": theme.Comment, "\"demo\"": theme.String, "true": theme.Keyword, "2": theme.String},
		},
		{
			name: "properties", language: LanguageProperties,
			source: "# note\napp.name=demo\napp.message=hello",
			tokens: map[string]theme.Token{"note": theme.Comment, "app.name": theme.Keyword, "hello": theme.String},
		},
		{
			name: "xml", language: LanguageXML,
			source: "<!-- note --><root attr=\"value\"><child/></root>",
			tokens: map[string]theme.Token{"note": theme.Comment, "root": theme.Keyword, "attr": theme.Annotation, "\"value\"": theme.String},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			highlighter, err := NewHighlighter(test.language)
			if err != nil {
				t.Fatal(err)
			}
			defer highlighter.Close()
			result, err := highlighter.Highlight(context.Background(), []byte(test.source))
			if err != nil {
				t.Fatal(err)
			}
			for text, want := range test.tokens {
				offset := strings.Index(test.source, text)
				if offset < 0 {
					t.Fatalf("%q is absent from source", text)
				}
				if got := tokenAtOffset(result, test.source, offset); got != want {
					t.Errorf("token for %q = %q, want %q", text, got, want)
				}
			}
		})
	}
}

func TestHighlighterIncrementalLineInsertion(t *testing.T) {
	highlighter, err := NewHighlighter(LanguageJava)
	if err != nil {
		t.Fatal(err)
	}
	defer highlighter.Close()
	initial := "class Demo {\nString a = \"a\";\nString b = \"b\";\n}"
	if _, err := highlighter.Highlight(context.Background(), []byte(initial)); err != nil {
		t.Fatal(err)
	}
	updated := "class Demo {\nString inserted = \"i\";\nString a = \"a\";\nString b = \"b\";\n}"
	result, err := highlighter.Highlight(context.Background(), []byte(updated))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"\"i\"", "\"a\"", "\"b\""} {
		offset := strings.Index(updated, text)
		if got := tokenAtOffset(result, updated, offset); got != theme.String {
			t.Errorf("token for %q after insertion = %q", text, got)
		}
	}
}

func TestLanguageForPath(t *testing.T) {
	tests := []struct {
		path string
		want Language
	}{
		{"Demo.java", LanguageJava},
		{"app.yml", LanguageYAML},
		{"app.yaml", LanguageYAML},
		{"application.properties", LanguageProperties},
		{"pom.xml", LanguageXML},
		{"README.md", ""},
		{"Makefile", ""},
	}
	for _, test := range tests {
		if got := LanguageForPath(test.path); got != test.want {
			t.Errorf("LanguageForPath(%q) = %q, want %q", test.path, got, test.want)
		}
	}
}

func TestNewHighlighterRejectsUnsupportedLanguage(t *testing.T) {
	if _, err := NewHighlighter(Language("python")); err == nil {
		t.Fatal("expected an error for an unsupported language")
	}
}
