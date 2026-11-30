package spring

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type WorkspaceSymbol struct {
	Name string
	Path string
	Kind int
}

type SymbolSource interface {
	WorkspaceSymbols(ctx context.Context, query string) ([]WorkspaceSymbol, error)
}

type MainClass struct {
	Name          string
	QualifiedName string
	Path          string
}

var (
	springApplicationPattern = regexp.MustCompile(`(?m)^\s*@(?:[A-Za-z_$][\w$]*\.)*SpringBootApplication\b(?:\s*\([^)]*\))?\s+(?:(?:public|final|abstract|static|sealed|non-sealed)\s+)*class\s+([A-Za-z_$][\w$]*)`)
	javaPackagePattern       = regexp.MustCompile(`(?m)^\s*package\s+([A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*)\s*;`)
)

func DiscoverMainClasses(ctx context.Context, projectPath string, source SymbolSource) ([]MainClass, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if source != nil {
		symbols, err := source.WorkspaceSymbols(ctx, "@SpringBootApplication")
		if err == nil {
			classes := workspaceMainClasses(symbols)
			if len(classes) > 0 {
				sort.Slice(classes, func(i, j int) bool { return classes[i].QualifiedName < classes[j].QualifiedName })
				return classes, nil
			}
		} else if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return scanMainClasses(ctx, projectPath)
}

func workspaceMainClasses(symbols []WorkspaceSymbol) []MainClass {
	seen := make(map[string]struct{})
	var classes []MainClass
	for _, symbol := range symbols {
		name := strings.TrimSpace(symbol.Name)
		if name == "" || (symbol.Kind != 0 && symbol.Kind != 5) {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		classes = append(classes, MainClass{Name: name, QualifiedName: name, Path: symbol.Path})
	}
	return classes
}

func scanMainClasses(ctx context.Context, projectPath string) ([]MainClass, error) {
	root := filepath.Join(projectPath, "src", "main", "java")
	info, err := os.Stat(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan Java sources: %w", err)
	}
	if !info.IsDir() {
		return nil, nil
	}
	var classes []MainClass
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(path), ".java") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Size() > 2<<20 {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := strings.TrimPrefix(string(content), "\ufeff")
		matches := springApplicationPattern.FindStringSubmatch(text)
		if len(matches) != 2 {
			return nil
		}
		qualifiedName := matches[1]
		if packageMatch := javaPackagePattern.FindStringSubmatch(text); len(packageMatch) == 2 {
			qualifiedName = packageMatch[1] + "." + qualifiedName
		}
		classes = append(classes, MainClass{Name: matches[1], QualifiedName: qualifiedName, Path: path})
		return nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("scan Java sources: %w", err)
	}
	sort.Slice(classes, func(i, j int) bool { return classes[i].QualifiedName < classes[j].QualifiedName })
	return classes, nil
}
