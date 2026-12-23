# RaptorPack 2.5 Stage 3: CHAT, held requests and delivery with the Lua sidecar

**Base commit:** b97c8af

## Overview

Stages 1, 2 and 2b left a Lua sidecar with every Session box and the Changes, Tasks and Reminders tabs. Stage 3 brings back the conversation in the sidecar. Most of the daemon side never left: threads, asks, requests, limits and the store are in SQLite (`internal/threads`, `internal/store`), the daemon delivers through hooks, `codex queue` and the doorbell it types (`internal/deliver`, `internal/daemon/talk.go`, `inbox.go`), and `say`, `ask`, `answer`, `hold`, `cancel`, `read`, `wait` and `who` work. Stage 1 cut only the Go drawing of CHAT and the `view` floats. What is missing:

- **CHAT in Lua.** The window snapshot already carries `data.talk` (`chat`, `earlier`, `held`, `error`). A port of v3's `box_chat.lua` draws it under OPEN.
- **Held requests in OPEN.** OPEN lists the requests the shown agent left to the user. The user answers one (Enter or a click, then a text) or cancels it (`x`). The sidecar runs `raptorpack answer|cancel --sidecar <block> …` through `cli.run`, as every other change.
- **Who the user is.** The 2.0 check looked at the program in a Go sidecar pane. A Lua block has no program, so the daemon now tells the user by the process: a call that names one of its sidecars and was started by RaptorPack's own Lua plugin process (Approach 2). The sidecar's `answer` and `cancel` use the daemon's existing `held_answer` and `held_cancel` methods, which refuse anyone but the user.
- **Tests prove delivery.** Stub agents in the e2e run read what is typed into their pane, answer, hold, run Claude's waiter hook and take `codex queue`. No real agent runs.

The design is agreed and isn't reopened here. Not in this stage: the Hub and its runs in AGENTS (stage 4), the Dashboard with its link in the CHAT title, the Pond and rex-resume (stage 5), setup and the import of v3's chat store (stage 6).

## Context

Go side (worktree `/Users/evgeny.golubev/Sites/utils/raptorpack-hybrid`, module `github.com/evgeny-golubev/raptorpack`)

- `internal/session/chat.go`: `Talk{Error, Chat []ChatLine, Earlier, Held []Held}`, `ChatLine{Post, Reply, From, To, Asked, State, At, Text}`, `Held{Request, Name, From, Why}`, `SetChat(threads)` (newest thread last, at most `maxChat` = 30 lines, each text on one line, masked and cut to `maxText` = 300 bytes), `NewHeld`, `ChatName` (24 columns), the state `away`. `snapshot.go` (~115-138, ~296-300) caps `Talk` in `MarshalJSON`. The Go drawing (`chatBox`, `chatRow`, `StateStyle`) was deleted in stage 1 (`git show 104ae81:internal/session/chat.go`); it also moved the nearest question in front when the kept lines start with two replies.
- `internal/daemon/follow.go`: `talk.inTab` (~370-420) builds `tabTalk` with `SetChat(Latest(user, 0, talkThreads))`, `asked` per block and up to `MaxHeld` held requests of the whole tab. `snapshot()` (~716-720) sets `Member.Name`, `Member.Asked` and `s.Talk`.
- `internal/daemon/talk.go`: `caller` (~337) makes a talker from `c.hello.Block` and `c.pid`; with no block it returns `unknown` at once (~341). `isUser` (~385) looks the block up in `onlySidecars` (label prefix `Sidecar: `, `sidecar.go:251`) and asks Rex for the block's `process`, which a Lua block doesn't have. `handle` (~244) serves `held_answer` and `held_cancel` (`answerHeld`, `cancelHeld`, ~442-466): `mayDecide` refuses every caller but the user ("only a sidecar that RaptorPack opened can speak for you, so nothing was changed") and every request that isn't `held`. Plain `talk_answer` saves an unknown caller's answer as `unknown` (`threads/requests.go` ~149). Tests: `talk_test.go` ~378-484 (`d.opens` ~395 and `TestTheUserDecides` ~406 register label-only sidecars and use `SetProcess`; the `login` table ~479), `uistate_test.go:117` (`onlySidecars`). `flavoredSidecars` (`sidecar.go:225`) finds blocks of flavor `dev.raptorpack.sidecar` in `ui.json`.
- `internal/daemon/model.go` (~300-315): the model calls `session.bootstrap` and `server.version`; it doesn't call `server.status`. `rex.ServerStatus` (`internal/rex/types.go:85`) has only `InstanceID`. `rextest/server.go` answers `server.status` (~456) with `serverStatus()` (~512): no `plugins`.
- `internal/cli/talk.go`: `newTalk` and `parse` hold the shared flags; `talkDial` puts `$REX_BLOCK` into the hello and starts a daemon when none runs; `call` retries every 100 ms for `talkLimit` (20 s) while `daemonAway` (which includes `ErrNotRunning`); `waitOnce` calls `talkDial` itself. `reply` (answer, hold) and `text` (~134) read stdin when the text is missing or is `-`. `select` and `focus` use `callDaemon`, which fails at once without a daemon.
- `internal/deliver/deliver.go` (~96): after a typed line a pane rests for `cooldown` = 10 s, and a typed line waits up to `patience` = 10 s for hooks.
- `internal/threads`: `limits.go` (3 hops, 30 new requests a minute, 20 open, 30 wake-ups an hour, 200,000 bytes), `requests.go` (`Cancel` refuses another's request unless the caller is the user, ~173), `members.go`, `threads.go`. `internal/deliver`: `routes.go`, `doorbell.go` (`ring`, `typeLine`, `ready`, `unfocused`), `codex.go`, `frame.go`. `internal/hook`: `hook.go`, `wait.go` (Claude's waiter). All have Go tests and stay.
- `internal/daemon/fixtures_test.go`: `TestSnapFixtures -update` writes `testdata/snap/*.json` at the golden clock 1798018200; `later` holds `changes_repo`, written after the others so their seqs stay.

