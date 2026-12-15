# raptorpack 2.0.0 design

One Go application that replaces rex-sidecar and rex-flow. Agreed on
2026-12-15. The stage plans in `docs/plans/*-raptorpack-N-*.md` follow this
document; when a plan and this document disagree, fix one of them before
writing code.

## Scope

| In 2.0.0 | Not in 2.0.0 |
| --- | --- |
| The Go app, `setup`, `doctor`, `update`, `uninstall`, settings | MCP server |
| Sidecar with the Session tab | Trust zones, messages between machines |
| Sidecar plugins: Changes first, then Tasks and Reminders | Headless Codex turns (as in agent-hub) |
| Threads with tracked questions, Hub, Dashboard, council | rex-resume and rex-crab-pond in Go |

rex-resume, rex-crab-pond and `agents/` stay on `main` as working Lua.
rex-sidecar, rex-flow and the rex-hub shim become stubs at the release (stage 7).

## Parts

One binary, `raptorpack`:

| Command | What it does |
| --- | --- |
| `daemon` | Holds all live state. The only process that talks to Rex, reads transcripts and writes state |
| `pane session\|dashboard\|settings` | Draws one Rex pane. Gets snapshots from the daemon, sends keys and clicks |
| `ask`, `wait`, `answer`, `say`, `hold`, `cancel`, `read`, `who` | Agents' conversation |
| `hub run\|send\|read\|status\|toggle\|stop\|dock\|float` | Agents running other agents |
| `dashboard [--tab\|--float]` | Opens or focuses the Dashboard |
| `sidecar toggle\|auto-show` | Opens or closes the tab's sidecar |
| `plugin list\|enable\|disable\|install\|remove\|call` | Sidecar plugins |
| `hook <agent> <event>` | Called by the agents' own hooks |
| `setup`, `doctor`, `update`, `uninstall`, `settings`, `status` | Installation and state |
| `view`, `diff`, `statusline`, `plugin-run`, `hub-exec` | Internal: run by our own panes, hooks and floats |

Commands print text, or JSON with `--json`.

The Rex plugin is one Lua file that starts the daemon and registers palette
actions and keys. An action may ask with `rex.ui.pick` and `rex.ui.input`, which
only work there, and then runs the binary, which does the work and opens any
float. Rex ends actions after 30 seconds and gives them a short `PATH`, so the
marked block in `init.lua` passes the binary's full path:
`require("raptorpack").setup{ bin = "/opt/homebrew/bin/raptorpack" }`.

## Code layout

Module `github.com/evgeny-golubev/raptorpack`, at the repository root beside
the Lua until stage 7.

| Path | Holds | Stage |
| --- | --- | --- |
| `cmd/raptorpack/main.go` | Calls `cli.Main` | 1 |
| `internal/cli/` | One file per command | 1– |
| `internal/paths/` | Every file location | 1 |
| `internal/config/` | `config.toml` | 1 |
| `internal/rex/` | The control client and the Rex types | 1 |
| `internal/rex/rextest/` | The fake Rex server for tests | 1 |
| `internal/testenv/` | `Isolate(t)`, see Tests | 1 |
| `internal/wire/` | Messages between the daemon and its clients, and the client | 1 |
| `internal/daemon/` | Lifecycle, socket server, live state | 1– |
| `internal/hook/` | Agents' hook input and output | 1 |
| `internal/setup/` | Install items, doctor, uninstall | 1 |
| `assets/` | Embedded files: Lua, hooks, skills, extras | 1– |
| `internal/agent/` | Detection (stage 1), one adapter per agent (stage 2) | 1– |
| `internal/transcript/` | Transcript state, helpers, one parser per agent | 2 |
| `internal/ui/` | Themes, boxes, widths, rows | 2 |
| `internal/session/` | The Session tab's rows | 2 |
| `internal/pane/` | The Bubble Tea programs | 2 |
| `internal/plugin/` | Manifest, protocol, host | 3 |
| `internal/view/` | Shows a file or diff in a float | 3 |
| `internal/plugins/changes/`, `tasks/` | The plugins in the binary | 3, 6 |
| `internal/store/` | SQLite | 4 |
| `internal/threads/` | Threads, asks, names, limits | 4 |
| `internal/deliver/` | Getting an ask to its agent | 4 |
| `internal/hub/` | Hub runs | 4 |
| `internal/dashboard/` | The Dashboard's rows | 5 |

