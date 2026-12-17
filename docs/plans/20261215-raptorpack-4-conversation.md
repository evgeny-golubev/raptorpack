# raptorpack stage 4: threads, asks and Hub

## Overview

- Agents in a tab talk in threads; a question to an agent is tracked until it's answered.
- An asked agent is woken through its hook where that was proven, Codex through `codex queue`, and else by one typed line.
- Hub works from the command line as before, without the 30-second limit.

## Context

- Design and shared names: `docs/raptorpack/design.md`. Read it first. Files that earlier stages create are in their plans, under `docs/plans/` or `docs/plans/completed/`.
- References: `rex-flow/{core,init,watcher,workspaces,chat,push,restore,claude-stream}.lua`, `rex-flow/run-wrapper.sh`, `rex-flow/test.lua`, `rex-flow/test-wrapper.sh`, and `rex-flow/README.md`.
- `docs/raptorpack/hook-checks.md` has the results of stage 1's live check.
- From stage 1:
  - `ask --wait` and `wait` exit 4 when the time is up, since 2 already means wrong arguments.
  - `wire.HookText` needs the request number, so the note on a cut text can name `raptorpack read --request N`.
  - `agent.DetectHub` looks only at a pane's direct children, and the agent of a 1.x oneshot run is a grandchild. `raptorpack hub-exec` starts the agent as its direct child, so the search stays as it is. That holds only while `hub-exec` is the pane's foreground process: the login shell must `exec` it.
  - The hook inbox is only in memory: put open requests back from the database after a daemon restart.
  - The documentation task removes the two "Until stage 4" sentences under "Delivery" in the design.
  - Use a hook route only where `hook-checks.md` says it passed.
  - Every new file in the config or state folder goes into `findOwnFiles` in `internal/setup/run.go`, or `uninstall --purge` leaves it.
- From stage 2:
  - Task 12 also changes `internal/daemon/open.go`: today it can't open a minimized float and runs only our own binary, without a shell. It learns both there. `openPane.share` is a function that reads the setting when it is used.
  - Methods are wired in `Run` in `internal/daemon/daemon.go`, so tasks 13 and 14 change it too.
  - A snapshot has about 1.2 MiB left for CHAT.

## Approach

- The doorbell alone is enough for all six agents, so this stage doesn't wait for hook checks. A route is turned on by one line in `routes.go`.
- Codex 0.178.0 follows a hook's text during a turn but not at its end, so for one simple route its hooks deliver no text. With `--no-daemon` they tell the daemon the session ID, and `codex queue` puts the doorbell line into that session once Codex is idle. Codex takes a queued line as the user's own, so it never has the other agent's text. The line says to read the request with the command and act on it: told only to read, Codex did only that.
- Plain `codex` runs its hooks outside the pane, so its session ID stays unknown and it gets the typed line. `doctor` recommends `codex --no-daemon`.
- The daemon reopens partners itself; Rex's own resume isn't used.
- The external rounds come before the last critical review, so that it sees every fix.
- **Base commit:** `a47d649627eeaac0af5db25f19efa763a195e9ec`. Reviews use `git diff <base>` plus new files from `git status`, not the `git diff <default>...HEAD` that `/rex-flow:exec` uses by itself; put this in every review prompt.

## Testing

- `make check` after every task. The rules under "Tests" in the design apply: no test may reach the real Rex, the real home folder, an agent CLI or the network.

## Live checks

Run by the user, or with the user's OK, after the plan is done. They block no task. Correct the design with what they show.

1. Beside 1.x, in a tab whose agents weren't started by 1.x Hub: ask a second agent something while it's idle, while it works, and while its pane has the focus.
2. One oneshot, one interactive and one partner run, each shown with its agent in `raptorpack status`. Dock the partner and float it back.
3. With the user's OK, since it ends all panes: restart Rex Server with a partner open.
4. For each route that passed in stage 1, one ask with the route on.
5. One ask to an idle `codex --no-daemon`, one to a plain `codex`, and one right after `/new` in Codex, when the daemon may still have the old session ID.

## Tasks

