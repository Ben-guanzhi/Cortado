package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunPluginListPrintsRegistry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	project := t.TempDir()
	registry := `{"extensions":{
		"spring-boot-tools": {"command": "npx", "args": ["-y", "@example/spring-tools"]},
		"local-tool": {"command": "uvx", "env": {"TOKEN": "s3cret"}}
	}}`
	if err := os.MkdirAll(filepath.Join(project, ".gide"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".gide", "extensions.json"), []byte(registry), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	if err := runPlugin(context.Background(), []string{"list", project}, &stdout, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	output := stdout.String()
	if !contains(output, "spring-boot-tools: npx") || !contains(output, `"-y"`) {
		t.Fatalf("registry output = %q", output)
	}
	// Environment values must never be printed.
	if contains(output, "s3cret") {
		t.Fatalf("registry leaked an env value: %q", output)
	}
}

func TestRunPluginValidate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".gide"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".gide", "extensions.json"), []byte(`{"extensions":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	if err := runPlugin(context.Background(), []string{"validate", project}, &stdout, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "plugin registry: OK") {
		t.Fatalf("validate output = %q", stdout.String())
	}
}
