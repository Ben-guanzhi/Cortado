package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"

	"gide/internal/event"
)

const (
	defaultMaxReconnects   = 5
	defaultReconnectDelay  = 100 * time.Millisecond
	maxReconnectDelay      = 5 * time.Second
	completionTimeout      = 3 * time.Second
	definitionTimeout      = 5 * time.Second
	workspaceSymbolTimeout = 5 * time.Second
	initializeTimeout      = 60 * time.Second
	shutdownTimeout        = 30 * time.Second
)

var (
	ErrAlreadyStarted  = errors.New("LSP client is already started")
	ErrNotStarted      = errors.New("LSP client is not started")
	ErrNotConnected    = errors.New("LSP client is not connected")
	ErrDocumentNotOpen = errors.New("text document is not open")
	ErrDocumentIsOpen  = errors.New("text document is already open")
)

type ConnectionState uint8

const (
	Disconnected ConnectionState = iota
	Connecting
	Connected
	ConnectionFailed
	Stopped
)

func (s ConnectionState) String() string {
	switch s {
	case Disconnected:
		return "disconnected"
	case Connecting:
		return "connecting"
	case Connected:
		return "connected"
	case ConnectionFailed:
		return "failed"
	case Stopped:
		return "stopped"
	default:
		return "unknown"
	}
}

type StateChange struct {
	State ConnectionState
	Error string
}

type DiagnosticsUpdate struct {
	URI         protocol.DocumentURI
	Diagnostics []protocol.Diagnostic
}

type CommandConfig struct {
	Command     string
	Args        []string
	Dir         string
	Environment []string
}

type Document struct {
	URI        protocol.DocumentURI
	LanguageID string
	Version    int32
	Text       string
}

type ContentChange struct {
	Range       *protocol.Range
	RangeLength uint32
	Text        string
}

type didChangeTextDocumentParams struct {
	TextDocument   protocol.TextDocumentIdentifier  `json:"textDocument"`
	Version        int32                            `json:"version"`
	ContentChanges []textDocumentContentChangeEvent `json:"contentChanges"`
}

type textDocumentContentChangeEvent struct {
	Range       *protocol.Range `json:"range,omitempty"`
	RangeLength *uint32         `json:"rangeLength,omitempty"`
	Text        string          `json:"text"`
}

type Client interface {
	Start(ctx context.Context, config CommandConfig) error
	Initialize(ctx context.Context, params protocol.InitializeParams) error
	DidOpen(ctx context.Context, document Document) error
	DidChange(ctx context.Context, params protocol.DidChangeTextDocumentParams) error
	DidChangeConfiguration(ctx context.Context, params protocol.DidChangeConfigurationParams) error
	DidChangeContent(ctx context.Context, uri protocol.DocumentURI, version int32, changes []ContentChange) error
	DidClose(ctx context.Context, uri protocol.DocumentURI) error
	Completion(ctx context.Context, uri protocol.DocumentURI, position protocol.Position) (protocol.CompletionList, error)
	Definition(ctx context.Context, uri protocol.DocumentURI, position protocol.Position) ([]protocol.Location, error)
	WorkspaceSymbols(ctx context.Context, query string) ([]protocol.SymbolInformation, error)
	Diagnostics(uri protocol.DocumentURI) []protocol.Diagnostic
	// Request performs one raw LSP JSON-RPC request and returns the raw
	// response body. It backs the protocol's transparent forwarding
	// (remote.lsp.request): the caller owns method and params encoding.
	Request(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error)
	State() ConnectionState
	Shutdown(ctx context.Context) error
	Close(ctx context.Context) error
}

type Option func(*client)

func WithBus(bus *event.Bus) Option {
	return func(c *client) { c.bus = bus }
}

func WithLogger(logger *slog.Logger) Option {
	return func(c *client) {
		if logger != nil {
			c.logger = logger
		}
	}
}

func WithProcessStarter(starter ProcessStarter) Option {
	return func(c *client) {
		if starter != nil {
			c.starter = starter
		}
	}
}

