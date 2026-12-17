package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/term"
)

type item struct {
	session session
	checked bool
	note    string
	// snippet, when set, is shown as a third line (find results).
	snippet string
}

type action int

const (
	actionCancel action = iota
	actionLaunch
	actionDiscard
)

const (
	headerLines  = 2
	footerLines  = 2
	fallbackCols = 100
	fallbackRows = 30
)

var errNotTerminal = errors.New("stdin is not a terminal")

// selectItems shows a checkbox list and returns the chosen action; enterLabel names
// what enter does (actionLaunch). The checked state is written back into items.
func selectItems(items []item, title, enterLabel string, allowDiscard bool) (action, error) {
	inFd, outFd := int(os.Stdin.Fd()), int(os.Stdout.Fd())
	if !term.IsTerminal(inFd) {
		return actionCancel, errNotTerminal
	}
	restoreVT, err := enableVTOutput()
	if err != nil {
		return actionCancel, err
	}
	defer restoreVT()
	oldState, err := term.MakeRaw(inFd)
	if err != nil {
		return actionCancel, err
	}
	defer term.Restore(inFd, oldState)

	out := bufio.NewWriter(os.Stdout)
	fmt.Fprint(out, "\x1b[?1049h\x1b[?25l") // alternate screen, hide cursor
	defer func() {
		fmt.Fprint(out, "\x1b[?25h\x1b[?1049l")
		out.Flush()
	}()

	help := "↑/↓ move  space toggle  a all  / search  enter " + enterLabel
	if allowDiscard {
		help += "  d discard"
	}
	help += "  q cancel"
	const searchHelp = "type to filter  ↑/↓ move  enter/esc done"

	linesPerItem := 2
	for _, it := range items {
		if it.snippet != "" {
			linesPerItem = 3
			break
		}
	}

	cursor, offset := 0, 0
	query, searching := "", false
	buf := make([]byte, 32)
	for {
		view := filterItems(items, query)
		cursor = max(0, min(cursor, len(view)-1))

		cols, rows, err := term.GetSize(outFd)
		if err != nil {
			cols, rows = fallbackCols, fallbackRows
		}
		visible := max(1, (rows-headerLines-footerLines)/linesPerItem)
		offset = clampOffset(cursor, offset, visible)
		footer := help
		if searching {
			footer = searchHelp
		}
		render(out, items, view, title, query, searching, footer, cursor, offset, visible, cols, linesPerItem == 3)
		out.Flush()

		n, err := os.Stdin.Read(buf)
		if err != nil {
			return actionCancel, err
		}
		key := string(buf[:n])

		// Navigation and Ctrl+C work in both modes.
		switch key {
		case "\x1b[A", "\x1bOA":
			cursor = max(0, cursor-1)
			continue
		case "\x1b[B", "\x1bOB":
			cursor = min(len(view)-1, cursor+1)
			continue
		case "\x03":
			return actionCancel, nil
		}

		if searching {
			switch key {
			case "\r", "\n":
				searching = false
			case "\x1b":
				searching, query = false, ""
			case "\x7f", "\b":
				if r := []rune(query); len(r) > 0 {
					query = string(r[:len(r)-1])
				}
			default:
				if isPrintable(key) {
					query += key
					cursor, offset = 0, 0
				}
			}
			continue
		}

		switch key {
		case "k":
			cursor = max(0, cursor-1)
		case "j":
			cursor = min(len(view)-1, cursor+1)
		case " ":
			if len(view) > 0 {
				items[view[cursor]].checked = !items[view[cursor]].checked
			}
		case "a":
			toggleAll(items, view)
		case "/":
			searching = true
		case "\r", "\n":
			return actionLaunch, nil
		case "d":
			if allowDiscard {
				return actionDiscard, nil
			}
		case "\x1b":
			// Esc clears an active filter first; a second Esc cancels.
			if query != "" {
				query = ""
				continue
			}
			return actionCancel, nil
		case "q":
			return actionCancel, nil
		}
	}
}

// filterItems returns the indices of items whose title, cwd or ID contain every
// space-separated term of the query (case-insensitive).
func filterItems(items []item, query string) []int {
	terms := strings.Fields(strings.ToLower(query))
	view := make([]int, 0, len(items))
	for i, it := range items {
		haystack := strings.ToLower(it.session.Title + " " + it.session.Cwd + " " + it.session.ID)
		if matchesAll(haystack, terms) {
			view = append(view, i)
		}
	}
	return view
}

func matchesAll(haystack string, terms []string) bool {
	for _, t := range terms {
		if !strings.Contains(haystack, t) {
			return false
		}
	}
	return true
}

// isPrintable rejects control characters and escape sequences.
func isPrintable(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return s != ""
}

func clampOffset(cursor, offset, visible int) int {
	if cursor < offset {
		return cursor
	}
	if cursor >= offset+visible {
		return cursor - visible + 1
	}
	return offset
}

func render(out *bufio.Writer, items []item, view []int, title, query string, searching bool, help string, cursor, offset, visible, cols int, showSnippet bool) {
	fmt.Fprint(out, "\x1b[H")
	writeLine(out, "\x1b[1m", fmt.Sprintf("%s (%d selected of %d)", title, countChecked(items), len(items)), cols)
	switch {
	case searching:
		writeLine(out, "\x1b[33m", fmt.Sprintf("/%s█  (%d match)", query, len(view)), cols)
	case query != "":
		writeLine(out, "\x1b[33m", fmt.Sprintf("filter: %s  (%d match, esc clears)", query, len(view)), cols)
	default:
		writeLine(out, "", "", cols)
	}

	end := min(len(view), offset+visible)
	for i := offset; i < end; i++ {
		it := items[view[i]]
		box := "[ ]"
		if it.checked {
			box = "[x]"
		}
		line := fmt.Sprintf(" %s %s  %s", box, it.session.Modified.Format("01-02 15:04"), it.session.Title)
		if it.note != "" {
			line += "  (" + it.note + ")"
		}
		style := ""
		if i == cursor {
			style = "\x1b[7m"
		}
		writeLine(out, style, line, cols)
		writeLine(out, "\x1b[2m", fmt.Sprintf("     %s  %s", it.session.Cwd, it.session.ID), cols)
		if showSnippet {
			writeLine(out, "\x1b[36m", "     "+it.snippet, cols)
		}
	}
	fmt.Fprint(out, "\x1b[J\r\n")
	writeLine(out, "\x1b[2m", help, cols)
}

// writeLine prints one styled line truncated to the terminal width.
func writeLine(out *bufio.Writer, style, text string, cols int) {
	fmt.Fprintf(out, "\x1b[2K%s%s\x1b[0m\r\n", style, truncate(text, cols-1))
}

func truncate(s string, width int) string {
	r := []rune(s)
	if width <= 0 || len(r) <= width {
		return s
	}
	return string(r[:width-1]) + "…"
}

func countChecked(items []item) int {
	n := 0
	for _, it := range items {
		if it.checked {
			n++
		}
	}
	return n
}

// toggleAll checks every visible item, or unchecks them if all are already checked.
func toggleAll(items []item, view []int) {
	all := true
	for _, i := range view {
		all = all && items[i].checked
	}
	for _, i := range view {
		items[i].checked = !all
	}
}

func checkedSessions(items []item) []session {
	var out []session
	for _, it := range items {
		if it.checked {
			out = append(out, it.session)
		}
	}
	return out
}