Lua side

- `lua/raptorpack/view.lua`: `boxes()` (~145) draws the agent box, GATE, PLAN, AGENTS, OPEN, receipt and LOG; with no turn and no gate, AGENTS and OPEN. `members_box` marks rows with `row.agent`.
- `lua/raptorpack/box_agents_open.lua`: `M.open(data, cols, folded, focus)` (~114) lists questions and tasks.
- `lua/raptorpack/sidecar.lua`: `run_cli` (~292) runs verbs one after another in one queue and toasts errors; `ask_add` (~180) calls `self:input` outside `pcall` and toasts a hint when Rex refuses; `move` (~362) wraps through the members with `select`, and returns at once with fewer than two; `session_keys` (~501); the click handler (~807) focuses a MEMBERS row.
- `lua/raptorpack/cli.lua`: `run(argv, opts)` with `TIMEOUT` 10 s and `DIFF_TIMEOUT`. `bin` takes `$RAPTORPACK_BIN`, else `<snapdir>/bin`, else the login `PATH`.
- Tests: `test_sidecar.lua` loads its modules from a fixed `modules` list (~13-29) and drops them after each test. `test_view.lua` draws every `testdata/snap/*.json` against `.w40.txt` and `.w24.txt`; box goldens in `testdata/snap/boxes/<box>_<fixture>.w40.txt`. `tools/test-server.sh` feeds snapshots by hand with a stub `raptorpack` that logs to `$N/cli.log` and fails while `$N/cli.fail` exists. Its captures are plain text, without styles. `smoke_box_goldens` (~176) checks that each box in its list has goldens. `tools/test-e2e.sh` runs the real daemon with stub `claude` and `codex` (`exec -a "$N/bin/<agent>" /bin/sleep`) and the `no_real_agents` guard (`AGENTS`, `gh`, `osascript`, `security`).
- v3 reference (read-only, `/Users/evgeny.golubev/Sites/utils/raptorpack3/raptorpack`): `box_chat.lua` (`row_of`, `chat`, `state_style`; `M.talk` and `one_line` are done by Go here, and `held_of` parses `"held:N"` ids that v3 shared with Hub runs), `test_box_chat.lua`, `box_agents_open.lua` `M.open` (~173, held rows with `row.held`, the selected one reversed), `view.lua` `turn_boxes` (~117, CHAT under OPEN), `sidecar.lua` `answer_held`, `cancel_held` (~396-438), the `x` and `enter` keys (~520-545) and the click on a held row (~741).
- Rex Server 1.1 runs a Lua plugin in its own process, a child of the server: `rex __internal lua-plugin --root=… --file=<config>/extensions/raptorpack/init.lua --endpoint=…`, with no terminal. `server.status` lists it in `plugins[]` as `{name = "raptorpack", pid = …}` (`raptorpack3/tools/test-server.sh` ~185). A pane's program is a direct child of the server with a terminal (for example `/bin/zsh -f -i` on `ttys000`, or Hub's `hub-exec.sh`), not under `login`. Checked on a throwaway server for this plan, see Approach 2.
- Stage 1 to 2b findings that still hold: Lua blocks make only read-only Rex calls; `session.view` answers 409 from a block; Rex calls fail inside `pcall`; Rex refuses `detach = true`. **Rex Server 1.1 blocks a block's key and draw handlers while a Lua task waits on a process** (design.md, "Stage 2b", Tasks and Reminders): there is no way around it.

## Approach

