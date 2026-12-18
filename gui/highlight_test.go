package main

import (
	"fmt"
	"strings"
	"testing"

	"gide/internal/syntax"
	"gide/internal/viewmodel"
)

// javaWindow is a small Java snippet with one of each token the grammar knows,
// so a regression in span splitting shows up as a wrong token rather than as a
// missing colour.
const javaWindow = `class App {            // 中文注释
    String s = "订单";   // another comment
    int n = compute(42);
}`

func javaDocument(first int, lines []string) viewmodel.Document {
	return viewmodel.Document{
		Path:      "App.java",
		Language:  "java",
		FirstLine: first,
		Lines:     lines,
		Total:     1000,
	}
}

// TestHighlightSplitsTokens is the acceptance for per-token colouring: the spans
// of one line must carry the tokens the TUI's grammar assigns, and their text
// must reassemble into the original line (a split that loses bytes is worse than
// no highlighting at all).
func TestHighlightSplitsTokens(t *testing.T) {
	lines := strings.Split(javaWindow, "\n")
	u := newUI(sampleFrame())
	u.frame.Document = javaDocument(1, lines)
	u.refreshHighlight()

	if u.spans == nil {
		t.Fatal("no spans for a Java window")
	}
	if !u.spans.Covers(u.frame.Document) {
		t.Fatal("batch does not cover the window it was built from")
	}

	tokens := map[string]bool{}
	for index, spans := range u.spans.Lines {
		if len(spans) == 0 {
			t.Fatalf("line %d has no spans", index)
		}
		var rebuilt strings.Builder
		for _, span := range spans {
			tokens[span.Token] = true
			rebuilt.WriteString(span.Text)
		}
		if rebuilt.String() != lines[index] {
			t.Fatalf("line %d spans reassemble to %q, want %q", index, rebuilt.String(), lines[index])
		}
	}
	// A Java file must produce at least a comment and a keyword; that is the
	// minimum that proves the grammar ran rather than the fallback.
	for _, want := range []string{"comment", "keyword"} {
		if !tokens[want] {
			t.Errorf("tokens seen = %v, missing %q", tokens, want)
		}
	}
}

// TestHighlightColoursComeFromPalette keeps highlighting inside the colour
// contract: every span's token resolves through the already-resolved palette, so
// no literal colour enters the adapter.
func TestHighlightColoursComeFromPalette(t *testing.T) {
	p := resolvePalette(viewmodel.Theme{})
	for _, token := range syntax.Names() {
		got := tokenColour(p, string(token))
		if got != p.rgb(token) {
			t.Errorf("token %q colour = %#v, want the palette value %#v", token, got, p.rgb(token))
		}
	}
	// An unset and an unknown token both fall back to the foreground.
	if got := tokenColour(p, ""); got != p.fg {
		t.Errorf("empty token = %#v, want foreground", got)
	}
	if got := tokenColour(p, "not-a-token"); got != p.fg {
		t.Errorf("unknown token = %#v, want foreground", got)
	}
}

// TestHighlightSkipsUnknownLanguage is the graceful degradation path: a file
// with no grammar paints plain text instead of blank spans.
func TestHighlightSkipsUnknownLanguage(t *testing.T) {
	u := newUI(sampleFrame())
	u.frame.Document = viewmodel.Document{
		Path: "notes.txt", FirstLine: 1, Lines: []string{"just text"}, Total: 1,
	}
	u.refreshHighlight()
	if u.spans != nil {
		t.Fatalf("unexpected spans for a file with no grammar: %+v", u.spans)
	}
	if got := u.spansAt(1); got != nil {
		t.Fatalf("spansAt returned %+v", got)
	}

	// Switching back to a Java file must build a highlighter again.
	u.frame.Document = javaDocument(1, strings.Split(javaWindow, "\n"))
	u.refreshHighlight()
	if u.spans == nil {
		t.Fatal("switching to a Java file did not restore highlighting")
	}
}

