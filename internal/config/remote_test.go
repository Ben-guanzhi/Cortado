package config

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestAddRemoteRecordsConnectionInfo verifies the P3-3 connection-info
// record: remote projects appear in both recent and remote lists, dedupe,
// keep the cap, and IsRemote recognizes them.
func TestAddRemoteRecordsConnectionInfo(t *testing.T) {
	config := Config{RecentProjects: []string{"/a"}}
	config = AddRemote(config, "/b")
	if len(config.RecentProjects) != 2 || config.RecentProjects[0] != "/b" {
		t.Fatalf("recent after remote = %v", config.RecentProjects)
	}
	if len(config.RemoteProjects) != 1 || config.RemoteProjects[0] != "/b" {
		t.Fatalf("remote projects = %v", config.RemoteProjects)
	}
	if !config.IsRemote("/b") {
		t.Fatal("IsRemote(/b) = false")
	}
	if config.IsRemote("/a") {
		t.Fatal("IsRemote(/a) = true for a local-only project")
	}
	// Reopening the same project does not duplicate.
	config = AddRemote(config, "/b")
	if len(config.RemoteProjects) != 1 {
		t.Fatalf("remote projects after reopen = %v", config.RemoteProjects)
	}
	// Cap applies to the remote list as well.
	for i := 0; i < 15; i++ {
		config = AddRemote(config, filepath.Join("p", string(rune('a'+i))))
	}
	if len(config.RemoteProjects) > 10 {
		t.Fatalf("remote projects exceed cap: %v", config.RemoteProjects)
	}
}

// TestRemoteProjectsNormalizeDropsOrphans verifies normalize keeps remote
// entries only while they stay recent (a project removed from recents
// cannot be reopened through the UI).
func TestRemoteProjectsNormalizeDropsOrphans(t *testing.T) {
	config := Config{
		RecentProjects: []string{"/a", "/b"},
		RemoteProjects: []string{"/b", "", "/b", "/gone"},
	}
	if err := config.normalize(); err != nil {
		t.Fatal(err)
	}
	if len(config.RemoteProjects) != 1 || config.RemoteProjects[0] != "/b" {
		t.Fatalf("remote after normalize = %v", config.RemoteProjects)
	}
}

// TestOldConfigWithoutRemoteProjects loads a configuration written before
// remote development (P3-3): the missing field defaults to empty and the
// project opens in local mode (no migration required).
func TestOldConfigWithoutRemoteProjects(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"recentProjects":["/legacy"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewJSONStore(path).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if loaded.IsRemote("/legacy") {
		t.Fatal("old config marked a local project as remote")
	}
	if err := loaded.normalize(); err != nil {
		t.Fatal(err)
	}
	if len(loaded.RemoteProjects) != 0 {
		t.Fatalf("remote projects = %v", loaded.RemoteProjects)
	}
}
