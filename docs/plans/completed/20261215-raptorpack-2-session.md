# raptorpack stage 2: the sidecar with Session

## Overview

- A sidecar pane opens in every tab with an agent and shows its Session tab, for all six agents.
- It replaces four Lua processes' reading with one daemon.
- CHAT, member names and Hub agents come in stage 4.

## Context

- Design and shared names: `docs/raptorpack/design.md`. Read it first. Files that earlier stages create are in their plans, under `docs/plans/` or `docs/plans/completed/`.
- Port, don't redesign: `rex-sidecar/{panel,transcript,plan,watcher,settings}.lua`, `rex-sidecar/parsers/*.lua`, `agents/*.lua` and `ui/init.lua` at `v1.10.0` are the reference for what is shown.
- `rex-sidecar/README.md` describes every box, and `agents/README.md` where each agent keeps its files.
- From stage 1:
  - `paths.ClaudeStatusline()` always uses `~/.claude`; the status line task also wants `$CLAUDE_CONFIG_DIR`.
  - `config.toml` keys match in any letter case, so `config.Set` must not add a second `level`. The file is read only when the daemon starts, until this stage re-reads it.
  - `wire.Start` doesn't handle a running daemon of another version: the first command that starts the daemon decides between `--replace` and an error.
  - An item behind a linked folder is `unavailable`; only a linked file is replaced and put back. This also goes for the linked Pi copy.
  - Every new file in the config or state folder goes into `findOwnFiles` in `internal/setup/run.go`, or `uninstall --purge` leaves it.

## Approach

- The daemon sends data, and the pane makes rows from it. Both use `internal/session`.
- Fixtures come first, so all parsers are checked against what the Lua tests expect.
- `modernc.org/sqlite` comes in here, since Codex, OpenCode, Cursor and agy keep their sessions in SQLite.
- **Base commit:** `49ece6c`. Reviews use `git diff <base>` plus new files from `git status`, not the `git diff <default>...HEAD` that `/rex-flow:exec` uses by itself; put this in every review prompt.

## Testing

- `make check` after every task. The rules under "Tests" in the design apply: no test may reach the real Rex, the real home folder, an agent CLI or the network.

## Live checks

Run by the user, or with the user's OK, after the plan is done. They block no task. Correct the design with what they show.

1. Beside 1.x, as the design's "Trying it beside 1.x" says: own `RAPTORPACK_HOME`, `sidecar.auto_show = false`, a pane labelled `raptorpack trial`. Compare its Session tab with the 1.x one for a running Claude, Codex, agy, Pi and Cursor.
2. Memory of the daemon and one pane after an hour, beside today's Lua processes (about 510 MB).
3. Real sidecars, with 1.x's turned off and `sidecar.auto_show = true`: one opens beside an agent in a tab with one pane and in one with several, `sidecar.width` wide. A changed width resizes it. It closes with the last agent, and after the toggle. One closed by hand and then toggled on again comes once, also after Rex's undo.

## Tasks

### Task 1: Fixture format

**Files:**
- Create: `internal/transcript/testdata/README.md`
- Create: `internal/transcript/testdata/claude/basic.jsonl`

**Depends on:** none

- [x] `testdata/README.md`: one folder per agent, one JSONL file per case with the expected state beside it as JSON, and the Lua test each case comes from; only made-up transcripts, never a real one
- [x] one small Claude case as the example; each parser task adds its own agent's cases from `rex-sidecar/test.lua` (inline strings and tables, about lines 482-3750)
- [x] run `make check` - must pass

### Task 2: Text helpers for transcripts

**Files:**
- Create: `internal/transcript/text.go`
- Create: `internal/transcript/text_test.go`
- Create: `internal/transcript/command.go`
- Create: `internal/transcript/command_test.go`

**Depends on:** Task 1

- [x] from `rex-sidecar/transcript.lua`: lines, first line, short paths, URLs and MCP names, time stamps
- [x] masking of secrets in shown commands (`M.mask`), which must not get weaker than in 1.x
- [x] recognising test commands and read-only commands (`M.test_command`, `split_shell_segments`, `M.is_read_command`)
- [x] write tests with the matching cases in `rex-sidecar/test.lua`, every masking case included
- [x] run `make check` - must pass

