# RaptorPack 2.6: Dashboard like the sidecar, and routines

**Base commit:** c5b953d

## Overview

- The Agent Dashboard and the sidecar look and work alike: one header, one CHAT look,
  the same boxes, marks, folding and settings page.
- **Routines:** a saved prompt for a project folder that starts on a schedule or by hand
  through the Hub. They are added, switched and read in both panels, the palette and
  the command line.
- Starts missed while the Mac slept or Rex was closed are asked about in one palette question.
- Two ideas from rex-pack: a `? asks you` hint, and a message to an idle agent from the Dashboard.
- It ends as a release candidate 2.6.0. Nothing is pushed, published or installed in the
  maintainer's Rex by this plan.

Not in it: a check command per routine, starts on events, worktrees.

## Context

- `lua/raptorpack/view.lua` has the sidecar's header (`M.header`) and rows, `tabs.lua` the
  tab bar (`M.bar`, `M.hit`), `format.lua` the box (`f.section`, `f.box_state`).
- `dashboard.lua` is the block, `dashboard_view.lua` the page, `dashboard_cards.lua` the cards,
  `dashboard_chat.lua` a CHAT and LAST ACTIVITY of its own in grey, `dashboard_data.lua` the order.
- `box_main.state` turns `done` into `idle`. The Dashboard has its own table, `cards.looks`.
- `keys.lua` makes the rebindable keys (`dashboard_press`, `sidecar_press`).
- Snapshots: `internal/session/snapshot.go` (sidecar, filled by `internal/daemon/follow.go`) and
  `internal/dashboard/data.go` (Dashboard, filled by `internal/daemon/dashboard.go`).
- `internal/store/store.go` has `steps`; a released step never changes, a new one goes to the
  end. An older binary refuses a database with more steps (`ErrNewer`).
- `internal/daemon/hub.go` `start` finds the tab of a parent pane, adds the run and opens the
  float with `internal/daemon/open.go`. `hub_runs` are cleaned after 7 days with their files.
- `transcript.State.LastText` is an agent's last message.
- `threads.Ask` posts a request, `posts` allows a `note` by `raptorpack` without a request.
- `talk.isUser` proves that a command comes from one of our sidecars.
- `internal/daemon/diff.go` opens a file viewer in a float: the pattern for showing an answer.
- `rex.ui.pick` and `rex.ui.input` work only in an action's `run`, outside `pcall`. Rex's
  `client.action` performs an action. A waiting question doesn't hold up its connection, and
  Rex takes it off the screen when that connection closes. An action can't be hidden from the
  palette.

## Approach

- **One look, shared code.** The Dashboard calls the sidecar's functions instead of having its
  own. What both draw moves into the sidecar's module, never into a third copy.
- **Box focus on the Dashboard.** `[` and `]` go through TABS, ROUTINES, CHAT and LAST ACTIVITY.
  TABS has it at first. `↑` `↓` move in the focused box, `←` `→` always pick an agent. `Enter`
  opens a routine in ROUTINES, a message in CHAT, and else goes to the agent. `Space` switches a
  routine in ROUTINES, and else pages down as today.
- **Schedule as one text:** a five-field cron line, or `YYYY-MM-DD HH:MM` for one start. Every
  day, weekdays and weekly are cron lines that the setup writes and the panels show in words.
  Cron lines are read with `github.com/robfig/cron/v3` (one small new dependency).
- **The next start is in the database.** The daemon looks every 5 seconds:
  - due by less than 5 minutes: start it;
  - later: mark it missed (`missed_at`, `missed_count`) and set the next start;
  - the last run still goes: note a `skipped` run and set the next start.
  The next start is saved before the agent starts, so a crash can't start it twice.
- **What a run is.** Oneshot: a Hub run; its answer is copied into `routine_runs`, since Hub
  files go after 7 days. Interactive: the prompt is a request to the agent, new or existing, and
  the run ends when the request is no longer open: answered, failed, expired or cancelled.
- **A new interactive agent stays open** until the user closes it, also after the next start, as
  the user may go on with it. The setup offers `existing` first and says what `new` leaves behind.
