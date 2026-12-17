package main

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)
	cases := map[string]time.Time{
		"1h":  now.Add(-time.Hour),
		"7d":  now.AddDate(0, 0, -7),
		"2m":  now.AddDate(0, -2, 0),
		"36h": now.Add(-36 * time.Hour),
	}
	for in, want := range cases {
		got, err := parseSince(in, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("parseSince(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "d", "0d", "-1d", "7", "7w", "1y", "5min", "1.5d", "7D"} {
		if _, err := parseSince(bad, now); err == nil {
			t.Errorf("parseSince(%q): expected error", bad)
		}
	}
}

func TestParseInterspersed(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	since := fs.String("since", "7d", "")
	all := fs.Bool("all", false, "")
	got := parseInterspersed(fs, []string{"foo", "--since", "1h", "bar", "--all", "--", "-baz"})
	if want := []string{"foo", "bar", "-baz"}; !reflect.DeepEqual(got, want) {
		t.Errorf("positionals = %q, want %q", got, want)
	}
	if *since != "1h" || !*all {
		t.Errorf("flags: since=%q all=%v", *since, *all)
	}
}

func TestContentTexts(t *testing.T) {
	blocks := `[{"type":"text","text":"hello"},{"type":"thinking","thinking":"secret"},` +
		`{"type":"tool_use","input":{"cmd":"ls"}},{"type":"tool_result","content":[{"type":"text","text":"out"}]},` +
		`{"type":"tool_result","content":"plain"}]`
	if got := contentTexts(json.RawMessage(blocks), false); !reflect.DeepEqual(got, []string{"hello"}) {
		t.Errorf("without tools: %q", got)
	}
	want := []string{"hello", `{"cmd":"ls"}`, "out", "plain"}
	if got := contentTexts(json.RawMessage(blocks), true); !reflect.DeepEqual(got, want) {
		t.Errorf("with tools: %q, want %q", got, want)
	}
	if got := contentTexts(json.RawMessage(`"just a prompt"`), false); !reflect.DeepEqual(got, []string{"just a prompt"}) {
		t.Errorf("string content: %q", got)
	}
}

func TestMakeSnippet(t *testing.T) {
	text := strings.Repeat("a", 100) + " needle\x1b[31m\nred"
	got := makeSnippet(text, strings.ToLower(text), 101)
	if !strings.HasPrefix(got, "…") || !strings.Contains(got, "needle[31m red") || strings.ContainsRune(got, '\x1b') {
		t.Errorf("snippet = %q", got)
	}
	if got := makeSnippet("short ñandú", "short ñandú", 6); got != "short ñandú" {
		t.Errorf("short snippet = %q", got)
	}
}

func TestSearchTranscripts(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.Mkdir(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	const (
		oldID  = "11111111-1111-1111-1111-111111111111"
		newID  = "22222222-2222-2222-2222-222222222222"
		toolID = "33333333-3333-3333-3333-333333333333"
	)
	write := func(id string, lines ...string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(proj, id+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(oldID,
		`{"cwd":"/w","type":"user","message":{"role":"user","content":"Where is the Kafka consumer?"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"In the billing service."}]}}`,
		`{"type":"continued-in","continuedInSessionId":"`+newID+`"}`)
	write(newID, `{"cwd":"/w","type":"user","message":{"role":"user","content":"continue"}}`)
	write(toolID,
		`{"cwd":"/x","type":"user","message":{"role":"user","content":"check logs"}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"kafka billing error"}]}}`)

	hits, err := searchTranscripts(dir, []string{"kafka", "billing"}, time.Time{}, searchScope{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].session.ID != newID || !strings.Contains(hits[0].snippet, "Kafka") {
		t.Fatalf("hits = %+v, want only the continued session %s", hits, newID)
	}
	hits, _ = searchTranscripts(dir, []string{"kafka", "billing"}, time.Time{}, searchScope{tools: true})
	if len(hits) != 2 {
		t.Fatalf("with --all: %d hits, want 2", len(hits))
	}
	if hits, _ = searchTranscripts(dir, []string{"kafka"}, time.Now().Add(time.Hour), searchScope{tools: true}); len(hits) != 0 {
		t.Fatalf("cutoff in the future: %d hits", len(hits))
	}
}

func TestMessageTextsSkipsNoise(t *testing.T) {
	user := func(extra, content string) []byte {
		return []byte(`{"type":"user"` + extra + `,"message":{"role":"user","content":` + content + `}}`)
	}
	asst := func(extra, model string) []byte {
		return []byte(`{"type":"assistant"` + extra + `,"message":{"model":"` + model + `","content":[{"type":"text","text":"reply"}]}}`)
	}
	none := searchScope{}
	cases := []struct {
		name string
		line []byte
		want []string
	}{
		{"prompt", user("", `"fix the bug"`), []string{"fix the bug"}},
		{"meta", user(`,"isMeta":true`, `"injected"`), nil},
		{"compact summary", user(`,"isCompactSummary":true`, `"summary"`), nil},
		{"command output", user("", `"<local-command-stdout>x</local-command-stdout>"`), nil},
		{"command name", user("", `[{"type":"text","text":"<command-name>/compact</command-name>"}]`), nil},
		{"interrupted", user("", `"[Request interrupted by user]"`), nil},
		{"continuation", user("", `"This session is being continued from a previous conversation..."`), nil},
		{"reminder stripped", user("", `"<system-reminder>\nnoise\n</system-reminder>\nreal question"`), []string{"real question"}},
		{"only reminder", user("", `"<system-reminder>noise</system-reminder>"`), nil},
		{"assistant", asst("", "claude-x"), []string{"reply"}},
		{"api error", asst(`,"isApiErrorMessage":true`, "claude-x"), nil},
		{"synthetic", asst("", "<synthetic>"), nil},
	}
	for _, c := range cases {
		if got := messageTexts(c.line, none); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if got := messageTexts(asst("", "claude-x"), searchScope{mine: true}); got != nil {
		t.Errorf("mine: assistant text kept: %q", got)
	}
	toolResult := user("", `[{"type":"tool_result","content":"output"}]`)
	if got := messageTexts(toolResult, searchScope{tools: true, mine: true}); got != nil {
		t.Errorf("mine: tool output kept: %q", got)
	}
}

func TestStripReminders(t *testing.T) {
	cases := map[string]string{
		"a<system-reminder>x</system-reminder>b<system-reminder>y</system-reminder>c": "abc",
		"keep<system-reminder>unclosed":                                               "keep",
		"plain":                                                                       "plain",
	}
	for in, want := range cases {
		if got := stripReminders(in); got != want {
			t.Errorf("stripReminders(%q) = %q, want %q", in, got, want)
		}
	}
}