func WithReconnect(maxAttempts int, delay time.Duration) Option {
	return func(c *client) {
		if maxAttempts >= 0 {
			c.maxReconnects = maxAttempts
		}
		if delay > 0 {
			c.reconnectDelay = delay
		}
	}
}

func WithProgressHandler(handler func(protocol.ProgressParams)) Option {
	return func(c *client) {
		if handler != nil {
			c.progressHandler = handler
		}
	}
}

type client struct {
	lifecycleMu  sync.Mutex
	closeOnce    sync.Once
	callGate     chan struct{}
	initializeMu sync.Mutex
	shutdownOnce sync.Once
	documentMu   sync.Mutex

	mu               sync.RWMutex
	started          bool
	ctx              context.Context
	cancel           context.CancelFunc
	config           CommandConfig
	process          Process
	conn             Transport
	state            ConnectionState
	done             chan struct{}
	closeErr         error
	maxReconnects    int
	reconnectDelay   time.Duration
	initializeParams *protocol.InitializeParams
	documents        map[protocol.DocumentURI]Document
	generation       uint64
	shuttingDown     bool
	shutdownErr      error

	bus     *event.Bus
	logger  *slog.Logger
	starter ProcessStarter
	cache   *DiagnosticCache

	progressHandler func(protocol.ProgressParams)
}

func NewClient(options ...Option) Client {
	c := &client{
		state:          Disconnected,
		maxReconnects:  defaultMaxReconnects,
		reconnectDelay: defaultReconnectDelay,
		logger:         slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})),
		documents:      make(map[protocol.DocumentURI]Document),
		callGate:       make(chan struct{}, 1),
		cache:          NewDiagnosticCache(),
	}
	for _, option := range options {
		option(c)
	}
	if c.starter == nil {
		c.starter = func(ctx context.Context, config CommandConfig) (Process, error) {
			return startProcess(ctx, config, c.logger)
		}
	}
	return c
}

func (c *client) Start(ctx context.Context, config CommandConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	c.mu.RLock()
	started := c.started
	c.mu.RUnlock()
	if started {
		return ErrAlreadyStarted
	}
	config.Args = append([]string(nil), config.Args...)
	config.Environment = append([]string(nil), config.Environment...)
	runCtx, cancel := context.WithCancel(ctx)
	c.mu.Lock()
	c.started = true
	c.ctx = runCtx
	c.cancel = cancel
	c.config = config
	c.done = make(chan struct{})
	c.state = Connecting
	c.mu.Unlock()

	process, err := c.starter(runCtx, config)
	if err != nil {
		cancel()
		c.mu.Lock()
		c.state = ConnectionFailed
		c.closeErr = err
		close(c.done)
		c.mu.Unlock()
		c.publishState(ConnectionFailed, err)
		return err
	}
	if err := c.activate(process); err != nil {
		cancel()
		stopProcess(process)
		c.mu.Lock()
		c.state = ConnectionFailed
		c.closeErr = err
		close(c.done)
		c.mu.Unlock()
		c.publishState(ConnectionFailed, err)
		return err
	}
	go c.supervise(process)
	return nil
}

func (c *client) activate(process Process) error {
	conn := process.Transport()
	c.mu.Lock()
	c.generation++
	generation := c.generation
	c.mu.Unlock()
	c.documentMu.Lock()
	for documentURI := range c.documents {
		c.cache.Delete(documentURI)
	}
	c.documentMu.Unlock()
	conn.Go(c.ctx, func(ctx context.Context, reply jsonrpc2.Replier, request jsonrpc2.Request) error {
		if err := c.handleServer(ctx, reply, request, generation); err != nil {
			c.logger.Error("handle language server request", "method", request.Method(), "error", err)
		}
		return nil
	})
	c.initializeMu.Lock()
	params := c.initializeParams
	if params != nil {
		c.documentMu.Lock()
	}
	if params != nil {
		ctx, cancel := context.WithTimeout(c.ctx, initializeTimeout)
		err := c.initializeConnection(ctx, conn, *params)
		cancel()
		if err == nil {
			for _, document := range c.documents {
				err = conn.Notify(c.ctx, protocol.MethodTextDocumentDidOpen, protocol.DidOpenTextDocumentParams{
					TextDocument: protocol.TextDocumentItem{
						URI:        document.URI,
						LanguageID: protocol.LanguageIdentifier(document.LanguageID),
						Version:    document.Version,
						Text:       document.Text,
					},
				})
				if err != nil {
					break
				}
			}
		}
		c.documentMu.Unlock()
		if err != nil {
			return err
		}
	}
	c.initializeMu.Unlock()
	c.mu.Lock()
	c.process = process
	c.conn = conn
	c.state = Connected
	c.mu.Unlock()
	c.publishState(Connected, nil)
	return nil
}

