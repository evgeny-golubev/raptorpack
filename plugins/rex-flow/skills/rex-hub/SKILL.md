---
name: rex-hub
description: Delegates tasks to another coding agent (claude, codex, agy, pi, opencode, or cursor) inside a minimized Rex floating pane in the current tab instead of running a blind shell command. Use this whenever the user asks you to run, consult, or delegate work to another agent CLI (for example, asking Claude to run Codex, or asking agy to run Claude). Not for your own subagents, which run through your own harness. Supports oneshot tasks (auto-closes on completion), interactive multi-turn sessions where you can talk to the delegated agent and decide when to close it, and partner sessions that stay with the user until they close them, docked in a split or floated back.
---

# Rex Hub — Delegating to Other Coding Agents

When the user asks you to run another coding agent (`claude`, `codex`, `agy`, `pi`, `opencode`, or `cursor`), **do not** run it directly as a plain shell command (such as `codex exec ...` or `claude -p ...`). Use `agent=cursor` for Cursor; Hub runs it as `cursor-agent`. Always launch it through **Rex Hub** (`rex do hub_*`) so it runs in a minimized floating pane inside the current tab, appears in the sidecar's Session tab (a partner in **MEMBERS**, any other run in **AGENT CALLS**), and lets the user expand, watch, approve, or steer it at any time.

## Not for your own subagents

Rex Hub is only for running a **separate agent CLI**. Your own subagents must run through your own harness, never through Hub: Claude Code's Agent tool, Codex's subagents, agy's or Pi's own delegation. The same goes for "use a subagent", "in another agent" or "in parallel" when the user names no other CLI: that is your own subagent. Use Hub only when the user names a CLI to run (for example "ask codex", "run agy") or asks for Rex Hub by name.

## Choosing the mode

Decide the mode based on the task:

- **`mode=oneshot`** (default) — Use for self-contained, single-turn tasks (e.g., code review, answering a question, running a focused fix). By default it waits up to 25 seconds (`wait=true`) and returns the output if the agent ended by then; otherwise it returns `status: running` with the run `id` and `block_id` for you to wait on. The floating pane closes when the agent ends.
- **`mode=interactive`** — Use for longer, exploratory, or back-and-forth sessions where you (or the user) may need multiple turns of communication. It returns immediately (`wait=false`) with a run `id` and **stays open** until you call `hub_stop`.
- **`mode=partner`** — Use when the user wants an agent to stay alongside them, like a second pair of hands for the session. It's a minimized float with no time limit that stays until the user closes it, and comes back after a Rex restart. You don't need to stop it.

Interactive and partner runs join the tab's agents chat (see the `rex-chat` skill). Their task is posted there as a `task` from you, and the result has the run's `chat_name`. Talk to it through the chat by that name. `chat_name` is missing when the chat isn't running; then use `hub_send` and `hub_read`.

## Commands

Run these via Bash / your shell tool. Arguments are `key=value` pairs; quote values with spaces.

### 1. Start a delegated agent (`hub_run`)

One-shot that waits and returns the output:

```sh
rex do hub_run agent=codex task="Review auth.lua for race conditions"
```

Rex ends any `rex do` action after 30 seconds, so `hub_run` waits at most 25 seconds. If the agent hasn't finished by then, the result has `"status": "running"`, the run `id`, its `block_id` and a `note`: wait on the block as below. The agent keeps running either way.

For work you know will take a while, or to fan out several agents in parallel, start them with `wait=false` and check back:

```sh
rex do hub_run agent=codex task="Review auth.lua" wait=false
rex do hub_run agent=agy task="Check docs for stale links" wait=false
rex wait --for 5m BLOCK_ID
rex do hub_read id=RUN_ID
```

For a oneshot run, `rex wait --for <dur> <block_id>` (the `block_id` from `hub_run`) returns when the agent ends, then `hub_read` the output. Don't poll `hub_status` in a loop. `rex wait` exits 0 or the agent's exit code when it ends, 1 on timeout too, 3 when the run already ended (the block is gone) and 4 when Rex is unreachable, so check `rex do hub_status id=RUN_ID` when it isn't 0, and wait again while it says `running`. `hub_read` gives only the last 32,000 bytes of a longer answer (it starts with `…(truncated)…`); read the whole answer from the `result_file` path in `hub_status`. Interactive runs don't end on their own: read them with `hub_read` as below.

