# Rex 1.0.2 upgrade and Cursor CLI support

## Overview
- Use what Rex 1.0.2 offers (server 1.0.2-preview.1, API revision 37) in place of hand-rolled polling, shell-outs and workarounds, and fix five bugs found while comparing our code with Rex's docs.
- Add Cursor's CLI (`cursor-agent`) as a sixth agent with the same support as Claude Code, Codex, agy, Pi and OpenCode: Rex Hub, rex-flow reviews and councils, the sidecar, the crab pond and rex-resume. The agent id is `cursor` everywhere; the binary is always `cursor-agent`.
- New features from Rex: Hub actions from the palette and keys, blocked Hub agents seen at once, status spinners for Hub runs and Pi, dev-server ports in the crab pond, Rex-native restore of simple programs, unread mark on the parent tab when a Hub run ends, and test runs in a visible split for `/rex-flow:exec`.
- Every finding below was re-checked against the live 1.0.2 server and the current docs (https://www.superlogical.com/rex/docs/, `.md` versions). When a documented call misbehaves on the live server, keep the old path and report it as a `[deviation]`.

## Context
- Rex docs (fetch the `.md` pages when needed): `reference/api`, `reference/lua`, `reference/events`, `reference/cli`, `reference/mac-actions`, `automate/cli`, `automate/lua-events`, `automate/lua-scripts`, `build/program-status` (OSC 7501), `build/program-resume` (OSC 7577), `customize/resume-rules`, `customize/custom-ui`, `customize/actions`. `rex api describe <method>` shows the live schema.
- Facts checked live:
  - `rex send --submit` and the terminal method `com.superlogical.terminal.input` (`{parts={{paste=…},{key="enter"}}}`) exist; `rex.call`/`rex.block.call` work inside config actions; terminal `format` returns plain text by default and takes `trim`, `unwrap`, `area`, `max_bytes` (head first, rest via `blob_read`).
  - `program_status` records are sorted by id with the root record (no `id`) first when present; only Claude Code reports OSC 7501 among our agents today.
  - `rex wait --for <dur> <block>` waits for the child to exit; its exit codes overlap (1 = timeout, child failure or early close; 3 = already closed; 4 = server unreachable), so classify with one `hub_status` afterwards.
  - Sidecar panes are owned by the rex-sidecar watcher's CLI client and stuck at 80x24; `session.disown_block` needs a real `session.attach` (not `attach_all`). Under `rex do --all`, calls from timers and handlers reach every session without attach; top-level calls fail with `conflict`.
  - `rex config check` lists our `resume.trust.pi` instead of Rex's built-in `pi --session <uuid>` rule ("Nothing of the built-in rule is kept").
  - `terminal.program_resume_changed` (reason `report|clear|rejected|owner_exited|rules_changed`, records with `trusted`, `chosen`, `rule`, `untrusted_reason`, no `command`); an ignored report (bad mac/time) sends no event.
  - Events: `terminal.size_changed`, `terminal.process_changed`, `terminal.program_status_changed`, `terminal.ports_changed` (can take seconds to minutes), `active_window_changed`, `session_view_changed`, `block_closed`, `block_created`, `terminal.bell`, `terminal.desktop_notification`.
  - `rex.ui.pick`/`rex.ui.input` work only in an action's `run` (not under `pcall`, `rex.invoke` or handlers); under `rex do` the prompt appears and the caller waits, so prompt only when `ctx.origin` is `key` or `palette`.
  - Mac actions: `client.tab.unread {block_id?, window_id?, unread?}`, `client.navigate.back`, `client.url.open {url}`, `client.config.reload`; `rex.client.queue(action, args)` runs after the action returns and raises when no client is attached.
  - Resume rules: `detect = true` with `rex.match.any` (one argument, no `-`) and `rex.match.under(dir)`; flags must be listed; env and `sudo` aren't kept; a program's own report wins over detection.
- Our code:
  - Hub: `rex-hub/init.lua` (530 lines; hard-coded Rex binary path :10-11, `rex capture` + `core.strip_ansi` :84-107, `send_to_block` with `"\r"` :110-129, `pcall` :69, `refresh_run` :141-168, `hub_status` :408-438, `hub_toggle` :458-467, `hub_stop` :500), `rex-hub/core.lua` (pure logic, tested by `rex-hub/test.lua`), `rex-hub/run-wrapper.sh`.
  - rex-flow: `plugins/rex-flow/scripts/review-with.sh` (Hub probe :117-120, poll loop :138-148, agent check :69, `run_cli` :86-95), `scripts/council.sh` (Hub probe :115-118, `valid_agent` :69, `cli_round` :84-92, `run_alive`/`agent_state` :257-281), `skills/council/SKILL.md` (step 5 timeouts), `skills/exec/SKILL.md`, `.claude-plugin/plugin.json` (:13, :27), `test.sh`, `test-council.sh`; `plugins/rex-hub/skills/rex-hub/SKILL.md` (polling advice :44).
  - Sidecar: `rex-sidecar/watcher.lua` (`new_split` :88, request-file poll :250-255, attach loops :233/:258), `rex-sidecar/init.lua` (auto-show toggle with `config reload` :41-54, settings floats :157-180, leaf install :233-252), `rex-sidecar/tabs/dashboard.lua` (`pcall` wrappers :548-555, `records[1]` :600), `rex-sidecar/panel.lua` (`pcall(rex.call…)` :2785, `pcall(rex.exec.start…)` :3350; note :2466 "pcall: this runtime crashes on it" — keep pcalls that guard real raises), `rex-sidecar/tabs/artifacts.lua:174` (`open` for links), `rex-sidecar/view-settings`.
  - Crab pond: `rex-crab-pond/watcher.lua` (`new_split` :99, request-file poll :279-284), `rex-crab-pond/init.lua` (auto-show toggle :38-51), `rex-crab-pond/pond.lua` (server names :84-86, generic agent names incl. `cursor-agent` :90, `agent_outfit` :300, polling gather :1101-1157, `records[1]` :1155, timer :1247-1257).
  - rex-resume: `rex-resume/init.lua` (trust rules :24-25), `rex-resume/watcher.lua` (re-report loop :186-208, `resumable` :46-68, `default_programs` :70-72, events :530-538), `rex-resume/report.lua`.
  - Agents: `agents/init.lua` (`A.list`, `A.by_id`), `agents/opencode.lua` (SQLite agent copied to `~/.config/rex/state/opencode/<id>.jsonl`), `agents/pi-rex-status.ts` (Pi extension: OSC 7577 report, no OSC 7501), `rex-sidecar/parsers/opencode.lua`, parser list `rex-sidecar/panel.lua:714`.
- Cursor CLI (installed 2026.05.20): launcher `exec -a "$0" node index.js`, so the program name is `cursor-agent` or `agent`. Flags: `-p`, `--trust` (headless only), `--mode ask` (read-only), `--model`, `--resume <chatId>`. Chats: `~/.cursor/chats/<md5 of the workspace path>/<chatId>/store.db` (checked); `meta` key `0` = hex JSON `{agentId, latestRootBlobId, name, mode, createdAt (ms), lastUsedModel}`; `blobs(id, data)`: the root blob is a protobuf-style list of message ids (byte `0x0A`, length `0x20`, 32-byte sha256) in order; message blobs are AI-SDK JSON `{role: system|user|assistant|tool, content: string | [{type: text|tool-call|tool-result, …}]}`; user text is wrapped in `<user_query>…</user_query>` and the first user message is a `<user_info>` preamble.
- Branch: `council` (unpushed). This plan builds on it.

## Approach
- Bugs first, each as a small change with a test where the logic is pure.
- Hub talks to its panes in-process: `rex.block.call(terminal, "input", …)` for sending (paste + Enter in one write) and `format` with `unwrap`/`trim` for reading; the hard-coded binary path in `rex-hub/init.lua` goes away. Pure helpers (record picking, argv building, text slicing) live in `core.lua` with tests.
- Prefer Rex events over polling where Rex sends them; keep a slow fallback poll for transcript-derived data. Debounce bursts with `rex.after`.
- Toggles: the config action opens or closes the pane itself; watchers follow `block_created`/`block_closed` and the pane label. Auto-show toggles get fixed titles and an on/off pick, so no config reload.
- Status: pick the root record (no `id`); raise a card or Hub run to `blocked`/`error` when any record is. Hub reports its own OSC 7501 child record (`id=hub`) while a run is live.
- Cursor: Hub oneshot `cursor-agent -p --trust [--model M] <task>`, interactive `cursor-agent [--model M] <task>`; rex-flow command-line fallback `cursor-agent -p --trust --mode ask "<prompt>"` (read-only; the answer is stdout, as with `codex exec`); the installed check maps `cursor` to `cursor-agent`. Adapter copies chat messages to `~/.config/rex/state/cursor/<chatId>.jsonl` like `opencode.lua`. Unreadable data gives no session, never an error. rex-resume uses `cursor-agent --resume <chatId>`.
- Prompts in Hub actions only when `ctx.origin` is `key` or `palette`; calls from agents keep requiring their arguments.
- No CHANGELOG entry now (release time only).

## Testing
- Lua suites mock Rex; run from the repo root with absolute paths:
  `rex do "$PWD/agents/test.lua"`, `rex do "$PWD/rex-sidecar/test.lua"`, `rex do "$PWD/rex-crab-pond/test.lua"`, `rex do "$PWD/rex-resume/test.lua"`, `rex do "$PWD/rex-hub/test.lua"`.
- Shell suites with fake CLIs and a fake `rex`: `sh plugins/rex-flow/test.sh`, `sh plugins/rex-flow/test-council.sh`, `sh plugins/rex-skill-eval/test.sh`.
- Logic that needs the live server is moved into pure functions and tested there; live checks happen in the Verify task only, in a scratch tab, and never touch the user's other sessions.
- `rex-hub/test-wrapper.sh` (new) runs `run-wrapper.sh` with a fake agent and checks its output; `agents/pi-rex-status.test.ts` (new) runs with `node --experimental-strip-types` (Node 22 is installed).
- The Lua concat check: `rex do "$PWD/tools/lua-concat-check-test.lua"` tests it, and `rex do "$PWD/tools/lua-concat-check.lua"` scans the repo and must print nothing.

## Decisions after review
- Dropped the "agent needs you" notifier: Rex already sends system notifications, Dock badges and sounds per program status (Settings → Program Activity), and agents' own OSC 9/777 notifications already reach macOS. The docs task mentions the setting instead.
- The crab pond picks the root status record only; crabs keep their busy/idle look (no new blocked/error drawing).
- No `REX_BIN_DIR`: nothing sets it for the server, and `rex` on PATH already works.
- Cursor's council fallback needs no new prompt: `round-1.md` and `round.md` already tell one-off runs that can't write files to print the whole answer ending with the status line.

## Tasks

### Task 1: Hub sends and reads in-process

**Files:**
- Modify: `rex-hub/init.lua`
- Modify: `rex-hub/core.lua`
- Modify: `rex-hub/test.lua`

**Depends on:** none

- [x] `send_to_block`: call the terminal's `input` method through `rex.block.call` with `parts = {{paste = message}, {key = "enter"}}`; drop the trailing `"\r"`
- [x] `hub_read` and the capture fallback: terminal `format` with `unwrap = true`, `trim = true`; get the newest lines, not the head: ask for the tail with `area`, or follow `blob_read` to the end when the reply is cut by `max_bytes`; then take the last N lines with a pure `core` helper; remove the `rex capture` call, `core.strip_ansi` if unused, and the hard-coded binary path
- [x] drop the `pcall` around `rex.block.call` at :69 and check the returned error instead
- [x] write tests for the line helper: wrapped lines, trailing blank lines, and output longer than one `max_bytes` chunk (newest lines kept)
- [x] run `rex do "$PWD/rex-hub/test.lua"` - must pass

### Task 2: Hub run wrapper hygiene and status

**Files:**
- Modify: `rex-hub/run-wrapper.sh`
- Modify: `rex-hub/init.lua`
- Create: `rex-hub/test-wrapper.sh`

**Depends on:** Task 1

- [x] `unset OSC7577_TOKEN` before starting the agent, so Rex never resumes a Hub agent outside the Hub
- [x] pass a short label (`core.hub_label`) to the wrapper as a new argument from `init.lua`; the wrapper reports an OSC 7501 child record to the terminal (never into the tee'd output): `state=working:id=hub:app=rex-hub:msg=<base64 label>` at start, `done` or `error` (including the watchdog's timeout path) just before it records the exit; a failed terminal write never changes the run's result
- [x] just before it exits, the wrapper runs `rex do hub_status id=<run>` (ignoring failures) so the Hub notices the end without anyone polling (used by Task 5)
- [x] write `rex-hub/test-wrapper.sh`: a fake agent and a fake `rex` on PATH; check the token is unset in the child, the OSC lines go to the terminal and not into the output file, the exit is recorded for success, failure and timeout, and the `hub_status` poke happens
- [x] run `sh rex-hub/test-wrapper.sh && rex do "$PWD/rex-hub/test.lua"` - must pass

### Task 3: Hub status shows what an agent waits for

**Files:**
- Modify: `rex-hub/init.lua`
- Modify: `rex-hub/core.lua`
- Modify: `rex-hub/test.lua`
- Modify: `plugins/rex-flow/scripts/council.sh`
- Modify: `plugins/rex-flow/skills/council/SKILL.md`
- Modify: `plugins/rex-flow/test-council.sh`

**Depends on:** Task 2

- [x] `core.pick_status(records)`: the root record (no `id`), raised to `blocked` or `error` when any record is, with `kind` and `msg`
- [x] `hub_status` adds `agent_state`, `kind` and `msg` from the child block's `program_status` for runs whose float is open
- [x] `council.sh wait` returns as soon as any Hub agent is `blocked` (a new exit code, documented in the header), printing `<agent> blocked <kind>` with the others' current state, instead of waiting for the deadline; SKILL.md step 5 handles it like the first timeout (read the screen, tell the user which session to open) and then waits again for the rest
- [x] write tests: `pick_status` cases (root only, child blocked, no root); a council with one blocked agent and one still working returns at once
- [x] run `rex do "$PWD/rex-hub/test.lua" && sh plugins/rex-flow/test-council.sh` - must pass

### Task 4: Hub from the palette and keys

**Files:**
- Modify: `rex-hub/init.lua`
- Modify: `rex-hub/core.lua`
- Modify: `rex-hub/test.lua`

**Depends on:** Task 3

- [x] make `id` optional for `hub_stop` and `hub_send`, `message` optional for `hub_send`, and `agent`/`task` optional for `hub_run` (`"string?"`); when missing and `ctx.origin` is `key` or `palette`, ask with `rex.ui.pick` (runs: title agent + task, detail status; agents from an ordered list in `core`) and `rex.ui.input`; from any other origin keep today's "required" errors
- [x] `hub_toggle` keeps its "newest open run" default everywhere; from `key`/`palette` with more than one open run it asks with a pick
- [x] bind one key sequence for the hub actions by action name (toggle, stop, run, send) with key hints, chosen so it doesn't clash with the sidecar's bindings
- [x] pure helpers in `core` for the agent list and the run pick items; write tests for them
- [x] run `rex do "$PWD/rex-hub/test.lua"` - must pass

### Task 5: Hub run end marks the parent tab

**Files:**
- Modify: `rex-hub/init.lua`
- Modify: `rex-hub/core.lua`
- Modify: `rex-hub/test.lua`

**Depends on:** Task 4

- [x] `core.on_finish(run)`: decides once per run (a flag saved in the run file) whether to mark the parent tab, and whether `hub_stop` should return focus
- [x] when `refresh_run` first sees a run finish (done, failed, timeout) — reached from any Hub call or the wrapper's exit poke (Task 2) — queue `client.tab.unread` for the parent agent's block; skip quietly when no client is attached
- [x] after `hub_stop` closes a float that had focus, return focus with `client.navigate.back` (or `focus_history.reverse`) when the parent pane still exists
- [x] write tests for `on_finish` (marks once, not again on later calls, not for stopped runs)
- [x] run `rex do "$PWD/rex-hub/test.lua"` - must pass

### Task 6: Cursor in Rex Hub

**Files:**
- Modify: `rex-hub/core.lua`
- Modify: `rex-hub/test.lua`

**Depends on:** Task 5

- [x] add `cursor` to `supported_agents`, the ordered agent list from Task 4 and the "expected …" error text
- [x] `build_command("cursor", …)`: oneshot `{ "cursor-agent", "-p", "--trust", ["--model", M,] task }`, interactive `{ "cursor-agent", ["--model", M,] [task] }`
- [x] write tests for both modes with and without a model, and the unsupported-agent message
- [x] run `rex do "$PWD/rex-hub/test.lua"` - must pass

### Task 7: rex-flow waits instead of polling

**Files:**
- Modify: `plugins/rex-flow/scripts/review-with.sh`
- Modify: `plugins/rex-flow/test.sh`
- Modify: `plugins/rex-hub/skills/rex-hub/SKILL.md`

**Depends on:** none

- [x] keep `.block_id` from `hub_run`; replace the `hub_status` sleep loop with `rex wait --for "$((TIMEOUT + POLL))s" "$BLOCK"` as a background job plus `wait`; the INT/TERM/HUP trap kills the waiter and stops the run
- [x] afterwards one `hub_status` + `hub_read` classifies the result as today; a run still `running` after the wait is stopped with `hub_stop` and reported as a timeout (exit 4); a Rex exit 4 from `rex wait` becomes the reason "Rex server unreachable"
- [x] rex-hub SKILL.md: for oneshot runs, `rex wait --for <dur> <block_id>` then `hub_read` (exit 3 means it already ended: check `hub_status`); interactive runs still need reads
- [x] write tests: the fake `rex` gains `wait` (returns at once, times out, exits 3, exits 4); a still-running run after the wait is stopped; a signal during the wait kills the waiter and stops the run
- [x] run `sh plugins/rex-flow/test.sh` - must pass

### Task 8: Cursor in rex-flow reviews and councils

**Files:**
- Modify: `plugins/rex-flow/scripts/review-with.sh`
- Modify: `plugins/rex-flow/scripts/council.sh`
- Modify: `plugins/rex-flow/skills/council/SKILL.md`
- Modify: `plugins/rex-flow/.claude-plugin/plugin.json`
- Modify: `plugins/rex-flow/test.sh`
- Modify: `plugins/rex-flow/test-council.sh`

**Depends on:** Task 3, Task 6, Task 7

- [x] accept `cursor` in both scripts' agent checks and in the council skill's list of allowed names (`SKILL.md:21`); map it to the binary `cursor-agent` for the installed check
- [x] command-line fallback in `run_cli` and `cli_round`: `cursor-agent -p --trust --mode ask "<prompt>"`
- [x] add `cursor` to the `reviewer` and `third_opinion` options in plugin.json by string replacement, keeping its compact style
- [x] write tests with a fake `cursor-agent`: review fallback output, args include `--mode ask` and `--trust`, "not installed" names `cursor-agent`, a council CLI round whose printed answer becomes `cursor-r1.md`, a council Hub start with `cursor`; add `cursor` to the agent pattern the skill-text check uses (`test-council.sh`)
- [x] run `sh plugins/rex-flow/test.sh && sh plugins/rex-flow/test-council.sh` - must pass

### Task 9: Cursor agent adapter

**Files:**
- Create: `agents/cursor.lua`
- Modify: `agents/init.lua`
- Modify: `agents/test.lua`

**Depends on:** none

- [x] `agents/cursor.lua`: `id = "cursor"`, `name = "Cursor"`, a theme distinct from the other five, `matches` (program name `cursor-agent` or `agent`), `subagents` returning `{}`
- [x] `session(pane)`: a `--resume <chatId>` from the process arguments (`U.args(pid)`, as `opencode.lua` does) wins; otherwise the newest chat in `~/.cursor/chats/<md5 of pane.cwd>/` with `createdAt` at or after the process start that no other live Cursor pane in the same folder already holds (else nil); meta from hex JSON, `model` from `lastUsedModel`, `name`
- [x] transcript copy in root-blob order to `~/.config/rex/state/cursor/<chatId>.jsonl`, refreshed when `store.db`/`store.db-wal` change; return nil (never raise) when `sqlite3` fails, the folder or meta is missing, or the root blob doesn't parse
- [x] load it in `agents/init.lua` (`A.cursor`, `A.list`, `A.by_id`); write tests with fixture `store.db` files built by `sqlite3` in a temp folder (removed afterwards): matching by both names and not by `cursor`; new chat found; a resumed older chat found from `--resume`; older chats skipped; two panes in one folder don't share a chat; transcript in root order; broken root blob or missing folder gives nil
- [x] run `rex do "$PWD/agents/test.lua"` - must pass

### Task 10: Pi reports its status to Rex

**Files:**
- Modify: `agents/pi-rex-status.ts`
- Create: `agents/pi-rex-status.test.ts`

**Depends on:** none

- [x] write OSC 7501 to the terminal: `state=working:app=pi` on `agent_start`, `state=idle:app=pi` on `agent_end`, `done` on shutdown; keep the existing OSC 7577 report and state file
- [x] write `pi-rex-status.test.ts`: load the extension with a mock `pi` API and a captured terminal write; drive start, end and shutdown; check the OSC 7501 lines and that the OSC 7577 report and state file still happen
- [x] run `node --experimental-strip-types agents/pi-rex-status.test.ts` - must pass

### Task 11: Shared status helper, sidecar pane ownership and dashboard status

**Files:**
- Modify: `agents/util.lua`
- Modify: `agents/test.lua`
- Modify: `rex-sidecar/watcher.lua`
- Modify: `rex-sidecar/tabs/dashboard.lua`
- Modify: `rex-sidecar/test.lua`

**Depends on:** Task 9

- [x] `U.root_status(records)` in `agents/util.lua`: the root record (no `id`), plus whether any record is `blocked` or `error`
- [x] dashboard: use it instead of `records[1]`, raising the card to `blocked`/`error` when any record is
- [x] watcher: call `session.disown_block{block_ids = {new}}` right after `new_split`, so the app sizes the pane; a failed disown is logged, not fatal
- [x] write tests for `root_status` and for the watcher calling `disown_block` after `new_split` (mocked `rex.call`)
- [x] run `rex do "$PWD/agents/test.lua" && rex do "$PWD/rex-sidecar/test.lua"` - must pass

### Task 12: Sidecar error handling without pcall

**Files:**
- Modify: `rex-sidecar/tabs/dashboard.lua`
- Modify: `rex-sidecar/panel.lua`
- Modify: `rex-sidecar/test.lua`

**Depends on:** Task 11

- [x] drop `pcall` around Rex calls that return errors as values (`dashboard.lua:548-555`, `panel.lua:2785`, `panel.lua:3350`) and check the error; keep pcalls that guard real raises (JSON decode, tab views, settings writes, the note at `panel.lua:2466`)
- [x] write tests: a Rex call that returns `nil, err` is handled (dashboard row skipped, panel keeps running)
- [x] run `rex do "$PWD/rex-sidecar/test.lua"` - must pass

### Task 13: Sidecar toggle and auto-show

**Files:**
- Modify: `rex-sidecar/init.lua`
- Modify: `rex-sidecar/watcher.lua`
- Modify: `rex-sidecar/settings.lua`
- Modify: `rex-sidecar/test.lua`

**Depends on:** Task 12

- [x] the show/hide action opens or closes the focused agent's `Sidecar:` pane itself (finding the agent pane in the focused tab); the pane carries the agent's block id (in its label or its `claude=` argument)
- [x] the watcher handles `block_created`: it adopts `Sidecar:` panes it didn't open into `owners`/`claude_panes`, so they still close when their agent exits; no duplicates when a sidecar already exists for that agent
- [x] remove the request file, `request_toggle`/`take_toggle_request` and the 0.5 s poll
- [x] auto-show: one action with a fixed title and an on/off `rex.ui.pick` (current value in `detail`) plus `args = { on = "boolean?" }` for the CLI; no `config reload`
- [x] write tests for the adopt logic: adopted pane closes on agent exit, manual close is forgotten, no duplicate; run `rex do "$PWD/rex-sidecar/test.lua"` - must pass

### Task 14: Rex View settings prompts and links

**Files:**
- Modify: `rex-sidecar/init.lua`
- Modify: `rex-sidecar/settings.lua`
- Delete: `rex-sidecar/view-settings`
- Modify: `rex-sidecar/tabs/artifacts.lua`
- Modify: `rex-sidecar/test.lua`

**Depends on:** Task 13

- [x] `settings.lua` gets editor get/set/reset and link-pattern list/add/remove, keeping today's file format
- [x] "Set Editor" becomes `rex.ui.input` (prefilled; empty resets to the default); "Edit Link Patterns" becomes a pick of the patterns plus "Add…" (`allow_other`), then remove or edit the chosen one; `view-settings` is deleted when nothing else calls it
- [x] artifacts: open links with `client.url.open` through the app client, falling back to `open` when no client is attached; Google sign-in keeps `/usr/bin/open`
- [x] write tests for the settings get/set/add/remove/reset and the link-open fallback
- [x] run `rex do "$PWD/rex-sidecar/test.lua"` - must pass

### Task 15: Cursor transcript parser for the sidecar

**Files:**
- Create: `rex-sidecar/parsers/cursor.lua`
- Modify: `rex-sidecar/panel.lua`
- Modify: `rex-sidecar/test.lua`

**Depends on:** Task 9, Task 14

- [x] parser with `id = "cursor"` and the full interface (`record`, `skip`, `agent_record`, `turns`), modelled on `parsers/opencode.lua`: user messages as prompts with `<user_query>` removed, the `<user_info>` preamble and `system` messages skipped; assistant text as replies; `tool-call`/`tool-result` parts into the log, file edits and shell commands (`Read`, `Grep`, `Shell`, edit tools)
- [x] add `"cursor"` to the parser list at `panel.lua:714`
- [x] write parser tests: prompt unwrapping, preamble skipped, reply, a shell command with its result, a file edit, and `turns` for the Search Panel
- [x] run `rex do "$PWD/rex-sidecar/test.lua"` - must pass

### Task 16: Crab pond follows events, root status and ports

**Files:**
- Modify: `rex-crab-pond/pond.lua`
- Modify: `rex-crab-pond/test.lua`

**Depends on:** Task 11

- [x] handle `terminal.size_changed`, `terminal.process_changed`, `terminal.program_status_changed`, `active_window_changed` and `session_view_changed`: mark the pond dirty and gather once, debounced with `rex.after`; keep a slow fallback poll for transcript data
- [x] status: use `U.root_status` (root record) instead of `records[1]`; crabs keep their busy/idle look
- [x] servers: a pane with a listening port (terminal `ports`, then `terminal.ports_changed`) counts as a server and shows `:<port>` in its detail line; keep the name list for panes Rex reports no ports for
- [x] write tests for the root record, the port detail and the dirty/debounce logic
- [x] run `rex do "$PWD/rex-crab-pond/test.lua"` - must pass

### Task 17: Crab pond toggles and pane ownership

**Files:**
- Modify: `rex-crab-pond/init.lua`
- Modify: `rex-crab-pond/watcher.lua`
- Modify: `rex-crab-pond/settings.lua`
- Modify: `rex-crab-pond/test.lua`

**Depends on:** Task 16

- [x] `disown_block` right after `new_split`
- [x] the toggle action opens or closes the `Crabs` pane itself; the watcher adopts any `Crabs` pane in an agent's tab on `block_created` so "close when the last agent leaves" keeps working
- [x] remove the request file, `request_toggle`/`take_toggle_request` in `settings.lua` and the 0.5 s poll; update the tests that used them
- [x] auto-show: fixed title with an on/off pick and `args = { on = "boolean?" }`; no `config reload`
- [x] write tests for the adopt logic; run `rex do "$PWD/rex-crab-pond/test.lua"` - must pass

### Task 18: Cursor crab tests

**Files:**
- Modify: `rex-crab-pond/test.lua`

**Depends on:** Task 9, Task 17

- [x] the pond already checks adapters before its generic names, takes colours from `agents.list` and dresses non-Claude agents by model; write tests that a Cursor pane is drawn as a Cursor crab in its theme colours with an outfit by model, and fix `pond.lua` only if a test shows a gap
- [x] run `rex do "$PWD/rex-crab-pond/test.lua"` - must pass

### Task 19: rex-resume trust and detect rules

**Files:**
- Modify: `rex-resume/init.lua`
- Modify: `rex-resume/watcher.lua`
- Modify: `rex-resume/test.lua`

**Depends on:** none

- [x] rename our Pi rule to `resume.trust.pi_file` so Rex's built-in `pi` rule stays
- [x] move settings resolution (mode, program list, `native`, defaults when `settings.json` is missing) into one place both files use
- [x] generate `detect = true` rules only when `native` isn't `off`, only for programs the mode allows, and only where the arguments fit (`htop`, `btop`, `top`, `lazygit`, `tig`, `k9s`; `nvim`/`vim`/`vi` with one file under home and `ssh` with one host only in `allow_full`/`any_full`); rules take effect on the next config reload; everything else keeps the typing fallback
- [x] write tests for the rule generation in each mode, with `native: off`, and with no settings file
- [x] run `rex do "$PWD/rex-resume/test.lua"` - must pass

### Task 20: rex-resume listens to Rex's answer

**Files:**
- Modify: `rex-resume/watcher.lua`
- Modify: `rex-resume/test.lua`

**Depends on:** Task 19

- [x] handle `terminal.program_resume_changed`: on `report` with a trusted, chosen record mark the pane native at once; on `rejected` or `untrusted_reason` stop retrying and log the reason; on `clear` and `owner_exited` drop the pane's native state so the typing fallback applies again; on `rules_changed` save again
- [x] keep one retry for reports that send no event (ignored reports); replace the "Rex says nothing back" comment
- [x] write tests for each reason, including that the typing fallback works again after `clear`
- [x] run `rex do "$PWD/rex-resume/test.lua"` - must pass

### Task 21: Cursor in rex-resume

**Files:**
- Modify: `rex-resume/watcher.lua`
- Modify: `rex-resume/init.lua`
- Modify: `rex-resume/test.lua`

**Depends on:** Task 9, Task 20

- [x] `resumable` lookups go by adapter (`agents.of`) or by both program names `cursor-agent` and `agent`; the Cursor entry restores with argv `{ "cursor-agent", "--resume", id }`, command `cursor-agent --resume <id>`
- [x] add `cursor-agent` and `agent` to `default_programs`; add a `resume.trust.cursor` rule in `init.lua` only if Cursor sends its own OSC 7577 report (check the live process once, or leave it out and note it). Cursor sends none, so rex-resume reports for it; the rule was kept on purpose, as without it Rex rejects every one of those reports
- [x] write tests: a Cursor pane under each program name is saved with its chat id and restored with `cursor-agent --resume <id>`, with default and explicit program settings
- [x] run `rex do "$PWD/rex-resume/test.lua"` - must pass

### Task 22: Exec runs tests in a visible split

**Files:**
- Modify: `plugins/rex-flow/skills/exec/SKILL.md`

**Depends on:** none

- [x] in Start step 4 and wave step 4: inside Rex (`REX_BLOCK` set), run the test command with `rex split --keep-open --focus=false --json -- sh -c '<cmd>'`, wait with `rex wait --for <limit> <block>` (exit status = the tests' status; exit 1 after the limit also means "timed out" when the block's process still runs), read the result with `rex capture --unwrap`, zoom the split with `rex zoom --on` when it fails; before each new run close the previous split, and close the last one at Finish; outside Rex, run it with Bash as today
- [x] check: `grep -o '\${user_config\.[a-z_]*}' plugins/rex-flow/skills/exec/SKILL.md | sort | uniq -d` prints nothing, and the skill stays within about 10% of its current length

### Task 23: Verify acceptance criteria

**Files:** none

**Depends on:** Task 1, Task 2, Task 3, Task 4, Task 5, Task 6, Task 7, Task 8, Task 9, Task 10, Task 11, Task 12, Task 13, Task 14, Task 15, Task 16, Task 17, Task 18, Task 19, Task 20, Task 21, Task 22, Task 25

- [x] check each Overview point against the code
- [x] run every suite from Testing - all must pass
- [x] live, in a scratch tab only: `hub_send` with a multi-line message submits once; `hub_read` joins wrapped lines and shows the newest lines; a finished oneshot run marks the parent tab unread with nobody polling; a new sidecar pane follows the window size; the toggles open and close panes; `rex config check` shows the built-in `pi` rule and `pi_file`
- [x] Cursor, live: `review-with.sh cursor off <tiny prompt>` prints findings or `NO ISSUES FOUND`; `hub_run agent=cursor` oneshot and interactive; a one-question council with `cursor` through Hub and with `use_hub=off`; a Cursor pane shows its transcript in the sidecar and a Cursor crab; its chat comes back after a rex-resume restore (note anything skipped because Cursor isn't signed in)

### Task 24: Update documentation

**Files:**
- Modify: `README.md`
- Modify: `agents/README.md`
- Modify: `rex-hub/README.md`
- Modify: `plugins/rex-hub/skills/rex-hub/SKILL.md`
- Modify: `plugins/rex-hub/.claude-plugin/plugin.json`
- Modify: `.claude-plugin/marketplace.json`
- Modify: `plugins/rex-flow/README.md`
- Modify: `rex-sidecar/README.md`
- Modify: `rex-crab-pond/README.md`
- Modify: `rex-resume/README.md`

**Depends on:** Task 23

- [x] Cursor: `agents/README.md` intro count, What ships, Setup at a glance and its own section (how the session and transcript are found, the format caveat); Cursor rows in every agent table; the rex-hub skill, its plugin.json and the marketplace description list Cursor (run as `cursor-agent`); rex-flow README reviewer/third-opinion values, fallback table and council section
- [x] Hub: palette and key use, `agent_state` in `hub_status`, the unread mark, the minimum Rex version (1.0.2) for `input`; rex-flow: councils report blocked agents at once
- [x] sidecar: the new toggle and settings prompts, `view-settings` gone, links open on your device, and a tip to turn on Rex's Program Activity notifications; crab pond: ports and the new toggle; resume: detect rules, the `pi_file` rule and Rex's answer
- [x] root README: Rex version requirement and the new features in the extension and skill summaries

### Task 25: Sweep the Rex Lua concat bug

**Files:**
- Create: `tools/lua-concat-check.lua`
- Create: `tools/lua-concat-check-test.lua`
- Modify: any `*.lua` file under `agents/`, `rex-hub/`, `rex-sidecar/`, `rex-crab-pond/`, `rex-resume/` that the scanner flags

**Depends on:** Task 1, Task 2, Task 3, Task 4, Task 5, Task 6, Task 8, Task 9, Task 11, Task 12, Task 13, Task 14, Task 15, Task 16, Task 17, Task 18, Task 19, Task 20, Task 21

- [x] Rex 1.0.2-preview.1 miscompiles a `..` chain whose last operand is a bracketed `and`/`or` expression with a `..` inside (`"a" .. s .. (n or ("b" .. t))` gives `aSb`; fine when something follows the bracket). Write `tools/lua-concat-check.lua`: a small tokenizer-based scanner (strings, long strings and comments skipped; chains that span lines included) that lists every such chain as `file:line`, and exits non-zero when it finds any
- [x] rewrite every flagged chain to the safe form (the `and`/`or` value in a local, or not last in the chain), with no behaviour change; one short comment per file at most, pointing to the scanner
- [x] write tests for the scanner itself (flags the repro, a multi-line chain, nested parens; ignores the safe forms and code inside strings/comments)
- [x] run the scanner over the five folders - must print nothing; run every Lua suite from Testing - all must pass
