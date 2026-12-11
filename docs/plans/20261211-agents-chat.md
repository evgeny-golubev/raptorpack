# Agents chat, Hub partner mode and the rex-flow restructure

## Overview
- Agents in the same Rex tab (a **workspace**) talk to each other in a shared chat: Hub interactive runs, a new Hub **partner** mode and the council all use it.
- Messages that start something (a `task` or a `discussion`) are pushed: one notice line is typed into the target agent's pane when it is idle. Replies and notes are chat-style: agents read, post and wait with a `chat` command.
- Every agent pane in a tab is a member automatically, with a fixed name like `claude-1`, plus Hub interactive and partner runs.
- Hub gets `mode=partner`: a minimized float that stays until closed, comes back after a restart, and can be docked into a split and floated back.
- The Dashboard moves out of the sidecar into rex-flow as a float. It groups agents by workspace and shows each workspace's chat read-only.
- The council runs its rounds over the chat for Hub members. CLI-only members keep the file path, and every answer is mirrored both ways.
- Restructure:
  - the rex-hub extension is renamed rex-flow and holds the chat;
  - the rex-hub Claude plugin merges into the rex-flow plugin;
  - the drawing helpers move to a shared `ui/`;
  - the Artifacts tab, the Search Panel and their leftovers are deleted;
  - there is **one sidecar per tab** instead of one per agent pane, with a new Session look.

## Context
- **`rex-hub/`** (to become `rex-flow/`):
  - `init.lua` hardcodes `base = …/extensions/rex-hub/` (line 9), and `hub_stop` and `hub_toggle` work on float layers.
  - `core.lua` keeps runs in `~/.config/rex/state/hub`, or `REX_HUB_STATE_DIR` in tests (`state_dir`, line 36).
  - `run-wrapper.sh` writes `stopped` on HUP and TERM (`on_signal`, lines 80–88), including when Rex shuts down. It reports `working` for the whole run and tags its status `app=rex-hub`.
  - Tests: `test.lua` and `test-wrapper.sh`.
- **`rex-sidecar/`:**
  - `panel.lua` (3,724 lines) mixes drawing helpers with state and the main loop. It reads `claude=<block>` (about line 2457), and its HUB box reads Hub runs through `core.lua`.
  - `settings.lua:252` builds the sidecar split and its `Sidecar:` label; `owner`, `sidecar_of` and `sidecar_for` are used by `watcher.lua` and `init.lua`.
  - `tabs/dashboard.lua` (769 lines) uses many sidecar helpers: `agents`, `box`, `cells`, `clip`, `colours`, `efforts`, `level_colour`, `log_box`, `model_name`, `new_lines`, `new_state`, `paint_gradient`, `read_new`, `short_path`, `spawn`, `themes` and `width`.
  - `init.lua` has the `rex_sidecar_view` (Search Panel, line 219), `rex_sidecar_view_editor` (248), `rex_sidecar_view_patterns` (277) and `rex_sidecar_dashboard` (353) actions, and the keys `cmd+ctrl+alt+shift+o` and `cmd+ctrl+alt+shift+d` (425–426).
  - The Artifacts code is `tabs/artifacts.lua`, `mentions.lua`, `view-picker`, `view-collect.lua`, plus `R.turns` in the parsers.
- **Other watchers:** `rex-crab-pond/watcher.lua:80-95` has a local `tab_root` retry. `rex-resume/watcher.lua:402-404` already skips `Hub: ` panes in splits, and Pi resumes with its transcript path (line 148).
- **Scanner:** `tools/lua-concat-check.lua:220` has a fixed folder list.
- **Plugins:**
  - `plugins/rex-hub/` holds a `SKILL.md` and a `plugin.json`.
  - `plugins/rex-flow/` holds the skills, `scripts/council.sh` and the shell tests. Council rounds pass answer files and decide agreement from `STATUS` lines.
  - `.claude-plugin/marketplace.json` lists both plugins.
- **Rex API:**
  - `client.perform` asks another client to run one of its actions and waits at most 30 s.
  - `session.move_block`, `session.float_block` and `session.set_layer_state` move and show panes.
  - `server.status` gives the server's `instance_id`.
  - `rex do` actions are ended after 30 s.
  - Rex gives tabs and panes new ids after a server restart.

## Approach
- **Stages.** One plan in stages. Every stage ends with all suites, the shell tests and the scanner green:
  1. cleanup;
  2. `ui/` and the shared transcript reader;
  3. rename and plugin merge;
  4. Dashboard float;
  5. one sidecar per tab;
  6. chat core;
  7. partner mode;
  8. Dashboard workspaces;
  9. council over chat;
  10. docs.

  Tasks that touch the same file are ordered by `Depends on`.
