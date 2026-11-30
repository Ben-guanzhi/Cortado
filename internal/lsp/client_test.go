package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"gide/internal/event"
)

type mockRecord struct {
	method string
	params json.RawMessage
}

type mockServer struct {
	conn           jsonrpc2.Conn
	ctx            context.Context
	cancel         context.CancelFunc
	records        chan mockRecord
	completionGate <-chan struct{}
	shutdownGate   <-chan struct{}
	process        *mockProcess
}

type mockProcess struct {
	conn      Transport
	done      chan struct{}
	killed    chan struct{}
	once      sync.Once
	exitOnce  sync.Once
	wasKilled atomic.Bool
}

func (p *mockProcess) Transport() Transport {
	return p.conn
}

func (p *mockProcess) Wait() error {
	select {
	case <-p.done:
	case <-p.killed:
	}
	return errors.New("mock language server exited")
}

func (p *mockProcess) Kill() error {
	p.once.Do(func() {
		p.wasKilled.Store(true)
		close(p.killed)
		_ = p.conn.Close()
	})
	return nil
}

func (p *mockProcess) exit() {
	p.exitOnce.Do(func() { close(p.done) })
}

func newMockProcess(t *testing.T, completionGate <-chan struct{}) (*mockProcess, *mockServer) {
	t.Helper()
	return newMockProcessWithGates(t, completionGate, nil)
}

func newMockProcessWithGates(t *testing.T, completionGate, shutdownGate <-chan struct{}) (*mockProcess, *mockServer) {
	t.Helper()
	clientSide, serverSide := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	server := &mockServer{
		conn:           jsonrpc2.NewConn(jsonrpc2.NewStream(serverSide)),
		ctx:            ctx,
		cancel:         cancel,
		records:        make(chan mockRecord, 64),
		completionGate: completionGate,
		shutdownGate:   shutdownGate,
	}
	server.conn.Go(ctx, func(ctx context.Context, reply jsonrpc2.Replier, request jsonrpc2.Request) error {
		_ = server.handle(ctx, reply, request)
		return nil
	})
	process := &mockProcess{
		conn:   jsonrpc2.NewConn(jsonrpc2.NewStream(clientSide)),
		done:   make(chan struct{}),
		killed: make(chan struct{}),
	}
	server.process = process
	t.Cleanup(func() {
		cancel()
		_ = process.conn.Close()
		_ = server.conn.Close()
	})
	return process, server
}

