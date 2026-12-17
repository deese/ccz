package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// liveRecord is the subset of <config>/sessions/<pid>.json (written by Claude Code
// for every running process) that ccz uses. The format is internal to Claude Code.
type liveRecord struct {
	PID       int    `json:"pid"`
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	ProcStart string `json:"procStart"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
}

// liveSessions returns the sessions of Claude Code processes that are running now.
// Claude Code leaves files behind for killed processes (until the next claude start
// purges them), so each PID is checked against its recorded process start time.
func liveSessions() ([]session, error) {
	dir, err := claudeDir()
	if err != nil {
		return nil, err
	}
	paths, err := filepath.Glob(filepath.Join(dir, "sessions", "*.json"))
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	var sessions []session
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var rec liveRecord
		// Empty or partial files are left by processes killed mid-write.
		if json.Unmarshal(data, &rec) != nil || !sessionIDPattern.MatchString(rec.SessionID) {
			continue
		}
		if rec.Kind != "" && rec.Kind != "interactive" {
			continue
		}
		if seen[rec.SessionID] || !processAlive(rec.PID, rec.ProcStart) {
			continue
		}
		seen[rec.SessionID] = true
		sessions = append(sessions, describeLive(dir, rec))
	}
	return sessions, nil
}

// describeLive prefers the transcript's launch directory (where --resume must run)
// and falls back to the process record.
func describeLive(dir string, rec liveRecord) session {
	s := session{ID: rec.SessionID, Cwd: rec.Cwd, Title: cleanTitle(rec.Name)}
	matches, _ := filepath.Glob(filepath.Join(dir, "projects", "*", rec.SessionID+".jsonl"))
	if len(matches) == 0 {
		return s
	}
	t, err := readTranscript(matches[0])
	if err != nil {
		return s
	}
	s.Modified = t.Modified
	if t.Cwd != "" {
		s.Cwd = t.Cwd
	}
	if s.Title == "" {
		s.Title = t.Title
	}
	return s
}

// liveSessionSet returns the IDs of running sessions, ignoring errors.
func liveSessionSet() map[string]bool {
	set := map[string]bool{}
	sessions, _ := liveSessions()
	for _, s := range sessions {
		set[s.ID] = true
	}
	return set
}

func parseProcStart(s string) (uint64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	var v uint64
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + uint64(c-'0')
	}
	return v, true
}