### Task 3: Transcript state

**Files:**
- Create: `internal/transcript/state.go`
- Create: `internal/transcript/state_test.go`
- Create: `internal/transcript/activity.go`
- Create: `internal/transcript/activity_test.go`

**Depends on:** Task 2

- [x] `State` with what `M.new_state` holds: prompts, turns, gate, tools, tasks, tests, failures, log, hunks; and the functions that change it
- [x] `Parser` interface
- [x] commands and errors are masked when they go into `State`, not when they are drawn, since the daemon sends them to panes
- [x] background tasks that only poll Hub are marked, for `rex do hub_*`, `raptorpack hub …`, `ask --wait` and `wait`, or they'd show twice
- [x] write tests for state changes with the cases in `rex-sidecar/test.lua`
- [x] run `make check` - must pass

### Task 4: Reading transcripts

**Files:**
- Create: `internal/transcript/reader.go`
- Create: `internal/transcript/reader_test.go`
- Create: `internal/transcript/cases_test.go`

**Depends on:** Task 3

- [x] a reader that goes on from its last offset and keeps half a line; it starts again when the file shrank, was replaced, or the bytes just before the offset changed, as `M.read_new` does
- [x] subagents' own transcripts (`M.new_agent`, `M.read_agent`) through the same reader
- [x] a line that can't be parsed is counted and skipped; a file where nothing parses gives a state that says so
- [x] the test helper that runs the cases in `testdata/` as its README says, which every parser task uses
- [x] write tests for half lines, a replaced and a shrunk file, a rewrite to the same and to a larger size, and broken lines
- [x] run `make check` - must pass

### Task 5: Plan tracking and diff hunks

**Files:**
- Create: `internal/transcript/plan.go`
- Create: `internal/transcript/plan_test.go`
- Create: `internal/transcript/hunks.go`
- Create: `internal/transcript/hunks_test.go`

**Depends on:** Task 3

- [x] from `rex-sidecar/plan.lua`: start, touch and finish events, finding, reading and parsing the plan file, its progress; parsers call it, so it lives here and not in `internal/session`
- [x] one reader for unified diffs and one for replaced text, which the Codex, OpenCode, agy and Cursor parsers share
- [x] write tests with the plan and hunk cases in `rex-sidecar/test.lua`
- [x] run `make check` - must pass

### Task 6: Claude transcripts: prompts, replies and turns

**Files:**
- Create: `internal/transcript/claude.go`
- Create: `internal/transcript/claude_test.go`
- Create: `internal/transcript/testdata/claude/`

**Depends on:** Task 4, Task 5

- [x] from `rex-sidecar/parsers/claude.lua`: records, prompts, replies, turns, usage, compaction and questions
- [x] write fixtures and tests from this agent's cases in `rex-sidecar/test.lua`, read whole and in pieces
- [x] run `make check` - must pass

### Task 7: Claude transcripts: tools and subagents

**Files:**
- Create: `internal/transcript/claude_tools.go`
- Create: `internal/transcript/claude_tools_test.go`
- Modify: `internal/transcript/claude.go`
- Modify: `internal/transcript/claude_test.go`
- Modify: `internal/transcript/testdata/claude/`

**Depends on:** Task 6

- [x] the rest of `rex-sidecar/parsers/claude.lua`: tools, edits, the gate, tasks, plan events, subagents and teammates
- [x] write fixtures and tests from these cases in `rex-sidecar/test.lua`, in `testdata/claude/`
- [x] run `make check` - must pass

### Task 8: Codex transcripts

**Files:**
- Create: `internal/transcript/codex.go`
- Create: `internal/transcript/codex_test.go`
- Create: `internal/transcript/testdata/codex/`

**Depends on:** Task 4, Task 5

- [x] port `rex-sidecar/parsers/codex.lua` as a `Parser` that feeds `State`
- [x] write fixtures and tests from this agent's cases in `rex-sidecar/test.lua`, read whole and in pieces
- [x] run `make check` - must pass

### Task 9: agy transcripts

