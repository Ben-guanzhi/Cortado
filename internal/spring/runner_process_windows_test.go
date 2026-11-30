//go:build windows

package spring

import (
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func assertProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return
		}
		if err == nil {
			windows.CloseHandle(handle)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("child process %d is still running", pid)
}
