// Package viewmodel holds the renderer-neutral state that a front end draws.
//
// Rules (ADR-0012):
//   - zero dependencies: stdlib only, no tview/tcell, no Gio, no internal/ui;
//   - it describes *what to draw*, never how: no colours, no widget types,
//     no callbacks that reach into services;
//   - both adapters (TUI now, GUI next) read the same structs, so a field added
//     here is a contract change and needs a fixture in the adapter's tests.
package viewmodel

// Status is the one-line state both front ends show at the bottom. The fields
// added for the GUI (LSP, Git, Build, Run) mirror internal/ui/statusbar.Status
// so both adapters can show the same bar; they are additive, and every existing
// field keeps its meaning (see status_test.go).
type Status struct {
	Project string // project name (basename of the root)
	Branch  string // git branch, empty when no repo
	Dirty   bool   // working tree has changes
	Path    string // active document path, relative to the project root
	Line    int    // 1-based cursor line
	Column  int    // 1-based cursor column
	Message string // transient notice (errors, progress)

	// LSP is the language server phase; LSPOff for a project with no Java.
	LSP LSPState
	// LSPLabel is the one spelling of the LSP phase a status bar shows, shared by
	// both adapters (ADR-0017 G8a): the fine ActivationLabel with an activator,
	// "Java off" without one. LSP is the coarse phase to branch on; this is the
	// text to display. Empty means the source has no LSP opinion yet.
	LSPLabel string
	// Ahead/Behind count commits against the remote. Zero for no repository.
	Ahead  int
	Behind int
	// Modified is the number of changed files (the tree marker count).
	Modified int
	// Build and Run are free-form labels, because their state machines live in
	// internal/build and internal/spring; a renderer shows the label and does not
	// interpret it. Empty means "nothing to show".
	Build string
	Run   string
}

// Document is the visible window of the active buffer. A renderer never sees the
// whole file: FirstLine + Lines is what fits on screen, Total is for the
// scrollbar. That is what keeps a 10 MB file cheap to draw.
type Document struct {
	Path      string
	Language  string
	Dirty     bool
	FirstLine int      // 1-based index of Lines[0] in the buffer
	Lines     []string // visible window only
	Total     int      // total lines in the buffer
}

// Empty reports whether there is anything to draw.
func (d Document) Empty() bool { return len(d.Lines) == 0 }

// TextEdit is one replacement request from an adapter to the session (ADR-0019
// G9). It replaces the half-open range [Start, End) with Text; an empty range is
// an insertion and an empty Text is a deletion. Lines are 0-based buffer lines
// and columns count runes, not bytes, so the adapter never needs to know how
// the core stores the text. Out-of-range positions are clamped, which keeps a
// key that raced a refresh from corrupting the buffer.
type TextEdit struct {
	StartLine   int
	StartColumn int
	EndLine     int
	EndColumn   int
	Text        string
}

// Viewport is the only scroll/selection state an adapter owns: which buffer line
// is at the top of the pane, which line is selected, and the caret column when
// the front end accepts edits. It is deliberately arithmetic-only so the TUI and
// the GUI navigate identically and the behaviour can be pinned without a window
// (see viewport_test.go).
//
// Indices are 0-based buffer lines; Rows is how many lines the pane fits. A zero
// Rows is treated as one, so a not-yet-measured pane still moves predictably.
// Column is a 0-based rune caret column; the core echoes it because it does not
// own line lengths (the adapter clamps against the line it displays).
type Viewport struct {
	FirstLine int // 0-based index of Lines[0] in the buffer
	Cursor    int // 0-based index of the selected line
	Rows      int // visible line count
	Column    int // 0-based rune caret column (adapter-clamped, core-echoed)
}

// Clamp folds a viewport into the bounds of a buffer of total lines, keeping the
// cursor visible. Every movement below ends in Clamp, so a bad value can never
// reach a renderer.
func (v Viewport) Clamp(total int) Viewport {
	if total <= 0 {
		return Viewport{}
	}
	if v.Column < 0 {
		v.Column = 0
	}
	rows := v.Rows
	if rows < 1 {
		rows = 1
	}
	v.Rows = rows
	v.Cursor = clampIndex(v.Cursor, total)
	maxFirst := total - rows
	if maxFirst < 0 {
		maxFirst = 0
	}
	v.FirstLine = clampIndex(v.FirstLine, maxFirst+1)
	// Reveal the cursor: scroll the minimum amount that brings it into view.
	if v.Cursor < v.FirstLine {
		v.FirstLine = v.Cursor
	}
	if v.Cursor >= v.FirstLine+rows {
		v.FirstLine = v.Cursor - rows + 1
	}
	if v.FirstLine > maxFirst {
		v.FirstLine = maxFirst
	}
	return v
}

