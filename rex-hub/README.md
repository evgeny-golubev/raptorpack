# Rex Hub

**Run one coding agent from another—in a minimized floating pane you control.**
When Claude asks Codex to review a diff, or `agy` asks Claude to fix a failing
test, the delegated agent runs in a real Rex floating layer inside the same tab
instead of a blind shell script.

- **Stay in control:** every delegated agent starts minimized in the same tab.
  Expand it any time from `rex-sidecar`'s **Session → HUB** box (or via
  **Hub: Toggle Delegated Agent**) to watch live output, approve a prompt, or
  steer it directly—then minimize it back.
- **Two modes, chosen by the parent agent:**
  - **`oneshot`** (non-interactive): runs a single task, streams output to the
    float, saves the result, and auto-closes the floating layer when done.
  - **`interactive`**: runs the full agent TUI in the minimized float so the
    parent agent can have a multi-turn conversation (`hub_send` / `hub_read`)
    and decide when to close it (`hub_stop`).
- **No extra clutter:** delegated agents never open a second `rex-sidecar` or
  `rex-crab-pond` pane—they appear in the tab's existing sidecar (its HUB box)
  and crab pond.

- **You're told when it ends or waits:** a finished run marks its parent tab
  unread, and `hub_status` says when an agent waits for you.

**Try it:** add `require("extensions.rex-hub")` to `~/.config/rex/init.lua` and
run `rex config reload`. It needs Rex 1.0.2 or later, whose terminal `input`
method `hub_send` types with.

## Actions

Any agent (or shell) inside Rex can call these with `rex do`. From the
palette or a key, actions ask for what's missing instead: `hub_run` picks the
agent and asks for the task, and runs it interactive unless `mode` is given, `hub_send` picks the run and asks for the
message, `hub_stop` picks the run, and
`hub_toggle` picks one when more than one float is open.

| Action | Arguments | What it does |
| --- | --- | --- |
| `hub_run` | `agent=claude\|codex\|agy\|pi\|opencode\|cursor` `task=...` `[mode=oneshot\|interactive]` `[cwd=...]` `[model=...]` `[wait=true\|false]` `[timeout=600]` `[readonly=true]` | Spawns the agent in a minimized floating layer in the same tab. Defaults to `mode=oneshot`: waits up to 25 s (Rex ends a `rex do` action at 30 s) and returns the answer, or `status: running` with the `id` and `block_id`: wait with `rex wait --for <dur> <block_id>`, then `hub_read`. A oneshot run is ended as `timeout` after `timeout` seconds (default 600). For `mode=interactive`, defaults to `wait=false`, has no time limit and stays open until stopped. `readonly=true` runs a Cursor oneshot with `--mode ask`, so it can't edit files |
| `hub_send` | `id=...` `message=...` | Sends a follow-up message into an interactive Hub agent's pane |
| `hub_read` | `id=...` `[lines=120]` | Reads the saved output (oneshot) or recent terminal screen (interactive) of a Hub agent. A oneshot answer over 32,000 bytes gives only its end, after a `…(truncated)…` line; the whole answer is the run's `result_file` (from `hub_status`) |
| `hub_status` | `[id=...]` `[parent=...]` | Reports live status (`running`, `done`, `failed`, `stopped`, `timeout`) and layer state (`minimized`, `normal`, `closed`). While the float is open, `agent_state` is what the agent reports to Rex (such as `working` or `blocked`), with `kind` and `msg` when it says why |
| `hub_toggle` | `[id=...]` `[open=true]` | Expands and focuses a minimized Hub float, or minimizes it back. `open=true` always expands and focuses it. Without `id`, toggles the newest active Hub agent in the current session |
| `hub_stop` | `id=...` | Stops the Hub agent and closes its floating layer |

`cursor` runs as `cursor-agent`: `cursor-agent -p --trust <task>` for a
oneshot run (`--trust` lets it run headless and trusts the folder without
asking), and `cursor-agent <task>` for an interactive one.

