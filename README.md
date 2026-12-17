# ccz

Restore Claude Code sessions after a reboot, or pick any recent session and relaunch it.

Closing a Claude Code process does not lose the conversation: transcripts stay in
`~/.claude/projects/`. What is lost after a reboot is *which* sessions were open and
where. `ccz` tracks that with a `SessionStart`/`SessionEnd` hook and relaunches the
selected sessions with `claude --resume <id>`, one tab per session:

- **Windows**: Windows Terminal tabs (`wt`). By default `claude` runs directly in the
  tab, which closes when `claude` exits. With `-p` (or `CCZ_PROFILE=1`) it runs inside
  the shell of your default Windows Terminal profile, so the tab stays in that shell
  afterwards and your profile script is loaded. For PowerShell profiles, a
  `-File <script>` in the profile command line is dot-sourced before `claude` starts;
  `cmd` uses `/k`. Other shells (WSL, Git Bash…) fall back to running `claude` directly.
- **Linux**: tmux windows. Inside tmux they are added to the current session; otherwise
  a `ccz` tmux session is created (or reused) and attached.

Single static binary, no runtime dependencies besides `claude` and `wt`/`tmux`.

## Install

Download the zip for your platform from the releases page, verify it against
`SHA256SUMS`, and put `ccz` (`ccz.exe`) somewhere in your `PATH`.

Build from source (Go version per `src/go.mod`):

```sh
cd src
go build -trimpath -ldflags="-s -w" -o ccz .
```

## Hook setup

```sh
ccz hook --install     # add the SessionStart/SessionEnd hooks
ccz hook --uninstall   # remove them
```

Both edit your user settings (`~/.claude/settings.json`, or
`$CLAUDE_CONFIG_DIR/settings.json`) in place:

- Only the ccz entries under `hooks.SessionStart` and `hooks.SessionEnd` change; other
  hooks and settings are kept, in their original order.
- The hook command is the absolute path of the `ccz` binary you ran, with forward
  slashes (Claude Code runs hooks through a POSIX shell, Git Bash on Windows).
- `--install` first removes any existing ccz hook, so re-running it after moving the
  binary updates the path. Running it twice is a no-op.
- The previous file is saved as `settings.json.ccz.bak`; invalid JSON is never
  overwritten.
- Running sessions keep the hooks they started with; restart them to be tracked.

To configure it by hand instead, merge this into the same file:

```json
{
  "hooks": {
    "SessionStart": [
      { "hooks": [{ "type": "command", "command": "ccz hook" }] }
    ],
    "SessionEnd": [
      { "hooks": [{ "type": "command", "command": "ccz hook" }] }
    ]
  }
}
```

Use an absolute path (e.g. `D:/Tools/bin/ccz.exe hook`) if `ccz` is not in the `PATH`
seen by Claude Code. Sessions started before the hook was installed are not tracked;
use `ccz recent` for those.

## Usage

```text
ccz [-p] [-dry-run]                  pick interrupted sessions and relaunch them
ccz recent|r [-n N] [-p] [-dry-run]  pick from the N most recent sessions (default 10)
ccz hook                             hook handler (reads the hook JSON on stdin)
ccz hook --install | --uninstall     add/remove the hook in the user settings.json
```

| Flag       | Meaning                                                                 |
|------------|-------------------------------------------------------------------------|
| `-p`       | Windows only: run `claude` inside the default Windows Terminal profile's shell. Default comes from `CCZ_PROFILE` (`1`/`true`/`yes`/`on`); override with `-p=false`. Ignored on Linux. |
| `-dry-run` | Print the `wt`/`tmux` command instead of running it.                    |

### Selector keys

| Key            | Action                                                   |
|----------------|----------------------------------------------------------|
| `↑` `↓` / `k` `j` | Move                                                  |
| `space`        | Toggle the current session                               |
| `a`            | Toggle all visible sessions                              |
| `/`            | Search title, path and ID (all space-separated terms must match) |
| `enter`        | Launch checked sessions (in search: keep filter)         |
| `esc`          | Leave search and clear filter; clear filter; cancel      |
| `d`            | Discard checked sessions from the registry (restore mode) |
| `q` / `Ctrl+C` | Cancel                                                   |

Checked sessions stay checked when the filter changes; `enter` launches all of them.

## How it works

- **Registry**: `SessionStart` writes `<config>/ccz/sessions/<session_id>.json`;
  `SessionEnd` deletes it. `/exit`, `Ctrl+D` and closing the terminal tab all fire
  `SessionEnd`; a reboot or a killed process does not, so the entry survives.
- **Restore mode** lists the surviving entries. Sessions started before the last boot
  are pre-checked; newer ones are marked `may be running` and left unchecked, because
  relaunching a live session would run two processes on one transcript.
- **Recent mode** scans the top-level `*.jsonl` transcripts in `<config>/projects/`
  (subdirectories hold subagent data), newest first. Sessions superseded by another
  session (`continued-in`) are hidden.
- **Titles**: the session name (`agent-name`), else the AI title, else the last prompt.
- **Working directory**: the first `cwd` recorded in the session, i.e. the launch
  directory. `--resume` must run there even if the session later changed directory.
- `CLAUDE_CONFIG_DIR` is honored; the default is `~/.claude`.

## Limitations

- The transcript format is internal to Claude Code and undocumented. Parsing is
  tolerant, but a future version may change field names and degrade titles or paths.
- `SessionEnd` hooks get little time while Claude Code exits. If the hook is killed
  before it deletes the entry, a cleanly closed session shows up as interrupted;
  discard it with `d`.
- Boot time comes from system uptime. On Windows with Fast Startup, "Shut down" does
  not reset uptime ("Restart" does), so interrupted sessions appear unchecked with
  `may be running`.
- Sessions are relaunched with `claude --resume` only; original launch flags
  (`--model`, permission mode, `--add-dir`) are not restored.
- Windows Terminal and tmux both treat `;` as a command separator, so `;` in tab
  titles is replaced with `,`. Paths containing `;` are not supported.