// Move shifts the selection by delta lines (↑/↓).
func (v Viewport) Move(delta, total int) Viewport {
	v.Cursor += delta
	return v.Clamp(total)
}

// Page shifts the selection by delta pages (PgUp/PgDn).
func (v Viewport) Page(delta, total int) Viewport {
	rows := v.Rows
	if rows < 1 {
		rows = 1
	}
	v.Cursor += delta * rows
	return v.Clamp(total)
}

// Top selects the first line (Home).
func (v Viewport) Top(total int) Viewport {
	v.Cursor = 0
	return v.Clamp(total)
}

// Bottom selects the last line (End).
func (v Viewport) Bottom(total int) Viewport {
	v.Cursor = total - 1
	return v.Clamp(total)
}

// Visible returns the buffer range [first, first+rows) the cursor-aware
// viewport shows. It is the window a model should hand to Document.
func (v Viewport) Visible(total int) (first, rows int) {
	v = v.Clamp(total)
	if total <= 0 {
		return 0, 0
	}
	rows = v.Rows
	if rows > total-v.FirstLine {
		rows = total - v.FirstLine
	}
	return v.FirstLine, rows
}

// Line reports the 1-based line number a status bar shows.
func (v Viewport) Line(total int) int { return v.Clamp(total).Cursor + 1 }

func clampIndex(value, limit int) int {
	if value < 0 {
		return 0
	}
	if value >= limit {
		return limit - 1
	}
	return value
}

// Theme names are part of the shared contract (ADR-0012 §4): config.json stores
// one, the TUI resolves it through internal/ui/theme, the GUI through
// internal/syntax directly. Only the *names* live here — resolving a name to a
// colour spec, and a spec to bytes, stays in internal/syntax, because this
// package may not depend on anything but the standard library.
const (
	// DefaultThemeName is what an empty Theme.Name means.
	DefaultThemeName = "dark"
)

// builtinThemes is the cycle order both adapters use. It matches
// syntax.Resolve's accepted names (case-insensitive) and the TUI's F10 cycle.
func builtinThemes() []string { return []string{"dark", "light", "idea"} }

// Theme is the palette selection a front end must draw with. It is a proposal
// field set for the GUI stage and a straight mirror of what the TUI already
// does: pick a built-in theme, optionally override single tokens, let the shared
// vocabulary validate both.
//
// The zero value means "default dark, no overrides", so an adapter that has not
// been wired to the session yet still draws a legal palette instead of nothing.
type Theme struct {
	// Name is the selected theme, spelled as syntax.Resolve accepts it
	// ("dark", "light", "idea"; case-insensitive).
	Name string
	// Available is the cycle list. Empty means the built-in order, so a caller
	// that only wants the default does not have to duplicate the list.
	Available []string
	// Overrides maps a token name to a colour spec (from config.json). It is
	// passed through to syntax.Resolve untouched; validation is its job.
	Overrides map[string]string
}

// Selected returns the name to resolve, substituting the default for "".
func (t Theme) Selected() string {
	if t.Name == "" {
		return DefaultThemeName
	}
	return t.Name
}

// List returns the cycle order, defaulting to the built-in one. The returned
// slice is a copy so a renderer cannot mutate the contract by accident.
func (t Theme) List() []string {
	if len(t.Available) == 0 {
		return append([]string(nil), builtinThemes()...)
	}
	return append([]string(nil), t.Available...)
}

// Cycle returns the theme step entries away in the list (F10 = +1, Shift+F10 =
// -1). An unknown current name is treated as index 0 so cycling always works,
// and an empty list leaves the theme unchanged.
func (t Theme) Cycle(step int) Theme {
	list := t.List()
	if len(list) == 0 {
		return t
	}
	index := 0
	current := t.Selected()
	for i, name := range list {
		if equalFoldASCII(name, current) {
			index = i
			break
		}
	}
	index = ((index+step)%len(list) + len(list)) % len(list)
	t.Name = list[index]
	return t
}

