package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// session is what the selector shows and what gets relaunched.
type session struct {
	ID       string
	Cwd      string
	Title    string
	Modified time.Time
	// ContinuedIn is set when the session was superseded by another session ID.
	ContinuedIn string
}

// Transcript record prefixes that carry titles; other lines are skipped cheaply.
var titlePrefixes = [][]byte{
	[]byte(`{"type":"agent-name"`),
	[]byte(`{"type":"ai-title"`),
	[]byte(`{"type":"last-prompt"`),
	[]byte(`{"type":"continued-in"`),
}

var cwdKey = []byte(`"cwd":`)

type transcriptRecord struct {
	Type                 string `json:"type"`
	Cwd                  string `json:"cwd"`
	AgentName            string `json:"agentName"`
	AITitle              string `json:"aiTitle"`
	LastPrompt           string `json:"lastPrompt"`
	ContinuedInSessionID string `json:"continuedInSessionId"`
}

// readTranscript extracts the launch directory and the best available title.
// The format is internal to Claude Code, so unknown or malformed lines are ignored.
func readTranscript(path string) (session, error) {
	s := session{ID: strings.TrimSuffix(filepath.Base(path), ".jsonl")}
	f, err := os.Open(path)
	if err != nil {
		return s, err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil {
		s.Modified = st.ModTime()
	}

	var agentName, aiTitle, lastPrompt string
	r := bufio.NewReaderSize(f, 64*1024)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 && wantLine(line, s.Cwd == "") {
			var rec transcriptRecord
			if json.Unmarshal(line, &rec) == nil {
				// The first cwd is the launch directory; later ones may reflect a cd.
				if s.Cwd == "" && rec.Cwd != "" {
					s.Cwd = rec.Cwd
				}
				switch rec.Type {
				case "agent-name":
					agentName = rec.AgentName
				case "ai-title":
					aiTitle = rec.AITitle
				case "last-prompt":
					lastPrompt = rec.LastPrompt
				case "continued-in":
					s.ContinuedIn = rec.ContinuedInSessionID
				}
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return s, err
		}
	}
	s.Title = cleanTitle(firstNonEmpty(agentName, aiTitle, lastPrompt, "(untitled)"))
	return s, nil
}

func wantLine(line []byte, needCwd bool) bool {
	for _, p := range titlePrefixes {
		if bytes.HasPrefix(line, p) {
			return true
		}
	}
	return needCwd && bytes.Contains(line, cwdKey)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func cleanTitle(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// findRecent returns the n most recently modified resumable sessions.
// Only top-level transcripts are considered; subdirectories hold subagent data.
func findRecent(projectsDir string, n int) ([]session, error) {
	paths, err := filepath.Glob(filepath.Join(projectsDir, "*", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	type candidate struct {
		path    string
		modTime time.Time
	}
	candidates := make([]candidate, 0, len(paths))
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			candidates = append(candidates, candidate{p, st.ModTime()})
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].modTime.After(candidates[j].modTime) })

	var sessions []session
	for _, c := range candidates {
		if len(sessions) == n {
			break
		}
		s, err := readTranscript(c.path)
		if err != nil || s.Cwd == "" || s.ContinuedIn != "" || !sessionIDPattern.MatchString(s.ID) {
			continue
		}
		sessions = append(sessions, s)
	}
	return sessions, nil
}