func (c *client) supervise(process Process) {
	defer close(c.done)
	attempts := 0
	for {
		exited := make(chan error, 1)
		go func() { exited <- process.Wait() }()
		var exitErr error
		select {
		case <-c.ctx.Done():
			_ = process.Kill()
			_ = process.Transport().Close()
			<-exited
			c.mu.Lock()
			c.state = Stopped
			c.process = nil
			c.conn = nil
			c.mu.Unlock()
			c.publishState(Stopped, nil)
			return
		case exitErr = <-exited:
		case <-process.Transport().Done():
			if c.ctx.Err() == nil && !c.isShuttingDown() {
				_ = process.Kill()
			}
			_ = process.Transport().Close()
			exitErr = <-exited
		}
		_ = process.Transport().Close()
		if c.ctx.Err() != nil || c.isShuttingDown() {
			c.mu.Lock()
			c.state = Stopped
			c.process = nil
			c.conn = nil
			c.mu.Unlock()
			c.publishState(Stopped, nil)
			return
		}
		if exitErr == nil {
			exitErr = errors.New("language server exited")
		}
		c.mu.Lock()
		c.state = Disconnected
		c.process = nil
		c.conn = nil
		maxAttempts := c.maxReconnects
		delay := c.reconnectDelay
		c.mu.Unlock()
		c.publishState(Disconnected, exitErr)

		var next Process
		var reconnectErr error
		for attempts < maxAttempts {
			attempts++
			c.mu.Lock()
			c.state = Connecting
			c.mu.Unlock()
			c.publishState(Connecting, nil)
			timer := time.NewTimer(delayForAttempt(attempts, delay))
			select {
			case <-c.ctx.Done():
				if !timer.Stop() {
					<-timer.C
				}
				c.mu.Lock()
				c.state = Stopped
				c.mu.Unlock()
				c.publishState(Stopped, nil)
				return
			case <-timer.C:
			}
			candidate, err := c.starter(c.ctx, c.config)
			if err == nil {
				err = c.activate(candidate)
			}
			if err != nil {
				reconnectErr = err
				c.logger.Error("reconnect language server", "error", err)
				if candidate != nil {
					stopProcess(candidate)
				}
				continue
			}
			next = candidate
			attempts = 0
			break
		}
		if next == nil {
			c.cancel()
			failure := errors.Join(exitErr, reconnectErr)
			c.mu.Lock()
			c.state = ConnectionFailed
			c.closeErr = failure
			c.mu.Unlock()
			c.publishState(ConnectionFailed, failure)
			return
		}
		process = next
	}
}

func stopProcess(process Process) {
	_ = process.Kill()
	_ = process.Transport().Close()
	done := make(chan struct{})
	go func() {
		_ = process.Wait()
		close(done)
	}()
	<-done
}

func delayForAttempt(attempt int, base time.Duration) time.Duration {
	delay := base
	for index := 1; index < attempt && delay < maxReconnectDelay; index++ {
		delay *= 2
		if delay > maxReconnectDelay {
			return maxReconnectDelay
		}
	}
	if delay > maxReconnectDelay {
		return maxReconnectDelay
	}
	return delay
}

