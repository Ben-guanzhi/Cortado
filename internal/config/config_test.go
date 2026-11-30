package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gide/internal/spring"
)

func TestJSONStoreRoundTripAndSeparateKeymap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings", "config.json")
	store := NewJSONStore(path)
	want := Defaults()
	want.Theme = "IDEA"
	want.ThemeColors = map[string]string{"keyword": "#123456"}
	want.Keymap = map[string]string{"Save": "Ctrl+Shift+F2"}
	project := filepath.Join(t.TempDir(), "one")
	want.RecentProjects = []string{project}
	want.RunConfigs[project] = []spring.RunConfig{{Name: "Local", MainClass: "com.example.App", Environment: map[string]string{}}}
	if err := store.Save(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Theme != want.Theme || got.RecentProjects[0] != want.RecentProjects[0] || got.Keymap["Save"] != want.Keymap["Save"] || len(got.RunConfigs[want.RecentProjects[0]]) != 1 {
		t.Fatalf("config = %#v", got)
	}
	content, err := os.ReadFile(filepath.Join(filepath.Dir(path), "keymap.json"))
	if err != nil || !strings.Contains(string(content), "Ctrl+Shift+F2") {
		t.Fatalf("keymap file = %q, %v", content, err)
	}
}

func TestJSONStoreCorruptionFallsBackWithoutLosingValidKeymap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "keymap.json"), []byte(`{"Save":"Ctrl+Shift+F2"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewJSONStore(path).Load(context.Background())
	if err == nil {
		t.Fatal("corruption should be reported")
	}
	if got.Theme != "Dark" || got.Keymap["Save"] != "Ctrl+Shift+F2" {
		t.Fatalf("fallback = %#v", got)
	}
}

func TestJSONStoreRejectsInvalidSettings(t *testing.T) {
	store := NewJSONStore(filepath.Join(t.TempDir(), "config.json"))
	tests := []Config{
		{Theme: "Unknown"},
		{Theme: "Dark", ThemeColors: map[string]string{"keyword": "invalid"}},
		{Theme: "Dark", Keymap: map[string]string{"Save": "Ctrl+G"}},
		{Theme: "Dark", Keymap: map[string]string{"Unknown": "Ctrl+X"}},
		{Theme: "Dark", RunConfigs: map[string][]spring.RunConfig{"/project": {{Name: "", MainClass: "App"}}}},
	}
	for index, value := range tests {
		if err := store.Save(context.Background(), value); err == nil {
			t.Fatalf("invalid config %d accepted", index)
		}
	}
}

func TestAddRecentDeduplicatesAndLimits(t *testing.T) {
	got := Defaults()
	for index := 0; index < 15; index++ {
		got = AddRecent(got, string(rune('a'+index)))
	}
	got = AddRecent(got, "a")
	if len(got.RecentProjects) != 10 || got.RecentProjects[0] != "a" {
		t.Fatalf("recent = %#v", got.RecentProjects)
	}
}

func TestRunConfigStoreUpdatesPreserveOtherSettings(t *testing.T) {
	store := NewJSONStore(filepath.Join(t.TempDir(), "config.json"))
	initial := Defaults()
	initial.Theme = "Light"
	if err := store.Save(context.Background(), initial); err != nil {
		t.Fatal(err)
	}
	configs := NewRunConfigStore(store, "/project")
	if err := configs.Save(context.Background(), []spring.RunConfig{{Name: "Local", MainClass: "App", Environment: map[string]string{}}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := configs.Load(context.Background())
	if err != nil || len(loaded) != 1 {
		t.Fatalf("configs = %#v, %v", loaded, err)
	}
	settings, err := store.Load(context.Background())
	if err != nil || settings.Theme != "Light" {
		t.Fatalf("settings = %#v, %v", settings, err)
	}
}

func TestJSONStoreHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store := NewJSONStore(filepath.Join(t.TempDir(), "config.json"))
	if _, err := store.Load(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Load error = %v", err)
	}
	if err := store.Save(ctx, Defaults()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Save error = %v", err)
	}
}
