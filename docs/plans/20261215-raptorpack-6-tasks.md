# raptorpack stage 6: Tasks and Reminders

## Overview

- The Google Tasks and Reminders tabs of 1.x as two sidecar plugins, off by default.
- Agents can list and add tasks and report one done; only the user confirms it.

## Context

- Design and shared names: `docs/raptorpack/design.md`. Read it first. Files that earlier stages create are in their plans, under `docs/plans/` or `docs/plans/completed/`.
- References: `rex-sidecar/{tasks-core,task-actions,task-providers}.lua`, `rex-sidecar/providers/`, `rex-sidecar/tabs/{google-tasks,reminders}.lua`, the Task tabs section in `rex-sidecar/README.md`, and the task tests in `rex-sidecar/test.lua`.
- The protocol's `ask_input`, `data_dir` and actions were defined in stage 3.
- From stage 1:
  - Every new file in the config or state folder goes into `findOwnFiles` in `internal/setup/run.go`, or `uninstall --purge` leaves it.
- From stage 2, to settle before the first task:
  - Methods are wired in `Run` in `internal/daemon/daemon.go`, so add it to the files of task 12.

## Approach

- Both tabs share all code, as in 1.x. The differences are steps, priority and lists.
- Reminders keeps its JavaScript for EventKit: a Go version would need cgo and lose the static binary.
- **Base commit:** `9a843fee9a256e6295b2fbf078f72c1f158e0aab`. Reviews use `git diff <base>` plus new files from `git status`, not the `git diff <default>...HEAD` that `/rex-flow:exec` uses by itself; put this in every review prompt.

## Testing

- `make check` after every task. The rules under "Tests" in the design apply: no test may reach the real Rex, the real home folder, an agent CLI or the network.

## Live checks

Run by the user, or with the user's OK, after the plan is done. They block no task. Correct the design with what they show.

1. Reminders: macOS asks for access once, for the program that runs `osascript`. Check which name it shows when the daemon runs it, and write it into the docs.
2. Google Tasks with the existing sign-in: fetch, add, complete and delete one test task.
3. From an agent: `raptorpack plugin call reminders report_done …`, then confirm it in the tab.

## Tasks

### Task 1: Dates, estimates and titles

**Files:**
- Create: `internal/plugins/tasks/text.go`
- Create: `internal/plugins/tasks/text_test.go`

**Depends on:** none

- [x] from `rex-sidecar/tasks-core.lua`: `parse_date`, `parse_estimate`, `parse_title`, `compose_title`, `parse_entry`, `due_label` and their helpers; today is passed in
- [x] write tests with the cases in `rex-sidecar/test.lua`, a month's end and the days around a clock change
- [x] run `make check` - must pass

### Task 2: The day's model

**Files:**
- Create: `internal/plugins/tasks/model.go`
- Create: `internal/plugins/tasks/model_test.go`

**Depends on:** Task 1

- [ ] ratings from the title or the priority field, the order, recurring tasks, steps, and the lists Now, Today, next 7 days and All
- [ ] next task, time left, too much work, tasks to split, Attention in its order, and the tab's badge with its `!`
- [ ] the daily review's queue and the streak; the review is offered after a key in the tab or a prompt to the agent that day (`last_prompt_at`)
- [ ] write tests with the model cases in `rex-sidecar/test.lua`
- [ ] run `make check` - must pass

### Task 3: Saved state

**Files:**
- Create: `internal/plugins/tasks/state.go`
- Create: `internal/plugins/tasks/state_test.go`

**Depends on:** Task 2

- [ ] one JSON file per source in the plugin's `data_dir`, with the fields of `tasks_state.json` and `reminders_state.json`, so stage 7 can copy them
- [ ] every change reads the file again under a lock and writes it through a rename, since each sidecar runs its own process
- [ ] write tests for two processes changing it, a broken file kept aside, and unknown fields kept
- [ ] run `make check` - must pass

### Task 4: Provider interface and Reminders

**Files:**
- Create: `internal/plugins/tasks/provider.go`
- Create: `internal/plugins/tasks/reminders.go`
- Create: `internal/plugins/tasks/reminders.js`
- Create: `internal/plugins/tasks/reminders_test.go`

**Depends on:** Task 1

