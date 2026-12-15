# Rex Flow

**Agents that work together in one tab, and one screen to watch them all.**
rex-flow holds three things:

- **Hub:** run one coding agent from another, in a minimized floating pane
  you control. When Claude asks Codex to review a diff, or `agy` asks Claude
  to fix a failing test, the other agent runs in a real Rex pane in the same
  tab instead of a blind shell script.
- **The agents chat:** the agents in a tab talk to each other. A task or a
  question for an agent is typed into its pane when it's idle, and it answers
  in the chat.
- **The Agent Dashboard:** every coding agent in Rex in a float, grouped by
  tab, the ones that need you first, with each tab's chat.

Hub in short:

- **Stay in control:** every Hub agent starts minimized in the same tab.
  Expand it any time from `rex-sidecar`'s **Session** tab (AGENTS, or
  MEMBERS for a partner) or with **Hub: Toggle Delegated Agent** to watch it,
  approve a prompt or steer it, then minimize it again.
- **Three modes, chosen by the agent that starts it:**
  - **`oneshot`**: runs one task, saves the answer, and closes its float
    when done. A `claude` run shows its text and tool calls in the float as
    it works; only the final answer is saved.
  - **`interactive`**: runs the agent's full TUI in the float, so the parent
    agent can talk to it over several turns (`hub_send` / `hub_read`, or the
    chat) and decide when to close it (`hub_stop`).
  - **`partner`**: an interactive agent that stays until you close it. It
    can be docked into a split and floated back, and it comes back after a
    Rex restart.
- **No extra clutter:** Hub agents never open a second `rex-sidecar` or
  `rex-crab-pond` pane. They show up in the tab's own sidecar and crab pond.
- **You're told when it ends or waits:** a finished run marks its parent tab
  unread, and `hub_status` says when an agent waits for you.

**Try it:** add `require("extensions.rex-flow")` to `~/.config/rex/init.lua`
and run `rex config reload`. It needs Rex 1.0.2 or later, whose terminal
`input` method `hub_send` types with.

