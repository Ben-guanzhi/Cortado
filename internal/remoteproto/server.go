package remoteproto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Handler implements one whitelisted method. Params arrive as raw JSON; the
// result is the raw JSON "result" value. Return an *Error for protocol-level
// failures (ErrNotFound, ErrPathEscape, ...) or any other error for
// CodeInternalError.
type Handler func(ctx context.Context, params json.RawMessage) (json.RawMessage, error)

// Server is one gide-server protocol endpoint (spec §4–§6). It is safe for
// concurrent Dispatch calls; Serve drives the stdio loop.
type Server struct {
	Root     string
	Handlers map[string]Handler

	mu         sync.Mutex
	handshaken bool
	shutdown   bool
	writeMu    sync.Mutex // serializes writes from Serve and NotifyNow
}

// Dispatch processes one client message and returns the response to write.
// It returns nil when the message needs no response (shutdown notification).
// Handshake ordering and shutdown semantics are enforced here (spec §4).
func (s *Server) Dispatch(msg Message) *Message {
	s.mu.Lock()
	defer s.mu.Unlock()

	if msg.Method == "" {
		return s.reply(&msg, NewError(ErrProtocol, "client sent a response message"))
	}

	if !s.handshaken {
		if msg.Method != MethodHandshake {
			if msg.ID == nil {
				return nil // notifications before the handshake cannot be answered
			}
			return s.reply(&msg, NewError(ErrProtocol,
				"handshake required first: send %s", MethodHandshake))
		}
		var p HandshakeParams
		if err := json.Unmarshal(bytesTrim(msg.Params), &p); err != nil {
			return s.reply(&msg, NewError(CodeInvalidParams, "bad handshake params: %v", err))
		}
		if p.ProtocolVersion != ProtocolVersion {
			return s.reply(&msg, NewError(ErrVersionMismatch,
				"protocol version %d unsupported, want %d", p.ProtocolVersion, ProtocolVersion))
		}
		s.handshaken = true
		result, _ := json.Marshal(map[string]any{"protocolVersion": ProtocolVersion})
		return s.reply(&msg, nil).withResult(result)
	}

	if msg.Method == MethodPing {
		// Keepalive (spec §3): the server answers with a pong notification.
		return &Message{JSONRPC: "2.0", Method: Namespace + "server.pong",
			Result: json.RawMessage(`{"ok":true}`)}
	}

	if s.shutdown {
		return s.reply(&msg, NewError(ErrProtocol, "server is shutting down"))
	}

	if msg.Method == MethodShutdown {
		if msg.ID != nil {
			return s.reply(&msg, NewError(CodeInvalidParams, "shutdown must be a notification"))
		}
		s.shutdown = true
		return nil
	}

	handler, ok := s.Handlers[msg.Method]
	if !ok {
		if msg.ID == nil {
			return nil // unknown notifications get no response (JSON-RPC semantics)
		}
		return s.reply(&msg, NewError(CodeMethodNotFound, "method not found: %s", msg.Method))
	}
	result, err := handler(context.Background(), msg.Params)
	if err != nil {
		var rpcErr *Error
		switch {
		case errors.As(err, &rpcErr):
			// keep handler's code and message
		default:
			rpcErr = NewError(CodeInternalError, "%v", err)
		}
		return s.reply(&msg, rpcErr)
	}
	return s.reply(&msg, nil).withResult(result)
}

// Serve reads newline-delimited messages from in, dispatches each, and writes
// responses to out. On remote.shutdown it sends the remote.server.exit
// notification and returns nil (clean exit 0). A truncated line or read
// failure is returned as an error (exit 1, spec §4.6).
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), maxMessageSize)
	exited := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return fmt.Errorf("protocol read: %w", err)
			}
			return nil // clean EOF
		}
		var msg Message
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			// Parse error: id is unknown, respond null per JSON-RPC.
			resp := Message{JSONRPC: "2.0", Error: NewError(CodeParseError, "invalid JSON: %v", err)}
			s.writeMessage(out, resp)
			continue
		}
		if resp := s.Dispatch(msg); resp != nil {
			s.writeMessage(out, *resp)
		}
		if !exited && s.shuttingDown() {
			// After the exit notification the server keeps the stdio loop alive
			// only to reject racing requests with 1004 (spec §4.5); it exits
			// when the pipe closes.
			s.writeMessage(out, Message{JSONRPC: "2.0", Method: NotificationServerExit})
			exited = true
		}
	}
}

// NotifyNow writes one server-initiated notification on the wire. It is used
// for the notifications the server originates itself (git.progress,
// lsp.diagnostics, spec §3) while a request is being processed elsewhere.
// Safe for concurrent use; writes are serialized with the Serve loop.
func (s *Server) NotifyNow(out io.Writer, method string, params json.RawMessage) error {
	if params == nil {
		params = json.RawMessage(`{}`)
	}
	data, err := (&Message{JSONRPC: "2.0", Method: method, Params: params}).Encode()
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = out.Write(data)
	return err
}

// writeMessage encodes and writes one message under the write lock.
func (s *Server) writeMessage(out io.Writer, msg Message) {
	data, err := msg.Encode()
	if err != nil {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = out.Write(data)
}

func (s *Server) reply(msg *Message, err *Error) *Message {
	if err != nil {
		return &Message{JSONRPC: "2.0", ID: msg.ID, Error: err}
	}
	return &Message{JSONRPC: "2.0", ID: msg.ID}
}

func (m *Message) withResult(result json.RawMessage) *Message {
	m.Result = result
	return m
}

func (s *Server) shuttingDown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shutdown
}

// bytesTrim strips whitespace around raw JSON params.
func bytesTrim(raw json.RawMessage) []byte {
	return bytes.TrimSpace(raw)
}