- **Hub state** stays in `~/.config/rex/state/hub`, so there's no state move. Chat state lives in `~/.config/rex/state/rex-flow/`. The `app=rex-hub` status tag stays, because it's internal.
- **Chat store:**
  - The log file is the source of truth: `state/rex-flow/chat/<ws>.jsonl`. It's never rotated, and it's deleted 7 days after its workspace is gone.
  - `chat_post` takes a lock, reads the last id, appends `m<n+1>` and releases the lock, then nudges the rex-flow watcher with `client.perform`.
  - Task 9 first proves that a `rex do --all` watcher can answer `client.perform`. If it can't, the watcher polls the logs' sizes every second, and Task 9 records which it is.
- **Workspaces and members:**
  - The rex-flow watcher registers tabs and agent panes on Rex events.
  - Each tab gets a fixed id `ws-xxxx` in `state/rex-flow/workspaces.json`. After a restart, the watcher matches new window ids by session label, tab label and position, and members' folders, as rex-resume does.
  - Each member gets a fixed name `<agent>-<n>`, numbered per workspace and never reused, saved by pane. Roles are `hub` and `partner`.
- **Message:** `{id, ts, from, to (names or "all"), thread, kind task|discussion|reply|note, text, round?}`.
  - A reply's `to` defaults to the thread's other participants.
- **The `chat` command** is `~/.config/rex/extensions/rex-flow/chat`, always called by its absolute path. That path is written in the push notice, the skills and the Hub first prompt.
  - Its commands:
    - `post --to X (--task | --discuss [--thread mID] | --reply mID | --note) [--round N] [--as NAME] [text | < stdin]`;
    - `read [--thread mID] [--since mID] [--round N] [--json]`;
    - `wait --thread mID [--from NAME] [--round N] [--timeout S] [--json]`;
    - `who [--json]`.
  - The sender comes from `$REX_BLOCK`. `--as NAME` is only allowed with `--note`, for the council's mirrored CLI answers.
  - The `chat_wait` action waits at most 25 s and returns a cursor; the command loops until its own timeout.
- **Push:**
  - The watcher queues `task` and `discussion` messages per target pane and sends one at a time.
  - It re-checks the queue on pane events and every 2 s.
  - A message is pushed only when the pane is idle by Rex's `program_status`, or by the adapter's new `idle(sess)`. When the answer is unknown it isn't pushed, and the chat shows it as waiting.
  - It's never pushed while the pane is blocked, has an error, or is the focused pane.
  - Delivery is at-least-once: the notice carries the message id, and the ack in `<ws>.acks.json` is written after typing. A crash between the two can repeat a notice, but never loses one.
  - The watcher writes a heartbeat to `state/rex-flow/watcher.json` every 5 s. The UIs show `delivery paused` when it's over 15 s old.
- **Partner:**
  - `hub_run mode=partner` opens a minimized float with no time limit. Runs are tracked by their child block id. A docked run keeps `status=running` with `layer_state=docked`, and `hub_stop` and `hub_toggle` handle docked panes.
  - The watcher saves each partner's conversation id and transcript as they appear, through the adapter's new `resume_argv(sess)`. It also saves the server's `instance_id`.
  - `hub_stop`, and a pane closed while the server keeps running, mark the run `user_closed`. On a new server instance, partners that weren't closed by the user are restored, minimized or docked as before, keeping their run id and chat name.
  - `hub_dock` and `hub_float` move a partner between float and split.
  - Interactive and partner runs join the chat. `hub_run` returns `chat_name`. Their task is posted as a `task` unless `announce=false`, which the council uses.
- **One sidecar per tab:**
  - It opens on the right, full height, labelled `Sidecar: <tab>`. The panel takes `window=<id>`.
  - The selected agent follows the focused agent pane. Clicking a member pins it, and `Esc` unpins.
  - Changes follows the selected agent's folder. Only the selected agent is fully parsed.
- **Compatibility:**
  - `init.lua` uses `require("extensions.rex-flow")`. `rex-hub/init.lua` stays as a shim that loads rex-flow and warns once, for one release.
  - The `hub_*` action names stay, and the `rex_sidecar_dashboard` action keeps its name for users' key bindings.
  - The sidecar works without rex-flow, with no CHAT or HUB box.
