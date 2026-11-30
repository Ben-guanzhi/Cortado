package build

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

type gradleBuilder struct {
	projectPath string
	executable  string
	runner      commandRunner
}

func NewGradle(path string) (Builder, error) {
	return newGradle(path, exec.LookPath, runCommand)
}

func newGradle(path string, lookPath func(string) (string, error), runner commandRunner) (Builder, error) {
	if err := validateProjectDirectory(path); err != nil {
		return nil, err
	}
	executable, err := resolveBuildCommand(path, "gradlew", "gradle", lookPath)
	if err != nil {
		return nil, fmt.Errorf("Gradle: %w", err)
	}
	return &gradleBuilder{projectPath: path, executable: executable, runner: runner}, nil
}

func (b *gradleBuilder) Tool() Tool { return Gradle }

func (b *gradleBuilder) Compile(ctx context.Context, output OutputHandler) error {
	return b.runner(ctx, b.projectPath, b.executable, []string{"build", "-x", "test", "--console=plain"}, output)
}

func (b *gradleBuilder) Resolve(ctx context.Context, output OutputHandler) ([]Dependency, error) {
	var dependencies []Dependency
	collector := func(event BuildOutput) {
		if output != nil {
			output(event)
		}
		if dependency, ok := parseGradleDependency(event.Line); ok {
			dependencies = append(dependencies, dependency)
		}
	}
	err := b.runner(ctx, b.projectPath, b.executable, []string{"dependencies", "--configuration", "runtimeClasspath", "--console=plain"}, collector)
	if err != nil {
		return nil, err
	}
	return dependencies, nil
}

var gradleDependencyPattern = regexp.MustCompile(`^[+|\\\s-]*---\s+([\w.-]+):([\w.-]+):([^\s]+)(?:\s+->\s+([^\s]+))?`)

func parseGradleDependency(line string) (Dependency, bool) {
	line = strings.TrimSpace(stripANSI(line))
	matches := gradleDependencyPattern.FindStringSubmatch(line)
	if matches == nil {
		return Dependency{}, false
	}
	version := matches[3]
	if matches[4] != "" {
		version = matches[4]
	}
	return Dependency{
		Group:    matches[1],
		Artifact: matches[2],
		Version:  version,
		Scope:    "runtime",
	}, true
}
