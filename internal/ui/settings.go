package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"gide/internal/config"
	"gide/internal/event"
	"gide/internal/ui/modal"
	"gide/internal/ui/theme"
	"gide/internal/viewmodel"
)

type settingsOptions struct {
	store       config.Store
	config      config.Config
	projectPath string
	err         error
}

func (a *IDE) startThemeEvents() {
	ready := make(chan struct{})
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		a.consumeThemeEvents(a.inputCtx, ready)
	}()
	<-ready
}

func (a *IDE) consumeThemeEvents(ctx context.Context, ready chan<- struct{}) {
	subscription, err := a.router.bus.Subscribe(ctx, event.ThemeChanged)
	close(ready)
	if err != nil {
		return
	}
	defer subscription.Unsubscribe()
	for {
		select {
		case <-ctx.Done():
			return
		case notification, ok := <-subscription.Events:
			if !ok {
				return
			}
			// The payload is the neutral contract type (ADR-0015 §1, P1): the
			// TUI is its own publisher and must resolve it back to a tcell
			// palette through the shared spec, so neither payload nor subscriber
			// can carry a view type into the contract.
			selection, ok := notification.Payload.(viewmodel.Theme)
			if !ok {
				continue
			}
			if err := a.terminal.queueUpdate(ctx, func() {
				colors, err := theme.Resolve(selection.Selected(), selection.Overrides)
				if err != nil {
					a.setNotice(fmt.Errorf("apply theme: %w", err))
					return
				}
				a.applyTheme(colors)
			}); err != nil {
				return
			}
		}
	}
}

// themeSelection reduces a resolved TUI palette to the neutral contract payload
// (ADR-0015 §1). Overrides travel with it because the subscriber re-resolves
// through internal/syntax, and the canonical name alone would drop user colour
// customisations.
func themeSelection(colors theme.Theme, overrides map[string]string) viewmodel.Theme {
	return viewmodel.Theme{Name: colors.Name, Overrides: overrides}
}

// projectRef is the neutral ProjectOpened payload: Name is what the tree header
// shows, Root is the absolute path the CLI re-resolves to reopen.
func projectRef(root string) viewmodel.Project {
	return viewmodel.Project{Name: filepath.Base(root), Root: root}
}

func (a *IDE) applyTheme(colors theme.Theme) {
	a.colors = colors
	a.title.SetTextColor(colors.Colors[theme.Foreground]).SetBackgroundColor(colors.Colors[theme.Background])
	a.spacer.SetBackgroundColor(colors.Colors[theme.Background])
	a.body.SetBackgroundColor(colors.Colors[theme.Background])
	a.fileTreeView.SetTheme(colors)
	a.activeEditor.SetTheme(colors)
	a.status.SetTheme(colors)
	a.buildConsole.SetTheme(colors)
	a.runConsole.SetTheme(colors)
	a.history.SetBackgroundColor(colors.Colors[theme.Background])
	a.history.SetSelectedStyle(tcell.StyleDefault.Background(colors.Colors[theme.Selection]).Foreground(colors.Colors[theme.Foreground]))
	if a.presenter.IsActive() {
		if _, primitive := a.pages.GetFrontPage(); primitive != nil {
			modal.ApplyTheme(primitive, colors)
		}
	}
}

func (a *IDE) cycleTheme() {
	if a.settingsOptions.store == nil {
		a.setNotice(errors.New("configuration store is not available"))
		return
	}
	names := []string{"Dark", "Light", "IDEA"}
	next := names[0]
	for index, name := range names {
		if strings.EqualFold(a.colors.Name, name) {
			next = names[(index+1)%len(names)]
			break
		}
	}
	// Capture the overrides the palette below is resolved with: the store update
	// can replace the whole config (and with it ThemeColors), but the published
	// payload must describe the colours this cycle actually applied.
	overrides := a.settingsOptions.config.ThemeColors
	colors, err := theme.Resolve(next, overrides)
	if err != nil {
		a.setNotice(err)
		return
	}
	a.settingsOptions.config.Theme = colors.Name
	ctx, cancel := context.WithTimeout(a.inputCtx, 2*time.Second)
	defer cancel()
	if updater, ok := a.settingsOptions.store.(interface {
		Update(context.Context, func(*config.Config) error) error
	}); ok {
		err = updater.Update(ctx, func(current *config.Config) error {
			current.Theme = colors.Name
			a.settingsOptions.config = *current
			return nil
		})
	} else {
		err = a.settingsOptions.store.Save(ctx, a.settingsOptions.config)
	}
	if err != nil {
		a.setNotice(fmt.Errorf("save theme: %w", err))
		return
	}
	if err := a.router.bus.Publish(a.inputCtx, event.Event{Type: event.ThemeChanged, Payload: themeSelection(colors, overrides)}); err != nil {
		a.setNotice(err)
	}
}

