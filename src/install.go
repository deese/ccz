package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// hookEvents are the Claude Code events ccz registers for.
var hookEvents = []string{"SessionStart", "SessionEnd"}

const (
	settingsIndent = "  "
	backupSuffix   = ".ccz.bak"
)

// field is one key/value of a JSON object. Objects are kept as ordered slices so
// editing settings.json does not reorder the user's keys.
type field struct {
	key   string
	value json.RawMessage
}

// runHookInstall adds (install=true) or removes the ccz hooks in the user settings.
// Existing ccz hooks are always removed first, so install is idempotent and also
// fixes a stale binary path.
func runHookInstall(install bool) error {
	dir, err := claudeDir()
	if err != nil {
		return err
	}
	settingsPath := filepath.Join(dir, "settings.json")

	original, err := os.ReadFile(settingsPath)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(bytes.TrimSpace(original)) == 0 {
		original = []byte("{}")
	}

	command, err := hookCommand()
	if err != nil {
		return err
	}
	updated, removed, err := editSettings(original, command, install)
	if err != nil {
		return fmt.Errorf("%s: %w", settingsPath, err)
	}

	if sameJSON(original, updated) {
		if install {
			fmt.Printf("ccz hook already installed in %s\n", settingsPath)
		} else {
			fmt.Printf("ccz hook not installed in %s\n", settingsPath)
		}
		return nil
	}

	if exists {
		if err := os.WriteFile(settingsPath+backupSuffix, original, 0o600); err != nil {
			return fmt.Errorf("write backup: %w", err)
		}
	}
	if err := writeFileAtomic(dir, settingsPath, updated); err != nil {
		return err
	}

	if install {
		fmt.Printf("Installed ccz hook in %s: %s\n", settingsPath, command)
		fmt.Println("Restart running Claude Code sessions so they pick up the hook.")
	} else {
		fmt.Printf("Removed %d ccz hook(s) from %s\n", removed, settingsPath)
	}
	if exists {
		fmt.Printf("Backup: %s%s\n", settingsPath, backupSuffix)
	}
	return nil
}

// hookCommand builds the hook command line for the running binary. Forward slashes
// are used because Claude Code runs hook commands through a POSIX shell (Git Bash on Windows).
func hookCommand() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate ccz binary: %w", err)
	}
	exe = filepath.ToSlash(exe)
	if strings.ContainsAny(exe, " \t") {
		exe = `"` + exe + `"`
	}
	return exe + " hook", nil
}

// isCczHook recognizes a ccz hook command regardless of the binary location.
func isCczHook(command string) bool {
	cmd := strings.TrimSpace(command)
	if !strings.HasSuffix(cmd, " hook") {
		return false
	}
	exe := strings.Trim(strings.TrimSpace(strings.TrimSuffix(cmd, " hook")), `"'`)
	base := strings.ToLower(path.Base(strings.ReplaceAll(exe, `\`, "/")))
	return base == "ccz" || base == "ccz.exe"
}

// editSettings returns the settings with ccz hooks removed and, if install is set,
// re-added at the end of each event list.
func editSettings(data []byte, command string, install bool) ([]byte, int, error) {
	root, err := parseObject(data)
	if err != nil {
		return nil, 0, err
	}
	hooks, err := parseObject(getField(root, "hooks", "{}"))
	if err != nil {
		return nil, 0, fmt.Errorf("hooks: %w", err)
	}

	group, err := json.Marshal(struct {
		Hooks []hookEntry `json:"hooks"`
	}{[]hookEntry{{Type: "command", Command: command}}})
	if err != nil {
		return nil, 0, err
	}

	removed := 0
	for _, event := range hookEvents {
		groups, n, err := removeCczHooks(getField(hooks, event, "[]"))
		if err != nil {
			return nil, 0, fmt.Errorf("hooks.%s: %w", event, err)
		}
		removed += n
		if install {
			groups = append(groups, group)
		}
		if len(groups) == 0 {
			hooks = deleteField(hooks, event)
		} else {
			hooks = setField(hooks, event, marshalArray(groups))
		}
	}
	if len(hooks) == 0 {
		root = deleteField(root, "hooks")
	} else {
		root = setField(root, "hooks", marshalObject(hooks))
	}

	var out bytes.Buffer
	if err := json.Indent(&out, marshalObject(root), "", settingsIndent); err != nil {
		return nil, 0, err
	}
	out.WriteByte('\n')
	return out.Bytes(), removed, nil
}

type hookEntry struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

// removeCczHooks drops ccz commands from every matcher group of one event, and
// drops groups left empty. Groups without ccz hooks are kept byte for byte.
func removeCczHooks(eventValue json.RawMessage) ([]json.RawMessage, int, error) {
	var groups []json.RawMessage
	if err := json.Unmarshal(eventValue, &groups); err != nil {
		return nil, 0, err
	}
	kept := make([]json.RawMessage, 0, len(groups))
	removed := 0
	for _, g := range groups {
		fields, err := parseObject(g)
		if err != nil {
			kept = append(kept, g)
			continue
		}
		var entries []json.RawMessage
		if json.Unmarshal(getField(fields, "hooks", "[]"), &entries) != nil {
			kept = append(kept, g)
			continue
		}
		keptEntries := make([]json.RawMessage, 0, len(entries))
		for _, e := range entries {
			var h hookEntry
			if json.Unmarshal(e, &h) == nil && isCczHook(h.Command) {
				removed++
				continue
			}
			keptEntries = append(keptEntries, e)
		}
		switch {
		case len(keptEntries) == len(entries):
			kept = append(kept, g)
		case len(keptEntries) > 0:
			kept = append(kept, marshalObject(setField(fields, "hooks", marshalArray(keptEntries))))
		}
	}
	return kept, removed, nil
}

// parseObject decodes a JSON object into its fields, preserving order.
func parseObject(data []byte) ([]field, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("expected a JSON object")
	}
	var fields []field
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok {
			return nil, errors.New("expected an object key")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		fields = append(fields, field{key, value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("unexpected data after JSON object")
	}
	return fields, nil
}

func getField(fields []field, key, fallback string) json.RawMessage {
	for _, f := range fields {
		if f.key == key {
			return f.value
		}
	}
	return json.RawMessage(fallback)
}

func setField(fields []field, key string, value json.RawMessage) []field {
	for i, f := range fields {
		if f.key == key {
			fields[i].value = value
			return fields
		}
	}
	return append(fields, field{key, value})
}

func deleteField(fields []field, key string) []field {
	out := fields[:0]
	for _, f := range fields {
		if f.key != key {
			out = append(out, f)
		}
	}
	return out
}

func marshalObject(fields []field) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(f.key)
		b.Write(key)
		b.WriteByte(':')
		b.Write(f.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func marshalArray(values []json.RawMessage) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, v := range values {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(v)
	}
	b.WriteByte(']')
	return b.Bytes()
}

// sameJSON reports whether two documents are equal ignoring whitespace.
func sameJSON(a, b []byte) bool {
	var ca, cb bytes.Buffer
	if json.Compact(&ca, a) != nil || json.Compact(&cb, b) != nil {
		return false
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}
