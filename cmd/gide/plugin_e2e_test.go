package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gide/internal/pluginregistry"
	"gide/internal/pluginruntime"
)

// TestPluginRealSidecarSpawn verifies the full host path against a real
// child process: registry -> spawn -> handshake -> contributions ->
// execute -> output. The sidecar is a tiny compiled program speaking the
// v1 protocol (docs/spec/plugin-protocol.md).
func TestPluginRealSidecarSpawn(t *testing.T) {
	if testing.Short() {
		t.Skip("real sidecar spawn requires building a helper binary")
	}
	project := t.TempDir()
	sidecarDir := t.TempDir()
	sidecarPath := filepath.Join(sidecarDir, "sidecar.exe")
	source := `package main

import (
	"bufio"
	"encoding/json"
	"os"
)

func writeMsg(w *bufio.Writer, raw map[string]any) {
	data, _ := json.Marshal(raw)
	_, _ = w.Write(data)
	_, _ = w.WriteString("\n")
	_ = w.Flush()
}

func main() {
	stdin := bufio.NewScanner(os.Stdin)
	stdin.Buffer(make([]byte, 0, 1024), 64<<10)
	stdout := bufio.NewWriter(os.Stdout)
	for stdin.Scan() {
		var request map[string]any
		if err := json.Unmarshal(stdin.Bytes(), &request); err != nil {
			continue
		}
		method, _ := request["method"].(string)
		switch method {
		case "host.hello":
			writeMsg(stdout, map[string]any{
				"jsonrpc": "2.0", "method": "plugin.hello",
				"params": map[string]any{"protocolVersion": 1, "name": "real-sidecar"},
			})
			writeMsg(stdout, map[string]any{
				"jsonrpc": "2.0", "method": "plugin.contributions",
				"params": map[string]any{"commands": []map[string]string{
					{"id": "ping", "title": "Ping"},
				}},
			})
		case "host.execute":
			writeMsg(stdout, map[string]any{
				"jsonrpc": "2.0", "method": "plugin.execute", "id": request["id"],
				"params": map[string]any{"ok": true, "output": "hello from a real process", "truncated": false},
			})
		case "host.shutdown":
			return
		}
	}
}
`
	if err := os.MkdirAll(sidecarDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sourcePath := filepath.Join(sidecarDir, "main.go")
	if err := os.WriteFile(sourcePath, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-o", sidecarPath, sourcePath)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build sidecar: %v: %s", err, out)
	}

	registry := fmt.Sprintf(`{"extensions":{"real-sidecar":{"command":%q,"args":[]}}}`, sidecarPath)
	if err := os.MkdirAll(filepath.Join(project, ".gide"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".gide", "extensions.json"), []byte(registry), 0o600); err != nil {
		t.Fatal(err)
	}

	loaded, err := pluginregistry.Load(project)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 1 || loaded[0].Name != "real-sidecar" {
		t.Fatalf("registry = %+v", loaded)
	}

	runtime := pluginruntime.New()
	defer func() { _ = runtime.Close(context.Background()) }()
	if err := runtime.Load(context.Background(), project); err != nil {
		t.Fatal(err)
	}
	commands := runtime.Commands()
	if len(commands) != 1 {
		t.Fatalf("contributed commands = %+v", commands)
	}
	output, err := runtime.Execute(context.Background(), commands[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "hello from a real process") {
		t.Fatalf("output = %q", output)
	}
	// Registry also drives the CLI view.
	var stdout strings.Builder
	if err := runPlugin(context.Background(), []string{"list", project}, &stdout, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "real-sidecar:") {
		t.Fatalf("plugin list = %q", stdout.String())
	}
}
