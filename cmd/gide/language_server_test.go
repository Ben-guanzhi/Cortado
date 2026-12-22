package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"go.lsp.dev/protocol"

	"gide/internal/lsp"
)

func TestLanguageServerConfigUsesEnvironment(t *testing.T) {
	javaHome := t.TempDir()
	jdtlsHome := t.TempDir()
	vsix := filepath.Join(t.TempDir(), "spring-boot.vsix")
	jar := filepath.Join(t.TempDir(), "spring-boot-language-server.jar")
	t.Setenv("JAVA_HOME", javaHome)
	t.Setenv("GIDE_JDTLS_HOME", jdtlsHome)
	t.Setenv("GIDE_SPRING_BOOT_VSIX", vsix)
	t.Setenv("GIDE_SPRING_BOOT_JAR", jar)
	workspace := t.TempDir()

	config := languageServerConfig(workspace)
	javaPath := filepath.Join(javaHome, "bin", "java")
	if runtime.GOOS == "windows" {
		javaPath += ".exe"
	}
	if config.JavaPath != javaPath || config.JDTLSHome != jdtlsHome || config.Workspace != workspace {
		t.Fatalf("config = %#v", config)
	}
	if config.SpringBootVSIX != vsix || config.SpringBootJar != jar {
		t.Fatalf("Spring configuration = %#v", config)
	}
	if config.Runtime != nil {
		t.Fatal("explicit JDT-LS configuration unexpectedly enabled runtime discovery")
	}
}

func TestLanguageServerConfigDefersRuntimeDiscovery(t *testing.T) {
	t.Setenv("JAVA_HOME", "")
	t.Setenv("GIDE_JDTLS_HOME", "")
	t.Setenv("GIDE_SPRING_BOOT_VSIX", "")
	t.Setenv("GIDE_SPRING_BOOT_JAR", "")
	runtimeDir := filepath.Join(t.TempDir(), "runtime")
	t.Setenv("GIDE_RUNTIME_DIR", runtimeDir)
	config := languageServerConfig(t.TempDir())
	if config.Runtime == nil || config.JDTLSHome != "" {
		t.Fatalf("runtime config = %#v", config)
	}
	if _, err := os.Stat(runtimeDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("configuration touched the runtime before LSP activation: %v", err)
	}
}

func TestLanguageServerConfigUsesJavaFromPath(t *testing.T) {
	t.Setenv("JAVA_HOME", "")
	if got := languageServerConfig(t.TempDir()).JavaPath; got != "java" {
		t.Fatalf("JavaPath = %q", got)
	}
}

func TestFailedLanguageServerReportsActivationError(t *testing.T) {
	want := errors.New("JDT-LS distribution is missing")
	server := failedLanguageServer{err: want}
	if server.ActivationState() != lsp.Failed || !errors.Is(server.Activate(context.Background()), want) || !errors.Is(server.ActivationError(), want) {
		t.Fatal("failed server did not retain its activation error")
	}
	if server.Diagnostics(protocol.DocumentURI("file:///Demo.java")) != nil {
		t.Fatal("failed server returned diagnostics")
	}
	if err := server.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestNewLanguageServerStaysOffForNonJavaProject(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if server := newLanguageServer(root); server != nil {
		t.Fatalf("newLanguageServer = %v, want nil for a non-Java project", server)
	}
}

func TestNewLanguageServerConstructsForJavaProject(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src", "main", "java"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "main", "java", "App.java"), []byte("class App {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if server := newLanguageServer(root); server == nil {
		t.Fatal("newLanguageServer = nil, want a server for a Java project")
	}
}
