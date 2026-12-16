//go:build !windows

package main

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// bootTime derives the last boot from /proc/uptime. If it cannot be read, it
// returns the zero time, so every registered session is shown as "may be running".
func bootTime() time.Time {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return time.Time{}
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return time.Time{}
	}
	secs, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return time.Time{}
	}
	return time.Now().Add(-time.Duration(secs * float64(time.Second)))
}

// enableVTOutput is a no-op: Unix terminals process ANSI escapes natively.
func enableVTOutput() (func(), error) {
	return func() {}, nil
}