### Task 1: Database

**Files:**
- Create: `internal/store/store.go`
- Create: `internal/store/schema.sql`
- Create: `internal/store/store_test.go`
- Modify: `internal/paths/paths.go`
- Modify: `internal/setup/run.go`
- Modify: `internal/setup/run_test.go`

**Depends on:** none

- [x] open `raptorpack.db` (WAL, 0600), with numbered schema steps in one transaction each; a newer schema than the program's is refused with a clear message
- [x] tables: tabs, members, threads, posts, requests, thread guests, wake-ups, hub runs
- [x] closed threads and ended tabs are deleted after 30 days
- [x] `uninstall --purge` also deletes the database with its `-wal` and `-shm` files
- [x] write tests for a new file, an upgrade, a newer schema, a full disk error, the cleaning and the purge
- [x] run `make check` - must pass

### Task 2: Tabs and names

**Files:**
- Create: `internal/threads/members.go`
- Create: `internal/threads/members_test.go`

**Depends on:** Task 1

- [x] names such as `claude-1` per tab, from `rex-flow/workspaces.lua`: numbered per agent and never given out again in that tab
- [x] a tab is found again after a Rex restart by its folders and panes, and an agent that comes back gets its old name, as `W.sync` and `reclaim` do; a new Hub run never takes a name that waits for its owner
- [x] a tab's address is its label; two tabs with the same label need `session/tab`
- [x] write tests with the workspace cases in `rex-flow/test.lua`, and an open request that reaches its agent after a pane and after a Rex restart
- [x] run `make check` - must pass

### Task 3: Threads and requests

**Files:**
- Create: `internal/threads/threads.go`
- Create: `internal/threads/threads_test.go`
- Create: `internal/threads/requests.go`
- Create: `internal/threads/requests_test.go`
- Create: `internal/threads/limits.go`

**Depends on:** Task 2

- [x] the rules in the design's "Conversation": posts, one request per agent asked, who may read a thread, guests from another tab
- [x] request states and the allowed changes between them, each in one transaction; `delivered` is set once, whichever way wins
- [x] the limits, the hops, and expiry after 24 hours, counted as the design says; a note in the thread tells the asker about an expired request or a closed agent
- [x] a request to an agent that closed waits for that name until it expires
- [x] write tests for every allowed and refused change, two deliveries at once, each limit, expiry, a guest reading another thread, and a restart
- [x] run `make check` - must pass

### Task 4: What an agent is told

**Files:**
- Create: `internal/deliver/frame.go`
- Create: `internal/deliver/frame_test.go`

**Depends on:** Task 3

- [x] the text for a request: from whom, its number, the question, how to answer, and that it isn't the user's approval; cut at 8,000 bytes as the design says
- [x] the doorbell line, one line of plain text of at most 300 characters with the command that reads the rest
- [x] control characters, escape sequences and look-alike frames in a post can't change the frame or type keys
- [x] write tests with hostile posts: newlines, escapes, a copied frame, and very long text
- [x] run `make check` - must pass

### Task 5: Conversation in the daemon

**Files:**
- Create: `internal/daemon/talk.go`
- Create: `internal/daemon/talk_test.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/wire/wire.go`

**Depends on:** Task 3, Task 4

- [x] methods for everything in the design's "Conversation", with `thread` for going on in one
- [x] who speaks and in which tab, as "Who speaks" says: checked against the live panes, else `unknown`; only a raptorpack pane's own connection can be the user
- [x] waiting ends early when an agent is blocked, held or closed, and goes on after a daemon restart
- [x] other agents' text leaves through `internal/deliver/frame.go` only
- [x] write tests: several rounds in one thread, a nested ask after a restart, a cleared `$REX_BLOCK`, another pane's block, a plain shell, and a blocked agent during a wait
- [x] run `make check` - must pass

### Task 6: Conversation commands

**Files:**
- Create: `internal/cli/talk.go`
- Create: `internal/cli/talk_test.go`
- Modify: `internal/cli/cli.go`

**Depends on:** Task 5

