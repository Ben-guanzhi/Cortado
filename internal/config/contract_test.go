package config

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestLegacyConfigWithoutNewerFieldsLoads is the backwards-compatibility
// fixture (ADR-0012 §4): a config.json written before later fields existed must
// keep loading. Every future field must be additive and omitempty, or this test
// is the place where that breaks first.
func TestLegacyConfigWithoutNewerFieldsLoads(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "legacy-config.json"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := NewJSONStore(path).Load(context.Background())
	if err != nil {
		t.Fatalf("legacy config rejected: %v", err)
	}
	if cfg.Theme != "IDEA" {
		t.Fatalf("theme = %q, want IDEA", cfg.Theme)
	}
	if len(cfg.RecentProjects) != 1 || cfg.RecentProjects[0] != "/legacy/one" {
		t.Fatalf("recentProjects = %#v", cfg.RecentProjects)
	}
	if cfg.ThemeColors["keyword"] != "#123456" {
		t.Fatalf("themeColors = %#v", cfg.ThemeColors)
	}
	// Fields added after this fixture must default to empty, not to a zero that
	// later code mistakes for "explicitly set".
	if len(cfg.RemoteProjects) != 0 {
		t.Fatalf("remoteProjects = %#v, want empty", cfg.RemoteProjects)
	}
	// modules gains built-in defaults during normalize; the invariant worth
	// pinning is that it is always a usable map, never nil.
	if cfg.Modules == nil {
		t.Fatal("modules map is nil after load")
	}
}
