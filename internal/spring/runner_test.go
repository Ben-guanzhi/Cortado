package spring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDiscoverMainClassesFallsBackToSources(t *testing.T) {
	path := t.TempDir()
	writeJavaSource(t, path, "com/example/App.java", "package com.example;\n@SpringBootApplication\npublic class App {}\n")
	writeJavaSource(t, path, "com/example/Admin.java", "package com.example;\n@SpringBootApplication(exclude = Demo.class) public final class Admin {}\n")
	writeJavaSource(t, path, "com/example/Other.java", "package com.example;\npublic class Other {}\n")
	classes, err := DiscoverMainClasses(context.Background(), path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(classes) != 2 || classes[0].QualifiedName != "com.example.Admin" || classes[1].QualifiedName != "com.example.App" {
		t.Fatalf("classes = %#v", classes)
	}
}

func TestDiscoverMainClassesPrefersWorkspaceSymbols(t *testing.T) {
	source := &workspaceSymbolSource{symbols: []WorkspaceSymbol{{Name: "com.example.App", Path: "/src/App.java", Kind: 5}}, err: errors.New("symbols unavailable")}
	classes, err := DiscoverMainClasses(context.Background(), t.TempDir(), source)
	if err != nil || len(classes) != 0 || source.query != "@SpringBootApplication" {
		t.Fatalf("fallback classes = %#v, query = %q, error = %v", classes, source.query, err)
	}
	source.err = nil
	classes, err = DiscoverMainClasses(context.Background(), t.TempDir(), source)
	if err != nil || len(classes) != 1 || classes[0].QualifiedName != "com.example.App" {
		t.Fatalf("workspace classes = %#v, %v", classes, err)
	}
}

func TestDiscoverMainClassesHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := DiscoverMainClasses(ctx, t.TempDir(), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("DiscoverMainClasses() error = %v", err)
	}
}

func TestJSONConfigStoreRoundTripAndValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cortado", "run-configs.json")
	store := NewJSONConfigStore(path)
	configs, err := store.Load(context.Background())
	if err != nil || len(configs) != 0 {
		t.Fatalf("initial load = %#v, %v", configs, err)
	}
	want := []RunConfig{{Name: "Local", MainClass: "com.example.App", Profiles: []string{"dev", " local "}, JVMArguments: []string{"-Xmx512m"}, Environment: map[string]string{"SERVER_PORT": "8080"}}}
	if err := store.Save(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	configs, err = store.Load(context.Background())
	if err != nil || len(configs) != 1 || configs[0].MainClass != want[0].MainClass || len(configs[0].Profiles) != 2 || configs[0].Environment["SERVER_PORT"] != "8080" {
		t.Fatalf("round trip = %#v, %v", configs, err)
	}
	if err := store.Save(context.Background(), []RunConfig{{Name: " "}}); err == nil {
		t.Fatal("invalid configuration was saved")
	}
}

