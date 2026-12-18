# Rex Resume

**Reboot without losing your place.** After a restart, a Rex update or a
crash, supported conversations and allowed programs come back in their panes.

![A tab before a restart with claude, codex, agy, pi, opencode and nvim panes; the saved sessions.json snapshot and settings.json; the same panes after the restart with claude --resume, codex resume, agy --conversation, pi --session, opencode --session and nvim src/cart/total.ts typed back in; made-up data](../docs/rex-resume.png)

| Was running | Comes back as |
| --- | --- |
| Claude Code | `claude --resume <session>`: the same conversation, restarted by Rex itself |
| Codex | `codex resume <thread>`: the same conversation, in the thread's folder |
| [Antigravity CLI](https://github.com/google-antigravity/antigravity-cli) | `agy --conversation <conversation>`: the same conversation, in its folder |
| Pi | `pi --session <file>`: the same session, in its folder |
| OpenCode | `opencode --session <session>`: the same session, in its folder |
| Cursor (`cursor-agent`) | `cursor-agent --resume <chat>`: the same chat, in its folder |
| nvim, less, htop, ssh and others | The same command, such as `nvim src/app.lua`, as your [settings](#settings) allow |
| A shell | A shell in the same folder |

There's nothing on screen and nothing to click.

**Try it:** add `require("extensions.rex-resume")` to `~/.config/rex/init.lua`
and run `rex config reload`. [Full install →](#install)

**On this page:** [How it works](#how-it-works) · [Settings](#settings) ·
[Agent restoration](#agents) · [Limits](#limits) ·
[Install](#install) · [Troubleshooting](#troubleshooting) · [Files](#files) ·
[Manual use](#manual-use) · [Tests](#tests)

## How it works

Rex brings back sessions, tabs and splits by itself, but not the programs
that ran in them. rex-resume fills that gap:

1. **It saves.** A second after anything changes (a layout, a label, a
   folder or the program in a pane), it writes a snapshot of every session:
   tabs, splits, labels, folders and each pane's command.
2. **It restores, once.** When Rex starts again, it waits until Rex has
   finished bringing sessions back: the list of sessions must stay the same
   for 3 seconds, at most 20 seconds in all. Then:
   - a session Rex didn't bring back is created from the snapshot;
   - in a session Rex did bring back, it finds each pane again: the tab by
     its label or place, the pane by its folder or place. Once the pane's
     shell is ready, it types the saved command, with a `cd` first when the
     folder differs.

A pane that's already running a program is left alone. A snapshot is only
used after a real restart, and the used one is kept as `sessions.json.prev`.

### Rex's own restart

Rex can also restart a program by itself, as soon as it starts, if the
program has [told it how](https://www.superlogical.com/rex/docs/features/session-restore)
and a trust rule allows the command. Claude Code does this on its own.
rex-resume helps the others:

| Agent | Who tells Rex | Trust rule |
| --- | --- | --- |
| Claude Code | Claude Code itself | Built into Rex |
| Codex, OpenCode | rex-resume, on their behalf | Built into Rex |
| agy | rex-resume, on its behalf | `agy --conversation <uuid>`, added by rex-resume |
| Cursor | rex-resume, on its behalf | `cursor-agent --resume <uuid>`, added by rex-resume |
| Pi | The bundled Pi extension, [when linked](../agents/README.md#pi) | `pi --session <file under ~/.pi/agent/sessions>`, added by rex-resume as `resume.trust.pi_file`. Rex's built-in `pi --session <uuid>` rule stays |

To report for a program, rex-resume reads the pane's report token from the
program's environment and writes a signed report to the pane. The token is
only used for that. A program that already reports for itself is left alone.

**Rex's answer.** Rex answers each report with a
`terminal.program_resume_changed` event, and rex-resume follows it: a trusted
report it chose needs no more reports; a rejected or untrusted one is logged
and not sent again, and the pane is typed back instead; after a clear or when
the program exits, the pane is typed back again. A report Rex ignores sends no
answer, so it's sent once more with the next save.

**Detect rules.** For programs that never report, rex-resume adds Rex
`detect` rules, so Rex restarts them itself: htop, btop, top, lazygit, tig
and k9s in every mode, and nvim, vim or vi with one file under your home and
ssh with one host in `allow_full` and `any_full`. Only programs your settings
allow get a rule, and none with `"native": "off"`. A settings change applies
to them with the next `rex config reload`. Everything else is typed back.

The snapshot marks the panes Rex will restart. After a restart, rex-resume
gives Rex up to 10 seconds in all to restart them, and types the saved
command only into those still at a shell. Typing stays the fallback for everything else: ordinary
programs like nvim or ssh, agents Rex didn't restart, and the sessions Rex
didn't bring back. A program that reports for itself, like Claude Code, is
left to Rex: nothing is typed for it.

To check a pane, run this in it:

```sh
rex block call -b "$REX_BLOCK" program_resume_records
```

`"trusted": true` means Rex will restart it.

## Settings

Settings are optional. They live in `settings.json` in this folder, which git
ignores. The file is read on every save, so an edit applies straight away.
If it isn't valid JSON, the defaults apply and a warning is logged.

```json
{
  "mode": "allow_full",
  "programs": ["nvim", "vim", "less", "htop", "codex", "agy", "pi", "opencode"]
}
```

`"native": "off"` stops rex-resume from reporting to Rex and waiting for it
([Rex's own restart](#rexs-own-restart)). It's `"prefer"` by default.

`mode` decides which programs come back, and how:

| `mode` | What comes back |
| --- | --- |
| `allow_full` (default) | Programs in `programs`, with their arguments: `nvim src/app.lua` |
| `allow_name` | Programs in `programs`, by name only: `nvim`. Their arguments are never read |
| `any_full` | Any program that isn't a shell, with its arguments. `programs` is ignored |

Without `programs`, the list is: nvim, vim, vi, nano, less, man, htop, btop,
top, watch, lazygit, tig, k9s, ssh, codex, agy, pi, opencode, cursor-agent and
agent.

Claude Code comes back through Rex, whatever the mode or the list.

An explicit `programs` array replaces the default list. Omit it to keep all
defaults, or use `[]` to bring back no programs. In `any_full`,
the list is ignored. Known Codex, agy, Pi, OpenCode and Cursor sessions use their resume
commands even in `allow_name`; that mode's name-only behavior applies to
ordinary programs and agents whose conversation has not been found.

### Arguments and privacy

Rex only tells the extension a program's name. The arguments come from `ps`,
and they're saved as plain text in the snapshot.

- In `allow_full`, ordinary program arguments are read only for programs on
  your list. In `allow_name`, ordinary programs are saved by name only.
- In `any_full`, every program's arguments are saved. A token passed on a
  command line ends up in the snapshot too.
- `ps` drops quotes, so a command line typed back could run differently:
  `ssh host 'cd /tmp && rm -rf build'` would run `rm` locally. So a command
  line comes back in full only when it holds nothing but letters, digits,
  spaces and `-._/:=@,+%~`; any other character, such as a quote, `$`, `;`,
  `&`, `|` or `*`, brings the program back by name only.

Agent discovery is separate: the Codex adapter can read its process command
line to find a resumed thread ID, even in `allow_name`.

## Agents

**Claude Code** tells Rex itself how to resume, so rex-resume leaves it alone.

**Codex** comes back with `codex resume <thread>`, in the thread's folder. The
thread is found as [agents/README.md](../agents/README.md#codex) describes.

**agy**, the Antigravity CLI, comes back with `agy --conversation
<conversation>`. The conversation is found as
[agents/README.md](../agents/README.md#antigravity-cli-agy) describes.

**Pi** comes back with `pi --session <file>`, found as
[agents/README.md](../agents/README.md#pi) describes. Linking the bundled Pi
extension makes sure the session is the pane's own.

**OpenCode** comes back with `opencode --session <session>`, found as
[agents/README.md](../agents/README.md#opencode) describes.

**Cursor** comes back with `cursor-agent --resume <chat>`, found as
[agents/README.md](../agents/README.md#cursor) describes. Either program name,
`cursor-agent` or `agent`, in `programs` allows it.

They only have a session after your first prompt. Until then, the save is
tried again every 5 seconds, up to 6 times, then every 30 seconds while the
agent runs, and their own command is saved in the meantime. For Cursor, whose
chat only exists after the first prompt, that's `cursor-agent`.

A Codex, agy, OpenCode or Cursor ID with anything but letters, digits, `-`
and `_` in it counts as not found, so it's never typed into a shell.

To have an agent's panes come back as plain shells, use `allow_full` or
`allow_name` and leave `codex`, `agy`, `pi`, `opencode`, or `cursor-agent`
and `agent`, out of `programs`.

## Limits

- A program comes back as it was started, not as you left it. nvim reopens
  its file, but not its buffers or undo history.
- Quitting a resumed program leaves you in the shell it was typed into.
- Claude Code only comes back in sessions Rex brings back itself. In a
  session rex-resume creates from the snapshot, its pane is a shell.
- raptorpack's sidecars and rex-crab-pond panes aren't saved. They reopen by
  themselves when a supported agent resumes, if you use them.
- Hub panes (`Hub: ` floats, and ones docked in a split) aren't saved, and
  nothing is typed into them. [raptorpack](../README.md#hub) brings Hub
  partners back itself, with their conversation and chat name.
- Agent Dashboard panes aren't saved, also in a split or a tab of their own.

## Install

Requires macOS, Rex 1.0.2 or later (older builds such as 0.1.0-preview.23
lack `rex.match` and then reject the whole config) and the CLI for each agent
you want to resume. Claude Code is optional when you only use Codex, agy, Pi,
OpenCode, Cursor or ordinary programs.

rex-resume doesn't need raptorpack. It needs only the `agents/` folder beside
it, so it runs from a checkout of the repository.

1. Clone the repository into Rex's config folder:

   ```sh
   git clone https://github.com/evgeny-golubev/raptorpack.git ~/.config/rex/extensions
   ```

   To keep the code somewhere else, clone it there and link the folder
   instead:

   ```sh
   git clone https://github.com/evgeny-golubev/raptorpack.git ~/Sites/raptorpack
   ln -s ~/Sites/raptorpack ~/.config/rex/extensions
   ```

   A checkout of rex-extensions 1.x works too: after a `git pull` it is this
   repository.

2. Add this line to `~/.config/rex/init.lua`:

   ```lua
   require("extensions.rex-resume")
   ```

3. Run `rex config reload`.

### Agent setup

| Agent | Setup for rex-resume | Notes |
| --- | --- | --- |
| **Claude Code** | None | Always restored regardless of `mode` or `programs`. Only reads `~/.claude/sessions/` (not `$CLAUDE_CONFIG_DIR`) |
| **Codex** | None | Included in default `programs`. Send one prompt so a thread exists. [Details →](../agents/README.md#codex) |
| **Antigravity CLI (`agy`)** | None | Included in default `programs`. Send one prompt so a conversation exists. [Details →](../agents/README.md#antigravity-cli-agy) |
| **Pi** | Optional: link `pi-rex-status.ts`. [Setup →](../agents/README.md#pi) | Included in default `programs`. Recommended so `--session`, `/resume` and multiple panes in one folder restore the right session |
| **OpenCode** | None | Included in default `programs`. Requires OpenCode 2.x; send one prompt so a session exists. [Details →](../agents/README.md#opencode) |
| **Cursor** | None | Included in default `programs`. Send one prompt so a chat exists. [Details →](../agents/README.md#cursor) |

It isn't a native Rex extension: the config line starts a separate `rex do`
watcher that reacts to Rex's events. Every config load starts one, and a new
one quits when another is already running. So after changing `watcher.lua`,
stop the old one first, or restart Rex Server:

```sh
pkill -f 'rex-resume/watcher\.lua'; rex config reload
```

### Upgrading from cc-resume

rex-resume used to be called cc-resume. Change the `require` line to the new
name, then run:

```sh
pkill -f 'cc-resume/watcher\.lua'; rex config reload
```

The snapshot stays where it was, so nothing is lost.

### Update

```sh
git -C ~/.config/rex/extensions pull
pkill -f 'rex-resume/watcher\.lua'; rex config reload
```

### Uninstall

1. Remove `require("extensions.rex-resume")` from `~/.config/rex/init.lua`.
2. Stop the watcher, then reload the config:

   ```sh
   pkill -f 'rex-resume/watcher\.lua'; rex config reload
   ```

The snapshots and `settings.json` stay, so adding the line back brings it all
back. Delete the checkout only when no other extension in it is loaded.

## Troubleshooting

| Symptom | What to check |
| --- | --- |
| Reloading config does not restore programs | Restoration happens once after a Rex server restart. Config reload starts the watcher but does not replay the snapshot in the current server. |
| A program returns as a shell | Check `mode` and `programs`. A custom array replaces the defaults, and shells themselves have no command to replay. |
| Codex, agy, Pi, OpenCode or Cursor starts a new conversation | Send a first prompt before restarting Rex so its conversation ID can be saved. Check [agent discovery](../agents/README.md) if the ID is still missing. |
| Claude does not resume with a custom config directory | The restoration lookup currently only reads `~/.claude/sessions/`. |
| An agent's record says `untrusted_reason` | Rex won't restart it, and rex-resume types it back instead. `no_rule` means no rule covers the command. See `rex config check` for the rules in force. |
| The watcher does not start | Inspect `tail -n 50 ~/.config/rex/state/sessions.log` and verify the install path and `require` line. |

Keep `sessions.json` and `sessions.json.prev` when diagnosing restoration;
the latter is the snapshot used on the last restore. See [Uninstall](#uninstall)
to disable the extension while preserving both snapshots and your settings.

## Files

| File | What's in it |
| --- | --- |
| `~/.config/rex/state/sessions.json` | The snapshot |
| `~/.config/rex/state/sessions.json.prev` | The snapshot used at the last restore |
| `~/.config/rex/state/sessions.json.bad` | A snapshot that wasn't valid JSON, moved aside instead of restored |
| `~/.config/rex/state/sessions.log` | Errors from starting the watcher |
| `settings.json`, in this folder | Your settings |
| `init.lua`, `watcher.lua`, `report.lua`, in this folder | The trust rules, the watcher, and the reports to Rex |

## Manual use

Run the watcher by hand, with a snapshot and settings of its own:

```sh
rex do --all ~/.config/rex/extensions/rex-resume/watcher.lua state=/tmp/x.json settings=/tmp/s.json
```

## Tests

```sh
rex do ~/.config/rex/extensions/rex-resume/test.lua
```

The tests fake Rex around a temporary folder. They don't touch live sessions
or the real snapshot.