Dependencies, and no others without a reason in the plan:
`github.com/coder/websocket`, `github.com/BurntSushi/toml`,
`charm.land/bubbletea/v2`, `github.com/charmbracelet/x/ansi`,
`modernc.org/sqlite` (pure Go, so the binary stays static; from stage 2, which
reads the agents' own databases). Command lines use
the standard `flag` package.

## Files

| What | Where |
| --- | --- |
| Settings | `~/.config/raptorpack/config.toml` |
| Plugins | `~/.config/raptorpack/plugins/<name>/` |
| Rex plugin | `~/.config/rex/raptorpack.lua`, loaded by a marked block in `~/.config/rex/init.lua` |
| Installed items and their checksums | `~/.local/state/raptorpack/installed.json` |
| Daemon socket and lock | `~/.local/state/raptorpack/daemon.sock`, `daemon.lock` |
| Log | `~/.local/state/raptorpack/raptorpack.log`, kept under 5 MB |
| Database | `~/.local/state/raptorpack/raptorpack.db` |
| Hub answers | `~/.local/state/raptorpack/hub/<id>.md`, `.err`, `.exit` |
| Folds, answered questions, our open panes, sidecars the user closed | `~/.local/state/raptorpack/ui.json` |
| Saved status line input | Where 1.x has it, since the crab pond reads it: `~/.claude/state/statusline/`, `~/.gemini/antigravity-cli/state/statusline/` |
| OpenCode and Cursor messages, copied from their databases | `~/.local/state/raptorpack/transcripts/<agent>/` |
| A plugin's own data | `~/.local/state/raptorpack/plugins/<name>/` |

`RAPTORPACK_HOME=<dir>` moves raptorpack's own config and state to
`<dir>/config` and `<dir>/state`, for tests and for trying a build beside the
installed one. `~/.config/rex` and the agents' files always follow `$HOME`.
State folders are 0700 and the socket 0600.

The daemon is the only writer of the state folder, except that the install
commands write `installed.json`, `setup --import` writes while the daemon is
stopped, a Hub run's wrapper writes that run's output
files, and a plugin writes its own folder.

## Talking to Rex

Only `internal/rex` does it. Checked by hand on 2026-12-15 with Rex
1.0.2-preview.2:

- Unix socket from `$REX_SERVER` (`unix://`, percent-encoded), else
  `~/Library/Application Support/rex/server.sock`.
- WebSocket on `GET /api/control`, subprotocol `rex.control.v1`.
- First frame `{"type":"hello","api_revision":37,"client":{"name":"raptorpack","label":"raptorpack"}}`.
  The answer is `{"type":"welcome","protocol":"rex.control.v1","api_revision":37,"api_server_revision":37,"limits":{"max_message_bytes":1048576},"client":{"id":…,"reconnect_token":…}}`.
  The server accepted revisions 8 and 37. The token is a secret: never log it.
- `{"type":"request","id","method","payload"}` gets
  `{"type":"response","id","payload"}` or `{"…","error":{"code","message","status"}}`.
- `session.list` works at once. `session.view` fails with `conflict` until the
  connection has called `session.attach` for that session.
- `block.method` with `{session_id, block_id, method, args}` calls a terminal
  method such as `program_status`, `process`, `input`, `format`.
- Events: `{"type":"event","payload":{"type":"session_event","payload":{"session_id","event":{"type":"block_event","payload":{"block_id","name","payload"}}}}}`.
- A call takes about 0.1 ms, and `rex` on the command line about 27 ms.

- `session.bootstrap` with `{"event_scope":"all","attach_session_ids":[…]}`
  subscribes to the whole server and attaches in one call. New sessions arrive
  as `session_created` and still need `session.attach`.
- Every frame has a `seq`. A view has a `revision`.
- These calls worked in a trial session: `session.create`, `new_window`,
  `new_split`, `new_layer`, `set_layer_state`, `move_block` (float to split),
  `float_block` (split to float), `input`, `format` and `destroy`. `destroy`
  needs the session attached too.
- A pane belongs to the client that opened it and stays at 80x24 until that
  client calls `session.disown_block` with its ID. An empty list would release
  every block of the session.
- Rex.app evens out a new split, so its share is set again with
  `session.resize_pane` 0.5 s later.
- `server.status` has the server's `instance_id`, which changes when Rex Server
  restarts. Codex's thread is found by the pane's `title`.
- `client.perform` asks Rex.app for what only it can do: select a session
  (`session.select`), mark a tab unread (`client.tab.unread`), go back
  (`client.navigate.back`).
- `input` takes `{"parts":[{"paste":"…"},{"key":"enter"}]}`. Cursor drops an
  Enter sent in the same write as a paste, so send Enter 0.5 s later, as
  `rex-flow/core.lua` does.
- A new connection with the old reconnect token got a new client ID and no
  attached sessions, so a reconnect always starts from `bootstrap`.

Rex doesn't document this protocol, so only `internal/rex` knows it. If an
update breaks it, the same `rex.API` can be implemented over `rex api call` and
`rex events --all --json`. That isn't built until it's needed.

The client answers Rex's pings and reconnects with a delay growing from 1 to 30
seconds. The daemon subscribes first, then reads the views, then applies the
events that came in between, so nothing is missed while it starts.

**Pane state** follows 1.x (`U.root_status` in `agents/util.lua`): any blocked
record wins, then any in error, then the root record, the one without an `id`.
Its `kind` and `msg` are kept. With no record the state is unknown, and the
agent's own files decide; unknown never counts as idle.

**Labels** keep their 1.x prefixes, since the Lua that stays reads them:

| Label | rex-resume | Crab pond |
| --- | --- | --- |
| `Sidecar: <tab>` | Skips it | Skips it |
| `Hub: <agent> …` | Skips it | Draws its agent |
| `Agent Dashboard`, `View: …`, `Diff: …` | Saves it when it's in a split or tab | Skips it |

Stage 5 opens the Dashboard in a tab, so it adds `Agent Dashboard` to
rex-resume's `is_helper`.

**Opening panes.** One helper in `internal/daemon` opens every split and float:
it disowns exactly the new block, starts our own programs by the running binary's
full path, and passes `RAPTORPACK_HOME` on when it's set, since Rex starts the
pane and the daemon's environment doesn't reach it. Hub agents start through the
user's login shell, which knows their `PATH`. The daemon adds `/opt/homebrew/bin`,
`/usr/local/bin`, `~/.local/bin` and `~/.cargo/bin` to its own `PATH`, for `git`,
`gh`, viewers and plugins.

**Whose pane.** Opened panes are recorded with Rex's `instance_id` in `ui.json`,
so a restarted daemon knows its own, also beside 1.x, which uses the same labels.
A `raptorpack pane` that someone started by hand works too: its tab is found from
the block in its hello.

## Daemon and clients

JSON lines on the Unix socket. The client's first line is
`{"hello":{"version","role","block"}}`, answered with `{"welcome":{"version"}}`.
Then `{"id","method","params"}` gets `{"id","result"}` or
`{"id","error":{"code","message"}}`, and the daemon sends `{"event","data"}`
lines to subscribers. Fields are only ever added.

- Commands that need the daemon start it when it isn't running: `pane`,
  `dashboard`, `sidecar`, `plugin enable|disable|call`, the conversation and
  `hub` commands.
  `status`, `hook`, `doctor`, `setup`, `update`, `uninstall`, `daemon stop`,
  `help` and `version` never do.
- A lock on `daemon.lock` keeps it to one; a second `daemon` exits 0. `daemon --replace` asks the old one
  to stop, then takes over. Hub agents live in Rex panes, so they keep running.
- A pane gets a whole new snapshot when something it shows changed, at most 5
  times a second. The daemon builds data, and the pane builds rows from it at
  its own width.
- Only the selected agent of each open sidecar has its transcript read in full.
  For the tab's other agents the adapter reads the session: title, model, context
  and whether it's working, which also fills in for an unknown Rex state.

## Sidecar

One pane on the right of each tab that has an agent. Only the Session tab by
default, and no tab bar until a plugin is on. Session keeps the 1.x boxes:
header, MEMBERS, CHAT, the main box, ADVISOR, GATE, PLAN, AGENTS, PROCESSES,
OPEN, Receipt and LOG, as `rex-sidecar/README.md` describes them at `v1.10.0`.

## Plugins

A folder with `plugin.toml`:

```toml
name = "changes"
version = "1.0.0"
protocol = 1
title = "Changes"
command = ["./changes"]
needs = ["agent", "repo"]   # also "actions"
```

The daemon runs one process per open sidecar, starting it when its tab is first
shown. JSON lines, each with a `type`:

| To the plugin | Fields |
| --- | --- |
| `init` | `protocol`, `theme`, `cols`, `rows`, `data_dir` |
| `context` | `agent`, `cwd`, `repo`, `turn_files` (each `path`, `added`, `removed`, `patch`), `last_prompt_at`, `session_id`, `window_id` |
| `resize` | `cols`, `rows` |
| `visible` | `visible` |
| `key` | `key` |
| `click` | `id` |
| `input` | `id`, `text` (absent when cancelled) |
| `call` | `id`, `action`, `args` |
| `shutdown` | |

| From the plugin | Fields |
| --- | --- |
| `render` | `rows` and `footer` (lists of `{text, style, id}`), `pinned` (rows kept on top), `selected` (first and last row) |
| `unused` | `key`: the plugin has no use for it, so the pane may take it |
| `badge` | `text` |
| `open` | `kind`: `file` with `path`, `line`; `diff` with `path`, `mode` (`staged`, `unstaged`, `head`, `base`, `untracked`) and `base`; `patch` with a `path` in `data_dir` |
| `ask_input` | `id`, `title`, `value` |
| `result` | `id`, and `result` or `error` |
| `notify` | `text` |
| `log` | `text` |

The app draws the rows, so themes, scrolling and clicks work the same in every
tab. A style is one or more names (`accent`, `dim`, `add`, `del`, `warn`,
`error`, `bold`, `reverse`), never escape codes; the app strips control characters from `text`. A plugin that
crashes shows its error in its tab and is restarted at most 3 times.

A plugin with `needs = ["actions"]` lists its actions in `plugin.toml`, each with
a name and its arguments. `raptorpack plugin call <plugin> <action> key=value…`
sends a `call` and prints the `result`. For actions the daemon runs one process
per plugin without a sidecar, started when needed.

Changes, Tasks and Reminders are in the binary as `raptorpack plugin-run <name>`
and use only this protocol. All are off by default; `setup` offers Changes.

## Conversation

A conversation is a thread, and a question inside it is tracked.

- A thread such as `t7` belongs to a tab, and every agent in the tab can read it.
  `ask` and `say` start a new one, or go on in one with `--thread t7`.
- `say "…"` adds a note and wakes nobody.
- `ask codex-1,agy-1 "…" [--wait 60]` adds one post that everyone can read, and
  one tracked request per agent asked.
- `answer 42 "…"` answers request 42 in the same thread. `hold 42 "why"` parks
  it until the user decides.
- `ask backend/codex-1 "…"` asks an agent in the tab named `backend`. That agent
  can read that thread only.
- A single question is a thread with one ask. A council is a thread with one ask
  per round.

- `wait 42` or `wait t7`, like `ask --wait`, returns when every asked agent has
  answered, and early when one is blocked, held or closed, with each one's state.
- Nobody is woken by an answer. The asker waits or reads. When a request expires
  or its agent closes, the thread gets a note that says so.

**Who speaks.** An agent is known by the pane it calls from. Only what the user
does in a raptorpack pane counts as the user. Everything else, such as a command
in a plain shell or without `$REX_BLOCK`, is `unknown` and framed like an agent,
or an agent could speak as the user by clearing a variable. It still has a tab:
its pane's, or `--tab`.

A request is `pending`, `delivered`, `answered`, `held`, `failed`, `expired` or
`cancelled`. Open ones expire after 24 hours, and the asker is told. Names such
as `claude-1` are numbered per tab and never given out again there.

Limits: 3 hops (an ask by an agent that has a delivered, open request counts one
hop more than that request), 30 new requests a minute
per sender, 20 open requests per sender, 30 wake-ups an hour per agent, 200,000
bytes per post. Over the wake-up limit nothing is lost: the request waits.

Text from another agent is always framed as such, in hooks and in what `read` and
`wait` print, and the frame says that it is never the user's approval.

## Delivery

Only asked agents are woken. For each request the daemon uses the first way that
works:

1. **A hook or plugin,** where the live check in `hook-checks.md` passed for that
   agent and that route (idle or busy).
2. **The doorbell:** one typed line and Enter, into a pane that is idle,
   unfocused, and neither blocked nor in error, at most one every 10 seconds.
   This works for all six agents and is the baseline.
3. Else the request waits.

| Agent | Busy | Idle |
| --- | --- | --- |
| Claude Code | `PostToolUse` prints `hookSpecificOutput.additionalContext` | A `SessionStart` and `Stop` hook with `asyncRewake` waits, then exits 2 with the text on stderr |
| Codex | `PreToolUse` and `PostToolUse` print `hookSpecificOutput.additionalContext` as JSON; plain text is ignored there | `Stop` prints `{"decision":"block","reason":…}` for text that came in during the turn. Later: doorbell |
| agy | `PreInvocation` prints `{"injectSteps":[{"systemMessage":{"systemMessage":…}}]}` | `Stop` prints `{"decision":"continue","reason":…}`. Later: doorbell |
| OpenCode 1 | — | A plugin calls `client.session.promptAsync` on `session.idle`. Later: doorbell |
| OpenCode 2 | — | Doorbell: it runs no version 1 plugins, and its own run in one server outside the panes |
| Pi | The extension calls `pi.sendUserMessage(text, { deliverAs: "steer" })` | The same call; Pi ignores `deliverAs` then |
| Cursor | — | Doorbell |

Known limits: `asyncRewake` needs Claude Code 2.1.69. agent-hub saw Claude stop
waking after 8 such exits in a row, and `/restart` leave a waiter that nobody
reads. Codex hooks must be trusted in `/hooks`. Codex may run hooks from its shared
`codex app-server`, outside every pane; those find no pane and deliver nothing, so
the live check decides between hooks and doorbell. OpenCode isn't installed on the
development Mac.

**Once, and what that means.** A text belongs to an agent process (block ID, PID
and start time), not just a pane, so a new agent in the same pane doesn't get
the old one's. A hook claims the text, prints it, then confirms. For
Pi and OpenCode the plugin file confirms, once its host took the text. Without a
confirmation within 10 seconds, the claim ends and the text is offered again. So
a hook that dies between printing and confirming can deliver twice, but a text
is never lost silently. The doorbell is two saved steps, pasted and sent. If the
pane gets the focus in between, Enter waits for the next chance and nothing is
pasted twice.

**Long texts.** A hook carries at most 8,000 bytes of a request, and the waiter
at most 24,000 in all. A longer one is cut, and says so with the command that
prints the whole: `raptorpack read --request 42`.

**Subagents.** A hook call made by a subagent is ignored, or it would take its
parent's messages: Claude sends `agent_id` (its `agent_type` is also set for
`claude --agent`), Codex `agent_id` or `agent_type`, and agy sets
`ANTIGRAVITY_ROOT_CONVERSATION_ID` to another conversation. Hooks do nothing
without `$REX_BLOCK`.