// applySetup persists the first-run choices and applies the theme when it
// changed. Remaining preferences (language, module switches) are stored for
// the corresponding subsystems to honour.
func (a *IDE) applySetup(result modal.SetupSelections) {
	if a.settingsOptions.store == nil {
		a.setNotice(errors.New("configuration store is not available"))
		return
	}
	ctx, cancel := context.WithTimeout(a.inputCtx, 2*time.Second)
	defer cancel()
	var updater interface {
		Update(context.Context, func(*config.Config) error) error
	}
	if local, ok := a.settingsOptions.store.(interface {
		Update(context.Context, func(*config.Config) error) error
	}); ok {
		updater = local
	}
	themeChanged := !strings.EqualFold(result.Theme, a.settingsOptions.config.Theme)
	overrides := a.settingsOptions.config.ThemeColors
	var resolved theme.Theme
	if themeChanged {
		var err error
		resolved, err = theme.Resolve(result.Theme, overrides)
		if err != nil {
			a.setNotice(fmt.Errorf("apply theme: %w", err))
			return
		}
	}
	save := func(current *config.Config) error {
		current.Theme = result.Theme
		current.Language = result.Language
		current.Modules = result.Modules
		current.FirstRunComplete = true
		return nil
	}
	var err error
	if updater != nil {
		err = updater.Update(ctx, save)
	} else {
		a.settingsOptions.config = saveConfig(a.settingsOptions.config, result)
		err = a.settingsOptions.store.Save(ctx, a.settingsOptions.config)
	}
	if err != nil {
		a.setNotice(fmt.Errorf("save first-run setup: %w", err))
		return
	}
	if themeChanged {
		_ = a.router.bus.Publish(a.inputCtx, event.Event{Type: event.ThemeChanged, Payload: themeSelection(resolved, overrides)})
	}
}

func saveConfig(current config.Config, result modal.SetupSelections) config.Config {
	current.Theme = result.Theme
	current.Language = result.Language
	current.Modules = result.Modules
	current.FirstRunComplete = true
	return current
}

func (a *IDE) openProject(path string) {
	if a.runActive() || a.runStarting || a.buildBusy {
		a.setNotice(errors.New("stop the application or build before opening another project"))
		return
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		a.setNotice(fmt.Errorf("recent project is unavailable: %s", path))
		return
	}
	if err := a.router.bus.Publish(a.inputCtx, event.Event{Type: event.ProjectOpened, Payload: projectRef(path)}); err != nil {
		a.setNotice(err)
		return
	}
	a.presenter.Close()
	go func() { _ = a.terminal.Close(context.Background()) }()
}

func (a *IDE) showRecentProjects() {
	projects := append([]string(nil), a.settingsOptions.config.RecentProjects...)
	if len(projects) == 0 {
		a.setNotice(errors.New("no recent projects"))
		return
	}
	list := tview.NewList().SetMainTextColor(a.colors.Colors[theme.Foreground]).SetSelectedTextColor(a.colors.Colors[theme.Background]).SetSelectedBackgroundColor(a.colors.Colors[theme.Selection])
	for _, project := range projects {
		list.AddItem(project, "", 0, nil)
	}
	list.SetSelectedFunc(func(index int, _, _ string, _ rune) {
		if index < 0 || index >= len(projects) {
			return
		}
		a.openProject(projects[index])
	})
	text := tview.NewTextView().SetText("Select a recent project").SetTextColor(a.colors.Colors[theme.Keyword])
	frame := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(text, 1, 0, false).AddItem(list, 0, 1, true)
	frame.SetBorder(true).SetTitle(" Recent projects ").SetBorderColor(a.colors.Colors[theme.Foreground]).SetTitleColor(a.colors.Colors[theme.Keyword])
	frame.SetInputCapture(func(key *tcell.EventKey) *tcell.EventKey {
		if key.Key() == tcell.KeyEscape {
			a.presenter.Close()
			return nil
		}
		return key
	})
	if err := a.presenter.Show(a.inputCtx, frame); err != nil {
		a.setNotice(err)
	}
}
