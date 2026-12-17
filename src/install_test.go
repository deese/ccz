package main

import (
	"strings"
	"testing"
)

const testCommand = "D:/bin/ccz.exe hook"

func TestEditSettingsRoundTrip(t *testing.T) {
	original := `{
  "model": "opus",
  "hooks": {
    "PreToolUse": [
      { "matcher": "Bash", "hooks": [{ "type": "command", "command": "rtk hook claude" }] }
    ],
    "SessionEnd": [
      { "hooks": [
        { "type": "command", "command": "other-tool" },
        { "type": "command", "command": "\"C:/Old Path/ccz.exe\" hook" }
      ] }
    ]
  },
  "zeta": 1
}`
	installed, removed, err := editSettings([]byte(original), testCommand, true)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Errorf("stale ccz hook not removed: removed=%d", removed)
	}
	out := string(installed)
	if strings.Count(out, testCommand) != 2 || strings.Contains(out, "Old Path") {
		t.Errorf("unexpected install result:\n%s", out)
	}
	// Key order is preserved: model, hooks, zeta.
	if !(strings.Index(out, `"model"`) < strings.Index(out, `"hooks"`) && strings.Index(out, `"hooks"`) < strings.Index(out, `"zeta"`)) {
		t.Errorf("key order changed:\n%s", out)
	}

	again, _, err := editSettings(installed, testCommand, true)
	if err != nil || !sameJSON(installed, again) {
		t.Errorf("install is not idempotent:\n%s", again)
	}

	uninstalled, removed, err := editSettings(installed, testCommand, false)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 || strings.Contains(string(uninstalled), "ccz") || strings.Contains(string(uninstalled), "SessionStart") {
		t.Errorf("uninstall left ccz hooks (removed=%d):\n%s", removed, uninstalled)
	}
	if !strings.Contains(string(uninstalled), "other-tool") || !strings.Contains(string(uninstalled), "rtk hook claude") {
		t.Errorf("uninstall removed foreign hooks:\n%s", uninstalled)
	}
}

func TestEditSettingsEmptyAndInvalid(t *testing.T) {
	out, _, err := editSettings([]byte("{}"), testCommand, false)
	if err != nil || !sameJSON(out, []byte("{}")) {
		t.Errorf("uninstall on empty settings: %s %v", out, err)
	}
	if _, _, err := editSettings([]byte(`{"hooks": [}`), testCommand, true); err == nil {
		t.Error("invalid JSON must be rejected")
	}
}

func TestIsCczHook(t *testing.T) {
	for cmd, want := range map[string]bool{
		"D:/CustomTools/bin/ccz.exe hook": true,
		`"C:/Program Files/ccz.exe" hook`: true,
		`D:\bin\ccz.exe hook`:             true,
		"ccz hook":                        true,
		"/usr/local/bin/ccz hook":         true,
		"rtk hook claude":                 false,
		"ccz-other hook":                  false,
		"D:/bin/ccz.exe":                  false,
	} {
		if got := isCczHook(cmd); got != want {
			t.Errorf("isCczHook(%q) = %v, want %v", cmd, got, want)
		}
	}
}
