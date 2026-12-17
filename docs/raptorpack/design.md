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
| `daemon [--replace]`, `daemon stop` | Holds all live state. The only process that follows Rex, reads transcripts and writes state |
| `pane session\|dashboard\|settings` | Draws one Rex pane. Gets snapshots from the daemon, sends keys and clicks |
| `ask`, `wait`, `answer`, `say`, `hold`, `cancel`, `read`, `who` | Agents' conversation |
| `hub run\|send\|read\|status\|toggle\|stop\|dock\|float` | Agents running other agents |
| `dashboard [--tab\|--float]` | Opens or focuses the Dashboard |
| `sidecar toggle [--session <id>] [--block <id>]` | Opens or closes the tab's sidecar |
| `sidecar auto-show [on\|off]` | Says or changes whether sidecars open by themselves |
| `plugin list\|enable\|disable\|install\|remove\|call` | Sidecar plugins |
| `hook <agent> [<event>]`, `hook <agent> done <id>` | Called by the agents' own hooks, see Delivery |
| `setup [--yes] [--dry-run] [--only <id>,…]`, `uninstall [--yes] [--purge]`, `update` | Installation |
| `doctor`, `status` | What is installed, and what runs |
| `settings [--session <id>] [--block <id>]` | Opens the settings in a float over the tab, see Sidecar |
| `help`, `version` | The list of commands, and the version |
| `view`, `diff`, `statusline`, `plugin-run`, `hub-exec` | Internal: run by our own panes, hooks and floats, and `statusline` by the agents |
| `install-leaf [--session <id>] [--block <id>]` | Internal: opens `view --install-leaf` in a float, for the Rex plugin |
| `hook-test <pane> "text"` | Hidden: gives a pane's agent a text through its hooks |

Commands that report something print text, or JSON with `--json`; `sidecar` prints
one word. A command that fails exits 1, and one with wrong arguments 2. `status`
exits 1 without a daemon, and `doctor` when something is broken. `hook` has its own
rules, see Delivery, and `statusline` always exits 0.

The Rex plugin is one Lua file that starts the daemon and registers palette
actions and keys. An action may ask with `rex.ui.pick` and `rex.ui.input`, which
only work there, and then runs the binary, which does the work and opens any
float. Only "raptorpack: Doctor" opens its float itself, with `doctor --wait` in
it, so that it works without the daemon. Rex ends actions after 30 seconds and
gives them a short `PATH`, so the marked block in `init.lua` passes the binary's
full path: `require("raptorpack").setup{ bin = "/opt/homebrew/bin/raptorpack" }`.
It is the path that `setup` was called by, with links kept, so Homebrew's stays
right after an update. The palette has Toggle Sidecar, Sidecar Auto-Show, Settings,
Install leaf and Doctor.

Every load of Rex's config runs `raptorpack daemon` with `rex.exec.start`,
detached. When a daemon runs already, the new one exits 0. When the binary can't
be started, such as a missing one, the plugin adds one line to `raptorpack.log`
and the rest of the config still loads. It doesn't use `rex.log`, which does
nothing while a config loads. Without a state folder there is no line.

## Code layout

Module `github.com/evgeny-golubev/raptorpack`, at the repository root beside
the Lua until stage 7.

