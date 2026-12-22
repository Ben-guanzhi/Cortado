package session

import (
	"path/filepath"
	"testing"

	"go.lsp.dev/protocol"
)

// TestViewDiagnosticsProjectsSeveritiesAndPaths is the G3 P2 fixture: an LSP
// batch becomes renderer-neutral diagnostics without importing the UI.
func TestViewDiagnosticsProjectsSeveritiesAndPaths(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "src", "App.java")
	uri := protocol.DocumentURI("file:///" + filepath.ToSlash(file))
	batch := []protocol.Diagnostic{
		{Range: protocol.Range{Start: protocol.Position{Line: 0, Character: 0}}, Severity: protocol.DiagnosticSeverityError, Message: "boom"},
		{Range: protocol.Range{Start: protocol.Position{Line: 1, Character: 2}}, Severity: protocol.DiagnosticSeverityWarning, Message: "careful"},
		{Range: protocol.Range{Start: protocol.Position{Line: 2, Character: 0}}, Severity: protocol.DiagnosticSeverityInformation, Message: "info"},
		{Range: protocol.Range{Start: protocol.Position{Line: 3, Character: 0}}, Severity: protocol.DiagnosticSeverityHint, Message: "hint"},
		{Range: protocol.Range{Start: protocol.Position{Line: 4, Character: 0}}, Message: "unspecified"},
	}
	text := "line0\n\tline1\nline2\nline3\nline4\n"
	got := ViewDiagnostics(root, uri, batch, text)
	if len(got) != len(batch) {
		t.Fatalf("projected %d diagnostics, want %d", len(got), len(batch))
	}
	wantSeverities := []string{"error", "warning", "info", "hint", "unknown"}
	wantPath := filepath.ToSlash(filepath.Join("src", "App.java"))
	for index, diagnostic := range got {
		if diagnostic.Path != wantPath {
			t.Fatalf("diagnostic %d path = %q, want %q", index, diagnostic.Path, wantPath)
		}
		if diagnostic.Line != index+1 {
			t.Fatalf("diagnostic %d line = %d, want %d", index, diagnostic.Line, index+1)
		}
		if diagnostic.Severity.String() != wantSeverities[index] {
			t.Fatalf("diagnostic %d severity = %s, want %s", index, diagnostic.Severity, wantSeverities[index])
		}
	}
	// UTF-16 column 2 in "\tline1" is the third character, 1-based 3.
	if got[1].Column != 3 {
		t.Fatalf("warning column = %d, want 3", got[1].Column)
	}
}

// TestViewDiagnosticsHandlesUnknownPath keeps a definition source outside the
// project identifiable instead of dropping or mangling it.
func TestViewDiagnosticsHandlesUnknownPath(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "Lib.java")
	got := ViewDiagnostics(root, protocol.DocumentURI("file:///"+filepath.ToSlash(outside)), []protocol.Diagnostic{
		{Range: protocol.Range{Start: protocol.Position{Line: 2}}, Severity: protocol.DiagnosticSeverityError},
	}, "")
	if len(got) != 1 || got[0].Path != filepath.ToSlash(outside) {
		t.Fatalf("outside-root diagnostic = %+v", got)
	}
	// No text for that file: the line survives, the column stays at 1.
	if got[0].Line != 3 || got[0].Column != 1 {
		t.Fatalf("outside-root position = %d:%d", got[0].Line, got[0].Column)
	}
}
