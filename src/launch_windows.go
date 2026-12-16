package main

import (
	"fmt"
	"os"
	"os/exec"
)

// openSessions opens one Windows Terminal tab per session in the most recent window.
// By default claude runs directly in the tab; with useProfile it runs inside the
// default profile's shell, so the tab stays in that shell after claude exits.
func openSessions(claudePath string, sessions []session, opts launchOptions) error {
	var profile wtProfile
	if opts.useProfile {
		p, ok := defaultWTProfile()
		if !ok {
			fmt.Fprintln(os.Stderr, "warning: default Windows Terminal profile not found; launching claude directly")
		}
		profile = p
	}

	args := []string{"-w", "0"}
	for i, s := range sessions {
		if i > 0 {
			args = append(args, ";")
		}
		args = append(args, "new-tab")
		if profile.GUID != "" {
			args = append(args, "-p", profile.GUID)
		}
		args = append(args, "-d", s.Cwd, "--title", tabTitle(s))

		var command []string
		if opts.useProfile {
			command = shellCommand(profile.Commandline, claudePath, s)
		}
		if command == nil {
			command = []string{claudePath, "--resume", s.ID}
		}
		args = append(args, command...)
	}
	if opts.dryRun {
		printCommand("wt", args)
		return nil
	}
	cmd := exec.Command("wt", args...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start wt: %w", err)
	}
	fmt.Printf("Launched %d session(s).\n", len(sessions))
	return cmd.Process.Release()
}
