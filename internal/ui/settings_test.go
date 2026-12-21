package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"gide/internal/config"
	"gide/internal/event"
	"gide/internal/ui/theme"
	"gide/internal/viewmodel"
)

func TestIDEThemeCycleRepaintsAndPersists(t *testing.T) {
	bus := event.New(16)
	defer bus.Close(context.Background())
	store := config.NewJSONStore(filepath.Join(t.TempDir(), "config.json"))
	settings := config.Defaults()
	settings.FirstRunComplete = true
	settings.Theme = "Light"
	settings.ThemeColors = map[string]string{"keyword": "#123456"}
	themeEvents, err := bus.Subscribe(context.Background(), event.ThemeChanged)
	if err != nil {
		t.Fatal(err)
	}
	defer themeEvents.Unsubscribe()
	application, screen := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application, WithSettings(store, settings, t.TempDir(), nil))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	if ide.colors.Name != "Light" {
		t.Fatalf("initial theme = %#v", ide.colors)
	}
	editor := ide.activeEditor.Primitive().(interface{ GetBackgroundColor() tcell.Color })
	if editor.GetBackgroundColor() != ide.colors.Colors[theme.Background] {
		t.Fatal("initial editor theme was not applied")
	}
	screen.InjectKey(tcell.KeyF10, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return ide.colors.Name == "IDEA" })
	if editor.GetBackgroundColor() != ide.colors.Colors[theme.Background] {
		t.Fatal("editor theme was not repainted")
	}
	// The published palette is the neutral contract type and still carries the
	// user's overrides (ADR-0015 §1, P1): a subscriber must be able to resolve
	// the exact same colours without seeing a tcell value.
	select {
	case notification := <-themeEvents.Events:
		selection, ok := notification.Payload.(viewmodel.Theme)
		if !ok {
			t.Fatalf("theme payload has type %T, want viewmodel.Theme", notification.Payload)
		}
		if selection.Selected() != "IDEA" || selection.Overrides["keyword"] != "#123456" {
			t.Fatalf("theme payload = %#v", selection)
		}
	case <-time.After(time.Second):
		t.Fatal("ThemeChanged event was not published")
	}
	tree := ide.fileTree.(*tview.TreeView)
	if tree.GetBackgroundColor() != ide.colors.Colors[theme.Background] {
		t.Fatal("file tree theme was not repainted")
	}
	loaded, err := store.Load(context.Background())
	if err != nil || loaded.Theme != "IDEA" {
		t.Fatalf("saved theme = %#v, %v", loaded, err)
	}
	screen.InjectKey(tcell.KeyF10, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return ide.colors.Name == "Dark" })
	screen.InjectKey(tcell.KeyCtrlC, 0, tcell.ModNone)
	if err := receiveResult(t, result); err != nil {
		t.Fatal(err)
	}
}

func TestIDERecentProjectsAndInvalidKeymapFallback(t *testing.T) {
	project := t.TempDir()
	bus := event.New(16)
	defer bus.Close(context.Background())
	settings := config.Defaults()
	settings.RecentProjects = []string{project}
	settings.Keymap = map[string]string{"Save": "Ctrl+G"}
	application, screen := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application, WithSettings(nil, settings, project, nil))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForRunning(t, ide.terminal)
	if !strings.Contains(ide.statusState.Message, "using defaults") {
		t.Fatalf("notice = %q", ide.statusState.Message)
	}
	screen.InjectKey(tcell.KeyCtrlO, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return ide.presenter.IsActive() })
	if err := ide.terminal.queueUpdate(ctx, func() {
		_, page := ide.pages.GetFrontPage()
		frame := page.(*tview.Flex)
		list := frame.GetItem(1).(*tview.List)
		if list.GetItemCount() != 1 {
			t.Errorf("recent project count = %d", list.GetItemCount())
		}
	}); err != nil {
		t.Fatal(err)
	}
	screen.InjectKey(tcell.KeyEscape, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return !ide.presenter.IsActive() })
	screen.InjectKey(tcell.KeyCtrlC, 0, tcell.ModNone)
	if err := receiveResult(t, result); err != nil {
		t.Fatal(err)
	}
}

func TestIDERequiresFirstRunSetup(t *testing.T) {
	bus := event.New(16)
	defer bus.Close(context.Background())
	store := config.NewJSONStore(filepath.Join(t.TempDir(), "config.json"))
	application, screen := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application, WithSettings(store, config.Defaults(), t.TempDir(), nil))
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	waitForState(t, ide, func() bool { return ide.presenter.IsActive() })
	screen.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitForState(t, ide, func() bool { return !ide.presenter.IsActive() })
	deadline := time.Now().Add(3 * time.Second)
	for {
		loaded, err := store.Load(context.Background())
		if err == nil && loaded.FirstRunComplete {
			if loaded.Theme != "Dark" {
				t.Fatalf("theme changed unexpectedly: %q", loaded.Theme)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("first-run setup was not persisted")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestIDEOpenInitialFileAfterStartup(t *testing.T) {
	bus := event.New(16)
	defer bus.Close(context.Background())
	file := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(file, []byte("initial content"), 0o644); err != nil {
		t.Fatal(err)
	}
	application, screen := simulationIDEApplication(t)
	ide := newIDE("spring-app", bus, application,
		WithSettings(config.NewJSONStore(filepath.Join(t.TempDir(), "config.json")), config.Defaults(), t.TempDir(), nil),
		WithInitialFile(file),
	)
	ide.settingsOptions.config.FirstRunComplete = true
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree).SetInputCapture(ide.routeInput)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- ide.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if ide.activeEditor.Path() == file {
			screen.InjectKey(tcell.KeyCtrlC, 0, tcell.ModNone)
			if err := receiveResult(t, result); err != nil {
				t.Fatal(err)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("initial file was not opened")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
