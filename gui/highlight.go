package main

import (
	"context"
	"image/color"
	"strings"

	editorcore "gide/internal/editor-core"
	"gide/internal/syntax"
	"gide/internal/viewmodel"
)

// highlighter is the GUI's per-token colouring. It wraps internal/editor-core,
// which is the same tree-sitter engine the TUI uses: one grammar set, one token
// vocabulary, so the two adapters cannot drift into different colouring.
//
// It is NOT business logic: it turns the text it was already given into spans,
// and it holds no file handles, no config and no service.
type highlighter struct {
	core editorcore.Highlighter
	lang editorcore.Language

	// cachedSource/cached memoise the last pass so an unchanged window (a scroll
	// that stays on the same lines, a repaint, a focus change) costs no tokenising.
	cachedSource string
	cached       *viewmodel.Highlighted
}

// newHighlighter builds one for a document path. A path with no grammar (or a
// nil engine) yields a nil highlighter, which the renderer treats as "single
// colour" — the same graceful degradation the TUI applies.
func newHighlighter(path string) *highlighter {
	language := editorcore.LanguageForPath(path)
	if language == "" {
		return nil
	}
	engine, err := editorcore.NewHighlighter(language)
	if err != nil {
		return nil
	}
	return &highlighter{core: engine, lang: language}
}

func (h *highlighter) close() {
	if h != nil && h.core != nil {
		h.core.Close()
	}
}

// highlight colours one window of lines. It returns nil when nothing can be
// coloured, so the caller keeps drawing plain text rather than blank spans.
//
// The whole window is re-tokenised on every call. That is deliberate: the engine
// is incremental per document, and this adapter has no document identity yet
// (G4 gives it one), so caching by revision here would be a guess. At 40 rows the
// cost is microseconds (see BenchmarkHighlightWindow).
func (h *highlighter) highlight(document viewmodel.Document) *viewmodel.Highlighted {
	if h == nil || h.core == nil || document.Empty() {
		return nil
	}
	if len(document.Lines) > editorcore.MaxHighlightSize {
		return nil
	}
	source := strings.Join(document.Lines, "\n")
	if len(source) > editorcore.MaxHighlightSize {
		return nil
	}
	// A scroll that lands on the same lines must not re-tokenise: the engine is
	// incremental per document, but measuring it (bench_split_test.go) shows a
	// 40-row pass costs ~1ms even when nothing changed, so the cache is what keeps
	// colouring inside the frame budget. The key is the whole source, which is the
	// only thing the result depends on.
	if source == h.cachedSource && h.cached != nil {
		return h.cached
	}
	result, err := h.core.Highlight(context.Background(), []byte(source))
	if err != nil {
		return nil
	}
	lines := make([][]viewmodel.Span, len(result.Lines))
	for index, line := range result.Lines {
		lines[index] = spansFrom(document.Lines[index], line)
	}
	batch := &viewmodel.Highlighted{
		Path:      document.Path,
		FirstLine: document.FirstLine,
		Lines:     lines,
	}
	h.cachedSource, h.cached = source, batch
	return batch
}

// spansFrom converts a HighlightLine (grapheme clusters + token) into spans,
// merging neighbours that share a token so a row costs a handful of paint ops
// instead of one per character.
func spansFrom(text string, line editorcore.HighlightLine) []viewmodel.Span {
	if len(line.Clusters) == 0 {
		return []viewmodel.Span{{Text: text}}
	}
	runes := []rune(text)
	spans := make([]viewmodel.Span, 0, len(line.Clusters))
	start, token := 0, string(line.Clusters[0].Token)
	end := 0
	for index, cluster := range line.Clusters {
		if cluster.Width <= 0 {
			continue
		}
		end += cluster.Width
		if end > len(runes) {
			end = len(runes)
		}
		current := string(cluster.Token)
		if index > 0 && current != token {
			spans = append(spans, viewmodel.Span{Text: string(runes[start:end]), Token: token})
			start, token = end, current
		}
	}
	if start < len(runes) {
		spans = append(spans, viewmodel.Span{Text: string(runes[start:end]), Token: token})
	}
	if len(spans) == 0 {
		spans = []viewmodel.Span{{Text: text}}
	}
	return spans
}

// tokenColour maps a span's token name to a colour, reading only the palette the
// adapter already resolved (which came from internal/syntax). An unknown token
// name falls back to the foreground rather than guessing a colour.
func tokenColour(p palette, name string) color.NRGBA {
	switch syntax.Token(name) {
	case syntax.Background:
		return p.bg
	case syntax.Foreground, "":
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
	return p.fg
}