- [x] `ask`, `wait`, `answer`, `say`, `hold`, `cancel`, `read [--thread|--request] [--since]` and `who`, with `--thread`, `--tab`, `--json` and long text on standard input
- [x] `ask --wait 60` and `wait` exit 0 when all answered, 4 when the time is up, 3 when an agent is blocked, held or closed; the request stays open
- [x] write tests for each command, its exit codes, an unknown name with the known ones listed, and hostile posts in `read`
- [x] run `make check` - must pass

### Task 7: Delivery

**Files:**
- Create: `internal/deliver/deliver.go`
- Create: `internal/deliver/deliver_test.go`
- Create: `internal/deliver/routes.go`
- Create: `internal/deliver/doorbell.go`
- Create: `internal/deliver/doorbell_test.go`
- Modify: `internal/daemon/inbox.go`
- Modify: `internal/daemon/inbox_test.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/talk.go`

**Depends on:** Task 4, Task 6

- [x] `routes.go`: a table of agent, busy or idle, and route, where only those passed in `docs/raptorpack/hook-checks.md` are on; unchecked means doorbell
- [x] open requests fill the inbox from stage 1, and a hook's confirmation marks them delivered
- [x] the doorbell with the rules of `P.decide` in `rex-flow/push.lua` and the design: idle by Rex or, when that's unknown, by the adapter; unfocused, not blocked, not in error; once in 10 s per pane; nothing while Rex is disconnected
- [x] 30 wake-ups an hour per agent; over it the request waits
- [x] pasted and sent are saved one after the other, with Enter 0.5 s later, as `type_line` in `rex-flow/watcher.lua` does; after a focus change or a daemon restart only Enter is still to do
- [x] a new ask and a change of state start it at once
- [x] write tests: each state, focus between paste and Enter, a new agent in the pane by then, a restart in between, hook and doorbell at once, the limit, and a host that refused the text
- [x] run `make check` - must pass

### Task 21: Waking Codex

**Files:**
- Create: `internal/deliver/codex.go`
- Create: `internal/deliver/codex_test.go`
- Modify: `internal/hook/hook.go`
- Modify: `internal/hook/hook_test.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/setup/doctor.go`
- Modify: `internal/setup/doctor_test.go`
- Modify: `internal/deliver/deliver.go`
- Modify: `internal/daemon/inbox.go`
- Modify: `internal/daemon/inbox_test.go`

**Depends on:** Task 7

- [x] Codex hooks send `session_id` with each call, and the daemon keeps the last one per agent process; they claim no text. A subagent's call changes nothing
- [x] `codex.go`: for an idle Codex with a known session ID, `codex queue --thread <id> --message <doorbell line>` in place of the typed line, with the same limits, but also when the pane has the focus. Without an ID, or when the command fails, the typed line
- [x] `doctor`: when Codex's hooks are installed, a hint to start Codex with `--no-daemon`
- [x] write tests: Codex with and without a session ID, a failed `codex queue` and a message that holds only the doorbell line, all with a fake `codex`; a subagent's call; the hint in `doctor`
- [x] run `make check` - must pass

### Task 8: CHAT and names in Session

**Files:**
- Create: `internal/session/chat.go`
- Create: `internal/session/chat_test.go`
- Modify: `internal/session/snapshot.go`
- Modify: `internal/session/session.go`
- Modify: `internal/session/members.go`
- Modify: `internal/session/members_test.go`
- Modify: `internal/daemon/follow.go`
- Modify: `internal/daemon/follow_test.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/session/open.go`

**Depends on:** Task 5

- [x] the CHAT box of 1.x with replies under their question, and each request's state
- [x] names and open requests in MEMBERS; held requests also in OPEN
- [x] write golden tests for a thread, a council, a held request and an empty tab
- [x] run `make check` - must pass

### Task 9: Agent command lines

**Files:**
- Create: `internal/hub/command.go`
- Create: `internal/hub/command_test.go`

**Depends on:** none

