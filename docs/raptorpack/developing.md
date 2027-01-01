# Developing RaptorPack

How RaptorPack works is in [design.md](design.md). This page is about building,
testing and trying it.

## Building

You need Go (the version in `go.mod`) and `golangci-lint`. Node is optional: it
runs the tests of the Pi and OpenCode files. `make snapshot` and a release need
`goreleaser`.

```sh
make build
bin/raptorpack help
```

`make build` gives the version `dev+<commit>`, and a bare `go build` gives `dev`.
A release gets its tag's version, such as `2.5.0`, from goreleaser, which sets it
in `internal/version`. Uncommitted changes don't show in the version. `update`
refuses a version that doesn't start with three numbers, such as
`dev+<commit>`, even with `--check`.

Hooks, `sidecar`, `focus`, `hook-test`, and the conversation and `hub`
commands refuse a daemon of another version. But two builds of the same commit
have the same version, so after every build, restart the daemon.

`assets/` is embedded in the binary. After you change a file there, build again
and run `setup --only <item>` again for the item you changed. So are the Lua files
and the Claude Code plugins: `embed.go` at the root embeds `lua/raptorpack/*.lua`
without its tests, `plugins/` and `.claude-plugin/marketplace.json`.

**The Lua in your own Rex.** `bin/raptorpack setup --dev` links
`~/.config/rex/extensions/raptorpack` to this checkout's `lua/raptorpack`, so a change
there needs no new `setup`, only `rex config reload`. It changes your real Rex and the
agents' files, as every `setup` without `--only` does. A `setup` without `--dev`
installs files again.

## Test data and tools

