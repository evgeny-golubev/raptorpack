# raptorpack stage 7: moving from 1.x, packaging and the release

## Overview

- A 1.x user runs `raptorpack setup` and keeps settings, tasks and chats.
- `git pull` in a 1.x checkout never breaks a Rex config.
- v2.0.0 is ready to publish; publishing itself is the user's decision.

## Context

- Design and shared names: `docs/raptorpack/design.md`. Read it first. Files that earlier stages create are in their plans, under `docs/plans/` or `docs/plans/completed/`.
- 1.x users cloned `main` into `~/.config/rex/extensions`, so what is on `main` runs in their Rex after a pull.
- `rex-resume` and `rex-crab-pond` need only `agents/`, checked on 2026-12-15.
- The repository `evgeny-golubev/homebrew-tap` doesn't exist yet.
- From stage 1:
  - `switch-from-1x` and `rex-plugin` both change `init.lua`. A file has one marked block per comment prefix, and no kind of change comments out lines yet.
  - `Items(env)` reads `init.lua` when it's called: build the items again after the switch, or `v1_actions` is wrong.
  - `setupEnv()` already keeps the link that raptorpack was called by; build the lasting path on that.
- From stage 2, to settle before the first task:
  - Task 6: most time cases for Cursor are already in the stage 2 tests.
  - After an update, open panes say that the daemon is another version and must be opened again by hand.

## Approach

- Nothing in this plan pushes, tags, renames or publishes. Those are the release steps below.
- Removing the old Lua is the last change to it, so every earlier stage can still compare with it on this branch.
- **Base commit:** `9125a57344fcbeb748eff1aebdb90ceafabace31`. Reviews use `git diff <base>` plus new files from `git status`, not the `git diff <default>...HEAD` that `/rex-flow:exec` uses by itself; put this in every review prompt.

## Testing

- `make check` after every task. The rules under "Tests" in the design apply: no test may reach the real Rex, the real home folder, an agent CLI or the network.

## Live checks

Run by the user, or with the user's OK, after the plan is done. They block no task. Correct the design with what they show.

1. A trial of the whole move in a copy: a temporary `HOME` with a copy of the 1.x config, `setup --import`, then `uninstall`.
2. With the user's OK: `raptorpack setup` on the real config, stop the 1.x watchers, reload the config, and work with it for a few days.
3. The short check of each agent: session shown, asked and answered, a Hub run, after which the pictures are taken.
4. `rex do` on the tests of rex-resume and rex-crab-pond, and the three stubs in a real config.
5. **Release steps, each only after the user's explicit OK, in this order,** so `main` never points 1.x users to something they can't install: push branch `v1` from tag `v1.10.0`; rename the GitHub repository to `raptorpack` (GitHub redirects the old address); create `evgeny-golubev/homebrew-tap`; push the `raptorpack` branch and the tag `v2.0.0`; run `goreleaser release`; install from Homebrew on this Mac and check it; merge `raptorpack` into `main`; try `git pull` in a copy of a 1.x setup, and going back to `v1`; announce it.

## Tasks

### Task 1: Reading 1.x's data

**Files:**
- Create: `internal/setup/import.go`
- Create: `internal/setup/import_test.go`
- Modify: `internal/cli/setup.go`
- Modify: `internal/setup/run.go`
- Modify: `internal/setup/run_test.go`
- Modify: `internal/store/store.go`
- Modify: `internal/store/store_test.go`

**Depends on:** none

- [x] `setup --import`, and a question in `setup` when 1.x is found; 1.x files are only read; `--dry-run` lists what would be copied
- [x] the daemon is stopped for the import, the one time that `setup` writes its state, and started again if it ran
- [x] `settings.json`: auto-show, shown tabs and their order as plugin names; the tree setting and the folds per repository go to Changes' own `settings.json` in its data folder, under its lock; `leaf_ask = false` becomes `leaf_never` in `ui.json`; an old `tasks_state.json` with `provider = "apple"` belongs to Reminders; a value already set in raptorpack wins
- [x] chats become closed threads of their tab, with replies and names, and are left out of the 30-day cleaning; `read --thread` shows them
- [x] each part is copied in one step and once, so a failed import can be run again
- [x] write tests through the command with made-up 1.x files: all, some, broken, already imported, Apple as provider, existing settings, and a running daemon
- [x] run `make check` - must pass

### Task 2: Switching the Rex config

**Files:**
- Create: `internal/setup/switch.go`
- Create: `internal/setup/switch_test.go`
- Modify: `internal/setup/rexplugin.go`
- Modify: `internal/setup/rexplugin_test.go`
- Modify: `internal/setup/item.go`
- Modify: `internal/setup/items.go`
- Modify: `internal/setup/record.go`
- Modify: `internal/setup/run.go`