**Files:**
- Create: `internal/transcript/agy.go`
- Create: `internal/transcript/agy_test.go`
- Create: `internal/transcript/testdata/agy/`

**Depends on:** Task 4, Task 5

- [x] port `rex-sidecar/parsers/agy.lua` as a `Parser` that feeds `State`
- [x] write fixtures and tests from this agent's cases in `rex-sidecar/test.lua`, read whole and in pieces
- [x] run `make check` - must pass

### Task 10: Pi transcripts

**Files:**
- Create: `internal/transcript/pi.go`
- Create: `internal/transcript/pi_test.go`
- Create: `internal/transcript/testdata/pi/`

**Depends on:** Task 4, Task 5

- [x] port `rex-sidecar/parsers/pi.lua` as a `Parser` that feeds `State`
- [x] write fixtures and tests from this agent's cases in `rex-sidecar/test.lua`, read whole and in pieces
- [x] run `make check` - must pass

### Task 11: OpenCode transcripts

**Files:**
- Create: `internal/transcript/opencode.go`
- Create: `internal/transcript/opencode_test.go`
- Create: `internal/transcript/testdata/opencode/`

**Depends on:** Task 4, Task 5

- [x] port `rex-sidecar/parsers/opencode.lua` as a `Parser` that feeds `State`
- [x] write fixtures and tests from this agent's cases in `rex-sidecar/test.lua`, read whole and in pieces
- [x] run `make check` - must pass

### Task 12: Cursor transcripts

**Files:**
- Create: `internal/transcript/cursor.go`
- Create: `internal/transcript/cursor_test.go`
- Create: `internal/transcript/testdata/cursor/`

**Depends on:** Task 4, Task 5

- [x] port `rex-sidecar/parsers/cursor.lua` as a `Parser` that feeds `State`
- [x] write fixtures and tests from this agent's cases in `rex-sidecar/test.lua`, read whole and in pieces
- [x] run `make check` - must pass

### Task 13: Adapter interface and shared reading

**Files:**
- Modify: `internal/agent/agent.go`
- Create: `internal/agent/sqlite.go`
- Create: `internal/agent/sqlite_test.go`
- Create: `internal/agent/files.go`
- Create: `internal/agent/files_test.go`
- Modify: `go.mod`
- Modify: `go.sum`

**Depends on:** Task 3

- [x] `Adapter`: `Session(pane)` (ID, transcript, folder, title, model, effort, context, limits, working or idle), `Subagents(session)`, `ResumeArgv(session)` for partners in stage 4, `Theme`; `pane` has the process, folder and terminal title
- [x] read-only SQLite over `modernc.org/sqlite`, with a short busy timeout, for the agents' own databases
- [x] tail of a file, process arguments and start time, as `agents/util.lua` does
- [x] results are cached, so asking for every member of a tab every 2 s stays cheap
- [x] write tests for a locked database, a missing table and a large file's tail
- [x] run `make check` - must pass

### Task 14: Claude sessions

**Files:**
- Create: `internal/agent/claude.go`
- Create: `internal/agent/claude_test.go`

**Depends on:** Task 13

- [x] session file `sessions/<pid>.json` under `$CLAUDE_CONFIG_DIR` or `~/.claude`, the transcript, the `subagents` folder, and the saved status line input, from `agents/claude.lua`
- [x] working or idle, as `agents/claude.lua` tells it, and `ResumeArgv` (its `resume_argv`)
- [x] write tests with the Claude cases in `agents/test.lua`, a resume command, a missing folder and a file in an unknown format
- [x] run `make check` - must pass

### Task 15: Codex sessions

**Files:**
- Create: `internal/agent/codex.go`
- Create: `internal/agent/codex_test.go`

**Depends on:** Task 13

- [x] the thread named in the pane's title, else the folder's only one, else none, as `agents/codex.lua` decides; its rollout, child threads and usage limits
- [x] working or idle, as `agents/codex.lua` tells it, and `ResumeArgv` (its `resume_argv`)
- [x] write tests with the Codex cases in `agents/test.lua`, a resume command, a missing folder and a file in an unknown format
- [x] run `make check` - must pass

### Task 16: agy sessions

