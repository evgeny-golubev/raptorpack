# Crab pond as a pane plugin

Base commit: cbce83e (review diffs are `git diff cbce83e...HEAD`, never `main...HEAD`)

## Overview
- Bring rex-crab-pond into raptorpack as a built-in plugin, `pond`, that keeps today's look and place: a strip along the bottom of each tab with an agent, showing every agent, subagent, background job and program in the tab as animated pixel crabs.
- Plugins get a second place: `place = "pane"` in plugin.toml opens the plugin in its own strip pane per tab, run and owned by the daemon, next to the existing `place = "tab"` (sidecar tab, the default).
- Plugins get what the pond needs and others can use (documented, as the user asked): colours per span (`fg`, `bg`), a `"tab"` need with a `tab` message (all agents, subagents and panes of the plugin's tab), and a `focus` message to focus a pane.
- Off by default, like Changes. Turned on by setup, settings or `raptorpack plugin enable pond`. Auto-show is a pond setting, default on; `setup --import` takes the 1.x value (this user's is off).
- The Lua rex-crab-pond becomes a stub (`init.lua` and `pond.lua`) that says how to move. Setup switches its `require` line off and prints the command that stops its watcher, as it does for the other 1.x watchers, and the daemon never opens a strip in a tab that has a crab pane it doesn't own, so there are never two ponds.

## Context
- Plugin host: `internal/plugin/{manifest,protocol,host,rows}.go`. Built-ins: `internal/plugins/changes`, `internal/plugins/tasks`, run as `raptorpack plugin-run <name>` (`internal/cli/plugin.go` `builtInPrograms`; `internal/cli/plugin_test.go` requires a program for every `plugin.BuiltIn` entry).
- Daemon: `plugins.go` runs plugin hosts per sidecar (`handlePlugin` needs the sidecar's `session_follow` follower); `sidecar.go` opens/closes sidecar splits (owned panes in `ui.json`, `findLost`, `look`, `resize`, `sidecarNeighbour`); `open.go` `opener.open`/`resize` hard-code horizontal splits; `follow.go` `helperPane` skips `Crabs`, `Sidecar: …`, `Hub: …`, `Agent Dashboard` (rex-resume skips the same labels); `model.go` owns process data in one goroutine; session snapshots (model, effort, subagents) come from sidecar followers today.
- Rex: `internal/rex/types.go` `Process` has no exit code; no `ports` method or `terminal.ports_changed` event yet; fake server `internal/rex/rextest/server.go`.
- UI: `ui.Style` (`internal/ui/text.go`) has no background; `paint()` in `internal/pane/pane.go` writes all escape codes; `plugin.RowOf`/`styleNames` turn ui colours into style names.
- Settings: `internal/config/config.go` has a top-level `plugins = [...]` list (so pond settings go in their own `[pond]` table); sidecar auto-show is `MethodSidecarAutoShow` / `settings.setAutoShow` in `daemon.go`; CLI `internal/cli/sidecar.go` (`runSidecar`, `tabFlags`) is the model for `strip`.
- Setup: `internal/setup/pluginitem.go` (plugin items), `items.go`, `switch.go` (comments out 1.x lines, stops 1.x watchers; tests in `switch_test.go`, `stubs_test.go`), `import.go`, `doctor.go`, `record.go`.
- Claude background tasks and Monitors are already parsed in `internal/transcript/claude_tools.go`; reuse it.
- 1.x pond (port from it, read only): `/Users/evgeny.golubev/Sites/utils/raptorpack/rex-crab-pond/{pond.lua, sprites.lua, glyphs.lua, watcher.lua, settings.lua, init.lua, test.lua, README.md}`.
- What the 1.x pond reads, and who supplies it in 2.0:

| 1.x source | 2.0 |
| --- | --- |
| `session.view`: the tab's panes, focused pane, active tab | daemon model, in `tab` and `visible` |
| pane `process` (foreground, ancestors, cwd), Hub pane process | daemon, in `tab.panes[]` (`program`, `pid`, `started`, `cwd`) |
| pane `program_status` (shell exit code, agent state) | daemon, `tab.panes[].exit`, agent `state` (Task 3 adds the exit code) |
| pane `ports`, `terminal.ports_changed` | daemon via `internal/rex` (Task 3), `tab.panes[].port` |
| adapter session: name, model, effort, started, subagents | daemon, read for every agent in the tab without needing a sidecar (Task 5) |
| `ps -axo pid,ppid,etime,comm` (jobs under an agent) | the plugin, after each `tab` change and every 3 s while visible, never while hidden |
| Claude transcript Monitors / background tasks | the plugin, with `internal/transcript` on `tab.agents[].transcript` |
| pane size | `resize` (exists) |

## Approach
- **Colours:** `Span` gets `fg` and `bg`, each `#rrggbb`; invalid ones are ignored; they win over `style` colours. `ui.Style` gets a background; `paint()` draws 24-bit fg/bg; `RowOf` maps hex colours to `Fg`/`Bg` and `Row.UI` back. Unknown fields were already ignored, so `protocol` stays `1`.
- **Manifest:** `place = "tab" | "pane"` (default `tab`); `needs` may hold `"tab"`.
- **`tab` message** (app → plugin, only with `"tab"` in needs), a state message like `context`: kept, sent at start, after a restart and on show; held while hidden: `{"type":"tab","agents":[{block,agent,name,model,effort,state,started,pid,transcript,cwd,focused,subagents:[{type,description,started}]}],"panes":[{block,label,program,pid,started,cwd,exit,port,focused}]}`. At most every 250 ms. Leaves out the strip, sidecars, Dashboard and helper panes. Sidecar-tab plugins with the need get it too.
- **`focus` message** (plugin → app): `{"type":"focus","block":"…"}` focuses that pane if it is in the plugin's tab.
- **Strip:** one per tab per pane plugin, labelled `Crabs` for the pond (so `helperPane` and rex-resume skip it), owned in `ui.json`; a `Crabs` pane we don't own is a 1.x pond, and that tab gets no strip. Opens when the plugin is on, auto-show is on and the tab gets its first agent; closes after the last agent. Closed by the user → stays closed until the tab has no agent. `strip toggle` opens/closes it in the focused tab (with no agent too; it then closes with the last agent only if opened in an agent's tab). Full-width vertical split at the bottom of the tab, ~9% of its height, min 3 rows, sized again after Rex re-balances. Leftovers adopted after a daemon restart. Never an agent pane, program crab, sidecar neighbour; no strip in the Dashboard tab.
- **Strip host:** one plugin host per open strip, owned by `strips`, independent of sidecars; `visible` follows the active tab; the strip pane attaches over its own wire methods (rows, key, click, resize, reconnect).
- **Animation:** ~4 frames a second only while visible and something moves; still frames and hidden strips send nothing.
- **Settings:** `[pond] auto_show = true` in config.toml; settings row; `raptorpack strip toggle [pond]` and `raptorpack strip auto-show on|off`; palette actions `raptorpack: Toggle Crabs Pane` (`raptorpack_pond_toggle`) and `raptorpack: Crabs Pane Auto-Show` (`raptorpack_pond_auto_show`). No 1.x action names.
- **Setup:** item `plugin-pond`, off by default. Turning it on also comments out `require("extensions.rex-crab-pond")` with the `-- raptorpack:off` mark through recorded file changes (so uninstall restores it) and stops the 1.x crab watcher like the other 1.x watchers. `setup --import` reads the 1.x `rex-crab-pond/settings.json` `auto_show`. `plugin enable pond` hints at setup while the Lua line is active. `doctor` lists it.
- YAGNI: no other pane plugins, no new pond features, no per-tab settings.

## Testing
- Go unit tests; screen snapshots for the pond (cases ported from `rex-crab-pond/test.lua`) and the plugin pane; daemon strip tests on `rextest`; setup tests in a temp home incl. uninstall byte for byte and a second run; `assets/rex/test.lua` for the palette actions.
- Command: `make check`. Also `go test -race -count=1 ./internal/daemon/ ./internal/plugin/ ./internal/plugins/pond/`.
- Live check in the isolated test Rex, by the orchestrator, before done: strip opens/closes, sits under a sidecar, click focuses a pane, daemon and plugin CPU with the pond visible and hidden.

## Tasks

### Task 1: Span colours

**Files:**
- Modify: `internal/plugin/rows.go`
- Modify: `internal/plugin/protocol_test.go`
- Modify: `internal/ui/text.go`
- Modify: `internal/pane/pane.go`
- Modify: `internal/pane/pane_test.go`

**Depends on:** none

- [x] `Span.Fg`/`Bg` (`#rrggbb`, else ignored, win over style colours); `ui.Style` background; `RowOf` and `Row.UI` carry them
- [x] `paint()` writes 24-bit foreground and background
- [x] write tests: JSON, invalid values, with style, RowOf round trip, painted escape codes
- [x] run tests - must pass

### Task 2: Manifest place and tab need

**Files:**
- Modify: `internal/plugin/manifest.go`
- Modify: `internal/plugin/manifest_test.go`

**Depends on:** none

- [x] `place` (`tab` default, `pane`; error on others); `"tab"` allowed in `needs` (no `pond` built-in entry yet: Task 14 adds it)
- [x] write tests
- [x] run tests - must pass

### Task 3: Rex exit codes and ports

**Files:**
- Modify: `internal/rex/types.go`
- Modify: `internal/rex/types_test.go` (create if missing)
- Modify: `internal/rex/rextest/server.go`
- Modify: `internal/daemon/model.go`
- Modify: `internal/daemon/model_test.go`

**Depends on:** none

- [x] the shell's last exit code from `program_status`/process, the terminal `ports` method and the `terminal.ports_changed` event in `internal/rex`, with `rextest` support
- [x] the model keeps each pane's exit code, listening port (asked once per program change and on `ports_changed`) and process start/cwd
- [x] write tests
- [x] run tests - must pass

### Task 4: tab and focus messages in the host

**Files:**
- Modify: `internal/plugin/protocol.go`
- Modify: `internal/plugin/protocol_test.go`
- Modify: `internal/plugin/host.go`
- Modify: `internal/plugin/host_test.go`

**Depends on:** Task 1, Task 2

- [x] protocol types `Tab` and `Focus` as in Approach
- [x] `Tab` is a state message (kept, replaced, sent after restart and on show, held while hidden), only for plugins with the need, at most every 250 ms; `focus` goes to a callback
- [x] write tests: encode/decode, replay after restart, hidden then shown, throttling, no need → nothing sent
- [x] run tests - must pass

### Task 5: Tab data in the daemon

**Files:**
- Create: `internal/daemon/tabinfo.go`
- Create: `internal/daemon/tabinfo_test.go`
- Modify: `internal/daemon/plugins.go`
- Modify: `internal/daemon/follow.go`

**Depends on:** Task 3, Task 4

- [x] build a tab's `Tab` from the model and agent sessions, safe across goroutines and without an open sidecar (agents with name, model, effort, state, started, pid, transcript, cwd, running subagents; panes with program, pid, started, cwd, exit, port); leave out strips, sidecars, Dashboard, helper panes
- [x] sidecar-tab plugins with the need get `tab`; their `focus` focuses a pane in their tab
- [x] write tests with a fake model and `rextest`
- [x] run tests - must pass

### Task 6: Pond config and strip commands

**Files:**
- Modify: `internal/config/config.go`
- Modify: `internal/config/config_test.go`
- Modify: `internal/config/edit.go`
- Modify: `internal/wire/wire.go`
- Create: `internal/cli/strip.go`
- Create: `internal/cli/strip_test.go`
- Modify: `internal/cli/cli.go`

**Depends on:** none

- [x] `[pond] auto_show` (default true) in config, read and written without touching `plugins = [...]`
- [x] wire methods and params for strip toggle and pond auto-show
- [x] `raptorpack strip toggle [pond]` (tab flags like `sidecar toggle`) and `raptorpack strip auto-show on|off`
- [x] write tests (config round trip with `plugins` and `[pond]`, CLI against a fake daemon)
- [x] run tests - must pass

### Task 7: Strip lifecycle

**Files:**
- Create: `internal/daemon/strips.go`
- Create: `internal/daemon/strips_test.go`
- Modify: `internal/daemon/open.go`
- Modify: `internal/daemon/open_test.go`
- Modify: `internal/daemon/uistate.go`
- Modify: `internal/daemon/daemon.go`
- Modify: `internal/daemon/sidecar.go` (only if `look` needs to skip strips)

**Depends on:** Task 3, Task 6

- [x] `opener` takes a split direction for open and resize
- [x] `strips`: open/close/resize/adopt as in Approach (auto-show, first/last agent, user-closed, toggle, ~9% min 3 rows, re-size after re-balance, `Crabs` label, `ui.json` ownership, unowned `Crabs` pane → no strip, no Dashboard tab); daemon serves the toggle and auto-show methods
- [x] write tests on `rextest` for each point, plus a sidecar and a strip in one tab
- [x] run tests - must pass

### Task 8: Strip hosts

**Files:**
- Create: `internal/daemon/striphost.go`
- Create: `internal/daemon/striphost_test.go`
- Modify: `internal/daemon/strips.go`
- Modify: `internal/daemon/plugins.go`
- Modify: `internal/wire/wire.go`

**Depends on:** Task 5, Task 7

- [x] one host per open strip, started and ended with it; `visible` follows the active tab; `tab` from Task 5; `focus` focuses through `internal/rex`
- [x] wire methods for the strip pane: attach, rows, key, click, resize; sidecar plugin tabs skip `place = "pane"` plugins
- [x] write tests: host lifetime, visibility, focus within the tab only, crash restart, pane attach/reconnect
- [x] run tests - must pass

### Task 9: Plugin pane

**Files:**
- Create: `internal/pane/plugin.go`
- Create: `internal/pane/plugin_test.go`
- Modify: `internal/cli/pane.go`
- Modify: `internal/cli/pane_test.go`

**Depends on:** Task 1, Task 8

- [x] `raptorpack pane plugin <name>`: rows full size, clicks/keys, the plugin's error, reconnecting while the daemon is gone
- [x] write snapshot tests (colours, error, reconnecting, click) and a dispatch test
- [x] run tests - must pass

### Task 10: Pond sprites and canvas

**Files:**
- Create: `internal/plugins/pond/sprites.go`
- Create: `internal/plugins/pond/glyphs.go`
- Create: `internal/plugins/pond/canvas.go`
- Create: `internal/plugins/pond/canvas_test.go`

**Depends on:** Task 1

- [x] port `sprites.lua`, `glyphs.lua` and pond.lua's colours, gradients, canvas, plot, write, row_map, draw_crab and render to rows of spans with `fg`/`bg`
- [x] write tests ported from `test.lua` (octants, squat crabs under 3 rows, gradients, fire)
- [x] run tests - must pass

### Task 11: Pond outfits and kinds

**Files:**
- Create: `internal/plugins/pond/outfits.go`
- Create: `internal/plugins/pond/outfits_test.go`

**Depends on:** Task 10

- [x] port `claude_outfit`, `subagent_outfit`, `codex_outfit`, `agent_outfit`, `program_kind`, `program_accent`, agent colours
- [x] write tests ported from `test.lua`
- [x] run tests - must pass

### Task 12: Pond scene

**Files:**
- Create: `internal/plugins/pond/scene.go`
- Create: `internal/plugins/pond/scene_test.go`

**Depends on:** Task 4, Task 11

- [x] from a `Tab`: main agent (focused, else last main), other agents, subagents, jobs, pane crabs (busy first, labels from program and cwd, `exit N!` fire, port); grouping (`docker ×2`, `waiting ×3`, longest uptime, waiting last), wrapping, `+N`, three text lines; click ids for crabs with a pane
- [x] write tests ported from `test.lua` (group, pane_crab, scene)
- [x] run tests - must pass

### Task 13: Pond background jobs

**Files:**
- Create: `internal/plugins/pond/jobs.go`
- Create: `internal/plugins/pond/jobs_test.go`
- Modify: `internal/transcript/claude_tools.go` (only to expose what the pond needs)

**Depends on:** Task 4

- [x] jobs under an agent pid from `/bin/ps` (injected runner), named by Claude Monitors/background tasks read incrementally through `internal/transcript`
- [x] write tests ported from `test.lua` (task_crabs, monitors)
- [x] run tests - must pass

### Task 14: Pond plugin

**Files:**
- Create: `internal/plugins/pond/plugin.go`
- Create: `internal/plugins/pond/plugin_test.go`
- Modify: `internal/plugin/manifest.go`
- Modify: `internal/cli/plugin.go`
- Modify: `internal/cli/plugin_test.go`

**Depends on:** Task 2, Task 12, Task 13

- [x] loop: `tab`/`resize`/`visible`; jobs after each `tab` change and every 3 s while visible; frames ~4/s only while visible and moving, none when still or hidden; a click on a crab with a pane sends `focus`
- [x] built-in `pond` (`place = "pane"`, `needs = ["tab"]`, title `Crabs`) in `plugin.BuiltIn` and `builtInPrograms`; `plugin enable pond` hints at `raptorpack setup` while the 1.x `require("extensions.rex-crab-pond")` line is active
- [x] write tests (no render while hidden or still, job cadence, focus on click, built-in run, hint)
- [x] run tests - must pass

### Task 15: Pond settings row and palette actions

**Files:**
- Modify: `internal/pane/settings.go`
- Modify: `internal/pane/settings_test.go`
- Modify: `assets/rex/raptorpack.lua`
- Modify: `assets/rex/test.lua`

**Depends on:** Task 6, Task 14

- [x] settings row for the pond's auto-show (shown with the pond on)
- [x] palette actions `raptorpack_pond_toggle` (runs `strip toggle pond`) and `raptorpack_pond_auto_show` (On/Off choice → `strip auto-show`)
- [x] write tests (settings snapshot; Lua: toggle, choice, cancel)
- [x] run tests - must pass

### Task 16: Pond in setup, import and doctor

**Files:**
- Modify: `internal/setup/pluginitem.go`
- Modify: `internal/setup/pluginitem_test.go`
- Modify: `internal/setup/items.go`
- Modify: `internal/setup/switch.go`
- Modify: `internal/setup/switch_test.go`
- Modify: `internal/setup/import.go`
- Modify: `internal/setup/import_test.go`
- Modify: `internal/setup/doctor_test.go`

**Depends on:** Task 6, Task 14

- [x] item `plugin-pond`, off by default; on → also comments out the rex-crab-pond `require` line through recorded changes and stops the 1.x crab watcher; uninstall restores the line; a second run is clean
- [x] `setup --import` takes `auto_show` from the 1.x `rex-crab-pond/settings.json` into `[pond]`; `doctor` lists the pond
- [x] write tests in a temp home (install, uninstall byte for byte, second run, import, doctor, watcher stop via the existing fake)
- [x] run tests - must pass

### Task 17: Verify acceptance criteria

**Depends on:** Task 1–16

- [x] check each Overview point against the code
- [x] run `make check` and the race command
- [x] live check in the isolated test Rex (the orchestrator does this)

### Task 18: Update documentation

**Files:**
- Modify: `docs/raptorpack/plugins.md` (fg/bg, place, `"tab"` need, `tab` and `focus`, pane plugins)
- Modify: `docs/raptorpack/design.md`
- Modify: `README.md` (pond as a plugin, its settings and actions; reverse "rex-crab-pond stays Lua" around lines 111 and 144; rex-resume stays Lua)
- Modify: `CHANGELOG.md` (an Unreleased entry)

**Depends on:** Task 17

- [x] update the four files
- [x] run `make check` - must pass
