package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"go.lsp.dev/protocol"

	"gide/internal/build"
	"gide/internal/event"
	"gide/internal/spring"
	"gide/internal/ui/console"
	editorui "gide/internal/ui/editor"
	"gide/internal/ui/filetree"
	"gide/internal/ui/modal"
	"gide/internal/ui/statusbar"
	"gide/internal/ui/theme"
)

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

type IDE struct {
	runMu        sync.Mutex
	started      bool
	projectName  string
	application  *tview.Application
	terminal     *terminal
	router       *KeyRouter
	inputCtx     context.Context
	actionsDone  chan struct{}
	pages        *tview.Pages
	presenter    *modal.Presenter
	body         *tview.Flex
	fileTree     tview.Primitive
	editor       tview.Primitive
	activeEditor *editorui.Component
	spacer       *tview.Box
	title        *tview.TextView
	status       statusbar.StatusBar
	statusState  statusbar.Status
	treeVisible  bool

	languageServer     LanguageServer
	fileSource         FileSource
	remoteSession      RemoteSession
	pluginCommands     PluginCommands
	files              editorui.FileAccess
	workers            sync.WaitGroup
	cancel             context.CancelFunc
	editorDiagnostics  []editorui.Diagnostic
	buildDiagnostics   map[string][]editorui.Diagnostic
	serverDiagnostics  []protocol.Diagnostic
	serverDocumentPath string
	documentRevision   uint64
	serverRevision     uint64
	documents          documentSync
	navigationRevision uint64

	gitOptions   gitOptions
	gitBusy      bool
	fileTreeView filetree.FileTree
	bottomPanel  tview.Primitive
	history      *tview.Table
	graph        *tview.TextView

	initializerOptions initializerOptions
	settingsOptions    settingsOptions
	colors             theme.Theme
	buildOptions       buildOptions
	buildBusy          bool
	buildCancel        context.CancelFunc
	buildStatus        build.BuildStatus
	buildConsole       console.Console
	initialFile        string // file opened right after startup (gide -)
	runOptions         runOptions
	runConfigSource    string // project root when .gide/run.json is active
	runConsole         console.Console
	runStarting        bool
	runConfigs         []spring.RunConfig
	mainClasses        []spring.MainClass

	projectRoot string
}

func New(projectName string, bus *event.Bus, options ...Option) App {
	application := tview.NewApplication()
	ide := newIDE(projectName, bus, application, options...)
	application.SetRoot(ide.pages, true).SetFocus(ide.fileTree)
	application.SetInputCapture(ide.routeInput)
	return ide
}