- **Council:**
  - `start` launches Hub members with `announce=false`, then posts the question once as a `discussion` with `round=1`.
  - `wait` loops `chat read` and `hub_status` in slices of at most 5 s, under the round's shared deadline, so blocked agents are reported at once.
  - Every Hub reply is also written to `<dir>/<agent>-rN.md`, so `STATUS` lines and CLI members keep working.
  - Every CLI answer, final round included, is posted once as a note `--as <agent>-cli`.
  - A council with no Hub member runs exactly as today, without the chat.
- **Out of scope:**
  - posting or starting runs from the Dashboard;
  - MCP chat tools;
  - the crab pond adopting `ui/`;
  - rex-resume using the adapters' new `resume_argv`;
  - new README screenshots.

  The CHANGELOG is written at release time.

## Testing
- Lua suites: `rex --autostart=false do $PWD/<x>/test.lua` for x in `agents`, `ui` (from Task 2), `rex-sidecar`, `rex-crab-pond`, `rex-resume`, and `rex-hub`, which becomes `rex-flow` in Task 4.
- Shell: `sh rex-flow/test-wrapper.sh` (`rex-hub/` before Task 4), `sh rex-flow/test-chat.sh` (from Task 13), `sh plugins/rex-flow/test.sh` and `sh plugins/rex-flow/test-council.sh`.
- Scanner: `rex --autostart=false do $PWD/tools/lua-concat-check.lua` must print nothing.
- Tests never touch a live Rex session. They use:
  - a fake `rex` table, like the Hub action tests in `rex-hub/test.lua`;
  - temporary state folders (`REX_HUB_STATE_DIR` and a new `REX_FLOW_STATE_DIR`);
  - fake agent and `chat` scripts.
- Background runs have time limits, and temp files are removed.

## Tasks

### Task 1: Remove the Artifacts tab and the Search Panel

**Files:**
- Delete: `rex-sidecar/tabs/artifacts.lua`
- Delete: `rex-sidecar/view-picker`
- Delete: `rex-sidecar/view-collect.lua`
- Modify: `rex-sidecar/init.lua`
- Modify: `rex-sidecar/panel.lua`
- Modify: `rex-sidecar/settings.lua`
- Modify: `rex-sidecar/test.lua`

**Depends on:** none

- [x] delete the three files, and remove the `rex_sidecar_view`, `rex_sidecar_view_editor` and `rex_sidecar_view_patterns` actions, the `cmd+ctrl+alt+shift+o` binding and their palette entries from `init.lua`
- [x] remove the Artifacts tab, its badge and refresh from `panel.lua`, and the editor and link-pattern settings from `settings.lua`. A saved `tabs` list naming Artifacts loads without it.
- [x] remove their tests, and add one that no action, tab or setting for Artifacts or the Search Panel is left
- [x] run tests - must pass

### Task 2: Remove the mention collector

**Files:**
- Delete: `rex-sidecar/mentions.lua`
- Modify: `rex-sidecar/panel.lua`
- Modify: `rex-sidecar/parsers/claude.lua`
- Modify: `rex-sidecar/parsers/codex.lua`
- Modify: `rex-sidecar/parsers/agy.lua`
- Modify: `rex-sidecar/parsers/pi.lua`
- Modify: `rex-sidecar/parsers/opencode.lua`
- Modify: `rex-sidecar/parsers/cursor.lua`
- Modify: `rex-sidecar/test.lua`

**Depends on:** Task 1

- [x] delete `mentions.lua`, and remove the mention and `R.turns` collection that only Artifacts used from `panel.lua` and the parsers
- [x] remove the mention tests, and check that the parsers' other tests still pass unchanged
- [x] run tests - must pass

### Task 3: Extract ui/ and the shared transcript reader

**Files:**
- Create: `ui/init.lua`
- Create: `ui/test.lua`
- Create: `rex-sidecar/transcript.lua`
- Modify: `rex-sidecar/panel.lua`
- Modify: `rex-sidecar/tabs/dashboard.lua`
- Modify: `rex-sidecar/tabs/changes.lua`
- Modify: `rex-sidecar/test.lua`
- Modify: `tools/lua-concat-check.lua`

**Depends on:** Task 2

