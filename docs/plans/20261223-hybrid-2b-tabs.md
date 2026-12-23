# RaptorPack 2.5 Stage 2b: Changes, Tasks and Reminders as Lua sidecar tabs

**Base commit:** 9d82bf7

## Overview

Stage 2 left a Lua sidecar with every Session box and a settings page owned by Go. Stage 2b brings back v3's other sidecar tabs. Lua draws them; the data comes from Go:

- **Changes.** The daemon puts the selected member's changes into the window snapshot as a new `changes` field: the branch, the scopes as in v3 (Last Turn, Uncommitted, and Branch or PR), and for each one its files and `+N −M`. The data comes from `internal/plugins/changes`' git and scope code. A new `raptorpack diff --sidecar <block> --scope <id> <path>` verb has the daemon open the diff in a split beside the sidecar, since Lua opens no blocks.
- **Tasks and Reminders.** A new `raptorpack tasks [--reminders] list|add|done|login|import-client` speaks JSON, built from `internal/plugins/tasks`' data code (providers, state, day model). Lua runs it while the tab shows, and after each change.
- **Settings.** The registry gets three tab toggles, "Changes tab", "Tasks tab" and "Reminders tab" (`plugins.changes`, `plugins.tasks`, `plugins.reminders`, bools, all off by default as in v3). The tab bar shows only when one or more tabs are on; the gear stays.
- **Removals.** `internal/plugin`, the plugins' Go drawing and protocol code, and `internal/ui/box.go` and `theme.go` are deleted. The Go sign-in texts name `raptorpack tasks login`. The docs bring the sign-in steps back.
- **Tests stay hermetic.** Go unit tests, contract fixtures, Lua goldens at 40 and 24 columns, fed smokes on a throwaway Rex Server, and an e2e smoke with a stub git repo. Every test uses the fake tasks provider, and the real providers, the Keychain call and the browser opener refuse to run inside a Go test binary. No test reaches Google, the Keychain or Apple's EventKit, and no test opens the Reminders tab against the real Reminders.

The design is agreed and isn't reopened here. Not in this stage: CHAT, asks, held requests and delivery (stage 3), the Hub (stage 4), the Dashboard, the Pond and rex-resume (stage 5), and setup (stage 6). **The Tasks tab is a smaller port of v3's.** v3's `tab_tasks.lua` (916 lines) has the Now, Today and All views, the daily review, the list picker, ratings, estimates, steps, editing, moving and deleting. The scope here is `list|add|done|login|import-client`, so the Lua tab draws the Today view (the Today box with its progress line, then Coming up), the sign-in and not-set-up screens, and has the keys to add, finish, refresh and sign in. There are no tab badges (Approach 11).

## Context

Go side (worktree `/Users/evgeny.golubev/Sites/utils/raptorpack-hybrid`, module `github.com/evgeny-golubev/raptorpack`)

