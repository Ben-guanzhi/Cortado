package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"gide/internal/core/session"
	"gide/internal/event"
	"gide/internal/lsp"
	editorui "gide/internal/ui/editor"
)

func TestLanguageServerFailureUpdatesStatusAndShowsDetails(t *testing.T) {
	bus := event.New(8)
	defer bus.Close(context.Background())
	application, screen := simulationIDEApplication(t)
	var server *fakeLanguageServer
	server = &fakeLanguageServer{activate: func(context.Context) error {
		server.setState(lsp.CheckingJava)
		return errors.New("Java 21 or newer is required; detected Java 17")
	}}
	ide := newIDE("spring-app", bus, application, WithLanguageServer(server))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)

	waitForState(t, ide, func() bool { return ide.presenter.IsActive() })
	// G8c (ADR-0018): the fine display spelling is LSPLabel; LSP is the coarse
	// phase (Failed here).
	if ide.statusState.LSPLabel != "Failed" || ide.statusState.Message == "" {
		t.Fatalf("status = %#v", ide.statusState)
	}
	screen.InjectKey(tcell.KeyEscape, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return !ide.presenter.IsActive() })
	cancel()
	if err := receiveResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestLanguageServerPollsActivationAndDiagnostics(t *testing.T) {
	bus := event.New(8)
	defer bus.Close(context.Background())
	application, _ := simulationIDEApplication(t)
	release := make(chan struct{})
	var server *fakeLanguageServer
	server = &fakeLanguageServer{diagnosticCalls: make(chan struct{}, 32), activate: func(ctx context.Context) error {
		server.setState(lsp.Importing)
		select {
		case <-release:
			server.setState(lsp.Ready)
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	ide := newIDE("spring-app", bus, application, WithLanguageServer(server))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	waitForState(t, ide, func() bool { return ide.statusState.LSPLabel == "Importing workspace" })

	path := filepath.Join(t.TempDir(), "Demo.java")
	if err := os.WriteFile(path, []byte("class Demo {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opened := false
	if err := ide.terminal.queueUpdate(ctx, func() {
		opened = ide.activeEditor.Open(ctx, path) == nil
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return opened })
	server.setDiagnostics(protocol.DocumentURI(uri.File(path)), []protocol.Diagnostic{{
		Range:    protocol.Range{Start: protocol.Position{Line: 0, Character: 2}},
		Severity: protocol.DiagnosticSeverityError,
		Message:  "unexpected token",
	}})
	waitForState(t, ide, func() bool { return ide.statusState.Message == "unexpected token" })
	for len(server.diagnosticCalls) > 0 {
		<-server.diagnosticCalls
	}
	edited := false
	if err := ide.terminal.queueUpdate(ctx, func() {
		edited = ide.activeEditor.Find("Demo", true) && ide.activeEditor.ReplaceCurrent("Demo", "Changed", true)
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return edited })
	for range 2 {
		select {
		case <-server.diagnosticCalls:
		case <-time.After(2 * time.Second):
			t.Fatal("diagnostic cache was not polled after editing")
		}
	}
	waitForState(t, ide, func() bool { return ide.statusState.Message == "" })
	server.setDiagnostics(protocol.DocumentURI(uri.File(path)), []protocol.Diagnostic{{
		Range:    protocol.Range{Start: protocol.Position{Line: 0, Character: 2}},
		Severity: protocol.DiagnosticSeverityError,
		Message:  "updated diagnostic",
	}})
	waitForState(t, ide, func() bool { return ide.statusState.Message == "updated diagnostic" })

	close(release)
	waitForState(t, ide, func() bool { return ide.statusState.LSPLabel == "Ready" })
	cancel()
	if err := receiveResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestLanguageServerActivationStopsWithUI(t *testing.T) {
	bus := event.New(8)
	defer bus.Close(context.Background())
	application, _ := simulationIDEApplication(t)
	server := &fakeLanguageServer{activate: func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	ide := newIDE("spring-app", bus, application, WithLanguageServer(server))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	cancel()
	if err := receiveResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestActivationLabelsCoverStartupStates(t *testing.T) {
	tests := map[lsp.ActivationState]string{
		lsp.NotChecked:       "Not checked",
		lsp.CheckingJava:     "Checking Java",
		lsp.Starting:         "Starting",
		lsp.Importing:        "Importing workspace",
		lsp.ActivatingSpring: "Activating Spring",
		lsp.Ready:            "Ready",
		lsp.Failed:           "Failed",
	}
	for state, want := range tests {
		if got := activationLabel(state); got != want {
			t.Errorf("activationLabel(%d) = %q, want %q", state, got, want)
		}
	}
}

func TestConvertDiagnosticsUsesUTF16Columns(t *testing.T) {
	got := convertDiagnostics([]protocol.Diagnostic{
		{Range: protocol.Range{Start: protocol.Position{Line: 1, Character: 3}}, Severity: protocol.DiagnosticSeverityError, Message: "error"},
		{Range: protocol.Range{Start: protocol.Position{Line: 0, Character: 1}}, Severity: protocol.DiagnosticSeverityHint, Message: "hint"},
	}, "a😀b\nxy")
	if len(got) != 2 || got[0].Line != 2 || got[0].Column != 3 || got[0].Severity != editorui.SeverityError {
		t.Fatalf("diagnostics = %#v", got)
	}
	if got[1].Column != 2 || got[1].Severity != editorui.SeverityWarning {
		t.Fatalf("hint = %#v", got[1])
	}
}

type fakeLanguageServer struct {
	mu              sync.Mutex
	state           lsp.ActivationState
	err             error
	diagnostics     map[protocol.DocumentURI][]protocol.Diagnostic
	diagnosticCalls chan struct{}
	activate        func(context.Context) error
	documents       map[protocol.DocumentURI]lsp.Document
	opened          chan lsp.Document
	changed         chan lsp.ContentChange
	completion      func(context.Context, protocol.DocumentURI, protocol.Position) (protocol.CompletionList, error)
	definition      func(context.Context, protocol.DocumentURI, protocol.Position) ([]protocol.Location, error)
}

func (s *fakeLanguageServer) Activate(ctx context.Context) error {
	if s.activate != nil {
		return s.activate(ctx)
	}
	return nil
}

func (s *fakeLanguageServer) ActivationState() lsp.ActivationState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *fakeLanguageServer) ActivationError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *fakeLanguageServer) DidOpen(ctx context.Context, document lsp.Document) error {
	s.mu.Lock()
	if s.documents == nil {
		s.documents = make(map[protocol.DocumentURI]lsp.Document)
	}
	s.documents[document.URI] = document
	s.mu.Unlock()
	if s.opened != nil {
		s.opened <- document
	}
	return ctx.Err()
}

func (s *fakeLanguageServer) DidChangeContent(ctx context.Context, documentURI protocol.DocumentURI, version int32, changes []lsp.ContentChange) error {
	s.mu.Lock()
	document, ok := s.documents[documentURI]
	if !ok {
		s.mu.Unlock()
		return lsp.ErrDocumentNotOpen
	}
	for _, change := range changes {
		if change.Range == nil {
			document.Text = change.Text
		}
	}
	document.Version = version
	s.documents[documentURI] = document
	s.mu.Unlock()
	if s.changed != nil && len(changes) == 1 {
		s.changed <- changes[0]
	}
	return ctx.Err()
}

func (s *fakeLanguageServer) DidClose(ctx context.Context, documentURI protocol.DocumentURI) error {
	s.mu.Lock()
	delete(s.documents, documentURI)
	s.mu.Unlock()
	return ctx.Err()
}

func (s *fakeLanguageServer) Completion(ctx context.Context, documentURI protocol.DocumentURI, position protocol.Position) (protocol.CompletionList, error) {
	if s.completion != nil {
		return s.completion(ctx, documentURI, position)
	}
	return protocol.CompletionList{Items: []protocol.CompletionItem{{Label: "demo"}}}, nil
}

func (s *fakeLanguageServer) Definition(ctx context.Context, documentURI protocol.DocumentURI, position protocol.Position) ([]protocol.Location, error) {
	if s.definition != nil {
		return s.definition(ctx, documentURI, position)
	}
	return []protocol.Location{{URI: documentURI, Range: protocol.Range{Start: position}}}, nil
}

func (s *fakeLanguageServer) WorkspaceSymbols(context.Context, string) ([]protocol.SymbolInformation, error) {
	return nil, nil
}

func (s *fakeLanguageServer) Diagnostics(document protocol.DocumentURI) []protocol.Diagnostic {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := append([]protocol.Diagnostic(nil), s.diagnostics[document]...)
	if s.diagnosticCalls != nil {
		select {
		case s.diagnosticCalls <- struct{}{}:
		default:
		}
	}
	return result
}

func (s *fakeLanguageServer) Close(context.Context) error { return nil }

func (s *fakeLanguageServer) setState(state lsp.ActivationState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = state
}

func (s *fakeLanguageServer) setDiagnostics(document protocol.DocumentURI, diagnostics []protocol.Diagnostic) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.diagnostics == nil {
		s.diagnostics = make(map[protocol.DocumentURI][]protocol.Diagnostic)
	}
	s.diagnostics[document] = diagnostics
}

var _ LanguageServer = (*fakeLanguageServer)(nil)

func TestLanguageServerPollIntervalIsBounded(t *testing.T) {
	// The interval belongs to the core now (ADR-0014 stage 2.3): both adapters
	// sample at the same rate, so "which one is right" has no answer.
	if session.PollInterval <= 0 || session.PollInterval > time.Second {
		t.Fatalf("poll interval = %v", session.PollInterval)
	}
}
