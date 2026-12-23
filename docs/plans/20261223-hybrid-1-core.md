# RaptorPack 2.5 Stage 1: Go daemon writes snapshots, Lua sidecar shell draws them

**Base commit:** 104ae81

## Overview

Stage 1 turns the v2 branch (RaptorPack 2.0.0, Go) into the start of the 2.5.0 hybrid:

- The Go pane renderers, the pane-plugin runtime, the strips and the viewer floats are removed. The Go Dashboard (`dashboard` command, its opener and its pane feed) is removed too; Dashboard comes back in stage 5. Hub answer and talk `view` floats go; until stage 4, Hub answers are read with `raptorpack hub read`.
- The daemon stays the only process that talks to Rex. It follows Rex windows, opens one `dev.raptorpack.sidecar` Lua block per window that has an agent, and writes one snapshot file per window under `<state>/snap/`.
- A new `lua/` tree holds v3's sidecar shell: header, tab bar, gear and settings page shell, and collapsible sections. In this stage it draws only the Session box (the selected agent's name, state and branch) from the snapshot, plus three banners: unknown schema, reconnecting, and Rex link down.
- Plugin load runs `raptorpack daemon --ensure` once, so a fresh Rex start brings up the daemon, which then opens the sidecars. One mutation verb, `raptorpack focus --agent <block>`, completes the round trip.
- All testing runs on its own: Go unit tests, contract fixtures with golden screens shared by Go and Lua, Lua lint, Lua block tests on a throwaway Rex Server 1.1, and an end-to-end run with a real daemon, stub agents, a temp HOME and state dir, a flake rerun and a timing check. None of it touches the real Rex server, the real HOME or real agents.

The design is agreed and not reopened here. These parts are left for later stages: the other boxes and adapters (2), chat (3), Hub (4), Dashboard and Pond (5), setup, embedding and brew (6), docs and release (7).

## Context

Go side (worktree `/Users/evgeny.golubev/Sites/utils/raptorpack-hybrid`, module `github.com/evgeny-golubev/raptorpack`)

- `internal/daemon/daemon.go`: `Run` wires everything. It calls `newPlugins` (the plugin host, which also carries `plugins.floats` and `plugins.running`), `newFloats`, `newDashOpener`, `handleSession`, `newDashboards`, `handlePlugins`, `ui.handleLeaf`, `newSidecars` and `newStrips`, and starts `m.run`, `sidecars.run`, `strips.run`, `conversation.*`, `hubs.run` and `dashes.run`. `Path()` adds `/opt/homebrew/bin` and `/usr/local/bin` to PATH, a hazard for tests because real agents may live there.
- `internal/daemon/follow.go`: `follower` keeps one Session pane up to date.
  - It is made by `newFollower(m, t, from, plugins, ui, block, send)`, today only from `handleSession` when a pane calls `wire.MethodSessionFollow`.
  - `publish()` marshals `sessiontab.Snapshot`, dedups it, and calls `send(wire.EventSessionSnapshot, data)`. It also sends `EventSessionHidden`.
  - It is tied to the plugin protocol through `pluginTabs`, `plugin.Context`, `turnFiles` and `tabinfo`. It uses `answerFloat` (floats.go) to check that a Hub answer file exists, and `helperPane` uses `dashboardLabel`, `settingsLabel`, `viewLabel` and `diffLabel`.
  - This is the data engine to reuse: only `send` changes.
- `internal/session/snapshot.go`: `Snapshot` and `Member` are pure JSON data.
  - `Member` fields: `block`, `agent`, `state`, `title`, `model`, `name`, `used`, `asked`, `hub`.
  - `Snapshot` fields include `tab`, `members`, `selected`, `branch`, `worktree`, `repo`, `title`, `model` and `error`, and `Snapshot` has its own size-limiting `MarshalJSON`. `Turn.running()` is used only by drawing code.
  - This becomes the snapshot's `data` for kind `sidecar`, so stage 2 boxes need no new Go types.
  - The daemon uses `Snapshot`, `Member`, `Run`, `NewRun`, `Talk`, `Held`, `NewHeld`, `MaxHeld`, `Select`, `AgentRunning`, `ContextUsed` and `ContextWindow`. The rest of `internal/session` (`agents.go`, `gate.go`, `log.go`, `main.go`, `open.go`, `plan.go`, `receipt.go`, `session.go`, `text.go`, and the box functions in `members.go`, `chat.go` and `external.go`) draws `ui.Row`s and gets cut.
- `internal/daemon/floats.go`: after the plugin, settings, leaf and view floats go, it has no live callers. Only these helpers are used elsewhere: `paneIn` and `inFront` (`hub.go`), `rexFailure` (`jump.go`, `opendash.go`), `answerFloat` and the label constants (`follow.go`). `talk.go` opens `view` floats through `t.floats` for `wire.MethodViewOpen`.
- `internal/daemon/strips.go`: `aboveStrips` is called by `sidecar.go`; without strips it is the same as `rex.Window.Top()`. `uiPane.Plugin` and `Stays` (strip fields) are used by `open.go`, `open_test.go`, `sidecar.go` (`onlySidecars`) and `uistate_test.go`. `uistate.go` has `handleLeaf` (`MethodLeaf*`) and the fold state (`folded`, `setFolded`) used only by `handleSession`.
- `internal/daemon/sidecar.go` and `open.go`: `sidecars.open` builds an `openPane{args: {"pane","session"}}`, and `opener.open` always sends `session.new_split` with `layout.block.flavor = "com.superlogical.terminal.shell"` running `raptorpack pane session`. `onlySidecars` finds ours by label prefix, `findLost` adopts only blocks where `server.paneConnected` is true (never for Lua blocks), and `closeRestored` and `restoredShell` handle Rex bringing old terminal panes back as shells. `tab.dashboard` skips the Dashboard's tab. Closing goes through `update` (with a `gone` path), `toggle` and shutdown.
- `internal/daemon/{dashboard,opendash}.go` and `internal/cli/dashboard.go`: the Go Dashboard opens `raptorpack pane dashboard`. They are the only users of `internal/dashboard` outside `internal/pane`. `internal/dashboard/data.go` is data (`Snapshot`, `Agent`, `NewAgent`, `Runs`, `Sort`, `Counts`, `Spaces`, `ClipMasked`), but `ClipMasked` needs `maskedText` and `cleanText` from `cards.go`.
- `internal/daemon/jump.go`: `hubs.jump` via `wire.MethodDashboardJump` focuses an agent pane. `wire.DashboardJump` has only the agent's block. The new `focus` verb reuses it.
- `internal/wire/client.go`: `wire.Start(ctx, bin, socket)` starts `bin daemon` detached (Setsid) and waits up to 5 s for the socket.
- `internal/cli/pane.go` holds `startDaemon` and `var runDaemonProgram = wire.Start`, used by `cli/sidecar.go`, `update.go`, `setup.go` and `update_test.go`; tests override `runDaemonProgram` (`internal/cli` has no `TestMain`). `internal/cli/sidecar.go` switches on `wire.StripToggle`.
- `internal/paths/paths.go`: `State` is `~/.local/state/raptorpack`, or `$RAPTORPACK_HOME/state`. Add `Snap()` here.
- `internal/testenv/testenv.go`: `testenv.Isolate(t)` gives a test an empty HOME, `RAPTORPACK_HOME` under `/tmp` (socket length) and PATH, and clears `REX_*`, agent and `GIT_*` variables.
- `internal/rex/rextest/server.go` is a fake Rex for daemon tests. `rex.Block` has no `Flavor` field yet.
- Packages to cut, and who imports them:
  - `internal/pane` is imported only by `internal/cli/pane.go` and `settings.go`.
  - `internal/view` is imported by `cli/view.go` and `daemon/floats.go`.
  - `internal/plugin` is imported by `daemon/{floats,follow,plugins,striphost,strips,tabinfo}.go`, `cli/plugin.go`, `internal/pane` and `internal/plugins/*`. `host.go` is used only by `daemon/plugins.go`, `striphost.go` and `cli/plugin.go`.
  - `internal/plugins/pond` is imported only by `cli/plugin.go`.
  - `internal/plugins/{changes,tasks}` are also imported by `internal/setup/import.go`, for 1.x import of saved state. They draw with `ui.Box`, `ui.BoxMin` and `ui.BoxInner`, and have `pictures_test.go` files.
  - `internal/ui` is used across data code (deliver, hub, dashboard, session, setup) and by `plugins/{changes,tasks}`. It stays whole in this stage, including `box.go`, until stage 2 replaces those libraries.
