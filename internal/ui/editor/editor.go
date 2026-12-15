package editor

import (
	"context"
	"errors"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/rivo/uniseg"

	"gide/internal/event"
	"gide/internal/ui/theme"
)

type Position struct {
	Line   int
	Column int
}

type Severity uint8

const (
	SeverityError Severity = iota + 1
	SeverityWarning
)

type Diagnostic struct {
	Line     int
	Column   int
	Severity Severity
	Message  string
}

type Editor interface {
	Open(ctx context.Context, path string) error
	Save(ctx context.Context) error
	Close(ctx context.Context) error
	IsDirty() bool
	CursorPosition() Position
	Primitive() Primitive
}

type Updater func(func()) error

type Option func(*Component)

// FileAccess abstracts editor file I/O. The local implementation hits the
// disk; the remote implementation proxies through remote.file.*
// (internal/remote.NewFileAccess) so one editor serves both modes.
type FileAccess interface {
	Read(ctx context.Context, path string) ([]byte, error)
	Write(ctx context.Context, path string, content []byte) error
	Stat(ctx context.Context, path string) (FileInfo, error)
}

// FileInfo is the subset of os.FileInfo the editor needs.
type FileInfo struct {
	Exists bool
	IsDir  bool
	Size   int64
}

// LocalFileAccess is the default FileAccess (direct disk access).
type LocalFileAccess struct{}

// Read returns file contents for local mode.
func (LocalFileAccess) Read(ctx context.Context, path string) ([]byte, error) {
	return os.ReadFile(path)
}

// Write persists file contents for local mode.
func (LocalFileAccess) Write(ctx context.Context, path string, content []byte) error {
	return os.WriteFile(path, content, 0o644)
}

// Stat reports file metadata for local mode.
func (LocalFileAccess) Stat(ctx context.Context, path string) (FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return FileInfo{Exists: false}, nil
	}
	return FileInfo{Exists: true, IsDir: info.IsDir(), Size: info.Size()}, nil
}

func WithBus(bus *event.Bus) Option {
	return func(component *Component) { component.bus = bus }
}

func WithUpdater(updater Updater) Option {
	return func(component *Component) { component.updater = updater }
}

// WithFileAccess overrides editor file I/O (remote mode injects a proxy).
func WithFileAccess(access FileAccess) Option {
	return func(component *Component) { component.files = access }
}

var (
	ErrNoFile         = errors.New("no file is open")
	ErrUnsavedChanges = errors.New("file has unsaved changes")
	ErrEditorClosed   = errors.New("editor is closed")
)

type Component struct {
	view *editorView

	mu               sync.RWMutex
	bus              *event.Bus
	updater          Updater
	files            FileAccess
	path             string
	savedText        string
	dirty            bool
	diagnostics      []Diagnostic
	cursor           Position
	closed           bool
	version          uint64
	highlightPending bool
	highlightLines   []highlightLine
	highlightCancel  context.CancelFunc
	worker           *highlightWorker

	onChanged    func(bool)
	onOpened     func(string)
	onTitle      func(string, bool)
	onCursor     func(Position)
	onDiagnostic func(string)
	onError      func(error)
}

func New(options ...Option) *Component {
	component := &Component{
		files:   LocalFileAccess{},
		updater: func(update func()) error { update(); return nil },
	}
	for _, option := range options {
		option(component)
	}
	component.view = newEditorView(component)
	return component
}

func (c *Component) Open(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.RLock()
	closed, dirty := c.closed, c.dirty
	c.mu.RUnlock()
	if closed {
		return ErrEditorClosed
	}
	if dirty {
		return ErrUnsavedChanges
	}
	files := c.files
	content, err := files.Read(ctx, path)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	c.view.loading = true
	c.view.area.SetText(string(content), false)
	c.view.loading = false
	c.mu.Lock()
	c.path = path
	c.savedText = string(content)
	c.dirty = false
	c.diagnostics = nil
	c.highlightLines = nil
	c.cursor = Position{Line: 1, Column: 1}
	c.mu.Unlock()
	c.notifyTitle()
	if c.onCursor != nil {
		c.onCursor(c.cursor)
	}
	c.notifyDiagnostic()
	c.scheduleHighlight(string(content))
	if c.onOpened != nil {
		c.onOpened(path)
	}
	return nil
}

func (c *Component) Save(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.RLock()
	path, closed := c.path, c.closed
	c.mu.RUnlock()
	if closed {
		return ErrEditorClosed
	}
	if path == "" {
		return ErrNoFile
	}
	files := c.files
	text := c.view.area.GetText()
	if err := files.Write(ctx, path, []byte(text)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	c.savedText = text
	c.dirty = false
	bus := c.bus
	c.mu.Unlock()
	c.notifyChanged(false)
	c.notifyTitle()
	if bus != nil {
		return bus.Publish(ctx, event.Event{Type: event.FileSaved, Payload: path})
	}
	return nil
}

func (c *Component) Close(ctx context.Context) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ctx.Err()
	}
	c.closed = true
	if c.highlightCancel != nil {
		c.highlightCancel()
	}
	worker := c.worker
	c.worker = nil
	c.mu.Unlock()
	worker.Stop()
	return ctx.Err()
}