- [x] move the pure drawing helpers to `ui/init.lua`, with no Rex calls: `box`, `cells`, `clip`, `width`, `colours`, `themes`, `level_colour`, `paint_gradient`, bars, the tab bar, `model_name`, `short_path` and `efforts`
- [x] move `new_state`, `read_new`, `new_lines` and `log_box` to `rex-sidecar/transcript.lua`, so code outside the panel can read transcripts with the parsers
- [x] load both from `panel.lua` and the tabs through `dofile` relative to the file, keeping the names the tabs use. Add `ui` to the scanner's folder list.
- [x] move the helpers' tests to `ui/test.lua`, and add a test that `transcript.lua` loads and reads a Claude fixture without the panel
- [x] run tests (all suites, including `ui`) - must pass

### Task 4: Rename the rex-hub extension to rex-flow

**Files:**
- Create: `rex-flow/` (`git mv rex-hub rex-flow`: `init.lua`, `core.lua`, `run-wrapper.sh`, `test.lua`, `test-wrapper.sh`, `README.md`)
- Create: `rex-hub/init.lua` (shim replacing the moved file)
- Modify: `rex-flow/init.lua`
- Modify: `rex-flow/test.lua`
- Modify: `rex-flow/test-wrapper.sh`
- Modify: `rex-sidecar/panel.lua`
- Modify: `tools/lua-concat-check.lua`

**Depends on:** Task 3

- [x] `git mv rex-hub rex-flow`, add `rex-hub/init.lua` as a shim that loads `extensions.rex-flow` and warns once in the Rex log, and change `base` in `rex-flow/init.lua` to `…/extensions/rex-flow/`
- [x] point the sidecar's HUB box at `rex-flow/core.lua`, and the scanner at `rex-flow`, keeping `rex-hub` in its list while the shim exists. Hub state, `REX_HUB_STATE_DIR`, the action names and the `app=rex-hub` tag stay.
- [x] write tests: the shim loads rex-flow and warns once; the wrapper path resolves under `rex-flow/`; `hub_status` lists runs from `state/hub`
- [x] run tests - must pass

### Task 5: Merge the rex-hub plugin into the rex-flow plugin

**Files:**
- Create: `plugins/rex-flow/skills/rex-hub/SKILL.md` (from `plugins/rex-hub/skills/rex-hub/SKILL.md`)
- Delete: `plugins/rex-hub/` (`README.md`, `.claude-plugin/plugin.json`, the skill)
- Modify: `plugins/rex-flow/.claude-plugin/plugin.json`
- Modify: `.claude-plugin/marketplace.json`
- Modify: `plugins/rex-flow/README.md`
- Modify: `README.md`
- Modify: `plugins/rex-flow/test.sh`

**Depends on:** Task 4

- [x] move the skill, and change its `extensions.rex-hub` text to `extensions.rex-flow`
- [x] remove `plugins/rex-hub` from the marketplace, and bump the rex-flow plugin's minor version
- [x] update the live links to `plugins/rex-hub` in `README.md` (lines 125, 229 and 419) and `plugins/rex-flow/README.md`
- [x] add a test to `plugins/rex-flow/test.sh`: `skills/rex-hub/SKILL.md` exists, and nothing in `.claude-plugin/`, `plugins/` (except `test.sh`) or the two READMEs refers to `plugins/rex-hub`
- [x] run tests - must pass

### Task 6: The rex-flow Dashboard float

**Files:**
- Create: `rex-flow/dashboard.lua` (from `rex-sidecar/tabs/dashboard.lua`)
- Create: `rex-flow/dashboard-view.lua`
- Modify: `rex-flow/test.lua`

**Depends on:** Task 4

- [ ] build `rex-flow/dashboard.lua` from the sidecar's Dashboard, on `ui/`, `agents/`, `rex-sidecar/transcript.lua` and the parsers, with no panel state
- [ ] add `rex-flow/dashboard-view.lua`, a `rex do` script with its own key and draw loop that shows the Dashboard full size in a float
- [ ] move the Dashboard tests to `rex-flow/test.lua`, and add one for the float script's draw with a fake `rex`
- [ ] run tests - must pass

### Task 7: Remove the Dashboard from the sidecar

**Files:**
- Delete: `rex-sidecar/tabs/dashboard.lua`
- Modify: `rex-sidecar/init.lua`
- Modify: `rex-sidecar/panel.lua`
- Modify: `rex-sidecar/settings.lua`
- Modify: `rex-sidecar/test.lua`
- Modify: `rex-flow/init.lua`
- Modify: `rex-flow/test.lua`

**Depends on:** Task 6

