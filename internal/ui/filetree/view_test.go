package filetree

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestSetRoot(t *testing.T) {
	tree := New("demo").(*view)
	root := filepath.Join("workspace", "spring-app")
	if err := tree.SetRoot(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if got := tree.tree.GetRoot().GetText(); got != "spring-app" {
		t.Fatalf("root = %q, want spring-app", got)
	}
}

func TestCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tree := New("demo")
	if err := tree.SetRoot(ctx, "project"); !errors.Is(err, context.Canceled) {
		t.Fatalf("SetRoot() error = %v", err)
	}
	if err := tree.Refresh(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Refresh() error = %v", err)
	}
}
