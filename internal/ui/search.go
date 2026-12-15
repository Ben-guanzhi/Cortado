package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.lsp.dev/protocol"

	"gide/internal/keymap"
	"gide/internal/lsp"
	editorui "gide/internal/ui/editor"
	"gide/internal/ui/modal"
)

// searchEntryBudget bounds one file-index walk, mirroring the LSP project
// probe: enough for real repositories, bounded so huge trees cannot stall the
// UI goroutine longer than a frame or two.
const searchEntryBudget = 50000

// searchCategory identifies an entry kind in the Search Everywhere box.
type searchCategory string

const (
	categoryFile   searchCategory = "file"
	categorySymbol searchCategory = "symbol"
	categoryAction searchCategory = "action"
	categoryPlugin searchCategory = "plugin"
)

// searchEntry is one ranked result. Main is the display title; Detail is the
// secondary line (path, container, or binding hint).
type searchEntry struct {
	category searchCategory
	main     string
	detail   string
	action   Action
	path     string
	line     int
	// pluginCommand identifies a plugin command (categoryPlugin).
	pluginCommand string
}

// skippedSearchDirs never contribute entries and are pruned from the walk.
var skippedSearchDirs = map[string]bool{
	".git": true, ".hg": true, "node_modules": true, "target": true,
	"build": true, "out": true, "dist": true, ".gradle": true,
	".idea": true, ".vscode": true, "vendor": true, "bin": true, "obj": true,
}

// projectFiles walks root (bounded) and returns regular files as project-
// relative slash paths, sorted for stable ranking.
func projectFiles(ctx context.Context, root string) ([]string, error) {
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
		if entries > searchEntryBudget {
			return fs.SkipAll
		}
		if entry.IsDir() {
			if path != absolute && skippedSearchDirs[entry.Name()] {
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
	if err != nil && !isSkipAll(err) {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func isSkipAll(err error) bool {
	return err != nil && strings.Contains(err.Error(), "SkipAll")
}

// FileSource supplies the file set for Search Everywhere. The local source
// walks the disk; the remote source lists through remote.file.list so search
// works identically on a remote project.
type FileSource interface {
	List(ctx context.Context) ([]string, error)
}

// newLocalFileSource wraps the disk walk behind FileSource.
func newLocalFileSource(root string) FileSource {
	return localFileSource{root: root}
}

type localFileSource struct {
	root string
}

func (s localFileSource) List(ctx context.Context) ([]string, error) {
	return projectFiles(ctx, s.root)
}

const maxSearchResults = 50

// rankSearchEntries merges file/symbol/action candidates for one query.
// Ranking: exact file name or path prefix first, then substring file matches,
// then symbols, then actions. Results are capped at maxSearchResults.
func rankSearchEntries(router *KeyRouter, files []string, symbols []protocol.SymbolInformation, query string) []searchEntry {
	return rankSearchEntriesWithPlugins(router, files, symbols, nil, query)
}

// rankSearchEntriesWithPlugins merges file/symbol/action/plugin candidates
// for one query. Plugin commands only match on a non-empty query, ranked
// last (after actions), matching the Search Everywhere contract.
func rankSearchEntriesWithPlugins(router *KeyRouter, files []string, symbols []protocol.SymbolInformation, plugins []PluginCommand, query string) []searchEntry {
	needle := strings.ToLower(query)
	var entries []searchEntry
	add := func(entry searchEntry) { entries = append(entries, entry) }

	for _, file := range files {
		name := filepath.ToSlash(filepath.Base(file))
		lower := strings.ToLower(file)
		if needle == "" {
			add(searchEntry{category: categoryFile, main: name, detail: file, path: file})
			continue
		}
		if lower == needle {
			add(searchEntry{category: categoryFile, main: name, detail: file, path: file})
			continue
		}
		if strings.HasPrefix(lower, needle) {
			add(searchEntry{category: categoryFile, main: name, detail: file, path: file})
			continue
		}
		if strings.Contains(lower, needle) {
			add(searchEntry{category: categoryFile, main: name, detail: file, path: file})
		}
	}
	for _, symbol := range symbols {
		label := strings.ToLower(symbol.Name)
		if needle == "" || strings.Contains(label, needle) {
			entry := searchEntry{
				category: categorySymbol,
				main:     symbol.Name,
				detail:   symbol.ContainerName,
			}
			if symbol.Location.URI != "" {
				entry.path = symbol.Location.URI.Filename()
				entry.line = int(symbol.Location.Range.Start.Line) + 1
			}
			add(entry)
		}
	}
	if needle != "" {
		for _, action := range keymap.Actions() {
			if strings.Contains(strings.ToLower(action.String()), needle) {
				add(searchEntry{category: categoryAction, main: action.String(), detail: actionBindingHint(router, action), action: action})
			}
		}
	}
	if needle != "" {
		for _, command := range plugins {
			lower := strings.ToLower(command.Title)
			if strings.Contains(lower, needle) {
				entry := searchEntry{
					category: categoryPlugin, main: command.Title,
					detail: command.Plugin, pluginCommand: command.ID,
				}
				if command.Detail != "" {
					entry.detail = command.Plugin + " · " + command.Detail
				}
				add(entry)
			}
		}
	}
	if len(entries) > maxSearchResults {
		entries = entries[:maxSearchResults]
	}
	return entries
}

// runPluginCommand executes one contributed command off the UI goroutine
// and shows its output (or failure) in a dismissible modal (P4-2).
func (a *IDE) runPluginCommand(entry searchEntry) {
	if a.pluginCommands == nil {
		a.setNotice(errors.New("no plugin runtime is loaded"))
		return
	}
	commandID := entry.pluginCommand
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		output, err := a.pluginCommands.Execute(a.inputCtx, commandID)
		a.dispatchUI(func() {
			body := output
			if err != nil {
				body = err.Error()
			}
			primitive, modalErr := modal.Output(a.inputCtx, entry.main, body, func() {
				a.presenter.Close()
			})
			if modalErr != nil {
				a.setNotice(modalErr)
				return
			}
			if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
				a.setNotice(err)
			}
		})
	}()
}

// showSearchEverywhere opens the unified quick box: file names, workspace
// symbols (when the language server is ready), and actions. Gathering runs on
// a worker so a large file walk never blocks the UI goroutine.
func (a *IDE) showSearchEverywhere() {
	if a.projectRoot == "" {
		a.setNotice(errors.New("no project directory is configured"))
		return
	}
	gather := func(ctx context.Context) ([]searchEntry, error) {
		var files []string
		var err error
		if a.fileSource != nil {
			files, err = a.fileSource.List(ctx)
		} else {
			files, err = projectFiles(ctx, a.projectRoot)
		}
		if err != nil {
			return nil, err
		}
		var symbols []protocol.SymbolInformation
		if a.languageServer != nil && a.languageServer.ActivationState() == lsp.Ready {
			symbols, err = a.languageServer.WorkspaceSymbols(ctx, "")
			if err != nil {
				symbols = nil
			}
		}
		var plugins []PluginCommand
		if a.pluginCommands != nil {
			plugins = a.pluginCommands.Commands()
		}
		return rankSearchEntriesWithPlugins(a.router, files, symbols, plugins, ""), nil
	}
	onPick := func(entry modal.QuickPickEntry, _ int) {
		a.presenter.Close()
		if entry.Main == "" {
			return
		}
		a.workers.Add(1)
		go func() {
			defer a.workers.Done()
			results, gatherErr := gather(a.inputCtx)
			a.dispatchUI(func() {
				if gatherErr != nil || a.presenter.IsActive() {
					return
				}
				for _, candidate := range results {
					if candidate.main != entry.Main {
						continue
					}
					switch candidate.category {
					case categoryAction:
						a.handleAction(candidate.action)
					case categoryPlugin:
						a.runPluginCommand(candidate)
					default:
						a.openDocument(candidate.path, candidate.line)
					}
					return
				}
			})
		}()
	}
	// Indexing runs off the UI goroutine so a large repository never stalls
	// a frame; the modal opens as soon as the first index is ready.
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		entries, err := gather(a.inputCtx)
		a.dispatchUI(func() {
			if err != nil {
				a.setNotice(fmt.Errorf("index project files: %w", err))
				return
			}
			if a.presenter.IsActive() {
				return
			}
			shown := make([]modal.QuickPickEntry, 0, len(entries))
			for _, entry := range entries {
				shown = append(shown, modal.QuickPickEntry{Main: entry.main, Detail: entry.detail})
			}
			primitive, primitiveErr := modal.QuickPick(a.inputCtx, "Search everywhere (type to filter, Enter select, Esc cancel)", shown, onPick)
			if primitiveErr != nil {
				a.setNotice(primitiveErr)
				return
			}
			if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
				a.setNotice(err)
			}
		})
	}()
}