- [x] `Provider`: tasks, add, update, move, delete, login, with the two errors "sign in" and "not set up"
- [x] Reminders: `rex-sidecar/providers/apple-reminders` embedded unchanged in what it does, and run with `osascript`; arguments, not script text, carry the titles
- [x] write tests with a stub `osascript`: each command, no access, broken output, and a title with quotes
- [x] run `make check` - must pass

### Task 5: Google sign-in and Keychain

**Files:**
- Create: `internal/plugins/tasks/keychain.go`
- Create: `internal/plugins/tasks/login.go`
- Create: `internal/plugins/tasks/login_test.go`
- Create: `internal/plugins/tasks/keychain_test.go`

**Depends on:** Task 4

- [ ] the same Keychain entries (`google-tasks-client`), so a sign-in from 1.x still works; secrets go to `security -i` on standard input with the rules of `keychain_write`: quotes escaped, line breaks and lines over 4,000 bytes refused
- [ ] import of a client file, and sign-in through the browser with PKCE, a checked `state`, and a listener on 127.0.0.1 only, which ends after 5 minutes
- [ ] write tests with a stub `security` and a local HTTP server: a hostile client file and token, a wrong `state`, a timeout, and no secret in any argument or error text
- [ ] run `make check` - must pass

### Task 6: Google Tasks

**Files:**
- Create: `internal/plugins/tasks/google.go`
- Create: `internal/plugins/tasks/google_test.go`

**Depends on:** Task 5

- [ ] the calls of `rex-sidecar/providers/google-tasks.lua` with `net/http`: paging, completed tasks, steps, token refresh, time limits
- [ ] write tests against a local HTTP server: expired and refused tokens, paging, an error page, and no token in any error text
- [ ] run `make check` - must pass

### Task 7: Sending changes

**Files:**
- Create: `internal/plugins/tasks/sync.go`
- Create: `internal/plugins/tasks/sync_test.go`

**Depends on:** Task 3, Task 4

- [ ] fetch every 60 s while shown; a change shows at once, dimmed, and is sent in order in the background
- [ ] a failed change is undone in the view with its reason; a task added offline gets its real ID afterwards (`rekey`)
- [ ] the state file is read every 5 s while shown, and a newer `changed_at` fetches at once, so an agent's report and another sidecar's change show quickly
- [ ] write tests with a fake provider: order, failure, a fetch during a change, a new ID, sign-in needed, and a report written by another process
- [ ] run `make check` - must pass

### Task 8: Task rows

**Files:**
- Create: `internal/plugins/tasks/rows.go`
- Create: `internal/plugins/tasks/rows_test.go`

**Depends on:** Task 2

- [ ] one task as a row: rating, name, steps, estimate, due day, dimmed while it's being sent; the selected one wraps; click IDs for the mark and the row
- [ ] the lists Today and All from them, with the selection kept when tasks change
- [ ] write golden tests with the row cases in `rex-sidecar/test.lua`, at 40 and 80 columns
- [ ] run `make check` - must pass

### Task 9: Boxes and the Now view

**Files:**
- Create: `internal/plugins/tasks/boxes.go`
- Create: `internal/plugins/tasks/boxes_test.go`

**Depends on:** Task 8

- [ ] header, NEXT, TODAY, ATTENTION, the coming days, the list picker and help; hints for the selected task as the footer
- [ ] write golden tests with the view cases in `rex-sidecar/test.lua`, at 40 and 80 columns
- [ ] run `make check` - must pass

### Task 10: Keys and editing

**Files:**
- Create: `internal/plugins/tasks/keys.go`
- Create: `internal/plugins/tasks/edit.go`
- Create: `internal/plugins/tasks/keys_test.go`

**Depends on:** Task 7, Task 9

- [ ] every key in the README's table and every click (mark, row, view, picker), with `ask_input` for text; delete asks first; other keys are `unused`
- [ ] lists shown and the default list, and moving a task (Reminders); steps (Google)
- [ ] a wrong entry asks again with its reason and the typed text; adding steps asks again until `Esc`
- [ ] write tests for each key, a cancelled input, a wrong date, and a key that doesn't fit the task
- [ ] run `make check` - must pass

### Task 11: Review and reports

**Files:**
- Create: `internal/plugins/tasks/review.go`
- Create: `internal/plugins/tasks/review_test.go`

