package remoteproto

import (
	"strings"
	"testing"
)

// TestHandlerMethodVocabularyIsStable pins the remote protocol surface
// (ADR-0012 §4): these names travel on the wire between gide and gide-server,
// so renaming one is a protocol break.
func TestHandlerMethodVocabularyIsStable(t *testing.T) {
	want := []string{
		"remote.file.read", "remote.file.write", "remote.file.list", "remote.file.stat",
		"remote.lsp.request", "remote.lsp.activate",
		"remote.lsp.open", "remote.lsp.change", "remote.lsp.close",
		"remote.git.status", "remote.git.stage", "remote.git.commit", "remote.git.branches",
		"remote.git.checkout", "remote.git.log", "remote.git.stashes", "remote.git.stash",
		"remote.git.stashApply", "remote.git.stashPop", "remote.git.stashDrop",
		"remote.git.worktrees", "remote.git.addWorktree", "remote.git.removeWorktree",
	}

	got := HandlerMethods()
	if len(got) != len(want) {
		t.Fatalf("HandlerMethods has %d entries, want %d", len(got), len(want))
	}
	seen := make(map[string]bool, len(got))
	for i, method := range got {
		if method != want[i] {
			t.Fatalf("method[%d] = %q, want %q", i, method, want[i])
		}
		if seen[method] {
			t.Fatalf("duplicate method %q", method)
		}
		if !strings.HasPrefix(method, Namespace) {
			t.Fatalf("method %q is outside the namespace %q", method, Namespace)
		}
		seen[method] = true
	}
}

// TestNotificationsAreStable pins the server→client notifications.
func TestNotificationsAreStable(t *testing.T) {
	want := []string{
		"remote.git.progress", "remote.lsp.log",
		"remote.lsp.diagnostics", "remote.server.exit",
	}
	got := Notifications()
	if len(got) != len(want) {
		t.Fatalf("Notifications has %d entries, want %d", len(got), len(want))
	}
	for i, name := range got {
		if name != want[i] {
			t.Fatalf("notification[%d] = %q, want %q", i, name, want[i])
		}
	}
}
