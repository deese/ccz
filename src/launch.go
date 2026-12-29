package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const (
	noteRunning      = "running"
	noteMaybeRunning = "may be running"
)

// runRestore lists sessions that started but never ended and relaunches the chosen ones.
func runRestore(opts launchOptions) error {
	dir, err := registryDir()
	if err != nil {
		return err
	}
	entries, err := loadEntries(dir)
	if err != nil {
		return err
	}
	boot := bootTime()
	live := liveSessionSet()

	var items []item
	for _, e := range entries {
		s, err := readTranscript(e.TranscriptPath)
		if errors.Is(err, fs.ErrNotExist) {
			// Transcript is gone: nothing to resume, drop the stale entry.
			_ = removeEntry(entryPath(dir, e.SessionID))
			continue
		}
		s.ID, s.Cwd = e.SessionID, e.Cwd
		var interrupted bool
		switch {
		case live[e.SessionID]:
			// Running right now: not interrupted, nothing to restore.
			continue
		case len(live) > 0:
			// Live detection works and this session is not among the running ones.
			interrupted = true
		default:
			// No live data (none running, or Claude Code stopped writing
			// sessions/*.json): only a start before the last boot proves it is dead.
			interrupted = e.Started.Before(boot)
		}
		it := item{session: s, checked: interrupted}
		if !interrupted {
			it.note = noteMaybeRunning
		}
		items = append(items, it)
	}
	if len(items) == 0 {
		fmt.Println("No interrupted sessions found.")
		return nil
	}
	sortByModified(items)

	act, err := selectItems(items, "Interrupted sessions", "launch", true)
	if err != nil {
		return err
	}
	selected := checkedSessions(items)
	if act == actionCancel || len(selected) == 0 {
		return nil
	}
	if act == actionDiscard {
		for _, s := range selected {
			_ = removeEntry(entryPath(dir, s.ID))
		}
		fmt.Printf("Discarded %d session(s).\n", len(selected))
		return nil
	}
	if opts.dryRun {
		return launch(selected, opts)
	}

	// Remove entries before launching so the resumed session's own SessionStart
	// hook cannot race with this cleanup; put them back if the launch fails.
	byID := make(map[string]entry, len(entries))
	for _, e := range entries {
		byID[e.SessionID] = e
	}
	for _, s := range selected {
		_ = removeEntry(entryPath(dir, s.ID))
	}
	if err := launch(selected, opts); err != nil {
		for _, s := range selected {
			_ = writeEntry(dir, entryPath(dir, s.ID), byID[s.ID])
		}
		return err
	}
	return nil
}

// runRecent lists the n most recent sessions across all projects.
func runRecent(n int, opts launchOptions) error {
	dir, err := claudeDir()
	if err != nil {
		return err
	}
	sessions, err := findRecent(filepath.Join(dir, "projects"), n)
	if err != nil {
		return err
	}
	if len(sessions) == 0 {
		fmt.Println("No sessions found.")
		return nil
	}

	items := make([]item, len(sessions))
	for i, s := range sessions {
		items[i] = item{session: s}
	}
	markLive(items)

	act, err := selectItems(items, fmt.Sprintf("Last %d sessions", len(items)), "launch", false)
	if err != nil {
		return err
	}
	selected := checkedSessions(items)
	if act != actionLaunch || len(selected) == 0 {
		return nil
	}
	return launch(selected, opts)
}

// markLive notes items whose session is running, falling back to the registry
// (and a weaker note) when sessions/*.json yields nothing.
func markLive(items []item) {
	note, live := noteRunning, liveSessionSet()
	if len(live) == 0 {
		note, live = noteMaybeRunning, liveSessionIDs()
	}
	for i := range items {
		if live[items[i].session.ID] {
			items[i].note = note
		}
	}
}

// liveSessionIDs returns registry sessions started since the last boot. It is the
// fallback when sessions/*.json yields no running session.
func liveSessionIDs() map[string]bool {
	live := map[string]bool{}
	dir, err := registryDir()
	if err != nil {
		return live
	}
	entries, _ := loadEntries(dir)
	boot := bootTime()
	for _, e := range entries {
		if !e.Started.Before(boot) {
			live[e.SessionID] = true
		}
	}
	return live
}

func sortByModified(items []item) {
	sort.Slice(items, func(i, j int) bool {
		return items[i].session.Modified.After(items[j].session.Modified)
	})
}

// launch relaunches each session with claude --resume in its own terminal tab/window.
// The terminal integration is platform specific (see openSessions).
func launch(sessions []session, opts launchOptions) error {
	claudePath, err := exec.LookPath("claude")
	if err != nil {
		return fmt.Errorf("claude not found in PATH: %w", err)
	}

	var valid []session
	for _, s := range sessions {
		// The ID may be typed into a shell and snapshot files are not validated on load.
		if !sessionIDPattern.MatchString(s.ID) {
			fmt.Fprintf(os.Stderr, "skipping invalid session id: %q\n", s.ID)
			continue
		}
		if st, err := os.Stat(s.Cwd); err != nil || !st.IsDir() {
			fmt.Fprintf(os.Stderr, "skipping %s: directory not found: %s\n", s.ID, s.Cwd)
			continue
		}
		valid = append(valid, s)
	}
	if len(valid) == 0 {
		return errors.New("no session could be launched")
	}
	return openSessions(claudePath, valid, opts)
}

// tabTitle uses the project folder name; ';' would be parsed by wt/tmux as a command separator.
func tabTitle(s session) string {
	return strings.ReplaceAll(filepath.Base(s.Cwd), ";", ",")
}

func printCommand(name string, args []string) {
	fmt.Println(name + " " + strings.Join(quoteAll(args), " "))
}

func quoteAll(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		if strings.ContainsAny(a, " \t") {
			a = `"` + a + `"`
		}
		out[i] = a
	}
	return out
}