func (c *Component) IsDirty() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.dirty
}

func (c *Component) CursorPosition() Position {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cursor
}

func (c *Component) Path() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.path
}

func (c *Component) SetTheme(colors theme.Theme) {
	c.view.SetTheme(colors)
}

func (c *Component) Primitive() Primitive {
	return c.view
}

func (c *Component) Text() string {
	return c.view.area.GetText()
}

func (c *Component) SetPlaceholder(text string) {
	c.view.area.SetPlaceholder(text)
}

func (c *Component) SetChangedHandler(handler func(bool)) {
	c.onChanged = handler
}

func (c *Component) SetOpenedHandler(handler func(string)) {
	c.onOpened = handler
}

func (c *Component) SetTitleHandler(handler func(string, bool)) {
	c.onTitle = handler
}

func (c *Component) SetCursorHandler(handler func(Position)) {
	c.onCursor = handler
}

func (c *Component) SetDiagnosticHandler(handler func(string)) {
	c.onDiagnostic = handler
}

func (c *Component) SetErrorHandler(handler func(error)) {
	c.onError = handler
}

func (c *Component) SetDiagnostics(diagnostics []Diagnostic) {
	c.mu.Lock()
	c.diagnostics = append(c.diagnostics[:0], diagnostics...)
	c.mu.Unlock()
	c.notifyDiagnostic()
}

func (c *Component) DiscardChanges() {
	c.mu.RLock()
	savedText := c.savedText
	c.mu.RUnlock()
	c.view.loading = true
	c.view.area.SetText(savedText, false)
	c.view.loading = false
	c.mu.Lock()
	c.dirty = false
	c.mu.Unlock()
	c.notifyChanged(false)
	c.notifyTitle()
	c.scheduleHighlight(savedText)
	c.cursorMoved()
}

func (c *Component) Find(query string, caseSensitive bool) bool {
	if query == "" {
		return false
	}
	text := c.view.area.GetText()
	pattern := searchPattern(query, caseSensitive)
	matches := pattern.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return false
	}
	_, _, current := c.view.area.GetSelection()
	for _, match := range matches {
		if match[0] >= current {
			c.view.area.Select(match[0], match[1])
			return true
		}
	}
	c.view.area.Select(matches[0][0], matches[0][1])
	return true
}

func (c *Component) ReplaceCurrent(query, replacement string, caseSensitive bool) bool {
	if query == "" || !c.view.area.HasSelection() {
		return false
	}
	selected, start, end := c.view.area.GetSelection()
	match := searchPattern(query, caseSensitive).FindStringIndex(selected)
	if match == nil || match[0] != 0 || match[1] != len(selected) {
		return false
	}
	c.view.area.Replace(start, end, replacement)
	return true
}

func (c *Component) ReplaceAll(query, replacement string, caseSensitive bool) int {
	if query == "" {
		return 0
	}
	text := c.view.area.GetText()
	pattern := searchPattern(query, caseSensitive)
	updated := pattern.ReplaceAllStringFunc(text, func(string) string { return replacement })
	count := len(pattern.FindAllStringIndex(text, -1))
	if count == 0 {
		return 0
	}
	c.view.area.Replace(0, len(text), updated)
	return count
}

func (c *Component) Select(line, column int) {
	c.SelectPosition(Position{Line: line, Column: column})
}

func (c *Component) SelectPosition(position Position) {
	if position.Line < 1 || position.Column < 1 {
		return
	}
	text := c.view.area.GetText()
	offset, ok := textOffset(text, position)
	if !ok {
		return
	}
	c.view.area.Select(offset, offset)
}

type Edit struct {
	Start       Position
	End         Position
	Replacement string
}

func (c *Component) ApplyEdits(edits []Edit) bool {
	text := c.view.area.GetText()
	type offsetEdit struct {
		start       int
		end         int
		replacement string
	}
	offsets := make([]offsetEdit, 0, len(edits))
	for _, edit := range edits {
		start, startOK := textOffset(text, edit.Start)
		end, endOK := textOffset(text, edit.End)
		if !startOK || !endOK || end < start {
			return false
		}
		for _, previous := range offsets {
			if start < previous.end && end > previous.start {
				return false
			}
		}
		offsets = append(offsets, offsetEdit{start: start, end: end, replacement: edit.Replacement})
	}
	sort.Slice(offsets, func(i, j int) bool { return offsets[i].start < offsets[j].start })
	var updated strings.Builder
	previous := 0
	for _, edit := range offsets {
		updated.WriteString(text[previous:edit.start])
		updated.WriteString(edit.replacement)
		previous = edit.end
	}
	updated.WriteString(text[previous:])
	c.view.area.Replace(0, len(text), updated.String())
	return true
}