Interactive multi-turn session (starts minimized, stays open):

```sh
rex do hub_run agent=claude mode=interactive task="Investigate why test_sync fails intermittently" parent=$REX_BLOCK
rex do hub_run agent=codex mode=partner task="Review each change I make in this session" parent=$REX_BLOCK
```

Optional arguments for `hub_run`:
- `cwd=/path/to/dir` — working directory (defaults to the current pane's directory)
- `model=...` — model override for the target CLI (`opencode` takes none in interactive mode)
- `args=...` — extra options for the target CLI, split on spaces, no quotes allowed, e.g. `args="--effort medium"`
- `wait=true` or `wait=false` — wait for the agent to end (default: `true` for oneshot, `false` for interactive)
- `timeout=600` — how long a oneshot run may take, in seconds (default `600`); then it is ended with status `timeout`. Interactive runs have no limit
- `readonly=true` — for a `cursor` oneshot, runs it with `--mode ask` so it can't edit files; use it for reviews. Other agents ignore it
- `parent=$REX_BLOCK` — your own pane. Pass it, so the task is posted from you and `hub_dock` docks the run beside you
- `announce=false` — for interactive and partner runs: don't post the task in the chat

### 2. Talk to an interactive Hub agent (`hub_send` & `hub_read`)

An interactive agent needs a few seconds to start, and each reply takes a while. Read its screen, and check it again until the reply is complete before acting on it:

```sh
rex do hub_read id=RUN_ID
rex do hub_read id=RUN_ID lines=200
```

`lines` sets how many of the last screen lines come back (default `120`).

Send a follow-up message (it is typed into the agent and submitted with Enter):

```sh
rex do hub_send id=RUN_ID message="Focus only on the parser tests and show the diff"
```

Check status (`running`, `done`, `failed`, `stopped`, `timeout`) and float state (`minimized`, `normal`, `docked`, `closed`), for one run or for every run in this Rex session:

```sh
rex do hub_status id=RUN_ID
rex do hub_status
```

While the float is open, `agent_state` says what the agent itself reports to Rex (such as `working`, `idle` or `blocked`), with `kind` and `msg` when it says why. `blocked` means it waits for the user, for example on a permission prompt: tell the user to open it rather than waiting.

### 3. Show or hide the float (`hub_toggle`)

```sh
rex do hub_toggle id=RUN_ID open=true
rex do hub_toggle id=RUN_ID
```

`open=true` shows and focuses the float; without it, the float is shown if minimized and minimized if shown. A docked run is focused. Use it when the user wants to watch or answer the agent.

### 4. Dock or float it (`hub_dock` & `hub_float`)

```sh
rex do hub_dock id=RUN_ID
rex do hub_dock id=RUN_ID side=bottom ratio=30
rex do hub_float id=RUN_ID
```

`hub_dock` moves the run's float into a split beside the pane that opened it. `side` is `right` (default), `left`, `top` or `bottom`, and `ratio` is the run's share of the split in percent (default `40`). `hub_float` moves a docked run back into a minimized float. Use them when the user asks to put the agent next to them or out of the way.

### 5. Close an interactive Hub agent (`hub_stop`)

For `mode=interactive`, **you decide when the session is finished**. Once you have the answer or the work is complete, close the floating pane cleanly:

```sh
rex do hub_stop id=RUN_ID
```

Do not leave finished interactive Hub agents open unless the user asks to keep them open. Partner runs stay until the user closes them.

### 6. User visibility & control

- When a run returns before it ends (`wait=false`, `mode=interactive` or `partner`, or `status: running` after the 25-second wait), tell the user the delegated agent and run ID in one short line (e.g., *"Started `codex` via Rex Hub (`codex-...`) in a minimized float — click it in Session → AGENT CALLS to watch or steer."*; for a partner, Session → MEMBERS).
- The first interactive `claude` or `cursor` run in a new folder stops on the agent's folder-trust question. Tell the user to open the float and answer it once.
- If `hub_run` fails because `hub_run` is not registered, tell the user that `require("extensions.rex-flow")` needs to be enabled in `~/.config/rex/init.lua` and `rex config reload` run.
