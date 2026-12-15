package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"go.lsp.dev/protocol"

	"gide/internal/event"
)

type ActivationState uint8

const (
	NotChecked ActivationState = iota
	CheckingJava
	Starting
	Importing
	ActivatingSpring
	Ready
	Failed
)

const (
	defaultMaxHeap         = "1G"
	defaultImportTimeout   = 2 * time.Minute
	defaultActivationWait  = 30 * time.Second
	springReadinessTimeout = "Spring Boot LS has no readiness handshake; readiness was inferred after the activation timeout"
)

var ErrJDTLSClientClosed = errors.New("JDT-LS client is closed")

type RuntimeProvider interface {
	Resolve(context.Context) (RuntimePaths, error)
}

type JDTLSConfig struct {
	JavaPath       string
	JDTLSHome      string
	Workspace      string
	ConfigDir      string
	LauncherJar    string
	MaxHeap        string
	SpringBootVSIX string
	SpringBootJar  string
	Runtime        RuntimeProvider

	ImportTimeout     time.Duration
	ActivationTimeout time.Duration
	Progress          func(protocol.ProgressParams)
}

// JDTLSClient is the Spring-aware JDT-LS lifecycle. The generic Client remains
// an implementation detail so callers cannot start a second, unconfigured JDT-LS.
type JDTLSClient interface {
	Activate(context.Context) error
	ActivationState() ActivationState
	ActivationError() error
	DidOpen(context.Context, Document) error
	DidChangeContent(context.Context, protocol.DocumentURI, int32, []ContentChange) error
	DidClose(context.Context, protocol.DocumentURI) error
	Completion(context.Context, protocol.DocumentURI, protocol.Position) (protocol.CompletionList, error)
	Definition(context.Context, protocol.DocumentURI, protocol.Position) ([]protocol.Location, error)
	WorkspaceSymbols(context.Context, string) ([]protocol.SymbolInformation, error)
	Diagnostics(protocol.DocumentURI) []protocol.Diagnostic
	// Request performs one raw LSP JSON-RPC request on the underlying
	// connection (transparent forwarding for the remote protocol).
	Request(context.Context, string, json.RawMessage) (json.RawMessage, error)
	Close(context.Context) error
}

type jdtlsOptions struct {
	javaRunner   JavaRunner
	starter      ProcessStarter
	onActivation func(ActivationState, error)
	bus          *event.Bus
}

// JDTLSOption configures the injectable JDT-LS adapter dependencies.
type JDTLSOption func(*jdtlsOptions)

// WithEventBus forwards diagnostics and state events to the given bus. The
// remote server uses it to relay language-server notifications to the
// protocol (remote.lsp.diagnostics).
func WithEventBus(bus *event.Bus) JDTLSOption {
	return func(options *jdtlsOptions) {
		options.bus = bus
	}
}

func WithJavaRunner(runner JavaRunner) JDTLSOption {
	return func(options *jdtlsOptions) {
		if runner != nil {
			options.javaRunner = runner
		}
	}
}

// WithJDTLSProcessStarter allows tests or embedders to replace the stdio
// process launcher without replacing the generic LSP client.
func WithJDTLSProcessStarter(starter ProcessStarter) JDTLSOption {
	return func(options *jdtlsOptions) {
		if starter != nil {
			options.starter = starter
		}
	}
}

func WithActivationHandler(handler func(ActivationState, error)) JDTLSOption {
	return func(options *jdtlsOptions) {
		if handler != nil {
			options.onActivation = handler
		}
	}
}

type jdtlsClient struct {
	config  JDTLSConfig
	options jdtlsOptions
	logger  *slog.Logger

	mu               sync.Mutex
	state            ActivationState
	activationErr    error
	closed           bool
	activating       bool
	activationDone   chan struct{}
	activationCancel context.CancelFunc
	processCancel    context.CancelFunc
	client           Client
	java             JavaInfo

	progressMu         sync.Mutex
	progressGeneration uint64
	importingTokens    map[protocol.ProgressToken]struct{}
	importDone         chan struct{}

	closeMu   sync.Mutex
	closeDone chan struct{}
	closeErr  error
}

