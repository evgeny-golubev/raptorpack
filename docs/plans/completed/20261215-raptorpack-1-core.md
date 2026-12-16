# raptorpack stage 1: core

## Overview

- A Go binary whose daemon follows Rex, and knows which panes run an agent.
- `setup`, `doctor` and `uninstall` for the Rex plugin file and the agents' hooks.
- A way to check, for each agent, whether its hooks can deliver a message. Stage 4 depends on the results.

## Context

- Design and shared names: `docs/raptorpack/design.md`. Read it first.
- The Lua in this repository stays untouched in this stage.
- `agents/init.lua` (`A.of`, `A.find`, `A.in_process`, `A.hub_process`) and each adapter's `matches` hold the rules for recognising an agent.
- `go1.27.5`, `golangci-lint` and `goreleaser` are installed. `opencode` isn't on this Mac's `PATH`.

## Approach

- The Rex client was tried by hand against the real server before this plan (see "Talking to Rex" in the design), so no task waits for a live check.
- `internal/setup` is one list of items that all install commands share.
- In this stage the hooks deliver a text that the hidden command `raptorpack hook-test` puts in. Stage 4 replaces where the text comes from, not the hooks.
- **Base commit:** `57f8beac82f572843b3ad06bc2225a6cd1f7f908`. Reviews use `git diff <base>` plus new files from `git status`, not the `git diff <default>...HEAD` that `/rex-flow:exec` uses by itself; put this in every review prompt.

## Testing

- `make check` after every task. The rules under "Tests" in the design apply: no test may reach the real Rex, the real home folder or an agent CLI.

## Live checks

Run by the user, or with the user's OK, after the plan is done. They block no task. Correct the design and `hook-checks.md` with what they show.

1. `make check-live`: the Rex client in a session that the test creates and destroys.
2. Delivery for each agent. `export RAPTORPACK_HOME="$HOME/.raptorpack-trial"`, run `raptorpack daemon`, then `raptorpack setup --only hooks-<agent>`, which changes that agent's real settings. Start the agent from the same shell, so its hooks find the trial daemon, and follow `docs/raptorpack/hook-checks.md`. Afterwards run `raptorpack uninstall --purge`. Stage 4 uses a route only when it passed here. OpenCode isn't installed on this Mac, so it stays "not checked" until it is.

## Tasks

### Task 1: Go module, paths and test isolation

**Files:**
- Create: `go.mod`
- Create: `Makefile`
- Modify: `.gitignore`
- Create: `cmd/raptorpack/main.go`
- Create: `internal/cli/cli.go`
- Create: `internal/cli/cli_test.go`
- Create: `internal/paths/paths.go`
- Create: `internal/paths/paths_test.go`
- Create: `internal/testenv/testenv.go`

**Depends on:** none

