package ui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"gide/internal/lsp"
	"gide/internal/ui/editor"
	"gide/internal/ui/modal"
)

const languageServerPollInterval = 200 * time.Millisecond

type LanguageServer interface {
	Activate(context.Context) error
	ActivationState() lsp.ActivationState
	ActivationError() error
	DidOpen(context.Context, lsp.Document) error
	DidChangeContent(context.Context, protocol.DocumentURI, int32, []lsp.ContentChange) error
	DidClose(context.Context, protocol.DocumentURI) error
	Completion(context.Context, protocol.DocumentURI, protocol.Position) (protocol.CompletionList, error)
	Definition(context.Context, protocol.DocumentURI, protocol.Position) ([]protocol.Location, error)
	WorkspaceSymbols(context.Context, string) ([]protocol.SymbolInformation, error)
	Diagnostics(protocol.DocumentURI) []protocol.Diagnostic
	Close(context.Context) error
}

type Option func(*IDE)

func WithLanguageServer(server LanguageServer) Option {
	return func(ide *IDE) { ide.languageServer = server }
}

// WithProjectRoot records the opened project directory for the Search
// Everywhere file index.
func WithProjectRoot(root string) Option {
	return func(ide *IDE) { ide.projectRoot = root }
}

func (a *IDE) activateLanguageServer(ctx context.Context) {
	err := a.languageServer.Activate(ctx)
	if err == nil && a.languageServer.ActivationState() == lsp.Failed {
		err = a.languageServer.ActivationError()
	}
	if err == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return
	}
	_ = a.terminal.queueUpdate(ctx, func() {
		a.applyLSPState(lsp.Failed)
		a.setNotice(err)
		if a.presenter.IsActive() {
			return
		}
		primitive, modalErr := modal.Error(ctx, "JDT-LS startup failed", err, a.presenter.Close)
		if modalErr != nil {
			return
		}
		_ = a.presenter.Show(ctx, primitive)
	})
}

func (a *IDE) pollLanguageServer(ctx context.Context) {
	ticker := time.NewTicker(languageServerPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state := a.languageServer.ActivationState()
			if state == lsp.Ready {
				if err := a.terminal.queueUpdate(ctx, func() { a.syncDocument(a.activeEditor) }); err != nil {
					return
				}
			}
			var path string
			var revision uint64
			if err := a.terminal.queueUpdate(ctx, func() {
				path = a.activeEditor.Path()
				revision = a.documentRevision
			}); err != nil {
				return
			}
			var diagnostics []protocol.Diagnostic
			if path != "" {
				diagnostics = a.languageServer.Diagnostics(protocol.DocumentURI(uri.File(path)))
			}
			_ = a.terminal.queueUpdate(ctx, func() {
				a.applyLSPState(state)
				if path == "" || path != a.activeEditor.Path() || revision != a.documentRevision {
					return
				}
				if path == a.serverDocumentPath && revision == a.serverRevision && reflect.DeepEqual(a.serverDiagnostics, diagnostics) {
					return
				}
				a.serverDocumentPath = path
				a.serverRevision = revision
				a.serverDiagnostics = diagnostics
				a.refreshEditorDiagnostics(path)
			})
		}
	}
}

func (a *IDE) applyLSPState(state lsp.ActivationState) {
	a.statusState.LSP = activationLabel(state)
	a.status.SetStatus(a.statusState)
}

func activationLabel(state lsp.ActivationState) string {
	switch state {
	case lsp.NotChecked:
		return "Not checked"
	case lsp.CheckingJava:
		return "Checking Java"
	case lsp.Starting:
		return "Starting"
	case lsp.Importing:
		return "Importing workspace"
	case lsp.ActivatingSpring:
		return "Activating Spring"
	case lsp.Ready:
		return "Ready"
	case lsp.Failed:
		return "Failed"
	default:
		return "Not checked"
	}
}

func convertDiagnostics(diagnostics []protocol.Diagnostic, text string) []editor.Diagnostic {
	result := make([]editor.Diagnostic, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		severity := editor.SeverityWarning
		switch diagnostic.Severity {
		case protocol.DiagnosticSeverityError:
			severity = editor.SeverityError
		case protocol.DiagnosticSeverityWarning, protocol.DiagnosticSeverityInformation, protocol.DiagnosticSeverityHint:
			severity = editor.SeverityWarning
		}
		result = append(result, editor.Diagnostic{
			Line:     int(diagnostic.Range.Start.Line) + 1,
			Column:   utf16ColumnToCharacter(text, int(diagnostic.Range.Start.Line), int(diagnostic.Range.Start.Character)) + 1,
			Severity: severity,
			Message:  diagnostic.Message,
		})
	}
	return result
}

func utf16ColumnToCharacter(text string, line, column int) int {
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
