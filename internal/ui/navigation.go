package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"gide/internal/lsp"
	editorui "gide/internal/ui/editor"
	"gide/internal/ui/modal"
)

func (a *IDE) requestCompletion() {
	if a.presenter.IsActive() {
		return
	}
	if a.languageServer == nil || a.languageServer.ActivationState() != lsp.Ready {
		a.setNotice(errors.New("JDT-LS is not ready"))
		return
	}
	component := a.activeEditor
	path, text := component.Path(), component.Text()
	if path == "" {
		a.setNotice(errors.New("open a source file before requesting completion"))
		return
	}
	revision := a.documentRevision
	navigation := a.navigationRevision
	position := lspPosition(text, component.CursorPosition())
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		a.documents.mu.Lock()
		err := a.documents.applyLocked(a.inputCtx, path, text)
		var list protocol.CompletionList
		if err == nil {
			list, err = a.languageServer.Completion(a.inputCtx, protocol.DocumentURI(uri.File(path)), position)
		}
		a.documents.mu.Unlock()
		if ctx := a.inputCtx; ctx.Err() != nil {
			return
		}
		_ = a.terminal.queueUpdate(a.inputCtx, func() {
			if navigation != a.navigationRevision || revision != a.documentRevision || a.activeEditor != component || a.presenter.IsActive() {
				return
			}
			if err != nil {
				a.setNotice(fmt.Errorf("completion: %w", err))
				return
			}
			if len(list.Items) == 0 {
				a.setNotice(errors.New("no completion candidates"))
				return
			}
			a.showCompletion(component, list.Items, revision)
		})
	}()
}

func (a *IDE) showCompletion(component *editorui.Component, items []protocol.CompletionItem, revision uint64) {
	labels := make([]string, 0, len(items))
	descriptions := make([]string, 0, len(items))
	for _, item := range items {
		labels = append(labels, item.Label)
		descriptions = append(descriptions, item.Detail)
	}
	selected := -1
	primitive, err := modal.Selection(a.inputCtx, "Completion (Enter select, Esc cancel)", labels, descriptions, func(index int) {
		selected = index
		a.presenter.Close()
		a.navigationRevision++
		if selected < 0 {
			return
		}
		if revision != a.documentRevision || a.activeEditor != component {
			a.setNotice(errors.New("completion result is stale"))
			return
		}
		if !applyCompletion(component, items[index]) {
			a.setNotice(errors.New("completion edit or snippet is invalid, or edits overlap"))
		}
	})
	if err != nil {
		a.setNotice(err)
		return
	}
	if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
		a.setNotice(err)
	}
}

func applyCompletion(component *editorui.Component, item protocol.CompletionItem) bool {
	text := component.Text()
	replacement := item.InsertText
	if replacement == "" {
		replacement = item.Label
	}
	cursorOffset := -1
	if item.InsertTextFormat == protocol.InsertTextFormatSnippet {
		if item.TextEdit != nil {
			replacement = item.TextEdit.NewText
		}
		expanded, ok := expandSnippet(replacement)
		if !ok {
			return false
		}
		replacement = expanded.text
		cursorOffset = expanded.cursorOffset()
	}
	position := component.CursorPosition()
	edits := make([]editorui.Edit, 0, len(item.AdditionalTextEdits)+1)
	if item.TextEdit != nil {
		edits = append(edits, editorui.Edit{
			Start: editorPosition(text, item.TextEdit.Range.Start), End: editorPosition(text, item.TextEdit.Range.End), Replacement: replacement,
		})
	} else {
		edits = append(edits, editorui.Edit{Start: position, End: position, Replacement: replacement})
	}
	for _, edit := range item.AdditionalTextEdits {
		edits = append(edits, editorui.Edit{
			Start: editorPosition(text, edit.Range.Start), End: editorPosition(text, edit.Range.End), Replacement: edit.NewText,
		})
	}
	if !component.ApplyEdits(edits) {
		return false
	}
	if cursorOffset >= 0 {
		insertion, ok := offsetAtPosition(text, edits[0].Start)
		if !ok {
			return false
		}
		cursorOffset += insertion
		for _, edit := range item.AdditionalTextEdits {
			start, startOK := offsetAtPosition(text, editorPosition(text, edit.Range.Start))
			end, endOK := offsetAtPosition(text, editorPosition(text, edit.Range.End))
			if startOK && endOK && end <= insertion {
				cursorOffset += len(edit.NewText) - (end - start)
			}
		}
		if cursor, ok := positionAtOffset(component.Text(), cursorOffset); ok {
			component.SelectPosition(cursor)
		}
	}
	return true
}

func offsetAtPosition(text string, position editorui.Position) (int, bool) {
	if position.Line < 1 || position.Column < 1 {
		return 0, false
	}
	line, offset := 1, 0
	for offset < len(text) && line < position.Line {
		if text[offset] == '\n' {
			line++
		}
		offset++
	}
	if line != position.Line {
		return 0, false
	}
	column := 1
	for offset < len(text) && text[offset] != '\n' && column < position.Column {
		_, size := utf8.DecodeRuneInString(text[offset:])
		offset += size
		column++
	}
	return offset, column == position.Column
}

