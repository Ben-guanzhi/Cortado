//go:build windows

package build

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func prepareCommand(cmd *exec.Cmd, executable string, args []string) error {
	extension := strings.ToLower(filepath.Ext(executable))
	if extension != ".cmd" && extension != ".bat" {
		return nil
	}
	if strings.ContainsAny(executable, "%\r\n\"") {
		return fmt.Errorf("wrapper 路径包含 cmd.exe 不支持的安全字符，请改用系统 Maven/Gradle: %s", executable)
	}

	command, err := exec.LookPath("cmd.exe")
	if err != nil {
		return fmt.Errorf("找不到 cmd.exe: %w", err)
	}
	commandLine := quoteCmdArgument(executable)
	for _, arg := range args {
		commandLine += " " + quoteCmdArgument(arg)
	}
	parts := []string{syscall.EscapeArg(command), "/d", "/s", "/c", `"` + commandLine + `"`}
	cmd.Path = command
	cmd.Args = []string{command}
	// Set the raw command line so cmd.exe receives quoted wrapper arguments without os/exec re-quoting them.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: strings.Join(parts, " ")}
	return nil
}

const createNoWindow = 0x08000000

var processJobs sync.Map

func configureProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return
	}
	processJobs.Store(cmd, job)
}

func assignProcessToGroup(cmd *exec.Cmd) error {
	value, ok := processJobs.Load(cmd)
	if !ok {
		return nil
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(process)
	return windows.AssignProcessToJobObject(value.(windows.Handle), process)
}

func releaseProcessGroup(cmd *exec.Cmd) {
	if value, ok := processJobs.LoadAndDelete(cmd); ok {
		windows.CloseHandle(value.(windows.Handle))
	}
}

func terminateProcessTree(cmd *exec.Cmd, force bool) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	if !force {
		return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(pid))
	}
	if value, ok := processJobs.LoadAndDelete(cmd); ok {
		windows.CloseHandle(value.(windows.Handle))
		return nil
	}
	args := []string{"/PID", strconv.Itoa(pid), "/T", "/F"}
	command := exec.Command("taskkill", args...)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	output, err := command.CombinedOutput()
	if err == nil {
		return nil
	}
	if killErr := cmd.Process.Kill(); killErr != nil {
		return errors.Join(err, killErr)
	}
	return fmt.Errorf("terminate Windows process tree: %w: %s", err, strings.TrimSpace(string(output)))
}

func quoteCmdArgument(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `\"`) + `"`
}
