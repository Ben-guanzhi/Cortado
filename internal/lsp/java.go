package lsp

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

const minimumJavaMajor = 21

// JavaInfo describes the Java executable used to launch JDT-LS. Version is the
// normalized major version (for example, "21" or "25").
type JavaInfo struct {
	Path    string
	Version string
}

// JavaRunner runs a Java command and returns stdout and stderr separately.
// Implementations must stop when ctx is cancelled.
type JavaRunner interface {
	Run(context.Context, string, ...string) (stdout, stderr []byte, err error)
}

type commandJavaRunner struct{}

func (commandJavaRunner) Run(ctx context.Context, path string, args ...string) ([]byte, []byte, error) {
	command := exec.CommandContext(ctx, path, args...)
	var stdout limitedBuffer
	var stderr limitedBuffer
	stdout.limit = maxJavaVersionOutput
	stderr.limit = maxJavaVersionOutput
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

// NewJavaRunner returns the process-backed JavaRunner.
func NewJavaRunner() JavaRunner {
	return commandJavaRunner{}
}

var javaVersionPattern = regexp.MustCompile(`(?i)\b(?:openjdk|java)(?:\s+version)?\s+"?([0-9]+(?:\.[0-9]+)*(?:[-+][0-9A-Za-z.-]+)?)"?`)

// CheckJava verifies that path can execute and reports Java 21 or newer.
func CheckJava(ctx context.Context, path string, runner JavaRunner) (JavaInfo, error) {
	if err := ctx.Err(); err != nil {
		return JavaInfo{}, fmt.Errorf("check Java %q: %w", path, err)
	}
	path = strings.TrimSpace(path)
	if path == "" {
		path = "java"
	}
	if runner == nil {
		runner = NewJavaRunner()
	}
	stdout, stderr, err := runner.Run(ctx, path, "-version")
	output := strings.TrimSpace(string(stdout) + "\n" + string(stderr))
	if err != nil {
		return JavaInfo{}, fmt.Errorf("check Java %q: %w%s", path, err, formatVersionOutput(stdout, stderr))
	}
	match := javaVersionPattern.FindStringSubmatch(output)
	if len(match) != 2 {
		return JavaInfo{}, fmt.Errorf("check Java %q: cannot parse Java version from -version output%s", path, formatVersionOutput(stdout, stderr))
	}
	version := match[1]
	if strings.HasPrefix(version, "1.") {
		version = strings.TrimPrefix(version, "1.")
	}
	majorText := strings.FieldsFunc(version, func(r rune) bool { return r == '.' || r == '-' || r == '+' })[0]
	major, parseErr := strconv.Atoi(majorText)
	if parseErr != nil {
		return JavaInfo{}, fmt.Errorf("check Java %q: invalid Java version %q%s", path, match[1], formatVersionOutput(stdout, stderr))
	}
	if major < minimumJavaMajor {
		return JavaInfo{}, fmt.Errorf("check Java %q: Java %d is too old; Java %d or newer is required (reported %q)%s", path, major, minimumJavaMajor, match[1], formatVersionOutput(stdout, stderr))
	}
	return JavaInfo{Path: path, Version: strconv.Itoa(major)}, nil
}

const maxJavaVersionOutput = 1024 * 1024

type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	original := len(data)
	if remaining := b.limit - b.Len(); remaining > 0 {
		if len(data) > remaining {
			data = data[:remaining]
		}
		_, _ = b.Buffer.Write(data)
	}
	return original, nil
}

func formatVersionOutput(stdout, stderr []byte) string {
	var details []string
	if value := strings.TrimSpace(string(stdout)); value != "" {
		details = append(details, "stdout="+strconv.Quote(value))
	}
	if value := strings.TrimSpace(string(stderr)); value != "" {
		details = append(details, "stderr="+strconv.Quote(value))
	}
	if len(details) == 0 {
		return ""
	}
	return "; " + strings.Join(details, ", ")
}