### Keys

`Cmd+Ctrl+Alt+Shift+H`, then a letter:

| Letter | Action |
| --- | --- |
| `R` | `hub_run` |
| `S` | `hub_send` |
| `T` | `hub_toggle` |
| `X` | `hub_stop` |

### Examples

One-shot task (returns the answer when it's done within 25 s, else the run `id` and `block_id` to wait on):

```sh
rex do hub_run agent=codex task="Review auth.lua for race conditions"
```

Interactive multi-turn session (starts minimized, parent talks to it, then closes):

```sh
rex do hub_run agent=claude mode=interactive task="Help debug the flaky test in test.lua"
rex do hub_read id=claude-1795598212-589599
rex do hub_send id=claude-1795598212-589599 message="Try running only the parser suite"
rex do hub_stop id=claude-1795598212-589599
```

## When a run ends or waits

- When a run ends (done, failed or timed out), the parent agent's tab gets
  Rex's unread mark, once, with nobody polling. Stopped runs don't mark it.
- `hub_stop` on a float that had focus returns focus to where you were.
- While a run is live, its pane reports a `rex-hub` status to Rex with a short
  label of the task. For Rex's own notifications when an agent needs you,
  turn them on in Rex's Settings → Program Activity.
- The first interactive `claude` or `cursor` run in a new folder stops on the
  agent's folder-trust question. Open the float and answer it once.

## Sidecar and Crab Pond integration

- **`rex-sidecar` (Session → `HUB`):** the pane's delegated runs get their own
  box, apart from its own subagents in AGENTS: the latest 8, newest first, each
  with the agent's colour (`[codex]`, `[claude]`, `[agy]`, `[pi]`,
  `[opencode]`, `[cursor]`), its task, mode and time. Click a run for its status and float
  state, then **`Open`** to show and focus its floating pane, **`Stop`** to
  close it, or **`View output`** once a oneshot run is done. A finished run
  shows ✓, a failed or timed-out one a red ✗, a stopped one a dim ■, and a
  running one a pulsing ●.
- **`rex-crab-pond`:** delegated agents appear inside the tab's existing pond
  without opening a second pond.
- **`rex-resume`:** Hub floating panes are skipped when saving snapshots.

## Run files

Each run keeps its files in `~/.config/rex/state/hub/`: `<id>.json` with the
run's details, `<id>.md` with a oneshot run's answer (its standard output, which
**View output** opens like an artifact), `<id>.err` with its errors, and
`<id>.exit` with how the agent ended. A oneshot run whose answer couldn't be
saved ends as `failed`, even when the agent itself succeeded. Files of runs
that ended more than 7 days ago are deleted when the next run starts.

## Skill

The [rex-hub skill](../plugins/rex-hub/README.md) teaches Claude Code and `agy`
to use these actions when you ask them to consult or hand work to another
agent, while their own subagents keep running the usual way.

## Install

The agent CLIs you delegate to must be on your login shell's `PATH`, as in a
new terminal: the float runs them through it.

1. Follow the [repository install guide](../README.md#install).
2. Add this line to `~/.config/rex/init.lua`:

   ```lua
   require("extensions.rex-hub")
   ```

3. Run `rex config reload`. If you already had `rex-sidecar`, `rex-crab-pond`,
   or `rex-resume` running, restart their watchers so they ignore `"Hub: "`
   floating panes:

   ```sh
   pkill -f 'extensions/.*/watcher\.lua'; rex config reload
   ```

After an update, `rex config reload` loads the new Hub actions. The other
extensions' watchers keep running old code until you stop them as above, or
restart Rex Server.

## Tests

```sh
rex do ~/.config/rex/extensions/rex-hub/test.lua
sh ~/.config/rex/extensions/rex-hub/test-wrapper.sh
```

`test-wrapper.sh` runs `run-wrapper.sh` with a fake agent and a fake `rex`.