func NewJDTLSClient(config JDTLSConfig, options ...JDTLSOption) (JDTLSClient, error) {
	config.Workspace = strings.TrimSpace(config.Workspace)
	config.JDTLSHome = strings.TrimSpace(config.JDTLSHome)
	if config.Workspace == "" {
		return nil, errors.New("JDT-LS workspace is required")
	}
	if config.JDTLSHome == "" && config.Runtime == nil {
		return nil, errors.New("JDT-LS home or runtime provider is required")
	}
	if config.SpringBootJar == "" && config.SpringBootVSIX == "" && config.Runtime == nil {
		return nil, ErrSpringBootNotConfigured
	}
	var err error
	if config.Workspace, err = filepath.Abs(config.Workspace); err != nil {
		return nil, fmt.Errorf("resolve JDT-LS workspace %q: %w", config.Workspace, err)
	}
	if config.JDTLSHome != "" {
		config.JDTLSHome, err = filepath.Abs(config.JDTLSHome)
		if err != nil {
			return nil, fmt.Errorf("resolve JDT-LS home %q: %w", config.JDTLSHome, err)
		}
	}
	if config.SpringBootVSIX != "" {
		if config.SpringBootVSIX, err = filepath.Abs(config.SpringBootVSIX); err != nil {
			return nil, fmt.Errorf("resolve Spring Boot VSIX %q: %w", config.SpringBootVSIX, err)
		}
	}
	if config.SpringBootJar != "" {
		if config.SpringBootJar, err = filepath.Abs(config.SpringBootJar); err != nil {
			return nil, fmt.Errorf("resolve Spring Boot jar %q: %w", config.SpringBootJar, err)
		}
	}
	config.JavaPath = strings.TrimSpace(config.JavaPath)
	if config.JavaPath == "" {
		config.JavaPath = "java"
	}
	if strings.TrimSpace(config.MaxHeap) == "" {
		config.MaxHeap = defaultMaxHeap
	}
	if config.ImportTimeout <= 0 {
		config.ImportTimeout = defaultImportTimeout
	}
	if config.ActivationTimeout <= 0 {
		config.ActivationTimeout = defaultActivationWait
	}
	adapter := &jdtlsClient{
		config:          config,
		logger:          slog.Default(),
		state:           NotChecked,
		importingTokens: make(map[protocol.ProgressToken]struct{}),
		importDone:      make(chan struct{}, 1),
		closeDone:       make(chan struct{}),
	}
	for _, option := range options {
		if option != nil {
			option(&adapter.options)
		}
	}
	if adapter.options.javaRunner == nil {
		adapter.options.javaRunner = NewJavaRunner()
	}
	return adapter, nil
}

