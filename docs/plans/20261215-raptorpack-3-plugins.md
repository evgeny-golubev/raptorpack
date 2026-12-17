# raptorpack stage 3: plugins and Changes

## Overview

- The sidecar shows only Session, until the user turns on a plugin.
- Anyone can write a plugin in any language: a folder with `plugin.toml` and a program that speaks JSON lines.
- Changes is the first plugin, and uses only that protocol.

## Context

- Design and shared names: `docs/raptorpack/design.md`. Read it first. Files that earlier stages create are in their plans, under `docs/plans/` or `docs/plans/completed/`.
- `rex-sidecar/tabs/changes.lua` (673 lines) and its tests in `rex-sidecar/test.lua` are the reference for Changes; `rex-sidecar/README.md` has its scopes and keys.
- The protocol tables are in the design, under "Plugins".
- Settled before the first task, from what stages 1 and 2 left:
  - **Items of setup** are changes to files, and `--yes` takes every available one. `plugin-changes` is another kind: it turns a setting on with `config.Set`, isn't in `installed.json`, and is off by default. So Task 15 also changes `item.go`, `run.go` and `internal/cli/setup.go`.
  - **`config.Set`** takes a list of strings from Task 4 on, for `plugins`. `editValueLine` finds no value with `[`, so a list on one line and on several has to be covered.
  - **Who saves the setting:** commands call `config.Set` themselves, since the daemon reads `config.toml` again when it changes.
  - **Keys:** `internal/pane/pane.go` takes the scroll keys before its content sees them, so Task 5 changes it.
  - **Wiring:** methods are added in `Run` in `internal/daemon/daemon.go`, so each task with a new one has that file.
  - **Cut patches:** a turn keeps at most 4 MiB of hunks, and a line of the protocol at most 1 MB. `turn_files` gets `cut`, true when hunks or the whole patch are missing. The daemon leaves out the largest patches until the line fits. Changes says so in the row and opens the file's diff to `HEAD` instead.
  - **Folders:** installed plugins are in `plugins/<name>/` in the config folder (`paths.Plugin`), their data in `plugins/<name>/` in the state folder (`paths.PluginData`). `uninstall --purge` deletes the data folders with all that is in them, and leaves installed plugins and names them, as someone may have written one there by hand. Task 9 does both in `findOwnFiles`.
  - **Paths:** `path` in `turn_files` is a full path. In `open` it's a full path, or one relative to the context's `repo`, else to `cwd`. `turn_files` also has `status` (`A`, `M`, `D`), since a cut patch can't tell it.

## Approach

- Changes gets no special way in: if it needs something, the protocol gets it.
- A plugin is a program the user trusts, as any other they install. There is no sandbox, and `plugin install` says so.
- `ask_input`, actions and `data_dir` are part of protocol 1, as Tasks needs them in stage 6. `plugin call` follows there.
- **Base commit:** `4e2dd64a422dc9a72006e615cf12547d6ee4adf3`. Reviews use `git diff <base>` plus new files from `git status`, not the `git diff <default>...HEAD` that `/rex-flow:exec` uses by itself; put this in every review prompt.

## Testing

- `make check` after every task. The rules under "Tests" in the design apply: no test may reach the real Rex, the real home folder, an agent CLI or the network.

## Live checks

Run by the user, or with the user's OK, after the plan is done. They block no task. Correct the design with what they show.

1. Beside 1.x, with its own `RAPTORPACK_HOME`: turn Changes on, compare it with the 1.x tab in a repository with an open pull request, and open a file and a diff.
2. Write a ten-line plugin in Python from `docs/raptorpack/plugins.md` alone, install it from a folder, and remove it.

## Tasks

### Task 1: Manifest

**Files:**
- Create: `internal/plugin/manifest.go`
- Create: `internal/plugin/manifest_test.go`

**Depends on:** none

- [x] read and check `plugin.toml` as in the design: name (`a-z`, `0-9`, `-`), protocol 1, title, command, needs, actions with their arguments
- [x] a command path stays inside the plugin's folder or is a program on `PATH`
- [x] the built-in list: `changes`, started as `plugin-run changes` with the running binary's full path, never by name
- [x] write tests for each wrong field, a path with `..`, a link out of the folder, and a name that is already built in
- [x] run `make check` - must pass

