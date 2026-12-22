package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunMCPListPrintsRegistry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	project := t.TempDir()
	registry := `{"mcpServers":{
		"spring-tools": {"command": "npx", "args": ["-y", "@vscode/spring-boot"]},
		"local-tool": {"command": "uvx", "env": {"TOKEN": "s3cret"}}
	}}`
	if err := os.MkdirAll(filepath.Join(project, ".gide"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".gide", "mcp.json"), []byte(registry), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	if err := runMCP(context.Background(), []string{"list", project}, &stdout, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	output := stdout.String()
	if !contains(output, "spring-tools [project]: npx") || !contains(output, `"-y"`) {
		t.Fatalf("registry output = %q", output)
	}
	// Environment values must never be printed.
	if contains(output, "s3cret") {
		t.Fatalf("registry leaked an env value: %q", output)
	}
	if !contains(output, "env={1 keys}") {
		t.Fatalf("env key count missing: %q", output)
	}
}

func TestRunMCPValidate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".gide"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".gide", "mcp.json"), []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	if err := runMCP(context.Background(), []string{"validate", project}, &stdout, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if !contains(stdout.String(), "mcp registry: OK") {
		t.Fatalf("validate output = %q", stdout.String())
	}
}

func TestRunMCPRejectsUnsafeRegistry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".gide"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".gide", "mcp.json"), []byte(`{"mcpServers":{"tool":{"url":"http://x"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := runMCP(context.Background(), []string{"validate", project}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !contains(err.Error(), "http transport") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunMCPRequiresSubcommand(t *testing.T) {
	if err := runMCP(context.Background(), nil, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("missing subcommand must fail")
	}
}

func contains(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}
