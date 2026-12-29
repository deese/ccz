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
  a `ccz` tmux session is created (or reused) and attached. `claude --resume` is typed
  into the window's shell, so `Ctrl+Z`/`fg` work, your aliases apply, and the window
  stays in the shell when `claude` exits. With `-no-shell` (or `CCZ_NO_SHELL=1`)
  `claude` runs directly in the window, which closes when it exits.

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
ccz find|f [--since 7d] [--all|--mine] [-p] [-dry-run] TERM...
                                     search conversation text and relaunch matches
ccz hook                             hook handler (reads the hook JSON on stdin)
ccz hook --install | --uninstall     add/remove the hook in the user settings.json
ccz save|s [name]                    snapshot all running sessions
ccz load|l [name|index] [-p] [-dry-run]
                                     relaunch a snapshot (default: newest)
ccz list|ls [--clean [--keep N]]     list snapshots, or delete them
```

### Search

`ccz find kafka consumer` lists the sessions whose conversation contains every term
(case-insensitive; terms may appear in different messages), newest first, with a
snippet around the first term. Check the ones to relaunch as usual.

- `--since` limits the search to transcripts modified in the last `<N>h`, `<N>d` or
  `<N>m` (hours, days, months). Default `7d`; `--since 12m` searches the last year.
- Only your prompts and Claude's replies are searched. `--mine` narrows that to your
  prompts. `--all` adds tool calls and tool output (file contents, command output),
  which matches far more and is noisier; it cannot be combined with `--mine`.
- Text Claude Code injects is skipped: meta records, compaction summaries, slash
  command output, notifications, interruption markers, `<system-reminder>` blocks,
  and synthetic or API error replies.
- Flags may go before or after the terms; use `--` before a term starting with `-`.
- A match in a session that was later continued (`continued-in`) relaunches the
  continuing session.
- Snippets come from your transcripts and may show anything you pasted, secrets
  included.

### Snapshots

`ccz save` records every Claude Code session running right now, so you can bring the
set back later even after closing the sessions cleanly (which removes them from the
hook registry). It does not need the hook and does not close anything.

- `ccz save work` names the snapshot; saving again with the same name replaces it.
  Names may contain letters, digits, `.`, `_` and `-`.
- `ccz load` opens the newest snapshot in the selector; `ccz load work` or
  `ccz load 2` (index from `ccz list`) pick another. Sessions already running are
  shown as `running` and left unchecked.
- `ccz list --clean` opens the selector to choose snapshots to delete;
  `ccz list --clean --keep 3` deletes all but the 3 newest without prompting.

| Flag       | Meaning                                                                 |
|------------|-------------------------------------------------------------------------|
| `-p`       | Windows only: run `claude` inside the default Windows Terminal profile's shell. Default comes from `CCZ_PROFILE` (`1`/`true`/`yes`/`on`); override with `-p=false`. Ignored on Linux. |
| `-no-shell` | Linux only: run `claude` directly as the tmux window's command instead of inside a shell. Default comes from `CCZ_NO_SHELL` (`1`/`true`/`yes`/`on`); override with `-no-shell=false`. Ignored on Windows. |
| `-dry-run` | Print the `wt`/`tmux` command instead of running it.                    |
| `--since`  | `find` only: time window, `<N>h`/`<N>d`/`<N>m` (default `7d`).          |
| `--all`    | `find` only: also search tool calls and tool output.                    |
| `--mine`   | `find` only: search only your prompts.                                  |

### Selector keys

| Key            | Action                                                   |
|----------------|----------------------------------------------------------|
| `↑` `↓` / `k` `j` | Move                                                  |
| `space`        | Toggle the current session                               |
| `a`            | Toggle all visible sessions                              |
| `/`            | Search title, path and ID (all space-separated terms must match) |
| `enter`        | Launch (or, in `list --clean`, delete) checked items (in search: keep filter) |
| `esc`          | Leave search and clear filter; clear filter; cancel      |
| `d`            | Discard checked sessions from the registry (restore mode) |
| `q` / `Ctrl+C` | Cancel                                                   |

Checked sessions stay checked when the filter changes; `enter` launches all of them.

## How it works

- **Registry**: `SessionStart` writes `<config>/ccz/sessions/<session_id>.json`;
  `SessionEnd` deletes it. `/exit`, `Ctrl+D` and closing the terminal tab all fire
  `SessionEnd`; a reboot or a killed process does not, so the entry survives.
- **Live detection** reads `<config>/sessions/<pid>.json`, which Claude Code keeps for
  each running process. Files of killed processes linger until the next `claude` start
  purges them, so each PID is verified to be alive; on Windows its creation time must
  also match the recorded `procStart`, which rules out reused PIDs. Because that purge
  happens on every `claude` start, these files cannot replace the hook for restoring
  after a reboot.
- **Restore mode** lists the surviving registry entries that are not running, all
  pre-checked, so a crashed or killed session is restorable without a reboot. Running
  sessions are hidden, because relaunching one would run two processes on one
  transcript. If live detection finds no running session at all, ccz falls back to the
  boot time: only sessions started before the last boot are pre-checked, newer ones
  are marked `may be running`.
- **Recent mode** marks running sessions as `running` (same fallback applies).
- **Snapshots** store the live sessions as JSON in `<config>/ccz/snapshots/`.
- **Recent mode** scans the top-level `*.jsonl` transcripts in `<config>/projects/`
  (subdirectories hold subagent data), newest first. Sessions superseded by another
  session (`continued-in`) are hidden.
- **Search** reads every top-level transcript modified within `--since`, in parallel,
  and matches the text of `user`/`assistant` records (thinking blocks are skipped).
  There is no index, so results are always current.
- **Titles**: the session name (`agent-name`), else the AI title, else the last prompt.
- **Working directory**: the first `cwd` recorded in the session, i.e. the launch
  directory. `--resume` must run there even if the session later changed directory.
- `CLAUDE_CONFIG_DIR` is honored; the default is `~/.claude`.

## Limitations

- Live detection depends on `<config>/sessions/<pid>.json`, also internal to Claude
  Code. If a future version stops writing it, `save` reports no running sessions and
  restore/recent fall back to the boot-time rule.
- The transcript format is internal to Claude Code and undocumented. Parsing is
  tolerant, but a future version may change field names and degrade titles or paths.
- `SessionEnd` hooks get little time while Claude Code exits. If the hook is killed
  before it deletes the entry, a cleanly closed session shows up as interrupted;
  discard it with `d`.
- In the boot-time fallback, boot time comes from system uptime. On Windows with Fast
  Startup, "Shut down" does not reset uptime ("Restart" does), so interrupted sessions
  appear unchecked with `may be running`.
- Sessions are relaunched with `claude --resume` only; original launch flags
  (`--model`, permission mode, `--add-dir`) are not restored.
- Windows Terminal and tmux both treat `;` as a command separator, so `;` in tab
  titles is replaced with `,`. Paths containing `;` are not supported.