- **The tab:** a tab with the routine's tab name in its session, else a tab with an agent in the
  folder, else a new background tab with a shell. A missing session is created with its label.
- **Who may what.** `add` always makes a routine that is off, unless `--on` is given. `--on`, `on`,
  `run`, `edit`, `delete` and `skip` are refused when the caller is an agent. A plain `codex` that
  runs commands outside its pane isn't recognised. This guards against mistakes only, and the
  docs say so.
- **Questions from anywhere.** The daemon performs a palette action of ours with `client.action`
  on a connection of its own, so that a stopped daemon takes its question away. The missed question, `+`, edit and delete
  from a panel all go this way. Task 1 proves it before anything depends on it.
- **References to runs.** `routine_runs` keeps the plain IDs of its Hub run and its request, without
  foreign keys, since those rows are cleaned after 7 and 30 days.
- **Large texts.** Snapshots have clipped, masked answers. The whole answer opens in a float.
  CHAT lines are cut to 300 characters in Go; the Dashboard also gets the whole text of a cut
  post, up to 4,000 characters, for opening it in place.
- **`? asks you`** needs the transcript. The Dashboard reads all of them, the sidecar only the
  selected member's, so the sidecar shows the hint only for that one.
- View state that changes with each draw stays in `self.cache`, as Rex saves `self.state` to disk.
- Rex Server 1.1.0-preview.4 gives wrong arguments to a call that ends a `table.sort` function:
  compare in the function itself. A block method with `args` shorthand takes strings, and a
  method with keys needs a title.

## Testing

- `make check` (Go with `-race`, linters, plugin tests), `make check-server` (Lua units, golden
  screens and smokes on a throwaway Rex Server), `sh tools/test-e2e.sh` (real daemon, stub
  agents), `make check-setup`, `make check-release`.
- `UPDATE=1 make check-server` writes golden screens. Look at each changed one before the commit.
- Go tests of routines use a fake clock and `internal/rex/rextest`. No test reaches the real
  `rex`, a real agent, the real home or a provider.
- Run suites that don't depend on each other at the same time, each in its own clone.
- After each stage: all suites on Rex Server 1.1.0-preview.4.

## Tasks

### Task 1: Prove that the daemon can ask a palette question

**Files:**
- Create: `internal/daemon/prompt.go`
- Create: `internal/daemon/prompt_test.go`
- Create: `lua/raptorpack/routine_actions.lua`
- Create: `lua/raptorpack/test_routine_actions.lua`
- Modify: `lua/raptorpack/actions.lua`
- Modify: `lua/raptorpack/test_actions.lua`
- Modify: `tools/test-server.sh`

**Depends on:** none

- [x] `prompt.go`: `ask(ctx, action, args, session)` performs a palette action with `client.action` on a new connection that it closes after, waits up to 10 minutes, and allows one question at a time
- [x] `routine_actions.lua` with the hidden action `raptorpack_routines_missed` that calls `rex.ui.pick` on the list in its `args` and returns the choice, or the reason for none
- [x] smoke test: a stand-in app client on a throwaway server gets `client_prompt_requested`, answers it, and `ask` returns the answer; also cancelled, and no app connected
- [x] test that a waiting question doesn't hold up another call of the daemon
- [x] if it can't work this way, stop and report before task 18
- [x] run tests - must pass

### Task 2: One state table, with "done" in the sidecar

**Files:**
- Modify: `lua/raptorpack/theme.lua`
- Modify: `lua/raptorpack/box_main.lua`
- Modify: `lua/raptorpack/view.lua`
- Modify: `lua/raptorpack/dashboard_cards.lua`
- Modify: `lua/raptorpack/dashboard_data.lua`
- Modify: `lua/raptorpack/dashboard_view.lua`
- Modify: `lua/raptorpack/dashboard_chat.lua`
- Modify: `lua/raptorpack/test_*.lua` (box_main, view, dashboard_data, dashboard_cards)
- Modify: `testdata/snap/*.txt`, `testdata/snap/boxes/*.txt`