func (c *jdtlsClient) Activate(ctx context.Context) error {
	if ctx == nil {
		return errors.New("JDT-LS activation context is nil")
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrJDTLSClientClosed
	}
	switch c.state {
	case Ready:
		c.mu.Unlock()
		return nil
	case Failed:
		err := c.activationErr
		c.mu.Unlock()
		return err
	}
	if c.activating {
		done := c.activationDone
		c.mu.Unlock()
		select {
		case <-done:
			c.mu.Lock()
			err := c.activationErr
			state := c.state
			c.mu.Unlock()
			if err == nil && state == NotChecked {
				return context.Canceled
			}
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return err
	}
	runCtx, cancel := context.WithCancel(ctx)
	processCtx, processCancel := context.WithCancel(context.Background())
	stopProcessCancellation := context.AfterFunc(runCtx, processCancel)
	done := make(chan struct{})
	c.activating = true
	c.activationDone = done
	c.activationCancel = cancel
	c.activationErr = nil
	generation := c.resetProgress()
	c.mu.Unlock()

	err := c.activate(runCtx, processCtx, generation)
	cancelled := runCtx.Err() != nil
	if !stopProcessCancellation() {
		processCancel()
		cancelled = true
	}
	if cancelled {
		processCancel()
		if err == nil {
			err = runCtx.Err()
		}
		c.transition(NotChecked, nil)
		c.closeAfterFailedActivation()
	} else if err != nil {
		c.transition(Failed, err)
		c.closeAfterFailedActivation()
	}

	c.mu.Lock()
	c.activating = false
	c.activationCancel = nil
	c.activationDone = nil
	if cancelled || err != nil {
		cancel()
		processCancel()
	} else {
		c.processCancel = processCancel
	}
	if cancelled {
		// Cancellation is a lifecycle event, not a Java/LSP failure. Keep the
		// public failure clear while allowing concurrent Activate callers to
		// observe that their shared activation was cancelled.
		c.activationErr = nil
	} else {
		c.activationErr = err
	}
	close(done)
	c.mu.Unlock()
	return err
}

func (c *jdtlsClient) activate(ctx, processCtx context.Context, generation uint64) error {
	if err := c.resolveRuntime(ctx); err != nil {
		return fmt.Errorf("prepare JDT-LS runtime: %w", err)
	}
	c.transition(CheckingJava, nil)
	java, err := CheckJava(ctx, c.config.JavaPath, c.options.javaRunner)
	if err != nil {
		return fmt.Errorf("JDT-LS Java detection using %q: %w", c.config.JavaPath, err)
	}
	c.mu.Lock()
	c.java = java
	c.mu.Unlock()

	c.transition(Starting, nil)
	command, err := c.commandConfig(java)
	if err != nil {
		return c.stageError("starting", err, java)
	}
	plugin, err := installSpringBootJar(ctx, c.config)
	if err != nil {
		return c.stageError("installing Spring Boot LS", err, java)
	}

	generic := NewClient(
		WithProcessStarter(c.options.starter),
		WithProgressHandler(func(params protocol.ProgressParams) {
			c.handleProgress(generation, params)
		}),
		WithBus(c.options.bus),
	)
	c.mu.Lock()
	c.client = generic
	c.mu.Unlock()
	if err := generic.Start(processCtx, command); err != nil {
		return c.stageError("starting stdio process", err, java)
	}
	params, err := InitializeParamsForRoot(c.config.Workspace)
	if err != nil {
		return c.stageError("initialize", err, java)
	}
	if err := generic.Initialize(ctx, params); err != nil {
		return c.stageError("initialize", err, java)
	}

	c.transition(Importing, nil)
	if err := generic.DidChangeConfiguration(ctx, protocol.DidChangeConfigurationParams{Settings: map[string]interface{}{
		"java": map[string]interface{}{"imports": map[string]interface{}{"enabled": true}},
	}}); err != nil {
		return c.stageError("request workspace import", err, java)
	}
	c.mu.Lock()
	java = c.java
	c.mu.Unlock()
	if err := c.waitForImport(ctx); err != nil {
		return c.stageError("import workspace", err, java)
	}
	c.transition(ActivatingSpring, nil)
	c.logger.Info("Spring Boot LS plugin mounted", "plugin", plugin, "activation", "inferred after timeout; no protocol handshake")
	if err := waitContext(ctx, c.config.ActivationTimeout); err != nil {
		return c.stageError("activate Spring Boot LS", err, java)
	}
	c.logger.Warn(springReadinessTimeout, "plugin", plugin, "java", java.Path, "javaVersion", java.Version)
	if err := ctx.Err(); err != nil {
		return err
	}
	c.transition(Ready, nil)
	return nil
}

func (c *jdtlsClient) resolveRuntime(ctx context.Context) error {
	if c.config.Runtime == nil {
		return nil
	}
	paths, err := c.config.Runtime.Resolve(ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(paths.JDTLSHome) == "" {
		return errors.New("runtime provider returned an empty JDT-LS home")
	}
	c.config.JDTLSHome = paths.JDTLSHome
	if c.config.SpringBootJar == "" {
		c.config.SpringBootJar = paths.SpringBootJar
	}
	return nil
}

func (c *jdtlsClient) waitForImport(ctx context.Context) error {
	timer := time.NewTimer(c.config.ImportTimeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.importDone:
		return nil
	case <-timer.C:
		if err := ctx.Err(); err != nil {
			return err
		}
		c.logger.Warn("JDT-LS import completion was not reported; continuing after import timeout", "timeout", c.config.ImportTimeout)
		return nil
	}
}

func waitContext(ctx context.Context, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

func (c *jdtlsClient) commandConfig(java JavaInfo) (CommandConfig, error) {
	workspaceInfo, err := os.Lstat(c.config.Workspace)
	if err != nil {
		return CommandConfig{}, fmt.Errorf("inspect workspace %q: %w", c.config.Workspace, err)
	}
	if !workspaceInfo.IsDir() || workspaceInfo.Mode()&os.ModeSymlink != 0 {
		return CommandConfig{}, fmt.Errorf("workspace %q is not a real directory", c.config.Workspace)
	}
	launcher, err := c.launcherJar()
	if err != nil {
		return CommandConfig{}, err
	}
	configuration, err := c.configurationDirectory()
	if err != nil {
		return CommandConfig{}, err
	}
	if !heapPattern.MatchString(c.config.MaxHeap) {
		return CommandConfig{}, fmt.Errorf("invalid MaxHeap %q: use a value such as 1G or 512m", c.config.MaxHeap)
	}
	arguments := []string{
		"-Declipse.application=org.eclipse.jdt.ls.core.id1",
		"-Declipse.product=org.eclipse.jdt.ls.core.product1",
		"-Dosgi.bundles.defaultStartLevel=4",
		"-Xmx" + c.config.MaxHeap,
		"-Dspring-boot.ls.activation=true",
		"-jar", launcher,
		"-configuration", configuration,
		"-data", c.config.Workspace,
	}
	return CommandConfig{Command: java.Path, Args: arguments, Dir: c.config.JDTLSHome}, nil
}

var heapPattern = regexp.MustCompile(`^[1-9][0-9]*[kKmMgG]?$`)

func (c *jdtlsClient) launcherJar() (string, error) {
	filename := c.config.LauncherJar
	if filename == "" {
		pattern := filepath.Join(c.config.JDTLSHome, "plugins", "org.eclipse.equinox.launcher_*.jar")
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return "", fmt.Errorf("discover Equinox launcher in %q: %w", filepath.Dir(pattern), err)
		}
		if len(matches) == 0 {
			return "", fmt.Errorf("Equinox launcher not found: expected %s", pattern)
		}
		sort.Strings(matches)
		filename = matches[len(matches)-1]
	} else if !filepath.IsAbs(filename) {
		filename = filepath.Join(c.config.JDTLSHome, filename)
	}
	info, err := os.Lstat(filename)
	if err != nil {
		return "", fmt.Errorf("inspect Equinox launcher %q: %w", filename, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("Equinox launcher %q is not a regular file", filename)
	}
	return filename, nil
}

func (c *jdtlsClient) configurationDirectory() (string, error) {
	configuration := c.config.ConfigDir
	if configuration == "" {
		names := platformConfigurationNames()
		for _, name := range names {
			candidate := filepath.Join(c.config.JDTLSHome, name)
			info, err := os.Lstat(candidate)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return "", fmt.Errorf("inspect JDT-LS configuration directory %q: %w", candidate, err)
			}
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("JDT-LS configuration path %q is not a real directory", candidate)
			}
			return candidate, nil
		}
		return "", fmt.Errorf("JDT-LS configuration directory not found: expected %s", filepath.Join(c.config.JDTLSHome, names[0]))
	} else if !filepath.IsAbs(configuration) {
		configuration = filepath.Join(c.config.JDTLSHome, configuration)
	}
	info, err := os.Lstat(configuration)
	if err != nil {
		return "", fmt.Errorf("inspect JDT-LS configuration directory %q: %w", configuration, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("JDT-LS configuration path %q is not a real directory", configuration)
	}
	return configuration, nil
}

func (c *jdtlsClient) stageError(stage string, err error, java JavaInfo) error {
	return fmt.Errorf("JDT-LS %s (Java %q version %s, home %s, workspace %s): %w", stage, java.Path, java.Version, c.config.JDTLSHome, c.config.Workspace, err)
}

func (c *jdtlsClient) resetProgress() uint64 {
	c.progressMu.Lock()
	defer c.progressMu.Unlock()
	c.progressGeneration++
	c.importingTokens = make(map[protocol.ProgressToken]struct{})
	select {
	case <-c.importDone:
	default:
	}
	return c.progressGeneration
}

func (c *jdtlsClient) handleProgress(generation uint64, params protocol.ProgressParams) {
	if c.config.Progress != nil {
		c.config.Progress(params)
	}
	value, err := progressValue(params.Value)
	if err != nil {
		return
	}
	c.progressMu.Lock()
	defer c.progressMu.Unlock()
	if generation != c.progressGeneration {
		return
	}
	finished := false
	switch value.Kind {
	case protocol.WorkDoneProgressKindBegin:
		if isImportProgress(value.Title, value.Message) {
			c.importingTokens[params.Token] = struct{}{}
		}
	case protocol.WorkDoneProgressKindReport:
		_, importing := c.importingTokens[params.Token]
		if importing || isImportProgress("", value.Message) {
			c.importingTokens[params.Token] = struct{}{}
		}
	case protocol.WorkDoneProgressKindEnd:
		_, importing := c.importingTokens[params.Token]
		delete(c.importingTokens, params.Token)
		finished = importing || isImportProgress("", value.Message)
	}
	if finished {
		select {
		case c.importDone <- struct{}{}:
		default:
		}
	}
}

type progressDetails struct {
	Kind    protocol.WorkDoneProgressKind
	Title   string
	Message string
}

func progressValue(value interface{}) (progressDetails, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return progressDetails{}, err
	}
	var details progressDetails
	if err := json.Unmarshal(data, &details); err != nil {
		return progressDetails{}, err
	}
	return details, nil
}

var importProgressPattern = regexp.MustCompile(`(?i)\b(?:import(?:ing)?|loading|building|indexing)\b`)

func isImportProgress(title, message string) bool {
	return importProgressPattern.MatchString(title + " " + message)
}

func (c *jdtlsClient) transition(state ActivationState, err error) {
	c.mu.Lock()
	c.state = state
	if state == Failed {
		c.activationErr = err
	} else {
		c.activationErr = nil
	}
	handler := c.options.onActivation
	c.mu.Unlock()
	if handler != nil {
		handler(state, err)
	}
}

func (c *jdtlsClient) closeAfterFailedActivation() {
	c.mu.Lock()
	generic := c.client
	c.client = nil
	c.mu.Unlock()
	if generic == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := generic.Close(ctx); err != nil {
		c.logger.Warn("close JDT-LS after activation failure", "error", err)
	}
}

func (c *jdtlsClient) ActivationState() ActivationState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

func (c *jdtlsClient) ActivationError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.activationErr
}

