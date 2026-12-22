package session

import (
	"path/filepath"
	"strings"

	"go.lsp.dev/protocol"

	core "gide/internal/editor-core"
)

// LanguageID maps a file extension to the LSP language id. Unknown files fall
// back to plaintext so the server still gets a well-formed document.
func LanguageID(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".java":
		return "java"
	case ".yaml", ".yml":
		return "yaml"
	case ".properties":
		return "properties"
	case ".xml":
		return "xml"
	default:
		return "plaintext"
	}
}

// PositionAt converts a 1-based editor caret into the 0-based UTF-16 position
// the protocol expects (ADR-0006: 0-based lines, UTF-16 columns on the wire).
func PositionAt(text string, position core.Position) protocol.Position {
	return protocol.Position{
		Line:      uint32(max(position.Line-1, 0)),
		Character: uint32(UTF16Column(text, position.Line, position.Column)),
	}
}

// UTF16Column converts a 1-based character column into UTF-16 code units.
// Astral characters (emoji, rare CJK) count as two units, matching what the
// language server sees.
func UTF16Column(text string, line, column int) int {
	if line < 1 || column < 1 {
		return 0
	}
	lines := strings.Split(text, "\n")
	if line > len(lines) {
		return 0
	}
	units := 0
	for index, value := range []rune(lines[line-1]) {
		if index == column-1 {
			return units
		}
		if value > 0xffff {
			units += 2
		} else {
			units++
		}
	}
	return units
}

// CharacterColumn converts a 0-based UTF-16 column back into a 0-based
// character index, so a server range lines up with the editor's rune columns.
func CharacterColumn(text string, line, column int) int {
	if line < 0 || column < 0 {
		return 0
	}
	lines := strings.Split(text, "\n")
	if line >= len(lines) {
		return 0
	}
	units := 0
	character := 0
	for _, value := range lines[line] {
		if units >= column {
			break
		}
		units++
		if value > 0xffff {
			units++
		}
		character++
	}
	return character
}

// ConvertDiagnostics maps protocol diagnostics onto editor-core diagnostics
// (1-based line and character column), so both adapters can render them.
func ConvertDiagnostics(diagnostics []protocol.Diagnostic, text string) []core.Diagnostic {
	result := make([]core.Diagnostic, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		severity := core.SeverityWarning
		switch diagnostic.Severity {
		case protocol.DiagnosticSeverityError:
			severity = core.SeverityError
		case protocol.DiagnosticSeverityWarning, protocol.DiagnosticSeverityInformation, protocol.DiagnosticSeverityHint:
			severity = core.SeverityWarning
		}
		result = append(result, core.Diagnostic{
			Line:     int(diagnostic.Range.Start.Line) + 1,
			Column:   CharacterColumn(text, int(diagnostic.Range.Start.Line), int(diagnostic.Range.Start.Character)) + 1,
			Severity: severity,
			Message:  diagnostic.Message,
		})
	}
	return result
}
