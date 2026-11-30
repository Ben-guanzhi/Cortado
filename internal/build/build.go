package build

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Tool uint8

const (
	Unknown Tool = iota
	Maven
	Gradle
)

func (t Tool) String() string {
	switch t {
	case Maven:
		return "Maven"
	case Gradle:
		return "Gradle"
	default:
		return "Unknown"
	}
}

type Dependency struct {
	Group    string
	Artifact string
	Version  string
	Scope    string
}

type Severity uint8

const (
	Error Severity = iota + 1
	Warning
)

type Diagnostic struct {
	File     string
	Line     int
	Column   int
	Severity Severity
	Message  string
}

type BuildOutput struct {
	Line       string
	Diagnostic *Diagnostic
	Progress   float64
	Phase      string
}

type OutputHandler func(BuildOutput)

type BuildState uint8

const (
	BuildIdle BuildState = iota
	BuildRunning
	BuildSucceeded
	BuildFailed
	BuildCanceled
)

func (s BuildState) String() string {
	switch s {
	case BuildRunning:
		return "RUNNING"
	case BuildSucceeded:
		return "SUCCESS"
	case BuildFailed:
		return "FAILED"
	case BuildCanceled:
		return "CANCELED"
	default:
		return "IDLE"
	}
}

type BuildStatus struct {
	Tool     Tool
	State    BuildState
	Progress float64
	Message  string
}

type Builder interface {
	Tool() Tool
	Compile(context.Context, OutputHandler) error
	Resolve(context.Context, OutputHandler) ([]Dependency, error)
}

func Detect(path string) (Tool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Unknown, fmt.Errorf("访问项目目录: %w", err)
	}
	if !info.IsDir() {
		return Unknown, fmt.Errorf("项目路径不是目录: %s", path)
	}

	if isFile(filepath.Join(path, "pom.xml")) {
		return Maven, nil
	}
	for _, name := range []string{"build.gradle", "build.gradle.kts"} {
		if isFile(filepath.Join(path, name)) {
			return Gradle, nil
		}
	}
	return Unknown, fmt.Errorf("未找到 pom.xml、build.gradle 或 build.gradle.kts: %s", path)
}

func New(path string) (Builder, error) {
	tool, err := Detect(path)
	if err != nil {
		return nil, err
	}
	switch tool {
	case Maven:
		return NewMaven(path)
	case Gradle:
		return NewGradle(path)
	default:
		return nil, fmt.Errorf("不支持的构建工具: %s", tool)
	}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func wrapperCandidates() (string, []string) {
	if isWindows() {
		return ".cmd", []string{".cmd", ".bat", ""}
	}
	return "", []string{"", ".cmd", ".bat"}
}

func hasExecutableMode(path string) bool {
	if isWindows() {
		return true
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().Perm()&0o111 != 0
}

func cleanLines(line string) string {
	return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
}
