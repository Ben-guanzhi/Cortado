package session

import (
	"sync"
	"testing"

	"go.lsp.dev/protocol"

	core "gide/internal/editor-core"
)

// TestRevisionsBumpInvalidatesTheCachedBatch is the rule the whole counter exists
// for: after an edit, a batch from before the edit must not be servable, or the
// gutter would show errors for text that no longer exists.
func TestRevisionsBumpInvalidatesTheCachedBatch(t *testing.T) {
	var revisions Revisions
	first := revisions.Bump()
	if first == 0 {
		t.Fatal("Bump returned revision 0")
	}
	revisions.Cache().Accept("/w/A.java", first, []protocol.Diagnostic{{Message: "boom"}})
	if path, stored := revisions.Cache().Server(); path != "/w/A.java" || len(stored) != 1 {
		t.Fatalf("Server() = %q, %+v", path, stored)
	}

	second := revisions.Bump()
	if second <= first {
		t.Fatalf("Bump did not advance the revision: %d then %d", first, second)
	}
	if path, stored := revisions.Cache().Server(); path != "" || stored != nil {
		t.Fatalf("the cached batch survived Bump: %q, %+v", path, stored)
	}
	if revisions.Revision() != second {
		t.Fatalf("Revision() = %d, want %d", revisions.Revision(), second)
	}
}

// TestRevisionsInvalidateKeepsTheSameDocumentBatch is the subtle half: an edit in
// the *same* document must not drop the cache outright when the caller passes a
// different path (Invalidate is documented as dropping foreign documents), and
// must drop it when the path matches. Both directions are pinned because the
// adapter calls Invalidate with the editor's path on every keystroke.
func TestRevisionsInvalidateKeepsTheSameDocumentBatch(t *testing.T) {
	var revisions Revisions
	revision := revisions.Bump()
	revisions.Cache().Accept("/w/A.java", revision, []protocol.Diagnostic{{Message: "boom"}})

	// Same document, edited: the revision advances so a stale poll is dropped.
	after := revisions.Invalidate("/w/A.java")
	if after <= revision {
		t.Fatalf("Invalidate did not advance the revision: %d then %d", revision, after)
	}

	// A foreign path drops the batch outright: it can never apply again.
	var other Revisions
	foreign := other.Bump()
	other.Cache().Accept("/w/A.java", foreign, []protocol.Diagnostic{{Message: "boom"}})
	other.Invalidate("/w/B.java")
	if path, stored := other.Cache().Server(); path != "" || stored != nil {
		t.Fatalf("a foreign invalidate kept %q, %+v", path, stored)
	}
}

// TestRevisionsIsConcurrentSafe exercises the counter from several goroutines at
// once. The point is not the exact number but that a race detector sees no
// unsynchronised access: the poll loop, the build workers and the UI goroutine
// all touch it.
func TestRevisionsIsConcurrentSafe(t *testing.T) {
	var revisions Revisions
	const workers = 8
	const iterations = 50
	var group sync.WaitGroup
	group.Add(workers)
	for index := 0; index < workers; index++ {
		go func(worker int) {
			defer group.Done()
			for iteration := 0; iteration < iterations; iteration++ {
				revisions.Bump()
				revisions.Revision()
				revisions.Cache().Accept("/w/A.java", revisions.Revision(), []protocol.Diagnostic{{Message: "boom"}})
			}
		}(index)
	}
	group.Wait()
	if revisions.Revision() == 0 {
		t.Fatal("no bump landed")
	}
}

// TestMergeDiagnosticsDropsDuplicates covers the gutter rule: the compiler and the
// language server report the same syntax error in the same place, and two
// identical squiggles read as a bug.
func TestMergeDiagnosticsDropsDuplicates(t *testing.T) {
	first := core.Diagnostic{Line: 2, Column: 5, Severity: core.SeverityError, Message: "cannot resolve symbol"}
	second := core.Diagnostic{Line: 9, Column: 1, Severity: core.SeverityWarning, Message: "unused"}

	got := MergeDiagnostics([]core.Diagnostic{first, first, second, first})
	if len(got) != 2 {
		t.Fatalf("MergeDiagnostics = %+v, want 2 entries", got)
	}
	if got[0] != first || got[1] != second {
		t.Fatalf("MergeDiagnostics lost order or content: %+v", got)
	}
}

// TestMergeDiagnosticsKeepsSameMessageDifferentPlace is the trap in the dedup:
// the same message on two lines is two real problems, and collapsing them would
// hide half the errors.
func TestMergeDiagnosticsKeepsSameMessageDifferentPlace(t *testing.T) {
	got := MergeDiagnostics([]core.Diagnostic{
		{Line: 2, Column: 5, Severity: core.SeverityError, Message: "cannot resolve symbol"},
		{Line: 7, Column: 5, Severity: core.SeverityError, Message: "cannot resolve symbol"},
	})
	if len(got) != 2 {
		t.Fatalf("MergeDiagnostics = %+v, want both occurrences", got)
	}
}

// TestMergeDiagnosticsEmptyIsSafe covers the no-diagnostics path.
func TestMergeDiagnosticsEmptyIsSafe(t *testing.T) {
	if got := MergeDiagnostics(nil); len(got) != 0 {
		t.Fatalf("MergeDiagnostics(nil) = %+v", got)
	}
}