**Depends on:** Task 1

- [x] item `switch-from-1x`: comments out `require("extensions.rex-sidecar")`, `rex-flow` and `rex-hub` in `init.lua` with a marker, keeps rex-resume and rex-crab-pond
- [x] other forms of `require` are shown to the user and left alone; `v1_actions = true` is set only when no 1.x line is active any more; `uninstall` brings the lines back
- [x] it says that the sidecar and rex-flow watchers of 1.x run until Rex Server restarts, gives a command that stops only those two, and that agents started under 1.x need a restart to talk
- [x] write tests: each line alone, all three, single quotes, a local variable, an already commented line, and undo
- [x] run `make check` - must pass

### Task 3: Versions and packaging

**Files:**
- Create: `.goreleaser.yaml`
- Create: `internal/version/version.go`
- Create: `internal/version/version_test.go`
- Modify: `cmd/raptorpack/main.go`
- Modify: `internal/cli/cli.go`
- Modify: `Makefile`

**Depends on:** Task 2

- [x] the version comes from the tag at build time; a plain build says `dev` and its commit
- [x] static binaries for macOS arm64 and amd64 with a checksum file, and a cask (`homebrew_casks`) for `evgeny-golubev/homebrew-tap`; its post-install hook removes the quarantine mark from our binary, since macOS blocks an unsigned program otherwise, and the README says so. `brews` is deprecated and fails `goreleaser check`
- [x] `make snapshot` builds everything locally and publishes nothing
- [x] write tests for the version text, and check `goreleaser check` and `make snapshot` by hand
- [x] run `make check` - must pass

### Task 4: update

**Files:**
- Create: `internal/setup/update.go`
- Create: `internal/setup/update_test.go`
- Create: `internal/cli/update.go`
- Modify: `internal/cli/cli.go`
- Modify: `internal/setup/rexplugin.go`
- Create: `internal/setup/binary.go`
- Create: `internal/setup/binary_test.go`
- Modify: `internal/setup/hooks.go`
- Modify: `internal/setup/plugins.go`
- Modify: `internal/setup/extras.go`

**Depends on:** Task 3

- [x] installed with Homebrew: runs `brew upgrade raptorpack`; else downloads the latest GitHub release into the binary's own folder, checks its checksum and renames it into place
- [x] then it starts the new binary, which refreshes outdated items with its own files, asks about edited ones, says when Codex hooks need trust again, and replaces the daemon if one ran; Hub agents keep running. It never chooses plugin items, such as `plugin-changes`, which turn a setting on
- [x] one helper gives every item the binary's lasting path: under Homebrew the link in its `bin`, not the versioned folder
- [x] `update --check` only says what's new
- [x] write tests against a local HTTP server with two binaries that hold different files: newer, same, wrong checksum, no write access, a broken download, no daemon, and Homebrew with a stub `brew` and two version folders
- [x] run `make check` - must pass

### Task 5: Stubs for the old extensions

**Files:**
- Modify: `rex-sidecar/init.lua`
- Modify: `rex-flow/init.lua`
- Modify: `rex-hub/init.lua`
- Create: `tools/stubs-test.lua`
- Modify: `Makefile`
- Modify: `rex-sidecar/panel.lua`

**Depends on:** Task 2, Task 3

- [x] each stub loads without an error on any Rex version that 1.x supports, defines nothing, and logs one line: it moved to raptorpack, how to install it, and that tag `v1.10.0` and branch `v1` keep the old one
- [x] a stub never stops the user's other config from loading
- [x] `rex-sidecar/panel.lua` becomes a short notice, since a watcher that still runs after a `git pull` opens it for new tabs; the log line gives the command that stops the two old watchers
- [x] write `tools/stubs-test.lua`, which loads all three with a fake `rex`; run by hand with `make check-lua`
- [x] run `make check` - must pass

### Task 6: Remove the old sidecar

**Files:**
- Delete: `rex-sidecar/transcript.lua`
- Delete: `rex-sidecar/plan.lua`
- Delete: `rex-sidecar/watcher.lua`
- Delete: `rex-sidecar/settings.lua`
- Delete: `rex-sidecar/tasks-core.lua`
- Delete: `rex-sidecar/task-actions.lua`
- Delete: `rex-sidecar/task-providers.lua`
- Delete: `rex-sidecar/leaf.lua`
- Delete: `rex-sidecar/viewer`
- Delete: `rex-sidecar/diff-view`
- Delete: `rex-sidecar/test.lua`
- Delete: `rex-sidecar/parsers/`
- Delete: `rex-sidecar/tabs/`
- Delete: `rex-sidecar/providers/`
- Modify: `rex-sidecar/README.md`
- Modify: `.gitignore`
- Modify: `agents/test.lua`
- Modify: `agents/init.lua`
- Modify: `internal/transcript/cursor_test.go`