func newIDE(projectName string, bus *event.Bus, application *tview.Application, options ...Option) *IDE {
	tree := filetree.New(projectName)
	ide := &IDE{
		projectName:  projectName,
		application:  application,
		router:       NewKeyRouter(bus),
		inputCtx:     context.Background(),
		actionsDone:  make(chan struct{}),
		pages:        tview.NewPages(),
		body:         tview.NewFlex().SetDirection(tview.FlexColumn),
		fileTree:     tree.Primitive(),
		fileTreeView: tree,
		history:      tview.NewTable().SetSelectable(true, false).SetFixed(1, 0),
		graph:        tview.NewTextView(),
		spacer:       tview.NewBox(),
		treeVisible:  true,
		statusState: statusbar.Status{
			Branch:   "-",
			Modified: 0,
			Line:     1,
			Column:   1,
			LSP:      "Not connected",
			Build:    "Idle",
			Run:      "STOPPED",
		},
	}
	for _, option := range options {
		option(ide)
	}
	ide.colors = theme.Default()
	if err := ide.router.SetBindings(ide.settingsOptions.config.Keymap); err != nil {
		ide.statusState.Notice = fmt.Sprintf("Invalid keymap, using defaults: %v", err)
	}
	colors, err := theme.Resolve(ide.settingsOptions.config.Theme, ide.settingsOptions.config.ThemeColors)
	if err == nil {
		ide.colors = colors
	} else {
		ide.statusState.Notice = fmt.Sprintf("Invalid theme, using Dark: %v", err)
	}
	if ide.settingsOptions.err != nil {
		ide.statusState.Notice = fmt.Sprintf("Configuration defaults loaded: %v", ide.settingsOptions.err)
	}
	if ide.languageServer != nil {
		ide.documents.server = ide.languageServer
		ide.statusState.LSP = activationLabel(ide.languageServer.ActivationState())
	} else {
		ide.statusState.LSP = "Java off"
	}
	ide.setEditor(ide.newEditor())
	ide.status = statusbar.New()
	ide.runConsole = console.New(console.DefaultCapacity)
	ide.buildConsole = console.New(console.DefaultCapacity)
	ide.buildDiagnostics = make(map[string][]editorui.Diagnostic)
	ide.buildConsole.Primitive().(*tview.TextView).SetBorder(true).SetTitle(" BUILD IDLE ")
	consoleText := ide.runConsole.Primitive().(*tview.TextView)
	consoleText.SetBorder(true)
	ide.bottomPanel = consoleText
	ide.title = tview.NewTextView().
		SetDynamicColors(false).
		SetText(ide.windowTitle("Welcome", false))
	ide.title.SetTextColor(theme.Default().Colors[theme.Foreground])
	ide.title.SetBackgroundColor(theme.Default().Colors[theme.Background])
	ide.rebuildBody()
	ide.status.SetStatus(ide.statusState)

	root := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(ide.title, 1, 0, false).
		AddItem(ide.body, 0, 1, ide.treeVisible).
		AddItem(ide.bottomPanel, 6, 0, false).
		AddItem(ide.status.Primitive(), 1, 0, false)
	ide.pages.AddPage("main", root, true, true)
	ide.presenter = modal.NewPresenter(application, ide.pages)
	ide.terminal = newTerminal(application)
	ide.applyTheme(ide.colors)
	return ide
}

func (a *IDE) Run(ctx context.Context) error {
	a.runMu.Lock()
	if a.started {
		a.runMu.Unlock()
		return errUIAlreadyStarted
	}
	a.started = true
	a.runMu.Unlock()
	if a.router.bus == nil {
		return errActionBusNotConfigured
	}
	subscription, err := a.router.bus.Subscribe(ctx, event.ActionRequested)
	if err != nil {
		return err
	}
	actionCtx, cancel := context.WithCancel(ctx)
	a.inputCtx = actionCtx
	a.runMu.Lock()
	a.cancel = cancel
	a.runMu.Unlock()
	defer func() {
		cancel()
		subscription.Unsubscribe()
		<-a.actionsDone
		a.workers.Wait()
		_ = a.activeEditor.Close(context.Background())
	}()
	go a.consumeActions(actionCtx, subscription)
	a.startThemeEvents()
	a.startBuildEvents()
	a.startRunEvents()
	if moduleEnabled(a.settingsOptions.config.Modules, "git") {
		a.startGit()
	}
	if a.languageServer != nil && moduleEnabled(a.settingsOptions.config.Modules, "jdtls") {
		a.applyLSPState(a.languageServer.ActivationState())
		a.workers.Add(2)
		go func() {
			defer a.workers.Done()
			a.activateLanguageServer(actionCtx)
		}()
		go func() {
			defer a.workers.Done()
			a.pollLanguageServer(actionCtx)
		}()
	}
	if a.settingsOptions.store != nil && !a.settingsOptions.config.FirstRunComplete {
		a.workers.Add(1)
		go func() {
			defer a.workers.Done()
			a.showSetup()
		}()
	}
	if a.initialFile != "" {
		a.workers.Add(1)
		go func() {
			defer a.workers.Done()
			a.openInitialFile()
		}()
	}
	return a.terminal.Run(ctx)
}

// openInitialFile opens the file requested on the command line once the UI
// loop is running.
func (a *IDE) openInitialFile() {
	path := a.initialFile
	err := a.terminal.queueUpdate(a.inputCtx, func() {
		described, statErr := os.Stat(path)
		if statErr != nil || !described.Mode().IsRegular() {
			a.setNotice(fmt.Errorf("initial file is unavailable: %s", path))
			return
		}
		if err := a.activeEditor.Open(a.inputCtx, path); err != nil {
			a.setNotice(fmt.Errorf("open initial file: %w", err))
			return
		}
		a.application.SetFocus(a.editor)
	})
	if err != nil && a.inputCtx.Err() == nil {
		a.setNotice(err)
	}
}