- [ ] remove the sidecar's Dashboard tab, its badge, the `only=Dashboard` mode, and its action and key. A saved `tabs` list naming Dashboard loads without it.
- [ ] register `rex_sidecar_dashboard` (same name, for users' bindings) and `cmd+ctrl+alt+shift+d` in `rex-flow/init.lua`, opening the float from Task 6, with a `workspace` argument used from Task 21
- [ ] write tests: the sidecar has no Dashboard tab or action, an old settings file still loads, and the rex-flow action opens the float
- [ ] run tests - must pass

### Task 8: One sidecar per tab

**Files:**
- Modify: `rex-sidecar/watcher.lua`
- Modify: `rex-sidecar/settings.lua`
- Modify: `rex-sidecar/init.lua`
- Modify: `rex-sidecar/panel.lua`
- Modify: `rex-sidecar/test.lua`

**Depends on:** Task 7

- [ ] open one sidecar per tab when its first agent pane appears: on the right, full height, labelled `Sidecar: <tab>`, using a copy of the crab pond's `tab_root` retry. Floats don't open one. Close it when the last agent pane goes.
- [ ] change `settings.split`, `owner`, `sidecar_of` and `sidecar_for` to work per tab. Pass the panel `window=<id>`.
- [ ] have the panel pick the tab's first agent pane for now (selection comes in Task 9). Never open a second sidecar for a tab, including after a watcher restart.
- [ ] write tests: two agents give one sidecar; it closes after the last; a float doesn't open one; no doubling after a restart; the panel accepts `window=`
- [ ] run tests - must pass

### Task 9: Sidecar members and the selected agent

**Files:**
- Modify: `rex-sidecar/panel.lua`
- Modify: `rex-sidecar/tabs/changes.lua`
- Modify: `rex-sidecar/test.lua`

**Depends on:** Task 8

- [ ] build the tab's member list each refresh from its agent panes and floats, using the adapters' light state: agent, model, working or idle, title and context
- [ ] select the focused agent pane. Focus on a non-agent pane keeps the last one; clicking a member pins it, and `Esc` unpins.
- [ ] fully parse only the selected agent, and point Changes at its folder and repo
- [ ] write tests: selection follows focus, non-agent focus keeps it, pin and unpin, Changes follows the selection, others aren't fully parsed
- [ ] run tests - must pass

### Task 10: The new Session look

**Files:**
- Modify: `rex-sidecar/panel.lua`
- Modify: `rex-sidecar/test.lua`

**Depends on:** Task 9

- [ ] draw the header: the clock, the tab name, and counts (`1 needs you · 2 working`)
- [ ] draw MEMBERS: one row per member with a colour dot, the agent's name, model, `⇄` for Hub runs, state, title and context, with `▸` on the selected one. Fixed chat names and the `∞` and `⧉` symbols come in Task 23.
- [ ] keep the selected agent's main box and GATE, AGENTS, PROCESSES, OPEN, PLAN, HUB, last turn and LOG below MEMBERS, with an empty slot for CHAT
- [ ] write tests: the layout at 80 and 120 columns, 1 and 4 members, and without rex-flow (no HUB)
- [ ] run tests - must pass

### Task 11: Watcher and the client.perform check

**Files:**
- Create: `rex-flow/watcher.lua`
- Modify: `rex-flow/init.lua`
- Modify: `rex-flow/test.lua`

**Depends on:** Task 7

- [ ] add `rex-flow/watcher.lua`, started on config load by `rex do --all` like the other watchers. It labels its client `rex-flow`, offers a `chat.nudge` action, and writes a heartbeat to `state/rex-flow/watcher.json` every 5 s.
- [ ] check locally, with a throwaway script, whether a `rex do` action can find that client and call `chat.nudge` through `client.perform`. If it can't, poll the chat logs' sizes every second instead. Keep only the working path, and report it as a `[decision]`.
- [ ] write tests with a fake `rex`: one wake-up per change, and the heartbeat is written
- [ ] run tests - must pass

### Task 12: Workspaces and member registration

**Files:**
- Create: `rex-flow/workspaces.lua`
- Modify: `rex-flow/watcher.lua`
- Modify: `rex-flow/test.lua`

**Depends on:** Task 11

- [ ] in `workspaces.lua`:
  - give each tab a fixed `ws-xxxx` id in `state/rex-flow/workspaces.json`, written through a unique temp name and a rename;
  - after a restart, match new window ids by session label, tab label and position, and members' folders
- [ ] give each agent pane, Hub interactive run and partner a fixed `<agent>-<n>` name, numbered per workspace and never reused, saved by pane with its role
- [ ] register them from the watcher on `session_created`, `block_created`, `block_closed` and `terminal.process_changed`. The watcher is the only writer.
- [ ] write tests: matching after new ids, two tabs with the same label, a gone tab, numbering after a close, registration on events, and a corrupt file reading as empty
- [ ] run tests - must pass

### Task 13: The chat log, actions and command

**Files:**
- Create: `rex-flow/chat.lua`
- Create: `rex-flow/chat` (sh)
- Create: `rex-flow/test-chat.sh`
- Modify: `rex-flow/init.lua`
- Modify: `rex-flow/test.lua`

**Depends on:** Task 12

- [ ] in `chat.lua`:
  - append under a lock (fail after 5 s), with the next id read from the log's last line;
  - read with a cursor and filters for thread, round and recipient;
  - default a reply's `to` to the thread's other participants;
  - skip and log a bad line;
  - delete logs of workspaces gone for 7 days
- [ ] register the `chat_post`, `chat_read`, `chat_wait` (at most 25 s, returning a cursor) and `chat_who` actions. `chat_post` nudges the watcher.
- [ ] add the `rex-flow/chat` command:
  - `post`, `read`, `wait` (looping slices up to `--timeout`) and `who`, with `--json`, and `--as` only with `--note`;
  - the sender comes from `$REX_BLOCK`;
  - long text goes through a temp file that is removed afterwards;
  - errors print a `chat:` line and exit non-zero.
- [ ] write tests:
  - `rex-flow/test.lua`: ids, cursors, filters, reply routing, lock contention, bad lines and pruning;
  - `test-chat.sh` with a fake `rex`: stdin, missing `$REX_BLOCK`, an unknown recipient, empty text, `--as` refused without `--note`, `wait` across slices
- [ ] run tests - must pass

### Task 14: Adapter idle and resume signals

**Files:**
- Modify: `agents/claude.lua`
- Modify: `agents/codex.lua`
- Modify: `agents/agy.lua`
- Modify: `agents/pi.lua`
- Modify: `agents/opencode.lua`
- Modify: `agents/cursor.lua`
- Modify: `agents/test.lua`

**Depends on:** none

- [x] add `M.idle(sess)` to each adapter: `true` when the last turn has ended, `false` while a turn runs, `nil` when unknown. Build it from what each transcript already gives (final message, turn end, tool calls in flight).
- [x] add `M.resume_argv(sess)`: `claude --resume <id>`, `codex resume <id>`, `agy --conversation <id>`, `pi --session <transcript>`, `opencode --session <id>`, `cursor-agent --resume <id>`. It returns nil when there's no id.
- [x] write tests per adapter with fixtures: idle, busy and unknown, and the resume argv
- [x] run tests - must pass

### Task 15: Push delivery

**Files:**
- Create: `rex-flow/push.lua`
- Modify: `rex-flow/watcher.lua`
- Modify: `rex-flow/test.lua`

**Depends on:** Task 13, Task 14

- [ ] queue each `task` and `discussion` message per recipient pane, and send them one at a time per pane. Re-check on pane events and every 2 s.
- [ ] push only when `program_status` or the adapter's `idle` says idle; when unknown, wait and show it as waiting. Never push while blocked, with an error, or into the focused pane.
- [ ] type one line: `[chat m42 · from claude-1 · you are codex-2] <subject> (<kind>). Read: ~/.config/rex/extensions/rex-flow/chat read --thread m42 · reply: …/chat post --reply m42`
- [ ] write the ack after typing (at-least-once). After a restart, push only messages without an ack.
- [ ] write tests: idle, busy, unknown, blocked and focused; order per pane; ack and replay; replies and notes never pushed
- [ ] run tests - must pass

### Task 16: Hub runs tracked by pane, docked state and real status

**Files:**
- Modify: `rex-flow/init.lua`
- Modify: `rex-flow/core.lua`
- Modify: `rex-flow/run-wrapper.sh`
- Modify: `rex-flow/test.lua`
- Modify: `rex-flow/test-wrapper.sh`

**Depends on:** Task 15

- [ ] track a run by its child block id. A run whose pane is in a split keeps `status=running`, with `layer_state=docked`.
- [ ] make `hub_stop` close a docked pane with `block.close`, and make `hub_toggle` focus a docked pane instead of changing a layer. `hub_stop`, and a pane closed while the server runs, mark the run `user_closed`.
- [ ] stop `run-wrapper.sh` from reporting `working` for an interactive run's whole life; its state comes from the adapter
- [ ] write tests: docked stays running; `hub_stop` and `hub_toggle` on docked; `user_closed`; the wrapper status for interactive runs
- [ ] run tests - must pass

### Task 17: Partner mode and chat membership

**Files:**
- Modify: `rex-flow/init.lua`
- Modify: `rex-flow/core.lua`
- Modify: `rex-flow/test.lua`

**Depends on:** Task 16

- [ ] add `hub_run mode=partner`: a minimized float with no time limit. Its record also keeps the agent, model, folder, chat name, workspace id and the server's `instance_id`.
- [ ] interactive and partner runs register as members, and `hub_run` returns `chat_name`. Post the task as a `task` from the opener unless `announce=false`, and add the chat how-to, with the command's absolute path, to the first prompt.
- [ ] write tests: the partner record, `chat_name`, the task post and `announce=false`, oneshot not joining
- [ ] run tests - must pass

### Task 18: Dock and float

**Files:**
- Modify: `rex-flow/init.lua`
- Modify: `rex-flow/test.lua`

**Depends on:** Task 17

- [ ] add `hub_dock id= [side=right] [ratio=40]`: `set_layer_state` to normal, then `session.move_block` beside the opener's pane
- [ ] add `hub_float id=`: `session.float_block`, back to minimized. Add palette entries for both.
- [ ] write tests with a fake `rex`: the calls, the statuses, and an error when the opener's pane is gone (dock beside the tab's first pane instead)
- [ ] run tests - must pass

