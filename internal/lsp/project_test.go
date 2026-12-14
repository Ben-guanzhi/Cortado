package lsp

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIsJavaProjectDetectsJavaSources(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "src", "main", "java", "App.java"), "class App {}\n")
	writeFile(t, filepath.Join(root, "README.md"), "# no java here\n")
	got, err := IsJavaProject(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if !got {
		t.Fatal("expected Java project for src/main/java/App.java")
	}
}

func TestIsJavaProjectDetectsBuildDefinitions(t *testing.T) {
	tests := []struct {
		name  string
		files []string
	}{
		{"maven pom", []string{"pom.xml"}},
		{"gradle", []string{"build.gradle"}},
		{"gradle kts", []string{"build.gradle.kts"}},
		{"test sources", []string{"src/test/java/T.java"}},
		{"nested module", []string{"module/pom.xml"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			for _, file := range test.files {
				writeFile(t, filepath.Join(root, file), "x\n")
			}
			got, err := IsJavaProject(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			if !got {
				t.Fatalf("expected %q to mark a Java project", test.files)
			}
		})
	}
}

func TestIsJavaProjectIgnoresNonJavaProjects(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/x\n")
	writeFile(t, filepath.Join(root, "main.go"), "package main\n")
	writeFile(t, filepath.Join(root, "README.md"), "docs only\n")
	got, err := IsJavaProject(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if got {
		t.Fatal("expected non-Java project to be rejected")
	}
}

func TestIsJavaProjectIgnoresSkippedDirectories(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "target", "classes", "App.class"), "x")
	writeFile(t, filepath.Join(root, "node_modules", "pkg", "x.js"), "x")
	writeFile(t, filepath.Join(root, "main.go"), "package main\n")
	got, err := IsJavaProject(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if got {
		t.Fatal("build output must not mark a Go project as Java")
	}
}

func TestIsJavaProjectStopsWithinEntryBudget(t *testing.T) {
	root := t.TempDir()
	// A deep non-Java tree must not turn into a long scan: budget is small here.
	oldBudget := javaProjectEntryBudget
	javaProjectEntryBudget = 20
	t.Cleanup(func() { javaProjectEntryBudget = oldBudget })
	writeFile(t, filepath.Join(root, "a.txt"), "x")
	for i := 0; i < 30; i++ {
		writeFile(t, filepath.Join(root, "d", "f", string(rune('a'+i%26))+".txt"), "x")
	}
	got, err := IsJavaProject(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if got {
		t.Fatal("budget-limited walk must not report a non-Java tree as Java")
	}
}

func TestIsJavaProjectRejectsMissingRoot(t *testing.T) {
	if _, err := IsJavaProject(context.Background(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected an error for a missing root")
	}
}

func TestIsJavaProjectHonorsContextCancellation(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := IsJavaProject(ctx, root); err == nil {
		t.Fatal("expected cancellation error")
	}
}
