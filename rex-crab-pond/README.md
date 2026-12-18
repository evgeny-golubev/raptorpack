# Rex Crab Pond

**Everything running in your tab, as a pond of pixel crabs.** Glance down and
you know who's thinking, who's building, and who just caught fire.

- **One crab per thing:** each Claude, Codex, agy, Pi, OpenCode or Cursor, subagent, background job and
  program in the tab's other panes.
- **Read it at a glance:** colour shows the kind of program, the hat shows its
  job, movement shows its state, and a failed command sets it on fire.
- **Dressed for the part:** a Claude's outfit shows its model and effort, from
  a Fable wizard to a Haiku gardener.
- **Out of the way:** a strip along the bottom of the tab that opens with your
  first agent and closes after the last.

**Try it:** add `require("extensions.rex-crab-pond")` to `~/.config/rex/init.lua`,
run `rex config reload`, and start a supported agent. For model and effort
outfits (Claude, agy, Pi), see [Agent setup](#agent-setup).
[Full install →](#install)

![The crab pond with made-up crabs: Claude and its subagents, Codex, agy, Pi and OpenCode with their subagents, and programs from other panes such as bun, nvim, lazygit, docker, ssh and a failed command](../docs/rex-crab-pond.png)

**On this page:** [Reading a crab](#reading-a-crab) · [Claude and other agents](#claude-and-other-agents) ·
[Subagents](#subagents) · [Programs](#programs-and-background-jobs) ·
[Install](#install) · [Palette actions](#palette-actions) · [Behavior](#behavior) ·
[Troubleshooting](#troubleshooting) · [Tests](#tests)

## Reading a crab

Each crab is one thing running in the tab. Read it in four parts:

| Part | Tells you | In the picture |
| --- | --- | --- |
| Body colour | What kind of thing it is | Blue is an editor, violet a server |
| Hat and prop | Its job, or for a Claude its model and effort | The wrench on `bun` means build or test |
| Movement | Its state | See below |
| Three lines of text | Its name, then its model, type or folder, then its uptime | `Rate-limit guard`, `Opus 5.5`, `up 1h12m` |

How it moves tells you its state:

| You see | It means |
| --- | --- |
| Bobbing, stepping and waving | Busy |
| Faded, eyes shut, a drifting `Z` | Idle or waiting. A shell says `zzz`, or `✓ zzz` if its last command worked |
| On fire, with `exit 2!` | The shell's last command failed, with that exit code |

A crowded tab stays readable. Identical crabs merge into one with a count,
such as `docker ×2` or `waiting ×3`, and show the longest uptime. Waiting crabs
go last. A taller pane wraps the crabs onto more rows. If they still don't
fit, a plain grey crab with `+N` counts the rest.

## Claude and other agents

The first crab is the tab's main agent: the focused agent pane, or the last
one that was. It shows the session's name (the agent's, such as Pi's, when
the session has none), model and uptime. Other agents in
the tab get crabs of their own.

An agent crab's body and title run through its agent's colours, the same ones
the sidecar uses: Claude from terracotta to soft clay, Codex from blue to
indigo, agy through Google's four colours, Pi from pink to orchid,
OpenCode from slate to silver, and Cursor from deep teal to seafoam. Subagents get the agent's lighter colour.

A Claude's outfit shows its model and effort:

| Model | Outfit |
| --- | --- |
| Fable | Wizard |
| Opus, effort max | Scientist |
| Opus, effort xhigh | Painter |
| Opus, effort high | Crown |
| Opus, effort medium or unknown | Cowboy |
| Opus, effort low | Ninja |
| Sonnet | Musician |
| Haiku | Gardener |

A Codex is named after its thread. Its outfit shows its reasoning
effort: a scientist for high or xhigh, a ninja for low or minimal, and a robot
otherwise.

An agy ([Antigravity CLI](https://github.com/google-antigravity/antigravity-cli)) crab's outfit shows its effort
as a Codex's does. The effort comes from the model ID (`gemini-4-neon-high`),
or from agy's status line script when the ID has none; without either, it's a
robot. Each running agy subagent gets a light blue crab of its own.

A Pi crab's outfit shows its thinking level as a Codex's does.
Each pi-subagents run gets a light pink crab of its own.

An OpenCode crab is dressed by its model's variant (high, low)
as a Codex is. Its subagents, OpenCode's child sessions, get lighter crabs.

A Cursor (`cursor-agent`) crab is named after its chat and shows its model.
Cursor reports no effort, so it wears the robot outfit. Its subagents, chats
of their own, get lighter crabs.

Agents are found by program name, in any case: `claude`, `Claude` and
`CLAUDE` all count. A pane of a raptorpack [Hub](../README.md#hub) run,
labelled `Hub: …`, gets the crab of its agent (claude, codex and so on), not
of the shell. The details come from [`../agents/`](../agents/README.md).

## Subagents

A Claude subagent is a soft clay crab, titled with the task Claude gave
it. It counts as running while its transcript changed in the last 10 minutes.
A Codex subagent is periwinkle, and counts as running while its thread
changed in the last 5 minutes.

The outfit comes from the first word of the subagent's type or task that names
a job. Words match at their start, so "reviewing" counts as "review". With no
match, the subagent gets a random outfit that stays the same for that task.

| Words such as | Outfit |
| --- | --- |
| search, find, explore, research | Explorer |
| plan, architect, spec | Clipboard |
| review, audit, check, verify | Magnifying glass |
| build, test, fix, implement | Hard hat and wrench |
| code, edit, refactor, rewrite | Sunglasses and a screen |
| git, commit, merge, PR | Flag |
| server, docker, API, deploy | Server rack |
| debug, trace, crash, bug | Diving mask |
| agent, automate, script | Robot antenna |
| analyse, benchmark, measure | Scientist |
| design, UI, CSS, layout | Painter |
| docs, README, write, summarise | Musician |
| clean, remove, upgrade, migrate | Gardener |
| quick, small, simple | Ninja |
| lead, coordinate, manage | Crown |
| generate, convert, transform | Wizard |

The full word lists are in `pond.lua` (`outfit_words`).

## Programs and background jobs

Claude's background shells and monitors, and the programs in the tab's other
panes, are coloured by what the program does:

| Colour | Kind | Outfit | Programs |
| --- | --- | --- | --- |
| Sky blue | Claude's monitor | Magnifying glass | Named by the description Claude gave it. Without the status line step, only a running `tail` is recognised, shown as `monitor` |
| Blue | Editor | Sunglasses and a screen | nvim, vim, helix, emacs, nano, zed |
| Red | Git | Flag | git, gh, lazygit, tig, jj |
| Yellow | Build or test | Hard hat and wrench | go, cargo, make, npm, bun, node, python, pytest, xcodebuild |
| Violet | Server | Server rack | docker, kubectl, psql, redis, nginx, terraform, and any pane listening on a port |
| Purple | Remote | Diving mask | ssh, mosh, scp, rsync, tailscale |
| Teal | Agent CLI | Robot antenna | gemini, aider, goose |
| Green | Anything else | None | |
| Grey | Shell | Nightcap | zsh, bash, fish |

A build crab's hard hat takes its program's brand colour: gopher blue for
`go`, Python blue for `python`, npm red for `npm`. Its body stays yellow. The
full list is in `pond.lua` (`program_accents`).

A pane Rex reports a listening TCP port for is a server crab, whatever runs
in it, and shows the port, such as `:3000`, in place of its folder. Rex can
take from seconds to a minute or two to notice a new port. Panes without a
reported port are matched by the program names above.

Codex runs its commands under its app-server, not its own process. So a Codex
has no background shell crabs. agy, Pi, OpenCode and Cursor have no background job
crabs either; programs in separate panes still appear. See [adapter limits](../agents/README.md).

## Where the data comes from

- **Background jobs and pane programs** come from the process list. Only
  program names are read, never their arguments, which can hold secrets.
  Their uptimes come from there too.
- **Agent sessions, models and effort** come from the shared adapters in
  [`../agents/`](../agents/README.md):
  - **Claude Code:** session files supply session and subagent discovery; the
    optional [status line setup](../agents/README.md#claude-code) adds model,
    effort outfits and monitor descriptions.
  - **Codex:** read from Codex's SQLite state database and rollouts, with no
    extra setup.
  - **agy:** conversation lock via `lsof`; the optional
    [agy status line script](../agents/README.md#antigravity-cli-agy) adds
    effort outfits.
  - **Pi:** session files and pi-subagents runs; the optional
    [Pi extension](../agents/README.md#pi) adds exact session matching and
    thinking-level outfits.
  - **OpenCode:** read from OpenCode 2.x's SQLite database, with no extra setup.
  - **Cursor:** read from its chat databases in `~/.cursor/chats/`, with no
    extra setup. A new pane has no chat until your first prompt.
- **Ports** come from Rex: the terminal's `ports` and its
  `terminal.ports_changed` event.
- **Subagent uptimes** come from the start of their transcripts.

Nothing is sent anywhere.

## Install

Requires macOS, Rex and the CLI for the agent you use. Claude Code is optional
for Codex, agy, Pi, OpenCode or Cursor panes. The pond doesn't need
raptorpack. It needs only the `agents/` folder beside it, so it runs from a
checkout of the repository.

1. Clone the repository into Rex's config folder:

   ```sh
   git clone https://github.com/evgeny-golubev/raptorpack.git ~/.config/rex/extensions
   ```

   To keep the code somewhere else, clone it there and link the folder
   instead:

   ```sh
   git clone https://github.com/evgeny-golubev/raptorpack.git ~/Sites/raptorpack
   ln -s ~/Sites/raptorpack ~/.config/rex/extensions
   ```

   A checkout of rex-extensions 1.x works too: after a `git pull` it is this
   repository.

2. Add this line to `~/.config/rex/init.lua`:

   ```lua
   require("extensions.rex-crab-pond")
   ```

3. Run `rex config reload`.

### Agent setup

The pond opens for all six agents without extra configuration. Optional
per-agent setup unlocks outfits and exact session tracking:

| Agent | Optional setup for rex-crab-pond | What it adds |
| --- | --- | --- |
| **Claude Code** | Save status line input (`jq`). [Setup →](../agents/README.md#claude-code) | Model and effort outfits, session name, and monitor descriptions |
| **Codex** | None | Thread name, effort outfits and subagent crabs work out of the box. [Details →](../agents/README.md#codex) |
| **Antigravity CLI (`agy`)** | Configure `agy-statusline.sh` (`jq`). [Setup →](../agents/README.md#antigravity-cli-agy) | Effort outfits for models without an effort suffix in their ID |
| **Pi** | Link `pi-rex-status.ts` into Pi's extensions. [Setup →](../agents/README.md#pi) | Exact session matching (including `--session` / `/resume`) and thinking-level outfits |
| **OpenCode** | None | Model variant outfits and subagent crabs work out of the box (OpenCode 2.x). [Details →](../agents/README.md#opencode) |
| **Cursor** | None | Chat name and model work out of the box. [Details →](../agents/README.md#cursor) |

`rex config reload` doesn't restart the watcher: the new copy quits while
the old one runs. To load a changed `watcher.lua`, stop the running watcher
first, or restart Rex Server. The crab panes reopen with the new `pond.lua`:

```sh
pkill -f 'rex-crab-pond/watcher\.lua'; rex config reload
```

Coming from cc-crab-pond, its earlier name: change the `require` line, then run
`pkill -f 'cc-crab-pond/watcher\.lua'; rex config reload`. The palette actions
are now named `rex_crab_pond_toggle` and `rex_crab_pond_auto_show`.

### Update

```sh
git -C ~/.config/rex/extensions pull
pkill -f 'rex-crab-pond/watcher\.lua'; rex config reload
```

### Uninstall

1. Remove `require("extensions.rex-crab-pond")` from `~/.config/rex/init.lua`,
   along with any bindings to its actions.
2. Stop the watcher, then reload the config:

   ```sh
   pkill -f 'rex-crab-pond/watcher\.lua'; rex config reload
   ```

3. Close any crab panes that are still open.

`settings.json` stays, so adding the line back keeps your choice. Delete the
checkout only when no other extension in it is loaded.

## Palette actions

| Action | What it does |
| --- | --- |
| Toggle Crabs Pane | Opens the pane in the focused tab, with or without an agent in it, or closes the one it has. A pane it opens in an agent's tab still closes after the tab's last agent |
| Crabs Pane Auto-Show | Asks On or Off: whether the pane opens by itself when an agent starts in a tab. On by default. From the CLI: `rex do rex_crab_pond_auto_show on=false` |

The choice is saved as `{"auto_show": false}` in `rex-crab-pond/settings.json`,
which git ignores, with no config reload. It applies to tabs where an agent
starts from then on; open panes stay. To
bind a key, use `rex.bind` with `rex_crab_pond_toggle` or `rex_crab_pond_auto_show`.

## Behavior

- The crab pane keeps about 9% of the tab's height. That's enough on a large
  display for three rows of crabs and a blank row. When Rex re-balances the
  tab, the pane is sized again.
- Each crab is 14 × 12 pixels, drawn with octant characters (2 × 4 pixels per
  cell), so it takes 7 columns by 3 rows. Rex draws these characters itself.
  In a pane under 3 rows, crabs get squatter and keep their hats.
- A crab pane you close stays closed until the tab has no agent left, or you
  run Toggle Crabs Pane.
- When the watcher starts, it replaces leftover crab panes with new ones.
- A pond in a tab you aren't looking at stops drawing and checking programs,
  and a visible one skips frames where nothing moved, so ponds cost little
  CPU. It looks again soon after Rex reports a change: a pane's size,
  program, status or ports, or the tab you're on. A hidden pond ignores
  changes to the panes of other tabs, and looks again at once when you switch
  tabs.
- rex-resume doesn't save crab panes. They come back with the resumed agent.
- Watcher errors go to `~/.config/rex/state/rex-crab-pond.log`. The pane shows
  its own errors.

The crab art is redrawn at half size after
[crab-band](https://github.com/MaxHarfen/crab-band) (MIT), whose crab follows
Clawd, Claude Code's mascot by Anthropic.

## Troubleshooting

| Symptom | What to check |
| --- | --- |
| No pond opens | Start a supported agent, or run **Toggle Crabs Pane** from the palette. Check auto-show if you want new agent tabs to open it automatically. |
| Claude has no model or effort outfit | Check `jq`, the [Claude status line setup](../agents/README.md#claude-code) and the saved session JSON. Wait for the next agent reply to refresh it. |
| An agy crab always wears a robot outfit | Its model ID has no effort suffix. Configure `agy-statusline.sh` with `jq` and restart agy; see [agy setup](../agents/README.md#antigravity-cli-agy). |
| A Pi crab shows the wrong session or generic agent crab | Link `pi-rex-status.ts` and restart Pi; see [Pi setup](../agents/README.md#pi). |
| A Codex crab has the wrong title | Give threads in the same folder distinct names; see [Codex discovery](../agents/README.md#codex). |
| An OpenCode crab shows as a generic agent crab | Send the first prompt and check that OpenCode 2.x's database exists; see [OpenCode discovery](../agents/README.md#opencode). |
| A crab says `+N` | More crabs exist than fit in the pane. Make it taller to show more rows. |
| Updated art or watcher code does not appear | Run the watcher restart command under Install, or restart Rex Server, so the crab panes reopen. |

Inspect watcher errors with `tail -n 50 ~/.config/rex/state/rex-crab-pond.log`.
Pane errors appear in the pane itself. See [Uninstall](#uninstall)
to disable the pond while preserving its settings.

## Files

| File | What it does |
| --- | --- |
| `init.lua` | Starts the watcher and defines the palette actions |
| `settings.lua` | Reads and writes `settings.json`, and finds where a crab pane goes in a tab |
| `watcher.lua` | Opens and closes the panes |
| `pond.lua` | Runs in each pane: finds what runs, lays out and draws the crabs. Finds each agent's session through [`../agents/`](../agents/README.md) |
| `sprites.lua` | The pixel art |
| `glyphs.lua` | Maps each 2 × 4 pixel pattern to its character, generated from Unicode 16's `UnicodeData.txt` |

## Tests

```sh
rex do ~/.config/rex/extensions/rex-crab-pond/test.lua
```

The tests mock Rex. They don't touch live sessions.
