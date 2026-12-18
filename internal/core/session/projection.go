package session

import (
	"path/filepath"
	"strings"

	"go.lsp.dev/protocol"

	"gide/internal/viewmodel"
)

// ViewDiagnostics projects one language-server batch into the renderer-neutral
// form (ADR-0015 P2, G3). The original DiagnosticsUpdated payload stays as it is
// because the remote server serialises it on the wire; this is the read-side
// projection the GUI pulls through Host.Frame.
//
// text is the document the batch describes, used for the UTF-16 -> character
// column conversion. An empty text (a batch for a file that is not the active
// document) keeps every column at 1 rather than inventing an offset: the line is
// still correct, which is what a squiggle in the margin needs.
//
// Severity keeps all four LSP levels. editor-core's Diagnostic folds Information
// and Hint into Warning because the TUI never painted them; viewmodel.Severity
// has the room, so a GUI loses nothing.
func ViewDiagnostics(root string, uri protocol.DocumentURI, diagnostics []protocol.Diagnostic, text string) []viewmodel.Diagnostic {
	path := RelativePath(root, uri.Filename())
	result := make([]viewmodel.Diagnostic, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		result = append(result, viewmodel.Diagnostic{
			Path:     path,
			Line:     int(diagnostic.Range.Start.Line) + 1,
			Column:   CharacterColumn(text, int(diagnostic.Range.Start.Line), int(diagnostic.Range.Start.Character)) + 1,
			Severity: lspSeverity(diagnostic.Severity),
			Message:  diagnostic.Message,
		})
	}
	return result
}

// lspSeverity maps the protocol's severity numbering onto the contract's. The
// numbers happen to match today; spelling the mapping out is what keeps a future
// protocol change from silently re-labelling every error.
func lspSeverity(severity protocol.DiagnosticSeverity) viewmodel.Severity {
	switch severity {
	case protocol.DiagnosticSeverityError:
		return viewmodel.SeverityError
	case protocol.DiagnosticSeverityWarning:
		return viewmodel.SeverityWarning
	case protocol.DiagnosticSeverityInformation:
		return viewmodel.SeverityInformation
	case protocol.DiagnosticSeverityHint:
		return viewmodel.SeverityHint
	default:
		return viewmodel.SeverityUnknown
	}
}

// RelativePath turns an absolute document path into the project-relative slash
// path a tree row or a diagnostic carries. A path outside the root is kept (as a
// slash path) rather than forced into "../" form: a definition source in another
// module must still be identifiable.
func RelativePath(root, file string) string {
	file = filepath.Clean(file)
	if root == "" {
		return filepath.ToSlash(file)
	}
	relative, err := filepath.Rel(filepath.Clean(root), file)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(file)
	}
	return filepath.ToSlash(relative)
}
