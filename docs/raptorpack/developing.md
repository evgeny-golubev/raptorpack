# Developing raptorpack

How raptorpack works is in [design.md](design.md). This page is about building,
testing and trying it.

## Building

You need Go (the version in `go.mod`) and `golangci-lint`. Node is optional: it
runs the tests of the Pi and OpenCode files.

```sh
make build
bin/raptorpack help
```

The version is `2.0.0-dev` plus the commit. Uncommitted changes don't show in it.
Hooks, panes, `sidecar`, `settings`, `install-leaf`, `dashboard`, `hook-test`, and
the conversation and `hub` commands refuse a daemon of another version, but two builds
of the same commit look the same. So after every build, restart the daemon and open
its panes again.

`assets/` is embedded in the binary. After a change there, build again and run
`setup --only <item>` again for the item that you changed.

## Make targets

| Target | What it does | What it touches |
| --- | --- | --- |
| `make build` | Builds `bin/raptorpack` | `bin/`, which git ignores |
| `make check` | `go vet`, the linter, the Go tests, `plugins/rex-flow/test.sh`, and the Node tests when Node is installed | Only temporary folders and the Go and linter caches |
| `make check-isolated` | `make check` with a home folder that can't be read and a wrong `REX_SERVER`, and without cached test results | The same |
| `make check-live` | Tries the Rex client. Prints a `GUESS` line for what nobody has checked in the real Rex yet | **The real Rex.** Creates a session, opens panes in it and destroys it |
| `make check-lua` | Tests `assets/rex/raptorpack.lua` | **Runs in the real Rex,** with every call faked |

Run `make check` after every change, and `make check-isolated` before a stage is
done. Run the last two by hand only, when it's fine to use your Rex. If
`check-live` can't destroy its session, it prints the label of the one to close.

For one package: `go test -race ./internal/daemon`.

## Tests stay away from your Rex and home

- Start a test with `testenv.Isolate(t)` when its package could reach Rex, the
  home folder or an agent. It gives the test an empty `HOME`, its own
  `RAPTORPACK_HOME` and a `PATH` with one empty folder, and clears the variables
  of Rex, the agents and git.
- Put stub programs into that folder. `testenv.Git(t)` puts the real git there.
- Use `rextest.New(t)` as Rex. In a test `rex.Endpoint` refuses every socket
  outside the temporary folders.
- `assets/rex/test.lua` replaces `rex` and everything that could start a program
  or write a file, before it calls the plugin's `setup`.

## Golden files

The rows of the Session tab are compared with `internal/session/testdata/`, at 40
and 80 columns. The files have the text without colours. After a change that you
want, write them again and read the diff before you commit:

```sh
go test ./internal/session -update
git diff internal/session/testdata
```

Those of Changes are in `internal/plugins/changes/testdata/`, at 30, 40 and 80
columns: `go test ./internal/plugins/changes -update`. Those of the Dashboard are in
`internal/dashboard/testdata/`, the cards at 60, 100 and 160 columns and CHAT with
LAST ACTIVITY at 40 and 80: `go test ./internal/dashboard -update`. Those of Tasks
and Reminders are in `internal/plugins/tasks/testdata/`, at 40 and 80 columns:
`go test ./internal/plugins/tasks -update`.

For one test, add `-run '^TestName$'`. A file that no test uses any more stays, so
delete it yourself.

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
   name in `kindOf` in `detect.go`, its colours in `ThemeOf` in
   `internal/ui/theme.go`, and the agent in `TestThemes` in `ui_test.go` beside it,
   which also counts them.
2. **Sessions:** `internal/agent/<agent>.go` with an `Adapter`, which adds itself to
   `adapters` in an `init`. Read databases with `queryDB`, and keep what is slow to
   read in a `cache`. An agent without transcript files needs a copy of its messages
   in JSONL, as `copies` writes it, and its folder in `findOwnFiles` in
   `internal/setup/run.go`. `Session` returns nil while it knows none, and the pane
   keeps its picture then. One with another ID, or with none when the old session is
   another pane's now, clears it.
3. **Transcripts:** `internal/transcript/<agent>.go` with a `Parser`, which adds
   itself to `parsers` in an `init`. Without one the agent's files are read as
   Claude's. Add the ID to the list in `TestCases`, and fixtures. Mask commands and
   errors before they go into the `State`. `log` doesn't mask. A new kind of log
   entry needs its icon in `logEntry` in `internal/session/log.go`.
4. **Doctor:** the program in `doctorAgents` in `internal/setup/doctor.go`.
5. **Tests:** the agent's variables in `cleared` in `internal/testenv/testenv.go`,
   and a trial in `TestEveryAgent` in `internal/pane/e2e_test.go`, which goes from
   the agent's files to the drawn pane.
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

## Running a build beside 1.x

Your Rex may run the 1.x Lua from another checkout. Give the build its own folder,
and turn its own sidecars off before the daemon of this build starts. "Trying it
beside 1.x" in the design says why. If the folder already has a `config.toml`, add
the setting there by hand, since `printf` here writes the file anew.