func (c *jdtlsClient) connectedClient() (Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, ErrJDTLSClientClosed
	}
	if c.client == nil {
		return nil, ErrNotConnected
	}
	return c.client, nil
}

func (c *jdtlsClient) DidOpen(ctx context.Context, document Document) error {
	generic, err := c.connectedClient()
	if err != nil {
		return err
	}
	return generic.DidOpen(ctx, document)
}

// Request transparently forwards one raw LSP request (remote.lsp.request).
func (c *jdtlsClient) Request(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	generic, err := c.connectedClient()
	if err != nil {
		return nil, err
	}
	return generic.Request(ctx, method, params)
}

func (c *jdtlsClient) DidChangeContent(ctx context.Context, documentURI protocol.DocumentURI, version int32, changes []ContentChange) error {
	generic, err := c.connectedClient()
	if err != nil {
		return err
	}
	return generic.DidChangeContent(ctx, documentURI, version, changes)
}

func (c *jdtlsClient) DidClose(ctx context.Context, documentURI protocol.DocumentURI) error {
	generic, err := c.connectedClient()
	if err != nil {
		return err
	}
	return generic.DidClose(ctx, documentURI)
}

func (c *jdtlsClient) Completion(ctx context.Context, documentURI protocol.DocumentURI, position protocol.Position) (protocol.CompletionList, error) {
	generic, err := c.connectedClient()
	if err != nil {
		return protocol.CompletionList{}, err
	}
	return generic.Completion(ctx, documentURI, position)
}

