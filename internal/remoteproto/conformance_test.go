package remoteproto

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// pipePair wires one Server over a net.Pipe, returning the client-side
// connection. The server runs Serve until shutdown or the test ends.
func pipePair(t *testing.T, root string, handlers map[string]Handler) net.Conn {
	t.Helper()
	client, serverEnd := net.Pipe()
	s := &Server{Root: root, Handlers: handlers}
	go func() {
		defer serverEnd.Close()
		_ = s.Serve(context.Background(), serverEnd, serverEnd)
	}()
	t.Cleanup(func() { client.Close() })
	return client
}

func sendMsg(t *testing.T, c net.Conn, m Message) {
	t.Helper()
	data, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write(data); err != nil {
		t.Fatal(err)
	}
}

func recvMsg(t *testing.T, c net.Conn) Message {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	br := bufio.NewReader(c)
	line, err := br.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	var m Message
	if err := json.Unmarshal(line, &m); err != nil {
		t.Fatalf("decode response %q: %v", line, err)
	}
	return m
}

func expectNoResponse(t *testing.T, c net.Conn) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	br := bufio.NewReader(c)
	if line, err := br.ReadBytes('\n'); err == nil {
		t.Fatalf("unexpected response for notification: %q", line)
	}
}

func id(n int) *int64 { v := int64(n); return &v }

// fileHandler is a minimal handler set for the conformance scenarios: it
// echoes read/write through ResolvePath so the sandbox is exercised for real.
func fileHandler(root string) map[string]Handler {
	probe := func(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
		var p struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, NewError(CodeInvalidParams, "bad params: %v", err)
		}
		resolved, err := ResolvePath(root, p.Path)
		if err != nil {
			return nil, NewError(ErrPathEscape, "%v", err)
		}
		data, err := os.ReadFile(resolved)
		if err != nil {
			return nil, NewError(ErrNotFound, "file not found: %s", p.Path)
		}
		// Payload shape follows spec §5: base64 content.
		encoded := base64.StdEncoding.EncodeToString(data)
		result, _ := json.Marshal(map[string]string{"content": encoded})
		return result, nil
	}
	return map[string]Handler{Namespace + "file.read": probe}
}

func TestConformanceHandshakeFirst(t *testing.T) {
	root := t.TempDir()
	c := pipePair(t, root, fileHandler(root))
	params, _ := json.Marshal(map[string]string{"path": filepath.Join(root, "x")})
	// A request before the handshake is a protocol violation (spec §4.2).
	sendMsg(t, c, Message{JSONRPC: "2.0", ID: id(1), Method: Namespace + "file.read",
		Params: json.RawMessage(params)})
	resp := recvMsg(t, c)
	if resp.Error == nil || resp.Error.Code != ErrProtocol {
		t.Fatalf("want error %d, got %+v", ErrProtocol, resp.Error)
	}
	if resp.ID == nil || *resp.ID != 1 {
		t.Fatalf("response id not paired: %+v", resp)
	}
}

func TestConformanceVersionMismatch(t *testing.T) {
	root := t.TempDir()
	c := pipePair(t, root, fileHandler(root))
	sendMsg(t, c, Message{JSONRPC: "2.0", ID: id(1), Method: MethodHandshake,
		Params: json.RawMessage(`{"clientVersion":"gide/0.1","protocolVersion":2}`)})
	resp := recvMsg(t, c)
	if resp.Error == nil || resp.Error.Code != ErrVersionMismatch {
		t.Fatalf("want error %d, got %+v", ErrVersionMismatch, resp.Error)
	}
	// A mismatched version must not poison the connection: retrying with
	// the right version succeeds.
	sendMsg(t, c, Message{JSONRPC: "2.0", ID: id(2), Method: MethodHandshake,
		Params: json.RawMessage(`{"clientVersion":"gide/0.1","protocolVersion":1}`)})
	resp = recvMsg(t, c)
	if resp.Error != nil {
		t.Fatalf("retry handshake should succeed, got %+v", resp.Error)
	}
}

