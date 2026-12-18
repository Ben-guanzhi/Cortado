package session

import (
	"context"
	"errors"
	"strings"
	"sync"

	core "gide/internal/editor-core"
	"gide/internal/viewmodel"
)

// Buffer is the headless document: which file is open, its text, whether it has
// unsaved changes, and the window a renderer may draw (ADR-0015 G3).
//
// It owns the facts both adapters must agree on. It does not own a widget, a
// cursor, diagnostics or a viewport — those stay in the adapter until G4/G5 have
// a reason to move them. That is why the TUI can adopt it without its editor
// behaving differently: the component keeps its tview TextArea as the view and
// pushes the text into the buffer on every change.
//
// A Buffer is safe for concurrent use: the TUI worker goroutines and the renderer
// goroutine both read it while the input goroutine writes.
type Buffer struct {
	mu sync.RWMutex

	files    core.FileAccess
	path     string
	language string
	// text is the live buffer; saved is the text as it was last read or written.
	// dirty is derived from the two, never set on its own.
	text  string
	saved string
	dirty bool
	// lines caches strings.Split(text, "\n") for Window. nil means "rebuild on
	// the next call", so an edit pays for the split once, not once per frame.
	lines []string
}

var (
	// ErrNoFile is returned when saving with no document open.
	ErrNoFile = errors.New("no file is open")
	// ErrUnsavedChanges is returned when opening another file would silently
	// discard the current buffer's edits.
	ErrUnsavedChanges = errors.New("file has unsaved changes")
)

// NewBuffer builds an empty buffer. A nil files access means local disk, which is
// what the TUI uses; remote mode injects its proxy.
func NewBuffer(files core.FileAccess) *Buffer {
	if files == nil {
		files = core.LocalFileAccess{}
	}
	return &Buffer{files: files}
}

// Open reads path and replaces the buffer with its contents. It refuses to
// discard unsaved edits, which is the rule the TUI already enforced; keeping it
// here means the GUI cannot forget it.
func (b *Buffer) Open(ctx context.Context, path string) (viewmodel.DocumentRef, error) {
	if err := ctx.Err(); err != nil {
		return viewmodel.DocumentRef{}, err
	}
	b.mu.RLock()
	dirty, files := b.dirty, b.files
	b.mu.RUnlock()
	if dirty {
		return viewmodel.DocumentRef{}, ErrUnsavedChanges
	}
	content, err := files.Read(ctx, path)
	if err != nil {
		return viewmodel.DocumentRef{}, err
	}
	if err := ctx.Err(); err != nil {
		return viewmodel.DocumentRef{}, err
	}
	text := string(content)
	b.mu.Lock()
	b.path = path
	b.language = LanguageID(path)
	b.text = text
	b.saved = text
	b.dirty = false
	b.lines = nil
	ref := viewmodel.DocumentRef{Path: b.path, Language: b.language}
	b.mu.Unlock()
	return ref, nil
}

// Save writes the buffer to its current path. A failed write leaves the buffer
// dirty, and an edit that raced the write keeps it dirty too: the flag always
// describes the text the writer did not persist.
func (b *Buffer) Save(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.RLock()
	path, text, files := b.path, b.text, b.files
	b.mu.RUnlock()
	if path == "" {
		return ErrNoFile
	}
	if err := files.Write(ctx, path, []byte(text)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	b.saved = text
	b.dirty = b.text != text
	b.mu.Unlock()
	return nil
}

// SetText replaces the live text and reports whether the buffer is now dirty.
// The renderer calls it whenever its widget changes, which is what keeps the
// widget and the shared document from drifting.
func (b *Buffer) SetText(text string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.text != text {
		b.text = text
		b.lines = nil
	}
	b.dirty = b.text != b.saved
	return b.dirty
}

// Revert throws the edits away and returns the restored text, so a renderer can
// repaint without a second read.
func (b *Buffer) Revert() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.text = b.saved
	b.lines = nil
	b.dirty = false
	return b.text
}

// Reset closes the document without touching the disk. Closing an editor tab and
// opening the next file must not carry the previous path, text or dirty flag
// along, and the next Open has to be allowed even after a discarded edit.
func (b *Buffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.path = ""
	b.language = ""
	b.text = ""
	b.saved = ""
	b.dirty = false
	b.lines = nil
}

// Text returns the whole buffer for the adapter that holds a whole-buffer widget
// (the TUI's TextArea). Renderers that only paint a window call Window instead.
func (b *Buffer) Text() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.text
}

// Path is the open file, empty when nothing is open.
func (b *Buffer) Path() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.path
}

// Language is the LSP language id for the open file, empty when nothing is open.
func (b *Buffer) Language() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.language
}

// Total is the number of buffer lines, 0 when nothing is open. It is the value
// a viewport clamps against, so an adapter can ask for the bounds without
// paying for a window.
func (b *Buffer) Total() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.path == "" {
		return 0
	}
	if b.lines == nil {
		b.lines = strings.Split(b.text, "\n")
	}
	return len(b.lines)
}

// Dirty reports whether the text differs from what was last read or written.
func (b *Buffer) Dirty() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.dirty
}

// Ref is the identity a renderer publishes or compares.
func (b *Buffer) Ref() viewmodel.DocumentRef {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return viewmodel.DocumentRef{Path: b.path, Language: b.language, Dirty: b.dirty}
}

// Window projects buffer lines [first, first+rows) as the renderer-neutral
// document. first is a 0-based buffer index (viewmodel.Viewport's convention);
// the returned FirstLine is 1-based, as viewmodel.Document requires.
//
// Outside the buffer, or with rows < 1, the window is empty but Total and the
// identity are still filled, so a scrollbar or a title can be drawn without the
// caller having to special-case it. A buffer with no document projects to the
// zero Document.
func (b *Buffer) Window(first, rows int) viewmodel.Document {
	b.mu.Lock()
	if b.lines == nil && b.path != "" {
		b.lines = strings.Split(b.text, "\n")
	}
	document := viewmodel.Document{
		Path:     b.path,
		Language: b.language,
		Dirty:    b.dirty,
		Total:    len(b.lines),
	}
	lines := b.lines
	b.mu.Unlock()

	if document.Path == "" {
		return viewmodel.Document{}
	}
	if first < 0 {
		first = 0
	}
	document.FirstLine = first + 1
	if rows < 1 || first >= len(lines) {
		return document
	}
	end := first + rows
	if end > len(lines) {
		end = len(lines)
	}
	window := make([]string, end-first)
	for index := first; index < end; index++ {
		// A CRLF file keeps its \r on disk but must never paint a stray carriage
		// return in a cell.
		window[index-first] = strings.TrimSuffix(lines[index], "\r")
	}
	document.Lines = window
	return document
}