### Task 2: Protocol messages

**Files:**
- Create: `internal/plugin/protocol.go`
- Create: `internal/plugin/rows.go`
- Create: `internal/plugin/protocol_test.go`

**Depends on:** Task 1

- [x] the messages in the design's two tables, one JSON line each, at most 1 MB; unknown types are ignored; `open` is checked by kind and mode
- [x] rows from a plugin: known style names only, control characters removed, at most 5,000 rows
- [x] a small Go helper for plugins written in Go: read messages, send rows
- [x] write tests for each message, an unknown type, a line over the limit and an escape sequence in a row
- [x] run `make check` - must pass

### Task 3: Running a plugin

**Files:**
- Create: `internal/plugin/host.go`
- Create: `internal/plugin/host_test.go`

**Depends on:** Task 2

- [x] start in the plugin's folder with its `data_dir`, send `init`, then `context`, `resize` and `visible`; standard error goes to the log
- [x] `shutdown`, then TERM after 2 s, then KILL; its whole process group ends
- [x] a crash is shown with its last error line and restarted at most 3 times, with a growing delay; showing the tab again starts the count anew
- [x] a plugin that stops reading or floods is ended the same way and never blocks the daemon
- [x] write tests with small test programs: normal, crashing, silent, flooding, and one that ignores TERM; and a built-in with an empty `PATH` and a space in the binary's path
- [x] run `make check` - must pass

### Task 4: Plugins in the sidecar

**Files:**
- Create: `internal/daemon/plugins.go`
- Create: `internal/daemon/plugins_test.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/daemon/sidecar.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/config/config.go`
- Modify: `internal/config/config_test.go`
- Modify: `internal/config/edit.go`
- Modify: `internal/config/edit_test.go`
- Modify: `internal/daemon/gather.go`
- Modify: `internal/daemon/follow.go`
- Modify: `internal/daemon/follow_test.go`

**Depends on:** Task 3

- [x] setting `plugins`, the enabled ones in tab order; changes apply to open sidecars at once
- [x] `config.Set` changes a list of strings, on one line and on several, with comments around it kept
- [x] one process per open sidecar, started when its tab is first shown and ended with the sidecar
- [x] `context` from the selected agent, with every field in the design; a patch per file of the last turn, within the line's limit and with `cut`
- [x] keys, clicks and input go to the shown tab's plugin, and its rows and badge to that sidecar only
- [x] write tests: enable and disable while open, two sidecars, the agent changes, and a crash
- [x] run `make check` - must pass

### Task 5: Tabs in the pane

**Files:**
- Create: `internal/pane/tabs.go`
- Create: `internal/pane/tabs_test.go`
- Modify: `internal/pane/session.go`
- Modify: `internal/pane/session_test.go`
- Modify: `internal/pane/pane.go`
- Modify: `internal/pane/pane_test.go`

**Depends on:** Task 4

- [x] no tab bar while only Session is there; else the 1.x bar with badges and the `⚙`, and `1`-`9`, `Tab`, `←`, `→`
- [x] draw a plugin's rows and footer, keep its pinned rows on top and all selected rows in view, and scroll the rest
- [x] a one-line input for `ask_input`; `Esc` cancels; keys go to it and not to the plugin
- [x] a plugin gets a key before the pane, except tab keys; a key it answers with `unused` does what it does on Session (`,`, page keys, `g`, `Esc`, `j`, `k`); `notify` shows for 5 s at the bottom
- [x] write tests: bar shown and hidden, clicks on tabs and rows, input, scrolling, and an error from a plugin
- [x] run `make check` - must pass

### Task 6: Showing files and diffs

**Files:**
- Create: `internal/view/view.go`
- Create: `internal/view/view_test.go`
- Create: `internal/cli/view.go`
- Modify: `internal/cli/cli.go`

**Depends on:** Task 1

- [x] `raptorpack view <file> [line]` and `raptorpack diff <mode> …`, from `rex-sidecar/viewer` and `rex-sidecar/diff-view`, with what the design's "Viewer" leaves out: leaf, then delta or bat, then less, and waiting for the float's final size
- [x] paths are passed as arguments, never through a shell
- [x] write tests with stub programs: each viewer present and missing, a line number, an empty diff, a binary file, and a name with spaces and quotes
- [x] run `make check` - must pass