- CLI table: `commands()` and `hidden()` in `internal/cli/cli.go`. These go: `pane`, `plugin`, `settings`, `strip`, `dashboard`, plus hidden `diff`, `view`, `install-leaf` and `plugin-run`.
- Makefile: `check` runs go vet (including `-tags live ./internal/rex` and `-tags pictures ./internal/pane ./internal/plugins/...`), golangci-lint, `go test ./...`, `plugins/raptorpack/test.sh` and node hooks tests. `check-isolated` reruns `check` with `HOME=/var/root` and `REX_SERVER=unix:///nonexistent/rex.sock`. `check-lua` runs `rex do assets/rex/test.lua` in the **real** Rex; it gets replaced. There is no `.golangci*` file (defaults), and there is no `-race`.
- `assets/rex/raptorpack.lua` is v2's Rex glue installed by setup; it stays until stage 6. `M.setup` starts `bin daemon` and defines palette actions; `define_pond` (`strip`), `define_floats` (`settings`, `install-leaf`), `define_dashboard` (`dashboard`) and `define_tasks` (`plugin call`, `plugin list`) call commands this stage removes. `assets/rex/test.lua` fakes every exec, so it would not notice. `plugins/raptorpack-task-list` tells agents to run `raptorpack plugin call tasks ...`.
- `docs/raptorpack/plugins.md` and `tasks.md` describe the plugin runtime and commands.

Lua side (v3 source, read-only: `/Users/evgeny.golubev/Sites/utils/raptorpack3`)

- `raptorpack/config.lua`: checks for `rex.plugin` (needs Rex Server 1.1), then calls `rex.plugin{ name = "raptorpack", module = "extensions.raptorpack" }`. Modules load as `extensions.raptorpack.<name>`, because `~/.config/rex/extensions` links to the folder that holds `raptorpack/`.
- `raptorpack/init.lua`: registers the block types (`require("extensions.raptorpack.sidecar")`, which calls `rex.block_type(M.type)`) and logs `raptorpack: loaded`.
- `raptorpack/sidecar.lua` (773 lines): `M.type = { name = settings.flavor ("dev.raptorpack.sidecar"), draw, close, keys, on.mouse, methods.snapshot }`.
  - It finds its window with `core.locate(self.id)`, which reads `session.view` in a `self:after` task.
  - Folded boxes are in `self.state.folded` and the settings page in `self.cache.page`. The gear is the last cell of row 1.
  - The tab bar shows only with more than one tab.
- `raptorpack/view.lua`: `M.header(members, cols, no_gear, selected, talk)` and `M.rows(...)`. The header shows `os.date("%H:%M", M.clock())`, so live captures differ from goldens unless the clock is fixed.
- `raptorpack/box_main.lua`: `places()` draws the title and `⎇ branch`.
- `raptorpack/format.lua`: `colours`, `fit`, `spread`, `section`, `box_state`, `print_row`, `width`, `plain`, `concat`, `pad`, `clip`.
- `raptorpack/tabs.lua`: `bar`, `hit` and `index` are the shell parts.
- `raptorpack/settings_page.lua`: `rows`, `item_at`.
- `raptorpack/settings.lua`: `flavor`, `split_args`.
- `view.lua` and `box_main.lua` call `require("extensions.agents").theme(adapter)` for accent colours (`agents/init.lua`). Stage 1 copies only a small theme table.
- Tests: `raptorpack/test_sidecar.lua` swaps `rex` for a fake table (`block_type` captures the def, `after` queues tasks, `tui.style` returns the identity), loads modules with `dofile`, and draws into a fake frame. Files run with `rex do -s $S file.lua`.
- Harness `tools/test-server.sh` (2019 lines):
  - Makes a temp dir `$N` with `HOME=$N/h` and `ZDOTDIR`, and unsets `CLAUDE_CONFIG_DIR CODEX_HOME PI_CODING_AGENT_DIR OPENCODE_DB XDG_* REX_SESSION REX_BLOCK BASH_ENV ENV GIT_*`.
  - Sets `REX_SERVER=unix://$N/rex.sock` and runs `rex server run --listen`, then checks that `server.status` pid and endpoint and `rex config check` point at the test copies.
  - Writes stub `claude`/`codex` in `$N/bin`, which announce idle with OSC 7501. PATH is fixed: `$N/bin`, the rex dir, `/usr/bin:/bin:/usr/sbin:/sbin` (so `go` is not on it).
  - Helpers: `rx`, `new_session`, `smoke_plugin_loaded`, `smoke_agent_data_is_isolated`, `smoke_tab_shell_is_hermetic`, `blocks_of`, `wait_blocks`, `wait_capture`, `press`, and the mouse event through `block.event`. Agents start with `rx run ... --focus=false`.
  - It opens a sidecar with `session.new_split` and `layout = { block = { flavor = 'dev.raptorpack.sidecar' } }`. This proves Go can open a Lua block type by flavor.
