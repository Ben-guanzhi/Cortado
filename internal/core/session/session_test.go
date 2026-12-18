package session

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	core "gide/internal/editor-core"
	"gide/internal/lsp"
)

type recordedOp struct {
	kind     string
	path     string
	version  int32
	language string
}

type fakeServer struct {
	ops []recordedOp
}

func (f *fakeServer) DidOpen(_ context.Context, document lsp.Document) error {
	f.ops = append(f.ops, recordedOp{kind: "open", path: string(document.URI), version: document.Version, language: document.LanguageID})
	return nil
}

func (f *fakeServer) DidChangeContent(_ context.Context, uri protocol.DocumentURI, version int32, _ []lsp.ContentChange) error {
	f.ops = append(f.ops, recordedOp{kind: "change", path: string(uri), version: version})
	return nil
}

func (f *fakeServer) DidClose(_ context.Context, uri protocol.DocumentURI) error {
	f.ops = append(f.ops, recordedOp{kind: "close", path: string(uri)})
	return nil
}

// TestDocumentsOpenChangeReopen covers the whole state machine: first snapshot
// opens, an edit increments the version, an identical snapshot is a no-op, and
// switching files closes the old document before opening the new one.
//
// The expected URIs are computed with uri.File rather than written out, because
// uri.File calls filepath.Abs for a non-Windows-drive path: on Windows the input
// "/w/A.java" becomes "D:/w/A.java" and the URI is "file:///D:/w/A.java". A literal
// POSIX expectation therefore only passed on the host that wrote it.
func TestDocumentsOpenChangeReopen(t *testing.T) {
	server := &fakeServer{}
	documents := NewDocuments(server)
	ctx := context.Background()

	if err := documents.Ensure(ctx, "/w/A.java", "class A {}"); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if err := documents.Ensure(ctx, "/w/A.java", "class A { }"); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if err := documents.Ensure(ctx, "/w/A.java", "class A { }"); err != nil {
		t.Fatalf("Ensure (unchanged): %v", err)
	}
	if err := documents.Ensure(ctx, "/w/B.java", "class B {}"); err != nil {
		t.Fatalf("Ensure (switch): %v", err)
	}

	want := []recordedOp{
		{kind: "open", path: string(uri.File("/w/A.java")), version: 1, language: "java"},
		{kind: "change", path: string(uri.File("/w/A.java")), version: 2},
		{kind: "close", path: string(uri.File("/w/A.java"))},
		{kind: "open", path: string(uri.File("/w/B.java")), version: 1, language: "java"},
	}
	if len(server.ops) != len(want) {
		t.Fatalf("ops = %+v, want %+v", server.ops, want)
	}
	for index, expected := range want {
		if server.ops[index] != expected {
			t.Fatalf("ops[%d] = %+v, want %+v", index, server.ops[index], expected)
		}
	}
}

// TestDocumentsNilServerIsNoOp is the "Java off" path: no server, no panic.
func TestDocumentsNilServerIsNoOp(t *testing.T) {
	documents := NewDocuments(nil)
	if err := documents.Sync(context.Background(), "/w/A.java", "x"); err != nil {
		t.Fatalf("Sync with nil server: %v", err)
	}
}

// TestDocumentsEmptyPathClosesAndStops makes sure closing the editor (path
// becomes empty) closes the document server-side.
func TestDocumentsEmptyPathClosesAndStops(t *testing.T) {
	server := &fakeServer{}
	documents := NewDocuments(server)
	ctx := context.Background()
	if err := documents.Sync(ctx, "/w/A.java", "x"); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if err := documents.Sync(ctx, "", ""); err != nil {
		t.Fatalf("Sync (close): %v", err)
	}
	last := server.ops[len(server.ops)-1]
	if last.kind != "close" || last.path != string(uri.File("/w/A.java")) {
		t.Fatalf("last op = %+v, want close of A.java", last)
	}
}

// TestPositionAtMatchesUTF16 keeps the astral-plane behaviour ADR-0006 pins:
// the emoji occupies two UTF-16 units, so caret 3 is unit 3.
func TestPositionAtMatchesUTF16(t *testing.T) {
	position := PositionAt("a\U0001F600b", core.Position{Line: 1, Column: 3})
	if position.Line != 0 || position.Character != 3 {
		t.Fatalf("position = %+v, want line 0 character 3", position)
	}
}

// TestCharacterColumnRoundTrip is the inverse direction used for diagnostics.
func TestCharacterColumnRoundTrip(t *testing.T) {
	if got := CharacterColumn("a\U0001F600b", 0, 3); got != 2 {
		t.Fatalf("CharacterColumn = %d, want 2", got)
	}
	if got := UTF16Column("a\U0001F600b", 1, 3); got != 3 {
		t.Fatalf("UTF16Column = %d, want 3", got)
	}
}

