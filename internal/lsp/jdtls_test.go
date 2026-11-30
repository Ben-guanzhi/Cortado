package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
)

type scriptedJDTLSServer struct {
	conn             jsonrpc2.Conn
	ctx              context.Context
	cancel           context.CancelFunc
	records          chan mockRecord
	process          *mockProcess
	onConfiguration  func(context.Context, jsonrpc2.Conn)
	initializeResult protocol.InitializeResult
}

func newScriptedJDTLSProcess(t *testing.T, onConfiguration func(context.Context, jsonrpc2.Conn)) (*mockProcess, *scriptedJDTLSServer) {
	t.Helper()
	clientSide, serverSide := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	server := &scriptedJDTLSServer{
		conn:            jsonrpc2.NewConn(jsonrpc2.NewStream(serverSide)),
		ctx:             ctx,
		cancel:          cancel,
		records:         make(chan mockRecord, 64),
		onConfiguration: onConfiguration,
	}
	process := &mockProcess{
		conn:   jsonrpc2.NewConn(jsonrpc2.NewStream(clientSide)),
		done:   make(chan struct{}),
		killed: make(chan struct{}),
	}
	server.process = process
	server.conn.Go(ctx, func(ctx context.Context, reply jsonrpc2.Replier, request jsonrpc2.Request) error {
		_ = server.handle(ctx, reply, request)
		return nil
	})
	t.Cleanup(func() {
		cancel()
		_ = process.conn.Close()
		_ = server.conn.Close()
	})
	return process, server
}

func (s *scriptedJDTLSServer) handle(ctx context.Context, reply jsonrpc2.Replier, request jsonrpc2.Request) error {
	s.records <- mockRecord{method: request.Method(), params: append(json.RawMessage(nil), request.Params()...)}
	switch request.Method() {
	case protocol.MethodInitialize:
		return reply(ctx, s.initializeResult, nil)
	case protocol.MethodWorkspaceDidChangeConfiguration:
		if s.onConfiguration != nil {
			s.onConfiguration(ctx, s.conn)
		}
		return reply(ctx, nil, nil)
	case protocol.MethodShutdown:
		return reply(ctx, nil, nil)
	case protocol.MethodExit:
		err := reply(ctx, nil, nil)
		s.process.exit()
		_ = s.conn.Close()
		return err
	default:
		return reply(ctx, nil, nil)
	}
}

type jdtlsFixture struct {
	home      string
	workspace string
	launcher  string
	springJar string
	config    JDTLSConfig
}

func newJDTLSFixture(t *testing.T) jdtlsFixture {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "jdtls")
	workspace := filepath.Join(root, "workspace")
	plugins := filepath.Join(home, "plugins")
	directories := []string{plugins, workspace}
	for _, configuration := range platformConfigurationNames() {
		directories = append(directories, filepath.Join(home, configuration))
	}
	for _, directory := range directories {
		if err := os.MkdirAll(directory, 0755); err != nil {
			t.Fatal(err)
		}
	}
	launcher := writeTestFile(t, filepath.Join(plugins, "org.eclipse.equinox.launcher_1.3.jar"), []byte("launcher"))
	jar := makeSpringJar(t, validSpringManifest())
	springJar := writeTestFile(t, filepath.Join(root, "spring-boot-language-server.jar"), jar)
	return jdtlsFixture{
		home: home, workspace: workspace, launcher: launcher, springJar: springJar,
		config: JDTLSConfig{
			JavaPath:          "mock-java",
			JDTLSHome:         home,
			Workspace:         workspace,
			SpringBootJar:     springJar,
			ImportTimeout:     500 * time.Millisecond,
			ActivationTimeout: 10 * time.Millisecond,
		},
	}
}

func successfulJavaRunner(calls *atomic.Int32) JavaRunner {
	return javaRunnerFunc(func(context.Context, string, ...string) ([]byte, []byte, error) {
		if calls != nil {
			calls.Add(1)
		}
		return nil, []byte("openjdk version \"21.0.4\"\n"), nil
	})
}

func sendImportProgress(ctx context.Context, conn jsonrpc2.Conn) {
	notifications := []interface{}{
		map[string]interface{}{"token": "jdtls-import", "value": protocol.WorkDoneProgressBegin{Kind: protocol.WorkDoneProgressKindBegin, Title: "Importing projects"}},
		map[string]interface{}{"token": "jdtls-import", "value": protocol.WorkDoneProgressReport{Kind: protocol.WorkDoneProgressKindReport, Message: "Indexing Java projects", Percentage: 50}},
		map[string]interface{}{"token": "jdtls-import", "value": protocol.WorkDoneProgressEnd{Kind: protocol.WorkDoneProgressKindEnd}},
	}
	for _, notification := range notifications {
		_ = conn.Notify(ctx, protocol.MethodProgress, notification)
	}
}

