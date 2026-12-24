# RaptorPack 2.0.0 design

One Go application that replaces rex-sidecar and rex-flow. Agreed on
2026-12-15. The stage plans in `docs/plans/*-raptorpack-N-*.md` follow this
document; when a plan and this document disagree, fix one of them before
writing code.

## 2.5: Go daemon, Lua sidecar

RaptorPack 2.5 is in progress on the `v2` branch. The daemon stays in Go, and
the panes move to Lua blocks in Rex. Stages 1, 2, 2b, 3, 4, 5 and 6 are done: the plans are
`docs/plans/completed/20261223-hybrid-1-core.md`,
`docs/plans/completed/20261223-hybrid-2-agents.md`,
`docs/plans/completed/20261223-hybrid-2b-tabs.md`,
`docs/plans/completed/20261223-hybrid-3-chat.md`,
`docs/plans/completed/20261223-hybrid-4-hub.md`,
`docs/plans/completed/20261224-hybrid-5-dashboard.md` and
`docs/plans/completed/20261224-hybrid-6-setup.md`. The rest of this document
still describes 2.0. Its Sidecar, Plugins, Viewer and Dashboard sections, the pane,
strip and plugin commands in Parts, and the palette actions for them no longer
hold, except where the stages below say what is back.
`settings` is back as `get|set|list` and `select` is new, see "Stage 2" below.
The Changes, Tasks and Reminders tabs are back in Lua, with `diff` and the new
`tasks`, see "Stage 2b". CHAT and the held requests in OPEN are back, see
"Stage 3". Hub runs are back in AGENTS, see "Stage 4". The Dashboard and the
crab pond are back, and rex-resume is part of RaptorPack, see "Stage 5".
`setup` installs all of it, see "Stage 6".

**Removed in stage 1.** The Go panes (`pane session|dashboard|settings`), the
plugin runtime with `plugin` and `plugin-run`, the strips with the crab pond,
the `settings`, `view`, `diff` and `install-leaf` floats, and the Go Dashboard
with `dashboard`. Hub answers and talks no longer open in a float: the sidecar
shows the runs again since stage 4, and an answer is still read with
`raptorpack hub read`. The Dashboard and the crab pond are back as Lua blocks
since stage 5. Stage 2b deleted
`internal/plugin`, the plugins' Go drawing and protocol code, and
`internal/ui/box.go` and `theme.go`. `internal/plugins/changes` and
`internal/plugins/tasks` keep only their data code, which the daemon, the
`tasks` command and setup's 1.x import use. Stage 1 also removed the closing of
the shells Rex restores. Stage 4 brought it back for Hub floats only, see
"Stage 4".

**Who talks to Rex.** Only the daemon, but for the typing after a restart of Rex
Server, see "Stage 5". The daemon follows the windows, opens one
`dev.raptorpack.sidecar` block per window that has an agent, with
`session.new_split` and `layout.block.flavor`, and closes it with the window's
last agent. It knows its sidecars by their flavor, and takes over the ones it
finds, such as the ones Rex brings back after a restart. Lua never opens,
closes or focuses a block itself.

**Starting.** `rex.plugin` needs Rex Server 1.1. Rex's `init.lua` loads
`extensions.raptorpack.config`, which checks for `rex.plugin` and registers the
plugin. Its `init.lua` registers the block types and runs
`raptorpack daemon --ensure` once, in a task. Rex refuses `detach = true` in a
block plugin, so the plugin waits for the command. `--ensure` returns 0 when a
daemon answers within 300 ms. Otherwise it starts one, which puts itself in its
own session (`Setsid`) and so outlives the command, and waits up to 6 s for it.

**Snapshots.** The daemon writes one snapshot per window to
`<state>/snap/<window>.json`, with `internal/snap`, and the Dashboard's to
`dashboard.json`, see "Stage 5". The file name is the
window's ID with every byte outside `A-Z a-z 0-9 . _ -` turned into `_`. Lua
does the same, and `testdata/snap/names.json` checks that both agree.

- The file is an envelope: `schema`, `kind` (`sidecar` or `dashboard`), `seq`,
  `heartbeat`, `rex_link` and `data`. `snap.Schema` is 1. `data` is the
  `session.Snapshot` that the 2.0 Session pane got from the daemon, or for
  `dashboard` a `dashboard.Snapshot`.
- Beside it, `<window>.seq` has one line, `<seq> <heartbeat>`.
- Both are written to a temporary file in the same folder, then renamed, so a
  reader never sees half a file. The folder is `0700`, the files `0600`.
- `seq` grows by 1 with each write. A new daemon starts from the larger of the
  last seq on disk plus 1 and the time in milliseconds, so it never goes back.
- `heartbeat` is the time in milliseconds. The daemon writes it into every
  `.seq` file each second.
- When the daemon loses Rex or gets it back, it writes every snapshot again
  with the new `rex_link`.
- A starting daemon deletes the snapshots an earlier one left, and writes its
  binary's path into `snap/bin`, where Lua finds it.

**The sidecar block.** It finds its window with the read-only
`target.resolve` when it starts, and again every 5 s while it has no snapshot
file. `session.view` doesn't work there: Rex answers 409 to it from a plugin's
task. Every 200 ms it reads the `.seq` file, and it reads and decodes the
`.json` only when the seq changed. It draws the clock line, the tab bar (only
with more than one tab, with one empty row under it), the gear, the Session
boxes and the settings page, see "Stage 2" below.

At most one banner shows under the header, the first that applies:

1. Unknown schema: "RaptorPack updated: restart the plugin".
2. No new heartbeat for 25 reads (5 s): "reconnecting…". The block then runs
   `raptorpack daemon --ensure`, again after 1, 2, 5 and then every 30 s while
   the heartbeat stays still.
3. `rex_link` is false: "Rex link down: run raptorpack doctor".

**Changing things.** A block changes Rex or RaptorPack only by running
`raptorpack <verb>`: `focus --agent <block>`, `select --sidecar <block> --agent
<block>`, `settings set <key> <value>`, `diff --sidecar <block> --scope <id>
<path>`, `dashboard …` and `tasks …`. A verb that fails shows its error in
a row for 4 s. The binary is `$RAPTORPACK_BIN`, else the path in `snap/bin`,
else `raptorpack` on Rex's login `PATH`.

**Uninstall.** `uninstall` asks the daemon to close its sidecars, ponds and
Dashboards before it stops it. One left open would run `daemon --ensure` and
start a new one.

### Stage 2: the Session boxes and settings

**Session boxes.** The sidecar draws every v3 Session box from the snapshot,
in this order:

1. The clock line: `◷ HH:MM  place`, then `N needs you · N working · N idle`
   and the gear. When narrow, the counts go first.
2. An error row, when the snapshot has one.
3. MEMBERS, only with two or more agents in the tab. With one agent there is no
   name row: it is the focused pane, or the last one shown.
4. The selected agent's boxes: the agent box (model, title, branch, effort and
   mode, requests and time worked, context, the 5h and 7d limits), GATE, PLAN,
   AGENTS (subagents as swimlanes), OPEN (questions and unfinished tasks), the
   last turn (receipt) and LOG. With no turn and no gate, only AGENTS and OPEN.

Box ids are `members`, `main`, `gate`, `plan`, `agents`, `open`, `receipt` and
`log`. Every box folds, by a click on its heading or with `[`/`]` and `z`. The
fold state is local to each sidecar and isn't saved. PgUp, PgDn, Home, End and
the wheel scroll. While a turn or a subagent runs, the block redraws every
second.

**Browsing.** Up and down pick the next or previous member and run
`raptorpack select --sidecar <block> --agent <block>`. The daemon pins that
agent in the sidecar, so the boxes show it, but the focus doesn't move. The pin
ends when the agent leaves the tab, or when the tab's focused pane changes
after the pin was set, so a focus change in Rex moves the details again. Since
stage 4 a Hub float's focus doesn't count, see "Stage 4". Enter,
or a click on a MEMBERS row, runs `select` and then `focus --agent`: select
first, so the details follow even when that pane already has the focus.

**Settings.** Go owns the settings file. `raptorpack settings list` prints the
items as a JSON array (`key`, `label`, `kind`, `value`, and `min`, `max`,
`step`, `choices`, `note` where they apply). `settings get <key>` prints `key` and
`value`. `settings set <key> <value>` writes the file, prints the new item, and
tells a running daemon with `settings_changed`. If the daemon doesn't answer,
that's fine: it reads the file again within 2 s. An unknown key or a bad value
exits 2. The items of stage 2 are "Auto-show sidecar" (`sidecar.auto_show`) and
"Width" (`sidecar.width`, 10 to 90 in steps of 5, for new sidecars).
Later stages add more.

Every window snapshot carries the list as `data.settings`. The settings page
(`,` or the gear) draws it and runs `settings set`. The value on screen changes
with the next snapshot.

**Who the user is** was settled in stage 3: a talk call for one of the
daemon's sidecar blocks, with no terminal, whose parent is RaptorPack's Lua
plugin process, see "Stage 3".

### Stage 2b: the Changes, Tasks and Reminders tabs

Lua draws v3's other sidecar tabs. The data comes from Go: Changes through the
window snapshot, Tasks and Reminders through a command.

**Toggles.** The settings have three more bool items: "Changes tab"
(`plugins.changes`), "Tasks tab" (`plugins.tasks`) and "Reminders tab"
(`plugins.reminders`). All are off by default, as in v3. Each one is on when
its name is in the `plugins` list of `config.toml`, and `settings set
plugins.<tab> on|off` adds or removes the name there, so the file and setup's
1.x import stay as they were. Lua reads which tabs are on from
`data.settings`. The tabs always show in the same order: Session, Changes,
Tasks, Reminders. The tab bar shows only when one or more of them are on, and
`tab`/`shift+tab` or a click on the bar switch tabs. The gear and `,` open the
settings from any tab. A tab that is turned off loses its state.

**Changes.** While `plugins.changes` is on, the daemon reads the shown
member's changes with `internal/plugins/changes`, and the snapshot carries
them as `data.changes`: `root`, `branch`, `error` (git's error, if any) and
`scopes`. A scope has `id` (`turn`, `uncommitted`, `branch` or `pr`), `name`
(Last Turn, Uncommitted, Branch or PR), `added`, `removed`, `note`, `problem`,
`versus` and `files`. A file has `path` and `mark`, and `from` for a rename.

- It reads at most every 5 s, and at once when the turn's seq or edits
  change. One reading may take 15 s, as it runs several git commands and `gh`.
  A member with no transcript yet still gets Uncommitted and Branch.
- A new branch or folder starts a new pull request lookup, so a branch switch
  doesn't keep the old branch's PR.
- The snapshot keeps `changes` under 20 KB. It drops files from the end of the
  longest scope until it fits, and counts them in that scope's `more`. Patches
  never go into the snapshot.
- The snapshot carries every scope, so Lua switches scopes without asking the
  daemon.

The tab is a port of v3's: the header box with the branch, `+N −M`, the
list/tree switch and the scope bar, then "Changed N" with `vs …`, then the
files and the note or problem. It starts at Last Turn. Up and down select a
file, left and right or a click on the scope bar switch scopes, `t` switches
list and tree, and `space` folds a folder. Scope, selection, tree and folds
are local to each sidecar.

**The diff split.** Enter, or a click on a file, runs `raptorpack diff
--sidecar <block> --scope <id> <path>`. `--scope` is required, since a path
alone doesn't say which diff to show.

- The daemon takes the changes the sidecar shows, gets the diff, and writes it
  to `<state>/diff/<random>.patch` (folder `0700`, file `0600`). Last Turn
  shows the turn's own patch from the transcript, not `git diff HEAD`, which
  would also show older changes.
- Each sidecar has one diff split. The daemon closes the last one, then opens
  a split anchored at the sidecar, on its left, half its width, labelled
  `Diff: <file name>`. Closing the sidecar, or the user's closing it, closes
  its diff split too.
- The daemon reads the diff for up to 15 s, `diff` waits 20 s for its answer,
  and Lua 22 s. When the caller has gone, the daemon opens no split.
- The split runs `raptorpack diff --view <file>`, which reads the file,
  deletes it, and shows the text in `less -R`. An empty diff shows "No
  differences." A starting daemon deletes patch files left over.
- `closeOld` skips the diff splits that a sidecar owns, so an update doesn't
  close them, and closes the others, such as those of a daemon that stopped.

**Tasks and Reminders.** `raptorpack tasks [--reminders] list|add|done|login|import-client`
prints one JSON object. `--reminders` comes only before the verb.

- `list` prints the view: `provider`, `name`, `today`, `problem` (`""`,
  `sign_in`, `sign_in_expired`, `not_set_up` or `access`), `lines` (what the
  problem screen says), `progress` (`done`, `total`, `left` minutes,
  `unknown`), `today_items` and `coming`. An item has `id`, `list`, `title`,
  `rating`, `estimate`, `due_label`, `late`, `done`, `recurring` and `step`.
- `add TEXT` reads text such as `A. Title (20m) fri`. Without a date the task
  is due today. It goes into the default list. `done --list ID TASK` completes
  a task. Both make only that change, within 8 s, then print the saved view
  with the change (the task added, or moved to the done ones), or a loading
  view while none of today is saved, and start a refresh as `list --cached
  --refresh` does.
- `list`, `add`, `done` and `login` save the view they print in `view.json`
  in the tasks or reminders state folder (`0600`, through a temp file and a
  rename). A loading view isn't saved, nor a `list`'s when `view.json`
  changed while it ran, so a refresh that ends after an add, done or login
  doesn't put its older view back.
- `list --cached` prints that view at once, or before there is one a loading
  view (`problem: ""`, `loading: true`). It never waits on the provider. When
  the view is 50 s old, it starts a `list` in its own session that saves a
  new one, as `login --detach` does. `--refresh` skips that age check. The
  refresh holds `refresh.lock` while it runs, from `list --cached`, which
  starts none while it is held, nor within 50 s of the last start unless
  `--refresh` is given, so a provider that fails isn't asked every poll.
  Only an add, done or `--refresh` that finds the lock held writes
  `refresh.dirty`; the running `list` then removes it and lists again, as
  it may have read the tasks before the change, up to three passes. A mark left after that
  `list` makes the next `list --cached` refresh whatever the age; a
  refresh removes it as it starts.
- `login` signs in to Google, or asks for access to Reminders. With
  `--detach` it runs that in its own session and prints `list --cached`.
  `import-client FILE` stores a Google client in the Keychain.
- A sign-in or setup problem exits 0 with `problem` set, so the tab can draw
  it. Other failures exit 1, usage errors 2.

Lua runs `list --cached` when the tab shows and every 5 s while it stays
shown; `r` runs `list --cached --refresh`. `add`, `done` and `login --detach`
print their view. That's simpler than a snapshot
field: nothing runs while no task tab shows, the tasks belong to no member or
window, and the daemon doesn't change. Each tab runs one call at a time, in
its own task, outside the sidecar's CLI queue. The block handles no keys and
draws nothing while a task waits on a command, and Rex Server 1.1 has no way
around it: a handle's `wait(0)` from a later task finds the process gone (it
ends with the task that started it), `rex.sleep` holds up keys as `wait`
does, and a block plugin can't detach. So the tab never waits on Google or
Reminders to list: `list --cached` returns in milliseconds (its limit is
5 s), the background refresh does the waiting, and the next poll shows what
it saved. `add` and `done` wait on one change: Go gives up after 8 s, inside
the tab's 10 s, so the tab gets an answer rather than killing a call that may
have gone through. `L` runs `login
--detach`, which returns at once; a poll after the sign-in shows the tasks.

The Tasks tab is a smaller port of v3's. It draws only the Today view: the
Today box with its progress line, then Coming up, or "Loading tasks…", or the
sign-in or not-set-up screen. Up and down select, `x` finishes, `a` adds, `r`
refreshes and `L` signs in. v3's Now and All views, the daily review, the list
picker, ratings, estimates, steps, editing, moving and deleting aren't there.
There are no tab badges, since a badge would mean fetching while the tab is
hidden.

**Tests.** No test reaches Google, the Keychain or Reminders.

- When `RAPTORPACK_TASKS_FAKE=<file>` is set, Tasks and Reminders both use a
  fake provider kept in that JSON file, and `import-client` stores the client
  there. `testenv.Isolate` and `tools/testlib.sh` set it for every test.
- Inside a Go test binary (`testing.Testing()`), the real Google API, auth and
  token URLs, `security`, `osascript` and the browser opener refuse to run,
  with an error that names the stub to set.

### Stage 3: CHAT and held requests

The conversation is back in the sidecar. Threads, requests, delivery and
limits never left the daemon: they are in SQLite and in Go as before. Only the
drawing, the user's two verbs and the user check are new.

**CHAT.** The window snapshot carries the tab's conversation as `data.talk`:
`chat` (the lines), `earlier` (how many were left out), `held` and `error`. Go
builds the lines as before: newest thread last, at most 30 lines, `↳` for
replies, `for <name>` when several were asked, `away` for an agent that isn't
running, masked texts on one line. When the kept lines start with two replies,
the question before them takes the first one's place, so a cut thread still
shows what was asked.

- `box_chat.lua` draws it. The box id is `chat`, and it folds like the others.
  The title shows `+N earlier` when lines were left out and there is room.
  `talk.error` is a red `✗` row.
- CHAT goes under OPEN, not after MEMBERS as in 2.0. With no turn and no gate
  the boxes are AGENTS, OPEN and CHAT.
- CHAT is the tab's, not the shown member's, and shows only with lines or an
  error. `Dashboard ↗` in its title opens the Dashboard, see "Stage 5".

**Held requests in OPEN.** `talk.held` has the whole tab's held requests, at
most 10. OPEN shows the ones the shown member holds, first, as `? <name> holds
request N from <from>: <why>`, wrapped.

**Keys and clicks.** Down from the shown member walks into its held rows, one
at a time, with no CLI call, and past the last one picks the next member with
`select`. Up walks back. This works with one member too. The selected held row
is reversed. The selection is local, and clears when its request leaves the
snapshot or another member is picked.

- Enter or a click on a held row asks for the answer with `self:input`, then
  runs `raptorpack answer --sidecar <block> -- N TEXT`. An empty text runs
  nothing. When Rex refuses the input, the toast says "Answer with raptorpack
  answer N TEXT".
- `x` on a held row runs `raptorpack cancel --sidecar <block> -- N`.
- The result shows with the next snapshot. A failure shows its error for 4 s.

**`answer` and `cancel --sidecar BLOCK`.** Only these two verbs take the flag,
since the sidecar runs no other. With it:

