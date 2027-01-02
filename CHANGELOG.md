# Changelog

Releases are tagged `vX.Y.Z` on GitHub. The skills keep their own versions,
in each plugin's `plugin.json`.

## v2.9.1 — 2027-01-02

The sidecar and the Dashboard work on Rex Server 1.1.0-preview.5 again.

### What to do

Update Rex first: 2.9.1 needs **Rex Server 1.1.0-preview.5** or later. `rex server status`
shows yours. On preview.4, stay on 2.9.0. Then update RaptorPack.

### Fixes

- **The sidecar and the Dashboard didn't open on Rex Server 1.1.0-preview.5.** Their panes said
  "the block waits for creator dev.raptorpack". That Rex takes a block's keys in a new
  form only, and RaptorPack now uses it. Your own `rex.bind` and `rex.unbind` lines for the keys
  still work.
- **Writing a message from the Dashboard, adding a task and answering a request** work on
  preview.5 too. Rex had renamed an option of its text field.
- **Every tab gets its sidecar after an update.** The daemon gave up when it was faster than
  Rex at loading the new panels.
- **Setup and `doctor` tell you when Rex is too old,** instead of installing panels that
  can't open.

## v2.9.0 — 2027-01-01

Answer Claude's questions from the sidecar and the Dashboard, let Autopilot answer them
when you're away, and see how each handed-off task ended.

### What to do