// dispatchUI applies a UI mutation on the application goroutine, falling back
// to direct execution when the UI is not running (tests, shutdown).
func (a *IDE) dispatchUI(update func()) {
	if err := a.terminal.queueUpdate(a.inputCtx, update); err != nil {
		update()
	}
}

// openDocument opens path (optionally at a 1-based line) in the active editor,
// routing through the unsaved-changes dialog when the current file is dirty.
func (a *IDE) openDocument(path string, line int) {
	if path == "" {
		return
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		a.setNotice(fmt.Errorf("file is not available: %s", path))
		return
	}
	open := func() {
		if err := a.activeEditor.Open(a.inputCtx, path); err != nil {
			a.setNotice(fmt.Errorf("open file: %w", err))
			return
		}
		if line > 0 {
			a.activeEditor.SelectPosition(editorui.Position{Line: line, Column: 1})
		}
		a.application.SetFocus(a.editor)
	}
	if !a.activeEditor.IsDirty() {
		open()
		return
	}
	primitive, choiceErr := modal.Choice(a.inputCtx, "Unsaved changes", "Save the current file before opening another file?", []string{"Save", "Discard", "Cancel"}, func(choice int) {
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
	if choiceErr != nil {
		a.setNotice(choiceErr)
		return
	}
	if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
		a.setNotice(err)
	}
}

// actionBindingHint renders the human binding hint for an action, e.g.
// "Ctrl+E", falling back to the action name when unbound.
func actionBindingHint(router *KeyRouter, action Action) string {
	if router != nil {
		if binding, ok := router.actions[action]; ok {
			return binding.String()
		}
	}
	return string(action)
}
