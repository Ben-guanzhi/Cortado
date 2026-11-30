package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rivo/tview"

	"gide/internal/build"
	"gide/internal/event"
	editorui "gide/internal/ui/editor"
	"gide/internal/ui/theme"
)

const buildTimeout = 10 * time.Minute

type buildOptions struct {
	builder     build.Builder
	projectPath string
	err         error
}

func WithBuilder(builder build.Builder, projectPath string, err error) Option {
	return func(ide *IDE) {
		ide.buildOptions.builder = builder
		ide.buildOptions.projectPath = projectPath
		ide.buildOptions.err = err
	}
}

func (a *IDE) startBuildEvents() {
	ready := make(chan struct{})
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		a.consumeBuildEvents(a.inputCtx, ready)
	}()
	<-ready
}

func (a *IDE) consumeBuildEvents(ctx context.Context, ready chan<- struct{}) {
	subscription, err := a.router.bus.Subscribe(ctx, event.BuildOutput, event.BuildStateChanged)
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
			case event.BuildStateChanged:
				status, ok := notification.Payload.(build.BuildStatus)
				if !ok {
					continue
				}
				if err := a.terminal.queueUpdate(ctx, func() { a.applyBuildStatus(status) }); err != nil {
					return
				}
			case event.BuildOutput:
				output, ok := notification.Payload.(build.BuildOutput)
				if !ok {
					continue
				}
				outputs := []build.BuildOutput{output}
				var states []build.BuildStatus
				timer := time.NewTimer(20 * time.Millisecond)
			batch:
				for len(outputs) < 128 {
					select {
					case next, open := <-subscription.Events:
						if !open {
							timer.Stop()
							break batch
						}
						if next.Type == event.BuildStateChanged {
							if value, valid := next.Payload.(build.BuildStatus); valid {
								states = append(states, value)
							}
							continue
						}
						if next.Type != event.BuildOutput {
							continue
						}
						if value, valid := next.Payload.(build.BuildOutput); valid {
							outputs = append(outputs, value)
						}
					case <-timer.C:
						break batch
					case <-ctx.Done():
						timer.Stop()
						return
					}
				}
				timer.Stop()
				if err := a.terminal.queueUpdate(ctx, func() {
					a.applyBuildOutputs(outputs)
					for _, state := range states {
						a.applyBuildStatus(state)
					}
				}); err != nil {
					return
				}
			}
		}
	}
}

func (a *IDE) startBuild(resolve bool) {
	if a.buildOptions.builder == nil {
		if a.buildOptions.err != nil {
			a.setNotice(a.buildOptions.err)
		} else {
			a.setNotice(errors.New("no supported Maven or Gradle build was found"))
		}
		return
	}
	if a.buildBusy {
		a.setNotice(errors.New("another build operation is in progress"))
		return
	}
	operation := "Compile"
	if resolve {
		operation = "Resolve dependencies"
	}
	ctx, cancel := context.WithTimeout(a.inputCtx, buildTimeout)
	a.buildCancel = cancel
	a.buildBusy = true
	a.buildStatus = build.BuildStatus{Tool: a.buildOptions.builder.Tool(), State: build.BuildRunning, Message: operation}
	clear(a.buildDiagnostics)
	a.refreshEditorDiagnostics(a.activeEditor.Path())
	_ = a.buildConsole.Clear(ctx)
	a.applyBuildStatus(a.buildStatus)
	a.setBottomPanel(a.buildConsole.Primitive())
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer cancel()
		output := func(value build.BuildOutput) {
			_ = a.router.bus.Publish(ctx, event.Event{Type: event.BuildOutput, Payload: value})
		}
		var dependencies []build.Dependency
		var err error
		if resolve {
			dependencies, err = a.buildOptions.builder.Resolve(ctx, output)
		} else {
			err = a.buildOptions.builder.Compile(ctx, output)
		}
		status := build.BuildStatus{Tool: a.buildOptions.builder.Tool(), State: build.BuildSucceeded, Progress: 1, Message: operation + " completed"}
		if err != nil {
			status.State = build.BuildFailed
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				status.State = build.BuildCanceled
				status.Message = operation + " canceled"
			} else {
				status.Message = err.Error()
			}
		} else if resolve {
			status.Message = fmt.Sprintf("%d dependencies resolved", len(dependencies))
		}
		publishCtx, publishCancel := context.WithTimeout(context.Background(), time.Second)
		defer publishCancel()
		_ = a.router.bus.Publish(publishCtx, event.Event{Type: event.BuildStateChanged, Payload: status})
	}()
}

