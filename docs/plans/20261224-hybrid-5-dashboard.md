# RaptorPack 2.5 Stage 5: Dashboard, Pond and rex-resume

**Base commit:** 0866e33

## Overview

Stages 1 to 4 left a Lua sidecar with every Session box, the Changes, Tasks and Reminders tabs, CHAT, held requests and Hub runs. Stage 1 cut the Go Dashboard (`pane dashboard`, `dashboard`, `dashboard_open`, `dashboard_follow`) and the crab pond strip; rex-resume was never in 2.0. Stage 5 brings all three back on the hybrid's rules: the daemon is the only side that talks to Rex, Lua blocks draw snapshot files and change things only through `raptorpack <verb>`. The single exception, agreed in the overview, is rex-resume typing commands into restored panes. What this stage adds:

- **Dashboard.** Every agent in Rex on one screen, as 2.0 and v3 had it: counts, tabs by session (the most urgent first), the selected tab's agent cards, its CHAT and LAST ACTIVITY. The daemon writes `snap/dashboard.json` (kind `dashboard`) while one of its Dashboards is open. A Lua block `dev.raptorpack.dashboard`, labelled `Agent Dashboard`, draws it; the selection, scope and scroll are local to the block. `raptorpack dashboard [--float|--tab] [--for BLOCK]` opens or focuses it, the default place is the setting `dashboard.open`. Opening it again focuses the open one. Its tab gets no sidecar. Enter goes to an agent with `focus --agent X --dashboard <block>`, which also closes a Dashboard float. The sidecar's CHAT title links to it again.
- **Pond.** v3's crab pond as a Lua block `dev.raptorpack.pond`, labelled `Crabs`, in a strip along the bottom of a tab: the tab's agents and the shown agent's running subagents as crabs, animated in Lua. It draws the tab's window snapshot, so the daemon adds no new file, only a member's `effort`. The daemon opens and closes the strip: `raptorpack pond toggle`, and `pond.auto_show`.
- **rex-resume.** After a restart of Rex Server, agent conversations and allowed programs come back in their panes. The daemon records, while Rex runs, what each pane would need typed (an agent's resume command from its adapter's `ResumeArgv`, an allowed program's command line) in `<state>/resume.json`. RaptorPack's Lua plugin, which Rex loads at its start, types those commands into the restored panes that are still at an idle shell. On and off with `resume.enabled`.
- **Tests prove it** with no human step: Go unit tests, contract fixtures that Lua draws to goldens, fed smokes on a throwaway Rex Server, and e2e with the real daemon and stub agents, including a throwaway Rex Server restart that brings back a stub `claude --resume`.

The design is agreed and isn't reopened here. Not in this stage: setup, the 1.x import (rex-resume's `settings.json`, `pond_auto_show`, `dashboard_open`), wiring `assets/rex/raptorpack.lua` into Rex's `init.lua` (stage 6), Rex's own resume reports (`program_resume_*`, `resume.trust.*` rules, `detect` rules).

## Context

Go side (worktree `/Users/evgeny.golubev/Sites/utils/raptorpack-hybrid`, module `github.com/evgeny-golubev/raptorpack`)