// moduleEnabled reports whether a module switch is on; unknown modules
// default to enabled (fail-open) so configuration problems never break
// the IDE.
func moduleEnabled(modules map[string]bool, name string) bool {
	if modules == nil {
		return true
	}
	enabled, ok := modules[name]
	return !ok || enabled
}

// showSetup presents the first-run preferences modal.
func (a *IDE) showSetup() {
	selections := modal.SetupSelections{
		Theme:    a.settingsOptions.config.Theme,
		Language: a.settingsOptions.config.Language,
		Modules:  a.settingsOptions.config.Modules,
	}
	err := a.terminal.queueUpdate(a.inputCtx, func() {
		primitive, modalErr := modal.Setup(a.inputCtx, selections, func(result modal.SetupSelections, callbackErr error) {
			a.presenter.Close()
			if callbackErr != nil {
				if !errors.Is(callbackErr, context.Canceled) {
					a.setNotice(callbackErr)
				}
				return
			}
			a.applySetup(result)
		})
		if modalErr != nil {
			a.setNotice(modalErr)
			return
		}
		if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
			a.setNotice(err)
		}
	})
	if err != nil && a.inputCtx.Err() == nil {
		a.setNotice(err)
	}
}

func (a *IDE) Close(ctx context.Context) error {
	a.runMu.Lock()
	cancel := a.cancel
	a.runMu.Unlock()
	if cancel != nil {
		cancel()
	}
	closeErr := a.activeEditor.Close(ctx)
	terminalErr := a.terminal.Close(ctx)
	if closeErr != nil {
		return closeErr
	}
	return terminalErr
}

func (a *IDE) routeInput(key *tcell.EventKey) *tcell.EventKey {
	if key.Key() == tcell.KeyCtrlC {
		if a.runActive() || a.buildBusy {
			routed, err := a.router.Route(a.inputCtx, key)
			if err != nil {
				a.statusState.Notice = err.Error()
				a.status.SetStatus(a.statusState)
			}
			return routed
		}
		go func() { _ = a.terminal.Close(context.Background()) }()
		return nil
	}
	if a.presenter.IsActive() {
		return key
	}
	routed, err := a.router.Route(a.inputCtx, key)
	if err != nil {
		a.statusState.Notice = err.Error()
		a.status.SetStatus(a.statusState)
	}
	return routed
}

func (a *IDE) consumeActions(ctx context.Context, subscription *event.Subscription) {
	defer close(a.actionsDone)
	for {
		if a.remoteSession == nil {
			// Local sessions: one select arm is enough.
			select {
			case <-ctx.Done():
				return
			case notification, ok := <-subscription.Events:
				if !ok {
					return
				}
				a.dispatchAction(ctx, notification)
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-a.remoteSession.Disconnected():
			if err := a.terminal.queueUpdate(ctx, func() {
				a.setNotice(errors.New("remote server disconnected — Ctrl+Shift+R reconnects"))
			}); err != nil {
				return
			}
		case notification, ok := <-subscription.Events:
			if !ok {
				return
			}
			a.dispatchAction(ctx, notification)
		}
	}
}

// dispatchAction routes one action notification on the UI thread.
func (a *IDE) dispatchAction(ctx context.Context, notification event.Event) {
	action, ok := notification.Payload.(Action)
	if !ok {
		return
	}
	if err := a.terminal.queueUpdate(ctx, func() {
		a.handleAction(action)
	}); err != nil {
		return
	}
}

// reconnectRemoteServer re-spawns the gide-server child behind the same
// adapters (P3-3). On local projects the action is a no-op.
func (a *IDE) reconnectRemoteServer() {
	if a.remoteSession == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), remoteReconnectTimeout)
		defer cancel()
		if err := a.remoteSession.Reconnect(ctx); err != nil {
			a.setNotice(fmt.Errorf("reconnect remote server: %w", err))
			return
		}
		a.refreshRemoteState(ctx)
	}()
}

