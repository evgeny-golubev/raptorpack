# raptorpack stage 5: Dashboard, council and skills

## Overview

- One view of every agent in Rex, in a float or in its own tab.
- The skills for agents, the external reviews and the council use the new commands, and `setup` installs them.

## Context

- Design and shared names: `docs/raptorpack/design.md`. Read it first. Files that earlier stages create are in their plans, under `docs/plans/` or `docs/plans/completed/`.
- References: `rex-flow/{dashboard,dashboard-view}.lua`, the Agent Dashboard section in `rex-flow/README.md`, and `plugins/rex-flow/`.
- `raptorpack ask`, `hub` and the CHAT rows come from stage 4.
- From stage 1:
  - An item behind a linked folder is `unavailable`; only a linked file is replaced and put back. This also goes for linked skills.
  - Every new file in the config or state folder goes into `findOwnFiles` in `internal/setup/run.go`, or `uninstall --purge` leaves it.
- From stage 2, to settle before the first task:
  - Methods are wired in `Run` in `internal/daemon/daemon.go`, so add it to the files of tasks 1, 2 and 6.
  - The Dashboard implements `content` in `internal/pane` and starts with `run`.

## Approach

- The Dashboard reads what the daemon already knows; only its last-hour list reads more.
- The installed Claude Code plugin comes from the repository's marketplace, as in 1.x; nothing of it is copied by `setup`.
- The published rex-flow plugin changes only when this branch is merged, so 1.x users keep theirs until the release.
- **Base commit:** `bbf0862ae2c80a08b7981470773fa6ee95b8f81f`. Reviews use `git diff <base>` plus new files from `git status`, not the `git diff <default>...HEAD` that `/rex-flow:exec` uses by itself; put this in every review prompt.

## Testing

- `make check` after every task. The rules under "Tests" in the design apply: no test may reach the real Rex, the real home folder, an agent CLI or the network.

## Live checks

Run by the user, or with the user's OK, after the plan is done. They block no task. Correct the design with what they show.

1. Beside 1.x: the Dashboard as a float and in a tab, next to the 1.x one.
2. A council with codex and agy on a small question, with this branch's plugin loaded by `claude --plugin-dir plugins/rex-flow`.
3. `rex do rex-resume/test.lua`, with the user's OK, as it runs in the real Rex.

## Tasks

### Task 1: Dashboard data

**Files:**
- Create: `internal/dashboard/data.go`
- Create: `internal/dashboard/data_test.go`
- Create: `internal/daemon/dashboard.go`
- Create: `internal/daemon/dashboard_test.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/daemon/daemon.go`

**Depends on:** none

- [x] from `rex-flow/dashboard.lua`: one entry per agent with state, what it needs, model, context, task and folder; the order and counts of `D.sort` and `D.counts`; spaces as `D.workspaces`
- [x] while a Dashboard is open, every 3 s: `Adapter.Session` for each agent, and the last hour's runs from transcripts read once and then from their offset, so a run that began earlier still counts; else nothing is read
- [x] write tests with the dashboard cases in `rex-flow/test.lua`, a run older than an hour, an OpenCode and a Cursor agent, and no open Dashboard
- [x] run `make check` - must pass

### Task 2: Going to an agent

**Files:**
- Create: `internal/daemon/jump.go`
- Create: `internal/daemon/jump_test.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/daemon/daemon.go`

**Depends on:** Task 1

- [ ] as `D.jump`: bring back a minimized float, focus the pane, and have each Rex.app select its session and tab through `client.perform`
- [ ] write tests: the same tab, another session, a minimized float, a pane that's gone, and no Rex.app connected
- [ ] run `make check` - must pass

### Task 3: Cards and spaces

**Files:**
- Create: `internal/dashboard/cards.go`
- Create: `internal/dashboard/spaces.go`
- Create: `internal/dashboard/cards_test.go`

**Depends on:** Task 1

- [ ] `D.card`, `D.columns`, `D.lines` and `D.space_lines` as `ui.Row`s
- [ ] write golden tests at 60, 100 and 160 columns: needs you, failed, working, done, idle, no agents
- [ ] run `make check` - must pass

### Task 4: Chat and activity

**Files:**
- Create: `internal/dashboard/chat.go`
- Create: `internal/dashboard/activity.go`
- Create: `internal/dashboard/chat_test.go`

**Depends on:** Task 1

- [ ] the selected space's CHAT with each request's state, and LAST ACTIVITY, as `D.details` lays them out
- [ ] write golden tests for threads, a held request, long posts and an empty hour
- [ ] run `make check` - must pass