### Task 19: Restore partners after a restart

**Files:**
- Create: `rex-flow/restore.lua`
- Modify: `rex-flow/watcher.lua`
- Modify: `rex-flow/test.lua`

**Depends on:** Task 18

- [ ] while partners run, save their conversation id and transcript through the adapter's `resume_argv` onto the run record
- [ ] on watcher start, once the workspaces are matched, restore partners from an older server instance that aren't `user_closed`, even when the wrapper wrote `stopped` on shutdown. Reopen them minimized or docked as before, with `resume_argv`, or fresh with their task when it's nil, keeping the run id and chat name.
- [ ] log failures to `rex-flow.log`, and mark the run `failed` with the reason
- [ ] write tests: a shutdown with an old `stopped` marker is restored; a user close isn't; docked restore; no conversation id; a failure
- [ ] run tests - must pass

### Task 20: rex-resume leaves partners to rex-flow

**Files:**
- Modify: `rex-resume/test.lua`

**Depends on:** none

- [x] add a test that a docked `Hub: ` pane in a split isn't saved or restored by rex-resume. Change `rex-resume/watcher.lua` only if the test fails.
- [x] run tests - must pass

### Task 21: Dashboard workspaces

**Files:**
- Modify: `rex-flow/dashboard.lua`
- Modify: `rex-flow/dashboard-view.lua`
- Modify: `rex-flow/init.lua`
- Modify: `rex-flow/test.lua`