**Depends on:** Task 1

- [x] move `cards.looks` and the state labels to `theme.lua`, used by both panels
- [x] `box_main.state` keeps `done` and `error`; MEMBERS, the agent box and the counts show it as a green `✓ done`
- [x] write tests for each state in both panels and the counts' order (needs you, failed, working, done, idle)
- [x] update and look at the sidecar goldens that change
- [x] run tests - must pass

### Task 3: One header and tab bar

**Files:**
- Modify: `lua/raptorpack/view.lua`
- Modify: `lua/raptorpack/tabs.lua`
- Modify: `lua/raptorpack/sidecar.lua`
- Modify: `lua/raptorpack/test_view.lua`
- Modify: `lua/raptorpack/test_sidecar.lua`

**Depends on:** Task 2

- [x] `view.header` takes the place, the members' states and what goes on the right, so that the Dashboard can call it with its agents
- [x] `tabs.bar` takes spans for its right end (the gear; the scope and the gear on the Dashboard) and gives their click columns
- [x] move the banner and toast rows of `view.rows` into a function both panels call
- [x] write tests for both with the Dashboard's data; the sidecar's goldens stay byte for byte
- [x] run tests - must pass

### Task 4: CHAT that can scroll, select and open

**Files:**
- Modify: `lua/raptorpack/box_chat.lua`
- Modify: `lua/raptorpack/test_box_chat.lua`
- Modify: `internal/session/chat.go`
- Modify: `internal/session/chat_test.go`
- Modify: `internal/daemon/dashboard.go`
- Modify: `internal/daemon/dashboard_test.go`

**Depends on:** Task 2

- [x] `box_chat.chat` takes options: a height with a scroll offset, the selected post, the opened post, and no Dashboard link; without them its rows stay byte for byte
- [x] an opened post shows its whole text wrapped under its line
- [x] a line of the Dashboard's snapshot has `full`, the masked text up to 4,000 characters with its line breaks, only when the line was cut; the sidecar's has none
- [x] write tests for scrolling, selecting, opening, the read error, and `full` with a long, a masked and a short post, and in a snapshot that is too large
- [x] run tests - must pass

### Task 5: The Dashboard's new page

**Files:**
- Modify: `lua/raptorpack/dashboard_view.lua`
- Modify: `lua/raptorpack/dashboard_cards.lua`
- Modify: `lua/raptorpack/dashboard_chat.lua`
- Modify: `lua/raptorpack/dashboard.lua`
- Modify: `lua/raptorpack/test_dashboard*.lua`
- Modify: `testdata/snap/dashboard/*.txt`
- Modify: `tools/test-server.sh`

**Depends on:** Task 1, Task 3, Task 4

- [x] row 1 is the tab bar with `Agents`, the scope and the gear; row 2 the shared header
- [x] TABS as an aqua box, `▸` for the selected tab, the session names inside
- [x] cards in the order needs you, failed, working, done, idle, without state headings
- [x] CHAT is `box_chat.chat`, and the rows of `dashboard_chat.lua` for it go; a test that the same talk gives the same rows in both panels
- [x] CHAT and LAST ACTIVITY below the cards; TABS, CHAT and LAST ACTIVITY fold; the focused box has a reversed title
- [x] below the width of a card beside TABS, everything is one column
- [x] today's keys go on working on the new page, and the smoke tests know its marks
- [x] write golden screens at 160, 120, 80 and 40 columns, one of them folded
- [x] run tests - must pass

### Task 6: The Dashboard's keys

**Files:**
- Modify: `lua/raptorpack/dashboard.lua`
- Modify: `lua/raptorpack/dashboard_view.lua`
- Modify: `lua/raptorpack/test_dashboard.lua`
- Modify: `lua/raptorpack/test_dashboard_keys.lua`
- Modify: `tools/test-server.sh`

**Depends on:** Task 5