// WithName selects name explicitly (a click on the palette strip). The name is
// not validated here: syntax.Resolve rejects a bad one and the adapter keeps the
// previous palette, so a typo cannot paint the window invisible.
func (t Theme) WithName(name string) Theme {
	t.Name = name
	return t
}

// equalFoldASCII compares without importing strings semantics into callers; the
// theme list is ASCII, so a rune-wise fold is enough.
func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

// Layout is the last renderer-neutral piece the three-column GUI needs: the
// user's preference for the file tree and the width class a front end should use.
// The *breakpoints* stay in the adapter (they are device-specific), but the
// preference and its persistence slot are contract, because config.json already
// owns "is the tree visible" for the TUI.
type Layout struct {
	TreeOpen bool // the user wants the file tree; the adapter may still collapse it
}

// Frame is one consistent snapshot of everything a front end draws: the active
// document window, the bottom bar, the file tree, the palette selection, the UI
// preference and the shared viewport.
//
// It DELIBERATELY includes Viewport (decision 2026-12-16, human): scrolling is
// part of what the two adapters must agree on, so a split view cannot show two
// different positions for the same buffer. Ownership is asymmetric, though, and
// that asymmetry is the contract:
//
//   - the core produces Frame with whatever Viewport it last accepted, so a
//     freshly opened adapter starts where the session already is;
//   - the adapter is the only writer, through Source.SetViewport (GUI) / the
//     equivalent TUI call, because only the renderer knows how many rows fit;
//   - the core echoes the accepted viewport back in the next Frame, which is how
//     an adapter can tell its write landed (first-line round trip).
//
// A Frame is a value: putting one in a field is the whole "apply snapshot" step,
// and no renderer ever mutates it in place.
type Frame struct {
	Project  Project
	Document Document
	Status   Status
	Tree     Tree
	Theme    Theme
	Layout   Layout
	Viewport Viewport
	// Git is the working-tree summary. It duplicates the parts Status shows
	// (branch, counts) on purpose: a renderer that marks tree rows needs the file
	// list, and reading it from a second call would let the bar and the tree
	// disagree for one frame.
	Git GitStatus
	// Diagnostics is the active document's batch, empty when the language server
	// has not published one. It is here (rather than only in Status) because a
	// renderer may want to paint markers per line.
	Diagnostics []Diagnostic
}

// Project identifies the open project.
type Project struct {
	Name string // basename of the root, for the tree header
	Root string // absolute root path; empty when nothing is open
}

// Diagnostic is the renderer-facing form of one language-server message. It
// carries Path because a batch may cover more than the active document (the
// editor-core Diagnostic does not, and viewmodel must not depend on that
// package: rule 7 keeps this package stdlib-only).
type Diagnostic struct {
	Path     string
	Line     int // 1-based
	Column   int // 1-based
	Severity Severity
	Message  string
}

// Severity mirrors editor-core / LSP ordering so a renderer can compare without
// importing either package. The numbering matches `core.Severity` (Error = 1,
// Warning = 2) and extends it with the two LSP levels the TUI never painted; the
// zero value means "unset", which a renderer must treat as unknown rather than
// silently as an error.
type Severity int

const (
	SeverityUnknown Severity = iota
	SeverityError
	SeverityWarning
	SeverityInformation
	SeverityHint
)

// String is the spelling a status bar or a log line uses.
func (s Severity) String() string {
	switch s {
	case SeverityError:
		return "error"
	case SeverityWarning:
		return "warning"
	case SeverityInformation:
		return "info"
	case SeverityHint:
		return "hint"
	}
	return "unknown"
}

// DocumentRef identifies one buffer in an event payload or a status line without
// carrying its text. It is deliberately not Document: a renderer that only needs
// "which file, dirty?" must not receive a window of lines (and a subscriber that
// is not drawing must not allocate them).
type DocumentRef struct {
	Path     string
	Language string
	Dirty    bool
}

// Ref reduces a document window to its identity. Adapters use this when they
// publish FileSaved or compare a document, so the two adapters cannot drift.
func (d Document) Ref() DocumentRef {
	return DocumentRef{Path: d.Path, Language: d.Language, Dirty: d.Dirty}
}