func TestConformanceHandshakeAndEcho(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "a.txt")
	if err := os.WriteFile(target, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := pipePair(t, root, fileHandler(root))
	sendMsg(t, c, Message{JSONRPC: "2.0", ID: id(1), Method: MethodHandshake,
		Params: json.RawMessage(`{"clientVersion":"gide/0.1","protocolVersion":1}`)})
	resp := recvMsg(t, c)
	if resp.Error != nil {
		t.Fatalf("handshake failed: %+v", resp.Error)
	}
	var result struct {
		ProtocolVersion int `json:"protocolVersion"`
	}
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result.ProtocolVersion != ProtocolVersion {
		t.Fatalf("protocol version = %d", result.ProtocolVersion)
	}

	params, _ := json.Marshal(map[string]string{"path": target})

	sendMsg(t, c, Message{JSONRPC: "2.0", ID: id(7), Method: Namespace + "file.read",
		Params: json.RawMessage(params)})
	resp = recvMsg(t, c)
	if resp.Error != nil {
		t.Fatalf("file.read failed: %+v", resp.Error)
	}
	var fileResult struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(resp.Result, &fileResult); err != nil {
		t.Fatal(err)
	}
	if got, err := base64.StdEncoding.DecodeString(fileResult.Content); err != nil || strings.TrimSpace(string(got)) != "hello" {
		t.Fatalf("file.read result = %q", fileResult.Content)
	}
	if resp.ID == nil || *resp.ID != 7 {
		t.Fatalf("response id not paired: %+v", resp)
	}
}

func TestConformanceIDPairing(t *testing.T) {
	root := t.TempDir()
	c := pipePair(t, root, fileHandler(root))
	handshake(t, c)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			sendMsg(t, c, Message{JSONRPC: "2.0", ID: id(n), Method: MethodPing,
				Params: json.RawMessage(`{}`)})
			resp := recvMsg(t, c)
			if resp.Error != nil {
				t.Errorf("ping %d: %+v", n, resp.Error)
			}
			if resp.Method != Namespace+"server.pong" {
				t.Errorf("ping %d: want pong notification, got %+v", n, resp)
			}
		}(i)
	}
	wg.Wait()
}

func handshake(t *testing.T, c net.Conn) {
	t.Helper()
	sendMsg(t, c, Message{JSONRPC: "2.0", ID: id(0), Method: MethodHandshake,
		Params: json.RawMessage(`{"clientVersion":"gide/0.1","protocolVersion":1}`)})
	if resp := recvMsg(t, c); resp.Error != nil {
		t.Fatalf("handshake failed: %+v", resp.Error)
	}
}

func TestConformanceUnknownMethod(t *testing.T) {
	root := t.TempDir()
	c := pipePair(t, root, fileHandler(root))
	handshake(t, c)
	sendMsg(t, c, Message{JSONRPC: "2.0", ID: id(1), Method: Namespace + "nope",
		Params: json.RawMessage(`{}`)})
	resp := recvMsg(t, c)
	if resp.Error == nil || resp.Error.Code != CodeMethodNotFound {
		t.Fatalf("want error %d, got %+v", CodeMethodNotFound, resp.Error)
	}
}

func TestConformancePathEscape(t *testing.T) {
	root := t.TempDir()
	c := pipePair(t, root, fileHandler(root))
	handshake(t, c)
	params, _ := json.Marshal(map[string]string{
		"path": filepath.Join(root, "..", "secret")})
	// ".." traversal must be rejected with 1003 before the handler runs.
	sendMsg(t, c, Message{JSONRPC: "2.0", ID: id(1), Method: Namespace + "file.read",
		Params: json.RawMessage(params)})
	resp := recvMsg(t, c)
	if resp.Error == nil || resp.Error.Code != ErrPathEscape {
		t.Fatalf("want error %d, got %+v", ErrPathEscape, resp.Error)
	}
	// A relative path is rejected the same way (spec §7.1).
	params, _ = json.Marshal(map[string]string{"path": "relative.txt"})
	sendMsg(t, c, Message{JSONRPC: "2.0", ID: id(2), Method: Namespace + "file.read",
		Params: json.RawMessage(params)})
	resp = recvMsg(t, c)
	if resp.Error == nil || resp.Error.Code != ErrPathEscape {
		t.Fatalf("want error %d for relative path, got %+v", ErrPathEscape, resp.Error)
	}
}