| Path | Holds | Stage |
| --- | --- | --- |
| `cmd/raptorpack/main.go` | Calls `cli.Main` | 1 |
| `internal/cli/` | One file per command | 1– |
| `internal/paths/` | Every file location | 1 |
| `internal/files/` | Replacing a file whole, and short errors about files | 2 |
| `internal/config/` | `config.toml` | 1 |
| `internal/rex/` | The control client and the Rex types | 1 |
| `internal/rex/rextest/` | The fake Rex server for tests | 1 |
| `internal/testenv/` | `Isolate(t)`, see Tests, and `Eventually` | 1 |
| `internal/wire/` | Messages between the daemon and its clients, and the client | 1 |
| `internal/daemon/` | Lifecycle, socket server, live state | 1– |
| `internal/hook/` | `raptorpack hook`: who called, the claim, each agent's output, Claude's waiter | 1 |
| `internal/setup/` | Edits of text and JSON files, the install items and their record, setup, doctor, uninstall | 1 |
| `assets/` | Embedded files: `rex/` for Rex, `hooks/` for Pi and OpenCode, later skills and extras | 1– |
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
`golang.org/x/sys` (a terminal's modes, and swapping two folders in one step),
`modernc.org/sqlite` (pure Go, so the binary stays static; from stage 2, which
reads the agents' own databases). Command lines use
the standard `flag` package.

## Files

| What | Where |
| --- | --- |
| Settings | `~/.config/raptorpack/config.toml` |
| Plugins | `~/.config/raptorpack/plugins/<name>/`, and `.install.*.tmp` there while one is installed |
| Rex plugin | `~/.config/rex/raptorpack.lua`, loaded by a marked block in `~/.config/rex/init.lua` |
| Agents' hooks | In the agents' own folders, see Installing |
| Backup of a file that setup changed | `<file>.raptorpack-backup` beside it |
| Installed items and their checksums | `~/.local/state/raptorpack/installed.json` |
| Daemon socket and lock | `~/.local/state/raptorpack/daemon.sock`, `daemon.lock` |
| Log, and the one before it | `~/.local/state/raptorpack/raptorpack.log`, `raptorpack.log.old`, together under 5 MB |
| Database | `~/.local/state/raptorpack/raptorpack.db` |
| Hub answers | `~/.local/state/raptorpack/hub/<id>.md`, `.err`, `.exit` |
| Folds, our open panes, sidecars the user closed, and whether to offer leaf | `~/.local/state/raptorpack/ui.json` |
| Saved status line input | Where 1.x has it, since the crab pond reads it: `state/statusline/` in `$CLAUDE_CONFIG_DIR` or `~/.claude`, and in `~/.gemini/antigravity-cli` |
| OpenCode and Cursor messages, copied from their databases. Copies unchanged for 30 days are deleted | `~/.local/state/raptorpack/transcripts/<agent>/` |
| A plugin's own data | `~/.local/state/raptorpack/plugins/<name>/` |

`RAPTORPACK_HOME=<dir>` moves raptorpack's own config and state to
`<dir>/config` and `<dir>/state`, for tests and for trying a build beside the
installed one. It must be a full path, and a short one, since a Unix socket path
is limited to 104 bytes. `~/.config/rex` always follows `$HOME`, and the agents'
files follow `$HOME` or the agent's own variable. A `RAPTORPACK_HOME` exported in
a shell doesn't reach the Rex plugin, so the daemon that the plugin starts uses
the normal folders.

The state folder is 0700. The socket, the lock, `installed.json`, `ui.json` and the
copied messages are 0600, as is a log that the daemon creates. The daemon doesn't
start when its state folder is a link or belongs to another user.

The daemon is the only writer of the state folder, except that the install
commands write `installed.json`, `setup --import` writes while the daemon is
stopped, the Rex plugin logs that it can't start the daemon, a Hub run's wrapper
writes that run's output files, and a plugin writes its own folder.

Each stage adds the keys it uses to `config.toml`:

| Key | Value | Default |
| --- | --- | --- |
| `log.level` | `debug`, `info`, `warn` or `error` | `info` |
| `sidecar.auto_show` | `true` or `false`, see Sidecar | `true` |
| `sidecar.width` | 10 to 90, in percent of the tab's width | 30 |
| `plugins` | The names of the plugins that are on, in the order of their tabs | None |

An unknown key or a wrong type is an error that names the key and its line. The
daemon reads the file again every 2 seconds. It writes the file only for
`sidecar auto-show on|off`. The `plugin` commands, the settings screen and `setup`
write it themselves. Each changes only its own key. When it can't, such as in a
broken or read-only file, it fails and the file stays as it is. Comments inside a
changed list move to the list's top.

## Talking to Rex

Only `internal/rex` does it. The daemon holds the connection. `doctor` makes one of
its own when the daemon has none, and only reads. Checked by hand on 2026-12-15
with Rex 1.0.2-preview.2:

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
  as `session_created` and still need `session.attach`. The daemon sends an empty
  list, and then attaches each session with a call of its own.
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
- `session.focus_block` with `{session_id, block_id}` gives a pane the focus. The
  daemon calls it when one of our floats closes (checked on 2026-12-17).
- After a restart of Rex Server, floats come back as plain shells, as splits do, and
  the daemon closes ours (checked on 2026-12-17).

**Not checked live yet.** This comes from Rex's docs or is assumed, and the code
and the fake server in `rextest` rely on it. For the first four, `make check-live`
prints what Rex does:

- `seq` counts a connection's events from 1, and starts again after a reconnect.
  An answer has the `seq` of the last event that was queued when its request
  started, so events up to it are already in the answer.
- Whether calls and events of a pane also work after `bootstrap` with
  `event_scope` `all` and without `session.attach`. Attaching works either way.
- The root record has no `id`, or an empty one, in the answer of `program_status`.
- The fields of `session_created`, `session_destroyed` and `session_view_changed`.
  Of all other events the daemon uses only the type, session, pane and `seq`.
- Without `attach_session_ids`, or with `null`, `bootstrap` attaches a session that
  Rex picks.
- A request's `id` has to be a string. Rex closes the connection over a number.
- `event_dropped` means that events were lost, so everything is read again.
- `server.version` has the version as `rex_version`. Without this method the version
  stays unknown, and all else works.
- `session.view` has the `layout` tree with its `split_id`s, and `session.new_split`
  takes one of those as its `anchor_id`.
- `block.close` closes one pane, and also ends one that Rex keeps for an undo.
- A pane whose client has lost its connection can be disowned and sized like ours.

Only `internal/rex` knows this protocol, since a Rex update may change it. If one
breaks it, the same `rex.API` can be implemented over `rex api call` and
`rex events --all --json`. That isn't built until it's needed.

The client answers Rex's pings and reconnects with a delay growing from 1 to 30
seconds. It doesn't repeat a call that was in flight: that fails with
`rex.ErrDisconnected`, and may still have run. The daemon subscribes first, then
reads the views, then handles the events that came in between, so nothing is
missed while it starts. An event about a pane, a label or the active tab makes it
read that part again with one call. It skips an event whose `seq` isn't above that
of the answer it has.

**Pane state** follows 1.x (`U.root_status` in `agents/util.lua`): any blocked
record wins, then any in error, then the root record, the one without an `id`.
Of several blocked records, or several in error, the root record comes first.
`msg` is kept, and for a blocked record its `kind`: `permission`, `question` or
`auth`. A state that we don't know counts as idle, as Rex's docs ask. Without a
blocked, failed or root record the pane's state is unknown, and the agent's own
files decide; unknown never counts as idle.

**Finding agents.** Only the file name in `argv0` counts, in any case: `claude`,
`codex`, `agy`, `pi`, `opencode` or `.opencode`, `cursor-agent` or `agent`. The
pane's foreground program is looked at first, then the programs it runs under,
nearest first. In a pane labelled `Hub: …` the direct children of the foreground
program count too, but nothing below them. An agent process is its kind, PID and
start time, which comes from `ps`, so a reused PID isn't the same agent. A shell or
a launcher (Cursor, Pi) can become the agent under the same PID without a
`process_changed`. So a new pane without an agent, and one whose process changed,
gets three more looks, 1, 3 and 6 seconds later, or until the agent is found. Each
is one call to Rex, and `ps` runs only for an agent that was found. A Hub pane
without an agent, and a pane where something couldn't be read, are read again after
1, 2, 4 … 30 seconds. What Rex can't say about one pane is unknown for that pane
only.

**Labels** keep their 1.x prefixes, since the Lua that stays reads them:

| Label | rex-resume | Crab pond |
| --- | --- | --- |
| `Sidecar: <tab>` | Skips it | Skips it |
| `Hub: <agent> …` | Skips it | Draws its agent |
| `Agent Dashboard`, `View: …`, `Diff: …` | Saves it when it's in a split or tab | Skips it |
| `raptorpack: Settings` | The same | Has no rule for it, as no agent runs there |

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
lines to subscribers. An `id` is a number from 1, and a line has at most 4 MiB.
Fields are only ever added, and unknown ones are ignored.

| Method | Params | Result |
| --- | --- | --- |
| `subscribe` | `event` | None. The event's lines follow, without the state so far |
| `status` | | `version`, `rex`, `agents` |
| `stop` | | None. Never changes, since a daemon of another version has to know it |
| `hook_claim` | `agent`, `pid`, `started`, `event` | `claim` and `text`, or neither when nothing waits or a `hook_wait` of the same process is open |
| `hook_wait` | The same | The same, once a text comes; `replaced` when a newer wait took its place |
| `hook_confirm` | `claim` | None |
| `hook_test` | `block`, `text` | None |
| `sidecar_toggle` | `tab_id`, `block_id` or `session_id`, and `started` | `shown` |
| `sidecar_auto_show` | `on`, or nothing to only ask | `on` |
| `session_follow` | | `folded`: the names of the folded boxes, and `plugins` as in `plugin_tabs`. From then on this client gets `session_snapshot`, `session_hidden` and the plugins' events |
| `session_pin` | `block` | None. Shows this agent whichever pane has the focus, until it leaves the tab. An empty `block` follows the focus again |
| `session_fold` | `box`, `folded` | None. Saved, and the same in all sidecars |
| `plugin_show` | `plugin`, empty for Session, `cols`, `rows` | None. Says which tab is shown, and how much room it has. The first one starts the plugin |
| `plugin_key`, `plugin_click` | `key`, or `id` | None. For the plugin shown last |
| `plugin_input` | `id`, and `text` unless it was cancelled | None. The same |
| `settings_open`, `leaf_install` | `block_id`, else `session_id`, else the hello's `block` | None. Opens the settings, or the question about leaf, in a float over that tab |
| `leaf_offer` | | `ask`: whether this float may offer leaf. It then counts as asked in its tab |
| `leaf_never` | `on` | None. Saved: whether leaf is never offered again |

`hook_claim` and `hook_wait` are about the pane in the hello's `block`.
`hook_confirm` needs no block, so another process can confirm. `session_follow`,
`session_pin` and the `plugin_…` methods are about the hello's `block` and this
connection, and `session_follow` comes first. `leaf_offer` is about the float in the
hello's `block`.

`sidecar_toggle` takes the tab by its ID, else by a pane in it, else the one that
the session shows. `started` says that the caller started the daemon for this: a
sidecar that the new daemon opened by itself then stays, or the toggle would hide
it.

| Event | Data | Goes to |
| --- | --- | --- |
| `status_changed` | None | Subscribers |
| `folds_changed` | `folded` | Subscribers |
| `session_snapshot` | All that the Session tab shows | The client that called `session_follow`, without a subscription |
| `session_hidden` | `hidden`: whether the pane's tab is behind another one | The same. Until it comes, the tab is shown |
| `plugin_tabs` | `plugins`, each with `name`, `title`, `badge`, `error` and `stopped` | The same |
| `plugin_render` | `plugin`, and `render` as the plugin sent it, cleaned | The same |
| `plugin_unused` | `plugin`, `keys` | The same |
| `plugin_ask` | `plugin`, and `question`, or `null` to close the open one | The same |
| `plugin_notice` | `plugin`, `text` | The same |

For the status, subscribe, call `status`, and call it again after each event. A
hook call or a pane's title alone doesn't send one. For the folds, subscribe before
`session_follow`.

Error codes are `unknown_method`, `bad_params`, `bad_result`, `stopping`, `failed`,
whose message says why, and `no_agent`, which also comes while the daemon isn't
connected to Rex.

- The client compares the versions, and fails when they differ. `status`, `doctor`,
  `daemon stop` and `daemon --replace` send an empty version and accept any daemon.
- The daemon never waits for a client: one with 64 unread lines is dropped.
- Commands that need the daemon start it when it isn't running: `pane`,
  `dashboard`, `sidecar`, `settings`, `install-leaf`, `plugin call`, the conversation
  and `hub` commands. The other `plugin` commands only change files, and `view` and
  `diff` work without a daemon.
  `status`, `hook`, `hook-test`, `statusline`, `doctor`, `setup`, `update`,
  `uninstall`, `daemon stop`, `help` and `version` never do, and neither does a
  pane that is open already.
- A lock on `daemon.lock` keeps it to one; a second `daemon` exits 0.
  `daemon --replace` asks the old one to stop, then takes over. `daemon stop`
  waits until it has ended, and also succeeds when none runs. Both give up after
  5 seconds. Hub agents live in Rex panes, so they keep running.
- A pane gets a whole new snapshot when something it shows changed, at most 5
  times a second, and at once when a turn ends. The daemon builds data, and the
  pane builds rows from it at its own width. Clocks move in the pane, without a
  snapshot.
- Only the selected agent of each open sidecar has its transcript read in full.
  For the tab's other agents the adapter reads the session: title, model, context
  and whether it's working, which also fills in for an unknown Rex state.

**How often it reads:**

| What | When |
| --- | --- |
| The selected agent's transcript | Every 0.2 s while it works, else every second, at most 1 MiB at a time |
| The session of each agent in the tab, and the selected one's branch and plan | Every 2 s. An adapter may keep what it read for up to 5 s, and Codex's usage limits for 30 s |
| `ps`, for the selected agent's background tasks | Every 2 s while one is open, shared by all sidecars |
| The selected agent's subagents | Every 2 s while it or one of them works or its transcript grows, else every 10 s |
| The tabs of each session that has an agent, for opening and closing sidecars | Every 2 s, and after each change in Rex except a pane's title |

All but the last is only read while the pane's tab is shown. The active tab of
every Rex session counts as shown, also of one that you don't look at.

**Limits of what it reads:**

- A transcript line may have 32 MiB, since a prompt can hold several pictures. A
  longer one is skipped and counts as a broken line.
- A turn keeps 4 MiB of changes. What doesn't fit still counts in a file's added
  and removed lines.
- An OpenCode answer that never ended is left out once a later one exists, since
  OpenCode was killed meanwhile.

## Sidecar

One pane on the right of each tab that has an agent. Only the Session tab by
default. Session keeps the 1.x boxes:
header, MEMBERS, CHAT, the main box, ADVISOR, GATE, PLAN, AGENTS, PROCESSES,
OPEN, Receipt and LOG, as `rex-sidecar/README.md` describes them at `v1.10.0`.
OpenCode's sessions are read from version 2 only. Version 1 has the hooks but no
Session.

**Opening and closing.** Only agents in a split count, not those in floats, in
`Hub: …` panes or in our own and the crab pond's panes.

- With `sidecar.auto_show`, a sidecar opens once the tab has an agent: on the right
  of the whole tab, `sidecar.width` wide, and without taking the focus. A daemon
  that starts does the same in the tabs that have an agent already.
- A tab gets this one chance until its last agent has left. So turning the
  setting on later opens nothing in a tab that has an agent.
- It closes with the tab's last agent.
- When Rex's answer to opening one is lost, the daemon takes over the new pane with
  the same label whose program connects to it. For 5 seconds it opens no second one.
  One that comes later than that is a second sidecar in the tab: the toggle hides
  both, and the tab counts as closed only when both are gone.
- One that the user closed, by hand or with the toggle, stays closed until the tab
  has no agent any more or the toggle opens it, also after a daemon restart. One
  whose program failed counts as closed by the user.
- The toggle works whatever the setting is, but only in a tab with such an agent.
  Turning the setting off closes nothing.
- A changed `sidecar.width` resizes the open ones. Until then a width that the user
  dragged stays.
- Only panes that `ui.json` lists for the running Rex Server are closed or resized.
  Other `Sidecar: …` panes, such as those of 1.x, are left alone.
- A restart of Rex Server brings sidecars and our floats back as plain shells with the
  same block IDs. The daemon closes those that are idle login shells, and opens new
  sidecars as usual, but no floats. It waits up to 20 seconds for Rex to bring them
  back and start their shells. One that runs something else is in use and stays. Which
  sidecars the user had closed is forgotten.

**Tabs.** While a plugin is on, a tab bar shows Session, the plugins with their badges,
the place in the rows when there are more than fit, and the `⚙`. When the shown tab has
no room, a `…` takes the place of those before it.

- `1` to `9`, `Tab`, `←` and `→` change the tab, and never reach a plugin. Every other
  key goes to the shown plugin first. What it gives back does the same as on Session.
- Each tab keeps its own place while another one is shown.
- `,` opens the settings on every tab whose plugin has no other use for it, and so does a
  click on the `⚙`. Without a tab bar only `,` does.

**Settings.** `pane settings` in a float: auto-show, the width in steps of 5, and the
plugins, which can be turned on and off and moved. Each change is saved at once, and
the daemon takes it over when it reads the file again. The screen reads the file every
second and before each change. While `config.toml` is broken it shows the error and
changes nothing. A plugin that can't be loaded can't be turned on.

**Floats.** Files, diffs and the settings open in a float over the sidecar's tab, with one
per tab: a new one replaces the one before. When it closes, the pane that it was opened
for gets the focus back, if its tab is still in front. That is the sidecar, or for the
palette and the commands the named pane. With only a session it is the pane that had the
focus. Floats outlast their sidecar and the daemon. Only those in `ui.json` are closed,
so the floats of 1.x stay.

**Masking.** Credentials are shown as `•••` in commands and their descriptions and
errors, tests, searches, URLs, permission checks and the questions in OPEN. Not
masked are prompts, subagents' descriptions and replies, session titles, the texts
of plans and tasks, and most file paths.

Masking goes by names and shapes, so it misses a secret that has neither:

- short options (`-ppw`, `-uuser:pw`), and names such as `pass`, `pin` and `sig`
- a secret after a space only ("the password is x"), and later items of a list
- encoded text (`token%3Dx`), logins without `://`, and most of a private key's text
- unusual quoting, such as a space right after a quote that opens inside a value

## Plugins

A plugin is a folder with `plugin.toml` and a program that speaks JSON lines. The
manifest, all messages, the limits and an example are in [plugins.md](plugins.md).
This section is about raptorpack's side.

- The app draws the rows, so themes, scrolling and clicks work the same in every tab.
- There is no sandbox. A plugin is a program that the user trusts, and
  `plugin install` says so.
- The daemon runs one process per open sidecar, from the first visit of the tab on. It
  starts once the agent's folder and repository are known, or after a second without
  them. Nothing in the daemon waits for a plugin, except its own end: up to 4.5 seconds.
- A sidecar gets a plugin's events at most every 50 ms, and of each kind only the last.
  Keys that come back are all kept.
- A line has at most 1 MiB. In `context` the daemon leaves out the largest patches
  until it fits, with `cut`, and then the last files.
- `open` only takes files in the agent's repository or folder or in the plugin's
  `data_dir`, after links are resolved. Of a link that it shows a diff of, only the
  folder counts. The daemon deletes a patch file when its float has closed or can't
  open, or when it stops. A daemon that was killed leaves them.
- `plugin install` checks a copy beside the installed plugins and moves that same copy
  into place in one step, also for an update. So a source that changes after the
  question changes nothing. `git clone` runs no hooks, and takes no submodules and no
  `ext::` URLs.

Changes is in the binary as `raptorpack plugin-run changes`, and uses only this
protocol. It is off by default, and `setup` offers it. Tasks and Reminders follow in
stage 6.

- It reads git 2 seconds after the last reading while it's shown, and else once a
  minute for its badge. `gh` is asked once for each branch while the tab is shown, and
  then at most every 5 minutes. When it fails, or the branch changed meanwhile, the last
  answer for the branch stays, and the next call comes after 30 seconds, then twice as
  long each time, up to 5 minutes. The rows never wait for it, so a pull request shows as
  Branch until the answer comes.
- When git fails, its error shows above the last rows, which stay. Last Turn comes from
  the agent, so it shows that error only when it has no rows and git never answered.
- Whether it shows the tree, and the folds by repository, are in `settings.json` in its
  `data_dir`. All sidecars share that file, so it's written under a lock.
- For a file whose patch is cut it opens the uncommitted changes from git instead, when
  git lists the file as changed. Else it shows what there is of the patch.

**Actions** come in stage 6. `raptorpack plugin call <plugin> <action> key=value…`
sends a `call` and prints the `result`. For actions the daemon runs one process per
plugin without a sidecar, started when needed. Until then the manifest's actions are
only checked.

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
`wait` print: a request to act on, not from the user, and never the user's approval.

## Delivery

Only asked agents are woken. For each request the daemon uses the first way that
works:

1. **A hook or plugin,** where the live check in `hook-checks.md` passed for that
   agent and that route (idle or busy).
2. **`codex queue`,** for an idle Codex whose session ID its hooks have told us. It
   carries only the doorbell line, since Codex takes it as the user's own words. The
   line says to read the request and act on it; reading alone isn't enough.
3. **The doorbell:** one typed line and Enter, into a pane that is idle,
   unfocused, and neither blocked nor in error, at most one every 10 seconds.
   This works for all six agents and is the baseline.
4. Else the request waits.

| Agent | Busy | Idle |
| --- | --- | --- |
| Claude Code | `PostToolUse` prints `hookSpecificOutput.additionalContext` | A `SessionStart` and `Stop` hook with `asyncRewake` waits, then exits 2 with the text on stderr |
| Codex | `SessionStart`, `PreToolUse` and `PostToolUse` print `hookSpecificOutput.additionalContext` as JSON; plain text is ignored there. From stage 4 Codex's hooks only tell the session ID | `Stop` prints `{"decision":"block","reason":…}` for text that came in during the turn. Later: `codex queue` with `--no-daemon`, else doorbell |
| agy | `PreInvocation` prints `{"injectSteps":[{"systemMessage":{"systemMessage":…}}]}` | `Stop` prints `{"decision":"continue","reason":…}`. Later: doorbell |
| OpenCode 1 | — | A plugin calls `client.session.promptAsync` on `session.idle`. Later: doorbell |
| OpenCode 2 | — | Doorbell: it runs no version 1 plugins, and its own run in one server outside the panes |
| Pi | The extension calls `pi.sendUserMessage(text, { deliverAs: "steer" })` | The same call; Pi ignores `deliverAs` then |
| Cursor | — | Doorbell |

A row that hasn't passed in `hook-checks.md` isn't checked live.

`hookSpecificOutput` also has the event's name as `hookEventName`. Without a text
a hook prints nothing. The names of the events in `raptorpack hook <agent> <event>`:

| Agent | Events |
| --- | --- |
| `claude` | `post-tool`, and `wait` for the waiter |
| `codex` | `session-start`, `pre-tool`, `post-tool`, `stop` |
| `agy` | `pre-invocation`, `stop` |
| `pi`, `opencode` | None: prints `{"id","text"}` or nothing. `done <id>` confirms |

- **Claude's waiter** takes a text at once while it's open, also when Claude is
  busy. `PostToolUse` gets one only when no waiter is open. One wake-up takes all
  waiting texts that fit. Each agent process has one waiter, and a new one ends
  the old one. `claude -p` has none.
- **agy:** `Stop` does nothing when agy gives a `terminationReason` other than
  `NO_TOOL_CALL`, so a text doesn't continue what the user cancelled.
- **Pi:** the extension asks when Pi starts or stops working, when a turn or a tool
  ends, and every 5 seconds while Pi is idle. It doesn't ask while Pi
  compacts, for at most 120 seconds.
- **OpenCode 1:** only a session without a parent is asked for. The text goes in
  with the agent and model of the user's last message.

Known limits: `asyncRewake` needs Claude Code 2.1.69. agent-hub saw Claude stop
waking after 8 such exits in a row, and `/restart` leave a waiter that nobody reads;
neither happened with Claude Code 2.1.348. Codex 0.178.0 doesn't
follow a text at the end of a turn, see `hook-checks.md`. Codex hooks must be trusted in `/hooks`.
Codex may run hooks from its shared `codex app-server`, outside every pane; those
find no pane and deliver nothing, so the live check decides between hooks and
doorbell. OpenCode isn't installed on the development Mac.

**Once, and what that means.** A text belongs to an agent process (block ID, PID
and start time), not just a pane, so a new agent in the same pane doesn't get
the old one's. A hook claims the text, prints it, then confirms. For
Pi and OpenCode the plugin file confirms, once its host took the text. Without a
confirmation within 10 seconds, the claim ends and the text is offered again. A
late confirmation still counts, unless the text was claimed again. So a hook that
dies between printing and confirming can deliver twice, but a text is never lost
silently. Until stage 4 the texts come only from `hook-test` and are kept in the
daemon's memory, so a restart loses them. The doorbell is two saved steps, pasted
and sent. If the pane gets the focus in between, Enter waits for the next chance
and nothing is pasted twice.

**Long texts.** A hook carries at most 8,000 bytes of a request, and the waiter
at most 24,000 in all. A longer one is cut, and says so with the command that
prints the whole: `raptorpack read --request 42`. Until stage 4 there is no such
command, and the note only gives the two sizes.

**Who called.** A hook knows its pane from `$REX_BLOCK`, and its agent from the
processes above it: the nearest agent there. Its kind, PID and start time must be
those that the daemon found in the pane. When the nearest agent is of another
kind, an agent runs another one's hooks, and the call is ignored.

**Subagents.** A hook call made by a subagent is ignored, or it would take its
parent's messages: Claude sends `agent_id` (its `agent_type` is also set for
`claude --agent`), Codex `agent_id` or `agent_type`, and agy a `rootConversationId`
that differs from `conversationId`. Without that field, before agy 1.5.22, its hooks
do nothing. Hooks do nothing without `$REX_BLOCK`.

**Time limits.** Every hook gives up on the daemon after 2 seconds and then exits
0 without output, also when the daemon has another version. Only the Claude
waiter stays longer, up to its hook `timeout`, which the installed entry sets to
24 hours; the next `Stop` arms a new one. It connects again when the daemon
restarts. It ends when its Claude is gone, when no daemon answers at its start, or
when the daemon has another version. So after an update an idle Claude has no
waiter until its next `Stop`.

## Hub

`oneshot`, `interactive` and `partner` as in 1.x, with docking, live `claude`
progress, run files deleted after 7 days, and partners opened again after a Rex
restart. The daemon reopens them itself, as `rex-flow/restore.lua` does: Rex's own
resume (OSC 7577) isn't proven for minimized floats.

`rex do hub_*`, `tasks_*` and `rex_sidecar_*` keep working through the Lua file,
which defines them, and the 1.x keys, only with `setup{ v1_actions = true }`. The
installer sets that when no 1.x `require` line is active, so the two versions never
define the same names. When those lines come or go, the item `rex-plugin` is
`outdated` until `setup` runs again. The `chat_*` actions are gone: agents that
started under 1.x have to be restarted. A command waits as long as asked; only the
Rex actions stop at 25 seconds.

A run has a record of how it ended: by itself, stopped, closed by the user, or by
Rex going down. Only partners of the last kind come back.

## Viewer

`raptorpack view` and `diff` use leaf, else delta or bat, else less. Two things of
1.x are left out: Markdown through `glow` and pictures through the Kitty protocol.
Without leaf, Markdown shows as coloured text, and a picture says that it needs
leaf.

The first file or diff that leaf could show better asks whether to install it with
Homebrew: `i` now, `n` not now, `d` don't ask again. After 30 seconds without an answer
it opens without leaf. It asks once per tab until Rex Server restarts, and only with
Homebrew, with the daemon and in a float that the daemon opened. The answers are in
`ui.json`, as `leaf_asked` and `leaf_never`. `view --install-leaf`, which the palette
opens, also asks after "don't ask again". The import in stage 7 turns `leaf_ask = false`
of 1.x into `leaf_never`.

## Dashboard

The 1.x layout, in a float or in its own tab. Opening it again focuses the open
one. Its tab gets no sidecar.

## Installing

`setup` works from a list of items. Each one can say its state, the exact change it
would make, and, except for `plugin-changes`, how to undo it. `setup`, `doctor`,
`update` and `uninstall` all use that one list:

| Item | What it installs |
| --- | --- |
| `rex-plugin` | `~/.config/rex/raptorpack.lua`, and the marked block at the end of `init.lua` |
| `hooks-claude` | `SessionStart`, `Stop` and `PostToolUse` in `settings.json` in `$CLAUDE_CONFIG_DIR` or `~/.claude` |
| `hooks-codex` | `SessionStart`, `PreToolUse`, `PostToolUse` and `Stop` in `hooks.json` in `$CODEX_HOME` or `~/.codex` |
| `hooks-agy` | The named hook `raptorpack` with `PreInvocation` and `Stop` in `~/.gemini/config/hooks.json` |
| `hooks-pi` | `extensions/raptorpack.ts` in `$PI_CODING_AGENT_DIR` or `~/.pi/agent` |
| `hooks-opencode` | `opencode/plugins/raptorpack.ts` in `$XDG_CONFIG_HOME` or `~/.config` |
| `statusline-claude` | `statusLine` in `settings.json` in `$CLAUDE_CONFIG_DIR` or `~/.claude` |
| `statusline-agy` | `statusLine` in `~/.gemini/antigravity-cli/settings.json` |
| `pi-status` | `extensions/rex-status.ts` in `$PI_CODING_AGENT_DIR` or `~/.pi/agent`, which tells Rex and the sidecar Pi's session and state |
| `plugin-changes` | No file: it turns Changes on, in `plugins` in `config.toml` |

| State | Means |
| --- | --- |
| `absent` | Nothing of it is there |
| `current` | It is what this binary writes |
| `outdated` | It is ours, but from another version, without one of its files, or with a change that a crash cut off |
| `edited` | It isn't what `installed.json` lists, or has only some of our entries |
| `unavailable` | It can't be installed here, with the reason |

- An item is `unavailable` when its agent isn't installed or is too old (Claude Code
  before 2.1.69) or too new (OpenCode 2), when its agent's variable isn't a full
  path, when a file can't be read or is behind a linked folder, and for
  `rex-plugin` when `init.lua` has a top-level `return`, since nothing may follow
  it, or a long bracket with three or more `=`, which setup can't read. The agent
  is only looked at while nothing of the item is installed, and only for the chosen
  items. For an installed one `doctor` looks.
