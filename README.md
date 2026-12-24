![RaptorPack: a better home for coding agents](docs/header.png)

# RaptorPack

One program that makes the [Rex](https://www.superlogical.com) terminal a
better home for coding agents on macOS. It works with
[Claude Code](https://claude.com/claude-code),
[Codex](https://github.com/openai/codex), the
[Antigravity CLI](https://github.com/google-antigravity/antigravity-cli) (`agy`),
[Pi](https://github.com/badlogic/pi-mono), [OpenCode](https://opencode.ai) and
Cursor's CLI (`cursor-agent`).

> [!IMPORTANT]
> **RaptorPack 2.5 needs Rex Server 1.1 or later.** On an older one, setup
> leaves the Rex plugin out and tells you to update Rex.
>
> **Still on rex-extensions 1.x?** RaptorPack replaces all of it, and setup can
> copy your settings, tasks and chats. See
> [Coming from rex-extensions 1.x](#coming-from-rex-extensions-1x).

- **See what your agents did.** A side pane in each tab shows its agents, the
  files they changed and a live view of the selected one's work.
- **Let agents talk.** The agents in a tab ask each other questions and answer
  them, and one agent can run another in a pane you can watch.
- **Watch everything at once.** The Agent Dashboard shows every agent in Rex,
  the ones that need you first.
- **Restart without losing your place.** After a restart of Rex Server, your
  agents come back with their conversations, and programs such as nvim with
  their files.
- **Keep your day in view.** Your Google Tasks or Apple Reminders sit in the
  same pane, and your agents can add tasks and complete them.

| Type | Name | What you get |
| --- | --- | --- |
| Program | [RaptorPack](#the-sidecar) | The sidecar with its Changes, Tasks and Reminders tabs, the agents' conversation, Hub (one agent runs another in a pane you can watch), the Agent Dashboard, the crab pond, and your agents back after a restart |
| Claude Code plugin | [`raptorpack`](#claude-code-plugins) | Brainstorm, plan, run plans with parallel subagents, review PRs, cut releases and hold agent councils |
| Claude Code plugin | [`raptorpack-task-list`](#claude-code-plugins) | Keeps your task list in step with the work you do with Claude |
| Claude Code plugin | [`raptorpack-skill-eval`](#claude-code-plugins) | Adds one short line naming the skills that match your prompt |

**Contents:** [Install](#install) · [First run](#first-run) ·
[The sidecar](#the-sidecar) · [Tabs](#tabs) · [Crab pond](#crab-pond) ·
[After a restart](#after-a-restart-of-rex-server) ·
[Talking](#talking) · [Hub](#hub) · [Dashboard](#agent-dashboard) ·
[Tasks](#tasks-and-reminders) · [Settings](#settings) ·
[Claude Code plugins](#claude-code-plugins) ·
[Coming from 1.x](#coming-from-rex-extensions-1x) · [Update](#update) ·
[Troubleshooting](#troubleshooting) · [Privacy](#privacy) ·
[Uninstall](#uninstall) · [Repository layout](#repository-layout) ·
[Tests](#tests) · [Changelog](CHANGELOG.md) · [License](#license)

## Install

```sh
brew install evgeny-golubev/tap/raptorpack
raptorpack setup
```

RaptorPack isn't signed by Apple, so macOS would refuse to open it. The
Homebrew cask removes the quarantine mark from the `raptorpack` binary when it
installs it. If you download the binary yourself from the
[releases](https://github.com/evgeny-golubev/raptorpack/releases), run
`xattr -d com.apple.quarantine raptorpack` once.

**Requirements:**

- macOS on Apple silicon or Intel.
- Rex Server 1.1 or later.
- The CLI of each agent you use. The hooks for Claude Code need Claude Code
  2.1.69 or later.
- For OpenCode: RaptorPack reads sessions from OpenCode 2 on, but the hooks
  work with OpenCode 1 only, so OpenCode 2 gets questions as a typed line.

Optional tools, for the features that use them:

| For | You need |
| --- | --- |
| Pull requests in the Changes tab | [`gh`](https://cli.github.com), signed in (`brew install gh`, `gh auth login`) |
| The RaptorPack plugin for Claude Code | `git`, `jq` and the reviewer agent's CLI; `gh` signed in for review-pr and release |

## First run

`raptorpack setup` lists what it can install, and you turn each item on or
off. Then it shows what will change and asks before it writes anything. It
backs up each file of yours the first time it changes it.

| Item | What it installs |
| --- | --- |
| `rex-plugin` | The Rex plugin in `~/.config/rex/extensions/raptorpack/`, and a marked block in `~/.config/rex/init.lua` that loads it. It starts the daemon, draws the sidecar, the Dashboard and the pond, and adds the palette actions |
| `hooks-claude`, `hooks-codex`, `hooks-agy`, `hooks-pi`, `hooks-opencode` | The agents' hooks, so a question from another agent reaches them |
| `statusline-claude`, `statusline-agy` | A status line that gives the sidecar the model, context and limits. With a status line of your own, setup shows the one line to add to it |
| `pi-status` | A Pi extension that tells Rex and the sidecar Pi's session and state |
| `skills-codex`, `skills-agy`, `skills-pi`, `skills-opencode`, `skills-cursor` | The raptorpack-chat and raptorpack-hub skills, which teach the agent to talk and to use Hub |
| `bin-link` | A link to `raptorpack` in `~/.local/bin`. It's listed only when your login shell doesn't find this `raptorpack` by itself |
| `claude-plugin` | The RaptorPack plugin for Claude Code, through `claude plugin`. Off until you choose it |
| `switch-from-1x`, `switch-from-3` | They turn off the lines in `init.lua` that load 1.x or RaptorPack 3. Listed only when there are such lines, see [Coming from 1.x](#coming-from-rex-extensions-1x) |

- `raptorpack setup --dry-run` only shows the changes.
- `raptorpack setup --only hooks-codex,skills-codex` installs just the items
  you name.
- `raptorpack setup --yes` asks nothing. It installs everything but
  `claude-plugin`, and leaves an item that you edited alone.

Setup has Rex load the plugin itself, so you don't need to run
`rex config reload`. If Rex doesn't answer, setup tells you to run it. Its
"Next steps" list what is left for you, such as trusting the Codex hooks with
`/hooks` in Codex. Restart any running agents so they get their hooks.

`raptorpack doctor` checks the installation and says how to fix what it
finds. It's in the palette too, as **RaptorPack: Doctor**. `raptorpack status`
shows the daemon, Rex and the agents.

## The sidecar

The sidecar is a pane on the right of each tab that runs an agent in a
split. It opens by itself and closes when the tab's last agent exits. If you
close it, it stays closed until the tab has no agent. To open or close it
yourself, run **RaptorPack: Toggle Sidecar** from the palette, or
`raptorpack sidecar toggle`.

![The sidecar with made-up data. Session: the tab's header, MEMBERS with claude-1, codex-1 and agy-1, CHAT with a held request, the main box, GATE, AGENTS with own subagents and an external codex run, OPEN, the last turn and the LOG. Next to it, Changes on a pull request](docs/sidecar.png)

**Session** is the first tab. The top line has the time, the repository and
how many agents need you, work or are idle. Below it are these boxes, and a
box with nothing to show is left out:

| Box | What it shows |
| --- | --- |
| MEMBERS | The tab's agents with their names, such as `claude-1`, when there are two or more: the model, the state, how full the context is, and `?2` for two open questions to it |
| Main box | The selected agent: its model, session title, branch, effort, context and limits |
| GATE | Claude's permission checks: allowed, by the classifier, by you, or denied |
| PLAN | The plan file in `docs/plans/` that Claude runs, with its tasks |
| AGENTS | Subagents, and the Hub runs that the agent started (`↗`), on a timeline |
| OPEN | What waits for you: requests that the agent left to you, its own questions, and its unfinished tasks |
| CHAT | The newest lines of the tab's conversation. `Dashboard ↗` in its title opens the [Agent Dashboard](#agent-dashboard) |
| Last turn, LOG | How long the turn took, its edits, errors and tests, and a log of the session |

The selected agent follows the pane you focus. What each agent records
differs, and only Claude has GATE. [agents/README.md](agents/README.md) has the
details.

| Key | What it does |
| --- | --- |
| `↑` `↓` | Select an agent without leaving the sidecar, then its Hub runs in AGENTS and its requests in OPEN |
| `Enter` | Go to the selected agent's pane, show or minimize the selected Hub run, or answer the selected request |
| `x` | Stop the selected Hub run, or cancel the selected request |
| `[` `]` and `z` | Go to the box above or below, and fold it |
| `PgUp` `PgDn` `Home` `End` | Scroll, as the wheel does |
| `Tab` `Shift+Tab` | The next or previous tab |
| `,` | Open or close the [settings](#settings). `Esc` closes them too |

The mouse works too. Click a box's title to fold it, an agent to go to its
pane, a Hub run to show it, a request to answer it, a tab to open it, or the
`⚙` for the settings.

## Tabs

The sidecar has three more tabs. All three are off until you turn them on in
the settings (`,`) or with a command:

```sh
raptorpack settings set plugins.changes on
raptorpack settings set plugins.tasks on
raptorpack settings set plugins.reminders on
```

- **Changes:** the files that the selected agent changed in its last turn, the
  uncommitted work, or the branch or its pull request. `←` and `→` switch
  between them, and `t` switches between a list and a folder tree. `Enter` or a
  click on a file opens its diff in a split beside the sidecar.
- **Tasks** and **Reminders:** see [Tasks and Reminders](#tasks-and-reminders).

**Custom plugins are gone.** The plugins that you could write for RaptorPack
2.0 don't run in 2.5, and nothing replaces them. Their files stay where they
are. [How they worked in 2.0 →](https://github.com/evgeny-golubev/raptorpack/blob/v2.0.0/docs/raptorpack/plugins.md)

## Crab pond

The tab's agents at a glance. A strip along the bottom of each tab with an
agent draws one crab for each agent, and a crab for each subagent that the
selected agent runs. Click an agent's crab to go to its pane.

![The Crabs strip with made-up crabs: claude-1 and two subagents, codex-1, agy-1, pi-1, opencode-1 and a sleeping shell in another pane](docs/pond.png)

- With auto-show on (the default), the strip opens when the tab gets its first
  agent, and closes after the last one exits. If you close the strip, it stays
  closed until the tab has no agent.
- To open or close the strip yourself, even in a tab without an agent, run
  **RaptorPack: Toggle Pond** from the palette, or `raptorpack pond toggle`.
- To turn auto-show off, use "Pond auto-show" in the [settings](#settings), or
  `raptorpack settings set pond.auto_show off`.
- A tab that still has the 1.x pond's strip doesn't get a second one.

**Reading the crabs.** The first crab is the agent that the sidecar shows. Then
come its running subagents, and then the tab's other agents. An agent's crab
has its name and model. A subagent's has its task, its type and how long it has
run.

| You see | It means |
| --- | --- |
| Bobbing, stepping and waving | A working agent, or a running subagent |
| Faded and still, with a blink now and then | An agent that doesn't work now: it's idle, or it waits for you |
| `×2` after the name | Two crabs that look the same, drawn as one, with the longer time |
| A grey crab with `+3` | Three more crabs that don't fit |

A crab has its agent's colour, as in the sidecar, and a subagent a lighter
one. Its outfit tells more:

- **Claude** dresses by its model and effort. Fable is a wizard, Sonnet a
  musician and Haiku a gardener. Opus is a scientist (max), painter (xhigh),
  crown (high), ninja (low) or cowboy (any other effort).
- **Other agents** dress by effort: a scientist for high, xhigh or max, a ninja
  for low or minimal, and a robot otherwise.
- **A subagent's** outfit comes from the first word of its type or task that
  names a job, such as an explorer for "search", a magnifying glass for
  "review" or a hard hat for "test". Without such a word it gets one at
  random, and keeps it. The word lists are in `lua/raptorpack/pond_scene.lua`.

A taller strip wraps the crabs onto more rows. Unlike the 1.x pond, this one
draws no shells, programs or background jobs.

## After a restart of Rex Server

Rex brings back your tabs and splits after a restart, an update or a crash,
but the panes are plain shells again. RaptorPack types the right command into
each of them. In 1.x this was rex-resume.

| Was running | What RaptorPack types |
| --- | --- |
| Claude Code | `claude --resume <session>` |
| Codex | `codex resume <session>` |
| Antigravity CLI | `agy --conversation <conversation>` |
| Pi | `pi --session <file>` |
| OpenCode | `opencode --session <session>` |
| Cursor | `cursor-agent --resume <chat>` |
| nvim, less, htop, ssh and others | The same command, such as `nvim src/app.lua` |
| A shell | Only a `cd`, when the folder differs |

An agent without a conversation yet starts anew. A pane where something
already runs is left alone. Hub partners come back too, but the
[Hub](#hub) opens those itself.

It's on by default. Two [settings](#settings) change it:

- **Resume after a Rex restart** (`resume.enabled`) turns it on or off.
- **Resume programs** (`resume.mode`) says which programs come back. Agents
  come back in every mode.

| `resume.mode` | What comes back |
| --- | --- |
| `allow_full` (default) | nvim, vim, vi, nano, less, man, htop, btop, top, watch, lazygit, tig, k9s and ssh, with their arguments |
| `allow_name` | The same programs, by name only. Their arguments are never read |
| `any_full` | Any program, with its arguments |

**Arguments are saved as plain text** in
`~/.local/state/raptorpack/resume.json`, which only you can read. With
`any_full` that includes a token on a command line. Arguments with quotes, `$`,
`*` or other shell characters aren't typed back, and the program then starts by
name only.

**Good to know:**

- A program starts again as it was started, not as you left it. nvim opens its
  file, but not its other buffers or undo history.
- Codex comes back without `--no-daemon`. To have it talk with the other
  agents, close it and run `codex resume --no-daemon`, see [Talking](#talking).
- RaptorPack types only in the first 5 minutes after Rex starts. If its daemon
  restarts in that time and Rex restarts once more, commands that weren't typed
  yet are lost.
- It clears what you typed at the prompt before it types. A half-typed command
  with an open quote isn't cleared, so the command is added to it.
- This is tested with zsh and bash, but not with fish.
- With sidecar auto-show off, a sidecar that you opened by hand closes after
  the restart.

## Talking

The agents in a tab have names, such as `claude-1` and `codex-1`, and talk in
threads that every agent in the tab can read. A question is tracked until it
is answered:

```sh
raptorpack who                                 # the tab's agents, and which one you are
raptorpack ask codex-1 "Review the diff" --wait 60
raptorpack answer 42 "Looks good"
raptorpack say "I'm on the import now"         # a note that wakes nobody
raptorpack read                                # the newest threads
```

Agents run these commands themselves. The raptorpack-chat skill teaches them
how. A question reaches its agent through the agent's hooks, or as one typed
line when the agent is idle and you aren't in its pane. An agent can also
`hold` a question for you: it then shows in OPEN, where you answer it with
`Enter`. Text from another agent is always marked as coming from that agent,
never from you. A question expires after 24 hours.

- Install the hooks with `raptorpack setup`. Codex runs its hooks only once you
  trust them with `/hooks`.
- Codex's and agy's sandboxes don't let a command reach RaptorPack, so the
  agent asks you before each `raptorpack` command.
- Start Codex as `codex --no-daemon`. A plain `codex` runs its hooks and
  commands outside its pane, so RaptorPack can't tell which agent is asking,
  and a question reaches it only as a typed line.

## Hub

With Hub, one agent runs another in a minimized float (a floating pane) in
the same tab, where you can open and watch it, instead of in a shell command
you can't see:

```sh
raptorpack hub run codex "Review the last commit" --wait 600
```

- A **oneshot** (the default) does its task and ends. Its answer is saved for
  7 days, and `raptorpack hub read ID` prints it.
- An **interactive** run stays until it's stopped. A **partner** stays until
  you close it, and comes back after a restart of Rex Server. Both join the
  tab's conversation.
- The sidecar shows the runs in AGENTS, under the agent that started them.
  `Enter` or a click shows or minimizes a run's float, and `x` stops the
  selected one. While a run goes on, its agent is in MEMBERS too.
- `raptorpack hub` has `send`, `status`, `toggle`, `dock`, `float` and `stop`
  for the rest. The palette has **RaptorPack: Hub Run Agent** and actions to
  send to, show, stop, dock and float a run.

The raptorpack-hub skill tells your agent to use Hub when you ask it to consult
another agent ("ask codex to review this"). `raptorpack hub run --help` lists
the options.

## Agent Dashboard

Every agent in Rex on one screen, grouped by tab, the ones that need you
first, with each tab's CHAT and the last hour's prompts. Pick one and press
`Enter` to go to it.

![The Agent Dashboard with made-up data: TABS on the left, the agents by state with their cards in their own colours, the CHAT thread with a held request, and LAST ACTIVITY](docs/dashboard.png)

Open it with **RaptorPack: Agent Dashboard** in the palette,
`raptorpack dashboard`, or `Dashboard` in the sidecar's CHAT. It opens as a
float, or with `--tab` in a tab of its own; the [settings](#settings) choose
which one is the default.

## Tasks and Reminders

Two sidecar tabs show the day's work: **Tasks** from Google Tasks, and
**Reminders** from Apple Reminders. Tasks are rated A, B and C, with estimates
and a daily review. The tasks stay with Google or Apple, so your lists still
work in their own apps.

![The Reminders tab with made-up tasks: Now with the next task, today's progress and an agent's report waiting in Attention](docs/reminders.png)

```sh
raptorpack setup --only plugin-tasks       # Google Tasks
raptorpack setup --only plugin-reminders   # Apple Reminders
```

Reminders needs no more setup: macOS asks once for access. Google Tasks needs
a Google client of your own, about 10 minutes, once. A client and sign-in from
1.x still work. Agents reach your lists with `raptorpack plugin call tasks
list`, `add` and `report_done`; a report waits for you to confirm it.
[Setup, views and keys →](docs/raptorpack/tasks.md)

## Settings

Press `,` or click the `⚙` in the sidecar, or run **RaptorPack: Settings** from the palette:

- whether sidecars open by themselves (also `raptorpack sidecar auto-show on|off`)
- the sidecar's width
- the plugins: turn them on and off, and move them
- whether the crab pond opens by itself, in the Crabs box while the pond is on
- whether the Dashboard opens as a float or in a tab

Each change is saved at once to `~/.config/raptorpack/config.toml`, which you
can also edit by hand. The keys are in the
[design](docs/raptorpack/design.md#files).

## Claude Code plugins

Installed from this repository's marketplace, `raptorpack`:

```sh
claude plugin marketplace add evgeny-golubev/raptorpack
claude plugin install raptorpack@raptorpack
claude plugin install raptorpack-task-list@raptorpack
claude plugin install raptorpack-skill-eval@raptorpack
```

Then restart Claude Code, or run `/reload-plugins` in it.
`raptorpack setup --only claude-plugin` installs the RaptorPack plugin the same
way. In 1.x and up to 2.0.0-beta.3 the marketplace was called
`rex-extensions` (see [Coming from 1.x](#coming-from-rex-extensions-1x)).

- **raptorpack:** eight skills. Brainstorm a design, write a plan, run it with
  parallel subagents and one commit per task, review a PR in your voice, cut a
  GitHub release, and have a council of agents debate a question. The other
  two, raptorpack-hub and raptorpack-chat, run agents in Hub and talk with the
  tab's other agents. External reviews go to the agent you pick, in a Hub
  pane. [Details →](plugins/raptorpack/README.md)
- **raptorpack-task-list:** when you start work with Claude, it adds the work
  to your task list, or finds the task there. When the work is done, Claude
  reports it, and you confirm with one key in the sidecar. Ask Claude "set up
  the sidecar Tasks tab". [Details →](plugins/raptorpack-task-list/README.md)
- **raptorpack-skill-eval:** before Claude answers, it names the skills that match
  your prompt, in one line. [Details →](plugins/raptorpack-skill-eval/README.md)

## Coming from rex-extensions 1.x

RaptorPack replaces rex-sidecar, rex-flow and rex-hub, and its pond plugin
replaces rex-crab-pond. rex-resume is gone in 2.0, with nothing in its place.
If you need it, stay on 1.x.

**Steps.** Install RaptorPack, import your 1.x state, and load the Rex plugin:

```sh
brew install evgeny-golubev/tap/raptorpack
raptorpack setup --import
rex config reload
```

Then restart any running agents so they get their hooks and can talk.

A plain `raptorpack setup` finds 1.x too, and asks whether to copy from it.
`--dry-run` lists what it would copy. The daemon stops while it copies, and
starts again afterwards.

**What is copied:**

- Auto-show, the tabs you showed and their order, the Changes tree setting and
  its folded folders, and "don't offer leaf again".
- The Tasks and Reminders state, such as reports and the daily review. Your
  Google sign-in is in the Keychain, where RaptorPack finds it.
- The agents' chats, as closed threads of their tab, with their replies and
  names. `raptorpack read --thread t7` shows one.
- The crab pond's auto-show, when it's off.

A setting you already have in RaptorPack is never overwritten. Each part is
copied only once, so after a failure you can run it again, and it copies only
what is left.

**What stays.** The 1.x files are only read, and nothing of 1.x is deleted.
The item `switch-from-1x` comments out the 1.x lines in `init.lua`
(`require("extensions.rex-sidecar")`, `rex-flow`, `rex-hub` and `rex-resume`)
with a `-- raptorpack:off` mark. The item `plugin-pond` does the same for the
rex-crab-pond line. `raptorpack uninstall` puts the lines back. Once no 1.x
line is active, the Rex plugin also defines the 1.x action names (`hub_*`,
`tasks_*`, `rex_sidecar_*`) and keys, so your bindings keep working. The
`chat_*` actions are gone.

**The Claude Code plugins.** The marketplace `rex-extensions` is now
`raptorpack`, and rex-flow, rex-sidecar-task-list and rex-skill-eval are now
raptorpack, raptorpack-task-list and raptorpack-skill-eval. The item
`claude-plugin` removes the old marketplace, adds it again as `raptorpack`,
and installs the plugins you had under their new names, with their options.

**The 1.x watchers.** After `rex config reload`, the 1.x sidecar and rex-flow
watchers keep running until Rex Server restarts. To stop only those two now:

```sh
pkill -f '/rex --autostart=false do --all .*/\.config/rex/extensions/rex-(sidecar|flow)/watcher\.lua$'
```

The same goes for the crab watcher once `plugin-pond` is on, and 1.x crab
panes that are open stay until you close them. To stop the watcher now:

```sh
pkill -f '/rex --autostart=false do --all .*/\.config/rex/extensions/rex-crab-pond/watcher\.lua$'
```

**If you ran `git pull` on `main`.** Your checkout in
`~/.config/rex/extensions` now holds RaptorPack's repository, which has none of
the 1.x extensions: rex-sidecar, rex-flow, rex-hub, rex-crab-pond and
rex-resume are gone. Each `require("extensions.rex-…")` line still active in
`init.lua` then fails. Run `raptorpack setup` to switch them off, or stay on
1.x as below. Your 1.x settings and state stay in the checkout, where
`raptorpack setup --import` reads them. 1.x watchers that are still running
can't open their panes any more. Stop them with the `pkill` commands above.
The `rex_crab_pond_*` actions are gone. The pond plugin has
`raptorpack_pond_toggle` and `raptorpack_pond_auto_show` instead.

**Staying on 1.x.** Tag `v1.10.0` and branch `v1` keep the old extensions. If
you ran `raptorpack setup`, run `raptorpack uninstall` first, which puts the
1.x lines back. Then put the checkout on `v1`, and restart the watchers:

```sh
git -C ~/.config/rex/extensions fetch
git -C ~/.config/rex/extensions checkout v1
pkill -f 'extensions/.*/watcher\.lua'; rex config reload
```

Put the Claude Code marketplace on `v1` too, and install its plugins again.
Setup's Claude Code item renamed the marketplace to `raptorpack`, so remove
whichever of the two you have; the other one says it's not found:

```sh
claude plugin marketplace remove raptorpack
claude plugin marketplace remove rex-extensions
claude plugin marketplace add https://github.com/evgeny-golubev/raptorpack.git#v1
claude plugin install rex-flow@rex-extensions
claude plugin install rex-sidecar-task-list@rex-extensions
claude plugin install rex-skill-eval@rex-extensions
```

## Update

```sh
raptorpack update
```

If Homebrew installed RaptorPack, this runs `brew upgrade raptorpack`.
Otherwise it downloads the latest release and checks its checksum. Then the
new version refreshes what setup installed, asks about files you edited, and
replaces the daemon. Hub agents keep running.

- On the latest version, `raptorpack update` only does that refresh. This
  finishes an update that stopped midway, or a `brew upgrade` you ran
  yourself.
- `raptorpack update --check` only says what's new.
- After an update, open sidecars name both versions. Close them and open them
  again.
- A beta, such as `2.0.0-beta.1`, updates only through Homebrew. Without a
  newer version, it refreshes nothing.

The Claude Code plugins:

```sh
claude plugin marketplace update raptorpack
claude plugin update raptorpack@raptorpack
```

## Troubleshooting

Start with `raptorpack doctor`. It says what is broken and how to fix it.

| Symptom | What to check |
| --- | --- |
| No sidecar appears | Run `raptorpack doctor`, which checks the Rex plugin and the daemon, and do what it says. The agent must run in a split, not a float. Check auto-show in the settings, or run **RaptorPack: Toggle Sidecar** |
| A pane says it's another version | It's from before an update. Close it and open it again |
| An agent doesn't get questions | Restart it after setup. In Codex, trust the hooks with `/hooks`, and start it as `codex --no-daemon` |
| "Run the same command again outside the sandbox" | Codex or agy ran the command in its sandbox. Allow it to run outside |
| Claude or agy has no context or limits | Install `statusline-claude` or `statusline-agy`, or add the line that setup shows to your own status line |
| Tasks or Reminders is missing | Both are off at first. Turn them on with `,`, then see [tasks.md](docs/raptorpack/tasks.md) |
| No crab pond | It's off at first: `raptorpack plugin enable pond`. Check auto-show in the settings, or run **RaptorPack: Toggle Crabs Pane**. A tab with the 1.x pond's strip gets none, so switch 1.x off with `raptorpack setup` |

RaptorPack's log is `~/.local/state/raptorpack/raptorpack.log`.

## Privacy

RaptorPack runs on your Mac and reads local files: the agents' own sessions,
transcripts and databases (read only), the list of running programs and Rex's
state. No AI is involved, apart from the agents you run.

**What it keeps, and where:**

| What | Where |
| --- | --- |
| Settings and installed plugins | `~/.config/raptorpack/` |
| The conversations and Hub runs | `~/.local/state/raptorpack/raptorpack.db`. A thread is deleted 30 days after its last change, and a Hub run with its files in `hub/` 7 days after it ends. Chats copied from 1.x are kept |
| Copies of OpenCode's and Cursor's messages | `~/.local/state/raptorpack/transcripts/`, deleted after 30 days unchanged |
| The log, folds and open panes, and plugins' data | `~/.local/state/raptorpack/` |
| What setup installed, with its checksums | `~/.local/state/raptorpack/installed.json` |
| A backup of each file setup changed | `<file>.raptorpack-backup` beside it, deleted by `uninstall` when the file is the same again |
| Claude's and agy's status line input | `state/statusline/` in `~/.claude` and `~/.gemini/antigravity-cli`, where 1.x keeps it |
| The Google client and sign-in | The macOS Keychain, service `google-tasks-client` |

The state folder is readable only by you.

**What leaves your Mac.** Nothing, except what you turn on or run:

- The Tasks tab talks to Google's Tasks API. Reminders stay on your Mac, apart
  from Apple's own sync.
- The Changes tab asks GitHub about the branch's pull request through `gh`.
- `raptorpack update` downloads from GitHub, or runs `brew upgrade`. Installing
  leaf runs Homebrew, `plugin install` with a git URL runs `git clone`, and
  the `claude-plugin` item runs `claude plugin`.
- `ask`, `hub run` and the RaptorPack plugin's skills hand your text to the agents you
  choose, and each talks to its own provider.

The sidecar masks credentials as `•••` in most of what it shows. It finds
them by a name, such as `password=`, or by their look, such as a bearer token,
so a secret with neither can still show.
[The full list →](docs/raptorpack/design.md#sidecar) A sidecar plugin runs
with your permissions, with no sandbox.

## Uninstall

```sh
raptorpack uninstall
rex config reload
brew uninstall raptorpack
```

`raptorpack uninstall` stops the daemon and removes what setup installed:
the Rex plugin, the hooks, status lines, skills and the RaptorPack plugin for
Claude Code. It restores the files it changed, and puts back the 1.x lines
that `switch-from-1x` and `plugin-pond` commented out. If your
`~/.config/rex/extensions` checkout is on `main`, those lines fail there, so
delete them or put the checkout on `v1`.

It keeps your settings, conversations and installed plugins, and the plugins
you turned on, such as Changes, Tasks, Reminders and the pond, stay on.
`raptorpack uninstall --purge` also deletes the settings and the state. The
plugins you installed stay even then.

Two things always stay, since 1.x uses them too: the status line input saved
in the agents' folders, and the Google client and sign-in in the Keychain. To
remove the sign-in:

```sh
security delete-generic-password -s google-tasks-client -a refresh_token
security delete-generic-password -s google-tasks-client -a client
```

## Repository layout

```text
cmd/raptorpack/                   the program's entry point
internal/                         RaptorPack, in Go
lua/raptorpack/                   the Rex plugin in Lua: the sidecar block
testdata/snap/                    snapshot fixtures that Go and Lua share
tools/                            the tests on a throwaway Rex Server
assets/                           files the binary embeds: the Rex plugin, hooks
agents/                           notes on each agent, and the Pi and agy files 1.x users linked
.claude-plugin/marketplace.json   the Claude Code plugin marketplace
plugins/                          the Claude Code plugins
docs/raptorpack/                  the design, and guides for plugins, tasks and development
docs/                             pictures
```

## Tests

```sh
make check
```

It runs `go vet`, `golangci-lint`, the Go tests, the Lua lint, the RaptorPack
plugin's test and, when Node is installed, the tests of the Pi and OpenCode
hook files. The tests never reach the real Rex, your home folder, an agent CLI or the network.
[Developing RaptorPack →](docs/raptorpack/developing.md)

`make check-server` and `make check-e2e` run the Lua tests and an end-to-end
run on a throwaway Rex Server 1.1, never yours. A few tests run by hand, from
the repository root:

```sh
node --experimental-strip-types agents/pi-rex-status.test.ts
sh plugins/raptorpack-skill-eval/test.sh
```

## License

MIT. The crab art is redrawn after
[crab-band](https://github.com/MaxHarfen/crab-band) (MIT); see
[LICENSE](LICENSE).
