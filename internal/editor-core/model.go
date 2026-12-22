package core

import (
	"context"
	"os"
)

// This file holds the renderer-neutral vocabulary shared by both adapters
// (ADR-0012, ADR-0014).
//
// The TUI re-exports these as aliases in internal/ui/editor, so no adapter
// owns a private copy and the headless core never imports a view package.
// Before this move the types lived in internal/ui/editor, which made them
// unreachable from any future core/session package without dragging tview in.

// Position is a caret location. Line and Column are 1-based and Column counts
// characters, not bytes (ADR-0006: 0-based lines are an LSP concern only).
type Position struct {
	Line   int
	Column int
}

// Severity ranks a diagnostic.
type Severity uint8

const (
	SeverityError Severity = iota + 1
	SeverityWarning
)

// Diagnostic is one problem reported against a buffer.
type Diagnostic struct {
	Line     int
	Column   int
	Severity Severity
	Message  string
}

// FileInfo is the subset of os.FileInfo the editors need.
type FileInfo struct {
	Exists bool
	IsDir  bool
	Size   int64
}

// FileAccess abstracts buffer file I/O. The local implementation hits the
// disk; the remote implementation proxies through remote.file.*
// (internal/remote.NewFileAccess) so one editor serves both modes.
type FileAccess interface {
	Read(ctx context.Context, path string) ([]byte, error)
	Write(ctx context.Context, path string, content []byte) error
	Stat(ctx context.Context, path string) (FileInfo, error)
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
