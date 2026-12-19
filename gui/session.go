package main

import (
	"context"
	"path/filepath"

	"gide/internal/core/session"
	"gide/internal/viewmodel"
)

// sessionSource is the production Source: it reads the headless session and
// projects it into the renderer-neutral contract (ADR-0015 G4). It holds no
// business state of its own; everything it returns comes from *session.Host
// except the three view preferences the adapter is the only writer of.
//
// Single-goroutine by construction: Gio calls Frame, open and the setters from
// the window loop, and Close runs from that same loop when the window is
// destroyed. The Host underneath is locked, so nothing here needs a mutex.
type sessionSource struct {
	host *session.Host
	ctx  context.Context
	root string

	// layout and notice are view state: the session has no opinion about how
	// wide the tree is, and a failed open is something the adapter shows, not a
	// core fact.
	layout viewmodel.Layout
	notice string

	// tree is the last projected file tree, including the adapter's collapse
	// state and cursor. It is rebuilt only when the Host's file list revision
	// changes, not once per frame: a 10k-file project would otherwise allocate
	// its whole row slice at 60 Hz.
	tree      viewmodel.Tree
	treeValid bool
	treeRev   uint64
}

// newSessionSource opens root as a real session. A failed Start is returned
// together with a usable source: the window still opens on an empty tree with
// the reason in the status bar, which is the same tolerance Host.Start has.
func newSessionSource(ctx context.Context, root string) (*sessionSource, error) {
	// G6: the session owns the working-tree facts, so the GUI gets a real branch
	// and file markers. The git service lives in the parent module; the adapter
	// only sees the session (lint rule 8 keeps service packages out of gui/), and
	// a nil source means "not a repository" -- the Host then reports the zero
	// GitStatus and starts no poll goroutine.
	host := session.NewHost(root, session.HostOptions{Git: newGitStatusSource(root)})
	source := &sessionSource{
		host:   host,
		ctx:    ctx,
		root:   host.Root(),
		layout: viewmodel.Layout{TreeOpen: true},
	}
	return source, host.Start(ctx)
}

// Frame implements Source. One snapshot per call: the document window, the
// projected tree, the accepted viewport and the adapter preferences, so the bar
// and the pane cannot disagree mid-draw.
func (s *sessionSource) Frame() viewmodel.Frame {
	viewport := s.host.Viewport()
	document := s.document(viewport.FirstLine, max(viewport.Rows, 1))
	project := s.host.Project()
	git := s.host.GitStatus()
	status := viewmodel.Status{
		Project:  project.Name,
		Path:     document.Path,
		Dirty:    document.Dirty,
		Message:  s.message(),
		Branch:   git.Branch,
		Modified: git.Modified,
		Ahead:    git.Ahead,
		Behind:   git.Behind,
		// G7c: the coarse LSP phase. With no activator injected (the GUI has no
		// LSP client yet) this reads LSPOff, exactly as before; the field is wired
		// now so a future client needs no renderer change.
		LSP: s.host.LSPState(),
		// G8a (ADR-0017): the one shared LSP spelling the status bar shows. With no
		// activator this is "Java off", matching the TUI; a future client needs no
		// renderer change because both read Host.LSPLabel.
		LSPLabel: s.host.LSPLabel(),
	}
	if document.Total > 0 {
		// The cursor line is shared scroll state; the column stays 1 until the
		// buffer owns a cursor (ADR-0015 G5 territory).
		status.Line = viewport.Cursor + 1
		status.Column = 1
	}
	return viewmodel.Frame{
		Project:  project,
		Document: document,
		Status:   status,
		Tree:     s.treeForFrame(),
		Theme:    s.host.Theme(),
		Layout:   s.layout,
		Viewport: viewport,
		Git:      git,
		// G7c: the accepted diagnostics batch, projected for renderers. Empty
		// until an LSP client is injected and a batch is accepted, so this is the
		// honest "nothing known yet" today.
		Diagnostics: s.host.LSPDiagnostics(),
	}
}

