package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"gide/internal/event"
	"gide/internal/spring"
	"gide/internal/ui/modal"
)

type initializerOptions struct {
	generator spring.ProjectGenerator
	target    string
}

func WithProjectInitializer(generator spring.ProjectGenerator, currentProjectPath string) Option {
	return func(ide *IDE) {
		ide.initializerOptions.generator = generator
		ide.initializerOptions.target = filepath.Dir(currentProjectPath)
	}
}

func (a *IDE) showNewProject() {
	if a.initializerOptions.generator == nil {
		a.setNotice(errors.New("Spring Initializr is not configured"))
		return
	}
	if a.runActive() || a.runStarting || a.buildBusy {
		a.setNotice(errors.New("stop the Spring Boot application or build before creating a project"))
		return
	}
	if a.activeEditor.IsDirty() {
		a.setNotice(errors.New("save or close the current file before creating a project"))
		return
	}
	a.showInitializerLoading(nil, a.loadInitializerMetadata)
}

func (a *IDE) loadInitializerMetadata(ctx context.Context) (spring.InitializerMetadata, error) {
	return a.initializerOptions.generator.Metadata(ctx)
}

func (a *IDE) showInitializerLoading(loadErr error, load func(context.Context) (spring.InitializerMetadata, error)) {
	metadataCtx, cancel := context.WithCancel(a.inputCtx)
	closeLoading := func() {
		cancel()
		a.presenter.Close()
	}
	primitive, err := modal.InitializerLoading(a.inputCtx, "Loading Spring Boot versions and dependencies...", loadErr, func() {
		a.presenter.Close()
		a.showInitializerLoading(nil, load)
	}, closeLoading)
	if err != nil {
		cancel()
		a.setNotice(err)
		return
	}
	if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
		cancel()
		a.setNotice(err)
		return
	}
	if loadErr != nil {
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		metadata, err := load(metadataCtx)
		if updateErr := a.terminal.queueUpdate(a.inputCtx, func() {
			if metadataCtx.Err() != nil {
				return
			}
			cancel()
			a.presenter.Close()
			if err != nil {
				a.showInitializerLoading(err, load)
				return
			}
			a.showInitializerWizard(metadata)
		}); updateErr != nil {
			cancel()
		}
	}()
}

func (a *IDE) showInitializerWizard(metadata spring.InitializerMetadata) {
	primitive, err := modal.InitializerWizard(a.inputCtx, metadata, a.initializerOptions.target, modal.InitializerCallbacks{
		Generate: a.initializerOptions.generator.CreateProject,
		Open:     a.confirmGeneratedProjectGit,
		Close:    a.presenter.Close,
		Update: func(update func()) error {
			return a.terminal.queueUpdate(context.Background(), update)
		},
	})
	if err != nil {
		a.setNotice(err)
		return
	}
	if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
		a.setNotice(err)
	}
}

func (a *IDE) confirmGeneratedProjectGit(projectPath string) {
	a.presenter.Close()
	if a.gitOptions.service == nil {
		a.openGeneratedProject(projectPath)
		return
	}
	openProject := func() { a.openGeneratedProject(projectPath) }
	primitive, err := modal.Confirm(a.inputCtx, "Project created", "Initialize a Git repository in "+projectPath+"?", "Git init", func(initialize bool) {
		a.presenter.Close()
		if !initialize {
			openProject()
			return
		}
		ctx, cancel := context.WithTimeout(a.inputCtx, 10*time.Second)
		defer cancel()
		if err := a.gitOptions.service.Init(ctx, projectPath); err != nil {
			errorPrimitive, modalErr := modal.Error(a.inputCtx, "Git init failed", err, openProject)
			if modalErr == nil {
				_ = a.presenter.Show(a.inputCtx, errorPrimitive)
			}
			return
		}
		openProject()
	})
	if err != nil {
		a.setNotice(err)
		return
	}
	if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
		a.setNotice(err)
	}
}

func (a *IDE) openGeneratedProject(projectPath string) {
	if err := a.router.bus.Publish(a.inputCtx, event.Event{Type: event.ProjectOpened, Payload: projectPath}); err != nil {
		a.setNotice(fmt.Errorf("open generated project: %w", err))
		return
	}
	go func() { _ = a.terminal.Close(context.Background()) }()
}
