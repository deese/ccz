//go:build !windows

package main

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// processAlive reports whether pid is running a claude process. The procStart
// format on Unix is unknown, so PID reuse is guarded by checking the command line.
func processAlive(pid int, _ string) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	cmdline, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		// No /proc (e.g. macOS): trust the signal check.
		return true
	}
	return strings.Contains(string(cmdline), "claude")
}
