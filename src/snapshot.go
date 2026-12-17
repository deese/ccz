package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const snapshotTimeLayout = "20060102-150405"

var snapshotNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

type snapshotSession struct {
	ID    string `json:"session_id"`
	Cwd   string `json:"cwd"`
	Title string `json:"title,omitempty"`
}

type snapshot struct {
	Name     string            `json:"name,omitempty"`
	Created  time.Time         `json:"created"`
	Sessions []snapshotSession `json:"sessions"`
	path     string
}

func (s snapshot) label() string {
	if s.Name != "" {
		return s.Name
	}
	return "(unnamed)"
}

func snapshotDir() (string, error) {
	dir, err := claudeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ccz", "snapshots"), nil
}

// runSave records every running Claude Code session in a new snapshot. Saving with
// an existing name replaces that snapshot.
func runSave(name string) error {
	if name != "" && !snapshotNamePattern.MatchString(name) {
		return fmt.Errorf("invalid snapshot name %q (allowed: letters, digits, . _ -; max 64)", name)
	}
	live, err := liveSessions()
	if err != nil {
		return err
	}
	if len(live) == 0 {
		fmt.Println("No running Claude Code sessions found.")
		return nil
	}
	sortSessions(live)

	snap := snapshot{Name: name, Created: time.Now()}
	for _, s := range live {
		snap.Sessions = append(snap.Sessions, snapshotSession{ID: s.ID, Cwd: s.Cwd, Title: s.Title})
	}
	dir, err := snapshotDir()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	file := snap.Created.Format(snapshotTimeLayout)
	if name != "" {
		file += "-" + name
	}
	if err := writeFileAtomic(dir, filepath.Join(dir, file+".json"), data); err != nil {
		return err
	}

	replaced := 0
	if name != "" {
		existing, _ := loadSnapshots()
		for _, old := range existing {
			if old.Name == name && filepath.Base(old.path) != file+".json" {
				if os.Remove(old.path) == nil {
					replaced++
				}
			}
		}
	}

	for _, s := range snap.Sessions {
		fmt.Printf("  saved %s · %s\n", filepath.Base(s.Cwd), firstNonEmpty(s.Title, "(untitled)"))
	}
	msg := fmt.Sprintf("Snapshot %s: %d session(s).", snap.label(), len(snap.Sessions))
	if replaced > 0 {
		msg += " Replaced the previous snapshot with that name."
	}
	fmt.Println(msg)
	return nil
}

// runLoad relaunches the sessions of a snapshot (newest by default), skipping the
// ones that are already running.
func runLoad(ref string, opts launchOptions) error {
	snaps, err := loadSnapshots()
	if err != nil {
		return err
	}
	snap, err := findSnapshot(snaps, ref)
	if err != nil {
		return err
	}

	live := liveSessionSet()
	items := make([]item, 0, len(snap.Sessions))
	for _, s := range snap.Sessions {
		it := item{
			session: session{ID: s.ID, Cwd: s.Cwd, Title: firstNonEmpty(s.Title, "(untitled)"), Modified: snap.Created},
			checked: !live[s.ID],
		}
		if live[s.ID] {
			it.note = noteRunning
		}
		items = append(items, it)
	}

	title := fmt.Sprintf("Snapshot %s (%s)", snap.label(), snap.Created.Format("2006-01-02 15:04"))
	act, err := selectItems(items, title, "launch", false)
	if err != nil {
		return err
	}
	selected := checkedSessions(items)
	if act != actionLaunch || len(selected) == 0 {
		return nil
	}
	return launch(selected, opts)
}

// runList prints the snapshots, or deletes them with clean (keep < 0 opens the TUI).
func runList(clean bool, keep int) error {
	snaps, err := loadSnapshots()
	if err != nil {
		return err
	}
	if len(snaps) == 0 {
		fmt.Println("No snapshots.")
		return nil
	}
	if !clean {
		for i, s := range snaps {
			fmt.Printf("%3d  %s  %-20s %2d session(s)  %s\n", i+1, s.Created.Format("2006-01-02 15:04"),
				s.label(), len(s.Sessions), snapshotProjects(s))
		}
		return nil
	}

	var doomed []snapshot
	if keep >= 0 {
		if keep < len(snaps) {
			doomed = snaps[keep:]
		}
	} else {
		items := make([]item, len(snaps))
		for i, s := range snaps {
			items[i] = item{session: session{
				ID:       filepath.Base(s.path),
				Cwd:      snapshotProjects(s),
				Title:    fmt.Sprintf("%s · %d session(s)", s.label(), len(s.Sessions)),
				Modified: s.Created,
			}}
		}
		act, err := selectItems(items, "Delete snapshots", "delete", false)
		if err != nil {
			return err
		}
		if act != actionLaunch {
			return nil
		}
		for i, it := range items {
			if it.checked {
				doomed = append(doomed, snaps[i])
			}
		}
	}

	deleted := 0
	for _, s := range doomed {
		if err := os.Remove(s.path); err != nil {
			fmt.Fprintf(os.Stderr, "delete %s: %v\n", s.path, err)
			continue
		}
		deleted++
	}
	fmt.Printf("Deleted %d snapshot(s), %d left.\n", deleted, len(snaps)-deleted)
	return nil
}

// loadSnapshots returns all readable snapshots, newest first.
func loadSnapshots() ([]snapshot, error) {
	dir, err := snapshotDir()
	if err != nil {
		return nil, err
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	var snaps []snapshot
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var s snapshot
		if json.Unmarshal(data, &s) != nil {
			continue
		}
		s.path = p
		snaps = append(snaps, s)
	}
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].Created.After(snaps[j].Created) })
	return snaps, nil
}

// findSnapshot resolves "" (newest), a 1-based index as shown by list, or a name.
func findSnapshot(snaps []snapshot, ref string) (snapshot, error) {
	if len(snaps) == 0 {
		return snapshot{}, errors.New("no snapshots; create one with 'ccz save'")
	}
	if ref == "" {
		return snaps[0], nil
	}
	if n, err := strconv.Atoi(ref); err == nil {
		if n < 1 || n > len(snaps) {
			return snapshot{}, fmt.Errorf("snapshot index %d out of range (1-%d)", n, len(snaps))
		}
		return snaps[n-1], nil
	}
	for _, s := range snaps {
		if s.Name == ref {
			return s, nil
		}
	}
	return snapshot{}, fmt.Errorf("snapshot %q not found", ref)
}

func snapshotProjects(s snapshot) string {
	seen := map[string]bool{}
	var names []string
	for _, ss := range s.Sessions {
		name := filepath.Base(ss.Cwd)
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

func sortSessions(sessions []session) {
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].Modified.After(sessions[j].Modified) })
}