func newMockClient(t *testing.T) (Client, *mockServer) {
	t.Helper()
	process, server := newMockProcess(t, nil)
	client := NewClient(
		WithProcessStarter(func(context.Context, CommandConfig) (Process, error) { return process, nil }),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	t.Cleanup(func() { _ = client.Close(context.Background()) })
	return client, server
}

func (s *mockServer) handle(ctx context.Context, reply jsonrpc2.Replier, request jsonrpc2.Request) error {
	s.records <- mockRecord{method: request.Method(), params: append(json.RawMessage(nil), request.Params()...)}
	switch request.Method() {
	case protocol.MethodInitialize:
		return reply(ctx, protocol.InitializeResult{}, nil)
	case protocol.MethodTextDocumentCompletion:
		if s.completionGate != nil {
			select {
			case <-s.completionGate:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return reply(ctx, protocol.CompletionList{Items: []protocol.CompletionItem{{Label: "mockCompletion"}}}, nil)
	case protocol.MethodWorkspaceSymbol:
		var params protocol.WorkspaceSymbolParams
		if err := json.Unmarshal(request.Params(), &params); err != nil {
			return reply(ctx, nil, err)
		}
		return reply(ctx, []protocol.SymbolInformation{{Name: "com.example.App", Kind: protocol.SymbolKindClass, Location: protocol.Location{URI: protocol.DocumentURI("file:///workspace/App.java")}}}, nil)
	case protocol.MethodTextDocumentDefinition:
		var params protocol.DefinitionParams
		if err := json.Unmarshal(request.Params(), &params); err != nil {
			return reply(ctx, nil, err)
		}
		return reply(ctx, []protocol.Location{{URI: params.TextDocument.URI, Range: protocol.Range{}}}, nil)
	case protocol.MethodShutdown:
		if s.shutdownGate != nil {
			select {
			case <-s.shutdownGate:
				s.cancel()
				return nil
			case <-ctx.Done():
				return nil
			}
		}
		return reply(ctx, nil, nil)
	case protocol.MethodExit:
		err := reply(ctx, nil, nil)
		s.process.exit()
		_ = s.conn.Close()
		return err
	default:
		return reply(ctx, nil, nil)
	}
}

func TestClientWorkspaceSymbols(t *testing.T) {
	client, server := newMockClient(t)
	if err := client.Start(context.Background(), CommandConfig{Command: "mock"}); err != nil {
		t.Fatal(err)
	}
	params, err := InitializeParamsForRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Initialize(context.Background(), params); err != nil {
		t.Fatal(err)
	}
	symbols, err := client.WorkspaceSymbols(context.Background(), "@SpringBootApplication")
	if err != nil || len(symbols) != 1 || symbols[0].Name != "com.example.App" {
		t.Fatalf("symbols = %#v, %v", symbols, err)
	}
	record := waitForRecord(t, server, protocol.MethodWorkspaceSymbol)
	var request protocol.WorkspaceSymbolParams
	if err := json.Unmarshal(record.params, &request); err != nil {
		t.Fatal(err)
	}
	if request.Query != "@SpringBootApplication" {
		t.Fatalf("query = %q", request.Query)
	}
}

func TestClientProtocolDiagnosticsAndShutdown(t *testing.T) {
	bus := event.New(16)
	defer bus.Close(context.Background())
	diagnostics, err := bus.Subscribe(context.Background(), event.DiagnosticsUpdated)
	if err != nil {
		t.Fatal(err)
	}
	defer diagnostics.Unsubscribe()
	process, server := newMockProcess(t, nil)
	client := NewClient(
		WithBus(bus),
		WithProcessStarter(func(context.Context, CommandConfig) (Process, error) { return process, nil }),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	defer client.Close(context.Background())
	root := t.TempDir()
	params, err := InitializeParamsForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Start(context.Background(), CommandConfig{Command: "mock"}); err != nil {
		t.Fatal(err)
	}
	if err := client.Initialize(context.Background(), params); err != nil {
		t.Fatal(err)
	}
	initializeRecord := waitForRecord(t, server, protocol.MethodInitialize)
	var received protocol.InitializeParams
	if err := json.Unmarshal(initializeRecord.params, &received); err != nil {
		t.Fatal(err)
	}
	if received.RootURI != protocol.DocumentURI(uri.File(root)) {
		t.Fatalf("root URI = %q", received.RootURI)
	}
	capabilities := received.Capabilities.TextDocument
	if received.Capabilities.Workspace == nil || received.Capabilities.Workspace.Symbol == nil {
		t.Fatalf("workspace symbol capability = %#v", received.Capabilities.Workspace)
	}
	if capabilities == nil || capabilities.Completion == nil || capabilities.Definition == nil || capabilities.PublishDiagnostics == nil {
		t.Fatalf("client capabilities = %#v", received.Capabilities)
	}
	waitForRecord(t, server, protocol.MethodInitialized)

	documentURI := protocol.DocumentURI(uri.File(filepath.Join(root, "Demo.java")))
	document := Document{URI: documentURI, LanguageID: "java", Version: 1, Text: "class Demo {}\n"}
	if err := client.DidOpen(context.Background(), document); err != nil {
		t.Fatal(err)
	}
	openRecord := waitForRecord(t, server, protocol.MethodTextDocumentDidOpen)
	var opened protocol.DidOpenTextDocumentParams
	if err := json.Unmarshal(openRecord.params, &opened); err != nil {
		t.Fatal(err)
	}
	if opened.TextDocument.URI != documentURI || opened.TextDocument.Text != document.Text {
		t.Fatalf("didOpen = %#v", opened)
	}
	if err := client.DidOpen(context.Background(), document); !errors.Is(err, ErrDocumentIsOpen) {
		t.Fatalf("duplicate didOpen error = %v", err)
	}

	fullChange := protocol.DidChangeTextDocumentParams{
		TextDocument: protocol.VersionedTextDocumentIdentifier{
			TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: documentURI},
			Version:                2,
		},
		ContentChanges: []protocol.TextDocumentContentChangeEvent{{Text: "a😀b\n"}},
	}
	if err := client.DidChange(context.Background(), fullChange); err != nil {
		t.Fatal(err)
	}
	fullRecord := waitForRecord(t, server, protocol.MethodTextDocumentDidChange)
	var fullWire struct {
		ContentChanges []map[string]json.RawMessage `json:"contentChanges"`
	}
	if err := json.Unmarshal(fullRecord.params, &fullWire); err != nil {
		t.Fatal(err)
	}
	if len(fullWire.ContentChanges) != 1 {
		t.Fatalf("full change wire events = %#v", fullWire.ContentChanges)
	}
	if _, hasRange := fullWire.ContentChanges[0]["range"]; hasRange {
		t.Fatalf("full change unexpectedly included a range: %s", fullRecord.params)
	}
	incrementalChange := protocol.DidChangeTextDocumentParams{
		TextDocument: protocol.VersionedTextDocumentIdentifier{
			TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: documentURI},
			Version:                3,
		},
		ContentChanges: []protocol.TextDocumentContentChangeEvent{{
			Range: protocol.Range{
				Start: protocol.Position{Character: 3},
				End:   protocol.Position{Character: 4},
			},
			RangeLength: 1,
			Text:        "B",
		}},
	}
	if err := client.DidChange(context.Background(), incrementalChange); err != nil {
		t.Fatal(err)
	}
	waitForRecord(t, server, protocol.MethodTextDocumentDidChange)

	completion, err := client.Completion(context.Background(), documentURI, protocol.Position{Line: 0, Character: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(completion.Items) != 1 || completion.Items[0].Label != "mockCompletion" {
		t.Fatalf("completion = %#v", completion)
	}
	waitForRecord(t, server, protocol.MethodTextDocumentCompletion)
	locations, err := client.Definition(context.Background(), documentURI, protocol.Position{})
	if err != nil {
		t.Fatal(err)
	}
	if len(locations) != 1 || locations[0].URI != documentURI {
		t.Fatalf("definitions = %#v", locations)
	}
	waitForRecord(t, server, protocol.MethodTextDocumentDefinition)

	published := protocol.PublishDiagnosticsParams{
		URI:     documentURI,
		Version: 3,
		Diagnostics: []protocol.Diagnostic{{
			Range:    protocol.Range{Start: protocol.Position{Line: 0, Character: 1}},
			Severity: protocol.DiagnosticSeverityWarning,
			Message:  "unused value",
			Data:     map[string]interface{}{"nested": []interface{}{"original"}},
		}},
	}
	if err := server.conn.Notify(context.Background(), protocol.MethodTextDocumentPublishDiagnostics, published); err != nil {
		t.Fatal(err)
	}
	select {
	case notification := <-diagnostics.Events:
		update, ok := notification.Payload.(DiagnosticsUpdate)
		if !ok || update.URI != documentURI || len(update.Diagnostics) != 1 {
			t.Fatalf("diagnostics event = %#v", notification.Payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("DiagnosticsUpdated event was not published")
	}
	cached := client.Diagnostics(documentURI)
	if len(cached) != 1 || cached[0].Message != "unused value" {
		t.Fatalf("cached diagnostics = %#v", cached)
	}
	cached[0].Data.(map[string]interface{})["nested"].([]interface{})[0] = "mutated"
	if got := client.Diagnostics(documentURI)[0].Data.(map[string]interface{})["nested"].([]interface{})[0]; got != "original" {
		t.Fatalf("diagnostic cache was mutated: %v", got)
	}
	stale := published
	stale.Version = 2
	stale.Diagnostics = []protocol.Diagnostic{{Message: "stale diagnostic"}}
	if err := server.conn.Notify(context.Background(), protocol.MethodTextDocumentPublishDiagnostics, stale); err != nil {
		t.Fatal(err)
	}
	published.Diagnostics[0].Message = "fresh diagnostic"
	if err := server.conn.Notify(context.Background(), protocol.MethodTextDocumentPublishDiagnostics, published); err != nil {
		t.Fatal(err)
	}
	select {
	case notification := <-diagnostics.Events:
		update := notification.Payload.(DiagnosticsUpdate)
		if len(update.Diagnostics) != 1 || update.Diagnostics[0].Message != "fresh diagnostic" {
			t.Fatalf("fresh diagnostics event = %#v", update)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fresh DiagnosticsUpdated event was not published")
	}

	if err := client.DidClose(context.Background(), documentURI); err != nil {
		t.Fatal(err)
	}
	waitForRecord(t, server, protocol.MethodTextDocumentDidClose)
	if got := client.Diagnostics(documentURI); len(got) != 0 {
		t.Fatalf("closed document diagnostics = %#v", got)
	}
	late := published
	late.Diagnostics = []protocol.Diagnostic{{Message: "late diagnostic"}}
	if err := server.conn.Notify(context.Background(), protocol.MethodTextDocumentPublishDiagnostics, late); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Definition(context.Background(), documentURI, protocol.Position{}); err != nil {
		t.Fatal(err)
	}
	waitForRecord(t, server, protocol.MethodTextDocumentDefinition)
	if got := client.Diagnostics(documentURI); len(got) != 0 {
		t.Fatalf("late diagnostics reopened the cache = %#v", got)
	}
	if err := client.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitForRecord(t, server, protocol.MethodShutdown)
	waitForRecord(t, server, protocol.MethodExit)
	if err := client.Shutdown(context.Background()); err != nil {
		t.Fatalf("second shutdown error = %v", err)
	}
	if state := client.State(); state != Stopped {
		t.Fatalf("state = %v, want stopped", state)
	}
	if process.wasKilled.Load() {
		t.Fatal("graceful shutdown killed the language server process")
	}
}

func TestClientDidChangeContentPreservesZeroRange(t *testing.T) {
	process, server := newMockProcess(t, nil)
	lspClient := NewClient(
		WithProcessStarter(func(context.Context, CommandConfig) (Process, error) { return process, nil }),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	defer lspClient.Close(context.Background())
	if err := lspClient.Start(context.Background(), CommandConfig{Command: "mock"}); err != nil {
		t.Fatal(err)
	}
	document := Document{URI: "file:///Demo.java", LanguageID: "java", Version: 1, Text: "ab"}
	if err := lspClient.DidOpen(context.Background(), document); err != nil {
		t.Fatal(err)
	}
	waitForRecord(t, server, protocol.MethodTextDocumentDidOpen)
	zero := protocol.Range{}
	if err := lspClient.DidChangeContent(context.Background(), document.URI, 2, []ContentChange{{
		Range: &zero,
		Text:  "X",
	}}); err != nil {
		t.Fatal(err)
	}
	record := waitForRecord(t, server, protocol.MethodTextDocumentDidChange)
	var wire struct {
		ContentChanges []struct {
			Range *protocol.Range `json:"range"`
		} `json:"contentChanges"`
	}
	if err := json.Unmarshal(record.params, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.ContentChanges) != 1 || wire.ContentChanges[0].Range == nil || *wire.ContentChanges[0].Range != zero {
		t.Fatalf("zero range was not preserved: %s", record.params)
	}
	concrete := lspClient.(*client)
	concrete.documentMu.Lock()
	text := concrete.documents[document.URI].Text
	concrete.documentMu.Unlock()
	if text != "Xab" {
		t.Fatalf("local document text = %q, want Xab", text)
	}
}

func TestClientCloseCancelsPendingShutdown(t *testing.T) {
	gate := make(chan struct{})
	process, server := newMockProcessWithGates(t, nil, gate)
	client := NewClient(
		WithProcessStarter(func(context.Context, CommandConfig) (Process, error) { return process, nil }),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	if err := client.Start(context.Background(), CommandConfig{Command: "mock"}); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- client.Shutdown(context.Background()) }()
	waitForRecord(t, server, protocol.MethodShutdown)
	if err := client.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancelled shutdown returned no error")
		}
		if again := client.Shutdown(context.Background()); again == nil || again.Error() != err.Error() {
			t.Fatalf("repeated shutdown = %v, first shutdown = %v", again, err)
		}
	case <-time.After(time.Second):
		t.Fatal("close did not cancel the pending shutdown")
	}
	if state := client.State(); state != Stopped {
		t.Fatalf("state = %v, want stopped", state)
	}
	close(gate)
}

func TestClientConnectionCloseCancelsPendingCall(t *testing.T) {
	gate := make(chan struct{})
	process, server := newMockProcess(t, gate)
	client := NewClient(
		WithProcessStarter(func(context.Context, CommandConfig) (Process, error) { return process, nil }),
		WithReconnect(0, time.Millisecond),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	defer client.Close(context.Background())
	if err := client.Start(context.Background(), CommandConfig{Command: "mock"}); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := client.Completion(context.Background(), "file:///Demo.java", protocol.Position{})
		result <- err
	}()
	waitForRecord(t, server, protocol.MethodTextDocumentCompletion)
	_ = process.conn.Close()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("completion succeeded after its connection closed")
		}
	case <-time.After(time.Second):
		t.Fatal("connection close did not cancel the pending completion")
	}
	close(gate)
}

func TestClientQueuedCallHonorsContextDeadline(t *testing.T) {
	gate := make(chan struct{})
	process, server := newMockProcess(t, gate)
	client := NewClient(
		WithProcessStarter(func(context.Context, CommandConfig) (Process, error) { return process, nil }),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	defer client.Close(context.Background())
	if err := client.Start(context.Background(), CommandConfig{Command: "mock"}); err != nil {
		t.Fatal(err)
	}
	firstResult := make(chan error, 1)
	go func() {
		_, err := client.Completion(context.Background(), "file:///Demo.java", protocol.Position{})
		firstResult <- err
	}()
	waitForRecord(t, server, protocol.MethodTextDocumentCompletion)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := client.Completion(ctx, "file:///Demo.java", protocol.Position{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued completion error = %v", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("queued completion waited %v", elapsed)
	}
	close(gate)
	if err := <-firstResult; err != nil {
		t.Fatalf("first completion error = %v", err)
	}
}

func TestClientCompletionTimeoutReturnsEmptyResult(t *testing.T) {
	gate := make(chan struct{})
	process, _ := newMockProcess(t, gate)
	client := NewClient(
		WithProcessStarter(func(context.Context, CommandConfig) (Process, error) { return process, nil }),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	defer client.Close(context.Background())
	if err := client.Start(context.Background(), CommandConfig{Command: "mock"}); err != nil {
		t.Fatal(err)
	}
	completion, err := client.Completion(context.Background(), "file:///Demo.java", protocol.Position{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("completion error = %v", err)
	}
	if len(completion.Items) != 0 {
		t.Fatalf("timed out completion = %#v", completion)
	}
	close(gate)
}

func TestClientReconnectStopsAfterConfiguredAttempts(t *testing.T) {
	bus := event.New(64)
	defer bus.Close(context.Background())
	states, err := bus.Subscribe(context.Background(), event.LSPStateChanged)
	if err != nil {
		t.Fatal(err)
	}
	defer states.Unsubscribe()
	var starts atomic.Int32
	process, _ := newMockProcess(t, nil)
	client := NewClient(
		WithBus(bus),
		WithProcessStarter(func(context.Context, CommandConfig) (Process, error) {
			if starts.Add(1) == 1 {
				return process, nil
			}
			return nil, errors.New("mock reconnect failed")
		}),
		WithReconnect(2, time.Millisecond),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	defer client.Close(context.Background())
	if err := client.Start(context.Background(), CommandConfig{Command: "mock"}); err != nil {
		t.Fatal(err)
	}
	_ = process.conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for client.State() != ConnectionFailed && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if state := client.State(); state != ConnectionFailed {
		t.Fatalf("state = %v, want failed", state)
	}
	if got := starts.Load(); got != 3 {
		t.Fatalf("process starts = %d, want initial start plus 2 reconnects", got)
	}
	disconnected := false
	for {
		select {
		case notification := <-states.Events:
			change := notification.Payload.(StateChange)
			if change.State == Disconnected {
				disconnected = true
			}
		default:
			if !disconnected {
				t.Fatal("disconnected state event was not published")
			}
			return
		}
	}
}

func TestClientReconnectRestoresInitializedSession(t *testing.T) {
	firstProcess, _ := newMockProcess(t, nil)
	secondProcess, secondServer := newMockProcess(t, nil)
	processes := []*mockProcess{firstProcess, secondProcess}
	var starts atomic.Int32
	client := NewClient(
		WithProcessStarter(func(context.Context, CommandConfig) (Process, error) {
			index := int(starts.Add(1)) - 1
			if index >= len(processes) {
				return nil, errors.New("unexpected process start")
			}
			return processes[index], nil
		}),
		WithReconnect(1, time.Millisecond),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	defer client.Close(context.Background())
	params, err := InitializeParamsForRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Start(context.Background(), CommandConfig{Command: "mock"}); err != nil {
		t.Fatal(err)
	}
	if err := client.Initialize(context.Background(), params); err != nil {
		t.Fatal(err)
	}
	document := Document{URI: "file:///Demo.java", LanguageID: "java", Version: 1, Text: "class Demo {}\n"}
	if err := client.DidOpen(context.Background(), document); err != nil {
		t.Fatal(err)
	}
	_ = firstProcess.conn.Close()
	waitForRecord(t, secondServer, protocol.MethodInitialize)
	if !firstProcess.wasKilled.Load() {
		t.Fatal("transport disconnect did not stop the unresponsive process")
	}
	waitForRecord(t, secondServer, protocol.MethodInitialized)
	replayed := waitForRecord(t, secondServer, protocol.MethodTextDocumentDidOpen)
	var opened protocol.DidOpenTextDocumentParams
	if err := json.Unmarshal(replayed.params, &opened); err != nil {
		t.Fatal(err)
	}
	if opened.TextDocument.Text != document.Text || opened.TextDocument.Version != document.Version {
		t.Fatalf("replayed document = %#v", opened.TextDocument)
	}
}

func TestClientReconnectBudgetResetsAfterSuccess(t *testing.T) {
	firstProcess, _ := newMockProcess(t, nil)
	secondProcess, secondServer := newMockProcess(t, nil)
	thirdProcess, thirdServer := newMockProcess(t, nil)
	processes := []*mockProcess{firstProcess, secondProcess, thirdProcess}
	var starts atomic.Int32
	client := NewClient(
		WithProcessStarter(func(context.Context, CommandConfig) (Process, error) {
			index := int(starts.Add(1)) - 1
			if index >= len(processes) {
				return nil, errors.New("unexpected process start")
			}
			return processes[index], nil
		}),
		WithReconnect(1, time.Millisecond),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	defer client.Close(context.Background())
	params, err := InitializeParamsForRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Start(context.Background(), CommandConfig{Command: "mock"}); err != nil {
		t.Fatal(err)
	}
	if err := client.Initialize(context.Background(), params); err != nil {
		t.Fatal(err)
	}
	_ = firstProcess.conn.Close()
	waitForRecord(t, secondServer, protocol.MethodInitialize)
	waitForRecord(t, secondServer, protocol.MethodInitialized)
	deadline := time.Now().Add(2 * time.Second)
	for client.State() != Connected && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if state := client.State(); state != Connected {
		t.Fatalf("state after first reconnect = %v", state)
	}
	_ = secondProcess.conn.Close()
	waitForRecord(t, thirdServer, protocol.MethodInitialize)
	waitForRecord(t, thirdServer, protocol.MethodInitialized)
}

func TestRouterFileExtensionsAndInitializationCapabilities(t *testing.T) {
	javaClient, _ := newMockClient(t)
	springClient, _ := newMockClient(t)
	router, err := NewRouter(
		RouteConfig{Extensions: []string{".java"}, Client: javaClient},
		RouteConfig{Extensions: []string{"properties", ".yml", ".yaml"}, Client: springClient},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		uri    protocol.DocumentURI
		client Client
	}{
		{"file:///Demo.JAVA", javaClient},
		{"file:///application.properties", springClient},
		{"file:///application.yml", springClient},
		{"file:///application.yaml", springClient},
	} {
		client, err := router.ClientFor(test.uri)
		if err != nil || client != test.client {
			t.Fatalf("ClientFor(%q) = %v, %v", test.uri, client, err)
		}
	}
	if _, err := router.ClientFor("file:///main.go"); !errors.Is(err, ErrNoRoute) {
		t.Fatalf("unsupported route error = %v", err)
	}
	for _, invalidURI := range []protocol.DocumentURI{"", "untitled:Demo.java", "file:///bad%zz.java", "https://example.com/Demo.java"} {
		if _, err := router.ClientFor(invalidURI); !errors.Is(err, ErrNoRoute) {
			t.Fatalf("ClientFor(%q) error = %v, want ErrNoRoute", invalidURI, err)
		}
	}
	if _, err := NewRouter(
		RouteConfig{Extensions: []string{"java"}, Client: javaClient},
		RouteConfig{Extensions: []string{".java"}, Client: springClient},
	); err == nil {
		t.Fatal("duplicate route was accepted")
	}
	params, err := InitializeParamsForRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if params.RootURI == "" || params.Capabilities.TextDocument == nil {
		t.Fatalf("initialize params = %#v", params)
	}
}

func TestDecodeLSPResultUnions(t *testing.T) {
	completion, err := decodeCompletion(json.RawMessage(`[{"label":"arrayItem"}]`))
	if err != nil || len(completion.Items) != 1 || completion.Items[0].Label != "arrayItem" {
		t.Fatalf("completion array = %#v, %v", completion, err)
	}
	completion, err = decodeCompletion(json.RawMessage(`{"isIncomplete":true,"items":[{"label":"listItem"}]}`))
	if err != nil || !completion.IsIncomplete || completion.Items[0].Label != "listItem" {
		t.Fatalf("completion list = %#v, %v", completion, err)
	}
	completion, err = decodeCompletion(json.RawMessage(`null`))
	if err != nil || len(completion.Items) != 0 {
		t.Fatalf("null completion = %#v, %v", completion, err)
	}

	locations, err := decodeDefinition(json.RawMessage(`{"uri":"file:///Demo.java","range":{"start":{"line":1,"character":2},"end":{"line":1,"character":3}}}`))
	if err != nil || len(locations) != 1 || locations[0].Range.Start.Line != 1 {
		t.Fatalf("single definition = %#v, %v", locations, err)
	}
	locations, err = decodeDefinition(json.RawMessage(`[{"targetUri":"file:///Demo.java","targetRange":{"start":{"line":2,"character":0},"end":{"line":2,"character":4}},"targetSelectionRange":{"start":{"line":2,"character":1},"end":{"line":2,"character":3}}}]`))
	if err != nil || len(locations) != 1 || locations[0].URI != "file:///Demo.java" || locations[0].Range.Start.Character != 1 {
		t.Fatalf("definition links = %#v, %v", locations, err)
	}
	locations, err = decodeDefinition(json.RawMessage(`[{"targetUri":"file:///Demo.java","targetRange":{"start":{"line":2,"character":0},"end":{"line":2,"character":4}},"targetSelectionRange":{"start":{"line":0,"character":0},"end":{"line":0,"character":0}}}]`))
	if err != nil || len(locations) != 1 || locations[0].Range != (protocol.Range{}) {
		t.Fatalf("explicit zero definition selection = %#v, %v", locations, err)
	}
	locations, err = decodeDefinition(json.RawMessage(`null`))
	if err != nil || len(locations) != 0 {
		t.Fatalf("null definition = %#v, %v", locations, err)
	}
}

func TestReconnectDelayIsExponentialAndCapped(t *testing.T) {
	base := 10 * time.Millisecond
	for attempt, want := range []time.Duration{base, 20 * time.Millisecond, 40 * time.Millisecond, 80 * time.Millisecond} {
		if got := delayForAttempt(attempt+1, base); got != want {
			t.Fatalf("delayForAttempt(%d) = %v, want %v", attempt+1, got, want)
		}
	}
	if got := delayForAttempt(20, time.Second); got != maxReconnectDelay {
		t.Fatalf("capped delay = %v, want %v", got, maxReconnectDelay)
	}
}

func TestDiagnosticCacheIsConcurrentAndDefensive(t *testing.T) {
	cache := NewDiagnosticCache()
	documentURI := protocol.DocumentURI("file:///Demo.java")
	diagnostic := protocol.Diagnostic{Message: "original", Data: map[string]interface{}{"value": "original"}}
	cache.Set(documentURI, []protocol.Diagnostic{diagnostic})
	var workers sync.WaitGroup
	for index := 0; index < 16; index++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for iteration := 0; iteration < 100; iteration++ {
				cache.Set(documentURI, []protocol.Diagnostic{diagnostic})
				got := cache.Get(documentURI)
				got[0].Message = "changed"
				got[0].Data.(map[string]interface{})["value"] = "changed"
				_ = cache.Snapshot()
			}
		}()
	}
	workers.Wait()
	got := cache.Get(documentURI)
	if got[0].Message != "original" || got[0].Data.(map[string]interface{})["value"] != "original" {
		t.Fatalf("cache snapshot = %#v", got)
	}
	cache.Delete(documentURI)
	if len(cache.Get(documentURI)) != 0 {
		t.Fatal("deleted diagnostics remain in cache")
	}
}

func TestOffsetAtPositionUsesUTF16AndClamps(t *testing.T) {
	text := "a😀b\nsecond"
	for _, test := range []struct {
		position protocol.Position
		want     string
	}{
		{protocol.Position{Character: 3}, "a😀"},
		{protocol.Position{Character: 4}, "a😀b"},
		{protocol.Position{Character: 99}, "a😀b"},
		{protocol.Position{Line: 1, Character: 2}, "a😀b\nse"},
		{protocol.Position{Line: 99}, text},
	} {
		offset := offsetAtPosition(text, test.position)
		if got := text[:offset]; got != test.want {
			t.Fatalf("offsetAtPosition(%#v) = %q, want %q", test.position, got, test.want)
		}
	}
}

func waitForRecord(t *testing.T, server *mockServer, method string) mockRecord {
	t.Helper()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case record := <-server.records:
			if record.method == method {
				return record
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for %s", method)
		}
	}
}
