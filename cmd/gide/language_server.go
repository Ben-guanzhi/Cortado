package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"go.lsp.dev/protocol"

	"gide/internal/lsp"
	"gide/internal/ui"
)

func newLanguageServer(projectPath string) ui.LanguageServer {
	// On-demand mounting: only Java/Maven/Gradle projects start JDT-LS.
	// Non-Java sessions get no language server at all, so no Java process
	// is ever spawned for them (zero idle drain, EVOLUTION-PLAN P1-1).
	javaProject, err := lsp.IsJavaProject(context.Background(), projectPath)
	if err != nil {
		return failedLanguageServer{err: fmt.Errorf("detect Java project: %w", err)}
	}
	if !javaProject {
		return nil
	}
	client, err := lsp.NewJDTLSClient(languageServerConfig(projectPath))
	if err != nil {
		return failedLanguageServer{err: fmt.Errorf("place runtime.zip beside the executable or set GIDE_JDTLS_HOME and GIDE_SPRING_BOOT_VSIX or GIDE_SPRING_BOOT_JAR: %w", err)}
	}
	return client
}

func languageServerConfig(projectPath string) lsp.JDTLSConfig {
	javaPath := os.Getenv("JAVA_HOME")
	if javaPath != "" {
		javaPath = filepath.Join(javaPath, "bin", "java")
		if runtime.GOOS == "windows" {
			javaPath += ".exe"
		}
	} else {
		javaPath = "java"
	}

	jdtlsHome := os.Getenv("GIDE_JDTLS_HOME")
	config := lsp.JDTLSConfig{
		JavaPath:       javaPath,
		Workspace:      projectPath,
		SpringBootVSIX: os.Getenv("GIDE_SPRING_BOOT_VSIX"),
		SpringBootJar:  os.Getenv("GIDE_SPRING_BOOT_JAR"),
	}
	if jdtlsHome != "" {
		config.JDTLSHome = jdtlsHome
	} else {
		config.Runtime = lsp.RuntimeResolver{}
	}
	return config
}

type failedLanguageServer struct {
	err error
}

func (s failedLanguageServer) Activate(context.Context) error { return s.err }
func (s failedLanguageServer) ActivationState() lsp.ActivationState {
	return lsp.Failed
}
func (s failedLanguageServer) ActivationError() error                      { return s.err }
func (s failedLanguageServer) DidOpen(context.Context, lsp.Document) error { return s.err }
func (s failedLanguageServer) DidChangeContent(context.Context, protocol.DocumentURI, int32, []lsp.ContentChange) error {
	return s.err
}
func (s failedLanguageServer) DidClose(context.Context, protocol.DocumentURI) error { return s.err }
func (s failedLanguageServer) Completion(context.Context, protocol.DocumentURI, protocol.Position) (protocol.CompletionList, error) {
	return protocol.CompletionList{}, s.err
}
func (s failedLanguageServer) Definition(context.Context, protocol.DocumentURI, protocol.Position) ([]protocol.Location, error) {
	return nil, s.err
}
func (s failedLanguageServer) WorkspaceSymbols(context.Context, string) ([]protocol.SymbolInformation, error) {
	return nil, s.err
}
func (s failedLanguageServer) Diagnostics(protocol.DocumentURI) []protocol.Diagnostic {
	return nil
}
func (s failedLanguageServer) Close(context.Context) error { return nil }