1. **Make a copy first if you may want to go back.** 2.9 changes the database, and 2.8
   then says "a newer RaptorPack wrote this database": its chats and Hub stop working.
   2.8 also refuses settings with an `[autopilot]` table. The update itself keeps your
   chats and settings.

   ```sh
   cd ~/.local/state/raptorpack && sqlite3 raptorpack.db ".backup raptorpack-2.8.db"
   cp ~/.config/raptorpack/config.toml ~/.config/raptorpack/config-2.8.toml   # if you have one
   ```

   [How to go back](docs/raptorpack/developing.md#going-back-from-29-to-28)
2. Run `raptorpack setup`. It installs a new hook for Claude's questions.
3. Start your open Claude sessions again. One that runs may not have the new hook yet.

### What changed

- **On the Dashboard, `Enter` or a second click on a card that asks now opens the
  question.** It went to the agent's pane before. `o` does that now.

### What's new

- **Answer Claude's questions in a float.** Click the question in OPEN, or press `Enter` on
  it or on the agent's card. You can pick, tick several or type your own answer. Claude's
  own dialog stays open, and the first answer wins. `Esc` leaves the question for later. The
  sidecar keeps its selected agent when the float closes.
  [How it works →](README.md#questions-and-autopilot)
- **Autopilot.** It answers Claude's question with the option that Claude recommends when you
  don't answer in 10 seconds. It's off until you switch it on, with `A` for one agent or
  `autopilot.all` for all. **It takes a recommended merge, push or delete too.** Without a
  recommended option it tells Claude to decide by itself. Permission prompts and plans
  always wait for you. [How it works →](README.md#autopilot)
- **Agents report their stage and result.** RaptorPack asks oneshots, interactive runs and
  routines for them. You see them in the panels, `raptorpack hub status` and
  `raptorpack routine show`. A run that stopped halfway now says `ended without a result`.
  `--report=false` leaves the lines out of a `raptorpack hub run`.
  [How it works →](README.md#hub)

### Fixed

- A quick `Enter` right after `↑` or `↓` in the sidecar could go to the agent that was selected
  before.
- When Claude went on with a conversation in the background, the panels stopped at that
  moment, with a turn that never ended, and messages no longer reached it.

The ideas come from [agterm-hub](https://github.com/umputun/agterm-hub) (MIT). No code was
copied. 2.9 needs Rex Server 1.1 or later, as 2.8.0 does.

## v2.8.2 — 2026-12-30

- **An agent that another one runs in Hub is no longer in two boxes.** While an
  interactive run goes on, it's only in MEMBERS, marked `↗`. `Enter` there shows or
  minimizes its float, and `x`, pressed twice, stops it. AGENTS keeps subagents,
  oneshots and interactive runs that have ended.

It needs Rex Server 1.1 or later, as 2.8.0 does.

## v2.8.1 — 2026-12-27

- **Fixed: an Antigravity CLI from Homebrew wasn't recognised.** Homebrew's `agy`
  runs as `antigravity`, so RaptorPack didn't show it as an agent, gave it no chat
  messages and didn't bring its conversation back after a restart
  ([#17](https://github.com/evgeny-golubev/raptorpack/issues/17)). Thanks to
  Nick Thompson for the report.

It needs Rex Server 1.1 or later, as 2.8.0 does.

## v2.8.0 — 2026-12-27

Cursor's CLI is now Grok, and RaptorPack works with `grok` instead of `cursor-agent`.

> [!IMPORTANT]
> **RaptorPack 2.8 needs Rex Server 1.1 or later,** which isn't in a stable Rex
> yet. Rex for Mac 1.0.2 has Rex Server 1.0.1. **On the stable Rex, use RaptorPack
> 2.0.0.** [How to install it](README.md#on-the-stable-rex-raptorpack-200). For 2.8, choose
> the Snapshot channel in Rex's settings.
>
> **RaptorPack no longer recognises or starts `cursor-agent`.** Stay on 2.7 if you
> still use it.

### What to do

1. Run `raptorpack setup`. It installs the hooks for Grok, and takes out the skills
   that it once put into `~/.cursor/skills`.
2. Restart each Grok that runs. Grok runs hooks only in folders that you trust.

Saved routines, Hub partners and plugin options that say `cursor` start `grok` from
now on, and `raptorpack hub run cursor` does too.

### What's new

- **Grok's sessions show in full:** effort, context %, the exact length of a
  turn, and each subagent's name while it still runs. [How it works →](agents/README.md#grok)
- **Two Groks in one folder are never mixed up.** Each pane's session comes from Grok's
  own list, and isn't guessed from the folder.
- **Questions reach a busy Grok.** Hooks hand it a request from another agent between
  two tool calls or at the end of its turn. An idle Grok still gets a typed line.
- **`--readonly` is now Grok's read-only sandbox,** for `raptorpack hub run` and
  the plugin's reviews. Temporary folders stay writable.

## v2.7.0 — 2026-12-27

The sidecar gets a Prompts tab for the texts you give your agents again and again.

> [!IMPORTANT]
> **RaptorPack 2.7 needs Rex Server 1.1 or later,** which isn't in a stable Rex
> yet. Rex for Mac 1.0.2 has Rex Server 1.0.1. **On the stable Rex, use RaptorPack
> 2.0.0.** [How to install it](README.md#on-the-stable-rex-raptorpack-200). For 2.7, choose
> the Snapshot channel in Rex's settings.
>
> **Coming from 2.5 or older?** Read [2.6.0's notes](#v260--2026-12-27) first: the
> database changes, so make a copy if you may want to go back.

### What's new

- **A Prompts tab in the sidecar.** Search your prompts, put one into the selected
  agent's input or send it, copy, add, edit and delete. Turn it on with
  `raptorpack settings set plugins.prompts on`. [How it works →](README.md#prompts)
- **Prompts are kept in SQLite or in Apple Notes,** in the folder "Prompts". The
  setting is `prompts.storage`.
- **`raptorpack prompts`** lists, adds, edits, copies and deletes them from a shell, for
  you and your agents.
- **RaptorPack has a website:** <https://evgeny-golubev.github.io/raptorpack/>

### Good to know

- Before you go back to 2.6, remove the `[prompts]` table from
  `~/.config/raptorpack/config.toml`, if it has one: 2.6 refuses settings it doesn't
  know. Your prompts stay.
- `raptorpack setup` no longer has the item `switch-from-3`, and no longer copies or
  takes over anything from RaptorPack 3, which was never released. If you had used it,
  its line in `init.lua` stays off, and `raptorpack uninstall --purge` still keeps
  RaptorPack 3's files and lists them.

## v2.6.0 — 2026-12-27

The Agent Dashboard now looks and works like the sidecar, and agents can do saved
tasks on a schedule.

> [!IMPORTANT]
> **RaptorPack 2.6 needs Rex Server 1.1 or later,** which isn't in a stable Rex
> yet. Rex for Mac 1.0.2 has Rex Server 1.0.1. **On the stable Rex, use RaptorPack
> 2.0.0.** [How to install it](README.md#on-the-stable-rex-raptorpack-200). For 2.6, choose
> the Snapshot channel in Rex's settings.
>
> **Still on rex-extensions 1.x?** `main` is RaptorPack now. A `git pull` in
> `~/.config/rex/extensions` removes the 1.x extensions, and your
> `require("extensions.rex-…")` lines then fail. [Move to
> RaptorPack](README.md#coming-from-rex-extensions-1x), or stay on 1.x with its branch:
>
> ```sh
> git -C ~/.config/rex/extensions fetch
> git -C ~/.config/rex/extensions checkout v1
> ```
>
> **You can't simply go back to 2.5.** 2.6 changes the database, and then 2.5 can't
> open it: its chats and Hub stop working. The update itself keeps your chats and
> settings. If you may want to go back, make a copy before you update:
>
> ```sh
> cd ~/.local/state/raptorpack && sqlite3 raptorpack.db ".backup raptorpack-2.5.db"
> ```
>
> [How to go back](docs/raptorpack/developing.md#going-back-from-26-to-25)

### What changed

- **On the Dashboard, `Tab` now switches pages.** It moved the keys to CHAT before.
  Now press `]` until CHAT has them.
- **The Dashboard looks like the sidecar.** It has the same boxes, marks and header.
  `[` and `]` go from box to box, `z` folds one, and `,` opens the settings. In CHAT
  you can select a message and open up to 4,000 characters of it.
  [The keys →](README.md#agent-dashboard)
- **The sidecar shows `✓ done` and `✕ failed`.** They were `idle` and `?` there before.

### What's new

- **Routines.** A routine is a saved prompt for a project folder. It starts an agent
  on a schedule or when you run it, and you read the answers in CHAT and on the
  Dashboard's new Routines page. With one selected, `e` edits it and `x` deletes it, in the
  sidecar too. Add one with **RaptorPack: Add Routine…**, `+` in a
  panel, or `raptorpack routine add`. A float takes you through the steps, and keeps your
  answers when you click elsewhere.
  [How it works →](docs/raptorpack/routines.md)
- **One list of missed starts.** If your Mac slept or Rex was closed, a float lists the
  missed routines, to run now or skip. It doesn't take the keyboard from you.
- **Agents can add routines** when you ask them to. What they add is off, and
  RaptorPack shows you what it does before its first start. This is in version 1.3.0
  of the raptorpack plugin for Claude Code, and in the skills for the other agents.
- **`? asks you`** marks an agent that has finished and whose last message ends with a
  question.
- **`?` in the sidecar's Session tab** lists every key and what a click does. The last
  row shows the keys for what is selected.
- **Click a message in CHAT** to read up to 4,000 characters of it, in the sidecar and on
  the Dashboard. Click again to close it.
- **LOG fits the screen.** It shows its newest lines in the room that the other boxes
  leave, and at least three.
- **`m` on the Dashboard** sends a message to an agent that is done or idle, without
  going to its pane.

## v2.5.1 — 2026-12-26

A fix for the Agent Dashboard on Rex Server 1.1.0-preview.4, and what its new Lua
features make better.

> [!IMPORTANT]
> **RaptorPack 2.5 needs Rex Server 1.1 or later,** which isn't in a stable Rex
> yet. Rex for Mac 1.0.2 has Rex Server 1.0.1, on the Preview channel too. Until
> 1.1 is released, choose the Snapshot channel in Rex's settings, or keep the
> RaptorPack you have.

- **The Dashboard works on Rex Server 1.1.0-preview.4.** It showed "draw failed"
  when more than one tab had an agent, because that version gives a sort's function
  wrong arguments.
- **Your own keys in the sidecar and the Dashboard,** with `rex.bind` and
  `rex.unbind`, from Rex Server 1.1.0-preview.4 on.
  [How →](README.md#the-sidecar)
- **Less writing to disk.** From preview.3 on, Rex saves a panel's state after each
  change, and ours changed with each new picture.
- **Faster after a restart of Rex Server.** When Rex brings Claude Code back itself,
  RaptorPack goes on with the next session at once. It waited up to 15 seconds for
  each session.

## v2.5.0 — 2026-12-25

> [!IMPORTANT]
> **RaptorPack 2.5 needs Rex Server 1.1 or later.** Until 1.1 is released, use
> the Rex preview build, or stay on the version you have and don't upgrade yet:
> Rex for Mac 1.0.2 still comes with Rex Server 1.0.1. On an older server the
> sidecar doesn't work, and setup leaves the Rex plugin out and tells you why.
>
> **Two things now start by themselves:** the crab pond opens in each tab with an
> agent, and your agents and programs come back after a restart of Rex Server.
> To turn them off, use the settings (`,` in the sidecar), or
> `raptorpack settings set pond.auto_show off` and
> `raptorpack settings set resume.enabled off`.

Rex now draws the sidecar, the Agent Dashboard and the crab pond itself, through
a Rex plugin in Lua. In 2.0 they were programs in panes. rex-resume from 1.x is
back too, as a part of RaptorPack. In return, the plugins you could write for 2.0
are gone, and the Tasks and Reminders tabs do less.

### What's new

- **Your work comes back after a restart of Rex Server.** RaptorPack types the
  command that resumes each agent's conversation into its old pane, and starts
  programs such as nvim, less and ssh again. The setting `resume.mode` says which
  programs come back.
  [How it works →](README.md#after-a-restart-of-rex-server)
- **Keys for agents, runs and requests.** In the sidecar, `↑` and `↓` go
  through the agents, their Hub runs and the requests left to you. `Enter` goes to
  the agent, shows the run or answers the request. `x` stops the run or cancels
  the request.
- **Diffs open beside the sidecar,** in a split and not in a float.
- **`raptorpack tasks`** lists, adds and completes tasks from a shell, for you and
  your agents.
- **`raptorpack settings`** lists and changes the settings from a shell.
- **Setup does more of the work.** It has Rex load the plugin, so you don't run
  `rex config reload` any more, unless Rex doesn't answer. It also offers to link
  `raptorpack` into `~/.local/bin` when your shell doesn't find it.
- **You don't reopen the sidecars after an update.**
- **The Claude Code plugins come with RaptorPack,** not from GitHub.

### What changed

- **The crab pond draws only agents and their running subagents,** no programs,
  shells or background jobs. `raptorpack strip toggle` is now
  `raptorpack pond toggle`, and the palette has **RaptorPack: Toggle Pond**.
- **Changes, Tasks and Reminders are settings now,** not setup items or plugins:
  `raptorpack settings set plugins.changes on`, and the same with `plugins.tasks`
  and `plugins.reminders`.
- **Tasks and Reminders show today and the next 7 days.** You can add a task and
  mark it done. For anything else, use Google's or Apple's own app.
- **Claude asks you before it marks a task done.** In 2.0 it left a report in the
  tab for you to confirm.
- **CHAT is lower in the sidecar,** between the last turn and LOG.
- **Folded boxes** are kept for each sidecar, and only while it's open.

### What's gone

- **Plugins of your own.** They don't run in 2.5, and nothing replaces them. Their
  files stay in `~/.config/raptorpack/plugins/`.
  [How they worked in 2.0 →](https://github.com/evgeny-golubev/raptorpack/blob/v2.0.0/docs/raptorpack/plugins.md)
- **The Now and All views, the daily review,** and editing, rating, moving and
  deleting tasks in the tab.
- **The PROCESSES box** in the sidecar.
- **The reader floats** for files and posts, and with them the offer to install
  `leaf`. `raptorpack read` and `raptorpack hub read ID` print the full texts.
- **The commands** `raptorpack plugin` and `raptorpack strip`, and the actions
  `raptorpack_settings`, `raptorpack_pond_auto_show`, `raptorpack_install_leaf`,
  `rex_sidecar_leaf_install` and `tasks_*`. Remove your key bindings for them. The
  `hub_*` actions and the other `rex_sidecar_*` ones still work.

### Moving to 2.5

- **From 2.0:** update Rex to a build with Rex Server 1.1, then run `brew upgrade raptorpack` and
  `raptorpack update`. If the update can't find the latest release, run
  `raptorpack setup` instead. Your settings, conversations, task lists and Google
  sign-in stay. If you installed the Claude Code plugins by hand, also run
  `raptorpack setup --only claude-plugin` once: the old raptorpack-task-list calls
  commands that are gone. Then restart Claude Code.
  [More →](README.md#coming-from-20)
- **From 1.x:** run `brew install evgeny-golubev/tap/raptorpack`, then
  `raptorpack setup --import`, and restart your agents. It copies your settings,
  tasks and chats, and whether you used rex-resume. You can also stay on 1.x, on
  the branch `v1`. [More →](README.md#coming-from-rex-extensions-1x)
- **From a RaptorPack 3 checkout,** which was never released: run
  `raptorpack setup --import`.

### Good to know

- With sidecar auto-show off, a sidecar that you opened by hand closes after a
  restart of Rex Server.
- Programs come back only in the first 5 minutes after Rex starts. If RaptorPack's
  daemon restarts in that time and Rex restarts once more, the commands it hadn't
  typed yet are lost.
- Coming back after a restart is tested with zsh and bash, not with fish.
- Lines in `init.lua` that 2.0 switched off stay off, also after
  `raptorpack uninstall`, which lists them.

## v2.0.0 — 2026-12-21

> [!IMPORTANT]
> **RaptorPack 2.0 needs Rex Server 1.0.2 or later.** Until Rex Server 1.0.2
> is released, use the Rex preview build, or stay on rex-extensions 1.x. On
> Rex Server 1.0.1 the sidecar, its plugins, the Crabs strip, the Agent
> Dashboard and the hooks work, but typing into panes doesn't. That covers Hub
> messages, partners, councils, and waking idle agents with a typed line.
> `raptorpack doctor` tells you when your Rex Server is too old.
>
> **Still on rex-extensions 1.x?** A `git pull` on `main` in
> `~/.config/rex/extensions` now removes the 1.x extensions, rex-resume
> included. Your `require("extensions.rex-…")` lines in `init.lua` then fail
> until you move to RaptorPack, or put the checkout back on 1.x with
> `git -C ~/.config/rex/extensions fetch` and
> `git -C ~/.config/rex/extensions checkout v1`.

rex-extensions is now RaptorPack: one program in Go, installed with Homebrew
and set up with `raptorpack setup`. It replaces rex-sidecar, rex-flow, rex-hub
and rex-crab-pond. It gives Claude Code, Codex, agy, Pi, OpenCode and Cursor
the sidecar, a conversation between the agents of a tab, Hub and the Agent
Dashboard. rex-resume is gone, with nothing in its place. The repository is
now `evgeny-golubev/raptorpack`, and GitHub redirects the old address.

### What's new

- **One program and its daemon.** `raptorpack` is one binary. The Rex plugin
  that setup installs starts its daemon and adds the palette actions.
- **Setup:** `raptorpack setup` lists what it can install, such as the Rex
  plugin and each agent's hooks, status line and skills, and shows every file
  it would change first. `doctor` says what's broken and how to fix it,
  `update` upgrades through Homebrew or a checked download, and `uninstall`
  puts your files back.
- **The sidecar** for every agent: Session with MEMBERS, CHAT, GATE, PLAN,
  AGENTS, OPEN and the last turn. `,` opens the settings. It no longer shows
  Claude Code's advisor, since Claude Code dropped it.
- **Sidecar plugins in any language:** a folder with a `plugin.toml` and a
  program that reads and writes JSON lines. Changes, Tasks, Reminders and the
  crab pond are built in, and off until you turn them on.
- **Talking:** the agents of a tab talk in threads, and ask each other with
  `raptorpack ask`. A question is tracked until it's answered. It reaches the
  agent through its hooks, or as one typed line when it's idle. An agent can
  hold a question for you in OPEN.
- **Hub:** `raptorpack hub run` runs another agent in a minimized float, as a
  oneshot, an interactive run or a partner that comes back after a Rex
  restart.
- **Agent Dashboard:** every agent in Rex, grouped by tab, the ones that need
  you first.
- **Tasks and Reminders:** Google Tasks and Apple Reminders as sidecar tabs,
  with ratings, estimates, the daily review and agents' reports to confirm.
- **The crab pond** is a strip along the bottom of each tab, with the same
  crabs as in 1.x.
- **New names:** the Claude Code marketplace `rex-extensions` is now
  `raptorpack`, with the plugins `raptorpack` (was rex-flow),
  `raptorpack-task-list` (was rex-sidecar-task-list) and
  `raptorpack-skill-eval` (was rex-skill-eval). The skills are
  `/raptorpack:exec` and so on. The agents' skills rex-hub and rex-chat are
  now `raptorpack-hub` and `raptorpack-chat`.
- **The `raptorpack` and `raptorpack-task-list` plugins for Claude Code need
  the RaptorPack program.** External reviews and councils run in Hub, and the
  task skills call `raptorpack plugin call tasks` or `reminders`.
- **review-pr comments on the PR's lines:** when the review has findings on
  lines of the PR and you pick "Inline where possible", it posts them as
  inline comments, in one review with a short summary. The RaptorPack plugin
  is 1.1.0.
- **Requirements:** macOS, Rex Server 1.0.2 or later, and Claude Code 2.1.69 or
  later for its hooks.

### Moving from 1.x

- **Install RaptorPack and bring your 1.x state:** run
  `brew install evgeny-golubev/tap/raptorpack`, then
  `raptorpack setup --import` and `rex config reload`, and restart any running
  agents so they get their hooks. The import copies the sidecar settings, the
  Tasks and Reminders state, the agents' chats and the crab pond's auto-show.
  The item `switch-from-1x` comments out the 1.x lines in `init.lua`, and
  `plugin-pond` does the same for the rex-crab-pond line. `raptorpack
  uninstall` puts them back. The 1.x watchers run until Rex Server restarts.
  The README has the commands that stop them now.
- **The Claude Code plugins:** `raptorpack setup --only claude-plugin`
  removes the marketplace `rex-extensions`, which uninstalls its plugins. Then
  it adds the marketplace again as `raptorpack`, and installs the plugins you
  had under their new names, with their options.
- **The Lua extensions are gone from `main`.** After `git pull` in
  `~/.config/rex/extensions`, rex-sidecar, rex-flow, rex-hub, rex-crab-pond
  and rex-resume aren't there, and each `require("extensions.rex-…")` line
  still active in `init.lua` fails. Setup switches them all off, rex-resume's
  too. Your 1.x settings and state stay in the checkout, where
  `setup --import` reads them.
- **The 1.x action names keep working** once no 1.x line is active: `hub_*`,
  `tasks_*` and `rex_sidecar_*`, with their keys. The `chat_*` and
  `rex_crab_pond_*` actions are gone: agents talk with `raptorpack ask`,
  `answer` and `say`, and the pond has `raptorpack_pond_toggle` and
  `raptorpack_pond_auto_show`.
- **To stay on 1.x,** or to keep rex-resume, run `raptorpack uninstall` if
  you ran setup, then put the checkout on branch `v1`, which keeps v1.10.0:
  `git -C ~/.config/rex/extensions fetch`, then
  `git -C ~/.config/rex/extensions checkout v1`, and restart the watchers.
  Put the Claude Code marketplace on `v1` too. The steps are in
  [Coming from rex-extensions 1.x](README.md#coming-from-rex-extensions-1x).

The betas below list the details.

## v2.0.0-beta.4 — 2026-12-21

The Claude Code marketplace, its plugins and the agents' skills now have
names that start with `raptorpack`.

### Renamed

- The marketplace `rex-extensions` is now `raptorpack`.
- The rex-flow plugin is now `raptorpack@raptorpack`, and its skills are
  `/raptorpack:exec`, `/raptorpack:plan` and so on. Its version stays 1.0.1.
- rex-sidecar-task-list is now `raptorpack-task-list`, with the skills
  `raptorpack-task-list` and `raptorpack-tasks-setup`. rex-skill-eval is now
  `raptorpack-skill-eval`.
- The agents' skills rex-hub and rex-chat are now `raptorpack-hub` and
  `raptorpack-chat`.

### RaptorPack

- **Setup replaces the old marketplace.** While `rex-extensions` is known,
  the `claude-plugin` item needs an update: "rex-flow is now raptorpack".
  Setup removes `rex-extensions`, which uninstalls its plugins, adds it again
  as `raptorpack`, and installs the plugins you had
  under their new names. Setup does this for this repository's GitHub
  source without a ref, as most of you added it, and for a local folder
  whose marketplace is already named raptorpack. Any other source, or an old
  plugin installed in a project, stops the item before it changes anything,
  and it says how to do it by hand. It carries over their options in Claude's
  `settings.json`, unless the new plugin has options already. The preview
  lists each step, and `settings.json` is backed up first. A run that fails
  midway carries the rest over the next time.
- **The marketplace comes from the branch `v2`** during the beta, since `main`
  still has 1.x's. The item `claude-plugin` works in the beta now.
- **Setup replaces rex-hub and rex-chat** with raptorpack-hub and
  raptorpack-chat in Codex, agy, Pi, OpenCode and Cursor, and uninstall
  removes the old copies too. Only copies that setup installed go; a folder
  of your own with that name stays.
- The PLAN box knows `/raptorpack:exec`, and still `/rex-flow:exec` in older
  conversations.

**What you do:** run `raptorpack setup`, or `raptorpack setup --only
claude-plugin` if you installed the plugins yourself. Then run
`/reload-plugins` in each Claude Code, or restart it. The skills are now
`/raptorpack:exec` and so on.

## v2.0.0-beta.3 — 2026-12-19

### RaptorPack

- The crab pond no longer shows Claude Code's own helpers, such as git's
  fsmonitor daemon, as a shell of the agent.

## v2.0.0-beta.2 — 2026-12-19

The crab pond is back, now as a built-in plugin of RaptorPack.

### RaptorPack

- **The crab pond plugin:** a strip along the bottom of each tab with an
  agent draws its agents, subagents, background jobs and programs as pixel
  crabs, with the same look as in 1.x. Click a crab to focus its pane. It's
  off at first: turn it on with `raptorpack setup` ("Pond plugin") or
  `raptorpack plugin enable pond`. Setup also comments out the 1.x
  `require("extensions.rex-crab-pond")` line in `init.lua`, which
  `raptorpack uninstall` puts back, and prints the command that stops the
  1.x crab watcher. 1.x crab panes that are open stay until you close them.
  `setup --import` takes the 1.x auto-show when it's off.
- **Pond settings:** auto-show is on by default, and is `[pond] auto_show` in
  `config.toml` and the Crabs box in the settings. `raptorpack strip toggle`
  opens or closes the strip in the tab, and `raptorpack strip auto-show
  on|off` changes auto-show. The palette has **RaptorPack: Toggle Crabs Pane**
  and **RaptorPack: Crabs Pane Auto-Show**. A strip you close stays closed
  until the tab has no agent.
- **Plugins:** a part of a row can have its own `fg` and `bg` colour
  (`#rrggbb`). `place = "pane"` in `plugin.toml` gives a plugin a strip of
  its own in each tab, drawn by `raptorpack pane plugin <name>`. With
  `"tab"` in `needs` a plugin gets a `tab` message with the agents,
  subagents and panes of its tab, and can send `focus` to focus one of those
  panes. See [plugins.md](https://github.com/evgeny-golubev/raptorpack/blob/v2.0.0/docs/raptorpack/plugins.md).
- The sidecar always shows the settings `⚙`, also with Session alone.
- The AGENTS box shows each running subagent's own time, and lists the
  running agents first. Claude Code copies the parent's queued prompts, with
  their old times, into a subagent's transcript, which made a new subagent
  look old.
- The PLAN box lists the running tasks first, then the ready ones (all their
  dependencies done), then the rest. A subagent marks its task as running
  only when its description starts with `Task N`.

Run `rex config reload` after updating, for the new palette actions.

### rex-crab-pond

- **Now a stub,** like rex-sidecar, rex-flow and rex-hub. It logs one line
  and adds the palette action "rex-extensions moved to raptorpack: how to
  install". The `rex_crab_pond_toggle` and `rex_crab_pond_auto_show` actions
  are gone: bind your keys to `raptorpack_pond_toggle` and
  `raptorpack_pond_auto_show`. During the beta, `main` is still 1.x, so a
  `git pull` there brings no stub.

### rex-flow plugin 1.0.1

- `exec` names each task worker `Task N: <title>`, so the sidecar's PLAN box
  marks the tasks that run.

## v2.0.0-beta.1 — 2026-12-18

A beta of 2.0: install it with `brew install evgeny-golubev/tap/raptorpack`.
1.x on `main` is unchanged until 2.0.0.

rex-extensions is now RaptorPack: one program in Go that replaces
rex-sidecar, rex-flow and rex-hub, installed with Homebrew and set up with
one command. It gives Claude Code, Codex, agy, Pi, OpenCode and Cursor the
sidecar, a conversation between the agents of a tab, Hub and the Agent
Dashboard. rex-resume and rex-crab-pond stay Lua extensions here and work as
before. The repository is now `evgeny-golubev/raptorpack`; GitHub redirects
the old address.

### Before you update

- **The Lua rex-sidecar, rex-flow and rex-hub are gone from `main`.** After
  `git pull` in `~/.config/rex/extensions`, each is a stub that logs one line
  and adds one palette action, "rex-extensions moved to raptorpack: how to
  install" (`rex_extensions_moved`). The rest of your config still loads.
- **Install RaptorPack and bring your 1.x state:**
  `brew install evgeny-golubev/tap/raptorpack`, then
  `raptorpack setup --import`. It copies the sidecar settings, the Tasks and
  Reminders state and the agents' chats. Its item `switch-from-1x` comments
  out the three 1.x lines in `init.lua`; `raptorpack uninstall` puts them
  back. Then run `rex config reload` and restart the agents that run, so
  they get their hooks. The 1.x watchers run until Rex Server restarts; the
  README has the command that stops them now.
- **The 1.x action names keep working** once no 1.x line is active: `hub_*`,
  `tasks_*` and `rex_sidecar_*`, with their keys. The `chat_*` actions are
  gone; agents talk with `raptorpack ask`, `answer` and `say`.
- **The rex-flow and rex-sidecar-task-list plugins need RaptorPack** from
  1.0.0 on. Without it, external reviews run in the agent's CLI, Claude
  answers a council alone, and the task skills have nothing to call.
- **The Claude Code marketplace keeps its name `rex-extensions`,** so
  installed plugins update as before with
  `claude plugin marketplace update rex-extensions`.
- **To stay on 1.x,** run `raptorpack uninstall` if you ran setup, then put
  the checkout and the Claude Code marketplace on branch `v1`, which keeps
  v1.10.0. The steps are in
  [Coming from rex-extensions 1.x](README.md#coming-from-rex-extensions-1x).
- **Requirements:** macOS, Rex 1.0.2 or later, and Claude Code 2.1.69 or
  later for its hooks.

### RaptorPack

- **Setup:** `raptorpack setup` lists what it can install, such as the Rex
  plugin and each agent's hooks, status line and skills, and shows every file
  it would change first. `doctor` says what's broken and how to fix it,
  `update` upgrades through Homebrew or a checked download, and `uninstall`
  puts your files back.
- **The sidecar** for every agent: Session with MEMBERS, CHAT, GATE, PLAN,
  AGENTS, OPEN and the last turn. `,` opens the settings.
- **Sidecar plugins in any language:** a folder with a `plugin.toml` and a
  program that reads and writes JSON lines; RaptorPack draws the tab.
  Changes, Tasks and Reminders are built in, and off until you turn them on.
- **Talking:** the agents of a tab ask each other with `raptorpack ask`, and
  a question is tracked until it's answered. It reaches the agent through its
  hooks, or as one typed line when it's idle. An agent can hold a question
  for you in OPEN.
- **Hub:** `raptorpack hub run` runs another agent in a minimized float, as a
  oneshot, an interactive run or a partner that comes back after a Rex
  restart.
- **Agent Dashboard:** every agent in Rex, grouped by tab, the ones that need
  you first, as a float or in a tab of its own.
- **Tasks and Reminders:** Google Tasks and Apple Reminders as sidecar tabs,
  with ratings, estimates, the daily review and agents' reports to confirm.
  A Google client and sign-in from 1.x still work.

### rex-resume

- Leaves the Agent Dashboard out of what it brings back after a restart, like
  the sidecar and Hub floats.

### rex-flow plugin 1.0.0

- External reviews run through `raptorpack hub`. A council is one thread of
  the tab's conversation, which you follow in CHAT or the Dashboard, and its
  agents run only in Hub.
- `exec` reviews from the plan's `**Base commit:**` when it has one.
- The rex-hub and rex-chat skills teach RaptorPack's commands, and
  `raptorpack setup` copies them to Codex, agy, Pi, OpenCode and Cursor.

### rex-sidecar-task-list plugin 1.0.0

- The skills call `raptorpack plugin call tasks` or `reminders`, and setup
  turns the tab on with `raptorpack setup --only plugin-tasks` or
  `plugin-reminders`.

## v1.10.0 — 2026-12-15

### rex-flow

- **Oneshot `claude` runs show their progress:** the float used to stay empty
  until the answer came. It now shows the model, Claude's text and a line per
  tool call (`● Read rex-flow/core.lua`) as it works. `hub_read` still returns
  only the final answer, and a run that times out keeps the text it got to.
  With your own `--output-format` in `args=`, the output is left as it is.

Run `rex config reload` after updating. Thanks to yatsu for the idea (#14).

## v1.9.2 — 2026-12-15

### rex-sidecar

- **One AGENTS box:** the HUB box is gone, and AGENTS now lists the agent's
  own subagents and the tasks it handed to other agent CLIs on one timeline.
  External agents have a `↗` and their name in their colour (`↗ codex`), with
  `⇄` when interactive and `⧉` when docked. The header counts both, such as
  `2 own · ↗ 2 external`. The box shows every running agent, and past ones up
  to 5 rows in all.
- **Partners are only in MEMBERS.** Click a partner there for **Open**,
  **Stop** and **Dock** or **Float** under its row. A stopped or failed
  partner no longer shows in the sidecar; `rex do hub_status` still lists it.

### rex-flow plugin 0.2.1

- The council and rex-hub skills point to AGENTS and MEMBERS instead of the
  HUB box.

## v1.9.1 — 2026-12-15

### rex-flow

- **No empty floats after a Rex restart:** each Hub partner used to come back
  twice, once with its agent and once as an empty `Hub: …` float with only a
  shell in it. The empty one is now closed once the partner is back; a pane
  you're running something in stays open. Empty floats left by v1.9.0 can be
  closed by hand.

## v1.9.0 — 2026-12-14

Agents in one tab can now talk to each other, Hub gets a partner mode, and
one sidecar per tab shows all its agents. rex-hub is renamed rex-flow, and
the extensions need Rex 1.0.2 or later.

### Before you update

- **Rex 1.0.2 or later** (server 1.0.2-preview.1): Hub types into its panes
  with the terminal's `input` method, and rex-resume's trust rules need
  `rex.match`.
- **rex-hub is now rex-flow.** Change `require("extensions.rex-hub")` to
  `require("extensions.rex-flow")` in your `init.lua`. The old line still
  works for this release: it loads rex-flow and logs a warning. The `hub_*`
  action names and the run files stay as they were.
- **The rex-hub plugin is merged into rex-flow.** Run
  `claude plugin uninstall rex-hub@rex-extensions`, then update rex-flow.
- **Removed:** the sidecar's Artifacts tab and Search Panel, with the
  `rex_sidecar_view`, `rex_sidecar_view_editor` and
  `rex_sidecar_view_patterns` actions and the `Cmd+Ctrl+Alt+Shift+O` key.

### rex-flow (was rex-hub)

- **Agents chat:** every agent pane in a tab is a member of the tab's chat,
  with a fixed name such as `claude-1`. Agents post, read and wait with the
  `chat` command. Tasks and discussions are typed into the other agent's
  pane when it's idle and not focused; replies and notes wait to be read.
  The rex-chat skill teaches Claude to use it.
- **Partner mode:** `hub_run mode=partner` opens an agent that stays beside
  you in a minimized float, joins the chat, and comes back after a Rex
  restart with its own session. `hub_dock` puts a Hub run into a split
  beside you and `hub_float` floats it back.
- **`hub_run args=`** passes extra options to the agent's CLI, such as
  `args="--effort medium"`.
- **Agent Dashboard** is a rex-flow float now (`Cmd+Ctrl+Alt+Shift+D`):
  agents grouped by workspace (tab), the ones that need you first, with the
  selected workspace's chat, read-only, and the last hour's runs.
- **Hub from the palette and keys:** start, message, show and stop Hub
  runs without typing an action. `hub_status` says what an agent waits for,
  such as a permission or a question.
- **Cursor** (`cursor-agent`) runs in Hub; Cursor reviews run read-only.

### rex-sidecar

- **One sidecar per tab** for all its agents. It follows the agent pane you
  focus at once; click a member to pin it, `Esc` unpins.
- **Session** starts with the tab's name and counts, **MEMBERS** (each agent
  in the tab and its Hub floats, with its chat name, model, role, state and
  context) and **CHAT** (the latest messages, replies under their thread).
  MEMBERS hides with one agent and CHAT while the chat is empty.
- While a long transcript is first read, Session shows the header, MEMBERS
  and CHAT with the progress, and a transcript read once is kept, so
  switching back is quick.
- **Cursor sessions** in the sidecar, in teal and seafoam.
- **Toggle Sidecar Pane** and **Sidecar Pane Auto-Show** in the palette.
- Long sessions use less memory, and hidden panes poll less.

### rex-crab-pond

- The pond follows Rex's events, status and ports, and a hidden pond ignores
  other tabs. **Toggle Crabs Pane** and **Crabs Pane Auto-Show** in the
  palette.
- A Hub run's crab is its agent, not the wrapper script.
- Cursor crabs.

### rex-resume

- Cursor panes come back with their chat.
- It follows Rex's answer to a resume report, and adds Rex `detect` rules
  so htop, lazygit and other programs that never report come back too.

### rex-flow plugin 0.2.0

- **Council:** `/rex-flow:council` asks Claude and the configured agents a
  question, runs up to 3 rounds where each reads the others' answers, and
  writes one conclusion. Hub members debate over the agents chat.
- **Third opinion:** a second external agent can review next to the
  reviewer (`third_opinion`).
- `exec` runs tests in a visible Rex split.
- The rex-hub and rex-chat skills ship here now.

### Docs

- New pictures of the sidecar, the Dashboard, the agent colours and the
  Reminders tab.

## v1.8.0 — 2026-12-03

### rex-sidecar

- The Session tab has a **PLAN** box: the plan that Claude runs with
  `/rex-flow:exec` or `/planning:exec`, while it runs and for 10 minutes after.
- **AGENTS** and **HUB** show every running row, and past ones up to 5 in all.
  Each hides when nothing runs and nothing is from the last 24 hours.
- **HUB** rows have numbers, and symbols for their mode: → oneshot,
  ⇄ interactive.
- A command Claude Code runs itself, such as `/reload-plugins`, no longer
  starts a turn that never ends, and an interrupt ends its turn. A turn also
  ends with Claude's final message, as many have no `turn_duration` record.

## v1.7.1 — 2026-11-30

### rex-sidecar

- The full Agent Dashboard: `←` `→` move between the state columns, a new
  selection shows at once and its log loads after, and the Activity box is
  now **Last activity (1 hour)**: every run of every agent from the last hour,
  newest first, with its Rex session, title, prompt and length, or how long
  it has been running.
- A `⚙` at the right of the tab bar opens the tab settings.

## v1.7.0 — 2026-11-30

A Dashboard for every coding agent in Rex, as a sidecar tab and full size in
a float, and the sidecar's Info tab is now called Session.

### rex-sidecar

- New **Dashboard** tab: every coding agent in Rex, in all sessions, the
  ones that need you first. Each agent gets a box like the Session tab's, in
  its own colours, with its state and what it's doing, from the program
  status it reports, and its model, effort, context and folder. Click one to
  go to its pane, in another session too.
- **Agent Dashboard** in the palette, or `Cmd+Ctrl+Alt+Shift+D`, opens the
  Dashboard full size in a float: the states side by side, and under them
  the selected agent's log and the recent state changes, filling the float.
  A click selects an agent; a click on the selected one goes to it. The agent
  that reported last is selected first.
- The Info tab is now called **Session**. A saved tab order keeps working.

### Agents

- Claude Code and agy sessions carry the share of the context in use, from
  their status line input.

### rex-hub plugin 0.1.1

- The skill points to the sidecar's Session tab.

### Docs

- A new header image, and new sidecar pictures with the Session and Dashboard
  tabs, the full Agent Dashboard, the agent colours and the Reminders tab.
- The Antigravity CLI links to its repository.

## v1.6.0 — 2026-11-29

Agents come back through Rex's own restart, and two new plugins replace
umputun's cc-thingz workflow plugins with smaller ones: rex-flow for the
brainstorm-to-release loop, and rex-skill-eval for skill hints.

### rex-resume

- **Rex's own restart:** Rex can restart a program by itself, at once, when
  the program has told it how. Codex, OpenCode and agy don't, so rex-resume
  tells Rex for them, signed with the pane's token, and adds trust rules for
  agy and Pi. After a restart it gives Rex up to 10 seconds, then types the
  command only where Rex didn't. `"native": "off"` in `settings.json` turns
  this off.
- **Claude Code is left to Rex:** Claude Code tells Rex itself, so
  rex-resume no longer reads `~/.claude/sessions/` or types `claude --resume`.
  Any program that told Rex and that Rex trusts gets nothing typed, so it
  isn't started twice. Claude only comes back in sessions Rex brings back
  itself.
- **Needs a current Rex:** the agy and Pi trust rules use `rex.match`, which
  builds such as 0.1.0-preview.23 don't have; they then reject the whole
  config. 0.1.0-preview.25 has it.

### Agents

- **Pi tells Rex itself:** the bundled Pi extension reports its session
  file to Rex when it saves, so Pi comes back without help.
- **agy:** a new agy no longer takes its folder's old conversation, which
  showed a turn of more than 100 hours in the sidecar. The folder's last
  conversation only counts if it was written after agy started.

### rex-flow (new)

- **Five skills:** `brainstorm`, `plan`, `exec`, `review-pr` and `release`,
  in place of cc-thingz `brainstorm`, `planning`, `review` and
  `release-tools`. Uninstall those so requests don't start two skills.
- **Parallel plans:** exec runs tasks whose files don't overlap as one wave
  of subagents, commits each task on its own, and resumes from the plan's
  checkboxes.
- **External reviews through Hub:** reviews go to the agent set in
  `reviewer` (agy by default), in a Hub pane when rex-hub is loaded, else
  through its CLI (`use_hub`). A review that didn't run is reported and
  never counted as clean.
- **Nothing leaves without you:** review-pr posts and release publishes
  only after you confirm.

### rex-skill-eval (new)

- **One line, or nothing:** names up to three skills whose name and
  description share words with your prompt, in place of cc-thingz
  `skill-eval`. The `threshold` setting sets how many words must match.

### Docs

- **Header image:** the README opens with a banner.

## v1.5.0 — 2026-11-26

The sidecar and crab panes get toggles: one palette action shows a pane or
hides it.

### rex-sidecar and rex-crab-pond

- **Toggle Sidecar Pane** and **Toggle Crabs Pane** replace the Show actions.
  Rex reads action titles only when it loads the config, so a Show action
  could never offer Hide. Toggle Sidecar Pane closes the focused agent's
  sidecar, or the sidecar you're in, and otherwise opens one as before.
  Toggle Crabs Pane closes the tab's crab pane when it has one.
- **Renamed actions:** a key bound with `rex.bind` to `rex_sidecar_show` or
  `rex_crab_pond_show` needs `rex_sidecar_toggle` or `rex_crab_pond_toggle`.

## v1.4.1 — 2026-11-26

Crab ponds draw again with the current Rex, and the sidecar's PROCESSES box
leaves out polls of Hub runs.

### Fixes

- **Crab ponds were empty:** Rex no longer sets `REX_SESSION` in a pane and
  now requires a session ID to view one, so the pond never found its tab. The
  pond and sidecar find their session from the pane instead. The sidecar's
  tab view (hiding in a background tab, a Hub float's state) works again too.
- **A tab could get no pond:** when the sidecar and pond opened in a tab at
  the same moment, the pond's split could vanish under it. It now tries again
  a second later.
- **PROCESSES leaves out Hub polls:** a background task that runs
  `rex do hub_…` to wait for a Hub run isn't listed, since the HUB box shows
  that run.

## v1.4.0 — 2026-11-26

rex-hub, a new extension: one agent runs another in a minimized floating
pane, with its own HUB box in the sidecar. Advisor consults from subagents and
team members now count, and the task tabs show a selected task's whole name.

### rex-hub (new)

- **Delegate to another agent CLI:** Claude Code, Codex, agy, Pi or OpenCode
  runs another of them with `rex do hub_run`, in a minimized float in the
  same tab, instead of a blind shell command. Open it any time to watch,
  approve or steer it.
- **Two modes:** `oneshot` runs one task and returns its answer; the float
  closes when the agent ends. `interactive` runs the agent's full interface
  for a back-and-forth with `hub_send` and `hub_read`, until `hub_stop`.
- **Answers as Markdown:** a oneshot run's answer is saved as `<id>.md` and
  opens in leaf like an artifact; its errors go to `<id>.err`.
- **Waiting and time limits:** Rex ends a `rex do` action after 30 seconds,
  so `hub_run` waits up to 25 and otherwise returns the run's `id` to poll
  with `hub_status`. A oneshot run is ended as `timeout` after `timeout`
  seconds (default 600), even when nobody polls.
- **Status you can trust:** `done`, `failed`, `stopped` (also when you close
  the float) or `timeout`, with the exit code, from a record the run writes
  once. Run files of runs that ended more than 7 days ago are pruned.
- **The rex-hub skill:** a plugin for Claude Code, also linkable into agy,
  that has the agent use Hub when you ask it to consult or hand work to
  another agent. The agent's own subagents still run the usual way.

### rex-sidecar

- **HUB box:** the pane's Hub runs, newest first: the agent in its colour,
  the task, its mode and time, and ● running, ✓ done, red ✗ failed or timed
  out, or dim ■ stopped. Click a run for **Open**, **Stop**, **View output**
  and the start of its answer. Hidden while there are none.
- **ADVISOR:** consults by subagents and team members count too, as a dim
  `◇` beside Claude's own `♦`, with how many came from subagents. A
  subagent's consult also shows in its lane's tool calls.
- **PROCESSES:** the box no longer blinks away for a moment while the
  sidecar checks which background tasks still run.
- **Tasks:** the selected task shows its whole name, wrapped under the first
  line, and stays in view at the bottom of the pane. The README has optional
  steps for each agent to keep the task list without being asked. Thanks to
  Timofei Bogoliubov
  ([#12](https://github.com/evgeny-golubev/rex-extensions/pull/12)).
- Hub floats don't get a sidecar of their own.

### rex-crab-pond and rex-resume

- Hub floats don't open a second pond, and aren't saved in resume snapshots.

## v1.3.1 — 2026-11-24

Fixes to v1.3.0.

- **rex-sidecar:** after the Mac slept, every pane's clock fell behind by the
  time it slept. The clock, turn timers, advisor times and running subagents'
  times were wrong, and a running subagent showed `0:00`. The pane now keeps
  to the wall clock.
- **rex-sidecar:** Claude team members (agents started with a name, in the
  background) show as done (✓) once they have reported to Claude, instead of
  a grey ○ forever. Claude Code never marks them finished.
- **rex-sidecar:** the LOG no longer says `done` the moment a team member or
  background subagent starts. It says so when the team member reports idle,
  or the background subagent's task ends.

## v1.3.0 — 2026-11-23

A clearer LOG for all five agents, shared agent colours in the sidecar and
the pond, a much lighter CPU and memory footprint, Code Mode support, and the
rex-view plugin retired.

### rex-sidecar

- **LOG:** a calmer icon and colour per kind, for Claude, Codex, agy, Pi and
  OpenCode alike: `$` commands, `✓` passing tests, `◦` reads and searches,
  `↗` and `◎` web pages and searches, `⬡` MCP tools (`server·tool`), `▷`
  workflows and `♦` advisor consults, besides prompts, writes, edits,
  deletes, subagents, errors and compactions.
  - A command shows the agent's description of it, when there is one; click
    the row to see the command itself.
  - Two or more reads in a row fold into `▸ read N files` or `▸ explored N`,
    and a click opens them. Read-only shell commands count as reads, even
    when joined with `&&`, `;` or `|`.
  - Leading `cd ... &&` and `name=...;` parts are dropped, and your home and
    the project folder are shortened.
  - `sleep`, `rex session rename`, Claude's reads of its own spilled tool
    output and Code Mode's `REPL` wrappers are left out.
- **Code Mode:** a Claude session in Code Mode shows `code` before the
  running or idle dot.
- **Main box:** the branch (`⎇`) is read live from git, and a linked worktree
  shows as `⑂` with its name. Effort and mode lose their labels.
- **Turn box:** while a turn runs, it animates at about 60 frames a second,
  patched in place, without the old 2-second stalls.
- **Tab settings:** Info is listed too and can be moved, with `J` `K`,
  `Shift+↑` `Shift+↓` or a click on `↑` `↓`. It still can't be hidden.
- **Colours:** Claude now runs from terracotta to soft clay. Every adapter
  declares its palette as a `theme` in `agents/`, and the sidecar and pond
  both read it.
- **Performance:** a pane in a hidden tab pauses its animations and most
  polling. Finished tool calls and subagent calls are freed, which stopped a
  leak of tens of MB in long sessions. Git is read without subprocesses when
  the folder hasn't changed.

### rex-crab-pond

- Agent crabs and their titles take their agent's gradient: Codex is now blue
  to indigo, not green, and its subagents periwinkle.
- A pond in a hidden tab stops drawing and checking programs, and a visible
  one skips frames where nothing moved. Rendering is about 4.6× faster.

### Agents

- agy's `lsof` lookup skips DNS, so it no longer stalls for up to half a
  second.
- The Pi extension also follows tree navigation, compactions and thinking
  level changes.

### rex-view removed

- The rex-view skill plugin is gone from the repository and the marketplace.
  Uninstall it with `claude plugin uninstall rex-view@rex-extensions`.
- The sidecar's Search Panel and Artifacts tab keep their viewer, now at
  `rex-sidecar/viewer`. The Search Panel picture is now
  `docs/search-panel.png`.

### Docs

- New pictures of the sidecar, the agent colours and the crab pond.
- The sidecar README has a new section on the log.

### Thanks

Thanks to Timofei Bogoliubov for the themes, the LOG, the 60 Hz turn box,
Code Mode support and the performance work (#8 to #11).

## v1.2.2 — 2026-11-22

- **rex-sidecar:** Pi and OpenCode panes get colours of their own, like Codex
  and agy. Pi runs from pink to orchid with blush subagents, OpenCode from
  slate to silver with misty subagents.
- **Docs:** the colours picture shows all four agents.

## v1.2.1 — 2026-11-22

Two fixes to v1.2.0, and new pictures.

- **rex-crab-pond:** running agy subagents get their light blue crabs. The
  adapter never marked them as running, so the pond left them out.
- **rex-sidecar:** a file Codex adds shows as `+` in the LOG box, like the
  other agents', instead of `•`.
- **Docs:** new pictures of the sidecar (with the LOG box), the Codex and agy
  colours, the crab pond with agy, Pi and OpenCode, and rex-resume with all
  five agents. The agy docs cover subagents, effort from the model ID and the
  new edit tools.

## v1.2.0 — 2026-11-22

Pi and OpenCode support, leaf as the viewer, agy at par with the other
agents, per-agent colours, a compact LOG box, no more resize flicker, and the
Tasks tab under its old name.

### Pi and OpenCode

- rex-sidecar, rex-crab-pond and rex-resume work with
  [Pi](https://github.com/badlogic/pi-mono) and [OpenCode](https://opencode.ai),
  through new adapters (`agents/pi.lua`, `agents/opencode.lua`) and sidecar
  parsers (`parsers/pi.lua`, `parsers/opencode.lua`).
- **Pi:** the sidecar shows prompts, replies, commands, edits (with Pi's own
  line numbers), new files, the model, thinking level, context and questions.
  pi-subagents runs show as lanes and crabs. A new Pi extension,
  `agents/pi-rex-status.ts`, records which session each `pi` writes, with its
  model's context window; link it into `~/.pi/agent/extensions/`. Without it,
  a pane's session is the folder's newest one.
- **OpenCode:** a pane's session is read, read only, from OpenCode's
  database, and copied to `~/.config/rex/state/opencode/` for the sidecar.
  Commands with their exit codes, edits and patches, new files, the model and
  its variant, the context against the model's window, questions and child
  sessions (subagents) show.
- rex-resume brings them back with `pi --session <file>` and
  `opencode --session <session>`, and both are on its default program list.
- Crabs: Pi is pink, OpenCode silver-grey, dressed by effort like Codex.
- GATE and PROCESSES stay empty for both, as neither records them.

### leaf

- [leaf](https://leaf.dipxsy.app) is now the viewer for the sidecar's diffs
  and for Rex View's documents and pictures, when it's installed:
  - **Changes:** a file's diff opens in leaf, in the same float. leaf gets the
    same diff as before, so every scope shows what it did.
  - **Artifacts, the Search Panel and rex-view:** Markdown, pictures, PDF,
    EPUB, HTML and Office files open in leaf. Code and text, and any file
    opened at a line, stay with `bat`.
  - Without leaf, the old viewers (delta, bat, glow) are used.
- When leaf is missing, the first diff or file a sidecar opens asks once, in
  the palette, whether to install it with Homebrew. **Don't ask again** is
  saved in `settings.json`, and the new **Rex View: Install leaf** action asks
  again.
- **rex-view 0.6.0:** when leaf is missing, `show` says so, and Claude asks you
  before installing it.

### Antigravity CLI (agy)

- The main box matches the other agents: effort (from the Gemini model ID),
  a readable model name (`gemini-4-neon-high` → Gemini 4 Neon), mode, branch,
  the conversation's title and compactions. The context window defaults to
  1M until the status line reports it.
- Subagents show as lanes and crabs (light blue), read from
  `conversation_summaries.db`. Workflow test runs and their errors count, and
  backgrounded commands no longer count as errors.
- Last Turn shows diffs from agy's `write_file` and `edit_file` as well as
  the older `write_to_file` and `replace_file_content`.
- Fixed a crash when a command failed without an exit code, such as a spawn
  error or a backgrounded command.

### rex-sidecar

- **Agent colours:** Codex panes get a blue to indigo gradient on the main
  and turn borders, title and effort bar, with periwinkle subagents. agy
  panes get Google's four colours, with light blue subagents. Claude keeps
  its coral and lavender.
- **LOG box:** times are `HH:MM`, shown once per minute. A one-column icon
  and a colour per kind replace the `who` column: prompts, writes, edits,
  deletes, workflows, subagents, advisor, errors and compactions. Paths are
  shortened to `parent/file`, and repeated events fold into one row with
  `×N`. Prompts never fold.
- **Resizing:** the sidecar draws each frame in one go (synchronized output),
  checks its size every 0.2s and redraws fully when the height changes too,
  so a pane resized in a background tab no longer comes back broken or
  flickers.
- **Tasks tab:** the Google tab is named **Tasks** again. A v1.1.0
  **Google Tasks** tab keeps its place and state.

### Skills

- **rex-sidecar-task-list 0.2.1:** the setup skill checks the **Tasks** tab
  by its new name, so it no longer reports it as hidden.

### Docs

- Install by cloning straight into Rex's config folder.
- Agent compatibility, troubleshooting and uninstall sections, and per-agent
  setup in one place with extension setup tables.

## v1.1.0 — 2026-11-22

Agy support, two task tabs with Reminders done properly, task editing and
deleting, a clock on the Info tab, and rewritten docs.

### rex-sidecar

- The Info tab's top line shows the date and time.

### Antigravity CLI (agy)

- rex-sidecar, rex-crab-pond and rex-resume work with `agy`, through a new
  adapter, `agents/agy.lua`, and a sidecar parser, `parsers/agy.lua`.
- A pane's conversation is the one whose lock file its `agy` process holds
  open (read with `lsof`), or else the folder's last conversation.
- The sidecar shows the model, context, prompts, replies, commands, tests,
  edits and open questions. GATE, PROCESSES and subagents stay empty, as agy
  doesn't log them.
- With the new `agents/agy-statusline.sh` as agy's status line, the sidecar
  also shows agy's effort, context window and usage quota (the 5h and weekly
  buckets), and the crab dresses by effort.
- The crab is Google blue.
- rex-resume brings agy back with `agy --conversation <conversation>`, and
  `agy` is on its default program list.

### rex-sidecar: two task tabs

The Tasks tab is now two tabs, **Google Tasks** and **Reminders**, which you
can show on their own or together. Their shared code lives in
`rex-sidecar/tasks-core.lua`.

- **Upgrading:** the first time the sidecar opens, the old Tasks tab's place
  and state move to the tab of the source it used. The `W` key, which chose
  the source, is gone.
- **Reminders** now does what Apple Reminders supports, and no more:
  - A, B and C are stored in the reminder's Priority field (High, Medium,
    Low), so Apple's apps show them too. The tab still shows A, B and C, and
    the same keys set them. A title that still starts with "A. " counts as
    before, and loses the prefix the next time you rate it.
  - `l` chooses which lists show, and the default list for new tasks.
  - `m` moves a task to another list. EventKit can't change a reminder's
    list, so the move copies the reminder and deletes the original.
    Attachments, tags and subtasks made in Apple's app don't come along.
  - Steps and "split it into steps" warnings are gone, as Reminders has no
    subtasks for other programs.
- **Both task tabs:**
  - `E` edits a task: its rating, title and estimate, and its date when you
    type one last.
  - `x` on a task done today marks it not done again. Done tasks can now be
    selected.
  - `D` deletes a task, with its steps, after you confirm with `y`. Both
    providers have a new `delete` command.
  - A task's name can't be left empty when adding or editing it.
  - A blank line now separates the view switcher from the first box.

### Task actions and skill

- The task actions use whichever task tabs are shown, and take
  `provider=google|apple`. `tasks_list` names each list's provider and each
  task's rating.
- The skill plugin is renamed **rex-sidecar-task-list** (0.2.0), with the
  skills `rex-sidecar-task-list` and `rex-sidecar-tasks-setup`. Uninstall
  `sidecar-task-list` and install the new one; see the README's Update
  section.

### Docs

- The repository is now called "Rex extensions and agent skills".
- Every README is rewritten to be easier to read.
- New pictures: the sidecar with the Reminders tab, the Reminders tab's
  views and list picker, and a diagram of what rex-resume brings back.

## v1.0.1 — 2026-11-22

### rex-resume

- Codex comes back in its conversation, with `codex resume <thread>` in the
  thread's directory, found through the Codex adapter in `agents/`.
- `codex` is on the default program list. Leave it out of `programs` to have
  Codex panes come back as shells.

### Docs

- Every extension and plugin README opens with what it does for you, what
  you get, and a quick way to try it.

## v1.0.0 — 2026-11-22

The first numbered release. It covers everything since the repository
started, on 2026-10-31.

### Renamed

The extensions now start with `rex-`:

| Was | Is now |
| --- | --- |
| cc-sidecar (earlier cc-pane, then changes-pane) | rex-sidecar |
| cc-crab-pond (earlier crab-pond) | rex-crab-pond |
| cc-resume (earlier session-keeper) | rex-resume |

To upgrade, change the `require` lines in `~/.config/rex/init.lua` to the new
names, then run
`pkill -f 'extensions/.*/watcher\.lua'; rex config reload`. Settings files
move with their folders. The sidecar's and crabs' Rex actions are renamed the
same way: `cc_sidecar_view` is now `rex_sidecar_view`. Update any key
bindings you made to them.

### Codex support

- rex-sidecar and rex-crab-pond work with Codex as well as Claude Code,
  through the agent adapters in `agents/`.
- The sidecar reads a Codex thread from Codex's state database and rollout.
  A Codex pane gets every tab, except what Codex doesn't record: no GATE
  box, no PROCESSES box, and OPEN lists only the questions at the end of its
  last reply.
- In the pond, a Codex is a green crab, named after its thread and dressed by
  its reasoning effort.
- See [agents/README.md](agents/README.md) for how a pane's Codex thread is
  found and how to add another agent.

### rex-sidecar

A pane beside each Claude Code or Codex pane, with four tabs:

- **Changes**: the files changed in the last turn, the uncommitted work, or
  the branch or its open pull request, as a list or a folder tree. A click
  opens the diff in a float, highlighted by delta or bat.
- **Info**: a dashboard of boxes styled after
  [Flightdeck](https://github.com/scasella/claude-flightdeck):
  - the model, context, limits and request count;
  - permission checks (GATE) as dotted cells;
  - subagents as lanes on one time axis, newest first;
  - the shells and monitors running now (PROCESSES);
  - open questions;
  - a receipt for the turn, with tests and failed commands;
  - a session log.
- **Artifacts**: the documents, PRs (by title), Jira issues (by title), links
  and files the agent's replies mention, the newest 10 per section. The fzf
  Search Panel lists all of them.
- **Tasks**: the day's work from Google Tasks or Apple Reminders, hidden
  until you show it.

The tabs are plugins: you can show, hide and reorder them, and add your own.
Heavy work runs in the background, so keys and clicks don't wait. Very long
transcript lines are read without stalling.

### rex-crab-pond

- One animated crab per agent, subagent, background job and program in the
  tab, along the bottom of the tab.
- A build crab's hard hat takes its program's brand colour.

### rex-resume

- Brings Claude Code conversations back after the Rex server restarts.
- Also brings back other programs, set in `settings.json`, in one of three
  modes:
  - `allow_name`: listed programs, by name only;
  - `allow_full`: listed programs, with their arguments (the default);
  - `any_full`: any program, with its arguments.

### Skills

- **rex-view 0.5.1**: Claude shows images, Markdown and source code in a
  floating pane. Markdown uses the full width, and short files are drawn from
  the top.
- **sidecar-task-list 0.1.0**: Claude adds the work you start to the sidecar's
  Tasks tab and reports it done for you to confirm.

### Fixes

- Claude and Codex are found whatever the case of the command that started
  them, such as `Claude`.
- Team agents that never get a finished flag show as idle after 5 minutes,
  not as running.

### Thanks

Thanks to Timofei Bogoliubov (Tasks tab, tab plugins, long transcript lines,
brand-coloured hard hats) and Tal Friedman (agent adapters and Codex
support).
