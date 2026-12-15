// Package remote is the gide TUI client side of the remote-development
// protocol (docs/spec/remote-protocol.md v0.1): it spawns and drives one
// gide-server child process and adapts the protocol to the desktop interfaces
// (git.Service, ui.LanguageServer, editor file access) so the UI only ever
// faces unified Service interfaces (ADR-0008).
package remote

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"gide/internal/remoteproto"
)

// ErrVersionMismatch reports a server that speaks an incompatible protocol
// version (spec §4.2); the caller must fall back to local mode.
var ErrVersionMismatch = errors.New("remote server speaks an incompatible protocol version")

// clientVersion identifies the gide client on the handshake wire.
const clientVersion = "gide/0.1"

// Client is one connected gide-server session. It is safe for concurrent
// Call/Notify; reads are served from a single reader goroutine and responses
// are correlated by id (spec §3).
type Client struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  io.Reader
	encoder *json.Encoder
	root    string

	mu       sync.Mutex
	nextID   int64
	pending  map[int64]chan *remoteproto.Message
	closed   bool
	closeErr error

	notifications chan *remoteproto.Message
	handlers      map[string][]func(remoteproto.Message)
	done          chan struct{}
	doneOnce      sync.Once
	waitErr       chan error

	custom bool // withStreams: no child process behind these streams
}

// Option configures a client.
type Option func(*Client)

// WithStderr routes the server process stderr through the given writer
// (defaults to os.Stderr so server-side diagnostics stay visible).
func WithStderr(w io.Writer) Option {
	return func(c *Client) {
		if w != nil {
			c.cmd.Stderr = w
		}
	}
}

// withStreams injects protocol streams directly; it exists so tests can
// drive a client against an in-process server without a child process.
func withStreams(stdin io.WriteCloser, stdout io.Reader) Option {
	return func(c *Client) {
		c.stdin = stdin
		c.stdout = stdout
		c.custom = true
	}
}

// Open spawns `executable server <root>` and performs the protocol handshake
// (spec §4.1). The server must speak protocol version 1.
func Open(ctx context.Context, executable string, root string, options ...Option) (*Client, error) {
	server := &Client{
		root:          filepath.Clean(root),
		notifications: make(chan *remoteproto.Message, 32),
		handlers:      make(map[string][]func(remoteproto.Message)),
		done:          make(chan struct{}),
		waitErr:       make(chan error, 1),
	}
	for _, option := range options {
		option(server)
	}
	if !server.custom {
		args := []string{"server", server.root}
		server.cmd = exec.CommandContext(ctx, executable, args...)
		server.cmd.Stderr = os.Stderr
		stdin, err := server.cmd.StdinPipe()
		if err != nil {
			return nil, fmt.Errorf("remote server stdin: %w", err)
		}
		stdout, err := server.cmd.StdoutPipe()
		if err != nil {
			return nil, fmt.Errorf("remote server stdout: %w", err)
		}
		server.stdin = stdin
		server.stdout = stdout
		if err := server.cmd.Start(); err != nil {
			return nil, fmt.Errorf("start remote server: %w", err)
		}
		go server.waitLoop()
	}
	server.encoder = json.NewEncoder(server.stdin)
	go server.readLoop()
	if err := server.handshake(ctx); err != nil {
		_ = server.Close()
		return nil, err
	}
	return server, nil
}

// waitLoop reaps the server process and reports its exit status.
func (c *Client) waitLoop() {
	err := c.cmd.Wait()
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.waitErr <- err
	c.doneOnce.Do(func() { close(c.done) })
}

// handshake sends the mandatory first message and verifies the server
// accepted the protocol version (spec §4).
func (c *Client) handshake(ctx context.Context) error {
	params, err := json.Marshal(remoteproto.HandshakeParams{
		ClientVersion:   clientVersion,
		ProtocolVersion: remoteproto.ProtocolVersion,
	})
	if err != nil {
		return err
	}
	response, err := c.call(ctx, remoteproto.MethodHandshake, params)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return fmt.Errorf("handshake: %w", err)
		}
		var rpcErr *remoteproto.Error
		if errors.As(err, &rpcErr) && rpcErr.Code == remoteproto.ErrVersionMismatch {
			return fmt.Errorf("%w: %s", ErrVersionMismatch, rpcErr.Message)
		}
		return fmt.Errorf("handshake: %w", err)
	}
	var result struct {
		ProtocolVersion int `json:"protocolVersion"`
	}
	if err := json.Unmarshal(response, &result); err != nil {
		return fmt.Errorf("handshake response: %w", err)
	}
	if result.ProtocolVersion != remoteproto.ProtocolVersion {
		return fmt.Errorf("%w: server negotiated %d, want %d",
			ErrVersionMismatch, result.ProtocolVersion, remoteproto.ProtocolVersion)
	}
	return nil
}

