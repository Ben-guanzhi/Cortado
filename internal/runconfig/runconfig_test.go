package runconfig

import (
	"os"
	"path/filepath"
	"testing"

	"gide/internal/spring"
)

func TestLoadMissing(t *testing.T) {
	dir := t.TempDir()
	configs, err := Load(dir)
	if err != nil {
		t.Fatalf("Load missing file: %v", err)
	}
	if configs != nil {
		t.Fatalf("expected no configs, got %v", configs)
	}
}

func TestLoadAndWrite(t *testing.T) {
	dir := t.TempDir()
	config := spring.RunConfig{
		Name:         "web",
		MainClass:    "com.example.DemoApplication",
		Profiles:     []string{"prod"},
		JVMArguments: []string{"-Xmx512m"},
		Environment:  map[string]string{"SERVER_PORT": "8080"},
	}
	if err := Write(dir, []spring.RunConfig{config}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(loaded) != 1 {
		t.Fatalf("loaded %d configs", len(loaded))
	}
	if loaded[0].Name != config.Name || loaded[0].MainClass != config.MainClass {
		t.Fatalf("round-trip mismatch: %+v", loaded[0])
	}
	if len(loaded[0].Profiles) != 1 || loaded[0].Profiles[0] != "prod" {
		t.Fatalf("profiles lost: %+v", loaded[0])
	}
	if loaded[0].Environment["SERVER_PORT"] != "8080" {
		t.Fatalf("environment lost: %+v", loaded[0])
	}
	if _, err := os.Stat(filepath.Join(dir, ".gide", "run.json")); err != nil {
		t.Fatalf("team-shared file missing: %v", err)
	}
}

func TestLoadRejectsInvalid(t *testing.T) {
	dir := t.TempDir()
	path := ProjectFilePath(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"runConfigs":[{"name":"broken"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("expected validation error for entry without mainClass")
	}
	if err := os.WriteFile(path, []byte(`{not json`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("expected parse error")
	}
}
