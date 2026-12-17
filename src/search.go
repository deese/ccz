package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	defaultSince   = "7d"
	snippetBefore  = 40
	snippetMaxLen  = 300
	maxContinuedIn = 20
)

var (
	userTypeKey      = []byte(`"type":"user"`)
	assistantTypeKey = []byte(`"type":"assistant"`)
)

// Markers of text Claude Code injects into user records; such text is not
// conversation and is skipped (see searchable).
var injectedMarkers = []string{
	"This session is being continued from a previous conversation",
	"<task-notification>",
	"SYSTEM NOTIFICATION - NOT USER INPUT",
	"<fork-boilerplate>",
	"<command-name>",
	"<local-command-stdout>",
	"<local-command-caveat>",
	"Caveat: The messages below were generated",
}

const (
	interruptedPrefix = "[Request interrupted by user"
	reminderOpen      = "<system-reminder>"
	reminderClose     = "</system-reminder>"
	syntheticModel    = "<synthetic>"
)

// searchScope selects which records and blocks a search reads.
type searchScope struct {
	// tools adds tool calls and tool output.
	tools bool
	// mine restricts the search to what the user typed.
	mine bool
}

// searchHit is a session whose transcript contains every search term.
type searchHit struct {
	session session
	snippet string
}

// runFind searches transcript contents and relaunches the chosen sessions.
func runFind(terms []string, since string, scope searchScope, opts launchOptions) error {
	cutoff, err := parseSince(since, time.Now())
	if err != nil {
		return err
	}
	dir, err := claudeDir()
	if err != nil {
		return err
	}
	hits, err := searchTranscripts(filepath.Join(dir, "projects"), terms, cutoff, scope)
	if err != nil {
		return err
	}
	if len(hits) == 0 {
		fmt.Printf("No sessions since %s match %q.\n", since, strings.Join(terms, " "))
		return nil
	}

	items := make([]item, len(hits))
	for i, h := range hits {
		items[i] = item{session: h.session, snippet: h.snippet}
	}
	markLive(items)

	title := fmt.Sprintf("%q since %s: %d session(s)", strings.Join(terms, " "), since, len(items))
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

// parseSince accepts <N>h, <N>d or <N>m (hours, days, months) and returns now minus that span.
func parseSince(s string, now time.Time) (time.Time, error) {
	invalid := fmt.Errorf("invalid --since %q: use <N>h, <N>d or <N>m (hours, days, months)", s)
	if len(s) < 2 {
		return time.Time{}, invalid
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n <= 0 {
		return time.Time{}, invalid
	}
	switch s[len(s)-1] {
	case 'h':
		return now.Add(-time.Duration(n) * time.Hour), nil
	case 'd':
		return now.AddDate(0, 0, -n), nil
	case 'm':
		return now.AddDate(0, -n, 0), nil
	}
	return time.Time{}, invalid
}

// searchTranscripts scans top-level transcripts modified after cutoff, in parallel,
// and returns the matching sessions newest first. Superseded sessions resolve to
// the session that continued them.
func searchTranscripts(projectsDir string, terms []string, cutoff time.Time, scope searchScope) ([]searchHit, error) {
	paths, err := filepath.Glob(filepath.Join(projectsDir, "*", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	lowered := make([]string, len(terms))
	for i, t := range terms {
		lowered[i] = strings.ToLower(t)
	}

	jobs := make(chan string)
	var (
		mu   sync.Mutex
		hits []searchHit
		seen = map[string]bool{}
		wg   sync.WaitGroup
	)
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				snippet, ok := matchTranscript(p, lowered, scope)
				if !ok {
					continue
				}
				s, ok := resolveSession(p)
				if !ok {
					continue
				}
				mu.Lock()
				if !seen[s.ID] {
					seen[s.ID] = true
					hits = append(hits, searchHit{session: s, snippet: snippet})
				}
				mu.Unlock()
			}
		}()
	}
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.ModTime().After(cutoff) {
			jobs <- p
		}
	}
	close(jobs)
	wg.Wait()

	sort.Slice(hits, func(i, j int) bool { return hits[i].session.Modified.After(hits[j].session.Modified) })
	return hits, nil
}

// resolveSession reads the transcript metadata and follows continued-in links,
// which stay inside the same project directory.
func resolveSession(path string) (session, bool) {
	s, err := readTranscript(path)
	for range maxContinuedIn {
		if err != nil || s.ContinuedIn == "" || !sessionIDPattern.MatchString(s.ContinuedIn) {
			break
		}
		next, nextErr := readTranscript(filepath.Join(filepath.Dir(path), s.ContinuedIn+".jsonl"))
		if nextErr != nil {
			break // successor missing: the original is still resumable
		}
		s = next
	}
	if err != nil || s.Cwd == "" || !sessionIDPattern.MatchString(s.ID) {
		return s, false
	}
	return s, true
}