- [x] `[` `]` focus a box, `z` folds it, `↑` `↓` move in it, `Enter` opens a CHAT post or goes to the agent
- [x] `Tab` and `Shift+Tab` switch pages (only `Agents` until task 22) and no longer move into CHAT
- [x] folded boxes and the selection are in `self.state`, what a draw sets is in `self.cache`
- [x] `dashboard_press` lists the new keys with titles
- [x] write tests for each key and for clicks on tabs, boxes and the scope
- [x] run tests - must pass

### Task 7: Settings on the Dashboard

**Files:**
- Modify: `lua/raptorpack/dashboard.lua`
- Modify: `lua/raptorpack/dashboard_chat.lua`
- Modify: `lua/raptorpack/settings_page.lua`
- Modify: `lua/raptorpack/test_dashboard_keys.lua`
- Modify: `internal/dashboard/data.go`
- Modify: `internal/daemon/dashboard.go`
- Modify: `internal/daemon/dashboard_test.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/fixtures_test.go`
- Modify: `testdata/snap/dashboard.json`

**Depends on:** Task 6, Task 16

- [x] the Dashboard's snapshot has the settings, as the sidecar's has
- [x] the gear and `,` open the sidecar's settings page; a change runs `raptorpack settings set`; `Esc` closes the page first, then the Dashboard
- [x] `↑` `↓` scroll LAST ACTIVITY while it is focused, so that every run can be reached
- [x] write tests for the page's keys and clicks, a failed change, and settings changed elsewhere
- [x] run tests - must pass

### Task 8: Who asks: the data

**Files:**
- Modify: `internal/transcript/state.go`
- Modify: `internal/transcript/state_test.go`
- Modify: `internal/session/snapshot.go`
- Modify: `internal/daemon/follow.go`
- Modify: `internal/daemon/follow_test.go`
- Modify: `internal/dashboard/data.go`
- Modify: `internal/dashboard/data_test.go`
- Modify: `internal/daemon/dashboard.go`

**Depends on:** Task 7

- [x] `State.Asks()`: the last message's last line that isn't empty ends with `?` or `？`, also before closing quotes, brackets or `*`
- [x] an `asks` field for the sidecar's selected member and every Dashboard agent, only when the turn has ended and the agent isn't blocked
- [x] write tests with real endings (a question, a question in the middle, a code block) and for a new turn that clears it
- [x] run tests - must pass

### Task 9: Who asks: the panels

**Files:**
- Modify: `lua/raptorpack/theme.lua`
- Modify: `lua/raptorpack/box_main.lua`
- Modify: `lua/raptorpack/view.lua`
- Modify: `lua/raptorpack/dashboard_data.lua`
- Modify: `lua/raptorpack/dashboard_cards.lua`
- Modify: `lua/raptorpack/test_*.lua` (box_main, view, dashboard_data, dashboard_cards)

**Depends on:** Task 8

- [x] both panels show `? asks you` in yellow instead of `✓ done` or `○ idle`
- [x] the counts, the order and the pond stay as they are
- [x] write tests for both panels, also with a blocked and a working agent
- [x] run tests - must pass

### Task 10: A message to an idle agent

**Files:**
- Create: `internal/daemon/message.go`
- Create: `internal/daemon/message_test.go`
- Create: `internal/cli/message.go`
- Create: `internal/cli/message_test.go`
- Modify: `internal/cli/cli.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/talk.go`
- Modify: `internal/daemon/hub.go`
- Modify: `lua/raptorpack/dashboard.lua`
- Modify: `lua/raptorpack/test_dashboard_keys.lua`
- Modify: `tools/test-e2e.sh`

**Depends on:** Task 9, Task 17

- [x] hidden command `raptorpack message --dashboard BLOCK --agent BLOCK -- TEXT`, only for a Dashboard of ours that the plugin runs: `isUser` takes the kinds of blocks it accepts
- [x] a check of its own, since `hubs.ready` also lets a working agent through: idle by Rex and by its own files, and the same program (PID and start) right before typing; else it refuses with the reason and types nothing. The typing itself is taken out of `hubs.input` so that both use it
- [x] `m` opens a text field with the agent's name; a blocked or working agent gives a toast instead
- [x] write tests for idle, working, blocked, gone, a changed program and a caller that isn't our Dashboard
- [x] smoke test with a stub agent that prints what it got
- [x] run tests - must pass

