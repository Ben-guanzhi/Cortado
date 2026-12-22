// Package remoteproto implements the gide remote-development protocol
// (docs/spec/remote-protocol.md v0.1): newline-delimited JSON-RPC 2.0 over
// stdio with the "remote." method namespace, handshake ordering, a method
// whitelist, and the project-root path sandbox.
package remoteproto

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
)

// ProtocolVersion is the protocol version negotiated in the handshake
// (spec §8). A mismatch is fatal: the client must fall back to local mode.
const ProtocolVersion = 1

// Namespace prefixes every method and notification on the wire.
const Namespace = "remote."

// Well-known method names (spec §4, §5).
const (
	MethodHandshake  = Namespace + "handshake"
	MethodShutdown   = Namespace + "shutdown"
	MethodPing       = Namespace + "client.ping"
	MethodFileRead   = Namespace + "file.read"
	MethodFileWrite  = Namespace + "file.write"
	MethodFileList   = Namespace + "file.list"
	MethodFileStat   = Namespace + "file.stat"
	MethodLSPRequest = Namespace + "lsp.request"
)

// Well-known server→client notifications (spec §3).
const (
	NotificationGitProgress    = Namespace + "git.progress"
	NotificationLSPLog         = Namespace + "lsp.log"
	NotificationLSPDiagnostics = Namespace + "lsp.diagnostics"
	NotificationServerExit     = Namespace + "server.exit"
)

// MethodLSPActivate (v0.1 minor addition) triggers the server-side
// language-server activation and reports its outcome (spec §5 lsp).
const MethodLSPActivate = Namespace + "lsp.activate"

// JSON-RPC 2.0 standard error codes (spec §6).
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

// Application-level error codes (spec §6).
const (
	ErrVersionMismatch = 1001
	ErrNotFound        = 1002
	ErrPathEscape      = 1003
	ErrProtocol        = 1004
)

// maxMessageSize bounds one protocol line. File contents travel base64-encoded
// inside the JSON envelope (spec §2), so the cap must fit the largest file the
// editor is expected to open; 16 MiB covers realistic sources with margin.
const maxMessageSize = 16 << 20

// Error is the JSON-RPC error object (spec §3).
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message)
}

// NewError builds an application-level or standard error object.
func NewError(code int, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// HandshakeParams is the handshake payload (spec §4.1).
type HandshakeParams struct {
	ClientVersion   string `json:"clientVersion"`
	ProtocolVersion int    `json:"protocolVersion"`
}

// Message is a JSON-RPC 2.0 envelope (spec §3). ID is nil for notifications
// and for server-initiated messages; a client request always carries an ID.
type Message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// IsNotification reports whether the message has no response id.
func (m Message) IsNotification() bool { return m.ID == nil }

// Encode renders the message as one newline-terminated JSON line (spec §2).
func (m Message) Encode() ([]byte, error) {
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// WriteMessage encodes and writes one message.
func WriteMessage(w io.Writer, m Message) error {
	data, err := m.Encode()
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// ReadMessage reads exactly one newline-delimited message. It fails on
// truncated lines (EOF mid-line) so callers can treat them as protocol
// violations rather than silent data loss (spec §4.6).
func ReadMessage(r io.Reader) (Message, error) {
	br := bufio.NewReader(r)
	line, err := br.ReadBytes('\n')
	if err != nil {
		return Message{}, fmt.Errorf("read message: %w", err)
	}
	var m Message
	if err := json.Unmarshal(bytesTrim(line), &m); err != nil {
		return Message{}, fmt.Errorf("decode message: %w", err)
	}
	return m, nil
}