func TestRealJDTLSActivationAndNavigation(t *testing.T) {
	javaPath := strings.TrimSpace(os.Getenv("GIDE_TEST_JAVA"))
	archive := strings.TrimSpace(os.Getenv("GIDE_TEST_RUNTIME_ARCHIVE"))
	if javaPath == "" || archive == "" {
		t.Skip("set GIDE_TEST_JAVA and GIDE_TEST_RUNTIME_ARCHIVE to test real JDT-LS activation and navigation")
	}
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "pom.xml"), []byte(`<project><modelVersion>4.0.0</modelVersion><groupId>example</groupId><artifactId>demo</artifactId><version>0.0.1-SNAPSHOT</version></project>`), 0644); err != nil {
		t.Fatal(err)
	}
	sourcePath := filepath.Join(workspace, "Demo.java")
	if err := os.WriteFile(sourcePath, []byte("public class Demo {\n    public String greet() {\n        String message = \"Hello\";\n        return message;\n    }\n}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runtime := RuntimeResolver{HomeDir: t.TempDir(), ExecutableDir: t.TempDir(), ArchivePath: archive}
	client, err := NewJDTLSClient(JDTLSConfig{
		JavaPath: javaPath, Workspace: workspace, Runtime: runtime,
		ImportTimeout: 15 * time.Second, ActivationTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := client.Close(context.Background()); err != nil {
			t.Errorf("close JDT-LS: %v", err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	if err := client.Activate(ctx); err != nil {
		t.Fatal(err)
	}
	if client.ActivationState() != Ready {
		t.Fatalf("activation state = %v", client.ActivationState())
	}
	documentURI := protocol.DocumentURI(uri.File(sourcePath))
	if err := client.DidOpen(ctx, Document{URI: documentURI, LanguageID: "java", Version: 1, Text: "public class Demo {\n    public String greet() {\n        String mess = \"Hello\";\n        return mess;\n    }\n}\n"}); err != nil {
		t.Fatal(err)
	}
	completionDeadline := time.Now().Add(30 * time.Second)
	for {
		list, completionErr := client.Completion(ctx, documentURI, protocol.Position{Line: 2, Character: 18})
		if completionErr == nil && len(list.Items) > 0 {
			t.Logf("real JDT-LS returned %d completion candidates", len(list.Items))
			break
		}
		if time.Now().After(completionDeadline) {
			t.Fatalf("completion returned no candidates: error=%v", completionErr)
		}
		time.Sleep(200 * time.Millisecond)
	}
	definitionDeadline := time.Now().Add(15 * time.Second)
	for {
		locations, definitionErr := client.Definition(ctx, documentURI, protocol.Position{Line: 3, Character: 16})
		if definitionErr == nil && len(locations) > 0 && locations[0].URI == documentURI && locations[0].Range.Start.Line == 2 {
			t.Logf("real JDT-LS definition = %#v", locations[0])
			break
		}
		if time.Now().After(definitionDeadline) {
			t.Fatalf("definition did not resolve mess: locations=%v error=%v", locations, definitionErr)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err := client.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestJDTLSActivationCommandProgressAndIdempotence(t *testing.T) {
	fixture := newJDTLSFixture(t)
	process, server := newScriptedJDTLSProcess(t, sendImportProgress)
	commands := make(chan CommandConfig, 1)
	var javaCalls atomic.Int32
	states := make(chan ActivationState, 16)
	progress := make(chan protocol.ProgressParams, 16)
	client, err := NewJDTLSClient(fixture.config,
		WithJavaRunner(successfulJavaRunner(&javaCalls)),
		WithJDTLSProcessStarter(func(_ context.Context, command CommandConfig) (Process, error) {
			commands <- command
			return process, nil
		}),
		WithActivationHandler(func(state ActivationState, _ error) { states <- state }),
	)
	if err != nil {
		t.Fatal(err)
	}
	client.(*jdtlsClient).config.Progress = func(params protocol.ProgressParams) { progress <- params }
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.Activate(ctx); err != nil {
		t.Fatal(err)
	}
	if client.ActivationState() != Ready || client.ActivationError() != nil {
		t.Fatalf("state=%v error=%v", client.ActivationState(), client.ActivationError())
	}
	command := <-commands
	wantArgs := []string{
		"-Declipse.application=org.eclipse.jdt.ls.core.id1",
		"-Declipse.product=org.eclipse.jdt.ls.core.product1",
		"-Dosgi.bundles.defaultStartLevel=4",
		"-Xmx1G",
		"-Dspring-boot.ls.activation=true",
		"-jar", fixture.launcher,
		"-configuration", filepath.Join(fixture.home, platformConfigurationNames()[0]),
		"-data", fixture.workspace,
	}
	if command.Command != fixture.config.JavaPath || command.Dir != fixture.home || strings.Join(command.Args, "\n") != strings.Join(wantArgs, "\n") {
		t.Fatalf("command = %#v, want args %#v", command, wantArgs)
	}
	initializeRecord := waitForRecord(t, &mockServer{records: server.records}, protocol.MethodInitialize)
	var initialize protocol.InitializeParams
	if err := json.Unmarshal(initializeRecord.params, &initialize); err != nil {
		t.Fatal(err)
	}
	if initialize.RootURI != protocol.DocumentURI(uri.File(fixture.workspace)) {
		t.Fatalf("root URI = %q", initialize.RootURI)
	}
	capabilities := initialize.Capabilities
	if capabilities.Window == nil || !capabilities.Window.WorkDoneProgress || capabilities.Workspace == nil || capabilities.Workspace.DidChangeConfiguration == nil {
		t.Fatalf("initialize capabilities = %#v", capabilities)
	}
	if capabilities.TextDocument == nil || capabilities.TextDocument.Completion == nil || capabilities.TextDocument.Definition == nil || capabilities.TextDocument.PublishDiagnostics == nil {
		t.Fatalf("text document capabilities = %#v", capabilities.TextDocument)
	}
	waitForRecord(t, &mockServer{records: server.records}, protocol.MethodInitialized)
	waitForRecord(t, &mockServer{records: server.records}, protocol.MethodWorkspaceDidChangeConfiguration)
	for index := 0; index < 3; index++ {
		select {
		case <-progress:
		case <-time.After(time.Second):
			t.Fatalf("progress notifications = %d, want 3", index)
		}
	}
	wantStates := []ActivationState{CheckingJava, Starting, Importing, ActivatingSpring, Ready}
	for index, want := range wantStates {
		select {
		case got := <-states:
			if got != want {
				t.Fatalf("state %d = %v, want %v", index, got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing state %v", want)
		}
	}
	installed := filepath.Join(fixture.home, "plugins", springJarFilename)
	if err := validateSpringJar(installed); err != nil {
		t.Fatal(err)
	}
	if err := client.Activate(ctx); err != nil {
		t.Fatal(err)
	}
	if javaCalls.Load() != 1 || len(commands) != 0 {
		t.Fatalf("repeated activation restarted Java/LSP: java=%d commands=%d", javaCalls.Load(), len(commands))
	}
	if err := client.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := client.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if process.wasKilled.Load() {
		t.Fatal("graceful JDT-LS close killed the process")
	}
}

func TestJDTLSActivationContextDoesNotOwnReadyProcess(t *testing.T) {
	fixture := newJDTLSFixture(t)
	process, server := newScriptedJDTLSProcess(t, sendImportProgress)
	client, err := NewJDTLSClient(fixture.config,
		WithJavaRunner(successfulJavaRunner(nil)),
		WithJDTLSProcessStarter(func(context.Context, CommandConfig) (Process, error) { return process, nil }),
	)
	if err != nil {
		t.Fatal(err)
	}
	activationCtx, cancelActivation := context.WithCancel(context.Background())
	if err := client.Activate(activationCtx); err != nil {
		t.Fatal(err)
	}
	for len(server.records) > 0 {
		<-server.records
	}
	cancelActivation()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	generic := client.(*jdtlsClient).client
	if err := generic.DidChangeConfiguration(ctx, protocol.DidChangeConfigurationParams{Settings: map[string]interface{}{"java": map[string]interface{}{}}}); err != nil {
		t.Fatalf("ready process was canceled with its activation context: %v", err)
	}
	waitForRecord(t, &mockServer{records: server.records}, protocol.MethodWorkspaceDidChangeConfiguration)
	if err := client.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if process.wasKilled.Load() {
		t.Fatal("graceful close killed the process")
	}
}

func TestJDTLSWithoutProgressCompletesAfterTimeouts(t *testing.T) {
	fixture := newJDTLSFixture(t)
	fixture.config.ImportTimeout = 20 * time.Millisecond
	fixture.config.ActivationTimeout = 10 * time.Millisecond
	process, server := newScriptedJDTLSProcess(t, nil)
	client, err := NewJDTLSClient(fixture.config,
		WithJavaRunner(successfulJavaRunner(nil)),
		WithJDTLSProcessStarter(func(context.Context, CommandConfig) (Process, error) { return process, nil }),
	)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := client.Activate(ctx); err != nil {
		t.Fatal(err)
	}
	if client.ActivationState() != Ready {
		t.Fatalf("state = %v", client.ActivationState())
	}
	waitForRecord(t, &mockServer{records: server.records}, protocol.MethodWorkspaceDidChangeConfiguration)
	if err := client.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestJDTLSJavaFailureStateAndError(t *testing.T) {
	fixture := newJDTLSFixture(t)
	var started atomic.Bool
	failures := make(chan error, 1)
	client, err := NewJDTLSClient(fixture.config,
		WithJavaRunner(javaRunnerFunc(func(context.Context, string, ...string) ([]byte, []byte, error) {
			return []byte("stdout detail"), []byte("java version \"16.0.2\""), nil
		})),
		WithJDTLSProcessStarter(func(context.Context, CommandConfig) (Process, error) {
			started.Store(true)
			return nil, errors.New("should not start")
		}),
		WithActivationHandler(func(state ActivationState, err error) {
			if state == Failed {
				failures <- err
			}
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	err = client.Activate(context.Background())
	if err == nil || client.ActivationState() != Failed || client.ActivationError() == nil {
		t.Fatalf("activation = %v, state=%v, saved=%v", err, client.ActivationState(), client.ActivationError())
	}
	for _, wanted := range []string{"Java detection", fixture.config.JavaPath, "16.0.2", "stdout detail"} {
		if !strings.Contains(err.Error(), wanted) {
			t.Fatalf("error %q does not contain %q", err, wanted)
		}
	}
	if started.Load() {
		t.Fatal("process started after Java failure")
	}
	select {
	case notified := <-failures:
		if notified == nil || notified.Error() != err.Error() {
			t.Fatalf("failure notification = %v", notified)
		}
	case <-time.After(time.Second):
		t.Fatal("failed state was not notified")
	}
	if again := client.Activate(context.Background()); again == nil || again.Error() != err.Error() {
		t.Fatalf("repeated failed activation = %v", again)
	}
	if err := client.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestJDTLSStartFailureIncludesStageAndPaths(t *testing.T) {
	fixture := newJDTLSFixture(t)
	startErr := errors.New("mock spawn failure")
	client, err := NewJDTLSClient(fixture.config,
		WithJavaRunner(successfulJavaRunner(nil)),
		WithJDTLSProcessStarter(func(context.Context, CommandConfig) (Process, error) { return nil, startErr }),
	)
	if err != nil {
		t.Fatal(err)
	}
	err = client.Activate(context.Background())
	if !errors.Is(err, startErr) {
		t.Fatalf("error = %v", err)
	}
	for _, wanted := range []string{"starting stdio process", "version 21", fixture.home, fixture.workspace} {
		if !strings.Contains(err.Error(), wanted) {
			t.Fatalf("error %q does not contain %q", err, wanted)
		}
	}
	if client.ActivationState() != Failed {
		t.Fatalf("state = %v", client.ActivationState())
	}
}

func TestJDTLSCancellationIsNotFailureAndCloseWaits(t *testing.T) {
	fixture := newJDTLSFixture(t)
	entered := make(chan struct{})
	runner := javaRunnerFunc(func(ctx context.Context, _ string, _ ...string) ([]byte, []byte, error) {
		close(entered)
		<-ctx.Done()
		return nil, nil, ctx.Err()
	})
	client, err := NewJDTLSClient(fixture.config, WithJavaRunner(runner))
	if err != nil {
		t.Fatal(err)
	}
	activation := make(chan error, 1)
	go func() { activation <- client.Activate(context.Background()) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("Java check did not start")
	}
	waiterCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := client.Activate(waiterCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("concurrent waiter error = %v", err)
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), time.Second)
	defer closeCancel()
	if err := client.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-activation:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("activation error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not wait for activation exit")
	}
	if client.ActivationState() != NotChecked || client.ActivationError() != nil {
		t.Fatalf("cancellation state=%v error=%v", client.ActivationState(), client.ActivationError())
	}
	if err := client.Activate(context.Background()); !errors.Is(err, ErrJDTLSClientClosed) {
		t.Fatalf("activation after close = %v", err)
	}
}

func TestJDTLSCloseCancelsWorkspaceImport(t *testing.T) {
	fixture := newJDTLSFixture(t)
	fixture.config.ImportTimeout = time.Hour
	process, server := newScriptedJDTLSProcess(t, nil)
	client, err := NewJDTLSClient(fixture.config,
		WithJavaRunner(successfulJavaRunner(nil)),
		WithJDTLSProcessStarter(func(context.Context, CommandConfig) (Process, error) { return process, nil }),
	)
	if err != nil {
		t.Fatal(err)
	}
	activation := make(chan error, 1)
	go func() { activation <- client.Activate(context.Background()) }()
	waitForRecord(t, &mockServer{records: server.records}, protocol.MethodWorkspaceDidChangeConfiguration)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := client.Close(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-activation:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("activation error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("activation did not stop after close")
	}
	if !process.wasKilled.Load() {
		t.Fatal("cancelled activation left its process running")
	}
}

func TestJDTLSConcurrentCloseIsIdempotent(t *testing.T) {
	fixture := newJDTLSFixture(t)
	process, _ := newScriptedJDTLSProcess(t, sendImportProgress)
	client, err := NewJDTLSClient(fixture.config,
		WithJavaRunner(successfulJavaRunner(nil)),
		WithJDTLSProcessStarter(func(context.Context, CommandConfig) (Process, error) { return process, nil }),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Activate(context.Background()); err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	errorsCh := make(chan error, 8)
	for index := 0; index < 8; index++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			errorsCh <- client.Close(ctx)
		}()
	}
	workers.Wait()
	close(errorsCh)
	for err := range errorsCh {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestJDTLSCommandLauncherAndConfigSelection(t *testing.T) {
	fixture := newJDTLSFixture(t)
	secondLauncher := writeTestFile(t, filepath.Join(fixture.home, "plugins", "org.eclipse.equinox.launcher_1.4.jar"), []byte("launcher"))
	adapter, err := NewJDTLSClient(fixture.config)
	if err != nil {
		t.Fatal(err)
	}
	client := adapter.(*jdtlsClient)
	java := JavaInfo{Path: "java", Version: "17"}
	command, err := client.commandConfig(java)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(command.Args, " "), "-jar "+secondLauncher) {
		t.Fatalf("automatic launcher args = %#v", command.Args)
	}
	client.config.LauncherJar = "plugins/org.eclipse.equinox.launcher_1.3.jar"
	client.config.ConfigDir = "custom-config"
	if err := os.Mkdir(filepath.Join(fixture.home, "custom-config"), 0755); err != nil {
		t.Fatal(err)
	}
	client.config.MaxHeap = "512m"
	command, err = client.commandConfig(java)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(command.Args, " ")
	for _, wanted := range []string{"-Xmx512m", "-jar " + fixture.launcher, "-configuration " + filepath.Join(fixture.home, "custom-config")} {
		if !strings.Contains(args, wanted) {
			t.Fatalf("args %q do not contain %q", args, wanted)
		}
	}
}

func TestJDTLSCommandRejectsMissingLauncherAndConfig(t *testing.T) {
	fixture := newJDTLSFixture(t)
	adapter, err := NewJDTLSClient(fixture.config)
	if err != nil {
		t.Fatal(err)
	}
	client := adapter.(*jdtlsClient)
	java := JavaInfo{Path: "java", Version: "17"}
	client.config.LauncherJar = "plugins/missing.jar"
	if _, err := client.commandConfig(java); err == nil || !strings.Contains(err.Error(), "launcher") {
		t.Fatalf("missing launcher error = %v", err)
	}
	client.config.LauncherJar = fixture.launcher
	client.config.ConfigDir = "missing-config"
	if _, err := client.commandConfig(java); err == nil || !strings.Contains(err.Error(), "configuration") {
		t.Fatalf("missing config error = %v", err)
	}
	client.config.ConfigDir = ""
	client.config.MaxHeap = "-Xmx2G"
	if _, err := client.commandConfig(java); err == nil || !strings.Contains(err.Error(), "MaxHeap") {
		t.Fatalf("invalid heap error = %v", err)
	}
}

func TestJDTLSMissingSpringConfigurationFailsExplicitly(t *testing.T) {
	fixture := newJDTLSFixture(t)
	fixture.config.SpringBootJar = ""
	client, err := NewJDTLSClient(fixture.config, WithJavaRunner(successfulJavaRunner(nil)))
	if client != nil {
		client.Close(context.Background())
	}
	if !errors.Is(err, ErrSpringBootNotConfigured) {
		t.Fatalf("constructor error = %v", err)
	}
}

func TestImportProgressRecognition(t *testing.T) {
	for _, text := range []string{"Importing projects", "LOADING Java projects", "Building workspace", "Indexing files"} {
		if !isImportProgress(text, "") {
			t.Fatalf("%q was not recognized", text)
		}
	}
	if isImportProgress("Downloading Maven dependencies", "Connecting to repository") {
		t.Fatal("unrelated progress was recognized as import")
	}
	fixture := newJDTLSFixture(t)
	adapter, err := NewJDTLSClient(fixture.config)
	if err != nil {
		t.Fatal(err)
	}
	client := adapter.(*jdtlsClient)
	generation := client.resetProgress()
	token := protocol.NewProgressToken("report-only")
	client.handleProgress(generation, protocol.ProgressParams{Token: *token, Value: protocol.WorkDoneProgressReport{
		Kind: protocol.WorkDoneProgressKindReport, Message: "Indexing project",
	}})
	client.handleProgress(generation, protocol.ProgressParams{Token: *token, Value: protocol.WorkDoneProgressEnd{Kind: protocol.WorkDoneProgressKindEnd}})
	select {
	case <-client.importDone:
	default:
		t.Fatal("report-only import progress did not complete")
	}

	generation = client.resetProgress()
	other := protocol.NewProgressToken("other")
	client.handleProgress(generation, protocol.ProgressParams{Token: *other, Value: protocol.WorkDoneProgressEnd{Kind: protocol.WorkDoneProgressKindEnd, Message: "Done"}})
	select {
	case <-client.importDone:
		t.Fatal("unrelated progress completed the import wait")
	default:
	}
}

func TestGenericClientProgressAndDidChangeConfiguration(t *testing.T) {
	process, server := newMockProcess(t, nil)
	progress := make(chan protocol.ProgressParams, 1)
	client := NewClient(
		WithProcessStarter(func(context.Context, CommandConfig) (Process, error) { return process, nil }),
		WithProgressHandler(func(params protocol.ProgressParams) { progress <- params }),
	)
	defer client.Close(context.Background())
	if err := client.Start(context.Background(), CommandConfig{Command: "mock"}); err != nil {
		t.Fatal(err)
	}
	wireParams := map[string]interface{}{
		"token": float64(7),
		"value": protocol.WorkDoneProgressBegin{Kind: protocol.WorkDoneProgressKindBegin, Title: "Importing projects"},
	}
	if err := server.conn.Notify(context.Background(), protocol.MethodProgress, wireParams); err != nil {
		t.Fatal(err)
	}
	select {
	case received := <-progress:
		if received.Token.String() != "7" {
			t.Fatalf("progress token = %v", received.Token)
		}
	case <-time.After(time.Second):
		t.Fatal("generic client did not dispatch progress")
	}
	if err := client.DidChangeConfiguration(context.Background(), protocol.DidChangeConfigurationParams{Settings: map[string]string{"java": "{}"}}); err != nil {
		t.Fatal(err)
	}
	waitForRecord(t, server, protocol.MethodWorkspaceDidChangeConfiguration)
}

func TestRouterDelegatesDidChangeConfiguration(t *testing.T) {
	firstProcess, firstServer := newMockProcess(t, nil)
	secondProcess, secondServer := newMockProcess(t, nil)
	first := NewClient(WithProcessStarter(func(context.Context, CommandConfig) (Process, error) { return firstProcess, nil }))
	second := NewClient(WithProcessStarter(func(context.Context, CommandConfig) (Process, error) { return secondProcess, nil }))
	router, err := NewRouter(
		RouteConfig{Extensions: []string{"java"}, Client: first, Command: CommandConfig{Command: "mock"}},
		RouteConfig{Extensions: []string{"yml"}, Client: second, Command: CommandConfig{Command: "mock"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer router.Close(context.Background())
	if err := router.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := router.DidChangeConfiguration(context.Background(), protocol.DidChangeConfigurationParams{Settings: map[string]string{"java": "{}"}}); err != nil {
		t.Fatal(err)
	}
	waitForRecord(t, firstServer, protocol.MethodWorkspaceDidChangeConfiguration)
	waitForRecord(t, secondServer, protocol.MethodWorkspaceDidChangeConfiguration)
}
