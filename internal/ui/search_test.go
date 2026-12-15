package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.lsp.dev/protocol"

	"gide/internal/event"
	"gide/internal/keymap"
)

func writeSearchFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestProjectFilesSkipsBuildDirectories(t *testing.T) {
	root := t.TempDir()
	writeSearchFile(t, filepath.Join(root, "src", "main", "java", "App.java"))
	writeSearchFile(t, filepath.Join(root, "target", "classes", "App.class"))
	writeSearchFile(t, filepath.Join(root, "node_modules", "pkg", "x.js"))
	writeSearchFile(t, filepath.Join(root, ".git", "config"))
	files, err := projectFiles(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"src/main/java/App.java": true}
	if len(files) != len(want) {
		t.Fatalf("files = %v, want only %v", files, want)
	}
	for _, file := range files {
		if !want[file] {
			t.Fatalf("unexpected file %q", file)
		}
	}
}

func TestProjectFilesRejectsMissingRoot(t *testing.T) {
	if _, err := projectFiles(context.Background(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected an error for a missing root")
	}
}

func TestProjectFilesHonorsContextCancellation(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := projectFiles(ctx, root); err == nil {
		t.Fatal("expected cancellation error")
	}
}

func TestRankSearchEntriesOrdersAndFilters(t *testing.T) {
	router := &KeyRouter{actions: map[Action]keymap.Binding(keymapBindingForTest())}
	files := []string{
		"src/main/java/App.java",
		"src/main/java/Demo.java",
		"README.md",
	}
	symbols := []protocol.SymbolInformation{
		{Name: "run", ContainerName: "SpringApplication", Location: protocol.Location{URI: protocol.DocumentURI("file:///x/SpringApplication.java"), Range: protocol.Range{Start: protocol.Position{Line: 10}}}},
	}
	entries := rankSearchEntries(router, files, symbols, "app")
	if len(entries) == 0 {
		t.Fatal("expected entries for query app")
	}
	first := entries[0]
	if first.category != categoryFile || first.main != "App.java" {
		t.Fatalf("first entry = %+v, want file App.java", first)
	}
	// Exact name match must beat substring matches.
	if entries[0].path != "src/main/java/App.java" {
		t.Fatalf("first entry path = %q", entries[0].path)
	}
	// "app" also matches the "Run Spring Boot application" action label.
	hasAction := false
	for _, entry := range entries {
		if entry.category == categoryAction {
			hasAction = true
			if entry.action != Run && entry.action != Stop {
				t.Fatalf("unexpected action %q for query app", entry.action)
			}
		}
	}
	if !hasAction {
		t.Fatal("expected the Run action to match query app")
	}

	symbolEntries := rankSearchEntries(router, files, symbols, "run")
	if len(symbolEntries) == 0 || symbolEntries[0].category != categorySymbol || symbolEntries[0].main != "run" {
		t.Fatalf("symbol results = %+v, want the run symbol first", symbolEntries)
	}
	if symbolEntries[0].line != 11 {
		t.Fatalf("symbol line = %d, want 11", symbolEntries[0].line)
	}
	actionCount := 0
	for _, entry := range symbolEntries {
		if entry.category == categoryAction {
			actionCount++
		}
	}
	if actionCount == 0 {
		t.Fatal("expected action matches for query run")
	}

	// A query matching nothing yields no entries.
	if got := rankSearchEntries(router, files, symbols, "zzz-no-match"); len(got) != 0 {
		t.Fatalf("unmatched query returned %+v", got)
	}
}

func TestRankSearchEntriesMatchesActions(t *testing.T) {
	router := &KeyRouter{actions: map[Action]keymap.Binding(keymapBindingForTest())}
	entries := rankSearchEntries(router, nil, nil, "search everywhere")
	found := false
	for _, entry := range entries {
		if entry.category == categoryAction && entry.action == SearchEverywhere {
			found = true
		}
	}
	if !found {
		t.Fatal("expected the Search everywhere action for its own name")
	}
}

func TestRankSearchEntriesEmptyQueryListsAllFiles(t *testing.T) {
	router := &KeyRouter{actions: map[Action]keymap.Binding(keymapBindingForTest())}
	files := []string{"A.java", "B.java"}
	entries := rankSearchEntries(router, files, nil, "")
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	for _, entry := range entries {
		if entry.category != categoryFile {
			t.Fatalf("entry %+v is not a file", entry)
		}
	}
}

func TestRankSearchEntriesCapsResults(t *testing.T) {
	router := &KeyRouter{actions: map[Action]keymap.Binding(keymapBindingForTest())}
	files := make([]string, 0, maxSearchResults+10)
	for i := 0; i < maxSearchResults+10; i++ {
		files = append(files, strings.Repeat("a", i+1)+".java")
	}
	entries := rankSearchEntries(router, files, nil, "a")
	if len(entries) > maxSearchResults {
		t.Fatalf("entries = %d, want cap %d", len(entries), maxSearchResults)
	}
}

// keymapBindingForTest resolves the default bindings so action hints render
// without a configured bus.
func keymapBindingForTest() map[Action]keymap.Binding {
	bindings, err := keymap.Resolve(nil)
	if err != nil {
		panic(err)
	}
	return bindings
}

func TestSearchEverywhereRequiresProjectRoot(t *testing.T) {
	bus := event.New(8)
	defer bus.Close(context.Background())
	application, _ := simulationIDEApplication(t)
	ide := newIDE("demo", bus, application)
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	if err := ide.terminal.queueUpdate(ctx, func() {
		ide.handleAction(SearchEverywhere)
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return ide.statusState.Notice != "" })
	cancel()
	<-result
}

func TestSearchEverywhereShowsModalForJavaProject(t *testing.T) {
	bus := event.New(8)
	defer bus.Close(context.Background())
	application, _ := simulationIDEApplication(t)
	root := t.TempDir()
	writeSearchFile(t, filepath.Join(root, "src", "main", "java", "App.java"))
	ide := newIDE("demo", bus, application, WithProjectRoot(root))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	if err := ide.terminal.queueUpdate(ctx, func() {
		ide.handleAction(SearchEverywhere)
	}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, ide, func() bool { return ide.presenter.IsActive() })
	if ide.statusState.Notice != "" {
		t.Fatalf("unexpected notice: %q", ide.statusState.Notice)
	}
	if err := ide.terminal.queueUpdate(ctx, func() { ide.presenter.Close() }); err != nil {
		t.Fatal(err)
	}
	cancel()
	<-result
}

func TestRankSearchEntriesIncludesPluginCommands(t *testing.T) {
	router := NewKeyRouter(nil)
	plugins := []PluginCommand{
		{ID: "deploy-prod", Title: "Deploy to Prod", Detail: "staging first", Plugin: "shipper"},
	}
	entries := rankSearchEntriesWithPlugins(router, nil, nil, plugins, "deploy")
	if len(entries) != 1 {
		t.Fatalf("plugin entries = %+v", entries)
	}
	if entries[0].category != categoryPlugin || entries[0].pluginCommand != "deploy-prod" {
		t.Fatalf("entry = %+v", entries[0])
	}
	if entries[0].detail != "shipper · staging first" {
		t.Fatalf("detail = %q", entries[0].detail)
	}
	// Plugin commands never appear for an empty query.
	if entries := rankSearchEntriesWithPlugins(router, nil, nil, plugins, ""); len(entries) != 0 {
		t.Fatalf("empty query must not list plugins: %+v", entries)
	}
}
