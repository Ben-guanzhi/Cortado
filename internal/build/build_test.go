package build

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDetect(t *testing.T) {
	tests := []struct {
		name string
		file string
		want Tool
	}{
		{name: "Maven", file: "pom.xml", want: Maven},
		{name: "Gradle Groovy", file: "build.gradle", want: Gradle},
		{name: "Gradle Kotlin", file: "build.gradle.kts", want: Gradle},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := t.TempDir()
			writeTestFile(t, filepath.Join(path, test.file), "")
			got, err := Detect(path)
			if err != nil {
				t.Fatalf("Detect() error = %v", err)
			}
			if got != test.want {
				t.Fatalf("Detect() = %v, want %v", got, test.want)
			}
		})
	}

	t.Run("unsupported", func(t *testing.T) {
		if _, err := Detect(t.TempDir()); err == nil {
			t.Fatal("Detect() should reject a directory without a build file")
		}
	})

	t.Run("not a directory", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "pom.xml")
		writeTestFile(t, path, "")
		if _, err := Detect(path); err == nil {
			t.Fatal("Detect() should reject a file path")
		}
	})
}

func TestNew(t *testing.T) {
	mavenPath := t.TempDir()
	writeTestFile(t, filepath.Join(mavenPath, "pom.xml"), "")
	createTestWrapper(t, mavenPath, "mvnw")
	builder, err := New(mavenPath)
	if err != nil {
		t.Fatalf("New(Maven) error = %v", err)
	}
	if _, ok := builder.(*mavenBuilder); !ok {
		t.Fatalf("New(Maven) returned %T", builder)
	}

	gradlePath := t.TempDir()
	writeTestFile(t, filepath.Join(gradlePath, "build.gradle"), "")
	createTestWrapper(t, gradlePath, "gradlew")
	builder, err = New(gradlePath)
	if err != nil {
		t.Fatalf("New(Gradle) error = %v", err)
	}
	if _, ok := builder.(*gradleBuilder); !ok {
		t.Fatalf("New(Gradle) returned %T", builder)
	}
}

func TestMavenPrefersWrapper(t *testing.T) {
	path := t.TempDir()
	wrapper := createTestWrapper(t, path, "mvnw")
	var gotDir, gotExecutable string
	var gotArgs []string
	runner := func(_ context.Context, dir, executable string, args []string, _ OutputHandler) error {
		gotDir, gotExecutable, gotArgs = dir, executable, args
		return nil
	}
	builder, err := newMaven(path, unexpectedLookPath, runner)
	if err != nil {
		t.Fatalf("newMaven() error = %v", err)
	}
	if err := builder.Compile(context.Background(), nil); err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	if gotDir != path || gotExecutable != wrapper {
		t.Fatalf("Compile() used dir %q and executable %q", gotDir, gotExecutable)
	}
	wantArgs := []string{"-B", "-Dstyle.color=never", "compile"}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("Compile() args = %v, want %v", gotArgs, wantArgs)
	}
}

func TestGradlePrefersWrapper(t *testing.T) {
	path := t.TempDir()
	wrapper := createTestWrapper(t, path, "gradlew")
	var gotExecutable string
	var gotArgs []string
	runner := func(_ context.Context, _, executable string, args []string, _ OutputHandler) error {
		gotExecutable, gotArgs = executable, args
		return nil
	}
	builder, err := newGradle(path, unexpectedLookPath, runner)
	if err != nil {
		t.Fatalf("newGradle() error = %v", err)
	}
	if err := builder.Compile(context.Background(), nil); err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	if gotExecutable != wrapper {
		t.Fatalf("Compile() executable = %q, want %q", gotExecutable, wrapper)
	}
	wantArgs := []string{"build", "-x", "test", "--console=plain"}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("Compile() args = %v, want %v", gotArgs, wantArgs)
	}
}