The program's own folders are in the design, under
[Code layout](design.md#code-layout).

| Path | Holds |
| --- | --- |
| `testdata/snap/` | Fixtures that Go and Lua share: snapshots (`*.json`), the screens Lua must draw from them at 40 and 24 columns (`*.w40.txt`, `*.w24.txt`), and `names.json` for file names |
| `testdata/snap/boxes/` | One box drawn from a fixture, at 40 and 24 columns: `<box>_<fixture>.w40.txt` and `.w24.txt` |
| `testdata/snap/tabs/` | The Changes and Tasks tabs drawn without the tab bar, at 40 and 24 columns: `<tab>_<fixture>.w40.txt` and `.w24.txt` |
| `testdata/snap/dashboard/` | The Dashboard drawn from `dashboard.json`, at 40 to 160 columns: `page`, also folded (`page.folded`), its settings (`page.settings`) and Routines page (`page.routines`), and `cards`. `page.question`, `page.autopilot`, `cards.reports` and `routines.reports` are drawn from the `dashboard_*.json` of that name |
| `testdata/snap/pond/` | The pond drawn from `pond_members.json` at 40 columns |
| `testdata/resume/record.json` | A resume record that Go writes and `test_resume.lua` types from: an agent, a program and a shell |
| `testdata/tasks/` | The `raptorpack tasks list` output that the Tasks tab tests draw: `today`, `empty`, `sign_in` and `not_set_up` |
| `testdata/snap/src/` | v3's made-up Claude session (with its subagent and plan) and Codex rollout. The transcript tests, the fixture builder and the e2e claude stub read them |
| `tools/test-server.sh`, `tools/test-e2e.sh` | The tests on a throwaway Rex Server. `tools/testlib.sh` has their shared parts |
| `testdata/pictures/` | The made-up data of the README's pictures, see [Pictures](#pictures) |
| `tools/pictures.sh`, `tools/pictures.py`, `tools/crop.py` | Draw those pictures |
| `tools/test-setup.sh`, `tools/test-release.sh` | `setup` to `uninstall` in a throwaway home folder, and the release's archives and cask |

## Make targets

| Target | What it does | What it touches |
| --- | --- | --- |
| `make build` | Builds `bin/raptorpack` | `bin/`, which git ignores |
| `make check` | `make check-lua-lint`, `go vet`, the linter, `go test -race ./...`, `plugins/raptorpack/test.sh`, and the Node tests when Node is installed | Only temporary folders and the Go and linter caches |
| `make check-lua-lint` | `stylua --check` and `luacheck` on `lua/`. Each one is skipped with a message when it isn't installed or doesn't run | Nothing |
| `make check-server` | Builds, then runs `tools/test-server.sh`: the Lua tests, a smoke check that the plugin loads and runs `daemon --ensure`, and a sidecar fed with snapshot files by hand: golden screens, a click, the banners, CHAT folding by its title, the held request keys (`smoke_fed_chat`, `smoke_fed_held`), the Hub run keys: down into a run row, Enter toggles, `x` stops, a failing stop toasts (`smoke_fed_hub`), the routine keys and clicks (`smoke_fed_routines`), the help (`smoke_fed_help`), the float that asks about routines (`smoke_routine_form`), the float of Claude's questions (`smoke_question_form`), the Dashboard and the pond on their own fixtures (`smoke_fed_dashboard`, `smoke_fed_pond`), a timing check (a new seq is drawn in under 400 ms), the keys that empty a half-typed prompt in zsh and bash (`smoke_resume_clears_prompt`), and last the typing after a restart of Rex Server (`smoke_fed_resume`) | A throwaway Rex Server with its own socket, home folder, `RAPTORPACK_HOME` and a fixed `PATH`, in a temporary folder. A stub `raptorpack` stands in for the daemon |
| `make check-e2e` | Builds, then runs `tools/test-e2e.sh`: a real daemon with stub agents, see [below](#what-check-e2e-checks) | The same, with stub `claude` and `codex`. It fails if a real agent starts |
| `make check-setup` | Runs `tools/test-setup.sh` with its own builds: `setup`, `doctor`, `uninstall` and `--purge` as a normal install, an `update` to a second version with a Hub agent running, and `setup` over 1.x behind a link to a checkout and 2.0's agent parts, also blocked by a user's file and killed halfway | A throwaway home folder and Rex Server, stub agents and a stub `claude plugin`. Releases come from a server on 127.0.0.1 |
| `make check-release` | Builds the last commit's archives and cask with goreleaser, and checks them. Skipped without `goreleaser` or `ruby`. Uncommitted changes aren't in it | A clone in `/tmp`. Publishes nothing |
| `make check-flaky` | `check-server`, `check-e2e` and `check-setup` twice each. Any failure fails | The same |
| `make check-isolated` | `check`, `check-server`, `check-e2e` and `check-setup` with a home folder that can't be read, a wrong `REX_SERVER` and without cached test results | The same |
| `make check-live` | Tries the Rex client. Prints a `GUESS` line for what nobody has checked in the real Rex yet | **The real Rex.** Creates a session, opens panes in it and destroys it |
| `make pictures OUT=<folder>` | Draws the README's pictures from made-up data, see [Pictures](#pictures) | The folder, and a throwaway Rex Server |
| `make snapshot` | Builds the release with goreleaser: both binaries, their archives, `checksums.txt` and the cask. Publishes nothing | `dist/`, which git ignores |

Run `make check` after every change, `make check-server` after a change in
`lua/`, `make check-setup` after one in `internal/setup/`, and `make check-isolated` before a stage is done. Run
`check-live` by hand only, when it's fine to use your Rex. If it can't destroy
its session, it prints the label of the one to close.

**An agent may run all of these but `check-live`.** RaptorPack refuses the user's routine
commands under an agent, also in a test that an agent started. So a test that acts as the user
must not run them as its own child. Use `as_user` in `tools/test-e2e.sh`, or `newTalkUser` in
`internal/cli/talk_test.go`: both start the command under launchd. The throwaway Rex Server
runs there too, or its plugin would count as the agent's. When you try `raptorpack routine on`,
`run`, `edit`, `skip`, `delete`, `open` or `add --on` by hand, type it in a pane yourself.

For one package: `go test -race ./internal/daemon`.

### What check-e2e checks

- `smoke_e2e_hub_path` runs first, as a precondition.
- **The sidecar:** the plugin starts the daemon, which opens a sidecar beside a stub
  agent. The stub `claude` writes a made-up transcript for the boxes, `select` and
  `settings set`. When the daemon stops, the sidecar shows "reconnecting…" until a new
  one starts.
- **Tabs:** Changes and its `Diff:` split in a small git repository, and Tasks on the
  fake provider.
- **The conversation** (`smoke_e2e_doorbell`, `smoke_e2e_talk_verbs`,
  `smoke_e2e_claude_waiter`, `smoke_e2e_codex_queue`, `smoke_e2e_held_user`): with
  looping stub agents, also the user's cancel from the sidecar, and that a plain shell
  isn't the user.
- **The Hub** (`smoke_e2e_hub_*`): a oneshot's progress and answer, a `codex exec`
  oneshot whose float closes, an interactive run toggled and stopped from the sidecar,
  and partners after a restart of Rex Server.
- **The Dashboard** (`smoke_e2e_dashboard`, `smoke_e2e_dashboard_message`): as a float,
  from CHAT and as a tab. It goes to an agent, and `m` types a message to an idle one.
- **Claude's questions** (`smoke_e2e_question_*`): answered in the float, in the terminal and
  after `Esc`, and over a restart of the daemon.
- **Autopilot** (`smoke_e2e_autopilot_*`): it answers after its wait, and an open float stops
  it and switches it off.
- **Reports** (`smoke_e2e_hub_result`): the result of a oneshot.
- **Routines** (`smoke_e2e_routine_*`): a oneshot, an existing and a new agent, a
  failure, one start at its time also when the daemon stops right then, the answers, the
  palette's questions, and that an agent is refused as the user.
- **The pond and resume** (`smoke_e2e_pond`, `smoke_e2e_resume`): the pond opens by
  itself and by its toggle, and a stub `claude` and a `less` come back after a restart
  of Rex Server.
- **Times** (`timing_e2e_talk`, `timing_e2e_hub`, `timing_e2e_dashboard`): each
  `answer`, `cancel`, `hub toggle`, `hub stop`, focus and jump in under 500 ms.
- `smoke_e2e_uninstall` is last: every block closes and no daemon starts again.

### What you need

- **Rex Server 1.1** for `check-server`, `check-e2e` and `check-setup`: the `rex`
  on your `PATH`. With an older one, or none, each says "skipped" and passes.
- **stylua and luacheck** for `check-lua-lint`, else each is skipped. rokit's
  stylua shim refuses to run outside a rokit project. Pass the real binary
  then:
  `make check-lua-lint STYLUA=~/.rokit/tool-storage/johnnymorganz/stylua/2.6.0/stylua`.

### Variables for tests

- `RAPTORPACK_HOME` moves RaptorPack's own files, the snapshots included, to
  `$RAPTORPACK_HOME/state` and `config`.
- `RAPTORPACK_FIXED_PATH=1` makes the daemon leave `PATH` as it is. Without it
  the daemon adds `/opt/homebrew/bin`, `/usr/local/bin` and a few folders in
  the home folder, where real agents may live.
- `RAPTORPACK_TEST_CLOCK=<unix seconds>` fixes the clock in the sidecar's
  header, so a screen matches its golden file.
- `RAPTORPACK_TEST_TICK=<step>` fixes the step of the pond's animation, for its
  picture.
- `RAPTORPACK_BIN=<path>` tells the Lua plugin which `raptorpack` to run.
- `RAPTORPACK_TASKS_FAKE=<file>` makes Tasks and Reminders use a fake provider
  kept in that JSON file, see below.

## Tests stay away from your Rex and home

- Start a test with `testenv.Isolate(t)` when its package could reach Rex, the
  home folder or an agent. It gives the test an empty `HOME`, its own
  `RAPTORPACK_HOME` and a `PATH` with one empty folder, and clears the variables
  of Rex, the agents and git.
- `testenv.Home(t)` is the same for a normal install: a `HOME` under
  `/tmp/raptorpack-*` and no `RAPTORPACK_HOME`. Most tests of setup use it, since a
  trial can't have the Rex plugin. `TestMain` in `internal/setup` and `internal/cli`
  sets `HOME` to a folder that doesn't exist, for a test that forgets both.
- `$SHELL` is a stub too, since setup and doctor ask the login shell for its `PATH`.
- Setup may be killed at any point, and Rex must still load `init.lua`. In a test,
  `wantLoadable(t, home)` in `internal/setup/crash_test.go` checks that all that
  `init.lua` loads is there, `loadable` does so before each write, and `crashAt` stops
  a run at its nth write.
- Put stub programs into that folder. `testenv.Git(t)` puts the real git there.
- Use `rextest.New(t)` as Rex. In a test `rex.Endpoint` refuses every socket
  outside the temporary folders.
- The scripts in `tools/` start their own Rex Server, with `REX_SERVER`
  pointing at its socket in a temporary folder, a home folder there and only
  stub agents on `PATH`. They check that the server sees none of your agent
  variables. Never point them at your own Rex.
- `tools/testlib.sh` refuses to go on when the server or its config isn't the test's,
  or when a real agent is on the test's `PATH`. In `tools/test-setup.sh` every run of
  the binary goes through `rp`, which first checks (`only_ours`) the home, state and
  server, that no link leads out of the test's folder, that `claude` is the stub, and
  that the binary takes its releases from 127.0.0.1.
- `releases` in `internal/setup/update.go` is GitHub's address, and no flag or
  variable changes it. Test builds set it with
  `-ldflags "-X github.com/evgeny-golubev/raptorpack/internal/setup.releases=http://127.0.0.1:<port>"`.
- Prompts never reach Apple Notes or the clipboard in a test: `notes.js` runs
  against a fake Notes object.
- Tasks and Reminders never reach Google, the Keychain or Reminders in a test.
  `testenv.Isolate` and `tools/testlib.sh` set `RAPTORPACK_TASKS_FAKE` to a file
  in the test's folder. With it set, both use the fake provider, and
  `import-client` stores the client in that file. The file looks like this:

  ```json
  {"lists": [{"id": "L1", "title": "My Tasks", "tasks": [
    {"id": "t1", "title": "A. Water the plants (10m)", "due": "2026-12-23", "status": "needsAction"}]}]}
  ```

  A missing file means "not set up", and `"sign_in": true` asks to sign in
  until `tasks login` clears it.
- Inside a Go test binary (`testing.Testing()`), the real Google API, auth and
  token URLs, `security`, `osascript` and the browser opener refuse to run, with
  an error that names the stub to set. A test that forgets a stub fails instead
  of reaching the real service.

## Golden files

The snapshot fixtures in `testdata/snap/` are shared by Go and Lua. Go writes
the snapshots, and the Lua tests draw them and compare the screens, without
colours. After a change that you want, write them again and read the diff
before you commit:

```sh
go test ./internal/daemon -run TestSnapFixtures -update          # the snapshot *.json files and testdata/resume/record.json
go test ./internal/plugins/tasks -run TestTasksFixtures -update  # testdata/tasks/*.json
UPDATE=1 make check-server                                       # the *.w40.txt and *.w24.txt screens, boxes and tabs, the Dashboard and the pond
git diff testdata
```

- `TestSnapFixtures` keeps a few hand-built fixtures and builds the rest with
  the Go parser from `testdata/snap/src/`. It parses each sample at its own
  time, then moves every time in the snapshot to the golden clock,
  2026-12-23 09:30 UTC (1798018200), so the samples look 2 minutes old.
- The Lua tests draw at that clock (`RAPTORPACK_TEST_CLOCK`). `rex do` runs a
  file with the caller's time zone, so `tools/testlib.sh` exports `TZ=UTC` for
  the server and `rex do` alike, and LOG's times match the goldens.
- Each `test_box_*.lua` compares its boxes with `testdata/snap/boxes/`, and
  `test_view.lua` the whole screens. A fixture without its screens fails.
- `test_tab_changes.lua` and `test_tab_tasks.lua` compare the tabs with
  `testdata/snap/tabs/`. The fed smokes in `check-server` check row 1 (the tab
  bar) and row 2 (blank), then compare rows 3 and down with the same files.
- `TestTasksFixtures` builds `testdata/tasks/*.json` from the fake provider at
  the golden clock.
- `chat_talk.json` is built from a real conversation store in a temporary
  folder: one tab with `claude-1` and `codex-1`, a note, an ask to both with
  one answer, an answered ask, a pending one and a request codex-1 holds. It
  goes through the same `SetChat` and `NewHeld` the daemon uses. It is written
  after `changes_repo`, so the other fixtures keep their seqs.
- `hub_runs.json` is built from a real store and Hub folder in a temporary
  folder: claude-1 opened a failed `agy` oneshot with an `.err`, a done
  `claude` oneshot with an answer, a blocked interactive `pi`, a running
  `codex` oneshot with two lines in its `.md`, and newest a docked interactive
  `codex`, plus a `claude` partner, which is a member and not in AGENTS. The
  runs go through `runsOf` and the helper the follower uses for the shown
  runs, with places from a fixed map. It is written after `chat_talk`.
- `pond_members.json` is a window snapshot with three members with `effort`,
  and three subagents of the shown one, two of them running. It is written after
  `hub_runs`. `test_view.lua` draws it as a sidecar too, and `test_pond_draw.lua`
  as a pond.
- `dashboard.json` is the daemon's own reading of made-up panes, transcripts and
  a conversation: two sessions with three tabs, agents in every state, a Hub run,
  a masked message, and CHAT for one tab. It is written last of the snapshots.
  `test_view.lua` skips it, as its `kind` isn't `sidecar`.
- `question.json` is `open_items.json` while the hook of its question holds it, with a second
  question in the same call. `autopilot.json` is the same with 8 seconds left on Autopilot's
  clock, beside a `codex-1` that can't be on it.
- `reports.json` has every stage and result on members, Hub runs and routines, and a run and
  a routine that ended without a result.
- `dashboard_question.json`, `dashboard_autopilot.json` and `dashboard_reports.json` are
  `dashboard.json` with the same three things. `test_view.lua` skips them too.
- `testdata/resume/record.json` comes from the daemon's recorder with a fake
  adapter and fake processes.
- In `check-e2e` the stub `claude` copies the Claude sample under the test
  HOME and moves its times to a minute ago: the daemon shows a plan only for 10
  minutes after its last step.

## Stub agents

`tools/test-e2e.sh` writes stub `claude` and `codex` programs into the test's
`bin/`. Their argv0 is `$N/bin/<agent>`, so the daemon takes them for agents
and the `no_real_agents` guard for stubs.

- `claude` just sleeps without the variables below, as the stage 2 and 2b
  smokes need.
- `codex` reports idle, reads every line typed into its pane and appends it to
  `$N/typed.codex`. For a doorbell line with `read --request N` it runs
  `raptorpack answer N "stub codex got N"`, or `raptorpack hold N "needs the
  user"` while `$N/codex.hold` exists. Called as `codex queue …`, it appends
  its arguments to `$N/codex.queue` and exits 0.
- `RP_STUB_HOOKS=1` makes `codex` run its `session-start` hook first, with the
  session `stub-session`, so the daemon delivers with `codex queue`.
- `RP_STUB_LOOP=1` makes `claude` watch for `$N/claude.run`. It runs the
  command there once, as its own child so the call is that agent's, writes the
  output and exit code to `$N/claude.out`, and removes the file. The test shell
  has no `$REX_BLOCK`, so the smokes speak as `claude-1` this way.
- With `RP_STUB_LOOP=1` the command can also ask the user as Claude does: `asks ID QUESTIONS`
  writes the call to the transcript and runs `raptorpack hook claude question`, whose output goes to
  `$N/claude.answer`. `ran_question` and `gave_result` then play an answer, and `esc_question`
  plays `Esc`. They are in `$N/claude.lib`, which `tools/testlib.sh` writes.
- `RP_STUB_WAITER=1`, with `RP_STUB_LOOP=1`, makes `claude` run Claude's waiter
  hook (`raptorpack hook claude wait`) instead, again and again, and append what it
  prints and `exit CODE` to `$N/claude.wake`.

- A `codex` started with "answer at once" in its task answers the newest request of its tab
  with `stub codex did its task`, for a routine with a new agent.
- `wait_form` waits for the float that asks about routines, and `answers` and `picks` answer
  its steps. For missed starts, `TestStandInApp` stands in for a Rex app that has the session open.

Hub runs use the same stubs:

- Each stub first appends one line to `$N/argv.<agent>`: its `$0`, `HOME`,
  `PATH` and arguments, each through `printf %q`, so a first prompt with blank
  lines stays on one line. Each Hub smoke requires exactly one more line after
  it starts a run, so a missing line means something else ran.
- `claude -p` prints Claude's stream-json (an init with model `stub-model`, a
  `Read`, the text `stub step`, then after `$N/claude.slow`'s seconds, if any,
  the result `stub answer`) and exits 0, before anything else the stub does.
  Without `-p`, an interactive run or a partner is the sleeping stub.
- `codex exec TASK` prints `stub codex exec`, then the task and the line in `$N/codex.result`, if
  any, and exits 0.
- `hub_path_fixed`, called from `no_real_agents`, fails the run at once unless
  every line in `$N/argv.*` has `$0` under `$N/bin/`, the test HOME and the
  fixed PATH.
- `smoke_e2e_hub_path` runs before any Hub smoke, and the run stops when it
  fails: a pane opened as the Hub opens one (`shell = "none"`, `$SHELL -l -c
  …`) must see the test HOME, the fixed PATH, `$N/bin/claude` and
  `$N/bin/codex`.

A Hub float runs `$SHELL -l -c …` under login(1), which sets your real `HOME`,
and `/etc/zprofile`'s `path_helper` puts `/usr/local/bin` and other system
folders before `$N/bin`, where a real agent may live. So `tools/testlib.sh`
exports `SHELL=/bin/zsh`, as only zsh reads `ZDOTDIR` (bash and fish would read
the real HOME's files), points `ZDOTDIR` at the test HOME, and writes
`$HOME/.zprofile` there, which exports the test HOME and the fixed PATH again.
zsh runs it after `/etc/zprofile`, in every Hub float and every shell Rex
restores. The daemon also puts `HOME=<its HOME>` in front of a Hub command while
`RAPTORPACK_HOME` is set.

### The Dashboard, pond and resume smokes

- `check-e2e` sets `pond.auto_show` and `resume.enabled` to false before its Rex
  Server starts, and stops when that didn't work. So the other smokes see no
  strip, and nothing is typed in their restarts. Only `smoke_e2e_pond`,
  `smoke_e2e_resume` and `smoke_e2e_uninstall` turn one on.
- A restart of Rex Server ends the stub agents, so the smokes that restart it run
  last: `smoke_e2e_hub_restore`, then `smoke_e2e_resume`. A new smoke goes before
  them. Only `smoke_e2e_uninstall` comes after them, as it stops the daemon: it runs
  `raptorpack uninstall` with a sidecar, a pond and the Dashboard open, and none of
  them may stay or start a new daemon.
- `smoke_e2e_resume` restarts Rex Server three times. The first restart, still
  with resume off, checks that a restored shell is a login zsh with the test HOME,
  the fixed PATH and the stub `claude`, also in a pane made as the typed one is. If not, the whole run ends there, as the
  typed command could start a real agent. After the second, `claude --resume <id>`
  must run once and `less` must be back. The third, with resume off, must type
  nothing.
- `smoke_fed_resume` in `check-server` has no daemon. It writes a `resume.json` of
  an earlier instance by hand, whose command is `$N/bin/resume-probe one`. That
  stub writes its arguments and folder to `$N/argv.resume-probe`. One restart
  checks the restored shell, and after the next the probe must run once, in its
  folder, while the sidecar keeps drawing, although its prompt in zsh's vi mode has
  a half-typed command. Then the plugin starts again, and
  nothing more may be typed.
- **Test the resume commands of real agents as text only,** in Go and Lua unit
  tests. A smoke may type only a stub from `$N/bin` or a harmless system program,
  such as `less` on a test file.

The doorbell is checked by what lands in a stub's pane. No real agent runs.

For one test, add `-run '^TestName$'`. `-update` doesn't delete a file that no
test uses any more, so delete it yourself.

## Transcript fixtures

Each case in `internal/transcript/testdata/<agent>/` is a made-up transcript,
`<case>.jsonl`, and what the parser must make of it, `<case>.json`. The
[README](../../internal/transcript/testdata/README.md) there has the format.

1. Write both files by hand, by the README's rules.
2. Keep the transcript near 3 KB. It is read again for a split at every byte, so a
   long one is slow.
3. Run `go test -run 'TestCases/<agent>/<case>' -v ./internal/transcript` and check
   that the case ran.

## Adding an agent

`opencode` is a good example of every step: `git grep -il opencode internal`.

1. **Detection:** the ID and `Name` in `internal/agent/agent.go`, the program's file
   name in `kindOf` in `detect.go`, and its accent colour in
   `lua/raptorpack/theme.lua`.
2. **Sessions:** `internal/agent/<agent>.go` with an `Adapter`, which adds itself to
   `adapters` in an `init`. Read databases with `queryDB`, and keep what is slow to
   read in a `cache`. An agent without transcript files needs a copy of its messages
   in JSONL, as `copies` writes it, and its folder in `findOwnFiles` in
   `internal/setup/run.go`. `Session` returns nil while it knows no session, and
   the pane then keeps what it shows. The pane is cleared when `Session` returns
   another ID, or returns nil while another pane now has the old session.
3. **Transcripts:** `internal/transcript/<agent>.go` with a `Parser`, which adds
   itself to `parsers` in an `init`. Without one the agent's files are read as
   Claude's. Add the ID to the list in `TestCases`, and fixtures. Mask commands and
   errors before they go into the `State`. `log` doesn't mask.
4. **Doctor:** the program in `doctorAgents` in `internal/setup/doctor.go`.
5. **Tests:** the agent's variables in `cleared` in `internal/testenv/testenv.go`,
   and in `AGENT_VARS` and the unset list in `tools/testlib.sh`. Its program in
   `AGENTS` in `tools/testlib.sh`, so that a real one fails the run.
6. **Hooks,** if it has any: an item in `internal/setup/items.go`, its output in
   `internal/hook/`, and its checks in [hook-checks.md](hook-checks.md).
7. **Design:** "Finding agents" and the tables with one row per agent.

## Turning on a delivery route

Without a route of its own, an agent gets a request as a typed line. A hook route
goes on only once its checks in [hook-checks.md](hook-checks.md) have passed.

1. Run the agent's checks there, and fill in its results.
2. Add one line to `routes` in `internal/deliver/routes.go`, such as
   `{agent.OpenCode, idle}: byHook`. With `busy` or `idle` the agent's hooks get
   each of its requests. `idle` also has the typed line wait 10 seconds for them
   while the agent is idle.
3. Change the agent in `TestRoutes` in `internal/deliver/deliver_test.go`, and its
   row in the table under "Delivery" in the design.

## Running a build beside an installed one

A build can run as a trial beside the RaptorPack or the 1.x that your Rex runs. Give
it its own folder, and turn its own sidecars, ponds and resume off before its daemon
starts. The [design](design.md#trying-a-build-beside-an-installed-one) says why. If the
folder already has a `config.toml`, add the three settings there by hand, since
`printf` here writes the file anew.

```sh
make build
export RAPTORPACK_HOME="$HOME/.raptorpack-trial"
mkdir -p "$RAPTORPACK_HOME/config"
printf '[sidecar]\nauto_show = false\n[pond]\nauto_show = false\n[resume]\nenabled = false\n' > "$RAPTORPACK_HOME/config/config.toml"
bin/raptorpack daemon
```

The daemon stays in this pane, and Ctrl-C stops it. In a second pane, with the
same `export`:

```sh
bin/raptorpack status
bin/raptorpack doctor
```

In 2.5 the sidecar is a Lua block, which only a Rex Server 1.1 that loads
`lua/raptorpack` can draw. A trial can't install that, since your Rex doesn't have
its `RAPTORPACK_HOME`. `setup --dev` without `RAPTORPACK_HOME` does, as your normal
install. To see the sidecar without touching your Rex, run `make check-e2e`.

The trial's files are in `~/.raptorpack-trial/`:

- `state/raptorpack.log`: the log
- `config/config.toml`: the settings
- `state/raptorpack.db`: the conversations and Hub runs
- `state/hub/`: each Hub run's files. `<id>.md` has a oneshot's answer,
  `<id>.err` its errors and `hub-exec`'s own, and `<id>.exit` how the run
  ended. The ID is in `raptorpack hub status`.

Don't put `RAPTORPACK_HOME` in `/tmp`. macOS deletes old files there, and with
them the list of what is installed.

- `RAPTORPACK_HOME` moves only RaptorPack's own files. `setup` still changes the
  real files of the agents. `setup --dry-run` shows what it would change.
- The Tasks and Reminders tabs and `raptorpack tasks` of a trial work on the real
  tasks, reminders and Keychain entries, which don't follow `RAPTORPACK_HOME`. Only
  their state files do.
- **Don't run `setup` without `--only` in a trial.** It would change the files of every
  agent you have. For hooks, run `setup --only hooks-<agent>`. The Rex plugin, the
  switches, `bin-link` and `claude-plugin` can't be installed in a trial.
- Uninstall the trial before a normal `setup`, and the other way round.
- Start the trial's agents from a shell with the same `RAPTORPACK_HOME`, or their hooks
  look for the normal daemon.
- **Never start a plain `codex` in a trial or a test with its own
  `RAPTORPACK_HOME`, only `codex --no-daemon`, and never approve a `raptorpack`
  command of a plain one.** A plain Codex runs its commands in the shared
  `codex app-server`, which has your normal environment. A RaptorPack command there
  starts a second daemon with the normal folders, and that one works on your real
  Rex, where it can open sidecars.
- An agent that helps you with a trial doesn't edit `~/.config/rex/init.lua` or the
  agents' settings and hooks, and doesn't reload Rex's config, without your OK each
  time.
- Run `bin/raptorpack uninstall --purge` at the end. Don't delete the folder before
  that: the list of what is installed is in it.

## Trying the skills and the Dashboard

Start a trial as above. The skills and the RaptorPack plugin's scripts run `raptorpack`
from `PATH`, so every shell of the trial needs the build first, from the worktree's
root:

```sh
export RAPTORPACK_HOME="$HOME/.raptorpack-trial"
export PATH="$PWD/bin:$PATH"
```

**The RaptorPack plugin in Claude Code.** In a Rex pane with these exports, load this
branch's plugin for one session, without installing it:

```sh
claude --plugin-dir plugins/raptorpack
```

Its skills, `/raptorpack:council` and the external reviews then use the trial's
daemon. If the published plugin is installed too, both plugins have the same
name, and nobody has checked which one Claude Code uses.

- `setup --only hooks-claude` follows `$CLAUDE_CONFIG_DIR`, as do the other
  Claude items. If that points to a trial folder, your real `settings.json`
  stays as it is, and only a Claude started with the same variable gets the
  hooks.

**The skills in other agents.** To try a skill without installing it, tell the agent
to read `plugins/raptorpack/skills/raptorpack-chat/SKILL.md` or `raptorpack-hub/SKILL.md` there and
follow it. Start the agent from a shell with the exports, and Codex only as
`codex --no-daemon`.

`setup --only skills-<agent>` copies both skills into the agent's real folder, as
`RAPTORPACK_HOME` doesn't move it. Codex, Pi, OpenCode and Grok follow `CODEX_HOME`,
`PI_CODING_AGENT_DIR`, `XDG_CONFIG_HOME` and `GROK_HOME`, but agy has no such variable.
So run it with `--dry-run` first, and without it only when it's fine to change those
folders. A skill folder
that 1.x linked makes the item `unavailable`, and the agent keeps reading the 1.x
skill. `uninstall` puts back what was there.

**The Dashboard** is a Lua block in 2.5, so like the sidecar it needs a Rex Server
1.1 that loads `lua/raptorpack`, see
[Running a build beside an installed one](#running-a-build-beside-an-installed-one).
There, `raptorpack dashboard` opens it. Without that, `make check-e2e` tries it.

## Making a release

These are the steps for 2.5.0. For a later release, put its number in place of
`2.5.0`. Work in the checkout of the branch `v2`, from its root.

**OK** in front of a step means: the maintainer has to agree to it on the day, just
before it runs. An agent never does such a step on its own, and one OK is for one step.

Before you start, this should be true:

- `v2` has RaptorPack 2, and `main` is at its newest release. `v1` keeps 1.x at `v1.10.0`.
- GitHub's latest release is the newest stable 2.x. v2.0.0 is a normal release too, since
  the README sends users of the stable Rex to it. Change that text once a stable Rex has
  Rex Server 1.1.
- **Never delete `v1` or `v2`.** 1.x users stay on `v1`, and 2.0.0-beta.4 installs get
  their Claude Code marketplace from `v2`.

### 1. Check the branch

```sh
git fetch origin
git status --short
git merge-base --is-ancestor origin/v2 v2 && echo ok
make check-isolated && make check-release
```

`git status` prints nothing, and `ok` says that `v2` can be pushed without force.
`check-isolated` runs all the other checks. The server tests print "skipped" and pass
without Rex Server 1.1, and so do some checks whose tool is missing, so read the output.
Nothing is published, and there is nothing to undo.

### 2. Check the real `claude plugin`

**OK**, since it runs the real `claude`. Follow
[Checking `claude plugin` by hand](#checking-claude-plugin-by-hand). It works in a
throwaway folder. If a check fails, correct `internal/setup/claudeplugin.go` first: a
wrong assumption there can cost a user the plugin's options.

### 3. Use it in your own Rex

**OK**, since it changes the maintainer's Rex and agents. Follow
[Trying a release candidate in your own Rex](#trying-a-release-candidate-in-your-own-rex),
and use it for a few days. It has the way back.

### 4. Date the release

Before it: steps 1 to 3 are done, and step 1 passes again if a commit came since.

In `CHANGELOG.md`, change `## v2.5.0 — unreleased` to the day, as in
`## v2.5.0 — 2026-12-30`, and commit that on `v2`:

```sh
git commit -m 'docs: date v2.5.0' CHANGELOG.md
```

To undo it before the push: `git reset --soft HEAD~1`.

### 5. Decide: latest release or pre-release

The maintainer chooses before anything is published. GoReleaser makes `v2.5.0` a normal
release, and GitHub then makes it the latest one.

| | Latest release | Pre-release |
| --- | --- | --- |
| `raptorpack update` | Installs 2.5.0 | Stays at the latest release before it |
| `brew upgrade raptorpack` | Works | Works, since the cask gets 2.5.0 either way |
| The repository's page | Shows 2.5.0 as the latest | Shows the release before it as the latest |

So a pre-release doesn't keep 2.5.0 from Homebrew's users.

### 6. Push the branch

**OK.** Before it: the commit with the date is the last one on `v2`, and
`git status --short` prints nothing. Do steps 6 to 8 on the same day, since a
2.0.0-beta.4 install can get 2.5's Claude Code plugin from this push on.

```sh
git push origin v2
```

To undo it, with another **OK**, since it is a forced push, push the release before with
`--force-with-lease`.

### 7. Tag it

**OK.** Before it: `git rev-parse HEAD origin/v2` prints the same commit twice.

```sh
git tag -a v2.5.0 -m v2.5.0
git push origin v2.5.0
```

To undo it while nothing is published:

```sh
git push origin :refs/tags/v2.5.0
git tag -d v2.5.0
```

### 8. Publish

**OK.** Before it: `git describe --exact-match` prints `v2.5.0`, `git status --short`
prints nothing, and `gh auth status` shows the account `evgeny-golubev` with the scope
`repo`, which covers the tap too.

First write the release notes from the changelog, with links that work on GitHub's
release page, and read them:

```sh
awk '/^## /{on = /^## v2\.5\.0 /; next} on' CHANGELOG.md |
	sed -E 's#\]\((README|agents/|docs/|plugins/)#](https://github.com/evgeny-golubev/raptorpack/blob/v2.5.0/\1#g' >/tmp/raptorpack-notes.md
less /tmp/raptorpack-notes.md
```

Then publish:

```sh
GITHUB_TOKEN="$(gh auth token)" goreleaser release --clean --release-notes=/tmp/raptorpack-notes.md &&
	rm /tmp/raptorpack-notes.md
```

It builds both binaries into `dist/`, makes the GitHub release with the archives and
`checksums.txt`, and then writes the cask to the tap. From then on, Homebrew installs
2.5.0.

For a pre-release, run this right after it:

```sh
gh release edit v2.5.0 -R evgeny-golubev/raptorpack --prerelease
```

`gh release edit v2.5.0 -R evgeny-golubev/raptorpack --prerelease=false --latest` makes
it the latest one again.

**If it stops halfway,** look at what is there with
`gh release view v2.5.0 -R evgeny-golubev/raptorpack`. If the cask isn't in the tap yet,
nobody got 2.5.0 through Homebrew. Then, with another **OK**, delete the release and
publish it again:

```sh
gh release delete v2.5.0 -R evgeny-golubev/raptorpack
```

It asks first, and keeps the tag. The release notes are still in `/tmp`, since they are
deleted only after a full run.

**If 2.5.0 turns out to be broken,** don't publish other files under the same tag: the
cask and `checksums.txt` hold their checksums. Correct it and release 2.5.1 quickly.

Leave the tap alone until then. Homebrew upgrades to whatever version the cask has, also
to an older one. So if you revert the tap's commit, new installs get 2.0.0, but the next
`brew upgrade` also puts the 2.0.0 binary on every Mac that has 2.5.0, under 2.5's Rex
plugin, hooks and daemon.

With another **OK**, you can mark 2.5.0 as a pre-release as above. Then
`raptorpack update` doesn't find it any more, but Homebrew still installs it.

### 9. Check what users get

These only read:

```sh
gh release view v2.5.0 -R evgeny-golubev/raptorpack --json isPrerelease,assets --jq '.isPrerelease, .assets[].name'
gh api repos/evgeny-golubev/raptorpack/releases/latest --jq .tag_name
curl -fsSL https://github.com/evgeny-golubev/raptorpack/releases/latest/download/checksums.txt
```

They print `false`, two archives and `checksums.txt`, then `v2.5.0`, and then two lines
with `raptorpack_2.5.0_darwin_`. For a pre-release they print `true` and the release before.

**OK** for the rest, since it changes this Mac. It also moves your Rex and agents from
the trial's build to Homebrew's. Give the full path, since `raptorpack` alone may still
be the trial's:

```sh
brew update
brew upgrade raptorpack
RP="$(brew --prefix)/bin/raptorpack"
"$RP" version
"$RP" setup --dry-run
"$RP" setup
"$RP" doctor
"$RP" update --check
```

If Homebrew has no RaptorPack yet, the second one is
`brew install evgeny-golubev/tap/raptorpack`. `version` says `raptorpack 2.5.0`, `doctor`
finds no problem, and the last one says that 2.5.0 is the latest version. For a
pre-release, it names the release before. To undo it,
use the way back in the trial, with `"$RP"` for `bin/raptorpack`.

### 10. Move `main`

`main` is the repository's page and what a new clone gets, so it follows each stable
release. 2.0.0's setup also adds its Claude Code marketplace from `main`. It moved from 1.x
to RaptorPack with 2.6.0.

**OK.** Before it: `git merge-base --is-ancestor origin/main v2.5.0 && echo ok` prints `ok`.

```sh
git push origin 'v2.5.0^{commit}:refs/heads/main'
```

To undo it, with another **OK**: push the release before with `--force-with-lease`, such as
`git push --force-with-lease origin 'v2.6.0^{commit}:refs/heads/main'`. Anyone who pulled in
the meantime has to run `git fetch` and `git reset --hard origin/main` in their checkout.
That drops their uncommitted changes.

### 11. Announce it

**OK**, for the text and the places. Say which Rex Server it needs, what users of the stable
Rex should install, and what works differently.

### Beta releases

A beta is the tag `vX.Y.Z-beta.N`, on `v2` or a branch of its own.

1. Its `CHANGELOG.md` heading is `## vX.Y.Z-beta.N — <date>`. The stable
   release gets an entry of its own above the betas, as v2.0.0 has.
2. Push, tag and publish it as in steps 6 to 8, each with its **OK**. GoReleaser makes it
   a pre-release by itself, so GitHub's latest release stays the last stable one.
3. It writes the cask too, since a beta updates only through Homebrew. So everyone who
   upgrades with Homebrew gets the beta, also from a stable release.
4. Check it as in step 9. There, `update --check` says that it's a beta.

## Trying a release candidate in your own Rex

This installs a build of the branch in your real Rex and agents, in place of
2.0 or 1.x. Do it when nothing important runs: agents must restart, and
one check restarts Rex Server.

**Before it:**

- Your Rex Server is 1.1 or later, and `echo "$RAPTORPACK_HOME"` prints nothing.
- [Checking `claude plugin` by hand](#checking-claude-plugin-by-hand) has passed. If
  not, turn "Claude Code plugin" off in setup's list below.
- If you load 1.x from a checkout, `git status --short` in it prints nothing. Setup
  leaves the checkout alone, but takes over the links and lines that lead to it.

The agents' hooks will name this checkout's `bin/raptorpack`. Until you move to a
release, don't delete the checkout. After each `make build` run
`bin/raptorpack daemon stop` and `bin/raptorpack setup` again. `make check-server` and
`make check-e2e` build it too.

**1. Back up.** Setup keeps a `.raptorpack-backup` of each file that it changes, and
`uninstall` puts your files back. This copy is for when that fails. It holds your
settings and conversations, so only you can read it:

```sh
B=~/raptorpack-backup && mkdir -m 700 "$B" && (cd ~ && for path in \
	.config/rex .config/raptorpack .local/state/raptorpack \
	.local/bin/raptorpack .local/bin/raptorpack.raptorpack-backup \
	.claude/settings.json .claude/plugins/installed_plugins.json .claude/plugins/known_marketplaces.json \
	.codex/hooks.json .codex/skills .gemini/config .gemini/antigravity-cli/settings.json \
	.pi/agent/extensions .pi/agent/skills .config/opencode/plugins .config/opencode/skills .cursor/skills .grok/hooks .grok/skills; do
	if [ -e "$path" ] || [ -L "$path" ]; then echo "$path"; fi
done | tar -cf "$B/home.tar" --exclude '*.sock' -T -)
tar -tf "$B/home.tar" | head
```

Links are kept as links, so what is behind them, such as a checkout of 1.x,
isn't in it. If `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `PI_CODING_AGENT_DIR` or
`XDG_CONFIG_HOME` is set, copy those folders' files too.

**2. Look at the changes.** This writes nothing:

```sh
make build
bin/raptorpack setup --dry-run --import
```

Go on only if you understand each line. Look above all at these:

- "Switch from 1.x" turns off the lines that you know.
- If `~/.config/rex/extensions` is a link, a folder takes its place. The preview names
  what else is behind it and won't load.
- If the Claude Code plugin comes from a checkout, the preview says that uninstall puts
  that marketplace back once no other plugin comes from RaptorPack's. See [The way back](#the-way-back).
- An item "was edited" when it has changes of yours.

**3. Switch.**

```sh
bin/raptorpack setup --import
```

It asks before it writes. If it fails, it says what isn't done: correct that and run
it again, or go back as below. Then do its "Next steps", and restart your agents.

**4. Look at it.**

- `bin/raptorpack doctor` finds no problem.
- An agent in a split opens the sidecar and the pond. `,` shows the settings that you
  had.
- `Tab` on the Dashboard shows the Routines page. Add a oneshot with `+`, run it with `r`,
  and its answer comes to CHAT.
- With two agents in a tab, ask one to ask the other something. The question shows in
  CHAT and gets its answer.
- `raptorpack hub run` from an agent shows a run in AGENTS, and `Enter` opens it.
- **RaptorPack: Agent Dashboard** lists every agent, and `Enter` goes to one.
- The Changes tab, and Tasks or Reminders if you use them.
- In a new Claude Code session, `/plugin` lists `raptorpack` 1.3.0 with your options.
- Restart Rex Server. Your agents and programs come back in their panes.

Known limits are in the [changelog](../../CHANGELOG.md). The log is
`~/.local/state/raptorpack/raptorpack.log`.

### The way back

First look for other Claude Code plugins from RaptorPack's
marketplace. While one is there, uninstall can't put your earlier marketplace back:

```sh
claude plugin list | grep '@raptorpack'
jq '.pluginConfigs, .enabledPlugins' ~/.claude/settings.json
```

Note the options of each, and whether it is on. Then uninstall those that you have,
but not `raptorpack@raptorpack`:

```sh
claude plugin uninstall raptorpack-skill-eval@raptorpack
claude plugin uninstall raptorpack-task-list@raptorpack
```

Now uninstall RaptorPack, with the build that you installed, and without `--purge`, so
that your settings and conversations stay:

```sh
bin/raptorpack uninstall
```

It shows what it removes and asks. If it says that something isn't removed or isn't
back, correct that and run it again before you go on. If it says that the marketplace
stays, since other plugins come from it, answer no and uninstall those first. If you
answered yes, a second uninstall doesn't bring the earlier marketplace back: uninstall
those plugins, run `claude plugin marketplace remove raptorpack`, and then what it said
under "To have that one back", if it did. Then:

- **To 2.5:** see [Going back from 2.6 to 2.5](#going-back-from-26-to-25).
- **To 2.0, from 2.6:** 2.0 can't open 2.6's database either. Put the copy from before 2.6 in
  its place, or move it away, as in [Going back from 2.6 to 2.5](#going-back-from-26-to-25).
- **To 2.0, always:** before you run 2.0's setup as below, delete the `[resume]` table,
  with its `enabled` and `mode`, from `~/.config/raptorpack/config.toml` if it is there.
  2.0 doesn't know it, and then reads none of your settings. Afterwards, 2.0's `doctor`
  must not say that the settings can't be read.
- **To 2.0, if 2.0's setup had installed the Claude Code plugin:** 2.5's uninstall
  doesn't bring that one back, and 2.0's setup would add the marketplace of `main`, which
  has the newest plugins. So before you run 2.0's setup as below, run:

  ```sh
  claude plugin marketplace add 'https://github.com/evgeny-golubev/raptorpack.git#v2.0.0'
  ```

  Then turn "Claude Code plugin" on in setup's list, and set the plugin's options again
  in Claude Code. Install the other plugins that you had again too, such as
  `claude plugin install raptorpack-skill-eval@raptorpack`, and set their options. This
  was tried only with a stub `claude`.
- **To 2.0:** get the old binary from its release, for an Intel
  Mac with `amd64`, and keep it where it is as long as you use it:

  ```sh
  mkdir -p ~/raptorpack-2.0
  gh release download v2.0.0 -R evgeny-golubev/raptorpack -p '*_darwin_arm64.tar.gz' -D ~/raptorpack-2.0
  tar -xzf ~/raptorpack-2.0/raptorpack_2.0.0_darwin_arm64.tar.gz -C ~/raptorpack-2.0
  ~/raptorpack-2.0/raptorpack setup
  rex config reload
  ```

- **To 1.x:** see "Staying on 1.x" in the
  [README](../../README.md#coming-from-rex-extensions-1x).

Restart your agents again after that. If a file still isn't as it was, unpack the backup
beside your files and copy back only that one:

```sh
mkdir ~/raptorpack-backup/home
tar -xf ~/raptorpack-backup/home.tar -C ~/raptorpack-backup/home
diff -r ~/raptorpack-backup/home/.config/rex ~/.config/rex
```

Delete `~/raptorpack-backup` once you are sure.

## Going back from 2.6 to 2.5

2.6 adds tables to the database, and 2.5 refuses such a database: "a newer RaptorPack wrote
this database". So make a copy **before** you update. It works while RaptorPack runs:

```sh
cd ~/.local/state/raptorpack && sqlite3 raptorpack.db ".backup raptorpack-2.5.db"
```

To go back, uninstall 2.6 first, or an open sidecar starts its daemon again. Uninstall keeps
your settings and conversations. Then put the copy in place:

```sh
raptorpack uninstall
cd ~/.local/state/raptorpack
mv raptorpack.db raptorpack-2.6.db
rm -f raptorpack.db-wal raptorpack.db-shm
mv raptorpack-2.5.db raptorpack.db
```

Get the 2.5.1 binary from its release, for an Intel Mac with `amd64`. Keep it where it is as
long as you use it:

```sh
mkdir -p ~/raptorpack-2.5
gh release download v2.5.1 -R evgeny-golubev/raptorpack -p '*_darwin_arm64.tar.gz' -D ~/raptorpack-2.5
tar -xzf ~/raptorpack-2.5/raptorpack_2.5.1_darwin_arm64.tar.gz -C ~/raptorpack-2.5
~/raptorpack-2.5/raptorpack setup
```

Then restart your agents. The chats and Hub runs since the copy, and all routines, are only in
`raptorpack-2.6.db`. Without a copy, move `raptorpack.db` away in the same way, and 2.5 starts
with an empty one.

## Going back from 2.9 to 2.8

2.9 adds columns to the database, and 2.8 refuses it: "a newer RaptorPack wrote this
database". 2.8 also refuses a `config.toml` with an `[autopilot]` table, and then uses none of
your settings. So make a copy **before** you update. It works while RaptorPack runs:

```sh
cd ~/.local/state/raptorpack && sqlite3 raptorpack.db ".backup raptorpack-2.8.db"
cp ~/.config/raptorpack/config.toml ~/.config/raptorpack/config-2.8.toml   # if you have one
```

To go back, uninstall 2.9 first. That also takes out the hook for Claude's questions, which 2.8
doesn't know. Then put the copy in place:

```sh
raptorpack uninstall
cd ~/.local/state/raptorpack
mv raptorpack.db raptorpack-2.9.db
rm -f raptorpack.db-wal raptorpack.db-shm
mv raptorpack-2.8.db raptorpack.db
```

Put `config-2.8.toml` back as `config.toml`, or delete the `[autopilot]` table from
`config.toml`. Then get 2.8.2 from its release and run its `setup`, as for 2.5
[above](#going-back-from-26-to-25), and restart your agents. The chats and Hub runs since the
copy are only in `raptorpack-2.9.db`. Without a copy, move `raptorpack.db` away in the same way,
and 2.8 starts with an empty one.

## Checking `claude plugin` by hand

The tests of `setup` and `uninstall` use a stub `claude`. These checks run the real one,
once before a release, and after a change in `internal/setup/claudeplugin.go`. They show
whether what our code assumes about it is true:

1. A call that fails exits with an error.
2. `plugin uninstall` and `marketplace remove` may drop a plugin's options. We save them
   first and write them again.
3. `plugin install` enables the plugin and writes no options.
4. `marketplace remove` uninstalls only its own plugins, and
   `installed_plugins.json` lists the plugins of every scope.
5. `known_marketplaces.json` keeps a source exactly as it was added.
6. A plugin's data folder may go with the plugin. We save nothing of it: only
   raptorpack-skill-eval has one, with an index that it builds again.

**Before it:** you have `claude`, `jq` and the tag `v2.0.0`. Work in a new terminal tab,
in the checkout's root, and start `bash --norc` there, since zsh reads pasted comments
as commands. Everything happens in a new folder in `/private/tmp`, with its own
`HOME` and `CLAUDE_CONFIG_DIR`. The marketplaces are folders there, so no sign-in and no
GitHub are needed. No Rex and no daemon runs.

Note your own Claude Code files first, to compare them at the end:

```sh
set +H
make build
T=$(mktemp -d /private/tmp/rp-claude.XXXXXX) && echo "$T"
(cd "${CLAUDE_CONFIG_DIR:-$HOME/.claude}" && shasum settings.json plugins/installed_plugins.json plugins/known_marketplaces.json) >"$T/mine"
```

Go on only if it printed a folder. Then paste this:

```sh
mkdir "$T/bin" "$T/old" "$T/other" "$T/project"
cp bin/raptorpack "$T/bin/"
# The plugins of 2.0 play the checkout. A copy with another name plays a foreign marketplace.
git archive v2.0.0 .claude-plugin plugins | tar -x -C "$T/old"
cp -R "$T/old/." "$T/other" && sed -i '' '2s/raptorpack/other/' "$T/other/.claude-plugin/marketplace.json"

# The real claude, with each call and its exit code in $T/calls. After the call in
# $T/stop it kills the program that made it.
cat >"$T/bin/claude" <<END
#!/bin/sh
"$(/usr/bin/which claude)" "\$@"; code=\$?
case \$1 in plugin) echo "\$code  claude \$*" >>"$T/calls" ;; esac
if [ "\$*" = "\$(cat "$T/stop" 2>/dev/null)" ]; then
	rm "$T/stop"
	case \$(ps -o comm= -p \$PPID) in *raptorpack) kill -9 \$PPID ;; esac
fi
exit \$code
END
chmod +x "$T/bin/claude"

run() {
	env -i HOME="$DIR/home" CLAUDE_CONFIG_DIR="$DIR/config" PATH="$T/bin:/usr/bin:/bin:/usr/sbin:/sbin" \
		SHELL=/bin/sh TERM="$TERM" REX_SERVER="unix://$T/no-rex.sock" DISABLE_UPDATES=1 \
		CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 CLAUDE_CODE_DISABLE_OFFICIAL_MARKETPLACE_AUTOINSTALL=1 "$@"
}
# A new empty HOME, with one setting of the user.
n=0
fresh() {
	n=$((n + 1))
	DIR=$T/$n
	mkdir -p "$DIR/home" "$DIR/config" && echo '{"model": "opus"}' >"$DIR/config/settings.json"
	rm -f "$T/calls" "$T/stop"
}
# What the files of Claude Code say, then the calls since the last look.
look() {
	jq -S . "$DIR/config/settings.json"
	jq -S 'map_values(.source)' "$DIR/config/plugins/known_marketplaces.json"
	jq -S '.plugins | map_values(map({scope, version, projectPath}))' "$DIR/config/plugins/installed_plugins.json"
	[ ! -e "$T/calls" ] || cat "$T/calls" >&2
	rm -f "$T/calls"
}
# The marketplace of the checkout, whose plugin has options and is disabled, and a plugin of the other one.
earlier() {
	fresh
	run claude plugin marketplace add "$T/old"
	run claude plugin install raptorpack@raptorpack --config reviewer=codex --config third_opinion=pi
	run claude plugin disable raptorpack@raptorpack
	run claude plugin marketplace add "$T/other"
	run claude plugin install raptorpack-task-list@other
}

fresh
run sh -c 'echo "$HOME $CLAUDE_CONFIG_DIR"; command -v claude raptorpack; claude --version'
```

**Stop here unless** all four paths begin with the new folder. If `claude` can't start
since it is a Node script, link `node` into `$T/bin` too.

**Check 1: a fresh install** (assumptions 1, 3 and 5)

```sh
run raptorpack setup --yes --only claude-plugin; look
run claude plugin install nothing@raptorpack; echo "exit $?"
run claude plugin marketplace add "$T/nowhere"; echo "exit $?"
run raptorpack uninstall --yes --purge; echo "exit $?"; look
```

After setup, the marketplace's path is `…/home/.local/state/raptorpack/claude-plugins`,
raptorpack 1.3.0 is enabled, and there are no `pluginConfigs`. The two wrong calls
exit with 1, not 0. Uninstall exits with 0, and only the `model` setting is left.

**Check 2: over a checkout's marketplace** (2, 3, 4, 5 and 6)

```sh
earlier; look >"$T/before"; cat "$T/before"
run claude plugin install raptorpack-skill-eval@raptorpack --config threshold=3
mkdir -p "$DIR/config/plugins/data/raptorpack-skill-eval-raptorpack"
run raptorpack setup --yes --only claude-plugin; look
ls "$DIR/config/plugins/data"
```

First, `before` must show the options under `pluginConfigs`, `false` for
`raptorpack@raptorpack`, and the path of `old` just as the command had it. After setup:

- The marketplace is RaptorPack's, with raptorpack 1.3.0 and raptorpack-skill-eval 0.1.1.
- `reviewer`, `third_opinion` and `threshold` are as before. raptorpack is still
  disabled, and raptorpack-skill-eval enabled.
- The marketplace `other` and its plugin are untouched.
- Every call has a 0 in front. `ls` shows whether the data folder went. Both are fine.

**Check 3: uninstall gives it back** (2, 3 and 5), right after check 2

```sh
run claude plugin uninstall raptorpack-skill-eval@raptorpack
run raptorpack uninstall --yes; echo "exit $?"
look | diff "$T/before" - && echo same
```

It says `same`. The second plugin goes first, as our marketplace stays while another
plugin comes from it: check 6 shows that. An empty `{}` as the only difference is fine.

**Check 4: a stopped uninstall, then setup** (2, 3 and 5)

```sh
for call in "plugin uninstall raptorpack@raptorpack" "plugin marketplace remove raptorpack" \
	"plugin marketplace add $T/old" "plugin install raptorpack@raptorpack" "plugin disable raptorpack@raptorpack"; do
	echo "== stopped after: claude $call"
	earlier >/dev/null; run raptorpack setup --yes --only claude-plugin >/dev/null
	echo "$call" >"$T/stop"
	run raptorpack uninstall --yes >/dev/null; echo "uninstall: exit $?"
	run raptorpack setup --yes --only claude-plugin >/dev/null; echo "setup: exit $?"
	look 2>/dev/null | jq -c 'select(.pluginConfigs) | .enabledPlugins, .pluginConfigs'
	run raptorpack uninstall --yes >/dev/null; look 2>/dev/null | diff "$T/before" - && echo same
done
```

For each of the five calls: the uninstall exits with 137, since it was killed, and setup
with 0. Then raptorpack is disabled and has both options, and the last line is `same`.

**Check 5: a plugin of a project** (4)

```sh
fresh; run claude plugin marketplace add "$T/old"
(cd "$T/project" && run claude plugin install raptorpack-task-list@raptorpack --scope project)
run raptorpack setup --dry-run --only claude-plugin; echo "exit $?"
```

Setup exits with 1 and names the plugin with "(project scope)", since replacing the
marketplace would uninstall it.

**Check 6: another plugin keeps our marketplace** (2 and 4)

```sh
earlier; run raptorpack setup --yes --only claude-plugin >/dev/null
run claude plugin install raptorpack-task-list@raptorpack
run raptorpack uninstall --yes; echo "exit $?"; look
```

raptorpack is gone. The marketplace and raptorpack-task-list are still there, and
uninstall printed the commands that bring the checkout's back.

**At the end,** compare your own files. Each line must say `OK`, unless a Claude Code
session of yours changed one meanwhile:

```sh
(cd "${CLAUDE_CONFIG_DIR:-$HOME/.claude}" && shasum -c "$T/mine")
echo "$T"
```

Write the version of `claude` and what differed into the pull request or the plan. Then
delete the folder that the last command printed, and close the tab.

## Pictures

`make pictures` draws the README's pictures, except `docs/header.png`:
`sidecar.png`, `dashboard.png`, `question.png`, `routines.png`, `pond.png` and
`reminders.png`, from made-up data on a throwaway Rex Server. No daemon and no agent runs,
and nothing asks Google or Apple.

```sh
make pictures OUT=/tmp/raptorpack-pictures
```

It needs Rex Server 1.1 and these two. It says what is missing, and exits 1:

- **Chromium:** `npx playwright install chromium-headless-shell`, or `CHROMIUM=<path>` in
  front of the command for another one.
- **Pillow** for `/usr/bin/python3`: `/usr/bin/python3 -m pip install --user pillow`.

Two runs give the same pixels, so a picture that differs from `docs/` shows a change in
the panels or the data. To change a picture:

1. Edit its data, `testdata/pictures/<name>.json`. It is a snapshot as the daemon writes
   it, `reminders.json` is the output of `raptorpack tasks list`, and `question.json` that of
   `raptorpack question show`. `dashboard.json` is also for `routines.png`, which is in
   [routines.md](routines.md). Never put real names, paths or messages there. The time in the pictures is `CLOCK` in `tools/pictures.sh`.
2. For the width and height of a pane, the keys pressed before the picture, or the pond's
   step (`RAPTORPACK_TEST_TICK`), change `tools/pictures.sh`. For colours and the font, change
   `tools/pictures.py`.
3. Run `make pictures` and look at each picture: cut-off text, missing characters and
   wrong colours.
4. Copy the good ones to `docs/`, each under 700 KB, and correct the alt text in the
   README or the guide. Delete the folder.

## Live checks

Tests can't show whether Rex and the agents do what we expect. These checks do.
They use your real programs, so run them yourself or agree on it first.

- **Rex:** `make check-live`. Compare its `GUESS` lines with "Not checked live yet"
  in the design, and correct the design, the client and `rextest` where they differ.
- **Agents' hooks:** follow [hook-checks.md](hook-checks.md) and fill in its table.
  It changes the agents' real settings, and says how to undo that.
- **Claude Code's plugins:** [Checking `claude plugin` by hand](#checking-claude-plugin-by-hand),
  in a throwaway folder.
- **Each stage:** see "Live checks" in its plan in `docs/plans/`.