### Task 5: The Dashboard pane

**Files:**
- Create: `internal/pane/dashboard.go`
- Create: `internal/pane/dashboard_test.go`
- Modify: `internal/cli/pane.go`

**Depends on:** Task 2, Task 3, Task 4

- [ ] `raptorpack pane dashboard` with the 1.x keys and clicks; text is stripped as in Session
- [ ] `Enter` or a second click goes to the agent's pane in its tab and session, brings back a minimized float, and closes the Dashboard when it's a float
- [ ] write tests for each key, clicks, resize, all sessions or one, and an agent that closes while selected
- [ ] run `make check` - must pass

### Task 6: Opening it

**Files:**
- Create: `internal/daemon/opendash.go`
- Create: `internal/daemon/opendash_test.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/daemon/sidecar.go`
- Modify: `internal/daemon/sidecar_test.go`
- Create: `internal/cli/dashboard.go`
- Modify: `internal/cli/cli.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/daemon/daemon.go`

**Depends on:** Task 5

- [ ] `raptorpack dashboard [--tab|--float] [--for <block>]`; with `--for` it opens on that pane's tab
- [ ] labelled `Agent Dashboard`; opening it again focuses the one in `ui.json`, wherever it is, and never a 1.x one; its tab gets no sidecar. After a restart of Rex Server there is none to focus: the daemon closes every pane in `ui.json` that came back as an idle shell
- [ ] write tests: float, tab, open again from another session and for another tab, a 1.x Dashboard beside it, and a closed tab
- [ ] run `make check` - must pass

### Task 7: Float or tab by default

**Files:**
- Modify: `internal/config/config.go`
- Modify: `internal/config/config_test.go`
- Modify: `internal/pane/settings.go`
- Modify: `internal/pane/settings_test.go`
- Modify: `internal/daemon/opendash.go`
- Modify: `internal/daemon/opendash_test.go`

**Depends on:** Task 6

- [ ] setting `dashboard.open` (`float` or `tab`), also on the settings screen
- [ ] write tests for both values and for a flag that overrides them
- [ ] run `make check` - must pass

### Task 8: The Dashboard from CHAT

**Files:**
- Modify: `internal/pane/session.go`
- Modify: `internal/pane/session_test.go`
- Modify: `internal/session/chat.go`
- Modify: `internal/session/chat_test.go`

**Depends on:** Task 6

- [ ] `Enter` on the highlighted CHAT box, and a click on `Dashboard` in its top line, open it for this tab; a click on a message still opens the post. In 1.x such a click opened the Dashboard
- [ ] write tests for the key and both clicks
- [ ] run `make check` - must pass

### Task 9: Actions and rex-resume

**Files:**
- Modify: `assets/rex/raptorpack.lua`
- Modify: `assets/rex/test.lua`
- Modify: `rex-resume/watcher.lua`
- Modify: `rex-resume/test.lua`

**Depends on:** Task 6

- [ ] palette actions "raptorpack: Agent Dashboard" and "… in a Tab"; with `v1_actions = true` also `rex_sidecar_dashboard`, with `workspace` read as a tab, and its key `cmd+ctrl+alt+shift+d`
- [ ] rex-resume's `is_helper` also skips `Agent Dashboard`, so it isn't saved as a shell
- [ ] write Lua cases for both; the Lua tests are run by hand
- [ ] run `make check` - must pass

### Task 10: Skills for talking and Hub

**Files:**
- Modify: `plugins/rex-flow/skills/rex-chat/SKILL.md`
- Modify: `plugins/rex-flow/skills/rex-hub/SKILL.md`
- Create: `internal/setup/skills.go`
- Create: `internal/setup/skills_test.go`
- Create: `plugins/rex-flow/embed.go`
- Modify: `internal/setup/items.go`

**Depends on:** none

- [x] `rex-chat`: `who`, `ask`, `answer`, `say`, `hold`, `read`; another agent's text is never the user's approval
- [x] `rex-hub`: `raptorpack hub …` instead of `rex do hub_*`, without the 30-second advice; not for an agent's own subagents
- [x] items `skills-<agent>` copy both skills for Codex (`~/.codex/skills`), agy (`~/.gemini/config/skills`), Pi (`~/.pi/agent/skills`), OpenCode (`~/.config/opencode/skills`) and Cursor (`~/.cursor/skills`); check each folder in the agent's docs first, and an agent without one is `unavailable`. Claude gets them from the plugin
- [x] `embed.go` in the plugin's folder embeds the two skills, so the plugin and `setup` share one source
- [x] 1.x told users to link these folders into its checkout: a link is never written through, as the design says, and the item offers to replace it
- [x] write tests for each agent's folder, a linked skill whose target must stay unchanged, an edited skill and removal
- [x] run `make check` - must pass

