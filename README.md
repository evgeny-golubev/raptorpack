![RaptorPack: a better home for coding agents](docs/header.png)

# RaptorPack

One program that makes the [Rex](https://www.superlogical.com) terminal a
better home for coding agents on macOS. It works with
[Claude Code](https://claude.com/claude-code),
[Codex](https://github.com/openai/codex), the
[Antigravity CLI](https://github.com/google-antigravity/antigravity-cli) (`agy`),
[Pi](https://github.com/badlogic/pi-mono), [OpenCode](https://opencode.ai) and
[Grok](https://docs.grok.com/build/overview) (`grok`), which replaces Cursor's CLI.

> [!IMPORTANT]
> **RaptorPack 2.9.1 needs Rex Server 1.1.0-preview.5 or later,** which isn't in a stable Rex
> yet. Rex for Mac 1.0.2 has Rex Server 1.0.1. `rex server status` shows your version.
>
> - **On the stable Rex, use RaptorPack 2.0.0.**
>   [How to install it](#on-the-stable-rex-raptorpack-200). Homebrew installs the newest.
> - **For 2.9.1,** choose the Snapshot channel in Rex's settings. On an older server, setup
>   leaves the Rex plugin out and tells you to update Rex.
>
> **Still on rex-extensions 1.x?** `main` is RaptorPack now, so a `git pull` in
> `~/.config/rex/extensions` removes the 1.x extensions. The branch `v1` keeps them.
> [Move to RaptorPack, or stay on 1.x](#coming-from-rex-extensions-1x).
>
> **On RaptorPack 2.0?** See [Coming from 2.0](#coming-from-20).

- **See what your agents did.** A side pane in each tab shows its agents, the
  files they changed and a live view of the selected one's work.
- **Let agents talk.** The agents in a tab ask each other questions and answer
  them, and one agent can run another in a pane you can watch.
- **Watch everything at once.** The Agent Dashboard shows every agent in Rex,
  the ones that need you first.
- **Answer without leaving your pane.** When Claude asks you something, you answer
  in a float. Or let [Autopilot](#autopilot) take what Claude recommends.
- **Have work done while you're away.** A routine is a saved prompt that starts
  an agent on a schedule, such as every weekday at 9, or when you say so.
- **Restart without losing your place.** After a restart of Rex Server, your
  agents come back with their conversations, and programs such as nvim with
  their files.
- **Keep your day in view.** Your Google Tasks or Apple Reminders sit in the
  same pane, and your agents can add tasks and complete them.

| Type | Name | What you get |
| --- | --- | --- |
| Program | [RaptorPack](#the-sidecar) | The sidecar with its Changes, Tasks, Reminders and Prompts tabs, the agents' conversation, Hub (one agent runs another in a pane you can watch), the Agent Dashboard, the crab pond, and your agents back after a restart |
| Claude Code plugin | [`raptorpack`](#claude-code-plugins) | Brainstorm, plan, run plans with parallel subagents, review PRs, cut releases and hold agent councils |
| Claude Code plugin | [`raptorpack-task-list`](#claude-code-plugins) | Keeps your task list in step with the work you do with Claude |
| Claude Code plugin | [`raptorpack-skill-eval`](#claude-code-plugins) | Adds one short line naming the skills that match your prompt |

**Contents:** [Install](#install) · [First run](#first-run) ·
[The sidecar](#the-sidecar) · [Tabs](#tabs) · [Crab pond](#crab-pond) ·
[After a restart](#after-a-restart-of-rex-server) ·
[Talking](#talking) · [Hub](#hub) · [Dashboard](#agent-dashboard) ·
[Questions and Autopilot](#questions-and-autopilot) ·
[Routines](#routines) · [Tasks](#tasks-and-reminders) · [Settings](#settings) ·
[Claude Code plugins](#claude-code-plugins) ·
[Coming from 1.x](#coming-from-rex-extensions-1x) ·
[From 2.0](#coming-from-20) ·
[Update](#update) ·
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
- Rex Server 1.1.0-preview.5 or later. For an older one, see
  [RaptorPack 2.0.0](#on-the-stable-rex-raptorpack-200).
- The CLI of each agent you use. The hooks for Claude Code need Claude Code
  2.1.69 or later.
- For OpenCode: RaptorPack reads sessions from OpenCode 2 on, but the hooks
  work with OpenCode 1 only, so OpenCode 2 gets questions as a typed line.

Optional tools, for the features that use them:

| For | You need |
| --- | --- |
| Pull requests in the Changes tab | [`gh`](https://cli.github.com), signed in (`brew install gh`, `gh auth login`) |
| The RaptorPack plugin for Claude Code | `git`, `jq` and the reviewer agent's CLI; `gh` signed in for review-pr and release |

### On the stable Rex: RaptorPack 2.0.0

Homebrew has only the newest version, so get 2.0.0 from
[its release](https://github.com/evgeny-golubev/raptorpack/releases/tag/v2.0.0). For an
Intel Mac, put `amd64` in place of `arm64`:

```sh
mkdir -p ~/raptorpack-2.0 && cd ~/raptorpack-2.0
curl -fL https://github.com/evgeny-golubev/raptorpack/releases/download/v2.0.0/raptorpack_2.0.0_darwin_arm64.tar.gz | tar -xz
./raptorpack setup
```

Keep the folder: the hooks run the program in it.

- **What doesn't work on Rex Server 1.0.1:** typing into panes. That covers Hub messages,
  partners, councils, and waking idle agents with a typed line. The sidecar, its tabs,
  the Dashboard, the crabs and the hooks work.
- **What 2.0.0 lacks:** routines, coming back after a restart, and the newer Dashboard. See
  [its README](https://github.com/evgeny-golubev/raptorpack/blob/v2.0.0/README.md).
- **Don't run `raptorpack update`** until your Rex has Rex Server 1.1.0-preview.5: it installs the newest.
- **The Claude Code plugin:** leave it off in setup's list, which would give you the newest one's.
  Add 2.0.0's yourself:

  ```sh
  claude plugin marketplace add 'https://github.com/evgeny-golubev/raptorpack.git#v2.0.0'
  claude plugin install raptorpack@raptorpack
  ```

If you ran a newer RaptorPack on this Mac before, go back
[in this order](docs/raptorpack/developing.md#the-way-back).

## First run

`raptorpack setup` lists what it can install, and you turn each item on or
off by its number. Then it shows what will change and asks before it writes
anything. It backs up each file of yours the first time it changes it.

The list has the items' titles, such as "Codex hooks" for `hooks-codex`. With
`--only` you use the names in this table:

| Item | What it installs |
| --- | --- |
| `rex-plugin` | The Rex plugin in `~/.config/rex/extensions/raptorpack/`, and a marked block in `~/.config/rex/init.lua` that loads it. It starts the daemon, draws the sidecar, the Dashboard and the pond, and adds the palette actions |
| `hooks-claude`, `hooks-codex`, `hooks-agy`, `hooks-pi`, `hooks-opencode`, `hooks-grok` | The agents' hooks, so a question from another agent reaches them. With `hooks-claude` you can also answer [Claude's own questions](#questions-and-autopilot) from the panels |
| `statusline-claude`, `statusline-agy` | A status line that gives the sidecar the model, context and limits. With a status line of your own, setup shows the one line to add to it |
| `pi-status` | A Pi extension that tells Rex and the sidecar Pi's session and state |
| `skills-codex`, `skills-agy`, `skills-pi`, `skills-opencode`, `skills-grok` | The raptorpack-chat and raptorpack-hub skills, which teach the agent to talk and to use Hub. Grok also reads those of the Claude Code plugin, so with that one `skills-grok` isn't offered |
| `bin-link` | A link to `raptorpack` in `~/.local/bin`. It's listed only when your login shell doesn't find this `raptorpack` by itself |
| `claude-plugin` | The RaptorPack plugin for Claude Code, through `claude plugin`. Off until you choose it |
| `switch-from-1x` | It turns off the lines in `init.lua` that load 1.x. Listed only when there are such lines, see [Coming from 1.x](#coming-from-rex-extensions-1x) |

- `raptorpack setup --dry-run` only shows the changes.
- `raptorpack setup --only hooks-codex,skills-codex` installs just the items
  you name.
- `raptorpack setup --yes` asks nothing. It installs everything but
  `claude-plugin`, and leaves an item that you edited alone.

Setup has Rex load the plugin itself, so you don't need to run
`rex config reload`. If Rex doesn't answer, setup tells you to run it. Its
"Next steps" list what is left for you, such as trusting the Codex hooks with
`/hooks` in Codex, and which agents to restart if they run. A running Claude Code
takes new hooks by itself. It needs a restart or `/reload-plugins` only for
`claude-plugin`. The hook for [its questions](#questions-and-autopilot) may be another
exception, so start an open Claude again for that one.

`raptorpack doctor` checks the installation and says how to fix what it
finds. It's in the palette too, as **RaptorPack: Doctor**. `raptorpack status`
shows the daemon, Rex and the agents.

## The sidecar

The sidecar is a pane on the right of each tab that runs an agent in a
split. It opens by itself and closes when the tab's last agent exits. If you
close it, it stays closed until the tab has no agent. To open or close it
yourself, run **RaptorPack: Toggle Sidecar** from the palette, or
`raptorpack sidecar toggle`.

![The sidecar with made-up data. Session: MEMBERS with claude-1, codex-1 and agy-1, the main box with the model, branch, context and limits, GATE, AGENTS with three own subagents, an external codex run with its stage and an agy run with its result, OPEN with a question of Claude and the countdown of Autopilot, ROUTINES with three routines, the running turn, CHAT with a held request, the LOG, and a last row with the keys. Next to it, Changes on a pull request with nine files](docs/sidecar.png)

**Session** is the first tab. The top line has the time, the repository and
how many agents need you, have failed, work, are done or are idle. Below it are
these boxes. AGENTS and ROUTINES always show, and another box with nothing to
show is left out:

| Box | What it shows |
| --- | --- |
| MEMBERS | The tab's agents with their names, such as `claude-1`, when there are two or more: the model, the state, how full the context is, and `?2` for two open questions to it. `↗` marks one that runs in Hub, and `AUTO` one on [Autopilot](#autopilot) |
| Main box | The selected agent: its model, session title, branch, effort, context and limits |
| GATE | Claude's permission checks: allowed, by the classifier, by you, or denied |
| PLAN | The plan file in `docs/plans/` that Claude runs, with its tasks |
| AGENTS | Subagents, and the Hub runs that the agent started (`↗`), on a timeline. A partner or an interactive run is in MEMBERS instead while it runs |
| OPEN | What waits for you: requests that the agent left to you, its own [questions](#questions-and-autopilot), and its unfinished tasks |
| ROUTINES | The [routines](#routines) of the tab's repository, with their next start and last result |
| Last turn | How long the turn took, its edits, errors and tests |
| CHAT | The newest lines of the tab's conversation. `Dashboard ↗` in its title opens the [Agent Dashboard](#agent-dashboard) |
| LOG | The newest lines of the session's log that fit on the screen, at least three. Fold other boxes to see more |

An agent that has finished shows `✓ done`, and `? asks you` when its last message
ends with a question. The sidecar shows `? asks you` only for the selected agent.

The selected agent follows the pane you focus. What each agent records
differs, and only Claude has GATE. [agents/README.md](agents/README.md) has the
details.

| Key | What it does |
| --- | --- |
| `↑` `↓` | Select an agent without leaving the sidecar, then its Hub runs in AGENTS, its question and requests in OPEN, and the ROUTINES |
| `Enter` | Go to the selected agent's pane, show or minimize the selected Hub run or interactive agent, answer the selected question or request, or open the selected routine's run |
| `A` | Switch [Autopilot](#autopilot) on or off for the selected Claude |
| `x` | Stop the selected Hub run (twice for an interactive one in MEMBERS), cancel the selected request, or delete the selected routine, which asks first. If the routine missed starts, `x` skips those |
| `Space`, `r` and `e` | Switch the selected routine on or off, run it now, and edit it |
| `+` | Add a routine |
| `[` `]` and `z` | Go to the box above or below, and fold it |
| `PgUp` `PgDn` `Home` `End` | Scroll, as the wheel does |
| `Tab` `Shift+Tab` | The next or previous tab |
| `,` | Open or close the [settings](#settings). `Esc` closes them too |
| `?` | In Session, show all keys and clicks. `Esc` closes the list |

The last row of Session shows `? help` and the keys for what is selected. Click it to
open the list.

To use another key, bind it in `~/.config/rex/init.lua` to the one it stands for,
and run `rex config reload`:

```lua
rex.bind("n", "dev.raptorpack.sidecar_press", { key = "tab" })
rex.unbind("x", "dev.raptorpack.sidecar_press")
```

The [Dashboard's](#agent-dashboard) keys work the same way, with
`dev.raptorpack.dashboard_press`.

The mouse works too. Click a box's title to fold it, an agent to go to its
pane, a Hub run to show it, a question or a request to answer it, a routine to select it, a message
in CHAT to read all of it, a tab to open it, or the `⚙` for the settings.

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
- **Prompts:** see [Prompts](#prompts).

**Custom plugins are gone.** The plugins that you could write for RaptorPack
2.0 don't run since 2.5, and nothing replaces them. Their files stay where they
are. [How they worked in 2.0 →](https://github.com/evgeny-golubev/raptorpack/blob/v2.0.0/docs/raptorpack/plugins.md)

## Crab pond

The tab's agents at a glance. A strip along the bottom of each tab with an
agent draws one crab for each agent, and a crab for each subagent that the
selected agent runs. Click an agent's crab to go to its pane.

![The Crabs strip with made-up crabs: claude-1 with a crown, its two running subagents, codex-1, an idle agy-1 and pi-1](docs/pond.png)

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
but most panes are plain shells again. RaptorPack types the right command into
each of them. In 1.x this was rex-resume.

With Rex's own agent setup (`rex skill setup`), Rex restarts Claude Code itself,
with options such as `--model`. RaptorPack then leaves that pane alone.

| Was running | What RaptorPack types |
| --- | --- |
| Claude Code | `claude --resume <session>` |
| Codex | `codex resume <session>` |
| Antigravity CLI | `agy --conversation <conversation>` |
| Pi | `pi --session <file>` |
| OpenCode | `opencode --session <session>` |
| Grok | `grok --resume <session>` |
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
`any_full` that includes a token on a command line. When an argument has `$`, `*`
or another shell character, the program starts by name only. An argument with a
space in it, such as `"My Notes.txt"`, comes back as two.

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
- The sidecar shows a oneshot in AGENTS, under the agent that started it. An
  interactive run or a partner is in MEMBERS, marked `↗`. An interactive one that
  has ended moves to AGENTS.
- `Enter` shows or minimizes the float of the selected oneshot or interactive run,
  and `x` stops it. For an interactive one, press `x` twice.
- `raptorpack hub` has `send`, `status`, `toggle`, `dock`, `float` and `stop`
  for the rest. The palette has **RaptorPack: Hub Run Agent** and actions to
  send to, show, stop, dock and float a run. A run that you start from the
  palette is interactive, so it stays until you stop it.

**Reports.** RaptorPack asks a oneshot and an interactive run to say how far they are and
how it ended, in lines such as these:

```text
STAGE implementing: Adding the index
RESULT good: The search takes 20 ms and all tests pass
```

- The panels show the stage while the agent works, and then the result: `✓` for good, `✗`
  for bad and `■` for neutral. `raptorpack hub status` shows the result too.
- `ended without a result` means that the run ended without that line. It may have
  stopped halfway, so read its answer.
- **A result is only what the agent says.** RaptorPack doesn't check it.
- [Routines](#routines) are asked too. Partners aren't, and neither is a task that starts
  with `/`. When the answer has to be exact, add `--report=false` to `raptorpack hub run`.

The raptorpack-hub skill tells your agent to use Hub when you ask it to consult
another agent ("ask codex to review this"). `raptorpack hub run --help` lists
the options.

## Agent Dashboard

Every agent in Rex on one screen, the ones that need you first. It looks and works
like the sidecar. Pick an agent and press `Enter` to go to it.

![The Agent Dashboard with made-up data. Left: TABS with three tabs, and ROUTINES with four routines. Right: the cards of the selected tab's agents, agy-1 that needs you, claude-1 that asks you something while Autopilot counts down, and codex-1 with the stage of its work, then CHAT with a held request, and LAST ACTIVITY](docs/dashboard.png)

Open it with **RaptorPack: Agent Dashboard** in the palette,
`raptorpack dashboard`, `Cmd+Ctrl+Alt+Shift+D`, or `Dashboard ↗` in the
sidecar's CHAT. It opens as a float, or with `--tab` in a tab of its own. The
[settings](#settings) choose which one is the default.

The first page, **Agents**, has the boxes TABS, ROUTINES, CHAT and LAST ACTIVITY (the
last hour's prompts), and a card for each agent of the selected tab. The second page,
**Routines**, shows each [routine](#routines) with its last runs.

| Key | What it does |
| --- | --- |
| `Tab` `Shift+Tab` | The next or previous page |
| `[` `]` and `z` | Go to the box before or after, and fold it. The box that has the keys has a reversed title |
| `↑` `↓` | Select a tab, a routine or a message, or scroll LAST ACTIVITY, in the box that has the keys |
| `←` `→` | Select an agent of the tab |
| `Enter` | Go to the agent, or open its [question](#questions-and-autopilot) if it has one. In CHAT open the selected message, as a click does, and in ROUTINES the selected routine's run |
| `o` | Go to the agent, also when it has a question |
| `A` | Switch [Autopilot](#autopilot) on or off for the selected Claude |
| `m` | Write a message to the selected agent, if it's done or idle |
| `Space` `r` `e` `x` `+` | [Switch, run, edit, delete or skip, and add routines](docs/raptorpack/routines.md#keys) |
| `PgUp` `PgDn` `g` | Scroll the page, or CHAT when it has the keys. `g` goes to the top of the page |
| `a` | All sessions, or only this one |
| `,` | Open or close the [settings](#settings) |
| `q` `Esc` | Close the Dashboard. `Esc` closes the settings first |

`m` types your message into the agent's pane and presses `Enter`. **Text that you typed
there before and didn't send goes along with it.** An agent that works, has failed or
waits for your answer gets no message: open its pane for that. One that `needs you`
only for an open request, such as `?1`, gets it.

With the mouse, a click selects an agent, a tab or a routine, and a second click goes to
the agent, or opens its question or the routine's run. A click on a box's title folds it.

A card also shows what its agent [reports](#hub). When that takes two lines, the row
with the model makes room for it.

## Questions and Autopilot

When Claude asks you something, you can answer it from the sidecar or the Dashboard.
Its own dialog stays open in its pane, and the first answer wins.

- **In the sidecar,** click the question in OPEN, or select it and press `Enter`.
- **On the Dashboard,** press `Enter` on the card, or click it a second time. `o` goes to
  the pane instead.

A float then asks one question at a time:

![The float with a made-up question of Claude: "Should VIP20 work on sale items?" with three options, the first one recommended, and "Type something else"](docs/question.png)

| Key | What it does |
| --- | --- |
| `↑` `↓` | Select an option |
| `Enter` | Take it and go on. After the last question it sends your answers |
| `Space` | Tick an option, when you can choose several |
| `Backspace` | Go back to the question before |
| `PgUp` `PgDn` | Scroll a long question |
| `Esc` | Close the float. Nothing is sent, and the question stays open |

To answer in your own words, pick **Type something else**. If you answer in Claude's pane
first, the float says `answered in the terminal` and closes.

This works only for the questions that Claude asks in a dialog. Permission prompts, plans and
the other agents' questions you answer in their panes, as before.

### Autopilot

With Autopilot on, Claude's question gets an answer by itself when you don't answer in
time. It's **off** until you switch it on:

- **For one Claude,** press `A` in the sidecar or on the Dashboard. In a shell, run
  `raptorpack question autopilot on --agent PANE`, or `off` or `toggle`.
  `raptorpack status` lists the panes. A Claude that you start again needs it again.
- **For all of them,** turn on `autopilot.all` in the [settings](#settings). What you
  switched for one Claude counts more.

> [!WARNING]
> **Autopilot takes the option that Claude marked "(Recommended)", also when that is a
> merge, a push or a delete.** Leave it off for work where you want to decide that
> yourself.

An agent on Autopilot is marked `AUTO`. When it asks, the panels show what the answer will
be and count down, 10 seconds unless you change `autopilot.seconds`. LOG in the sidecar
keeps the answers that Autopilot gave.

- **Without a recommended option,** Autopilot tells Claude to decide by itself and to say what
  it chose. It also tells Claude that this approves no merge, push, delete or anything else
  that needs your yes. With several questions at once, each needs a recommended
  option, or Claude decides all of them.
- **To take over,** open the float or go to the agent's pane. The countdown stops, and
  Autopilot is off for that agent until you switch it on again.
- **If you're in its pane already,** the countdown goes on. Answer there in time, or press
  `A` in a panel. The same goes when you switch to its session in Rex and land in its pane
  at once. Going there from a panel does stop it.
- **Permission prompts and plans always wait for you.**

Agents can't switch Autopilot with these commands. That guards against mistakes, but it's
not a security barrier: a program that runs as you can edit the settings file.

## Routines

A routine is a saved prompt for a project folder. It starts an agent on a schedule or
when you run it, for example "every weekday at 9, look for outdated dependencies".

Add one with **RaptorPack: Add Routine…** in the palette, or with `+` in the sidecar or
the Dashboard. Or ask an agent to add it. What an agent adds is off until you have
read it and agree.

- The answer comes to the tab's CHAT, and the Dashboard keeps the last 10 runs.
- If your Mac slept or Rex was closed at the time, RaptorPack asks you later whether
  to run it.
- The agent works with its own permissions, also when you aren't there. RaptorPack
  answers no question for you unless you turned [Autopilot](#autopilot) on, and never a
  permission prompt or a plan.

[Schedules, keys and commands →](docs/raptorpack/routines.md)

## Tasks and Reminders

Two sidecar tabs show the day's work: **Tasks** from Google Tasks, and
**Reminders** from Apple Reminders. They list what is due today and in the next
7 days, with ratings A, B and C and estimates. The tasks stay with Google or
Apple, so your lists still work in their own apps.

![The Reminders tab with made-up tasks: Today with its progress, two done tasks and five open ones, one of them past due, and Coming up with the next 7 days](docs/reminders.png)

```sh
raptorpack settings set plugins.tasks on       # Google Tasks
raptorpack settings set plugins.reminders on   # Apple Reminders
```

Reminders needs no more setup: macOS asks once for access. Google Tasks needs
a Google client of your own, about 10 minutes, once. A client and sign-in from
1.x still work.

In the tab, `↑` and `↓` select a task, `x` marks it done, `a` adds one, `r`
fetches them again and `L` signs in. Agents and scripts use
`raptorpack tasks`:

```sh
raptorpack tasks list
raptorpack tasks add "A. Fix the CSV import (1h) today"
raptorpack tasks done --list LIST_ID -- TASK_ID
```

For Apple Reminders, put `--reminders` first, as in
`raptorpack tasks --reminders list`. `done` completes the task at once, so the
[raptorpack-task-list](#claude-code-plugins) plugin has Claude ask you first.
[Google setup and all commands →](docs/raptorpack/tasks.md)

## Prompts

The **Prompts** tab keeps the texts you give your agents again and again. It is
off by default:

```sh
raptorpack settings set plugins.prompts on
```

| Key | What it does |
| --- | --- |
| `/` | Searches titles and texts as you type. Lower and upper case match for a–z only |
| `Enter` | Puts the prompt into the input of the selected agent, without sending it, and goes there |
| `s` | Sends it at once. This works only while the agent is done or idle |
| `c` | Copies it |
| `+`, `e` | Adds one, or edits the selected one, in a float |
| `x` twice | Deletes it |

Prompts are kept in a small SQLite database on your Mac. To keep them in Apple
Notes instead, which can sync them to your other devices:

```sh
raptorpack settings set prompts.storage notes
```

Each prompt is then a note in the folder "Prompts" of your default account, which
RaptorPack makes if it's missing. The note's first line is the title. macOS asks
once whether RaptorPack may use Notes. A deleted prompt goes to Recently Deleted,
locked notes are left out, and a note with attachments can't be edited here.
Changing this setting copies no prompts.

Agents and scripts use `raptorpack prompts`:

```sh
raptorpack prompts list
raptorpack prompts add "Review my diff" "Review the uncommitted changes."
raptorpack prompts add "Long one" - < prompt.txt
raptorpack prompts edit "Review my diff" --text "Review this branch."
raptorpack prompts copy "Review my diff"
raptorpack prompts delete "Review my diff"
```

## Settings

Press `,` or click the `⚙` in the sidecar or the Dashboard. `Space` turns a
setting on or off, and `←` and `→` change a value. `raptorpack settings set KEY VALUE` does the
same from a shell, such as `raptorpack settings set sidecar.width 40`.

| Setting | Key | Default |
| --- | --- | --- |
| Whether sidecars open by themselves | `sidecar.auto_show` | on |
| The width of new sidecars, in % of the tab | `sidecar.width` | 30 |
| The [Changes, Tasks and Reminders](#tabs) tabs | `plugins.changes`, `plugins.tasks`, `plugins.reminders` | off |
| The [Prompts](#prompts) tab | `plugins.prompts` | off |
| Where prompts are kept: `sqlite` or `notes` | `prompts.storage` | `sqlite` |
| Whether the Dashboard opens as a `float` or in a `tab` | `dashboard.open` | `float` |
| Whether the [crab pond](#crab-pond) opens by itself | `pond.auto_show` | on |
| Whether agents and programs [come back after a restart](#after-a-restart-of-rex-server) | `resume.enabled` | on |
| Which programs come back | `resume.mode` | `allow_full` |
| Whether every Claude is on [Autopilot](#autopilot), which also takes a recommended merge, push or delete | `autopilot.all` | off |
| How many seconds Autopilot waits for you, 3 to 600 | `autopilot.seconds` | 10 |

Each change is saved at once to `~/.config/raptorpack/config.toml`.
`raptorpack settings list` prints all settings as JSON. The two for Autopilot can be changed
only while RaptorPack's daemon runs, and not by an agent.

## Claude Code plugins

The three plugins come with RaptorPack. Setup installs the main one, and then you
can add the other two:

```sh
raptorpack setup --only claude-plugin
claude plugin install raptorpack-task-list@raptorpack
claude plugin install raptorpack-skill-eval@raptorpack
```

Then restart Claude Code, or run `/reload-plugins` in it. Setup writes the
plugins to `~/.local/state/raptorpack/claude-plugins` and adds that folder to
Claude Code as the marketplace `raptorpack`. If you have an earlier marketplace
of ours, setup replaces it and installs the plugins you had again, with their
options. When it can't, it says why and what to do.

- **raptorpack:** eight skills. Brainstorm a design, write a plan, run it with
  parallel subagents and one commit per task, review a PR in your voice, cut a
  GitHub release, and have a council of agents debate a question. The other
  two, raptorpack-hub and raptorpack-chat, run agents in Hub, add
  [routines](#routines) and talk with the tab's other agents. External reviews
  go to the agent you pick, in a Hub pane. [Details →](plugins/raptorpack/README.md)
- **raptorpack-task-list:** when you start work with Claude, it adds the work
  to your task list, or finds the task there. When the work is done, Claude
  asks you, and then marks the task done. Ask Claude "set up the sidecar Tasks
  tab". [Details →](plugins/raptorpack-task-list/README.md)
- **raptorpack-skill-eval:** before Claude answers, it names the skills that match
  your prompt, in one line. [Details →](plugins/raptorpack-skill-eval/README.md)

## Coming from rex-extensions 1.x

RaptorPack replaces rex-sidecar, rex-flow, rex-hub, rex-crab-pond and
rex-resume. Install it, and let setup copy your 1.x settings, tasks and chats:

```sh
brew install evgeny-golubev/tap/raptorpack
raptorpack setup --import
```

Then restart any running agents so they get their hooks and can talk.

A plain `raptorpack setup` finds 1.x too, and asks whether to copy from it.
With `--dry-run` it only lists what it would copy.

**What is copied:**

- Whether sidecars open by themselves, and the tabs you showed.
- The crab pond's auto-show, when it's off.
- Whether you used rex-resume, and its mode. If `init.lua` doesn't load
  rex-resume, coming back after a restart is turned off. Its own lists of
  programs aren't copied.
- The state of Tasks and Reminders, such as your default list. Your Google
  sign-in is in the Keychain, where RaptorPack finds it.
- The agents' chats, as closed threads of their tab.
  `raptorpack read --thread t7` shows one.

A setting you already have in RaptorPack is never overwritten. After a failure
you can run it again, and it copies only what is left.

**What stays.** Setup only reads the 1.x files and deletes none. The item
`switch-from-1x` puts `-- raptorpack:off` in front of the lines in `init.lua`
that load 1.x, and `raptorpack uninstall` takes it away again. If
`~/.config/rex/extensions` is a link, setup puts a folder in its place, and
uninstall puts the link back. If `init.lua` loads an extension of your own
through that link, setup leaves the Rex plugin out and tells you the line.

**What works differently:**

- Your key bindings for the 1.x actions `hub_*`, `rex_sidecar_toggle`,
  `rex_sidecar_auto_show` and `rex_sidecar_dashboard` keep working. The actions
  `chat_*`, `tasks_*` and `rex_crab_pond_*` are gone.
- Tasks and Reminders show only today and the next 7 days. The daily review and
  the other views are gone.
- The pond draws agents and subagents, but no programs or background jobs.

**The Claude Code plugins.** rex-flow, rex-sidecar-task-list and rex-skill-eval
are now raptorpack, raptorpack-task-list and raptorpack-skill-eval. To move to
them, run `raptorpack setup --only claude-plugin`. It removes the old
marketplace `rex-extensions` and installs the plugins you had under their new
names, with their options.

**The 1.x watchers.** The sidecar, rex-flow and crab pond watchers of 1.x keep
running until Rex Server restarts. To stop only those three now:

```sh
pkill -f '/rex --autostart=false do --all .*/\.config/rex/extensions/rex-(sidecar|flow|crab-pond)/watcher\.lua$'
```

Crab panes of 1.x that are open stay until you close them.

**Staying on 1.x.** The branch `v1` keeps the old extensions, and the tag
`v1.10.0` is their last release. `main` has been RaptorPack since 2.6.0, so a
`git pull` there removes the extensions that your `init.lua` loads. Put your
checkout on `v1`, before or after that:

```sh
git -C ~/.config/rex/extensions fetch
git -C ~/.config/rex/extensions checkout v1
```

If you ran `raptorpack setup`, go back in this order. Put the checkout on `v1`
first, since uninstall turns on only the lines whose extension is there. If
setup replaced a link, use the folder of your clone in the commands above.
Then uninstall RaptorPack and start the 1.x watchers again:

```sh
raptorpack uninstall
pkill -f 'extensions/.*/watcher\.lua'; rex config reload
```

If the `claude-plugin` item replaced your 1.x plugins, install those again. One
of the two `remove` commands can say that its marketplace isn't there:

```sh
claude plugin marketplace remove raptorpack
claude plugin marketplace remove rex-extensions
claude plugin marketplace add https://github.com/evgeny-golubev/raptorpack.git#v1
claude plugin install rex-flow@rex-extensions
claude plugin install rex-sidecar-task-list@rex-extensions
claude plugin install rex-skill-eval@rex-extensions
```

## Coming from 2.0

Update Rex first: 2.9.1 needs Rex Server 1.1.0-preview.5 or later, and its sidecar doesn't work
on an older one. Until you can, stay on 2.0.0. Then:

```sh
brew upgrade raptorpack
raptorpack update
```

The second command replaces what 2.0's setup installed. If it can't find the
latest release, run `raptorpack setup` instead, see [Update](#update). Your
settings, conversations, task lists and Google sign-in stay.

**What is new without asking:** the [crab pond](#crab-pond) opens by itself, and
your agents and programs [come back after a restart](#after-a-restart-of-rex-server)
of Rex Server. Both can be turned off in the [settings](#settings).

**What has another name:**

| In 2.0 | Now |
| --- | --- |
| `raptorpack plugin enable changes`, or `setup --only plugin-changes` | `raptorpack settings set plugins.changes on`, and the same for `tasks` and `reminders` |
| `raptorpack plugin call tasks list`, `add` | `raptorpack tasks list`, `add` |
| `raptorpack strip toggle` | `raptorpack pond toggle` |
| **RaptorPack: Toggle Crabs Pane** | **RaptorPack: Toggle Pond** |
| **RaptorPack: Settings** | `,` in the sidecar |

**What is gone:**

- [Custom plugins](#tabs). Their files stay in `~/.config/raptorpack/plugins/`.
- Agents' reports that a task is done, and the daily review. An agent now asks
  you, and then runs `raptorpack tasks done`.
- The 1.x lines that 2.0 switched off in `init.lua` stay off, also after
  `raptorpack uninstall`, which lists them. To turn one on, delete the
  `-- raptorpack:off` in front of it.

**The Claude Code plugins.** They now come from RaptorPack itself and not from
GitHub. If 2.0's setup installed the main one, the update moves you over. If you
installed them by hand, run `raptorpack setup --only claude-plugin` once.

## Update

```sh
brew upgrade raptorpack
raptorpack update
```

The first command installs the new version. The second one refreshes what setup
installed, asks about files you edited, replaces the daemon and has Rex load the
new plugin. Hub agents keep running.

- `raptorpack update` looks up GitHub's latest release. If that is newer, it
  installs it itself: through Homebrew when that installed RaptorPack, or else
  as a download whose checksum it checks.
- Going back to an older version can need a copy of the database from before the update,
  see the [changelog](CHANGELOG.md).
- If it says that it can't find the latest release, it changed nothing. Run
  `raptorpack setup` instead, which refreshes everything too.
- `raptorpack update --check` only says what's new.
- A beta updates only through Homebrew.

The update has the main Claude Code plugin too, if setup installed it. The other
two you update yourself:

```sh
claude plugin update raptorpack-task-list@raptorpack
claude plugin update raptorpack-skill-eval@raptorpack
```

## Troubleshooting

Start with `raptorpack doctor`. It says what is broken and how to fix it.

| Symptom | What to check |
| --- | --- |
| No sidecar appears | Run `raptorpack doctor`, which checks the Rex plugin and the daemon, and do what it says. The agent must run in a split, not a float. Check auto-show in the settings, or run **RaptorPack: Toggle Sidecar** |
| Setup leaves the Rex plugin out | Setup says why. Most often Rex Server is older than 1.1.0-preview.5: update Rex, then run `raptorpack setup` again |
| The sidecar says "reconnecting…" and stays so | The daemon doesn't run. Run `raptorpack doctor` |
| "RaptorPack updated: restart the plugin", or a command says that the daemon is another version | An update wasn't finished. Run `raptorpack setup` |
| An agent doesn't get questions | Restart it after setup. In Codex, trust the hooks with `/hooks`, and start it as `codex --no-daemon` |
| A question of Claude shows in OPEN, but opens no float | Run `raptorpack setup` for the new hook, and start that Claude again |
| "Run the same command again outside the sandbox" | Codex or agy ran the command in its sandbox. Allow it to run outside |
| Claude or agy has no context or limits | Install `statusline-claude` or `statusline-agy`, or add the line that setup shows to your own status line |
| Changes, Tasks or Reminders is missing | They are off at first. Turn them on with `,`. For the Google setup, see [tasks.md](docs/raptorpack/tasks.md) |
| No crab pond | Check auto-show in the settings, or run **RaptorPack: Toggle Pond**. A tab with the 1.x pond's strip gets none until you close that |
| A routine didn't start | Rex Server has to run and your Mac has to be awake. Check with `raptorpack routine list` whether it's on, and why it failed with `raptorpack routine show NAME` |
| Nothing comes back after a restart | Check "Resume after a Rex restart" in the settings, and [what comes back](#after-a-restart-of-rex-server) |

RaptorPack's log is `~/.local/state/raptorpack/raptorpack.log`.

## Privacy

RaptorPack runs on your Mac and reads local files: the agents' own sessions,
transcripts and databases (read only), the list of running programs and Rex's
state. No AI is involved, apart from the agents you run.

**What it keeps, and where:**

| What | Where |
| --- | --- |
| Settings | `~/.config/raptorpack/config.toml` |
| The conversations, Hub runs and routines | `~/.local/state/raptorpack/raptorpack.db`. A thread is deleted 30 days after its last change, and a Hub run with its files in `hub/` 7 days after it ends. Copied chats are kept. A routine keeps its last 10 runs with their answers, until you delete it |
| What each pane ran, for [after a restart](#after-a-restart-of-rex-server) | `resume.json` in `~/.local/state/raptorpack/`, with the programs' arguments |
| What the open sidecars, ponds and Dashboards show | `snap/` in the same folder |
| Copies of OpenCode's and Grok's messages | `transcripts/` there, deleted after 30 days unchanged |
| The last list of your tasks, and the state of Tasks and Reminders | `plugins/` there |
| Your prompts, or the last list from Apple Notes | `plugins/prompts/` there |
| The log, and the Claude Code plugins | `raptorpack.log` and `claude-plugins/` there |
| What setup installed, with its checksums | `installed.json` there |
| A backup of each file setup changed | `<file>.raptorpack-backup` beside it, deleted by `uninstall` when the file is the same again. `uninstall` names the ones it leaves beside the files that it changes or removes |
| Claude's and agy's status line input | `state/statusline/` in `~/.claude` and `~/.gemini/antigravity-cli`, where 1.x keeps it |
| The Google client and sign-in | The macOS Keychain, service `google-tasks-client` |

The state folder is readable only by you.

**What leaves your Mac.** Nothing, except what you turn on or run:

- The Tasks tab talks to Google's Tasks API. Reminders stay on your Mac, apart
  from Apple's own sync.
- The Changes tab asks GitHub about the branch's pull request through `gh`.
- `raptorpack update` downloads from GitHub, or runs `brew upgrade`.
- `ask`, `hub run`, routines and the RaptorPack plugin's skills hand your text to the
  agents you choose, and each talks to its own provider.

The sidecar masks credentials as `•••` in most of what it shows. It finds
them by a name, such as `password=`, or by their look, such as a bearer token,
so a secret with neither can still show.

## Uninstall

```sh
raptorpack uninstall
brew uninstall raptorpack
```

`raptorpack uninstall` shows what it will remove and asks first. Then it stops
the daemon, and removes what setup installed: the Rex plugin, the hooks, status
lines, skills, the command link and the RaptorPack plugin for Claude Code. It
restores the files it changed, turns on the lines of 1.x that setup
switched off, and has Rex read its configuration again. If Rex doesn't
answer, it tells you to run `rex config reload`.

A line whose extension isn't in `~/.config/rex/extensions` any more stays off,
since Rex would fail on it. Uninstall says so.

**What stays:**

- Your settings and conversations. `raptorpack uninstall --purge` deletes
  those too, with the rest of RaptorPack's own files.
- Files that aren't RaptorPack's own, also with `--purge`: plugins that you added
  to 2.0, and what it doesn't know. It lists them.
- The marketplace `raptorpack`, if another plugin from it is still installed.
  Uninstall gives you the command that removes it.
- The status line input saved in the agents' folders, and the Google client and
  sign-in in the Keychain, since 1.x uses them too. To remove the sign-in:

```sh
security delete-generic-password -s google-tasks-client -a refresh_token
security delete-generic-password -s google-tasks-client -a client
```

## Repository layout

What each folder holds is in the [design](docs/raptorpack/design.md#code-layout).
The test data and the scripts are in
[Developing RaptorPack](docs/raptorpack/developing.md#test-data-and-tools).

## Tests

```sh
make check
```

It runs `go vet`, `golangci-lint`, the Go tests, the Lua lint, the RaptorPack
plugin's test and, when Node is installed, the tests of the Pi and OpenCode
hook files. The tests never reach the real Rex, your home folder, an agent CLI
or the network. [Developing RaptorPack →](docs/raptorpack/developing.md)

`make check-server`, `make check-e2e` and `make check-setup` run the Lua tests, an
end-to-end run, and setup to uninstall. They use a throwaway Rex Server 1.1.0-preview.5 and
home folder, never yours. Two tests run by hand, from the repository root:

```sh
node --experimental-strip-types agents/pi-rex-status.test.ts
sh plugins/raptorpack-skill-eval/test.sh
```

## License

MIT, see [LICENSE](LICENSE).

The ideas for answering questions from the panels, Autopilot and reports come from
[agterm-hub](https://github.com/umputun/agterm-hub) (MIT). No code was copied.
