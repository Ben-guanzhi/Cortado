package remote

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"gide/internal/remoteproto"
)

// ErrSessionDisconnected reports a call made while no remote server is
// connected (before the first spawn or after a disconnect that has not been
// reconnected).
var ErrSessionDisconnected = errors.New("remote session is not connected")

// spawnFunc creates a fresh protocol client (one gide-server child process).
type spawnFunc func(ctx context.Context) (*Client, error)

// Session is the reconnectable remote session behind all adapters. It owns
// the current protocol client, forwards server-originated notifications to
// registered handlers across reconnects, and reports unexpected server exit
// through Disconnected so the UI can offer reconnection (P3-3).
//
// Adapters (git.Service, LanguageServer, FileAccess, FileSource) are built
// from a Session instead of a Client, so a swap is invisible to them.
type Session struct {
	spawn        spawnFunc
	onDisconnect func()

	mu         sync.Mutex
	client     *Client
	handlers   map[string][]func(remoteproto.Message)
	closed     bool
	disconnect chan struct{}
}

// NewSession prepares a session; Run spawns the first client and watches
// for unexpected exit. Calling Run is required before use.
func NewSession(spawn spawnFunc) *Session {
	return &Session{
		spawn:      spawn,
		handlers:   make(map[string][]func(remoteproto.Message)),
		disconnect: make(chan struct{}),
	}
}

// SetDisconnectHook registers the callback fired once on unexpected server
// exit (not on clean shutdown).
func (s *Session) SetDisconnectHook(onDisconnect func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onDisconnect = onDisconnect
}

// Run spawns the first client and watches for exit until ctx is canceled.
func (s *Session) Run(ctx context.Context) error {
	client, err := s.spawn(ctx)
	if err != nil {
		return err
	}
	s.setClient(client)
	go s.watch(ctx, client)
	return nil
}

// Reconnect spawns a fresh client and swaps it in; adapters keep working
// without re-injection. A concurrent disconnect is tolerated: the newest
// client wins.
func (s *Session) Reconnect(ctx context.Context) error {
	client, err := s.spawn(ctx)
	if err != nil {
		return err
	}
	old := s.setClient(client)
	if old != nil {
		_ = old.Close()
	}
	go s.watch(ctx, client)
	// A reconnect starts a fresh disconnection epoch: the old channel is
	// closed (its event was already delivered) and observers re-acquire
	// the new one on their next loop pass.
	s.mu.Lock()
	s.disconnect = make(chan struct{})
	s.mu.Unlock()
	return nil
}

// Close shuts the current client down cleanly (session end).
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	client := s.client
	s.mu.Unlock()
	if client == nil {
		return nil
	}
	return client.Close()
}

// Disconnected fires when the server exits without a clean shutdown.
// The channel is replaced after every reconnect.
func (s *Session) Disconnected() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.disconnect
}

// Client returns the current protocol client (nil while disconnected).
func (s *Session) Client() *Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client
}

// OnNotification registers a handler for one server-originated notification
// method; handlers survive reconnects.
func (s *Session) OnNotification(method string, handler func(remoteproto.Message)) {
	s.mu.Lock()
	s.handlers[method] = append(s.handlers[method], handler)
	current := s.client
	s.mu.Unlock()
	if current != nil {
		current.OnNotification(method, func(message remoteproto.Message) {
			s.dispatch(method, message)
		})
	}
}

// dispatch fans one notification out to all registered handlers.
func (s *Session) dispatch(method string, message remoteproto.Message) {
	s.mu.Lock()
	handlers := append([]func(remoteproto.Message){}, s.handlers[method]...)
	s.mu.Unlock()
	for _, handler := range handlers {
		handler(message)
	}
}

// Call performs one request against the current client. A dead client
// (crashed server, not yet reconnected) yields ErrSessionDisconnected
// instead of a stale "server exited" error.
func (s *Session) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	client := s.Client()
	if client == nil {
		return nil, ErrSessionDisconnected
	}
	select {
	case <-client.Done():
		return nil, ErrSessionDisconnected
	default:
	}
	return client.Call(ctx, method, params)
}

// CallJSON decodes a result into target.
func (s *Session) CallJSON(ctx context.Context, method string, params any, target any, label string) error {
	raw, err := s.Call(ctx, method, params)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return err
	}
	return nil
}

// CallErr performs one request that must return an empty result.
func (s *Session) CallErr(ctx context.Context, method string, params any) error {
	_, err := s.Call(ctx, method, params)
	return err
}

// CallRaw returns the raw result body.
func (s *Session) CallRaw(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return s.Call(ctx, method, params)
}

// setClient installs the new client, re-registers notification handlers,
// and returns the previous one (to be closed by the caller).
func (s *Session) setClient(client *Client) *Client {
	s.mu.Lock()
	previous := s.client
	s.client = client
	methods := make([]string, 0, len(s.handlers))
	for method := range s.handlers {
		methods = append(methods, method)
	}
	s.mu.Unlock()
	for _, method := range methods {
		client.OnNotification(method, func(message remoteproto.Message) {
			s.dispatch(method, message)
		})
	}
	return previous
}

// watch reports unexpected exits. A clean Close closes the client, which
// also fires Done; the sessionClosing flag (closed) and the current-client
// generation distinguish clean shutdown and stale children.
func (s *Session) watch(ctx context.Context, client *Client) {
	select {
	case <-client.Done():
		s.reportDisconnect(client)
	case <-ctx.Done():
	}
}

// reportDisconnect reports one unexpected exit: it closes the Disconnected
// channel (the observer re-acquires a fresh open one after a reconnect)
// and runs the hook. Clean shutdowns (s.closed set) and stale client
// generations (replaced by a reconnect) do not report.
func (s *Session) reportDisconnect(client *Client) {
	s.mu.Lock()
	clean := s.closed
	current := s.client
	if client != nil && client != current {
		s.mu.Unlock()
		return
	}
	if clean {
		s.mu.Unlock()
		return
	}
	hook := s.onDisconnect
	s.mu.Unlock()
	close(s.disconnect)
	if hook != nil {
		hook()
	}
}
