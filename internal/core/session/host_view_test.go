package session

import (
	"context"
	"testing"

	"gide/internal/viewmodel"
)

// The view-state contract G4 relies on: the adapter writes a position or a
// palette, the Host clamps/records it, and the next read echoes it. These are the
// values viewmodel.Frame carries, so a drift here shows up as a jumping or blank
// window in both adapters.

func readyHost(t *testing.T, files []string) *Host {
	t.Helper()
	host := NewHost("/w/project", HostOptions{Source: &fakeSource{files: files}})
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	return host
}

func TestHostViewportIsClampedAgainstTheBuffer(t *testing.T) {
	host := readyHost(t, []string{"a.txt"})
	if got := host.SetViewport(viewmodel.Viewport{FirstLine: 10, Cursor: 20, Rows: 5}); got != (viewmodel.Viewport{Rows: 5}) {
		t.Fatalf("viewport with no document = %+v, want only the row count", got)
	}

	path := writeDocument(t, "a.txt", "one\ntwo\nthree\n")
	if _, err := host.OpenDocument(context.Background(), path); err != nil {
		t.Fatalf("OpenDocument: %v", err)
	}
	if got := host.SetViewport(viewmodel.Viewport{FirstLine: 99, Cursor: 99, Rows: 2}); got.Cursor != 3 || got.FirstLine != 2 {
		t.Fatalf("clamped viewport = %+v, want the buffer's bounds", got)
	}
	if got := host.Viewport(); got.Cursor != 3 {
		t.Fatalf("Viewport() = %+v, want the accepted value", got)
	}
}

func TestHostThemeRoundTrip(t *testing.T) {
	host := readyHost(t, []string{"a.txt"})
	if got := host.Theme(); got.Selected() != viewmodel.DefaultThemeName {
		t.Fatalf("initial theme = %q, want the default", got.Selected())
	}
	theme := viewmodel.Theme{Name: "light", Overrides: map[string]string{"keyword": "#123456"}}
	if got := host.SetTheme(theme); got.Selected() != "light" {
		t.Fatalf("SetTheme returned %q", got.Selected())
	}
	if got := host.Theme(); got.Overrides["keyword"] != "#123456" {
		t.Fatalf("theme overrides = %v, want the user's keyword colour", got.Overrides)
	}
}

func TestHostRevisionTracksTheFileSet(t *testing.T) {
	host := readyHost(t, []string{"a.txt"})
	after := host.Revision()
	if after == 0 {
		t.Fatal("Start did not bump the revision")
	}
	if err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if host.Revision() <= after {
		t.Fatal("Refresh did not bump the revision, so a cached tree would go stale")
	}
}

func TestBufferTotalMatchesWindow(t *testing.T) {
	buffer := NewBuffer(nil)
	if got := buffer.Total(); got != 0 {
		t.Fatalf("empty buffer total = %d", got)
	}
	path := writeDocument(t, "a.txt", "one\ntwo\nthree\n")
	if _, err := buffer.Open(context.Background(), path); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := buffer.Total(); got != 4 {
		t.Fatalf("total = %d, want 4 (trailing newline is a line)", got)
	}
	if got := buffer.Window(0, 0).Total; got != buffer.Total() {
		t.Fatalf("Window total = %d, Total = %d", got, buffer.Total())
	}
}
