package editor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/rivo/uniseg"

	"gide/internal/event"
	"gide/internal/ui/theme"
)

func TestTextOffsetAndCompletionEdits(t *testing.T) {
	text := "class Demo {}\nString na;\n"
	for _, position := range []Position{{Line: 2, Column: 8}, {Line: 2, Column: 10}} {
		if _, ok := textOffset(text, position); !ok {
			t.Fatalf("textOffset(%#v) failed", position)
		}
	}
	component := New()
	defer component.Close(context.Background())
	component.view.area.SetText(text, false)
	if !component.ApplyEdit(Position{Line: 2, Column: 8}, Position{Line: 2, Column: 10}, "name") {
		t.Fatal("valid edit failed")
	}
	if component.Text() != "class Demo {}\nString name;\n" {
		t.Fatalf("text = %q", component.Text())
	}
}

func TestComponentOpenEditUndoAndSave(t *testing.T) {
	path := writeEditorFile(t, "Demo.java", "class Demo {}\n")
	bus := event.New(8)
	defer bus.Close(context.Background())
	saved, err := bus.Subscribe(context.Background(), event.FileSaved)
	if err != nil {
		t.Fatal(err)
	}
	defer saved.Unsubscribe()
	component := New(WithBus(bus))
	defer component.Close(context.Background())

	if err := component.Open(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	if component.IsDirty() || component.Path() != path || component.Text() != "class Demo {}\n" {
		t.Fatal("opened file state is incorrect")
	}
	component.view.area.Replace(component.TextLength(), component.TextLength(), "// changed\n")
	if !component.IsDirty() {
		t.Fatal("edit should mark the component dirty")
	}
	component.Primitive().InputHandler()(tcell.NewEventKey(tcell.KeyCtrlZ, 0, tcell.ModNone), func(tview.Primitive) {})
	if component.IsDirty() {
		t.Fatal("undo back to the saved content should clear dirty")
	}
	component.view.area.Replace(component.TextLength(), component.TextLength(), "// saved\n")
	if err := component.Save(context.Background()); err != nil {
		t.Fatal(err)
	}
	if component.IsDirty() {
		t.Fatal("save should clear dirty")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "class Demo {}\n// saved\n" {
		t.Fatalf("saved content = %q", content)
	}
	select {
	case notification := <-saved.Events:
		if notification.Type != event.FileSaved || notification.Payload != path {
			t.Fatalf("event = %#v", notification)
		}
	case <-time.After(time.Second):
		t.Fatal("FileSaved event was not published")
	}
}

func TestComponentRejectsDirtyOpenAndClosedSave(t *testing.T) {
	first := writeEditorFile(t, "first.java", "class First {}\n")
	second := writeEditorFile(t, "second.java", "class Second {}\n")
	component := New()
	defer component.Close(context.Background())
	if err := component.Open(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	component.view.area.Replace(0, 0, " ")
	if err := component.Open(context.Background(), second); !errors.Is(err, ErrUnsavedChanges) {
		t.Fatalf("dirty Open() error = %v", err)
	}
	component.DiscardChanges()
	if component.IsDirty() || component.Text() != "class First {}\n" {
		t.Fatalf("discarded state: text = %q, dirty = %v", component.Text(), component.IsDirty())
	}
	if err := component.Open(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	if component.Text() != "class Second {}\n" {
		t.Fatalf("text = %q", component.Text())
	}
	if err := component.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := component.Save(context.Background()); !errors.Is(err, ErrEditorClosed) {
		t.Fatalf("closed Save() error = %v", err)
	}
}

func TestComponentSaveRequiresFile(t *testing.T) {
	component := New()
	defer component.Close(context.Background())
	if err := component.Save(context.Background()); !errors.Is(err, ErrNoFile) {
		t.Fatalf("Save() error = %v", err)
	}
}

func TestComponentFindAndReplace(t *testing.T) {
	component := New()
	defer component.Close(context.Background())
	if err := component.Open(context.Background(), writeEditorFile(t, "search.txt", "foo Foo foo\n")); err != nil {
		t.Fatal(err)
	}
	if !component.Find("foo", true) {
		t.Fatal("first match not found")
	}
	if selected, _, _ := component.view.area.GetSelection(); selected != "foo" {
		t.Fatalf("selection = %q", selected)
	}
	if !component.Find("foo", true) {
		t.Fatal("second match not found")
	}
	if !component.ReplaceCurrent("foo", "bar", true) {
		t.Fatal("current match not replaced")
	}
	if component.Text() != "foo Foo bar\n" {
		t.Fatalf("text after replace = %q", component.Text())
	}
	if count := component.ReplaceAll("foo", "$1", false); count != 2 {
		t.Fatalf("ReplaceAll() count = %d", count)
	}
	if component.Text() != "$1 $1 bar\n" {
		t.Fatalf("literal replacement text = %q", component.Text())
	}
}

func TestComponentTabCursorAndDiagnostics(t *testing.T) {
	component := New()
	defer component.Close(context.Background())
	if err := component.Open(context.Background(), writeEditorFile(t, "tab.txt", "one\ntwo\n")); err != nil {
		t.Fatal(err)
	}
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	component.view.SetRect(0, 0, 80, 8)
	application := tview.NewApplication().SetScreen(screen)
	application.SetRoot(component.Primitive(), true).SetFocus(component.Primitive())
	component.view.Draw(screen)
	var message string
	component.SetDiagnosticHandler(func(value string) { message = value })
	component.SetDiagnostics([]Diagnostic{
		{Line: 1, Severity: SeverityWarning, Message: "warning"},
		{Line: 1, Severity: SeverityError, Message: "error"},
		{Line: 2, Severity: SeverityWarning, Message: "second line warning"},
	})
	component.Select(1, 1)
	component.cursorMoved()
	if message != "error" {
		t.Fatalf("diagnostic message = %q", message)
	}
	component.Select(2, 1)
	component.cursorMoved()
	if message != "second line warning" {
		t.Fatalf("diagnostic message after moving = %q", message)
	}
	component.Primitive().InputHandler()(tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone), func(tview.Primitive) {})
	if component.Text() != "one\n  two\n" {
		t.Fatalf("tab insertion text = %q", component.Text())
	}
}

func TestHighlighterLanguages(t *testing.T) {
	tests := []struct {
		name     string
		language highlightLanguage
		source   string
		tokens   map[string]theme.Token
	}{
		{
			name: "java", language: languageJava,
			source: "@Override\nclass Demo { String s = \"x\"; // note\nboolean ok = true; }",
			tokens: map[string]theme.Token{"Override": theme.Annotation, "class": theme.Keyword, "\"x\"": theme.String, "note": theme.Comment, "true": theme.Keyword},
		},
		{
			name: "yaml", language: languageYAML,
			source: "# note\nname: \"demo\"\nenabled: true\ncount: 2",
			tokens: map[string]theme.Token{"note": theme.Comment, "\"demo\"": theme.String, "true": theme.Keyword, "2": theme.String},
		},
		{
			name: "properties", language: languageProperties,
			source: "# note\napp.name=demo\napp.message=hello",
			tokens: map[string]theme.Token{"note": theme.Comment, "app.name": theme.Keyword, "hello": theme.String},
		},
		{
			name: "xml", language: languageXML,
			source: "<!-- note --><root attr=\"value\"><child/></root>",
			tokens: map[string]theme.Token{"note": theme.Comment, "root": theme.Keyword, "attr": theme.Annotation, "\"value\"": theme.String},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			highlighter, err := newHighlighter(test.language)
			if err != nil {
				t.Fatal(err)
			}
			defer highlighter.close()
			result, err := highlighter.highlight(context.Background(), []byte(test.source))
			if err != nil {
				t.Fatal(err)
			}
			for text, want := range test.tokens {
				offset := strings.Index(test.source, text)
				if offset < 0 {
					t.Fatalf("%q is absent from source", text)
				}
				if got := tokenAtOffset(result, test.source, offset); got != want {
					t.Errorf("token for %q = %q, want %q", text, got, want)
				}
			}
		})
	}
}

func TestHighlighterIncrementalLineInsertion(t *testing.T) {
	highlighter, err := newHighlighter(languageJava)
	if err != nil {
		t.Fatal(err)
	}
	defer highlighter.close()
	initial := "class Demo {\nString a = \"a\";\nString b = \"b\";\n}"
	if _, err := highlighter.highlight(context.Background(), []byte(initial)); err != nil {
		t.Fatal(err)
	}
	updated := "class Demo {\nString inserted = \"i\";\nString a = \"a\";\nString b = \"b\";\n}"
	result, err := highlighter.highlight(context.Background(), []byte(updated))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"\"i\"", "\"a\"", "\"b\""} {
		offset := strings.Index(updated, text)
		if got := tokenAtOffset(result, updated, offset); got != theme.String {
			t.Errorf("token for %q after insertion = %q", text, got)
		}
	}
}

func TestComponentLargeFileDisablesHighlight(t *testing.T) {
	path := writeEditorFile(t, "large.java", strings.Repeat("x", maxHighlightSize+1))
	component := New()
	defer component.Close(context.Background())
	if err := component.Open(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		component.mu.RLock()
		processed := !component.highlightPending && len(component.highlightLines) == 0
		component.mu.RUnlock()
		if processed {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("large file did not fall back to basic coloring")
}

func TestEditorViewDrawsGutterDiagnosticsAndTokens(t *testing.T) {
	component := New()
	defer component.Close(context.Background())
	if err := component.Open(context.Background(), writeEditorFile(t, "Draw.java", "class Demo {}\n")); err != nil {
		t.Fatal(err)
	}
	waitForHighlight(t, component)
	component.SetDiagnostics([]Diagnostic{{Line: 1, Severity: SeverityError, Message: "broken"}})
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	component.view.SetRect(0, 0, 80, 8)
	application := tview.NewApplication().SetScreen(screen)
	application.SetRoot(component.Primitive(), true).SetFocus(component.Primitive())
	component.view.Draw(screen)

	if primary, _, _, _ := screen.GetContent(2, 1); primary != '1' {
		t.Fatalf("line number rune = %q", primary)
	}
	if primary, _, _, _ := screen.GetContent(4, 1); primary != 'E' {
		t.Fatalf("diagnostic rune = %q", primary)
	}
	primary, _, style, _ := screen.GetContent(7, 1)
	foreground, background, _ := style.Decompose()
	if primary != 'c' || foreground != theme.Default().Colors[theme.Keyword] {
		t.Fatalf("keyword cell = %q, foreground = %v", primary, foreground)
	}
	if background != tcell.ColorDarkBlue {
		t.Fatalf("current line background = %v", background)
	}
}

func TestComponentCloseStopsHighlightWorker(t *testing.T) {
	component := New()
	if err := component.Open(context.Background(), writeEditorFile(t, "Close.java", "class Demo {}\n")); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 50; index++ {
		component.view.area.Replace(0, 0, " ")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := component.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestComponentCloseDoesNotWaitForBlockedUIUpdate(t *testing.T) {
	applying := make(chan struct{})
	release := make(chan struct{})
	component := New(WithUpdater(func(func()) error {
		close(applying)
		<-release
		return nil
	}))
	if err := component.Open(context.Background(), writeEditorFile(t, "Blocked.java", "class Demo {}\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-applying:
	case <-time.After(2 * time.Second):
		t.Fatal("highlight did not reach the UI updater")
	}
	component.mu.RLock()
	worker := component.worker
	component.mu.RUnlock()
	closed := make(chan error, 1)
	go func() { closed <- component.Close(context.Background()) }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("Close blocked on a pending UI update")
	}
	close(release)
	select {
	case <-worker.deliveryDone:
	case <-time.After(2 * time.Second):
		t.Fatal("highlight delivery goroutine did not exit")
	}
}

func TestComponentConcurrentHighlightSchedulingAndClose(t *testing.T) {
	for index := 0; index < 100; index++ {
		component := New()
		start := make(chan struct{})
		scheduled := make(chan struct{})
		closed := make(chan struct{})
		go func() {
			<-start
			component.scheduleHighlight("")
			close(scheduled)
		}()
		go func() {
			<-start
			if err := component.Close(context.Background()); err != nil {
				t.Error(err)
			}
			close(closed)
		}()
		close(start)
		<-scheduled
		<-closed
	}
}

func (c *Component) TextLength() int {
	return c.view.area.GetTextLength()
}

func writeEditorFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func tokenAtOffset(result highlightResult, source string, offset int) theme.Token {
	row := strings.Count(source[:offset], "\n")
	lineStart := strings.LastIndex(source[:offset], "\n") + 1
	text := source[lineStart:]
	if newline := strings.IndexByte(text, '\n'); newline >= 0 {
		text = text[:newline]
	}
	localOffset := offset - lineStart
	graphemes := uniseg.NewGraphemes(text)
	cluster := 0
	for graphemes.Next() {
		from, to := graphemes.Positions()
		if localOffset >= from && localOffset < to {
			return result.lines[row].clusters[cluster].token
		}
		cluster++
	}
	return ""
}

func waitForHighlight(t *testing.T, component *Component) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		component.mu.RLock()
		ready := len(component.highlightLines) > 0
		component.mu.RUnlock()
		if ready {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timed out waiting for syntax highlighting")
}
