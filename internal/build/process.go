package build

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type commandRunner func(context.Context, string, string, []string, OutputHandler) error

func PrepareCommand(cmd *exec.Cmd, executable string, args []string) error {
	return prepareCommand(cmd, executable, args)
}

func NewProcessGroup(cmd *exec.Cmd) {
	configureProcessGroup(cmd)
}

func AssignProcessGroup(cmd *exec.Cmd) error {
	return assignProcessToGroup(cmd)
}

func ReleaseProcessGroup(cmd *exec.Cmd) {
	releaseProcessGroup(cmd)
}

func TerminateProcessTree(cmd *exec.Cmd, force bool) error {
	return terminateProcessTree(cmd, force)
}

func isWindows() bool {
	return runtime.GOOS == "windows"
}

func runCommand(ctx context.Context, dir, executable string, args []string, output OutputHandler) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if output == nil {
		output = func(BuildOutput) {}
	}

	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = dir
	if err := prepareCommand(cmd, executable, args); err != nil {
		return err
	}
	NewProcessGroup(cmd)
	defer ReleaseProcessGroup(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("创建标准输出管道: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdout.Close()
		return fmt.Errorf("创建标准错误管道: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 %s: %w", executable, err)
	}
	assignErr := AssignProcessGroup(cmd)
	if assignErr != nil {
		_ = TerminateProcessTree(cmd, true)
		_ = cmd.Wait()
		return fmt.Errorf("管理构建进程组: %w", assignErr)
	}
	processDone := make(chan struct{})
	stopCancellation := context.AfterFunc(ctx, func() {
		_ = TerminateProcessTree(cmd, false)
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-processDone:
		case <-timer.C:
			_ = TerminateProcessTree(cmd, true)
		}
	})
	defer stopCancellation()

	lines := make(chan string, 128)
	readErrors := make(chan error, 2)
	var readers sync.WaitGroup
	readers.Add(2)
	readPipe := func(reader io.Reader) {
		defer readers.Done()
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		if err := scanner.Err(); err != nil {
			readErrors <- err
		}
	}
	go readPipe(stdout)
	go readPipe(stderr)
	go func() {
		readers.Wait()
		close(lines)
		close(readErrors)
	}()

	for line := range lines {
		event := BuildOutput{Line: line, Phase: buildPhase(line)}
		if diagnostic, ok := parseDiagnostic(line); ok {
			event.Diagnostic = &diagnostic
		}
		if progress, ok := parseProgress(line); ok {
			event.Progress = progress
		}
		output(event)
	}

	var outputErr error
	for err := range readErrors {
		outputErr = errors.Join(outputErr, err)
	}

	err = cmd.Wait()
	close(processDone)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if outputErr != nil {
		return fmt.Errorf("读取构建输出: %w", outputErr)
	}
	if err != nil {
		return fmt.Errorf("构建命令 %s %s 执行失败: %w", executable, strings.Join(args, " "), err)
	}
	return nil
}

var (
	mavenDiagnosticPattern = regexp.MustCompile(`^\[(?:ERROR|WARNING)\]\s+(.+\.(?:java|yml|yaml|properties|xml)):\[(\d+)(?:,(\d+))?\]\s*(.*)$`)
	fileDiagnosticPattern  = regexp.MustCompile(`^(.+\.(?:java|yml|yaml|properties|xml)):(\d+)(?::(\d+))?:\s*(?:(error|warning):\s*)?(.*)$`)
	progressPattern        = regexp.MustCompile(`\b(\d{1,3})%`)
	progressEventPattern   = regexp.MustCompile(`(?i)\$?/?progress\s*[:=]\s*(\d{1,3})%?`)
	taskProgressPattern    = regexp.MustCompile(`\[(\d{1,3})/(\d{1,3})\]`)
)

func ResolveDiagnosticPath(projectPath, file string) string {
	file = strings.TrimSpace(file)
	if runtime.GOOS == "windows" && len(file) >= 3 && file[0] == '/' && file[2] == ':' &&
		((file[1] >= 'A' && file[1] <= 'Z') || (file[1] >= 'a' && file[1] <= 'z')) {
		file = file[1:]
	}
	if filepath.IsAbs(file) {
		return filepath.Clean(file)
	}
	return filepath.Clean(filepath.Join(projectPath, file))
}

func buildPhase(line string) string {
	normalized := strings.ToLower(stripANSI(line))
	switch {
	case strings.Contains(normalized, "compilejava"), strings.Contains(normalized, "compiling"), strings.Contains(normalized, "compile "):
		return "Compiling"
	case strings.Contains(normalized, "test"), strings.Contains(normalized, "check"):
		return "Checking"
	case strings.Contains(normalized, "download"), strings.Contains(normalized, "resolve"), strings.Contains(normalized, "dependencies"):
		return "Resolving dependencies"
	case strings.Contains(normalized, "package"), strings.Contains(normalized, "assemble"), strings.Contains(normalized, "bootjar"), strings.Contains(normalized, "bootrepackage"), strings.Contains(normalized, ":jar"), strings.Contains(normalized, ":war"), strings.Contains(normalized, "build"):
		return "Packaging"
	default:
		return ""
	}
}

func parseDiagnostic(line string) (Diagnostic, bool) {
	line = strings.TrimSpace(stripANSI(line))
	if matches := mavenDiagnosticPattern.FindStringSubmatch(line); matches != nil {
		severity := Error
		if strings.HasPrefix(line, "[WARNING]") {
			severity = Warning
		}
		return newDiagnostic(matches[1], matches[2], matches[3], matches[4], severity), true
	}
	if matches := fileDiagnosticPattern.FindStringSubmatch(line); matches != nil {
		severity := Error
		if matches[4] == "warning" {
			severity = Warning
		}
		return newDiagnostic(matches[1], matches[2], matches[3], matches[5], severity), true
	}
	return Diagnostic{}, false
}

func newDiagnostic(file, line, column, message string, severity Severity) Diagnostic {
	lineNumber, _ := strconv.Atoi(line)
	columnNumber := 1
	if column != "" {
		if value, err := strconv.Atoi(column); err == nil && value > 0 {
			columnNumber = value
		}
	}
	return Diagnostic{
		File:     file,
		Line:     lineNumber,
		Column:   columnNumber,
		Severity: severity,
		Message:  strings.TrimSpace(message),
	}
}

func parseProgress(line string) (float64, bool) {
	normalized := strings.ToUpper(stripANSI(line))
	if strings.Contains(normalized, "BUILD SUCCESS") {
		return 1, true
	}
	matches := progressPattern.FindAllStringSubmatch(normalized, -1)
	if len(matches) == 0 {
		if event := progressEventPattern.FindStringSubmatch(line); event != nil {
			value, err := strconv.Atoi(event[1])
			if err == nil && value >= 0 && value <= 100 {
				return float64(value) / 100, true
			}
		}
		if task := taskProgressPattern.FindStringSubmatch(line); task != nil {
			current, currentErr := strconv.Atoi(task[1])
			total, totalErr := strconv.Atoi(task[2])
			if currentErr == nil && totalErr == nil && total > 0 && current >= 0 && current <= total {
				return float64(current) / float64(total), true
			}
		}
		return 0, false
	}
	value, err := strconv.Atoi(matches[len(matches)-1][1])
	if err != nil || value < 0 || value > 100 {
		return 0, false
	}
	return float64(value) / 100, true
}

var ansiPattern = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)

func stripANSI(value string) string {
	return ansiPattern.ReplaceAllString(value, "")
}
