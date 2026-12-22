package mcpconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sprintfIndex(i int) string {
	return fmt.Sprintf("%02d", i)
}

// isolatedHome points os.UserHomeDir at a temp directory for one test.
func isolatedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	return home
}

func TestLoadMergesLevelsAndProjectOverridesUser(t *testing.T) {
	home := isolatedHome(t)
	project := t.TempDir()

	if err := os.MkdirAll(filepath.Join(home, ".gide"), 0o755); err != nil {
		t.Fatal(err)
	}
	userJSON := `{"mcpServers":{
		"user-tool": {"command": "uvx", "args": ["tool"]},
		"shared": {"command": "user-cmd"}
	}}`
	if err := os.WriteFile(filepath.Join(home, ".gide", "mcp.json"), []byte(userJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	projectJSON := `{"mcpServers":{
		"shared": {"command": "project-cmd"},
		"project-tool": {"command": "npx", "args": ["-y", "pkg"], "env": {"TOKEN": "secret"}}
	}}`
	if err := os.MkdirAll(filepath.Join(project, ".gide"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".gide", "mcp.json"), []byte(projectJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	servers, err := Load(project)
	if err != nil {
		t.Fatal(err)
	}
	byName := make(map[string]Server, len(servers))
	for _, server := range servers {
		byName[server.Name] = server
	}
	if len(servers) != 3 {
		t.Fatalf("servers = %v", servers)
	}
	if byName["shared"].Command != "project-cmd" {
		t.Fatalf("project entry must override user entry, got %q", byName["shared"].Command)
	}
	if byName["user-tool"].Command != "uvx" {
		t.Fatalf("user-only entry lost: %+v", byName["user-tool"])
	}
	if byName["project-tool"].Env["TOKEN"] != "secret" {
		t.Fatalf("env preserved: %+v", byName["project-tool"])
	}
}

func TestLoadMissingFilesYieldEmpty(t *testing.T) {
	isolatedHome(t)
	servers, err := Load(t.TempDir())
	if err != nil || len(servers) != 0 {
		t.Fatalf("servers = %v, err = %v", servers, err)
	}
}

func TestLoadRejectsMalformedAndUnsafeEntries(t *testing.T) {
	isolatedHome(t)
	project := t.TempDir()

	cases := []struct {
		name string
		body string
		want string
	}{
		{"malformed json", `{"mcpServers":`, "parse"},
		{"empty name", `{"mcpServers": {"": {"command": "x"}}}`, "name must match"},
		{"missing command", `{"mcpServers": {"tool": {"args": []}}}`, "command is required"},
		{"http transport", `{"mcpServers": {"tool": {"url": "http://localhost"}}}`, "http transport is not supported"},
		{"too many args", `{"mcpServers": {"tool": {"command": "x", "args": ["` + strings.Repeat("a", 4097) + `"]}}}`, "exceeds"},
		{"bad env key", `{"mcpServers": {"tool": {"command": "x", "env": {"": "v"}}}}`, "environment key"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			path := filepath.Join(project, ".gide", "mcp.json")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(testCase.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(project); err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("err = %v, want %q", err, testCase.want)
			}
		})
	}
}

func TestLoadEnforcesRegistryCap(t *testing.T) {
	isolatedHome(t)
	project := t.TempDir()
	path := filepath.Join(project, ".gide", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"mcpServers":{`
	for i := 0; i < maxServers; i++ {
		body += `"tool` + sprintfIndex(i) + `": {"command": "x"},`
	}
	body += `"overflow": {"command": "y"}}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(project); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Fatalf("err = %v", err)
	}
}
