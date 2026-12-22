package main

import "gide/internal/viewmodel"

// Source is the adapter's only door to state. G0 fixed the seam, G1a collapsed
// the getters into one snapshot, and G4 made it real: the window loop talks to
// this interface and never to a concrete type, so the demo and the session are
// interchangeable without touching the renderer.
//
// Contract, deliberately narrow:
//   - Frame returns viewmodel values and nothing else (no *os.File, no
//     error-carrying session handle, no context);
//   - Document is asked for a window, never the whole buffer, so a 10 MB file
//     costs one screen;
//   - the adapter never calls back into the source from a paint path; it asks
//     once per frame, before drawing;
//   - view state is READ from Frame and WRITTEN back through the setters below.
//     The asymmetry is the frame contract: the core owns the accepted value, the
//     adapter is the only writer because only the renderer knows what the user
//     did, and the echoed value is what tells the writer it landed.
type Source interface {
	// Frame is the whole snapshot. Total is inside it (Frame.Document.Total), so
	// a caller that only needs the scroll arithmetic does not make a second call.
	Frame() viewmodel.Frame
	// Window narrows Frame.Document to the lines the viewport shows: the result
	// has len(Lines) == rows and Lines[0] is buffer line FirstLine.
	Window(first, rows int) viewmodel.Document
	// Open loads a file into the session. The path is the project-relative form
	// the tree carries; an absolute path is accepted too.
	Open(path string) error
	// SetViewport reports an adapter-side scroll or selection change. The core
	// clamps and echoes it in the next Frame; an adapter never assumes its write
	// landed until the round trip matches.
	SetViewport(viewmodel.Viewport)
	// SetTheme reports a palette change (F10). The neutral type keeps tcell out
	// of the session.
	SetTheme(viewmodel.Theme)
	// SetLayout reports a pane preference (Ctrl+B, narrow-window fallback).
	SetLayout(viewmodel.Layout)
	// SetTree reports tree view state (cursor, collapsed folders). The file list
	// itself stays the core's; only the view state round-trips.
	SetTree(viewmodel.Tree)
}

// Compile-time proof that the real session stands in for the demo. The demo is a
// test fixture now, so this line is what keeps the two implementations honest.
var _ Source = (*sessionSource)(nil)

// sourceSink binds a ui to a Source's write paths. The zero value is a no-op,
// which is what keeps headless tests single-adapter.
type sourceSink struct {
	source Source
}

// push writes the adapter's current viewport and returns the viewport the source
// accepted, so the caller can detect a clamp (the core may shrink Rows or fold
// FirstLine) instead of assuming its value survived.
func (s sourceSink) push(v viewmodel.Viewport) viewmodel.Viewport {
	if s.source == nil {
		return v
	}
	s.source.SetViewport(v)
	return s.source.Frame().Viewport
}

// setTheme, setLayout and setTree are the other write paths. They take no return
// value because the echo arrives with the next Frame, which is the source of
// truth for the whole renderer.
func (s sourceSink) setTheme(theme viewmodel.Theme) {
	if s.source != nil {
		s.source.SetTheme(theme)
	}
}

func (s sourceSink) setLayout(layout viewmodel.Layout) {
	if s.source != nil {
		s.source.SetLayout(layout)
	}
}

func (s sourceSink) setTree(tree viewmodel.Tree) {
	if s.source != nil {
		s.source.SetTree(tree)
	}
}

// open loads a file. The error is already reflected in the next Frame's status
// line, so the renderer only ever needs the snapshot.
func (s sourceSink) open(path string) {
	if s.source != nil {
		_ = s.source.Open(path)
	}
}

// close runs the bounded session shutdown. It is called from the two exit paths
// (window destroyed, Ctrl+Q) so neither can skip it.
func (s sourceSink) close() {
	closeSession(s.source)
}
