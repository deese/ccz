// Command ccz restores Claude Code sessions that were interrupted (e.g. by a reboot)
// or lets you pick from the most recent ones, relaunching them in Windows Terminal tabs.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const usage = `Usage:
  ccz [-p] [-dry-run]                 pick interrupted sessions (no SessionEnd) and relaunch them
  ccz recent|r [-n N] [-p] [-dry-run] pick from the N most recent sessions (default 10)
  ccz hook                            Claude Code SessionStart/SessionEnd hook (JSON on stdin)
  ccz hook --install | --uninstall    add/remove the hook in the user settings.json
  ccz find|f [--since 7d] [--all|--mine] [-p] [-dry-run] TERM...
                                      search conversation text (all terms, any case)
                                      since <N>h, <N>d or <N>m (hours, days, months)
  ccz save|s [name]                   snapshot all running sessions (same name replaces)
  ccz load|l [name|index] [-p] [-dry-run]
                                      relaunch a snapshot (default: newest)
  ccz list|ls [--clean [--keep N]]    list snapshots; --clean deletes (TUI, or keep N newest)

  -p        Windows: run claude inside the default Windows Terminal profile's shell
            instead of directly. Default from CCZ_PROFILE=1; override with -p=false.
  -no-shell Linux: run claude directly as the tmux window's command instead of inside
            a shell (no Ctrl+Z; the window closes when claude exits). Default from
            CCZ_NO_SHELL=1; override with -no-shell=false.
  -dry-run  print the wt/tmux command instead of running it
  --all     find: also search tool calls and tool output
  --mine    find: only search what you typed
`

const (
	defaultRecent = 10
	envProfile    = "CCZ_PROFILE"
	envNoShell    = "CCZ_NO_SHELL"
)

// launchOptions controls how selected sessions are relaunched.
type launchOptions struct {
	dryRun     bool
	useProfile bool
	noShell    bool
}

func addLaunchFlags(fs *flag.FlagSet) *launchOptions {
	opts := &launchOptions{}
	fs.BoolVar(&opts.dryRun, "dry-run", false, "print the wt/tmux command instead of running it")
	fs.BoolVar(&opts.useProfile, "p", envBool(envProfile), "run claude inside the default terminal profile's shell")
	fs.BoolVar(&opts.noShell, "no-shell", envBool(envNoShell), "run claude directly in the tmux window, without a shell")
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	return opts
}

// parseWithPositional parses flags placed before and after one optional positional
// argument.
func parseWithPositional(fs *flag.FlagSet, args []string) (string, error) {
	positionals := parseInterspersed(fs, args)
	switch len(positionals) {
	case 0:
		return "", nil
	case 1:
		return positionals[0], nil
	}
	return "", fmt.Errorf("unexpected arguments: %s", strings.Join(positionals[1:], " "))
}

// parseInterspersed parses flags mixed with positional arguments (Go's flag
// package stops at the first non-flag). Everything after "--" is positional.
func parseInterspersed(fs *flag.FlagSet, args []string) []string {
	var tail []string
	for i, a := range args {
		if a == "--" {
			args, tail = args[:i], args[i+1:]
			break
		}
	}
	var positionals []string
	for {
		_ = fs.Parse(args)
		if fs.NArg() == 0 {
			break
		}
		positionals = append(positionals, fs.Arg(0))
		args = fs.Args()[1:]
	}
	return append(positionals, tail...)
}

func envBool(name string) bool {
	switch strings.ToLower(os.Getenv(name)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ccz:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cmd := ""
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}

	switch cmd {
	case "hook":
		fs := flag.NewFlagSet("hook", flag.ExitOnError)
		install := fs.Bool("install", false, "add the ccz hooks to the user settings.json")
		uninstall := fs.Bool("uninstall", false, "remove the ccz hooks from the user settings.json")
		fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
		_ = fs.Parse(args)
		switch {
		case *install && *uninstall:
			return errors.New("use either --install or --uninstall")
		case *install || *uninstall:
			return runHookInstall(*install)
		}
		// A hook must never break Claude Code: report on stderr, always exit 0.
		if err := runHook(os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, "ccz hook:", err)
		}
		return nil
	case "", "restore":
		fs := flag.NewFlagSet("restore", flag.ExitOnError)
		opts := addLaunchFlags(fs)
		_ = fs.Parse(args)
		return runRestore(*opts)
	case "recent", "r":
		fs := flag.NewFlagSet("recent", flag.ExitOnError)
		n := fs.Int("n", defaultRecent, "number of sessions to list")
		opts := addLaunchFlags(fs)
		_ = fs.Parse(args)
		if *n <= 0 {
			return fmt.Errorf("invalid -n value: %d", *n)
		}
		return runRecent(*n, *opts)
	case "find", "f":
		fs := flag.NewFlagSet("find", flag.ExitOnError)
		since := fs.String("since", defaultSince, "only sessions active within <N>h, <N>d or <N>m")
		all := fs.Bool("all", false, "also search tool calls and tool output")
		mine := fs.Bool("mine", false, "only search what you typed")
		opts := addLaunchFlags(fs)
		terms := parseInterspersed(fs, args)
		if len(terms) == 0 {
			return errNoTerms
		}
		if *all && *mine {
			return errors.New("use either --all or --mine")
		}
		return runFind(terms, *since, searchScope{tools: *all, mine: *mine}, *opts)
	case "save", "s":
		fs := flag.NewFlagSet("save", flag.ExitOnError)
		fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
		_ = fs.Parse(args)
		if fs.NArg() > 1 {
			return errors.New("save takes at most one snapshot name")
		}
		return runSave(fs.Arg(0))
	case "load", "l":
		fs := flag.NewFlagSet("load", flag.ExitOnError)
		opts := addLaunchFlags(fs)
		ref, err := parseWithPositional(fs, args)
		if err != nil {
			return err
		}
		return runLoad(ref, *opts)
	case "list", "ls":
		fs := flag.NewFlagSet("list", flag.ExitOnError)
		clean := fs.Bool("clean", false, "delete snapshots (checkbox TUI, or --keep N)")
		keep := fs.Int("keep", -1, "with --clean: keep the N newest snapshots, delete the rest")
		fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
		_ = fs.Parse(args)
		if *keep >= 0 && !*clean {
			return errors.New("--keep requires --clean")
		}
		return runList(*clean, *keep)
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown command: %s", cmd)
	}
}

// claudeDir honors CLAUDE_CONFIG_DIR, falling back to ~/.claude.
func claudeDir() (string, error) {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude"), nil
}

func registryDir() (string, error) {
	dir, err := claudeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ccz", "sessions"), nil
}
