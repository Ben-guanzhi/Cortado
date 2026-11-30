package console

import (
	"context"
	"errors"
	"testing"

	"gide/internal/spring"
)

func TestWriteLineAndClear(t *testing.T) {
	console := NewPlaceholder().(*view)
	if err := console.WriteLine(context.Background(), "first"); err != nil {
		t.Fatal(err)
	}
	if err := console.WriteLine(context.Background(), "second"); err != nil {
		t.Fatal(err)
	}
	if got := console.text.GetText(false); got != "first\nsecond" {
		t.Fatalf("console = %q", got)
	}
	if err := console.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := console.text.GetText(false); got != "" {
		t.Fatalf("cleared console = %q", got)
	}
}

func TestConsoleUsesBoundedRingBuffer(t *testing.T) {
	console := New(3).(*view)
	lines := []string{"one", "two", "three", "four", "five"}
	if err := console.WriteLines(context.Background(), lines); err != nil {
		t.Fatal(err)
	}
	if len(console.lines) != 3 || cap(console.lines) != 3 {
		t.Fatalf("buffer length/capacity = %d/%d", len(console.lines), cap(console.lines))
	}
	if got := console.text.GetText(false); got != "three\nfour\nfive" {
		t.Fatalf("console = %q", got)
	}
}

func TestConsoleDisplaysRunState(t *testing.T) {
	console := New(3).(*view)
	if err := console.SetState(context.Background(), spring.Running); err != nil {
		t.Fatal(err)
	}
	if got := console.text.GetTitle(); got != " ● RUNNING " {
		t.Fatalf("running title = %q", got)
	}
	if err := console.SetState(context.Background(), spring.Stopped); err != nil {
		t.Fatal(err)
	}
	if got := console.text.GetTitle(); got != " ■ STOPPED " {
		t.Fatalf("stopped title = %q", got)
	}
}

func TestCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	console := NewPlaceholder()
	if err := console.WriteLine(ctx, "ignored"); !errors.Is(err, context.Canceled) {
		t.Fatalf("WriteLine() error = %v", err)
	}
	if err := console.Clear(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Clear() error = %v", err)
	}
}