func writeJavaSource(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, "src", "main", "java", filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

type workspaceSymbolSource struct {
	symbols []WorkspaceSymbol
	query   string
	err     error
}

func (s *workspaceSymbolSource) WorkspaceSymbols(_ context.Context, query string) ([]WorkspaceSymbol, error) {
	s.query = query
	return s.symbols, s.err
}

func TestSpringBootMavenRunIntegration(t *testing.T) {
	maven := strings.TrimSpace(os.Getenv("GIDE_TEST_SPRING_MAVEN"))
	if maven == "" {
		t.Skip("set GIDE_TEST_SPRING_MAVEN to run a real Spring Boot application")
	}
	t.Setenv("PATH", filepath.Dir(maven)+string(os.PathListSeparator)+os.Getenv("PATH"))
	repository := strings.TrimSpace(os.Getenv("GIDE_TEST_MAVEN_REPO"))
	if repository != "" {
		t.Setenv("MAVEN_OPTS", strings.TrimSpace(os.Getenv("MAVEN_OPTS"))+" -Dmaven.repo.local="+repository)
	}
	project := t.TempDir()
	pom := `<project xmlns="http://maven.apache.org/POM/4.0.0">
  <modelVersion>4.0.0</modelVersion>
  <parent><groupId>org.springframework.boot</groupId><artifactId>spring-boot-starter-parent</artifactId><version>3.5.0</version><relativePath/></parent>
  <groupId>com.example</groupId><artifactId>spring-run-smoke</artifactId><version>1.0.0</version>
  <properties><java.version>17</java.version></properties>
  <dependencies><dependency><groupId>org.springframework.boot</groupId><artifactId>spring-boot-starter-web</artifactId></dependency></dependencies>
  <build><plugins><plugin><groupId>org.springframework.boot</groupId><artifactId>spring-boot-maven-plugin</artifactId></plugin></plugins></build>
</project>`
	if err := os.WriteFile(filepath.Join(project, "pom.xml"), []byte(pom), 0o644); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(project, "src", "main", "java", "com", "example", "App.java")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	java := "package com.example;\nimport org.springframework.boot.SpringApplication;\nimport org.springframework.boot.autoconfigure.SpringBootApplication;\n@SpringBootApplication\npublic class App { public static void main(String[] args) { SpringApplication.run(App.class, args); } }\n"
	if err := os.WriteFile(source, []byte(java), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var activeResult chan error
	defer func() {
		cancel()
		if activeResult != nil {
			select {
			case <-activeResult:
			case <-time.After(60 * time.Second):
			}
		}
	}()
	classes, err := DiscoverMainClasses(context.Background(), project, nil)
	if err != nil || len(classes) != 1 || classes[0].QualifiedName != "com.example.App" {
		t.Fatalf("main classes = %#v, %v", classes, err)
	}
	runner, err := NewRunner(project, func(string) {}, func(RunState) {})
	if err != nil {
		t.Fatal(err)
	}
	process := runner.(*processRunner)
	config := RunConfig{Name: "Integration", MainClass: classes[0].QualifiedName, Environment: map[string]string{"SERVER_PORT": "0"}}
	for attempt := 1; attempt <= 2; attempt++ {
		lines := make(chan string, 4096)
		process.output = func(line string) { lines <- line }
		result := make(chan error, 1)
		activeResult = result
		go func() { result <- runner.Run(ctx, config) }()
		waitForSpringLine(t, lines, result, &activeResult, "Started App")
		process.mu.Lock()
		var pid int
		if process.cmd != nil && process.cmd.Process != nil {
			pid = process.cmd.Process.Pid
		}
		process.mu.Unlock()
		if pid == 0 {
			t.Fatal("Spring Boot Maven process PID is unavailable")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		err := runner.Stop(ctx)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-result:
			activeResult = nil
			if err != nil {
				t.Fatalf("run %d: %v", attempt, err)
			}
		case <-time.After(60 * time.Second):
			t.Fatalf("run %d did not stop", attempt)
		}
		if runner.State() != Stopped {
			t.Fatalf("run %d state = %v", attempt, runner.State())
		}
		assertProcessGone(t, pid)
	}
}

func waitForSpringLine(t *testing.T, lines <-chan string, result <-chan error, activeResult *chan error, want string) {
	t.Helper()
	timer := time.NewTimer(180 * time.Second)
	defer timer.Stop()
	var captured []string
	drain := func() string {
		for {
			select {
			case line := <-lines:
				captured = append(captured, line)
			default:
				return strings.Join(captured, "\n")
			}
		}
	}
	for {
		select {
		case line := <-lines:
			captured = append(captured, line)
			if strings.Contains(line, want) {
				t.Logf("Spring Boot output: %s", line)
				return
			}
		case err := <-result:
			*activeResult = nil
			t.Fatalf("Spring Boot process exited before %q: %v\n%s", want, err, drain())
		case <-timer.C:
			t.Fatalf("timed out waiting for Spring Boot output %q\n%s", want, drain())
		}
	}
}

func TestRunnerPassesConfigurationAndEnvironment(t *testing.T) {
	t.Setenv("CORTADO_RUNNER_HELPER_MODE", "echo")
	lines := make(chan string, 16)
	runner := helperRunner(t, t.TempDir(), lines)
	config := RunConfig{
		Name:         "Local",
		MainClass:    "com.example.App",
		Profiles:     []string{"dev", "local"},
		JVMArguments: []string{"-Xmx512m", "-Dexample=true"},
		Environment:  map[string]string{"CORTADO_RUN_TEST": "configured"},
	}
	if err := runner.Run(context.Background(), config); err != nil {
		for len(lines) > 0 {
			t.Logf("helper output: %s", <-lines)
		}
		t.Fatal(err)
	}
	output := collectLines(t, lines, 3)
	for _, want := range []string{"-Dspring-boot.run.main-class=com.example.App", "-Dspring-boot.run.profiles=dev,local", "-Dspring-boot.run.jvmArguments=-Xmx512m -Dexample=true"} {
		if !strings.Contains(output[1], want) {
			t.Fatalf("arguments output %q does not contain %q", output[1], want)
		}
	}
	if output[2] != "ENV=configured" {
		t.Fatalf("environment output = %q", output[2])
	}
	if runner.State() != Stopped {
		t.Fatalf("state = %v", runner.State())
	}
}

func TestRunnerReportsExitFailure(t *testing.T) {
	t.Setenv("CORTADO_RUNNER_HELPER_MODE", "exit")
	runner := helperRunner(t, t.TempDir(), make(chan string, 16))
	err := runner.Run(context.Background(), RunConfig{Name: "Failure", MainClass: "App"})
	if err == nil || !strings.Contains(err.Error(), "exited") || runner.State() != Failed {
		t.Fatalf("Run() error = %v, state = %v", err, runner.State())
	}
}

func TestRunnerCancellationStopsProcess(t *testing.T) {
	t.Setenv("CORTADO_RUNNER_HELPER_MODE", "wait")
	lines := make(chan string, 16)
	runner := helperRunner(t, t.TempDir(), lines)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		result <- runner.Run(ctx, RunConfig{Name: "Wait", MainClass: "App"})
	}()
	waitForLine(t, lines, "ready stdout")
	waitForLine(t, lines, "ready stderr")
	if runner.State() != Running {
		t.Fatalf("state = %v", runner.State())
	}
	cancel()
	if err := receiveRunResult(t, result); err != nil {
		t.Fatal(err)
	}
	if runner.State() != Stopped {
		t.Fatalf("state = %v", runner.State())
	}
	if err := runner.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerCanStopDuringStartup(t *testing.T) {
	t.Setenv("CORTADO_RUNNER_HELPER_MODE", "wait")
	states := make(chan RunState, 4)
	runner := newProcessRunner(t.TempDir(), os.Args[0], []string{"-test.run=^TestSpringRunnerHelperProcess$", "--"}, func(string) {}, func(state RunState) {
		states <- state
	})
	runner.gracePeriod = 50 * time.Millisecond
	result := make(chan error, 1)
	go func() {
		result <- runner.Run(context.Background(), RunConfig{Name: "Startup", MainClass: "App"})
	}()
	select {
	case state := <-states:
		if state != Starting {
			t.Fatalf("first state = %v", state)
		}
	case <-time.After(time.Second):
		t.Fatal("runner did not enter startup")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := runner.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := receiveRunResult(t, result); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerEscalatesToForceKill(t *testing.T) {
	t.Setenv("CORTADO_RUNNER_HELPER_MODE", "ignore")
	lines := make(chan string, 16)
	runner := helperRunner(t, t.TempDir(), lines)
	runner.gracePeriod = 50 * time.Millisecond
	result := make(chan error, 1)
	go func() {
		result <- runner.Run(context.Background(), RunConfig{Name: "Ignore", MainClass: "App"})
	}()
	waitForLine(t, lines, "ignoring termination")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := runner.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := receiveRunResult(t, result); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerReportsDevtoolsChanges(t *testing.T) {
	t.Setenv("CORTADO_RUNNER_HELPER_MODE", "wait")
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "pom.xml"), []byte("<dependency><artifactId>spring-boot-devtools</artifactId></dependency>"), 0o644); err != nil {
		t.Fatal(err)
	}
	classes := filepath.Join(project, "target", "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 16)
	runner := helperRunner(t, project, lines)
	result := make(chan error, 1)
	go func() {
		result <- runner.Run(context.Background(), RunConfig{Name: "DevTools", MainClass: "App"})
	}()
	waitForLine(t, lines, "hot reload is enabled")
	waitForLine(t, lines, "ready stdout")
	if err := os.WriteFile(filepath.Join(classes, "App.class"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForLine(t, lines, "DevTools will restart")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := runner.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := receiveRunResult(t, result); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerCleansChildProcessTree(t *testing.T) {
	t.Setenv("CORTADO_RUNNER_HELPER_MODE", "tree")
	pidPath := filepath.Join(t.TempDir(), "child.pid")
	t.Setenv("CORTADO_RUNNER_CHILD_PID_FILE", pidPath)
	lines := make(chan string, 16)
	runner := helperRunner(t, t.TempDir(), lines)
	runner.gracePeriod = 2 * time.Second
	result := make(chan error, 1)
	go func() {
		result <- runner.Run(context.Background(), RunConfig{Name: "Tree", MainClass: "App"})
	}()
	waitForLine(t, lines, "process tree ready")
	content, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatal(err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(string(content)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := runner.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("process tree runner did not stop")
	}
	assertProcessGone(t, childPID)
}

func TestOutputWriterBuffersAndFlushesLines(t *testing.T) {
	var lines []string
	writer := &outputWriter{writeLine: func(line string) { lines = append(lines, line) }}
	if _, err := writer.Write([]byte("first\r\nsecond")); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != "first" {
		t.Fatalf("lines = %#v", lines)
	}
	writer.Flush()
	if len(lines) != 2 || lines[1] != "second" {
		t.Fatalf("lines after flush = %#v", lines)
	}
}

func TestRunArgumentsAndEnvironment(t *testing.T) {
	config := RunConfig{MainClass: "com.example.App", Profiles: []string{"dev"}, JVMArguments: []string{"-Xmx256m"}, Environment: map[string]string{"CORTADO_RUN_TEST": "override"}}
	want := []string{
		"-Dspring-boot.run.main-class=com.example.App",
		"-Dspring-boot.run.profiles=dev",
		"-Dspring-boot.run.jvmArguments=-Xmx256m",
	}
	if got := runArguments(config); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("runArguments() = %#v", got)
	}
	if !containsEnvironment(runEnvironment(config.Environment), "CORTADO_RUN_TEST=override") {
		t.Fatal("environment override was not applied")
	}
}

func containsEnvironment(environment []string, want string) bool {
	for _, entry := range environment {
		if entry == want {
			return true
		}
	}
	return false
}

func helperRunner(t *testing.T, project string, lines chan<- string) *processRunner {
	t.Helper()
	t.Setenv("GO_WANT_SPRING_RUNNER_HELPER", "1")
	return newProcessRunner(project, os.Args[0], []string{"-test.run=^TestSpringRunnerHelperProcess$", "--"}, func(line string) {
		select {
		case lines <- line:
		default:
		}
	}, func(state RunState) {})
}

func collectLines(t *testing.T, lines <-chan string, count int) []string {
	t.Helper()
	result := make([]string, 0, count)
	for range count {
		result = append(result, waitForLine(t, lines, ""))
	}
	return result
}

func waitForLine(t *testing.T, lines <-chan string, want string) string {
	t.Helper()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		select {
		case line := <-lines:
			if want == "" || strings.Contains(line, want) {
				return line
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for output %q", want)
			return ""
		}
	}
}

func receiveRunResult(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("runner did not stop")
		return nil
	}
}

func TestSpringRunnerHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_SPRING_RUNNER_HELPER") != "1" {
		return
	}
	switch os.Getenv("CORTADO_RUNNER_HELPER_MODE") {
	case "exit":
		os.Exit(7)
	case "echo":
		encoded, _ := json.Marshal(os.Args[1:])
		fmt.Println("ARGS=" + string(encoded))
		fmt.Fprintln(os.Stderr, "ENV="+os.Getenv("CORTADO_RUN_TEST"))
		os.Exit(0)
	case "ignore":
		signal.Notify(make(chan os.Signal, 1), os.Interrupt)
		fmt.Println("ignoring termination")
		time.Sleep(30 * time.Second)
	case "child":
		time.Sleep(30 * time.Second)
	case "tree":
		command := exec.Command(os.Args[0], "-test.run=^TestSpringRunnerHelperProcess$", "--")
		command.Env = os.Environ()[:0]
		for _, entry := range os.Environ() {
			if !strings.HasPrefix(entry, "CORTADO_RUNNER_HELPER_MODE=") && !strings.HasPrefix(entry, "CORTADO_RUNNER_CHILD_PID_FILE=") {
				command.Env = append(command.Env, entry)
			}
		}
		command.Env = append(command.Env, "CORTADO_RUNNER_HELPER_MODE=child", "CORTADO_RUNNER_CHILD_PID_FILE="+os.Getenv("CORTADO_RUNNER_CHILD_PID_FILE"))
		command.Stdout = os.Stdout
		command.Stderr = os.Stderr
		if err := command.Start(); err != nil {
			os.Exit(2)
		}
		if err := os.WriteFile(os.Getenv("CORTADO_RUNNER_CHILD_PID_FILE"), []byte(strconv.Itoa(command.Process.Pid)), 0o600); err != nil {
			os.Exit(2)
		}
		fmt.Println("process tree ready")
		_ = command.Wait()
		os.Exit(0)
	case "wait":
		terminated := make(chan os.Signal, 1)
		signal.Notify(terminated, os.Interrupt)
		fmt.Println("ready stdout")
		fmt.Fprintln(os.Stderr, "ready stderr")
		<-terminated
		os.Exit(0)
	default:
		os.Exit(2)
	}
}