**Files:**
- Create: `internal/agent/agy.go`
- Create: `internal/agent/agy_test.go`

**Depends on:** Task 13

- [x] the conversation whose lock the process holds, else `cache/last_conversations.json`; its transcript, titles and subagents from `conversation_summaries.db`, and the saved status line input, from `agents/agy.lua`
- [x] working or idle, as `agents/agy.lua` tells it, and `ResumeArgv` (its `resume_argv`)
- [x] write tests with the agy cases in `agents/test.lua`, a resume command, a missing folder and a file in an unknown format
- [x] run `make check` - must pass

### Task 17: Pi sessions

**Files:**
- Create: `internal/agent/pi.go`
- Create: `internal/agent/pi_test.go`

**Depends on:** Task 13

- [x] the session the Pi extension recorded, else the folder's newest, and the subagent runs beside it, from `agents/pi.lua`
- [x] working or idle, as `agents/pi.lua` tells it, and `ResumeArgv` (its `resume_argv`)
- [x] write tests with the Pi cases in `agents/test.lua`, a resume command, a missing folder and a file in an unknown format
- [x] run `make check` - must pass

### Task 18: OpenCode sessions

**Files:**
- Create: `internal/agent/opencode.go`
- Create: `internal/agent/opencode_test.go`
- Modify: `internal/setup/run.go`
- Modify: `internal/setup/run_test.go`

**Depends on:** Task 13

- [x] the folder's newest session and child sessions from its database, from `agents/opencode.lua`
- [x] copy its messages to `transcripts/opencode/` in the state folder when one changed; an unfinished message with an open question is copied too, and its answer replaces it
- [x] `findOwnFiles` covers `transcripts/<agent>/` and the files a crash leaves there and beside `installed.json`
- [x] working or idle, as `agents/opencode.lua` tells it, and `ResumeArgv` (its `resume_argv`)
- [x] write tests with the OpenCode cases in `agents/test.lua`, a resume command, a missing folder and a file in an unknown format
- [x] run `make check` - must pass

### Task 19: Cursor sessions

**Files:**
- Create: `internal/agent/cursor.go`
- Create: `internal/agent/cursor_test.go`

**Depends on:** Task 13

- [x] the chat named with `--resume`, else the folder's newest, and chats that name it as parent, from `agents/cursor.lua`
- [x] copy its messages to `transcripts/cursor/` in the state folder when one changed; with blobs missing the last complete copy stays; a chat that was only guessed is never given to two panes
- [x] working or idle, as `agents/cursor.lua` tells it, and `ResumeArgv` (its `resume_argv`)
- [x] write tests with the Cursor cases in `agents/test.lua`, a resume command, a missing folder and a file in an unknown format
- [x] run `make check` - must pass

### Task 20: Drawing helpers

**Files:**
- Create: `internal/ui/text.go`
- Create: `internal/ui/box.go`
- Create: `internal/ui/theme.go`
- Create: `internal/ui/ui_test.go`
- Modify: `go.mod`
- Modify: `go.sum`

**Depends on:** Task 13

- [x] `Row` is a list of spans with text, colour and click ID, so the pane finds clicks without a second layout
- [x] from `ui/init.lua`: widths, clipping, padding, short paths, boxes that fold, sections, bars, gradients, model names
- [x] the six agents' themes, from each adapter's `theme` in `agents/*.lua`
- [x] write tests with the cases of `ui/test.lua`, wide characters and emoji, and a width of 20
- [x] run `make check` - must pass

### Task 21: Session: snapshot, header and main box

**Files:**
- Create: `internal/session/snapshot.go`
- Create: `internal/session/main.go`
- Create: `internal/session/main_test.go`

**Depends on:** Task 20

- [x] `Snapshot`: everything the whole tab draws, as data the daemon sends, with the fields for all boxes in this stage
- [x] header, turn line and main box, from `session_head`, `M.turn_box_lines` and `main_box` in `rex-sidecar/panel.lua`
- [x] an agent whose files can't be read shows the reason in its box, and the other boxes stay
- [x] write golden tests at 40 and 80 columns: idle, working, needs you, finished, and unreadable
- [x] run `make check` - must pass

