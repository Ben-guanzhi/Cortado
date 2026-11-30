package filetree

import (
	"context"
	"testing"

	"gide/internal/git"
)

func TestGitChangeMarkers(t *testing.T) {
	tree := New("demo").(*view)
	changes := []git.FileChange{
		{Path: "src/App.java", Kind: git.Modified},
		{Path: "new.java", Kind: git.Untracked},
		{Path: "staged.java", Kind: git.Staged},
		{Path: "Conflict.java", Kind: git.Conflict},
	}
	if err := tree.SetGitChanges(context.Background(), changes); err != nil {
		t.Fatal(err)
	}
	children := tree.tree.GetRoot().GetChildren()
	if len(children) != 4 {
		t.Fatalf("marked nodes = %d", len(children))
	}
	for index, prefix := range []string{"[M] ", "[U] ", "[S] ", "[!] "} {
		if got := children[index].GetText(); len(got) < len(prefix) || got[:len(prefix)] != prefix {
			t.Fatalf("node %d = %q", index, got)
		}
	}
	if err := tree.SetGitChanges(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got := len(tree.tree.GetRoot().GetChildren()); got != 0 {
		t.Fatalf("stale markers = %d", got)
	}
}