- BLOCK goes into the hello instead of `$REX_BLOCK`, which the plugin's
  processes don't have.
- `answer` calls `held_answer` and `cancel` calls `held_cancel`. Both refuse
  anyone but the user, and a request that isn't `held`. So an answer that isn't
  the user's is refused, not saved as `unknown`.
- The text is the argument after the number, as it is, `-` too. It never comes
  from stdin. The sidecar puts `--` before the number.

**Who the user is.** A Lua block has no program, so the 2.0 check on the
sidecar's program can't work. The user is now a talk call that:

- names in its hello a block of flavor `dev.raptorpack.sidecar` that `ui.json`
  lists, so a sidecar this daemon opened or took over;
- has no terminal (`ps` shows `??`);
- has as its parent RaptorPack's Lua plugin process: the `pid` of the
  `raptorpack` entry in `server.status` `plugins[]`. Rex lists `plugins` only
  from API revision 44, and RaptorPack sends 64.

Rex Server 1.1 runs the plugin as `rex __internal lua-plugin --file=…/raptorpack/init.lua`,
with no terminal, as a child of the server. A pane's program is a child of the
server too, and it could drop its terminal. So a check against the server's PID
would let a pane through, while no pane or shell child can have the plugin as
its parent.

The daemon reads the parent and the terminal with one `ps -o ppid=,tty=`, and
the plugin's PID from `server.status` on each check. It doesn't keep the PID:
`rex config reload` restarts the plugin with a new PID, and another process
could get the old one. Without a PID nobody is the user, so a Rex that doesn't
list the plugin, or doesn't answer, fails closed. The old label check and Rex's
`process` call are gone.

Not covered:

- an agent that runs Lua in the server with `rex do`;
- an agent that types into the sidecar with Rex;
- an agent that changes which program the sidecar runs: the plugin takes
  `$RAPTORPACK_BIN`, the path in `<snapdir>/bin`, or else the first
  `raptorpack` on the login `PATH`, which any program of the same user can
  change, and then runs that program with no terminal as its child.
- a caller that connects, hands the socket to a child and ends, if the
  plugin's next command then gets its PID: the daemon checks the PID that
  connected at each call, as it does for agents.

**Short calls only.** Rex Server 1.1 holds a block's keys and drawing while one
of its tasks waits on a process. So every talk call from the sidecar is one
daemon round trip: no `--wait`, `read` or `wait`, no daemon start and no retry.
With no daemon, `answer` and `cancel --sidecar` fail at once; the sidecar's
own `daemon --ensure` starts one. Go caps the round trip at 3 s, and Lua waits
5 s (`cli.TALK_TIMEOUT`). The user check reads `ui.json`, the model and one
`ps`, and asks Rex for the plugin's PID. In
the e2e run each call returns in under 500 ms.

### Stage 4: Hub runs

The Hub is back in the sidecar. Runs, their files, the end records, docking
and restoring never left the daemon. New are the drawing, two sidecar verbs, a
running oneshot's progress, the focus rule and the restored shells. There is no
new snapshot field, and `snap.Schema` stays 1.

**Runs in AGENTS.** The snapshot's `data.runs` has the tab's runs. A run with
`external` set was opened by the shown agent and isn't a partner. AGENTS shows
those beside the agent's own subagents, as a port of v3's `external_row`:

- sorted with the subagents by start: the running ones and the latest past ones
  up to 5 rows, newest first;
- the label `↗` (`⇄` interactive, `⧉` docked) and the run's name, else its
  agent, in the kind's accent, then the task. The mark is `●` while it runs, a
  red `?` while it waits for the user, `✓` done, `✗` failed or out of time, and
  `■` stopped;
- the title says `N own · ↗ M external` with runs, else `N total`. AGENTS
  shows with runs and no subagents too;
- a running run with an `output` gets one dim row with it. The selected run
  gets one dim row `state · place` (`docked`, `float minimized`, `float open` or
  `float closed`) and then its output, at most 2 rows in all, and its label is
  reversed.

Partners are members, so they show in MEMBERS only. There are no `[Open]`,
`[Stop]` or `[Dock]` buttons as in 2.0: docking stays a CLI and palette verb.

**A running oneshot's progress.** The daemon reads the end of `<id>.md` for a
running oneshot too, under the same limit of 5 per opener, so its `output` is
the latest line so far. For `claude` that is the answer so far, for the others
what the float shows. `hub-exec` tells nobody when it writes, so while the tab
has a running oneshot, the daemon reads the runs again every 2 s. Ended runs
keep their answer or error. Partners and interactive runs have no `output`.

**Keys and clicks.** The selection walks in screen order: from the shown member
down into its run rows, then its held rows, then the next member with `select`.
Up walks back. Walking runs nothing. It walks the run IDs in AGENTS' order, not
the drawn rows, so runs scrolled off the screen stay reachable, and none while
AGENTS is folded. Only one run or held request is selected at a time. The
selection clears when the run leaves AGENTS or another member is picked. While
a run with `external` runs, the block redraws every second.

- Enter or a click on a run row runs `raptorpack hub toggle --sidecar <block> --
  ID` for a run whose pane is open. For a running run without a float it says
  "The run has no float", and for an ended one "The run has ended", each with
  `raptorpack hub read ID`.
- `x` on a running run runs `raptorpack hub stop --sidecar <block> -- ID`. On an
  ended one it does nothing.
- The result shows with the next snapshot. A failure shows its error for 4 s.

**`hub toggle` and `hub stop --sidecar BLOCK`.** Only these two Hub verbs take
the flag, since the sidecar runs no other. As for `answer` and `cancel`, BLOCK
goes into the hello instead of `$REX_BLOCK`, and the call is one round trip
with no daemon start and no retry, capped at 3 s. The ID is required: without
one, `toggle` would take the session's newest run, which the sidecar never
means. There is no user check, since any agent may stop or toggle a run, and
`stopped_by` stays `hub`. Recording `user` would let a partner the user stopped
come back when Rex ends within 10 s.

A Hub call waits for the daemon's Hub lock, which the periodic look (with a
partner's reopen and dock) and `hub send`'s paste pause also hold. From the
sidecar it waits at most 3 s. Then it fails and the toast says so, and the
daemon does nothing, as for every client that left.

**Focus on a Hub float.** `hub toggle` gives a float the focus. If the details
followed it, the opener would lose its run from AGENTS, and the next Enter
couldn't find it. So a focus change onto a Hub float doesn't move the sidecar's
details. A Hub float is a pane labelled as a Hub run's that isn't docked; a
place the daemon doesn't know counts as a float. The daemon keeps the last
focused pane that isn't such a float, and picks the shown member and checks the
pin with it. A pin holds while the focus is on a Hub float, and ends when the
focus moves on to another plain pane. A pin made while a Hub float has the
focus counts the kept pane as its own, so the focus going back there keeps it.
A docked Hub pane and a plain pane move the details as before. The user picks
a partner's details from MEMBERS.

**Short calls only.** Rex Server 1.1 holds a block's keys and drawing while a
task waits on a process. So the sidecar runs only `hub toggle` and `hub stop`,
each one daemon round trip. `hub run`, `read --wait`, `send`, `dock`, `float`
and `status` stay with agents, the CLI and the palette actions in
`lua/raptorpack/hub_actions.lua`, which run in Rex's own Lua, not in the plugin. Lua
waits 5 s for `hub` (`cli.TALK_TIMEOUT`), above Go's 3 s. In the e2e run each
call returns in under 500 ms.

**Rex's restored Hub shells.** After a restart of Rex Server, Rex brings back
every Hub float that was open, partners and interactive runs alike, with its
old block ID and label. It holds only a login shell: `process` gives `login` as
the child and an idle `zsh` in front. The daemon reopens a partner in a new
float, so without a rule the tab had two `Hub:` floats. 2.0's rule is back, in
`hub.go`:

- When the daemon first sees a new Rex instance, it keeps the Hub panes that
  `ui.json` listed for the one before (`earlierPanes`). Those were open when
  that instance ended. A pane of the current instance is never one of them.
- For up to 20 s, each such block that is back with the same label is closed
  once it is an idle login shell: its foreground's `argv0` starts with `-`. One
  that runs anything else is in use and stays. One that isn't back, or whose
  shell still starts, waits. After 20 s it is left alone.
- It runs after `restore` in the same look, so a reopened partner's float is
  there first. It never closes the last tiled block of a tab, which would close
  the tab.
- The list is kept in memory only. `ui.json` has already moved to the new
  instance, so a daemon restart can't close anything twice; at worst it leaves
  a shell open.

