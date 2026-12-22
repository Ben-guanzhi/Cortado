package viewmodel

import "testing"

// The additions below are V2/V4/V5/V6 of the GUI-session proposal: they extend
// Status and add neutral types, so the fixtures pin both the new behaviour and
// the promise that nothing already in use changed meaning.

// TestLegacyStatusFieldsKeepTheirMeaning is the backwards-compatibility
// fixture: a status written before the additions existed still says the same
// thing, and the new fields default to "nothing to show" rather than to a value
// a renderer would draw.
func TestLegacyStatusFieldsKeepTheirMeaning(t *testing.T) {
	status := Status{
		Project: "cortado",
		Branch:  "main",
		Dirty:   true,
		Path:    "src/a.java",
		Line:    3,
		Column:  7,
		Message: "saved",
	}
	if status.Project != "cortado" || status.Branch != "main" || !status.Dirty ||
		status.Path != "src/a.java" || status.Line != 3 || status.Column != 7 ||
		status.Message != "saved" {
		t.Fatalf("legacy fields changed: %+v", status)
	}
	// The zero values must be inert: an adapter that does not know about the new
	// fields must not paint a stray "off" or a fake "0 ahead".
	if status.LSP != "" || status.LSPLabel != "" || status.Ahead != 0 || status.Behind != 0 ||
		status.Modified != 0 || status.Build != "" || status.Run != "" {
		t.Fatalf("new fields are not inert: %+v", status)
	}
}

func TestLSPStateSpellingIsStable(t *testing.T) {
	// The spelling is what the status bar shows and what a test compares, so a
	// rename is a breaking change (ADR-0012 §4).
	want := map[LSPState]string{
		LSPOff:        "off",
		LSPActivating: "activating",
		LSPReady:      "ready",
		LSPFailed:     "failed",
		LSPState(""):  "",
	}
	for state, spelling := range want {
		if string(state) != spelling {
			t.Errorf("LSPState = %q, want %q", string(state), spelling)
		}
	}
	// An unknown phase (a future LSP state) must render as itself, not as empty.
	if got := LSPState("restarting"); string(got) != "restarting" {
		t.Fatal("unknown LSP state did not survive")
	}
}

func TestDocumentRefMatchesItsDocument(t *testing.T) {
	doc := Document{Path: "a.java", Language: "java", Dirty: true, Lines: []string{"x"}, Total: 10}
	ref := doc.Ref()
	if ref.Path != "a.java" || ref.Language != "java" || !ref.Dirty {
		t.Fatalf("Ref = %+v", ref)
	}
	// A Ref carries no lines: that is the whole point of having two types.
	other := Document{}.Ref()
	if other != (DocumentRef{}) {
		t.Fatalf("zero document Ref = %+v", other)
	}
}

func TestGitStatusCountsConflicts(t *testing.T) {
	status := GitStatus{
		Branch:   "main",
		Ahead:    1,
		Behind:   2,
		Modified: 3,
		Changed: []ChangedFile{
			{Path: "a.java", Kind: "modified"},
			{Path: "b.java", Kind: "conflict"},
			{Path: "c.java", Kind: "conflict"},
		},
	}
	if got := status.Count(); got != 2 {
		t.Fatalf("conflicts = %d, want 2", got)
	}
	if status.Empty() {
		t.Fatal("a dirty tree reported empty")
	}
	// An unknown kind is preserved (a git state viewmodel does not know yet must
	// still render) and must not count as a conflict.
	if got := (GitStatus{Changed: []ChangedFile{{Path: "x", Kind: "renamed"}}}).Count(); got != 0 {
		t.Fatalf("renamed counted as conflict: %d", got)
	}
	// Empty is what a no-repository project reports.
	if !(GitStatus{}).Empty() {
		t.Fatal("zero GitStatus is not empty")
	}
	if (GitStatus{Branch: "main"}).Empty() {
		t.Fatal("a branch with a clean tree is not empty (the branch is still shown)")
	}
}

// TestFrameCarriesTheNewTypes keeps Frame aligned with the contract: if a field
// is added to the snapshot, the adapter sees it without a second call.
func TestFrameCarriesTheNewTypes(t *testing.T) {
	frame := Frame{
		Project:  Project{Name: "cortado", Root: "/w/cortado"},
		Document: Document{Path: "a.java", FirstLine: 1, Lines: []string{"x"}, Total: 1},
		Status:   Status{LSP: LSPReady, Ahead: 1, Behind: 0, Modified: 2, Build: "idle", Run: "stopped"},
		Git:      GitStatus{Branch: "main", Modified: 2, Changed: []ChangedFile{{Path: "a.java", Kind: "modified"}}},
	}
	if frame.Status.LSP != LSPReady || frame.Status.Modified != 2 {
		t.Fatalf("status fields lost in Frame: %+v", frame.Status)
	}
	if frame.Git.Branch != "main" || frame.Git.Count() != 0 {
		t.Fatalf("git fields lost in Frame: %+v", frame.Git)
	}
	if frame.Document.Ref().Path != "a.java" {
		t.Fatal("document identity lost in Frame")
	}
	if frame.Project.Name != "cortado" {
		t.Fatal("project lost in Frame")
	}
}