func (a *IDE) stopBuild() {
	if a.buildCancel != nil {
		a.buildCancel()
	}
}

func (a *IDE) applyBuildStatus(status build.BuildStatus) {
	a.buildStatus = status
	label := "Idle"
	color := a.colors.Colors[theme.Muted]
	switch status.State {
	case build.BuildRunning:
		label = status.Message
		if status.Progress > 0 {
			label += " " + strconv.Itoa(int(status.Progress*100)) + "%"
		}
		color = a.colors.Colors[theme.Warning]
	case build.BuildSucceeded:
		label = "Success"
		color = a.colors.Colors[theme.Success]
	case build.BuildCanceled:
		label = "Canceled"
	case build.BuildFailed:
		label = "Failed"
		color = a.colors.Colors[theme.Error]
	}
	if status.State != build.BuildRunning {
		a.buildBusy = false
		a.buildCancel = nil
		if status.State == build.BuildFailed {
			a.setNotice(errors.New(status.Message))
		} else {
			a.setNotice(nil)
		}
	}
	a.statusState.Build = label
	a.status.SetStatus(a.statusState)
	title := " BUILD " + strings.ToUpper(status.State.String()) + " "
	if status.State == build.BuildRunning {
		title = " … " + strings.ToUpper(label) + " "
	}
	a.buildConsole.Primitive().(*tview.TextView).SetTitle(title).SetTitleColor(color)
}

func (a *IDE) applyBuildOutputs(outputs []build.BuildOutput) {
	lines := make([]string, 0, len(outputs))
	for _, output := range outputs {
		lines = append(lines, output.Line)
		if output.Diagnostic != nil {
			a.applyBuildDiagnostic(*output.Diagnostic)
		}
		if output.Phase != "" && a.buildStatus.State == build.BuildRunning {
			a.buildStatus.Message = output.Phase
		}
		if output.Progress > a.buildStatus.Progress {
			a.buildStatus.Progress = output.Progress
		}
	}
	_ = a.buildConsole.WriteLines(context.Background(), lines)
	a.refreshEditorDiagnostics(a.activeEditor.Path())
	if a.buildStatus.State == build.BuildRunning {
		a.applyBuildStatus(a.buildStatus)
	}
}

func (a *IDE) applyBuildDiagnostic(diagnostic build.Diagnostic) {
	path := build.ResolveDiagnosticPath(a.buildOptions.projectPath, diagnostic.File)
	severity := editorui.SeverityWarning
	if diagnostic.Severity == build.Error {
		severity = editorui.SeverityError
	}
	value := editorui.Diagnostic{Line: diagnostic.Line, Column: diagnostic.Column, Severity: severity, Message: diagnostic.Message}
	a.buildDiagnostics[path] = append(a.buildDiagnostics[path], value)
}

func (a *IDE) refreshEditorDiagnostics(path string) {
	if path == "" {
		a.activeEditor.SetDiagnostics(nil)
		return
	}
	path = filepath.Clean(path)
	diagnostics := append([]editorui.Diagnostic(nil), a.buildDiagnostics[path]...)
	if a.serverDocumentPath == path {
		diagnostics = append(diagnostics, convertDiagnostics(a.serverDiagnostics, a.activeEditor.Text())...)
	}
	a.editorDiagnostics = mergeDiagnostics(diagnostics)
	a.activeEditor.SetDiagnostics(a.editorDiagnostics)
}

func mergeDiagnostics(diagnostics []editorui.Diagnostic) []editorui.Diagnostic {
	result := make([]editorui.Diagnostic, 0, len(diagnostics))
	seen := make(map[editorui.Diagnostic]struct{}, len(diagnostics))
	for _, diagnostic := range diagnostics {
		if _, ok := seen[diagnostic]; ok {
			continue
		}
		seen[diagnostic] = struct{}{}
		result = append(result, diagnostic)
	}
	return result
}