// readLoop consumes the server's stdout: responses are matched to pending
// calls by id; everything else is a server-originated notification.
func (c *Client) readLoop() {
	defer func() {
		close(c.notifications)
		// EOF is server exit for in-process servers (no waitLoop); the
		// once guards the process reaper path.
		c.doneOnce.Do(func() { close(c.done) })
	}()
	scanner := bufio.NewScanner(c.stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), maxMessageSize)
	for scanner.Scan() {
		var message remoteproto.Message
		if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
			continue // malformed line: the server reports its own parse errors
		}
		if message.ID != nil {
			c.deliver(&message)
			continue
		}
		select {
		case c.notifications <- &message:
		default:
			// Notification buffer full: drop git.progress spam rather than
			// deadlock the reader (spec §3 notifications are advisory).
		}
		c.dispatch(&message)
	}
}

// dispatch fans one server-originated notification out to its handlers.
func (c *Client) dispatch(message *remoteproto.Message) {
	c.mu.Lock()
	handlers := append([]func(remoteproto.Message){}, c.handlers[message.Method]...)
	c.mu.Unlock()
	for _, handler := range handlers {
		handler(*message)
	}
}

// OnNotification registers a handler for one server-originated notification
// method. Adapters use it to consume remote.lsp.diagnostics and
// remote.git.progress without splitting the shared notification stream.
func (c *Client) OnNotification(method string, handler func(remoteproto.Message)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handlers[method] = append(c.handlers[method], handler)
}

// deliver hands one response message to its pending caller.
func (c *Client) deliver(message *remoteproto.Message) {
	c.mu.Lock()
	ch, ok := c.pending[*message.ID]
	if ok {
		delete(c.pending, *message.ID)
	}
	c.mu.Unlock()
	if ok {
		ch <- message
	}
}

// Call performs one request and waits for the matching response. The context
// bounds the round trip; server-originated notifications arrive via
// Notifications.
func (c *Client) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return c.call(ctx, method, raw)
}

func (c *Client) call(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	id := c.nextRequestID()
	ch := make(chan *remoteproto.Message, 1)
	c.register(id, ch)
	defer c.forget(id)

	message := remoteproto.Message{JSONRPC: "2.0", ID: &id, Method: method, Params: params}
	if err := c.encoder.Encode(message); err != nil {
		return nil, fmt.Errorf("write %s: %w", method, err)
	}
	select {
	case response := <-ch:
		if response.Error != nil {
			return nil, response.Error
		}
		return response.Result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		return nil, errors.New("remote server exited")
	}
}

// Notify sends a fire-and-forget notification (spec §3).
func (c *Client) Notify(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	message := remoteproto.Message{JSONRPC: "2.0", Method: method, Params: raw}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("remote server is closed")
	}
	if err := c.encoder.Encode(message); err != nil {
		return fmt.Errorf("write %s: %w", method, err)
	}
	return nil
}

// Notifications returns the channel of server-initiated notifications
// (remote.git.progress, remote.lsp.diagnostics, remote.server.exit).
func (c *Client) Notifications() <-chan *remoteproto.Message { return c.notifications }

// Done reports server exit (the server sends remote.server.exit first, then
// closes stdio).
func (c *Client) Done() <-chan struct{} { return c.done }

// Root is the project root the server was spawned for.
func (c *Client) Root() string { return c.root }

// Close performs the clean shutdown sequence (spec §4.5): send the shutdown
// notification, close stdin, and wait for exit. A timeout bounds a wedged
// server; the process is killed afterwards.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		if !c.custom {
			<-c.done
		}
		return nil
	}
	c.closed = true
	custom := c.custom
	c.mu.Unlock()
	notifyErr := c.Notify(remoteproto.MethodShutdown, nil)
	if custom {
		_ = c.stdin.Close()
		return notifyErr
	}
	if notifyErr != nil {
		// The server may already be gone; fall through to Wait.
		_ = c.kill()
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	select {
	case <-c.done:
	case <-shutdownCtx.Done():
		_ = c.kill()
		<-c.done
	}
	return nil
}

// kill terminates the server process and its stdio.
func (c *Client) kill() error {
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	_ = c.stdin.Close()
	return nil
}

// maxMessageSize mirrors the server cap (spec §2): file contents travel
// base64-encoded inside the JSON envelope.
const maxMessageSize = 16 << 20

func (c *Client) register(id int64, ch chan *remoteproto.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending == nil {
		c.pending = make(map[int64]chan *remoteproto.Message)
	}
	c.pending[id] = ch
}

func (c *Client) forget(id int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.pending, id)
}

func (c *Client) nextRequestID() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	return c.nextID
}
