package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"gide/internal/app"
	"gide/internal/build"
	"gide/internal/config"
	"gide/internal/event"
	"gide/internal/git"
	"gide/internal/pluginruntime"
	"gide/internal/spring"
	"gide/internal/ui"
	"gide/internal/viewmodel"
)

var version = "dev"
var buildTime = "unknown"
var newSpringRunner = spring.NewRunner
var newProjectBuilder = build.New

const shutdownGracePeriod = spring.StopGracePeriod + 30*time.Second

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(os.Stderr, "gide: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "server":
			return runServer(ctx, args[1:], stdout, stderr)
		case "mcp":
			return runMCP(ctx, args[1:], stdout, stderr)
		case "plugin":
			return runPlugin(ctx, args[1:], stdout, stderr)
		case "update":
			return runUpdate(ctx, args[1:], stdout, stderr)
		}
	}
	return runWithUI(ctx, args, stdout, stderr, ui.New)
}

func runWithUI(ctx context.Context, args []string, stdout, stderr io.Writer, newUI func(string, *event.Bus, ...ui.Option) ui.App) (err error) {
	options, err := parseArgs(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if options.showVersion {
		fmt.Fprintf(stdout, "GoIDE %s (built %s)\n", version, buildTime)
		return nil
	}

	if options.waitPath != "" {
		return runWaitEditor(ctx, options.waitPath)
	}

	if options.remotePath != "" {
		settingsPath := options.configPath
		if settingsPath == "" {
			settingsPath, err = config.DefaultPath()
			if err != nil {
				return err
			}
		}
		settingsStore := config.NewJSONStore(settingsPath)
		settings, loadErr := settingsStore.Load(ctx)
		if loadErr != nil {
			fmt.Fprintf(stderr, "gide: %v; using default configuration\n", loadErr)
		}
		settings = config.AddRemote(settings, options.remotePath)
		if err := settingsStore.Save(ctx, settings); err != nil && ctx.Err() == nil {
			return fmt.Errorf("save configuration: %w", err)
		}
		return runRemoteSession(ctx, options.remotePath, settingsStore, settings, newUI)
	}

	initialFile := ""
	projectPath := options.projectPath
	if projectPath == "-" {
		temporaryPath, stdinErr := stdinToTempFile(os.Stdin)
		if stdinErr != nil {
			return stdinErr
		}
		initialFile = temporaryPath
		projectPath = "."
	}
	absoluteProject, resolveErr := resolveProjectPath(projectPath)
	if resolveErr != nil {
		return resolveErr
	}
	projectPath = absoluteProject

	settingsPath := options.configPath
	if settingsPath == "" {
		settingsPath, err = config.DefaultPath()
		if err != nil {
			return err
		}
	}
	settingsStore := config.NewJSONStore(settingsPath)
	settings, loadErr := settingsStore.Load(ctx)
	if loadErr != nil {
		fmt.Fprintf(stderr, "gide: %v; using default configuration\n", loadErr)
	}
	settings = config.AddRecent(settings, projectPath)
	if err := settingsStore.Save(ctx, settings); err != nil && ctx.Err() == nil {
		return fmt.Errorf("save configuration: %w", err)
	}

	for {
		nextProject, runErr := runProjectSession(ctx, projectPath, settingsStore, settings, newUI, initialFile)
		initialFile = ""
		if runErr != nil || nextProject == "" {
			return runErr
		}
		projectPath = nextProject
		settings, loadErr = settingsStore.Load(ctx)
		if loadErr != nil {
			fmt.Fprintf(stderr, "gide: %v; using default configuration\n", loadErr)
		}
		settings = config.AddRecent(settings, projectPath)
		if err := settingsStore.Save(ctx, settings); err != nil {
			return fmt.Errorf("save recent projects: %w", err)
		}
		// Projects previously opened in remote mode reconnect to their
		// gide-server (connection info lives in the configuration, P3-3).
		if settings.IsRemote(projectPath) {
			settings = config.AddRemote(settings, projectPath)
			if err := settingsStore.Save(ctx, settings); err != nil {
				return fmt.Errorf("save remote projects: %w", err)
			}
			return runRemoteSession(ctx, projectPath, settingsStore, settings, newUI)
		}
	}
}

// pluginCommandAdapter converts the plugin runtime into the ui-facing
// command set (P4-2). The ui package stays free of runtime imports.
type pluginCommandAdapter struct {
	runtime *pluginruntime.Runtime
}

func (adapter pluginCommandAdapter) Commands() []ui.PluginCommand {
	commands := adapter.runtime.Commands()
	result := make([]ui.PluginCommand, len(commands))
	for i, command := range commands {
		result[i] = ui.PluginCommand{
			ID: command.ID, Title: command.Title,
			Detail: command.Detail, Plugin: command.Plugin,
		}
	}
	return result
}

func (adapter pluginCommandAdapter) Execute(ctx context.Context, commandID string) (string, error) {
	return adapter.runtime.Execute(ctx, commandID)
}

func runProjectSession(ctx context.Context, projectPath string, settingsStore config.Store, settings config.Config, newUI func(string, *event.Bus, ...ui.Option) ui.App, initialFile string) (nextProject string, runErr error) {
	bus := event.New(64)
	projectEvents, err := bus.Subscribe(context.Background(), event.ProjectOpened)
	if err != nil {
		return "", err
	}
	defer projectEvents.Unsubscribe()
	languageServer := newLanguageServer(projectPath)
	gitService := git.NewService(func(progress git.OperationProgress) {
		_ = bus.Publish(ctx, event.Event{Type: event.GitOperationProgress, Payload: progress})
	})
	pluginRuntime := pluginruntime.New()
	if loadErr := pluginRuntime.Load(ctx, projectPath); loadErr != nil {
		fmt.Fprintf(os.Stderr, "gide: plugins: %v\n", loadErr)
	}
	defer func() { _ = pluginRuntime.Close(context.WithoutCancel(ctx)) }()
	runner, runnerErr := newSpringRunner(projectPath, func(line string) {
		_ = bus.Publish(ctx, event.Event{Type: event.RunOutput, Payload: line})
	}, func(state spring.RunState) {
		_ = bus.Publish(ctx, event.Event{Type: event.RunStateChanged, Payload: state})
	})
	runConfigStore := config.NewRunConfigStore(settingsStore, projectPath)
	builder, builderErr := newProjectBuilder(projectPath)
	uiOptions := []ui.Option{
		ui.WithLanguageServer(languageServer),
		ui.WithProjectRoot(projectPath),
		ui.WithGitService(gitService, projectPath),
		ui.WithRunner(runner, runConfigStore, projectPath),
		ui.WithSettings(settingsStore, settings, projectPath, nil),
		ui.WithBuilder(builder, projectPath, builderErr),
		ui.WithProjectInitializer(spring.NewInitializer(), projectPath),
		ui.WithPluginCommands(pluginCommandAdapter{runtime: pluginRuntime}),
	}
	if initialFile != "" {
		uiOptions = append(uiOptions, ui.WithInitialFile(initialFile))
	}
	userInterface := newUI(filepath.Base(projectPath), bus, uiOptions...)
	if runnerErr != nil {
		runner = nil
	}
	lifecycle := app.NewLifecycle(
		app.NamedService{Name: "UI", Service: userInterface},
		app.NamedService{Name: "Spring Boot runner", Service: runner},
		app.NamedService{Name: "JDT-LS", Service: languageServer},
	)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGracePeriod)
		defer cancel()
		err = errors.Join(err, lifecycle.Close(shutdownCtx))
		err = errors.Join(err, bus.Close(shutdownCtx))
		runErr = errors.Join(runErr, err)
	}()

	runErr = userInterface.Run(ctx)
	select {
	case notification := <-projectEvents.Events:
		project, ok := notification.Payload.(viewmodel.Project)
		if !ok || project.Root == "" {
			return "", errors.Join(runErr, errors.New("project open event has no path"))
		}
		nextProject, err = resolveProjectPath(project.Root)
		if err != nil {
			return "", errors.Join(runErr, err)
		}
	default:
	}
	return nextProject, runErr
}