- [x] create the module; `make build` (`bin/raptorpack`, version `2.0.0-dev` plus the commit until stage 7), `make check`, `make check-isolated`; ignore `bin/`, and limit the `settings.json` pattern in `.gitignore` to the Lua folders that write one
- [x] `cli.Main(args, stdin, stdout, stderr) int` with a command table, `help` and `version`; an unknown command exits 2
- [x] `paths`: every location in the design's Files table, honouring `RAPTORPACK_HOME` for our own folders only
- [x] `testenv.Isolate(t)` as in the design; it also clears `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `PI_CODING_AGENT_DIR`, `OPENCODE_DB`, `XDG_*`, `CLAUDE_CODE_*`, `OSC7577_TOKEN` and `ANTIGRAVITY_ROOT_CONVERSATION_ID`
- [x] write tests for the command table and for paths with and without `RAPTORPACK_HOME`
- [x] run `make check` - must pass

### Task 2: Settings file

**Files:**
- Create: `internal/config/config.go`
- Create: `internal/config/config_test.go`
- Modify: `go.mod`
- Create: `go.sum`

**Depends on:** Task 1

- [x] `Load(path)` with `log.level` as the only key; each later stage adds the keys it uses
- [x] an unknown key or a wrong type is an error that names the key and line; the caller keeps its old settings
- [x] write tests for defaults, a missing file, an unknown key and a wrong type
- [x] run `make check` - must pass

### Task 3: Rex types and the fake server

**Files:**
- Create: `internal/rex/api.go`
- Create: `internal/rex/types.go`
- Create: `internal/rex/types_test.go`
- Create: `internal/rex/rextest/server.go`
- Create: `internal/rex/rextest/server_test.go`
- Modify: `go.mod`
- Modify: `go.sum`

**Depends on:** Task 2

- [x] `API` interface: `Call(ctx, method, payload, out)`, `Block(ctx, session, block, method, args, out)`, `Events()`, `State()`; typed errors with Rex's `code`
- [x] types for sessions, views, windows, layers, blocks, `process` and `program_status`, and events with both wrappings removed and their `seq` kept
- [x] `PaneState(records)`: blocked, then error, then the root record, else unknown, with `kind` and `msg`
- [x] `rextest.Server`: sessions, tabs, panes, `bootstrap`, `conflict` before attach, block methods, `title`, `format`, `server.status`, `client.list` and `client.perform`, pane ownership with `disown_block`, events with `seq`, dropped connections, and a record of every call; an empty `disown_block` list fails the test
- [x] write tests for decoding each event in the design, for `PaneState` with the cases in `agents/test.lua` and `rex-flow/test.lua`, and for the fake's attach rules
- [x] run `make check` - must pass

### Task 4: Rex control client

**Files:**
- Create: `internal/rex/client.go`
- Create: `internal/rex/client_test.go`
- Create: `internal/rex/endpoint.go`
- Create: `internal/rex/endpoint_test.go`
- Create: `internal/rex/live_test.go`
- Modify: `Makefile`

**Depends on:** Task 3

- [x] `Dial(ctx, endpoint)`: handshake, hello, welcome, message size limit, pings, request matching; the reconnect token is never logged or put in an error
- [x] reconnect with a delay of 1 to 30 s; calls in flight fail with a typed error, and subscribers are told to start again from `bootstrap`
- [x] `Endpoint(env, home)`: `unix://` with percent-encoding, else the default socket; refuses the real socket when `testing.Testing()` is true, except in a build with the tag `live`
- [x] `live_test.go` behind the build tag `live`, so an inherited variable can't start it: repeats the design's trial in a session it creates and destroys, and a reconnect; `make check-live` runs it
- [x] write tests for a refused protocol, an error answer, events during a call, a message over the limit, a reconnect and the endpoint rules
- [x] run `make check` - must pass

### Task 5: Messages between the daemon and its clients

**Files:**
- Create: `internal/wire/wire.go`
- Create: `internal/wire/client.go`
- Create: `internal/wire/wire_test.go`

**Depends on:** Task 1

- [x] the lines in the design's "Daemon and clients", with a size limit and typed errors
- [x] a client that connects, calls, subscribes, and reconnects for panes
- [x] `Start(bin)` runs `raptorpack daemon` detached and waits up to 5 s for its socket
- [x] write tests for a version mismatch, a broken line, a server that goes away mid-call, and unknown fields being ignored
- [x] run `make check` - must pass

### Task 6: Daemon lifecycle and socket

**Files:**
- Create: `internal/daemon/daemon.go`
- Create: `internal/daemon/server.go`
- Create: `internal/daemon/log.go`
- Create: `internal/daemon/daemon_test.go`
- Create: `internal/cli/daemon.go`
- Modify: `internal/cli/cli.go`

**Depends on:** Task 2, Task 5

- [x] `raptorpack daemon`: lock (exit 0 when held), 0700 folder, 0600 socket, a stale socket removed only while holding the lock, clean stop on TERM
- [x] `daemon --replace`, and `daemon stop`, which succeeds when none runs
- [x] a log kept under 5 MB; `config.toml` is read at the start
- [x] at the start, `PATH` gets the folders named under "Opening panes" in the design
- [x] a client that stops reading is dropped and never blocks the others
- [x] write tests for two daemons at once, replace, stop without a daemon, a stale socket, and a slow client
- [x] run `make check` - must pass

### Task 7: Finding agents

**Files:**
- Create: `internal/agent/agent.go`
- Create: `internal/agent/detect.go`
- Create: `internal/agent/detect_test.go`

**Depends on:** Task 3