func TestConformanceNotificationNoResponse(t *testing.T) {
	root := t.TempDir()
	c := pipePair(t, root, fileHandler(root))
	handshake(t, c)
	// Notifications never get a response (spec §3).
	sendMsg(t, c, Message{JSONRPC: "2.0", Method: Namespace + "git.progress",
		Params: json.RawMessage(`{"operation":"pull"}`)})
	expectNoResponse(t, c)
	// And the channel stays usable afterwards: a missing file must still be
	// served with 1002, not a transport failure.
	params, _ := json.Marshal(map[string]string{"path": filepath.Join(root, "x")})
	sendMsg(t, c, Message{JSONRPC: "2.0", ID: id(1), Method: Namespace + "file.read",
		Params: json.RawMessage(params)})
	resp := recvMsg(t, c)
	if resp.Error == nil || resp.Error.Code != ErrNotFound {
		t.Fatalf("request after a notification must still be served, got %+v", resp.Error)
	}
}

func TestConformanceShutdownRejectsRequests(t *testing.T) {
	root := t.TempDir()
	c := pipePair(t, root, fileHandler(root))
	handshake(t, c)
	// shutdown is a notification: no response, then the exit notification.
	sendMsg(t, c, Message{JSONRPC: "2.0", Method: MethodShutdown})
	exit := recvMsg(t, c)
	if exit.Method != Namespace+"server.exit" || exit.ID != nil {
		t.Fatalf("want %s notification, got %+v", Namespace+"server.exit", exit)
	}
	// Any request after shutdown is rejected (spec §4.5).
	sendMsg(t, c, Message{JSONRPC: "2.0", ID: id(9), Method: Namespace + "git.status",
		Params: json.RawMessage(`{}`)})
	resp := recvMsg(t, c)
	if resp.Error == nil || resp.Error.Code != ErrProtocol {
		t.Fatalf("want error %d after shutdown, got %+v", ErrProtocol, resp.Error)
	}
}

func TestResolvePath(t *testing.T) {
	root := t.TempDir()
	write := func(rel string) string {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write("src/Main.java")

	cases := []struct {
		name    string
		path    string
		wantErr bool
	}{
		{"inside root", good, false},
		{"root itself", root, false},
		{"nested", filepath.Join(root, "src", "..", "src", "Main.java"), false},
		{"dot-dot escape", filepath.Join(root, "..", "elsewhere"), true},
		{"absolute outside", filepath.Join(os.TempDir(), "x"), true},
		{"relative", "src/Main.java", true},
		{"empty", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ResolvePath(root, tc.path)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ResolvePath(%q) err = %v, wantErr %v", tc.path, err, tc.wantErr)
			}
		})
	}

	t.Run("symlink escape", func(t *testing.T) {
		// A symlink inside the root pointing outside must be rejected.
		link := filepath.Join(root, "link")
		if err := os.Symlink(filepath.Join(os.TempDir(), "outside"), link); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
		if _, err := ResolvePath(root, link); err == nil {
			t.Fatal("symlink escape accepted")
		}
	})

	t.Run("resolve paths", func(t *testing.T) {
		if _, err := ResolvePaths(root, []string{good, filepath.Join(root, "..", "x")}); err == nil {
			t.Fatal("ResolvePaths accepted an escaping path")
		}
	})
}

func TestCodecRoundTrip(t *testing.T) {
	m := Message{JSONRPC: "2.0", ID: id(5), Method: Namespace + "file.read",
		Params: json.RawMessage(`{"path":"a"}`), Result: json.RawMessage(`"ok"`)}
	data, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Fatal("message must be newline-terminated")
	}
	// A notification never carries an id on the wire.
	notif := Message{JSONRPC: "2.0", Method: Namespace + "ping"}
	data, _ = notif.Encode()
	var decoded Message
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.ID != nil {
		t.Fatalf("notification id leaked: %+v", decoded)
	}
}