func (c *client) Initialize(ctx context.Context, params protocol.InitializeParams) error {
	if _, err := c.connection(); err != nil {
		return err
	}
	c.initializeMu.Lock()
	defer c.initializeMu.Unlock()
	c.mu.Lock()
	c.initializeParams = &params
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, initializeTimeout)
	defer cancel()
	var result protocol.InitializeResult
	if _, err := c.call(ctx, protocol.MethodInitialize, params, &result); err != nil {
		return err
	}
	return c.notify(ctx, protocol.MethodInitialized, &protocol.InitializedParams{})
}

func (c *client) initializeConnection(ctx context.Context, conn Transport, params protocol.InitializeParams) error {
	var result protocol.InitializeResult
	if _, err := c.callOn(ctx, conn, protocol.MethodInitialize, params, &result); err != nil {
		return err
	}
	return conn.Notify(ctx, protocol.MethodInitialized, &protocol.InitializedParams{})
}

func (c *client) DidOpen(ctx context.Context, document Document) error {
	c.documentMu.Lock()
	defer c.documentMu.Unlock()
	if _, ok := c.documents[document.URI]; ok {
		return ErrDocumentIsOpen
	}
	conn, err := c.connection()
	if err != nil {
		return err
	}
	if err := conn.Notify(ctx, protocol.MethodTextDocumentDidOpen, protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{
			URI:        document.URI,
			LanguageID: protocol.LanguageIdentifier(document.LanguageID),
			Version:    document.Version,
			Text:       document.Text,
		},
	}); err != nil {
		return err
	}
	c.documents[document.URI] = document
	return nil
}

func (c *client) DidChange(ctx context.Context, params protocol.DidChangeTextDocumentParams) error {
	changes := make([]ContentChange, 0, len(params.ContentChanges))
	for _, change := range params.ContentChanges {
		contentChange := ContentChange{RangeLength: change.RangeLength, Text: change.Text}
		if !isFullChange(change) {
			changeRange := change.Range
			contentChange.Range = &changeRange
		}
		changes = append(changes, contentChange)
	}
	return c.didChange(ctx, params.TextDocument.URI, params.TextDocument.Version, changes)
}

func (c *client) DidChangeContent(ctx context.Context, uri protocol.DocumentURI, version int32, changes []ContentChange) error {
	return c.didChange(ctx, uri, version, changes)
}

func (c *client) DidChangeConfiguration(ctx context.Context, params protocol.DidChangeConfigurationParams) error {
	return c.notify(ctx, protocol.MethodWorkspaceDidChangeConfiguration, params)
}

func (c *client) didChange(ctx context.Context, uri protocol.DocumentURI, version int32, changes []ContentChange) error {
	c.documentMu.Lock()
	defer c.documentMu.Unlock()
	document, ok := c.documents[uri]
	if !ok {
		return ErrDocumentNotOpen
	}
	conn, err := c.connection()
	if err != nil {
		return err
	}
	text := document.Text
	wireChanges := make([]textDocumentContentChangeEvent, 0, len(changes))
	for _, change := range changes {
		wireChange := textDocumentContentChangeEvent{Text: change.Text}
		if change.Range == nil {
			text = change.Text
		} else {
			changeRange := *change.Range
			wireChange.Range = &changeRange
			if change.RangeLength > 0 {
				rangeLength := change.RangeLength
				wireChange.RangeLength = &rangeLength
			}
			start := offsetAtPosition(text, changeRange.Start)
			end := offsetAtPosition(text, changeRange.End)
			if end < start {
				return errors.New("invalid text change range")
			}
			text = text[:start] + change.Text + text[end:]
		}
		wireChanges = append(wireChanges, wireChange)
	}
	if err := conn.Notify(ctx, protocol.MethodTextDocumentDidChange, didChangeTextDocumentParams{
		TextDocument:   protocol.TextDocumentIdentifier{URI: uri},
		Version:        version,
		ContentChanges: wireChanges,
	}); err != nil {
		return err
	}
	document.Text = text
	document.Version = version
	c.documents[uri] = document
	return nil
}

