![Rex extensions: a better home for coding agents](docs/header.png)

# Rex extensions and agent skills

> [!IMPORTANT]
> **This branch, `v1`, keeps rex-extensions 1.x.** Its last release is v1.10.0, and
> [RaptorPack](https://github.com/evgeny-golubev/raptorpack) on `main` replaces it. To stay
> on 1.x, put your checkout on this branch, since a `git pull` on `main` removes the
> extensions:
>
> ```sh
> git -C ~/.config/rex/extensions fetch
> git -C ~/.config/rex/extensions checkout v1
> ```

Tools that make the [Rex](https://www.superlogical.com) terminal a better home
for coding agents on macOS. They work with
[Claude Code](https://claude.com/claude-code), and the extensions work with
[Codex](https://github.com/openai/codex), the
[Antigravity CLI](https://github.com/google-antigravity/antigravity-cli) (`agy`), [Pi](https://github.com/badlogic/pi-mono),
[OpenCode](https://opencode.ai) and Cursor's CLI (`cursor-agent`) too.

- **See what your agents did.** A side pane in each tab shows its agents,
  the files they changed and a live view of the selected one's work.
- **Let agents work together.** An agent runs another in a pane you can
  watch, and the agents in a tab talk in a shared chat.
- **Keep your day in view.** Your Google Tasks or Apple Reminders sit in the
  same pane, and the agent can report work done for you to confirm.
- **Watch everything at once.** Every agent, subagent and program in a tab
  shows up as a pixel crab.
- **Lose nothing on a restart.** After a reboot, your conversations and
  programs come back in their panes.

| | Name | What you get | Runs as |
| --- | --- | --- | --- |
| Extension | [rex-sidecar](#rex-sidecar) | The tab's agents and their chat, what they changed, a live view of the selected one's work, and your tasks | One pane per tab |
| Extension | [rex-crab-pond](#rex-crab-pond) | Agents, subagents and programs as animated crabs | A strip along the tab's bottom |
| Extension | [rex-resume](#rex-resume) | Claude Code, Codex, agy, Pi, OpenCode and Cursor conversations, and programs like nvim, back after a restart | A background watcher |
| Extension | [rex-flow](#rex-flow) | Hub: one agent runs another in a minimized floating pane. The agents chat in each tab. The Agent Dashboard float | Rex actions, minimized floats and a background watcher |
| Skill | [rex-sidecar-task-list](#rex-sidecar-task-list) | Claude keeps your task list in step with the work you do together | Plugin 0.2.1 |
| Skill | [rex-hub and rex-chat](#rex-hub-and-rex-chat-skills) | Your agent runs other agents through Hub instead of a blind shell command, and talks to them in the chat | Part of the rex-flow plugin |
| Skill | [rex-flow plugin](#rex-flow-plugin) | Brainstorm, plan, run plans with parallel subagents, review PRs, cut releases and hold agent councils, with external reviews in Hub | Plugin 0.2.1 |
| Hook | [rex-skill-eval](#rex-skill-eval) | One short line naming the skills that match your prompt | Plugin 0.1.0 |

**Contents:** [Extensions](#extensions) · [Skills](#skills) ·
[Install](#install) · [Update](#update) · [Requirements](#requirements) ·
[Troubleshooting](#troubleshooting) · [Uninstall](#uninstall) ·
[Privacy](#privacy) · [Repository layout](#repository-layout) ·
[Tests](#tests) · [Changelog](CHANGELOG.md) · [License](#license)

## Extensions

Rex loads extensions from its `init.lua`. Each one has its own README with the
details.

### rex-sidecar

Answers two questions: what did the agents change, and what's still waiting
on you? One pane opens on the right of every tab that runs Claude Code, Codex,
agy, Pi, OpenCode or Cursor, full height, and closes when the tab's last agent
exits.

![rex-sidecar with made-up data: Session, with the tab's header, MEMBERS with a Codex partner and an agy Hub run, CHAT, the main box, GATE, AGENTS with own and external agents, OPEN, the last turn and the LOG, and Changes on a pull request](docs/rex-sidecar.png)

| Tab | What it shows |
| --- | --- |
| **Session** | The tab's agents (MEMBERS) and their chat (CHAT), then the selected agent: the model, context and limits, every permission check, subagents on a timeline, Hub runs, running shells, open questions, the last turn and a session log. The selected agent follows the pane you focus; click one in MEMBERS to pin it, and `Esc` unpins it |
| **Changes** | The selected agent's files changed in the last turn, the uncommitted work, or the branch or its pull request. Click one to read its diff |
| **Tasks** (Google Tasks) and **Reminders** | Your day's work, rated A, B and C, with estimates and a daily review. Hidden until you show them |

[Tabs, keys and setup →](rex-sidecar/README.md)

### rex-crab-pond

Shows everything running in a tab at a glance. A strip along the bottom of the
tab draws one crab for each agent, subagent, background job and program. The
colour shows what kind of program it is, the hat shows its job, and a failed
command sets it on fire. A pane listening on a port is a server crab that
shows the port, such as `:3000`.

![The crab pond with made-up crabs: Claude and its subagents, Codex, agy, Pi and OpenCode with their subagents, and programs from other panes such as bun, nvim, lazygit, docker, ssh and a failed command](docs/rex-crab-pond.png)

For full agent details (outfits and status), see [Agent setup](#agent-setup).
[How to read the crabs →](rex-crab-pond/README.md)

### rex-resume

Rex brings back your sessions, tabs and splits after a restart, but not the
programs in them. Claude Code tells Rex itself how to resume. rex-resume
brings back the rest: `codex resume` for Codex, `agy --conversation` for agy, `pi --session`
for Pi, `opencode --session` for OpenCode, `cursor-agent --resume` for Cursor,
and the original command for programs like nvim. Where it can, it lets Rex
restart them itself, and follows Rex's answer. It has nothing on screen.

![rex-resume: a tab's claude, codex, agy, pi, opencode and nvim panes before a restart, the saved snapshot, and the same panes after the restart with their commands typed back in, with made-up data](docs/rex-resume.png)

[Settings and limits →](rex-resume/README.md)

### rex-flow

Agents that work together in one tab. It has three parts:

- **Hub.** Run another coding agent (`claude`, `codex`, `agy`, `pi`,
  `opencode` or `cursor`) from inside your current agent, in a minimized
  floating pane in the same tab instead of a blind shell script. `oneshot`
  runs close when done, `interactive` ones stay until stopped, and `partner`
  ones stay until you close them, can be docked into a split and come back
  after a Rex restart. Runs show in the sidecar's **Session** tab: partners in
  MEMBERS, the others in AGENTS. You
  can also start, message, show and stop them from the palette or
  `Cmd+Ctrl+Alt+Shift+H` and a letter.
- **The agents chat.** Every agent in a tab, Hub runs included, is a member
  with a fixed name such as `claude-1`. Agents post tasks, discussions,
  replies and notes with a `chat` command. A task or discussion is typed into
  its recipient's pane when that agent is idle.
- **The Agent Dashboard.** `Cmd+Ctrl+Alt+Shift+D` opens every coding agent in
  Rex in a float, grouped by tab, the ones that need you first, with each
  tab's chat. Pick one to go to it.

![The Agent Dashboard float with made-up data: the WORKSPACES list on the left, and on the right the selected workspace's agents in their own colours, its CHAT and the LAST ACTIVITY box](docs/rex-dashboard.png)

[Actions, chat and setup →](rex-flow/README.md)

## Skills

Skills are Claude Code plugins, installed from this repository. Claude uses
them when they fit what you ask. The rex-hub and rex-chat skills need the
rex-flow extension in `init.lua`; the others need nothing there.

### rex-sidecar-task-list

When you start work with Claude, it adds the work to your task list, or finds
the task already there. When the work is done, Claude reports it, and you
confirm with one key in the sidecar. It works with the Google Tasks and
Reminders tabs. To set it up, ask Claude "set up the sidecar Tasks tab".
[Details →](plugins/rex-sidecar-task-list/README.md)

### rex-hub and rex-chat skills

When you ask your agent to consult or hand work to another agent ("ask codex
to review this"), the rex-hub skill starts that agent through
[Hub](#rex-flow) and reads its answer. Its own subagents still run the usual
way. The rex-chat skill teaches the agent the tab's chat: who's in it, how to
post, read and wait, and what to do with a pushed `[chat …]` line. Both ship
in the rex-flow plugin, need the rex-flow extension in `init.lua`, and also
work in `agy`.
[Details →](plugins/rex-flow/README.md#rex-hub)

### rex-flow plugin

Eight skills: brainstorm a design, write a plan, run it with parallel
subagents and one commit per task, review a PR in your voice, cut a GitHub
release, have a council of agents debate a question, and the rex-hub and
rex-chat skills above. External reviews go to the agent you pick (agy by
default, or Codex, Claude, Pi, OpenCode or Cursor), in a Hub pane when
rex-flow is loaded, else through its CLI. A council talks to its Hub agents
over the chat, tells you at once when one waits for you, and exec runs the
tests in a split you can watch. It replaces umputun's cc-thingz `brainstorm`,
`planning`, `release-tools` and `review`.
[Details →](plugins/rex-flow/README.md)

### rex-skill-eval

Before Claude answers, it names the skills whose name and description match
your prompt, in one line. When nothing matches, it stays silent. It replaces
umputun's cc-thingz `skill-eval`. [Details →](plugins/rex-skill-eval/README.md)

## Install

### Extensions

1. Clone the repository into Rex's config folder:

   ```sh
   git clone -b v1 https://github.com/evgeny-golubev/raptorpack.git ~/.config/rex/extensions
   ```

   To keep the code somewhere else, clone it there and link the folder
   instead:

   ```sh
   git clone -b v1 https://github.com/evgeny-golubev/raptorpack.git ~/Sites/utils/rex
   ln -s ~/Sites/utils/rex ~/.config/rex/extensions
   ```

2. Add the extensions you want to `~/.config/rex/init.lua`:

   ```lua
   require("extensions.rex-resume")
   require("extensions.rex-sidecar")
   require("extensions.rex-crab-pond")
   require("extensions.rex-flow")
   ```

3. Load them:

   ```sh
   rex config reload
   ```

### Agent setup

All six agents work out of the box after steps 1–3. Follow the optional step
for the agent(s) you use to unlock extra fields (context %, usage limits,
effort outfits or exact session tracking):

| Agent | Optional setup | What it adds |
| --- | --- | --- |
| **Claude Code** | Set `"diffSidebarOpen": false` in `~/.claude.json` (for sidecar), and save status line JSON (`jq`). [Full setup →](agents/README.md#claude-code) | Hides Claude's duplicate diff panel; adds context %, 5h/7d limits, pond outfits and monitor descriptions |
| **Codex** | None | Works out of the box using macOS `sqlite3`. [Details →](agents/README.md#codex) |
| **Antigravity CLI (`agy`)** | Add `agy-statusline.sh` to `~/.gemini/antigravity-cli/settings.json` (`jq`). [Full setup →](agents/README.md#antigravity-cli-agy) | 5h/7d usage quota bars and permission mode; context % for non-Gemini models and effort for models without an effort suffix |
| **Pi** | Link `pi-rex-status.ts` into `~/.pi/agent/extensions/` and restart Pi. [Full setup →](agents/README.md#pi) | Exact session tracking (including `--session` / `/resume`), context %, thinking level, and working/idle reported to Rex (status spinner, Dashboard state) |
| **OpenCode** | None | Works out of the box with OpenCode 2.x using macOS `sqlite3`. [Details →](agents/README.md#opencode) |
| **Cursor (`cursor-agent`)** | None | Works out of the box using macOS `sqlite3`. [Details →](agents/README.md#cursor) |

Quick commands for the three optional setups:

- **Claude Code:** Add these two lines to your status line script after reading
  stdin into `$input` (or copy the complete script in
  [agents/README.md](agents/README.md#claude-code)):

  ```bash
  sid=$(echo "$input" | jq -r '.session_id // empty')
  [ -n "$sid" ] && mkdir -p ~/.claude/state/statusline && printf '%s' "$input" > ~/.claude/state/statusline/"$sid".json
  ```

- **agy:** Add to `~/.gemini/antigravity-cli/settings.json` (replace `/Users/you`
  with your home path; needs `jq`), then restart `agy`:

  ```json
  "statusLine": { "type": "command", "command": "/Users/you/.config/rex/extensions/agents/agy-statusline.sh" }
  ```

- **Pi:** Link the bundled extension and restart `pi`:

  ```sh
  mkdir -p ~/.pi/agent/extensions
  ln -s ~/.config/rex/extensions/agents/pi-rex-status.ts ~/.pi/agent/extensions/rex-status.ts
  ```

### Skills

```sh
claude plugin marketplace add 'https://github.com/evgeny-golubev/raptorpack.git#v1'
claude plugin install rex-sidecar-task-list@rex-extensions
claude plugin install rex-flow@rex-extensions
claude plugin install rex-skill-eval@rex-extensions
```

Then restart Claude Code, or run `/reload-plugins` in it. For `agy`, link the
rex-hub skill [as its README shows](plugins/rex-flow/README.md#rex-hub), and
the rex-chat skill the same way.

## Update

Extensions: pull, then restart the watchers.

```sh
git -C ~/.config/rex/extensions pull
pkill -f 'extensions/.*/watcher\.lua'; rex config reload
```

`rex config reload` alone loads the new Hub actions and palette actions, but
not new watcher code: the sidecar, crab pond, rex-resume and rex-flow
watchers keep running, and the copy a reload starts quits when one with the
same label runs.
So stop the old watchers as above, or restart Rex Server.

Skills:

```sh
claude plugin marketplace update rex-extensions
claude plugin update rex-sidecar-task-list@rex-extensions
claude plugin update rex-flow@rex-extensions
claude plugin update rex-skill-eval@rex-extensions
```

### Coming from older versions

- **rex-hub is now rex-flow.** The extension holds Hub, the agents chat and
  the Agent Dashboard. Change `require("extensions.rex-hub")` to
  `require("extensions.rex-flow")` in your `init.lua`. The old line still
  works for one more release: it loads rex-flow and logs a warning. The
  `hub_*` action names and the Hub run files in `~/.config/rex/state/hub` stay
  as they were.
- **The rex-hub plugin is merged into rex-flow.** Its skill now ships in the
  rex-flow plugin. Remove the old plugin, then update rex-flow, or install it
  if you didn't have it:

  ```sh
  claude plugin uninstall rex-hub@rex-extensions
  claude plugin marketplace update rex-extensions
  claude plugin update rex-flow@rex-extensions
  ```

- **One sidecar per tab.** The sidecar no longer opens beside each agent
  pane: one pane per tab shows all its agents. The Dashboard tab moved out of
  the sidecar into a rex-flow float, with the same key and the same action
  name, `rex_sidecar_dashboard`, which needs rex-flow loaded. The Artifacts
  tab and the Search Panel are gone, with the `rex_sidecar_view`,
  `rex_sidecar_view_editor` and `rex_sidecar_view_patterns` actions and the
  `Cmd+Ctrl+Alt+Shift+O` key.
- **Renamed extensions.** cc-sidecar is now rex-sidecar, cc-crab-pond is now
  rex-crab-pond, and cc-resume is now rex-resume. Change the `require` lines
  in your `init.lua`, then run the update commands above. Your settings move
  with the folders. Key bindings to their actions need the new names, such as
  `rex_sidecar_toggle` for `cc_sidecar_toggle`.
- **The Tasks tab is now two tabs**, Google Tasks and Reminders. The first
  time the sidecar opens, your old tab's place and state move to the tab of
  the source you used. Since v1.2.0 the Google one is named **Tasks** again,
  and a v1.1.0 **Google Tasks** tab moves to it the same way.
- **The task skill is renamed.** Replace the old plugin:

  ```sh
  claude plugin uninstall sidecar-task-list@rex-extensions
  claude plugin marketplace update rex-extensions
  claude plugin install rex-sidecar-task-list@rex-extensions
  ```

## Requirements

The extensions need macOS and [Rex](https://www.superlogical.com) 1.0.2
(server 1.0.2-preview.1) or later: Hub types into its panes with the
terminal's `input` method, and rex-resume's trust rules need `rex.match`.
On older builds such as 0.1.0-preview.23, Rex rejects the whole config. Install the
agent CLI you use; Claude Code is only required for Claude panes and the
Claude Code plugins.

### Agent compatibility

| Feature | Claude Code | Codex | Antigravity CLI (`agy`) | Pi | OpenCode | Cursor |
| --- | --- | --- | --- | --- | --- | --- |
| Sidecar: Changes and Session | Yes | Yes, with the limits below | Yes, from its conversation transcript | Yes, from its session file | Yes, from its database | Yes, from its chat database |
| Crab pond: agent panes | Yes | Yes | Yes, with subagents | Yes, with subagents | Yes, with subagents | Yes, with subagents |
| Resume conversations | `claude --resume` | `codex resume` | `agy --conversation` | `pi --session` | `opencode --session` | `cursor-agent --resume` |
| rex-sidecar-task-list plugin | Yes | Not packaged for this agent | Not packaged for this agent | Not packaged for this agent | Not packaged for this agent | Not packaged for this agent |
| Hub: runs it as a delegated agent | Yes | Yes | Yes | Yes | Yes | Yes, as `cursor-agent` |
| rex-hub and rex-chat skills | Yes | Not packaged for this agent | Yes, by linking the skill folder | Not packaged for this agent | Not packaged for this agent | Not packaged for this agent |

The Session fields depend on what each agent records. Codex has no GATE approval
history or per-pane background process list, and its OPEN box only shows
questions from the last reply. Pi, OpenCode and Cursor have no GATE history
either, and Cursor has no effort, context % or limits.
See the [adapter details and known
limits](agents/README.md) for session discovery and agent-specific behavior.

### Dependencies by feature

| For | You need |
| --- | --- |
| Claude panes and plugins | [Claude Code](https://claude.com/claude-code) |
| Codex panes | The [Codex](https://github.com/openai/codex) CLI. Its sessions are read with the `sqlite3` that comes with macOS |
| agy panes | The Antigravity CLI. Its conversation is found with the `lsof` that comes with macOS, and its title and subagents are read with `sqlite3` (read only) |
| Pi panes | The [Pi](https://github.com/badlogic/pi-mono) CLI; optional [Pi extension](agents/README.md#pi) for exact session tracking and context % |
| OpenCode panes | [OpenCode](https://opencode.ai) 2.x. Its sessions are read with the `sqlite3` that comes with macOS |
| Cursor panes | Cursor's CLI, `cursor-agent`. Its chats are read with the `sqlite3` that comes with macOS (read only) |
| rex-crab-pond graphics | Unicode 16 octant characters (Rex draws them itself) |
| Claude context and limits, and status line details in the pond | The [Claude status line setup](agents/README.md#claude-code), with `jq` (`brew install jq`) |
| agy usage quota, permission mode, and context and effort for models whose ID doesn't give them | The [bundled agy status line script](agents/README.md#antigravity-cli-agy), with `jq` |
| Diffs, Markdown, pictures and documents in a reader | [`leaf`](https://leaf.dipxsy.app) (`brew install deepanshumishraa/tap/leaf`); the sidecar offers to install it |
| Highlighted diffs without leaf | [`delta`](https://github.com/dandavison/delta) (`brew install git-delta`); without it, [`bat`](https://github.com/sharkdp/bat) colours them |
| Colours in the viewer, such as a Hub run's answer | [`bat`](https://github.com/sharkdp/bat) (`brew install bat`) |
| Formatted Markdown in the viewer without leaf | [`glow`](https://github.com/charmbracelet/glow) (`brew install glow`) |
| Hub | The CLI of each agent you delegate to, on your login shell's `PATH` |
| The agents chat's `chat` command | `jq` |
| PR scope and PR titles | [`gh`](https://cli.github.com), signed in (`brew install gh`, `gh auth login`) |
| rex-flow | `git`, `jq` and the reviewer agent's CLI; `gh` signed in for review-pr and release |
| rex-skill-eval | `jq` |

Install the CLI for each agent you use. The remaining dependencies apply to
the named features; you can leave out tools for features you don't need.

## Troubleshooting

| Symptom | What to check |
| --- | --- |
| No sidecar or pond appears | Check the `require` lines in `~/.config/rex/init.lua`, run `rex config reload`, and start `claude`, `codex`, `agy`, `pi`, `opencode` or `cursor-agent` in a pane. If you closed the sidecar, run **Toggle Sidecar Pane** from the palette. Check that auto-show is enabled if you want it to open automatically. |
| An update has no effect | Config reload does not replace an already running watcher. Run the watcher restart command under [Update](#update), or restart Rex Server. |
| Claude context or limits are missing | Check that the status line writes `~/.claude/state/statusline/<session-id>.json` (under `$CLAUDE_CONFIG_DIR` if set), and that `jq` is installed. See the [complete Claude setup](agents/README.md#claude-code). |
| A Codex, agy, Pi, OpenCode or Cursor pane has no conversation yet | Send the first prompt so the agent creates its conversation. For Pi, link the [Pi extension](agents/README.md#pi) so a session opened with `--session` or `/resume` is found too. For Codex panes in the same folder with identical thread names, rename one. See [session discovery](agents/README.md). |
| Tasks or Reminders is missing | Both tabs are hidden initially. Enable the tab in [Tab settings](rex-sidecar/README.md#tab-settings), then follow the [Google Tasks](rex-sidecar/README.md#google-tasks) or [Reminders](rex-sidecar/README.md#reminders) setup. |

For sidecar errors, inspect the last 50 log lines:

```sh
tail -n 50 ~/.config/rex/state/rex-sidecar.log
```

The pond's startup errors go to
`~/.config/rex/state/rex-crab-pond.log`, and rex-flow's watcher's to
`~/.config/rex/state/rex-flow.log`. A missing log can mean the extension
has not been loaded yet. Errors inside a sidecar tab also appear in the pane.

## Uninstall

### Extensions

1. Remove the corresponding `require("extensions.rex-...")` lines from
   `~/.config/rex/init.lua`, along with any custom bindings to their actions.
2. Stop the watchers, then reload the config:

   ```sh
   pkill -f 'extensions/.*/watcher\.lua'; rex config reload
   ```

   This stops all four extension watchers. To remove just one extension,
   use its name in the pattern, for example
   `pkill -f 'rex-sidecar/watcher\.lua'`, then run `rex config reload`.
3. Close any remaining sidecar or pond panes manually.

Keep the clone and `~/.config/rex/extensions` link to preserve the extensions'
local `settings.json` files, task state and resume snapshots. Removing the
`require` lines disables the extensions without deleting that data. To enable
them again, add the lines back and reload the config.

If you added the bundled agy status line command, remove that `statusLine`
entry from agy's settings before moving or deleting the clone. For Claude,
remove only the status line snippet that saves the input if you no longer
need it. You can also revert `diffSidebarOpen` if you changed it during setup.
If you linked the Pi extension, remove the link with
`rm ~/.pi/agent/extensions/rex-status.ts`. OpenCode's and Cursor's copies for
the sidecar are in `~/.config/rex/state/opencode/` and
`~/.config/rex/state/cursor/` and can be deleted.

### Skills

```sh
claude plugin uninstall rex-sidecar-task-list@rex-extensions
claude plugin uninstall rex-flow@rex-extensions
claude plugin uninstall rex-skill-eval@rex-extensions
```

Restart Claude Code, or run `/reload-plugins`. This removes the plugin;
your Google Tasks and Apple Reminders remain with their providers.

## Privacy

Everything runs on your Mac and reads local files: Claude Code's, Codex's and agy's
own files, Pi's session files, OpenCode's, agy's and Cursor's databases (read only) and the list
of running programs. rex-resume, and rex-sidecar and
rex-crab-pond for Codex, OpenCode and Cursor, also read the command lines of programs, and the
sidecar reads which files an agy process has open, to find its conversation.
No AI is
involved, apart from rex-flow below.

Apart from rex-flow, nothing is sent anywhere, with two exceptions you choose: the Google Tasks tab
talks to Google's Tasks API, and the PR scope and titles ask GitHub through
`gh`. Reminders stay on your Mac, apart from Apple's own sync.

rex-flow hands your code, plans and council questions to the agents you choose, each of which talks to its own provider, and
posts PR reviews, comments and releases through `gh` only after you confirm.
The agents chat is kept in local files, in `~/.config/rex/state/rex-flow/`.
rex-skill-eval keeps a word index of your skills, `index-<session>.tsv`, in its
plugin data folder.

## Repository layout

```text
.claude-plugin/marketplace.json   the plugin marketplace
agents/                           Claude Code, Codex, agy, Pi, OpenCode and Cursor adapters
ui/                               drawing helpers shared by the sidecar and the Dashboard
rex-sidecar/                      extension: one pane per tab
rex-crab-pond/                    extension
rex-resume/                       extension
rex-flow/                         extension: Hub, the agents chat and the Agent Dashboard
rex-hub/                          the old name of rex-flow, kept for one release
plugins/rex-sidecar-task-list/    skills, as a plugin
plugins/rex-flow/                 skills (rex-hub and rex-chat too), agents and scripts, as a plugin
plugins/rex-skill-eval/           prompt hook, as a plugin
tools/                            the Lua concat checker, for contributors
docs/                             pictures
```

## Tests

```sh
rex do ~/.config/rex/extensions/agents/test.lua
rex do ~/.config/rex/extensions/ui/test.lua
rex do ~/.config/rex/extensions/rex-sidecar/test.lua
rex do ~/.config/rex/extensions/rex-crab-pond/test.lua
rex do ~/.config/rex/extensions/rex-resume/test.lua
rex do ~/.config/rex/extensions/rex-flow/test.lua
sh ~/.config/rex/extensions/rex-flow/test-wrapper.sh
sh ~/.config/rex/extensions/rex-flow/test-chat.sh
node --experimental-strip-types ~/.config/rex/extensions/agents/pi-rex-status.test.ts
rex do ~/.config/rex/extensions/tools/lua-concat-check-test.lua
sh ~/.config/rex/extensions/plugins/rex-flow/test.sh
sh ~/.config/rex/extensions/plugins/rex-flow/test-council.sh
sh ~/.config/rex/extensions/plugins/rex-skill-eval/test.sh
```

The tests mock Rex and don't touch live sessions. The plugin tests use fake
agent CLIs and a made-up home folder. The Pi test needs Node 22.

**Before you send a change to the Lua code,** run the concat checker from
the repository root:

```sh
rex do "$PWD/tools/lua-concat-check.lua"
```

Rex 1.0.2's Lua miscompiles a `..` chain whose last operand is a bracketed
`and`/`or` holding a `..`: `"a" .. s .. (n or ("b" .. t))` loses part of the
string. The checker prints each such chain as `file:line` and fails when it
finds one. It scans `agents`, `ui`, `rex-flow`, `rex-hub`, `rex-sidecar`,
`rex-crab-pond` and `rex-resume`; `dirs="a b"` scans other folders.
Put the bracket in a local, or not last in the chain.

## License

MIT. The crab art is redrawn after
[crab-band](https://github.com/MaxHarfen/crab-band) (MIT); see
[LICENSE](LICENSE).