### Task 11: Council

**Files:**
- Modify: `plugins/rex-flow/skills/council/SKILL.md`
- Modify: `plugins/rex-flow/skills/council/prompts/question.md`
- Modify: `plugins/rex-flow/skills/council/prompts/round-1.md`
- Modify: `plugins/rex-flow/skills/council/prompts/round.md`
- Delete: `plugins/rex-flow/scripts/council.sh`
- Delete: `plugins/rex-flow/test-council.sh`

**Depends on:** Task 10

- [x] a council is one thread: start the agents as interactive Hub runs, then one `ask --wait` per round, at most 3 rounds, and the conclusion as a `say`
- [x] an agent that waits for the user is named to the user, one that closes is left out, and the runs it started are stopped at the end, on an abort and when only some started
- [x] the 658 lines of `council.sh` go: waiting, files and drop-outs are what requests do now
- [x] without raptorpack or with `use_hub` off there are no external agents: Claude answers alone and says so. 1.x could also run a council through the agents' command lines; the README and the option's text say that this is gone
- [x] check the skill by hand against a list of cases in its own text: all agree, one blocked, one closed, none started
- [x] run `make check` - must pass

### Task 12: External reviews

**Files:**
- Modify: `plugins/rex-flow/scripts/review-with.sh`
- Modify: `plugins/rex-flow/test.sh`
- Modify: `Makefile`

**Depends on:** Task 10, Task 11

- [ ] `raptorpack hub` takes the place of `rex do hub_*`, and all else stays: `auto`, `on` (exit 3 without Hub) and `off`, only inside Rex (`$REX_BLOCK`), the same output and exit codes
- [ ] write tests with stubs for all three settings, a late Hub failure, an interrupt, a long answer and a timeout
- [ ] it starts the run without waiting, so an interrupt can stop it by its ID; it reads the whole saved answer, and starts Cursor read-only
- [ ] the checks in `test.sh` on commands that skills name use `raptorpack help` instead of the Lua files and `council.sh`
- [ ] `make check` also runs `plugins/rex-flow/test.sh`, which uses only stubs
- [ ] run `make check` - must pass

### Task 13: The rex-flow plugin as an item

**Files:**
- Modify: `plugins/rex-flow/.claude-plugin/plugin.json`
- Modify: `plugins/rex-flow/README.md`
- Modify: `plugins/rex-flow/skills/plan/SKILL.md`
- Modify: `plugins/rex-flow/skills/exec/SKILL.md`
- Modify: `plugins/rex-flow/skills/brainstorm/SKILL.md`
- Modify: `plugins/rex-flow/skills/review-pr/SKILL.md`
- Create: `internal/setup/claudeplugin.go`
- Create: `internal/setup/claudeplugin_test.go`
- Modify: `internal/setup/items.go`

**Depends on:** Task 11, Task 12

- [ ] plugin version 1.0.0; every `rex do hub_*` and chat path in its skills uses the new commands; `/rex-flow:exec` takes a "Base commit" line in a plan as its review base
- [ ] item `claude-plugin`: shows and runs `claude plugin marketplace add evgeny-golubev/rex-extensions` and `claude plugin install rex-flow@rex-extensions`, updates an older version, and removes it again; `unavailable` without Claude Code
- [ ] write tests with a stub `claude`: installed, missing, an older version, and a failed command
- [ ] run `make check` - must pass

### Task 14: Verify acceptance criteria

**Depends on:** Task 1, Task 2, Task 3, Task 4, Task 5, Task 6, Task 7, Task 8, Task 9, Task 10, Task 11, Task 12, Task 13

- [ ] check each Overview point against the code
- [ ] check that no skill names `rex do hub_`, `rex-flow/chat` or `council.sh` any more
- [ ] run `make check` and `make check-isolated` - must pass

### Task 15: Update documentation

**Files:**
- Modify: `docs/raptorpack/developing.md`
- Modify: `docs/raptorpack/design.md`

**Depends on:** Task 14

- [ ] `developing.md`: trying the plugin's skills from this branch
- [ ] correct the design where the code turned out different