**A Hub float's environment.** A Hub float runs as `/usr/bin/login -flp <user>
… $SHELL -l -c 'exec …'`. login(1) sets the user's real `HOME` and keeps
`ZDOTDIR` and `PATH`. `zsh -l` runs `/etc/zprofile`, whose `path_helper` puts
`/usr/local/bin` and other system folders before the rest of `PATH`, and then
`$ZDOTDIR/.zprofile`. So a test that wants only its stub agents uses zsh, a
`.zprofile` in its own HOME that sets that HOME and the fixed `PATH` again, and
`ZDOTDIR` pointing there, see developing.md. When `RAPTORPACK_HOME` is set, as
in tests and `--dev`, the daemon also puts `HOME=<its HOME>` in front of the
command, so `hub-exec` and the agent get the daemon's HOME even if a startup
file changed it.

### Stage 5: Dashboard, pond and resume

The Dashboard and the crab pond are back as Lua blocks, and rex-resume is part
of RaptorPack. The daemon still does all the reading, opening and closing. The
one exception is resume: Lua types into the restored panes. `snap.Schema` stays
1, since the Dashboard is a new `kind` and the other fields are additions.

**Settings.** An item can now be a `choice`: `settings list` gives its
`choices`, `settings set` takes one of them, and the settings page moves to the
next or previous one and wraps. There are four new items, after the others:

| Key | Label | Value | Default |
| --- | --- | --- | --- |
| `dashboard.open` | Dashboard opens in | `float` or `tab` | `float` |
| `pond.auto_show` | Pond auto-show | on or off | on |
| `resume.enabled` | Resume after a Rex restart | on or off | on |
| `resume.mode` | Resume programs | `allow_full`, `allow_name` or `any_full` | `allow_full` |

**Opening the Dashboard.** `raptorpack dashboard [--float|--tab] [--for BLOCK]`
opens one `dev.raptorpack.dashboard` block, labelled `Agent Dashboard`: a float
over the pane's tab, or a new tab of its session. The pane is `--for`, else
`$REX_BLOCK`. Without `--float` or `--tab`, `dashboard.open` decides.

- An open one gets the focus wherever it is, and a minimized float comes back.
  `--float` and `--tab` don't move it.
- With `--for`, the Dashboard starts on that pane's tab. A block takes no
  arguments, so the daemon keeps the tab as `start_tab` in the block's `ui.json`
  record, and the snapshot carries it. The block selects that tab once for each
  new value, so the user's own selection stays after that.
- When `--for` names a pane of another tab than `start_tab`, the open Dashboard
  is closed and a new one opens by that pane, as a float or a tab as before.
- `dashboard close --block BLOCK` closes our Dashboard and refuses any other
  block. The Dashboard runs it for `q` and Esc, since a block can't close itself.
- `focus --agent BLOCK --dashboard DASH` goes to the agent, then closes DASH when
  it is our Dashboard float. One in a tab stays.
- `dashboard --sidecar SIDE [--for BLOCK]` is the sidecar's form: one round trip
  with no daemon start and no retry. `Dashboard ↗` in the CHAT title runs it for
  the shown member. When the title has no room for both, only `+N earlier` shows.
- A tab with the Dashboard in a split gets no sidecar and no pond.

After a restart of Rex Server, Rex brings the Dashboard back as a block of our
flavor, not as a shell. The daemon takes over a Dashboard that `ui.json` doesn't
list, with no `start_tab`, so any `--for` opens it anew. Every 3 s it looks for one
among the panes that it follows anyway, and it asks Rex itself at each open, close
and uninstall. So a restored Dashboard gets its data without a command.

**Its data.** While our Dashboard is open, the daemon asks Rex every 3 s where it
is, and reads each agent's `program_status`, its session through the adapter, and
its transcript from where the last reading stopped. It writes
`snap/dashboard.json`, with the `kind` `dashboard`, when something changed. When
the last Dashboard closes, it removes the file. There is one file, since
RaptorPack opens only one Dashboard at a time.

- `data` has `agents`, sorted with the most urgent first, `runs_read`,
  `runs_cut`, `chats` and `start_tab`. An agent's `runs` are its prompts of the
  last hour, and the latest one while it still goes on.
- `chats` has each tab's CHAT by Rex's tab ID, as the sidecar's CHAT has it: the
  newest 30 lines, at most 300 bytes for each post. 2.0's pane asked for it with
  `talk_chat`, which a block can't.
- Titles, Hub tasks, messages and prompts are put on one line and masked, then
  cut to 200 characters.
- Data over 1 MiB goes without the runs (`runs_cut`), and if it is still too
  large, without the chats. The log says so once.

**Drawing it.** `dashboard.lua` is the block. `dashboard_data.lua` makes the
rows, counts and tabs, `dashboard_cards.lua` the cards, `dashboard_chat.lua` CHAT
and LAST ACTIVITY, and `dashboard_view.lua` the page. It is a port of v3's, and
the screen, keys and clicks are those in "Dashboard" below. The selection, the
scope and the scroll are local to the block. It reads the `.seq` file every
200 ms, and shares the banners, `daemon --ensure` and the 4 s error row with the
sidecar, in `snap.lua`.

**The pond's data.** The pond draws the window snapshot that the sidecar draws,
so there is no new file. A member got one new field, `effort`, for its crab's
outfit. The daemon keeps one follower for each window, not for each sidecar. It
starts with the window's first reader, a sidecar or a pond, and stops with the
last. So a tab with only a pond has a snapshot too.

**The pond's strip.** The daemon opens one `dev.raptorpack.pond` block, labelled
`Crabs`, along the bottom of a tab. It is as wide as the tab, takes about 9% of
its height and at least 3 rows.

- With `pond.auto_show` it opens when the tab gets its first agent, and closes
  after the last one. It waits until the daemon has decided about the tab's
  sidecar, or a sidecar that came later would cut its width. A sidecar opened
  later goes beside the panes above the strip, so the strip stays below it.
- One that the user closed stays closed until the tab has no agent. `ui.json`
  keeps that as `closed_ponds`, beside `closed_sidecars`.
- `raptorpack pond toggle [--session ID] [--block ID]` opens or closes it, and
  prints `shown` or `hidden`. It refuses the Dashboard's tab. A strip opened this
  way in a tab without an agent stays until it is toggled again: its `ui.json`
  record has `stays`, which also outlives a restart of Rex Server.
- A tab with another program's `Crabs` pane, such as 1.x's, gets none.
- The daemon takes over a strip it doesn't know by its flavor, as it does
  sidecars.
- After a restart of Rex Server a tab's agent comes back only once resume has
  typed. So with `resume.enabled` on, a strip that Rex brought back stays for up to
  5 minutes without an agent.

**Drawing the pond.** `pond.lua` is the block, `pond_scene.lua` picks the crabs
and their outfits, `pond_draw.lua` draws them, and `pond_sprites.lua` has 1.x's
sprites. Each member is a crab, and the shown one is the main crab. Small crabs
are the running subagents of the shown member only. They move every 0.25 s while
the block is drawn. A click on a member's crab runs `focus --agent`. There are no
banners: without a fresh snapshot the pond is empty. It still runs
`daemon --ensure` while the heartbeat stands still, as a tab can have a pond and
no sidecar. A failed command shows for 4 s in its first row.

**Resume: the record.** While Rex runs, the daemon keeps what each pane needs
typed after a restart of Rex Server in `<state>/resume.json` (`0600`, through a
temp file and a rename): `version`, `instance`, `saved_at` and `panes`. A pane
has `session_id`, `block_id`, `window_id`, `label`, `cwd`, `kind` and `command`.

- An `agent` gets its adapter's resume command, such as `claude --resume <id>`.
  Each argument must be a valid ID, a flag or an absolute path, which is quoted.
  An agent whose session has no transcript yet can't resume it, so its command
  is the plain program name.
- A `program` depends on `resume.mode`. `allow_full` takes 1.x's list (nvim, vim,
  vi, nano, less, man, htop, btop, top, watch, lazygit, tig, k9s and ssh) with
  arguments, `allow_name` takes the list by name only, and `any_full` takes any
  program with arguments. `ps` drops the quotes, so arguments count only when
  they hold nothing but letters, digits, spaces and `-._/:=@,+%~`. Else it is the
  name alone.
- A `shell` has no command, only its folder.
- Never recorded: Hub panes, since the Hub opens its partners again, our own
  blocks, the panes of our labels and `Crabs`, and programs that the mode leaves
  out. The arguments of those programs aren't read either, and with `allow_name`
  none are.
- It looks after each change in Rex, at most once a second, and every 5 s for the
  agents' sessions. It writes only a changed record, and none while Rex is away or
  has no sessions, as one that is going away has.
- When an agent or a program ends, its entry stays for 10 s, unless another agent
  or recorded program takes its place. Programs also end while Rex shuts down, and
  those must come back.
- When the daemon first sees a new Rex instance, it moves the old record to
  `resume.prev.json` before it writes a new one, so it never overwrites what Lua
  is about to type. If that fails it writes nothing.
- The new record keeps the old one's agents and programs until 5 minutes after
  Rex's start, when Lua types nothing more, or until an agent or a program of 1.x's
  list runs in their panes. Any other program may come from the shell's startup
  files. The same agent without a session yet keeps the old command, as Lua has just
  typed it. So a second restart before all is typed loses none of them. A restart of
  the daemon within those minutes forgets them, as only the move of the old record
  brings them in.
- `resume.enabled` off removes both files at once.

**Resume: the typing.** `resume.lua` does it in the plugin, not in a block. Rex
loads the plugin at its start, while the daemon may start later, and the plugin
can write into panes. So the typing needs no daemon.

1. 2 s after the plugin loads, it waits until Rex's session list has stayed the
   same for 3 s, at most 20 s.
2. It takes `resume.json` when that is another instance's, else
   `resume.prev.json`. A file that can't be read ends it, and nothing is typed.
3. It writes the instance into `resume.done` before it types, and does nothing
   when that already names this instance. So a config reload or a restarted
   plugin never types twice. It also types nothing later than 5 minutes after
   Rex's start (`started_at` in `server.status`), or without a start it can trust.
   So a plugin that starts late leaves the panes that the user works in alone.
4. It takes one session at a time: `session.attach`, then `process` for each
   recorded pane every 0.5 s, for up to 10 s, then `session.detach`. A `claude`
   entry waits 5 s first, as Rex may restart Claude itself. A pane that Rex
   didn't bring back is skipped.
5. A pane gets its text at the second look in a row that finds its own shell
   idle, so 0.5 s after the first. A pane that ran a program after the first such
   look is left alone for good, and so is one that isn't idle in time. A look
   that fails counts for nothing, and the next one tries again.
6. The text is the command, with `cd '<folder>' && ` before it when the shell is
   in another folder. A `shell` entry gets only the `cd`, or nothing in the same
   folder. A text with a control character is skipped, since it would act as a
   key even in quotes.
7. Keys that empty the prompt go first, since the user may have typed there
   already: `i` Esc `d` `d` `i`, Ctrl-E and Ctrl-U. Checked in the emacs and vi
   modes of zsh, bash 3.2 and bash 5.3, in vi's insert and command mode, with the
   cursor at the start, in the middle and at the end of the line. In zsh's vi mode
   Ctrl-U alone leaves a part of the line, in bash it leaves what is after the
   cursor, and Ctrl-C would end the startup files of a shell that still starts. The
   keys don't end a command that goes on in a second line, such as one with an open
   quote: the text is then added to it and doesn't run.

It uses only `rex.after` steps and never waits on a process, so the blocks keep
drawing. The log has one line for each pane that was typed into or skipped, with
the program's name and never its arguments.

**Checked on a throwaway Rex Server 1.1.**

- `rex.plugin` refuses a plugin without a block type. So resume is part of
  RaptorPack's plugin, not one of its own.
- The plugin's own task can type: `process` and `write` answer 409 until it calls
  `session.attach` for the session, and work after it. Attaching several sessions
  at once wasn't tried, so it takes them one by one.
- After a restart of Rex Server, sessions and blocks keep their IDs, and a
  terminal pane is back as a login shell.
- `rex.call` fails inside `pcall`, so `resume.lua` calls Rex directly and checks
  the error it returns.

**Uninstall** closes our Dashboards and ponds with the sidecars, since each of
them would start a new daemon. It looks for them in every session, as Rex also
brings back those in sessions without an agent. `--purge` also deletes resume's files.

**Palette.** `lua/raptorpack/actions.lua` has "RaptorPack: Agent Dashboard" and
"RaptorPack: Agent Dashboard in a Tab" again. "RaptorPack: Toggle Pond" replaces
2.0's "Toggle Crabs Pane". "Crabs Pane Auto-Show" isn't back: that is the setting
`pond.auto_show`.

### Stage 6: Setup, doctor, update and uninstall

`setup` now installs the Lua plugin, and `doctor`, `update` and `uninstall` know a
whole 2.5 install. The item engine of 2.0 stays. "Installing", "Moving from 1.x" and
"Update" below hold, except where they point here.

**Items.** The others are as in "Installing". The `plugin-*` items are gone: the
tabs and the pond are settings, and `setup --only plugin-changes` exits 2 and names
`raptorpack settings set plugins.changes on`.

| Item | What it installs |
| --- | --- |
| `switch-from-1x` | Comments out 1.x's lines in `init.lua`, now with rex-crab-pond's |
| `switch-from-3` | Comments out RaptorPack 3's `require("extensions.raptorpack.config")`, outside our own block. Its markers stay |
| `rex-plugin` | The Lua files in `~/.config/rex/extensions/raptorpack`, and a marked block with the same `require` in `init.lua`. 2.0's `~/.config/rex/raptorpack.lua` goes |
| `bin-link` | `~/.local/bin/raptorpack`, a link to the binary. Offered only when the login shell's `PATH` finds another `raptorpack`, or none. When that `PATH` is unknown, there is no such item |
| `claude-plugin` | The RaptorPack plugin from the marketplace in the binary |

- `rex-plugin` is unavailable, and an installed one stays as it is, when Rex Server
  is older than API revision 64 (1.1), when `init.lua` returns early or has a long
  bracket that setup can't read, when it loads one of the older versions in a way
  that no switch can comment out, when it or a Lua file that it requires
  loads another extension from a linked `extensions` folder, or when `extensions/raptorpack` is there and
  `installed.json` doesn't list it. When no server answers, setup says that it
  couldn't check, and goes on.
- A trial (`RAPTORPACK_HOME`) can't have `rex-plugin`, the switches, `bin-link` or
  `claude-plugin`: Rex, the shell and Claude Code would run them without its
  `RAPTORPACK_HOME`.
- `setup --dev` links `extensions/raptorpack` to `lua/raptorpack` of the checkout
  whose `bin/raptorpack` runs. Another binary is a usage error. A plain `setup`
  changes the link back to files.
- Setup names new or deleted files one by one only up to 5 in a folder, and else
  gives their number.

**Linked folders.** RaptorPack 3 and many 1.x installs have
`~/.config/rex/extensions` as a link to a checkout. Setup never writes through it.
It shows the link and names the other modules behind it, which Rex won't find until
uninstall puts the link back. It saves the target under `Replaced` in `installed.json`, and puts a
real folder in its place. A real `extensions` folder stays, and only `raptorpack/`
is added. The files that `init.lua` loads may not load anything from a linked
`extensions` folder, the older versions included, since the switches change only
`init.lua`. Setup finds them by each `require` of a string name, from file to file and
through links, and names the file and the line. What nothing requires, such as an old
clone in `~/.config/rex`, doesn't count.

**Links of our own** are the dev link and `bin-link`. An older link in the place of
`bin-link` is saved in `Replaced` too, and comes back at uninstall. A link that the
user changed since is never replaced, also not after a `y`. When setup is called
through `bin-link`, or through a link that leads there, the target of `bin-link` counts as the binary.

**What needs what.** `Item.Needs`: `rex-plugin` needs each switch that has active
lines, and each switch needs `rex-plugin`. With `--only`, an unmet need writes
nothing and names the whole command. Otherwise the item that needs another is left
out, with the reason. In `uninstall` a switch stays when `rex-plugin` stays or
fails. When Pi's status file is behind the `extensions` link, `rex-plugin` needs
`pi-status` too, which then goes right before it.

**The order of writes.** Wherever setup or uninstall stops, all that `init.lua`
loads is there. At worst Rex runs without RaptorPack, and the next run finishes.

- Setup: `snap/bin`, so that the plugin finds the binary; the switches turn the
  older lines off; our block comes out if it was there; the folder replaces the
  link; the files or the dev link; the block goes in; 2.0's file goes.
- Uninstall: our block comes out, our files go, the old link comes back, and only
  then the switches turn lines on.

**What uninstall turns on again.**

- Only lines that 2.5 commented out. Those that were off before stay off, and
  uninstall lists the ones with 2.0's marker. `installed.json` has `"Format": 1` since 2.5. Without it,
  2.0's `Off` lines and `plugin-*` entries are dropped when it is read.
- Only a line whose module will be there. When the old link's target is gone, the
  link still comes back, the lines stay off and are named, and uninstall exits 0.
- The old link comes back only when nothing of the user's is in the folder. Our
  backups, `.DS_Store` files and unfinished copies (`.<name>.<n>.tmp`) don't count,
  and go with it. Otherwise our plugin goes, the folder and the switches stay, and
  uninstall names what is in the way and exits 1. This is decided before the first
  write, and a later uninstall finishes.

**Taking over from RaptorPack 3.** Setup reads its `setup.json` and compares the
checksums there. A hook, status line, skill or Pi file that is still as RaptorPack 3
left it counts as ours. So it's updated without a question, also with `--yes`, gets
into `installed.json` when its item is applied, and goes at uninstall. Only `setup`
does this. `doctor` names such parts and the command that takes them over, and
`uninstall` leaves what 2.5 never took over. `update` and `uninstall` also leave
RaptorPack 3's Claude Code plugin until 2.5's marketplace has replaced its own, also
when `setup.json` is broken. That file is never changed, and a broken one stops setup.

**The import.** As in "Moving from 1.x", before the items, and it only fills what
isn't set. Old files are only read. RaptorPack 3's value wins over 1.x's, and
`config.toml` wins over both; setup names each value of RaptorPack 3 that lost.

| From | To |
| --- | --- |
| RaptorPack 3's `settings.lua`: `auto_show`, `width`, `tabs`, `pond_auto_show`, `dashboard_open` | `config.toml`. Setup reads plain values and runs no Lua. `side` and other keys are named and left out |
| RaptorPack 3 without `pond_auto_show` | `pond.auto_show = false`, as its pond was off by default |
| RaptorPack 3's `tasks_state.json`, `reminders_state.json` | The task tabs' data folders, when those have none |
| RaptorPack 3's chats | Closed threads, once. Of one that it had imported from 1.x or 2.0 and that the database still has, only what was said in RaptorPack 3 comes in, as a thread of its own. When the database doesn't have it any more, all of it comes |
| rex-resume's line in `init.lua` | `resume.enabled`: on when the line is active, or 2.0, RaptorPack 3 or our switch commented it out. Off when 1.x is there and the line is missing, or the user commented it out |
| rex-resume's `mode` | `resume.mode`. Its `programs` and `native` are named and left out |

**Reload.** After all writes, setup and update first replace a running daemon of another
version, since the plugin can't use it; setup only when the plugin is installed. Then
setup, update and uninstall have Rex load what they wrote:
`server.config_reload` when `init.lua` or the plugin's Lua files changed. The palette's
actions are part of Rex's configuration, so restarting the plugin alone would leave the
old ones; the reload also restarts a plugin whose files changed. When nothing changed but
the plugin last started in another version, `server.plugin_restart` comes first. An error
exits 1 with Rex's text, and nothing is undone. When no server answers, the text says to run
`rex config reload`. `config_reload` succeeds also when `init.lua` can't load and
Rex keeps the configuration that worked, so we read its `diagnostics`.
`plugin_restart` returns before the plugin has loaded, so a plugin that then fails
shows only in `doctor`.

**The Lua version.** `version.lua` in the installed folder has the binary's version,
and `dev` in a checkout. When the plugin loads, it writes that to
`<state>/plugin.loaded`, and `doctor` compares it with the binary's.

**doctor** asks for Rex Server 1.1 and also checks whether Rex runs the plugin and
in which version, the snapshots' heartbeats, whether a dev link's checkout is still
there, and which `raptorpack` a new shell finds. For that it starts the login shell, for
at most 3 s. `--json` also lists the links in setup's places, with `missing` for one
that leads nowhere.
For a daemon that isn't running it names `raptorpack daemon --ensure`, and for one that
must restart `daemon stop` before that: `rex config reload` only starts the plugin again,
and the daemon with it, when the plugin's Lua changed.
When `installed.json` is broken, it says how to move that and the plugin's folder
away, and which replaced link to put back first, and to run setup again. Without the
list setup refuses that folder. What RaptorPack 3 installed is a hint and no problem,
its Claude Code plugin included.

**update.** The new binary's `update --refresh` updates the installed items, so also
2.0's Rex plugin to the Lua one, then replaces the daemon and has Rex load the
plugin. Hub agents keep running. When the Rex plugin can't be updated, such as on an
older Rex Server or beside an active 1.x line whose switch isn't installed, it stays
as it is, the text says why, and the daemon is replaced all the same. A dev link
stays a link.

**The marketplace in the binary.** `embed.go` at the repository root embeds
`lua/raptorpack/`, `plugins/` and `.claude-plugin/marketplace.json`, without tests.
Setup writes the marketplace to `<state>/claude-plugins` and runs `claude plugin
marketplace add` on that folder.

- A marketplace called `raptorpack` from this repository on GitHub without a ref, or
  from a folder such as RaptorPack 3's checkout, is replaced. Removing it uninstalls its plugins, so
  setup first saves which there are, their options and which are disabled, in
  `claude-plugin-options.json` in the state folder. It then installs them from ours
  and puts that back. After a failure the file stays, and the next run goes on with it.
- The item is unavailable when the source is another one, when a plugin comes from it
  in a project or local scope, or when setup doesn't know one of its plugins. Also when
  the plugins' options couldn't be put back, since Claude Code's `settings.json` is a link
  or can't be read. A GitHub source with a ref, as 2.0.0-beta.4 pinned `v2`, is another one.
- `installed.json` keeps the earlier source as `Marketplace`, and the RaptorPack plugin
  that the user had from it as `MarketplacePlugin`. It keeps neither when 2.0's setup had
  installed them: the list names the plugin, RaptorPack 3's doesn't, and the source
  isn't a folder. 2.0 added one only when the user's old marketplace came from it, so a
  folder is always the user's. When 2.5 never took over a plugin from such a folder,
  uninstall leaves it and only takes it off the list. Uninstall adds the source in
  `Marketplace` again,
  installs the plugin from it, and gives it the options and the disabled state that ours
  has then. They are saved there before `claude` runs, and `ClaudeUnfinished` with them,
  until setup or uninstall has finished. The next run after a stopped one, whichever of
  the two it is, goes by what `settings.json` has now, since the user may have changed it,
  and by what is saved for the rest, since a half-done run may have dropped it. Only
  `claude plugin install` writes something wrong there: it enables the plugin. So from the
  first install on, `ClaudeInstalling` in the list, that the plugin is enabled doesn't
  count until a run has finished. While other plugins come from our
  marketplace, it and its folder stay, also with `--purge`.
- Before uninstall drops that from the list, it reads Claude Code's files once more. When
  the marketplace or the plugin isn't there, though `claude` exited 0, the item counts as
  not removed, and the next uninstall goes on with it.
- What uninstall can't give back is in its preview, with the commands: when the
  earlier folder is gone, `claude` isn't installed, other plugins still come from ours, or
  `settings.json` can't be written.
- `installed.json` also keeps Claude Code's folder as `ClaudeFolder`, while the plugin or
  the marketplace is there. In a shell where `CLAUDE_CONFIG_DIR` leads to another one, the
  item is unavailable for `setup` and stays at `uninstall`, `--purge` keeps the
  marketplace's folder, and the text says what to set. `installed.json` stays as long as
  `--purge` keeps that folder.
- Only a stub `claude` has run this so far.

**Purge** comes after the reload, and is skipped when that fails. It deletes only
what 2.0 or 2.5 made. RaptorPack 3 uses the same folders, so of `hub/` only the files
of runs in our database go. Its `setup.json`, `settings.lua`, task states, `chat/` and
`hub/runs.jsonl` stay and are named, and so do the plugins that users added to 2.0,
with their data.

**Palette.** The actions moved from `assets/rex/`, which is gone, to `actions.lua` and
`hub_actions.lua` in `lua/raptorpack/`. The names and keys of 1.x's `hub_*` and
`rex_sidecar_*` actions are always defined, since the plugin can't go in beside active
1.x lines. `tasks_*` is gone: use `raptorpack tasks`.

**Homebrew.** The cask stays, so 2.0 users update with `brew upgrade` or `raptorpack
update`. `make check-release` builds and checks it, and publishes nothing.

## Scope

| In 2.0.0 | Not in 2.0.0 |
| --- | --- |
| The Go app, `setup`, `doctor`, `update`, `uninstall`, settings | MCP server |
| Sidecar with the Session tab | Trust zones, messages between machines |
| Sidecar plugins: Changes first, then Tasks and Reminders, and the crab pond as a strip | Headless Codex turns (as in agent-hub) |
| Threads with tracked questions, Hub, Dashboard, council | rex-resume. 2.5 has it: the daemon records in Go, and Lua types, see "Stage 5" |

From 2.0.0 on, `main` has none of the 1.x Lua: rex-sidecar, rex-flow, the
rex-hub shim, rex-crab-pond, rex-resume and the Lua agent adapters in `agents/`
are gone, see Moving from 1.x. Branch `v1` keeps them. The pond plugin replaces
rex-crab-pond, see Plugins.

## Parts

One binary, `raptorpack`:

| Command | What it does |
| --- | --- |
| `daemon [--replace]`, `daemon stop` | Holds all live state. The only process that follows Rex, reads transcripts and writes state |
| `pane session\|dashboard\|settings`, `pane plugin <name>` | Draws one Rex pane. Gets snapshots from the daemon, sends keys and clicks. `plugin` is the strip of a pane plugin |
| `ask`, `wait`, `answer`, `say`, `hold`, `cancel`, `read`, `who` | Agents' conversation |
| `hub run\|send\|read\|status\|toggle\|stop\|dock\|float` | Agents running other agents |
| `dashboard [--tab\|--float] [--for <block>]` | Opens or focuses the Dashboard, see Dashboard. 2.5 adds `dashboard close --block <block>` and `--sidecar <block>`, see "Stage 5" |
| `pond toggle [--session <id>] [--block <id>]` | 2.5: opens or closes the tab's crab pond, in place of `strip toggle`, see "Stage 5" |
| `sidecar toggle [--session <id>] [--block <id>]` | Opens or closes the tab's sidecar |
| `sidecar auto-show [on\|off]` | Says or changes whether sidecars open by themselves |
| `strip toggle [<plugin>] [--session <id>] [--block <id>]` | Opens or closes a pane plugin's strip in the tab, `pond` when it names none, see Plugins |
| `strip auto-show [on\|off]` | Says or changes whether strips open by themselves |
| `plugin list\|enable\|disable\|install\|remove\|call` | Sidecar plugins and pane plugins |
| `hook <agent> [<event>]`, `hook <agent> done <id>` | Called by the agents' own hooks, see Delivery |
| `setup [--yes] [--dry-run] [--only <id>,…] [--import] [--dev]`, `uninstall [--yes] [--purge]`, `update [--check] [--yes]` | Installation, see Installing, Moving from 1.x and Update |
| `doctor`, `status` | What is installed, and what runs |
| `settings [--session <id>] [--block <id>]` | 2.0: opened the settings in a float over the tab. Replaced in 2.5 by `settings get\|set\|list`, see "Stage 2" |
| `help`, `version` | The list of commands, and the version |
| `view`, `diff`, `statusline`, `plugin-run`, `hub-exec` | Internal: run by our own panes, hooks and floats, and `statusline` by the agents. In 2.5 `diff` is back as `diff --sidecar <block> --scope <id> <path>`, see "Stage 2b" |
| `tasks [--reminders] list\|add\|done\|login\|import-client` | 2.5: replaces 2.0's `plugin-run` sign-in commands. Reads or changes the tasks as JSON, signs in to Google Tasks, or stores a Google client in the Keychain, see "Stage 2b" |
| `install-leaf [--session <id>] [--block <id>]` | Internal: opens `view --install-leaf` in a float, for the Rex plugin |
| `hook-test <pane> "text"` | Hidden: gives a pane's agent a text through its hooks, but not Codex's |

Commands that report something print text, or JSON with `--json`; `sidecar` and
`strip` print one word. A command that fails exits 1, and one with wrong arguments 2.
`ask --wait`, `wait`, `hub run` and `hub read` also exit 3 when what they wait for
can't go on by itself, and 4 when the time of `--wait` is up, see Conversation and
Hub. `status` exits 1 without a daemon, and `doctor` when something is broken. `hook`
has its own rules, see Delivery, and `statusline` always exits 0.

> In 2.5 the Rex plugin is the folder `lua/raptorpack/`, see "Stage 6". It finds the
> binary by itself, and its actions are in `actions.lua` and `hub_actions.lua`. What
> follows describes 2.0's.

The Rex plugin is one Lua file that starts the daemon and registers palette
actions and keys. An action may ask with `rex.ui.pick` and `rex.ui.input`, which
only work there, and then runs the binary, which does the work and opens any
float. Only "RaptorPack: Doctor" opens its float itself, with `doctor --wait` in
it, so that it works without the daemon. Rex ends actions after 30 seconds and
gives them a short `PATH`, so the marked block in `init.lua` passes the binary's
full path: `require("raptorpack").setup{ bin = "/opt/homebrew/bin/raptorpack" }`.
It is the binary's lasting path, see Update: the path that `setup` was called by,
with links kept, and under Homebrew the link in its `bin`, so it stays right after
an update. The palette has Toggle Sidecar, Sidecar Auto-Show, Toggle Crabs Pane,
Crabs Pane Auto-Show, Settings, Install leaf, Doctor, Agent Dashboard, Agent
Dashboard in a Tab, and Hub Run Agent,
Hub Send Message, Hub Show Agent, Hub Stop Agent, Hub Dock Agent and Hub Float
Agent. Hub Run Agent passes its session and pane as
`--session` and `--parent` when it's given neither, and Hub Show Agent its session
when it has no run. The others that need a run take its ID, and without one pick one
of the session's open runs with `rex.ui.pick`. Hub Run Agent refuses a `timeout` of
0 or less, and `rex do hub_read` a `lines` of 0 or less.

Every load of Rex's config runs `raptorpack daemon` with `rex.exec.start`,
detached. When a daemon runs already, the new one exits 0. When the binary can't
be started, such as a missing one, the plugin adds one line to `raptorpack.log`
and the rest of the config still loads. It doesn't use `rex.log`, which does
nothing while a config loads. Without a state folder there is no line.

## Code layout

Module `github.com/evgeny-golubev/raptorpack`, at the repository root.

| Path | Holds | Stage |
| --- | --- | --- |
| `cmd/raptorpack/main.go` | Calls `cli.Main` | 1 |
| `internal/cli/` | One file per command | 1– |
| `internal/paths/` | Every file location | 1 |
| `internal/files/` | Replacing a file whole, short errors about files, and the lock that the plugins and setup share for a data file | 2 |
| `internal/config/` | `config.toml` | 1 |
| `internal/rex/` | The control client and the Rex types | 1 |
| `internal/rex/rextest/` | The fake Rex server for tests | 1 |
| `internal/testenv/` | `Isolate(t)`, see Tests, and `Eventually` | 1 |
| `internal/wire/` | Messages between the daemon and its clients, and the client | 1 |
| `internal/daemon/` | Lifecycle, socket server, live state | 1– |
| `internal/hook/` | `raptorpack hook`: who called, the claim, each agent's output, Claude's waiter | 1 |
| `internal/setup/` | Edits of text and JSON files, the install items and their record, setup, doctor, uninstall | 1 |
| `embed.go` | Embeds `lua/raptorpack/`, `plugins/` and `.claude-plugin/marketplace.json` for `setup` | 2.5 |
| `lua/raptorpack/` | The Rex plugin of 2.5 | 2.5 |
| `assets/` | Embedded files for Pi and OpenCode, in `hooks/` | 1– |
| `plugins/raptorpack/` | The Claude Code plugin. `setup` also takes its raptorpack-chat and raptorpack-hub skills | 5 |
| `internal/agent/` | Detection (stage 1), one adapter per agent (stage 2) | 1– |
| `internal/transcript/` | Transcript state, helpers, one parser per agent | 2 |
| `internal/ui/` | Widths, rows and styles. Its themes and boxes are gone in 2.5 | 2 |
| `internal/session/` | The Session tab's rows | 2 |
| `internal/pane/` | The Bubble Tea programs | 2 |
| `internal/plugin/` | Manifest, protocol, host. Gone in 2.5 | 3 |
| `internal/view/` | Shows a file or diff in a float | 3 |
| `internal/plugins/changes/`, `tasks/` | The plugins in the binary. In 2.5 only their data code | 3, 6 |
| `internal/plugins/pond/` | The crab pond, a pane plugin in the binary | After 7 |
| `internal/store/` | SQLite | 4 |
| `internal/threads/` | Threads, asks, names, limits | 4 |
| `internal/deliver/` | Getting an ask to its agent | 4 |
| `internal/hub/` | Hub runs | 4 |
| `internal/dashboard/` | The Dashboard's rows | 5 |
| `internal/version/` | The version, which the build sets | 7 |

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
| Rex plugin | `~/.config/rex/extensions/raptorpack/` (2.0: `~/.config/rex/raptorpack.lua`), loaded by a marked block in `~/.config/rex/init.lua` |
| Agents' hooks | In the agents' own folders, see Installing |
| Backup of a file that setup changed | `<file>.raptorpack-backup` beside it |
| Installed items and their checksums | `~/.local/state/raptorpack/installed.json` |
| Daemon socket and lock | `~/.local/state/raptorpack/daemon.sock`, `daemon.lock` |
| Log, and the one before it | `~/.local/state/raptorpack/raptorpack.log`, `raptorpack.log.old`, together under 5 MB |
| Database: conversations and Hub runs | `~/.local/state/raptorpack/raptorpack.db`, with its `-wal` and `-shm` files |
| A Hub run's answer, errors and end, see Hub | `~/.local/state/raptorpack/hub/<id>.md`, `.err`, `.exit`, and `.<id>.exit.tmp` while the end is written |
| A post or request that a float shows | `raptorpack-*.txt` in the temporary folder, deleted with the float, but left by a daemon that was killed |
| Folds, our open panes, with a Dashboard's `start_tab` and a pond's `stays`, sidecars and ponds the user closed, and whether to offer leaf | `~/.local/state/raptorpack/ui.json` |
| What each pane needs typed after a restart of Rex Server, and that of the Rex instance before | `~/.local/state/raptorpack/resume.json`, `resume.prev.json` |
| The Rex instance that resume has typed for. The Rex plugin writes it | `~/.local/state/raptorpack/resume.done` |
| The version of the Rex plugin that loaded last. The plugin writes it | `~/.local/state/raptorpack/plugin.loaded` |
| Claude Code's marketplace, written by setup | `~/.local/state/raptorpack/claude-plugins/`, with `.new` or `.old` after it while it is replaced |
| Plugins and options that setup still has to put back into Claude Code | `~/.local/state/raptorpack/claude-plugin-options.json` |
| Saved status line input | Where 1.x has it: `state/statusline/` in `$CLAUDE_CONFIG_DIR` or `~/.claude`, and in `~/.gemini/antigravity-cli` |
| OpenCode and Cursor messages, copied from their databases. Copies unchanged for 30 days are deleted | `~/.local/state/raptorpack/transcripts/<agent>/` |
| A plugin's own data | `~/.local/state/raptorpack/plugins/<name>/` |
| Google Tasks' client and sign-in | The macOS Keychain, service `google-tasks-client`, as in 1.x. Outside `RAPTORPACK_HOME` |

`RAPTORPACK_HOME=<dir>` moves RaptorPack's own config and state to
`<dir>/config` and `<dir>/state`, for tests and for trying a build beside the
installed one. It must be a full path, and a short one, since a Unix socket path
is limited to 104 bytes. `~/.config/rex` always follows `$HOME`, and the agents'
files follow `$HOME` or the agent's own variable. A `RAPTORPACK_HOME` exported in
a shell doesn't reach the Rex plugin, so the daemon that the plugin starts uses
the normal folders.

The state folder and `hub/` are 0700. The socket, the lock, `installed.json`,
`ui.json`, `resume.json` with the one before it, the database with its `-wal` and
`-shm` files, a Hub run's files and the copied messages are 0600, as is a log that
the daemon creates. The daemon doesn't
start when its state folder is a link or belongs to another user.

The daemon is the only writer of the state folder, except that the install
commands write `installed.json`, `snap/bin` and Claude Code's marketplace, `setup --import` and
`uninstall` write while the daemon is stopped and its lock is held, the Rex plugin logs that it can't start the daemon
and writes `resume.done` and `plugin.loaded`, a Hub run's wrapper writes that run's output files, and a
plugin writes its own folder.

Each stage adds the keys it uses to `config.toml`:

| Key | Value | Default |
| --- | --- | --- |
| `log.level` | `debug`, `info`, `warn` or `error` | `info` |
| `sidecar.auto_show` | `true` or `false`, see Sidecar | `true` |
| `sidecar.width` | 10 to 90, in percent of the tab's width | 30 |
| `plugins` | The names of the plugins that are on, in the order of their tabs | None |
| `pond.auto_show` | `true` or `false`: whether strips open by themselves, see Plugins. In 2.5 the pond's, see "Stage 5" | `true` |
| `dashboard.open` | `float` or `tab`: where the Dashboard opens when the command says neither `--float` nor `--tab` | `float` |
| `resume.enabled` | 2.5: `true` or `false`: whether agents and programs come back after a restart of Rex Server, see "Stage 5" | `true` |
| `resume.mode` | 2.5: `allow_full`, `allow_name` or `any_full`: which programs come back, and whether with their arguments | `allow_full` |

An unknown key or a wrong type is an error that names the key and its line. The
daemon reads the file again every 2 seconds. It writes the file only for `sidecar
auto-show on|off` and `strip auto-show on|off`. The `plugin` commands, the settings
screen and `setup` write it themselves. Each changes only its own key. When it can't,
such as in a broken or read-only file, it fails and the file stays as it is. Comments
inside a changed list move to the list's top.

## Talking to Rex

Only `internal/rex` does it. The daemon holds the connection. `doctor` makes one of
its own when the daemon has none, and only reads. Checked by hand on 2026-12-15
with Rex Server 1.0.2-preview.2:

- Unix socket from `$REX_SERVER` (`unix://`, percent-encoded), else
  `~/Library/Application Support/rex/server.sock`.