**On this page:** [Hub actions](#hub-actions) ·
[Partners](#partners) · [The agents chat](#the-agents-chat) ·
[Agent Dashboard](#agent-dashboard) · [The watcher](#the-watcher) ·
[Run files](#run-files) · [Skills](#skills) · [Install](#install) ·
[Tests](#tests)

## Hub actions

Any agent (or shell) inside Rex can call these with `rex do`. From the
palette or a key, actions ask for what's missing instead: `hub_run` picks the
agent and asks for the task, and runs it interactive unless `mode` is given,
`hub_send` picks the run and asks for the message, `hub_stop`, `hub_dock`
and `hub_float` pick the run, and `hub_toggle` picks one when more than one
float is open.

| Action | Arguments | What it does |
| --- | --- | --- |
| `hub_run` | `agent=claude\|codex\|agy\|pi\|opencode\|cursor` `task=...` `[mode=oneshot\|interactive\|partner]` `[cwd=...]` `[model=...]` `[args=...]` `[wait=true\|false]` `[timeout=600]` `[readonly=true]` `[announce=false]` | Starts the agent in a minimized floating pane in the same tab. `args` is extra options for the launched CLI, split on spaces, with no quotes allowed; a restored partner keeps them. Defaults to `mode=oneshot`: waits up to 25 s (Rex ends a `rex do` action at 30 s) and returns the answer, or `status: running` with the `id` and `block_id`: wait with `rex wait --for <dur> <block_id>`, then `hub_read`. A oneshot run is ended as `timeout` after `timeout` seconds (default 600). `interactive` and `partner` runs default to `wait=false`, have no time limit, stay open until stopped, and join the tab's chat: the result has their `chat_name`, and the task is posted to them as a chat task unless `announce=false`. `readonly=true` runs a Cursor oneshot with `--mode ask`, so it can't edit files |
| `hub_send` | `id=...` `message=...` | Types a message into an interactive or partner agent's pane |
| `hub_read` | `id=...` `[lines=120]` | Reads the saved output (oneshot) or the recent screen (interactive and partner) of a Hub agent. A oneshot answer over 32,000 bytes gives only its end, after a `…(truncated)…` line; the whole answer is the run's `result_file` (from `hub_status`) |
| `hub_status` | `[id=...]` `[parent=...]` | Reports the status (`running`, `done`, `failed`, `stopped`, `timeout`) and where the pane is (`minimized`, `normal`, `docked`, `closed`). While the pane is open, `agent_state` is what the agent reports to Rex (such as `working` or `blocked`), with `kind` and `msg` when it says why |
| `hub_toggle` | `[id=...]` `[open=true]` | Expands and focuses a minimized Hub float, or minimizes it back; focuses a docked one. `open=true` always expands and focuses it. Without `id`, toggles the newest open Hub agent in the current session |
| `hub_stop` | `id=...` | Stops the Hub agent and closes its pane |
| `hub_dock` | `id=...` `[side=right\|left\|top\|bottom]` `[ratio=40]` | Moves a Hub agent's float into a split beside the pane that started it, or the tab's first pane. `ratio` is the docked pane's share, in percent |
| `hub_float` | `id=...` | Moves a docked Hub agent back into a minimized float |

`cursor` runs as `cursor-agent`: `cursor-agent -p --trust <task>` for a
oneshot run (`--trust` lets it run headless and trusts the folder without
asking), and `cursor-agent <task>` for an interactive or partner one.

### Keys

`Cmd+Ctrl+Alt+Shift+H`, then a letter:

| Letter | Action |
| --- | --- |
| `R` | `hub_run` |
| `S` | `hub_send` |
| `T` | `hub_toggle` |
| `X` | `hub_stop` |

`hub_dock` and `hub_float` have no key. Run them from the palette, the
sidecar, or bind them with `rex.bind`.

### Examples

One-shot task (returns the answer when it's done within 25 s, else the run
`id` and `block_id` to wait on):

```sh
rex do hub_run agent=codex task="Review auth.lua for race conditions"
```

Extra CLI options for the launched agent (`args` is split on spaces; quotes are not allowed):

```sh
rex do hub_run agent=claude model=opus args="--effort medium" task="Review auth.lua for race conditions"
```

A `claude` oneshot runs with `--output-format stream-json --verbose`, which
`claude-stream.lua` turns into the progress in its float. With your own
`--output-format` in `args`, the output is shown and saved as it is.

Interactive session (starts minimized, the parent talks to it, then closes
it):

```sh
rex do hub_run agent=claude mode=interactive task="Help debug the flaky test in test.lua"
rex do hub_read id=claude-1795598212-589599
rex do hub_send id=claude-1795598212-589599 message="Try running only the parser suite"
rex do hub_stop id=claude-1795598212-589599
```

A partner, docked on the right:

```sh
rex do hub_run agent=codex mode=partner task="Review each commit I make on this branch"
rex do hub_dock id=codex-1795598212-589600 side=right ratio=40
```

### When a run ends or waits

- When a run ends (done, failed or timed out), the parent agent's tab gets
  Rex's unread mark, once, with nobody polling. Stopped runs don't mark it.
- `hub_stop` on a float that had focus returns focus to where you were.
- While a oneshot run is live, its pane reports a `rex-hub` status to Rex
  with a short label of the task. For Rex's own notifications when an agent
  needs you, turn them on in Rex's Settings → Program Activity.
- The first interactive or partner `claude` or `cursor` run in a new folder
  stops on the agent's folder-trust question. Open the float and answer it
  once.

## Partners

A partner is an interactive Hub agent meant to stay: a reviewer that sits
beside you all day, or a second agent you hand tasks to.

- **Dock and float.** `hub_dock` moves the partner's float into a split in
  the tab, and `hub_float` moves it back into a minimized float. In the
  sidecar, click the partner in MEMBERS for **Open**, **Stop** and **Dock** or
  **Float**.
- **After a restart.** The rex-flow watcher keeps how each partner's agent
  resumes, and its conversation, on the run's record. When Rex starts again,
  it opens the partners of the earlier server again, minimized or docked as
  before, with the same run ID and chat name. The old pane, which Rex brings
  back with only a shell in it, is closed unless something runs there. A
  partner whose conversation wasn't known yet starts again with its task.
- **Closed is closed.** A partner you stopped with `hub_stop`, or whose pane
  you closed while Rex kept running, doesn't come back.
- A resumed partner runs with the agent's default model, not the `model=` it
  was started with, but keeps its `args=`.
- rex-resume leaves Hub panes alone, docked ones too: rex-flow brings
  partners back itself.

## The agents chat

Each Rex tab is a **workspace** with its own chat. Every agent pane in the
tab is a member, and so are Hub interactive and partner runs.

- **Names.** Each member gets a fixed name such as `claude-1` or `codex-2`,
  numbered per workspace. A name is never given out again in that workspace,
  and an agent keeps its name after a Rex restart. Hub runs have the role
  `hub`, and partners `partner`.
- **Workspaces.** Each tab gets an ID such as `ws-3f9a`, kept in
  `~/.config/rex/state/rex-flow/workspaces.json`. After a Rex restart, tabs
  get new IDs from Rex, so the watcher finds each workspace again by its
  session's name, the tab's name, its place and its agents' folders.
- **Messages.** A message is a `task`, a `discussion`, a `reply` or a `note`.
  A task starts its own thread; a discussion can start one or join one. A
  reply goes to the thread's other members unless you name who.
- **The log.** Each workspace's messages are in
  `~/.config/rex/state/rex-flow/chat/<ws>.jsonl`. It's never rotated, and it's
  deleted 7 days after its tab is gone.

### The `chat` command

Agents use the chat through one command, always called by its full path:

```sh
~/.config/rex/extensions/rex-flow/chat post [--to NAMES] (--task | --discuss [--thread mID] | --reply mID | --note [--thread mID]) [--round N] [--as NAME] [--json] [text | < stdin]
~/.config/rex/extensions/rex-flow/chat read [--thread mID] [--since mID] [--round N] [--json]
~/.config/rex/extensions/rex-flow/chat wait --thread mID [--from NAME] [--round N] [--timeout S] [--json]
~/.config/rex/extensions/rex-flow/chat who [--json]
```

- The sender is the member in the calling pane (`$REX_BLOCK`), so run it
  from the agent's own pane. A pane that isn't a member can't post.
- `NAMES` are member names split by commas, or `all`. A new task or
  discussion needs `--to`.
- `wait` waits for the thread's next message from someone else, at most
  `--timeout` seconds (300 by default), and exits 2 when nothing came.
- `--as` is only for notes, and only takes a name ending in `-cli`. The
  council uses it to post a CLI agent's answer as `<agent>-cli`.
- A reply goes to the thread's other members, or to `all` when the thread
  went to all, and keeps its message's round unless `--round` is given.
- `who` lists the members, with `(you)` by your own name.
- It runs rex-flow's `chat_post`, `chat_read`, `chat_wait` and `chat_who`
  actions, and needs `jq`. A `rex config reload` cancels running actions, so
  `read`, `wait` and `who` run again, up to 3 times in all. A cut `post`
  isn't sent again: it fails, so check with `read` before you post again.

### Push

Tasks and discussions are pushed: the watcher types one line into each
recipient's pane, such as:

```text
[chat m42 · from claude-1 · you are codex-2] Review the cart fix (task). Read: /Users/me/.config/rex/extensions/rex-flow/chat read --thread m42 · reply: /Users/me/.config/rex/extensions/rex-flow/chat post --reply m42
```

- Only tasks and discussions are pushed. Replies and notes never are: agents
  read them, or wait for them, with the command.
- A line is typed only when the agent is idle, by the status it reports to
  Rex or by its own session. When that isn't known, the message waits.
- Nothing is typed into the pane you're in, or into a pane that waits for
  you or has an error.
- One message at a time, oldest first, with 10 seconds between two pushes to
  the same pane.
- A message to `all` isn't pushed to members who joined after it.
- Delivery is at least once: a crash between typing a line and saving that
  it was typed can type it again, but never loses one.

The sidecar's CHAT box and the Dashboard mark a message `waiting` until it
reached all its recipients. They show `delivery paused` when the watcher's
heartbeat is more than 15 seconds old: messages are saved, but nothing is
typed until the watcher runs again.

## Agent Dashboard

`Cmd+Ctrl+Alt+Shift+D`, or **Agent Dashboard** in the palette, opens every
coding agent in Rex in a large float over the tab, and closes it again. The
sidecar's CHAT box opens it on its own tab's workspace.

- **WORKSPACES**, on the left, lists each session's tabs, with the dot of
  their most urgent agent and how many agents they have. Tabs with an agent
  that needs you come first.
- The selected workspace's agents each get a box in their agent's colours,
  with their chat name, what they're doing, their model, effort, context and
  folder:

  ```text
  ╭ claude-1 · Release notes ──────── ● needs you · 2m ╮
  │ Allow Bash: git push?                              │
  │ Opus 5.5  ▮▮▮▯▯ high             ctx ▰▰▰▱▱▱▱▱ 41% │
  │ ⌂ ~/src/app                             work › api │
  ╰────────────────────────────────────────────────────╯
  ```

- **State** comes from the
  [program status](https://www.superlogical.com/rex/docs/build/program-status)
  the agent reports to Rex: needs you, failed, working, done or idle, in that
  order. An agent that reports nothing is working or idle, as its session
  says.
- Under them, the workspace's **CHAT**, read-only, with replies under their
  thread, and **LAST ACTIVITY (1 HOUR)**: every run of every agent that
  started in the last hour, and any still going. A run is one prompt and the
  work it set off.
- The top line counts the agents in each state.

| Key | What it does |
| --- | --- |
| `↑` `↓`, `j` `k` | Select a workspace |
| `←` `→`, `h` `l` | Select an agent in it |
| `Tab` | Move between the agents and the chat |
| `↑` `↓`, `Page Up` `Page Down` | In the chat, scroll it |
| `Enter` | Go to the selected agent's pane, in its tab and session |
| `a` | All sessions or this one; a click on the top line does it too |
| `q`, `Esc` | Close |

A click on an agent selects it, and a second click goes to it. Going to an
agent closes the float. An agent in a minimized Hub float is listed too, and
going to it brings the float back. While it's open, the Dashboard reads every
agent's session every 3 seconds.

To use another key, bind its action in `~/.config/rex/init.lua`. It keeps the
sidecar's old name, so old bindings still work. `workspace=<ws>` opens it on
that workspace:

```lua
rex.bind("cmd+shift+a", "rex_sidecar_dashboard")
```

## The watcher

`init.lua` starts `watcher.lua` with every config load, as a `rex do --all`
script whose client is labelled `rex-flow`. It:

- keeps `workspaces.json` up to date from pane events, as its only writer;
- pushes tasks and discussions, after each post, on pane events and every 2
  seconds;
- writes a heartbeat to `~/.config/rex/state/rex-flow/watcher.json` every 5
  seconds;
- makes Hub interactive and partner panes members, when `hub_run` asks it;
- keeps how each partner resumes, and opens partners again after a restart;
- deletes the chat logs of tabs gone for 7 days.

A chat post wakes it through `client.perform`; a post still counts when the
watcher can't be reached, and is pushed once it runs again. `rex config
reload` doesn't replace a running watcher: the new copy quits when it sees
the old one. Its errors go to `~/.config/rex/state/rex-flow.log`.

## Run files

Each Hub run keeps its files in `~/.config/rex/state/hub/`: `<id>.json` with
the run's details, `<id>.md` with a oneshot run's answer (its standard
output, or for `claude` the final answer, or the text so far when it was ended
early; **View output** opens it in the viewer), `<id>.err` with its errors,
and `<id>.exit` with how the agent ended. A oneshot run whose answer
couldn't be saved ends as `failed`, even when the agent itself succeeded.
Files of runs that ended more than 7 days ago are deleted when the next run
starts.

The chat's files are in `~/.config/rex/state/rex-flow/`: `workspaces.json`,
`watcher.json`, and in `chat/` each workspace's log, `<ws>.jsonl`, and what
was pushed to whom, `<ws>.acks.json`.

## Skills

The [rex-flow plugin](../plugins/rex-flow/README.md) has the `rex-hub`
skill, which teaches Claude Code and `agy` to use the Hub actions when you
ask them to consult or hand work to another agent, and the `rex-chat` skill,
which teaches them the chat. Its council talks to Hub agents over the chat.

## Install

The agent CLIs you run in Hub must be on your login shell's `PATH`, as in a
new terminal: the float runs them through it.

1. Follow the [repository install guide](../README.md#install).
2. Add this line to `~/.config/rex/init.lua`:

   ```lua
   require("extensions.rex-flow")
   ```

   It was `require("extensions.rex-hub")` before. That line still works for
   one more release: it loads rex-flow and logs a warning.

3. Run `rex config reload`. If you already had `rex-sidecar`, `rex-crab-pond`,
   or `rex-resume` running, restart their watchers so they ignore `"Hub: "`
   panes:

   ```sh
   pkill -f 'extensions/.*/watcher\.lua'; rex config reload
   ```

After an update, `rex config reload` loads the new actions. The watchers,
rex-flow's too, keep running old code until you stop them as above, or
restart Rex Server.

## Tests

```sh
rex do ~/.config/rex/extensions/rex-flow/test.lua
sh ~/.config/rex/extensions/rex-flow/test-wrapper.sh
sh ~/.config/rex/extensions/rex-flow/test-chat.sh
```

`test.lua` uses a fake `rex` and a temporary state folder.
`test-wrapper.sh` runs `run-wrapper.sh` with a fake agent and a fake `rex`,
and `test-chat.sh` runs the `chat` command with a fake `rex`.