// refreshRemoteState pulls UI state that went stale across a disconnect
// (P3-3): git status polls fail with ErrSessionDisconnected while the
// session is down, so the status bar and tree markers must be pulled
// proactively after a successful reconnect. It runs on the reconnect
// goroutine; refreshGit publishes GitStatusChanged (applied on the UI
// thread by consumeGitEvents), so only the notice clear is queued here.
func (a *IDE) refreshRemoteState(ctx context.Context) {
	a.refreshGit(ctx)
	if err := a.terminal.queueUpdate(ctx, func() { a.setNotice(nil) }); err != nil {
		return
	}
}

func (a *IDE) handleAction(action Action) {
	switch action {
	case ToggleTree:
		a.treeVisible = !a.treeVisible
		a.rebuildBody()
		a.application.SetFocus(a.currentFocus())
	case Save:
		a.setNotice(a.activeEditor.Save(a.inputCtx))
	case Close:
		a.requestClose()
	case SearchReplace:
		a.showSearchReplace()
	case GotoDefinition:
		a.requestDefinition()
	case Completion:
		a.requestCompletion()
	case Push, Pull:
		a.runRemote(action.String())
	case Commit:
		a.showCommit()
	case SwitchBranch:
		a.showBranches()
	case History:
		a.showHistory()
	case StageResolved:
		a.stageResolved()
	case Build:
		a.startBuild(false)
	case ResolveDependencies:
		a.startBuild(true)
	case Run:
		a.showRun()
	case Stop:
		if a.buildBusy {
			a.stopBuild()
		} else {
			a.stopRun()
		}
	case ClearConsole:
		a.clearRunConsole()
	case NewProject:
		a.showNewProject()
	case CycleTheme:
		a.cycleTheme()
	case RecentProjects:
		a.showRecentProjects()
	case SearchEverywhere:
		a.showSearchEverywhere()
	case StashPush:
		a.showStashPush()
	case StashList:
		a.showStashList()
	case HistoryGraph:
		a.showCommitGraph()
	case Worktrees:
		a.showWorktrees()
	case ReconnectRemote:
		a.reconnectRemoteServer()
	default:
		a.setNotice(errors.New("unknown action"))
	}
}

func (a *IDE) rebuildBody() {
	a.body.Clear()
	if a.treeVisible {
		a.body.AddItem(a.fileTree, 0, 5, true)
		a.body.AddItem(a.editor, 0, 13, false)
		a.body.AddItem(a.spacer, 0, 2, false)
		return
	}
	a.body.AddItem(a.editor, 0, 1, true)
}

func (a *IDE) currentFocus() tview.Primitive {
	if a.treeVisible {
		return a.fileTree
	}
	return a.editor
}

func (a *IDE) newEditor() *editorui.Component {
	options := []editorui.Option{
		editorui.WithBus(a.router.bus),
		editorui.WithUpdater(func(update func()) error {
			return a.terminal.queueUpdate(context.Background(), update)
		}),
	}
	if a.files != nil {
		options = append(options, editorui.WithFileAccess(a.files))
	}
	component := editorui.New(options...)
	component.SetPlaceholder(fmt.Sprintf("Welcome to %s\n\nCtrl+S  Save\nCtrl+F  Search and replace\nCtrl+W  Close\nCtrl+G  Git commit\nCtrl+P  Push / Ctrl+Shift+P  Pull\nCtrl+Shift+B  Switch branch\nCtrl+H  Git history\nCtrl+F9  Build / Ctrl+Shift+F9  Resolve dependencies\nCtrl+R  Run / Ctrl+C  Stop\nCtrl+L  Clear console\nCtrl+N  New Spring Boot project\nF10  Cycle theme\nCtrl+O  Recent projects\nCtrl+E  Search everywhere", a.projectName))
	component.SetChangedHandler(func(dirty bool) {
		a.syncDocument(component)
		a.invalidateDocumentDiagnostics(component.Path())
		if dirty {
			delete(a.buildDiagnostics, filepath.Clean(component.Path()))
		}
		component.SetDiagnostics(nil)
		if dirty {
			a.statusState.Modified = 1
		} else {
			a.statusState.Modified = 0
		}
		a.status.SetStatus(a.statusState)
	})
	component.SetOpenedHandler(func(path string) {
		a.syncDocument(component)
		a.resetDocumentDiagnostics()
		a.refreshEditorDiagnostics(path)
	})
	component.SetTitleHandler(func(path string, dirty bool) {
		name := "Welcome"
		if path != "" {
			name = filepath.Base(path)
		}
		a.title.SetText(a.windowTitle(name, dirty))
	})
	component.SetCursorHandler(func(position editorui.Position) {
		a.statusState.Line = position.Line
		a.statusState.Column = position.Column
		a.status.SetStatus(a.statusState)
	})
	component.SetDiagnosticHandler(func(message string) {
		a.statusState.Notice = message
		a.status.SetStatus(a.statusState)
	})
	component.SetErrorHandler(func(err error) { a.setNotice(err) })
	return component
}