- WebSocket on `GET /api/control`, subprotocol `rex.control.v1`.
- First frame `{"type":"hello","api_revision":37,"client":{"name":"raptorpack","label":"raptorpack"}}`.
  The answer is `{"type":"welcome","protocol":"rex.control.v1","api_revision":37,"api_server_revision":37,"limits":{"max_message_bytes":1048576},"client":{"id":…,"reconnect_token":…}}`.
  The server accepted revisions 8 and 37. The token is a secret: never log it.
  RaptorPack 2.5 sends 64, Rex Server 1.1's revision: `server.status` lists
  `plugins` only from revision 44.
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
  1.x did.
- A new connection with the old reconnect token got a new client ID and no
  attached sessions, so a reconnect always starts from `bootstrap`.
- `session.focus_block` with `{session_id, block_id}` gives a pane the focus. The
  daemon calls it when one of our floats closes (checked on 2026-12-17), and for the
  Dashboard.
- After a restart of Rex Server, floats come back as plain shells, as splits do, and
  the daemon closes ours (checked on 2026-12-17). With Rex Server 1.1 a Hub float
  comes back with its old block ID and label, holding `login` and an idle `zsh`
  (checked on 2026-12-23), see "Stage 4".
- Rex Server 1.1 keeps a pane open when its command ends within about 1 s of its
  start. So the daemon closes the pane of a Hub run that ended by itself.
- Rex Server 1.1 holds a block's keys and drawing while one of its Lua tasks
  waits on a process. So a sidecar Hub call waits at most 3 s for the daemon's
  Hub lock, see "Stage 4".
- Rex Server 1.0.1 (checked on 2026-12-21) speaks API revision 31 and has every
  method RaptorPack calls but the terminal's `input`: `block.method` with
  `input` fails with `method_not_found`, and `rex api list --json` doesn't name
  it. 1.0.2-preview.2 (revision 37) has it. So on 1.0.1 nothing can be typed
  into a pane: no Hub message (and so no partner or council round), and no
  doorbell line.
- `GET /api/help` on the same socket is Rex's help document, by Rex's own text:
  the server's methods and each block type's, with an added `http` field. Its
  shape isn't checked live, which is why it isn't decoded. When it connects,
  the client reads it, and `State.NoInput` is true when the document names the
  terminal's `program_status` but not `input`. A document of another shape, or
  none, counts as "can type", and the first `input` call that fails with
  `method_not_found` sets `NoInput` for that connection. Then `Block` fails
  `input` with `ErrNoInput` without asking Rex. The doorbell leaves the
  requests to the hooks and logs it once for each Rex Server, `hub send` fails
  at once, and `doctor` names it as a problem.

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
- What Rex.app does for Hub: `client.list` with `kinds` `app`, a tab marked unread
  and the way back after `hub stop`, evening out a docked run, and the pickers of
  the palette actions. The Hub calls to the server itself were tried live, but
  without Rex.app connected.
- `session.select` with a `window_id` also shows that tab, for the Dashboard.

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