// Window narrows the open document to the lines the viewport shows. The renderer
// never receives the whole buffer.
func (s *sessionSource) Window(first, rows int) viewmodel.Document {
	return s.document(first, rows)
}

// Open loads a project-relative path (the tree's form) into the session buffer.
// An absolute path is accepted too, which is what a CLI file argument is.
func (s *sessionSource) Open(path string) error {
	full := filepath.FromSlash(path)
	if !filepath.IsAbs(full) {
		full = filepath.Join(s.root, full)
	}
	if _, err := s.host.OpenDocument(s.ctx, full); err != nil {
		s.notice = err.Error()
		return err
	}
	s.notice = ""
	// G7c: tell the session which document is now open so the diagnostics poller
	// (when an LSP client is injected) judges staleness against it. The GUI has no
	// edit surface yet, so one push per open is the whole contract.
	s.pushCurrentDocument()
	// Reopen at the top, keeping the measured row count: the new file's total
	// is different, so the old position would be meaningless.
	s.host.SetViewport(viewmodel.Viewport{Rows: s.host.Viewport().Rows})
	return nil
}

// pushCurrentDocument hands the open document's path and text to the session,
// the push model ADR-0016 G7a established (the core never reaches into the
// adapter's buffer). It is a no-op with no LSP client injected; when one arrives,
// the poller reads this snapshot for its staleness check.
func (s *sessionSource) pushCurrentDocument() {
	buffer := s.host.Buffer()
	if buffer == nil {
		return
	}
	s.host.SetCurrentDocument(buffer.Path(), buffer.Text())
}

// SetViewport writes the adapter's scroll/selection change. The Host clamps and
// echoes it in the next Frame.
func (s *sessionSource) SetViewport(v viewmodel.Viewport) { s.host.SetViewport(v) }

// SetTheme writes the adapter's palette choice; Frame echoes the accepted value.
func (s *sessionSource) SetTheme(theme viewmodel.Theme) { s.host.SetTheme(theme) }

// SetLayout stores the adapter's pane preference. It is view state, not a core
// fact, so it never leaves this type.
func (s *sessionSource) SetLayout(layout viewmodel.Layout) { s.layout = layout }

// SetTree adopts the adapter's tree view state (cursor, collapse, open). The
// next Frame echoes it unchanged unless the file set has been replaced.
func (s *sessionSource) SetTree(tree viewmodel.Tree) {
	s.tree = tree
	s.treeValid = true
	s.treeRev = s.host.Revision()
}

// Close shuts the session down through the Host's bounded close sequence.
func (s *sessionSource) Close(ctx context.Context) error { return s.host.Close(ctx) }

// document projects one window with a root-relative path, which is what both
// the header and the status bar show.
func (s *sessionSource) document(first, rows int) viewmodel.Document {
	document := s.host.Window(s.host.Document().Path, first, rows)
	if document.Path != "" {
		document.Path = session.RelativePath(s.root, document.Path)
	}
	return document
}

// treeForFrame rebuilds the projected tree only when the Host's file list
// changed. Collapse state survives a refresh because it is re-applied by path.
func (s *sessionSource) treeForFrame() viewmodel.Tree {
	revision := s.host.Revision()
	if s.treeValid && s.treeRev == revision {
		return s.tree
	}
	expanded := make(map[string]bool)
	cursor, open := 0, true
	if s.treeValid {
		cursor, open = s.tree.Cursor, s.tree.Open
		for _, node := range s.tree.Nodes {
			if node.Dir {
				expanded[node.Path] = node.Expanded
			}
		}
	}
	s.tree = s.host.Tree().View(expanded, cursor, open)
	s.treeValid = true
	s.treeRev = revision
	return s.tree
}

// message is the one line the adapter appends to the status bar: the session's
// own error first (a project that could not be walked), then the last failed
// open. Both are state, not a transient toast.
func (s *sessionSource) message() string {
	if err := s.host.Err(); err != nil {
		return err.Error()
	}
	return s.notice
}