- [x] `Detect(process)`: the six agents from the foreground program or its ancestors, with the `matches` rules in `agents/*.lua`
- [x] `DetectHub(process, children)` for panes labelled `Hub: ` only: looks at the wrapper's children, as `A.hub_process` does
- [x] a process start time with each PID, so a reused PID or pane isn't taken for the same agent
- [x] write tests with the process cases in `agents/test.lua`, including a wrapped Hub agent and each agent's near misses
- [x] run `make check` - must pass

### Task 8: Live view of Rex

**Files:**
- Create: `internal/daemon/model.go`
- Create: `internal/daemon/model_test.go`
- Create: `internal/cli/status.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/cli/cli.go`

**Depends on:** Task 4, Task 6, Task 7

- [x] start: subscribe with `bootstrap`, read the views, then apply newer events; attach to sessions created later
- [x] layout, label and focus from `session_view_changed`, `active_window_changed`, `window_label_changed` and `session_label_changed`; agents from `process_changed`; state from `program_status_changed` and `_removed`; a second look at a new pane after 1 s
- [x] each agent pane has its session, tab, label, title, agent, PID, start time, folder, focus and state, where unknown stays unknown; the model also has Rex's `instance_id`
- [x] after a reconnect the model is rebuilt and compared, so subscribers hear only real changes
- [x] `raptorpack status [--json]`: daemon and Rex versions, the connection, and the agent panes; without a daemon it says so and exits 1
- [x] write tests: an agent starts, works, blocks and exits in an open shell without a layout change, a pane moves to another tab, a change arrives during the start, a session is created and ends, and a reconnect
- [x] run `make check` - must pass

### Task 9: File edits

**Files:**
- Create: `internal/setup/edit.go`
- Create: `internal/setup/edit_test.go`

**Depends on:** Task 1

- [x] whole-file installs, and a marked block added to, replaced in or removed from a text file
- [x] writes through a temporary file and a rename, keeping the mode, never through a link, refusing when the file changed since it was read, with one backup
- [x] write tests: add, run twice, remove gives back the same bytes, CRLF, no newline at the end, a missing file, a linked file and folder, a read-only file, a file changed meanwhile
- [x] run `make check` - must pass

### Task 10: JSON edits

**Files:**
- Create: `internal/setup/jsonedit.go`
- Create: `internal/setup/jsonedit_test.go`

**Depends on:** Task 1

- [x] add an array entry or a key at a nested path such as `hooks.Stop`, creating missing parents, as text in the file's own indentation
- [x] remove it again, with the parents we created once they are empty; every other byte stays
- [x] decode the result and compare it with the expected value; refuse a file or parent of another type
- [x] write tests: nested paths, another tool's entries beside ours, odd indentation, CRLF, `{}`, an empty file, unrelated edits between add and remove
- [x] run `make check` - must pass

### Task 11: Install items and their record

**Files:**
- Create: `internal/setup/item.go`
- Create: `internal/setup/items.go`
- Create: `internal/setup/record.go`
- Create: `internal/setup/item_test.go`

**Depends on:** Task 9, Task 10