### Task 11: Schedules

**Files:**
- Create: `internal/routine/schedule.go`
- Create: `internal/routine/schedule_test.go`
- Modify: `go.mod`
- Modify: `go.sum`

**Depends on:** none

- [x] `Parse(text)`: a cron line of five fields or `YYYY-MM-DD HH:MM`, with an error that says what is wrong
- [x] `Next(after, zone)`, none for a date that has passed, and `Words()` such as "weekdays 07:00", "Mon 06:00", "once 24 Dec 09:00", or the cron line
- [x] write tests for each kind, both clock changes, the end of a month, 29 February, a line that never comes, and a changed time zone
- [x] run tests - must pass

### Task 12: Routines in the database

**Files:**
- Create: `internal/routine/routine.go`
- Create: `internal/routine/routine_test.go`
- Create: `internal/store/routines.sql`
- Modify: `internal/store/store.go`
- Modify: `internal/store/store_test.go`

**Depends on:** Task 11

- [x] a third step with `routines` (name unique in any case, prompt, folder, session label, tab name, agent, model, mode, reuse, schedule, limit_seconds, enabled, added_by, next_at, missed_at, missed_count, last_window) and `routine_runs` (routine, hub run, request, pane, started, ended, state, by hand, error, answer)
- [x] add, change, switch, delete, list; checks for the name, an existing absolute folder, a known agent, `existing` only with interactive, and a one-time date in the future when it is switched on
- [x] start and end a run, keep the last 10 of each routine
- [x] `Due(now)` as in "Approach", in one transaction with the new next start
- [x] write tests for all of it, a database of 2.5.1 that is brought up to date with its data kept, one that 2.5's steps refuse, and the cleaning of Hub runs and threads that a routine's run names
- [x] run tests - must pass

### Task 13: Tabs and Hub runs for routines

**Files:**
- Create: `internal/daemon/routinetab.go`
- Create: `internal/daemon/routinetab_test.go`
- Modify: `internal/daemon/hub.go`
- Modify: `internal/daemon/hub_test.go`
- Modify: `internal/daemon/open.go`
- Modify: `internal/daemon/open_test.go`

**Depends on:** Task 12

- [x] split `hubs.start` so that a run can start in a named tab without an opener; `raptorpack hub run` stays as it is
- [x] find the tab as in "Approach"; two tabs that fit: the one in `last_window`, else the first
- [x] else open a background tab with a shell in the folder, and create the session when it is missing; wait until the conversation knows the tab
- [x] focus, the active tab and the active session never change
- [x] write tests for each way, a renamed tab, two sessions with one label, and Rex going away in between
- [x] run tests - must pass

### Task 14: The clock and the runs

**Files:**
- Create: `internal/daemon/routines.go`
- Create: `internal/daemon/routines_test.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/threads/threads.go`
- Modify: `internal/threads/threads_test.go`

**Depends on:** Task 13

- [x] every 5 seconds, and when Rex connects: take what is due and start it as in "Approach"; nothing starts while Rex is away
- [x] oneshot: a Hub run with the routine's limit; its end, answer and error are copied into the run
- [x] interactive: the prompt as a request to the first idle or else first agent of that kind in the tab when `existing`, else to a new Hub agent; a request that is no longer open ends the run
- [x] a failed start is saved with its reason; a one-time routine switches off after its run
- [x] a finished oneshot posts a note by raptorpack in the tab's CHAT, `<name>: <first lines>`, which delivers nothing to an agent
- [x] after a restart of the daemon, runs that still go are followed on and ended ones are closed
- [x] write tests with a fake clock: on time, 4 and 6 minutes late, a night asleep, still running, a crash between saving and starting, Rex restarted during a run, a cancelled request
- [x] run tests - must pass

### Task 15: `raptorpack routine`

