package viewmodel

import "testing"

// Frame is the snapshot contract. Its zero value has to be usable (an adapter
// that has not been wired yet still draws a legal frame), and Viewport is part
// of it by decision, so the round-trip rules are pinned here.

func TestFrameZeroValueIsDrawable(t *testing.T) {
	var frame Frame
	if !frame.Document.Empty() {
		t.Fatal("zero Frame has a document")
	}
	if frame.Viewport != (Viewport{}) {
		t.Fatalf("zero Frame viewport = %+v", frame.Viewport)
	}
	if frame.Theme.Selected() != DefaultThemeName {
		t.Fatalf("zero Frame theme = %q", frame.Theme.Selected())
	}
	if frame.Diagnostics != nil {
		t.Fatal("zero Frame has diagnostics")
	}
	// Copying a Frame must be an independent value: this is what makes
	// "apply snapshot" a single assignment in an adapter.
	other := frame
	other.Status.Branch = "main"
	if frame.Status.Branch != "" {
		t.Fatal("Frame copy shared state")
	}
}

// TestFrameViewportRoundTrip pins the asymmetric ownership decided on
// 2026-12-16: the core echoes the viewport it accepted, the adapter writes it.
// The arithmetic itself lives in Viewport.Clamp; what this test fixes is that a
// Frame can carry the shared position without the document being reloaded.
func TestFrameViewportRoundTrip(t *testing.T) {
	frame := Frame{
		Document: Document{Path: "a.java", FirstLine: 101, Lines: make([]string, 40), Total: 200000},
		Viewport: Viewport{FirstLine: 100, Cursor: 120, Rows: 40},
	}
	// The echo an adapter compares against after SetViewport.
	accepted := frame.Viewport.Clamp(frame.Document.Total)
	if accepted.FirstLine != 100 || accepted.Cursor != 120 {
		t.Fatalf("viewpoint round trip = %+v", accepted)
	}
	// Moving writes back and the document window follows, without the adapter
	// touching Document itself.
	moved := accepted.Move(1, frame.Document.Total)
	if moved.Cursor != 121 {
		t.Fatalf("cursor after move = %d", moved.Cursor)
	}
	first, rows := moved.Visible(frame.Document.Total)
	if first != 100 || rows != 40 {
		t.Fatalf("visible after move = (%d,%d)", first, rows)
	}
}

// TestFrameDiagnosticsUseTheNeutralSeverity keeps the LSP ordering stable: these
// numbers are compared by renderers and by tests, so they are contract, not an
// implementation detail.
func TestFrameDiagnosticsUseTheNeutralSeverity(t *testing.T) {
	if SeverityUnknown != 0 || SeverityError != 1 || SeverityWarning != 2 ||
		SeverityInformation != 3 || SeverityHint != 4 {
		t.Fatal("severity numbering changed; renderers compare against it")
	}
	// Unknown must not print as "error": an unset severity is not a failure.
	if SeverityUnknown.String() != "unknown" || SeverityError.String() != "error" {
		t.Fatalf("severity strings = %q / %q", SeverityUnknown, SeverityError)
	}
	frame := Frame{Diagnostics: []Diagnostic{
		{Path: "a.java", Line: 3, Column: 5, Severity: SeverityError, Message: "cannot find symbol"},
		{Path: "a.java", Line: 9, Column: 1, Severity: SeverityWarning, Message: "unused"},
	}}
	if len(frame.Diagnostics) != 2 || frame.Diagnostics[0].Path != "a.java" {
		t.Fatalf("diagnostics = %+v", frame.Diagnostics)
	}
	// A renderer filters by severity without importing editor-core/lsp.
	errors := 0
	for _, d := range frame.Diagnostics {
		if d.Severity == SeverityError {
			errors++
		}
	}
	if errors != 1 {
		t.Fatalf("error count = %d, want 1", errors)
	}
}

// TestHighlightedSpansAreRendererNeutral pins the token spelling: it is a string
// so this package stays stdlib-only (lint rule 7), and the vocabulary is the same
// closed set internal/syntax defines. A typo here would silently paint the
// foreground everywhere, so the accepted spellings are pinned.
func TestHighlightedSpansAreRendererNeutral(t *testing.T) {
	batch := Highlighted{
		Path: "a.java", FirstLine: 10,
		Lines: [][]Span{
			{{Text: "int ", Token: "keyword"}, {Text: "x", Token: ""}},
			{{Text: "// 注释", Token: "comment"}},
		},
	}
	document := Document{Path: "a.java", FirstLine: 10, Lines: []string{"int x", "// 注释"}, Total: 100}
	if !batch.Covers(document) {
		t.Fatal("a matching window does not cover the batch")
	}
	if spans := batch.LineFor(10); len(spans) != 2 || spans[0].Token != "keyword" || spans[1].Token != "" {
		t.Fatalf("LineFor(10) = %+v", spans)
	}
	// The empty token means "default foreground", so a renderer must not invent a
	// colour for it.
	if got := batch.LineFor(10)[1].Token; got != "" {
		t.Fatalf("default token = %q, want empty", got)
	}
	// A window from a different scroll position is not covered, which is what
	// stops a stale batch from being painted over the new lines.
	shifted := Document{Path: "a.java", FirstLine: 11, Lines: []string{"int x"}, Total: 100}
	if batch.Covers(shifted) {
		t.Fatal("a batch from line 10 covers a window starting at line 11")
	}
}