**Time limits.** Every hook gives up on the daemon after 2 seconds and then exits
0 without output. Only the Claude waiter stays longer, up to its
hook `timeout`, which the installed entry sets to 24 hours; the next `Stop` arms
a new one.

## Hub

`oneshot`, `interactive` and `partner` as in 1.x, with docking, live `claude`
progress, run files deleted after 7 days, and partners opened again after a Rex
restart. The daemon reopens them itself, as `rex-flow/restore.lua` does: Rex's own
resume (OSC 7577) isn't proven for minimized floats.

`rex do hub_*`, `tasks_*` and `rex_sidecar_*` keep working through the Lua file,
which defines them, and the 1.x keys, only with `setup{ v1_actions = true }`. The
installer sets that when no 1.x `require` line is active, so the two versions never
define the same names. The `chat_*` actions are gone: agents that started under 1.x
have to be restarted. A command waits as
long as asked; only the Rex actions stop at 25 seconds.

A run has a record of how it ended: by itself, stopped, closed by the user, or by
Rex going down. Only partners of the last kind come back.

## Viewer

`raptorpack view` and `diff` use leaf, else delta or bat, else less. Two things of
1.x are left out: Markdown through `glow` and pictures through the Kitty protocol.
Without leaf, Markdown shows as coloured text, and a picture says that it needs
leaf. The first file that leaf could show better offers to install it.

