![RaptorPack: a better home for coding agents](docs/header.png)

# RaptorPack

One program that makes the [Rex](https://www.superlogical.com) terminal a
better home for coding agents on macOS. It works with
[Claude Code](https://claude.com/claude-code),
[Codex](https://github.com/openai/codex), the
[Antigravity CLI](https://github.com/google-antigravity/antigravity-cli) (`agy`),
[Pi](https://github.com/badlogic/pi-mono), [OpenCode](https://opencode.ai) and
Cursor's CLI (`cursor-agent`).

> [!NOTE]
> **RaptorPack 2.5 is in progress on this branch.** The sidecar moves to Lua
> and needs Rex Server 1.1. Until 2.5 is done, much of what this page describes
> is missing here: use the 2.0 release. See
> [design.md](docs/raptorpack/design.md#25-go-daemon-lua-sidecar).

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
> included. Your `require("extensions.rex-…")` lines in `init.lua` then fail.
> Move to RaptorPack as
> [Coming from rex-extensions 1.x](#coming-from-rex-extensions-1x) says, or
> put the checkout back on 1.x:
>
> ```sh
> git -C ~/.config/rex/extensions fetch
> git -C ~/.config/rex/extensions checkout v1
> ```

- **See what your agents did.** A side pane in each tab shows its agents, the
  files they changed and a live view of the selected one's work.
- **Let agents talk.** The agents in a tab ask each other questions and answer
  them, and one agent can run another in a pane you can watch.
- **Watch everything at once.** The Agent Dashboard shows every agent in Rex,
  the ones that need you first.
- **Keep your day in view.** Your Google Tasks or Apple Reminders sit in the
  same pane, and an agent can report work done for you to confirm.

RaptorPack was called rex-extensions until 2.0.0. Coming from 1.x? See
[Coming from rex-extensions 1.x](#coming-from-rex-extensions-1x).

| Type | Name | What you get |
| --- | --- | --- |
| Program | [RaptorPack](#the-sidecar) | The sidecar, the agents' conversation, Hub (one agent runs another in a pane you can watch), the Agent Dashboard, the crab pond strip, and the Changes, Tasks and Reminders tabs |
| Claude Code plugin | [`raptorpack`](#claude-code-plugins) | Brainstorm, plan, run plans with parallel subagents, review PRs, cut releases and hold agent councils |
| Claude Code plugin | [`raptorpack-task-list`](#claude-code-plugins) | Keeps your task list in step with the work you do with Claude |
| Claude Code plugin | [`raptorpack-skill-eval`](#claude-code-plugins) | Adds one short line naming the skills that match your prompt |

**Contents:** [Install](#install) · [First run](#first-run) ·
[The sidecar](#the-sidecar) · [Plugins](#plugins) · [Crab pond](#crab-pond) ·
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

**Upgrading from 2.0.0-beta.3 or earlier?** The Claude Code marketplace and
the agents' skills rex-hub and rex-chat have new names now. Run
`raptorpack setup` to replace the skills, and
`raptorpack setup --only claude-plugin` to replace the marketplace and its
plugins (see [Coming from rex-extensions 1.x](#coming-from-rex-extensions-1x)).

**On 2.0.0-beta.4?** Your Claude Code marketplace follows the branch `v2`,
which stays current, so there is nothing to do.

**Requirements:**

- macOS on Apple silicon or Intel.
- Rex Server 1.0.2 or later. Until Rex Server 1.0.2 is released, use the Rex
  preview build. On Rex Server 1.0.1 everything but typing into panes works
  (see the notice at the top).
- The CLI of each agent you use. The hooks for Claude Code need Claude Code
  2.1.69 or later.
- For OpenCode: RaptorPack reads sessions from OpenCode 2 on, but the hooks
  work with OpenCode 1 only, so OpenCode 2 gets questions as a typed line.

Optional tools, for the features that use them:

| For | You need |
| --- | --- |
| Diffs, Markdown, pictures and documents in a reader | [`leaf`](https://leaf.dipxsy.app) (`brew install deepanshumishraa/tap/leaf`). RaptorPack offers to install it the first time it could use it |
| Highlighted diffs without leaf | [`delta`](https://github.com/dandavison/delta) or [`bat`](https://github.com/sharkdp/bat); else `less` |
| Pull requests in the Changes tab | [`gh`](https://cli.github.com), signed in (`brew install gh`, `gh auth login`) |
| The RaptorPack plugin | `git`, `jq` and the reviewer agent's CLI; `gh` signed in for review-pr and release |

## First run

`raptorpack setup` lists what it can install, and you turn each item on or
off. Before it edits a file, it shows what will change, and it backs up each
file the first time it touches it. `--dry-run` shows the changes without
making them, and `--only <id>,…` installs just the items you name.

| Item | What it installs |
| --- | --- |
| `rex-plugin` | The Rex plugin, `~/.config/rex/raptorpack.lua`, and a marked block in `~/.config/rex/init.lua` that loads it. It starts the daemon and adds the palette actions |
| `hooks-claude`, `hooks-codex`, `hooks-agy`, `hooks-pi`, `hooks-opencode` | The agents' hooks, so a question from another agent reaches them |
| `statusline-claude`, `statusline-agy` | A status line that gives the sidecar the model, context and limits. With a status line of your own, setup shows the one line to add to it |
| `pi-status` | A Pi extension that tells Rex and the sidecar Pi's session and state |
| `skills-codex`, `skills-agy`, `skills-pi`, `skills-opencode`, `skills-cursor` | The raptorpack-chat and raptorpack-hub skills, which teach the agent to talk and to use Hub |
| `plugin-changes`, `plugin-tasks`, `plugin-reminders` | No file: they turn on the Changes, Tasks or Reminders tab. Off until you choose them |
| `plugin-pond` | Turns on the [crab pond](#crab-pond), and comments out the 1.x `require("extensions.rex-crab-pond")` line in `init.lua`. Off until you choose it |
| `claude-plugin` | The RaptorPack plugin for Claude Code, through `claude plugin`. Off until you choose it |
| `switch-from-1x` | Only with 1.x in `init.lua`, see [Coming from 1.x](#coming-from-rex-extensions-1x) |

Then load the Rex plugin, and restart any running agents so they get their
hooks:

```sh
rex config reload
```

Setup never runs `rex config reload` itself. Its last lines list any other
steps, such as trusting the Codex hooks with `/hooks` in Codex.

`raptorpack doctor` checks the installation and says how to fix what it
finds. `raptorpack status` shows the daemon, Rex and the agents.

## The sidecar

The sidecar is a pane on the right of each tab that runs an agent in a
split. It opens by itself and closes when the tab's last agent exits. To open
or close it yourself, run **RaptorPack: Toggle Sidecar** from the palette, or
`raptorpack sidecar toggle`.

![The sidecar with made-up data. Session: the tab's header, MEMBERS with claude-1, codex-1 and agy-1, CHAT with a held request, the main box, GATE, AGENTS with own subagents and an external codex run, OPEN, the last turn and the LOG. Next to it, Changes on a pull request](docs/sidecar.png)

**Session** is the first tab. It shows the tab's agents and their talk, then
the selected agent:

| Box | What it shows |
| --- | --- |
| Header, MEMBERS | The tab and its agents with their names, such as `claude-1`. Click one to pin it, and `Esc` unpins it. Otherwise the selected agent follows the pane you focus |
| CHAT | The newest lines of the tab's threads. Click one to read the whole post |
| Main box | The model, context and limits, and what the agent does now |
| GATE, PLAN | Every permission check, and the agent's plan |
| AGENTS, PROCESSES | Subagents and Hub runs on a timeline, and running shells |
| OPEN | Questions waiting for you, from the agent or from another agent |
| Receipt, LOG | The last turn, and a log of the session |

What each agent records differs. Codex has no GATE history or per-pane
shells, and Pi, OpenCode and Cursor have no GATE history either.
[agents/README.md](agents/README.md) has the details.

`1` to `9`, `Tab`, `←` and `→` change the tab, and `,` or the `⚙` at the
top opens the [settings](#settings). Files, diffs and posts open in a float over the tab.

## Plugins

Every other tab is a plugin. Four plugins are built in, and all four are off
until you turn them on with `,` or `raptorpack setup --only plugin-<name>`:

- **Changes:** the selected agent's files changed in the last turn, the
  uncommitted work, or the branch or its pull request. Click a file to read
  its diff.
- **Tasks** and **Reminders:** see [Tasks and Reminders](#tasks-and-reminders).
- **Pond:** no tab, but a strip of crabs along the bottom of the tab, see
  [Crab pond](#crab-pond).

You can write your own in any language: a folder with a `plugin.toml` and a
program that reads and writes JSON lines. RaptorPack draws the tab, or a strip
like the pond's.

```sh
raptorpack plugin install ./hello
raptorpack plugin enable hello
```

A plugin runs as you, with no sandbox, so install only what you would also run
by hand. [Writing a sidecar plugin →](docs/raptorpack/plugins.md)

## Crab pond

Everything that runs in a tab at a glance. A strip along the bottom of each
tab with an agent draws one crab for each agent, subagent, background job and
program. Click a crab to focus its pane.

![The Crabs strip with made-up crabs: claude-1 and two subagents, codex-1, agy-1, pi-1, opencode-1 and a sleeping shell in another pane](docs/pond.png)

It's off until you turn it on:

```sh
raptorpack setup --only plugin-pond   # or: raptorpack plugin enable pond
```

`raptorpack setup --only plugin-pond` also switches the 1.x rex-crab-pond off
(see [Coming from 1.x](#coming-from-rex-extensions-1x)).
`raptorpack plugin enable pond` doesn't: it turns the pond on, and while the
1.x pond still loads, it tells you to run setup. A tab that still has the 1.x
pond's strip doesn't get a second one.

- With auto-show on (the default), the strip opens when the tab gets its first
  agent, and closes after the last one exits. If you close the strip, it stays
  closed until the tab has no agent.
- To open or close the strip yourself, even in a tab without an agent, run
  **RaptorPack: Toggle Crabs Pane** from the palette, or
  `raptorpack strip toggle`.
- To turn auto-show on or off, use **RaptorPack: Crabs Pane Auto-Show**,
  `raptorpack strip auto-show on|off`, or the Crabs box in the
  [settings](#settings).

**Reading the crabs.** A crab's colour shows what kind of thing it is, its hat
its job, and how it moves its state. Its text is its name, then its model,
type or folder, then how long it has run.

| You see | It means |
| --- | --- |
| Bobbing, stepping and waving | Busy: a working agent, or a running subagent, job or program |
| Faded and still | An agent waiting for you |
| Faded, eyes shut, a drifting `z` | A shell with nothing running (`✓ zzz` after a command that worked), or an agent's shell that only sleeps (`waiting`) |
| On fire, with `exit 2!` | The shell's last command failed with that code |

The first crab is the tab's main agent: the focused agent pane, or the last
one that had focus. Agents and their subagents wear their agent's colours, as
in the sidecar. Their outfits:

- **Claude** dresses by its model and effort. Fable is a wizard, Sonnet a
  musician and Haiku a gardener. Opus is a scientist (max), painter (xhigh),
  crown (high), ninja (low) or cowboy (any other effort).
- **Other agents** dress by effort: a scientist for high or xhigh, a ninja for
  low or minimal, and a robot otherwise.
- **A subagent's** outfit comes from the first word of its type or task that
  names a job, such as an explorer for "search", a magnifying glass for
  "review" or a hard hat for "test". The word lists are in
  `internal/plugins/pond/outfits.go`.

Programs in the tab's panes, and an agent's background jobs, take the colour
of their kind:

| Colour | Kind | Outfit | Such as |
| --- | --- | --- | --- |
| Sky blue | Monitor | Magnifying glass | A Claude Monitor, named by its description, or a running `tail` |
| Blue | Editor | Sunglasses and a screen | nvim, vim, helix, zed |
| Red | Git | Flag | git, gh, lazygit, jj |
| Yellow | Build or test | Hard hat and wrench, the hat in the program's brand colour if it has one | go, cargo, make, npm, bun, python |
| Violet | Server | Server rack | docker, kubectl, psql, terraform, and any pane listening on a port, which shows the port (`:3000`) |
| Purple | Remote | Diving mask | ssh, mosh, rsync |
| Teal | Agent CLI | Robot antenna | gemini, aider, goose, or an agent that another agent runs |
| Green | Anything else | None | |
| Grey | Shell | Nightcap | zsh, bash, fish |

Same crabs merge into one with a count, such as `docker ×2`, and show the
longest uptime. Sleeping crabs go last. A taller pane wraps the crabs onto
more rows. When they still don't fit, a grey crab with `+N` counts the rest.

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
line when the agent is idle and you aren't typing in its pane. An agent can
also `hold` a question for you: it then shows in OPEN, where you answer it.
Text from another agent is always marked as coming from that agent, never
from you. A question expires after 24 hours.

- Install the hooks with `raptorpack setup`. Codex runs its hooks only once you
  trust them with `/hooks`.
- Codex's and agy's sandboxes don't let a command reach RaptorPack, so the
  agent asks you before each `raptorpack` command.
- Start Codex as `codex --no-daemon`. A plain `codex` runs its commands outside
  its pane, so RaptorPack can't tell which agent is asking.

## Hub

With Hub, one agent runs another in a minimized float (a floating pane) in
the same tab, where you can open and watch it, instead of in a shell command
you can't see:

```sh
raptorpack hub run codex "Review the last commit" --wait 600
```

- A **oneshot** (the default) does its task and ends. Its answer is saved,
  and `raptorpack hub read ID` prints it.
- An **interactive** run stays until it's stopped. A **partner** stays until
  you close it, and comes back after Rex restarts. Both join the tab's
  conversation.
- The sidecar shows partners in MEMBERS and the other runs in AGENTS, with
  buttons to open, stop, dock and float them.
- `hub send`, `status`, `toggle`, `dock`, `float` and `stop` do the rest. The
  palette has **RaptorPack: Hub Run Agent** and the other Hub actions.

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
