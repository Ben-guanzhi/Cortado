package ui

import (
	"context"
	"path/filepath"
	"time"

	"go.lsp.dev/protocol"

	"gide/internal/build"
	"gide/internal/config"
	"gide/internal/git"
	"gide/internal/lsp"
	"gide/internal/spring"
	editorui "gide/internal/ui/editor"
)

// This file is the contract layer of the TUI adapter: the interfaces the IDE
// consumes from the outside world and the Option functions that inject them.
// Implementations stay where they belong (internal/lsp, internal/git, ...);
// the IDE only ever depends on the contracts declared here (ADR-0003,
// ADR-0008, ADR-0011).

// App is the IDE lifecycle contract.
type App interface {
	Run(context.Context) error
	Close(context.Context) error
}

// remoteReconnectTimeout bounds one reconnection attempt (P3-3).
const remoteReconnectTimeout = 15 * time.Second

// RemoteSession is the reconnectable remote session handle (P3-3). It is
// implemented structurally by remote.Session so the ui package never
// imports the remote package (both sides avoid an import cycle).
type RemoteSession interface {
	// Reconnect spawns a fresh gide-server and swaps it in behind the
	// existing adapters.
	Reconnect(ctx context.Context) error
	// Disconnected fires when the server exits without a clean shutdown.
	Disconnected() <-chan struct{}
}

// PluginCommand is one contributed plugin command (P4-2, ADR-0011).
type PluginCommand struct {
	ID     string
	Title  string
	Detail string
	Plugin string
}

// PluginCommands supplies the live plugin contribution set and executes
// commands. Implemented by pluginruntime.Runtime; the ui package only
// depends on this interface so no import cycle forms.
type PluginCommands interface {
	Commands() []PluginCommand
	Execute(ctx context.Context, commandID string) (string, error)
}

// LanguageServer is the LSP bridge contract (ADR-0003). Implemented by the
// client in internal/lsp; the IDE never speaks the protocol directly.
type LanguageServer interface {
	Activate(context.Context) error
	ActivationState() lsp.ActivationState
	ActivationError() error
	DidOpen(context.Context, lsp.Document) error
	DidChangeContent(context.Context, protocol.DocumentURI, int32, []lsp.ContentChange) error
	DidClose(context.Context, protocol.DocumentURI) error
	Completion(context.Context, protocol.DocumentURI, protocol.Position) (protocol.CompletionList, error)
	Definition(context.Context, protocol.DocumentURI, protocol.Position) ([]protocol.Location, error)
	WorkspaceSymbols(context.Context, string) ([]protocol.SymbolInformation, error)
	Diagnostics(protocol.DocumentURI) []protocol.Diagnostic
	Close(context.Context) error
}

// Option configures an IDE at construction time. Every injection point the
// adapter exposes is a With* function in this file; feature files keep only
// their options structs and behavior.
type Option func(*IDE)

// WithLanguageServer injects the LSP bridge (ADR-0003).
func WithLanguageServer(server LanguageServer) Option {
	return func(ide *IDE) { ide.languageServer = server }
}

// WithProjectRoot records the opened project directory for the Search
// Everywhere file index.
func WithProjectRoot(root string) Option {
	return func(ide *IDE) { ide.projectRoot = root }
}

// WithRemoteSession injects the reconnectable remote session (P3-3);
// nil keeps local mode untouched.
func WithRemoteSession(session RemoteSession) Option {
	return func(ide *IDE) {
		ide.remoteSession = session
	}
}

// WithPluginCommands injects the process-external plugin runtime (P4-2);
// nil disables plugin commands.
func WithPluginCommands(commands PluginCommands) Option {
	return func(ide *IDE) {
		ide.pluginCommands = commands
	}
}

// WithFileSource overrides the Search Everywhere file source (remote mode
// injects a protocol-backed source).
func WithFileSource(source FileSource) Option {
	return func(ide *IDE) { ide.fileSource = source }
}

// WithFileAccess overrides editor file I/O (remote mode injects a protocol
// proxy).
func WithFileAccess(access editorui.FileAccess) Option {
	return func(ide *IDE) { ide.files = access }
}

// WithGitService injects the git service and the repo path it watches.
func WithGitService(service git.Service, repoPath string) Option {
	return func(ide *IDE) {
		ide.gitOptions.service = service
		ide.gitOptions.path = repoPath
	}
}

// WithGitPollInterval overrides the git status poll interval.
func WithGitPollInterval(interval time.Duration) Option {
	return func(ide *IDE) {
		if interval > 0 {
			ide.gitOptions.interval = interval
		}
	}
}

// WithBuilder injects the build service.
func WithBuilder(builder build.Builder, projectPath string, err error) Option {
	return func(ide *IDE) {
		ide.buildOptions.builder = builder
		ide.buildOptions.projectPath = projectPath
		ide.buildOptions.err = err
	}
}

// WithRunner injects the Spring Boot runner and its config store.
func WithRunner(runner spring.Runner, configs spring.ConfigStore, projectPath string) Option {
	return func(ide *IDE) {
		ide.runOptions.runner = runner
		ide.runOptions.configStore = configs
		ide.runOptions.projectPath = projectPath
	}
}

// WithRunSymbolSource overrides the run configuration symbol source.
func WithRunSymbolSource(source spring.SymbolSource) Option {
	return func(ide *IDE) { ide.runOptions.symbols = source }
}

// WithProjectInitializer injects the Spring Initializr generator.
func WithProjectInitializer(generator spring.ProjectGenerator, currentProjectPath string) Option {
	return func(ide *IDE) {
		ide.initializerOptions.generator = generator
		ide.initializerOptions.target = filepath.Dir(currentProjectPath)
	}
}

// WithInitialFile opens a file in the editor right after startup; it backs
// `gide -`, which pipes stdin into a temporary file.
func WithInitialFile(path string) Option {
	return func(ide *IDE) {
		ide.initialFile = path
	}
}

// WithSettings injects the configuration store and the initial config.
func WithSettings(store config.Store, settings config.Config, projectPath string, err error) Option {
	return func(ide *IDE) {
		ide.settingsOptions = settingsOptions{store: store, config: settings, projectPath: projectPath, err: err}
	}
}
