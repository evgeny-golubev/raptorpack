# Answer questions from the panels, Autopilot and progress reports

**Base commit:** 61831423

## Overview

Ideas from agterm-hub (github.com/umputun/agterm-hub, MIT), fitted to RaptorPack. Three
stages, each usable without the next:

1. **Answer Claude's questions** from the sidecar and the Dashboard. Today the panels only
   show that Claude asks, and the user has to go to its pane.
2. **Autopilot,** off until the user switches it on: a question gets the answer that Claude
   recommends once its clock runs out.
3. **Progress reports:** handed-off agents say their stage and their result in plain text
   lines, so a run that stopped halfway no longer looks finished.

Not in scope: other agents' questions, permission prompts and plan approvals, task history,
a GitHub list, reading dialogs from the screen.

## Context

- `internal/hook/wait.go`: `claude wait` holds a hook open for up to 24 hours, reconnects
  after a daemon restart, and ends with its Claude. The question hook works the same way.
- `internal/hook/hook.go`: `input`, `ignored` (a subagent's hook does nothing), `caller`.
- `internal/session/snapshot.go`: `waitingQuestions` reads open `AskUserQuestion` calls from
  `state.Waiting`; `Questions` also has plans and questions in the last reply.
- `internal/daemon/routinecalls.go`: `asAgent` and `userOnly` refuse a caller that is an agent.
- `internal/daemon/routineform.go` and `lua/raptorpack/routine_form.lua`: the float block
  `dev.raptorpack.routine`, with its state in the block.
- `internal/daemon/uistate.go`: `ui.json`, what outlives the daemon.
- `internal/hub/command.go`: `Argv` and `FirstPrompt` build an agent's task.
- `internal/store/store.go`: `steps`, now 3.
- `plugins/raptorpack/scripts/review-with.sh` starts Hub oneshots whose answer must be exact,
  such as `NO ISSUES FOUND`. The council starts interactive agents without a task.
- `lua/raptorpack/dashboard_data.lua` copies a fixed list of fields into each Dashboard row.
- `internal/daemon/fixtures_test.go` makes and checks `testdata/snap/*.json`, which also hold
  the settings.
- RPC methods are registered in `internal/daemon/daemon.go`. `settings set` writes the file
  itself in `internal/cli/settings.go` and only then tells the daemon.

**Tried live on 2026-12-31 with Claude Code 2.1.358:**

- `PermissionRequest` with the matcher `AskUserQuestion` runs beside the dialog, which stays
  usable in the terminal.
- This output answers it, and Claude goes on:
  `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow","updatedInput":{…the tool_input as it came…,"answers":{"<question>":"<answer>"}}}}}`
- Three questions in one call, a multiple choice as `Apple, Plum`, and a typed answer work.
- After an answer in the terminal, Claude doesn't end the waiting hook. `PostToolUse` runs.
- After Esc no hook runs at all, neither `PostToolUse`, `PostToolUseFailure` nor `Stop`.
  Only the transcript tells.
- The payload of `PermissionRequest` has no `tool_use_id`.

## Approach

**One question per Claude process.** The daemon keeps the held questions in memory, by the
agent's process. The hook keeps the raw `tool_input` and builds the output itself; the daemon
only gives it the answers. After a daemon restart the hook hands the same question in again,
under the same ID, which the hook makes.

**A held question ends** with the first of these:

- an answer from the panel or Autopilot, once the hook confirmed that it printed it
- `PostToolUse` of an `AskUserQuestion` of the same process. That of another tool doesn't
  count, as tools run side by side
- the transcript: the call with the same question texts was open and is gone, or a prompt or
  the end of a turn came after the question did (Esc too)
- a newer question of the process, or the process's end

The daemon reads the transcript of each agent with a held question itself, as the panels only
read the ones they show. The `claude wait` hook says nothing about a question: an old one can
reconnect after it.

**Answers go by place, not by text:** the float sends the numbers of the picked options or a
typed text for each question, and the daemon takes the labels from the question as it came.

**Autopilot** lives in the daemon too: its clocks in memory, and which agents the user
switched in `ui.json`, by block and process. An agent's own switch, on or off, wins over the
setting for all agents. Taking over writes "off" for that agent.

**Reports are text,** since the sandboxes of Codex and agy can't reach the daemon, and a
Claude oneshot can't answer a permission prompt. A task that starts with `/` gets no extra
lines, as they would become the command's arguments. `review-with.sh` needs an exact answer and
switches them off with `--report=false`; setup installs it together with its `raptorpack`.

## Testing

- `make check`, `make check-server`, `make check-e2e`, `make check-setup`. The suites don't
  depend on each other: run them at the same time, each in its own clone, with one shared Go
  build cache.
- Hermetic: throwaway Rex Servers, stub agents, a temporary HOME. Never the real `rex`, an
  agent's program, a provider or the clipboard.
- Goldens: `UPDATE=1 make check-server`, then read each changed file.
- A background run without CPU use or output for 5 minutes is stale: sample it, stop it by its
  own PID, and run it again. Workers clean up what they made.

## Tasks

### Task 1: Hold Claude's question in a hook

**Files:**
- Create: `internal/hook/question.go`
- Create: `internal/hook/question_test.go`
- Modify: `internal/hook/hook.go`
- Modify: `internal/hook/wait.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/cli/hook_test.go`

**Depends on:** none

- [ ] `wire`: `MethodHookQuestion` takes a `HookQuestion` (the `HookCall`, a random ID made by the hook, and the questions with header, text, multiSelect, and the options' labels and descriptions) and stays open until it gives the answers by question text, or `Over`; `MethodHookQuestionDone` confirms. `HookCall` gets `Tool`
- [ ] `raptorpack hook claude question`: hold it like `wait` (same 24 hour limit, retry after a lost daemon, end with the process, skip `claude -p` and subagents), then print the output from "Context" with the raw `tool_input` kept as it came, and confirm. Share the reconnect loop with `wait` instead of copying it
- [ ] `claude post-tool` sends the payload's `tool_name` as `Tool`
- [ ] write tests for: an answer, `Over`, no daemon, a daemon restart with the same ID, `-p`, a subagent, a payload that isn't valid, unknown fields kept in `updatedInput`
- [ ] run tests - must pass

### Task 2: Set up the question hook

**Files:**
- Modify: `internal/setup/hooks.go`
- Modify: `internal/setup/hooks_test.go`
- Modify: `internal/setup/run_test.go`

**Depends on:** Task 1

- [ ] `PermissionRequest` with the matcher `AskUserQuestion` and `wait`'s timeout; `groupEntry` learns a matcher; uninstall takes it out again
- [ ] write tests for: setup twice, an upgrade from 2.8's hooks, uninstall beside a user's own `PermissionRequest` hook, and what uninstall leaves
- [ ] run tests - must pass

### Task 3: Held questions in the daemon

**Files:**
- Create: `internal/daemon/questions.go`
- Create: `internal/daemon/questions_test.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/inbox.go`
- Modify: `internal/wire/wire.go`

**Depends on:** Task 1

- [ ] keep the held questions by agent process, and end them as listed in "Approach"; an answer that the hook didn't confirm within 10 seconds fails, and the question is open again if its hook comes back
- [ ] read the transcript of each agent with a held question through its adapter, only while it's held, also with no sidecar and no Dashboard open
- [ ] methods to show a question (`open`, `answered`, `over`) and to answer it by its ID: for each question the picked places or a text. They return once Claude has the answer. Answering is refused for an agent with `userOnly`'s check. The answer uses the original labels, several joined with ", "; the shown texts are cleaned of control characters
- [ ] write tests for: both orders of answer and terminal, a `PostToolUse` of another tool, Esc with no panel open, a question held before the transcript has it and one that ended before it was read, a daemon restart with an old `wait` hook in both orders, a newer question, the process's end, two answers at once, a place out of range, one pick only for a single choice, an answer from an agent's pane
- [ ] run tests - must pass

### Task 4: The `question` command

**Files:**
- Create: `internal/cli/question.go`
- Create: `internal/cli/question_test.go`
- Modify: `internal/cli/cli.go`

**Depends on:** Task 3

- [ ] `raptorpack question show ID` prints JSON, `raptorpack question answer ID --answers JSON` sends the answers and exits 0 once Claude has them
- [ ] write tests for: both, an unknown ID, answers that aren't valid JSON, a question that is over, no daemon
- [ ] run tests - must pass

### Task 5: The question in the snapshots

**Files:**
- Modify: `internal/session/snapshot.go`
- Modify: `internal/session/snapshot_test.go`
- Modify: `internal/dashboard/data.go`
- Modify: `internal/dashboard/data_test.go`
- Modify: `internal/daemon/follow.go`
- Modify: `internal/daemon/follow_test.go`
- Modify: `internal/daemon/dashboard.go`
- Modify: `internal/daemon/dashboard_test.go`
- Modify: `internal/daemon/questions.go`
- Modify: `internal/daemon/questions_test.go`

**Depends on:** Task 3

- [ ] the sidecar's snapshot gets `ask` for the shown agent, and each Dashboard agent too: the held question's ID, its first question masked and cut, and how many there are
- [ ] `Questions` leaves out the texts that `ask` has, so OPEN doesn't show them twice
- [ ] a change of a held question writes the snapshots at once
- [ ] write tests for: a held question, one without a hook (as today), its end, masking and limits
- [ ] run tests - must pass

### Task 6: Open the question float

**Files:**
- Create: `internal/daemon/questionform.go`
- Create: `internal/daemon/questionform_test.go`
- Modify: `internal/daemon/routineform.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/resume.go`
- Modify: `internal/daemon/resume_test.go`
- Modify: `internal/cli/question.go`
- Modify: `internal/cli/question_test.go`
- Modify: `internal/wire/wire.go`

**Depends on:** Task 4, Task 5

- [ ] `raptorpack question ask ID --block PANE` opens the block `dev.raptorpack.question` in a float in PANE's tab, or goes to the one that is open for that question. Reuse `openForm`, with the flavor as a field
- [ ] uninstall closes these floats too, and resume doesn't record them
- [ ] write tests for: opening, opening twice, a question that is over, an agent that calls it, uninstall, resume
- [ ] run tests - must pass

### Task 7: The question float's block

**Files:**
- Create: `lua/raptorpack/question_form.lua`
- Create: `lua/raptorpack/test_question_form.lua`
- Modify: `lua/raptorpack/routine_form.lua`
- Modify: `lua/raptorpack/init.lua`
- Modify: `lua/raptorpack/test_init.lua`
- Modify: `tools/test-server.sh`

**Depends on:** Task 6

- [ ] one question at a time: ↑↓ and a click pick, Space ticks in a multiple choice, Enter goes on and sends after the last, Backspace in a list goes back, "Type something else" opens the text field, Esc closes and answers nothing. The answers are in `self.state`, so a reload keeps them
- [ ] it asks `question show` every second: over → `answered in the terminal`, and it closes after 2 seconds; a failed send shows the reason and keeps the answers
- [ ] export what it shares with `routine_form.lua` (closing with the focus given back, the busy queue) from there instead of copying it
- [ ] the stub CLI of `tools/test-server.sh` answers `question show`, with a smoke check like `smoke_routine_form`
- [ ] write tests for: one and several questions, multiple choice, a typed answer, over while typing, a failed send, a long question and many options in a small float
- [ ] run `make check-server` - must pass

### Task 8: The question in the sidecar

**Files:**
- Create: `testdata/snap/question.json` (and its goldens)
- Modify: `lua/raptorpack/box_agents_open.lua`
- Modify: `lua/raptorpack/view.lua`
- Modify: `lua/raptorpack/sidecar.lua`
- Modify: `lua/raptorpack/help_page.lua`
- Modify: `lua/raptorpack/test_box_agents_open.lua`
- Modify: `lua/raptorpack/test_sidecar.lua`
- Modify: `lua/raptorpack/test_view.lua`
- Modify: `internal/daemon/fixtures_test.go`

**Depends on:** Task 7

- [ ] OPEN shows `ask` first as a row that can be selected like a held request, `? Which color?` and `+2` for two more; Enter or a click opens the float; the footer says `Enter answer`; the help page has it
- [ ] without `ask` nothing changes, also for other agents and without the hook
- [ ] write tests for: selecting, opening, a question that ends while it is selected, the goldens at each width
- [ ] run `make check-server` and `go test ./internal/daemon` - must pass

### Task 9: The question on the Dashboard

**Files:**
- Modify: `lua/raptorpack/dashboard_data.lua`
- Modify: `lua/raptorpack/dashboard_cards.lua`
- Modify: `lua/raptorpack/dashboard_view.lua`
- Modify: `lua/raptorpack/dashboard.lua`
- Modify: `lua/raptorpack/test_dashboard_data.lua`
- Modify: `lua/raptorpack/test_dashboard_cards.lua`
- Modify: `lua/raptorpack/test_dashboard_view.lua`
- Modify: `lua/raptorpack/test_dashboard_keys.lua`
- Modify: `internal/daemon/fixtures_test.go`

**Depends on:** Task 8

- [ ] a card with an `ask` shows `? Which color?` in place of its last activity; Enter and a double click open the float; `o` goes to the agent's pane, for every card; the key list has it
- [ ] without `ask`, Enter goes to the pane as today
- [ ] write tests for both kinds of card, the keys and the goldens at each width
- [ ] run `make check-server` and `go test ./internal/daemon` - must pass

### Task 10: End-to-end check of stage 1

**Files:**
- Modify: `tools/test-e2e.sh`
- Modify: `tools/testlib.sh`
- Modify: `tools/test-setup.sh`

**Depends on:** Task 2, Task 9

- [ ] the stub Claude runs the question hook with a payload like the real one, and writes the transcript lines that the real one writes
- [ ] a real daemon and a throwaway Rex Server: an answer from the float reaches the hook's output; an answer in the terminal and Esc close the float; a daemon restart keeps the question
- [ ] setup and uninstall with the new hook in a throwaway HOME
- [ ] run `make check-e2e` and `make check-setup` - must pass

### Task 11: Autopilot's settings

**Files:**
- Modify: `internal/config/config.go`
- Modify: `internal/config/config_test.go`
- Modify: `internal/config/items.go`
- Modify: `internal/config/items_test.go`
- Modify: `lua/raptorpack/settings_page.lua`
- Modify: `lua/raptorpack/test_settings_page.lua`
- Modify: `lua/raptorpack/test_dashboard_view.lua`
- Modify: `internal/daemon/fixtures_test.go`
- Modify: `internal/cli/docs_test.go`

**Depends on:** Task 10

- [ ] `autopilot.all` (bool, off, with the note "takes what Claude recommends, also a merge, push or delete") and `autopilot.seconds` (int, 10, from 3 to 600)
- [ ] an int item gets a unit, `%` or `s`, which the settings page shows; today it always shows `%`
- [ ] `docSetting` in `docs_test.go` knows `autopilot`
- [ ] write tests for the values and limits, and refresh the fixtures and goldens that hold the settings
- [ ] run `make check-server` and `go test ./...` - must pass

### Task 12: Autopilot's clock

**Files:**
- Create: `internal/daemon/autopilot.go`
- Create: `internal/daemon/autopilot_test.go`
- Modify: `internal/daemon/questions.go`
- Modify: `internal/daemon/questionform.go`
- Modify: `internal/daemon/uistate.go`
- Modify: `internal/daemon/uistate_test.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/follow.go`

**Depends on:** Task 11

- [ ] `ui.json` keeps the user's switch per agent by block, process and its start; it goes with the process. A switch wins over `autopilot.all`
- [ ] a held question of an agent on Autopilot gets a clock of the full time. At its end the answer goes the same way as the float's: the first option whose label ends with `(Recommended)`, all of them in a multiple choice. If any question of the call has none, each gets: `Autopilot answers here, and the user hasn't seen this question. Decide it yourself, and say in one sentence what you chose and why. This approves no merge, push, post, delete, release or deploy, nor anything else that needs the user's yes.`
- [ ] opening the float, or the focus coming to the agent's pane after the question came, stops the clock and switches that agent off. A pane that already had the focus doesn't. After more than 10 seconds of wall clock between two looks, and after a daemon restart, the clock starts again in full. A failed answer isn't tried again: the question is the user's
- [ ] write tests with a fake clock for each of these, for an answer in the terminal in the last moment, for Esc with no panel open, and for a permission prompt and a plan that never get a clock
- [ ] run tests - must pass

### Task 13: Switch Autopilot

**Files:**
- Modify: `internal/cli/question.go`
- Modify: `internal/cli/question_test.go`
- Modify: `internal/cli/settings.go`
- Modify: `internal/cli/settings_test.go`
- Modify: `internal/daemon/autopilot.go`
- Modify: `internal/daemon/autopilot_test.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/wire/wire.go`

**Depends on:** Task 12

- [ ] `raptorpack question autopilot on|off|toggle --agent PANE`: only for a Claude, and refused for an agent like `question answer`
- [ ] `settings set autopilot.*` first asks the daemon whether the caller is an agent, and is refused then. Without a daemon it's refused too, as nobody can tell
- [ ] write tests for: each switch, an agent that calls it, an agent that isn't Claude, the settings from an agent, from the user and without a daemon
- [ ] run tests - must pass

### Task 14: Autopilot in the snapshots

**Files:**
- Modify: `internal/session/snapshot.go`
- Modify: `internal/session/snapshot_test.go`
- Modify: `internal/dashboard/data.go`
- Modify: `internal/dashboard/data_test.go`
- Modify: `internal/daemon/follow.go`
- Modify: `internal/daemon/follow_test.go`
- Modify: `internal/daemon/dashboard.go`
- Modify: `internal/daemon/dashboard_test.go`
- Modify: `internal/daemon/autopilot.go`
- Modify: `internal/daemon/autopilot_test.go`

**Depends on:** Task 13

- [ ] `autopilot` on the agent, and in `ask` when the clock ends and the short text of what it will answer (`decides itself` without a recommendation)
- [ ] LOG gets `autopilot answered: Which color? → Red` for each question, masked and cut, kept in memory while the process runs
- [ ] write tests for: on, off, a clock, its end, LOG, a secret in the question
- [ ] run tests - must pass

### Task 15: Autopilot in the sidecar

**Files:**
- Create: `testdata/snap/autopilot.json` (and its goldens)
- Modify: `lua/raptorpack/box_agents_open.lua`
- Modify: `lua/raptorpack/box_main.lua`
- Modify: `lua/raptorpack/view.lua`
- Modify: `lua/raptorpack/sidecar.lua`
- Modify: `lua/raptorpack/help_page.lua`
- Modify: `lua/raptorpack/test_box_agents_open.lua`
- Modify: `lua/raptorpack/test_box_main.lua`
- Modify: `lua/raptorpack/test_sidecar.lua`
- Modify: `internal/daemon/fixtures_test.go`

**Depends on:** Task 14

- [ ] `A` switches Autopilot for the selected agent, and says why not for one that isn't Claude
- [ ] `AUTO` on the agent box and the MEMBERS row while it's on, in a colour of its own
- [ ] under the question: `autopilot · Red in 8s`, counted down each second from the snapshot's end time; without a clock nothing
- [ ] write tests for the key, the marks, the countdown and its end, and the goldens at each width
- [ ] run `make check-server` and `go test ./internal/daemon` - must pass

### Task 16: Autopilot on the Dashboard

**Files:**
- Modify: `lua/raptorpack/dashboard_data.lua`
- Modify: `lua/raptorpack/dashboard_cards.lua`
- Modify: `lua/raptorpack/dashboard_view.lua`
- Modify: `lua/raptorpack/dashboard.lua`
- Modify: `lua/raptorpack/test_dashboard_data.lua`
- Modify: `lua/raptorpack/test_dashboard_cards.lua`
- Modify: `lua/raptorpack/test_dashboard_view.lua`
- Modify: `lua/raptorpack/test_dashboard_keys.lua`
- Modify: `internal/daemon/fixtures_test.go`

**Depends on:** Task 15

- [ ] `A`, `AUTO` and the countdown on the cards, as in the sidecar
- [ ] write tests for the key, the mark, the countdown and the goldens at each width
- [ ] run `make check-server` and `go test ./internal/daemon` - must pass

### Task 17: Read STAGE and RESULT lines

**Files:**
- Create: `internal/transcript/report.go`
- Create: `internal/transcript/report_test.go`
- Modify: `internal/transcript/state.go`
- Modify: `internal/transcript/state_test.go`
- Modify: `internal/transcript/cases_test.go`

**Depends on:** none

- [ ] `STAGE <analyzing|planning|implementing|reviewing|waiting>: <sentence>` on a line of its own in an agent's text sets the stage; the last one counts; not inside a code fence, a quote or a list
- [ ] `RESULT <good|bad|neutral>: <sentence>` counts only as the last line of the last text of an ended turn. A new prompt clears both
- [ ] one function reads the result from a plain answer too, for a oneshot's file and an answered request
- [ ] write tests for each of the six agents' transcripts: both lines, none, a quoted one, one in a fence, an unknown word, text after the RESULT, a very long line
- [ ] run tests - must pass

### Task 18: Ask handed-off agents for reports

**Files:**
- Modify: `internal/hub/command.go`
- Modify: `internal/hub/command_test.go`
- Modify: `internal/daemon/hub.go`
- Modify: `internal/daemon/hub_test.go`
- Modify: `internal/daemon/routines.go`
- Modify: `internal/daemon/routines_test.go`
- Modify: `internal/cli/hub.go`
- Modify: `internal/wire/wire.go`
- Modify: `plugins/raptorpack/scripts/review-with.sh`
- Modify: `plugins/raptorpack/test.sh`

**Depends on:** Task 16, Task 17

- [ ] at most four lines after the task of a oneshot, an interactive run and a routine, also one that asks an existing agent; not for a partner, a run without a task, a task that starts with `/`, or `--report=false`
- [ ] the saved and shown task stays the user's own text
- [ ] `hub run --report=false`, used by `review-with.sh`
- [ ] write tests for each mode and agent and the exceptions
- [ ] run tests and `sh plugins/raptorpack/test.sh` - must pass

### Task 19: Save the results

**Files:**
- Create: `internal/store/reports.sql`
- Modify: `internal/store/store.go`
- Modify: `internal/store/store_test.go`
- Modify: `internal/hub/runs.go`
- Modify: `internal/hub/runs_test.go`
- Modify: `internal/routine/runs.go`
- Modify: `internal/routine/routine_test.go`
- Modify: `internal/daemon/hub.go`
- Modify: `internal/daemon/hub_test.go`
- Modify: `internal/daemon/routines.go`

**Depends on:** Task 18

- [ ] step 4 adds `reported` (0 when the run wasn't asked for a report, as all old ones), `result` and `result_text` to `hub_runs` and `routine_runs`
- [ ] a oneshot's result comes from its answer when it ends; an interactive run's from its transcript after each turn, also when no panel shows it; a routine's from its answer
- [ ] write tests for: the upgrade of a 2.8 database, each way, a failed run that said `RESULT good` (it stays failed), a run that wasn't asked
- [ ] run tests - must pass

### Task 20: Results in the commands

**Files:**
- Modify: `internal/wire/wire.go`
- Modify: `internal/daemon/hub.go`
- Modify: `internal/daemon/hub_test.go`
- Modify: `internal/daemon/routinecalls.go`
- Modify: `internal/daemon/routinecalls_test.go`
- Modify: `internal/cli/hub.go`
- Modify: `internal/cli/hub_test.go`
- Modify: `internal/cli/routine.go`
- Modify: `internal/cli/routine_test.go`

**Depends on:** Task 19

- [ ] `hub status` and `routine show`, as text and as JSON, have the result, or that an asked run ended without one
- [ ] write tests for each
- [ ] run tests - must pass

### Task 21: Reports in the snapshots

**Files:**
- Modify: `internal/session/external.go`
- Modify: `internal/session/external_test.go`
- Modify: `internal/session/snapshot.go`
- Modify: `internal/session/snapshot_test.go`
- Modify: `internal/dashboard/data.go`
- Modify: `internal/dashboard/data_test.go`
- Modify: `internal/daemon/follow.go`
- Modify: `internal/daemon/dashboard.go`
- Modify: `internal/daemon/routineview.go`
- Modify: `internal/daemon/routineview_test.go`

**Depends on:** Task 20

- [ ] stage and result, masked and cut, on Hub runs, members, Dashboard agents and a routine's runs
- [ ] `no_result` on a run that was asked for a report, ended as `done` and gave none
- [ ] write tests for each, with a secret in the sentence
- [ ] run tests - must pass

### Task 22: Reports in the sidecar

**Files:**
- Create: `testdata/snap/reports.json` (and its goldens)
- Modify: `lua/raptorpack/box_agents_open.lua`
- Modify: `lua/raptorpack/box_routines.lua`
- Modify: `lua/raptorpack/view.lua`
- Modify: `lua/raptorpack/format.lua`
- Modify: `lua/raptorpack/test_box_agents_open.lua`
- Modify: `lua/raptorpack/test_box_routines.lua`
- Modify: `lua/raptorpack/test_view.lua`
- Modify: `lua/raptorpack/test_format.lua`
- Modify: `internal/daemon/fixtures_test.go`

**Depends on:** Task 21

- [ ] while it works: `implementing · an index replaces reading every note`
- [ ] after its end: green `✓` with a good result, red `✗` with a bad one, grey `■` with a neutral one, and the sentence; `ended without a result` in yellow with `■`, never `✓`. A run that wasn't asked looks as today
- [ ] the row stays one line
- [ ] write tests for each state and the goldens at each width
- [ ] run `make check-server` and `go test ./internal/daemon` - must pass

### Task 23: Reports on the Dashboard

**Files:**
- Modify: `lua/raptorpack/dashboard_data.lua`
- Modify: `lua/raptorpack/dashboard_cards.lua`
- Modify: `lua/raptorpack/dashboard_routines.lua`
- Modify: `lua/raptorpack/test_dashboard_data.lua`
- Modify: `lua/raptorpack/test_dashboard_cards.lua`
- Modify: `lua/raptorpack/test_dashboard_routines.lua`
- Modify: `internal/daemon/fixtures_test.go`

**Depends on:** Task 22

- [ ] the cards and the Routines page show them with the sidecar's marks; a card gives the sentence up to two lines
- [ ] write tests for each state and the goldens at each width
- [ ] run `make check-server` and `go test ./internal/daemon` - must pass

### Task 24: Verify acceptance criteria

**Files:**
- Modify: `tools/test-e2e.sh`

**Depends on:** Task 23

- [ ] add to the end-to-end run: Autopilot answers with a wait of 3 seconds, the float stops it, and a stub oneshot's RESULT and a missing one show in the snapshot
- [ ] check each point of the Overview, and that a 2.8 state folder (`ui.json`, database, settings) works
- [ ] idle CPU of the daemon and a sidecar with an open question is as before the change
- [ ] run `make check`, `make check-server`, `make check-e2e` and `make check-setup` - must pass

### Task 25: Update documentation

**Files:**
- Modify: `README.md`
- Modify: `CHANGELOG.md`
- Modify: `docs/raptorpack/design.md`
- Modify: `docs/raptorpack/developing.md`
- Modify: `docs/raptorpack/routines.md`
- Modify: `docs/raptorpack/hook-checks.md`
- Modify: `plugins/raptorpack/skills/raptorpack-hub/SKILL.md`

**Depends on:** Task 24

- [ ] README: answering, Autopilot with a clear warning that it takes a recommended merge, push or delete too, reports, the new keys, settings and commands
- [ ] the rule becomes: RaptorPack never answers a question by itself unless the user turned Autopilot on, and never a permission prompt or a plan
- [ ] CHANGELOG v2.9.0, with first what to do: run `raptorpack setup` for the new hook, start open Claude sessions again, `Enter` on a Dashboard card that asks now opens the question, and 2.8 can't open the database any more. Credit agterm-hub for the ideas
- [ ] design.md: the hook, how a question ends, Autopilot's clock, reports; hook-checks.md: the live findings above; the Hub skill: `--report=false` and how to report
- [ ] run `make check` - must pass, as tests check the docs' commands

## Live checks

By hand, with the user's OK, before a release:

- A real Claude: an answer from the sidecar and one from the Dashboard, Esc, an answer in the
  terminal, and Autopilot.
- One Hub oneshot for each agent, to see whether it gives STAGE and RESULT lines.
- Whether a Claude that was open during `setup` takes the new hook without a restart.