func (a *IDE) setEditor(component *editorui.Component) {
	a.activeEditor = component
	a.editor = component.Primitive()
	a.resetDocumentDiagnostics()
}

func (a *IDE) resetDocumentDiagnostics() {
	a.documentRevision++
	a.editorDiagnostics = nil
	a.serverDiagnostics = nil
	a.serverDocumentPath = ""
	a.serverRevision = 0
}

func (a *IDE) invalidateDocumentDiagnostics(path string) {
	a.documentRevision++
	a.editorDiagnostics = nil
	if path != a.serverDocumentPath {
		a.serverDiagnostics = nil
		a.serverDocumentPath = ""
	}
	a.serverRevision = a.documentRevision
}

func (a *IDE) windowTitle(name string, dirty bool) string {
	if dirty {
		name += " *"
	}
	return fmt.Sprintf(" GoIDE | %s | %s ", a.projectName, name)
}

func (a *IDE) setNotice(err error) {
	a.statusState.Notice = ""
	if err != nil {
		a.statusState.Notice = err.Error()
	}
	a.status.SetStatus(a.statusState)
}

func (a *IDE) requestClose() {
	if !a.activeEditor.IsDirty() {
		a.closeEditor()
		return
	}
	primitive, err := modal.Choice(a.inputCtx, "Unsaved changes", "Save changes before closing?", []string{"Save", "Discard", "Cancel"}, func(choice int) {
		a.presenter.Close()
		switch choice {
		case 0:
			if err := a.activeEditor.Save(a.inputCtx); err != nil {
				a.setNotice(err)
				return
			}
			a.closeEditor()
		case 1:
			a.closeEditor()
		}
	})
	if err != nil {
		a.setNotice(err)
		return
	}
	if err := a.presenter.Show(a.inputCtx, primitive); err != nil {
		a.setNotice(err)
	}
}

func (a *IDE) closeEditor() {
	a.presenter.Close()
	a.syncDocument(nil)
	a.navigationRevision++
	a.activeEditor.Close(context.Background())
	a.setEditor(a.newEditor())
	a.statusState.Line = 1
	a.statusState.Column = 1
	a.statusState.Modified = 0
	a.statusState.Notice = ""
	a.status.SetStatus(a.statusState)
	a.title.SetText(a.windowTitle("Welcome", false))
	a.rebuildBody()
	a.application.SetFocus(a.editor)
}

func (a *IDE) showSearchReplace() {
	primitive, err := modal.SearchReplace(a.inputCtx, "Search and replace", modal.SearchCallbacks{
		FindNext: func(query string, caseSensitive bool) bool {
			return a.activeEditor.Find(query, caseSensitive)
		},
		Replace: func(query, replacement string, caseSensitive bool) bool {
			return a.activeEditor.ReplaceCurrent(query, replacement, caseSensitive)
		},
		ReplaceAll: func(query, replacement string, caseSensitive bool) int {
			return a.activeEditor.ReplaceAll(query, replacement, caseSensitive)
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

var _ App = (*IDE)(nil)