func (c *jdtlsClient) Definition(ctx context.Context, documentURI protocol.DocumentURI, position protocol.Position) ([]protocol.Location, error) {
	generic, err := c.connectedClient()
	if err != nil {
		return nil, err
	}
	return generic.Definition(ctx, documentURI, position)
}

func (c *jdtlsClient) WorkspaceSymbols(ctx context.Context, query string) ([]protocol.SymbolInformation, error) {
	generic, err := c.connectedClient()
	if err != nil {
		return nil, err
	}
	return generic.WorkspaceSymbols(ctx, query)
}

func (c *jdtlsClient) Diagnostics(documentURI protocol.DocumentURI) []protocol.Diagnostic {
	c.mu.Lock()
	generic := c.client
	c.mu.Unlock()
	if generic == nil {
		return nil
	}
	return generic.Diagnostics(documentURI)
}

func (c *jdtlsClient) Close(ctx context.Context) error {
	if ctx == nil {
		return errors.New("JDT-LS close context is nil")
	}
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		if c.activationCancel != nil {
			c.activationCancel()
		}
	}
	activationDone := c.activationDone
	c.mu.Unlock()
	if activationDone != nil {
		select {
		case <-activationDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	c.closeMu.Lock()
	defer c.closeMu.Unlock()
	select {
	case <-c.closeDone:
		return c.closeErr
	default:
	}
	c.mu.Lock()
	generic := c.client
	processCancel := c.processCancel
	c.client = nil
	c.processCancel = nil
	c.mu.Unlock()
	var err error
	if generic != nil {
		err = generic.Shutdown(ctx)
		err = errors.Join(err, generic.Close(ctx))
	}
	if processCancel != nil {
		processCancel()
	}
	c.closeErr = errors.Join(c.closeErr, err)
	close(c.closeDone)
	return c.closeErr
}

var _ JDTLSClient = (*jdtlsClient)(nil)