1. **The daemon stays.** Threads, asks, requests, delivery and limits stay in SQLite and in Go as they are. This stage changes three things in Go: who the user is (2), a `--sidecar` flag on `answer` and `cancel` (3), and one rule in `SetChat` (5). No new snapshot field; `snap.Schema` stays 1.
2. **`talk.isUser` and `onlySidecars`.** Decision: the user is a talk call that
   - names in its hello a block that `flavoredSidecars` finds in `ui.json` (a sidecar this daemon opened or took over),
   - comes from a process whose parent is RaptorPack's Lua plugin process: the `pid` of the `raptorpack` entry in `server.status` `plugins[]`, and
   - has no terminal (`ps -o tty=` gives `??`).

   The throwaway-server check for this plan (Rex Server 1.1, `tools/testlib.sh`'s `start_server`) showed the plugin's `daemon --ensure` running as `raptorpack` (no terminal, no `$REX_BLOCK`) under `rex __internal lua-plugin --file=…/raptorpack/init.lua` (no terminal), itself a child of `rex server run`. `server.status` gave `raptorpack` with that same PID. The pane shell was the server's direct child on `ttys000`. So a check against the server's PID would refuse every real sidecar call and could let a pane through: a pane's program is a child of the server, and it can drop its terminal. Only the plugin process starts the sidecar's commands, and no pane or shell child can have it as its parent.

   The model keeps the plugin's PID under `m.mu`. It reads `server.status` when it has none, and once more when a caller's parent doesn't match, since `rex config reload` restarts the plugin with a new PID without a new connection. Without a PID nobody is the user, so a Rex that doesn't list the plugin fails closed. The caller's parent and terminal come from one `ps -o ppid=,tty= -p <pid>`. `onlySidecars` and the `process` call go.

   Not covered, as before: an agent that runs Lua in the server with `rex do`, an agent that types into the sidecar with Rex, and an agent that changes which program the sidecar runs. `cli.bin` takes `$RAPTORPACK_BIN` or `<snapdir>/bin`, both writable by any program of the same user, and the plugin then runs that program with no terminal as its child.
3. **`--sidecar BLOCK` on `answer` and `cancel` only.** Decision: the flag isn't on `ask`, `say`, `hold`, `read`, `wait` or `who`, which the sidecar never runs (and `waitOnce` dials on its own). With `--sidecar`:
   - BLOCK goes into the hello instead of `$REX_BLOCK` (the plugin's processes have none);
   - `answer` calls `wire.MethodHeldAnswer` and `cancel` calls `wire.MethodHeldCancel`, so an answer that isn't the user's is refused, not saved as `unknown`;
   - the call dials once with `start=false` and doesn't retry: no daemon is an error at once, as for `select`. One round trip is capped at 3 s (`sidecarTalkLimit`). The sidecar's own `daemon --ensure` deals with a missing daemon;
   - the text is the argument after the number, taken as it is, `-` too; it never comes from stdin. The sidecar puts `--` before the number, so a text that starts with `-` stays a text.
4. **What the sidecar runs.** Decision: only `answer --sidecar <block> -- N TEXT` and `cancel --sidecar <block> -- N`, on held requests, as v3. `say`, `ask`, `hold`, `read`, `wait` and `who` stay the agents' verbs; the e2e checks them with stub agents. The sidecar never runs `read` or `wait`: what it shows comes in the snapshot. YAGNI: no "ask from the sidecar".
5. **CHAT.** `box_chat.lua` is a port of v3's drawing (`row_of`, `chat`, `state_style`). v3's `held_of` stays out: `row.held` and the selection hold the request number itself. Go already builds the lines: the order, `↳` replies, `for <name>` with several asked, `away`, the 30-line cap, `earlier`, masking and one-line texts.
   - Box id `chat`, teal, foldable like the others. The title's right side is `+N earlier` when lines were left out. No Dashboard link until stage 5.
   - `talk.error` shows as a red `✗` row in the box, as the 2.0 Go box did.
   - Decision: CHAT goes under OPEN, as v3, not under MEMBERS as 2.0's design said. With no turn and no gate: AGENTS, OPEN, CHAT.
   - CHAT is the tab's, not the shown member's, and shows only with lines or an error.
   - `SetChat` takes v3's rule: when the kept lines start with two replies, the nearest question before them takes the first one's place, so a cut thread still shows what was asked.
6. **Held requests in OPEN.** `talk.held` holds the whole tab's held requests (at most 10). OPEN shows those whose `name` is the shown member's `name`, first, as `? <name> holds request N from <from>: <why>`, wrapped. Each row carries `row.held = N`; the selected one is reversed.
7. **Keys and clicks.** Decision, as v3: down from the shown member walks into its held rows, one at a time, with no CLI call; past the last one it picks the next member with `select`. Up walks back. This works with one member too: then up and down only walk the held rows. With no held rows, up and down work as today. The held selection is local; it clears when its row is gone from the snapshot, and when another member is picked by key or click.
   - Enter or a click on a held row asks for the answer with `self:input({title = "Answer request N"})`, outside `pcall`, then runs `answer` through `run_cli`. When Rex refuses the input, the toast says "Answer with raptorpack answer N TEXT".
   - `x` on a held row runs `cancel`.
   - The result shows with the next snapshot, as for `settings set`. A failure shows as the 4 s toast.
8. **Short calls only.** Rex Server 1.1 holds a block's keys and drawing while a task waits on a process. So:
   - every talk call from the sidecar is one daemon round trip: no `--wait`, no `read`, no `wait`, no daemon start, no retry;
   - `cli.TALK_TIMEOUT` is 5 s, above Go's 3 s;
   - the user check reads `ui.json`, the model and one `ps`. It asks Rex (`server.status`) only when the plugin's PID is unknown or doesn't match;
   - the e2e times `answer --sidecar` and `cancel --sidecar`, which run the whole check: each returns in under 500 ms. A `cancel` from the sidecar's `x` shows as `cancelled` in under 1 s. The fed redraw check stays at 400 ms.
9. **Fixtures shared with Go.** `chat_talk.json` is built by `TestSnapFixtures` from a real store in a temp folder: `threads.Sync` with one tab (`claude-1`, `codex-1`), then `Say`, an ask to both with one answer, an answered ask, a pending one and a held one, at fixed times before the golden clock. It goes through `SetChat` and `NewHeld`, the functions `inTab` uses, and is written in `later` after `changes_repo`, so the other seqs stay. Lua unit tests use it and small inline tables for `error`, `earlier`, `expired`, `failed` and `away`.
10. **Stub agents for delivery.** In `tools/test-e2e.sh`:
    - The stub `codex` becomes a read loop: `exec -a "$N/bin/codex" /bin/bash -c '<loop>'`. It reports idle, and logs every line typed into its pane to `$N/typed.codex`. For a line with `read --request N`, it runs `raptorpack answer N "stub codex got N"`, or `raptorpack hold N "needs the user"` while `$N/codex.hold` exists. Started with `RP_STUB_HOOKS=1`, it runs `raptorpack hook codex session-start` with `{"session_id":"stub-session"}` inside that loop, after the `exec -a`, so the hook finds a `codex` above it, not `/bin/bash`. Called as `codex queue …`, it logs its arguments to `$N/codex.queue` and exits 0.
    - The stub `claude`, started with `RP_STUB_LOOP=1`, keeps its transcript, then runs its loop as `exec -a "$N/bin/claude" /bin/bash -c '<loop>'`. The loop's text has no word `-p` alone, or the waiter takes the process for `claude -p` and ends at once. When `$N/claude.run` appears, it runs the `raptorpack` command in it once, as its own child so the call is `claude-1`'s, writes the output and exit code to `$N/claude.out`, and removes the file. With `RP_STUB_WAITER=1`, it keeps one `raptorpack hook claude wait` running, feeding it `{"session_id":…,"hook_event_name":"Stop"}`, and appends its stderr and exit code to `$N/claude.wake`. Without these variables both stubs work as today, so the stage 2 and 2b smokes don't change.
    - The doorbell is checked by what lands in the stub's pane, never by a real agent.

## Testing

```sh
make check                 # go vet, golangci-lint, go test -race ./..., plugins test.sh, node hooks, check-lua-lint
make check-lua-lint STYLUA=~/.rokit/tool-storage/johnnymorganz/stylua/2.6.0/stylua
go test -race ./internal/rex/... ./internal/daemon/... ./internal/cli/... ./internal/session/... ./internal/threads/... ./internal/deliver/... ./internal/hook/...
go test ./internal/daemon -run TestSnapFixtures -update   # regenerate testdata/snap/*.json (review the diff)
UPDATE=1 make check-server # regenerate the Lua goldens (review the diff)
make check-server          # throwaway Rex Server 1.1 (TZ=UTC): Lua tests, box goldens, fed smokes, timing
make check-e2e             # throwaway Rex + real daemon + stub agents only
make check-flaky           # check-server and check-e2e twice each
make check-isolated        # check, check-server and check-e2e with an unreadable HOME and a wrong REX_SERVER
```

- Every task tests itself, with no human step:
  - Go unit tests, against v2's fake Rex (`rextest`) where Rex is involved;
  - Lua tests fed with the fixed snapshot files that the Go builder writes, goldens at 40 and 24 columns, the golden clock 1798018200 and `TZ=UTC`;
  - fed smokes in `tools/test-server.sh`;
  - e2e in `tools/test-e2e.sh` on a throwaway Rex Server with stub agents only. The e2e smokes are ordered around the 10 s doorbell cooldown of a pane: a second typed line into the same pane waits for it.
- Hook delivery is tested with stub `claude` and `codex` scripts, never real ones. The doorbell is tested by what is typed into a stub's pane.
- Hermetic: never the real `rex` server, HOME, agents, `gh`, Google, Reminders or the Keychain. Go tests start with `testenv.Isolate`; the shell tests keep the fixed `PATH`, unset every `REX_*` variable, and run the `no_real_agents` guard before and after each smoke.
- `make check-server` passes at the end of every task. Parallel tasks never share a file, goldens included. Each task stays under about 500 changed lines and 10 files.

## Tasks

| Task | Depends on |
| --- | --- |
| 1 RaptorPack plugin PID in the model | none |
| 2 The user is the sidecar's own call | 1 |
| 3 `--sidecar` on `answer` and `cancel` | none |
| 4 CHAT fixture and the question rule | none |
| 5 Lua CHAT box | 4 |
| 6 Lua held rows in OPEN | 4 |
| 7 CHAT and held rows in the view | 4, 5, 6 |
| 8 Sidecar keys for held requests | 3, 7 |
| 9 Fed smokes | 8 |
| 10 E2E: stub agents and the doorbell | 2, 3, 7 |
| 11 E2E: hooks, `codex queue` and the user | 8, 10 |
| 12 Verify | 9, 11 |
| 13 Docs | 12 |

Waves: {1, 3, 4} → {2, 5, 6} → 7 → {8, 10} → {9, 11} → 12 → 13.

### Task 1: RaptorPack's plugin PID in the model

**Files:**
- Modify: `internal/rex/types.go`, `internal/rex/types_test.go`, `internal/rex/rextest/server.go`, `internal/daemon/model.go`, `internal/daemon/model_test.go`

**Depends on:** none

- [x] Add `Plugins []Plugin \`json:"plugins"\`` to `rex.ServerStatus`, with `Plugin{Name string; PID int}`.
- [x] `rextest` lists plugins in `server.status`, with a setter so a test can give none, another PID, or a new PID later (a plugin restart).
- [x] `model.pluginPID(ctx, fresh bool) int`: the `raptorpack` entry's PID, kept under `m.mu`. It calls `server.status` when it has none or `fresh` is set, and forgets the PID when the instance changes. 0 when Rex lists no `raptorpack` or the call fails.
- [x] Tests:
  - `server.status` JSON with `plugins: [{"name":"raptorpack","pid":50851}]` decodes;
  - the model reports the fake's PID, calls `server.status` once for two reads, and again with `fresh`;
  - after a plugin restart in the fake, `fresh` gives the new PID;
  - no `raptorpack` entry gives 0;
  - `go test -race` with reads from several goroutines while the model follows.
- [x] run tests - must pass (`go test -race ./internal/rex/... ./internal/daemon/...`)

### Task 2: The user is the sidecar's own call

**Files:**
- Modify: `internal/daemon/talk.go`, `internal/daemon/talk_test.go`, `internal/daemon/sidecar.go`, `internal/daemon/uistate_test.go`

**Depends on:** Task 1

- [x] Rewrite `isUser` as Approach 2: the hello's block is in `flavoredSidecars(t.ui.panes(instance))`, the caller has no terminal, and its parent PID is `t.model.pluginPID(ctx, false)`; on a mismatch, ask once more with `fresh`. Read parent and terminal with one `ps -o ppid=,tty= -p <pid>`, through a func field on `talk` (like `processes`) so tests stub it.
- [x] Delete `onlySidecars` and its test, and the `process` call to Rex.
- [x] Check that `t.model.tab(block)` finds a sidecar block's tab, so the user's calls land in the right tab. If it doesn't, take the tab from the `uiPane`'s `Tab`.
- [x] Update `d.opens` and `TestTheUserDecides`: they record the sidecar with flavor `dev.raptorpack.sidecar` and stub the `ps` func instead of `SetProcess`. Replace the `login` table (~479) with the cases below.
- [x] Tests (fake Rex with a `raptorpack` plugin PID, a sidecar recorded with the flavor):
  - a call naming it, parent the plugin's PID, no terminal: `user`;
  - parent the server's PID, no terminal (a pane that dropped its terminal): `unknown`;
  - parent another PID: `unknown`;
  - parent the plugin's PID, with a terminal: `unknown`;
  - no plugin listed: `unknown`;
  - the plugin restarted with a new PID: the next call is `user` after one `fresh` read;
  - a block with only the `Sidecar: ` label and no flavor: `unknown`;
  - a block of an agent: the agent check as before;
  - `held_cancel` from the user cancels a held request that `claude-1` made; from an unknown caller it is refused with "only a sidecar" and changes nothing.
- [x] run tests - must pass (`go test -race ./internal/daemon/...`)

### Task 3: `--sidecar BLOCK` on `answer` and `cancel`

**Files:**
- Modify: `internal/cli/talk.go`, `internal/cli/talk_test.go`

**Depends on:** none

- [x] Register `--sidecar BLOCK` in `runAnswer` and `runCancel` only, not in `newTalk`. With it, the hello's block is BLOCK, not `$REX_BLOCK`.
- [x] With `--sidecar` (Approach 3): `answer` calls `wire.MethodHeldAnswer`, `cancel` calls `wire.MethodHeldCancel`; the call dials once with `start=false` and no retry, capped at `sidecarTalkLimit` (3 s); the text is taken as it is, `-` too, and a missing text is a usage error (exit 2) without reading stdin.
- [x] The usage lines of `answer` and `cancel` show `[--sidecar BLOCK]`.
- [x] Tests (a fake daemon socket under `testenv.Isolate`):
  - `answer --sidecar block:9 -- 7 "-yes"` sends hello block `block:9` and `held_answer` with request 7 and the text `-yes`;
  - `answer --sidecar block:9 -- 7 -` sends the text `-`;
  - `cancel --sidecar block:9 -- 7` sends `held_cancel`;
  - without `--sidecar`, `answer` and `cancel` send `talk_answer` and `talk_cancel` with `$REX_BLOCK` as before;
  - `hold --sidecar …` and `ask --sidecar …` are usage errors;
  - with no daemon, `cancel --sidecar block:9 -- 7` fails in under 200 ms and starts no daemon (no socket appears);
  - a refusal from the daemon ("only a sidecar …") is printed and exits 1;
  - `answer --sidecar block:9 -- 7` with text on stdin exits 2.
- [x] run tests - must pass (`go test -race ./internal/cli/...`)

### Task 4: CHAT fixture and the question rule

**Files:**
- Modify: `internal/session/chat.go`, `internal/session/chat_test.go`, `internal/daemon/fixtures_test.go`
- Create: `testdata/snap/chat_talk.json` (generated), `testdata/snap/chat_talk.w40.txt` and `.w24.txt` (goldens)

**Depends on:** none

- [x] In `SetChat`: when the kept lines start with two replies, put the nearest earlier question in place of the first one (Approach 5).
- [x] Add `chatTalk(t)` to `fixtures_test.go` as Approach 9, and put it in `later` after `changes_repo`. Members `claude-1` (`block:1`) and `codex-1` (`block:2`). The held request is codex-1's, and `selected` is `block:2`, so OPEN has the held row.
- [x] Regenerate the fixtures. Only `chat_talk.json` is new; the others stay byte for byte.
- [x] Write the whole-screen goldens with `UPDATE=1 make check-server`. They show no CHAT yet; Task 7 rewrites them.
- [x] Tests:
  - `SetChat` with 40 lines whose cut starts with two replies keeps the question first;
  - one that starts with a question is unchanged;
  - `chat_talk.json` has `talk.chat` with a `→ all` note, an ask to two agents, a `pending` line and a `held` line, and `talk.held` with one request with its `why`.
- [x] run tests - must pass (`go test -race ./internal/session/... ./internal/daemon/...` and `make check-server`)

### Task 5: Lua CHAT box

**Files:**
- Create: `lua/raptorpack/box_chat.lua`, `lua/raptorpack/test_box_chat.lua`, `testdata/snap/boxes/chat_chat_talk.w40.txt` and `.w24.txt` (goldens)

**Depends on:** Task 4

- [ ] Port v3's `row_of`, `chat` and `state_style` (Approach 5). `M.chat(talk, cols, folded, focus)` returns no rows without lines or an error; the right side is `+N earlier` when it fits; `talk.error` is a red `✗` row. Leave out `M.talk`, `one_line` and the Dashboard link. Names go through `ChatName`'s rule only for width: Go has cut them already.
- [ ] Tests (port the drawing cases of v3's `test_box_chat.lua`):
  - the `chat_talk` goldens at 40 and 24 columns;
  - `→ all` for a note, `→ codex-1` for one asked, `N agents` when the names don't fit;
  - `↳` replies, the state before the time, yellow for `held` and `away`, red for `failed` and `expired`;
  - `+3 earlier` in the title, dropped when narrow;
  - an `error` alone draws the box with its row;
  - folded shows only the title;
  - a row is never wider than `cols`.
- [ ] run tests - must pass (`make check-server`)

### Task 6: Lua held rows in OPEN

**Files:**
- Modify: `lua/raptorpack/box_agents_open.lua`, `lua/raptorpack/test_box_agents_open.lua`
- Create: `testdata/snap/boxes/open_chat_talk.w40.txt` and `.w24.txt` (goldens)

**Depends on:** Task 4

- [ ] `M.open(data, cols, folded, focus, held, selected)`: held requests first, as v3 (`? <name> holds request N from <from>: <why>`, names on one row), then questions and tasks. Each held row has `row.held = N`; the rows of request `selected` are reversed. The count in the title includes them.
- [ ] Tests:
  - the `open_chat_talk` goldens;
  - with `selected` the held rows are reversed and others aren't;
  - a long `why` wraps and every row of it has `row.held`;
  - a long name is cut with `…`;
  - with no held rows the existing goldens stay byte for byte.
- [ ] run tests - must pass (`make check-server`)

### Task 7: CHAT and held rows in the view

**Files:**
- Modify: `lua/raptorpack/view.lua`, `lua/raptorpack/test_view.lua`, `lua/raptorpack/test_sidecar.lua`, `testdata/snap/chat_talk.w40.txt` and `.w24.txt` (goldens)

**Depends on:** Task 4, Task 5, Task 6

- [ ] Add `"box_chat"` to `test_sidecar.lua`'s `modules` list, before `"view"`, so it loads with the fake `rex` and is dropped after each test.
- [ ] `boxes()` puts CHAT under OPEN (Approach 5), and with no turn and no gate draws AGENTS, OPEN, CHAT.
- [ ] OPEN gets the held requests whose `name` is the shown member's `name` (from `data.members` and `data.selected`), and the selected held request, a new argument of `M.rows`.
- [ ] Rewrite the `chat_talk` whole-screen goldens. Every other whole-screen golden stays byte for byte, since their `talk` is empty.
- [ ] Tests:
  - the `chat_talk` goldens show OPEN with the held row, then CHAT;
  - with `selected` set to `block:1` (claude-1, which holds nothing), OPEN has no held row and CHAT still shows;
  - `M.rows` with a held selection reverses that row;
  - a snapshot with `talk` but no members draws CHAT.
- [ ] run tests - must pass (`make check-server`)

### Task 8: Sidecar keys and clicks for held requests

**Files:**
- Modify: `lua/raptorpack/sidecar.lua`, `lua/raptorpack/test_sidecar.lua`, `lua/raptorpack/cli.lua`, `lua/raptorpack/test_cli.lua`

**Depends on:** Task 3, Task 7

- [ ] `cli.TALK_TIMEOUT = 5`; `run_cli` uses it for `answer` and `cancel`.
- [ ] Held selection as Approach 7: `move` walks from the shown member into its held rows and on, also with one member (it no longer returns at once below two; only the member step needs two). `self.cache.held` keeps the selected request number. A draw that no longer has it clears it, and so does a member picked by key or a MEMBERS click.
- [ ] Enter or a click on a held row: `self:input({ title = "Answer request N", text = "" })` in `self:after(0, …)`, outside `pcall`; a text with a non-blank runs `{ "answer", "--sidecar", self.id, "--", tostring(n), text }` through `run_cli`. A refused input toasts "Answer with raptorpack answer N TEXT". An empty text runs nothing.
- [ ] `x` on a held row runs `{ "cancel", "--sidecar", self.id, "--", tostring(n) }`. `x` elsewhere does nothing.
- [ ] Tests (fake `rex`, fake `cli.run`, fake `self:input`, fed `chat_talk.json`):
  - down from codex-1 selects request N and logs no CLI call; down again picks the next member with `select`;
  - with codex-1 the only member, down selects request N and up goes back, with no CLI call;
  - picking claude-1 with a click clears the held selection;
  - every argv element is a string;
  - Enter with input "yes" logs `answer --sidecar <id> -- N yes`; a click on the held row does the same;
  - input `nil` or "  " logs nothing; a refused input shows the toast;
  - `x` logs `cancel --sidecar <id> -- N`;
  - a failing call shows its stderr as the toast;
  - a snapshot without the request clears the selection;
  - `cli.run` gets `timeout = 5` for both.
- [ ] run tests - must pass (`make check-server`)

### Task 9: Fed smokes for CHAT and held requests

**Files:**
- Modify: `tools/test-server.sh`

**Depends on:** Task 8

- [ ] Add `chat` to `smoke_box_goldens`' box list.
- [ ] `smoke_fed_chat`: feed `chat_talk.json`; the screen equals `chat_talk.w40.txt`; a click on the CHAT title folds it, a second unfolds it.
- [ ] `smoke_fed_held` (captures are plain text, so it checks `cli.log`, not the reversed row):
  - feed `chat_talk.json`; after `down`, `cli.log` is still empty;
  - `x` logs `cancel --sidecar $SIDE -- N`;
  - with `cli.fail`, `x` shows the toast; `rm -f "$N/cli.fail"` runs on every path, also when a check fails;
  - feed a copy without the held request (sed); the OPEN row is gone, and a new `x` logs nothing.
- [ ] `timing_fed_redraw` still passes with `chat_talk.json` fed (under 400 ms).
- [ ] run tests - must pass (`make check-server`)

### Task 10: E2E with stub agents and the doorbell

**Files:**
- Modify: `tools/test-e2e.sh`

**Depends on:** Task 2, Task 3, Task 7

- [ ] Rewrite the stub `codex` and add the `RP_STUB_LOOP` mode to the stub `claude` as Approach 10. `tools/testlib.sh` stays as it is. The guard still sees both as stubs: their argv0 is `$N/bin/<agent>`.
- [ ] Start one tab with the stub claude (`RP_STUB_LOOP=1`) and the stub codex. Wait until `who --json`, run through `$N/claude.run` (the test shell has no `$REX_BLOCK`), lists `claude-1` and `codex-1`.
- [ ] `smoke_e2e_doorbell`, the first line typed into codex-1's pane, so no cooldown runs yet:
  - focus codex; `ask codex-1 "…"` through `$N/claude.run`; after 3 s `$N/typed.codex` is empty and the request is `pending`;
  - focus claude; within 5 s `$N/typed.codex` has one line with `claude-1`, the request number N and `raptorpack read --request N`, at most 300 characters and without the ask's text;
  - within 5 s more, `read --request N --json` (through `$N/claude.run`) has the answer `stub codex got N` from `codex-1` (author `agent`);
  - the sidecar's snapshot `data.talk.chat` has the ask and the answer, and the screen shows `CHAT` and `claude-1 → codex-1`;
  - `$N/codex.queue` doesn't exist: with no session ID, the daemon typed the line.
- [ ] `smoke_e2e_talk_verbs`, with nothing new typed into codex-1's pane: through `$N/claude.run`, `say` adds a `→ all` line, and after 3 s `$N/typed.codex` has no new line; `wait N --wait 5` on the request already answered exits 0 with the answer; an ask to `nobody-1` lists the names there are.
- [ ] Tests: the stage 2 and 2b smokes still pass; the guard runs before and after each new smoke.
- [ ] run tests - must pass (`make check-e2e`)

### Task 11: E2E: Claude's waiter, `codex queue` and the user's cancel

**Files:**
- Modify: `tools/test-e2e.sh`

**Depends on:** Task 8, Task 10

- [ ] `smoke_e2e_claude_waiter`: start a stub claude with `RP_STUB_LOOP=1 RP_STUB_WAITER=1` in a second, unfocused pane (`claude-2`). Ask it through the first claude's `$N/claude.run`. Within 5 s, `$N/claude.wake` has the framed request and exit code 2; the request is `delivered`; after the 10 s `patience`, the pane's capture still has no doorbell line.
- [ ] `smoke_e2e_codex_queue`: start a stub codex with `RP_STUB_HOOKS=1` (`codex-2`), wait for its hook to have run, ask it; within 5 s `$N/codex.queue` has `queue --thread stub-session --message …` with the doorbell's line, and nothing is typed into its pane.
- [ ] `smoke_e2e_held_user`, more than 10 s after the last line typed into codex-1's pane (wait the rest of the cooldown, or allow 15 s for delivery):
  - create `$N/codex.hold`, ask codex-1 through `$N/claude.run`; within 15 s the request is `held`; after selecting codex-1 in MEMBERS, OPEN shows `codex-1 holds request N`;
  - from the test shell, `raptorpack cancel --sidecar $SIDE -- N` and `answer --sidecar $SIDE -- N x` fail with "only a sidecar that RaptorPack opened can speak for you", and `read --request N --json` shows nothing new: a plain shell isn't the user;
  - in the sidecar, `down` to the held row and `x`; within 1 s the request is `cancelled`, and the OPEN row is gone;
  - if the sidecar's cancel is refused, print `ps -o pid,ppid,tty,command` of the plugin's tree and the `server.status` plugins, and fail.
- [ ] `timing_e2e_talk`: five `answer --sidecar $SIDE -- N x` and five `cancel --sidecar $SIDE -- N` from the test shell, each refused after the whole user check (`ui.json`, the plugin PID, `ps`); each returns in under 500 ms.
- [ ] Tests: `no_real_agents` before and after each smoke; `ps` shows no `osascript`, `security` or real agent in the test tree.
- [ ] run tests - must pass (`make check-e2e`)

### Task 12: Verify acceptance criteria

**Files:** none (read and run only)

**Depends on:** Task 9, Task 11

- [ ] `make check` is green (go vet, golangci-lint, `go test -race ./...`, Lua lint with the stylua path above, plugins `test.sh`, node hooks).
- [ ] `make check-isolated` and `make check-flaky` are green: two clean runs of server and e2e, the fed redraw under 400 ms (`check-server`) and the talk calls under 500 ms (`check-e2e`) in both.
- [ ] The features work:
  - CHAT under OPEN with the tab's lines, `+N earlier`, states and the error row;
  - held requests of the shown agent first in OPEN; Enter or a click answers, `x` cancels, through `answer|cancel --sidecar` and the `held_*` methods;
  - only the sidecar's own call counts as the user (Task 2's tests and `smoke_e2e_held_user`);
  - the doorbell, Claude's waiter and `codex queue` delivered to stubs;
  - `grep -rn onlySidecars internal` prints nothing.
- [ ] Short calls: the sidecar runs no `read`, `wait` or `--wait` (read `sidecar.lua` and grep), and `answer` and `cancel` use `TALK_TIMEOUT`.
- [ ] Limits stay covered: `go test ./internal/threads -run 'Limit|Hop|Wake'` passes.
- [ ] Nothing outside this plan's files changed (`git diff b97c8af --stat`). No Hub, Dashboard, Pond or setup code changed.
- [ ] Nothing real was touched: `git status` in both repos, and the real `~/.config/rex`, `~/.local/state/raptorpack`, `~/.config/raptorpack`, the real Rex server (no new sessions in `rex list`) and the v3 repo are as before.

### Task 13: Update documentation

**Files:**
- Modify: `docs/raptorpack/design.md`, `docs/raptorpack/developing.md`, `CHANGELOG.md`

**Depends on:** Task 12

- [ ] `design.md`, the "2.5" section: add a "Stage 3" part covering:
  - CHAT under OPEN from `data.talk`, and held requests in OPEN;
  - the keys and clicks, and `answer|cancel --sidecar <block>`;
  - who the user is now (Approach 2: the plugin's PID from `server.status`, no terminal, a flavored sidecar), and what isn't covered (`rex do`, typing into the sidecar, and `$RAPTORPACK_BIN` or `snap/bin` pointing at another program);
  - the short-call rule for talk verbs from the sidecar.

  In the same file:
  - replace the stage 2 "Later" line about `isUser` and `onlySidecars` with the decision;
  - in "Conversation", "Who speaks", say that the user is a call for one of the daemon's sidecar blocks, started by RaptorPack's Lua plugin process;
  - in the 2.0 Sidecar text that puts CHAT after MEMBERS, say it moved under OPEN.
- [ ] `developing.md`: the stub agents' modes (`RP_STUB_LOOP`, `RP_STUB_WAITER`, `RP_STUB_HOOKS`, `$N/typed.codex`, `$N/codex.queue`, `$N/claude.wake`), the `chat_talk` fixture, and the new smokes in the `check-server` and `check-e2e` rows.
- [ ] `CHANGELOG.md`: a stage 3 entry under v2.5.0 (unreleased): CHAT in the sidecar, held requests in OPEN, `--sidecar` on `answer` and `cancel`, and the new user check.
- [ ] Test: Markdown links resolve; `grep -n 'onlySidecars\|decided in stage 3' docs/raptorpack/design.md` prints nothing.