- [x] `M.build_command` of `rex-flow/core.lua` for six agents, three modes, model, read-only and extra arguments
- [x] interactive and partner agents are told their name and how to talk, as `M.chat_howto` does, now with `raptorpack ask` and `answer`
- [x] write tests with every command case in `rex-flow/test.lua`
- [x] run `make check` - must pass

### Task 10: Claude's event stream

**Files:**
- Create: `internal/hub/claudestream.go`
- Create: `internal/hub/claudestream_test.go`

**Depends on:** none

- [x] `claude`'s event stream as readable text, with only the answer saved, from `rex-flow/claude-stream.lua`
- [x] write tests with the stream cases in `rex-flow/test.lua`
- [x] run `make check` - must pass

### Task 11: The run's wrapper

**Files:**
- Create: `internal/hub/exec.go`
- Create: `internal/hub/exec_test.go`
- Create: `internal/cli/hubexec.go`
- Modify: `internal/cli/cli.go`

**Depends on:** Task 6, Task 9, Task 10

- [x] `raptorpack hub-exec`: what `rex-flow/run-wrapper.sh` does, and as carefully: output to `<id>.md` and `.err`, one `.exit` record, the time limit, signals to the whole process group, the OSC 7501 child record, no `OSC7577_TOKEN`
- [x] it works without the daemon, so a run survives a daemon restart
- [x] the agent is a direct child of `hub-exec`, in every mode, so that `agent.DetectHub` finds it
- [x] write tests with the cases of `rex-flow/test-wrapper.sh`, with stub agents
- [x] run `make check` - must pass

### Task 12: Hub runs

**Files:**
- Create: `internal/hub/runs.go`
- Create: `internal/hub/runs_test.go`
- Create: `internal/daemon/hub.go`
- Create: `internal/daemon/hub_test.go`
- Modify: `internal/daemon/open.go`
- Modify: `internal/daemon/open_test.go`
- Modify: `internal/paths/paths.go`
- Modify: `internal/setup/run.go`
- Modify: `internal/setup/run_test.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/wire/wire.go`

**Depends on:** Task 7, Task 11

- [x] start a run in a minimized float labelled `Hub: …` through the pane helper and the user's login shell, which `exec`s `raptorpack hub-exec` and also finds out whether the agent is installed; an unknown agent or folder is refused
- [x] status from the `.exit` file, the pane and the live model, read when a pane closes, at the start and every 2 s while a run is open, so an instant end isn't missed; runs and files deleted after 7 days, and by `uninstall --purge`
- [x] interactive and partner agents join the tab's conversation; their first task is posted there once, already delivered, unless `announce` is off
- [x] `hub read` gives a oneshot's saved answer, or the screen through `format`, as `capture_block` does; a finished run marks its tab unread and `hub stop` goes back, through `client.perform`
- [x] write tests: each mode, the command line with its `exec`, `DetectHub` with the processes of a real `hub-exec` and a stub agent, an agent that isn't installed, an end during the start, a closed float, a timeout, a daemon that was down when the run ended, and no Rex.app connected
- [x] run `make check` - must pass

### Task 13: Moving and talking to runs

**Files:**
- Create: `internal/hub/place.go`
- Create: `internal/hub/place_test.go`
- Modify: `internal/daemon/hub.go`
- Modify: `internal/daemon/hub_test.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/wire/wire.go`

**Depends on:** Task 12

- [x] send (paste, then Enter 0.5 s later), show, minimize, dock at a side with a share, and float back, as `hub_send`, `hub_toggle`, `hub_dock` and `hub_float` do
- [x] write tests for each side, a run that's already there, a closed pane, and a tab that is too small
- [x] run `make check` - must pass

### Task 14: Using CHAT and OPEN

**Files:**
- Modify: `internal/pane/session.go`
- Modify: `internal/pane/session_test.go`
- Modify: `internal/daemon/floats.go`
- Modify: `internal/daemon/floats_test.go`
- Modify: `internal/daemon/talk.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/wire/wire.go`

**Depends on:** Task 8, Task 13

