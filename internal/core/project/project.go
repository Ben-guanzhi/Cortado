// Package project is the headless project model shared by both adapters
// (ADR-0014). It answers "which files does this project contain" without
// knowing whether the caller is a terminal or a window.
package project

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// EntryBudget bounds one file-index walk, mirroring the LSP project probe:
// enough for real repositories, bounded so huge trees cannot stall the caller
// for longer than a couple of frames.
const EntryBudget = 50000

// skippedDirs never contribute entries and are pruned from the walk.
var skippedDirs = map[string]bool{
	".git": true, ".hg": true, "node_modules": true, "target": true,
	"build": true, "out": true, "dist": true, ".gradle": true,
	".idea": true, ".vscode": true, "vendor": true, "bin": true, "obj": true,
}

// Files walks root (bounded by EntryBudget) and returns regular files as
// project-relative slash paths, sorted for stable ranking. A root that is not
// a directory yields no files and no error; a cancelled context stops the walk.
func Files(ctx context.Context, root string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	var files []string
	entries := 0
	err = filepath.WalkDir(absolute, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		entries++
		if entries > EntryBudget {
			return fs.SkipAll
		}
		if entry.IsDir() {
			if path != absolute && skippedDirs[entry.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		relative, err := filepath.Rel(absolute, path)
		if err != nil {
			return nil
		}
		files = append(files, filepath.ToSlash(relative))
		return nil
	})
	if err != nil && !errors.Is(err, fs.SkipAll) {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// Source supplies the file set for Search Everywhere. The local source walks
// the disk; the remote source lists through remote.file.list so search works
// identically on a remote project.
type Source interface {
	List(ctx context.Context) ([]string, error)
}

// NewLocalSource wraps the disk walk behind Source.
func NewLocalSource(root string) Source {
	return localSource{root: root}
}

type localSource struct {
	root string
}

func (s localSource) List(ctx context.Context) ([]string, error) {
	return Files(ctx, s.root)
}
