package lsp

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// javaProjectEntryBudget bounds the per-session project probe: a Java project
// almost always exposes *.java files within the common directories early in
// the walk, so exceeding the budget means the tree is dominated by something
// else and JDT-LS should stay unstarted. It is a var so tests can shrink it.
var javaProjectEntryBudget = 50000

// skippedJavaProjectDirs are directories that never influence the decision.
var skippedJavaProjectDirs = map[string]bool{
	".git":         true,
	".hg":          true,
	"node_modules": true,
	"target":       true,
	"build":        true,
	"out":          true,
	"dist":         true,
	".gradle":      true,
	".idea":        true,
	".vscode":      true,
	"vendor":       true,
	"bin":          true,
	"obj":          true,
}

// IsJavaProject reports whether root contains Java sources or a Java build
// definition (Maven/Gradle). It walks depth-first with an entry budget and
// returns as soon as a positive marker is found. Callers use it to decide
// whether starting JDT-LS is worthwhile; a false result means no Java
// language server should be started for this project.
func IsJavaProject(ctx context.Context, root string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return false, err
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, nil
	}
	entries := 0
	found := false
	err = filepath.WalkDir(absolute, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		entries++
		if entries > javaProjectEntryBudget {
			return fs.SkipAll
		}
		if entry.IsDir() {
			if path != absolute && skippedJavaProjectDirs[entry.Name()] {
				return fs.SkipDir
			}
			if entry.Name() == "src" {
				// src/main/java is the standard Maven/Gradle layout marker.
				if isMainJavaDir(path) {
					found = true
					return fs.SkipAll
				}
			}
			return nil
		}
		name := entry.Name()
		if strings.HasSuffix(strings.ToLower(name), ".java") || name == "pom.xml" ||
			name == "build.gradle" || name == "build.gradle.kts" {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	if err != nil && !isBudgetStop(err) {
		return false, err
	}
	return found, nil
}

// isMainJavaDir reports whether dir is a src/main/java directory (or a
// nested variant such as src/test/java, which also proves Java usage).
func isMainJavaDir(dir string) bool {
	relative, err := filepath.Rel(filepath.Dir(filepath.Dir(dir)), dir)
	if err != nil {
		return false
	}
	parts := strings.Split(filepath.ToSlash(relative), "/")
	if len(parts) != 2 {
		return false
	}
	return (parts[0] == "main" || parts[0] == "test") && parts[1] == "java"
}

// isBudgetStop reports whether the walk ended because of the entry budget
// (fs.SkipAll surfaced as an error by WalkDir in some Go versions).
func isBudgetStop(err error) bool {
	return err != nil && strings.Contains(err.Error(), "SkipAll")
}