### Task 22: Session: ADVISOR, GATE and PLAN

**Files:**
- Create: `internal/session/gate.go`
- Create: `internal/session/plan.go`
- Create: `internal/session/gate_test.go`

**Depends on:** Task 21

- [x] `advisor_box`, `gate_box` with its family lists, and `plan_box`
- [x] write golden tests for each box open, folded and empty
- [x] run `make check` - must pass

### Task 23: Session: AGENTS, PROCESSES, OPEN, Receipt

**Files:**
- Create: `internal/session/agents.go`
- Create: `internal/session/open.go`
- Create: `internal/session/receipt.go`
- Create: `internal/session/boxes_test.go`

**Depends on:** Task 21

- [x] `agents_box` for the agent's own subagents; external Hub agents follow in stage 4
- [x] `processes_box` with the matching of live shells from `M.processes`, `open_box` and `receipt_box`
- [x] write golden tests for each box, and tests for matching shells to background tasks
- [x] run `make check` - must pass

### Task 24: Session: MEMBERS and LOG

**Files:**
- Create: `internal/session/members.go`
- Create: `internal/session/log.go`
- Create: `internal/session/members_test.go`
- Create: `internal/session/log_test.go`

**Depends on:** Task 21

- [x] `members_box` with counts, states, model and context, and `M.select`: pinned, else focused, else the last one, else the first; names and CHAT follow in stage 4
- [x] `log_box`, its grouped entries and its colours, from `rex-sidecar/transcript.lua`
- [x] write golden tests for both, and tests for the choice of agent
- [x] run `make check` - must pass

### Task 25: Session: the whole tab

**Files:**
- Create: `internal/session/session.go`
- Create: `internal/session/session_test.go`

**Depends on:** Task 22, Task 23, Task 24

- [x] `Rows(snapshot, cols, now, folds)` calls every box in the order of `M.info_lines`
- [x] write a golden test of the whole tab at 40 and 80 columns, with every box filled and with none
- [x] run `make check` - must pass

### Task 26: Following the selected agent

**Files:**
- Create: `internal/daemon/follow.go`
- Create: `internal/daemon/follow_test.go`
- Create: `internal/daemon/gather.go`
- Create: `internal/daemon/gather_test.go`

**Depends on:** Task 7, Task 8, Task 9, Task 10, Task 11, Task 12, Task 14, Task 15, Task 16, Task 17, Task 18, Task 19, Task 25

- [x] one follower per connected `pane session`, also one started by hand: its tab comes from the block in its hello
- [x] branch, plan and `ps` as `gather` in `rex-sidecar/panel.lua` reads them; nothing while its tab isn't shown
- [x] a snapshot goes out when what it shows changed, at most 5 times a second; a finished turn at once
- [x] for each other agent in the tab `Adapter.Session`, whose working or idle fills in when Rex's state is unknown
- [x] write tests: focus moves, a pinned agent leaves, an agent is replaced in its pane, a hidden tab, and a transcript that keeps growing
- [x] run `make check` - must pass

### Task 27: Opening panes

**Files:**
- Create: `internal/daemon/open.go`
- Create: `internal/daemon/open_test.go`
- Create: `internal/daemon/uistate.go`
- Create: `internal/daemon/uistate_test.go`

**Depends on:** none

- [x] the one helper under "Opening panes" in the design: split or float, disown exactly the new block, the running binary's path, `RAPTORPACK_HOME`, and the share again after 0.5 s
- [x] `ui.json` with our panes and their Rex `instance_id`, sidecars the user closed, and folds
- [x] write tests: the command line with and without `RAPTORPACK_HOME`, a path with spaces, a failed disown, and records of an earlier Rex server
- [x] run `make check` - must pass

### Task 28: Changing one setting

**Files:**
- Create: `internal/config/edit.go`
- Create: `internal/config/edit_test.go`

**Depends on:** none

- [x] `config.Set`: changes or adds one key in `config.toml` and keeps comments and the rest; a broken file is refused, not overwritten
- [x] write tests for a missing file, a new table, comments, and a broken file
- [x] run `make check` - must pass

### Task 36: What the sidecar needs from Rex and from uninstall

