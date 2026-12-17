package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// maxHookInput bounds how much of the hook payload is read from stdin.
const maxHookInput = 1 << 20

var sessionIDPattern = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

// entry is one live (or interrupted) session in the registry.
type entry struct {
	SessionID      string    `json:"session_id"`
	Cwd            string    `json:"cwd"`
	TranscriptPath string    `json:"transcript_path"`
	Model          string    `json:"model,omitempty"`
	Started        time.Time `json:"started"`
}

type hookInput struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	HookEventName  string `json:"hook_event_name"`
	Model          string `json:"model"`
}

// runHook registers a session on SessionStart and removes it on SessionEnd.
// Sessions left in the registry are the ones that never ended cleanly.
func runHook(stdin io.Reader) error {
	var in hookInput
	if err := json.NewDecoder(io.LimitReader(stdin, maxHookInput)).Decode(&in); err != nil {
		return fmt.Errorf("decode hook input: %w", err)
	}
	if !sessionIDPattern.MatchString(in.SessionID) {
		return fmt.Errorf("invalid session_id: %q", in.SessionID)
	}
	dir, err := registryDir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, in.SessionID+".json")

	switch in.HookEventName {
	case "SessionStart":
		e := entry{
			SessionID:      in.SessionID,
			Cwd:            in.Cwd,
			TranscriptPath: in.TranscriptPath,
			Model:          in.Model,
			Started:        time.Now(),
		}
		// Keep the original launch directory: after /compact the cwd may have changed,
		// but --resume must run where the session was started.
		if prev, err := readEntry(path); err == nil {
			e.Cwd = firstNonEmpty(prev.Cwd, e.Cwd)
			e.TranscriptPath = firstNonEmpty(e.TranscriptPath, prev.TranscriptPath)
			e.Model = firstNonEmpty(e.Model, prev.Model)
		}
		return writeEntry(dir, path, e)
	case "SessionEnd":
		return removeEntry(path)
	}
	return nil
}

func readEntry(path string) (entry, error) {
	var e entry
	data, err := os.ReadFile(path)
	if err != nil {
		return e, err
	}
	err = json.Unmarshal(data, &e)
	return e, err
}

func writeEntry(dir, path string, e entry) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return writeFileAtomic(dir, path, data)
}

// writeFileAtomic writes via a temp file and rename, so a killed process never
// leaves a truncated file behind.
func writeFileAtomic(dir, path string, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	return os.Rename(tmp.Name(), path)
}

func removeEntry(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func entryPath(dir, sessionID string) string {
	return filepath.Join(dir, sessionID+".json")
}

// loadEntries returns all valid registry entries, skipping unreadable files.
func loadEntries(dir string) ([]entry, error) {
	files, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []entry
	for _, f := range files {
		name := f.Name()
		if f.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		e, err := readEntry(filepath.Join(dir, name))
		if err != nil || !sessionIDPattern.MatchString(e.SessionID) {
			continue
		}
		entries = append(entries, e)
	}
	return entries, nil
}