**Pane state** follows 1.x (`U.root_status` in 1.x's `agents/util.lua`): any blocked
record wins, then any in error, then the root record, the one without an `id`.
Of several blocked records, or several in error, the root record comes first.
`msg` is kept, and for a blocked record its `kind`: `permission`, `question` or
`auth`. A state that we don't know counts as idle, as Rex's docs ask. Without a
blocked, failed or root record the pane's state is unknown, and the agent's own
files decide; unknown never counts as idle. A question to the user that only the
files tell makes the pane blocked whatever Rex says. This holds where the files are
read: `who`, `status` with `own_states`, waits, `hub status`, the Hub runs in
AGENTS, and the Dashboard.

**Finding agents.** Only the file name in `argv0` counts, in any case: `claude`,
`codex`, `agy`, `pi`, `opencode` or `.opencode`, `cursor-agent` or `agent`. The
pane's foreground program is looked at first, then the programs it runs under,
nearest first. In a pane labelled `Hub: …` the direct children of the foreground
program count too. Rex starts that pane's program under `login`, which stays in
the foreground, so then the children of its child count, and nothing below them.
Rex can't tell such an agent's folder, so `lsof` does. An agent process is its
kind, PID and start time, which comes from `ps`, so a reused PID isn't the same
agent. A shell or a launcher (Cursor, Pi) can become the agent under the same PID
without a `process_changed`. So a new pane without an agent, and one whose process
changed, gets three more looks, 1, 3 and 6 seconds later, or until the agent is
found. Each is one call to Rex, and `ps` runs only for an agent that was found. A
Hub pane without an agent, and a pane where something couldn't be read, are read
again after 1, 2, 4 … 30 seconds. What Rex can't say about one pane is unknown for
that pane only.

**Labels** keep their 1.x prefixes, since 1.x's rex-resume reads them, and so does 1.x's
crab pond while it still runs:

| Label | rex-resume | 1.x crab pond |
| --- | --- | --- |
| `Sidecar: <tab>` | Skips it | Skips it |
| `Hub: <agent> …` | Skips it | Draws its agent |
| `Agent Dashboard` | Skips it, also in a split or its own tab | Skips it |
| `View: …`, `Diff: …` | Saves it when it's in a split or tab | Skips it |
| `raptorpack: Settings` | The same | Has no rule for it, as no agent runs there |
| `Crabs` | Skips it | Its own pane. The pond plugin's strip has the same label, and the daemon opens no strip in a tab with a `Crabs` pane that it didn't open |

**Opening panes.** One helper in `internal/daemon` opens every split and float:
it disowns exactly the new block, starts our own programs by the running binary's
full path, and passes `RAPTORPACK_HOME` on when it's set, since Rex starts the
pane and the daemon's environment doesn't reach it. Hub agents start through the
user's login shell, which knows their `PATH`: `$SHELL -l -c 'exec …'`, with
`/bin/zsh` when `$SHELL` isn't zsh, bash, fish, sh, ksh or dash. fish wasn't tried.
The daemon adds `/opt/homebrew/bin`,
`/usr/local/bin`, `~/.local/bin` and `~/.cargo/bin` to its own `PATH`, for `git`,
`gh`, viewers and plugins.

**Whose pane.** Opened panes are recorded with Rex's `instance_id` in `ui.json`,
so a restarted daemon knows its own, also beside 1.x, which uses the same labels.
A `raptorpack pane` that someone started by hand works too: its tab is found from
the block in its hello. But it doesn't speak for the user, see Conversation.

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
| `status` | `own_states`: also read the agents' own files, for the states that Rex doesn't know and for a question to the user | `version`, `rex`, `agents` |
| `stop` | | None. Never changes, since a daemon of another version has to know it |
| `hook_claim` | `agent`, `pid`, `started`, `event` | `claim` and `text`, or neither when nothing waits or a `hook_wait` of the same process is open |
| `hook_wait` | The same | The same, once a text comes; `replaced` when a newer wait took its place |
| `hook_confirm` | `claim` | None |
| `hook_session` | As `hook_claim`, and `session_id` | None. For Codex, whose hooks take no text: the session that `codex queue` can wake |
| `hook_test` | `block`, `text` | None. Fails for Codex |
| `sidecar_toggle` | `tab_id`, `block_id` or `session_id`, and `started` | `shown` |
| `sidecar_auto_show` | `on`, or nothing to only ask | `on` |
| `sidecar_select` | `sidecar`, `agent`: block IDs | None. 2.5: the sidecar shows that agent without moving the focus, see "2.5". `no_agent` when the daemon feeds no such sidecar |
| `settings_changed` | | None. 2.5: the settings file changed, so the daemon reads it again |
| `pond_toggle` | As `sidecar_toggle` | `shown`. 2.5, see "Stage 5" |
| `strip_toggle` | `plugin`, and `tab_id`, `block_id` or `session_id`, and `started` | `shown`. Fails for a plugin that is off or has no strip, in the Dashboard's tab, and in a tab with another program's pane of the strip's label |
| `pond_auto_show` | `on`, or nothing to only ask | `on`, saved as `pond.auto_show` |
| `strip_attach` | `plugin`, `cols`, `rows` | None. From the strip's pane: from then on it gets `strip_rows`, the plugin's last `render` or its error, after each change. Fails when the strip runs another plugin |
| `strip_key`, `strip_click`, `strip_resize` | `key`, `id`, or `cols` and `rows` | None. For the strip's plugin, after `strip_attach` |
| `session_pin` | `block` | None. Shows this agent whichever pane has the focus, until it leaves the tab. An empty `block` follows the focus again |
| `session_fold` | `box`, `folded` | None. Saved, and the same in all sidecars |
| `plugin_show` | `plugin`, empty for Session, `cols`, `rows` | None. Says which tab is shown, and how much room it has. The first one starts the plugin |
| `plugin_key`, `plugin_click` | `key`, or `id` | None. For the plugin shown last |
| `plugin_input` | `id`, and `text` unless it was cancelled | None. The same |
| `plugin_call` | `plugin`, `action`, `args` | The action's `result`, any JSON. Needs no sidecar, see Plugins |
| `settings_open`, `leaf_install` | `block_id`, else `session_id`, else the hello's `block` | None. Opens the settings, or the question about leaf, in a float over that tab |
| `leaf_offer` | | `ask`: whether this float may offer leaf. It then counts as asked in its tab |
| `leaf_never` | `on` | None. Saved: whether leaf is never offered again |
| `talk_ask` | `agents`, such as `"codex-1, backend/agy-1"`, `text`, and `thread` or none for a new one | `thread`, `post`, and `requests`, one for each agent asked |
| `talk_say` | `text`, `thread` | `thread`, `post` |
| `talk_answer`, `talk_hold` | `request`, `text` | `thread`, `post` |
| `talk_cancel` | `request` | None |
| `talk_read` | `thread` or `request` or neither, `since`, `json` | `text` to print as it is, or `threads` with `json` |
| `talk_chat` | | `chat` and `earlier`: the tab's CHAT as Session has it, which always fits in an answer. For the Dashboard |
| `talk_wait` | `requests` or `thread`, `seconds` or none for no limit, `json` | `ended`: `answered`, `stopped` or `time_up`, the `requests`, and the answers and notes as in `talk_read` |
| `talk_who` | | `you`, `tab`, and `members` with their open requests |
| `held_answer`, `held_cancel` | As `talk_answer` and `talk_cancel` | The same. Fail when the request isn't held, and for every caller but a call for one of the daemon's sidecar blocks, started by RaptorPack's Lua plugin process with no terminal (see "Stage 3"). `answer` and `cancel --sidecar BLOCK` call these |
| `view_open` | `post` or `request` of the tab, or `run` | None. Opens it in a float over the tab of the hello's `block` |
| `hub_start` | `agent`, `mode`, `task`, `model`, `args`, `readonly`, `cwd`, `timeout`, `announce`, `parent`, `session` | The run, and `note` when its task isn't in the conversation |
| `hub_read` | `id`, `lines` | The run and its `output` |
| `hub_status` | `id`, else `parent`, else `session` | `runs`, the oldest first |
| `hub_send` | `id`, `message` | The run and `sent` |
| `hub_toggle` | `id`, or `session` for its newest open run, and `open` | The run |
| `hub_dock` | `id`, `side`, `ratio` | The run and `anchor_block_id` |
| `hub_float`, `hub_stop` | `id` | The run |
| `dashboard_follow` | | None. From then on this client gets `dashboard_snapshot` |
| `dashboard_jump` | `block_id` of an agent pane, and 2.5: `dashboard` | None. Goes to that agent, see Dashboard. Then closes `dashboard` when it is our Dashboard float |
| `dashboard_open` | `block_id`, or `for`, which also selects that pane's tab first, and `place`: `float`, `tab` or empty for `dashboard.open` | None. Opens or focuses the Dashboard, see Dashboard |
| `dashboard_close` | `block_id` | None. 2.5: closes our Dashboard, and refuses any other block |

`hook_claim`, `hook_wait` and `hook_session` are about the pane in the hello's
`block`. `hook_confirm` needs no block, so another process can confirm.
`session_pin` and the `plugin_…` methods but `plugin_call` are about
the hello's `block` and this connection. `leaf_offer` is about
the float in the hello's `block`. The `talk_…`, `held_…` and `hub_…` methods also
take `tab`, or `tab_id` with Rex's ID of the tab, which wins, and find out who calls
themselves, see Conversation.

`sidecar_toggle` takes the tab by its ID, else by a pane in it, else the one that
the session shows. `started` says that the caller started the daemon for this: a
sidecar that the new daemon opened by itself then stays, or the toggle would hide
it.

| Event | Data | Goes to |
| --- | --- | --- |
| `status_changed` | None | Subscribers |
| `folds_changed` | `folded` | Subscribers |
| `session_hidden` | `hidden`: whether the pane's tab is behind another one | The Session pane's client, without a subscription. Until it comes, the tab is shown |
| `plugin_tabs` | `plugins`, each with `name`, `title`, `badge`, `error` and `stopped` | The same |
| `plugin_render` | `plugin`, and `render` as the plugin sent it, cleaned | The same |
| `plugin_unused` | `plugin`, `keys` | The same |
| `plugin_ask` | `plugin`, and `question`, or `null` to close the open one | The same |
| `plugin_notice` | `plugin`, `text` | The same |
| `strip_rows` | `render`, the plugin's last `render`, or `error`, why it can't be shown, and `stopped`: it starts again only when another tab and then the strip's tab have been shown | The strip's pane that called `strip_attach`, without a subscription |
| `dashboard_snapshot` | Every agent in Rex, see Dashboard | Each client that called `dashboard_follow`, without a subscription |

For the status, subscribe, call `status`, and call it again after each event. A
hook call or a pane's title alone doesn't send one.

Error codes are `unknown_method`, `bad_params`, `bad_result`, `stopping`, `failed`,
whose message says why, and `no_agent`, which also comes while the daemon isn't
connected to Rex. After `stopping` a `talk_…` call has saved nothing, but a
`hub_…` call may be half done. A command then doesn't try again, and says what to
look at first, as it does when the connection was lost during a change.

- The client compares the versions, and fails when they differ. `status`, `doctor`,
  `daemon stop` and `daemon --replace` send an empty version and accept any daemon.
- The daemon never waits for a client: one with 64 unread lines is dropped.
- Commands that need the daemon start it when it isn't running: `pane`,
  `dashboard`, `sidecar`, `settings`, `install-leaf`, `plugin call`, the conversation
  and `hub` commands. The other `plugin` commands only change files, and `view`,
  `diff`, `hub-exec` and `plugin-run` work without a daemon. `wait`, `ask --wait`,
  `hub run --wait` and `hub read --wait` start one only for their first call. When
  the daemon goes away later, they wait up to 10 seconds for it to come back, and
  then fail.
  `status`, `hook`, `hook-test`, `statusline`, `doctor`, `setup`, `update`,
  `uninstall`, `daemon stop`, `help` and `version` never do, and neither does a
  pane that is open already.
- The sandboxes of Codex and agy don't let a command reach the daemon's socket.
  A command there fails with "Run the same command again outside the sandbox", and
  `doctor` says the same, so the agent asks the user before each `raptorpack` command.
  Both agents can allow a command for good, which wasn't tried. `setup` writes no
  such rule.
- A lock on `daemon.lock` keeps it to one; a second `daemon` exits 0.
  `daemon --replace` asks the old one to stop, then takes over. `daemon stop`
  waits until it has ended, and also succeeds when none runs. Both give up after
  5 seconds. Hub agents live in Rex panes, so they keep running.
- A sidecar gets a whole new snapshot when something it shows changed, at most 5
  times a second, and at once when a turn ends. A Dashboard gets one every 3
  seconds, when something changed. The daemon builds data, and the pane builds
  rows from it at its own width. Clocks move in the pane, without a snapshot.
- Only the selected agent of each open sidecar has its transcript read in full.
  For the tab's other agents the adapter reads the session: title, model, context
  and whether it's working, which also fills in for an unknown Rex state. An open
  Dashboard reads every agent's transcript, for its runs of the last hour.

**How often it reads:**

| What | When |
| --- | --- |
| The selected agent's transcript | Every 0.2 s while it works, else every second, at most 1 MiB at a time |
| The session of each agent in the tab, and the selected one's branch and plan | Every 2 s. An adapter may keep what it read for up to 5 s, and Codex's usage limits for 30 s |
| `ps`, for the selected agent's background tasks | Every 2 s while one is open, shared by all sidecars |
| The selected agent's subagents | Every 2 s while it or one of them works or its transcript grows, else every 10 s |
| The tab's conversation and the Hub runs of its agents | After each change of them or of an agent, at most once a second |
| Where the panes of those runs are | Every 2 s, since moving a float sends no event |
| The tabs of each session that has an agent, for opening and closing sidecars | Every 2 s, and after each change in Rex except a pane's title |
| Whether a Hub run has ended | At the start, after each change of the runs or of Rex, and every 2 s while a run is open or ended in the last minute |
| The own files of the agents that a wait waits for, for a question to the user | Every 2 s while the wait goes on, as no event comes from them |
| For the Dashboard: each agent's `program_status`, its session through the adapter, and its transcript from where the last reading stopped | Every 3 s while a Dashboard is open, and nothing while none is. The pane reads its CHAT every 3 s too |

The first six are only read while the sidecar's tab is shown. The active tab of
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
header, MEMBERS, CHAT, the main box, GATE, PLAN, AGENTS, PROCESSES, OPEN,
Receipt and LOG, as `rex-sidecar/README.md` describes them at `v1.10.0`.
In 2.5 CHAT moved under OPEN, see "Stage 3".
OpenCode's sessions are read from version 2 only. Version 1 has the hooks but no
Session.

**Opening and closing.** Only agents in a split count, not those in floats, in
`Hub: …` panes or in our own and the crab pond's panes. A tab with an `Agent
Dashboard` in a split gets no sidecar, so the Dashboard's own tab has none.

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
- A restart of Rex Server brings sidecars, our floats and the Dashboard's tab back as
  plain shells with the same block IDs, and so does a Hub run's float. The daemon
  closes those that are idle login shells, and opens new sidecars as usual. Of the
  floats it opens only partners again, see Hub. It waits up to 20 seconds for Rex to
  bring them back and start their shells. One that runs something else is in use and
  stays. Which sidecars the user had closed is forgotten.

**Tabs.** A tab bar shows Session, the plugins with their badges, the place in the rows
when there are more than fit, and the `⚙`. While no plugin is on it has only the `⚙`. When
the shown tab has no room, a `…` takes the place of those before it.

- `1` to `9`, `Tab`, `←` and `→` change the tab, and never reach a plugin. Every other
  key goes to the shown plugin first. What it gives back does the same as on Session.
- Each tab keeps its own place while another one is shown.
- `,` opens the settings on every tab whose plugin has no other use for it, and so does a
  click on the `⚙`.

**Settings.** `pane settings` in a float: auto-show, the width in steps of 5, the
plugins, which can be turned on and off and moved, and in a Dashboard box whether the
Dashboard opens as a float or a tab. Space, Enter or a click changes a setting. Each
change is saved at once, and the daemon takes it over when it reads the file again.
The screen reads the file every second and before each change. While `config.toml` is
broken it shows the error and changes nothing. A plugin that can't be loaded can't be
turned on.

**Floats.** Files, diffs, posts, a Hub run's saved answer and the settings open in a
float over the sidecar's tab, with one
per tab: a new one replaces the one before. When it closes, the pane that it was opened
for gets the focus back, if its tab is still in front. That is the sidecar, or for the
palette and the commands the named pane. With only a session it is the pane that had the
focus. Floats outlast their sidecar and the daemon. Only those in `ui.json` are closed,
so the floats of 1.x stay. The Dashboard isn't one of these floats, see Dashboard.

**Conversation and Hub.** These boxes show the tab's conversation and Hub runs. A
click on a button never asks first, also not `[Stop]`.

- MEMBERS has the agents of the tab with their names, such as `claude-1`, and `?2`
  for two open requests to one. It shows only with two agents or more. `⇄` marks a
  Hub agent, `∞` a partner, and `⧉` a docked run. Under the selected member's row are
  the buttons of the run in its pane.
- CHAT shows the newest lines of the tab's threads, 3 to 8 of them, and how many
  came before: each post, and under a question what was said about each request. A
  request without an answer shows its state, or `away` while its agent isn't
  running. A click opens the whole post in a float. A thread of another tab that
  asks an agent here isn't in CHAT. Its request shows only as `?1` and, when held,
  in OPEN. `Dashboard` in its top line opens the Dashboard for this tab, and so
  does Enter while the CHAT box is highlighted, instead of folding it. A click on
  its title folds it. A name is cut to 24 columns and then ends in `…`, so that a
  tab's label can't make it read as `you`.
- AGENTS has, beside the selected agent's own subagents, the interactive and oneshot
  runs that it opened. `↗` marks a run that the agent opened, `⇄` an interactive
  one, and `⧉` a docked one. The mark is `●` while it runs, `?` while it waits for
  the user, `✓` when done, `✗` when failed or out of time, and `■` when stopped. A
  click opens its detail: state, place, `[Open]` and `[Stop]` while its pane is
  open, `[Dock]` or `[Float]` while an interactive run or a partner runs there, and
  `[View output]` for a saved answer. A snapshot has at most 20 runs, and the start
  of the output only for the latest 5 that ended of each agent. Partners are only in
  MEMBERS. In 2.5 the run rows have no buttons, and a running oneshot's output
  shows too, see "Stage 4".
- OPEN has up to 10 held requests, with names cut as in CHAT and each on one
  row. A click opens an input with the question above it: Enter answers,
  `✗ Cancel the request` cancels, and Esc closes it. The answer is the user's, see
  Conversation.

**Masking.** Credentials are shown as `•••` in commands and their descriptions and
errors, tests, searches, URLs, permission checks, the questions in OPEN, CHAT, held
requests, posts opened in a float, the tasks, outputs and errors of Hub runs, and what
an agent reports to Rex on its Dashboard card.
Not masked are prompts, the agent's own subagents' descriptions and replies, session
titles, the texts of plans and tasks, a Hub pane's label, an answer opened with
`[View output]`, what the commands print, and most file paths.

Masking goes by names and shapes, so it misses a secret that has neither:

- short options (`-ppw`, `-uuser:pw`), and names such as `pass`, `pin` and `sig`
- a secret after a space only ("the password is x"), and later items of a list
- encoded text (`token%3Dx`), logins without `://`, and most of a private key's text
- unusual quoting, such as a space right after a quote that opens inside a value

## Plugins

> In 2.5 there is no plugin runtime and no `plugin-run`. Changes, Tasks and
> Reminders are Lua sidecar tabs, see "Stage 2b". This section describes 2.0.

A plugin is a folder with `plugin.toml` and a program that speaks JSON lines. The
manifest, all messages, the limits and an example are in [plugins.md](plugins.md).
This section is about RaptorPack's side.

- The app draws the rows, so themes, scrolling and clicks work the same in every tab.
- There is no sandbox. A plugin is a program that the user trusts, and
  `plugin install` says so.
- The daemon runs one process per open sidecar, from the first visit of the tab on. It
  starts once the agent's folder and repository are known, or after a second without
  them. Nothing in the daemon waits for a plugin, except its own end, up to 4.5 seconds, and
  the connection of a `plugin_call`, up to 20 seconds.
- A sidecar gets a plugin's events at most every 50 ms, and of each kind only the last.
  Keys that come back are all kept.
- A line has at most 1 MiB. In `context` the daemon leaves out the largest patches
  until it fits, with `cut`, and then the last files. A `call` that doesn't fit fails
  at once. A built-in plugin answers a `result` that doesn't fit with an error, so it
  isn't ended for it.
- `open` only takes files in the agent's repository or folder or in the plugin's
  `data_dir`, after links are resolved. Of a link that it shows a diff of, only the
  folder counts. The daemon deletes a patch file when its float has closed or can't
  open, or when it stops. A daemon that was killed leaves them.
- `plugin install` checks a copy beside the installed plugins and moves that same copy
  into place in one step, also for an update. So a source that changes after the
  question changes nothing. `git clone` runs no hooks, and takes no submodules and no
  `ext::` URLs.
- A plugin with `"tab"` in `needs` gets its Rex tab's agents and panes. The daemon
  builds them from its model and reads each agent's session itself, at most every
  `pollEvery`, so no sidecar is needed. They leave out the plugin's own pane and
  those of `helperPane`. `focus` asks Rex where both panes are first, and focuses only
  a pane in the plugin's tab.

**Pane plugins.** `place = "pane"` gives a plugin a strip instead of a sidecar tab:
one pane along the bottom of each tab, labelled with its title, for each enabled pane
plugin. Sidecars leave such plugins out.

- A strip is a full-width split below the whole tab, about 9% of its height
  (`stripAbove` keeps 0.912 for the panes above, as 1.x did) and at least 3 rows. It's
  sized again after Rex re-balances the tab. Strips are owned in `ui.json` like
  sidecars, and adopted after a daemon restart.
- With `pond.auto_show`, a strip opens when the tab gets its first agent and closes
  after the last one, as a sidecar does, with the same one chance per tab. One that the
  user closed stays closed until the tab has no agent. `strip toggle` works in any tab
  but the Dashboard's; a strip it opened in a tab without an agent then stays until
  the toggle closes it. A tab with a pane of the strip's label that `ui.json` doesn't
  list, as 1.x's crab pond, gets none while that pane is there.
- The daemon runs one process per open strip, from its opening to its closing,
  whether or not the pane is connected. `visible` follows whether the strip's tab is
  the active one. `raptorpack pane plugin <name>` attaches over `strip_attach` and
  draws only the rows, from the top, as many as fit.

**Pond.** In 2.5 the pond is a Lua block, see "Stage 5". The rest of this part
describes 2.0. The crab pond is the built-in pane plugin `pond`, title `Crabs`, run as
`raptorpack plugin-run pond`. It needs only `tab`. It draws every agent, subagent,
background job and program of its tab as a crab, as 1.x's rex-crab-pond did. It finds
the jobs under an agent in the list of processes after each change of `tab` and every
3 seconds while it's shown, never while hidden, and names Claude's with its Monitors
and background tasks from the transcript. While it's shown, it draws 4 frames a second
while something moves and one a second when all is still, for the uptimes. A click on
a crab with a pane sends `focus`. `plugin enable pond` says to run `setup` while
`init.lua` still loads the 1.x pond.

In 2.0 Changes was in the binary as a plugin that used only this protocol. In 2.5
it is a Lua tab with its data in the snapshot, see "Stage 2b". It is off by
default, and `setup` offers it. Tasks and Reminders are in the binary too, see
Tasks and Reminders.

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

**Actions.** `raptorpack plugin call <plugin> <action> key=value…` sends `plugin_call`,
and prints the `result` as JSON, or the `error` with exit code 1. A call without a
plugin or action, or a wrong `key=value`, exits 2. It starts the daemon when needed.

- The daemon reads `config.toml` again first, and refuses a plugin that is off, so no
  agent can make a plugin run that the user turned off. It also refuses an action or
  an argument that the manifest doesn't list. Arguments may be left out.
- The call goes to the plugin's process in an open sidecar, the first one that runs
  and takes it. Else the daemon starts one process of the plugin for actions, with
  the same first messages, but 0 `cols` and `rows`, an empty `context` and `visible`
  `false`. What it sends for a tab is dropped. It ends after 5 minutes without a call,
  when the plugin is turned off, and with the daemon. It isn't started again after a
  crash; the next call starts a new one.
- The daemon waits 20 seconds for the `result`, and drops one that comes later. When
  the process ends during a call, also as its sidecar closes, the call fails with why.
  Nothing is tried again, so both errors say that the action may have been done all
  the same. The command gives the daemon 25 seconds, with its start. When the
  connection is lost, or the time runs out after it reached the daemon, it says that
  the action may have been done.

## Tasks and Reminders

The Google Tasks and Reminders tabs of 1.x, as two plugins in the binary: `tasks`
(title Tasks) and `reminders`. In 2.5 they are Lua tabs that run `raptorpack
tasks`, and much of what follows is gone, see "Stage 2b". They share all code in `internal/plugins/tasks/`. Only the provider, the state file, where
the rating is kept (a title prefix in Google, the Priority field in Reminders), steps
(Google), and choosing and moving between lists (Reminders) differ. What users see
and the keys are in [tasks.md](tasks.md).

- Both are off by default, and are the settings `plugins.tasks` and
  `plugins.reminders` in 2.5. In 2.0 their manifests need only
  `actions`: `list`, `add` with `title`, `due`, `notes`, `list`, and `parent` for
  `tasks` alone, and `report_done` with `id` and `note`.
- **Reminders** runs 1.x's `providers/apple-reminders` script, embedded, with
  `osascript -l JavaScript`. The script comes on standard input and the values as
  arguments, so no title is read as code. Exit code 3, or `auth_required`, means that
  access is needed. A Go version would need cgo and lose the static binary. macOS
  asks once for access, for the program that runs `osascript`; which name it shows
  when the daemon runs it hasn't been checked yet. `L` runs the script's `login`,
  for up to 150 seconds.
- **Google Tasks** calls the Tasks API with `net/http`, at most 30 seconds per call, with
  paging, the completed tasks of the last 60 days and steps. The OAuth client and the
  refresh token are in 1.x's Keychain entries, service `google-tasks-client`, accounts
  `client` and `refresh_token`, so a 1.x sign-in still works. Secrets go to
  `security -i` on standard input, never in an argument, and a value with a line
  break, or whose `security -i` command line passes 4,000 bytes, is refused. An
  expired or refused refresh token is a sign-in error.
  `raptorpack tasks import-client <file>` stores a Desktop app client, and `L`
  in the tab, or `raptorpack tasks login`, signs in through the browser, with
  PKCE, a checked `state` and a listener on 127.0.0.1 only, which gives up after
  5 minutes.
- **State.** Each source has one JSON file in its plugin's `data_dir`,
  `tasks_state.json` or `reminders_state.json`, with the fields of the 1.x files, so
  `setup --import` can copy them, and `moving` while a task moves. Fields it doesn't know are
  kept. Each sidecar runs its own process, and the actions write too, so every
  change reads the file again under a `flock` on the folder, waiting up to 1 second,
  and replaces it through a rename. A file that isn't JSON is kept aside as
  `<file>.broken`.
- **Fetching.** A shown tab fetches every 60 seconds, and for `changed_at`. Every tab
  reads its state file every 5, so a hidden one's badge shows an agent's report. A
  hidden tab that fetched before fetches again only for a report of a task that its
  last fetch lacks, such as one just added. One good fetch for each `changed_at` is
  enough, so a report of a task that is gone doesn't make it fetch every 5 seconds;
  after a failed one it tries again every 60. A change shows at once, dimmed, and one goroutine
  sends the changes in order, so a fetch never overlaps a change. A failed change is
  dropped, which undoes it in the view, and the tab says why. When the plugin ends
  (its sidecar closes, it is turned off, or the daemon stops or is replaced), it stops
  fetching and has 1.5 seconds, within the host's 2-second grace, to send the changes
  still queued and save them in the state file. A change done just as that time ends
  is saved too. The rest are dropped: the plugin's standard error, which goes to the
  daemon's log, names each one by its kind and IDs, and says whether it failed, wasn't
  sent, or was cut off and may have been done. The tab is gone by then, so nothing else says so. A task added
  while the tab showed it gets its real ID afterwards, and its records follow it, as do those
  of a task moved in Reminders. A move is noted in `moving` in the state file before
  it starts, so a fetch in another sidecar that no longer has the old ID keeps the
  task's records. The note goes once the move is saved, or after 2 minutes.
- **`changed_at`** in the state file tells the tabs to fetch at once. The `add` and
  `report_done` actions set it, and so does a tab after each change that it sent
  successfully. It always grows, also within one second. So a shown tab in another
  sidecar shows an agent's report, or another tab's change, within 5 seconds. When
  it changed during a fetch, which may lack a task added meanwhile, that fetch
  counts no moves and forgets no records, and another fetch follows.
- **Reports.** `report_done` only keeps the agent's note in `proposals` in the state
  file, and never completes a task. The Now view's Attention shows the report: `y`
  completes the task, and `n` drops the report. They act only on the report that the
  tab showed last, not on one that came since. When the report's note in the state
  file changed meanwhile, they do nothing but say so. Both take the report out of
  the state file, under its lock, before the completion is sent, so two sidecars
  can't both complete a recurring reminder, which would complete two occurrences.
  A failed completion doesn't put the report back, as it may have been done all
  the same: the failure shows as a notice, and the task stays open to mark by
  hand. The completion after `y` drops no report, so a new one that came since stays.
  Marking a task done by hand drops the report it had then, once that is sent, but
  not a report that came since. A report of a task that is no longer open goes at the
  next fetch. Attention shows only top-level tasks, so
  `report_done` refuses a step, and the badge's `!` counts only the reports of open
  top-level tasks of the last fetch. A warning hidden with `z` still counts.
- **Actions** ask the provider themselves, since a process for actions alone is never
  shown and never fetches. They see the lists that the tab shows, so lists hidden in
  Reminders are left out. A sign-in error says how to sign in. An action ends after
  15 seconds, before the daemon stops waiting, so a task that it adds is rarely there
  after the agent saw it fail. The 1.x actions in Lua give each run of the binary its
  own limit, so that they answer within Rex's 30 seconds: 2 seconds to read which
  plugins are on, 5 for each provider's lookup of a list or task, 16 for the change,
  and 13 for each provider's lists in `tasks_list`. A lookup cut off counts as a
  provider that didn't answer, and a change cut off before the binary gave a reason
  says that it may have been done. A failed `add` says that
  the action may have been done, unless the provider plainly refused it: a sign-in
  error, Google's HTTP 4xx, or an error from the Reminders script, which all come
  before anything is saved. A 5xx, a lost or unreadable answer and a run out of
  time may come after the task was saved.
- **The daily review** is offered after a key in the tab or a prompt to the
  sidecar's agent that day, from `last_prompt_at`. `prompted` in the state file then
  makes the other sidecars offer it too.

## Conversation

A conversation is a thread, and a question inside it is tracked.

- A thread such as `t7` belongs to a tab, and every agent in the tab can read it.
  `ask` and `say` start a new one, or go on in one with `--thread t7`.
- `say "…"` adds a note and wakes nobody.
- `ask codex-1,agy-1 "…" [--wait 60]` adds one post that everyone can read, and
  one tracked request per agent asked. With a name that it doesn't know it asks
  nobody, and lists the names there are.
- `answer 42 "…"` answers request 42 in the same thread. `hold 42 "why"` parks
  it until the user decides. `cancel 42` takes it back.
- `ask backend/codex-1 "…"` asks an agent in the tab named `backend`. That agent
  can read that thread only.
- `read` prints the tab's 10 newest threads, `--thread t7` one thread, and
  `--request 42` one request with what was said about it. `--since 9` leaves out
  the posts up to 9, but not with `--request`. `who` lists the tab's agents, their
  states and the open requests to them, and `who --tab backend` those of another
  tab.
- A single question is a thread with one ask. A council is a thread with one ask
  per round.

- `wait 42 43` or `wait t7`, like `ask --wait`, returns when every asked agent has
  answered, and early when one is blocked, held or closed, or when a request ends
  without an answer during the wait. Rex tells that an agent is blocked, or its own
  files do, which the wait reads every 2 seconds. It prints each one's state and the
  answers.
  `--wait` sets a limit in seconds. It exits 0 when all have answered, 3 when it
  ended early and 4 when the time is up, and the requests stay open. A wait for a
  thread is for its last ask, or the caller's own last one there, and for all its
  open requests, but never for those to the caller.
- Nobody is woken by an answer, also not by the user's. The asker waits or reads.
  When a request expires or fails, or its agent closes, RaptorPack adds a note to
  the thread that says so.

**Who speaks.** The daemon looks at the process at the other end of the socket,
which a caller can't change as it can the hello.

- An agent is the one in the pane that `$REX_BLOCK` names, and only when the
  caller runs under that same agent process. It can name only its own tab, except
  for `who`.
- The user is a call for one of the daemon's sidecar blocks, started by
  RaptorPack's Lua plugin process, with no terminal. See "Stage 3" for the
  check and what it doesn't cover.
- Everything else is `unknown` and framed like an agent, or an agent could speak as
  the user by clearing a variable: a command in a plain shell or without
  `$REX_BLOCK`, a `pane session` started by hand, and a plain `codex`, which runs
  its commands outside its pane. It still has a tab: its pane's, or `--tab`.

An asked agent can be `unknown`, such as a plain Codex. So an unknown caller may
read every thread by its number, answer or hold every open request, and cancel
those that unknown callers made. A known agent answers or holds only the requests
to it, held ones too, and cancels only its own. The user answers or cancels held
requests in OPEN, and nobody else can do that as the user.

**Requests** expire 24 hours after the ask, also held ones, and the asker is told.

| State | Means |
| --- | --- |
| `pending` | Its agent doesn't have it yet |
| `delivered` | A hook passed it on, `codex queue` took its line, or the typed line got its Enter. It's never given again, also not to the agent's next process |
| `held` | The agent left it to the user |
| `answered` | It has its one answer. A later one is refused |
| `failed` | Its Hub agent won't come back |
| `expired` | Nobody answered it in time |
| `cancelled` | The asker or the user took it back |

A request to an agent that isn't running waits for that name until it expires.

**Names** such as `claude-1` are numbered per tab and kind, and never given out
again there. An agent that ends keeps its name for the next one of its kind in that
pane. After a restart of Rex a tab is found again by its panes, folders and label,
and an agent gets its old name by its pane, else by its kind and folder, else by its
kind. A pane that moved to another tab gets a new name there, and the requests to
the old name stay with that. A Hub agent gets its name before its pane opens. A tab
is called by its label, or by `session/tab` when another tab has the same label.

Limits: 3 hops (an ask by an agent that has a delivered, open request counts one
hop more than that request, and one by an unknown caller one more than the highest
of its tab), 30 new requests a minute and 20 open ones per agent, and per tab for
the user and unknown callers, 30 wake-ups an hour per agent, 200,000 bytes per post.
Over the wake-up limit nothing is lost: the request waits. A thread is deleted when
it has had no open request and no change for 30 days, unless it was imported from
1.x. A tab that ended is deleted
30 days later, but not while a thread of it is kept, or while a Hub run or a thread
of another tab still names it or its agents.

Text from another agent is framed as such, in hooks and in what `read`, `wait` and
`hub read` print: a request to act on, not from the user, and never the user's
approval. Each text is indented under a line of ours that says who wrote it, between
two lines with a random marker. `--json` is the exception, for a program: `read`
and `wait` give the posts as they are, with the writer in `from.author` (`agent`,
`user`, `unknown` or `raptorpack`) and `from.name`, and `hub read` gives the agent's
`output` as it is. `hub status` prints a line that what follows can be other agents'
words when it shows a task or an agent's message. The other `hub` commands print
one before a blocked agent's message. With `--json` they give them as they are.

## Delivery

Only asked agents are woken. For each request the daemon uses the first way that
works:

1. **A hook or plugin,** where the live check in `hook-checks.md` passed for that
   agent and that route (idle or busy). The routes are in
   `internal/deliver/routes.go`. An agent with a hook route gets each of its
   requests offered to its hooks. With an idle hook route, as for Claude and Pi, the
   typed line waits 10 seconds for them.
2. **`codex queue --thread <session> --message <line>`,** for an idle Codex whose
   session ID its hooks have told, also while its pane has the focus. It carries
   only the doorbell's line, since Codex takes it as the user's own words. The line
   says to read the request and act on it; reading alone isn't enough. When the
   command fails or takes over 5 seconds, that request is typed for that Codex
   instead. After a timeout Codex can then have it twice.
3. **The doorbell:** one typed line and Enter. It needs no hook, so it's the
   baseline. It was tried with agy, Codex and Cursor, not yet with Claude, Pi or
   OpenCode.
4. Else the request waits, also while an agent without a busy route works.

The doorbell's line has the asker's name, the number and the command that reads the
request, and at most 300 characters. It has nothing that another agent wrote, also
not a tab's label: an agent of another tab is "claude-1 of another tab". The daemon
types it only while Rex is connected, into a pane that is

- idle by Rex, or by the agent's own files while Rex doesn't know, and whose agent
  doesn't ask the user something by its files either
- not the focused pane of the shown tab
- running the asked agent process itself in the foreground, so not while it runs an
  editor or another program
- free: no other line or `hub send` is just being typed there, and none was typed
  in the last 10 seconds

Rex is asked again right before the paste and before Enter. The two steps are saved
one after the other, with Enter 0.5 seconds after the paste. A request that ended
in between, such as a cancelled one, still gets its Enter, since its line is in the
pane. So does one that ended just before its paste was saved, and a line typed
again into a new process of the agent. Not covered: a draft that the user left in an
unfocused pane goes out with the line, and when Rex's answer to the paste is lost,
the line can be pasted twice.

| Agent | Busy | Idle |
| --- | --- | --- |
| Claude Code | `PostToolUse` prints `hookSpecificOutput.additionalContext` | A `SessionStart` and `Stop` hook with `asyncRewake` waits, then exits 2 with the text on stderr. Else the doorbell |
| Codex | Waits. Its hooks take no text: `SessionStart`, `PreToolUse`, `PostToolUse` and `Stop` only tell the session ID | `codex queue`, else the doorbell |
| agy | `PreInvocation` prints `{"injectSteps":[{"systemMessage":{"systemMessage":…}}]}`, and `Stop` prints `{"decision":"continue","reason":…}` for a text that came in during the turn | Doorbell |
| OpenCode 1 | Waits | Doorbell. The plugin calls `client.session.promptAsync` on `session.idle`, but only for `hook-test`, since its check didn't run |
| OpenCode 2 | Waits | Doorbell: it runs no version 1 plugins, and its own run in one server outside the panes |
| Pi | The extension calls `pi.sendUserMessage(text, { deliverAs: "steer" })` | The same call; Pi ignores `deliverAs` then. Else the doorbell |
| Cursor | Waits | Doorbell |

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
- **Codex:** the daemon keeps the last session ID of each Codex process in memory.
  So a new Codex, and every Codex after a daemon restart, gets the typed line until
  its next hook call, which comes with its next prompt. While its pane has the
  focus, such a Codex gets nothing until then.

Known limits: `asyncRewake` needs Claude Code 2.1.69. agent-hub saw Claude stop
waking after 8 such exits in a row, and `/restart` leave a waiter that nobody reads;
neither happened with Claude Code 2.1.348. Codex 0.178.0 doesn't follow a text at
the end of a turn, see `hook-checks.md`, so its hooks carry none. Codex hooks must be
trusted in `/hooks`. A plain `codex` runs its hooks and commands in its shared
`codex app-server`, outside every pane and with that server's environment. Its hooks
find no pane, so it only gets the typed line, and its commands are `unknown`
callers. Once Codex's hooks are installed, `doctor` recommends `codex --no-daemon`.
OpenCode isn't installed on the development Mac.

**Once, and what that means.** A text belongs to an agent process (block ID, PID
and start time), not just a pane, so a new agent in the same pane doesn't get
the old one's. A hook claims the text, prints it, then confirms. For
Pi and OpenCode the plugin file confirms, once its host took the text. Without a
confirmation within 10 seconds, the claim ends and the text is offered again. A
late confirmation still counts, unless the text was claimed again. So a hook that
dies between printing and confirming can deliver twice, but a text is never lost
silently. After a daemon restart the pending requests are offered again from the
database. Only the texts of `hook-test` are kept in memory, so a restart loses them.
The doorbell is two saved steps, pasted and sent. If the pane gets the focus in
between, Enter waits for the next chance and nothing is pasted twice. A wake-up
counts once per request, whichever way delivers it.

**Long texts.** A hook carries at most 8,000 bytes of a request, with the indents,
and the waiter at most 24,000 in all. A longer one is cut, and says so with the
command that prints the whole: `raptorpack read --request 42`.

**Who called.** A hook knows its pane from `$REX_BLOCK`, and its agent from the
processes above it: the nearest agent there. Its kind, PID and start time must be
those that the daemon found in the pane. When the nearest agent is of another
kind, an agent runs another one's hooks, and the call is ignored.

**Subagents.** A hook call made by a subagent is ignored, or it would take its
parent's messages or tell its own session: Claude sends `agent_id` (its `agent_type`
is also set for `claude --agent`), Codex `agent_id` or `agent_type`, and agy a
`rootConversationId` that differs from `conversationId`. Without that field, before
agy 1.5.22, its hooks do nothing. Hooks do nothing without `$REX_BLOCK`.