**Files:**
- Modify: `internal/rex/types.go`
- Modify: `internal/rex/types_test.go`
- Modify: `internal/rex/rextest/server.go`
- Modify: `internal/rex/rextest/server_test.go`
- Modify: `internal/setup/run.go`
- Modify: `internal/setup/run_test.go`

**Depends on:** Task 27, Task 28

- [x] a tab's top split, as `tab_root` in `rex-sidecar/settings.lua` finds it, so a sidecar spans the whole tab
- [x] the fake Rex knows `session.resize_pane`, `block.close`, `session.close_layer`, and a split as `anchor_id`
- [x] `findOwnFiles` covers `ui.json` and the files a crash leaves beside it and beside `config.toml`
- [x] write tests for each
- [x] run `make check` - must pass

### Task 29: Sidecar panes

**Files:**
- Create: `internal/daemon/sidecar.go`
- Create: `internal/daemon/sidecar_test.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/config/config.go`
- Modify: `internal/config/config_test.go`
- Modify: `internal/session/snapshot.go`
- Modify: `internal/daemon/follow.go`

**Depends on:** Task 26, Task 27, Task 28, Task 36

- [x] settings `sidecar.auto_show` and `sidecar.width` (30); `config.toml` is read again when it changes
- [x] open, label, resize and close one pane per tab, with the rules of `rex-sidecar/watcher.lua`: focus stays, a pane the user closed stays closed, floats and Hub agents open none, two agents share one
- [x] a restarted daemon knows its own panes and the sidecars the user closed from `ui.json`; `Sidecar: ` panes that aren't in it are left alone
- [x] daemon methods for toggle and auto-show, which saves with `config.Set`; folds are saved too
- [x] write tests with the fake Rex server for each rule, a restart after the user closed a sidecar, and two daemons with their own `RAPTORPACK_HOME` on one server
- [x] run `make check` - must pass

### Task 30: The Session pane

**Files:**
- Create: `internal/pane/pane.go`
- Create: `internal/pane/pane_test.go`
- Create: `internal/pane/session.go`
- Create: `internal/pane/session_test.go`
- Create: `internal/cli/pane.go`
- Modify: `internal/cli/cli.go`
- Modify: `go.mod`
- Modify: `go.sum`

**Depends on:** Task 29

- [x] `raptorpack pane session`: a Bubble Tea program that draws the last snapshot, scrolls, and reconnects with a message when the daemon is gone
- [x] the Session keys and clicks of 1.x: folds, members, GATE lists, subagent lanes, the tests and failed commands in Receipt, log; the turn line moves by the pane's own clock
- [x] text from agents is stripped of control characters before it's drawn
- [x] write tests: keys, clicks by span ID, resize, a lost daemon, and an escape sequence in a reply
- [x] run `make check` - must pass

### Task 31: Toggle and the Rex plugin file

**Files:**
- Create: `internal/cli/sidecar.go`
- Modify: `internal/cli/cli.go`
- Modify: `assets/rex/raptorpack.lua`
- Modify: `assets/rex/test.lua`
- Create: `internal/cli/sidecar_test.go`

**Depends on:** Task 30

- [x] `raptorpack sidecar toggle|auto-show on|off [--session] [--block]`: the Rex actions pass both, since an action has no `$REX_BLOCK`
- [x] palette actions "raptorpack: Toggle Sidecar" and "raptorpack: Sidecar Auto-Show"
- [x] `rex_sidecar_toggle` and `rex_sidecar_auto_show` with their 1.x arguments, only with `v1_actions = true`
- [x] write Go tests for the command and Lua cases for both settings of `v1_actions`
- [x] run `make check` - must pass

### Task 32: Status lines

**Files:**
- Create: `internal/cli/statusline.go`
- Create: `internal/cli/statusline_test.go`
- Modify: `internal/cli/cli.go`
- Create: `internal/setup/extras.go`
- Create: `internal/setup/extras_test.go`
- Modify: `internal/setup/items.go`
- Modify: `internal/setup/doctor.go`
- Modify: `internal/paths/paths.go`

**Depends on:** none