- A status line item is also `unavailable` when the user has a status line of their
  own. `setup` and `doctor` then show the one line to add to its script, so that the
  sidecar gets its input too. When the user replaces ours, theirs stays.
- `pi-status` is the file that 1.x users installed by hand. The same copy counts as
  `current`, and `uninstall` leaves it.
- A `return` after our block does no harm, but such a bracket counts anywhere in
  `init.lua`, also when the plugin is installed.
- When an installed item becomes `unavailable`, `setup` says why and leaves it as it
  is. `uninstall` still removes it, unless its file can't be read.
- `setup` offers every available item, and the user turns them on and off.
  `--only` names the items instead.
- `plugin-changes` is a setting and not a file of ours, so it isn't in `installed.json`.
  It is off until the user chooses it: `--yes` and `--dry-run` alone leave it out, and
  `--only plugin-changes` takes it. Its state is `current` when Changes is on,
  `unavailable` when `config.toml` is broken, and else `absent`. `uninstall` leaves
  Changes on and says so. `update` must not choose such an item, or it would turn on
  what the user has turned off.
- Every file to be changed is shown first, with the block or the JSON entries of
  ours that come and go. Nothing else in the file is shown, since it may hold a
  token. Of a part of ours that was edited, only its name is shown, for the same
  reason. For a whole file there is only its path and its number of lines. `--yes`
  skips the questions and leaves edited items alone, `--dry-run` only shows.
  Without a terminal `setup` needs one of them, and `uninstall` needs `--yes`.