**Time limits.** Every hook gives up on the daemon after 2 seconds and then exits
0 without output, also when the daemon has another version. Only the Claude
waiter stays longer, up to its hook `timeout`, which the installed entry sets to
24 hours; the next `Stop` arms a new one. It connects again when the daemon
restarts. It ends when its Claude is gone, when no daemon answers at its start, or
when the daemon has another version. So after an update an idle Claude has no
waiter until its next `Stop`.

## Hub

`oneshot`, `interactive` and `partner` as in 1.x, with docking, live `claude`
progress, and partners opened again after a Rex restart. The daemon reopens them
itself, as 1.x did: Rex's own resume (OSC 7577) isn't proven for
minimized floats, so `hub-exec` removes `OSC7577_TOKEN` from the agent's
environment.

**A run** has an ID of its agent and 10 random letters and digits, such as
`codex-k3n7q2xw4a`, which also names its files. `hub run` opens a minimized float
labelled `Hub: <agent> · <task>` in the caller's tab, or in that of `--parent`, or
in the tab that `--session` shows.
The agent works in `--cwd`, else in the folder of the caller's pane, else in home.
The float's login shell runs `raptorpack hub-exec`, which runs the agent as its
direct child in every mode and works without the daemon, so a run outlasts a daemon
restart. An unknown agent or folder is refused, and an agent that isn't installed
fails with exit code 127.