**Depends on:** Task 19

- [ ] group agents by workspace, and list workspaces by session on the left, needs-you first, with counts at the top
- [ ] show the selected workspace's member boxes, using today's boxes in agent colours
- [ ] keys: `↑↓` workspace, `Tab` members or chat, `Enter` go to agent, `a` scope, `q` close. The action's `workspace` argument selects that workspace.
- [ ] write tests: grouping and order, scope, selection by workspace id, going to an agent
- [ ] run tests - must pass

### Task 22: Dashboard chat view

**Files:**
- Modify: `rex-flow/dashboard.lua`
- Modify: `rex-flow/dashboard-view.lua`
- Modify: `rex-flow/test.lua`

**Depends on:** Task 21

- [ ] show the selected workspace's chat read-only, threaded and scrolling, with the small Last activity box under it, and remove the selected agent's LOG
- [ ] read the chat log incrementally, and show `delivery paused` when the heartbeat is stale
- [ ] write tests: threading, scrolling, refresh after a new message, `delivery paused`, no posting keys
- [ ] run tests - must pass

### Task 23: CHAT, names and Hub roles in the sidecar Session

**Files:**
- Modify: `rex-sidecar/panel.lua`
- Modify: `rex-sidecar/test.lua`

**Depends on:** Task 10, Task 21

- [ ] fill the CHAT slot from the workspace's chat log, read incrementally:
  - show the latest messages, with replies under their thread;
  - show `delivery paused` from the heartbeat;
  - `Enter` or a click opens `rex_sidecar_dashboard workspace=<ws>`
- [ ] in MEMBERS and the header, use the fixed chat names and the workspace from `workspaces.json`, and the role symbols `∞` partner, `⇄` interactive and `⧉` docked
- [ ] add Dock and Float to partner and interactive rows in HUB
- [ ] write tests: CHAT rows and threading, `delivery paused`, names and symbols, no CHAT or HUB without rex-flow, the Dock and Float actions
- [ ] run tests - must pass