func TestSystemCommandFallback(t *testing.T) {
	for _, test := range []struct {
		name       string
		newBuilder func(string, func(string) (string, error), commandRunner) (Builder, error)
		systemName string
	}{
		{name: "Maven", newBuilder: newMaven, systemName: "mvn"},
		{name: "Gradle", newBuilder: newGradle, systemName: "gradle"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := t.TempDir()
			lookPath := func(name string) (string, error) {
				if name != test.systemName {
					t.Fatalf("LookPath(%q), want %q", name, test.systemName)
				}
				return filepath.Join("bin", name), nil
			}
			if _, err := test.newBuilder(path, lookPath, runCommand); err != nil {
				t.Fatalf("constructor error = %v", err)
			}
		})
	}
}

func TestMissingBuildCommand(t *testing.T) {
	lookPath := func(string) (string, error) { return "", exec.ErrNotFound }
	if _, err := newMaven(t.TempDir(), lookPath, runCommand); err == nil {
		t.Fatal("newMaven() should fail when neither wrapper nor mvn exists")
	}
	if _, err := newGradle(t.TempDir(), lookPath, runCommand); err == nil {
		t.Fatal("newGradle() should fail when neither wrapper nor gradle exists")
	}
}

func TestCompilePropagatesError(t *testing.T) {
	wantErr := errors.New("compile failed")
	runner := func(context.Context, string, string, []string, OutputHandler) error { return wantErr }
	path := t.TempDir()
	createTestWrapper(t, path, "mvnw")
	builder, err := newMaven(path, exec.LookPath, runner)
	if err != nil {
		t.Fatalf("newMaven() error = %v", err)
	}
	if err := builder.Compile(context.Background(), nil); !errors.Is(err, wantErr) {
		t.Fatalf("Compile() error = %v, want %v", err, wantErr)
	}
}

func TestResolveDependencies(t *testing.T) {
	t.Run("Maven", func(t *testing.T) {
		runner := func(_ context.Context, _, _ string, _ []string, output OutputHandler) error {
			output(BuildOutput{Line: "[INFO] The following files have been resolved:"})
			output(BuildOutput{Line: "[INFO]    org.springframework:spring-core:jar:6.1.5:compile"})
			output(BuildOutput{Line: "[INFO]    org.junit.jupiter:junit-jupiter:jar:5.10.2:test"})
			return nil
		}
		path := t.TempDir()
		createTestWrapper(t, path, "mvnw")
		builder, err := newMaven(path, exec.LookPath, runner)
		if err != nil {
			t.Fatal(err)
		}
		var forwarded int
		dependencies, err := builder.Resolve(context.Background(), func(BuildOutput) { forwarded++ })
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		want := []Dependency{
			{Group: "org.springframework", Artifact: "spring-core", Version: "6.1.5", Scope: "compile"},
			{Group: "org.junit.jupiter", Artifact: "junit-jupiter", Version: "5.10.2", Scope: "test"},
		}
		if !reflect.DeepEqual(dependencies, want) {
			t.Fatalf("Resolve() = %#v, want %#v", dependencies, want)
		}
		if forwarded != 3 {
			t.Fatalf("forwarded %d output events, want 3", forwarded)
		}
	})

	t.Run("Gradle", func(t *testing.T) {
		runner := func(_ context.Context, _, _ string, _ []string, output OutputHandler) error {
			output(BuildOutput{Line: "runtimeClasspath - Runtime classpath"})
			output(BuildOutput{Line: `+--- org.springframework:spring-core:6.1.5 -> 6.1.6`})
			output(BuildOutput{Line: `|    \--- org.slf4j:slf4j-api:2.0.12 (n)`})
			output(BuildOutput{Line: `\--- project :application`})
			output(BuildOutput{Line: `+--- group:artifact:1.0 FAILED`})
			return nil
		}
		path := t.TempDir()
		createTestWrapper(t, path, "gradlew")
		builder, err := newGradle(path, exec.LookPath, runner)
		if err != nil {
			t.Fatal(err)
		}
		dependencies, err := builder.Resolve(context.Background(), nil)
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		want := []Dependency{
			{Group: "org.springframework", Artifact: "spring-core", Version: "6.1.6", Scope: "runtime"},
			{Group: "org.slf4j", Artifact: "slf4j-api", Version: "2.0.12", Scope: "runtime"},
			{Group: "group", Artifact: "artifact", Version: "1.0", Scope: "runtime"},
		}
		if !reflect.DeepEqual(dependencies, want) {
			t.Fatalf("Resolve() = %#v, want %#v", dependencies, want)
		}
	})
}