### Task 7: Opening floats for plugins

**Files:**
- Create: `internal/daemon/floats.go`
- Create: `internal/daemon/floats_test.go`
- Modify: `internal/daemon/plugins.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/daemon/daemon.go`

**Depends on:** Task 4, Task 6

- [ ] `open` runs `raptorpack view` or `diff` through the pane helper, in a float over the sidecar's tab, labelled `View: …` or `Diff: …`; a second one replaces the first
- [ ] files are only opened inside the agent's repository or folder, or the plugin's own data folder, after links are resolved; a patch is deleted after use only inside `data_dir`
- [ ] each diff mode has its fixed git arguments, as `C.diff_args`; `base` starting with `-` or holding a space is refused, and `--` comes before paths
- [ ] when the float closes, the sidecar gets the focus back only while its tab is still the active one
- [ ] write tests: every mode, a deleted file, a replaced float, a link that leads outside, an option as `base`, and closing after a change of tab
- [ ] run `make check` - must pass

### Task 8: Offering leaf

**Files:**
- Create: `internal/view/leaf.go`
- Create: `internal/view/leaf_test.go`
- Modify: `internal/view/view.go`
- Modify: `internal/cli/view.go`
- Modify: `internal/daemon/uistate.go`
- Modify: `internal/daemon/uistate_test.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/daemon/daemon.go`

**Depends on:** Task 7

- [ ] the float asks once, when leaf could show the file better: install with Homebrew, not now, or don't ask again; the daemon saves the answer in `ui.json`
- [ ] `raptorpack view --install-leaf` for the palette
- [ ] write tests for the three answers, an earlier "don't ask again", and Homebrew missing
- [ ] run `make check` - must pass

### Task 9: Plugin commands

**Files:**
- Create: `internal/cli/plugin.go`
- Create: `internal/cli/plugin_test.go`
- Modify: `internal/cli/cli.go`
- Modify: `internal/setup/run.go`
- Modify: `internal/setup/run_test.go`

**Depends on:** Task 4, Task 6

- [x] `plugin list [--json]`, `plugin enable|disable <name>`, and the hidden `plugin-run <name>`
- [x] `plugin install <git URL or folder>`: takes a copy first, checks that copy, shows its name, command, needs and files, says that a plugin runs as the user, and asks; `--yes` is needed without a terminal
- [x] the checked copy moves into place in one rename, also for an update, so a failure leaves the old one; `plugin remove <name>`
- [x] `uninstall --purge` deletes plugins' data folders, and leaves installed plugins and names them
- [x] `git clone` gets `--` before the URL; `.git` isn't copied, and a link that leaves the folder is refused
- [x] write tests for each command, a git repository in a temporary folder, a source that changes after the question, a URL starting with `-`, a refused question, and a wrong manifest
- [x] run `make check` - must pass

### Task 10: Changes: reading git

**Files:**
- Create: `internal/plugins/changes/git.go`
- Create: `internal/plugins/changes/git_test.go`
- Create: `internal/plugins/changes/scopes.go`
- Create: `internal/plugins/changes/scopes_test.go`

**Depends on:** Task 2

- [x] from `rex-sidecar/tabs/changes.lua`: branch, numstat, status, untracked files, the base branch, and the pull request through `gh`, looked up at most every 5 minutes; a base that reads as an option is refused, as in `C.pr_info`
- [x] the scopes Last Turn, Uncommitted, PR or Branch, and which of them exist
- [x] git runs with a time limit, without a pager and without taking locks (`--no-optional-locks`)
- [x] write tests in temporary repositories: default branch, feature branch, renames, untracked, binary, no commits, outside git, and a stub `gh`
- [x] run `make check` - must pass

### Task 11: Changes: list and tree

**Files:**
- Create: `internal/plugins/changes/rows.go`
- Create: `internal/plugins/changes/rows_test.go`

**Depends on:** Task 10