// TestConvertDiagnosticsMapsSeverityAndColumns covers the translation the TUI
// and the GUI both rely on.
func TestConvertDiagnosticsMapsSeverityAndColumns(t *testing.T) {
	text := "line one\nvar x = 1;\n"
	got := ConvertDiagnostics([]protocol.Diagnostic{
		{Range: protocol.Range{Start: protocol.Position{Line: 1, Character: 4}}, Severity: protocol.DiagnosticSeverityError, Message: "bad"},
		{Range: protocol.Range{Start: protocol.Position{Line: 0, Character: 0}}, Severity: protocol.DiagnosticSeverityHint, Message: "meh"},
	}, text)
	if len(got) != 2 {
		t.Fatalf("diagnostics = %+v, want 2", got)
	}
	if got[0].Line != 2 || got[0].Column != 5 || got[0].Severity != core.SeverityError || got[0].Message != "bad" {
		t.Fatalf("first = %+v", got[0])
	}
	if got[1].Severity != core.SeverityWarning {
		t.Fatalf("hint severity = %v, want warning", got[1].Severity)
	}
}

// TestLanguageID covers the extension map; unknown extensions stay plaintext.
func TestLanguageID(t *testing.T) {
	cases := map[string]string{
		"/w/A.java":                 "java",
		"/w/application.yml":        "yaml",
		"/w/application.properties": "properties",
		"/w/pom.xml":                "xml",
		"/w/README.md":              "plaintext",
	}
	for path, want := range cases {
		if got := LanguageID(path); got != want {
			t.Fatalf("LanguageID(%q) = %q, want %q", path, got, want)
		}
	}
}

// TestCacheAcceptsOnlyNewBatches mirrors the poll loop: identical batches at the
// same revision must not trigger a repaint, a new revision must.
func TestCacheAcceptsOnlyNewBatches(t *testing.T) {
	var cache Cache
	batch := []protocol.Diagnostic{{Message: "boom"}}
	if !cache.Accept("/w/A.java", 1, batch) {
		t.Fatal("first batch was rejected")
	}
	if cache.Accept("/w/A.java", 1, batch) {
		t.Fatal("identical batch at the same revision was accepted")
	}
	if !cache.Accept("/w/A.java", 2, batch) {
		t.Fatal("same batch at a new revision was rejected")
	}
	path, stored := cache.Server()
	if path != "/w/A.java" || len(stored) != 1 {
		t.Fatalf("Server() = %q, %+v", path, stored)
	}
}

// TestCacheInvalidateDropsForeignBatch keeps a stale document from painting the
// active editor after a switch.
func TestCacheInvalidateDropsForeignBatch(t *testing.T) {
	var cache Cache
	cache.Accept("/w/A.java", 1, []protocol.Diagnostic{{Message: "boom"}})
	cache.Invalidate("/w/B.java", 2)
	if path, stored := cache.Server(); path != "" || stored != nil {
		t.Fatalf("Server() = %q, %+v, want empty", path, stored)
	}
	cache.Accept("/w/B.java", 3, []protocol.Diagnostic{{Message: "new"}})
	cache.Invalidate("/w/B.java", 4)
	if path, stored := cache.Server(); path != "/w/B.java" || len(stored) != 1 {
		t.Fatalf("same-document batch was dropped: %q, %+v", path, stored)
	}
	cache.Reset()
	if path, stored := cache.Server(); path != "" || stored != nil {
		t.Fatalf("Reset left %q, %+v", path, stored)
	}
}

// TestDocumentURIsAreAbsoluteAndSchemeQualified is the host-independent floor
// under the fixtures above. Computing the expectation with uri.File proves the
// *state machine*, not the conversion: if uri.File ever regressed (a wrong
// scheme, a relative path, a dropped root), every expectation would move with it
// and the tests would stay green. These assertions hold on every platform
// without hard-coding a drive letter.
func TestDocumentURIsAreAbsoluteAndSchemeQualified(t *testing.T) {
	absolute, err := filepath.Abs("/w/A.java")
	if err != nil {
		t.Skipf("no absolute path on this host: %v", err)
	}
	first := uri.File("/w/A.java")
	switch {
	case !strings.HasPrefix(string(first), "file://"):
		t.Fatalf("uri = %q, want a file:// scheme", first)
	case !strings.Contains(string(first), filepath.Base(absolute)):
		t.Fatalf("uri = %q lost the file name of %q", first, absolute)
	case strings.Contains(string(first), "%2F..%2F"), strings.Contains(string(first), ".."):
		t.Fatalf("uri = %q is not normalised", first)
	}
	// Two different files must not collapse onto one URI, and the same file must
	// be stable across calls (the state machine relies on that for didChange).
	other := uri.File("/w/B.java")
	if other == first {
		t.Fatal("two paths produced the same URI")
	}
	if uri.File("/w/A.java") != first {
		t.Fatal("uri.File is not deterministic")
	}
	// A Windows drive path must keep its drive: that is the case the fixtures
	// used to get wrong.
	if runtime.GOOS == "windows" {
		drive := uri.File(`C:\w\A.java`)
		if !strings.Contains(string(drive), "C:") {
			t.Fatalf("drive uri = %q, want it to keep the drive letter", drive)
		}
	}
}