// LSPState is the language server's phase, spelled for renderers. The TUI
// translates its own activation-state enum into these strings; the GUI reads the
// string directly and must not import the language server package (lint rule 9).
//
// The spelling is contract: it is what the status bar shows and what a test
// compares against, so renaming a value is a breaking change (ADR-0012 §4).
type LSPState string

const (
	// LSPOff means the language server was never needed (no Java project).
	LSPOff LSPState = "off"
	// LSPActivating covers the start-up phases (checking Java, starting,
	// importing the workspace, activating Spring).
	LSPActivating LSPState = "activating"
	// LSPReady means definitions, completion and diagnostics are available.
	LSPReady LSPState = "ready"
	// LSPFailed means activation failed; the message is in Status.Message.
	LSPFailed LSPState = "failed"
)

// GitStatus is the working tree summary both adapters show. Ahead/Behind count
// commits against the remote, Modified counts changed files, and Changed lists
// them so a tree can mark rows without a second request.
type GitStatus struct {
	Branch   string        // current branch, empty when not a repository
	Ahead    int           // commits not pushed
	Behind   int           // commits not pulled
	Modified int           // changed files (git.RepositoryStatus.Files length)
	Changed  []ChangedFile // the changed files, in tree order
}

// ChangedFile is one working-tree entry. Kind is a string rather than an enum
// from internal/git: a renderer may want to spell it, and viewmodel may not
// depend on that package (rule 7).
type ChangedFile struct {
	Path string
	// Kind spells one of internal/git's ChangeKind values, in the lower-case
	// form both adapters show: "modified", "staged", "untracked", "deleted",
	// "conflict". An unrecognised value is kept verbatim so a git state that does
	// not exist yet still renders instead of disappearing.
	Kind string
}

// Count reports how many entries are conflicts, which is the number both the
// TUI's notice and the GUI's status bar escalate on.
func (g GitStatus) Count() (conflicts int) {
	for _, file := range g.Changed {
		if file.Kind == "conflict" {
			conflicts++
		}
	}
	return conflicts
}

// Empty reports whether there is nothing to show for git (no repository, or a
// clean tree).
func (g GitStatus) Empty() bool { return g.Branch == "" && len(g.Changed) == 0 && g.Modified == 0 }

// Span is one run of a line that shares a token. A renderer paints a line by
// walking its spans and looking each Token up in the palette it already resolved,
// so no colour ever travels with the text.
type Span struct {
	Text string
	// Token is the renderer-neutral spelling of an internal/syntax token
	// ("keyword", "comment", …); "" means "default foreground". It is a string
	// rather than a syntax.Token because this package stays stdlib-only (lint
	// rule 7), and the vocabulary is the same closed set.
	Token string
}

// Highlighted is a document window whose lines carry tokens. It replaces
// Document's plain lines when a source can provide highlighting; when a source
// cannot (no grammar, or highlighting off) the renderer falls back to Document,
// which stays valid on its own.
//
// Span counts are per line, aligned with Document.FirstLine: Span.Line[i] is the
// buffer line Document.FirstLine+i.
type Highlighted struct {
	// Path/Language identify the document, so a renderer can check that the
	// highlight batch still belongs to the window it is painting.
	Path      string
	Language  string
	FirstLine int
	Lines     [][]Span // visible window, one slice of spans per line
}

// LineFor returns the spans of buffer line n, or nil when the batch does not
// cover it. Renderers treat nil as "paint with the default foreground".
func (h Highlighted) LineFor(n int) []Span {
	if h.FirstLine <= 0 || h.FirstLine > n {
		return nil
	}
	index := n - h.FirstLine
	if index < 0 || index >= len(h.Lines) {
		return nil
	}
	return h.Lines[index]
}

// Covers reports whether the batch describes this document window. A stale batch
// (from a previous file or an older scroll position) must never be painted, so
// the check is on identity and start line, not on length.
func (h Highlighted) Covers(document Document) bool {
	if document.Empty() || len(h.Lines) == 0 {
		return false
	}
	if h.Path != "" && h.Path != document.Path {
		return false
	}
	return h.FirstLine == document.FirstLine
}