- [x] the branch line, scope bar, list and folder tree of `C.changes_view`, as protocol rows with click IDs
- [x] folded folders with their file counts; the selected row; a mark on a file whose patch is cut
- [x] write golden tests for list, tree, folds, a long path and an empty scope
- [x] run `make check` - must pass

### Task 12: Changes: the plugin

**Files:**
- Create: `internal/plugins/changes/changes.go`
- Create: `internal/plugins/changes/changes_test.go`
- Modify: `internal/cli/plugin.go`
- Modify: `internal/plugin/manifest.go`

**Depends on:** Task 7, Task 9, Task 11

- [ ] keys and clicks of 1.x: `s`, `t`, `j`, `k`, `Enter`, `≣`, scopes, files and folders; the badge counts uncommitted files
- [ ] opening a row sends the diff mode that `C.diff_args` would choose; Last Turn writes its patch to `data_dir` first
- [ ] refresh while shown, when the context changes and when git changed; once started, every 60 s while hidden for the badge. Before its first visit the tab has no badge, since nothing runs yet
- [ ] the tree setting and folds per repository are kept in `data_dir`, written through a lock and a rename, since each sidecar runs its own process
- [ ] write tests that drive it through the protocol only: first rows, scope change, agent in another repository, open, and two processes saving folds
- [ ] run `make check` - must pass

### Task 13: Settings screen

**Files:**
- Create: `internal/pane/settings.go`
- Create: `internal/pane/settings_test.go`
- Modify: `internal/cli/pane.go`
- Create: `internal/cli/settings.go`
- Modify: `internal/cli/cli.go`
- Modify: `assets/rex/raptorpack.lua`
- Modify: `assets/rex/test.lua`
- Modify: `internal/daemon/floats.go`
- Modify: `internal/daemon/floats_test.go`
- Modify: `internal/daemon/server.go`
- Modify: `internal/wire/wire.go`
- Modify: `internal/daemon/daemon.go`

**Depends on:** Task 5, Task 8, Task 9, Task 12

- [ ] `raptorpack settings [--session] [--block]`: the daemon opens a float with the settings so far (auto-show, width, plugins and their order), saved with `config.Set`
- [ ] a palette action opens it, and another runs `view --install-leaf`
- [ ] write tests: change, reorder, a broken `config.toml` is shown and not overwritten
- [ ] run `make check` - must pass

### Task 14: Settings from the sidecar

**Files:**
- Modify: `internal/pane/tabs.go`
- Modify: `internal/pane/tabs_test.go`
- Modify: `internal/pane/session.go`
- Modify: `internal/pane/session_test.go`

**Depends on:** Task 13

- [ ] `,` and the `⚙` open the settings; without a tab bar only `,` does
- [ ] write tests for the key on Session and on a plugin that doesn't use it, and for the click
- [ ] run `make check` - must pass

### Task 15: Offer Changes in setup

**Files:**
- Create: `internal/setup/pluginitem.go`
- Create: `internal/setup/pluginitem_test.go`
- Modify: `internal/setup/items.go`
- Modify: `internal/setup/item.go`
- Modify: `internal/setup/run.go`
- Modify: `internal/setup/run_test.go`
- Modify: `internal/cli/setup.go`
- Modify: `internal/cli/setup_test.go`

**Depends on:** Task 9, Task 12

- [ ] item `plugin-changes`: turns it on in `config.toml`; off by default, so `--yes` alone doesn't choose it, and `--only plugin-changes` does
- [ ] write tests through `setup`: `--only plugin-changes`, `--yes` alone, off again, and an existing `plugins` list
- [ ] run `make check` - must pass

### Task 16: Verify acceptance criteria

**Depends on:** Task 1, Task 2, Task 3, Task 4, Task 5, Task 6, Task 7, Task 8, Task 9, Task 10, Task 11, Task 12, Task 13, Task 14, Task 15

- [ ] check each Overview point against the code
- [ ] run `make check` and `make check-isolated` - must pass

### Task 17: Update documentation

**Files:**
- Create: `docs/raptorpack/plugins.md`
- Modify: `docs/raptorpack/design.md`

**Depends on:** Task 16

- [ ] `plugins.md`: the manifest, every message with an example, styles, and a complete small plugin
- [ ] correct the design where the code turned out different