- Rex Lua APIs that v3 uses: `rex.call`, `rex.exec.start` (with `h:wait`, `h:kill`, and `detach = true` as v2's glue uses at load), `rex.exec.login_path`, `self:after`, `self:every`, `self:redraw`, `rex.json`, `rex.text.width`, `rex.tui.style`. **No toast API appears in v3**, so a "toast" is a short-lived row in the block.

## Approach

1. **Cut, then build.** Remove the pane-drawing world in small ordered tasks, so the build stays green after each one: strips, plugin host, floats, Go Dashboard, CLI commands, dead packages, then the drawing code in `session` and `dashboard`.
   - `internal/plugin` protocol types and `internal/plugins/{changes,tasks}` stay as **libraries only**, with no runtime path and no CLI, because `internal/setup/import.go` and stage 2's Changes and Tasks adapters need their data code. For the same reason `internal/ui` stays whole, `box.go` included. `internal/plugin/host.go`, the daemon host and every command that runs plugins are deleted now. Stage 2 extracts the data and deletes the rest.
   - `internal/dashboard` keeps only `data.go` (plus `maskedText`/`cleanText` moved into it) for stage 5.
   - `wire.go` is pruned once, after `handleSession` and every other user is gone.
2. **`internal/snap`** (new). `snap.Schema = 1`. The envelope is `{schema, kind, seq, heartbeat, rex_link, data}`.
   - `Writer{dir}` writes `<name>.json` with temp+rename (same dir, `0600`, dir `0700`), then `<name>.seq`.
   - The `.seq` file holds one line, `"<seq> <heartbeat>\n"`, also written with temp+rename.
   - `seq` is an int64: the first value is `max(seq on disk + 1, start time in unix ms)`, then +1 per write. It never repeats across daemon restarts.
   - `heartbeat` is unix ms, rewritten into every live `.seq` file each second by `Run(ctx)`.
   - `SetLink(up)` rewrites every snapshot with a new seq. `Remove(name)` deletes both files. At start the writer wipes stale files.
   - `FileName(window)` turns a window id into a safe file name: bytes outside `[A-Za-z0-9._-]` become `_`. Lua has the same function, checked by a shared fixture.
3. **Daemon feed.** `snapfeed` runs one `follower` per sidecar block. Its `send` maps `EventSessionSnapshot` to `writer.Write(FileName(windowID), "sidecar", rawJSON)`. The model's Rex connected/disconnected state drives `SetLink`. The selection follows the focus, as in v2.
4. **Sidecar opening.** The opener gets a `flavor` field. `sidecars.open` asks for `session.new_split` with `layout.block = {flavor: "dev.raptorpack.sidecar", label}`, with v2's anchor, side and width rules.
   - Sidecars are identified by flavor, stored on `uiPane`, not by label or `paneConnected`. Existing flavored blocks are adopted. Rex restores Lua blocks itself, so `closeRestored` and `restoredShell` go.
   - `feed.start` and `feed.stop` are reconciled on every path that opens or closes a sidecar: `update` (including `gone`), `toggle` and shutdown.
   - Only the daemon opens or closes.
5. **CLI.**
   - `raptorpack daemon --ensure`: exit 0 if the socket answers within 300 ms, else start it through `startDaemon` (moved to `cli/daemon.go`) with a 6 s limit.
   - `raptorpack focus --agent <block>` calls `wire.MethodDashboardJump`.
   - A new env `RAPTORPACK_FIXED_PATH=1` makes `daemon.Path` add nothing, for hermetic tests.
6. **Lua (`lua/raptorpack/`, loaded as `extensions.raptorpack.*`).**
   - `config.lua`: version check and `rex.plugin`.
   - `init.lua`: registers the block type, runs `raptorpack daemon --ensure` once through `cli.start` (async `rex.exec.start`, detached, no wait), and logs `raptorpack: loaded`.
   - `format.lua`: trimmed copy from v3. `theme.lua`: accent colours per agent kind.
   - `snap.lua`: pure logic: `dir()`, `file_name(window)`, `read_seq(path)`, `load(path)`, a `monitor` state machine (unknown schema, stale after 25 polls without a heartbeat change, Rex link down, ranked in that order), and backoff `{1,2,5,30}`.
   - `cli.lua`: `bin(...)`, `start(argv)` (fire and forget) and `run(argv)` (waits, returns an error text). The binary is `$RAPTORPACK_BIN`, else the contents of `snap/bin` (written by the daemon at start), else `raptorpack` on `rex.exec.login_path()`.
   - `view.lua`: header (place from `data.repo` or `data.worktree`, else `data.tab`; clock from `RAPTORPACK_TEST_CLOCK` when set), then banner, then the Session section. `box_main.lua`, `tabs.lua` (one "Session" tab) and `settings_page.lua` (empty shell).
   - `sidecar.lua`: finds its window, polls the `.seq` file every 0.2 s, decodes only on change, runs `daemon --ensure` with backoff when stale, runs `focus` on an agent-row click, shows errors as a 4 s toast row, and has `methods.state` returning `{window, seq, banner, drawn_seq}` for tests.
7. **Testing layers.** Go unit tests; contract fixtures in repo-root `testdata/snap/` (Go writes `*.json` with `-update`, Lua checks golden `*.w40.txt` and `*.w24.txt` and reads `names.json`); Lua unit tests through `rex do` on a throwaway server; harness smoke with fed snapshot files plus the timing check; end-to-end with a real daemon and stub agents; stylua and luacheck (skipped with a message when missing); `make check-isolated` and `make check-flaky`. The harness comes before the Lua tasks so each Lua task runs its own tests.

## Testing

```sh
make check                 # go vet (+live, pictures), golangci-lint, go test -race ./..., plugins test.sh, node hooks, check-lua-lint
make check-lua-lint        # stylua --check lua/ ; luacheck lua/   (each skipped with a message if not installed)
go test -race ./internal/snap/... ./internal/paths/... ./internal/daemon/... ./internal/cli/...
go test ./internal/daemon -run TestSnapFixtures -update   # regenerate testdata/snap/*.json (review the diff)
UPDATE=1 make check-server # regenerate testdata/snap/*.w40.txt and *.w24.txt (review the diff)
make check-server          # tools/test-server.sh: throwaway Rex Server 1.1, Lua unit tests, v2 assets/rex/test.lua, plugin-load smoke, fed-snapshot smoke, timing
make check-e2e             # tools/test-e2e.sh: throwaway Rex + real daemon + stub agents, guard on real agents
make check-flaky           # check-server and check-e2e twice each, fails on any failure
make check-isolated        # check, check-server and check-e2e with HOME=/var/root, REX_SERVER=unix:///nonexistent/rex.sock, GOFLAGS=-count=1
```

## Tasks

### Task 1: Remove strips and leaf from the daemon

**Files:**
- Delete: `internal/daemon/strips.go`, `internal/daemon/strips_test.go`, `internal/daemon/striphost.go`, `internal/daemon/striphost_test.go`
- Modify: `internal/daemon/daemon.go`, `internal/daemon/uistate.go`, `internal/daemon/uistate_test.go`, `internal/daemon/open.go`, `internal/daemon/open_test.go`, `internal/daemon/sidecar.go`, `internal/daemon/sidecar_test.go`

**Depends on:** none

- [x] In `daemon.go`, drop `newStrips`, `strips.handle`, `strips.run`, `stripsWoken`, `ui.handleLeaf` and `settings.setPondAutoShow`.
- [x] In `uistate.go`, drop `uiPane.Plugin`, `uiPane.Stays` and `handleLeaf`. In `open.go`, drop `openPane.strip` and `stays`.
- [x] In `sidecar.go`, replace `aboveStrips(tab.window, ...)` with `tab.window.Top()` and drop the `p.Plugin == ""` test in `onlySidecars`.
- [x] Remove strip and leaf cases from `uistate_test.go`, `open_test.go` and `sidecar_test.go`.
- [x] Test: `go build ./... && go vet ./internal/daemon` is clean, and the remaining sidecar tests open the sidecar at the same anchor as before.
- [x] run tests - must pass (`go test -race ./internal/daemon/...`)

### Task 2: Remove the plugin host and tabinfo from the daemon

**Files:**
- Delete: `internal/daemon/plugins.go`, `internal/daemon/plugins_test.go`, `internal/daemon/tabinfo.go`, `internal/daemon/tabinfo_test.go`
- Modify: `internal/daemon/daemon.go`, `internal/daemon/follow.go`, `internal/daemon/follow_test.go`, `internal/daemon/floats.go`, `internal/daemon/floats_test.go`

**Depends on:** Task 1

- [x] In `daemon.go`, drop `newPlugins`, `handlePlugins`, `waitFor(&plugins.running, ...)` and the plugin enable call in `settings.load`. Make `floats := newFloats(...)` its own variable (it was `plugins.floats`) until Task 3 removes it.
- [x] In `follow.go`, remove `pluginTabs`, `plugin.Context`, `turnKey`/`turnFiles`, `context()`, `f.plugins.*` and `PluginTabs` in the `SessionFollowed` reply. Change `newFollower` to `newFollower(m, t, from, block, send)` and drop the `*plugins` parameter of `handleSession` (kept until Task 11).
- [x] In `floats.go`, delete `pluginFloat` and the `internal/plugin` import.
- [x] Update `follow_test.go` and `floats_test.go` to the new signatures, and delete cases that covered only plugins.
- [x] Test: `grep -rn 'internal/plugin"' internal/daemon` prints nothing.
- [x] run tests - must pass (`go build ./... && go test -race ./internal/daemon/...`)

### Task 3: Remove the floats viewer and talk `view` floats

**Files:**
- Delete: `internal/daemon/floats.go`, `internal/daemon/floats_test.go`
- Modify: `internal/daemon/daemon.go`, `internal/daemon/talk.go`, `internal/daemon/talk_test.go`, `internal/daemon/follow.go`, `internal/daemon/hub.go`, `internal/daemon/jump.go`

**Depends on:** Task 2

- [x] Move `paneIn` and `inFront` to `hub.go`, and `rexFailure` to `jump.go`, with their tests.
- [x] In `follow.go`, replace `answerFloat(...)` with an `os.Stat` of `t.answerFile(run.ID)`, and move the label constants `helperPane` needs (`settingsLabel`, `viewLabel`, `diffLabel`) there, so old v2 floats are still not counted as agents.
- [x] In `talk.go`, delete the `MethodViewOpen` handler, `view`, `viewed`, `postsFloat`, `postsPage`, `postHead` and the `floats` field. Hub answers are read with `raptorpack hub read` until stage 4.
- [x] In `daemon.go`, drop `newFloats`, `floats.handle`, `conversation.floats` and `waitFor(&floats.running, ...)`.
- [x] Delete the view cases in `talk_test.go`.
- [x] Test: `golangci-lint run ./internal/daemon/...` reports no `unused`.
- [x] run tests - must pass (`go build ./... && go test -race ./internal/daemon/...`)

### Task 4: Remove the Go Dashboard

**Files:**
- Delete: `internal/cli/dashboard.go`, `internal/cli/dashboard_test.go`, `internal/daemon/dashboard.go`, `internal/daemon/dashboard_test.go`, `internal/daemon/opendash.go`, `internal/daemon/opendash_test.go`
- Modify: `internal/cli/cli.go`, `internal/daemon/daemon.go`, `internal/daemon/sidecar.go`, `internal/daemon/sidecar_test.go`, `internal/daemon/follow.go`

**Depends on:** Task 3

- [x] Remove the `dashboard` command from `commands()`. In `daemon.go`, drop `newDashOpener`, `newDashboards`, `dashes.handle` and `dashes.run`. Keep `hubs.handleJump` (`MethodDashboardJump`), which `focus` uses.
- [x] In `sidecar.go`, drop `tab.dashboard` and its skip, and the matching test cases. Move `dashboardLabel` into `follow.go` for `helperPane`.
- [x] Test: `grep -rn 'raptorpack/internal/dashboard"' --include='*.go' internal | grep -v internal/pane` prints nothing.
- [x] run tests - must pass (`go build ./... && go test -race ./internal/daemon/... ./internal/cli/...`)

### Task 5: Remove the pane, plugin, strip, settings and viewer commands

**Files:**
- Delete: `internal/cli/pane.go`, `internal/cli/pane_test.go`, `internal/cli/plugin.go`, `internal/cli/plugin_test.go`, `internal/cli/view.go`, `internal/cli/view_test.go`, `internal/cli/strip.go`, `internal/cli/strip_test.go`, `internal/cli/settings.go`, `internal/cli/settings_test.go`
- Modify: `internal/cli/cli.go`, `internal/cli/cli_test.go`, `internal/cli/daemon.go`, `internal/cli/daemon_test.go`, `internal/cli/sidecar.go`

**Depends on:** Task 4

- [x] Move `startDaemon` and `runDaemonProgram` from `pane.go` into `daemon.go`, and their tests from `pane_test.go` into `daemon_test.go`, before deleting `pane.go`.
- [x] Remove `pane`, `plugin`, `settings`, `strip`, `diff`, `view`, `install-leaf` and `plugin-run` from `commands()` and `hidden()`.
- [x] In `sidecar.go`, drop the `wire.StripToggle` case.
- [x] Test: `cli_test.go` asserts that the help list no longer contains the removed commands (`dashboard` included) and still contains `sidecar`, `daemon`, `hub` and `status`.
- [x] run tests - must pass (`go build ./... && go test -race ./internal/cli/...`)

### Task 6: Delete the pane, view and pond packages and the plugin host

**Files:**
- Delete: `internal/pane/` (whole), `internal/view/` (whole), `internal/plugins/pond/` (whole), `internal/plugin/host.go`, `internal/plugin/host_test.go`
- Modify: `Makefile` (only the `go vet -tags pictures` line)

**Depends on:** Task 2, Task 5

- [x] Delete the packages. Keep the rest of `internal/plugin` and `internal/plugins/{changes,tasks}`.
- [x] Change the vet line to `go vet -tags pictures ./internal/plugins/...` (drop only `./internal/pane`).
- [x] Test: `grep -rn 'internal/pane\|internal/view"\|plugins/pond\|plugin\.Host\|NewHost' --include='*.go' .` prints nothing, and `go vet -tags pictures ./internal/plugins/...` is clean.
- [x] run tests - must pass (`go build ./... && go test -race ./internal/plugin/... ./internal/plugins/... ./internal/setup/...`)

### Task 7: Strip the drawing code from session

**Files:**
- Delete: `internal/session/agents.go`, `gate.go`, `gate_test.go`, `log.go`, `log_test.go`, `main.go`, `open.go`, `plan.go`, `receipt.go`, `session.go`, `session_test.go`, `text.go`, `text_test.go`, `boxes_test.go`, and the drawing goldens in `internal/session/testdata`
- Modify: `internal/session/members.go`, `members_test.go`, `chat.go`, `chat_test.go`, `external.go`, `external_test.go`, `snapshot.go`; rename `main_test.go` to `snapshot_test.go`

**Depends on:** Task 6

- [x] Keep `Snapshot`, `Member`, `Turn`, `Fill`, `ContextWindow`, `ContextUsed`, `AgentRunning`, `Select`, `Talk`, `ChatLine`, `Held`, `NewHeld`, `MaxHeld`, `ChatName`, `Run`, `NewRun` and `keptRuns`. Delete every function that returns `ui.Row`, `ui.Box` or `ui.Style` (`membersBox`, `chatBox`, `CutName`, `StateStyle`, `runLane`, `runDetail`, ...) and `Turn.running()`.
- [x] In `snapshot_test.go`, keep `TestFill`, `TestAgentRunning`, `TestSnapshotStaysSmall` and `TestCut`; drop the golden and box tests. Trim the drawing tests from `members_test.go`, `chat_test.go` and `external_test.go`, keeping `TestSelect`, `TestChatLines` and `TestNewRun`.
- [x] Test: `golangci-lint run ./internal/session/...` reports nothing.
- [x] run tests - must pass (`go test -race ./internal/session/... ./internal/daemon/...`)

### Task 8: Strip the drawing code from dashboard

**Files:**
- Delete: `internal/dashboard/activity.go`, `cards.go`, `cards_test.go`, `chat.go`, `chat_test.go`, `spaces.go`, `internal/dashboard/testdata/`
- Modify: `internal/dashboard/data.go`, `internal/dashboard/data_test.go`

**Depends on:** Task 4, Task 6

- [x] Move `maskedText` and `cleanText` from `cards.go` into `data.go`, then delete the drawing files. Keep `data.go` (Dashboard data for stage 5).
- [x] If `data.go` cannot stay lint-clean without its old callers, delete the whole package instead and note in the CHANGELOG that stage 5 rebuilds it.
- [x] Test: `golangci-lint run ./internal/dashboard/...` reports nothing.
- [x] run tests - must pass (`go test -race ./internal/dashboard/...`)

### Task 9: internal/snap writer

**Files:**
- Create: `internal/snap/snap.go`, `internal/snap/snap_test.go`
- Modify: `internal/paths/paths.go`, `internal/paths/paths_test.go`

**Depends on:** none

- [x] Add `paths.Snap()` returning `State/snap`, and `paths.SnapBin()` returning `State/snap/bin`.
- [x] In `snap.go`, add:
  - `const Schema = 1`.
  - `type Envelope struct { Schema int; Kind string; Seq int64; Heartbeat int64; RexLink bool; Data json.RawMessage }` with JSON keys `schema`, `kind`, `seq`, `heartbeat`, `rex_link`, `data`.
  - `New(dir string, now func() time.Time) (*Writer, error)`: makes the dir with `0700` and wipes old `*.json`, `*.seq` and `*.tmp*` files.
  - Methods `Write(name, kind string, data []byte) error`, `Remove(name)`, `SetLink(up bool)`, `Run(ctx)` (1 s heartbeat ticker), and `FileName(window string) string`.
- [x] Make writes atomic: `os.CreateTemp(dir, name+".tmp*")`, write, `Chmod 0600`, then `Rename`. Write the JSON first and the `.seq` second. Skip the write when kind, data and link are unchanged. Guard everything with a mutex.
- [x] Unit tests:
  - Atomic: a reader goroutine never sees partial JSON across 1000 writes.
  - seq rises strictly and survives a new `Writer` on the same dir.
  - The heartbeat changes after a fake tick, and seq does not.
  - `SetLink` bumps seq and rewrites `rex_link`.
  - Schema equals `Schema`.
  - Files are `0600` and the dir is `0700`.
  - `FileName` table test.
  - Timing check: `Write` of a 64 KB snapshot takes under 20 ms (median of 20).
- [x] Test: `paths_test.go` covers `Snap()` and `SnapBin()` with and without `RAPTORPACK_HOME`.
- [x] run tests - must pass (`go test -race -count=3 ./internal/snap/... ./internal/paths/...`)

### Task 10: Daemon opens and adopts Lua sidecar blocks by flavor

**Files:**
- Modify: `internal/daemon/sidecar.go`, `internal/daemon/sidecar_test.go`, `internal/daemon/open.go`, `internal/daemon/open_test.go`, `internal/daemon/uistate.go`, `internal/daemon/server.go`, `internal/rex/types.go`, `internal/rex/rextest/server.go`

**Depends on:** Task 4

- [x] Add `Flavor` to `rex.Block` and have `rextest` echo it in `session.view`.
- [x] Add `flavor string` to `openPane` and `uiPane`. When set, `opener.open` sends `layout.block = {flavor, label}` with no command, shell or cwd, and records the flavor.
- [x] Use `const sidecarFlavor = "dev.raptorpack.sidecar"` in `sidecars.open`. Keep v2's anchor, side, ratio and `sidecarShare(width)` rules.
- [x] Identify sidecars by flavor: `onlySidecars` checks `uiPane.Flavor`, and `findLost` adopts any block with `Flavor == sidecarFlavor` in the window into ui.json instead of opening a second one. Delete `s.connected`, `server.paneConnected` (no other caller), `closeRestored`, `restoredShell` and `restoreWait`.
- [x] Add a `feed interface{ start(block, window string); stop(block string) }` field to `sidecars` with a no-op default; Task 11 sets it. Call `start` when a sidecar exists or is adopted in a window, and `stop` on every close path: `update` (including the `gone` path when the user closes it), `toggle`, and shutdown at the end of `run`.
- [x] Remove the `sidecar_test.go` cases that drive a pane through `MethodSessionFollow`, `MethodSessionPin`, `MethodSessionFold` or `EventFolds` (`TestSidecarInTheDaemon`'s pane part, `TestFollowTellsTheSession`); the Lua block replaces that pane.
- [x] Tests (`rextest`):
  - A tab with an agent gets exactly one `session.new_split` whose layout flavor is `dev.raptorpack.sidecar`.
  - An existing flavored block with another label is adopted, not duplicated, and stays ours on the next tick.
  - Closing the tab's last agent closes the sidecar.
  - A recording feed sees `start` on open and adopt, and `stop` on update-close, user close (`gone`), `toggle` and shutdown.
- [x] run tests - must pass (`go test -race ./internal/daemon/... ./internal/rex/...`)

### Task 11: Daemon writes one sidecar snapshot per window

**Files:**
- Create: `internal/daemon/snapfeed.go`, `internal/daemon/snapfeed_test.go`, `testdata/snap/` (generated: `one_agent.json`, `two_agents.json`, `no_agents.json`, `long_names.json`, `names.json`)
- Modify: `internal/daemon/daemon.go`, `internal/daemon/follow.go`, `internal/daemon/follow_test.go`, `internal/daemon/model.go`, `internal/daemon/server.go`, `internal/daemon/uistate.go`, `internal/daemon/uistate_test.go`

**Depends on:** Task 9, Task 10

- [x] Add `snapfeed` with `start(block, window)` and `stop(block)`. It runs a `follower` per sidecar block. Its `send` writes `EventSessionSnapshot` data through `writer.Write(snap.FileName(window), "sidecar", data)`, and `stop` calls `writer.Remove`.
- [x] Remove `handleSession`, the `EventSessionHidden` send in `follow.go`, `client.follower` in `server.go`, and `uiState.folded`/`setFolded` and `Folded` in `uistate.go`, with their tests in `follow_test.go` and `uistate_test.go`.
- [x] Have the model call `writer.SetLink(connected)` on connect and disconnect (`follow`, `fail`, `disconnected` in `model.go`). At start, write `paths.SnapBin()` with `os.Executable()`.
- [x] In `daemon.go`, create the writer (`snap.New(p.Snap(), time.Now)`), start `writer.Run`, and set `sidecars.feed` to the snapfeed.
- [x] Add `TestSnapFixtures` (with an `-update` flag). It builds envelopes from fixed `sessiontab.Snapshot` values (stub agent `claude-1` working on branch `main` in repo `/tmp/demo`, two agents, none, long title and branch), with fixed seq and heartbeat, into repo-root `testdata/snap/*.json`. Without `-update` it compares byte for byte. It also writes `names.json` (window id to file name pairs).
- [x] Tests:
  - Using `rextest` plus `testenv.Isolate`, a feed started for a fake sidecar block writes `<state>/snap/<window>.json` with the agent's block in `data.members` and `data.selected` within 1 s.
  - A Rex disconnect writes `rex_link:false`.
  - Stopping removes the files.
- [x] run tests - must pass (`go test -race ./internal/daemon/...`)

### Task 12: Prune the wire protocol

**Files:**
- Modify: `internal/wire/wire.go`, `internal/wire/wire_test.go`

**Depends on:** Task 5, Task 6, Task 11

- [x] Grep each name first, then delete the methods, events and types no caller uses any more: `MethodStrip*`, `StripToggle`, `MethodPondAutoShow`, `MethodPlugin*`, `MethodSettingsOpen`, `MethodLeaf*`, `MethodViewOpen`, `ViewOpen`, `FloatOver`, `MethodDashboardOpen`, `MethodDashboardFollow`, `MethodSessionFollow`/`Pin`/`Fold`, `SessionFollowed`, `SessionPin`, `SessionFold`, `EventSessionHidden`, `SessionHidden`, `EventFolds`, `Folds`. Keep `MethodDashboardJump`, `DashboardJump`, `EventSessionSnapshot`, `MethodSidecarToggle` and `MethodSidecarAutoShow`.
- [x] Delete the matching cases in `wire_test.go`.
- [x] Test: `golangci-lint run` reports nothing for the whole module.
- [x] run tests - must pass (`go build ./... && go test -race ./...`)

### Task 13: `daemon --ensure`, `focus` and fixed PATH

**Files:**
- Create: `internal/cli/focus.go`, `internal/cli/focus_test.go`
- Modify: `internal/cli/daemon.go`, `internal/cli/daemon_test.go`, `internal/cli/cli.go`, `internal/daemon/daemon.go` (only `Path`), `internal/daemon/daemon_test.go`

**Depends on:** Task 5, Task 11

- [x] Add `--ensure`: when the socket answers a `status` call within 300 ms, exit 0. Otherwise call `startDaemon` with a 6 s limit. Exit 1 with a message on failure. Update the usage text.
- [x] Add `focus --agent <block>`, which calls `wire.MethodDashboardJump{Block: agent}` and prints the daemon's error on stderr with exit 1. Register it in `commands()`.
- [x] Make `daemon.Path` return the path unchanged when `RAPTORPACK_FIXED_PATH=1`.
- [x] Tests:
  - `--ensure` with no daemon calls `runDaemonProgram` once (overridden in the test, as `update_test.go` does); with a fake server answering `status` it returns 0 without calling it.
  - `focus` without `--agent` exits 2.
  - `focus` against a fake server sends the jump with the agent's block.
  - `Path` with `RAPTORPACK_FIXED_PATH=1` leaves PATH unchanged.
- [x] run tests - must pass (`go test -race ./internal/cli/... ./internal/daemon/...`)

### Task 14: Throwaway Rex Server harness and minimal runner

**Files:**
- Create: `tools/testlib.sh`, `tools/test-server.sh`
- Modify: `Makefile`

**Depends on:** Task 6

- [x] `testlib.sh`, adapted from v3's `test-server.sh`, sourced by every test script:
  - Temp `$N` (`mktemp -d /tmp/r.XXXX`), with `HOME=$N/h` and `ZDOTDIR`. Unset the agent variables, `XDG_*`, `REX_SESSION`, `REX_BLOCK`, `BASH_ENV`, `ENV` and `GIT_*`.
  - Export `RAPTORPACK_HOME=$N/rp`, `RAPTORPACK_FIXED_PATH=1` and `REX_SERVER=unix://$N/rex.sock`.
  - Make `$HOME/.config/rex/extensions` a link to `$ROOT/lua`, and write a test `init.lua` that requires `extensions.raptorpack.config` when it exists.
  - Fixed PATH: `$N/bin`, the rex dir, `/usr/bin:/bin:/usr/sbin:/sbin`.
  - Helpers: `start_server` (refuses to run unless `rex server status --json` shows `$PID` and our endpoint, and `rex config check` shows the test `init.lua`), `rx`, `new_session`, `wait_capture`, `blocks_of`, `wait_blocks`, `click` (the `block.event` mouse payload from v3), `check`, the summary, `cleanup` (trap), `require_rex_1_1` (skip with a message if missing or older), and `now_ms` (`perl -MTime::HiRes`).
- [x] `test-server.sh` (minimal runner): run `smoke_isolated` (HOME and variables), then every `lua/raptorpack/test_*.lua` (none yet is fine) and `assets/rex/test.lua` through `rx do -s $S`.
- [x] Makefile: `check-server: build` runs `sh tools/test-server.sh`. Remove the real-Rex `check-lua` target. Add `-race` to `go test` in `check`.
- [x] Test: a deliberately failing Lua test file in `$N` makes the runner exit non-zero (self-check inside the script).
- [x] run tests - must pass (`make check-server`)

### Task 15: Drop the v2 glue's actions for removed commands

**Files:**
- Modify: `assets/rex/raptorpack.lua`, `assets/rex/test.lua`, `plugins/raptorpack-task-list/README.md`

**Depends on:** Task 5, Task 14

- [x] In `raptorpack.lua`, delete `define_pond` (`strip`), the `settings` and `install-leaf` actions in `define_floats` (with `rex_sidecar_leaf_install`), `define_dashboard` (`dashboard`) and `define_tasks` (`plugin call`, `plugin list`), and their calls in `M.setup`.
- [x] Delete the matching cases in `test.lua` (pond, settings, install-leaf, dashboard, task lists).
- [x] In the task-list plugin README, add at the top that the plugin is disabled in 2.5 (its `raptorpack plugin` commands are removed) and comes back in a later stage.
- [x] Test: `grep -n '"strip"\|"settings"\|"install-leaf"\|"dashboard"\|"plugin"' assets/rex/raptorpack.lua` prints nothing.
- [x] run tests - must pass (`make check-server`)

### Task 16: Lua core modules: format, theme, snap, cli

**Files:**
- Create: `lua/raptorpack/format.lua`, `lua/raptorpack/theme.lua`, `lua/raptorpack/snap.lua`, `lua/raptorpack/cli.lua`, `lua/raptorpack/test_snap.lua`, `lua/raptorpack/test_cli.lua`

**Depends on:** Task 11, Task 14

- [x] `format.lua`: copy from v3 `format.lua` only what stage 1 uses: `colours`, `width`, `fit`, `clip`, `concat`, `pad`, `spread`, `plain`, `section`, `box_state`, `print_row`, `box_min`.
- [x] `theme.lua`: accent and clock colours per kind (claude, codex, pi, opencode, agy, cursor), with claude as the fallback, copied from v3 `agents/init.lua`.
- [x] `snap.lua`, all pure functions with I/O through `io.open`:
  - `SCHEMA = 1`, `dir(getenv)`, `file_name(window)` matching Go, `read_seq(path)` returning seq and heartbeat or nil, `load(path)` returning the envelope or an error.
  - `monitor.new()`. `monitor:poll(seq, hb)` returns `changed`, `stale` (25 polls without a heartbeat change, also when the file is missing) and `want_ensure` (backoff 1, 2, 5, 30 s counted in polls).
  - `banner(env, stale)` returns, in this order: `"RaptorPack updated: restart the plugin"`, `"reconnecting…"`, `"Rex link down: run raptorpack doctor"`, or nil.
- [x] `cli.lua`: `bin(getenv, snapdir)`, `start(argv)` (`rex.exec.start` with `detach = true`, `cwd = "/"`, no wait) and `run(argv)` (`rex.exec.start`, `h:wait(10)`, returns `ok` or the error text: stderr, else `exit N`).
- [x] Tests:
  - `test_snap.lua`: seq change detection, the 25-poll stale threshold, the backoff sequence 1/2/5/30 then 30, banner priority, unknown schema, a missing file, `file_name` against repo-root `testdata/snap/names.json`.
  - `test_cli.lua`: `bin` order (env, `snap/bin`, login path), argv shape `{bin, "focus", "--agent", a}` with a fake `rex.exec.start`, `start` passing `detach = true`, and error-text mapping.
- [x] run tests - must pass (`make check-server`)

### Task 17: Lua drawing: view, Session box, tabs and settings shell

**Files:**
- Create: `lua/raptorpack/view.lua`, `lua/raptorpack/box_main.lua`, `lua/raptorpack/tabs.lua`, `lua/raptorpack/settings_page.lua`, `lua/raptorpack/test_view.lua`, `testdata/snap/*.w40.txt`, `testdata/snap/*.w24.txt` (goldens)

**Depends on:** Task 16

- [x] `view.lua`:
  - `M.clock` returns `tonumber(os.getenv("RAPTORPACK_TEST_CLOCK"))` when set, else `os.time()`.
  - `header(data, cols, no_gear)` is v3's clock row: the place is the base name of `data.repo` or `data.worktree`, else `data.tab`, then the clock and the gear `⚙`.
  - `rows(env, cols, folded, banner, toast)` returns rows. A banner row (red or yellow) goes under the header. "No agents in this tab" shows when there are no members. Otherwise it draws a collapsible `SESSION` section (`format.section` and `box_state("session", folded)`) holding `box_main.main(member, data)`.
- [x] `box_main.lua`: the name row (`● name`, accent from `theme`, `state` text in v3's words: needs you, working, idle, ?), the model, the title, and `⎇ branch`. Rows get `row.agent = block` so a click can find the agent.
- [x] `tabs.lua`: `list()` returns `{ {id = "session", label = "Session"} }`, plus `bar`, `hit` and `index` copied from v3. `settings_page.lua`: `rows(page, cols)` with a title and one "Settings arrive in a later update" row, and `item_at()` returning nil.
- [x] `test_view.lua`: for each `testdata/snap/*.json` it renders at 40 and 24 columns with `RAPTORPACK_TEST_CLOCK` fixed and compares plain text with the golden. `UPDATE=1` rewrites the goldens. It also checks each banner on top, a folded SESSION, the place from `repo`, then `worktree`, then `tab`, and that no row is wider than `cols` (`rex.text.width`).
- [x] Test: the goldens show the stub agent's name, state and branch (`claude-1`, `working`, `⎇ main`).
- [x] run tests - must pass (`make check-server`)

### Task 18: Lua sidecar block

**Files:**
- Create: `lua/raptorpack/sidecar.lua`, `lua/raptorpack/test_sidecar.lua`

**Depends on:** Task 17

- [x] `sidecar.lua`, as a block type `dev.raptorpack.sidecar` with `draw`, `close`, `keys` (`,`, `escape`, `tab`), `on.mouse` and `methods.state`:
  - On first draw it locates its window in a task (read-only `session.view`), again every 5 s while no snapshot file exists, and starts `self:every(0.2, poll)`.
  - `poll` reads the seq file, decodes on change and redraws. When the monitor asks, it runs `cli.run({bin, "daemon", "--ensure"})` in `self:after(0)`.
  - A gear click toggles the page. A section heading click folds it (`self.state.folded`). A click on a row with `row.agent` runs `focus --agent row.agent`. An error shows a toast row for 4 s.
  - Write `self.state.drawn_seq` after each draw. `methods.state` returns `{window, seq, banner, drawn_seq}`.
- [x] `test_sidecar.lua` uses v3's fake-rex pattern with a temp snap dir through `RAPTORPACK_HOME`:
  - A changed seq redraws within one poll, and an unchanged seq does not decode (count `load` calls).
  - 25 polls without a heartbeat change show "reconnecting…" and run ensure at 1, 2, 5 and 30 s.
  - Schema 2 shows the restart banner. `rex_link:false` shows the doctor banner.
  - The gear opens and closes the page, and a heading click folds.
  - An agent-row click calls `rex.exec.start` with the focus argv, and a failing stub shows the toast.
- [x] run tests - must pass (`make check-server`)

### Task 19: Lua init, config, daemon start at load and lint

**Files:**
- Create: `lua/raptorpack/init.lua`, `lua/raptorpack/config.lua`, `lua/raptorpack/test_init.lua`, `lua/.luacheckrc`, `.stylua.toml`
- Modify: `Makefile`, `tools/test-server.sh`

**Depends on:** Task 18

- [x] `config.lua`: if `rex.plugin` is missing, log "needs Rex Server 1.1 or newer" and return. Otherwise `rex.plugin{ name = "raptorpack", module = "extensions.raptorpack" }`.
- [x] `init.lua`: `require("extensions.raptorpack.sidecar")`, then `cli.run({"daemon", "--ensure"})` once in `rex.after(0)`, then `rex.log("raptorpack: loaded")`. A start error is logged, not raised. Not a detached start: a block plugin can't run a detached command, and the daemon outlives `--ensure` in its own session.
- [x] `test_init.lua` (fake rex): loading `init.lua` registers `dev.raptorpack.sidecar` and calls `rex.exec.start` exactly once with `{bin, "daemon", "--ensure"}` and no `detach`; a failing start still logs `raptorpack: loaded`.
- [x] Add `.stylua.toml` (tabs, column 120, as v3) and `lua/.luacheckrc` (globals `rex`, std `lua54`; check Rex's version), so `stylua --check lua` and `luacheck lua` are clean.
- [x] Makefile: `check-lua-lint` (stylua and luacheck, each skipped with a message if missing), added to `check`.
- [x] `test-server.sh`: add `smoke_plugin_loaded` (the server log has `raptorpack: loaded`) and `smoke_load_ensures`: with a stub `$N/bin/raptorpack` that logs its argv to `$N/cli.log`, a fresh server start logs `daemon --ensure` exactly once before any sidecar exists.
- [x] run tests - must pass (`make check-lua-lint && make check-server`)

### Task 20: Fed-snapshot smoke and timing check

**Files:**
- Modify: `tools/test-server.sh`, `tools/testlib.sh`

**Depends on:** Task 19

- [x] Fed smoke, with no daemon. The stub `$N/bin/raptorpack` logs its argv to `$N/cli.log` and exits 0 (or 1 when `$N/cli.fail` exists). Export `RAPTORPACK_TEST_CLOCK` to the golden's value before the server starts. Open a `dev.raptorpack.sidecar` split. Write `testdata/snap/one_agent.json` (with a fresh heartbeat) into `$RAPTORPACK_HOME/state/snap/<window>.json` plus `.seq`.
- [x] Assert: the capture equals the `one_agent.w40.txt` lines; schema 2 shows the restart banner; a frozen heartbeat shows "reconnecting…" and `cli.log` gets `daemon --ensure`; `rex_link:false` shows the doctor banner; clicking the agent row logs `focus --agent <b>`; with `cli.fail` a toast row appears.
- [x] Timing check: write seq N+1 at `t0`, poll `rex block call ... state` until `drawn_seq == N+1`, and fail if `now_ms - t0 >= 400`. Take the worst of 5 runs.
- [x] run tests - must pass (`make check-server`)

### Task 21: End-to-end run with a real daemon and stub agents

**Files:**
- Create: `tools/test-e2e.sh`
- Modify: `Makefile`

**Depends on:** Task 13, Task 15, Task 20

- [x] Before sourcing `testlib.sh` (which narrows PATH, so `go` is gone), copy `$ROOT/bin/raptorpack` (built by `check-e2e: build`) to `$N/bin/raptorpack`. Copy v3's stub `claude`/`codex` scripts into `$N/bin` (idle OSC 7501, then `exec -a claude sleep`). Do not export `RAPTORPACK_BIN` or `RAPTORPACK_TEST_CLOCK`, so `snap/bin` and PATH are what get exercised.
- [x] Guard `no_real_agents`, run before and after each smoke:
  - `command -v claude codex pi opencode agy cursor-agent gemini` resolves only under `$N/bin` or to nothing.
  - No process in the session of the test server or the daemon (`ps -axo pid,ppid,comm` walked from `$PID`) has an agent `comm` outside `$N/bin`.
  - The daemon's env, read through `ps -E`, has `HOME=$N/h`.
  - Any breach fails the run at once.
- [x] `smoke_e2e_sidecar`. Start no daemon by hand.
  - After the server starts, the daemon socket shows up under `$RAPTORPACK_HOME/state` within 6 s, with no tab open: plugin load ran `daemon --ensure`.
  - Open a tab running stub `claude` (`rx run --shell=none --focus=false`). Assert exactly 1 `dev.raptorpack.sidecar` block (`wait_blocks`), and that `snap/<window>.json` has `rex_link:true` with the stub's block as `data.selected`.
  - Assert the capture shows `claude` and a state. Focus the sidecar block, assert it is `focused_block`, click the agent row, and assert `focused_block` becomes the stub's block.
- [x] `smoke_e2e_reconnect`: `raptorpack daemon stop`, then the capture shows "reconnecting…" within 6 s. Then a new daemon is back through `--ensure` within 10 s and the banner clears.
- [x] Makefile: `check-e2e: build` runs `sh tools/test-e2e.sh`. `check-flaky` runs `check-server` and `check-e2e` twice and fails on any failure. `check-isolated` also runs `check-server` and `check-e2e` with its isolated env (HOME=/var/root, `REX_SERVER=unix:///nonexistent/rex.sock`; the scripts set their own).
- [x] run tests - must pass (`make check-e2e && make check-flaky`)

### Task 22: Verify acceptance criteria

**Files:** none (read and run only)

**Depends on:** Task 7, Task 8, Task 12, Task 21

- [x] `make check` is green: go vet (with `-tags live` and `-tags pictures ./internal/plugins/...`), golangci-lint (`unused` clean), `go test -race ./...`, Lua lint, the plugins `test.sh` and node hooks.
- [x] `make check-isolated` is green, and `make check-flaky` is green: two clean runs of server and e2e.
- [x] `grep -rn 'internal/pane\|internal/view"\|plugins/pond\|"pane", "session"\|com.superlogical.terminal.shell' internal cmd` shows no sidecar or pane use. `raptorpack help` lists `daemon` (with `--ensure` in its usage), `focus` and `hub`, and no `pane`, `plugin`, `strip`, `settings` or `dashboard`.
- [x] The timing check is under 400 ms in both runs. The goldens in `testdata/snap/*.w40.txt` match both the Lua unit draw (Task 17) and the live capture of a fed snapshot in `check-server` (Task 20). The snapshot files are `0600` in a `0700` dir.
- [x] Confirm with `git status` in both repos that the run left the real `~/.local/state/raptorpack`, `~/.config/rex`, the real Rex server (no new sessions in `rex list` on the user's server) and the v3 repo untouched.

### Task 23: Update documentation

**Files:**
- Modify: `docs/raptorpack/design.md`, `docs/raptorpack/developing.md`, `docs/raptorpack/plugins.md`, `docs/raptorpack/tasks.md`, `CHANGELOG.md`, `README.md`

**Depends on:** Task 22

- [x] `design.md`: describe the hybrid. The daemon is the only side that talks to Rex, and plugin load starts it with `daemon --ensure`. Cover the snapshot data path (`snap/<window>.json` and `.seq`, the envelope fields, `Schema = 1`, temp+rename, the heartbeat every 1 s), Lua's 200 ms poll, the three banners and their order, ensure backoff 1/2/5/30 s, and that mutations go through `raptorpack <verb>` (today `focus --agent <block>`).
- [x] `developing.md`: repo layout (`cmd/`, `internal/`, `internal/snap`, `lua/raptorpack/`, `testdata/snap/`, `tools/test-*.sh`). List every make target and what it isolates. Explain how to regenerate fixtures (`-update`, `UPDATE=1`), `RAPTORPACK_FIXED_PATH` and `RAPTORPACK_TEST_CLOCK`, and that Rex Server 1.1, stylua and luacheck are needed or skipped.
- [x] `plugins.md` and `tasks.md`: a note at the top that the plugin runtime and its commands are removed in 2.5 and return in a later stage.
- [x] `CHANGELOG.md`: add a 2.5.0 (unreleased) stage 1 entry: Go panes, plugin runtime, strips, viewer floats and the Go Dashboard removed (Dashboard returns in stage 5; Hub answers via `hub read`); Lua sidecar shell with the Session box; `daemon --ensure` at plugin load; `focus`; requires Rex Server 1.1. Note that `internal/plugin`, `plugins/{changes,tasks}` and `ui/box.go` stay as libraries until stage 2, and the task-list plugin is disabled.
- [x] `README.md`: one short note that 2.5 is in progress on this branch, with a pointer to `design.md`.
- [x] Test: Markdown links resolve (`grep -o '](\([^)]*\))'` paths exist).