### Task 24: Council over chat

**Files:**
- Modify: `plugins/rex-flow/scripts/council.sh`
- Modify: `plugins/rex-flow/test-council.sh`

**Depends on:** Task 17

- [ ] `start`:
  - launches Hub members with `announce=false` and saves each run's `chat_name`;
  - posts the question once as a `discussion` with `round=1`;
  - saves the thread id
- [ ] `wait <dir> N`:
  - loops `chat read --thread --round N --json` and `hub_status` in slices of at most 5 s, under the round's shared deadline, with today's exit codes, including 5 for blocked;
  - writes each Hub reply to `<dir>/<agent>-rN.md`
- [ ] `send <dir> N`:
  - posts round N as a `discussion` to the remaining Hub members;
  - CLI members keep their file prompts;
  - every CLI answer, including the final round, is posted once as a note `--as <agent>-cli`.
- [ ] add `conclude <dir>`: post `conclusion.md` as the thread's last note. With no Hub member, the whole council runs as today, without the chat.
- [ ] write tests with fake `chat` and `rex`:
  - Hub-only, mixed and CLI-only councils;
  - `STATUS` taken from mirrored files;
  - blocked during a wait;
  - the shared deadline;
  - mirroring CLI answers once
- [ ] run tests - must pass

### Task 25: Council and chat skills

**Files:**
- Modify: `plugins/rex-flow/skills/council/SKILL.md`
- Modify: `plugins/rex-flow/skills/council/prompts/round-1.md`
- Modify: `plugins/rex-flow/skills/council/prompts/round.md`
- Create: `plugins/rex-flow/skills/rex-chat/SKILL.md`
- Modify: `plugins/rex-flow/skills/rex-hub/SKILL.md`
- Modify: `plugins/rex-flow/test.sh`

**Depends on:** Task 24, Task 5

- [ ] council skill and prompts:
  - the chair and Hub members answer with `…/chat post --reply <thread> --round N < answer.md`, by the command's absolute path;
  - the conclusion step runs `council.sh conclude`;
  - the steps and exit codes stay
- [ ] add the `rex-chat` skill. It covers `who`, `post`, `read` and `wait`, the pushed `[chat …]` line, and when to post a task or a discussion versus a reply.
- [ ] add `mode=partner`, `announce`, `chat_name`, `hub_dock` and `hub_float` to the rex-hub skill
- [ ] extend `plugins/rex-flow/test.sh` to check that the commands and actions the skills name exist
- [ ] run tests - must pass

### Task 26: Verify acceptance criteria

**Depends on:** Task 1–25

- [ ] check each Overview point against the code, with a fake `rex` where a live check isn't possible
- [ ] run every Lua suite, every shell test and the scanner

### Task 27: Update documentation

**Files:**
- Modify: `README.md`
- Modify: `rex-flow/README.md`
- Modify: `rex-sidecar/README.md`
- Modify: `rex-resume/README.md`
- Modify: `plugins/rex-flow/README.md`
- Delete: `docs/search-panel.png`

**Depends on:** Task 26

- [ ] root README:
  - the new layout (rex-flow with Hub, chat and the Dashboard; one sidecar per tab; `ui/`);
  - the `init.lua` migration (`extensions.rex-hub` becomes `extensions.rex-flow`, and the shim lasts one release);
  - the merged plugin
- [ ] `rex-flow/README.md`: workspaces, names, push rules, the `chat` command, partner mode, dock and float, restore, the Dashboard float
- [ ] `rex-sidecar/README.md`:
  - one sidecar per tab;
  - the Session look;
  - selection and pinning;
  - Artifacts, the Search Panel and the Dashboard tab removed
- [ ] `plugins/rex-flow/README.md`: the rex-hub and rex-chat skills, and the council over chat. `rex-resume/README.md`: partners are restored by rex-flow.
- [ ] delete `docs/search-panel.png` and its references. Check that no file outside `CHANGELOG.md` and `docs/plans/` still refers to Artifacts, the Search Panel or `plugins/rex-hub`, except the shim.
- [ ] run all suites, the shell tests and the scanner - must pass

## Post-completion
- New README screenshots for the sidecar (`docs/rex-sidecar.png`) and the Dashboard (`docs/rex-dashboard.png`), made by hand with made-up data.
- `rex config reload`, then restart the watchers to try it live.