## Dashboard

The 1.x layout, in a float or in its own tab. Opening it again focuses the open
one. Its tab gets no sidecar.

## Installing

`setup` works from a list of items. Each one can say its state (`absent`,
`current`, `outdated`, `edited`, `unavailable`), the exact change it would make, and how to
undo it. `setup`, `doctor`, `update` and `uninstall` all use that one list.

- Every file to be changed is shown first. `--yes` skips the questions,
  `--dry-run` only shows.
- A file or folder that is a link is never written through. The change shown is the
  link being replaced, and `uninstall` puts it back.
- In a shared file, only our marked block or our JSON entries change, and every
  other byte stays.
- A changed file is backed up once as `<file>.raptorpack-backup`, and written
  through a temporary file and a rename.
- A file that the user edited is never overwritten without asking.
- `installed.json` records what is ours: a whole file's checksum, or the exact
  block or JSON entries in a shared file, and which files and empty parents we
  created. It is saved after each item, so a failure midway can be undone.
- An item can also be `unavailable`, with a reason, such as an agent that isn't
  installed or is too old.
- `setup` prints `rex config reload` and never runs it.

## When something fails

| What | Then |
| --- | --- |
| The daemon is down | Panes keep the last picture and say `reconnecting`. Hooks do nothing. Open asks are in SQLite |
| Rex refuses the connection | Logged, shown in the panes and explained by `doctor`. Nothing is typed |
| An agent's files change format | Only that agent's boxes show an error |
| An agent closes with an open ask | The asker is told. The request waits for its return until it expires |