- `internal/config/items.go`: `Item{Key, Label, Kind, Value, Min, Max, Step, Note}`, `Items(c)` lists "Auto-show sidecar" and "Width", plus `Get` and `Parse` (kinds `bool` and `int`). `config.go`: `Plugins []string` (`plugins = ["changes", ...]`, the tab order, checked by `PluginName`); `Defaults()` has no plugins. `edit.go`: `Set[T]`, `SetIfUnset`, and `SetPlugin(path, name, on) (changed bool, err error)`, which appends or removes a name under the lock. Setup (`internal/setup/pluginitem.go`, `import.go`) reads and writes that list, so the file format stays as it is. Tests that count today's two items: `internal/session/snapshot_test.go:200-206`, `internal/daemon/follow_test.go:465-503`, `lua/raptorpack/test_settings_page.lua:84-94`, `lua/raptorpack/test_sidecar.lua:671-760`.
- `internal/cli/settings.go`: `settings list|get|set`. `set` calls `config.Parse`, then `config.Set[bool]` or `config.Set[int]`, prints the item and calls `wire.MethodSettingsChanged`. `cli.go` `commands()` lists the verbs. `cli_test.go:71` `TestHelpLeavesOutRemovedCommands` lists `diff` and `plugin-run` as removed.
- `internal/session/snapshot.go`: `Snapshot` is the `data` of a sidecar snapshot (`settings`, `members`, `selected`, the boxes' fields). `MarshalJSON` cuts long texts and lists; `TestSnapshotStaysSmall` (`snapshot_test.go:157`) fills every list with 1000 items and every string with 2000 control characters, and fails over `wire.MaxLine*3/4`.
- `internal/daemon/follow.go`: one `follower` per sidecar. `gather` (line ~551) starts background jobs with `f.start(ctx, job{m, "git"}, …)` under `sourceLimit` (5 s); each returns a func that runs in the `run` goroutine and sets `f.dirty`. `gather` returns early at ~556 when the member has no transcript state yet. `read()` (~610) calls `gather` only when the parsed state is a new one, so later turn changes don't reach it. `member.git` (`gitState`: `folder`, `root`, `dir`, `branch`, `worktree`, `repo`) comes from `gather.go`. `m.view.state` is the transcript `State` with `Turn.Seq`, `Turn.Edits`, `Turn.Files` (`FileEdit`: `Hunks`, `Cut`, `Added`, `Removed`, `Created`, `Deleted`) and `Turn.Order`. `snapshot()` (~691) builds the `Snapshot`; `publish()` replaces one over `snapshotLimit` with a small fallback. `f.mu` guards `pinned`. `helperPane` knows the `Diff: ` label prefix (`diffLabel`), so a diff split isn't taken for an agent pane. The removed turn-files code (`turnFiles(state.Turn, cwd, root)` and `context()`) is in commit `77e8cd0`.
- `internal/daemon/snapfeed.go` (`feeding` per sidecar, `pin`, `refresh`). `sidecar.go`: `sidecars.handle` (`MethodSidecarSelect`, `MethodSettingsChanged`, `bad_params`, `no_agent`); `closeOld` (~224) closes on every update each pane in `ui.json` with an empty flavor that isn't a Hub pane, so as it stands it would close a diff split at once. `daemon.go:123` builds `newSidecars(…, p.Home, …)`. `open.go`: `opener.open(ctx, openPane{…})` always sends `side: "after"` and calls `p.share("")` for an anchored split (a nil `share` panics), and `settleShare` resizes against `p.beside`. Every opened pane is recorded in `ui.json` by `own`. `fixtures_test.go`: `TestSnapFixtures` (`-update`) writes `testdata/snap/*.json` at the golden clock 1798018200 (2026-12-23 09:30 UTC). It writes the handmade fixtures in name order, then the built ones, so a new name inserted in order shifts the later seqs.
- `internal/plugins/changes` (3335 lines with tests):
  - `git.go`: `readStatus`, `parseStatus`, `countLines`, `untrackedLines`, `defaultBranch`, `exists`, `emptyTree`, `pullRequest`, `parsePullRequest`. `parseStatus` (~107) skips a rename's old path. The unexported `lookup` (`place`, `at`, `found`, `retry`) has `again` (runs `gh pr view`) and `due`, which doesn't compare `place`.
  - `scopes.go`: the scope names `Last Turn`, `Uncommitted`, `PR` and `Branch`; `row{path, mark, mode, turn plugin.TurnFile}`; `listing`; `list(ctx, plugin.Context, status, pr, want)`; `scopesOf`, `pick`, `findTarget`, `turnListing`, `uncommittedListing`, `targetListing`, `branchRows` (~247, skips a rename's old path) and `totals`.
  - `changes.go`: the protocol tab (`serve`, `tab`, keys, `writePatch`), with a `TestMain` in `changes_test.go` that re-runs the plugin. It also has `Saved`, `SettingsFile`, `ReadSaved` and `ChangeSaved`, which `internal/setup/import.go` uses.
  - `rows.go` draws with `internal/ui`; `testdata/*.txt` are its goldens.
  - Only `plugin.Context` (`Agent`, `Cwd`, `Repo`, `TurnFiles`, `TurnUnknown`) and `plugin.TurnFile` (`Path`, `Status`, `Added`, `Removed`, `Patch`, `Cut`) tie the data code to `internal/plugin`.
- `internal/plugins/tasks` (10559 lines with tests):
  - Data: `provider.go` (`Provider` with `Tasks`, `Add`, `Update`, `Move`, `Delete`, `Login`; `list`, `task`, `change`; `ErrSignIn`, `ErrNotSetUp`, `errSignInExpired`), `google.go` (`googleAPI` var), `login.go` (`importClient`, `googleLogin`; the vars `googleAuthURL`, `googleTokenURL` and `openBrowser`, a func that runs `/usr/bin/open`), `keychain.go` (`security` var), `reminders.go` + `reminders.js` (`osascript` var), `state.go` (`GoogleStateFile`, `RemindersStateFile`, `readState`, `changeState`, `StateLock`, `noteMoves`), `model.go` (`newDayModel`, `todayItems`, `comingItems`, `timeLeft`, `reviewRecord`), and `text.go` (`parseEntry`: "A. Title (20m) fri", where an estimate needs parentheses and a date is the last word; `dueLabel`, `formatMinutes`, `parseTitle`).
  - Protocol and drawing: `plugin.go` (`type source`, `RunTasks` with `login` and `import-client`, `RunReminders`, `serve`), `boxes.go`, `rows.go`, `keys.go`, `review.go`, `edit.go` (its `add` makes an undated entry due today, ~79), `actions.go`, and the async queue `sync.go`.
  - Test fakes: `fakeProvider` (`sync_test.go:23`), `fakeKeychain`, `fakeGoogleAPI`, `fakeGoogle`.
  - The state lives in `paths.PluginData("tasks")` and `PluginData("reminders")`, where setup's 1.x import puts it.
- `internal/ui`: `text.go` (`Style`, `Span`, `Row`, `Width`, `Clip`, `Wrap`, `ModelName`, `Efforts`) is used across the CLI, Hub, delivery and the snapshot, and stays. `box.go` and `theme.go` are used only by `internal/plugin` and the plugins, except that `Style` uses `theme.go`'s `Colour` type.
- `internal/testenv`: `Isolate(t)` sets `RAPTORPACK_HOME`, `HOME` and an empty `PATH`; `testenv.Git(t)` links the real `git` into that `PATH`.

Lua side

- `lua/raptorpack/cli.lua`: `cli.run(argv)` runs `<bin> argv…` with a 10 s limit and returns `true`, or `false, err`; it doesn't return stdout. `tabs.lua`: `list()` returns only Session; `bar(list, active, cols)` and `hit`. `sidecar.lua`: `run_cli(self, list, done)` runs verbs one after another in one queue per sidecar and toasts errors; `switch(self, step)` moves between tabs on `tab`/`shift+tab` (~392); `[`/`]` pick a Session box; `press(self, name)` routes keys; `session_rows` draws the tab bar (shown with two or more tabs, row 1, one empty row under it) and the gear; `self.state.tab`. `settings_page.lua` draws `data.settings` (`bool` and `int`). `format.lua` has v3's helpers (`section`, `box_state`, `fit`, `wrap`, `flow`, `spread`, `concat`, `colours`).
- Tests: `test_*.lua` run through `rex do -s` on the throwaway Rex Server (`TZ=UTC`, `RAPTORPACK_TEST_CLOCK=1798018200`). `test_view.lua` draws each `testdata/snap/*.json` against `.w40.txt` and `.w24.txt` (`UPDATE=1` rewrites); box goldens are in `testdata/snap/boxes/`. `tools/test-server.sh` uses a stub `raptorpack` that logs to `$N/cli.log` and fails while `$N/cli.fail` exists; `screen_matches` compares a whole capture. `tools/test-e2e.sh` runs the real daemon with stub agents and the `no_real_agents` guard; `smoke_e2e_sidecar` ends with the stub codex (cwd `$N`) focused. `tools/testlib.sh` has `start_server` and sets `RAPTORPACK_HOME=$N/rp`, so the daemon's state is `$N/rp/state`.
- v3 reference (read-only, `/Users/evgeny.golubev/Sites/utils/raptorpack3/raptorpack`):
  - `tab_changes.lua`: `turn_rows`, `tree`, `list`, `scope_bar`, `entry_row`, `header`, `build`, keys and clicks, and `current` (Last Turn by default). `open_diff` keeps one split per sidecar, `horizontal`, on the side away from the edge, labelled `Diff: <name>`.
  - `changes_data.lua`: `diff_args`. `head` gives `diff HEAD -- path` or `--cached`, `base` gives `diff <base> -- path`, untracked gives `diff --no-index -- /dev/null path`, and a rename adds its old path.
  - `tab_tasks.lua` (`today_box`, `coming_box`, the not-set-up and sign-in screens, hints), `tasks_data.lua`, and `tabs.lua` (tab ids `changes`, `tasks` and `reminders`).
  - Tests: `test_tab_changes.lua`, `test_tab_tasks.lua`, `test_tabs.lua`.
- Stage 1 and 2 findings that still hold: Lua blocks make only read-only Rex calls; `session.view` and `session.list_blocks` answer 409 from a block, so use `target.resolve`; Rex calls fail inside `pcall`, so a task can't count on cleaning up after an error; Rex refuses `detach = true`; stylua runs as `make check-lua-lint STYLUA=~/.rokit/tool-storage/johnnymorganz/stylua/2.6.0/stylua`.

## Approach

1. **Toggles on the existing list.** The registry shows three bool items after "Width": "Changes tab" (`plugins.changes`), "Tasks tab" (`plugins.tasks`) and "Reminders tab" (`plugins.reminders`). Each one's value is whether `c.Plugins` has that name. `settings set plugins.<tab> on|off` calls `config.SetPlugin`, so the file keeps `plugins = [...]`, and setup's 1.x import and plugin items keep working.
   - Lua finds which tabs are on in `data.settings`, which every snapshot already carries, so no new field is needed for this.
   - Decision: the tabs show in a fixed order (Session, Changes, Tasks, Reminders), not in the list's order.
2. **Changes in the snapshot.** `internal/plugins/changes` keeps its git and scope code and loses its protocol and drawing.
   - New API: `Read(ctx, Context, Lookup) (Data, Lookup)` and `Diff(ctx, Data, scopeID, path) (string, error)`. `Context{Agent, Cwd, Repo string; Turn []TurnFile; TurnUnknown bool}` and `TurnFile` replace the `plugin` types. `Lookup` is the exported `lookup`, so the daemon can keep one per member. `Read` starts a fresh one when its `place` (folder and branch) isn't the current one, so a branch switch doesn't keep the old branch's PR.
   - `Data` is what goes into `Snapshot.Changes` (`json:"changes,omitempty"`): `root`, `branch`, `error` (git's error, if any) and `scopes`. Each scope has `id` (`turn`, `uncommitted`, `branch`, `pr`), `name` (`Last Turn`, `Uncommitted`, `Branch`, `PR`), `added`, `removed`, `note`, `problem`, `versus` and `files`. Each file has `path` and `mark`, plus `from` for a rename (`parseStatus` and `branchRows` keep the old path). At most 300 files per scope, with `more` giving how many were cut. `Snapshot.MarshalJSON` also caps the scopes (4) and files (300) on a copy, so `TestSnapshotStaysSmall` holds.
   - The modes, the base commit and the turn patches that `Diff` needs stay in `Data` with `json:"-"`. Patches never go into the snapshot.
   - The follower reads it in a `changes` job only while `plugins.changes` is on, for the shown member, with its own 15 s limit (`changesLimit`) instead of the 5 s `sourceLimit`, since it runs several git commands and `gh`.
   - Decision: it reads at most every 5 s (`changesEvery`), and at once when the turn's `Seq` or `Edits` changes. `read()` checks those numbers after each step, and the job is started before `gather`'s early return, so a member with no transcript yet still gets the Uncommitted and Branch scopes.
   - `snapshot()` copies the shown member's `Changes` into `f.shownChanges` under `f.mu`. So the diff handler always sees what the sidecar shows, also after a member switch or with the toggle off (then nil).
   - The snapshot carries every scope, so Lua switches scopes without asking the daemon.
3. **The diff split.** `raptorpack diff --sidecar <block> --scope <id> <path>` calls `wire.MethodSidecarDiff`.
   - Decision: `--scope` is required, as a path alone doesn't say which diff to show.
   - The daemon reads `f.shownChanges`, gets the text from `changes.Diff`, and writes it to `<state>/diff/<random>.patch` (folder `0700`, file `0600`).
   - Decision: one diff split per sidecar, as v3. The daemon closes that sidecar's last diff split, if any, then opens a split anchored at the sidecar, `horizontal`, on its left (`openPane.side = "before"`, a new field; `after` stays the default), with a fixed share of 0.5. It is labelled `Diff: <file name>`.
   - `closeOld` skips panes whose label starts with `diffLabel`. Closing a sidecar also closes its diff split and drops it from the map.
   - The split runs `raptorpack diff --view <file>`, which reads the file, removes it, and pipes the text into `/usr/bin/less -R` (macOS ships it). An empty diff shows "No differences." A starting daemon removes leftover patch files.
   - Decision: Last Turn rows show the turn's own patch from the transcript, not `git diff HEAD`, which would also show older changes in the file.
4. **Tasks through the CLI, not the snapshot.** Lua runs `raptorpack tasks [--reminders] list` when the tab is shown, every 60 s while it stays shown, after `r`, and after `add`, `done` or `login`. This is simpler than the snapshot:
   - Nothing runs while no Tasks tab is shown. A daemon feed would call Google or Reminders on a timer for every window.
   - The data doesn't belong to a member or a window, so it doesn't fit the window snapshot.
   - `add` and `done` print the same JSON as `list`, so a change and the fresh list are one round trip.
   - The daemon doesn't change at all, and the CLI can be tested on its own.
   - Decision: the poll is every 60 s.
5. **The tasks CLI.** Its shape is always `raptorpack tasks [--reminders] <verb> [args]`: `--reminders` comes only before the verb, in the usage, in Lua and in the tests. The commands live in the tasks package (`tasks.Run(args, out, errOut, dataDir)`), so they can use its unexported providers and stubs; `internal/cli/tasks.go` only hands over. All output is one JSON object:
   - `list` fetches every list (`Provider.Tasks` with the ones completed since today), notes moves in the state file as the tab did (`changeState` → `noteMoves`), and prints the view.
   - The view has `provider`, `name`, `today` (the day), `problem` (`""`, `sign_in`, `sign_in_expired`, `not_set_up` or `access`), `lines` (the problem's texts, which name `raptorpack tasks login`), `progress` (`done`, `total`, `left` minutes, `unknown`), and `today_items` and `coming`. Each item has `id`, `list`, `title`, `rating`, `estimate`, `due_label`, `late`, `done`, `recurring` and `step`.
   - `add <text>` reads the text with `parseEntry`. A text with no date becomes due today, as the tab's `add` did, so it shows in Today. The task goes into the default list (the state's, else the first). `done --list <id> <task id>` completes a task. Both print the fresh view.
   - `login` signs in, or asks for access to Reminders. `import-client <file>` stores the Google client in the Keychain and says "Delete <file> now, and sign in with `raptorpack tasks login`."
   - A sign-in or setup problem exits 0 with `problem` set, so the tab can draw it. Other failures exit 1 with the error on stderr, which Lua shows as the 4 s toast. Usage errors exit 2.
   - The async `sync.go` queue, the review and the protocol go. A CLI call is short, and it writes at once.
   - The view uses a `reminders bool`, not `plugin.go`'s `source`, so it doesn't depend on a file that Task 9 deletes.
6. **Fake provider and test guards.**
   - Decision: the fake provider is chosen by an env var. `fake.go` holds `fileProvider`, a `Provider` kept in a JSON file. When `RAPTORPACK_TASKS_FAKE=<file>` is set, both Tasks and Reminders use it, the real providers are never built, and `import-client` stores the client in that file instead of the Keychain. A missing file means `not_set_up`; `"sign_in": true` gives `ErrSignIn`; `login` clears it.
   - `testenv.Isolate` sets the variable to a file in the test's own folder, and `tools/testlib.sh` exports it for the throwaway Rex Server, the daemon and the stub agents.
   - Guard: in a Go test binary (`testing.Testing()`), the real providers and services refuse to run, with an error that names the stub to set. That covers the real `security` path (`/usr/bin/security`), the real `osascript` path, the real Google API, auth and token URLs, and the default `openBrowser`. Tests that point these at stubs (an `httptest` server, a stub script, `fakeKeychain`) keep working, since only the real values refuse.
7. **Lua tab modules.**
   - `tabs.lua`: `list(settings)` returns Session and each tab that is on, with its module.
   - `tab_changes.lua` is a port of v3's tab that reads `data.changes`. It draws the header box with the branch, `+N −M`, the list/tree switch and the scope bar; then "Changed N" with `vs …`; then the rows (tree or list, folders fold) and the note or problem text.
   - Changes keys: up/down select; left/right or a click on the scope bar switch scopes; `t` switches list and tree; Enter or a click on a file runs `diff`. The scope starts at Last Turn, as v3's `current`. Scope, selection, tree and folds are local state for each sidecar; `Saved` stays Go-only for setup's import (decision: Lua doesn't read it).
   - `tab_tasks.lua` is one module for `tasks` and `reminders`. It draws the `list` JSON as v3's Today view: the Today box (progress line, then items with their mark, rating, title and due label), then Coming up. Otherwise it shows "Loading tasks…", or the problem screen with its `lines`.
   - Tasks keys: up/down select, `x` done, `a` add, `r` refresh, `L` sign in.
   - Both modules are pure. `rows(state, data, cols)` returns rows and click targets. `key` and `click` change only `state`, and return `nil`, `"redraw"` or an action for `sidecar.lua` to run.
8. **Sidecar wiring.** `sidecar.lua` routes keys, clicks, the wheel and rows to the active tab's module. `tab`/`shift+tab` and a click on the bar switch tabs, as today; `[`/`]` stay Session's box keys. `,` and the gear open the settings page from any tab. A tab that is turned off loses its state.
   - The `diff` action goes through `run_cli`.
   - Tasks calls run in their own small module, `tab_runner.lua`, one task per tab, and never through `run_cli`'s shared queue. A `login` can wait 330 s for the browser, and must not hold up `select`, `focus` or `settings set`. Each tab allows one call at a time; its mark goes stale after 400 s, since Rex calls fail inside `pcall` and an erroring task can't clear it.
   - Decision: `a` asks for the text with the block's `self:input`, called outside `pcall`, as v3. If Rex refuses it, the toast says to run `raptorpack tasks add TEXT`.
9. **Fixtures and goldens.**
   - `changes_repo.json` is a hand-built snapshot fixture, written after all the existing ones so their seqs stay. Its Session goldens come with it.
   - `testdata/tasks/{today,empty,sign_in,not_set_up}.json` are written by a Go test (`-update`) that builds the view from the fake provider at the golden clock.
   - Lua tab goldens go in `testdata/snap/tabs/<tab>_<fixture>.w40.txt` and `.w24.txt`, drawn from the module's `rows` without the tab bar. The fed smokes check row 1 (the bar) and row 2 (blank), then compare rows 3 and down with these goldens.
10. **Removals last.** Once the CLI and the daemon use only the data code, these go:
    - `internal/plugin`.
    - The tasks package's protocol, drawing, keys, review, edits, actions and queue, its `testdata/*.txt`, and what `golangci-lint`'s `unused` then reports.
    - `internal/ui/box.go` and `theme.go`, with their tests. `Colour` and its constants move to `text.go`, since `Style` uses them.
    - The changes package loses its protocol, drawing and goldens in Task 2, because its signatures change there.
11. **No badges.** Decision: v3's tabs showed counts in the tab bar, but a Tasks badge would mean fetching while the tab is hidden. This stage has none.

## Testing

```sh
make check                 # go vet, golangci-lint, go test -race ./..., plugins test.sh, node hooks, check-lua-lint
make check-lua-lint STYLUA=~/.rokit/tool-storage/johnnymorganz/stylua/2.6.0/stylua
go test -race ./internal/config/... ./internal/cli/... ./internal/daemon/... ./internal/session/... ./internal/plugins/... ./internal/ui/...
go test ./internal/daemon -run TestSnapFixtures -update          # regenerate testdata/snap/*.json (review the diff)
go test ./internal/plugins/tasks -run TestTasksFixtures -update  # regenerate testdata/tasks/*.json (review the diff)
UPDATE=1 make check-server # regenerate the Lua goldens (review the diff)
make check-server          # throwaway Rex Server 1.1 (TZ=UTC): Lua tests, box and tab goldens, fed smokes, timing
make check-e2e             # throwaway Rex + real daemon + stub agents + stub git repo + fake tasks provider
make check-flaky           # check-server and check-e2e twice each
make check-isolated        # check, check-server and check-e2e with HOME=/var/root and a wrong REX_SERVER
```

- Go unit tests for each change:
  - the registry toggles;
  - `changes.Read` and `changes.Diff` on throwaway git repos (`testenv.Isolate` and `testenv.Git`; there is no `gh`, so the PR lookup fails and retries, and its parsing keeps its own tests);
  - the follower's `changes` job;
  - the diff handler and `openPane.side` against v2's fake Rex;
  - `diff --view` with a stub pager;
  - the guards, the tasks view and every `tasks` verb on the fake provider.
- Lua tests with fixture snapshots and the tasks JSON fixtures, goldens at 40 and 24 columns, and the golden clock 1798018200 (`TZ=UTC`). `test_sidecar.lua` and `test_tab_runner.lua` use a fake `rex` and a fake `self:input`.
- Fed smokes in `tools/test-server.sh`:
  - a toggle on shows the bar;
  - the Changes tab draws its golden from row 3, and Enter logs `diff …`;
  - the Tasks tab draws the stub CLI's JSON, and `x` logs `tasks done …`.
- An e2e smoke with a stub git repo in `$N`: the real daemon fills `changes`, the tab shows the files, and `diff` opens one `Diff:` split with the hunk. The Tasks tab uses the fake provider only.
- Hermetic:
  - no real agents, HOME, rex, `gh`, Google, Keychain or EventKit;
  - `RAPTORPACK_TASKS_FAKE` is set in every Go test (through `testenv.Isolate`) and in every shell test;
  - the `testing.Testing()` guards stop a forgotten stub in any Go test package;
  - no test opens the Reminders tab without the fake.
- `make check-server` passes at the end of every task. Parallel tasks never share a file, goldens included. Deleted whole files don't count toward the size limit of about 500 changed lines and 10 files.

## Tasks

| Task | Depends on |
| --- | --- |
| 1 Tab toggles in settings | none |
| 2 Changes `Read` without the drawing | none |
| 3 Changes `Diff` | 2 |
| 4 Changes in the snapshot | 1, 2 |
| 5 Daemon diff split | 3, 4 |
| 6 `diff` CLI verb | 5 |
| 7 Guards against real providers | none |
| 8 Fake provider and tasks view | 7 |
| 9 `tasks` CLI | 6, 8 |
| 10 Delete the Go drawing | 9 |
| 11 Lua cli and tabs | none |
| 12 Lua Changes tab: drawing | 4, 11 |
| 13 Lua Changes tab: keys | 12 |
| 14 Lua Tasks tab: drawing | 8, 11 |
| 15 Lua Tasks tab: keys | 14 |
| 16 Sidecar routing for tabs | 1, 13, 15 |
| 17 Tasks calls and input | 16 |
| 18 Fed smokes | 17 |
| 19 End-to-end | 10, 18 |
| 20 Verify | 19 |
| 21 Docs | 20 |

Waves: {1, 2, 7, 11} → {3, 4, 8} → {5, 12, 14} → {6, 13, 15} → {9, 16} → {10, 17} → 18 → 19 → 20 → 21.

### Task 1: Tab toggles in the settings registry

**Files:**
- Modify: `internal/config/items.go`, `internal/config/items_test.go`, `internal/cli/settings.go`, `internal/cli/settings_test.go`, `internal/session/snapshot_test.go`, `internal/daemon/follow_test.go`, `lua/raptorpack/test_settings_page.lua`, `lua/raptorpack/test_sidecar.lua`, `testdata/snap/*.json` (generated), `testdata/snap/boxes/settings_claude_session.w40.txt` and `.w24.txt` (goldens)

**Depends on:** none

- [x] Add "Changes tab" (`plugins.changes`), "Tasks tab" (`plugins.tasks`) and "Reminders tab" (`plugins.reminders`) to `Items`, after "Width", kind `bool`, with the value `slices.Contains(c.Plugins, name)`. `Get` and `Parse` know them.
- [x] In `settings set`, a `plugins.<tab>` key calls `config.SetPlugin(path, tab, on)` instead of `config.Set`, then prints the item and calls `settings_changed` as other keys do.
- [x] Update the tests that count two items: `snapshot_test.go` (~206), `follow_test.go` (~465-503), `test_settings_page.lua` (~84-94, the moved item and the row order) and `test_sidecar.lua` (~671-760, the last item and the clamp at the bottom), for five items.
- [x] Regenerate the fixtures (`go test ./internal/daemon -run TestSnapFixtures -update`; only `settings` changes) and the settings page goldens (`UPDATE=1 make check-server`). The whole-screen goldens stay byte for byte.
- [x] Tests:
  - `Items(Defaults())` has the three toggles off and in order.
  - `Items` of a config with `plugins = ["tasks"]` has only Tasks on.
  - `Parse("plugins.changes", "on")` gives `true`.
  - `settings set plugins.changes on` writes `plugins = ["changes"]` into a file with comments and keeps them; `off` removes it; a second `on` leaves the file alone.
  - `settings get plugins.reminders` gives `false`.
  - A fake daemon socket gets `settings_changed`.
- [x] run tests - must pass (`go test -race ./internal/config/... ./internal/cli/... ./internal/session/... ./internal/daemon/...` and `make check-server`)

### Task 2: Changes `Read` without the protocol or drawing

**Files:**
- Create: `internal/plugins/changes/data.go`, `internal/plugins/changes/data_test.go`, `internal/plugins/changes/saved.go`
- Modify: `internal/plugins/changes/git.go`, `internal/plugins/changes/git_test.go`, `internal/plugins/changes/scopes.go`, `internal/plugins/changes/scopes_test.go`
- Delete: `internal/plugins/changes/changes.go`, `changes_test.go` (with its plugin `TestMain`), `rows.go`, `rows_test.go`, `pictures_test.go` and `testdata/*.txt`

**Depends on:** none

- [x] Move `Saved`, `SettingsFile`, `ReadSaved` and `ChangeSaved` from `changes.go` to `saved.go` unchanged, so `internal/setup/import.go` builds as before.
- [x] Replace `plugin.Context` and `plugin.TurnFile` in `scopes.go` with the package's own `Context{Agent, Cwd, Repo string; Turn []TurnFile; TurnUnknown bool}` and `TurnFile{Path, Status string; Added, Removed int; Patch string; Cut bool}`.
- [x] In `git.go`: keep a rename's old path in `file.from` (`parseStatus`), and export `lookup` as `Lookup`. Do the same for the old path in `branchRows` in `scopes.go`.
- [x] Add `data.go` as Approach 2: `Data`, `Scope`, `File` (JSON names as there; `mode`, `base` and the turn patches have `json:"-"`), and `Read(ctx, c Context, pr Lookup) (Data, Lookup)`.
  - `Read` reads the status and lists every scope with `list`, not only the wanted one.
  - It cuts each scope to 300 files and sets `more`.
  - It drops `pr` when its place isn't the current folder and branch, then runs `pr.again` when `pr.due(status)`.
- [x] Delete the protocol tab, its drawing and its goldens. Move what `changes_test.go` checked of the data (status, scopes, turn rows, totals, the PR stand-in) into `data_test.go`, which needs no `TestMain`.
- [x] Tests (throwaway repos with `testenv.Isolate` and `testenv.Git`, the author fixed in env):
  - A repo with a modified, an added and an untracked file gives Uncommitted with marks and `+N −M`.
  - A staged rename has `from`.
  - A branch ahead of `main` gives Branch with `versus` `main`.
  - A repo with no commits works; outside a repo there is only Last Turn.
  - Turn files give Last Turn rows with their counts.
  - 301 files give 300 and `more: 1`.
  - A lookup from another branch is dropped.
  - The JSON of `Data` has no patch or mode.
- [x] run tests - must pass (`go test -race ./internal/plugins/changes/... ./internal/setup/...`)

### Task 3: Changes `Diff`

**Files:**
- Create: `internal/plugins/changes/diff.go`, `internal/plugins/changes/diff_test.go`

**Depends on:** Task 2

- [x] `Diff(ctx, d Data, scopeID, path string) (string, error)`.
  - A turn row gives its patch.
  - A git row runs `git` in `d.root` with v3's `diff_args`: `--literal-pathspecs`, then `HEAD` (or `--cached` without commits) for `head`, the base for `base`, `--no-index -- /dev/null path` for untracked, and the old path of a rename.
  - An unknown scope, or a path not in that scope, is an error that names it.
- [x] Tests (throwaway repos):
  - each mode returns its hunk;
  - a rename passes both paths;
  - a turn row returns its patch without running git (a `git` stub that fails);
  - an unknown scope and an unknown path give their errors;
  - a path starting with `-` is taken as a path.
- [x] run tests - must pass (`go test -race ./internal/plugins/changes/...`)

### Task 4: Changes in the window snapshot

**Files:**
- Create: `internal/daemon/changes.go`, `internal/daemon/changes_test.go`, `testdata/snap/changes_repo.json` (generated), `testdata/snap/changes_repo.w40.txt` and `.w24.txt` (goldens)
- Modify: `internal/session/snapshot.go`, `internal/daemon/follow.go`, `internal/daemon/fixtures_test.go`

**Depends on:** Task 1, Task 2

- [x] Add `Changes *changes.Data` (`json:"changes,omitempty"`) to `Snapshot`. `MarshalJSON` caps it on a copy (4 scopes, 300 files each) and cuts its texts like the others. Keep it out of `publish()`'s oversized fallback.
- [x] In `changes.go`:
  - Bring back `turnFiles(turn, cwd, root) []changes.TurnFile` from `77e8cd0`: paths from the top of the repository, the `Created`/`Deleted` status, the patch from the hunks, and `Cut`.
  - Add `changesDue(m, now)`: true every `changesEvery` (5 s), or when the turn's `Seq` or `Edits` changed since the last read.
  - Add `changesLimit` (15 s).
- [x] In `follow.go`:
  - In `gather`, before its early return: when `slices.Contains(f.settings().Plugins, "changes")` and the read is due, start `job{m, "changes"}` with `changesLimit`. Add a limit argument to `f.start`; the other jobs keep `sourceLimit`.
  - The job calls `changes.Read` with the member's folder, `git.root`, its turn files and its `Lookup`. The returned func sets `m.changes`, `m.prLookup`, and `f.dirty` when the data changed.
  - `read()` also calls the changes part when the turn's `Seq` or `Edits` changed.
  - `snapshot()` sets `s.Changes` from the shown member, and copies it into `f.shownChanges` under `f.mu`.
  - With the toggle off there is no read, no field, and `shownChanges` is nil.
- [x] Add the hand-built `changes_repo` fixture to `TestSnapFixtures`, written after every existing fixture (handmade, then built, then this one) so the existing seqs stay. It has:
  - one member and `plugins = ["changes"]` in its settings;
  - Last Turn with 2 files;
  - Uncommitted with 4 files in folders (`M`, `A`, `D`, and `R` with `from`);
  - Branch with `versus` `main`, and a scope note.
  
  Draw its Session goldens (`UPDATE=1 make check-server`).
- [x] Tests (`testenv.Git`):
  - With the toggle on and a throwaway repo as the member's folder, the next snapshot has Uncommitted with the changed file, also before the member has a transcript.
  - With the toggle off there is no `changes`, and no `git diff` runs (a counting `git` wrapper on `PATH`).
  - A new turn `Seq` reads at once; otherwise there is no read before 5 s.
  - After a member switch, `shownChanges` is the new member's.
  - `turnFiles` table: created, deleted, cut, outside the repo.
  - `TestSnapshotStaysSmall` holds with `Changes` filled.
  - The fixture decodes back into a `Snapshot`, and the other fixtures are unchanged.
  - Everything runs under `-race`.
- [x] run tests - must pass (`go test -race ./internal/session/... ./internal/daemon/...` and `make check-server`)

### Task 5: The daemon opens the diff split

**Files:**
- Create: `internal/daemon/diff.go`, `internal/daemon/diff_test.go`
- Modify: `internal/wire/wire.go`, `internal/wire/wire_test.go`, `internal/daemon/open.go`, `internal/daemon/open_test.go`, `internal/daemon/sidecar.go`, `internal/daemon/sidecar_test.go`, `internal/daemon/snapfeed.go`, `internal/daemon/daemon.go`

**Depends on:** Task 3, Task 4

- [x] Add `wire.MethodSidecarDiff = "sidecar_diff"` with `wire.SidecarDiff{Sidecar, Scope, Path string}` (JSON `sidecar`, `scope`, `path`), empty reply.
- [x] `open.go`: add `openPane.side` (`"after"` when empty, or `"before"`). A nil `share` means no ratio in `new_split` and no `settleShare`.
- [x] `diff.go`:
  - `snapfeed.changes(sidecar) (changes.Data, bool)` reads the follower's `shownChanges` under `f.mu`.
  - The handler answers `bad_params` for empty fields, `no_agent` "no sidecar <block>" for an unknown sidecar, and `failed` with `changes.Diff`'s error.
  - Otherwise it writes the text to `<state>/diff/<random>.patch` (`0700` folder, `0600` file, `os.CreateTemp`).
  - It closes the sidecar's last diff split, kept in a map under the sidecars' lock.
  - It opens the new split with `opener.open`: `anchor` the sidecar, `rex.SplitHorizontal`, `side: "before"`, a fixed share of 0.5 (`share` returns 0.5, `beside` the new block), label `Diff: <base name>`, args `diff --view <file>`.
- [x] `sidecar.go`:
  - Register the handler in `sidecars.handle`.
  - `closeOld` skips panes whose label starts with `diffLabel`.
  - Closing a sidecar closes its diff split and drops it from the map.
- [x] `daemon.go`: give `newSidecars` the state folder, and remove `<state>/diff/*.patch` at start.
- [x] Tests against v2's fake Rex:
  - The handler opens a split with the anchor, `horizontal`, `side: "before"`, the label, and a command that ends in `diff --view <file>`. The file holds the hunk, with mode `0600`.
  - A second diff closes the first split.
  - The next `sidecars.update` leaves the diff split open.
  - Closing the sidecar closes its diff split.
  - An unknown sidecar, an empty path and a path not in the scope give their codes.
  - Leftover patch files go at start.
  - `openPane` with no `side` still sends `after`, and with no `share` sends no ratio.
- [x] run tests - must pass (`go test -race ./internal/wire/... ./internal/daemon/...`)

### Task 6: The `diff` CLI verb

**Files:**
- Create: `internal/cli/diff.go`, `internal/cli/diff_test.go`
- Modify: `internal/cli/cli.go`, `internal/cli/cli_test.go`

**Depends on:** Task 5

- [x] `diff --sidecar BLOCK --scope ID PATH` calls the daemon. It exits 2 on missing flags, and 1 with the daemon's error or another version, as `select` does.
- [x] `diff --view FILE` reads the file and removes it. It pipes the text into `pager` (a package var, `/usr/bin/less -R`), or "No differences." when the text is empty.
- [x] Register `diff` in `commands()` and take it out of the removed list in `TestHelpLeavesOutRemovedCommands`.
- [x] Tests:
  - against a fake socket, `diff` sends the params;
  - missing flags exit 2;
  - with no daemon it exits 1;
  - `--view` with a stub pager that writes its stdin to a file removes the patch file and passes the text on;
  - an empty file passes "No differences.".
- [x] run tests - must pass (`go test -race ./internal/cli/...`)

### Task 7: Guards against the real providers in tests

**Files:**
- Create: `internal/plugins/tasks/guard.go`, `internal/plugins/tasks/guard_test.go`, `internal/plugins/tasks/main_test.go`
- Modify: `internal/plugins/tasks/keychain.go`, `internal/plugins/tasks/login.go`, `internal/plugins/tasks/google.go`, `internal/plugins/tasks/reminders.go`, `internal/testenv/testenv.go`, `internal/testenv/testenv_test.go`

**Depends on:** none

- [x] `guard.go`: `realInTest(what string) error`. It returns an error ("<what> would reach the real service in a test; set its stub") when `testing.Testing()` is true. It is called where the real value is used:
  - `keychainRead` and `keychainWrite` when `security` is `/usr/bin/security`;
  - `runReminders` when `osascript` is `/usr/bin/osascript`;
  - `googleCall`, `postToken` and the auth URL when the URL is Google's own;
  - the default `openBrowser`.
- [x] `main_test.go`: `TestMain` sets `RAPTORPACK_TASKS_FAKE` to a missing file in a temp folder before `m.Run()`, and removes the folder after.
- [x] `testenv.Isolate` sets `RAPTORPACK_TASKS_FAKE` to `<own>/tasks-fake.json`, missing until a test writes it.
- [x] Tests:
  - each guarded call returns the error with the real values, and runs with a stub;
  - the existing keychain, login, Google and Reminders tests pass unchanged;
  - `testenv.Isolate` sets the variable inside the test folder.
- [x] run tests - must pass (`go test -race ./internal/plugins/tasks/... ./internal/testenv/...`)

### Task 8: Fake provider and the tasks view

**Files:**
- Create: `internal/plugins/tasks/fake.go`, `internal/plugins/tasks/fake_test.go`, `internal/plugins/tasks/view.go`, `internal/plugins/tasks/view_test.go`, `testdata/tasks/today.json`, `testdata/tasks/empty.json`, `testdata/tasks/sign_in.json`, `testdata/tasks/not_set_up.json` (generated)

**Depends on:** Task 7

- [x] `fake.go` as Approach 6:
  - `fileProvider` holds lists with tasks, `sign_in`, `default` and `client`.
  - It reads and writes its file under a folder lock, gives new IDs `t<N>`, and implements `Tasks`, `Add`, `Update`, `Move`, `Delete` and `Login` (which clears `sign_in`).
  - `providerFor(reminders bool) Provider` returns it when `RAPTORPACK_TASKS_FAKE` is set, else `google{}` or `reminders{}`.
  - `storeClient(path)` writes `client` into the fake file when it is set, else calls `importClient`.
- [x] `view.go`: `type View` with the JSON of Approach 5, and `buildView(reminders bool, lists, saved, today, err) View`, built from `newDayModel`, `todayItems`, `comingItems`, `timeLeft` and `dueLabel`. The problem lines are today's texts from `boxes.go` `problemRender`, keeping `press L`, with every command named `raptorpack tasks login`.
- [x] `TestTasksFixtures` (`-update`) writes `testdata/tasks/*.json` from the fake provider at the golden clock:
  - `today`: 6 tasks today with ratings and estimates, one done, one 2 days late, one recurring, a step, and one task coming in 3 days;
  - `empty`;
  - `sign_in`;
  - `not_set_up`.
- [x] Tests:
  - the fake's add, update, complete, delete and login;
  - a missing file gives `ErrNotSetUp`, and `sign_in` gives `ErrSignIn`;
  - `providerFor` never returns a real provider while the variable is set;
  - `storeClient` under the fake doesn't run `security`;
  - `buildView` for each problem;
  - the fixtures match byte for byte.
- [x] run tests - must pass (`go test -race ./internal/plugins/tasks/...`)

### Task 9: `raptorpack tasks [--reminders] list|add|done|login|import-client`

**Files:**
- Create: `internal/plugins/tasks/cli.go`, `internal/plugins/tasks/cli_test.go`, `internal/cli/tasks.go`, `internal/cli/tasks_test.go`
- Modify: `internal/cli/cli.go`, `internal/cli/cli_test.go`

**Depends on:** Task 6, Task 8

- [ ] `tasks.Run(args []string, out, errOut io.Writer, dataDir func(name string) string) int` as Approach 5. `--reminders` is read only before the verb.
  - `list` fetches, notes moves in the state file under `changeState`, and prints the view.
  - `add` uses `parseEntry` and makes an undated text due today. It adds to the default list.
  - `done` sets the status to completed. `add` and `done` print the fresh view.
  - `login` calls `Provider.Login`, and `import-client` calls `storeClient`.
  - Usage: `usage: raptorpack tasks [--reminders] list | add TEXT | done --list ID TASK | login | import-client FILE`.
- [ ] `internal/cli/tasks.go` hands over with `paths.PluginData`. Register `tasks` in `commands()` ("Read or change the Tasks and Reminders tabs' tasks as JSON: tasks list, tasks add TEXT, tasks done --list ID TASK, tasks login, --reminders for Reminders"), and add it to the listed names in `TestHelpLeavesOutRemovedCommands`.
- [ ] Tests (fake provider only):
  - `list` on a seeded file prints the view.
  - `add "Call the bank (30m) tomorrow"` adds the task with its due day and estimate, and it is in `coming`.
  - `add "Buy milk"` is due today and in `today_items`.
  - `done --list L t1` moves it to done.
  - `--reminders list` uses the same fake; `list --reminders` exits 2.
  - A sign-in problem exits 0 with `problem: sign_in`, and `login` then clears it.
  - A missing file gives `not_set_up`, with lines that name `raptorpack tasks login`.
  - A provider error exits 1 with stderr; usage errors exit 2.
  - `import-client FILE` under the fake stores the client in the fake file, and its message names `raptorpack tasks login`.
- [ ] run tests - must pass (`go test -race ./internal/plugins/tasks/... ./internal/cli/...`)

### Task 10: Delete the Go drawing, the plugin protocol and the queue

**Files:**
- Delete: `internal/plugin/` (all); `internal/plugins/tasks/{plugin,boxes,rows,keys,review,edit,actions,sync}.go` and the `_test.go` files of those that have one, `pictures_test.go`, `testdata/*.txt`; `internal/ui/box.go`, `internal/ui/theme.go`
- Modify: `internal/ui/text.go`, `internal/ui/ui_test.go`, `internal/plugins/tasks/model.go`, `internal/plugins/tasks/model_test.go`, `internal/plugins/tasks/state.go`, `internal/plugins/tasks/state_test.go`, `internal/plugins/tasks/text.go`, `internal/plugins/tasks/text_test.go`, `internal/plugins/tasks/fake_test.go`

**Depends on:** Task 9

- [ ] Move `Colour` and its constants from `theme.go` to `text.go`. Delete `box.go`, `theme.go` and their tests in `ui_test.go`.
- [ ] Delete `internal/plugin` and the tasks package's protocol, drawing, keys, review, edits, actions and the `sync.go` queue. Remove from `model.go`, `state.go` and `text.go` what only they used (`golangci-lint`'s `unused` lists it). If a remaining test needs the old `fakeProvider`, move it into `fake_test.go`.
- [ ] `grep -rn 'internal/plugin"\|plugin-run\|ui\.Box\|ui\.Ink\|ThemeOf' --include=*.go .` prints nothing.
- [ ] Tests: the remaining model, state, text, provider, guard, login, keychain and Reminders tests pass; `internal/setup` still builds, and its import tests pass.
- [ ] run tests - must pass (`make check`)

### Task 11: Lua cli with output, and the tab list

**Files:**
- Create: `lua/raptorpack/test_tabs.lua`
- Modify: `lua/raptorpack/cli.lua`, `lua/raptorpack/test_cli.lua`, `lua/raptorpack/tabs.lua`

**Depends on:** none

- [x] `cli.run(argv, opts)` takes an optional `opts.timeout` (default `M.TIMEOUT`).
- [x] Add `cli.json(argv, opts)`. It returns the decoded stdout, or `nil` and the error (stderr, "exit N", or "bad JSON from raptorpack <verb>"). Decode with `rex.json.decode` in `pcall`, with no yielding Rex call inside it.
- [x] `tabs.list(settings)` returns Session, then, in this order, `changes` ("Changes"), `tasks` ("Tasks") and `reminders` ("Reminders") for each `plugins.<id>` item whose value is true. Each has its `module` name (`tab_changes` or `tab_tasks`); modules load on first use.
- [x] Tests:
  - `cli.json` with a fake `rex.exec.start`: good JSON, bad JSON, exit 1 with stderr, a time limit;
  - `tabs.list` with no settings, all off, one on, and all on (the order);
  - `tabs.bar` with four tabs at 24 columns.
- [x] run tests - must pass (`make check-server`)

### Task 12: Lua Changes tab, drawing

**Files:**
- Create: `lua/raptorpack/tab_changes.lua`, `lua/raptorpack/test_tab_changes.lua`, and goldens in `testdata/snap/tabs/`: `changes_changes_repo`, `changes_tree_changes_repo` and `changes_no_agents`, each `.w40.txt` and `.w24.txt`

**Depends on:** Task 4, Task 11

- [x] Port v3's `tree`, `list`, `scope_bar`, `entry_row`, `header` and `build` to `M.rows(state, data, cols)`, reading `data.changes`. It draws:
  - the header box: branch or folder name, `+N −M`, the `≣` switch, and the scope bar inside, or under it when narrow;
  - `error` or `problem` in a row;
  - "Changed N" with `vs <versus>`, and `+K more` when `more` is set;
  - the rows;
  - "Loading…" without `data.changes`.

  It returns the rows, the pinned count and the click targets (scope bar, switch, file rows). The scope is `state.scope`, else Last Turn, else the first.
- [x] Tests:
  - goldens from `changes_repo` (Last Turn as a list, and Uncommitted as a tree) and `no_agents`, at 40 and 24;
  - `+K more` shows;
  - no row is wider than `cols`.
- [x] run tests - must pass (`make check-server`)

### Task 13: Lua Changes tab, keys and clicks

**Files:**
- Modify: `lua/raptorpack/tab_changes.lua`, `lua/raptorpack/test_tab_changes.lua`

**Depends on:** Task 12

- [x] `M.key(state, data, name)` and `M.click(state, data, row, col)` change only `state`: the selection for each scope, the scope, `tree`, folded folders and scroll. They return `nil`, `"redraw"`, or `{ "diff", scope_id, path }` for Enter or a click on a file.
- [x] Tests:
  - left/right wrap through the scopes and keep each scope's selection;
  - `t` toggles tree;
  - Enter on a folder folds it, and on a file returns the diff action with the scope's id;
  - a click on the scope bar switches;
  - a scope that disappears falls back as `pick` does.
- [x] run tests - must pass (`make check-server`)

### Task 14: Lua Tasks and Reminders tab, drawing

**Files:**
- Create: `lua/raptorpack/tab_tasks.lua`, `lua/raptorpack/test_tab_tasks.lua`, and goldens in `testdata/snap/tabs/`: `tasks_today`, `tasks_empty`, `tasks_sign_in` and `tasks_not_set_up`, each `.w40.txt` and `.w24.txt`

**Depends on:** Task 8, Task 11

- [x] `M.new(id)` takes `tasks` or `reminders`. `M.rows(state, view, cols)` draws the `list` JSON as v3's Today view:
  - a header with the day;
  - the Today box: `done of total done · left · N no est`, then each item with `✓`/`○`, its rating, its title with `↻`, its due label, and steps indented;
  - Coming up;
  - the hints `x done · a add · r refresh`.

  With `problem` set, it draws the heading (sign-in, access or not set up) in orange and the `lines` dimmed. Before the first answer it shows "Loading tasks…", and the last error (`state.notice`) in yellow.
- [x] Tests:
  - goldens from the four `testdata/tasks/*.json`, read with `rex.json.decode`, at 40 and 24;
  - the Reminders heading says "Access to Reminders needed";
  - no row is wider than `cols`.
- [x] run tests - must pass (`make check-server`)

### Task 15: Lua Tasks and Reminders tab, keys

**Files:**
- Modify: `lua/raptorpack/tab_tasks.lua`, `lua/raptorpack/test_tab_tasks.lua`

**Depends on:** Task 14

- [ ] `M.key(state, view, name)` returns `nil`, `"redraw"`, or an argv that always starts `{ "tasks", ["--reminders",] <verb> … }`:
  - `x`: `done --list L ID`;
  - `a`: `{ "add" }`, since the sidecar asks for the text;
  - `r`: `list`;
  - `L`: `login`.
- [ ] Tests:
  - up/down skip the done rows and wrap;
  - `x` on the selected task gives its list and id, and on a done task does nothing;
  - `L` gives `login`, with `--reminders` before it on the Reminders tab;
  - the argv shapes for each key.
- [ ] run tests - must pass (`make check-server`)

### Task 16: Sidecar routing for the tabs

**Files:**
- Modify: `lua/raptorpack/sidecar.lua`, `lua/raptorpack/test_sidecar.lua`

**Depends on:** Task 1, Task 13, Task 15

- [ ] Build the tab list from `tabs.list(data.settings)` on each new snapshot.
  - Keep `self.state.tab` when that tab is still on; otherwise go back to Session.
  - Drop the state of a tab that was turned off.
  - The tab bar shows when one or more tabs are on, with v3's empty row under it. The gear stays on the bar, or on the clock row without one.
- [ ] Route rows, keys, clicks and the wheel to the active tab's module; Session keeps today's code.
  - `tab`/`shift+tab` and a bar click switch tabs; `[`/`]` stay Session's.
  - `,` opens the settings page from any tab.
  - The `diff` action runs `cli.run({"diff","--sidecar",self.id,"--scope",scope,path})` through `run_cli`, and errors show the 4 s toast.
  - Tasks actions are handed to `tab_runner` in Task 17; until then they are ignored.
- [ ] Tests (fake rex):
  - A snapshot with `plugins.changes` on shows the bar with Session and Changes, and turning it off returns to Session.
  - `tab` and `shift+tab` wrap through the tabs.
  - `[` on the Changes tab doesn't pick a Session box.
  - Enter on a Changes file starts `{BIN, "diff", "--sidecar", <id>, "--scope", "turn", <path>}`.
  - A failing diff shows the toast.
  - `,` opens the settings page from the Changes tab.
- [ ] run tests - must pass (`make check-server`)

### Task 17: Tasks calls and input

**Files:**
- Create: `lua/raptorpack/tab_runner.lua`, `lua/raptorpack/test_tab_runner.lua`
- Modify: `lua/raptorpack/sidecar.lua`, `lua/raptorpack/test_sidecar.lua`

**Depends on:** Task 16

- [ ] `tab_runner.lua` runs one tab's `tasks` calls in their own task (`rex.after`), never in `run_cli`'s queue.
  - Only one call runs per tab at a time; its mark goes stale after 400 s.
  - `cli.json` is called with a 330 s limit for `login`, the default otherwise.
  - The returned view is kept in the tab's state; an error goes into `state.notice` and the toast.
- [ ] The Tasks tab runs `list` when it is shown, then every 60 s while it stays shown, and never while it's hidden.
- [ ] `{ "add" }` asks `self:input({title = "New task", text = ""})` outside `pcall`. With text, it runs `tasks [--reminders] add <text>`. If `self:input` fails, the toast says "Run raptorpack tasks add TEXT".
- [ ] Tests (fake rex, fake clock, fake `self:input`):
  - Showing the Tasks tab starts `{BIN, "tasks", "list"}` once, again after 60 s, and not while hidden.
  - A second `r` while a call runs starts nothing; after 400 s it may.
  - `x` starts `tasks done --list …` and draws the returned view.
  - `a` with "Buy milk" starts `tasks add Buy milk`; an empty input starts nothing.
  - `L` on Reminders starts `tasks --reminders login` with the 330 s limit, and a `select` started meanwhile runs at once.
  - A failing call shows the toast.
- [ ] run tests - must pass (`make check-server`)

### Task 18: Fed smokes for the tabs

**Files:**
- Modify: `tools/test-server.sh`, `tools/testlib.sh`

**Depends on:** Task 17

- [ ] `start_server` in `testlib.sh` exports `RAPTORPACK_TASKS_FAKE=$N/tasks-fake.json` for the server and everything it starts. The stub `raptorpack` in `test-server.sh` still logs every call, and for `tasks …` it prints `$N/tasks.json`, which each smoke copies from a `testdata/tasks` fixture.
- [ ] Add `tab_matches <golden>`: row 1 of the capture has the tab bar, row 2 is blank, and rows 3 and down equal the golden. Check that `testdata/snap/tabs/` has a w40 and a w24 golden for each tab test's fixtures.
- [ ] `smoke_fed_changes_tab`:
  - feed `changes_repo.json`; the bar shows "Changes";
  - after a click on it, `tab_matches changes_changes_repo.w40.txt`;
  - down and Enter log `diff --sidecar $SIDE --scope turn <path>`;
  - right, down and Enter log `--scope uncommitted`;
  - with `cli.fail`, the toast shows.
- [ ] `smoke_fed_tasks_tab`:
  - feed a copy of `claude_session.json` with the `plugins.tasks` item set to true (sed), and `today.json` as the stub's answer;
  - after `tab`, `cli.log` has `tasks list` and `tab_matches tasks_today.w40.txt`;
  - `x` logs `tasks done --list <L> <ID>`;
  - with `sign_in.json` and `r`, the sign-in heading shows.
- [ ] `smoke_fed_tabs_off`: feed `claude_session.json` (all toggles off); there is no tab bar, and the gear is on the clock row.
- [ ] run tests - must pass (`make check-server`)

### Task 19: End-to-end with a stub git repo and the fake provider

**Files:**
- Modify: `tools/test-e2e.sh`, `tools/testlib.sh`

**Depends on:** Task 10, Task 18

- [ ] Make `$N/repo`:
  - `git init -b main` and one commit, with fixed `GIT_AUTHOR_*`/`GIT_COMMITTER_*` and `HOME=$N/h` (no global config);
  - then a modified file `app.go` and an untracked `new.txt`.

  Start a stub claude with cwd `$N/repo` in its own tab, and focus it before reading `$SIDE`'s `data.changes`. The `no_real_agents` guard runs before and after each smoke as before. `PATH` has no `gh`.
- [ ] `smoke_e2e_changes`:
  - `raptorpack settings set plugins.changes on` exits 0;
  - within 7 s, the snapshot's `data.changes.scopes` has Uncommitted with `app.go` (`M`) and `new.txt` (`A`);
  - after a click on the Changes tab and `right`, both files show;
  - `raptorpack diff --sidecar $SIDE --scope uncommitted app.go` exits 0, and a block labelled `Diff: app.go` appears beside the sidecar with the `+` line in its capture;
  - after the next `sidecars.update` (3 s), it is still open;
  - a second `diff` of `new.txt` replaces it (one diff block);
  - `$RAPTORPACK_HOME/state/diff` holds no patch file once the pager shows it.
- [ ] `smoke_e2e_tasks`:
  - seed `$N/tasks-fake.json` with two tasks due today, then `settings set plugins.tasks on`;
  - the Tasks tab shows both titles;
  - `raptorpack tasks add "Buy milk"` exits 0 and prints JSON with it in `today_items`, and `r` in the tab shows it;
  - `x` on the first task marks it done in `$N/tasks-fake.json`;
  - the Reminders tab, turned on with `RAPTORPACK_TASKS_FAKE` set, shows the same fake lists.
- [ ] Tests:
  - the stage 2 smokes (`smoke_e2e_sidecar`, `smoke_e2e_reconnect`, `smoke_e2e_boxes`, `smoke_e2e_select`, `smoke_e2e_settings`) still pass;
  - `ps` shows no `osascript` or `security` started by the test tree.
- [ ] run tests - must pass (`make check-e2e`)

### Task 20: Verify acceptance criteria

**Files:** none (read and run only)

**Depends on:** Task 19

- [ ] `make check` is green (go vet, golangci-lint, `go test -race ./...`, Lua lint with the stylua path above, plugins `test.sh`, node hooks).
- [ ] `make check-isolated` and `make check-flaky` are green: two clean runs of server and e2e, timing under 400 ms in both.
- [ ] The features work:
  - the three toggles are in `settings list`, off by default;
  - the tab bar shows only with one or more on, and `tab`/`shift+tab` switch tabs;
  - Changes draws every scope from the snapshot, and `diff` opens one split that survives `closeOld`;
  - Tasks and Reminders draw `tasks list`, and run `add`, `done` and `login` outside `run_cli`'s queue;
  - `raptorpack help` lists `diff` and `tasks`.
- [ ] The removals are done:
  - `internal/plugin`, `internal/ui/box.go` and `theme.go` are gone;
  - `grep -rn 'plugin-run' --include=*.go .` prints nothing;
  - the Go sign-in texts name `raptorpack tasks login`;
  - no Go code for chat, Hub, Dashboard, Pond or setup changed beyond the files this plan lists (`git diff 8580350 --stat`).
- [ ] No test reached a real provider: `testenv.Isolate` and `testlib.sh` set `RAPTORPACK_TASKS_FAKE`, the `testing.Testing()` guards are in place for every real value in Approach 6, and every test package that reaches `tasks.Run` calls `testenv.Isolate` or has the package's `TestMain`.
- [ ] Nothing real was touched. `git status` in both repos and a look at the files show the real `~/.config/rex`, `~/.local/state/raptorpack`, `~/.config/raptorpack`, the real Rex server (no new sessions in `rex list`), the Keychain item `raptorpack` and the v3 repo untouched.

### Task 21: Update documentation

**Files:**
- Modify: `docs/raptorpack/design.md`, `docs/raptorpack/developing.md`, `docs/raptorpack/tasks.md`, `CHANGELOG.md`, `plugins/raptorpack-task-list/README.md`, `plugins/raptorpack-task-list/skills/raptorpack-tasks-setup/SKILL.md`

**Depends on:** Task 20

- [ ] `design.md`, the "2.5" section: add a "Stage 2b" part covering:
  - the toggles (on the `plugins` list), the fixed tab order and the tab bar rule;
  - the `changes` field and its scopes;
  - `diff --sidecar … --scope …` and the split: one per sidecar, on its left, `diff --view` with the patch file, skipped by `closeOld`;
  - `tasks [--reminders] list|add|done|login|import-client`, and why Lua runs it instead of reading a snapshot;
  - the fake provider and the test guards;
  - what the Tasks tab leaves out of v3, and that there are no badges.

  In the same file:
  - Mark the `plugin-run tasks` row (~170) as replaced by `tasks`, and the `diff` row (~169) as back with `--sidecar`.
  - Rewrite the Plugins and Tasks text that names `plugin-run` (~782, ~791, ~831, ~855-857).
  - Say that `internal/plugin`, `internal/ui/box.go` and `theme.go` are gone, and drop "until stage 2b" from the stage 1 text.
- [ ] `tasks.md`: bring back the sign-in steps with `raptorpack tasks import-client <file>` and `raptorpack tasks login`, or `L` in the tab, and drop the "gone until stage 2b" notes (~5, ~187, ~192).
- [ ] `developing.md`:
  - `RAPTORPACK_TASKS_FAKE` and the fake file's shape, the `testing.Testing()` guards, `TestTasksFixtures`, the tab goldens in `testdata/snap/tabs/` (compared from row 3), and the stub git repo in `check-e2e`;
  - remove the goldens of the deleted drawing code (`internal/plugins/changes/testdata/`, `internal/plugins/tasks/testdata/`, ~135-138), `ThemeOf` in `theme.go` (~163-164), and the `pictures` tests (~380).
- [ ] `CHANGELOG.md`: a stage 2b entry under 2.5.0 (unreleased) with the Changes, Tasks and Reminders tabs, the toggles, `diff` and `tasks`, and the removals.
- [ ] Task-list plugin README and setup skill: the sign-in steps with `raptorpack tasks import-client` and `raptorpack tasks login`.
- [ ] Test: Markdown links resolve. `grep -rn 'plugin-run tasks\|until stage 2b\|gone until the Tasks tab' docs/raptorpack plugins` prints nothing, and `grep -n 'ThemeOf\|pictures_test\|plugins/changes/testdata\|plugins/tasks/testdata' docs/raptorpack/developing.md` prints nothing.