func TestParseDiagnostic(t *testing.T) {
	tests := []struct {
		name string
		line string
		want Diagnostic
	}{
		{
			name: "Maven Unix",
			line: "[ERROR] /workspace/src/main/java/com/example/App.java:[12,4] cannot find symbol",
			want: Diagnostic{File: "/workspace/src/main/java/com/example/App.java", Line: 12, Column: 4, Severity: Error, Message: "cannot find symbol"},
		},
		{
			name: "Maven Windows warning",
			line: `[WARNING] C:\workspace\src\main\java\App.java:[8,1] deprecated API`,
			want: Diagnostic{File: `C:\workspace\src\main\java\App.java`, Line: 8, Column: 1, Severity: Warning, Message: "deprecated API"},
		},
		{
			name: "Gradle error",
			line: `/workspace/src/main/java/App.java:21: error: ';' expected`,
			want: Diagnostic{File: "/workspace/src/main/java/App.java", Line: 21, Column: 1, Severity: Error, Message: "';' expected"},
		},
		{
			name: "Gradle Windows warning",
			line: `C:\workspace\src\main\resources\application.yml:3:7: warning: unknown property`,
			want: Diagnostic{File: `C:\workspace\src\main\resources\application.yml`, Line: 3, Column: 7, Severity: Warning, Message: "unknown property"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := parseDiagnostic(test.line)
			if !ok {
				t.Fatal("parseDiagnostic() did not match")
			}
			if got != test.want {
				t.Fatalf("parseDiagnostic() = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestParseProgress(t *testing.T) {
	tests := []struct {
		line string
		want float64
		ok   bool
	}{
		{line: "[INFO] Downloading: 45%", want: 0.45, ok: true},
		{line: "BUILD SUCCESSFUL in 3s", want: 1, ok: true},
		{line: "[INFO] BUILD SUCCESS", want: 1, ok: true},
		{line: "101%", ok: false},
		{line: "> Task :compileJava", ok: false},
		{line: "> Task :compileJava [3/8]", want: 0.375, ok: true},
		{line: "$/progress: 62", want: 0.62, ok: true},
		{line: "> Task :compileJava [9/8]", ok: false},
	}
	for _, test := range tests {
		got, ok := parseProgress(test.line)
		if ok != test.ok || got != test.want {
			t.Errorf("parseProgress(%q) = (%v, %v), want (%v, %v)", test.line, got, ok, test.want, test.ok)
		}
	}
}

func TestBuildPhaseAndDiagnosticPath(t *testing.T) {
	for _, test := range []struct {
		line string
		want string
	}{
		{line: "> Task :compileJava", want: "Compiling"},
		{line: "[INFO] Downloading from central", want: "Resolving dependencies"},
		{line: "> Task :test", want: "Checking"},
		{line: "> Task :bootJar", want: "Packaging"},
	} {
		if got := buildPhase(test.line); got != test.want {
			t.Errorf("buildPhase(%q) = %q, want %q", test.line, got, test.want)
		}
	}
	project := t.TempDir()
	want := filepath.Join(project, "src", "main", "java", "App.java")
	if got := ResolveDiagnosticPath(project, filepath.Join("src", "main", "java", "App.java")); got != want {
		t.Fatalf("ResolveDiagnosticPath() = %q, want %q", got, want)
	}
	if got := ResolveDiagnosticPath(project, want); got != want {
		t.Fatalf("absolute ResolveDiagnosticPath() = %q, want %q", got, want)
	}
	if runtime.GOOS == "windows" {
		want = `D:\workspace\src\main\java\App.java`
		if got := ResolveDiagnosticPath(project, "/D:/workspace/src/main/java/App.java"); got != want {
			t.Fatalf("MSYS ResolveDiagnosticPath() = %q, want %q", got, want)
		}
	}
}

func TestMavenCompileIntegration(t *testing.T) {
	maven := strings.TrimSpace(os.Getenv("GIDE_TEST_MAVEN"))
	if maven == "" {
		t.Skip("set GIDE_TEST_MAVEN to run a real Maven compile")
	}
	t.Setenv("PATH", filepath.Dir(maven)+string(os.PathListSeparator)+os.Getenv("PATH"))
	repository := strings.TrimSpace(os.Getenv("GIDE_TEST_MAVEN_REPO"))
	if repository == "" {
		repository = filepath.Join(t.TempDir(), "repository")
	}
	t.Setenv("MAVEN_OPTS", strings.TrimSpace(os.Getenv("MAVEN_OPTS"))+" -Dmaven.repo.local="+repository)
	project := t.TempDir()
	writeTestFile(t, filepath.Join(project, "pom.xml"), `<project xmlns="http://maven.apache.org/POM/4.0.0">
  <modelVersion>4.0.0</modelVersion>
  <groupId>com.example</groupId><artifactId>build-smoke</artifactId><version>1.0.0</version>
  <properties><maven.compiler.release>17</maven.compiler.release><project.build.sourceEncoding>UTF-8</project.build.sourceEncoding></properties>
  <build><plugins><plugin><groupId>org.apache.maven.plugins</groupId><artifactId>maven-compiler-plugin</artifactId><version>3.13.0</version></plugin></plugins></build>
</project>`)
	source := filepath.Join(project, "src", "main", "java", "com", "example", "App.java")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, source, "package com.example;\npublic class App { public String value() { return \"ok\"; } }\n")
	builder, err := New(project)
	if err != nil {
		t.Fatal(err)
	}
	var outputLines []string
	if err := builder.Compile(context.Background(), func(output BuildOutput) { outputLines = append(outputLines, output.Line) }); err != nil {
		t.Fatalf("Maven compile: %v\n%s", err, strings.Join(outputLines, "\n"))
	}
	if !isFile(filepath.Join(project, "target", "classes", "com", "example", "App.class")) {
		t.Fatal("Maven did not produce App.class")
	}

	writeTestFile(t, source, "package com.example;\npublic class App { public String value() { return missing; } }\n")
	var diagnostics []Diagnostic
	err = builder.Compile(context.Background(), func(output BuildOutput) {
		if output.Diagnostic != nil {
			diagnostics = append(diagnostics, *output.Diagnostic)
		}
	})
	if err == nil {
		t.Fatal("Maven compiled invalid source successfully")
	}
	if len(diagnostics) == 0 || diagnostics[0].Line != 2 || strings.TrimSpace(diagnostics[0].Message) == "" {
		t.Fatalf("Maven diagnostics = %#v", diagnostics)
	}
}

func TestGradleCompileIntegration(t *testing.T) {
	gradle := strings.TrimSpace(os.Getenv("GIDE_TEST_GRADLE"))
	if gradle == "" {
		t.Skip("set GIDE_TEST_GRADLE to run a real Gradle compile")
	}
	t.Setenv("PATH", filepath.Dir(gradle)+string(os.PathListSeparator)+os.Getenv("PATH"))
	project := t.TempDir()
	writeTestFile(t, filepath.Join(project, "build.gradle"), "plugins { id 'java' }\njava { sourceCompatibility = JavaVersion.VERSION_17; targetCompatibility = JavaVersion.VERSION_17 }\n")
	writeTestFile(t, filepath.Join(project, "settings.gradle"), "rootProject.name = 'build-smoke'\n")
	source := filepath.Join(project, "src", "main", "java", "com", "example", "App.java")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, source, "package com.example;\npublic class App { public String value() { return \"ok\"; } }\n")
	builder, err := New(project)
	if err != nil {
		t.Fatal(err)
	}
	var outputLines []string
	if err := builder.Compile(context.Background(), func(output BuildOutput) { outputLines = append(outputLines, output.Line) }); err != nil {
		t.Fatalf("Gradle compile: %v\n%s", err, strings.Join(outputLines, "\n"))
	}
	if !isFile(filepath.Join(project, "build", "classes", "java", "main", "com", "example", "App.class")) {
		t.Fatal("Gradle did not produce App.class")
	}

	writeTestFile(t, source, "package com.example;\npublic class App { public String value() { return missing; } }\n")
	var diagnostics []Diagnostic
	err = builder.Compile(context.Background(), func(output BuildOutput) {
		if output.Diagnostic != nil {
			diagnostics = append(diagnostics, *output.Diagnostic)
		}
	})
	if err == nil {
		t.Fatal("Gradle compiled invalid source successfully")
	}
	if len(diagnostics) == 0 || diagnostics[0].Line != 2 || strings.TrimSpace(diagnostics[0].Message) == "" {
		t.Fatalf("Gradle diagnostics = %#v", diagnostics)
	}
}

func TestRunCommandStreamsOutput(t *testing.T) {
	t.Setenv("GIDE_BUILD_HELPER", "1")
	var lines []string
	err := runCommand(context.Background(), "", os.Args[0], []string{"-test.run=^TestHelperProcess$", "--", "lines"}, func(event BuildOutput) {
		lines = append(lines, event.Line)
	})
	if err != nil {
		t.Fatalf("runCommand() error = %v", err)
	}
	got := strings.Join(lines, "\n")
	if !strings.Contains(got, "stdout line") || !strings.Contains(got, "stderr line") {
		t.Fatalf("runCommand() output = %q", got)
	}
}

func TestRunCommandWindowsBatch(t *testing.T) {
	if !isWindows() {
		t.Skip("Windows batch wrapper")
	}
	dir := filepath.Join(t.TempDir(), "space & dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(dir, "mvnw.cmd")
	writeTestFile(t, wrapper, "@echo off\r\necho batch wrapper ok\r\necho \"arg1=%~1\"\r\necho \"arg2=%~2\"\r\necho \"arg3=%~3\"\r\nexit /b 0\r\n")
	var lines []string
	err := runCommand(context.Background(), dir, wrapper, []string{"compile", "value with spaces", "a&b"}, func(event BuildOutput) {
		lines = append(lines, event.Line)
	})
	if err != nil {
		t.Fatalf("runCommand() error = %v", err)
	}
	output := strings.Join(lines, "\n")
	for _, want := range []string{"batch wrapper ok", "arg1=compile", "arg2=value with spaces", "arg3=a&b"} {
		if !strings.Contains(output, want) {
			t.Fatalf("runCommand() output = %v, want %q", lines, want)
		}
	}
}

func TestRunCommandCancellation(t *testing.T) {
	t.Setenv("GIDE_BUILD_HELPER", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	var lines []string
	err := runCommand(ctx, "", os.Args[0], []string{"-test.run=^TestHelperProcess$", "--", "wait"}, func(event BuildOutput) {
		lines = append(lines, event.Line)
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("runCommand() error = %v, output = %v, context error = %v; want deadline exceeded", err, lines, ctx.Err())
	}
}

func TestRunCommandFailure(t *testing.T) {
	t.Setenv("GIDE_BUILD_HELPER", "1")
	err := runCommand(context.Background(), "", os.Args[0], []string{"-test.run=^TestHelperProcess$", "--", "exit"}, nil)
	if err == nil {
		t.Fatal("runCommand() should return the child exit error")
	}
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GIDE_BUILD_HELPER") != "1" {
		return
	}
	mode := ""
	for index, arg := range os.Args {
		if arg == "--" && index+1 < len(os.Args) {
			mode = os.Args[index+1]
			break
		}
	}
	switch mode {
	case "lines":
		fmt.Fprintln(os.Stdout, "stdout line")
		fmt.Fprintln(os.Stderr, "stderr line")
	case "wait":
		fmt.Fprintln(os.Stdout, "waiting")
		time.Sleep(time.Hour)
	case "exit":
		os.Exit(2)
	default:
		os.Exit(3)
	}
	os.Exit(0)
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
}

func createTestWrapper(t *testing.T, path, name string) string {
	t.Helper()
	suffix := ""
	if isWindows() {
		suffix = ".cmd"
	}
	wrapper := filepath.Join(path, name+suffix)
	if err := os.WriteFile(wrapper, []byte("@echo off\r\n"), 0o755); err != nil {
		t.Fatalf("WriteFile(%q): %v", wrapper, err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(wrapper, 0o755); err != nil {
			t.Fatalf("Chmod(%q): %v", wrapper, err)
		}
	}
	return wrapper
}

func unexpectedLookPath(name string) (string, error) {
	return "", fmt.Errorf("unexpected LookPath(%q)", name)
}