- `internal/dashboard/data.go` kept 2.0's data code: `Snapshot{Agents, RunsRead, RunsCut}`, `Agent` (session, tab, block, agent, hub, name, chat, title, task, state, msg, updated, model, effort, used, folder, runs, order), `NewAgent(pane, records, session)`, `Runs` (last hour), `Sort`, `Counts`, `Spaces`, `Clip`/`ClipMasked` (200 runes, masked before the cut).
- The deleted 2.0 daemon code is in git: `git show 75a16fd^:internal/daemon/dashboard.go` (349 lines: `dashboard_follow` readers, the 3 s reading of `program_status`, adapter sessions and transcripts from where the last reading stopped, the runs cut over the line limit, the read stopping with the last reader), `75a16fd^:internal/daemon/opendash.go` (192: `dashOpener.open`, `place`, `find`, `start` float or tab, `close`, `drop`, records in `ui.json` per Rex instance), their tests (`dashboard_test.go` 600, `opendash_test.go` 464), `75a16fd^:internal/cli/dashboard.go` (42) and the 27 lines of `sidecar.go` (no sidecar in a tab with an `Agent Dashboard` split). `git show 75a16fd --stat` lists them.
- `internal/daemon/jump.go`: `handleJump` serves `wire.MethodDashboardJump` for `raptorpack focus --agent BLOCK` (`internal/cli/focus.go`): brings back a minimized float, focuses the pane, shows its session and tab in each Rex.app.
- `internal/daemon/follow.go`: `dashboardLabel = "Agent Dashboard"` and `helperPane` (~483) already skip `Crabs`, `Agent Dashboard`, `Sidecar: …`. `member` (~131) holds `session *agent.Session` (with `Effort`) and `view`; `(*member).snapshot()` (~817) builds `sessiontab.Member{Block, Agent, Model, State, Title, Used, Name, Asked, Hub}`. `data.agents` has the shown member's subagents only.
- `internal/daemon/snapfeed.go`: one follower and one snapshot file per **sidecar block** (`feeds` keyed by the sidecar's block, `start(block, window)`, `stop(block)`); `sidecarKind = "sidecar"`. `internal/snap`: `Writer.Write(name, kind, data)`, `Schema = 1`, temp+rename, heartbeat each second.
- `internal/daemon/open.go`: `opener.open` opens every split and float (stage 4 added `HOME` beside `RAPTORPACK_HOME`); `sidecars.open` (`sidecar.go` ~491) opens a flavored block with `session.new_split` and `layout.block.flavor`. `uistate.go`: `addPane`, `removePane`, `panes(instance)`, `earlierPanes` (stage 4). `hub.go`'s restored-shell rule closes Hub floats Rex brings back as idle login shells (argv0 starting with `-`).
- `internal/config`: `Config.Dashboard.Open` (`float`|`tab`, default `float`) and `Config.Pond.AutoShow` (default `true`) exist but aren't in `Items` (`items.go`). `settings list|get|set` and `data.settings` come from `Items`. `Item` has kinds `bool` and `int` only; `setSetting` (`internal/cli/settings.go`) refuses strings; `follow.go` (~198) compares items with `slices.Equal`.
- `internal/agent`: every adapter has `ResumeArgv(*Session) []string` (claude `--resume`, codex `resume`, agy, pi, opencode, cursor), `ValidID`. `internal/hub` already resumes partners with them (`hub.go` ~148 `remember`).
- `internal/daemon/fixtures_test.go`: `TestSnapFixtures -update` writes `testdata/snap/*.json` at the golden clock 1798018200; `later` (a `map[string]sessiontab.Snapshot`, written in sorted key order after the others) holds `changes_repo`, `chat_talk`, `hub_runs`. `test_view.lua` draws every `*.json` but `names` against `.w40.txt` and `.w24.txt`; `smoke_box_goldens` wants every `boxes/*.w40.txt` to have a `.w24.txt`. `timing_fed_redraw` is tied to `$SIDE`. `methodUninstall` (`daemon.go` ~127) closes only the sidecars; `ui.json` has `closed_sidecars` only.
- `assets/rex/raptorpack.lua` defines the palette actions (only running the CLI); `assets/rex/test.lua` checks them in `check-server`. Stage 1 removed `define_dashboard` and `define_pond`.

Lua side

- `lua/raptorpack/init.lua` requires `sidecar` (which calls `rex.block_type`) and runs `daemon --ensure` in `rex.after(0, …)`. `snap.lua` reads `.seq`/`.json` and gives the banners; `cli.lua` `run(argv, {timeout})`, `TALK_TIMEOUT` 5; `format.lua`, `theme.lua` (`theme.of(kind)`), `settings_page.lua` (bool rows and stepped numbers only). `test_init.lua` and `test_sidecar.lua` load modules from fixed lists.
- v3 reference (read-only, `/Users/evgeny.golubev/Sites/utils/raptorpack3/raptorpack`): `dashboard.lua` (543: block, keys, clicks, jump, notice), `dashboard_data.lua` (239: `rows`, `sort`, `counts`, `tabs`, `activity`, `shown_run`, `clip`), `dashboard_view.lua` (788: cards, columns, tab list, CHAT, LAST ACTIVITY, `age`, `run_length`), `dashboard_collect.lua` and `dashboard_open.lua` (not ported: Go collects and opens). Tests `test_dashboard*.lua`. `pond.lua` (109: block, 0.25 s ticker that stops when the block isn't drawn), `pond_scene.lua` (701: outfits, `view`, canvas, sprites, `draw`), its sprites and glyphs from `../rex-crab-pond/sprites.lua` (217) and `glyphs.lua` (38), tests `test_pond*.lua`. v3's `config.lua` `raptorpack_toggle_pond`.
- 1.x rex-resume (read-only, `/Users/evgeny.golubev/Sites/utils/rex/rex-resume`): `watcher.lua` saves every session a second after a change, and once after a restart waits until `session.list` is stable for 3 s (at most 20 s), creates sessions Rex didn't bring back, finds each pane again, waits until its shell is ready (`process`), and writes the command (`com.superlogical.terminal` `write`) with a `cd` first when the folder differs. Modes `allow_full`, `allow_name`, `any_full`, the default program list, the safe-character rule for command lines from `ps`, IDs only `[%w_-]`, Hub panes and helper panes skipped. `report.lua` signs reports for Rex's own restart.

Rex Server 1.1 findings that still hold: Lua blocks make only read-only Rex calls in this design; `session.view` answers 409 from a block; Rex calls fail inside `pcall`; Rex refuses `detach = true`. **A waiting Lua task blocks the plugin's key and draw handlers** (design.md, "Stage 2b").

Throwaway checks for this plan (Rex Server 1.1.0-preview.2, own HOME and socket under `/tmp/r.*`, `REX_*` unset, a scratch probe plugin, stopped by its PID and removed):

- **A plugin must offer a block type.** `rex.plugin` without `rex.block_type` fails: "the plugin offers no block creators". So rex-resume lives in RaptorPack's plugin, beside the block types, not as a plugin of its own.
- **The plugin's own task can type into a pane.** From `rex.after(…)` in the plugin's module (not a block): `session.list` works; `com.superlogical.terminal` `process` and `write` answer 409 "stream is not attached to session" until the task calls `session.attach` for that session; after it, `process` gives the pane's foreground and `write` returned `bytes_written` and the text ran in the shell. **So Rex Server 1.1 lets RaptorPack's Lua plugin type into panes; the daemon doesn't have to.** Whether a block's own task may do it wasn't checked (no client drew the block); rex-resume doesn't need it.
- **After a restart of Rex Server** the session and block keep their IDs, the pane comes back as a login shell (real-user prompt: Rex's default shell through login(1)), and the plugin's task, 4 s after load, attached and typed into it by the IDs recorded before the restart.
- `pcall(rex.call, …)` fails with "cannot call the API here: inside pcall"; call Rex directly and check `nil, err`.

## Approach

1. **The daemon stays the only side that changes Rex**, but for rex-resume's typing (Approach 11). Lua blocks draw files and run short `raptorpack` verbs; errors show as the 4 s toast. Go owns the settings. `snap.Schema` stays 1: new fields are additive, the Dashboard is a new `kind`.
2. **Settings.** Four new items in `config.Items`, after the existing ones: "Dashboard opens in" `dashboard.open` (choice `float`|`tab`), "Pond auto-show" `pond.auto_show` (bool), "Resume after a Rex restart" `resume.enabled` (bool, default true) and "Resume programs" `resume.mode` (choice `allow_full`|`allow_name`|`any_full`, default `allow_full`). `pond.auto_show` keeps its default from `config.go` (true), so no import code changes; the tests set it. The program list is 1.x's default list, fixed in Go. Nothing supports a `choice` yet, so this stage adds it:
   - `config.Item` gets `Choices []string`; `Parse` accepts one of them; `setSetting` (`internal/cli/settings.go`) gets a `case string`.
   - `Item` stops being comparable, so `follow.go` (~198) compares the items with `reflect.DeepEqual` instead of `slices.Equal`.
   - `settings_page.lua` draws a choice's value and moves to the next or previous one with Space, Enter, ←→ or a click, through `settings set <key> <value>`.
3. **Dashboard opening (Go).** Bring back 2.0's `dashOpener` (`opendash.go`), `dashboard_open` and `raptorpack dashboard [--float|--tab] [--for BLOCK]`, changed so it opens the Lua block: a split or float with `layout.block.flavor = "dev.raptorpack.dashboard"` and the label `Agent Dashboard`, through the stage 1 opener. As 2.0:
   - a float over the pane's tab at 1.x's size, or a new tab of the pane's session; `--float`/`--tab`, else `dashboard.open`;
   - an open one (in `ui.json` for the running Rex instance) gets the focus wherever it is, its float comes back when minimized, each Rex.app shows it; `--float`/`--tab` don't move it;
   - with `--for` a pane of another tab than the one it started on, it is closed and opened again by that pane. The tab to start on is kept in its `ui.json` record (`start_tab`), and the snapshot carries it (Approach 4), since a block has no arguments;
   - the tab with a Dashboard split gets no sidecar (2.0's lines of `sidecar.go`);
   - after a restart of Rex Server, Rex brings the Dashboard back as a block of our flavor, as it does sidecars, not as a shell. The daemon adopts a Dashboard block it doesn't know (as `findLost` adopts sidecars, `sidecar.go` ~403-427) into `ui.json` with no `start_tab`, so the next `dashboard` focuses it and a `--for` opens it anew;
   - `focus --agent BLOCK [--dashboard DASH]` (one round trip, as `select --sidecar`): after the jump, the daemon closes DASH when it is our Dashboard float; one in a tab stays. `dashboard close --block DASH` closes only our Dashboard (a block can't close itself). `dashboard --sidecar SIDE --for BLOCK` is the one-round-trip form for the sidecar's CHAT link (Approach 5).
   - `uninstall` (`methodUninstall`, `daemon.go`) closes our Dashboards and pond strips with the sidecars, since their Lua would start a new daemon.
4. **Dashboard data (Go).** Bring back 2.0's reading from `75a16fd^:internal/daemon/dashboard.go`, fed by the opener instead of `dashboard_follow`: while at least one of our Dashboards is open, every 3 s, each agent's `program_status`, its adapter session and its transcript from where the last reading stopped; nothing while none is open. Decisions:
   - It writes `snap/dashboard.json` with kind `dashboard` through the shared `snap.Writer`, only when the data changed. One file (at most one Dashboard per Rex instance). When the last Dashboard closes, `writer.Remove("dashboard")` stops its heartbeat.
   - `data` is `dashboard.Snapshot` plus `chats` (by Rex tab ID, `map[string]session.Talk`: the tab's CHAT as `talk.chat` gives it, the newest 30 lines, 300 bytes per post, names cut to 24 columns) and `start_tab`. The 2.0 pane asked `talk_chat` itself; a block can't.
   - Size: the file has no line limit, but a snapshot over 1 MiB drops the runs (`runs_cut`) and then the chats, and the log says so once.
5. **Dashboard drawing (Lua).** A port of v3's `dashboard_data.lua`, `dashboard_view.lua` and `dashboard.lua`, without its collector and opener, split so each file stays under 500 lines:
   - `dashboard_data.lua`: rows from `data.agents` (already sorted by Go), counts, tabs by session (v3 `M.tabs`), the scope (all sessions or the Dashboard's own), LAST ACTIVITY (`activity`);
   - `dashboard_cards.lua`: cards (`card`, `columns`, `side_by_side`, `age`, `run_length`, the gauge); `dashboard_chat.lua`: CHAT and LAST ACTIVITY; `dashboard_view.lua`: the title, the counts row, the tab list and the page that puts them together;
   - `dashboard.lua`: the block. It polls `snap/dashboard.json` every 200 ms through `snap.lua`, with the same three banners, `daemon --ensure` backoff and toast as the sidecar. Those move from `sidecar.lua` (`ensure`, `toast`) into `snap.lua`, so both blocks share them. `methods.state` returns `drawn_seq`, as the sidecar's does, for the timing check;
   - its keys and clicks are 2.0's (design.md "Dashboard": ↑↓/jk tab, ←→/hl agent, Tab CHAT focus and scroll, Enter go, `a` scope, PgUp/PgDn/Space/b/g, wheel; a card click selects, a second goes; a tab row selects; the counts toggle the scope). Enter runs `focus --agent X --dashboard <self.id>`, `q`/Esc `dashboard close --block <self.id>`. A failure shows as the toast; the Dashboard stays;
   - its own session and tab come from `target.resolve` on its block ID, as the sidecar finds its window;
   - **the CHAT title link** (design.md:298, v3 `box_chat.lua` `M.dashboard`): the sidecar's CHAT title gets a `Dashboard` span with the id `dashboard`; a click on it runs `dashboard --sidecar <self.id> --for <selected member's block>`.
6. **Pond data.** The pond draws the window snapshot the sidecar draws (`snap/<window>.json`), so the daemon reads nothing new:
   - `sessiontab.Member` gets `effort` (from the member's adapter session) for the crab's outfit. The shown member's running subagents are in `data.agents` already, running as `box_agents_open.running(a, now)` says (not finished, heard from within 300 s); `transcript.Agent` has no `state`. v3 showed every member's running subagents; here only the shown member's (decided).
   - `snapfeed` keys its feeds by **window**, with the set of reader blocks (sidecar or pond); a feed starts with the first reader of a window and stops with the last. `(*snapfeed).changes` (`diff.go`) finds the feed of the sidecar's window. The follower finds its tab by the window ID, not `f.model.tab(f.block)` (`follow.go` ~168, ~242), so it keeps working when its first reader closes and a pond stays. So a tab with a pond and no sidecar still gets its snapshot, and a tab with both has one follower and one file.
7. **Pond opening (Go).** As 2.0's strip, without the plugin runtime: `internal/daemon/pond.go` opens one `dev.raptorpack.pond` block labelled `Crabs` per tab, a full-width split below the tab with 0.912 of the height above it and at least 3 rows, owned in `ui.json` and adopted after a daemon restart.
   - With `pond.auto_show`, it opens when the tab gets its first agent and closes after the last one; one the user closed stays closed until the tab has no agent (`closed_ponds` in `ui.json`, beside `closed_sidecars`).
   - `raptorpack pond toggle [--session ID] [--block ID]`, as `sidecar toggle` takes them (`$REX_BLOCK` by default), opens or closes it in that tab, never in the Dashboard's tab; a toggled-open strip in a tab without an agent stays until toggled closed.
   - A tab with a `Crabs` pane not in `ui.json` (a 1.x or v3 pond) gets none.
   - Rex restores pond blocks as blocks of our flavor, so the daemon adopts them as it adopts sidecars.
8. **Pond drawing (Lua).** A port of v3's `pond.lua` and `pond_scene.lua`, with the 1.x sprites and glyphs copied into `pond_sprites.lua`, and v3's scene split into `pond_scene.lua` (outfits, `group`, `view`: who is a crab and how it looks) and `pond_draw.lua` (canvas, sprites, `spans`, `scene`, `draw`). The block finds its window with `target.resolve` (retry every 2 s), reads the window's snapshot through `snap.lua` every 200 ms, and animates locally: a 0.25 s ticker that stops when a step had no draw (v3). Members are crabs (the selected one the main crab), the shown member's running subagents small crabs. A click on a crab with a block runs `focus --agent <block>`. No banners: on a stale or unknown snapshot the pond draws an empty pond (decided).
9. **What rex-resume restores, and who knows it.** Decision: the daemon records, Lua types.
   - The daemon already knows each pane's program (Rex `process`), each agent's session through the adapters and `ResumeArgv`, Hub runs and our own blocks. Re-deriving that in Lua (v1's `agents/` adapters) would duplicate the Go adapters and run long reads in the plugin, whose waiting tasks block the sidecar's drawing.
   - The typing must happen right after Rex starts. The daemon outlives Rex but may itself be (re)started by the plugin later, and Rex's restored shells are only reachable through Rex. The plugin is loaded by Rex at its start and, as the check showed, can attach and write. So typing stays in Lua, as the overview agreed, and needs no daemon.
10. **The record (Go, `internal/resume` and `internal/daemon/resume.go`).**
    - `<state>/resume.json`: `{version: 1, instance, saved_at, panes: [{session_id, block_id, window_id, label, cwd, kind, command}]}`, `0600`, temp+rename. `kind` is `agent`, `program` or `shell`; `command` is the exact text to type, without the `cd` and the newline.
    - Agents: `ResumeArgv` of the session the adapter found, each argument checked with `agent.ValidID` or a path, joined with single quotes where needed; Claude too. An agent without a session yet keeps its plain program name (`cursor-agent` for Cursor), as 1.x.
    - Programs: by `resume.mode` and 1.x's default list (nvim, vim, vi, nano, less, man, htop, btop, top, watch, lazygit, tig, k9s, ssh); arguments from `ps -ww -o args=` only in `allow_full` for listed programs and in `any_full`, and only when they hold nothing but `[A-Za-z0-9 -._/:=@,+%~]`, else by name only.
    - Shells: a `shell` entry with no command; Lua types only the `cd` for it when the folder differs.
    - Left out: Hub panes (`agent.IsHub`, the Hub reopens partners), our blocks (sidecar, pond, Dashboard flavors) and `helperPane` labels.
    - The panes come from a new model accessor with each pane's session, window, flavor, label, pid, program and cwd (`infoOf` drops pid and cwd for agent panes today).
    - Written after a look that changed it, at most once a second, only while `resume.enabled` and the Rex link is up, never with an empty session list (a Rex that is going away). When a pane's agent or program ends and the pane is left at a shell, its old entry is kept for 10 s before the shell's replaces it, so programs that end while Rex shuts down are still recorded.
    - `settings_changed` (`sidecar.go` ~144) also wakes the recorder, so `resume.enabled` off removes `resume.json` and `resume.prev.json` at once.
    - When the daemon first sees a new Rex instance, it renames the old `resume.json` (another instance) to `resume.prev.json` before it writes the new one, so a daemon that outlives Rex never overwrites what Lua is about to type.
11. **Typing (Lua, `lua/raptorpack/resume.lua`).** Required by `init.lua`, it runs in the plugin, not in a block:
    - At load, `rex.after(2, …)`, then a chain of `rex.after` steps, never `rex.sleep` or a wait on a process, so the sidecar's keys and drawing aren't held. Every Rex call is direct (no `pcall`), with `nil, err` checked.
    - It waits until `session.list` is the same for 3 s, at most 20 s (1.x).
    - The record: `resume.json` if its `instance` isn't the current one (`server.status`), else `resume.prev.json` if that one's isn't. None, or `<state>/resume.done` already naming the current instance: nothing to do. So a config reload or a plugin restart never types twice. It writes `resume.done` with the current instance before it types.
    - **One session at a time** (multi-session attach wasn't proven): `session.attach` for the session, then for its recorded panes whose block is back (same session and block ID, as the check showed), `process` every 0.5 s for up to 10 s; then the next session. A `claude` entry waits 5 s more before its first check, since Rex may restart Claude itself.
    - A pane gets its text once its foreground is an idle login shell (argv0 starting with `-`, or a shell name, with no child), checked **again just before the write**. The text is `cd '<cwd>' && <command>\r` when the shell's cwd differs from the recorded one, else `<command>\r`; a `shell` entry gets only `cd '<cwd>'\r`, and nothing when the folder is the same. A pane running anything else (Rex restarted it) is left alone; one not at a shell after its wait is left alone. Panes Rex didn't bring back are skipped (1.x's creation of missing sessions isn't ported: Rex brings them back now).
    - It logs one line per typed or skipped pane (`raptorpack: resume …`), never the command's arguments.
    - The plugin finds the state folder as `cli.lua` finds `snap/` (`RAPTORPACK_HOME`, else the default).
12. **Hermetic tests.** The restored shell is a login shell under login(1) with the real HOME; stage 4's `$ZDOTDIR/.zprofile` puts back the test HOME and fixed PATH, so the typed `claude --resume …` runs the stub. `smoke_e2e_hub_path`'s precondition covers that. Resume commands for real agent names are asserted as text in Go and Lua unit tests and never typed into a shell outside the e2e's fixed PATH. The e2e run sets `resume.enabled false` and `pond.auto_show false` before its daemon starts, so the stage 2 to 4 smokes (and `smoke_e2e_hub_restore`'s restart) see no pond and no typing; `smoke_e2e_pond` and `smoke_e2e_resume` turn them on and back off.
13. **Short calls only.** The Dashboard block runs only `focus --dashboard` and `dashboard close`, the pond only `focus`, the sidecar's CHAT link `dashboard --sidecar`: one daemon round trip each, with `cli.TALK_TIMEOUT`. Long work (opening, reading, the record) is the daemon's.
14. **Fixtures shared with Go.**
    - `dashboard.json` (two sessions, three tabs, agents in every state, a Hub run, runs in and outside the hour, a masked msg, chats for one tab, `start_tab`). It isn't a `sessiontab.Snapshot`, so `TestSnapFixtures` writes it in its own step after the ordered loop, and the other fixtures' seqs stay. `test_view.lua` skips fixtures whose `kind` isn't `sidecar`.
    - `pond_members.json` (a window snapshot with three members with effort and the shown one's running subagents), in `later` after `hub_runs` (sorted, so the others' seqs stay); `test_view.lua` draws it like every sidecar fixture, so it has `.w40.txt` and `.w24.txt` goldens.
    - `testdata/resume/record.json` (an agent, a program, a shell, from fake adapters and processes).
    - Lua goldens: the Dashboard's at 80 and 120 columns in `testdata/snap/dashboard/` and the pond scene's at 40 columns in `testdata/snap/pond/`, outside `testdata/snap/boxes/`, whose smoke wants every box at 40 and 24.
    - Fixture tasks run strictly in order: 1 → 9 → 18 → 26.

## Testing

```sh
make check                 # go vet, golangci-lint, go test -race ./..., plugins test.sh, node hooks, check-lua-lint
make check-lua-lint STYLUA=~/.rokit/tool-storage/johnnymorganz/stylua/2.6.0/stylua
go test -race ./internal/config/... ./internal/dashboard/... ./internal/resume/... ./internal/daemon/... ./internal/cli/... ./internal/session/...
go test ./internal/daemon -run TestSnapFixtures -update   # regenerate testdata/snap/*.json and testdata/resume/record.json (review the diff)
UPDATE=1 make check-server # regenerate the Lua goldens (review the diff)
make check-server          # throwaway Rex Server 1.1 (TZ=UTC): Lua tests, goldens, fed smokes, timing
make check-e2e             # throwaway Rex + real daemon + stub agents only
make check-flaky           # check-server and check-e2e twice each
make check-isolated        # check, check-server and check-e2e with an unreadable HOME and a wrong REX_SERVER
```

- Every task tests itself, with no human step:
  - Go unit tests, against v2's fake Rex (`rextest`) where Rex is involved, under `testenv.Isolate`;
  - Lua tests fed with the fixtures the Go builder writes, the golden clock 1798018200 and `TZ=UTC`. `test_init.lua`'s fake `rex` falls back to the real one through `__index`, so it stubs `rex.after` and the Rex calls `resume.lua` makes;
  - fed smokes in `tools/test-server.sh`, including a resume smoke with a fed record and a server restart (no daemon);
  - e2e in `tools/test-e2e.sh` with the stage 3 and 4 stubs only: `smoke_e2e_hub_path || exit 1` first, `no_real_agents` (with `hub_path_fixed`) before and after each smoke, `$N/argv.<agent>` lines counted. A block captured with no client attached is sized first with `rx block call -b <id> resize …`, as the sidecar smokes do.
- Hermetic: never the real `rex` server, HOME, agents, `gh`, Google, Reminders, the Keychain or `claude plugin`. The shell tests keep the fixed PATH, `SHELL=/bin/zsh`, the test HOME's `.zprofile`, and unset every `REX_*` variable. Nothing types into a pane that could run a real agent: every typed command in tests runs a stub from `$N/bin` or a harmless system program (`less` on a test file).
- `make check-server` passes at the end of every task. Parallel tasks never share a file, goldens included. Each task stays under about 500 changed lines (generated files aside) and 10 files.

## Tasks

| Task | Depends on |
| --- | --- |
| 1 Settings: the choice kind and the new items | none |
| 2 Shared banners, ensure and toast in `snap.lua` | none |
| 3 E2E test config: no pond, no resume | 1 |
| 4 Dashboard opener | 1 |
| 5 Dashboard verbs, `focus --dashboard`, uninstall | 4 |
| 6 The Dashboard's tab and restored Dashboards | 5 |
| 7 Dashboard reading | 6 |
| 8 Dashboard chats and the size cut | 7 |
| 9 Dashboard fixture | 1, 8 |
| 10 Lua dashboard data | 9 |
| 11 Lua dashboard cards | 10 |
| 12 Lua dashboard CHAT and LAST ACTIVITY | 10 |
| 13 Lua dashboard page | 11, 12 |
| 14 Lua Dashboard block: drawing and polling | 2, 13 |
| 15 Lua Dashboard block: keys and clicks | 5, 14 |
| 16 The CHAT title's Dashboard link | 2, 5 |
| 17 Window feeds by reader | 1, 6 |
| 18 Member effort and the pond fixture | 9, 17 |
| 19 Pond strips in the daemon | 7, 17 |
| 20 `pond toggle` | 5, 19 |
| 21 Lua pond sprites and scene | none |
| 22 Lua pond drawing | 18, 21 |
| 23 Lua pond block | 2, 14, 22 |
| 24 Resume record package | 1 |
| 25 Resume record in the daemon | 19, 24 |
| 26 Resume fixture | 18, 25 |
| 27 Lua resume typing | 23, 26 |
| 28 Palette actions | 5, 20 |
| 29 Fed smokes: Dashboard | 15 |
| 30 Fed smokes: pond and resume | 23, 27, 29 |
| 31 E2E: Dashboard and pond | 3, 15, 16, 19, 20, 23, 28 |
| 32 E2E: resume after a restart of Rex Server | 27, 31 |
| 33 Verify | 30, 32 |
| 34 Docs | 33 |

Waves: {1, 2, 21} → {3, 4, 24} → 5 → {6, 16} → {7, 17} → {8, 19} → {9, 20, 25} → {10, 18, 28} → {11, 12, 22, 26} → 13 → 14 → {15, 23} → {27, 29} → {30, 31} → 32 → 33 → 34.

Shared files run in order: `internal/daemon/daemon.go` (4, 5, 7, 19, 25), `opendash.go` (4 to 7), `internal/daemon/sidecar.go` (6, 17, 25), `follow.go` (1, 17, 18), `model.go` (17, 25), `uistate.go` (4, 19), `wire.go` (4, 5, 19), `internal/cli/cli.go` (5, 20), `fixtures_test.go` (9, 18, 26), `lua/raptorpack/sidecar.lua` (2, 16), `init.lua` and `test_init.lua` (14, 23, 27), `dashboard.lua` (14, 15), `tools/test-server.sh` (29, 30), `tools/test-e2e.sh` (3, 31, 32).

### Task 1: Settings: the choice kind and the new items

**Files:**
- Modify: `internal/config/config.go`, `internal/config/items.go`, `internal/config/items_test.go`, `internal/cli/settings.go`, `internal/cli/settings_test.go`, `internal/daemon/follow.go`, `internal/session/snapshot_test.go`, `lua/raptorpack/settings_page.lua`, `lua/raptorpack/test_settings_page.lua`, `testdata/snap/boxes/settings_claude_session.w40.txt` and `.w24.txt` (goldens)
- Regenerate: `testdata/snap/*.json` (`data.settings` grows)

**Depends on:** none

The files are over 10 because the fixtures' settings change Go and Lua at once; the lines are few.

- [x] `Config.Resume{Enabled bool, Mode string}` in a `[resume]` table, defaults `true` and `allow_full`; `pond.auto_show` keeps `true`.
- [x] `Item.Choices`, kind `choice`, `Parse` for it; `Items` adds `dashboard.open`, `pond.auto_show`, `resume.enabled`, `resume.mode` after the existing items; `setSetting` takes a string.
- [x] `follow.go`: compare items with `reflect.DeepEqual`.
- [x] `settings_page.lua`: a choice row shows its value; Space, Enter, ←→ and a click run `settings set <key> <next or previous value>`.
- [x] Regenerate the fixtures; only `data.settings` changes; rewrite the two settings goldens; every whole-screen golden stays byte for byte.
- [x] Tests:
  - `Items(Defaults())` has the four new items with kinds, choices and defaults; `TestSnapshotSettings` counts 9;
  - `settings set dashboard.open tab` and `resume.mode any_full` round-trip; `resume.mode bogus` and `dashboard.open side` exit 2; `TestSettingsList` lists the nine items; `TestSetSettingOtherType` keeps refusing a wrong type;
  - an old config without `[resume]` reads with the defaults; `TestImportPond` passes unchanged;
  - the settings page: a choice row's text, `→` on `dashboard.open` runs `settings set dashboard.open tab`, `←` on the first choice wraps to the last; `item_rows_carry_their_item` covers choice rows.
- [x] run tests - must pass (`go test -race ./internal/config/... ./internal/cli/... ./internal/session/... ./internal/daemon/...` and `make check-server`)

### Task 2: Shared banners, ensure and toast in `snap.lua`

**Files:**
- Modify: `lua/raptorpack/snap.lua`, `lua/raptorpack/test_snap.lua`, `lua/raptorpack/sidecar.lua`, `lua/raptorpack/test_sidecar.lua`

**Depends on:** none

- [x] Move `ensure` (the `daemon --ensure` backoff 1, 2, 5, then 30 s) and `toast` (4 s row) from `sidecar.lua` into `snap.lua`, taking the block's `self`; the sidecar calls them there. No behaviour change.
- [x] Tests: the backoff schedule and the toast's expiry in `test_snap.lua`; the sidecar's reconnect and toast tests still pass; every whole-screen golden stays byte for byte.
- [x] run tests - must pass (`make check-server`)

### Task 3: E2E test config: no pond, no resume

**Files:**
- Modify: `tools/test-e2e.sh`

**Depends on:** Task 1

- [x] Before the e2e daemon starts, `raptorpack settings set pond.auto_show false` and `raptorpack settings set resume.enabled false` in the test config, with a comment on why (no pond splits in the stage 2 to 4 layouts, no typing on `smoke_e2e_hub_restore`'s restart).
- [x] Tests: the config in the test HOME has both off; the stage 2 to 4 smokes pass unchanged.
- [x] run tests - must pass (`make check-e2e`)

### Task 4: Dashboard opener

**Files:**
- Create: `internal/daemon/opendash.go`, `internal/daemon/opendash_test.go`
- Modify: `internal/daemon/uistate.go`, `internal/daemon/uistate_test.go`, `internal/daemon/open.go`, `internal/daemon/daemon.go`, `internal/wire/wire.go`

**Depends on:** Task 1

- [x] Bring back `dashOpener` from `75a16fd^` (Approach 3): `dashboard_open` opens `dev.raptorpack.dashboard`, label `Agent Dashboard`, float or tab, focuses an open one, closes and reopens for a `--for` of another tab; `start_tab` in its `ui.json` record (`uiPane`, `openPane` in `open.go`). `wire.go` also gets what Task 5 uses: `dashboard_close` and `DashboardJump.Dashboard`.
- [x] Tests (fake Rex), ported from `75a16fd^:internal/daemon/opendash_test.go` where they still apply:
  - a float by default, a tab with `place = tab` or `dashboard.open = tab`; the new block has the flavor, label and `start_tab`;
  - a second open focuses it (float brought back from minimized); `place` doesn't move it;
  - a `for` pane of another tab closes ours and opens a new one there;
  - a Dashboard of another Rex instance or one not in `ui.json` (1.x) is never focused; a gone one is dropped at the next open.
- [x] run tests - must pass (`go test -race ./internal/daemon/...`)

### Task 5: Dashboard verbs, `focus --dashboard`, uninstall

**Files:**
- Create: `internal/cli/dashboard.go`, `internal/cli/dashboard_test.go`
- Modify: `internal/cli/cli.go`, `internal/cli/cli_test.go`, `internal/cli/focus.go`, `internal/cli/focus_test.go`, `internal/daemon/jump.go`, `internal/daemon/jump_test.go`, `internal/daemon/opendash.go`, `internal/daemon/daemon.go`

`wire.go` gets the `dashboard_close` method and the `Dashboard` field of `DashboardJump` in Task 4, so this task stays at 10 files.

**Depends on:** Task 4

- [x] `raptorpack dashboard [--float|--tab] [--for BLOCK] [--sidecar BLOCK]` (with `--sidecar`: one round trip, `start=false`, 3 s, as `select --sidecar`) and `dashboard close --block BLOCK` (`dashboard_close`, only our Dashboard). `cli_test.go` stops listing `dashboard` among the removed commands.
- [x] `focus --agent BLOCK --dashboard DASH`: after the jump, close DASH when it is our Dashboard float; in a tab it stays; a failed jump closes nothing.
- [x] `methodUninstall` closes our Dashboards too (pond strips in Task 19).
- [x] Tests: CLI usage errors (`--float` with `--tab`, `close` without `--block`) and help; `--sidecar` with no daemon fails in under 200 ms and starts none; `focus --dashboard` closes a float, not a tab, and nothing after a failed jump; `dashboard close` of a block that isn't ours is refused; uninstall closes an open Dashboard.
- [x] run tests - must pass (`go test -race ./internal/daemon/... ./internal/cli/...`)

### Task 6: The Dashboard's tab and restored Dashboards

**Files:**
- Modify: `internal/daemon/sidecar.go`, `internal/daemon/sidecar_test.go`, `internal/daemon/opendash.go`, `internal/daemon/opendash_test.go`

**Depends on:** Task 5

- [x] No sidecar in a tab with our Dashboard split (2.0's rule from `75a16fd^:internal/daemon/sidecar.go`).
- [x] Adopt a `dev.raptorpack.dashboard` block that `ui.json` doesn't list for the current instance (Rex brought it back), with no `start_tab` (Approach 3).
- [x] Tests (fake Rex): the Dashboard's tab gets no sidecar, a tab with agents beside a Dashboard float still gets one; after `rextest.Restart` the restored Dashboard block is adopted, `dashboard` focuses it, `--for` another tab reopens it; a daemon restart doesn't adopt twice.
- [x] run tests - must pass (`go test -race ./internal/daemon/...`)

### Task 7: Dashboard reading

**Files:**
- Create: `internal/daemon/dashboard.go`, `internal/daemon/dashboard_test.go`
- Modify: `internal/daemon/daemon.go`, `internal/daemon/opendash.go`

**Depends on:** Task 6

- [x] Bring back the 2.0 reading from `75a16fd^:internal/daemon/dashboard.go` (Approach 4) without chats and the size cut: started when the opener has an open Dashboard, stopped when none is left (at each 3 s step and on open, close and adoption), writing `snap/dashboard.json` kind `dashboard` with `start_tab`; `writer.Remove("dashboard")` when it stops.
- [x] Tests (fake Rex, ported from the 2.0 tests that still apply):
  - with no Dashboard nothing is read and no file is written; opening one writes it within one step; closing the last stops reading and removes the file and its heartbeat;
  - agents in every state sorted as `Sort`; Hub panes marked; our blocks and `Crabs` left out;
  - runs of the last hour, the running last one kept; a gone or broken transcript keeps the earlier runs and logs once;
  - the file is written only when the data changed; the envelope kind is `dashboard`.
- [x] run tests - must pass (`go test -race ./internal/daemon/...`)

### Task 8: Dashboard chats and the size cut

**Files:**
- Modify: `internal/daemon/dashboard.go`, `internal/daemon/dashboard_test.go`, `internal/dashboard/data.go`, `internal/dashboard/data_test.go`

**Depends on:** Task 7

- [x] `dashboard.Snapshot` gets `Chats map[string]session.Talk` and `StartTab`; the reading fills `chats` for the tabs with agents from `talk.chat`; the 1 MiB cut drops runs, then chats, and logs once.
- [x] Tests: msg masked before the 200-rune cut; `chats` has a tab's newest 30 lines with posts cut at 300 bytes; an oversized snapshot sets `runs_cut`, then drops chats; JSON field names as the Lua side reads them.
- [x] run tests - must pass (`go test -race ./internal/dashboard/... ./internal/daemon/...`)

### Task 9: Dashboard fixture

**Files:**
- Modify: `internal/daemon/fixtures_test.go`, `lua/raptorpack/test_view.lua`
- Create: `testdata/snap/dashboard.json` (generated)

**Depends on:** Task 1, Task 8

- [x] `dashboardFixture(t)` (Approach 14) through Task 7 and 8's builder with fake records, sessions, transcripts and talk, written in its own step after the ordered loop, so every other fixture stays byte for byte.
- [x] `test_view.lua` skips fixtures whose `kind` isn't `sidecar`.
- [x] Tests: the fixture has agents in all five states, a Hub agent, runs inside the hour only, a masked `msg`, `chats` for one tab, `start_tab`; regenerating twice is byte for byte.
- [x] run tests - must pass (`go test -race ./internal/daemon/...` and `make check-server`)

### Task 10: Lua dashboard data

**Files:**
- Create: `lua/raptorpack/dashboard_data.lua`, `lua/raptorpack/test_dashboard_data.lua`

**Depends on:** Task 9

- [x] Port v3's `dashboard_data.lua` to this snapshot's names: `rows(data, scope, own_session)`, `counts`, `tabs` (by session, the most urgent first, Rex order on ties), `activity(rows, now)`, `label`, `rank`. No sorting of agents (Go sorted them) and no collection.
- [x] Tests (fed `testdata/snap/dashboard.json`, golden clock): counts per state; tab order; scope `own`; activity order and lengths; an empty snapshot gives no rows; unknown fields are ignored.
- [x] run tests - must pass (`make check-server`)

### Task 11: Lua dashboard cards

**Files:**
- Create: `lua/raptorpack/dashboard_cards.lua`, `lua/raptorpack/test_dashboard_cards.lua`, `testdata/snap/dashboard/cards.w80.txt` and `.w120.txt` (goldens)

**Depends on:** Task 10

- [x] Port from v3's `dashboard_view.lua`: `card` (title with `⇄` for a Hub run, badge, doing, model and context gauge, place), `columns`, `side_by_side`, `cards`, `age`, `run_length`. Card rows carry `agent:<block>` ids.
- [x] Tests: goldens at 80 and 120 columns; a row never wider than `cols`; the selected card reversed; a long title clipped with `…`; `age` and `run_length` edge values.
- [x] run tests - must pass (`make check-server`)

### Task 12: Lua dashboard CHAT and LAST ACTIVITY

**Files:**
- Create: `lua/raptorpack/dashboard_chat.lua`, `lua/raptorpack/test_dashboard_chat.lua`, `testdata/snap/dashboard/chat.w80.txt` (golden)

**Depends on:** Task 10

- [x] Port v3's CHAT (`chat_head`, `chat_rows`, `M.chat` with focus and scroll) reading `data.chats[tab_id]`, and LAST ACTIVITY from `dashboard_data.activity`.
- [x] Tests: golden at 80 columns; scroll by row and page; a cut row ends in `…`; a tab without chat says so; with no runs and `runs_read` false it doesn't say "no runs"; with `runs_cut` it says the runs were left out.
- [x] run tests - must pass (`make check-server`)

### Task 13: Lua dashboard page

**Files:**
- Create: `lua/raptorpack/dashboard_view.lua`, `lua/raptorpack/test_dashboard_view.lua`, `testdata/snap/dashboard/page.w80.txt` and `.w120.txt` (goldens)

**Depends on:** Task 11, Task 12

- [ ] Port v3's title, counts row (with the scope, id `scope`), tab list (`list_width`, `tab_lines`, ids `tab:<id>`) and the page that puts the list, the cards, CHAT and LAST ACTIVITY together (`M.rows(data, st, cols, height, now)`).
- [ ] Tests: goldens at 80 and 120 columns; narrow widths stack the list over the cards; ids on tab and counts rows; no row wider than `cols`.
- [ ] run tests - must pass (`make check-server`)

### Task 14: Lua Dashboard block: drawing and polling

**Files:**
- Create: `lua/raptorpack/dashboard.lua`, `lua/raptorpack/test_dashboard.lua`
- Modify: `lua/raptorpack/init.lua`, `lua/raptorpack/test_init.lua`

**Depends on:** Task 2, Task 13

- [ ] The block (Approach 5): flavor `dev.raptorpack.dashboard`; its session through `target.resolve`; polls `snap/dashboard.json` every 200 ms with `snap.lua`'s banners, `ensure` and toast; starts on `start_tab`; `self.state` holds selection, scope, CHAT focus and scroll; `methods.state` returns `drawn_seq`; scrolling with PgUp/PgDn/Space/b/g and the wheel. `init.lua` registers it.
- [ ] Tests (fake `rex`, fake `cli.run`): a draw equals `page.w120.txt` with the banner rows; a new seq redraws; a stale heartbeat shows "reconnecting…" and runs `daemon --ensure` with backoff; an unknown schema shows the restart banner; `rex_link` false the doctor banner; `methods.state` gives `drawn_seq`; `test_init.lua` sees both block types.
- [ ] run tests - must pass (`make check-server`)

### Task 15: Lua Dashboard block: keys and clicks

**Files:**
- Modify: `lua/raptorpack/dashboard.lua`
- Create: `lua/raptorpack/test_dashboard_keys.lua`

**Depends on:** Task 5, Task 14

- [ ] 2.0's keys and clicks (Approach 5); Enter or a second click runs `focus --agent X --dashboard <self.id>`, `q`/Esc `dashboard close --block <self.id>`, with `cli.TALK_TIMEOUT`.
- [ ] Tests: ↑↓ walks tabs, ←→ agents, `a` toggles scope, Tab moves keys to CHAT; no CLI call while walking; Enter logs `focus --agent <block> --dashboard <id>` with `timeout = 5`; a failure shows the toast and the Dashboard stays; `q` logs `dashboard close --block <id>`; a click on a card selects, a second goes; a click on the counts toggles scope; every argv element is a string.
- [ ] run tests - must pass (`make check-server`)

### Task 16: The CHAT title's Dashboard link

**Files:**
- Modify: `lua/raptorpack/box_chat.lua`, `lua/raptorpack/test_box_chat.lua`, `lua/raptorpack/sidecar.lua`, `lua/raptorpack/test_sidecar.lua`, the CHAT goldens that change: `testdata/snap/boxes/chat_*.w40.txt` and `.w24.txt`, `testdata/snap/chat_talk.w40.txt` and `.w24.txt`

**Depends on:** Task 2, Task 5

- [x] Port v3's `M.dashboard` span (id `dashboard`) into the CHAT title, left of `+N earlier`, dropped first when there is no room. A click on it runs `dashboard --sidecar <self.id> --for <selected member's block>`, else with no member `--for` is left out.
- [x] Tests: the span's id; it fits at 24 columns or is dropped; a click logs the call with `timeout = 5`; a failure shows the toast; rewrite only the CHAT goldens.
- [x] run tests - must pass (`make check-server`)

### Task 17: Window feeds by reader

**Files:**
- Modify: `internal/daemon/snapfeed.go`, `internal/daemon/snapfeed_test.go`, `internal/daemon/diff.go`, `internal/daemon/diff_test.go`, `internal/daemon/model.go`, `internal/daemon/follow.go`, `internal/daemon/follow_test.go`, `internal/daemon/sidecar.go`

**Depends on:** Task 1, Task 6

- [x] Approach 6: `start(reader, window)`, `stop(reader)`, feeds by window with a reader set; `changes(sidecar)` finds the sidecar's window feed; the follower finds its tab by window (a `model` lookup by window ID) for `look` and `pin`.
- [x] Tests: two readers of one window share one follower and one file; stopping the first keeps the feed and the tab (the follower still finds it), stopping both ends it; a pond reader alone feeds the window; `diff` still finds the sidecar's changes; the stage 2 pin and select tests pass.
- [x] run tests - must pass (`go test -race ./internal/daemon/...`)

### Task 18: Member effort and the pond fixture

**Files:**
- Modify: `internal/session/snapshot.go`, `internal/daemon/follow.go`, `internal/daemon/follow_test.go`, `internal/daemon/fixtures_test.go`
- Create: `testdata/snap/pond_members.json` (generated), `testdata/snap/pond_members.w40.txt` and `.w24.txt` (goldens)

**Depends on:** Task 9, Task 17

- [x] `sessiontab.Member.Effort` from the member's session.
- [x] `pondMembers(t)` (Approach 14) in `later`.
- [x] Regenerate fixtures: only `effort` appears in members that have one; whole-screen goldens stay byte for byte; write the `pond_members` whole-screen goldens.
- [x] Tests: `effort` set from the session, left out without one; the fixture has three members with effort, two running subagents of the shown one and one finished.
- [x] run tests - must pass (`go test -race ./internal/session/... ./internal/daemon/...` and `make check-server`)

### Task 19: Pond strips in the daemon

**Files:**
- Create: `internal/daemon/pond.go`, `internal/daemon/pond_test.go`
- Modify: `internal/daemon/uistate.go`, `internal/daemon/uistate_test.go`, `internal/daemon/daemon.go`, `internal/wire/wire.go`

**Depends on:** Task 7, Task 17

- [x] Approach 7: strips of flavor `dev.raptorpack.pond`, label `Crabs`, below the tab at 0.912, min 3 rows, owned in `ui.json`, adopted after a daemon or Rex restart; each a reader of its window's feed; `pond.auto_show`; `closed_ponds` in `ui.json`; the `pond_toggle` method (with `session_id` or `block_id`); `methodUninstall` closes the strips.
- [x] Tests (fake Rex):
  - auto-show on: the first agent of a tab opens a strip with the flavor, label and ratio; the last agent leaving closes it;
  - auto-show off: nothing opens; `pond_toggle` opens and closes one; a toggled one in a tab without agents stays;
  - one the user closed stays closed until the tab has no agent, also across a daemon restart;
  - none in the Dashboard's tab, nor in a tab with a foreign `Crabs` pane;
  - adopted, not doubled, after a daemon restart and after `rextest.Restart`;
  - the strip's window has a snapshot file without a sidecar; uninstall closes it.
- [x] run tests - must pass (`go test -race ./internal/daemon/...`)

### Task 20: `pond toggle`

**Files:**
- Create: `internal/cli/pond.go`, `internal/cli/pond_test.go`
- Modify: `internal/cli/cli.go`

**Depends on:** Task 5, Task 19

- [x] `raptorpack pond toggle [--session ID] [--block ID]`, flags as `sidecar toggle` (`tabFlags`), `$REX_BLOCK` by default; prints `shown` or `hidden`.
- [x] Tests: the call carries the session or block; neither and no `$REX_BLOCK` is a usage error; help text; a refusal (Dashboard tab) exits 1 with the daemon's message.
- [x] run tests - must pass (`go test -race ./internal/cli/...`)

### Task 21: Lua pond sprites and scene

**Files:**
- Create: `lua/raptorpack/pond_sprites.lua`, `lua/raptorpack/pond_scene.lua`, `lua/raptorpack/test_pond_scene.lua`

**Depends on:** none

- [x] `pond_sprites.lua`: the 1.x sprites and glyphs (`rex-crab-pond/sprites.lua` and `glyphs.lua`), loaded with `require`.
- [x] `pond_scene.lua`: the first part of v3's (outfits, `group`, `view`), with `view(data, now)` reading `members` (agent, model, effort, state, name, block) and the shown member's subagents in `data.agents` that `box_agents_open.running(a, now)` calls running; colours from `theme.of(kind)`.
- [x] Tests (inline tables): the selected member is the main crab; working members are busy; running subagents are crabs, finished or silent ones not; outfits by model and effort; grouping order.
- [x] run tests - must pass (`make check-server`)

### Task 22: Lua pond drawing

**Files:**
- Create: `lua/raptorpack/pond_draw.lua`, `lua/raptorpack/test_pond_draw.lua`, `testdata/snap/pond/members.w40.txt` (golden)

**Depends on:** Task 18, Task 21

- [ ] The second part of v3's `pond_scene.lua`: canvas, `plot`, `write`, `row_map`, `draw_crab`, `spans`, `scene`, `draw(data, cols, rows, tick, now)`.
- [ ] Tests: the golden from `pond_members.json` at 40 columns, tick 0, golden clock; two ticks give different rows; a 3-row and a 120×12 frame draw without error, the latter in under 20 ms; no row wider than `cols`.
- [ ] run tests - must pass (`make check-server`)

### Task 23: Lua pond block

**Files:**
- Create: `lua/raptorpack/pond.lua`, `lua/raptorpack/test_pond.lua`
- Modify: `lua/raptorpack/init.lua`, `lua/raptorpack/test_init.lua`

**Depends on:** Task 2, Task 14, Task 22

- [ ] Approach 8: window via `target.resolve` (retry 2 s), snapshot via `snap.lua` every 200 ms, the 0.25 s ticker that stops without draws, a click on a crab runs `focus --agent`, `methods.state` with `drawn_seq`. `init.lua` registers it.
- [ ] Tests: the ticker stops after a step with no draw and starts again on draw; a click on a crab logs `focus --agent <block>`, on empty space nothing; a missing or stale snapshot draws an empty pond with no error; `test_init.lua` sees three block types.
- [ ] run tests - must pass (`make check-server`)

### Task 24: Resume record package

**Files:**
- Create: `internal/resume/resume.go`, `internal/resume/resume_test.go`, `internal/resume/command.go`, `internal/resume/command_test.go`

**Depends on:** Task 1

- [x] Pure code (Approach 10): `Pane` and `Record` with their JSON; `Command(kind, argv, args, mode)` for an agent (from `ResumeArgv`), a program (mode, the default list, the safe-character rule) and a shell (none); single-quote quoting; `Write(path, rec)` (temp+rename, `0600`); `Rotate(dir, instance)`.
- [x] Tests (text only, nothing is run):
  - `claude --resume <uuid>`, `codex resume <id>`, `agy --conversation <uuid>`, `pi --session '<file>'`, `opencode --session <id>`, `cursor-agent --resume <id>`; an ID with other characters gives no command;
  - `allow_full`: `nvim src/app.lua`; a quote, `$`, `;`, `&`, `|` or `*` falls back to `nvim`; `allow_name`: name only; `any_full`: an unlisted program with args; a shell gives no command in any mode;
  - quoting of a path with a space and with `'`;
  - `Rotate` moves only another instance's record; `Write` leaves no temp file and sets `0600`.
- [x] run tests - must pass (`go test -race ./internal/resume/...`)

### Task 25: Resume record in the daemon

**Files:**
- Create: `internal/daemon/resume.go`, `internal/daemon/resume_test.go`
- Modify: `internal/daemon/model.go`, `internal/daemon/daemon.go`, `internal/daemon/sidecar.go`

**Depends on:** Task 19, Task 24

- [ ] Approach 10: the model accessor for every pane (session, window, flavor, label, pid, program, cwd); the record from it, the adapters' sessions and `ps -ww -o args=` for allowed programs only; exclusions; written at most once a second when changed, only with `resume.enabled`, a link up and a non-empty session list; the 10 s grace for an entry whose program ended; `Rotate` on a new instance before the first write; `settings_changed` wakes it, and off removes both files.
- [ ] Tests (fake Rex, fake adapters, fake `ps`):
  - a claude pane with a session records `claude --resume <id>` with its cwd; a codex pane without a thread records `codex`;
  - a `nvim` pane records its args; a `cat` pane in `allow_full` records nothing; a shell records a `shell` entry;
  - Hub panes and sidecar, pond and Dashboard blocks are never recorded;
  - an agent that ends (pane back at the shell) keeps its entry for 10 s, then becomes a shell entry;
  - a lost link or an empty session list never rewrites the file;
  - a new Rex instance rotates the old record before writing; a daemon restart in the same instance doesn't;
  - `settings set resume.enabled false` (through `settings_changed`) removes both files at once; on again writes at the next look.
- [ ] run tests - must pass (`go test -race ./internal/resume/... ./internal/daemon/...`)

### Task 26: Resume fixture

**Files:**
- Modify: `internal/daemon/fixtures_test.go`
- Create: `testdata/resume/record.json` (generated)

**Depends on:** Task 18, Task 25

- [ ] `TestSnapFixtures -update` also writes `testdata/resume/record.json` from Task 25's builder: a claude agent with a session, an `nvim` with args, a shell in a folder, two sessions, instance `instance-old`.
- [ ] Tests: regenerating twice is byte for byte; every other fixture stays the same.
- [ ] run tests - must pass (`go test -race ./internal/daemon/...`)

### Task 27: Lua resume typing

**Files:**
- Create: `lua/raptorpack/resume.lua`, `lua/raptorpack/test_resume.lua`
- Modify: `lua/raptorpack/init.lua`, `lua/raptorpack/test_init.lua`

**Depends on:** Task 23, Task 26

- [ ] Approach 11: the `rex.after` chain (settle, the record, `resume.done`, one session at a time with `session.attach`, `process` polling, the extra 5 s for `claude`, the check again before the write, the `cd '<cwd>' && ` prefix when the cwd differs), no `rex.sleep`, no `pcall` around Rex calls, logs without arguments. `init.lua` requires it after the block types; `test_init.lua` stubs `rex.after` and the calls.
- [ ] Tests (fake `rex` with a clock that runs `after` callbacks, fed `testdata/resume/record.json`):
  - another instance's record: after 3 s of a stable session list, each idle-shell pane gets its text; the second session is attached only after the first is done;
  - a restored shell in another folder gets `cd '<cwd>' && <command>\r`, in the same folder `<command>\r`; a shell entry gets only the `cd`, or nothing;
  - the claude entry's first `process` comes 5 s after the others'; a pane that was idle but runs a program at the second check gets nothing;
  - the current instance's record falls back to `resume.prev.json`; both current: nothing; `resume.done` naming the current instance: nothing, and it is written before the first write;
  - a pane running a program gets nothing; one still starting is retried every 0.5 s and given up at 10 s; a block that isn't back is skipped; a session list that keeps changing gives up waiting at 20 s and then types;
  - the fake fails on `rex.sleep` and on a process wait; commands for real agent names appear only in the fake's write log;
  - a missing or broken record logs once and types nothing.
- [ ] run tests - must pass (`make check-server`)

### Task 28: Palette actions

**Files:**
- Modify: `assets/rex/raptorpack.lua`, `assets/rex/test.lua`

**Depends on:** Task 5, Task 20

- [x] "RaptorPack: Agent Dashboard" (follows `dashboard.open`) and "RaptorPack: Agent Dashboard in a Tab", passing the action's pane, else the active tab's first split, as `--for`; "RaptorPack: Toggle Pond" running `pond toggle` with `run_in_tab` (`--session`, `--block`). With `v1_actions = true`, `rex_sidecar_dashboard` with the key `cmd+ctrl+alt+shift+d` as 2.0.
- [x] Tests in `test.lua` (faked exec): each action's argv, also with only `ctx.session_id`; no action runs a long verb.
- [x] run tests - must pass (`make check-server`)

### Task 29: Fed smokes: Dashboard

**Files:**
- Modify: `tools/test-server.sh`

**Depends on:** Task 15

- [ ] `timing_fed_redraw` takes the block and the snapshot name (default `$SIDE` and its window), reading `drawn_seq` through the block's `state` method.
- [ ] `smoke_fed_dashboard`: open a `dev.raptorpack.dashboard` block as `open_sidecar` does, `resize` it to 120 columns, feed `dashboard.json`; the screen equals `page.w120.txt`; `down` logs nothing; Enter logs `focus --agent <block> --dashboard <id>`; with `cli.fail` the toast shows; `rm -f "$N/cli.fail"` on every path; a stale heartbeat shows "reconnecting…".
- [ ] `check timing_fed_redraw "$DASH" dashboard` (under 400 ms); the sidecar's timing checks pass unchanged.
- [ ] run tests - must pass (`make check-server`)

### Task 30: Fed smokes: pond and resume

**Files:**
- Modify: `tools/test-server.sh`

**Depends on:** Task 23, Task 27, Task 29

- [ ] `smoke_fed_pond`: a pond block (resized) fed `pond_members.json` shows crab rows and the members' names; two captures 1 s apart differ; a click on the main crab logs `focus --agent`.
- [ ] `smoke_fed_resume` (no daemon): first check that a restored shell is zsh with the test `ZDOTDIR` (it prints the test HOME); write a record of a made-up earlier instance with one pane of the test session, command `"$N/bin/resume-probe" one` by absolute path (a stub that appends its argv and `pwd` to `$N/argv.resume-probe`), cwd `$N/work`; restart the server (`stop_server`, `start_server`); within 15 s the probe logged one line with `$N/work`; `resume.done` names the new instance; `rx config reload` types nothing more. During the restore the sidecar's fed redraw stays under 400 ms.
- [ ] run tests - must pass (`make check-server`)

### Task 31: E2E: Dashboard and pond

**Files:**
- Modify: `tools/test-e2e.sh`

**Depends on:** Task 3, Task 15, Task 16, Task 19, Task 20, Task 23, Task 28

- [ ] `smoke_e2e_dashboard`, in the stage 3 tab `T` before `smoke_e2e_hub_restore`:
  - `raptorpack dashboard --for "$TCLAUDE"` opens a float with the flavor and label; after `resize`, within 4 s `snap/dashboard.json` lists `claude-1` and `codex-1` and the screen shows their cards;
  - again: no new block; `--tab` doesn't move it;
  - Enter on codex-1's card focuses `$TCODEX` and closes the float;
  - a click on the sidecar's CHAT `Dashboard` link opens it for `T`;
  - `dashboard --tab` opens a new tab, which gets no sidecar within 5 s; `q` closes it; with none open, `snap/dashboard.json` is gone within 4 s.
- [ ] `smoke_e2e_pond`: `settings set pond.auto_show true`; a new tab with a stub claude gets a `Crabs` strip within 5 s and its window's snapshot; `pond toggle --block` closes it; in a tab with `sidecar.auto_show` false a toggled pond still gets the snapshot; at the end both settings go back (`pond.auto_show false`, `sidecar.auto_show` as before) on every path.
- [ ] `timing_e2e_dashboard`: `dashboard` (focus) and `focus --dashboard` from the test shell each under 500 ms.
- [ ] Tests: `no_real_agents` before and after; the stage 2 to 4 smokes still pass.
- [ ] run tests - must pass (`make check-e2e`)

### Task 32: E2E: resume after a restart of Rex Server

**Files:**
- Modify: `tools/test-e2e.sh`

**Depends on:** Task 27, Task 31

- [ ] `smoke_e2e_resume`, the last smoke (after `smoke_e2e_hub_restore`, its own restart):
  - `settings set resume.enabled true`; a new tab `R` with a stub `claude` in `$N/rwork` (its preamble writes the session file under the test HOME) and a pane running `less "$N/resume.txt"`; wait until `resume.json` lists both, with `claude --resume <id>` and `less <path>`;
  - stop the server (the daemon goes on) and start it again;
  - within 25 s `$N/argv.claude` has one more line with `--resume <id>`, `$0` under `$N/bin`, the test HOME and the fixed PATH, run in `$N/rwork`; the `less` pane shows the file's first line; `resume.prev.json` is the old record and `resume.done` names the new instance;
  - `settings set resume.enabled false` before a second restart: nothing is typed (`argv.claude` doesn't grow in 20 s) and both record files are gone. It ends with resume off on every path.
- [ ] Tests: `smoke_e2e_hub_path || exit 1` stays first; the guards before and after; `ps` shows no real agent, `osascript` or `security` in the test tree.
- [ ] run tests - must pass (`make check-e2e`)

### Task 33: Verify acceptance criteria

**Files:** none (read and run only)

**Depends on:** Task 30, Task 32

- [ ] `make check` is green (go vet, golangci-lint, `go test -race ./...`, Lua lint with the stylua path above, plugins `test.sh`, node hooks).
- [ ] `make check-isolated` and `make check-flaky` are green: two clean runs of server and e2e, the fed redraws under 400 ms, the Dashboard calls under 500 ms in both.
- [ ] The features work:
  - the Dashboard opens as a float or a tab by `dashboard.open` and the flags, focuses when open, comes back adopted after a Rex restart, its tab has no sidecar, Enter goes to an agent and closes a float, the CHAT link opens it;
  - the pond opens with auto-show or the toggle, animates and draws the tab's agents;
  - after a restart of Rex Server a stub agent's conversation and an allowed program come back in their folder, once, only with `resume.enabled`;
  - `uninstall` closes sidecars, Dashboards and pond strips.
- [ ] Short calls: the Dashboard block runs only `focus --dashboard` and `dashboard close`, the pond only `focus`, the CHAT link `dashboard --sidecar` (grep), with `TALK_TIMEOUT`; `resume.lua` calls no `rex.sleep`, no `pcall` around Rex and no process wait.
- [ ] Nothing outside this plan's files changed (`git diff 0866e33 --stat`). No setup or import code changed.
- [ ] Nothing real was touched: `git status` in both repos, and the real `~/.config/rex`, `~/.local/state/raptorpack`, `~/.config/raptorpack`, the real Rex server (no new sessions in `rex list`) and the v3 and 1.x repos are as before.

### Task 34: Update documentation

**Files:**
- Modify: `docs/raptorpack/design.md`, `docs/raptorpack/developing.md`, `CHANGELOG.md`

**Depends on:** Task 33

- [ ] `design.md`, the "2.5" section: a "Stage 5" part covering the Dashboard (`snap/dashboard.json`, kind `dashboard`, `chats`, `start_tab`, the opener, adoption after a Rex restart, `dashboard close`, `dashboard --sidecar`, `focus --dashboard`, no sidecar in its tab, the CHAT title link), the pond (window snapshot, feeds by window, `effort`, strips, `closed_ponds`, `pond toggle`, `pond.auto_show`), rex-resume (the record, the 10 s grace, its rotation, the Lua typing and why it is in Lua, `session.attach` + `write` one session at a time, the `cd` prefix, the second check, `resume.done`, what is never recorded), the `choice` setting kind and the new items, uninstall, and the throwaway checks above. In the same file: the stage 1 line "Dashboard comes back in stage 5", design.md:298's "The Dashboard link in its title comes back in stage 5" and the Scope row "rex-resume in Go" say what 2.5 has now; the 2.0 Dashboard and Pond sections point to "Stage 5".
- [ ] `developing.md`: the new fixtures (`dashboard.json`, `pond_members.json`, `testdata/resume/record.json`) and golden folders, `resume-probe` and the fed resume smoke, the e2e test config (pond and resume off) and the new smokes and their order (both restarts last), and the rule that resume commands for real agents are tested as text only.
- [ ] `CHANGELOG.md`: a stage 5 entry under v2.5.0 (unreleased): the Dashboard back as a float or tab, the crab pond as a Lua strip, rex-resume as part of RaptorPack with its settings.
- [ ] Test: Markdown links resolve; `grep -n 'in stage 5' docs/raptorpack/design.md` prints nothing.

## Decisions on the open questions

The orchestrator decided:

1. `pond.auto_show` keeps its default from `config.go` (true); stage 5 touches no import code; the e2e sets it off and `smoke_e2e_pond` turns it on and back.
2. `resume.enabled` defaults to true; the e2e sets it off and only `smoke_e2e_resume` turns it on.
3. No custom program list in 2.5: the fixed 1.x list plus `resume.mode`.
4. The pond shows the shown member's running subagents only.
5. No banners in the pond strip.
6. Claude is recorded; Lua checks again that the pane is an idle shell just before the write, and waits 5 s more before the first check of a `claude` entry.
7. One session at a time for the typing (multi-session attach isn't proven); `cd '<cwd>' && ` when the restored shell's cwd differs.
