//go:build !windows

package build

import (
	"errors"
	"os/exec"
	"syscall"
)

func prepareCommand(_ *exec.Cmd, _ string, _ []string) error {
	return nil
}

func configureProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func assignProcessToGroup(*exec.Cmd) error { return nil }

func releaseProcessGroup(*exec.Cmd) {}

func terminateProcessTree(cmd *exec.Cmd, force bool) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	signal := syscall.SIGTERM
	if force {
		signal = syscall.SIGKILL
	}
	err := syscall.Kill(-cmd.Process.Pid, signal)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	if err != nil {
		return cmd.Process.Signal(signal)
	}
	return nil
}
