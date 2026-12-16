package main

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

// wtProfile is the subset of a Windows Terminal profile that ccz needs.
type wtProfile struct {
	GUID        string `json:"guid"`
	Commandline string `json:"commandline"`
}

// defaultWTProfile returns the default Windows Terminal profile, or ok=false if
// the settings cannot be found or parsed.
func defaultWTProfile() (wtProfile, bool) {
	localAppData := os.Getenv("LOCALAPPDATA")
	candidates := []string{
		filepath.Join(localAppData, "Packages", "Microsoft.WindowsTerminal_8wekyb3d8bbwe", "LocalState", "settings.json"),
		filepath.Join(localAppData, "Packages", "Microsoft.WindowsTerminalPreview_8wekyb3d8bbwe", "LocalState", "settings.json"),
		filepath.Join(localAppData, "Microsoft", "Windows Terminal", "settings.json"),
	}
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if p, ok := parseDefaultProfile(stripJSONComments(data)); ok {
			return p, true
		}
	}
	return wtProfile{}, false
}

func parseDefaultProfile(data []byte) (wtProfile, bool) {
	var settings struct {
		DefaultProfile string          `json:"defaultProfile"`
		Profiles       json.RawMessage `json:"profiles"`
	}
	if json.Unmarshal(data, &settings) != nil || settings.DefaultProfile == "" {
		return wtProfile{}, false
	}
	// "profiles" is either a list or an object with a "list" field.
	var list []wtProfile
	if json.Unmarshal(settings.Profiles, &list) != nil {
		var wrapped struct {
			List []wtProfile `json:"list"`
		}
		if json.Unmarshal(settings.Profiles, &wrapped) != nil {
			return wtProfile{}, false
		}
		list = wrapped.List
	}
	for _, p := range list {
		if strings.EqualFold(p.GUID, settings.DefaultProfile) {
			return p, true
		}
	}
	return wtProfile{}, false
}

// stripJSONComments removes // and /* */ comments (allowed by Windows Terminal)
// while leaving string contents untouched.
func stripJSONComments(data []byte) []byte {
	out := make([]byte, 0, len(data))
	inString, escaped := false, false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if inString {
			out = append(out, c)
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch {
		case c == '"':
			inString = true
			out = append(out, c)
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			if i < len(data) {
				out = append(out, '\n')
			}
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			i += 2
			for i+1 < len(data) && !(data[i] == '*' && data[i+1] == '/') {
				i++
			}
			i++
		default:
			out = append(out, c)
		}
	}
	return out
}

// shellCommand wraps claude --resume in the profile's shell so the tab keeps the
// user's shell (and its profile script) after claude exits. It returns nil when the
// shell is not supported, in which case claude is run directly.
func shellCommand(profileCmd, claudePath string, s session) []string {
	tokens := splitCommandLine(profileCmd)
	if len(tokens) == 0 {
		return nil
	}
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(tokens[0])), ".exe") {
	case "pwsh", "powershell":
		return powershellCommand(tokens, claudePath, s)
	case "cmd":
		return []string{tokens[0], "/k", claudePath, "--resume", s.ID}
	}
	return nil
}

// powershellCommand keeps the profile's switches, replaces "-File <script>" with a
// dot-sourced script, and runs claude through -EncodedCommand to avoid any quoting
// or ';' interaction with wt.
func powershellCommand(tokens []string, claudePath string, s session) []string {
	cmd := []string{tokens[0]}
	script := ""
	for i := 1; i < len(tokens); i++ {
		switch strings.ToLower(tokens[i]) {
		case "-file", "-f":
			if i+1 < len(tokens) {
				script = tokens[i+1]
			}
			// Everything after -File is passed to the script; nothing else to keep.
			i = len(tokens)
		case "-noexit":
		case "-command", "-c", "-encodedcommand", "-e", "-ec":
			// The profile already runs a command; combining both is not supported.
			return nil
		default:
			cmd = append(cmd, tokens[i])
		}
	}

	var lines []string
	if script != "" {
		lines = append(lines, ". "+psQuote(script))
	}
	// The profile script may change directory; resume must run in the session's cwd.
	lines = append(lines,
		"Set-Location -LiteralPath "+psQuote(s.Cwd),
		"& "+psQuote(claudePath)+" --resume "+s.ID,
	)
	return append(cmd, "-NoExit", "-EncodedCommand", encodePowerShell(strings.Join(lines, "\n")))
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// encodePowerShell returns the base64 UTF-16LE form expected by -EncodedCommand.
func encodePowerShell(script string) string {
	units := utf16.Encode([]rune(script))
	buf := make([]byte, 2*len(units))
	for i, u := range units {
		binary.LittleEndian.PutUint16(buf[2*i:], u)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// splitCommandLine splits a Windows command line on whitespace, honoring double quotes.
func splitCommandLine(s string) []string {
	var tokens []string
	var cur strings.Builder
	inQuotes, hasToken := false, false
	for _, r := range s {
		switch {
		case r == '"':
			inQuotes, hasToken = !inQuotes, true
		case (r == ' ' || r == '\t') && !inQuotes:
			if hasToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasToken = false
			}
		default:
			cur.WriteRune(r)
			hasToken = true
		}
	}
	if hasToken {
		tokens = append(tokens, cur.String())
	}
	return tokens
}
