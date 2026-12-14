package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gide/internal/event"
	"gide/internal/runconfig"
	"gide/internal/spring"
	"gide/internal/ui/modal"
)

type runOptions struct {
	runner      spring.Runner
	configStore spring.ConfigStore
	projectPath string
	symbols     spring.SymbolSource
}

func WithRunner(runner spring.Runner, configs spring.ConfigStore, projectPath string) Option {
	return func(ide *IDE) {
		ide.runOptions.runner = runner
		ide.runOptions.configStore = configs
		ide.runOptions.projectPath = projectPath
	}
}

func WithRunSymbolSource(source spring.SymbolSource) Option {
	return func(ide *IDE) { ide.runOptions.symbols = source }
}

type languageServerSymbols struct{ server LanguageServer }

func (s languageServerSymbols) WorkspaceSymbols(ctx context.Context, query string) ([]spring.WorkspaceSymbol, error) {
	symbols, err := s.server.WorkspaceSymbols(ctx, query)
	if err != nil {
		return nil, err
	}
	result := make([]spring.WorkspaceSymbol, 0, len(symbols))
	for _, symbol := range symbols {
		result = append(result, spring.WorkspaceSymbol{
			Name: symbol.Name,
			Path: symbol.Location.URI.Filename(),
			Kind: int(symbol.Kind),
		})
	}
	return result, nil
}

func (a *IDE) startRunEvents() {
	ready := make(chan struct{})
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		a.consumeRunEvents(a.inputCtx, ready)
	}()
	<-ready
}

func (a *IDE) consumeRunEvents(ctx context.Context, ready chan<- struct{}) {
	subscription, err := a.router.bus.Subscribe(ctx, event.RunOutput, event.RunStateChanged)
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
			switch notification.Type {
			case event.RunStateChanged:
				state, ok := notification.Payload.(spring.RunState)
				if !ok {
					continue
				}
				if err := a.terminal.queueUpdate(ctx, func() { a.applyRunState(state) }); err != nil {
					return
				}
			case event.RunOutput:
				line, ok := notification.Payload.(string)
				if !ok {
					continue
				}
				lines := []string{line}
				var states []spring.RunState
				timer := time.NewTimer(20 * time.Millisecond)
			batch:
				for len(lines) < 128 {
					select {
					case next, open := <-subscription.Events:
						if !open {
							timer.Stop()
							break batch
						}
						if next.Type == event.RunStateChanged {
							if state, valid := next.Payload.(spring.RunState); valid {
								states = append(states, state)
							}
							continue
						}
						if next.Type != event.RunOutput {
							continue
						}
						text, valid := next.Payload.(string)
						if !valid {
							continue
						}
						lines = append(lines, text)
					case <-timer.C:
						break batch
					case <-ctx.Done():
						timer.Stop()
						return
					}
				}
				timer.Stop()
				if err := a.terminal.queueUpdate(ctx, func() {
					_ = a.runConsole.WriteLines(context.Background(), lines)
					for _, state := range states {
						a.applyRunState(state)
					}
				}); err != nil {
					return
				}
			}
		}
	}
}

func (a *IDE) applyRunState(state spring.RunState) {
	a.statusState.Run = state.String()
	if state == spring.Stopped || state == spring.Failed {
		a.runStarting = false
	}
	_ = a.runConsole.SetState(context.Background(), state)
	a.status.SetStatus(a.statusState)
}

func (a *IDE) runActive() bool {
	if a.runOptions.runner == nil {
		return false
	}
	switch a.runOptions.runner.State() {
	case spring.Starting, spring.Running, spring.Stopping:
		return true
	default:
		return false
	}
}

func (a *IDE) showRun() {
	if a.runOptions.runner == nil {
		a.setNotice(errors.New("Spring Boot runner is not configured"))
		return
	}
	if a.runStarting || a.runActive() {
		a.setNotice(errors.New("Spring Boot application is already running"))
		return
	}
	a.runStarting = true
	a.statusState.Notice = "Discovering Spring Boot main class..."
	a.status.SetStatus(a.statusState)
	source := a.runOptions.symbols
	if source == nil && a.languageServer != nil {
		source = languageServerSymbols{server: a.languageServer}
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		configs, err := a.loadRunConfigs(a.inputCtx)
		if err == nil {
			a.mainClasses, err = spring.DiscoverMainClasses(a.inputCtx, a.runOptions.projectPath, source)
		}
		if err := a.terminal.queueUpdate(a.inputCtx, func() {
			a.runStarting = false
			if err != nil {
				a.setNotice(err)
				return
			}
			if len(a.mainClasses) == 0 {
				a.setNotice(errors.New("no @SpringBootApplication class was found under src/main/java"))
				return
			}
			a.runConfigs = configs
			if len(configs) == 0 && a.runConfigSource == "" && len(a.mainClasses) > 1 {
				a.chooseMainClass()
				return
			}
			if len(configs) == 0 && a.runConfigSource == "" {
				a.runConfigs = []spring.RunConfig{defaultRunConfig(a.mainClasses[0])}
			}
			a.showRunConfigs()
		}); err != nil {
			return
		}
	}()
}

func (a *IDE) loadRunConfigs(ctx context.Context) ([]spring.RunConfig, error) {
	// The project-shared .gide/run.json wins over the user-local store
	// so a committed configuration is honoured for everyone.
	if configs, err := runconfig.Load(a.projectRoot); err != nil {
		a.setNotice(fmt.Errorf("Ignoring %s: %v", runconfig.ProjectFilePath(a.projectRoot), err))
	} else if configs != nil {
		a.runConfigSource = a.projectRoot
		return configs, nil
	}
	if a.runOptions.configStore == nil {
		return nil, nil
	}
	configs, err := a.runOptions.configStore.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("load run configurations: %w", err)
	}
	return configs, nil
}