type options struct {
	projectPath string
	configPath  string
	showVersion bool
	waitPath    string
	initialFile string
	remotePath  string
}

func parseArgs(args []string, stderr io.Writer) (options, error) {
	flags := flag.NewFlagSet("gide", flag.ContinueOnError)
	flags.SetOutput(stderr)
	showVersion := flags.Bool("version", false, "print the GoIDE version")
	configPath := flags.String("config", "", "configuration JSON path")
	waitPath := flags.String("wait", "", "edit FILE and exit when saved (git editor mode)")
	remotePath := flags.String("remote", "", "open PROJECT on a remote gide-server (protocol v0.1)")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if flags.NArg() > 1 {
		return options{}, errors.New("usage: gide [project path] | gide --wait FILE | gide --remote PROJECT | gide server ROOT | gide mcp list|validate [project] | gide plugin list|validate [project] | gide update [--check]")
	}
	projectPath := "."
	if flags.NArg() == 1 {
		projectPath = flags.Arg(0)
	}
	return options{projectPath: projectPath, configPath: *configPath, showVersion: *showVersion, waitPath: *waitPath, remotePath: *remotePath}, nil
}

func resolveProjectPath(path string) (string, error) {
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve project path: %w", err)
	}
	info, err := os.Stat(absolutePath)
	if err != nil {
		return "", fmt.Errorf("open project: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("project path is not a directory: %s", absolutePath)
	}
	return absolutePath, nil
}
