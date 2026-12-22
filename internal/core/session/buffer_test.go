package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	core "gide/internal/editor-core"
)

// racingAccess writes through the local disk but runs a hook between the write
// and its result, so a test can edit the buffer while Save is in flight.
type racingAccess struct {
	core.FileAccess
	once   sync.Once
	during func()
}

func (a *racingAccess) Write(ctx context.Context, path string, content []byte) error {
	err := a.FileAccess.Write(ctx, path, content)
	a.once.Do(func() {
		if a.during != nil {
			a.during()
		}
	})
	return err
}

func writeDocument(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// TestBufferOpenSaveRoundTrip is the G3 promise: the headless buffer reads,
// tracks edits and writes back without a widget.
func TestBufferOpenSaveRoundTrip(t *testing.T) {
	path := writeDocument(t, "Demo.java", "class Demo {}\n")
	buffer := NewBuffer(nil)

	ref, err := buffer.Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if ref.Path != path || ref.Language != "java" || ref.Dirty {
		t.Fatalf("ref = %+v", ref)
	}
	if buffer.Text() != "class Demo {}\n" || buffer.Dirty() {
		t.Fatalf("opened text = %q dirty = %v", buffer.Text(), buffer.Dirty())
	}
	if dirty := buffer.SetText("class Demo {\n  int x;\n}\n"); !dirty {
		t.Fatal("edit should mark the buffer dirty")
	}
	if err := buffer.Save(context.Background()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if buffer.Dirty() {
		t.Fatal("save should clear the dirty flag")
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != "class Demo {\n  int x;\n}\n" {
		t.Fatalf("saved text = %q", saved)
	}
}

func TestBufferRefusesDirtyOpenAndReverts(t *testing.T) {
	first := writeDocument(t, "first.java", "class First {}\n")
	second := writeDocument(t, "second.java", "class Second {}\n")
	buffer := NewBuffer(nil)
	if _, err := buffer.Open(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	buffer.SetText("changed")
	if _, err := buffer.Open(context.Background(), second); !errors.Is(err, ErrUnsavedChanges) {
		t.Fatalf("dirty Open error = %v", err)
	}
	if got := buffer.Revert(); got != "class First {}\n" {
		t.Fatalf("revert text = %q", got)
	}
	if buffer.Dirty() || buffer.Text() != "class First {}\n" {
		t.Fatal("revert should restore the saved text")
	}
	if ref, err := buffer.Open(context.Background(), second); err != nil || ref.Path != second {
		t.Fatalf("Open after revert = %+v, %v", ref, err)
	}
}

// TestBufferSaveKeepsAnEditThatRacedTheWrite pins the dirty-flag rule: the flag
// describes the text the writer did not persist, not the text it did.
func TestBufferSaveKeepsAnEditThatRacedTheWrite(t *testing.T) {
	path := writeDocument(t, "Race.txt", "one\n")
	var buffer *Buffer
	buffer = NewBuffer(&racingAccess{FileAccess: core.LocalFileAccess{}, during: func() { buffer.SetText("two\n") }})
	if _, err := buffer.Open(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	buffer.SetText("one changed\n")
	// The access writes the snapshot it was given, then the buffer is edited once
	// more before Save observes the write result.
	if err := buffer.Save(context.Background()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !buffer.Dirty() {
		t.Fatal("an edit that raced the write must stay dirty")
	}
}

func TestBufferSaveRequiresAnOpenFile(t *testing.T) {
	if err := NewBuffer(nil).Save(context.Background()); !errors.Is(err, ErrNoFile) {
		t.Fatalf("Save error = %v", err)
	}
}

func TestBufferResetForgetsTheDocument(t *testing.T) {
	buffer := NewBuffer(nil)
	if _, err := buffer.Open(context.Background(), writeDocument(t, "a.txt", "a\n")); err != nil {
		t.Fatal(err)
	}
	buffer.SetText("dirty")
	buffer.Reset()
	if buffer.Path() != "" || buffer.Text() != "" || buffer.Dirty() || buffer.Language() != "" {
		t.Fatalf("after Reset: path=%q text=%q dirty=%v language=%q", buffer.Path(), buffer.Text(), buffer.Dirty(), buffer.Language())
	}
	if doc := buffer.Window(0, 10); doc.Path != "" || len(doc.Lines) != 0 {
		t.Fatalf("Reset window = %+v", doc)
	}
	if _, err := buffer.Open(context.Background(), writeDocument(t, "b.txt", "b\n")); err != nil {
		t.Fatalf("Open after Reset: %v", err)
	}
}

func TestBufferWindowSlicesAndCounts(t *testing.T) {
	buffer := NewBuffer(nil)
	if _, err := buffer.Open(context.Background(), writeDocument(t, "W.txt", "one\ntwo\r\nthree\nfour")); err != nil {
		t.Fatal(err)
	}
	doc := buffer.Window(1, 2)
	if doc.FirstLine != 2 || doc.Total != 4 || doc.Path == "" {
		t.Fatalf("window header = %+v", doc)
	}
	if len(doc.Lines) != 2 || doc.Lines[0] != "two" || doc.Lines[1] != "three" {
		t.Fatalf("window lines = %q", doc.Lines)
	}
	if full := buffer.Window(0, 10); len(full.Lines) != 4 || full.Lines[3] != "four" {
		t.Fatalf("full window = %q", full.Lines)
	}
	if empty := buffer.Window(9, 2); empty.Total != 4 || len(empty.Lines) != 0 {
		t.Fatalf("past-the-end window = %+v", empty)
	}
	if collapsed := buffer.Window(0, 0); collapsed.Total != 4 || len(collapsed.Lines) != 0 {
		t.Fatalf("zero-row window = %+v", collapsed)
	}
	// The cached split must follow edits, or the next frame paints the old file.
	buffer.SetText("only\n")
	if doc := buffer.Window(0, 10); doc.Total != 2 || doc.Lines[0] != "only" {
		t.Fatalf("window after edit = %+v", doc)
	}
}

// TestHostDocumentFacade exercises the G3 surface a GUI uses: open, window,
// save, close. The TUI reaches the same Buffer directly through Host.Buffer().
func TestHostDocumentFacade(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "App.java")
	if err := os.WriteFile(path, []byte("package app;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	host := NewHost(root, HostOptions{})
	ctx := context.Background()

	if host.Document().Path != "" {
		t.Fatalf("fresh document = %+v", host.Document())
	}
	if _, err := host.OpenDocument(ctx, path); err != nil {
		t.Fatalf("OpenDocument: %v", err)
	}
	doc := host.Window(path, 0, 5)
	if doc.Path != path || doc.Language != "java" || len(doc.Lines) != 2 {
		t.Fatalf("window = %+v", doc)
	}
	// A stale path must project to nothing rather than paint another file's text.
	if stale := host.Window(filepath.Join(root, "Other.java"), 0, 5); stale.Path != "" || len(stale.Lines) != 0 {
		t.Fatalf("stale window = %+v", stale)
	}
	if err := host.SaveDocument(ctx, filepath.Join(root, "Other.java")); err == nil {
		t.Fatal("SaveDocument accepted a path that is not open")
	}
	host.SetDocumentText("package app;\n\nclass App {}\n")
	if err := host.SaveDocument(ctx, path); err != nil {
		t.Fatalf("SaveDocument: %v", err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != "package app;\n\nclass App {}\n" {
		t.Fatalf("saved = %q", saved)
	}
	if err := host.CloseDocument(ctx, path); err != nil {
		t.Fatalf("CloseDocument: %v", err)
	}
	if host.Document().Path != "" {
		t.Fatalf("document after close = %+v", host.Document())
	}
}

func TestHostDocumentReportsUnsavedChanges(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "First.txt")
	second := filepath.Join(root, "Second.txt")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("text\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	host := NewHost(root, HostOptions{})
	if _, err := host.OpenDocument(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	host.SetDocumentText("edited")
	if _, err := host.OpenDocument(context.Background(), second); !errors.Is(err, ErrUnsavedChanges) {
		t.Fatalf("dirty Open error = %v", err)
	}
}