```sh
make build
export RAPTORPACK_HOME="$HOME/.raptorpack-trial"
mkdir -p "$RAPTORPACK_HOME/config"
printf '[sidecar]\nauto_show = false\n' > "$RAPTORPACK_HOME/config/config.toml"
bin/raptorpack daemon
```

The daemon stays in this pane, and Ctrl-C stops it. In a second pane, with the
same `export`:

```sh
bin/raptorpack status
bin/raptorpack doctor
```

To see the Session tab, open a split beside an agent, label it `raptorpack trial`,
and run `bin/raptorpack pane session` there, again with the same `export`.

The log is `~/.raptorpack-trial/state/raptorpack.log`, and the settings file is
`~/.raptorpack-trial/config/config.toml`. The conversations and Hub runs are in
`~/.raptorpack-trial/state/raptorpack.db`. A Hub run's files are in
`~/.raptorpack-trial/state/hub/`: `<id>.md` has a oneshot's answer, `<id>.err` its
errors and `hub-exec`'s own, and `<id>.exit` how the run ended. The ID is in
`raptorpack hub status`. Don't use a folder in `/tmp`: macOS deletes old files
there, and with them the list of what is installed.

- `RAPTORPACK_HOME` moves only raptorpack's own files. `setup` still changes the
  real files of Rex and the agents. `setup --dry-run` shows what it would change.
- The Tasks and Reminders plugins of a trial work on the real tasks, reminders and
  Keychain entries, which don't follow `RAPTORPACK_HOME`. Only their state files do.
- Don't run `setup` without `--only` in a trial. It would install the Rex plugin,
  and Rex doesn't have your `RAPTORPACK_HOME`, so the plugin would start a daemon
  with the normal folders.
- **Never start a plain `codex` in a trial or a test with its own
  `RAPTORPACK_HOME`, only `codex --no-daemon`.** A plain Codex runs its commands in
  the shared `codex app-server`, which has your normal environment. A raptorpack
  command there starts a second daemon with the normal folders, and that one works
  on your real Rex, where it can open sidecars.
- Run `bin/raptorpack uninstall --purge` at the end. Don't delete the folder before
  that: the list of what is installed is in it.

## Trying the skills and the Dashboard

Start a trial as above. The skills and the rex-flow plugin's scripts run `raptorpack`
from `PATH`, so every shell of the trial needs the build first, from the worktree's
root:

```sh
export RAPTORPACK_HOME="$HOME/.raptorpack-trial"
export PATH="$PWD/bin:$PATH"
```

**The rex-flow plugin in Claude Code.** In a Rex pane with these exports, load this
branch's plugin for one session, without installing it:

```sh
claude --plugin-dir plugins/rex-flow
```

Its skills, `/rex-flow:council` and the external reviews then use the trial's
daemon. When the published rex-flow is installed too, both plugins have the same name,
and which one Claude Code uses wasn't checked.

- Never run `setup --only claude-plugin` in a trial. It runs the real `claude plugin`
  commands, and when the marketplace doesn't have this version yet, `installed.json`
  doesn't list what it installed, so `uninstall` doesn't take it out again.
- `setup --only hooks-claude` follows `$CLAUDE_CONFIG_DIR`, as do the other Claude
  items. With a trial folder there your real `settings.json` stays as it is, and only
  a Claude started with the same variable gets the hooks.

**The skills in other agents.** To try a skill without installing it, tell the agent
to read `plugins/rex-flow/skills/rex-chat/SKILL.md` or `rex-hub/SKILL.md` there and
follow it. Start the agent from a shell with the exports, and Codex only as
`codex --no-daemon`.

`setup --only skills-<agent>` copies both skills into the agent's real folder, as
`RAPTORPACK_HOME` doesn't move it. Codex, Pi and OpenCode follow `CODEX_HOME`,
`PI_CODING_AGENT_DIR` and `XDG_CONFIG_HOME`, but agy and Cursor have no such variable.
So run it with `--dry-run` first, and without it only when it's fine to change those
folders. A skill folder
that 1.x linked makes the item `unavailable`, and the agent keeps reading the 1.x
skill. `uninstall` puts back what was there.

**The Dashboard.** The trial has no Rex plugin, so no palette action. Run
`bin/raptorpack dashboard` in a pane with the exports, with `--tab` for a tab of its
own. Once the tab has a thread, `Dashboard` in the CHAT of the trial's `pane session`
opens it too. Close a Dashboard tab afterwards: the rex-resume that your Rex runs
comes from the other checkout and would save it.

## Live checks

Tests can't show whether Rex and the agents do what we expect. These checks do.
They use your real programs, so run them yourself or agree on it first.

- **Rex:** `make check-live`. Compare its `GUESS` lines with "Not checked live yet"
  in the design, and correct the design, the client and `rextest` where they differ.
- **Agents' hooks:** follow [hook-checks.md](hook-checks.md) and fill in its table.
  It changes the agents' real settings, and says how to undo that.
- **Each stage:** see "Live checks" in its plan in `docs/plans/`.