- [x] a click on a message opens the whole post in a float
- [x] a held request in OPEN is answered through the one-line input of stage 3, or cancelled; this is the user speaking
- [x] `View` floats may also open Hub answers in the state folder
- [x] write tests for each click through to the daemon, a cancelled input, and a request that was answered meanwhile
- [x] run `make check` - must pass

### Task 15: Hub commands

**Files:**
- Create: `internal/cli/hub.go`
- Create: `internal/cli/hub_test.go`
- Modify: `internal/cli/cli.go`

**Depends on:** Task 11, Task 13

- [x] `hub run|send|read|status|toggle|stop|dock|float`, with `--wait` for as long as asked, every argument of today's actions (`model`, `cwd`, `readonly`, `args`, `timeout`, `announce`), `--session` and `--parent` for the Rex actions, and `--json` with today's fields
- [x] write tests for each command, waiting past 30 s with a fake clock, and an agent's failed run
- [x] run `make check` - must pass

### Task 16: Partners after a restart

**Files:**
- Create: `internal/hub/restore.go`
- Create: `internal/hub/restore_test.go`
- Modify: `internal/daemon/hub.go`

**Depends on:** Task 13

- [x] remember how each partner resumes (`ResumeArgv`), and open it again after a Rex restart: same run, same name, minimized or docked, from `rex-flow/restore.lua`
- [x] how a run ended is stored with Rex's `instance_id` and the time the daemon last saw that server, as `R.wanted` uses them: Rex going down brings a partner back; `hub stop` and a pane the user closed don't; a daemon restart alone opens nothing
- [x] the leftover shell of a docked partner needs no closing of its own (`R.leftover`): the daemon closes every pane in `ui.json` that came back as an idle shell. The new attempt gets its own exit record
- [x] write tests with the restore cases in `rex-flow/test.lua`
- [x] run `make check` - must pass

### Task 17: Hub agents in Session

**Files:**
- Create: `internal/session/external.go`
- Create: `internal/session/external_test.go`
- Modify: `internal/session/agents.go`
- Modify: `internal/session/snapshot.go`
- Modify: `internal/daemon/follow.go`
- Modify: `internal/pane/session.go`
- Modify: `internal/session/members.go`
- Modify: `internal/session/members_test.go`
- Modify: `internal/pane/session_test.go`

**Depends on:** Task 13, Task 14, Task 15

- [x] external agents in the AGENTS box beside the agent's own, and partners in MEMBERS, with the buttons and marks of 1.x
- [x] clicks show, dock, stop or read a run
- [x] write golden tests for running, waiting for the user, done and failed runs, and tests for the clicks
- [x] run `make check` - must pass

### Task 18: Rex actions and keys for Hub

**Files:**
- Modify: `assets/rex/raptorpack.lua`
- Modify: `assets/rex/test.lua`

**Depends on:** Task 15

- [x] with `v1_actions = true`: `hub_*` with today's names, arguments and result fields, each running the binary; `hub_run` gives the command 28 s, of which it waits at most 22 for an answer
- [x] the 1.x keys for run, send, show and stop (`rex-flow/init.lua`, from line 1308), also only with `v1_actions`; the `chat_*` actions aren't carried over
- [x] palette actions "raptorpack: Hub …" for run, send, show, dock, float and stop with `rex.ui` pickers, in every setup; each passes its session and pane
- [x] write Lua cases for each action's arguments and results
- [x] run `make check` - must pass

### Task 19: Verify acceptance criteria

**Depends on:** Task 1, Task 2, Task 3, Task 4, Task 5, Task 6, Task 7, Task 8, Task 9, Task 10, Task 11, Task 12, Task 13, Task 14, Task 15, Task 16, Task 17, Task 18, Task 21

- [x] check each Overview point against the code
- [x] check that no text from an agent reaches `input` without `internal/deliver/frame.go` or an explicit `hub send`
- [x] run `make check` and `make check-isolated` - must pass

### Task 20: Update documentation

**Files:**
- Modify: `docs/raptorpack/developing.md`
- Modify: `docs/raptorpack/design.md`

**Depends on:** Task 19

- [x] `developing.md`: how to turn a delivery route on, and where a run's files are
- [x] correct the design where the code turned out different