**Depends on:** Task 5

- [x] deletions, a README that points to raptorpack, the Cursor time cases below, and unneeded `.gitignore` lines; user files that git ignores, such as `settings.json`, aren't touched
- [x] nearly all deletions, so the 500-line and 10-file limits don't apply
- [x] move the three Cursor time cases at the end of `agents/test.lua` into the Go parser's tests, or it would load a removed file
- [x] check that nothing in `agents/`, `rex-resume/` or `rex-crab-pond/` names a removed file
- [x] run `make check` - must pass

### Task 7: Remove the old rex-flow

**Files:**
- Delete: `rex-flow/core.lua`
- Delete: `rex-flow/watcher.lua`
- Delete: `rex-flow/workspaces.lua`
- Delete: `rex-flow/chat.lua`
- Delete: `rex-flow/chat`
- Delete: `rex-flow/push.lua`
- Delete: `rex-flow/restore.lua`
- Delete: `rex-flow/dashboard.lua`
- Delete: `rex-flow/dashboard-view.lua`
- Delete: `rex-flow/claude-stream.lua`
- Delete: `rex-flow/run-wrapper.sh`
- Delete: `rex-flow/test.lua`
- Delete: `rex-flow/test-chat.sh`
- Delete: `rex-flow/test-wrapper.sh`
- Delete: `ui/`
- Modify: `rex-flow/README.md`
- Modify: `tools/lua-concat-check.lua`

**Depends on:** Task 6

- [x] as in the task before; `ui/` goes too, since only the two removed extensions used it
- [x] `tools/lua-concat-check.lua` no longer lists `ui`
- [x] check that nothing left names a removed file
- [x] run `make check` - must pass

### Task 8: The README and its pictures

**Files:**
- Modify: `README.md`
- Modify: `rex-resume/README.md`
- Modify: `rex-crab-pond/README.md`
- Modify: `agents/README.md`
- Delete: `docs/rex-sidecar-themes.png`

**Depends on:** Task 7

- [x] what raptorpack is, install, first run, the sidecar, plugins, talking, Hub, Dashboard, tasks, settings, privacy and uninstall; details stay in `docs/raptorpack/`
- [x] "Coming from rex-extensions 1.x": one command, what is copied, what stays, restarting running agents, and how to stay on 1.x: the checkout and the Claude Code marketplace both on branch `v1`
- [x] rex-resume and rex-crab-pond keep their own install steps, with the new repository name
- [x] list the pictures to take again; they come from the live check
- [x] run `make check` - must pass

### Task 9: Changelog and marketplace

**Files:**
- Modify: `CHANGELOG.md`
- Modify: `.claude-plugin/marketplace.json`
- Modify: `plugins/rex-flow/.claude-plugin/plugin.json`
- Modify: `plugins/rex-sidecar-task-list/.claude-plugin/plugin.json`
- Modify: `plugins/rex-skill-eval/.claude-plugin/plugin.json`
- Modify: `plugins/rex-skill-eval/README.md`
- Modify: `plugins/rex-flow/README.md`
- Modify: `plugins/rex-sidecar-task-list/README.md`
- Modify: `internal/setup/claudeplugin.go`
- Modify: `internal/setup/claudeplugin_test.go`

**Depends on:** Task 8

- [x] the entry for v2.0.0 in the file's own style, with what breaks and what to do, dated on the release day
- [x] the new repository address everywhere; the marketplace keeps its name `rex-extensions`, since installed plugins refer to it
- [x] check the marketplace file and all three `plugin.json` with `claude plugin validate`
- [x] run `make check` - must pass

### Task 10: Verify acceptance criteria

**Depends on:** Task 1, Task 2, Task 3, Task 4, Task 5, Task 6, Task 7, Task 8, Task 9

- [x] check each Overview point against the code
- [x] run `make snapshot` and start the built binary
- [x] check that `git grep` finds no link to a removed file and no `rex-extensions` address outside the changelog, the marketplace name and the 1.x notes
- [x] run `make check` and `make check-isolated` - must pass

### Task 11: Update documentation

**Files:**
- Modify: `docs/raptorpack/developing.md`
- Modify: `docs/raptorpack/design.md`
- Modify: `docs/raptorpack/tasks.md`
- Modify: `agents/init.lua`
- Modify: `agents/test.lua`
- Modify: `internal/rex/types_test.go`
- Modify: `plugins/rex-sidecar-task-list/skills/rex-sidecar-tasks-setup/SKILL.md`

**Depends on:** Task 10

- [x] `developing.md`: how a release is made, with the steps above
- [x] correct the design where the code turned out different
