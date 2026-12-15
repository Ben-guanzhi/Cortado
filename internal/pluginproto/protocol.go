// Package pluginproto defines the host <-> plugin sidecar protocol
// (docs/spec/plugin-protocol.md v1): newline-delimited JSON-RPC 2.0 over
// stdio. The protocol is versioned explicitly during the host.hello
// handshake; additions are minor, removals or semantic changes are major.
package pluginproto

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// ProtocolVersion is the current sidecar protocol version (spec §8).
const ProtocolVersion = 1

// Message envelope shared by host and sidecar.
type Message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// NewMessage builds a marshalled outbound message.
func NewMessage(id *int64, method string, params any) ([]byte, error) {
	var raw json.RawMessage
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("marshal %s params: %w", method, err)
		}
		raw = data
	}
	message := Message{JSONRPC: "2.0", ID: id, Method: method, Params: raw}
	data, err := json.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("marshal %s: %w", method, err)
	}
	return append(data, '\n'), nil
}

// ErrMalformed is a decode-level protocol violation.
var ErrMalformed = errors.New("plugin protocol: malformed message")

// MaxLineBytes bounds one message line: a hostile or buggy sidecar cannot
// grow host memory without bound. Lines past the cap kill the sidecar
// (protocol violation); they are never buffered further. The cap is 4x
// MaxOutputBytes to leave room for JSON escaping inflation on a
// legitimately truncated output line.
const MaxLineBytes = 4 * MaxOutputBytes

// NewScanner wraps a sidecar stdout with the protocol line cap.
func NewScanner(reader io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 4*1024), MaxLineBytes)
	return scanner
}

// ReadMessage decodes one newline-delimited JSON-RPC message. A final line
// without a trailing newline is accepted (the sidecar may exit right
// after writing it); lines beyond MaxLineBytes fail with ErrLineTooLong.
func ReadMessage(scanner *bufio.Scanner) (*Message, error) {
	for {
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				if errors.Is(err, bufio.ErrTooLong) {
					return nil, ErrLineTooLong
				}
				return nil, err
			}
			return nil, io.EOF
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			continue // blank lines between messages are ignored
		}
		var message Message
		if err := json.Unmarshal(line, &message); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrMalformed, err)
		}
		if message.JSONRPC != "2.0" {
			return nil, fmt.Errorf("%w: jsonrpc must be 2.0", ErrMalformed)
		}
		return &message, nil
	}
}

// ErrLineTooLong signals a message line beyond MaxLineBytes.
var ErrLineTooLong = errors.New("plugin protocol: message line too long")

// ---------- host.hello / plugin.hello ----------

// HelloParams carries the host's identity during the handshake.
type HelloParams struct {
	ProtocolVersion int    `json:"protocolVersion"`
	App             string `json:"app"`
	AppVersion      string `json:"appVersion"`
}

// PluginInfo declares the sidecar's protocol compatibility.
type PluginInfo struct {
	Name            string `json:"name"`
	Version         string `json:"version"`
	ProtocolVersion int    `json:"protocolVersion"`
}

// ErrProtocolMismatch is returned when the sidecar speaks another protocol
// generation; the host must never continue with it.
var ErrProtocolMismatch = errors.New("plugin protocol version mismatch")

// ---------- plugin.contributions ----------

// Contribution is one registered command.
type Contribution struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Detail is optional secondary text for the Search Everywhere box.
	Detail string `json:"detail,omitempty"`
}

// ContributionsParams carries the command contribution set.
type ContributionsParams struct {
	Commands []Contribution `json:"commands"`
}

// ---------- host.execute ----------

// ExecuteParams asks the sidecar to run one command.
type ExecuteParams struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

// ExecuteResult reports execution outcome. Output is capped by the sidecar
// contract (spec §4.3); the host enforces a hard bound regardless.
type ExecuteResult struct {
	OK     bool   `json:"ok"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

// MaxOutputBytes is the hard bound on plugin output before it is truncated.
const MaxOutputBytes = 64 * 1024