- Nothing is written through a link. A link to a file is replaced by a real file,
  and `uninstall` puts the link back. When the new file has something that the
  link's target lacks, it stays, and the message says to copy it there. The next
  `uninstall` then puts the link back. `setup` never does, since it doesn't show it.
  A link whose folder is now behind a link stays in the list, with a message.
- A linked folder is left alone, and the item is `unavailable`. That covers every
  folder below home, and outside it every one that an agent's variable leads
  through, except for links that belong to root, such as `/tmp` and `/var` on macOS.
  `setup` and `uninstall` don't run when the state folder is behind such a link.
- When an agent's variable names the installed folder in another way, such as
  `/private/tmp/x` for `/tmp/x`, the recorded path is used, so nothing moves.
- In a shared file, only our marked block or our JSON entries change, and every
  other byte stays. Our entries come after the ones that are there, since Codex
  stores a hook's trust by its position and its content.
- A hook's command has the binary's full path in quotes. Claude's and Codex's
  entries are groups, `{"hooks":[{"type":"command","command":…}]}`, without a
  `matcher`, so they run for every tool. agy's are the inner object alone.
- A file is backed up once as `<file>.raptorpack-backup` before its first change,
  and written through a temporary file and a rename. A link's target keeps the old
  content, so it needs no backup. `uninstall` deletes the backup when the file is
  the same again. A file that is gone is written again with its backup's permissions.
