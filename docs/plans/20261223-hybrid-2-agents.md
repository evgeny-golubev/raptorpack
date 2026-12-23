# RaptorPack 2.5 Stage 2: every Session box in Lua, settings owned by Go

**Base commit:** ae6594b

## Overview

Stage 1 left a Lua sidecar that draws one Session box from the daemon's snapshot. Stage 2 makes the sidecar's Session tab match v3:

- The Go daemon still reads every transcript through its adapters (claude, codex, agy, pi, opencode, cursor). v3's adapter tests are ported to Go, and the gaps they find are fixed in Go: gate, plan step, timings and usage.
- The Lua sidecar draws every v3 Session box from the snapshot: the clock line with counts, MEMBERS (only with two or more agents), the agent box, GATE, PLAN, AGENTS, OPEN, the last turn (receipt) and LOG. Every box folds. Keys and clicks work as in v3: up/down browse the members without moving the focus (a new `raptorpack select` verb), Enter or a click focuses one.
- Go owns the settings file. A new `raptorpack settings get|set|list` speaks JSON. Every window snapshot carries the settings list, and the Lua settings page draws it and runs `raptorpack settings set`.
- Tests stay hermetic: Go unit tests, contract fixtures in `testdata/snap`, Lua goldens at 40 and 24 columns for each box, a throwaway Rex Server, stub agents that write made-up transcripts, and the 400 ms write-to-draw check. `make check-server` stays green after every task.

The design is agreed and not reopened here. Not in this stage: CHAT, asks, held requests and delivery (stage 3); the Hub, its runs in AGENTS and the answer floats (stage 4); the Dashboard, the Pond and rex-resume (stage 5); setup and embedding (stage 6). The Go code for those stays as it is and keeps working. The sidecar has no "Side" setting: the daemon keeps it on the right.

**Changes and Tasks tabs move to stage 2b.** v3 has them as sidecar tabs (`tab_changes.lua` 603 lines with `changes_data.lua` 347; `tab_tasks.lua` 916 lines with `tasks_data.lua` 111). In the hybrid their data must come from Go (`internal/plugins/changes`, and `internal/plugins/tasks` with Google, Reminders, the Keychain and sync, about 14k lines with tests), and the Changes diff split needs a new daemon verb, since Lua opens no blocks. That is too much for one stage next to the Session boxes and settings. See "Stage 2b" at the end.

## Context

Go side (worktree `/Users/evgeny.golubev/Sites/utils/raptorpack-hybrid`, module `github.com/evgeny-golubev/raptorpack`)