**Files:**
- Create: `internal/cli/routine.go`
- Create: `internal/cli/routine_test.go`
- Create: `internal/daemon/routinecalls.go`
- Create: `internal/daemon/routinecalls_test.go`
- Modify: `internal/cli/cli.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/daemon/daemon.go`

**Depends on:** Task 14

- [x] `list [--json]`, `add NAME --folder F --agent A [--mode] [--existing] [--schedule] [--session] [--tab] [--model] [--limit] [--on] -- PROMPT`, `edit NAME` with the same options, `on`, `off`, `run`, `skip`, `delete`, `show NAME [--run N]`
- [x] the folder is the caller's and the session its own when they aren't given
- [x] agents may `list`, `show`, `add` without `--on`, and `off`; the rest is refused with a sentence that says to ask the user; `added_by` has the agent's name
- [x] `add` says when it would start next and how to switch it on
- [x] a run whose existing agent was closed ends as failed at once, so that later starts aren't skipped
- [x] write tests for each command, bad values, and an agent as the caller
- [x] run tests - must pass

### Task 16: Opening a run

**Files:**
- Create: `internal/daemon/routineopen.go`
- Create: `internal/daemon/routineopen_test.go`
- Modify: `internal/cli/routine.go`
- Modify: `internal/cli/routine_test.go`
- Modify: `internal/cli/diff.go`
- Modify: `internal/daemon/diff.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/daemon/daemon.go`

**Depends on:** Task 15

- [x] `raptorpack routine open NAME [--run N] --block BLOCK`: a run that goes shows its Hub float or goes to its agent's pane
- [x] an ended run opens its whole answer, or the reason it failed, in a float over the tab of BLOCK, with the file viewer and the private files of `diff`
- [x] a routine's answer in CHAT reads as what its agent said, never as RaptorPack's own words or the user's approval, also for an agent that reads the thread
- [x] write tests for a running, ended, failed and skipped run, an agent whose pane is gone, and the file's removal
- [x] run tests - must pass

### Task 17: Routines from end to end

**Files:**
- Modify: `tools/test-e2e.sh`
- Modify: `tools/testlib.sh`

**Depends on:** Task 16

- [x] smoke tests with stub agents: a oneshot with its answer in CHAT, an interactive one with a new and an existing agent, a closed tab, a failed start, an agent as the caller
- [x] a schedule that comes due in the next minute starts once, also when the daemon restarts right then
- [x] the active tab and the focus are the same before and after each start
- [x] run tests - must pass

### Task 18: Setup questions

**Files:**
- Modify: `lua/raptorpack/routine_actions.lua`
- Modify: `lua/raptorpack/test_routine_actions.lua`
- Modify: `lua/raptorpack/test_actions.lua`
- Modify: `internal/daemon/routinecalls.go`
- Modify: `internal/daemon/routinecalls_test.go`
- Modify: `internal/cli/routine.go`
- Modify: `internal/cli/routine_test.go`
- Modify: `internal/wire/wire.go`
- Modify: `tools/test-e2e.sh`

**Depends on:** Task 1, Task 17