func positionAtOffset(text string, offset int) (editorui.Position, bool) {
	if offset < 0 || offset > len(text) {
		return editorui.Position{}, false
	}
	prefix := text[:offset]
	lineStart := strings.LastIndex(prefix, "\n") + 1
	return editorui.Position{
		Line:   strings.Count(prefix, "\n") + 1,
		Column: utf8.RuneCountInString(prefix[lineStart:]) + 1,
	}, true
}

func editorPosition(text string, position protocol.Position) editorui.Position {
	return editorui.Position{
		Line:   int(position.Line) + 1,
		Column: utf16ColumnToCharacter(text, int(position.Line), int(position.Character)) + 1,
	}
}

func (a *IDE) requestDefinition() {
	if a.presenter.IsActive() {
		return
	}
	if a.languageServer == nil || a.languageServer.ActivationState() != lsp.Ready {
		a.setNotice(errors.New("JDT-LS is not ready"))
		return
	}
	component := a.activeEditor
	path, text := component.Path(), component.Text()
	if path == "" {
		a.setNotice(errors.New("open a source file before navigating"))
		return
	}
	revision := a.documentRevision
	navigation := a.navigationRevision
	position := lspPosition(text, component.CursorPosition())
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		a.documents.mu.Lock()
		err := a.documents.applyLocked(a.inputCtx, path, text)
		var locations []protocol.Location
		if err == nil {
			locations, err = a.languageServer.Definition(a.inputCtx, protocol.DocumentURI(uri.File(path)), position)
		}
		a.documents.mu.Unlock()
		_ = a.terminal.queueUpdate(a.inputCtx, func() {
			if navigation != a.navigationRevision || revision != a.documentRevision || a.activeEditor != component || a.presenter.IsActive() {
				return
			}
			if err != nil {
				a.setNotice(fmt.Errorf("go to definition: %w", err))
				return
			}
			if len(locations) == 0 {
				a.setNotice(errors.New("no definition found"))
				return
			}
			a.chooseDefinition(component, locations)
		})
	}()
}

func (a *IDE) chooseDefinition(component *editorui.Component, locations []protocol.Location) {
	if len(locations) == 1 {
		a.navigateToDefinition(component, locations[0])
		return
	}
	labels := make([]string, 0, len(locations))
	descriptions := make([]string, 0, len(locations))
	for _, location := range locations {
		labels = append(labels, fmt.Sprintf("%s:%d", location.URI.Filename(), location.Range.Start.Line+1))
		descriptions = append(descriptions, location.URI.Filename())
	}
	primitive, err := modal.Selection(a.inputCtx, "Go to definition", labels, descriptions, func(index int) {
		a.presenter.Close()
		if index >= 0 && index < len(locations) {
			a.navigateToDefinition(component, locations[index])
		}
	})
	if err != nil {
		a.setNotice(err)
		return
	}
	if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
		a.setNotice(err)
	}
}

// statDefinitionSource checks definition source availability: the injected
// FileAccess in remote mode, the local stat in local mode.
func (a *IDE) statDefinitionSource(path string) (editorui.FileInfo, error) {
	if a.files != nil {
		return a.files.Stat(a.inputCtx, path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return editorui.FileInfo{Exists: false}, nil
	}
	return editorui.FileInfo{Exists: true, IsDir: info.IsDir(), Size: info.Size()}, nil
}

func (a *IDE) navigateToDefinition(component *editorui.Component, location protocol.Location) {
	filename := location.URI.Filename()
	line := int(location.Range.Start.Line) + 1
	if strings.EqualFold(filepath.Clean(component.Path()), filepath.Clean(filename)) {
		column := utf16ColumnToCharacter(component.Text(), line-1, int(location.Range.Start.Character)) + 1
		component.SelectPosition(editorui.Position{Line: line, Column: column})
		a.application.SetFocus(a.editor)
		return
	}
	info, _ := a.statDefinitionSource(filename)
	if !info.Exists || info.IsDir {
		a.setNotice(fmt.Errorf("definition source is not available: %s", filename))
		return
	}
	open := func() {
		if err := a.activeEditor.Open(a.inputCtx, filename); err != nil {
			a.setNotice(fmt.Errorf("open definition source: %w", err))
			return
		}
		column := utf16ColumnToCharacter(a.activeEditor.Text(), line-1, int(location.Range.Start.Character)) + 1
		a.activeEditor.SelectPosition(editorui.Position{Line: line, Column: column})
		a.application.SetFocus(a.editor)
	}
	if !a.activeEditor.IsDirty() {
		open()
		return
	}
	primitive, err := modal.Choice(a.inputCtx, "Unsaved changes", "Save the current file before opening the definition?", []string{"Save", "Discard", "Cancel"}, func(choice int) {
		a.presenter.Close()
		if choice == 0 {
			if err := a.activeEditor.Save(a.inputCtx); err != nil {
				a.setNotice(err)
				return
			}
		} else if choice != 1 {
			return
		}
		open()
	})
	if err != nil {
		a.setNotice(err)
		return
	}
	if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
		a.setNotice(err)
	}
}
