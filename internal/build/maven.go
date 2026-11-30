package build

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

type mavenBuilder struct {
	projectPath string
	executable  string
	runner      commandRunner
}

func NewMaven(path string) (Builder, error) {
	return newMaven(path, exec.LookPath, runCommand)
}

func newMaven(path string, lookPath func(string) (string, error), runner commandRunner) (Builder, error) {
	if err := validateProjectDirectory(path); err != nil {
		return nil, err
	}
	executable, err := resolveMavenCommand(path, lookPath)
	if err != nil {
		return nil, fmt.Errorf("Maven: %w", err)
	}
	return &mavenBuilder{projectPath: path, executable: executable, runner: runner}, nil
}

func (b *mavenBuilder) Tool() Tool { return Maven }

func (b *mavenBuilder) Compile(ctx context.Context, output OutputHandler) error {
	return b.runner(ctx, b.projectPath, b.executable, []string{"-B", "-Dstyle.color=never", "compile"}, output)
}

func (b *mavenBuilder) Resolve(ctx context.Context, output OutputHandler) ([]Dependency, error) {
	var dependencies []Dependency
	collector := func(event BuildOutput) {
		if output != nil {
			output(event)
		}
		if dependency, ok := parseMavenDependency(event.Line); ok {
			dependencies = append(dependencies, dependency)
		}
	}
	err := b.runner(ctx, b.projectPath, b.executable, []string{"-B", "-Dstyle.color=never", "dependency:list"}, collector)
	if err != nil {
		return nil, err
	}
	return dependencies, nil
}

var mavenDependencyPattern = regexp.MustCompile(`^([\w.-]+):([\w.-]+):[\w.-]+:([^:\s]+)(?::([\w.-]+))?$`)

func parseMavenDependency(line string) (Dependency, bool) {
	line = strings.TrimSpace(stripANSI(line))
	line = strings.TrimSpace(strings.TrimPrefix(line, "[INFO]"))
	matches := mavenDependencyPattern.FindStringSubmatch(line)
	if matches == nil {
		return Dependency{}, false
	}
	return Dependency{
		Group:    matches[1],
		Artifact: matches[2],
		Version:  matches[3],
		Scope:    matches[4],
	}, true
}

func validateProjectDirectory(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("访问项目目录: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("项目路径不是目录: %s", path)
	}
	return nil
}

func ResolveMavenCommand(path string) (string, error) {
	return resolveMavenCommand(path, exec.LookPath)
}

func resolveMavenCommand(path string, lookPath func(string) (string, error)) (string, error) {
	if err := validateProjectDirectory(path); err != nil {
		return "", err
	}
	return resolveBuildCommand(path, "mvnw", "mvn", lookPath)
}

func resolveBuildCommand(path, wrapperName, systemName string, lookPath func(string) (string, error)) (string, error) {
	_, candidates := wrapperCandidates()
	for _, suffix := range candidates {
		wrapper := filepath.Join(path, wrapperName+suffix)
		if !isFile(wrapper) {
			continue
		}
		if !hasExecutableMode(wrapper) {
			return "", fmt.Errorf("wrapper 没有执行权限: %s", wrapper)
		}
		return wrapper, nil
	}

	executable, err := lookPath(systemName)
	if err != nil {
		return "", fmt.Errorf("未找到 %s wrapper 或系统中的 %s，请先安装 %s", wrapperName, systemName, systemName)
	}
	return executable, nil
}