type messageRecord struct {
	Type              string `json:"type"`
	IsMeta            bool   `json:"isMeta"`
	IsCompactSummary  bool   `json:"isCompactSummary"`
	IsAPIErrorMessage bool   `json:"isApiErrorMessage"`
	Message           struct {
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type contentBlock struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	Input   json.RawMessage `json:"input"`
	Content json.RawMessage `json:"content"`
}

// matchTranscript reports whether the conversation text contains every term
// (already lowercased), returning a snippet around the first term's first hit.
func matchTranscript(path string, terms []string, scope searchScope) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()

	found := make([]bool, len(terms))
	remaining := len(terms)
	snippet := ""
	r := bufio.NewReaderSize(f, 64*1024)
	for remaining > 0 {
		line, err := r.ReadBytes('\n')
		if bytes.Contains(line, userTypeKey) || (!scope.mine && bytes.Contains(line, assistantTypeKey)) {
			for _, text := range messageTexts(line, scope) {
				lower := strings.ToLower(text)
				for i, t := range terms {
					if found[i] {
						continue
					}
					idx := strings.Index(lower, t)
					if idx < 0 {
						continue
					}
					found[i] = true
					remaining--
					if i == 0 {
						snippet = makeSnippet(text, lower, idx)
					}
				}
			}
		}
		if err != nil {
			break // io.EOF or a read error: either way, stop scanning this file
		}
	}
	return snippet, remaining == 0
}

// messageTexts extracts searchable text from a user/assistant record. Tool calls
// and tool output are included only with scope.tools; thinking is skipped, and
// so is text Claude Code injects (meta records, compaction summaries, command
// output, notifications, system reminders, synthetic and API error replies).
func messageTexts(line []byte, scope searchScope) []string {
	var rec messageRecord
	if json.Unmarshal(line, &rec) != nil {
		return nil
	}
	switch rec.Type {
	case "user":
		if rec.IsMeta || rec.IsCompactSummary {
			return nil
		}
		var out []string
		for _, text := range contentTexts(rec.Message.Content, scope.tools && !scope.mine) {
			if text = searchable(text); text != "" {
				out = append(out, text)
			}
		}
		return out
	case "assistant":
		if scope.mine || rec.IsAPIErrorMessage || rec.Message.Model == syntheticModel {
			return nil
		}
		return contentTexts(rec.Message.Content, scope.tools)
	}
	return nil
}

// searchable returns user text without system reminders, or "" when the text
// is harness output rather than something the user typed.
func searchable(text string) string {
	for _, m := range injectedMarkers {
		if strings.Contains(text, m) {
			return ""
		}
	}
	if strings.HasPrefix(text, interruptedPrefix) {
		return ""
	}
	return strings.TrimSpace(stripReminders(text))
}

// stripReminders removes every <system-reminder>...</system-reminder> block;
// an unclosed one runs to the end of the text.
func stripReminders(text string) string {
	for {
		start := strings.Index(text, reminderOpen)
		if start < 0 {
			return text
		}
		end := strings.Index(text[start:], reminderClose)
		if end < 0 {
			return text[:start]
		}
		text = text[:start] + text[start+end+len(reminderClose):]
	}
}

func contentTexts(raw json.RawMessage, includeTools bool) []string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []string{s}
	}
	var blocks []contentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return nil
	}
	var out []string
	for _, b := range blocks {
		switch {
		case b.Type == "text":
			out = append(out, b.Text)
		case !includeTools:
		case b.Type == "tool_use":
			out = append(out, string(b.Input))
		case b.Type == "tool_result":
			out = append(out, contentTexts(b.Content, true)...)
		}
	}
	return out
}

// makeSnippet cuts text around idx (an offset into lower) and strips control
// characters so transcript content cannot inject terminal escape sequences.
func makeSnippet(text, lower string, idx int) string {
	if len(lower) != len(text) {
		idx = 0 // lowercasing changed byte offsets; fall back to the start
	}
	start := max(0, idx-snippetBefore)
	for start > 0 && !utf8.RuneStart(text[start]) {
		start--
	}
	end := min(len(text), start+snippetMaxLen)
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end++
	}
	cut := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, text[start:end])
	cut = cleanTitle(cut)
	if start > 0 {
		cut = "…" + cut
	}
	return cut
}

var errNoTerms = errors.New("find needs at least one search term")
