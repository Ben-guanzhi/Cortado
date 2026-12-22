package mcpconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func repeatJSON(entry string, count int) string {
	quoted := make([]string, count)
	for index := range quoted {
		quoted[index] = entry
	}
	return strings.Join(quoted, ",")
}

// repeatEnvJSON builds N distinct env entries so duplicate-key collapsing
// cannot hide the per-entry cap.
func repeatEnvJSON(count int) string {
	entries := make([]string, count)
	for index := range entries {
		entries[index] = `"` + sprintfIndex(index) + `": "v"`
	}
	return strings.Join(entries, ",")
}

func TestLoadRejectsOversizedFile(t *testing.T) {
	home := isolatedHome(t)
	// A registry larger than the cap must be rejected before parsing.
	path := filepath.Join(home, ".gide", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"mcpServers": {"x": {"command": "npx"}}}`+strings.Repeat(" ", maxRegistryBytes)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(t.TempDir()); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversized registry must be rejected, got %v", err)
	}
}

func TestLoadRejectsUnboundedFields(t *testing.T) {
	home := isolatedHome(t)
	path := filepath.Join(home, ".gide", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	entries := []struct {
		name     string
		registry string
	}{
		{"long command", `{"mcpServers": {"a": {"command": "` + strings.Repeat("x", maxCommandLength+1) + `"}}}`},
		{"long env key", `{"mcpServers": {"a": {"command": "uv", "env": {"` + strings.Repeat("k", maxEnvKeyLength+1) + `": "v"}}}}`},
		{"65 args", `{"mcpServers": {"a": {"command": "uv", "args": [` + repeatJSON(`"arg"`, 65) + `]}}}`},
		{"33 env entries", `{"mcpServers": {"a": {"command": "uv", "env": {` + repeatEnvJSON(33) + `}}}}`},
		{"65-char name", `{"mcpServers": {"` + strings.Repeat("n", 65) + `": {"command": "uv"}}}`},
		{"newline name", `{"mcpServers": {"bad\nname": {"command": "uv"}}}`},
	}
	for _, entry := range entries {
		if err := os.WriteFile(path, []byte(entry.registry), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(t.TempDir()); err == nil {
			t.Fatalf("%s must be rejected", entry.name)
		}
	}
	// Boundary values are accepted.
	if err := os.WriteFile(path, []byte(`{"mcpServers": {
		"a": {"command": "`+strings.Repeat("x", maxCommandLength)+`"},
		"b": {"command": "uv", "args": [`+repeatJSON(`"arg"`, 64)+`]},
		"c": {"command": "uv", "env": {`+repeatEnvJSON(32)+`}}}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	servers, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("boundary values must be accepted: %v", err)
	}
	if len(servers) != 3 {
		t.Fatalf("servers = %d", len(servers))
	}
}

func TestLoadMarksProjectLevel(t *testing.T) {
	home := isolatedHome(t)
	if err := os.MkdirAll(filepath.Join(home, ".gide"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gide", "mcp.json"), []byte(`{"mcpServers": {"user-srv": {"command": "uv"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".gide"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".gide", "mcp.json"), []byte(`{"mcpServers": {"proj-srv": {"command": "npx"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	servers, err := Load(project)
	if err != nil {
		t.Fatal(err)
	}
	levels := map[string]string{}
	for _, server := range servers {
		levels[server.Name] = server.Level
	}
	if levels["user-srv"] != "user" || levels["proj-srv"] != "project" {
		t.Fatalf("levels = %v", levels)
	}
}