- `internal/session/snapshot.go`: `Snapshot` is the `data` of a `sidecar` snapshot. It already holds what every box needs, for the selected member only:
  - header and MEMBERS: `tab`, `members` (`block`, `agent`, `model`, `state`, `title`, `used`, `name`, `asked`, `hub`), `selected`, `error`, `reading` (percent while a long transcript is first read);
  - agent box: `title`, `model` (already shown as "Opus 4.7" through `ui.ModelName`), `effort`, `mode`, `code_mode`, `branch`, `worktree`, `repo`, `requests`, `worked_ms`, `context`, `window`, `compactions`, `limits` (`label`, `used`, `resets_at`);
  - GATE: `gate` (`total`, `verdicts`, `families`, `checks` with `verdict`, `family`, `tool`, `target`, `sub`; only each family's latest 5 checks keep `tool` and `target`);
  - PLAN: `plan` (`name`, `state`, `phase`, `done`, `total`, `tasks` with `id`, `title`, `state`);
  - AGENTS: `agents` (subagents: `id`, `type`, `description`, `finished`, `steps`, `start`, `last`, `context`, `tools`, `answer`) and `runs` (Hub runs, stage 4);
  - OPEN: `questions` (also "Plan awaiting approval: …", built by `waitingQuestions` in `snapshot.go`) and `tasks` (unfinished, `text`, `status`); `talk.held` is stage 3;
  - receipt: `turn` (`at`, `ms`, `stopped`, `agents`, `edits`, `errors`), `tests_passed`, `tests_failed`, `tests`, `failed_total`, `failed`;
  - LOG: `log` (`id`, `at`, `who`, `text`, `kind`, `detail`);
  - `processes` and `talk` are sent but not drawn in this stage (v3 has no PROCESSES box; CHAT is stage 3).
  - `Fill(session, state)` sets the transcript and adapter fields, not `plan` or `agents`. `Model` is `ui.ModelName(cmp.Or(session.ModelLabel, state.Model))`, so a blank label (`" "`) wins over the transcript's model. `member.snapshot()` in `follow.go:730` has the same `cmp.Or(found.ModelLabel, found.Model)`.
- `internal/daemon/follow.go`: one `follower` per sidecar block. Only the `run` goroutine touches its fields (`dirty`, `shown`, `sent`); others reach it through `woken` (a 1-slot channel, `wake()`) or `done`. It reads the transcript of the shown member only, chosen by `sessiontab.Select(list, "", focused, last)`. Stage 1 dropped the unused pin (`63b65bd`: a `mu`-guarded `pinned` field, `pin(block)` and the pin cases of `TestFollowFocusAndPin`); this stage brings it back for `select`. `snapshot()` (line ~656) returns early when nothing is shown and sets `Plan` and `Agents` from `v.plan` and `v.lanes`; `publish()` sends it, and a snapshot over `snapshotLimit` is replaced by one with only `Selected`, `Agent` and `Error`. An active follower steps at least every 2 s (`pollEvery`); an inactive one only on a wake.
- `internal/daemon/snapfeed.go` runs the followers (`feeding` per sidecar block) and writes `snap/<window>.json` through `internal/snap`. `snapfeed_test.go` has `TestSnapFixtures` (flag `-update`) with four hand-built fixtures and `names.json`.
- `internal/daemon/sidecar.go`: `sidecars.handle` registers `MethodSidecarToggle` and `MethodSidecarAutoShow` (which calls `settings.setAutoShow`); `sidecarFeed` (`start`, `stop`, with `noFeed` in tests) is the snapfeed. `daemon.go:157` `settings.load()` reads the file again on every call; `sidecars.update` calls it every 2 s. `server.go` has nothing to change.
- `internal/transcript`: one parser per agent, `State`, `Gate`, `PlanView`, `Agent`, `LogEntry`. `Decode` already ignores wrong JSON types. Cases live in `testdata/<agent>/<case>.jsonl` with the expected `<case>.json`, found by `cases_test.go`; `TestCases` fails on any folder under `testdata` that isn't an agent ID. The tool inputs of `AskUserQuestion`, `ExitPlanMode`, `TodoWrite` and `TaskCreate` are read in `claude_tools.go` (line ~123); the subagent fix for forwarded `queued_command` attachments (v3 `6851210`) is already at `claude_tools.go:357`. Go's `testdata/{agy,pi,opencode,cursor}` already have v3's question and basic cases.
- `internal/agent`: one adapter per agent. `claude.go:97` maps `busy` and `idle` only, so another status stays unknown (v3 `9a09b40` is already there).
- `internal/config/config.go`: `config.toml` with `log.level`, `sidecar.auto_show` (default true), `sidecar.width` (10–90, default 30), `plugins`, `dashboard.open`, `pond.auto_show`; `defaults()` is unexported. `edit.go`: generic `Set[T string | bool | int | []string](path, key, value)` edits one key under a folder lock and refuses a result that `Load` would refuse. There is no `sidecar.side`.
- `internal/cli/cli.go`: `commands()`. `cli_test.go:68` `TestHelpLeavesOutRemovedCommands` lists `settings` as removed; this stage brings `settings` back with new verbs. `focus.go` is the model for a small verb that calls the daemon (`MethodDashboardJump`).
- `internal/wire/wire.go`: methods such as `MethodSidecarAutoShow` and `MethodDashboardJump`; codes `bad_params`, `no_agent`, `failed`.
- `internal/ui`: `box.go`, `theme.go` and `Row`/`Span`/`Style` are used only by the drawing code of `internal/plugins/{changes,tasks}` and `internal/plugin/rows.go`, which in turn is woven into the tasks plugin's `keys.go` and `actions.go`. `internal/dashboard/data.go` has no caller; stage 5 needs it.

Lua side

- `lua/raptorpack/` today: `view.lua` (header, banner, one SESSION section with box id `session` that calls `box_main.main(m, data, n)`), `box_main.lua` (name, state, model, title, branch; `M.state(m)` maps `blocked` or `asked > 0` to "needs you"), `format.lua` (stage 1 subset: `colours` without `grey`/`mint`, `box_state(id, folded)`, `print_row`, `width`, `fit`, `concat`, `spread`, `plain`, `section`), `theme.lua` (`accent` and `clock` per kind, `M.of(kind)`), `tabs.lua`, `settings_page.lua` (empty shell), `sidecar.lua` (poll, redraw on a new seq or a new minute, fold by heading click, the gear at `ev.y == 1`, agent-row click runs `cli.run({"focus","--agent",b})`, toast; `self.id` is its own block), `snap.lua`, `cli.lua` (`cli.run(argv)` puts the binary in front itself). Tests `test_*.lua` run through `rex do -s` on the throwaway server; `test_view.lua` renders every `testdata/snap/*.json` at 40 and 24 columns against `*.w40.txt` and `*.w24.txt` (`UPDATE=1` rewrites) and fails on a fixture without goldens; its clock is 2026-12-23 09:30 local time. `test_sidecar.lua` checks `folded.session` and the `claude-1` row; `tools/test-server.sh` `smoke_fed_click_focuses` and `tools/test-e2e.sh` `smoke_e2e_sidecar` click the `claude-1` row.
- v3 reference (read-only, `/Users/evgeny.golubev/Sites/utils/raptorpack3`):
  - `raptorpack/view.lua`: `header` (`◷ HH:MM  place`, then `N needs you · N working · N idle` and the gear; counts drop first when narrow), `members_box` and `member_row` (`▸ ● name · model  state  title`, `?N`, ctx %), `rows` (MEMBERS only when `#members > 1`, then the agent box and `turn_boxes` in this order: GATE, PLAN, AGENTS, OPEN, CHAT, receipt, LOG; with no turn only AGENTS, OPEN and CHAT).
  - `raptorpack/box_main.lua` (171): section title `model · main` with the state (`row.box = "main"`, no name row), then session title, `⎇ branch`, effort bar and mode, `23 req · 1h 12m`, ctx bar with `412k/1.0M` and `⟲ 1`, and the 5h/7d limits with the time left; its gauge is a local helper.
  - `raptorpack/box_gate_plan.lua` (105): GATE `GATE · permissions` with `N checks`, a sparkline of the latest checks (`⣿` allowed, `✗` denied, a subagent's in its own style) and the verdict and family counts; PLAN with a `▰▱` gauge and `done/total` in the body, the phase, and the task rows chosen by `plans.shown` from `rex-sidecar/plan.lua:144`.
  - `raptorpack/box_agents_open.lua` (224): AGENTS `AGENTS · N running`, subagents as swimlanes on one time axis (running ones first, up to 5 rows, `━` live and `─` done, the time each took); Hub runs are stage 4 here. OPEN: questions, then tasks; held requests are stage 3 here.
  - `raptorpack/box_turn_log.lua` (262): the receipt (turn time or a spinner while it runs, agents, edits, errors, tests, failed commands) and LOG (grouped entries, explore summaries, paths, MCP and URL texts).
  - `raptorpack/format.lua` (379): `colours`, `box_state(id, folded, focus)`, `pad`, `level`, `percent`, `efforts`, `width`, `id_at`, `fit`, `clip`, `concat`, `spread`, `flow`, `plain`, `section` (focus reverses the title), `wrap`, `span`, `tokens`, `duration`, `time_left`, `model_name`, `clock`.
  - The boxes call `agents.theme(kind)` from `extensions.agents`; here that is `theme.of(kind)`.
  - `raptorpack/settings_page.lua` (137): items `flag`, `choice` and a stepped width; `▸` on the selected row; "Space toggles · ←→ change · Esc back"; a click toggles; `item_at(row)`.
  - `raptorpack/sidecar.lua`: Session keys up/down (move the selection), PgUp/PgDn/Home/End and the wheel (scroll), `[`/`]` (pick a box, title reversed), `z` (fold it), Enter (focus the selected agent's pane), `,` (page); one empty row under the tab bar; the gear on the tab bar, or on the clock row when there is no tab bar; `M.running` and `start_ticker` redraw every second while a turn or subagent runs.
  - Tests and data: `raptorpack/test_box_*.lua`, `raptorpack/test_view.lua`, `raptorpack/test_transcripts.lua`, `agents/test.lua` (at `/Users/evgeny.golubev/Sites/utils/raptorpack3/agents/test.lua`), `agents/init.lua`, `raptorpack/testdata/claude/session.jsonl` (2026-12-02, with `session/subagents/agent-a77.*` and `docs/plans/20261202-tabs.md`), `raptorpack/testdata/codex/rollout.jsonl` (`resets_at: 2000`). All are made up.
- Stage 1 findings that still hold:
  - The binary comes from `$RAPTORPACK_BIN`, else `snap/bin`, else the login `PATH`.
  - Lua blocks may only make read-only Rex calls; `session.view` answers 409 from a plugin task, so use `target.resolve`.
  - Rex refuses `detach = true` in a block plugin.
  - luacheck isn't installed (skipped). stylua runs as `make check-lua-lint STYLUA=~/.rokit/tool-storage/johnnymorganz/stylua/2.6.0/stylua`.

Where each box's data comes from

| Box (v3) | Snapshot fields | Go source | Work in this stage |
| --- | --- | --- | --- |
| Clock line, counts | `repo`, `worktree`, `tab`, `members[].state`, `members[].asked` | `daemon/follow.go`, `rex` pane states | Lua only |
| MEMBERS (when >1) | `members`, `selected` | `follow.go` `member.snapshot()`, `agent` adapters (model, used) | blank-model fix (Task 6), `select` (Task 4), Lua box |
| Agent box | `model`, `effort`, `mode`, `title`, `branch`, `requests`, `worked_ms`, `context`, `window`, `compactions`, `limits`, `turn`, `reading`, `error` | `session.Fill` from `agent.Session` and `transcript.State` | v3 usage and timing cases in Go (Task 5, 6), Lua box |
| GATE | `gate` | `transcript/activity.go` | v3 gate cases in Go (Task 5), Lua box |
| PLAN (plan step) | `plan` | `transcript/plan.go` `PlanView` | v3 plan cases in Go (Task 5), Lua box |
| AGENTS | `agents` (`runs` in stage 4) | `transcript/state.go`, `daemon/view.go` lanes | Lua box |
| OPEN | `questions`, `tasks` (`talk.held` in stage 3) | `session.waitingQuestions`, `replyQuestions`, `openTasks` | v3 malformed-input cases in Go (Task 5, 6), Lua box |
| Receipt (last turn) | `turn`, `tests*`, `failed*` | `session.Fill` | Lua box |
| LOG | `log` | `transcript/activity.go` | Lua box |
| CHAT | `talk` | stage 3 | none |
| Settings page | `settings` (new) | `internal/config` (new registry) | Task 1–3, Lua page |
| Changes, Tasks, Reminders tabs | none yet | `internal/plugins/{changes,tasks}` | stage 2b |

## Approach

1. **Go data first, then Lua.** The Go tasks (settings, `select`, adapter parity, fixtures) come first and finish with `TestSnapFixtures` writing the contract fixtures and their whole-screen goldens. The Lua box tasks then run in parallel, each with its own module, test file and golden names, and one view task swaps them in. `make check-server` is green after every task: a task that adds a fixture adds its goldens, `box_main.main` stays until the view swap, and the task that changes box ids or the layout also updates `test_sidecar.lua`, `tools/test-server.sh` and `tools/test-e2e.sh`.
2. **No new schema.** New fields in `data` (only `settings`) are additions; Lua ignores what it doesn't know. `snap.Schema` stays 1.
3. **Settings.**
   - `internal/config/items.go` is the registry of what the page shows: `type Item struct { Key, Label, Kind string; Value any; Min, Max, Step int; Note string }`, JSON keys `key`, `label`, `kind` (`bool` or `int`), `value`, `min`, `max`, `step`, `note` (`omitempty` for the numbers and the note). `Items(c Config) []Item` lists, in this order, "Auto-show sidecar" (`sidecar.auto_show`, bool) and "Width" (`sidecar.width`, int 10–90, step 5, note "applies to new sidecars"). `Parse(key, text string) (any, error)` checks a value against its item and returns a `bool` or an `int`. A `choice` kind comes when stage 5 adds `dashboard.open`; later stages add their keys (`plugins` tabs in 2b, `pond.auto_show` in stage 5). `config.Defaults()` is exported for the fixtures.
   - `raptorpack settings list` prints the items as a JSON array. `settings get <key>` prints `{"key":…,"value":…}`. `settings set <key> <value>` parses, calls `config.Set` with the parsed type (a type switch, since `Set` is generic), prints the new item as JSON, then tells a running daemon with `wire.MethodSettingsChanged`. No daemon, or one of another version, is fine: the file is written, and the daemon sees it within 2 s. Unknown keys and bad values exit 2 with a message on stderr.
   - Every window snapshot carries the settings: `Snapshot.Settings []config.Item` (`json:"settings,omitempty"`), set in `follower.snapshot()` before its early return and kept in the oversized fallback.
   - Race-free refresh: the follower gets `settings func() config.Config`, which returns the daemon's last loaded settings without reading the file (`settings.cached()`). On every step the run goroutine compares `config.Items(settings())` with the items it last sent and marks itself dirty when they differ. So hand edits (seen by the 2 s `sidecars.update` load), `sidecar auto-show on|off` and `settings set` all reach the page. `MethodSettingsChanged` (and `MethodSidecarAutoShow` after a set) only make it faster: the handler in `sidecar.go` loads the settings and calls `feed.refresh()`, which wakes every follower through `wake(f.woken)`; nothing outside the run goroutine touches `dirty`.
   - v3's page has no folding defaults and no other setting the view needs, so the snapshot carries only this list. Fold state stays local in `self.state.folded`.
4. **Browsing with `select`.** `raptorpack select --sidecar <block> --agent <block>` calls `wire.MethodSidecarSelect`; the daemon pins that agent in the sidecar's follower (the stage 1 pin, back), so the detail boxes show it without moving the focus. The pin ends when the agent leaves the tab or when the tab's focused pane changes after the pin was set, so a focus change in Rex moves the details again. A pin of an agent that isn't in the tab ends at the next look. In the sidecar, up/down in MEMBERS run `select` for the next or previous member; Enter or a click on a member row runs `select` and then `focus --agent` for it (select first, so the details follow even when that pane already has the focus). The `▸` marks `data.selected`, or the member just picked until a snapshot shows it.
5. **Adapter parity.** v3's `test_transcripts.lua` and `agents/test.lua` checks are ported to Go tests on v3's made-up testdata, copied once into `testdata/snap/src/` (outside `internal/transcript/testdata`, which `TestCases` owns) and read from there by the transcript tests and the fixture builder. Where Go differs, Go is fixed, unless Go is already more complete (Go's own cases stay). Known gap to fix: a blank model label must not hide the transcript's model, in `Fill` and in `member.snapshot()`.
6. **Contract fixtures from real parsing.** `TestSnapFixtures` keeps the four hand-built fixtures and adds fixtures built by the Go builder itself. The golden clock is `2026-12-23T09:30:00Z` (1798018200), also the Lua tests' `RAPTORPACK_TEST_CLOCK`, and the throwaway Rex Server runs with `TZ=UTC`, so LOG's `os.date` is fixed. The builder parses the v3 samples at their own time (`now` = a fixed moment just after the sample's last entry), then moves every time in the built `Snapshot` (`turn.at`, `log[].at`, `agents[].start`/`last`, the checks' times if any) by `golden − now`, so the samples look 2 minutes old at the golden clock. It sets `Plan` and `Agents` itself (as `follower.snapshot()` does), the Codex limits' `resets_at` to the golden clock plus 2h10m and 3d3h, a fixed member list and `config.Items(config.Defaults())`. Fixtures: `claude_session`, `codex_limits` (its 24-column golden is the narrow-limits case), `open_items`, `error_reading`, and `big.json` (300 log entries, 400 checks, 50 agents) for timing.
7. **Lua boxes.** Port v3's box modules, changed to read the flat `Snapshot` instead of v3's `member.turn`:
   - `format.lua` gets every helper the v3 boxes, view, sidecar and settings page call, in one task, so the box tasks don't touch it. `theme.lua` gets each kind's `agent` colour; `agents.theme` becomes `theme.of`.
   - `box_main.lua` (agent box, as a new `M.box` next to `M.main` until the swap), `box_gate_plan.lua` (with `plans.shown` ported in), `box_agents_open.lua` (subagent swimlanes; Hub runs in stage 4; OPEN without held requests), `box_turn_log.lua`.
   - `view.lua`: clock line with counts, an error row, MEMBERS only when there are two or more members, then the agent box, GATE, PLAN, AGENTS, OPEN, receipt and LOG (with no turn and no gate: only AGENTS and OPEN). Box ids as v3: `members`, `main`, `gate`, `plan`, `agents`, `open`, `receipt`, `log`. With one agent there is no name row: its pane is the focused one or the last shown.
   - Times in boxes count from `view.clock()`, which reads `RAPTORPACK_TEST_CLOCK` in tests.
8. **Sidecar keys and the page.** Session keys as v3: up/down run `select` (Approach 4), PgUp/PgDn/Home/End and the wheel scroll (`self.state.scroll`, clamped to the rows), `[`/`]` pick a box, `z` folds it, Enter focuses, `,` opens the page. A 1 s redraw ticker runs while the shown turn or a subagent runs, as v3's `M.running`. The gear's row is kept in `self.cache.gear_row` (the clock row, gone once it scrolls off), not assumed to be row 1. `tabs.lua` keeps v3's rule of one empty row under the tab bar (the bar shows only with two or more tabs, so in this stage only tests see it). The page draws `data.settings` and runs `cli.run({"settings","set",key,value})`; an error shows as the 4 s toast. Each item row carries `row.item`, so a click finds its item whatever notes sit between.
9. **Cleanup folded in.** `internal/ui` (with `box.go`) and the plugins' drawing code stay until stage 2b: they are woven into the tasks plugin's keys and actions, and 2b replaces them with Lua tabs. `internal/session` is the snapshot's data and stays whole. `internal/dashboard/data.go` stays for stage 5. Docs drop `session_follow` and `session_snapshot`, say that uninstall closes the sidecars, and the task-list texts stop naming `raptorpack plugin-run tasks login` and `import-client`. The `talk.isUser` / `onlySidecars` decision is left for stage 3.

## Testing

```sh
make check                 # go vet, golangci-lint, go test -race ./..., plugins test.sh, node hooks, check-lua-lint
make check-lua-lint STYLUA=~/.rokit/tool-storage/johnnymorganz/stylua/2.6.0/stylua   # luacheck is skipped: not installed
go test -race ./internal/config/... ./internal/cli/... ./internal/daemon/... ./internal/session/... ./internal/transcript/... ./internal/agent/...
go test ./internal/daemon -run TestSnapFixtures -update   # regenerate testdata/snap/*.json (review the diff)
UPDATE=1 make check-server # regenerate the Lua goldens (review the diff)
make check-server          # throwaway Rex Server 1.1 (TZ=UTC): Lua tests, box goldens, fed-snapshot smoke, settings page, timing
make check-e2e             # throwaway Rex + real daemon + stub agents with made-up transcripts, guard on real agents
make check-flaky           # check-server and check-e2e twice each, fails on any failure
make check-isolated        # check, check-server and check-e2e with HOME=/var/root and a wrong REX_SERVER
```

- Go unit tests for every adapter, settings and `select` change, using v3's testdata where it adds a case.
- Contract fixtures in `testdata/snap/*.json` that `TestSnapFixtures` must produce byte for byte. Lua goldens at 40 and 24 columns for each box (`testdata/snap/boxes/<box>_<fixture>.w40.txt`, `.w24.txt`) and for each whole screen (`testdata/snap/<fixture>.w40.txt`, `.w24.txt`).
- `make check-server` passes at the end of every task; parallel tasks never share a file, goldens included.
- Timing: a new seq of `big.json` is drawn in under 400 ms (worst of 5) in `check-server`.
- Hermetic: a throwaway Rex Server only, stub agents in `$N/bin` behind `no_real_agents` in `tools/test-e2e.sh`, `HOME=$N/h`, no real agents and no real Google or Apple providers (no Changes or Tasks code runs in this stage).

## Tasks

| Task | Depends on |
| --- | --- |
| 1 Settings registry | none |
| 2 `settings` CLI | 1 |
| 3 Settings in snapshots | 1, 2 |
| 4 `select` verb | 3 |
| 5 v3 transcript checks | none |
| 6 v3 adapter checks, blank model | 4 |
| 7 Lua format and theme | none |
| 8 Contract fixtures and goldens | 3, 5, 6, 7 |
| 9 Agent box | 8 |
| 10 GATE and PLAN | 8 |
| 11 AGENTS and OPEN | 8 |
| 12 Receipt and LOG | 8 |
| 13 View swap | 9, 10, 11, 12 |
| 14 Sidecar keys | 4, 13 |
| 15 Settings page | 14 |
| 16 Fed smoke and timing | 15 |
| 17 End-to-end | 16 |
| 18 Verify | 17 |
| 19 Docs | 18 |

Waves: {1, 5, 7} → {2} → {3} → {4} → {6} → {8} → {9, 10, 11, 12} → 13 → 14 → 15 → 16 → 17 → 18 → 19.

### Task 1: Settings registry in config

**Files:**
- Create: `internal/config/items.go`, `internal/config/items_test.go`
- Modify: `internal/config/config.go`

**Depends on:** none

- [x] Rename `defaults()` to the exported `Defaults()` and update its callers in the package.
- [x] Add `Item` (JSON keys as in Approach 3) and `Items(c Config) []Item` with "Auto-show sidecar" (`sidecar.auto_show`, `bool`) and "Width" (`sidecar.width`, `int`, min 10, max 90, step 5, note "applies to new sidecars"), in that order, values from `c`.
- [x] Add `Parse(key, text string) (any, error)`: `bool` takes `true`/`false`/`on`/`off` and returns a `bool`; `int` takes a whole number in range and returns an `int`. An unknown key or a bad value gives an error that names the key and what it takes.
- [x] Add `Get(c Config, key string) (Item, bool)`.
- [x] Tests: `Items(Defaults())` values and order; `Parse` table (good, out of range, not a number, unknown key) with the returned types; `Get` of a known and an unknown key; the JSON of an item.
- [x] run tests - must pass (`go test -race ./internal/config/...`)

### Task 2: `raptorpack settings get|set|list`

**Files:**
- Create: `internal/cli/settings.go`, `internal/cli/settings_test.go`
- Modify: `internal/cli/cli.go`, `internal/cli/cli_test.go`, `internal/wire/wire.go`, `internal/wire/wire_test.go`

**Depends on:** Task 1

- [x] Add `wire.MethodSettingsChanged = "settings_changed"` (no params, empty reply).
- [x] Add `settings list` (JSON array of `config.Items(config.Load(...))`), `settings get <key>` and `settings set <key> <value>` (`config.Parse`, then `config.Set[bool]` or `config.Set[int]` by a type switch on the parsed value, then print the item as JSON). After a set, call `MethodSettingsChanged` on the daemon with a 300 ms limit and ignore a missing daemon or one of another version. Usage errors exit 2; a broken settings file exits 1 with its error.
- [x] Register `settings` in `commands()` and take it out of the removed list in `TestHelpLeavesOutRemovedCommands`.
- [x] Tests (with `testenv.Isolate`): `list` on no file gives the defaults; `set sidecar.width 35` changes only that line of a file with comments; `set sidecar.auto_show off` writes `false`; `set sidecar.width 95` and `set nope 1` exit 2 and leave the file alone; `get` after `set`; a fake daemon socket receives `settings_changed` once; no daemon still exits 0.
- [x] run tests - must pass (`go test -race ./internal/cli/... ./internal/wire/...`)

### Task 3: Snapshots carry the settings, and followers see each change

**Files:**
- Modify: `internal/session/snapshot.go`, `internal/session/snapshot_test.go`, `internal/daemon/follow.go`, `internal/daemon/follow_test.go`, `internal/daemon/snapfeed.go`, `internal/daemon/snapfeed_test.go`, `internal/daemon/sidecar.go`, `internal/daemon/sidecar_test.go`, `internal/daemon/daemon.go`

**Depends on:** Task 1, Task 2

- [x] Add `Settings []config.Item` (`json:"settings,omitempty"`) to `Snapshot`, cut by `MarshalJSON` like the other texts.
- [x] Add `settings.cached()` in `daemon.go`: the last loaded `config.Config`, loading once if nothing is loaded yet. Pass it to `newSnapfeed`, which gives each `newFollower` a `settings func() config.Config`.
- [x] In `follower.snapshot()`, set `s.Settings = config.Items(f.settings())` before the `m == nil` return; in `publish()`, copy `Settings` into the oversized fallback.
- [x] In `follower.step`, compare `config.Items(f.settings())` with `f.sentSettings` (set in `publish`) and set `dirty` when they differ, in the run goroutine only.
- [x] Keep each `feeding`'s follower and add `snapfeed.refresh()`, which calls `wake(f.woken)` for every follower. Add `refresh()` to `sidecarFeed` (no-op in `noFeed`). In `sidecars.handle`, answer `MethodSettingsChanged` with `settings.load()` then `feed.refresh()`, and call `feed.refresh()` after `MethodSidecarAutoShow` saves a value.
- [x] Tests: a feed's snapshot has the two items with the file's values, also for a tab with no agent; the oversized fallback keeps them; after `config.Set` and a `settings_changed` call the next snapshot (new seq) has the new width within 1 s; after a hand edit and a `settings.load()` with no call, it shows within one poll; `sidecar_auto_show` with `on: false` sends a new snapshot; all under `-race`.
- [x] run tests - must pass (`go test -race ./internal/session/... ./internal/daemon/...`)

### Task 4: `raptorpack select --sidecar <block> --agent <block>`

**Files:**
- Create: `internal/cli/select.go`, `internal/cli/select_test.go`
- Modify: `internal/cli/cli.go`, `internal/wire/wire.go`, `internal/wire/wire_test.go`, `internal/daemon/follow.go`, `internal/daemon/follow_test.go`, `internal/daemon/snapfeed.go`, `internal/daemon/sidecar.go`, `internal/daemon/sidecar_test.go`

**Depends on:** Task 3

- [x] Add `wire.MethodSidecarSelect = "sidecar_select"` with `wire.SidecarSelect{Sidecar, Agent string}` (JSON `sidecar`, `agent`), empty reply.
- [x] Bring back the follower's pin from before `63b65bd`: `mu`, `pinned`, `pin(block)` with `wake(f.woken)`, and `sessiontab.Select(list, pinned, focused, last)` in `look`. Also keep the focused block at pin time; `look` drops the pin when the agent is gone or the tab's focused pane is no longer that block.
- [x] Add `snapfeed.pin(sidecar, agent) bool` (false for an unknown sidecar) and `pin` on `sidecarFeed`; `sidecars.handle` answers `MethodSidecarSelect`, with `bad_params` for empty fields and `no_agent` "no sidecar <block>" when the feed has none.
- [x] Add `runSelect` in `select.go` on the model of `focus.go` (usage `raptorpack select --sidecar BLOCK --agent BLOCK`, exit 2 without both, exit 1 with the daemon's error or another version) and register it in `commands()`.
- [x] Tests: the pin cases of `TestFollowFocusAndPin` back (pinned member shown while another is focused; the pin ends when the agent leaves; it ends when the focus moves to a third pane; a pin of a block not in the tab is ignored); the handler for a known and an unknown sidecar; `select` against a fake daemon socket sends the params; missing flags exit 2; no daemon exits 1.
- [x] run tests - must pass (`go test -race ./internal/cli/... ./internal/wire/... ./internal/daemon/...`)

### Task 5: Port v3's transcript checks to Go

**Files:**
- Create: `internal/transcript/v3_test.go`, `testdata/snap/src/claude/session.jsonl`, `testdata/snap/src/claude/session/subagents/agent-a77.jsonl`, `testdata/snap/src/claude/session/subagents/agent-a77.meta.json`, `testdata/snap/src/claude/docs/plans/20261202-tabs.md`, `testdata/snap/src/codex/rollout.jsonl`
- Modify: `internal/transcript/claude.go`, `internal/transcript/claude_tools.go`, `internal/transcript/codex.go`, `internal/transcript/plan.go`, `internal/transcript/activity.go` (only where a ported check fails)

**Depends on:** none

- [x] Copy v3's made-up Claude session (with its subagent and plan file) and Codex rollout byte for byte into `testdata/snap/src/`. This is their only copy; `v3_test.go` reads them from `../../testdata/snap/src/`, and `internal/transcript/testdata` stays as `TestCases` wants it.
- [x] Port v3 `test_transcripts.lua` checks to `v3_test.go`:
  - gate: total, allowed verdicts, file family, the first check; a subagent's check counted and marked `sub`;
  - plan step: name `20261202-tabs`, `3/6`, state `running`, task 1 `done`; task 2 `running` while the subagent runs and `waiting` once it is quiet (fixed `now`);
  - OPEN in `State`: `ExitPlanMode` leaves the plan waiting with title "Tabbed panel"; a plan, question, todo or task whose input isn't a string is skipped in `claude_tools.go` and the rest stay; questions keep a fixed order by tool id (v3's `Num?|Str?` case; Go's ids are always strings, so test the order only);
  - timings and usage from both samples: `title`, `branch` (never `HEAD`), `mode`, `requests`, `worked_ms`, `context`, `compactions`, the recorded window and limits, `effort`, `model`, and the turn's `at` and `ms`.
- [x] v3's agy, pi, opencode and cursor samples are already Go cases in `internal/transcript/testdata/<agent>`; add one there (`.jsonl` and `.json`) only for a v3 check that no Go case covers.
- [x] Fix every Go parser difference the checks show, unless Go is already more complete; then say why in the test's comment.
- [x] Test: the existing `TestCases` still pass unchanged.
- [x] run tests - must pass (`go test -race ./internal/transcript/...`)

### Task 6: Port v3's adapter checks to Go, and the blank model

**Files:**
- Modify: `internal/agent/claude_test.go`, `internal/agent/codex_test.go`, `internal/agent/agy_test.go`, `internal/agent/pi_test.go`, `internal/agent/opencode_test.go`, `internal/agent/cursor_test.go`, `internal/session/snapshot.go`, `internal/session/snapshot_test.go`, `internal/daemon/follow.go`, `internal/daemon/follow_test.go`

**Depends on:** Task 4

- [x] Port v3 `agents/test.lua` checks (`/Users/evgeny.golubev/Sites/utils/raptorpack3/agents/test.lua`) on each adapter's session (name, model and label, effort, mode, window, used, limits with `resets_at`), adding only cases Go doesn't have yet. An adapter file changes only if a ported check fails; then add it to this task's commit and say why.
- [x] Claude: test that `busy` is working, `idle` is idle, and another status (`waiting`) stays unknown.
- [x] Fix the blank model: a model label of only spaces falls back to the model, in `Fill` (`strings.TrimSpace` before `cmp.Or`, also for a blank adapter model against the transcript's) and in `member.snapshot()`.
- [x] Tests: `TestFill` cases for the blank label, effort stripping, limits taken from the session before the recorded ones, and `waitingQuestions` giving "Plan awaiting approval: Tabbed panel"; a follower test where a member with a blank label shows its model in MEMBERS.
- [x] run tests - must pass (`go test -race ./internal/agent/... ./internal/session/... ./internal/daemon/...`)

### Task 7: Lua format helpers and theme colours

**Files:**
- Create: `lua/raptorpack/test_format.lua`
- Modify: `lua/raptorpack/format.lua`, `lua/raptorpack/theme.lua`

**Depends on:** none

- [x] Copy from v3 `format.lua` every helper the v3 boxes, view, sidecar and settings page call that stage 1 lacks: `colours.grey` and `colours.mint`, `pad`, `level`, `percent`, `efforts`, `id_at`, `clip`, `flow`, `wrap`, `span`, `tokens` (412k, 1.0M), `duration` (`1h 12m`, `23m`), `time_left` (`2h10m`, `3d3h`) and `clock`. Skip `model_name` (Go sends the shown model) and the gauge (local to v3 `box_main.lua`).
- [x] `box_state(id, folded, focus)` and `section`'s `box.focus` reverse the title, as v3, keeping the output the same without `focus`.
- [x] Add each kind's `agent` colour to `theme.lua`, from v3 `/Users/evgeny.golubev/Sites/utils/raptorpack3/agents/*.lua`.
- [x] Tests in `test_format.lua`: each helper's table of values, a focused title, folded and narrow headings unchanged from stage 1; the stage 1 goldens unchanged.
- [x] run tests - must pass (`make check-server`)

### Task 8: Contract fixtures from the Go builder

**Files:**
- Create: `internal/daemon/fixtures_test.go`, `testdata/snap/{claude_session,codex_limits,open_items,error_reading,big}.json` (generated), `testdata/snap/{claude_session,codex_limits,open_items,error_reading,big}.w40.txt` and `.w24.txt` (goldens)
- Modify: `internal/daemon/snapfeed_test.go`, `testdata/snap/{one_agent,two_agents,no_agents,long_names}.json` (the `settings` field), `tools/testlib.sh`

**Depends on:** Task 3, Task 5, Task 6, Task 7

- [x] Move `TestSnapFixtures` and `snapFixture` from `snapfeed_test.go` to `fixtures_test.go`, keeping the four fixtures and `names.json` (only `Settings: config.Items(config.Defaults())` is added to them).
- [x] Add a builder as Approach 6: read a sample from `../../testdata/snap/src/` with `transcript.NewReader` and its subagents with `NewAgentReader`, run `state.PlanView(root, running, working, now)` at the sample's own fixed `now`, `Fill` a `Snapshot`, set `Plan` and `Agents` (lanes sorted by `Start`) as `follower.snapshot()` does, move every time by `golden − now` (golden 1798018200), then add a fixed member list, `repo`, `branch` and the default settings.
- [x] Add fixtures:
  - `claude_session` (gate, plan, one running subagent, log, receipt, two members so MEMBERS shows);
  - `codex_limits` (codex with 5h/7d limits at golden + 2h10m and + 3d3h, effort, mode, `worked_ms`, compactions);
  - `open_items` (questions, a plan approval and tasks, no turn);
  - `error_reading` (`error` and `reading: 40`);
  - `big` (300 log entries, 400 checks, 50 subagents; built in code at the golden clock).
- [x] Start the throwaway Rex Server with `TZ=UTC` in `tools/testlib.sh` `start_server`, so the Lua clock (2026-12-23 09:30) is the golden clock and `os.date` is fixed.
- [x] Draw the new fixtures' whole-screen goldens with the stage 1 view (`UPDATE=1 make check-server`); the stage 1 goldens stay byte for byte.
- [x] Test: without `-update` every fixture matches byte for byte, and every fixture's `data` decodes back into a `Snapshot`; `claude_session`'s subagent is running at the golden clock.
- [x] run tests - must pass (`go test -race ./internal/daemon/...` and `make check-server`)

### Task 9: Lua agent box

**Files:**
- Create: `lua/raptorpack/test_box_main.lua`, `testdata/snap/boxes/main_*.w40.txt`, `testdata/snap/boxes/main_*.w24.txt` (goldens)
- Modify: `lua/raptorpack/box_main.lua`

**Depends on:** Task 8

- [x] Add `M.box(data, cols, folded, focus)`, a port of v3 `box_main.lua` to the flat snapshot, next to `M.main`, which `view.lua` keeps calling until Task 13: section title `model · main` with the state on the right (`M.state` as today) and `row.box = "main"`, then the session title, `⎇ branch` in `theme.of(kind).clock`, effort bar and `mode`, `N req · worked`, the ctx bar with `context/window` and `⟲ compactions`, and each limit with its percent and time left from `resets_at`. No name row, as v3.
- [x] Show `reading N%` as a dim row while `data.reading` is set.
- [x] Tests: goldens at 40 and 24 columns from `claude_session`, `codex_limits` and `long_names`; a folded `main`; no limits row without limits; no row wider than `cols`; the whole-screen goldens unchanged.
- [x] run tests - must pass (`make check-server`)

### Task 10: Lua GATE and PLAN boxes

**Files:**
- Create: `lua/raptorpack/box_gate_plan.lua`, `lua/raptorpack/test_box_gate_plan.lua`, `testdata/snap/boxes/gate_*.w40.txt`, `testdata/snap/boxes/gate_*.w24.txt`, `testdata/snap/boxes/plan_*.w40.txt`, `testdata/snap/boxes/plan_*.w24.txt` (goldens)

**Depends on:** Task 8

- [x] Port v3 `M.gate(data, cols, folded, focus)`: `GATE · permissions`, `N checks` on the right, the sparkline of the latest checks (`⣿` allowed, `✗` denied, a subagent's in its own style), then the verdict and family counts.
- [x] Port v3 `M.plan(data, cols, accent, folded, focus)`: `PLAN`, the `▰▱` gauge with `done/total` and the phase, then the task rows that v3's `plans.shown` picks; port `plans.shown` (from `rex-sidecar/plan.lua:144`) into this module as a local function.
- [x] Each draws nothing when its data is missing or empty.
- [x] Tests: goldens from `claude_session` and `big` at 40 and 24; folded summaries as v3; `plans.shown`'s table (done, running, waiting tasks; more tasks than fit); a denied check shows `✗`.
- [x] run tests - must pass (`make check-server`)

### Task 11: Lua AGENTS and OPEN boxes

**Files:**
- Create: `lua/raptorpack/box_agents_open.lua`, `lua/raptorpack/test_box_agents_open.lua`, `testdata/snap/boxes/agents_*.w40.txt`, `testdata/snap/boxes/agents_*.w24.txt`, `testdata/snap/boxes/open_*.w40.txt`, `testdata/snap/boxes/open_*.w24.txt` (goldens)

**Depends on:** Task 8

- [x] Port v3 `M.agents(data, cols, now, colour, folded, focus)` for subagents only: `AGENTS · N running`, the total on the right, the subagents as swimlanes on one time axis from `start` to `last` (or now while running), running ones first, up to 5 rows, `━` live and `─` done, and the time each took; colours from `theme.of`. A subagent counts as running as Go's `AgentRunning` (not finished, and heard from within 300 s).
- [x] Port v3 `M.open(data, cols, folded, focus)` without held requests: questions (wrapped, shown whole), then tasks with their status mark; the count on the right.
- [x] Tests: goldens from `claude_session`, `open_items` and `big` at 40 and 24; a quiet unfinished subagent isn't running; more than 5 subagents keep the running ones; empty data draws nothing.
- [x] run tests - must pass (`make check-server`)

### Task 12: Lua receipt and LOG boxes

**Files:**
- Create: `lua/raptorpack/box_turn_log.lua`, `lua/raptorpack/test_box_turn_log.lua`, `testdata/snap/boxes/receipt_*.w40.txt`, `testdata/snap/boxes/receipt_*.w24.txt`, `testdata/snap/boxes/log_*.w40.txt`, `testdata/snap/boxes/log_*.w24.txt` (goldens)

**Depends on:** Task 8

- [x] Port v3 `M.receipt(data, cols, now, accent, folded, focus)` from `turn`, `tests_*` and `failed*`: the turn time, or a spinner and the time so far while it runs (`at` without `ms`), stopped, agents, edits, errors, the latest tests and failed commands.
- [x] Port v3 `M.log(data, cols, colours, folded, focus)` with its groups, explore summaries, shortened paths, MCP and URL texts, and the entry count on the right; v3's `agents.theme("claude")` becomes `theme.of("claude")`.
- [x] Tests: goldens from `claude_session` and `big` at 40 and 24; a running turn at a fixed clock; a `big` log draws in under 50 ms at 40 columns.
- [x] run tests - must pass (`make check-server`)

### Task 13: Lua view: clock line, MEMBERS and the box order

**Files:**
- Modify: `lua/raptorpack/view.lua`, `lua/raptorpack/test_view.lua`, `lua/raptorpack/box_main.lua`, `lua/raptorpack/test_sidecar.lua`, `tools/test-server.sh`, `tools/test-e2e.sh`, `testdata/snap/*.w40.txt`, `testdata/snap/*.w24.txt` (goldens)

**Depends on:** Task 9, Task 10, Task 11, Task 12

- [x] Clock line as v3: place, clock, then `N needs you · N working · N idle` and the gear; the counts go first when narrow.
- [x] An error row (`! error`) under the banner. MEMBERS only when there are two or more members, with v3's `member_row` (`▸` on `picked or data.selected`, name or kind, model, state, title in the gap, `?N` and ctx %), each row with `row.agent`.
- [x] Then the selected member's boxes: agent box, GATE, PLAN, AGENTS, OPEN, receipt and LOG; with no turn and no gate only AGENTS and OPEN. `rows(env, cols, folded, banner, toast, focus, picked)` returns the rows and the gear's row. Remove `box_main.main` and the `session` box; load the box modules in `test_view.lua`.
- [x] Update `test_sidecar.lua` (fold by the `main` heading, `folded.main`, member click on a `two_agents` MEMBERS row), `smoke_fed_click_focuses` in `tools/test-server.sh` (click a MEMBERS row of `two_agents`) and `smoke_e2e_sidecar` in `tools/test-e2e.sh` (start a second stub agent in the tab and click its MEMBERS row; the pane gets the focus).
- [x] Tests: whole-screen goldens for every fixture at 40 and 24 (the stage 1 ones change where the clock line, MEMBERS and the new boxes do); one member shows no MEMBERS; the counts; `big` draws in under 100 ms.
- [x] run tests - must pass (`make check-server` and `make check-e2e`)

### Task 14: Lua sidecar keys, scrolling, browsing and the ticker

**Files:**
- Modify: `lua/raptorpack/sidecar.lua`, `lua/raptorpack/test_sidecar.lua`

**Depends on:** Task 4, Task 13

- [x] Session keys as v3: up/down pick the next or previous member (wrapping) into `self.cache.picked` and run `cli.run({"select","--sidecar",self.id,"--agent",b})` in a task; `picked` clears once a snapshot's `selected` equals it. PgUp/PgDn/Home/End and the wheel scroll `self.state.scroll`, clamped to the rows; `[`/`]` pick a box (`self.cache.focus`), `z` folds it; Enter runs `select` then `focus --agent` for the picked or selected member. Declare every key v3 declares.
- [x] A click on a MEMBERS row runs `select` then `focus --agent` for it; a heading click folds as today. Errors show the 4 s toast.
- [x] A 1 s ticker redraws while the shown turn runs (`turn.at` without `ms`) or a subagent runs, and stops when nothing runs or the block closes, as v3's `M.running` and `start_ticker`.
- [x] Keep the gear's row from `view.rows` in `self.cache.gear_row` (nil once it scrolls off) and test clicks against it instead of `ev.y == 1`. `tabs.bar` callers keep one empty row under the tab bar when it shows; the gear stays on the clock row without a tab bar.
- [x] Tests (fake rex): up/down wrap at the ends and call `rex.exec.start` with `{BIN, "select", "--sidecar", <id>, "--agent", b}`; scroll clamps; `z` folds the picked box; Enter and a member click start `select` then `{BIN, "focus", "--agent", b}`; a failing select or focus shows the toast; the ticker redraws once a second while a turn runs and stops after it ends; a gear click after a scroll does nothing on row 1; a two-tab fake list draws the empty row.
- [x] run tests - must pass (`make check-server`)

### Task 15: Lua settings page

**Files:**
- Modify: `lua/raptorpack/settings_page.lua`, `lua/raptorpack/sidecar.lua`, `lua/raptorpack/test_sidecar.lua`
- Create: `lua/raptorpack/test_settings_page.lua`, `testdata/snap/boxes/settings_claude_session.w40.txt`, `testdata/snap/boxes/settings_claude_session.w24.txt` (goldens)

**Depends on:** Task 14

- [ ] `settings_page.rows(page, items, cols)` draws `data.settings` as v3: a `SETTINGS` section, `▸` on the selected row, the label left and the value right (`on`/`off`, `35%`), each item's note, then "Space toggles · ←→ change · Esc back". Each item row has `row.item = i`. Without `data.settings` it shows "Settings show once the daemon answers".
- [ ] `settings_page.change(item, how)` returns the new value text or nil: `bool` flips; `int` steps by `step` within `min`/`max` (a click steps up and wraps, as v3).
- [ ] In `sidecar.lua`, page keys up/down, space/enter, left/right and Esc, and a click on a row with `row.item`, run `cli.run({"settings","set",key,value})` in a task. An error shows the toast. The value on screen changes only with the next snapshot.
- [ ] Tests: goldens from `claude_session`'s settings at 40 and 24; `change` table for each kind; a click on the item row (below a note) and a space start `{BIN, "settings", "set", "sidecar.auto_show", "false"}`; Left at 10% sends nothing; a failing set shows the toast.
- [ ] run tests - must pass (`make check-server`)

### Task 16: Fed-snapshot smoke for the boxes and the timing check

**Files:**
- Modify: `tools/test-server.sh`, `tools/testlib.sh`

**Depends on:** Task 15

- [ ] Check that `testdata/snap/boxes/` has a w40 and w24 golden for each box test (the runner already finds every `test_*.lua`).
- [ ] Fed smoke with the stub `raptorpack`: write `claude_session.json` into the sidecar's snapshot file; the capture equals `claude_session.w40.txt`; a click on the GATE heading folds it; the down key logs `select --sidecar <side> --agent <b>`; Enter on a MEMBERS row logs `select …` and `focus --agent <b>`.
- [ ] Settings smoke: open the page with `,`, press space on "Auto-show sidecar", and `cli.log` gets `settings set sidecar.auto_show false`; with `cli.fail` the toast shows.
- [ ] Timing: write seq N+1 of `big.json` at `t0` and wait for `drawn_seq == N+1`; fail at 400 ms or more, worst of 5.
- [ ] run tests - must pass (`make check-server`)

### Task 17: End-to-end with stub agents that write transcripts

**Files:**
- Modify: `tools/test-e2e.sh`, `tools/testlib.sh`

**Depends on:** Task 16

- [ ] Stub `claude`: before `exec -a claude sleep`, write `$HOME/.claude/sessions/$$.json` (`sessionId`, `cwd`, `status`) and copy `testdata/snap/src/claude/session.jsonl` (with its subagent folder) to `$HOME/.claude/projects/<cwd slug>/<id>.jsonl`, and the plan file under the cwd. All under `$N`. The guard `no_real_agents` runs before and after each smoke, as in stage 1.
- [ ] `smoke_e2e_boxes`: one stub claude tab; the snapshot's `data` has `gate.total > 0` and `plan.name == "20261202-tabs"`; the capture shows `GATE`, `PLAN`, `LOG` and no `MEMBERS`. Start a stub codex in the same tab; `MEMBERS` shows with two rows.
- [ ] `smoke_e2e_select`: in that tab, with claude focused, `raptorpack select --sidecar $SIDE --agent <codex block>` exits 0; the snapshot's `selected` becomes the codex block within 2 s while claude keeps the focus; focusing the codex pane and then the claude pane makes `selected` follow the focus again.
- [ ] `smoke_e2e_settings`: `raptorpack settings set sidecar.width 35` exits 0; the snapshot's `settings` has width 35 with a new seq within 2 s; open the page and the capture shows `35%`.
- [ ] Tests: the stage 1 smokes (`smoke_e2e_sidecar` with its 2-agent click, `smoke_e2e_reconnect`) still pass.
- [ ] run tests - must pass (`make check-e2e`)

### Task 18: Verify acceptance criteria

**Files:** none (read and run only)

**Depends on:** Task 17

- [ ] `make check` is green (go vet, golangci-lint, `go test -race ./...`, Lua lint with the stylua path above, plugins `test.sh`, node hooks).
- [ ] `make check-isolated` and `make check-flaky` are green: two clean runs of server and e2e, timing under 400 ms in both.
- [ ] Every v3 Session box in the table in Context has a Lua module, a unit test and w40/w24 goldens; MEMBERS shows only with two or more members; every box folds; up/down browse without moving the focus; `raptorpack help` lists `settings` and `select`, and `settings list` prints JSON.
- [ ] No Go code for chat, Hub, Dashboard, Pond or setup changed beyond the files this plan lists (`git diff ae6594b --stat`).
- [ ] `git status` in both repos shows that the real `~/.local/state/raptorpack`, `~/.config/raptorpack`, `~/.config/rex`, the real Rex server (no new sessions in `rex list`) and the v3 repo are untouched.

### Task 19: Update documentation

**Files:**
- Modify: `docs/raptorpack/design.md`, `docs/raptorpack/developing.md`, `docs/raptorpack/tasks.md`, `CHANGELOG.md`, `plugins/raptorpack-task-list/README.md`, `plugins/raptorpack-task-list/skills/raptorpack-tasks-setup/SKILL.md`

**Depends on:** Task 18

- [ ] `design.md` "2.5" section: the Session boxes and their order, MEMBERS only with two or more agents, `select` pins the details without moving the focus (and when the pin ends), Enter or a click focuses, fold state is local, `settings get|set|list` and the `settings` list in every snapshot, and that uninstall closes the sidecars before it stops the daemon. Delete the `session_follow` and `session_snapshot` rows (~lines 444 and 492) and their text. Mark the `plugin-run tasks login|import-client` row (~line 120) and the sign-in text (~806-809) as gone until the Tasks tab in stage 2b. Note that the `talk.isUser` / `onlySidecars` decision is left for stage 3, and that Changes and Tasks come in stage 2b.
- [ ] `developing.md`: the box goldens in `testdata/snap/boxes/`, the fixtures built from `testdata/snap/src/` at the golden clock with `TZ=UTC`, the stylua path, and the stub agents that write transcripts in `check-e2e`.
- [ ] `tasks.md`: the import-client and login steps (~lines 187 and 191) say that sign-in comes back with the Tasks tab in stage 2b.
- [ ] `CHANGELOG.md`: a stage 2 entry under 2.5.0 (unreleased): every Session box in Lua, `select`, `settings` back as `get|set|list`, the v3 adapter checks in Go and the blank-model fix; Changes and Tasks tabs in stage 2b; `internal/ui` and the plugins' drawing stay until then.
- [ ] Task-list plugin README and setup skill: stop naming `raptorpack plugin-run tasks login` and `plugin-run tasks import-client`; say that sign-in comes back with the Tasks tab in stage 2b.
- [ ] Test: Markdown links resolve, and `grep -rn 'plugin-run tasks\|session_follow\|session_snapshot' docs/raptorpack plugins` prints only lines that say the command is gone until stage 2b (other `plugin-run` lines describe code that stays until 2b).

## Stage 2b (not in this plan)

Changes, Tasks and Reminders as sidecar tabs, kept in Lua for drawing, with their data from Go:

- Changes: the daemon adds the selected member's git status, scopes and `+N −M` to a snapshot (a `changes` field or its own kind), from `internal/plugins/changes`' data code. A `raptorpack diff --sidecar <block> <path>` verb lets the daemon open the diff split, since Lua opens no blocks.
- Tasks and Reminders: `raptorpack tasks list|add|done|login|import-client` with JSON output, from `internal/plugins/tasks`' data code; tests use only the fake provider, never real Google or Apple.
- The settings registry gets the tab toggles (`plugins`). `internal/plugin`, the plugins' drawing code and `internal/ui/box.go` and `theme.go` are deleted then, and the Go sign-in texts name the new `tasks login`.