- A part of raptorpack that `installed.json` doesn't list counts as edited, so
  `setup` asks before it takes it over, and `--yes` leaves it alone. It belongs to
  an install with another `RAPTORPACK_HOME`, which has to be uninstalled first, or
  the list was lost. A hook of ours is known by its command without the folder, a
  plugin file by its first line. Such a file isn't backed up, and `uninstall`
  deletes it once it was taken over. Two installs at the same time aren't supported.
- A file that the user edited is never overwritten without asking. One that is
  read-only, or that changed since it was shown, isn't written at all. All files
  are checked for that before the first one is written.
- When a whole file of the user's was replaced and its backup is gone or changed,
  `uninstall` leaves the item and says so.
- `installed.json` records what is ours: a whole file's checksum, or the exact
  block or JSON entries in a shared file, the links we replaced, and which files,
  folders and empty parents we created. It is saved before and after the changes of
  each item. In between it lists the old and the new, and the checksum of the file
  without the change. So after a crash the next `setup` finishes the change, and
  `uninstall` undoes it, both also with `--yes`. Only a file that the user edited,
  and that the change didn't reach, still counts as edited: without `--yes` both
  ask again, and with it they leave the item alone and name the file.
- `setup` stops at the first failure.
- Only one `setup` or `uninstall` runs at a time. The lock is on the home folder,
  since runs with another `RAPTORPACK_HOME` change the same agents' files.