func (c *client) DidClose(ctx context.Context, uri protocol.DocumentURI) error {
	c.documentMu.Lock()
	defer c.documentMu.Unlock()
	if _, ok := c.documents[uri]; !ok {
		return ErrDocumentNotOpen
	}
	conn, err := c.connection()
	if err != nil {
		return err
	}
	if err := conn.Notify(ctx, protocol.MethodTextDocumentDidClose, protocol.DidCloseTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
	}); err != nil {
		return err
	}
	delete(c.documents, uri)
	c.cache.Delete(uri)
	return nil
}

func (c *client) Completion(ctx context.Context, uri protocol.DocumentURI, position protocol.Position) (protocol.CompletionList, error) {
	ctx, cancel := context.WithTimeout(ctx, completionTimeout)
	defer cancel()
	var raw json.RawMessage
	_, err := c.call(ctx, protocol.MethodTextDocumentCompletion, protocol.CompletionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: uri},
			Position:     position,
		},
	}, &raw)
	if err != nil {
		return protocol.CompletionList{}, err
	}
	return decodeCompletion(raw)
}

func (c *client) Definition(ctx context.Context, uri protocol.DocumentURI, position protocol.Position) ([]protocol.Location, error) {
	ctx, cancel := context.WithTimeout(ctx, definitionTimeout)
	defer cancel()
	var raw json.RawMessage
	_, err := c.call(ctx, protocol.MethodTextDocumentDefinition, protocol.DefinitionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: uri},
			Position:     position,
		},
	}, &raw)
	if err != nil {
		return nil, err
	}
	return decodeDefinition(raw)
}

func (c *client) WorkspaceSymbols(ctx context.Context, query string) ([]protocol.SymbolInformation, error) {
	ctx, cancel := context.WithTimeout(ctx, workspaceSymbolTimeout)
	defer cancel()
	var symbols []protocol.SymbolInformation
	_, err := c.call(ctx, protocol.MethodWorkspaceSymbol, protocol.WorkspaceSymbolParams{Query: query}, &symbols)
	return symbols, err
}

func (c *client) Diagnostics(uri protocol.DocumentURI) []protocol.Diagnostic {
	return c.cache.Get(uri)
}