- A **oneshot** does its task and ends, and its float closes. Its output goes to
  `<id>.md` as it shows in the pane. `claude` prints its events, which the pane shows
  as text while `.md` gets only the answer. The agent's errors go to `<id>.err`, and
  in every mode so does `hub-exec`'s own reason for a failed start. `--timeout` ends
  it, after 600 seconds by default.
- An **interactive** run and a **partner** stay until they are stopped or closed,
  and join the tab's conversation under a name. Their first prompt is the task and
  how to talk there: `who`, `read`, `ask --wait 60`, `wait`, `answer` and `hold`, by
  the binary's full path. The task is posted to them as a request that is already
  delivered, unless `--announce false`, and the prompt says to look for it with
  `read` once the task is done and answer it by its number. Codex starts with
  `--no-daemon`.
- A Codex task always comes after `--`. A oneshot's task that is one lower-case
  word, such as `review` or `status`, gets a space in front, so that Codex or Cursor
  don't take it for one of their own commands. On 2026-12-17 with codex-cli 0.178.0,
  a oneshot task of one word went in after `--`.
- `--args` is split on spaces and takes no quotes. It refuses `--` too, since the
  agent would take the options after it for words of the task.
- A **partner** also comes back after a restart of Rex, see below.

**The end.** `hub-exec` writes `<status> <exit code> <seconds since 1970>` to
`<id>.exit`, and only the first record counts: `done` with 0, `failed` with the
agent's code, `timeout` with 124, and `stopped` with 128 plus the signal. The daemon
reads it when a pane closes, at its start, and every 2 seconds while a run is open,
so an end at once isn't missed. A run without a record whose pane is gone is
`stopped`. `stopped_by` says who: `hub` for `hub stop`, `rex` when Rex Server ended,
and `user` for a pane that was closed. A partner closed in the last 10 seconds
before Rex Server ended still comes back, as if Rex had ended it. A run that ends
by itself marks its opener's tab unread. `hub stop` closes the pane, and when that
had the focus, goes back. `hub-exec` passes a signal that stops the run to its whole
process group, SIGTERM when the time is up, and sends SIGKILL 2 seconds later. When
something there ignored the signal, `hub-exec` waits for that SIGKILL, which ends it
too. Runs and their files are deleted 7 days after their end, and by
`uninstall --purge`. A partner that never came back after a restart of Rex keeps
its name until its run is deleted.

**What a run says,** in `hub status --json` and the other commands' `--json`:
`status`; `stopped_by`; `exit_code`; `error`, why it couldn't be opened;
`layer_state`, which is `minimized`, `normal`, `docked` or `closed`, or missing while
Rex can't tell; `dock_side` and `dock_ratio`; `chat_name`; `result_file`, the whole
answer of a oneshot that ended, only when it saved one; and while the pane is open,
`agent_state` with `kind` and `msg`, from Rex or else from the agent's own files. A
question to the user that only its files tell gives `blocked` too. `hub status`
lists the session's runs of the last 7 days.

- `hub read` gives a oneshot's answer once it ended, its last 32,000 bytes after a
  `…(truncated)…` line, or else its errors. Otherwise it gives the last 120 lines of
  the screen, or `--lines`. The output of a run that was stopped or ran out of time
  can still grow for 2 seconds.
- `hub run --wait 600` and `hub read ID --wait 600` wait for a oneshot as long as
  asked. They exit 0 when it's done, 3 when it failed, was stopped, ran out of time
  or waits for the user, and 4 when the time is up and it goes on.
- `hub send` types a message into an interactive run or a partner: paste, and Enter
  0.5 seconds later. It goes ahead while the agent works or its pane has the focus,
  since the sender chose this run. Escape sequences and control characters are left
  out, and the agent takes the message for the user's. It's refused for a oneshot,
  when the agent isn't in front in its pane, when Rex or its files say that it asks
  the user something, when neither knows its state, as just after its start, and
  while a request's line is typed there.
- A Hub call waits for the one before it in the daemon. One whose client left
  meanwhile does nothing, as the client may have told its user to try again.
- `hub toggle` shows a minimized float with the focus, minimizes a shown one, and
  gives a docked one the focus. Without an ID it takes the session's newest open run.
- `hub dock` moves the float into a split on the right, left, top or bottom of the
  opener's pane, or of the tab's first split when the opener isn't in one. The run
  gets 40 percent by default, and its share is set again 0.5 seconds later.
  `hub float` puts it back into a minimized float. The place is saved for a restart
  of Rex. A move whose answer is lost is checked against where the pane is.

**Partners after a restart of Rex.** Once the new Rex Server has the partner's tab
back, the daemon opens the same run again: same ID, name and folder, minimized or
docked where it was. The agent resumes its session with the run's `args`, Codex
with `--no-daemon`, and doesn't get its task again. The command is saved while the
partner runs, once its session has a message. While the agent's files can't tell its
session for a time, as Cursor's when another pane may have the chat, the saved
command stays. On 2026-12-17 with codex-cli 0.178.0, a Codex partner came back as
`codex resume --no-daemon <id>` with its session. Without a saved command the agent
starts again with its task and how to talk, as in 1.x, but the task isn't posted
again. Either way its first request stays `delivered`, and it can still answer it.
A partner that `hub stop` ended, that the user closed more than 10 seconds before
Rex ended, or that ended by itself doesn't come back, and neither do the other
modes.
Rex brings back the partner's old float too, with its old block ID and label and
only an idle login shell in it. The daemon closes that shell, see "Stage 4".
A daemon restart alone opens nothing. A partner is claimed before its pane opens, so
that it never runs twice: when the opening fails or the daemon ends meanwhile,
`error` says to look for its float, and it comes back only after the next restart.

`rex do hub_*` and `rex_sidecar_*` keep working, with the 1.x keys. In 2.5 the Lua
plugin always defines them, see "Stage 6". 2.0's `v1_actions` option is gone, and so
are the `tasks_*` actions. The `chat_*` actions are gone: agents that started under 1.x have to be restarted. A command waits as long as asked. The Rex
actions give a command 25 seconds, and `hub_run` 28, of which it waits at most 22 for
an answer, as Rex ends an action at 30. `hub_status` also gives 1.x's
`child_block_id`, `placement`, `user_closed` and `explicit_stop`. What only 1.x's
own Lua read, such as `instance_id` and `finish_seen`, is gone.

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
opens, also asks after "don't ask again". `setup --import` turns `leaf_ask = false`
of 1.x into `leaf_never`, see Moving from 1.x.

## Dashboard

In 2.5 a Lua block draws the Dashboard, and its data comes in a file, see
"Stage 5". What it shows, its keys and its clicks below still hold. The pane
command, `dashboard_follow`, closing a restored one and "Its data" describe 2.0.

Every agent in Rex on one screen, with the 1.x layout, in a float or in a tab of its
own. `raptorpack pane dashboard` draws it, labelled `Agent Dashboard`.

**What it shows.** A title, then a row with how many agents are in each state and
which sessions are shown: all of them at first. Below, on the left, the list of tabs
by session, the most urgent first, and beside it the cards of the selected tab's agents. Under the
cards are the selected tab's CHAT, and LAST ACTIVITY of all the shown agents.

- The states, the most urgent first: needs you, failed, working, done, idle. Rex
  tells them, see Pane state, and a question to the user that only the agent's
  files tell counts as needs you. In a state, the agent that reported last comes
  first.
- A card's title is the agent's name in the conversation, such as `claude-1`, `⇄`
  for a Hub run, then its session's title, else its Hub task. Below are its state and
  how long ago it reported, what it reports to Rex, its model and context, and its
  folder and tab.
- CHAT is the selected tab's threads as Session's CHAT has them: the newest 30
  lines, the first 300 bytes of each post, each request's state, and names cut to
  24 columns. Nobody can write there. A row that is cut ends in `…`. The pane asks
  for it with `talk_chat` by Rex's ID of the tab, so two tabs with the same address
  each show their own.
- LAST ACTIVITY has the prompts of the shown agents from the last hour, the newest
  first, with how long each turn took. A turn that began earlier and still goes on
  counts too.
- Our own panes and the crab pond's are left out: `Sidecar: …`, `View: …`,
  `Diff: …`, `Agent Dashboard` and `Crabs`. Agents in floats and Hub runs count.

| Key | Does |
| --- | --- |
| `↑` `↓`, `k` `j` | Selects the tab above or below, at its most urgent agent |
| `←` `→`, `h` `l` | Selects the agent before or after in the tab |
| `Tab` | Moves the keys to CHAT and back. There `↑` `↓` and `k` `j` scroll a row, and `PgUp` `PgDn` a page |
| `Enter` | Goes to the selected agent |
| `a` | Shows all sessions, or only the Dashboard's own |
| `q`, `Esc` | Closes the Dashboard |
| `Space`, `PgDn`, `b`, `PgUp`, `g` | Scroll the screen down or up a page, or to the top. The mouse wheel scrolls it too |

A click on a card selects it, and a second click goes to it. A click on a tab in the
list selects its most urgent agent, and one on the counts does what `a` does.

**Going to an agent** (`dashboard_jump`) brings back its minimized float, gives its
pane the focus, and has each Rex.app show its session and tab. Rex is asked where the
pane is, since the snapshot can be 3 seconds old. Only then does a Dashboard in a float
close. One in a tab stays. When it fails, the Dashboard stays and says why.

**Opening it** (`dashboard_open`). `raptorpack dashboard` opens it by the pane in
`$REX_BLOCK`, or by the one that `--for` names, and then starts on that pane's tab.

- It opens as a float over the pane's tab, at the size of 1.x's, or in a new tab of
  the pane's session, with the same label. `--float` or `--tab` chooses, else
  `dashboard.open`. The daemon passes `pane dashboard` its own session, `--float`
  for a float, and the tab to start on as `--tab`.
- When ours is open, it gets the focus wherever it is, its float comes back when
  minimized, and each Rex.app shows it. `--float` and `--tab` don't move it. Only
  Dashboards that `ui.json` lists for the running Rex Server count, so a 1.x one is
  never focused.
- With `--for` a pane of another tab than the one ours started on, ours closes and a
  new one opens by that pane, as a float or a tab as before. Its scope and CHAT
  start anew. One that started on no tab, without `--for` or before the daemon
  restarted, is opened anew by any `--for`.
- No pane gets the focus back when it closes, as that would undo going to an agent.
  It doesn't replace a float of the sidecar, nor they it. The record of one that is
  gone is dropped at the next open. After a restart of Rex Server the daemon closes
  ours when it came back as an idle shell, as it does sidecars.
- The palette has "RaptorPack: Agent Dashboard", which follows `dashboard.open`, and
  "RaptorPack: Agent Dashboard in a Tab". Both pass the action's pane, else the first
  split of the active tab, as `--for`, so from another tab they open it there.
- The Rex plugin also defines 1.x's `rex_sidecar_dashboard`, with
  the key `cmd+ctrl+alt+shift+d`. Its `workspace` is a tab ID of the action's
  session, so a 1.x `ws-…` ID is an error. Running it again focuses the Dashboard,
  where 1.x closed it.
- The sidecar's CHAT opens it for the sidecar's tab, see Sidecar.

**Its data.** While at least one Dashboard follows (`dashboard_follow`), the daemon
reads every 3 seconds, for each agent: its `program_status` from Rex, one call each,
its session through the adapters that the sidecars use, and its transcript from where
the last reading stopped, for the runs of the last hour. When the adapter doesn't say
how much of the context is in use, the transcript's tokens and window tell, as in
Session's main box. A transcript's first reading
can take a while, so the agents come once without runs before. Each Dashboard gets
the same `dashboard_snapshot` when it changed. Texts are kept to 200 characters. What
a card masks is put on one line and masked before that cut, so a cut can't leave part
of a secret unmasked. A snapshot over the line limit goes without runs, which the log
and LAST ACTIVITY say. A transcript that can't be read, that has lines and none of them JSON, or that is
gone after it was read, keeps
the runs read before, the log says so once, and LAST ACTIVITY doesn't say there were
no runs. While no Dashboard is open,
nothing is read, and a reading stops when the last one closes.

## Installing

`setup` works from a list of items. Each one can say its state, the exact change it
would make, and how to undo it. `setup`, `doctor`,
`update` and `uninstall` all use that one list. "Stage 6" has what 2.5 changed in it:

| Item | What it installs |
| --- | --- |
| `switch-from-1x` | Comments out the 1.x lines in `~/.config/rex/init.lua`, see Moving from 1.x |
| `switch-from-3` | Comments out RaptorPack 3's line there |
| `rex-plugin` | The Lua files in `~/.config/rex/extensions/raptorpack`, and the marked block at the end of `init.lua` |
| `hooks-claude` | `SessionStart`, `Stop` and `PostToolUse` in `settings.json` in `$CLAUDE_CONFIG_DIR` or `~/.claude` |
| `hooks-codex` | `SessionStart`, `PreToolUse`, `PostToolUse` and `Stop` in `hooks.json` in `$CODEX_HOME` or `~/.codex` |
| `hooks-agy` | The named hook `raptorpack` with `PreInvocation` and `Stop` in `~/.gemini/config/hooks.json` |
| `hooks-pi` | `extensions/raptorpack.ts` in `$PI_CODING_AGENT_DIR` or `~/.pi/agent` |
| `hooks-opencode` | `opencode/plugins/raptorpack.ts` in `$XDG_CONFIG_HOME` or `~/.config` |
| `statusline-claude` | `statusLine` in `settings.json` in `$CLAUDE_CONFIG_DIR` or `~/.claude` |
| `statusline-agy` | `statusLine` in `~/.gemini/antigravity-cli/settings.json` |
| `pi-status` | `extensions/rex-status.ts` in `$PI_CODING_AGENT_DIR` or `~/.pi/agent`, which tells Rex and the sidecar Pi's session and state |
| `skills-codex` | `skills/raptorpack-chat/SKILL.md` and `skills/raptorpack-hub/SKILL.md` in `$CODEX_HOME` or `~/.codex` |
| `skills-agy` | The same two in `~/.gemini/config/skills` |
| `skills-pi` | The same two in `skills` in `$PI_CODING_AGENT_DIR` or `~/.pi/agent` |
| `skills-opencode` | The same two in `opencode/skills` in `$XDG_CONFIG_HOME` or `~/.config` |
| `skills-cursor` | The same two in `~/.cursor/skills` |
| `bin-link` | `~/.local/bin/raptorpack`, when the login shell doesn't find this binary |
| `claude-plugin` | No file in Claude's folders: `claude plugin` installs the RaptorPack plugin from the marketplace that setup writes to the state folder |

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
  `current`, and `uninstall` leaves it. The same goes for the skills.
- The skills are those of the RaptorPack plugin, which Claude Code gets from the plugin
  itself. Up to 2.0.0-beta.3 they were rex-chat and rex-hub: a copy that
  `installed.json` lists under the old folder is removed by `setup` and `uninstall`,
  and a folder of that name that isn't listed is the user's and stays. A skills item takes OpenCode 2 too, as a skill needs no plugin API. Cursor
  also reads `~/.codex/skills`, so with both items it may see each skill twice.
- 1.x told users to link a skill's folder into its checkout. Such a linked folder
  makes the skills item `unavailable`, and the message says to delete the link. A
  user's own `SKILL.md` of the same name is replaced only after a question, and
  backed up, so `uninstall` puts it back.
- A `return` after our block does no harm, but such a bracket counts anywhere in
  `init.lua`, also when the plugin is installed.
- When an installed item becomes `unavailable`, `setup` says why and leaves it as it
  is. `uninstall` still removes it, unless its file can't be read.
- `setup` offers every available item, and the user turns them on and off.
  `--only` names the items instead.
