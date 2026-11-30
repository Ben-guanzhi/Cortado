package ui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"gide/internal/lsp"
	editorui "gide/internal/ui/editor"
)

type syncedDocument struct {
	version int32
	text    string
}

type documentSync struct {
	server     LanguageServer
	mu         sync.Mutex
	open       syncedDocument
	path       string
	generation uint64
}

func (a *IDE) syncDocument(component *editorui.Component) {
	if a.documents.server == nil || a.inputCtx.Err() != nil {
		return
	}
	path, text := "", ""
	if component != nil {
		path, text = component.Path(), component.Text()
	}
	ctx := a.inputCtx
	a.documents.mu.Lock()
	a.documents.generation++
	generation := a.documents.generation
	a.documents.mu.Unlock()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		a.documents.update(ctx, path, text, generation)
	}()
}

func (s *documentSync) update(ctx context.Context, path, text string, generation uint64) {
	if s.server == nil || ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != s.generation {
		return
	}
	_ = s.applyLocked(ctx, path, text)
}

func (s *documentSync) applyLocked(ctx context.Context, path, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.generation++
	if s.path == path && (path == "" || s.open.text == text) {
		return nil
	}
	if s.path != "" && s.path != path {
		if err := s.server.DidClose(ctx, protocol.DocumentURI(uri.File(s.path))); err != nil && !errors.Is(err, lsp.ErrDocumentNotOpen) && !errors.Is(err, lsp.ErrNotConnected) {
			return err
		}
		s.path = ""
		s.open = syncedDocument{}
	}
	if path == "" {
		return nil
	}
	documentURI := protocol.DocumentURI(uri.File(path))
	if s.path == path {
		version := s.open.version + 1
		if err := s.server.DidChangeContent(ctx, documentURI, version, []lsp.ContentChange{{Text: text}}); err != nil {
			return err
		}
		s.open.version = version
	} else {
		document := lsp.Document{URI: documentURI, LanguageID: languageID(path), Version: 1, Text: text}
		if err := s.server.DidOpen(ctx, document); err != nil {
			return err
		}
		s.path = path
		s.open = syncedDocument{version: 1}
	}
	s.open.text = text
	return nil
}

func languageID(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".java":
		return "java"
	case ".yaml", ".yml":
		return "yaml"
	case ".properties":
		return "properties"
	case ".xml":
		return "xml"
	default:
		return "plaintext"
	}
}

func characterColumnToUTF16(text string, line, column int) int {
	if line < 1 || column < 1 {
		return 0
	}
	lines := strings.Split(text, "\n")
	if line > len(lines) {
		return 0
	}
	units := 0
	for index, value := range []rune(lines[line-1]) {
		if index == column-1 {
			return units
		}
		if value > 0xffff {
			units += 2
		} else {
			units++
		}
	}
	return units
}

func lspPosition(text string, position editorui.Position) protocol.Position {
	return protocol.Position{Line: uint32(max(position.Line-1, 0)), Character: uint32(characterColumnToUTF16(text, position.Line, position.Column))}
}