- [x] `Item`: `ID`, `Title`, `State` (the design's five, with a reason), `Plan` (files with before and after), `Apply`, `Remove`
- [x] `items.go` has the one list that `setup`, `doctor`, `update` and `uninstall` use; a task that makes an item adds it there and tests it through `--only`
- [x] `installed.json` records what is ours, as the design says, and is saved after each item
- [x] write tests: each state, unrelated edits in a shared file keep `current`, a failure midway leaves a record that `Remove` can undo
- [x] run `make check` - must pass

### Task 12: The Rex plugin file

**Files:**
- Create: `assets/assets.go`
- Create: `assets/rex/raptorpack.lua`
- Create: `assets/rex/test.lua`
- Create: `internal/setup/rexplugin.go`
- Create: `internal/setup/rexplugin_test.go`
- Modify: `internal/setup/items.go`
- Modify: `Makefile`

**Depends on:** Task 4, Task 11

- [x] `raptorpack.lua`: `setup{ bin = … }` starts `raptorpack daemon` detached, once, on every config load; a running one makes it exit 0; a missing binary logs one line and leaves the rest of the config working
- [x] item `rex-plugin`: the file, and the marked block with `bin` at the end of `init.lua`, and `v1_actions = true` only when no 1.x `require` line is active
- [x] `assets/rex/test.lua` with a fake `rex`, run by `make check-lua` only
- [x] write Go tests for the item: a new `init.lua`, one with other plugins' blocks, a second run and removal
- [x] run `make check` - must pass

### Task 13: Texts waiting for hooks

**Files:**
- Create: `internal/daemon/inbox.go`
- Create: `internal/daemon/inbox_test.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/cli/status.go`
- Create: `internal/cli/hooktest.go`
- Modify: `internal/cli/cli.go`

**Depends on:** Task 8

- [x] an inbox per agent process: claim, confirm, and a claim that ends after 10 s, as the design's "Once" says
- [x] one waiter per agent process; a new one ends the old one
- [x] hidden `raptorpack hook-test <pane> "text"` adds a text; `status` shows each pane's last hook call
- [x] write tests: a claim never confirmed, a confirm after the claim ended, two hooks at once, two waiters, and a new agent in the same pane
- [x] run `make check` - must pass

### Task 14: Hook command

**Files:**
- Create: `internal/hook/hook.go`
- Create: `internal/hook/output.go`
- Create: `internal/hook/wait.go`
- Create: `internal/hook/hook_test.go`
- Create: `internal/hook/wait_test.go`
- Create: `internal/cli/hook.go`
- Modify: `internal/cli/cli.go`

**Depends on:** Task 13

- [x] `raptorpack hook <agent> <event>`: reads the agent's JSON, ignores subagents and panes without `$REX_BLOCK`, claims, prints the design's format for that agent and event, confirms; 2 s for the daemon, always fail-open
- [x] `hook pi` and `hook opencode` print `{"id":…,"text":…}` and don't confirm; the plugin file confirms with `hook <agent> done <id>` once its host took the text
- [x] `hook claude wait`: prints to stderr and exits 2 when a text comes; reconnects when the daemon restarts, and ends with a silent exit 0 when its Claude process is gone or its time is up; none for `claude -p`
- [x] write tests for every agent and event, subagents, a stopped daemon, a text over the limit, a daemon restart while waiting, and a dead parent
- [x] run `make check` - must pass

### Task 15: Hook items for Claude, Codex and agy

**Files:**
- Create: `internal/setup/hooks.go`
- Create: `internal/setup/hooks_test.go`
- Modify: `internal/setup/items.go`

**Depends on:** Task 12, Task 14

- [x] every entry holds the binary's full path, quoted, and is added after the existing ones: Codex stores a hook's trust by its position
- [x] Claude: `SessionStart` and `Stop` run `hook claude wait` with `asyncRewake` and a 24 h `timeout`, `PostToolUse` runs `hook claude post-tool`, in `settings.json` under `$CLAUDE_CONFIG_DIR` or `~/.claude`; `unavailable` before 2.1.69
- [x] Codex: `SessionStart`, `PreToolUse`, `PostToolUse` and `Stop` in `hooks.json` under `$CODEX_HOME` or `~/.codex`; its note says to trust them in `/hooks`, again after each change
- [x] agy: the named hook `raptorpack` with `PreInvocation` and `Stop` in `~/.gemini/config/hooks.json`
- [x] write tests for install, second run and removal beside another tool's hooks, for each agent, with stub CLIs for versions and a space in the binary's path
- [x] run `make check` - must pass

### Task 16: Hook items for Pi and OpenCode

**Files:**
- Create: `assets/hooks/pi-raptorpack.ts`
- Create: `assets/hooks/opencode-raptorpack.ts`
- Create: `assets/hooks/hooks.test.mjs`
- Create: `internal/setup/plugins.go`
- Create: `internal/setup/plugins_test.go`
- Modify: `internal/setup/items.go`
- Modify: `assets/assets.go`
- Modify: `Makefile`

**Depends on:** Task 12, Task 15

- [x] Pi: on `agent_start`, `tool_execution_end`, `turn_end` and `agent_end`, and every 5 s while idle, runs `hook pi` and passes the text to `sendUserMessage`, with `deliverAs: "steer"` while it works; installed in `$PI_CODING_AGENT_DIR/extensions/` or `~/.pi/agent/extensions/`
- [x] OpenCode: on `session.idle` of a session without a parent, runs `hook opencode` and calls `client.session.prompt`; installed in `$XDG_CONFIG_HOME/opencode/plugins/` or `~/.config/opencode/plugins/`
- [x] the installed file holds the binary's full path; Cursor has no item
- [x] write tests with a fake host for both files, run by Node in `make check` and skipped with a message without Node, and Go tests for the items
- [x] run `make check` - must pass

### Task 17: doctor

**Files:**
- Create: `internal/setup/doctor.go`
- Create: `internal/setup/doctor_test.go`
- Create: `internal/cli/doctor.go`
- Modify: `internal/cli/cli.go`
- Modify: `assets/rex/raptorpack.lua`
- Modify: `assets/rex/test.lua`

**Depends on:** Task 16

- [x] `doctor [--json]`, read-only: each item's state, the daemon, the Rex connection and API revision, the agents' versions; every problem has a command or step that fixes it; exits 1 when something is broken
- [x] it connects to Rex itself when the daemon is down, and starts nothing
- [x] palette action "raptorpack: Doctor" opens a float that runs it and waits for a key
- [x] write tests for a healthy setup, each kind of problem, and no daemon
- [x] run `make check` - must pass

### Task 18: setup and uninstall

**Files:**
- Create: `internal/setup/run.go`
- Create: `internal/setup/run_test.go`
- Create: `internal/cli/setup.go`
- Modify: `internal/cli/cli.go`
- Create: `docs/raptorpack/hook-checks.md`

**Depends on:** Task 17

- [x] `setup [--yes] [--dry-run] [--only id,…]`: a numbered list to turn items on and off, the changes as a diff, one question, then apply; stops at the first failure and says what was done; prints `rex config reload`
- [x] `uninstall [--yes] [--purge]`: stops the daemon, removes what `installed.json` lists, asks about files the user edited; settings and state go only with `--purge`
- [x] `hook-checks.md`: for each agent and route (busy, idle), the steps with `hook-test`, plus a subagent's hook call, a daemon restart while idle and, for Claude, 10 quick wake-ups in a row, `/restart` and an idle hour; and a table for version, date and result, all "not checked"
- [x] write tests in a temporary home: first run, second run changes nothing, dry run writes nothing, a failure midway and the next run, uninstall gives back the original files
- [x] run `make check` - must pass

### Task 19: Verify acceptance criteria

**Depends on:** Task 1, Task 2, Task 3, Task 4, Task 5, Task 6, Task 7, Task 8, Task 9, Task 10, Task 11, Task 12, Task 13, Task 14, Task 15, Task 16, Task 17, Task 18

- [x] check each Overview point against the code
- [x] run `make check` and `make check-isolated` - must pass
- [x] check that the stage's diff touches no Lua outside `assets/`

### Task 20: Update documentation

**Files:**
- Create: `docs/raptorpack/developing.md`
- Modify: `docs/raptorpack/design.md`

**Depends on:** Task 19

- [x] `developing.md`: building, the `make` targets, running a build beside 1.x, the live checks
- [x] correct the design where the code turned out different

## Open after this stage

Not checked in a real Rex or agent yet:

- `make check-live`, and everything in `docs/raptorpack/hook-checks.md`.
- The Rex plugin file has only run against a fake `rex`: the daemon's start on a config load, and the palette action "raptorpack: Doctor". Does the Doctor float get the login shell's `PATH`? If not, it shows every agent as not installed.

Known limits:

- Plain `raptorpack setup --yes` in a trial also installs the Rex plugin, which doesn't work with a trial's `RAPTORPACK_HOME`.
- A hard kill between writing a temporary file and renaming it leaves a hidden `.<name>.*.tmp` beside the file.
- `uninstall` says "still installed" when the user has a file of their own at one of our paths.
- When an agent's variable moves its folder, a link that we replaced in the old folder comes back only at the next `uninstall`.
- If Rex drops a `session_destroyed` event and the session is then reopened, the daemon may stay "not connected" until it reconnects.
- An edit saved in the moment between the last check and our write or delete is lost.