- [x] palette actions "RaptorPack: Add Routine…", "Edit Routine…", "Run Routine…" and "Delete Routine…" that run `raptorpack routine`
- [x] Add asks the name, folder (the open tabs' folders first, or typed text), prompt, agent, mode, existing or new for interactive, and schedule (by hand, every day, weekdays, weekly with its day, once, cron line, each with its time); it adds with `--on`, and a cancelled question adds nothing
- [x] a wrong time, date or folder is asked again with the reason in the title
- [x] the hidden command `routine ask add|edit|delete` has the daemon ask, for `+`, `e` and `x` in the panels; refused for agents
- [x] write tests for each path, and a smoke test with the stand-in app client of task 1
- [x] run tests - must pass

### Task 19: The missed question

**Files:**
- Modify: `lua/raptorpack/routine_actions.lua`
- Modify: `lua/raptorpack/test_routine_actions.lua`
- Modify: `internal/daemon/routines.go`
- Modify: `internal/daemon/routines_test.go`
- Modify: `tools/test-e2e.sh`

**Depends on:** Task 18

- [x] "RaptorPack: Missed Routines" picked in the palette asks the same question, or says that nothing was missed
- [x] when Rex and an app are there: one question with "Run all now", "Skip all" and each routine with when it was missed; one that is chosen runs, and the rest is asked again
- [x] closed: nothing runs, the routines stay missed, and it isn't asked again until another start is missed
- [x] no app or a busy one: ask again a minute later
- [x] write tests for each path with a fake clock, a routine deleted or switched off while the question is open, and a smoke test with the stand-in app client
- [x] run tests - must pass

### Task 20: Routines in the snapshots

**Files:**
- Create: `internal/daemon/routineview.go`
- Create: `internal/daemon/routineview_test.go`
- Modify: `internal/session/snapshot.go`
- Modify: `internal/daemon/follow.go`
- Modify: `internal/dashboard/data.go`
- Modify: `internal/daemon/dashboard.go`
- Modify: `internal/daemon/fixtures_test.go`
- Create: `testdata/snap/routines.json`
- Create: `testdata/snap/routines.w40.txt`, `testdata/snap/routines.w24.txt`
- Modify: `testdata/snap/dashboard.json`

**Depends on:** Task 10, Task 17

- [x] the sidecar's snapshot has the routines whose folder is the tab's repository, one of its worktrees or a folder in it; the Dashboard's has all, with the last 10 runs and their answers clipped and masked
- [x] a routine has its next start in words, its state (running, needs you, done, failed, skipped, missed, new) and who added it
- [x] the Dashboard's snapshot drops the answers first when it is too large
- [x] write tests for the folders, each state and the size; the fixture's screens don't show the routines yet
- [x] run tests - must pass

### Task 21: Routines in the sidecar

**Files:**
- Create: `lua/raptorpack/box_routines.lua`
- Create: `lua/raptorpack/test_box_routines.lua`
- Modify: `lua/raptorpack/view.lua`
- Modify: `lua/raptorpack/sidecar.lua`
- Modify: `lua/raptorpack/test_*.lua` (sidecar and view; the module lists of dashboard, dashboard_keys, dashboard_view, pond and init)
- Modify: `testdata/snap/routines.*.txt`
- Create: `testdata/snap/boxes/routines_*.txt`
- Modify: `tools/test-server.sh`

**Depends on:** Task 18, Task 20

- [x] a row: `●` on or `○` off, the name, the next start or `off`, and the last result: `✓`, `✕ failed`, `running`, `needs you`, `! missed`, or `new, from claude-1`; no box without routines
- [x] ROUTINES comes after OPEN, folds, and its rows are selected with `↑` `↓` like Hub runs and held requests
- [x] with a routine selected: `Space` on or off, `r` run now, `Enter` opens the run; a missed one: `r` runs it, `x` skips it; `+` as a key and in the box's title asks for a new one
- [x] add the keys to `sidecar_press`
- [x] write tests for each state, key and click, long names, and golden screens
- [x] run tests - must pass

### Task 22: Routines on the Dashboard

**Files:**
- Create: `lua/raptorpack/dashboard_routines.lua`
- Create: `lua/raptorpack/test_dashboard_routines.lua`
- Modify: `lua/raptorpack/dashboard_view.lua`
- Modify: `lua/raptorpack/dashboard.lua`
- Modify: `lua/raptorpack/dashboard_data.lua`
- Modify: `lua/raptorpack/test_dashboard*.lua`
- Modify: `lua/raptorpack/test_init.lua`
- Modify: `testdata/snap/dashboard/*.txt`
- Modify: `tools/test-server.sh`

**Depends on:** Task 21

- [x] the ROUTINES box under TABS, with the sidecar's keys
- [x] the `Routines` page: the list on the left by project folder; on the right the selected one's prompt, folder, agent, schedule, next start and last 10 runs with their answers
- [x] on the page also `e` edit and `x` delete, or skip while it is missed
- [x] `r` in a panel comes back within about a second, also when the start needs a new tab, so that no panel freezes; a start that fails later shows as failed
- [x] write tests for the keys, the page without routines (with how to add one), and golden screens at 160, 80 and 40 columns
- [x] run tests - must pass

### Task 26: Confirm an agent's routine before its first start

**Files:**
- Modify: `lua/raptorpack/routine_actions.lua`
- Modify: `lua/raptorpack/box_routines.lua`
- Modify: `lua/raptorpack/test_routine_actions.lua`
- Modify: `lua/raptorpack/test_box_routines.lua`
- Modify: `internal/daemon/routinecalls.go`
- Modify: `internal/daemon/routinecalls_test.go`
- Modify: `internal/cli/routine.go`
- Modify: `internal/cli/routine_test.go`
- Modify: `lua/raptorpack/dashboard.lua`
- Modify: `lua/raptorpack/test_dashboard_keys.lua`
- Modify: `tools/test-e2e.sh`

**Depends on:** Task 22

- [x] `Space` and `r` on a routine that an agent added and that never ran ask first in the palette, with who added it, its prompt, folder, agent and schedule; only a yes switches it on or starts it
- [x] the palette's "Run Routine…" asks the same, and `raptorpack routine on` and `run` print these facts for such a routine
- [x] `x` skips a missed routine in the Dashboard's ROUTINES box too, as in the sidecar
- [x] write tests for yes, no, a routine changed meanwhile, and one of the user's own that isn't asked about
- [x] run tests - must pass

### Task 23: Teach the agents

**Files:**
- Modify: `plugins/raptorpack/skills/raptorpack-hub/SKILL.md`
- Modify: `plugins/raptorpack/.claude-plugin/plugin.json`
- Modify: `plugins/raptorpack/test.sh`
- Modify: `plugins/raptorpack/README.md`
- Modify: `internal/setup/claudeplugin.go`
- Modify: `internal/setup/claudeplugin_test.go`
- Modify: `docs/raptorpack/developing.md`

**Depends on:** Task 15

- [x] a short section "Work for later": when the user asks for something at a later time or again and again, `raptorpack routine add`, tell the user that it is off and how to switch it on
- [x] the skill's description names it, and the plugin's version goes up to 1.3.0
- [x] test that the commands in the skill are ones the CLI knows
- [x] run tests - must pass

### Task 24: Verify acceptance criteria

**Files:**
- Modify: `docs/plans/20261226-dashboard-routines.md`

**Depends on:** Task 19, Task 23, Task 26

- [x] go through each point of the Overview and the Approach and note where it is tested
- [x] run `make check-isolated`, `make check-server`, `tools/test-e2e.sh`, `make check-setup` and `make check-release` on Rex Server 1.1.0-preview.4
- [x] measure the plugin's and the daemon's CPU with 7 tabs, 20 routines and an open Dashboard: no more than 2.5.1 plus one percent
- [x] a database and settings of 2.5.1 work, with chats and Hub runs kept

### Task 25: Update documentation

**Files:**
- Modify: `README.md`
- Modify: `CHANGELOG.md`
- Modify: `docs/raptorpack/design.md`
- Modify: `docs/raptorpack/developing.md`
- Create: `docs/raptorpack/routines.md`
- Modify: `docs/dashboard.png`
- Modify: `docs/sidecar.png`
- Modify: `testdata/pictures/dashboard.json`
- Modify: `testdata/pictures/sidecar.json`

**Depends on:** Task 24

- [x] CHANGELOG `v2.6.0 — unreleased`: first that `Tab` on the Dashboard now switches pages and `]` goes to CHAT, then the new things, and that 2.5 can't open the database again after 2.6 has
- [x] `routines.md`: setup, schedules, missed starts, results, the command line, what agents may do and that this isn't a security barrier, and that the prompt runs with the agent's own permissions
- [x] README: the Dashboard, a Routines section with a link, and the keys; design.md: the parts of this plan
- [x] redraw the pictures with `make pictures`, look at them, and check every link and command
- [x] run `make check` and `make check-release` - must pass
