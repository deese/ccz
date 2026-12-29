//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
)

// tmuxSession is the tmux session used when ccz is not run inside tmux.
const tmuxSession = "ccz"

// openSessions opens one tmux window per session. Inside tmux the windows are added
// to the current session; otherwise they go to a "ccz" session, which is then attached.
// By default claude is typed into the window's shell, so it gets job control (Ctrl+Z)
// and the shell remains after claude exits; with noShell it is the window's command.
func openSessions(claudePath string, sessions []session, opts launchOptions) error {
	if _, err := exec.LookPath("tmux"); err != nil {
		return fmt.Errorf("tmux not found in PATH: %w", err)
	}
	insideTmux := os.Getenv("TMUX") != ""
	sessionExists := insideTmux || exec.Command("tmux", "has-session", "-t", tmuxSession).Run() == nil

	var args []string
	for i, s := range sessions {
		if i > 0 {
			args = append(args, ";")
		}
		switch {
		case insideTmux:
			args = append(args, "new-window")
		case i == 0 && !sessionExists:
			args = append(args, "new-session", "-d", "-s", tmuxSession)
		default:
			args = append(args, "new-window", "-t", tmuxSession+":")
		}
		args = append(args, "-c", s.Cwd, "-n", tabTitle(s))
		if opts.noShell {
			args = append(args, claudePath, "--resume", s.ID)
			continue
		}
		// The window just created is the current one, so it receives the keys.
		sendKeys := []string{"send-keys"}
		if !insideTmux {
			sendKeys = append(sendKeys, "-t", tmuxSession+":")
		}
		args = append(args, ";")
		args = append(args, sendKeys...)
		args = append(args, "claude --resume "+s.ID, "Enter")
	}

	if opts.dryRun {
		printCommand("tmux", args)
		return nil
	}
	if out, err := exec.Command("tmux", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("tmux: %w: %s", err, out)
	}
	fmt.Printf("Launched %d session(s).\n", len(sessions))
	if insideTmux {
		return nil
	}

	attach := exec.Command("tmux", "attach-session", "-t", tmuxSession)
	attach.Stdin, attach.Stdout, attach.Stderr = os.Stdin, os.Stdout, os.Stderr
	return attach.Run()
}
