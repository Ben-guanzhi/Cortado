package main

import "gide/internal/viewmodel"

// Source is the adapter's only door to state. G0 fixed the seam, G1a collapsed
// the seven getters into one snapshot call: main.go talks to this interface and
// never to a concrete type, so G4 replaces the implementation instead of editing
// the window loop.
//
// Contract, deliberately narrow:
//   - Frame returns viewmodel values and nothing else (no *os.File, no
//     error-carrying session handle, no context);
//   - Document is asked for a window, never the whole buffer, so a 10 MB file
//     costs one screen (the property the GUI already relies on);
//   - the adapter never calls back into the source from a paint path; it asks
//     once per frame, before drawing;
//   - Viewport is READ from Frame and WRITTEN back through SetViewport. The
//     asymmetry is the frame contract: the core owns the accepted position, the
//     adapter is the only writer because only the renderer knows how many rows
//     fit, and the echoed value is what tells the writer it landed.
type Source interface {
	// Frame is the whole snapshot. Total is inside it (Frame.Document.Total), so
	// a caller that only needs the scroll arithmetic does not make a second call.
	Frame() viewmodel.Frame
	// Window narrows Frame.Document to the lines the viewport shows: the result
	// has len(Lines) == rows and Lines[0] is buffer line FirstLine. It exists so
	// a source that holds the whole buffer (today's demo) cannot hand one over by
	// accident; a real session slices it from disk.
	Window(first, rows int) viewmodel.Document
	// SetViewport reports an adapter-side scroll or selection change. The core
	// clamps and echoes it in the next Frame; an adapter never assumes its write
	// landed until the round trip matches.
	SetViewport(viewmodel.Viewport)
}

// Compile-time proof that the demo stands in for the real thing. G4 changes this
// line to sessionSource, and nothing else in the window loop has to move.
var _ Source = (*demoSource)(nil)

// viewportSink binds a ui to a Source's viewport write path. Until G4 this is the
// demo (a field); after G4 it is core/session. Having the seam now means "who
// writes the shared viewport" is answered once, in one place.
type viewportSink struct {
	source Source
}

// push writes the adapter's current viewport and returns the viewport the source
// accepted, so the caller can detect a clamp (the core may shrink Rows or fold
// FirstLine) instead of assuming its value survived.
func (s viewportSink) push(v viewmodel.Viewport) viewmodel.Viewport {
	if s.source == nil {
		return v
	}
	s.source.SetViewport(v)
	return s.source.Frame().Viewport
}
