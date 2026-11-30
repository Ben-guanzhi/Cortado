package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"gide/internal/event"
	"gide/internal/lsp"
	editorui "gide/internal/ui/editor"
	"gide/internal/ui/statusbar"
)

func findList(primitive tview.Primitive) *tview.List {
	if list, ok := primitive.(*tview.List); ok {
		return list
	}
	if flex, ok := primitive.(*tview.Flex); ok {
		for index := 0; index < flex.GetItemCount(); index++ {
			item := flex.GetItem(index)
			if item != nil {
				if list := findList(item); list != nil {
					return list
				}
			}
		}
	}
	return nil
}

func TestDocumentSyncOpensChangesAndCloses(t *testing.T) {
	server := &fakeLanguageServer{opened: make(chan lsp.Document, 2), changed: make(chan lsp.ContentChange, 2)}
	ide := newIDE("spring-app", event.New(8), tview.NewApplication(), WithLanguageServer(server))
	path := filepath.Join(t.TempDir(), "Demo.java")
	if err := os.WriteFile(path, []byte("class Demo {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ide.activeEditor.Open(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	ide.workers.Wait()
	select {
	case document := <-server.opened:
		if document.LanguageID != "java" || document.Version != 1 || document.Text != "class Demo {}\n" {
			t.Fatalf("opened document = %#v", document)
		}
	case <-time.After(time.Second):
		t.Fatal("document was not opened")
	}
	ide.activeEditor.ApplyEdit(editorui.Position{Line: 1, Column: 7}, editorui.Position{Line: 1, Column: 11}, "Changed")
	ide.workers.Wait()
	select {
	case change := <-server.changed:
		if change.Text != "class Changed {}\n" {
			t.Fatalf("change = %#v", change)
		}
	case <-time.After(time.Second):
		t.Fatal("document change was not synchronized")
	}
	ide.syncDocument(nil)
	ide.workers.Wait()
	server.mu.Lock()
	_, open := server.documents[protocol.DocumentURI(uri.File(path))]
	server.mu.Unlock()
	if open {
		t.Fatal("document remained open after closing the editor")
	}
}

func TestDocumentSyncDropsStaleUpdates(t *testing.T) {
	server := &fakeLanguageServer{opened: make(chan lsp.Document, 1)}
	sync := &documentSync{server: server, generation: 2}
	path := filepath.Join(t.TempDir(), "Demo.java")
	sync.update(context.Background(), path, "stale", 1)
	select {
	case document := <-server.opened:
		t.Fatalf("stale document was opened: %#v", document)
	default:
	}
	sync.update(context.Background(), path, "current", 2)
	select {
	case document := <-server.opened:
		if document.Text != "current" {
			t.Fatalf("opened text = %q", document.Text)
		}
	case <-time.After(time.Second):
		t.Fatal("current document was not opened")
	}
}

func TestLSPPositionUsesUTF16AndRuneColumns(t *testing.T) {
	position := lspPosition("a😀b", editorui.Position{Line: 1, Column: 3})
	if position.Line != 0 || position.Character != 3 {
		t.Fatalf("position = %#v", position)
	}
	if got := utf16ColumnToCharacter("a😀b", 0, 3); got != 2 {
		t.Fatalf("character column = %d, want 2", got)
	}
}

func TestApplyCompletionUsesTextEditAndAdditionalEdits(t *testing.T) {
	component := editorui.New()
	defer component.Close(context.Background())
	path := filepath.Join(t.TempDir(), "Demo.java")
	if err := os.WriteFile(path, []byte("class Demo {}\nString na;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := component.Open(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	_, screen := simulationIDEApplication(t)
	component.Primitive().SetRect(0, 0, 80, 10)
	component.Primitive().Draw(screen)
	component.Select(2, 10)
	item := protocol.CompletionItem{
		Label: "name", InsertText: "name",
		TextEdit: &protocol.TextEdit{Range: protocol.Range{
			Start: protocol.Position{Line: 1, Character: 7}, End: protocol.Position{Line: 1, Character: 9},
		}, NewText: "name"},
		AdditionalTextEdits: []protocol.TextEdit{{Range: protocol.Range{
			Start: protocol.Position{Line: 0, Character: 0}, End: protocol.Position{Line: 0, Character: 0},
		}, NewText: "// import\n"}},
	}
	if !applyCompletion(component, item) || component.Text() != "// import\nclass Demo {}\nString name;\n" {
		t.Fatalf("completion text = %q", component.Text())
	}
	item.AdditionalTextEdits[0].Range.Start = protocol.Position{Line: 1, Character: 7}
	item.AdditionalTextEdits[0].Range.End = protocol.Position{Line: 1, Character: 9}
	if applyCompletion(component, item) {
		t.Fatal("overlapping completion edits were accepted")
	}
}

func TestApplyCompletionConvertsUTF16Ranges(t *testing.T) {
	component := editorui.New()
	defer component.Close(context.Background())
	path := filepath.Join(t.TempDir(), "Demo.java")
	if err := os.WriteFile(path, []byte("a😀na;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := component.Open(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	item := protocol.CompletionItem{
		Label: "name",
		TextEdit: &protocol.TextEdit{
			Range: protocol.Range{
				Start: protocol.Position{Line: 0, Character: 3},
				End:   protocol.Position{Line: 0, Character: 5},
			},
			NewText: "name",
		},
	}
	if !applyCompletion(component, item) || component.Text() != "a😀name;\n" {
		t.Fatalf("completion text = %q", component.Text())
	}
}

func TestExpandSnippet(t *testing.T) {
	for _, test := range []struct {
		name   string
		source string
		text   string
		cursor int
	}{
		{name: "plain tab stop", source: "hello $1", text: "hello ", cursor: 6},
		{name: "placeholder and final tab stop", source: "public ${1:name}() {\n\t${0}\n}", text: "public name() {\n\t\n}", cursor: 7},
		{name: "nested placeholders", source: "${1:foo ${2:bar}}", text: "foo bar", cursor: 0},
		{name: "choice", source: "${1|first,second|}", text: "first", cursor: 0},
		{name: "numeric tab order", source: "$10 $2", text: " ", cursor: 1},
		{name: "escapes", source: `\${1:literal} \$1 \}`, text: "${1:literal} $1 }", cursor: len("${1:literal} $1 }")},
	} {
		t.Run(test.name, func(t *testing.T) {
			expanded, ok := expandSnippet(test.source)
			if !ok || expanded.text != test.text || expanded.cursorOffset() != test.cursor {
				t.Fatalf("expandSnippet() = %#v, cursor %d, %v", expanded, expanded.cursorOffset(), ok)
			}
		})
	}
	for _, source := range []string{"${1:unclosed", "${TM_FILENAME}", "$x", `trailing\`} {
		if _, ok := expandSnippet(source); ok {
			t.Fatalf("invalid snippet %q was accepted", source)
		}
	}
}

func TestApplyCompletionExpandsSnippetAndSelectsTabStop(t *testing.T) {
	component := editorui.New()
	defer component.Close(context.Background())
	path := filepath.Join(t.TempDir(), "Demo.java")
	if err := os.WriteFile(path, []byte("one\na😀na;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := component.Open(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	_, screen := simulationIDEApplication(t)
	component.Primitive().SetRect(0, 0, 80, 10)
	component.Primitive().Draw(screen)
	item := protocol.CompletionItem{
		Label: "name", InsertTextFormat: protocol.InsertTextFormatSnippet,
		TextEdit: &protocol.TextEdit{Range: protocol.Range{
			Start: protocol.Position{Line: 1, Character: 3}, End: protocol.Position{Line: 1, Character: 5},
		}, NewText: "${1:name}($2)"},
		AdditionalTextEdits: []protocol.TextEdit{{Range: protocol.Range{
			Start: protocol.Position{Line: 0, Character: 0}, End: protocol.Position{Line: 0, Character: 3},
		}, NewText: "longer"}},
	}
	if !applyCompletion(component, item) {
		t.Fatal("snippet completion was rejected")
	}
	if component.Text() != "longer\na😀name();\n" {
		t.Fatalf("completion text = %q", component.Text())
	}
	if position := component.CursorPosition(); position.Line != 2 || position.Column != 3 {
		t.Fatalf("cursor = %#v, want line 2 column 3", position)
	}
	item.TextEdit.NewText = "${1:unclosed"
	if applyCompletion(component, item) {
		t.Fatal("invalid snippet completion was accepted")
	}
}

func TestNativeSmokeCompletionAndDefinition(t *testing.T) {
	t.Logf("native smoke platform: %s/%s", runtime.GOOS, runtime.GOARCH)
	bus := event.New(16)
	application, _ := simulationIDEApplication(t)
	requested := make(chan protocol.Position, 2)
	server := &fakeLanguageServer{
		completion: func(_ context.Context, document protocol.DocumentURI, position protocol.Position) (protocol.CompletionList, error) {
			requested <- position
			return protocol.CompletionList{Items: []protocol.CompletionItem{{
				Label: "name", InsertText: "${1:name}()", InsertTextFormat: protocol.InsertTextFormatSnippet,
				TextEdit: &protocol.TextEdit{Range: protocol.Range{
					Start: protocol.Position{Line: 1, Character: 9}, End: protocol.Position{Line: 1, Character: 11},
				}, NewText: "${1:name}()"},
			}}}, nil
		},
		definition: func(_ context.Context, document protocol.DocumentURI, position protocol.Position) ([]protocol.Location, error) {
			requested <- position
			return []protocol.Location{{URI: document, Range: protocol.Range{Start: protocol.Position{Line: 1, Character: 6}}}}, nil
		},
	}
	server.setState(lsp.Ready)
	ide := newIDE("spring-app", bus, application, WithLanguageServer(server))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	path := filepath.Join(t.TempDir(), "Demo.java")
	if err := os.WriteFile(path, []byte("class Demo {\n  String na;\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ide.terminal.queueUpdate(ctx, func() {
		if err := ide.activeEditor.Open(ctx, path); err != nil {
			t.Fatal(err)
		}
		application.SetFocus(ide.editor)
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return ide.activeEditor.Path() == path })
	if err := ide.terminal.queueUpdate(ctx, func() { ide.activeEditor.Select(2, 10) }); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		var state statusbar.Status
		if err := ide.terminal.queueUpdate(ctx, func() { state = ide.statusState }); err != nil {
			t.Fatal(err)
		}
		if state.Line == 2 && state.Column == 10 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cursor state = %#v, component = %#v", state, ide.activeEditor.CursorPosition())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := ide.terminal.queueUpdate(ctx, ide.requestCompletion); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return ide.presenter.IsActive() })
	select {
	case position := <-requested:
		if position.Line != 1 || position.Character != 9 {
			t.Fatalf("completion position = %#v", position)
		}
	case <-time.After(time.Second):
		t.Fatal("completion was not requested")
	}
	if err := ide.terminal.queueUpdate(ctx, func() {
		_, primitive := ide.pages.GetFrontPage()
		list := findList(primitive)
		if list == nil {
			t.Fatal("completion list not found")
		}
		list.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(tview.Primitive) {})
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return !ide.presenter.IsActive() && strings.Contains(ide.activeEditor.Text(), "name()") })
	if err := ide.terminal.queueUpdate(ctx, func() { ide.activeEditor.Select(1, 7) }); err != nil {
		t.Fatal(err)
	}
	if err := ide.terminal.queueUpdate(ctx, ide.requestDefinition); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return ide.statusState.Line == 2 && ide.statusState.Column == 7 })

	target := filepath.Join(t.TempDir(), "Target.java")
	if err := os.WriteFile(target, []byte("class Target {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ide.terminal.queueUpdate(ctx, func() {
		if err := ide.activeEditor.Save(ctx); err != nil {
			t.Fatal(err)
		}
		ide.navigateToDefinition(ide.activeEditor, protocol.Location{
			URI: protocol.DocumentURI(uri.File(target)), Range: protocol.Range{Start: protocol.Position{Line: 0, Character: 6}},
		})
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return ide.activeEditor.Path() == target && ide.statusState.Column == 7 })
	if err := ide.terminal.queueUpdate(ctx, func() {
		if !ide.activeEditor.ApplyEdit(editorui.Position{Line: 1, Column: 1}, editorui.Position{Line: 1, Column: 1}, "// dirty\n") {
			t.Fatal("failed to dirty target file")
		}
		ide.navigateToDefinition(ide.activeEditor, protocol.Location{
			URI: protocol.DocumentURI(uri.File(path)), Range: protocol.Range{Start: protocol.Position{Line: 1, Character: 6}},
		})
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, ide.presenter.IsActive)
	if err := ide.terminal.queueUpdate(ctx, func() {
		_, page := ide.pages.GetFrontPage()
		form := page.(*tview.Flex).GetItem(1).(*tview.Form)
		form.GetButton(0).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return ide.activeEditor.Path() == path && !ide.presenter.IsActive() })
	saved, err := os.ReadFile(target)
	if err != nil || string(saved) != "// dirty\nclass Target {}\n" {
		t.Fatalf("saved target = %q, error = %v", saved, err)
	}

	if err := ide.terminal.queueUpdate(ctx, func() {
		ide.chooseDefinition(ide.activeEditor, []protocol.Location{
			{URI: protocol.DocumentURI(uri.File(path)), Range: protocol.Range{Start: protocol.Position{Line: 1, Character: 0}}},
			{URI: protocol.DocumentURI(uri.File(path)), Range: protocol.Range{Start: protocol.Position{Line: 1, Character: 6}}},
		})
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, ide.presenter.IsActive)
	if err := ide.terminal.queueUpdate(ctx, func() {
		_, page := ide.pages.GetFrontPage()
		list := findList(page)
		if list == nil {
			t.Fatal("definition list not found")
		}
		list.SetCurrentItem(1)
		list.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(tview.Primitive) {})
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool {
		return !ide.presenter.IsActive() && ide.statusState.Line == 2 && ide.statusState.Column == 7
	})

	cancel()
	if err := receiveResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
}
