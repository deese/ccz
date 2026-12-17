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

  -p        Windows: run claude inside the default Windows Terminal profile's shell
            instead of directly. Default from CCZ_PROFILE=1; override with -p=false.
  -dry-run  print the wt/tmux command instead of running it
`

const (
	defaultRecent = 10
	envProfile    = "CCZ_PROFILE"
)

// launchOptions controls how selected sessions are relaunched.
type launchOptions struct {
	dryRun     bool
	useProfile bool
}

func addLaunchFlags(fs *flag.FlagSet) *launchOptions {
	opts := &launchOptions{}
	fs.BoolVar(&opts.dryRun, "dry-run", false, "print the wt/tmux command instead of running it")
	fs.BoolVar(&opts.useProfile, "p", envBool(envProfile), "run claude inside the default terminal profile's shell")
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	return opts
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
