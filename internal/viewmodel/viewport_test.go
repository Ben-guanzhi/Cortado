package viewmodel

import "testing"

// The viewport is the only state the adapters own, so its arithmetic is pinned
// here instead of in each renderer (ADR-0012 §4: shared contract, one fixture).

func TestClampKeepsCursorVisible(t *testing.T) {
	total := 100
	v := Viewport{Rows: 10}.Move(50, total)
	if v.Cursor != 50 {
		t.Fatalf("cursor = %d, want 50", v.Cursor)
	}
	if v.FirstLine != 41 {
		t.Fatalf("first = %d, want 41 (cursor must sit on the last row)", v.FirstLine)
	}

	v = v.Move(-50, total)
	if v.Cursor != 0 || v.FirstLine != 0 {
		t.Fatalf("viewport = %+v, want cursor 0 first 0", v)
	}
}

func TestClampPreservesCaretColumn(t *testing.T) {
	// Column is adapter-owned and core-echoed; Clamp must keep it (clamped at 0)
	// so a GUI caret survives the viewport round-trip without the core needing
	// line lengths (ADR-0019 G9).
	v := Viewport{FirstLine: 2, Cursor: 4, Rows: 10, Column: 7}.Clamp(50)
	if v.Column != 7 || v.Cursor != 4 || v.FirstLine != 2 {
		t.Fatalf("clamped viewport = %+v", v)
	}
	if got := (Viewport{Column: -3}).Clamp(50); got.Column != 0 {
		t.Fatalf("negative column = %d, want 0", got.Column)
	}
}

func TestClampBoundsAndEmptyBuffer(t *testing.T) {
	if got := (Viewport{Cursor: 5, FirstLine: 5, Rows: 10}).Clamp(0); got != (Viewport{}) {
		t.Fatalf("empty buffer => %+v, want zero", got)
	}
	// A pane that has not been measured yet still moves one row at a time.
	v := Viewport{Cursor: 3}.Move(1, 10)
	if v.Rows != 1 || v.Cursor != 4 || v.FirstLine != 4 {
		t.Fatalf("unmeasured pane => %+v", v)
	}
	// FirstLine is clamped against the last full page, not against total lines.
	v = Viewport{Cursor: 20, FirstLine: 99, Rows: 10}.Clamp(25)
	if v.FirstLine != 15 {
		t.Fatalf("first = %d, want 15", v.FirstLine)
	}
	// …but the cursor always wins: asking for an empty first page with the
	// cursor on line 0 keeps the pane at the top rather than scrolling away.
	v = Viewport{Cursor: 0, FirstLine: 99, Rows: 10}.Clamp(25)
	if v.FirstLine != 0 {
		t.Fatalf("cursor at top keeps first = %d, want 0", v.FirstLine)
	}
}

func TestPageHomeEnd(t *testing.T) {
	const total = 100
	v := Viewport{Rows: 10}
	v = v.Page(1, total)
	if v.Cursor != 10 || v.FirstLine != 1 {
		t.Fatalf("page down => %+v, want cursor 10 first 1", v)
	}
	v = v.Page(-1, total)
	if v.Cursor != 0 || v.FirstLine != 0 {
		t.Fatalf("page up => %+v, want cursor 0 first 0", v)
	}
	v = v.Bottom(total)
	if v.Cursor != 99 || v.FirstLine != 90 {
		t.Fatalf("end => %+v, want cursor 99 first 90", v)
	}
	v = v.Top(total)
	if v.Cursor != 0 || v.FirstLine != 0 {
		t.Fatalf("home => %+v", v)
	}
}

func TestVisibleWindowAndLine(t *testing.T) {
	v := Viewport{Cursor: 42, Rows: 10}
	first, rows := v.Visible(43)
	if first != 33 || rows != 10 {
		t.Fatalf("visible = (%d,%d), want (33,10)", first, rows)
	}
	// The window never runs past the buffer end.
	first, rows = v.Visible(40)
	if first != 30 || rows != 10 {
		t.Fatalf("tail window = (%d,%d), want (30,10)", first, rows)
	}
	if got := v.Line(43); got != 43 {
		t.Fatalf("1-based line = %d, want 43", got)
	}
}