**Depends on:** Task 10

- [ ] the daily review from `start_review` to `finish_review`, and confirming or rejecting an agent's report
- [ ] write tests for each step, leaving in the middle, and a task that another device completed
- [ ] run `make check` - must pass

### Task 12: Calling a plugin's action

**Files:**
- Modify: `internal/plugin/manifest.go`
- Modify: `internal/plugin/manifest_test.go`
- Modify: `internal/plugin/host.go`
- Modify: `internal/plugin/host_test.go`
- Modify: `internal/daemon/plugins.go`
- Modify: `internal/daemon/plugins_test.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/cli/plugin.go`
- Modify: `internal/cli/plugin_test.go`

**Depends on:** none

- [x] `plugin call <plugin> <action> key=value…` as in the design, with a process of its own when no sidecar runs one, ended after 5 idle minutes
- [x] a plugin that's off is refused, so no agent can make it run
- [x] write tests with a stub plugin: with and without a sidecar, off, an unknown action, a wrong argument, a crash and a slow answer
- [x] run `make check` - must pass

### Task 13: The Tasks and Reminders plugins

**Files:**
- Create: `internal/plugins/tasks/plugin.go`
- Create: `internal/plugins/tasks/plugin_test.go`
- Create: `internal/plugins/tasks/actions.go`
- Modify: `internal/plugin/manifest.go`
- Modify: `internal/cli/plugin.go`
- Create: `internal/plugins/tasks/actions_test.go`

**Depends on:** Task 6, Task 11, Task 12

- [ ] built-in plugins `tasks` and `reminders`: the same code with the settings of `rex-sidecar/tabs/google-tasks.lua` and `reminders.lua`
- [ ] `raptorpack plugin-run tasks login` and `import-client <file>`; `plugin-run` takes only a name so far, so it has to pass its other arguments on to the built-in program
- [ ] actions `list`, `add` and `report_done`, from `rex-sidecar/task-actions.lua`, without hidden lists; a report only waits for the user, and never completes a task
- [ ] write tests through the protocol: first rows, sign-in needed, each action, a hidden list, and an unknown list
- [ ] run `make check` - must pass

### Task 14: Setup, Rex actions and the skill

**Files:**
- Modify: `internal/setup/pluginitem.go`
- Modify: `internal/setup/pluginitem_test.go`
- Modify: `assets/rex/raptorpack.lua`
- Modify: `assets/rex/test.lua`
- Modify: `plugins/rex-sidecar-task-list/skills/rex-sidecar-task-list/SKILL.md`
- Modify: `plugins/rex-sidecar-task-list/skills/rex-sidecar-tasks-setup/SKILL.md`
- Modify: `plugins/rex-sidecar-task-list/README.md`
- Modify: `internal/setup/items.go`
- Modify: `plugins/rex-sidecar-task-list/.claude-plugin/plugin.json`

**Depends on:** Task 13

- [ ] items `plugin-tasks` and `plugin-reminders`, off by default
- [ ] with `v1_actions = true`: `tasks_list`, `tasks_add` and `tasks_report_done` with today's arguments and results; without `provider` they use every enabled one, keep going when one fails, and find the right one by its list or task ID
- [ ] both skills use `raptorpack plugin call` and the new setup steps; the plugin becomes 1.0.0, and its README links to `docs/raptorpack/tasks.md`
- [ ] write Go tests for the items and Lua cases for the actions: both on, one signed out, no `provider`
- [ ] run `make check` - must pass

### Task 15: Verify acceptance criteria

**Depends on:** Task 1, Task 2, Task 3, Task 4, Task 5, Task 6, Task 7, Task 8, Task 9, Task 10, Task 11, Task 12, Task 13, Task 14

- [ ] check each Overview point against the code
- [ ] search the log and error texts of the tests for the fake tokens - none may appear
- [ ] run `make check` and `make check-isolated` - must pass

### Task 16: Update documentation

**Files:**
- Create: `docs/raptorpack/tasks.md`
- Modify: `docs/raptorpack/design.md`
- Modify: `docs/raptorpack/plugins.md`

**Depends on:** Task 15

- [ ] `tasks.md`: setup for both, views, keys and actions, taken over from the README
- [ ] correct the design where the code turned out different