- [x] `raptorpack statusline claude|agy`: saves its input where 1.x does, since the crab pond reads it there (`state/statusline/` under `$CLAUDE_CONFIG_DIR` or `~/.claude`, and under `~/.gemini/antigravity-cli`), and prints model and context
- [x] items `statusline-claude` and `statusline-agy`, only when no status line is set; else `doctor` shows the one line to add to the user's own script
- [x] write tests: no status line, an existing one, and a session ID with path characters
- [x] run `make check` - must pass

### Task 33: Pi's state

**Files:**
- Create: `assets/hooks/pi-rex-status.ts`
- Modify: `assets/assets.go`
- Create: `internal/setup/pistatus.go`
- Create: `internal/setup/pistatus_test.go`
- Modify: `internal/setup/items.go`
- Modify: `internal/setup/item.go`
- Modify: `internal/setup/run.go`

**Depends on:** Task 32

- [x] item `pi-status` from `agents/pi-rex-status.ts`; an installed copy that 1.x users made by hand counts as `current` when it's the same
- [x] write tests for install, an older copy, a linked copy and removal
- [x] run `make check` - must pass

### Task 34: Verify acceptance criteria

**Depends on:** Task 1, Task 2, Task 3, Task 4, Task 5, Task 6, Task 7, Task 8, Task 9, Task 10, Task 11, Task 12, Task 13, Task 14, Task 15, Task 16, Task 17, Task 18, Task 19, Task 20, Task 21, Task 22, Task 23, Task 24, Task 25, Task 26, Task 27, Task 28, Task 29, Task 30, Task 31, Task 32, Task 33, Task 36

- [x] check each Overview point against the code
- [x] run `make check` and `make check-isolated` - must pass

### Task 35: Update documentation

**Files:**
- Modify: `docs/raptorpack/developing.md`
- Modify: `docs/raptorpack/design.md`

**Depends on:** Task 34

- [x] `developing.md`: how to add an agent, refresh golden files and add a fixture
- [x] correct the design where the code turned out different

## Live results, 2026-12-17

Run in the real Rex 1.0.2-preview.2, and in a second Rex Server with its own socket, state and config (`rex server run --listen … --state-dir … --config …`), where real sidecars could open without 1.x's watcher.

- **Beside 1.x:** Claude, Codex, agy, Pi and Cursor show the same as 1.x, also focus, pin, folds, failures, a question, and `/new`. GATE counts about 95 checks more than 1.x in a long session, and the transcripts say that the new count is right.
- **Memory:** 26 MB for the daemon and 22 MB for a pane.
- **Real sidecars:** opening in tabs with one pane and several, the focus, the width, the toggle, closing by hand, a daemon restart, two agents, the last agent leaving and the next one coming.
- **`make check-lua`** passes, and the plugin file starts the daemon and its palette actions work.
- **Fixed:** a consult without an answer stayed "consulting" for ever; agy's answered question stayed in OPEN; a Rex restart left the old sidecar as a shell beside a new one (after the fix the second restart closed the one sidecar that `ui.json` still knew; two older leftovers stayed, as they were from before the fix); `--help` was an unknown command.

## Open after this stage

- agy's second review: its quota ran out. Its first one is handled.
- More to look at by hand:
  - Sidecar: auto-show from the palette; Rex's undo after one closes; a pane whose daemon lost its connection while it opened.
  - Drawing: the width of emoji, and colours without `COLORTERM=truecolor`.
  - Status lines: whether agy runs `statusLine.command` through a shell.
  - agy: finding its files with `lsof`.
  - Cursor: a brand-new chat, `/new` before the first message, `--resume` of a chat that another pane shows, a test started in the background.
  - OpenCode: an answer killed midway and then a new prompt, undo, a command without an exit code (counts as passed).
  - Codex and OpenCode: the column types in their databases.
- `TestRexComesAndGoes` failed twice while two people changed its package, and never since (over 150 runs). The cause isn't known.
- Known limits: a new sidecar can count as hidden for a moment before its first picture; the active tab of another Rex session counts as shown; a file rewritten in place with the same last 64 bytes isn't noticed; a tab renamed between two unanswered openings can keep one sidecar to close by hand.