func defaultRunConfig(class spring.MainClass) spring.RunConfig {
	name := class.Name
	if name == "" {
		name = class.QualifiedName
	}
	return spring.RunConfig{Name: name, MainClass: class.QualifiedName, Environment: make(map[string]string)}
}

func (a *IDE) chooseMainClass() {
	primitive, err := modal.MainClassChoice(a.inputCtx, a.mainClasses, func(class spring.MainClass) {
		a.presenter.Close()
		a.runConfigs = []spring.RunConfig{defaultRunConfig(class)}
		a.showRunConfigs()
	})
	if err != nil {
		a.setNotice(err)
		return
	}
	if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
		a.setNotice(err)
	}
}

func (a *IDE) showRunConfigs() {
	primitive, err := modal.RunConfigList(a.inputCtx, "Run Spring Boot application", a.runConfigs, modal.RunConfigListCallbacks{
		Run: func(config spring.RunConfig) {
			a.presenter.Close()
			a.startRun(config)
		},
		New:  func() { a.editRunConfig(spring.RunConfig{Environment: make(map[string]string)}) },
		Edit: func(config spring.RunConfig) { a.editRunConfig(config) },
		Delete: func(config spring.RunConfig) {
			a.presenter.Close()
			remaining := make([]spring.RunConfig, 0, len(a.runConfigs))
			for _, candidate := range a.runConfigs {
				if candidate.Name != config.Name {
					remaining = append(remaining, candidate)
				}
			}
			if err := a.saveRunConfigs(remaining); err != nil {
				a.setNotice(err)
				a.showRunConfigs()
				return
			}
			a.runConfigs = remaining
			a.showRunConfigs()
		},
		Close: a.presenter.Close,
	})
	if err != nil {
		a.setNotice(err)
		return
	}
	if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
		a.setNotice(err)
	}
}

func (a *IDE) editRunConfig(config spring.RunConfig) {
	a.presenter.Close()
	if config.MainClass == "" && len(a.mainClasses) > 0 {
		config.MainClass = a.mainClasses[0].QualifiedName
	}
	if config.Name == "" && config.MainClass != "" {
		config.Name = config.MainClass[strings.LastIndex(config.MainClass, ".")+1:]
	}
	primitive, err := modal.RunConfigEditor(a.inputCtx, "Edit run configuration", config, func(updated spring.RunConfig) error {
		replaced := false
		configs := make([]spring.RunConfig, 0, len(a.runConfigs)+1)
		for _, candidate := range a.runConfigs {
			if candidate.Name == config.Name && !replaced {
				configs = append(configs, updated)
				replaced = true
				continue
			}
			if candidate.Name == updated.Name && candidate.Name != config.Name {
				return fmt.Errorf("configuration %q already exists", updated.Name)
			}
			configs = append(configs, candidate)
		}
		if !replaced {
			for _, candidate := range configs {
				if candidate.Name == updated.Name {
					return fmt.Errorf("configuration %q already exists", updated.Name)
				}
			}
			configs = append(configs, updated)
		}
		if err := a.saveRunConfigs(configs); err != nil {
			return err
		}
		a.runConfigs = configs
		a.presenter.Close()
		a.showRunConfigs()
		return nil
	}, a.presenter.Close)
	if err != nil {
		a.setNotice(err)
		return
	}
	if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
		a.setNotice(err)
	}
}

func (a *IDE) saveRunConfigs(configs []spring.RunConfig) error {
	if a.runConfigSource != "" {
		if err := runconfig.Write(a.runConfigSource, configs); err != nil {
			return fmt.Errorf("save %s: %w", runconfig.ProjectFilePath(a.runConfigSource), err)
		}
		return nil
	}
	if a.runOptions.configStore == nil {
		return errors.New("run configuration storage is not configured")
	}
	if err := a.runOptions.configStore.Save(a.inputCtx, configs); err != nil {
		return fmt.Errorf("save run configurations: %w", err)
	}
	return nil
}

func (a *IDE) startRun(config spring.RunConfig) {
	if a.runStarting || a.runActive() {
		a.setNotice(errors.New("Spring Boot application is already running"))
		return
	}
	if err := config.Validate(); err != nil {
		a.setNotice(err)
		return
	}
	a.runStarting = true
	_ = a.runConsole.Clear(a.inputCtx)
	a.applyRunState(spring.Starting)
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		err := a.runOptions.runner.Run(a.inputCtx, config)
		if updateErr := a.terminal.queueUpdate(a.inputCtx, func() {
			a.runStarting = false
			a.applyRunState(a.runOptions.runner.State())
			if err != nil && a.inputCtx.Err() == nil {
				a.setNotice(err)
			}
		}); updateErr != nil {
			return
		}
	}()
}

func (a *IDE) stopRun() {
	if !a.runActive() {
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		ctx, cancel := context.WithTimeout(context.Background(), spring.StopGracePeriod+2*time.Second)
		defer cancel()
		if err := a.runOptions.runner.Stop(ctx); err != nil && ctx.Err() == nil {
			_ = a.terminal.queueUpdate(a.inputCtx, func() { a.setNotice(err) })
		}
	}()
}

func (a *IDE) clearRunConsole() {
	if err := a.runConsole.Clear(a.inputCtx); err != nil {
		a.setNotice(err)
	}
}

var _ spring.SymbolSource = languageServerSymbols{}
