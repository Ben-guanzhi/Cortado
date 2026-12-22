package session

import (
	core "gide/internal/editor-core"
)

// MergeDiagnostics combines the two diagnostic sources a buffer can have — the
// compiler's and the language server's — into the one list a gutter paints
// (ADR-0014 stage 2.3).
//
// Duplicates are dropped because both sources report the same syntax error in
// the same place, and a gutter with two identical squiggles reads as a bug.
// Equality is by value: Diagnostic has no identity, so two structurally equal
// entries are the same complaint.
//
// Order is preserved (first seen wins), which keeps build diagnostics ahead of
// server ones when a caller passes them in that order.
func MergeDiagnostics(diagnostics []core.Diagnostic) []core.Diagnostic {
	result := make([]core.Diagnostic, 0, len(diagnostics))
	seen := make(map[core.Diagnostic]struct{}, len(diagnostics))
	for _, diagnostic := range diagnostics {
		if _, ok := seen[diagnostic]; ok {
			continue
		}
		seen[diagnostic] = struct{}{}
		result = append(result, diagnostic)
	}
	return result
}