- `uninstall` stops the daemon first. It takes our part out of shared files before
  it deletes a whole file, so `init.lua` never loads a missing `raptorpack.lua`.
- `--purge` also deletes the settings and the state, but not while an item is still
  installed, also one that `installed.json` doesn't list, and never through a link.
  It deletes only files that it knows by name and kind, and their folders when
  they are empty then. The plugins' data folders go with all that is in them.
  Installed plugins stay, since someone may have written one there by hand. It names
  what stays there. The status lines saved in the agents' own folders stay too, since
  1.x uses the same files. A stage that adds a file to the settings or the state adds
  its name to `findOwnFiles` in `internal/setup/run.go`. A part of another install can
  stay, and the message says which folders to delete by hand then.
- `doctor` changes nothing, and starts nothing but the agents' `--version`. Each
  problem it finds has its fix. It also says when something that is listed is gone,
  when `config.toml` can't be read, and when `$REX_CONFIG` or `$XDG_CONFIG_HOME` makes
  Rex read another `init.lua` than ours.
- With the Rex plugin, `setup` and `uninstall` print `rex config reload`. They never
  run it.

## When something fails

| What | Then |
| --- | --- |
| The daemon is down | Panes keep the last picture and say `reconnecting`. Hooks do nothing. Open asks are in SQLite |
| The daemon has another version, as after an update | Open panes keep the last picture and name both versions. They have to be opened again |
| Rex refuses the connection | Logged, shown in the panes and explained by `doctor`. Nothing is typed |
| `config.toml` has an error | Logged with its line. The settings from before stay, or the defaults at the start, so `sidecar.auto_show` is on then and no plugin. `doctor` and the settings screen show the error |
| A plugin crashes or can't be loaded | Its tab shows why. After a crash it is started again up to 3 times, and then when its tab is shown again |
| The Rex plugin can't start the daemon | One line in `raptorpack.log`. `doctor` says that the daemon isn't running |
| An agent's files change format | Only that agent's boxes show an error |
| An agent closes with an open ask | The asker is told. The request waits for its return until it expires |