## Tests

`make check` runs `go vet ./...`, `golangci-lint run` and `go test ./...`.

- Tests never reach the real Rex, the real home folder or an agent CLI. The
  shell they run in has `REX_SERVER` and `REX_BLOCK` set, so every test package
  that could starts with `testenv.Isolate(t)`: a temporary `HOME` and a short
  `RAPTORPACK_HOME` under `/tmp` (a Unix socket path is limited to 104 bytes), a
  `PATH` with only stubs, and every Rex, agent and XDG variable cleared.
- `rex.Dial` takes its endpoint as an argument. `internal/cli` resolves
  `$REX_SERVER`, and refuses the real socket when `testing.Testing()` is true.
- `make check-isolated` runs the tests with an unreadable `HOME`, a wrong
  `REX_SERVER` and the Go and linter caches kept. Each stage's last checks run it.
- The Lua file's own test needs `rex do`, which connects to the running server,
  as the 1.x Lua tests do. It fakes every call and is run by hand with
  `make check-lua`, never by `make check`.
- Rows are compared with golden files in `testdata/`, refreshed with `-update`.
- Live checks against the real Rex or agents are run by the user, or with the
  user's OK. They are in each plan's "Live checks" section, never a checkbox.

## Trying it beside 1.x

The user's Rex runs the 1.x Lua from another checkout until stage 7. So until
then:

- Work only in the `raptorpack` worktree, on the `raptorpack` branch.
- Run a build with its own `RAPTORPACK_HOME` and `sidecar.auto_show = false`,
  and open its pane by hand, labelled `raptorpack trial`. Not `Sidecar: …`:
  the 1.x watcher closes or takes over a second pane with that label. Close the
  trial pane afterwards, since rex-resume would save it.
- Don't edit `~/.config/rex/init.lua`, agents' settings or hooks, and don't
  reload Rex's config, without the user's OK each time.
- The `hub_*`, `tasks_*` and `rex_sidecar_*` actions are only installed once the
  old `require` lines are gone, or both versions would define them.

## Stages

| Stage | Usable result |
| --- | --- |
| 1 Core | `setup`, `doctor` and a daemon that follows Rex. `status` lists the agents. Hook checks |
| 2 Session | The sidecar with Session for six agents |
| 3 Plugins | The plugin protocol, and Changes |
| 4 Conversation | Threads, asks, delivery and Hub |
| 5 Dashboard | The Dashboard, the council and the other skills |
| 6 Tasks | Tasks and Reminders |
| 7 Release | Import from 1.x, packaging, docs, the release |

All stages are built on the `raptorpack` branch, in order. A stage starts by
writing down its base commit, and its reviews cover `git diff <base>`, which
includes uncommitted changes, and new files from `git status`, not the whole branch.

Rules for the plans: a task lists every file it touches, shared ones such as
`go.mod`, `Makefile`, `internal/cli/cli.go`, `internal/wire/wire.go` and
`assets/assets.go` too, and tasks that share one depend on each other. Live
checks never block a task; what they find is corrected afterwards.
