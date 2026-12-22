package pluginregistry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeRegistry(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// redirectHome points ~/.gide at a temp directory for the duration.
func redirectHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home) // Windows: os.UserHomeDir reads USERPROFILE
	t.Setenv("USERPROFILE", home)
	return filepath.Join(home, ".gide", "extensions.json")
}

func TestLoadMissingFiles(t *testing.T) {
	project := t.TempDir()
	extensions, err := Load(project)
	if err != nil || len(extensions) != 0 {
		t.Fatalf("Load = %+v, %v", extensions, err)
	}
	userPath := redirectHome(t)
	if _, err := os.Stat(userPath); err == nil {
		t.Fatal("user registry should not exist")
	}
}

func TestLoadMergesUserAndProject(t *testing.T) {
	userPath := redirectHome(t)
	writeRegistry(t, userPath,
		`{"extensions":{"user-plugin":{"command":"up"}}}`)
	project := t.TempDir()
	writeRegistry(t, ProjectFilePath(project),
		`{"extensions":{"user-plugin":{"command":"pp"},"proj-plugin":{"command":"pc"}}}`)
	extensions, err := Load(project)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Extension{}
	for _, extension := range extensions {
		byName[extension.Name] = extension
	}
	if len(byName) != 2 {
		t.Fatalf("merged = %+v", byName)
	}
	if byName["user-plugin"].Command != "pp" {
		t.Fatalf("project override lost: %+v", byName)
	}
}

func TestLoadRejectsMalformed(t *testing.T) {
	redirectHome(t)
	cases := []struct {
		name    string
		content string
	}{
		{"invalid json", `{"extensions":`},
		{"bad name", `{"extensions":{"UPPER":{"command":"x"}}}`},
		{"empty command", `{"extensions":{"p":{"command":""}}}`},
		{"oversized file", strings.Repeat("x", 1<<20)},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			userPath := redirectHome(t)
			writeRegistry(t, userPath, test.content)
			if _, err := Load(t.TempDir()); err == nil {
				t.Fatal("malformed registry must be an error")
			}
		})
	}
}

func TestValidateBoundaries(t *testing.T) {
	project := t.TempDir()
	args := make([]string, 65)
	for i := range args {
		args[i] = "a"
	}
	argsJSON, _ := json.Marshal(args)
	writeRegistry(t, ProjectFilePath(project),
		`{"extensions":{"p":{"command":"c","args":`+string(argsJSON)+`}}}`)
	if _, err := Load(project); err == nil {
		t.Fatal("too many args must be rejected")
	}
	writeRegistry(t, ProjectFilePath(project),
		`{"extensions":{"p":{"command":"c","env":{"BAD-KEY":"v"}}}}`)
	if _, err := Load(project); err == nil {
		t.Fatal("invalid env key must be rejected")
	}
	extensions := make([]string, 17)
	for i := range extensions {
		extensions[i] = `"` + string(rune('a'+i)) + `":{"command":"c"}`
	}
	writeRegistry(t, ProjectFilePath(project),
		`{"extensions":{`+strings.Join(extensions, ",")+`}}}`)
	if _, err := Load(project); err == nil {
		t.Fatal("too many extensions must be rejected")
	}
	// Boundary size: exactly at the 1 MiB cap is allowed (plus valid entry).
	header := `{"extensions":{"p":{"command":"c"}}}`
	writeRegistry(t, ProjectFilePath(project), header+strings.Repeat(" ", 1<<20-len(header)))
	if _, err := Load(project); err != nil {
		t.Fatalf("boundary size accepted: %v", err)
	}
}