## Tests

`make check` runs `go vet ./...`, `golangci-lint run`, `go test ./...` and, when
Node is installed, the tests of the Pi and OpenCode files.

- Tests never reach the real Rex, the real home folder or an agent CLI. The
  shell they run in has `REX_SERVER` and `REX_BLOCK` set, so every test package
  that could starts with `testenv.Isolate(t)`: an empty temporary `HOME`, a short
  `RAPTORPACK_HOME` under `/tmp` (a Unix socket path is limited to 104 bytes), a
  `PATH` with one empty folder, where the test puts its stubs, and every Rex,
  agent and XDG variable cleared.
- `rex.Dial` takes the socket as an argument. `rex.Endpoint` finds it from
  `$REX_SERVER`, and in a test refuses every socket outside `/tmp` and the
  temporary folder.
- `make check-isolated` runs the tests with an unreadable `HOME`, a wrong
  `REX_SERVER` and the Go and linter caches kept. Each stage's last checks run it.
- The Lua file's own test needs `rex do`, which connects to the running server,
  as the 1.x Lua tests do. It fakes every call and is run by hand with
  `make check-lua`, never by `make check`.
- `make check-live` tries `internal/rex` in the real Rex, in a session that it
  creates and destroys. Its test has the build tag `live`, so nothing else runs
  it, and it is the only one that may use the real socket.