// TestHighlightRebuildsOnLanguageChange is the leak check: one highlighter per
// language, and the previous one closed.
func TestHighlightRebuildsOnLanguageChange(t *testing.T) {
	u := newUI(sampleFrame())
	u.frame.Document = javaDocument(1, strings.Split(javaWindow, "\n"))
	u.refreshHighlight()
	first := u.hl
	if first == nil {
		t.Fatal("no highlighter for java")
	}
	u.frame.Document = viewmodel.Document{
		Path: "a.yaml", Language: "yaml", FirstLine: 1, Lines: []string{"a: 1"}, Total: 1,
	}
	u.refreshHighlight()
	if u.hl == first {
		t.Fatal("highlighter was not rebuilt for a new language")
	}
	if u.lang != "yaml" {
		t.Fatalf("language = %q, want yaml", u.lang)
	}
	// Back to java: a fresh one, and the language is tracked again.
	u.frame.Document = javaDocument(1, strings.Split(javaWindow, "\n"))
	u.refreshHighlight()
	if u.hl == first || u.hl == nil {
		t.Fatal("returning to java did not build a highlighter")
	}
	u.hl.close()
}

// TestHighlightedBatchRejectsStaleWindow is the safety property: a batch from
// another document or another scroll position is never painted.
func TestHighlightedBatchRejectsStaleWindow(t *testing.T) {
	batch := viewmodel.Highlighted{
		Path: "App.java", FirstLine: 100,
		Lines: [][]viewmodel.Span{{{Text: "x", Token: "keyword"}}},
	}
	current := javaDocument(1, []string{"class App {}"})
	if batch.Covers(current) {
		t.Fatal("a batch from line 100 covers a window starting at line 1")
	}
	matching := javaDocument(100, []string{"class App {}"})
	if !batch.Covers(matching) {
		t.Fatal("an identical window does not cover the batch")
	}
	if got := batch.LineFor(100); len(got) != 1 {
		t.Fatalf("LineFor(100) = %+v", got)
	}
	if got := batch.LineFor(101); got != nil {
		t.Fatalf("LineFor(101) = %+v, want nil", got)
	}
	// An empty document is never covered.
	if batch.Covers(viewmodel.Document{}) {
		t.Fatal("an empty document is covered")
	}
}

// BenchmarkHighlightWindow is the budget evidence for colouring 40 rows every
// frame: the adapter re-tokenises the window, so the cost has to stay small.
func BenchmarkHighlightWindow(b *testing.B) {
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = fmt.Sprintf("    %s value%d = compute(%d); // 注释 %d", "String", i, i, i)
	}
	document := javaDocument(1, lines)
	h := newHighlighter(document.Path)
	defer h.close()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.highlight(document)
	}
}

// TestHighlightCacheDoesNotCrossDocuments is the correctness risk the memo
// introduces: a cache keyed on the source alone would still be safe (different
// files have different text), but a caller that reuses a highlighter across
// documents must not see the previous file's tokens. This proves it does not.
func TestHighlightCacheDoesNotCrossDocuments(t *testing.T) {
	h := newHighlighter("App.java")
	defer h.close()

	first := javaDocument(1, strings.Split(javaWindow, "\n"))
	a := h.highlight(first)
	second := viewmodel.Document{
		Path: "Other.java", FirstLine: 1,
		Lines:    []string{"class Other { }", "    // other file"},
		Total:    2,
		Language: "java",
	}
	b := h.highlight(second)
	if a == nil || b == nil {
		t.Fatal("no spans for either document")
	}
	if a.Path == b.Path {
		t.Fatalf("both batches claim %q", b.Path)
	}
	// Re-asking for the first document re-tokenises (its text no longer matches
	// the cache) and yields the original spans, not the other file's.
	again := h.highlight(first)
	if again == nil {
		t.Fatal("re-asking for the first document returned nothing")
	}
	if len(again.Lines) != len(a.Lines) {
		t.Fatalf("first document returned %d lines, want %d", len(again.Lines), len(a.Lines))
	}
	// An identical window hits the cache and returns the same pointer, which is
	// the whole point of the memo.
	if cached := h.highlight(first); cached != again {
		t.Fatal("an unchanged window did not hit the cache")
	}
}
