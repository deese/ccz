package main

import "golang.org/x/sys/windows"

// stillActive is the exit code GetExitCodeProcess reports for a running process.
const stillActive = 259

// processAlive reports whether pid is running and, when procStart (the process
// creation FILETIME recorded by Claude Code) is known, that it is the same process
// and not a reused PID.
func processAlive(pid int, procStart string) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)

	var code uint32
	if windows.GetExitCodeProcess(h, &code) != nil || code != stillActive {
		return false
	}
	want, ok := parseProcStart(procStart)
	if !ok {
		return true
	}
	var creation, exit, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &creation, &exit, &kernel, &user) != nil {
		return true
	}
	return uint64(creation.HighDateTime)<<32|uint64(creation.LowDateTime) == want
}