- Rows are compared with golden files in `testdata/`, refreshed with `-update`.
- Live checks against the real Rex or agents are run by the user, or with the
  user's OK. They are in each plan's "Live checks" section, never a checkbox.

## Trying it beside 1.x

The user's Rex runs the 1.x Lua from another checkout until stage 7. So until
then:

- Work only in the `raptorpack` worktree, on the `raptorpack` branch.
- Run a build with its own `RAPTORPACK_HOME`, and with `sidecar.auto_show = false` in
  the trial's `config.toml` before its daemon starts. Otherwise the daemon opens a
  `Sidecar: …` pane in every tab with an agent, beside the one of 1.x, and the 1.x
  watcher closes it or takes it over. Write the file by hand: `sidecar auto-show off`
  starts the daemon first, and turning the setting off later closes nothing.
- Open the trial's pane by hand with `pane session`, labelled `raptorpack trial`, and
  not with `sidecar toggle`, which uses the label `Sidecar: …`. Close it afterwards,
  since rex-resume would save it.
- In such a trial, install hooks with `setup --only hooks-<agent>` and never the
  item `rex-plugin`: Rex doesn't have the trial's `RAPTORPACK_HOME`, so the plugin
  would start a daemon with the normal folders. `doctor` and `uninstall` don't
  suggest it there.
- Uninstall the trial before a normal `setup`, and the other way round.
- Start the trial's agents from a shell that has the same `RAPTORPACK_HOME`, or
  their hooks look for the normal daemon.
- Don't delete the trial's folder before `uninstall`, since its `installed.json` is
  the list of what to undo.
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