func (c *Component) ApplyEdit(start, end Position, replacement string) bool {
	return c.ApplyEdits([]Edit{{Start: start, End: end, Replacement: replacement}})
}

func textOffset(text string, position Position) (int, bool) {
	if position.Line < 1 || position.Column < 1 {
		return 0, false
	}
	lineStart := 0
	for line := 1; line < position.Line; line++ {
		index := strings.IndexByte(text[lineStart:], '\n')
		if index < 0 {
			return 0, false
		}
		lineStart += index + 1
	}
	lineEnd := len(text)
	if index := strings.IndexByte(text[lineStart:], '\n'); index >= 0 {
		lineEnd = lineStart + index
	}
	character := 0
	for offset, value := range text[lineStart:lineEnd] {
		if character == position.Column-1 {
			return lineStart + offset, true
		}
		character++
		if value == '\r' && offset+1 < lineEnd && text[lineStart+offset+1] == '\n' {
			return 0, false
		}
	}
	if character == position.Column-1 {
		return lineEnd, true
	}
	return 0, false
}

func (c *Component) textChanged() {
	text := c.view.area.GetText()
	c.mu.Lock()
	c.dirty = text != c.savedText
	dirty := c.dirty
	c.mu.Unlock()
	c.notifyChanged(dirty)
	c.notifyTitle()
	c.scheduleHighlight(text)
	c.cursorMoved()
}

func (c *Component) cursorMoved() {
	_, _, row, column := c.view.area.GetCursor()
	position := Position{Line: 1, Column: 1}
	if row >= 0 {
		position.Line = row + 1
	}
	if column >= 0 {
		position.Column = displayColumnToCharacter(c.Text(), row, column) + 1
	}
	c.mu.Lock()
	c.cursor = position
	c.mu.Unlock()
	if c.onCursor != nil {
		c.onCursor(position)
	}
	c.notifyDiagnostic()
}

func (c *Component) scheduleHighlight(text string) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.version++
	c.highlightPending = true
	version := c.version
	if c.highlightCancel != nil {
		c.highlightCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.highlightCancel = cancel
	path := c.path
	worker := c.worker
	if worker == nil {
		worker = startHighlightWorker(c.applyHighlight)
		c.worker = worker
	}
	language := languageForPath(path)
	worker.Request(highlightRequest{
		Context:  ctx,
		Version:  version,
		Language: language,
		Source:   []byte(text),
		Disabled: language == "" || len(text) > maxHighlightSize,
	})
	c.mu.Unlock()
}

func (c *Component) applyHighlight(result highlightResult, version uint64, err error) {
	update := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.closed || version != c.version {
			return
		}
		c.highlightPending = false
		if err != nil {
			c.highlightLines = nil
			if c.onError != nil {
				c.onError(err)
			}
		} else {
			if len(c.highlightLines) != len(result.Lines) {
				c.highlightLines = make([]highlightLine, len(result.Lines))
				for row := range result.Lines {
					result.Changed[row] = true
				}
			}
			for row, changed := range result.Changed {
				if changed && row < len(result.Lines) {
					c.highlightLines[row] = result.Lines[row]
				}
			}
		}
	}
	if c.updater == nil {
		return
	}
	_ = c.updater(update)
}

func (c *Component) notifyChanged(dirty bool) {
	if c.onChanged != nil {
		c.onChanged(dirty)
	}
}

func (c *Component) notifyTitle() {
	if c.onTitle == nil {
		return
	}
	c.mu.RLock()
	path, dirty := c.path, c.dirty
	c.mu.RUnlock()
	c.onTitle(path, dirty)
}

func (c *Component) notifyDiagnostic() {
	if c.onDiagnostic == nil {
		return
	}
	c.mu.RLock()
	position, diagnostics := c.cursor, append([]Diagnostic(nil), c.diagnostics...)
	c.mu.RUnlock()
	message := ""
	for _, severity := range []Severity{SeverityError, SeverityWarning} {
		for _, diagnostic := range diagnostics {
			if diagnostic.Line == position.Line && diagnostic.Severity == severity {
				message = diagnostic.Message
				break
			}
		}
		if message != "" {
			break
		}
	}
	c.onDiagnostic(message)
}

func searchPattern(query string, caseSensitive bool) *regexp.Regexp {
	prefix := ""
	if !caseSensitive {
		prefix = "(?i)"
	}
	return regexp.MustCompile(prefix + regexp.QuoteMeta(query))
}

func displayColumnToCharacter(text string, row, column int) int {
	if row < 0 {
		return 0
	}
	lines := strings.Split(text, "\n")
	if row >= len(lines) {
		return 0
	}
	width := 0
	character := 0
	graphemes := uniseg.NewGraphemes(lines[row])
	for graphemes.Next() {
		clusterWidth := graphemes.Width()
		if graphemes.Str() == "\t" {
			clusterWidth = 4
		}
		if width+clusterWidth > column {
			break
		}
		width += clusterWidth
		character++
	}
	return character
}

var _ Editor = (*Component)(nil)