func (c *client) Request(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	var raw json.RawMessage
	if _, err := c.call(ctx, method, params, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func (c *client) State() ConnectionState {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

func (c *client) isShuttingDown() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.shuttingDown
}

func (c *client) Shutdown(ctx context.Context) error {
	c.shutdownOnce.Do(func() {
		c.mu.Lock()
		c.shuttingDown = true
		c.mu.Unlock()

		requestCtx, cancel := context.WithTimeout(ctx, shutdownTimeout)
		_, shutdownErr := c.call(requestCtx, protocol.MethodShutdown, nil, nil)
		var exitErr error
		if shutdownErr == nil {
			exitErr = c.notify(requestCtx, protocol.MethodExit, nil)
		}
		if shutdownErr == nil && exitErr == nil {
			c.mu.RLock()
			done := c.done
			c.mu.RUnlock()
			select {
			case <-done:
			case <-requestCtx.Done():
				exitErr = requestCtx.Err()
			}
		}
		cancel()

		closeCtx, closeCancel := context.WithTimeout(context.Background(), shutdownTimeout)
		closeErr := c.Close(closeCtx)
		closeCancel()
		c.shutdownErr = errors.Join(shutdownErr, exitErr, closeErr)
	})
	return c.shutdownErr
}

func (c *client) Close(ctx context.Context) error {
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	c.mu.RLock()
	started := c.started
	done := c.done
	c.mu.RUnlock()
	if !started {
		return nil
	}
	c.closeOnce.Do(func() {
		c.mu.Lock()
		cancel := c.cancel
		process := c.process
		conn := c.conn
		cancel()
		if process != nil {
			_ = process.Kill()
		}
		if conn != nil {
			_ = conn.Close()
		}
		c.mu.Unlock()
	})
	c.mu.RLock()
	done = c.done
	closeErr := c.closeErr
	c.mu.RUnlock()
	select {
	case <-done:
		return closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *client) connection() (Transport, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.started {
		return nil, ErrNotStarted
	}
	if c.conn == nil || c.state != Connected {
		return nil, ErrNotConnected
	}
	return c.conn, nil
}

func (c *client) call(ctx context.Context, method string, params, result interface{}) (jsonrpc2.ID, error) {
	ctx, cancel := c.withLifecycle(ctx)
	defer cancel()
	if err := c.acquireCall(ctx); err != nil {
		return jsonrpc2.ID{}, err
	}
	defer c.releaseCall()
	conn, err := c.connection()
	if err != nil {
		return jsonrpc2.ID{}, err
	}
	return c.callLocked(ctx, conn, method, params, result)
}

func (c *client) callOn(ctx context.Context, conn Transport, method string, params, result interface{}) (jsonrpc2.ID, error) {
	ctx, cancel := c.withLifecycle(ctx)
	defer cancel()
	if err := c.acquireCall(ctx); err != nil {
		return jsonrpc2.ID{}, err
	}
	defer c.releaseCall()
	return c.callLocked(ctx, conn, method, params, result)
}

func (c *client) acquireCall(ctx context.Context) error {
	select {
	case c.callGate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *client) releaseCall() {
	<-c.callGate
}

func (c *client) callLocked(ctx context.Context, conn Transport, method string, params, result interface{}) (jsonrpc2.ID, error) {
	ctx, cancel := c.withLifecycle(ctx)
	stop := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case <-conn.Done():
			cancel()
		case <-stop:
		}
	}()
	defer func() {
		close(stop)
		<-exited
		cancel()
	}()
	return conn.Call(ctx, method, params, result)
}

func (c *client) notify(ctx context.Context, method string, params interface{}) error {
	conn, err := c.connection()
	if err != nil {
		return err
	}
	ctx, cancel := c.withLifecycle(ctx)
	defer cancel()
	return conn.Notify(ctx, method, params)
}

func (c *client) withLifecycle(ctx context.Context) (context.Context, context.CancelFunc) {
	c.mu.RLock()
	root := c.ctx
	c.mu.RUnlock()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(root, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

func (c *client) handleServer(ctx context.Context, reply jsonrpc2.Replier, request jsonrpc2.Request, generation uint64) error {
	switch request.Method() {
	case protocol.MethodTextDocumentPublishDiagnostics:
		var params protocol.PublishDiagnosticsParams
		if err := json.Unmarshal(request.Params(), &params); err != nil {
			return reply(ctx, nil, err)
		}
		c.acceptDiagnostics(params, generation)
		return reply(ctx, nil, nil)
	case protocol.MethodProgress:
		var params protocol.ProgressParams
		if err := json.Unmarshal(request.Params(), &params); err != nil {
			return reply(ctx, nil, err)
		}
		if c.progressHandler != nil {
			c.progressHandler(params)
		}
		return reply(ctx, nil, nil)
	case protocol.MethodWindowLogMessage:
		var params protocol.LogMessageParams
		if err := json.Unmarshal(request.Params(), &params); err != nil {
			return reply(ctx, nil, err)
		}
		c.logger.Info("language server log", "type", params.Type, "message", params.Message)
		return reply(ctx, nil, nil)
	case protocol.MethodWorkspaceConfiguration:
		return reply(ctx, []interface{}{}, nil)
	case protocol.MethodWorkspaceWorkspaceFolders:
		return reply(ctx, nil, nil)
	case protocol.MethodClientRegisterCapability, protocol.MethodClientUnregisterCapability,
		protocol.MethodWorkDoneProgressCreate:
		return reply(ctx, nil, nil)
	default:
		return jsonrpc2.MethodNotFoundHandler(ctx, reply, request)
	}
}

func (c *client) acceptDiagnostics(params protocol.PublishDiagnosticsParams, generation uint64) {
	c.documentMu.Lock()
	defer c.documentMu.Unlock()
	document, open := c.documents[params.URI]
	c.mu.RLock()
	if !open || generation != c.generation || (params.Version > 0 && uint32(document.Version) != params.Version) {
		c.mu.RUnlock()
		return
	}
	c.cache.Set(params.URI, params.Diagnostics)
	update := DiagnosticsUpdate{URI: params.URI, Diagnostics: c.cache.Get(params.URI)}
	c.mu.RUnlock()
	if c.bus == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.bus.Publish(ctx, event.Event{Type: event.DiagnosticsUpdated, Payload: update}); err != nil {
		c.logger.Error("publish diagnostics", "error", err)
	}
}

func (c *client) publishState(state ConnectionState, err error) {
	if c.bus == nil {
		return
	}
	change := StateChange{State: state}
	if err != nil {
		change.Error = err.Error()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if publishErr := c.bus.Publish(ctx, event.Event{Type: event.LSPStateChanged, Payload: change}); publishErr != nil {
		c.logger.Error("publish LSP state", "error", publishErr)
	}
}

// DecodeCompletion decodes a raw textDocument/completion response body,
// accepting both the object and array shapes servers return.
func DecodeCompletion(raw json.RawMessage) (protocol.CompletionList, error) {
	return decodeCompletion(raw)
}

// DecodeDefinition decodes a raw textDocument/definition response body,
// unwrapping location arrays and definition links.
func DecodeDefinition(raw json.RawMessage) ([]protocol.Location, error) {
	return decodeDefinition(raw)
}

func decodeCompletion(raw json.RawMessage) (protocol.CompletionList, error) {
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		return protocol.CompletionList{}, nil
	}
	if raw[0] == '[' {
		var items []protocol.CompletionItem
		if err := json.Unmarshal(raw, &items); err != nil {
			return protocol.CompletionList{}, err
		}
		return protocol.CompletionList{Items: items}, nil
	}
	var result protocol.CompletionList
	if err := json.Unmarshal(raw, &result); err != nil {
		return protocol.CompletionList{}, err
	}
	return result, nil
}

func decodeDefinition(raw json.RawMessage) ([]protocol.Location, error) {
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if raw[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, err
		}
		locations := make([]protocol.Location, 0, len(items))
		for _, item := range items {
			itemLocations, err := decodeDefinition(item)
			if err != nil {
				return nil, err
			}
			locations = append(locations, itemLocations...)
		}
		return locations, nil
	}
	var probe struct {
		TargetURI *protocol.DocumentURI `json:"targetUri"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, err
	}
	if probe.TargetURI != nil {
		var link struct {
			TargetURI            protocol.DocumentURI `json:"targetUri"`
			TargetRange          protocol.Range       `json:"targetRange"`
			TargetSelectionRange *protocol.Range      `json:"targetSelectionRange"`
		}
		if err := json.Unmarshal(raw, &link); err != nil {
			return nil, err
		}
		selection := link.TargetRange
		if link.TargetSelectionRange != nil {
			selection = *link.TargetSelectionRange
		}
		return []protocol.Location{{URI: link.TargetURI, Range: selection}}, nil
	}
	var location protocol.Location
	if err := json.Unmarshal(raw, &location); err != nil {
		return nil, err
	}
	return []protocol.Location{location}, nil
}

func isFullChange(change protocol.TextDocumentContentChangeEvent) bool {
	return change.Range == (protocol.Range{}) && change.RangeLength == 0
}

func offsetAtPosition(text string, position protocol.Position) int {
	lineStart := 0
	for line := uint32(0); line < position.Line; line++ {
		index := strings.IndexByte(text[lineStart:], '\n')
		if index < 0 {
			lineStart = len(text)
			break
		}
		lineStart += index + 1
	}
	lineEnd := len(text)
	if index := strings.IndexByte(text[lineStart:], '\n'); index >= 0 {
		lineEnd = lineStart + index
	}
	units := uint32(0)
	for offset, r := range text[lineStart:lineEnd] {
		if units >= position.Character {
			return lineStart + offset
		}
		width := uint32(1)
		if r > 0xffff {
			width = 2
		}
		if units+width > position.Character {
			return lineStart + offset
		}
		units += width
	}
	return lineEnd
}

var _ Client = (*client)(nil)