- `claude-plugin` is off until the user chooses it. Its state
  comes from Claude Code's own files, `plugins/installed_plugins.json` and
  `known_marketplaces.json` in `$CLAUDE_CONFIG_DIR` or `~/.claude`, so `doctor` runs
  no `claude plugin` command for it. Only the user scope counts. `setup` writes the
  marketplace's folder, runs `claude plugin marketplace add` on it, or `marketplace
  update raptorpack` when it's known, then `claude plugin install` or `update
  raptorpack@raptorpack`. 2.0 added the marketplace from GitHub; "Stage 6" says how
  such a one is replaced. `installed.json` lists the item under `Programs` before
  `claude` installs it, so that `uninstall` finds what a crash leaves. `uninstall`
  takes out the plugin only when it's listed, and then the marketplace too, unless
  other plugins come from it.
- Up to 2.0.0-beta.3 the marketplace was `rex-extensions`, with rex-flow,
  rex-sidecar-task-list and rex-skill-eval. Claude keeps a marketplace under the
  name it was added with, and adds nothing for a source it knows, so
  `raptorpack@raptorpack` can't be installed while `rex-extensions` holds this
  repository. While `rex-extensions` is known, the item is `outdated`, "rex-flow
  is now raptorpack" or "the marketplace rex-extensions is now raptorpack", and
  `setup`:
  1. reads which of the three are installed and their options in `pluginConfigs`
     in Claude's `settings.json`, and saves them in
     `claude-plugin-options.json` in the state folder, with the new IDs;
  2. backs up `settings.json` when setup hasn't yet;
  3. runs `claude plugin marketplace remove rex-extensions`, which uninstalls the
     three and deletes their options;
  4. writes our marketplace's folder and runs `claude plugin marketplace add` on it;
  5. installs `raptorpack@raptorpack`, and `raptorpack-task-list@raptorpack` and
     `raptorpack-skill-eval@raptorpack` for the old ones that were installed;
  6. writes each saved options object under its new ID unless that has options,
     takes out the old key if claude left it, and deletes the saved file.

  Any other source (a ref, a fork, a git or marketplace URL, a folder on 1.x), or
  an old plugin installed in a project or local scope, which the removal would
  uninstall too, makes the item `unavailable` before anything runs. The message
  names the reason, or each such plugin and its project, and says how to replace
  the marketplace by hand. A run that fails after step 3 leaves the saved file,
  and the item stays `outdated`, and the next run adds, installs and
  writes what it lists. The preview lists all of it, with the keys but not the
  options. A linked `settings.json`, or one that
  can't be read, stays as it is, and the preview says to set the options again in
  `/config`. Only the RaptorPack plugin is listed for `uninstall`, which removes
  rex-flow too when the item is listed, as 2.0.0-beta.3 listed it.
- 2.0 also had the items `plugin-changes`, `plugin-tasks`, `plugin-reminders` and
  `plugin-pond`. They only turned a tab or the pond on, which are settings in 2.5.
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
- A linked folder is left alone, and the item is `unavailable`, except for
  `~/.config/rex/extensions`, see "Stage 6". That covers every
  folder below home, and outside it every one that an agent's variable leads
  through, except for links that belong to root, such as `/tmp` and `/var` on macOS.
  `setup` and `uninstall` don't run when the state folder is behind such a link.
- When an agent's variable names the installed folder in another way, such as
  `/private/tmp/x` for `/tmp/x`, the recorded path is used, so nothing moves.
- In a shared file, only our marked block or our JSON entries change, and every
  other byte stays. Our entries come after the ones that are there, since Codex
  stores a hook's trust by its position and its content.
- A hook's command has the binary's lasting path in quotes, see Update. Claude's
  and Codex's entries are groups, `{"hooks":[{"type":"command","command":…}]}`,
  without a `matcher`, so they run for every tool. agy's are the inner object alone.
- A file is backed up once as `<file>.raptorpack-backup` before its first change,
  and written through a temporary file and a rename. A link's target keeps the old
  content, so it needs no backup. `uninstall` deletes the backup when the file is
  the same again. A file that is gone is written again with its backup's permissions.
- A part of RaptorPack that `installed.json` doesn't list counts as edited, so
  `setup` asks before it takes it over, and `--yes` leaves it alone. It belongs to
  an install with another `RAPTORPACK_HOME`, which has to be uninstalled first, or
  the list was lost. A hook of ours is known by its command without the folder, a
  plugin file by its first line, and a skill by its whole front matter. Such a file
  isn't backed up, and `uninstall` deletes it once it was taken over. Two installs at
  the same time aren't supported.
- A file that the user edited is never overwritten without asking. One that is
  read-only, or that changed since it was shown, isn't written at all. All files
  are checked for that before the first one is written.
- When a whole file of the user's was replaced and its backup is gone or changed,
  `uninstall` leaves the item and says so.
- `installed.json` records what is ours: a whole file's checksum, or the exact
  block or JSON entries in a shared file, the links we replaced, which files,
  folders and empty parents we created, and the items that a program installed. It
  is saved before and after the changes of each item. In between it lists the old
  and the new, and the checksum of the file without the change. So after a crash the
  next `setup` finishes the change, and `uninstall` undoes it, both also with
  `--yes`. Only a file that the user edited,
  and that the change didn't reach, still counts as edited: without `--yes` both
  ask again, and with it they leave the item alone and name the file.
- `setup` stops at the first failure.
- Only one `setup`, `update` or `uninstall` runs at a time. The lock is on the home
  folder, since runs with another `RAPTORPACK_HOME` change the same agents' files.
- `uninstall` stops the daemon first, and holds its lock until it ends, after the purge,
  so that no command or Rex plugin starts one meanwhile. It takes our part out of shared files before
  it deletes a whole file, so `init.lua` never loads a missing one.
- `--purge` also deletes the settings and the state, but not while an item is still
  installed, also one that `installed.json` doesn't list, and never through a link.
  It deletes only files that it knows by name and kind, and their folders when
  they are empty then. The data folders of our own tabs and the pond go with all that
  is in them. Plugins that were added to 2.0 stay with their data. It names
  what stays there. The status lines saved in the agents' own folders stay too, since
  1.x uses the same files. A stage that adds a file to the settings or the state adds
  its name to `findOwnFiles` in `internal/setup/run.go`. A part of another install can
  stay, and the message says which folders to delete by hand then.
- `doctor` changes nothing, and starts nothing but the agents' `--version` and the
  login shell, for its `PATH`. Each
  problem it finds has its fix. It also says when something that is listed is gone,
  when `config.toml` can't be read, and when `$REX_CONFIG` or `$XDG_CONFIG_HOME` makes
  Rex read another `init.lua` than ours.
- `setup` and `uninstall` have Rex load what they wrote, see "Stage 6". 2.0 only
  printed `rex config reload`.

## Moving from 1.x

> "Stage 6" has what 2.5 adds: the switch from RaptorPack 3, the import of its data
> and of rex-resume's settings, and which lines uninstall turns on again.

**The import.** `setup --import` copies what 1.x has and RaptorPack hasn't, and only
reads 1.x's files: `settings.json`, `tasks_state.json` and `reminders_state.json` in
`~/.config/rex/extensions/rex-sidecar`, the chats in `~/.config/rex/state/rex-flow`,
and `settings.json` in `~/.config/rex/extensions/rex-crab-pond`. A plain `setup`
finds 1.x too, lists what it would copy, and asks, and after a yes it reads 1.x
again, so what 1.x wrote meanwhile is copied too; with `--yes` it lists them and
names `setup --import`, and with `--only` it says nothing. When nothing is left to
copy, a plain `setup` says nothing either, since what is left out stays so as long as
1.x's files don't change, and `setup --import` names it. `--dry-run` lists the parts
and copies nothing. The import comes before the items are installed.

- Each part is copied in one step, and looks again at what RaptorPack has, so a
  part copied before changes nothing. After a failure the message names what was
  copied and what wasn't, and `setup --import` copies the rest.
- A value already set in RaptorPack wins. Auto-show off and the shown tabs go to
  `config.toml`, only when it doesn't have `sidecar.auto_show` or `plugins`. The tabs
  become `plugins` in their order: Changes unless it was hidden, Tasks and Reminders
  when they were shown, and with none of them an empty list. A tab without a plugin
  is named and left out.
- 1.x shows Changes without its `settings.json` too, so without that file the
  tabs part still turns Changes on. That is only when `init.lua` loads
  `rex-sidecar`, or has its line commented out by the switch, since a checkout of
  RaptorPack in Rex's extensions folder can keep the `rex-sidecar` folder, with the
  1.x files that git ignores, and a pull on `main` removes the folder otherwise.
- The tree setting and the folded folders per repository go to Changes' own
  `settings.json` in its data folder, under its lock. A repository with folds there
  keeps them, and the folds of a repository that is gone are dropped, as the plugin
  does. The same write sets an `imported` mark there, so these settings are
  imported once, and what the user changes later stays. `leaf_ask = false` becomes
  `leaf_never` in `ui.json`. When Changes' `settings.json` or `ui.json` can't be
  read, its part is named and left out, and the file stays as it is; the plugin
  doesn't replace such a `settings.json` either.
- The crab pond's `auto_show = false` becomes `pond.auto_show = false`, only when
  `config.toml` doesn't have that key. On is the default, so it isn't copied.
- The task states go to the plugins' data folders, only when the plugin has no state
  file yet. An old `tasks_state.json` with `provider = "apple"` belongs to Reminders,
  as in 1.x. A number such as `4.0` is written as `4`.
- Each workspace's chat becomes closed threads of its tab, with replies and
  authors' names: its posts are notes, so no request is open, and `read --thread`
  shows them. The threads are marked as imported, so they are imported once and
  left out of the 30-day cleaning: replies added to such a thread in 1.x later
  aren't imported. A chat without its tab in `workspaces.json`, and broken lines,
  are named and left out.
- A tab that the database doesn't have yet is added as ended, at its `gone_at` or
  now. Its members wait as `away`, as after a restart of Rex, except Hub runs and
  partners, which are `gone`, as are authors who had left. An author without a
  member's name, such as a council's `NAME-cli`, is an unknown author, with the
  name in front of the text.
- The daemon is stopped for the import, and started again when it ran. Setup
  takes the daemon's lock as it stops it and holds it meanwhile, so a daemon that
  a command starts finds it taken and ends. Whether one ran is told by the lock,
  since a daemon that is starting has it before it listens.

**The switch.** The item `switch-from-1x` comes first, so that `uninstall` puts
the 1.x lines back last. It is listed only when `init.lua` has something of 1.x, or
`installed.json` lists it.

- It comments out each whole line that only loads `extensions.rex-sidecar`,
  `rex-flow`, `rex-hub`, `rex-resume` or `rex-crab-pond` with `require`, in double or
  single quotes,
  and is a statement of its own, by putting `-- raptorpack:off ` before it.
  The lines of RaptorPack's own block stay.
- Any other line that loads one of them, such as one with a local variable, or a
  `require` line that is a part of a longer statement, as after `local flow =`, is
  shown with its number and left alone. When there are only such lines, or a long
  bracket, the item is `unavailable`. A marked line that is active again makes it
  `outdated`. When no marked line is left, the user undid the switch, so it is
  `absent` and only a later `setup` installs it again. Until then the Rex plugin
  can't be installed or updated.
- `uninstall` takes the marker away again, only from a marked line that is still
  the `require` that the switch commented out, as `installed.json` lists it. An
  edited one stays as it is, also after a later `setup` comments out more lines. So
  does one that would no longer be a statement of its own where it is now, as after
  a `local x =` that the user wrote above it, and `uninstall` names its line.
  When the Rex plugin stays, as an edited one with `--yes`, the switch stays too,
  since 1.x would define the same actions.
- Its next step says that it switches off the lines of rex-resume and rex-crab-pond
  too, that the sidecar, rex-flow and crab pond watchers of 1.x run until Rex Server
  restarts, with a `pkill` command that stops only those three, and that agents
  started under 1.x need a restart to
  talk.

**After a `git pull` on `main`.** `main` has none of the 1.x extensions, so a
`require("extensions.rex-…")` line that is still active in `init.lua` fails. The
switch comments them out, or the user puts the checkout on `v1`.
The 1.x files that git ignores, such as `rex-sidecar/settings.json` and the task
states, stay in the checkout for the import. The 1.x `rex_crab_pond_*` actions are
gone, and 2.0's pond plugin has `raptorpack_pond_toggle` and
`raptorpack_pond_auto_show`. 2.5 has only the first.

## Update

`update` reads `checksums.txt` from the latest GitHub release,
`releases/latest/download/checksums.txt`, and takes the archive for this Mac,
`raptorpack_<version>_darwin_<arch>.tar.gz`, with its version. A build whose version
isn't only three numbers, such as `dev`, `dev+<commit>`, a snapshot
`2.0.1-SNAPSHOT-<commit>` or `2.1.0-rc1`, is refused with an error, also with
`--check`. `--check` only says what's new, and with `--refresh` it is a usage error.

- Without `--check` it takes setup's lock before it looks for the release, so a
  second `update` or `setup` at the same time fails, and two updates can't install
  an older release last. It hands the lock to the refresh as its descriptor 3, and
  the refresh holds it until the daemon is replaced, so no other update comes in
  between. A refresh started by hand takes the lock itself.
- When the release isn't newer, it says so and still starts the refresh below:
  an update may have stopped between the new binary and its refresh, or Homebrew
  upgraded RaptorPack by itself.

- **Homebrew** installed the binary when, with links followed, it is
  `<prefix>/Caskroom/raptorpack/<version>/raptorpack` and `<prefix>/bin/raptorpack`
  leads into the same cask. Then `update` runs `<prefix>/bin/brew upgrade raptorpack`,
  and fails when the link still leads to the same file. It then runs the link as
  `version` and names the version that Homebrew installed. When Homebrew's list of
  versions is behind and that is older than the latest, it says so and to run
  `brew update`, then `update` again, and still refreshes with the new binary.
- **Otherwise** it downloads the archive, checks its SHA-256 against
  `checksums.txt`, writes the binary to a temporary file beside the real one, with its
  permissions, runs it as `version`, and renames it into place. Without write access,
  with a wrong checksum or a broken download, or when the new binary doesn't say
  `raptorpack <version>` within 10 seconds, nothing changes.
- **The lasting path** is the link in Homebrew's `bin` under Homebrew, since the
  cask's versioned folder goes away with the next upgrade, and else the path that
  RaptorPack was called by, or the target of our own link `~/.local/bin/raptorpack` when
  it was called by that. Every item writes it, and `update` starts the new binary by the
  first two.
- The new binary runs as `update --refresh`, with `--yes` passed on. It brings the
  items that `installed.json` lists and that are `outdated` or `edited` to its own
  files, asks about edited ones, and leaves them with `--yes`. An item that
  can't be changed or needs one that isn't installed stays, see "Stage 6". The note
  of `hooks-codex` says that Codex needs trust again. When
  this fails, the message names the `setup` command to run after correcting it.
- It replaces a daemon of another version, also when the refresh failed, but not
  when another `setup`, `update` or `uninstall` holds the lock: it stops that one
  and starts its own. A daemon of its own version stays. Whether one ran
  is told by the daemon's lock, so one that is starting and doesn't listen yet is
  replaced too. Hub agents keep running. Then Rex loads the new Lua plugin, and with
  it the open sidecars, ponds and Dashboards.

## When something fails

| What | Then |
| --- | --- |
| The daemon is down | Panes keep the last picture and say `reconnecting`. Hooks do nothing. Open asks are in SQLite. Hub runs go on, and their ends are read at the next start |
| The daemon has another version, as after an update | Open panes keep the last picture and name both versions. They have to be opened again |
| Rex refuses the connection | Logged, shown in the panes and explained by `doctor`. Nothing is typed |
| `config.toml` has an error | Logged with its line. The settings from before stay, or the defaults at the start, so `sidecar.auto_show` is on then, no plugin, and the Dashboard opens as a float. `doctor` and the settings screen show the error |
| A plugin crashes or can't be loaded | Its tab shows why. After a crash it is started again up to 3 times, and then when its tab is shown again |
| The Rex plugin can't start the daemon | One line in `raptorpack.log`. `doctor` says that the daemon isn't running |
| An agent's files change format | Only that agent's boxes show an error |
| An agent closes with an open ask | The asker gets a note in the thread. The request waits for its return until it expires, and fails when a Hub agent won't come back |
| The database can't be opened | Logged. The conversation and `hub` commands say why, CHAT says `Not available: run raptorpack who`, and the rest works |
| A command runs in an agent's sandbox | It can't reach the daemon, and says to run it again outside the sandbox. `doctor` says the same |
| A Hub agent isn't installed | Its run fails with exit code 127, and `hub` says so |

## Tests

`make check` runs `go vet ./...`, also with the tag `live` for `internal/rex`,
`golangci-lint run`, `go test ./...`,
`plugins/raptorpack/test.sh` and, when Node is installed, the tests of the Pi and
OpenCode files. `test.sh` builds RaptorPack for its `help`, so it needs Go, and runs
only stubs of `raptorpack`, `rex` and the agents.

- Tests never reach the real Rex, the real home folder, an agent CLI or the
  network. The task plugins' tests use stubs of `security` and `osascript`, and a
  local HTTP server for Google. The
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
- The Lua tests and the end-to-end runs need a Rex Server 1.1. `make
  check-server`, `make check-e2e` and `make check-setup` start a throwaway one
  with its own home folder, never the user's, see
  [developing.md](developing.md#make-targets).
- `make check-live` tries `internal/rex` in the real Rex, in a session that it
  creates and destroys. Its test has the build tag `live`, so nothing else runs
  it, and it is the only one that may use the real socket.
- Rows are compared with golden files in `testdata/`, refreshed with `-update`.
- Live checks against the real Rex or agents are run by the user, or with the
  user's OK. They are in each plan's "Live checks" section, never a checkbox.

## Trying it beside 1.x

The user's Rex runs the 1.x Lua from another checkout until they switch, after
the release. So until then:

- Work only in the `raptorpack` worktree, on the `raptorpack` branch.
- Run a build with its own `RAPTORPACK_HOME`, and with `sidecar.auto_show = false`,
  `pond.auto_show = false` and `resume.enabled = false` in the trial's `config.toml`
  before its daemon starts. Otherwise the daemon opens a `Crabs` strip in every tab
  with an agent, records what runs in every pane in the trial's `resume.json`, and
  opens a `Sidecar: …` pane in every tab with an agent, beside the one of 1.x, and the 1.x
  watcher closes it or takes it over. Write the file by hand: `sidecar auto-show off`
  starts the daemon first, and turning the setting off later closes nothing.
- Open the trial's pane by hand with `pane session`, labelled `raptorpack trial`, and
  not with `sidecar toggle`, which uses the label `Sidecar: …`. Close it afterwards,
  since rex-resume would save it.
- In such a trial, install hooks with `setup --only hooks-<agent>`. It can't have the
  Rex plugin, the switches, the command link or the Claude Code plugin, see "Stage 6".
- Uninstall the trial before a normal `setup`, and the other way round.
- Start the trial's agents from a shell that has the same `RAPTORPACK_HOME`, or
  their hooks look for the normal daemon.
- Start Codex there only as `codex --no-daemon`, and never approve a `raptorpack`
  command of a plain `codex`. Plain Codex runs its commands in its shared
  `codex app-server`, which has the user's normal environment, so the command starts
  a second daemon with the normal folders, and that one works on the real Rex.
- A pane opened by hand doesn't speak for the user, so held requests can't be
  answered or cancelled from the trial's pane.
- Don't delete the trial's folder before `uninstall`, since its `installed.json` is
  the list of what to undo.
- Don't edit `~/.config/rex/init.lua`, agents' settings or hooks, and don't
  reload Rex's config, without the user's OK each time.
- The `skills-<agent>` items write into the agents' real folders.
- The Tasks and Reminders plugins of a trial work on the real tasks, reminders and
  Keychain entries, which don't follow `RAPTORPACK_HOME`. Only their state files do.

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
