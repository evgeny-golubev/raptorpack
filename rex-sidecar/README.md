# Rex Sidecar

**Your coding agents' flight deck, docked right beside them.** It shows the
agents in a tab, what changed, what each one is doing now, and what's still
waiting on you. The pane opens by itself.

- **One per tab**: a `Sidecar: <tab>` pane opens on the right of every tab
  that runs a coding agent, full height, and closes when the tab's last agent
  exits.
- **Session**: the tab's agents and their chat at the top, then the selected
  agent, live. Context and limits, every permission check, subagents on a
  timeline, running shells, open questions and a log.
- **Changes**: the files touched in the last turn, the uncommitted work, or
  the whole branch or pull request. Click one for a highlighted diff.
- **Tasks** and **Reminders**: the day's work from Google Tasks or
  Apple Reminders. The agent can report a task done, and you confirm it.
- **Works with Claude Code, Codex, agy** (the [Antigravity CLI](https://github.com/google-antigravity/antigravity-cli)), **Pi, OpenCode and Cursor** (`cursor-agent`).

**Once installed:** add `require("extensions.rex-sidecar")` to
`~/.config/rex/init.lua`, run `rex config reload`, and start `claude`, `codex`,
`agy`, `pi`, `opencode` or `cursor-agent` in a tab. [Full install →](#install)

**On this page:** [Changes](#changes) · [Session](#session) ·
[Task tabs](#task-tabs) · [Keys and mouse](#keys-and-mouse) ·
[Tab settings](#tab-settings) · [Tab plugins](#tab-plugins) ·
[Install](#install) · [Troubleshooting](#troubleshooting) · [Files](#files) ·
[Tests](#tests)

![Sidecar panes with made-up data: Session, with the tab's header, MEMBERS with a Codex partner and an agy Hub run, CHAT, the main box, GATE, AGENTS, HUB, OPEN, the last turn and the LOG, and Changes on a pull request](../docs/rex-sidecar.png)

If you use Claude Code, turn off its own diff panel with
`"diffSidebarOpen": false` in `~/.claude.json`.

The Changes tab works with all six agents. Session only shows
fields the agent records: Codex, agy, Pi, OpenCode and Cursor have no GATE
approval history or per-pane background process list. See the
[agent compatibility table](../README.md#agent-compatibility) and
[adapter details](../agents/README.md).

The Dashboard tab, the Artifacts tab and the Search Panel are gone. The Agent
Dashboard is now a float in [rex-flow](../rex-flow/README.md#agent-dashboard),
with the same key, `Cmd+Ctrl+Alt+Shift+D`.

The pane redraws every 2 seconds, and every second while a clock runs. Its
look follows [Flightdeck](https://github.com/scasella/claude-flightdeck), a
Claude Code mod. Each section is a box in its own colour, and gauges are
cells. An empty section takes no room. Below 36 columns, boxes become plain
headings. Each frame is drawn in one go, so a pane resized in a background tab
comes back whole and doesn't flicker.

The main and turn boxes, the title and the effort bar take the agent's
colours. Claude runs from terracotta to soft clay, with clay subagents.
Codex runs from blue to indigo, with periwinkle subagents. agy runs through Google's four colours,
with light blue subagents. Pi runs from pink to orchid, with blush
subagents. OpenCode runs from slate to silver, with misty subagents. Cursor
runs from teal to seafoam, with seafoam subagents. The
crab pond uses the same colours, from each adapter's `theme` in
[`../agents/`](../agents/README.md).

![Four Session tabs with made-up data: a Codex session in blue and indigo, an agy session in Google's four colours, an OpenCode session in silver and a Cursor session in teal, each with its open question and log](../docs/rex-sidecar-themes.png)

## Changes

The top box shows the branch, its added and removed lines, and `≣`. Click `≣`
to switch between a list and a folder tree. Below the branch are up to three
scopes:

| Scope | What it lists | Where it comes from |
| --- | --- | --- |
| **Last Turn** | Files the agent edited since your last prompt | The agent's transcript |
| **Uncommitted** | Staged and unstaged files. The tree shows them together | `git status`, `git diff` |
| **PR** | Everything since the branch left the base of its open GitHub pull request, uncommitted work included. Replaces Branch | `gh pr view`, then `git diff` against `origin/<base>`, or `<base>` |
| **Branch** | Everything since the branch left `main`, uncommitted work included | `git diff` against `origin/HEAD`, or `main` or `master` |

- On the default branch itself there's no Branch scope.
- PR and Branch say what they compare with, such as `vs develop · #12`.
- The PR scope needs [gh](https://cli.github.com), signed in. Without it, or
  offline, you get Branch.
- The pull request is looked up when you open Changes, when the branch or
  repository changes, and every 5 minutes while Changes is open.
- The tab's count is the number of uncommitted files.

**Reading a diff.** Click a file, or select it and press `Enter`. The diff
opens in a floating pane, and `q` closes it. With
[leaf](https://leaf.dipxsy.app) installed, the diff opens in leaf: old and new
side by side, `i` for one column, `c` to comment, `?` for its keys. Without
leaf, [delta](https://github.com/dandavison/delta) highlights the code, side by
side when the pane is 120 columns or wider, and without delta
[bat](https://github.com/sharkdp/bat) colours the added and removed lines.

When leaf is missing, the first diff or file a sidecar opens asks once, in the
palette, whether to install it with Homebrew: **Install with Homebrew**, **Not
now** or **Don't ask again**. The install runs in a float, so you see it. Run
**Rex View: Install leaf** from the palette to be asked again.

**The tree.** Folders come before files. Click a folder, or select it and press
`Enter`, to fold it. A folded folder shows how many files it holds. Folds are
saved in `settings.json`, per repository.

**Limits.** Last Turn depends on recorded edit tools: Claude's Edit and Write,
Codex's file-change events, agy's file-edit calls, Pi's edit and write,
OpenCode's edit, patch and write, or Cursor's Write, Edit, StrReplace,
MultiEdit and Delete. A file changed only
through a shell command (`sed`, a formatter) may not show there; use
Uncommitted to see git changes. Outside a git repository, Last Turn is the
only scope. An agent update that changes its transcript format can empty
Last Turn or Session.

Changes follows the [selected agent](#the-selected-agent): its folder and its
repository.

## Session

Session opens first. Its top line shows the time, the tab's name and its
[workspace](../rex-flow/README.md#the-agents-chat), and how many agents
need you, work or are idle, such as
`◷ 18:04  api · ws-3f9a      1 needs you · 2 working`. Without a tab name it
shows the date. Every box folds; see [Folding](#folding).

The tab's agents and their chat come first:

| Box | What's in it |
| --- | --- |
| **MEMBERS** | Every agent in the tab, in its panes and its Hub floats: a dot in its colour, its chat name (such as `claude-1`), model, role, state, title and context. The role is `∞` for a Hub partner, `⇄` for another Hub run, and `⧉` when a Hub run is docked in a split. `▸` marks the [selected agent](#the-selected-agent). Click a row to pin it. A selected partner has its buttons under its row: **Open** (show and focus it), **Stop**, and **Dock** or **Float**. Hidden while the tab has one agent |
| **CHAT** | The tab's [agents chat](../rex-flow/README.md#the-agents-chat): the latest messages that fit, replies under their thread, and `+N earlier` when there are more. A task or discussion not yet typed into all its recipients' panes says `waiting`. The box shows `delivery paused` when the rex-flow watcher has stopped. A click on a message, or `Enter` on the box, opens the [Agent Dashboard](../rex-flow/README.md#agent-dashboard) on this tab's workspace. Hidden while the chat is empty |

Without [rex-flow](../rex-flow/README.md), there's no chat, MEMBERS shows
agent names, and there's no AGENT CALLS box.

The selected agent's boxes follow:

| Box | What's in it |
| --- | --- |
| **Model · main** | Running or idle, with `code` before it in Claude's Code Mode. The session's title. The branch (`⎇`), read live from git, and `⑂` with the worktree's name when the folder is a linked worktree. Reasoning effort, permission mode and the number of requests. Context used against the model's window, and ⟲ with how often it was compacted. Your 5-hour and 7-day limits, with the time to each reset (↻). Claude's working time |
| **ADVISOR** | The advisor tool's consults on a timeline, Claude's own (♦) and its subagents' and team members' (dim ◇): how long ago the last one was, how long it took, and how many came from subagents. A subagent's consult also shows in its lane's tool calls. Shows only once anyone has consulted it |
| **GATE** | One dotted cell (`⣿`) per permission check. Green: allowed by a rule or the mode. Cyan: allowed by the auto-mode classifier. Blue: allowed by you. Red ✗: denied. Dim: made inside a subagent. Then the totals by family: click `file`, `shell` or `other`, or press `f`, `s` or `o`, to list that family's last 5 checks |
| **PLAN** | The plan that Claude runs with `/rex-flow:exec` or `/planning:exec`, while it runs and for 10 minutes after it ends or stops: its checkbox progress, review phase and tasks (✓ done, ● a subagent works on it, ○ waiting). It comes from the transcript and the plan file, so agents report nothing |
| **AGENTS** | The subagents as lanes on one time axis, newest first: every running one, and the latest past ones up to 5 in all. Hidden while none runs and none is from the last 24 hours. A running one has a pulsing ● and a ticking clock. A team member is done (✓) once it has reported to Claude and nothing came after, or it has been quiet for 5 minutes since. Any other one that hasn't changed for 5 minutes without finishing shows a grey ○. Click a lane for its type, context, steps, last 3 tool calls and the start of its answer |
| **AGENT CALLS** | Tasks that this agent handed to another agent CLI through [Hub](../rex-flow/README.md), newest first (every running one, and the latest past ones up to 5 in all): its number, its mode (→ oneshot, ⇄ interactive, with ⧉ when docked), the agent in its colour, the task and how long it ran. ● running, ✓ done, red ✗ failed or timed out, dim ■ stopped. Click a run for its status and where its pane is, **Open** (show and focus it), **Stop**, **Dock** or **Float** for a running interactive run, **View output** (its answer, in the viewer) and the start of its answer. Partners aren't listed here: they're in MEMBERS. Hidden while none runs and none is from the last 24 hours |
| **PROCESSES** | Claude's background tasks running right now, newest first, as Claude Code's own list shows them: a monitor by its description, a shell by its command. Green for a shell, blue for a monitor, with how long it has run. A task that polls a Hub run with `rex do hub_…` is left out, since AGENT CALLS shows that run. Hidden while none run |
| **OPEN** | Questions and plans waiting for your answer, questions at the end of Claude's last reply, and unfinished tasks |
| **Receipt** | The running turn, or the last one: how long it took, the agents it started, its edits and errors. Then tests and failed commands; click either to list the latest 8. A command counts as a test when it's `pytest`, `npm test`, `go test`, or a script named test or spec |
| **LOG** | What the agent did, for all six agents. Each row has an icon and a colour for its kind; see [The log](#the-log). Times are `HH:MM`, shown once per minute. It fills the space below the other boxes, or a screen of its own when they fill the screen |

- Context and usage limits depend on the agent: Claude Code and agy need their
  optional status line setup; Pi needs its extension for context % (no usage
  limits); Codex reads limits from its rollouts with no setup; OpenCode reads
  context from its cache with no setup (no usage limits); Cursor records
  neither. See
  [Agent setup](#agent-setup).
- A background task stays listed until the transcript says it ended, a
  monitor's timeout passes, or no shell of Claude's that started with it is
  left. Only program names are read from `ps`, never arguments.
- Values that look like secrets are shown as `•••` in GATE, the lanes, the
  receipt, PROCESSES and the log: the value after `TOKEN=`, `--password` or
  `Authorization:`, bearer tokens, and long key-like strings.

### The log

| Icon | Kind |
| --- | --- |
| `›` | Your prompt, in bold |
| `+` `✎` `-` | A file written, edited or deleted. Paths are cut to `folder/file` |
| `$` | A command. It shows the agent's description of it when there is one; click the row to see the command itself |
| `✓` | Tests that passed |
| `◦` | A file read, or a look through files (grep, glob, a read-only command). Two or more in a row fold into `▸ read 4 files` or `▸ explored 5`; click to open them (`▾`) |
| `↗` `◎` | A web page opened, a web search |
| `⬡` | An MCP tool, as `server·tool` |
| `▷` | A workflow |
| `✦` | A subagent starting or finishing |
| `♦` `◇` | An advisor consult: Claude's own, or a subagent's |
| `✗` | An error or a denied check, in red |
| `⟲` | A compaction or an interrupt |
| `•` | Anything else |

Commands that only read, such as `ls`, `cat`, `grep`, `git log`, `sed`
without `-i`, or several of them joined with `&&`, `;` or `|`, count as reads.
A command that writes a file, deletes or runs a script doesn't. Leading
`cd ... &&` and `name=...;` parts are dropped, and your home and the project
folder are shortened. The same event in a row folds into one line with `×N`;
prompts never fold. `sleep`, Rex's own `rex session rename` and Claude's
reads of its own spilled tool output are left out, and so are Code Mode's
`REPL` wrappers, since the calls inside them are logged.

### The selected agent

The boxes under MEMBERS show one agent: the one in the pane you focus. The
sidecar switches as soon as you focus another agent's pane. Focus on
a pane that runs no agent, such as a shell, keeps the last one. Click a row in
MEMBERS to pin that agent, so it stays whatever you focus; `Esc` unpins it.
Changes follows the selected agent's folder too.

Only the selected agent's transcript is read in full. The other members show
what their session says: model, working or idle, title and context. A
transcript read once is kept while its agent is in the tab, so going back to
it is quick. While a transcript over 1 MB is first read, Session shows the
header, MEMBERS and CHAT, and a `Reading Claude's session… 42%` line in
place of the other boxes.

## Task tabs

Two tabs show the day's work: **Tasks** (Google Tasks) and **Reminders** (Apple
Reminders). They work the same way, and each is hidden until you show it:
press `,`, select the tab, press `Space`, then `Esc`. You can show both.

![The Reminders tab with made-up tasks: the Now view with the next task, today's list and a report waiting for confirmation; the All view grouped by rating A, B and C; and the list picker with Work as the default list and Errands hidden](../docs/rex-sidecar-tasks.png)

The fastest setup: ask Claude Code **"set up the sidecar Tasks tab"**. With the
[rex-sidecar-task-list](../plugins/rex-sidecar-task-list/README.md) plugin
installed, Claude checks what's done and walks you through the rest, one step
at a time.

### How tasks are read

| What | How it's kept |
| --- | --- |
| Rating | A, B or C. A tasks come first. Google Tasks keeps it as a title prefix (`A. `); Reminders keeps it in its Priority field |
| Estimate | The end of the title: `(30m)`, `(2h)` or `(1h30)` |
| Planned day | The due date |
| Steps | Subtasks, one level deep. Google Tasks only |

Because of this, your lists stay usable in Google's and Apple's own apps.

A task counts as **recurring** when its title, without rating and estimate,
was completed twice in the last 60 days, or once while a task with that title
is open, or when Reminders says it repeats. It shows in teal with `↻`.

### Views

| View | What's in it |
| --- | --- |
| **Now** | **Next**: the one thing to do next, which is the first task due by today, or else the first A task, or its first open step. **Today**: today's tasks with a progress bar and the time left. **Attention**: one warning at a time |
| **Today** | What's due by today, then the next 7 days |
| **All** | Every open task, grouped by rating |

Click a view's name, or press `V`, to switch.

**Attention** lists, most important first:

- a report from an agent that a task is done, to confirm with `y` or reject
  with `n` (see [Task actions](#task-actions));
- the daily review, once you've pressed a key in the tab or prompted the agent
  today;
- an A task that's 3 days past due, or was moved 3 times;
- a day with more than 6 hours of work, or more than 6 hours of A work. A task
  without an estimate counts as 72 minutes of the day and 2 hours of A work; a
  recurring one counts as 15 minutes;
- in Google Tasks, a task to split into steps: estimated above 2 hours, or 7
  days past due with no estimate.

**The daily review** starts with `v`. It goes through each one-off task that's
past due, one at a time: plan it for today, give a new date, re-rate,
estimate, split (Google Tasks), finish, or drop it. A dropped task is completed
with the note "Dropped in review". Next, if A work is more than a day, it shows
the A tasks to re-rate. Last comes today's list. The header shows your streak
of days in a row with a review.

### Keys

| Key | What it does |
| --- | --- |
| `j` `k` | Select a task |
| `x`, or a click on `○` | Mark it done. On a task done today (`✓`), mark it not done again |
| `a` | Add a task, typed as `A. Title (20m) fri`. The last word can be a date. Without one, the task is due today, or has no date in All |
| `A` `B` `C` | Rate it |
| `t` | Plan it for today |
| `d` | Give it a new date: `today`, `tomorrow`, a weekday, `+3` or `2026-12-01`. Empty clears it |
| `e` | Estimate it: `15m`, `1h`, `1h30`. Empty clears it |
| `E` | Edit it: the line starts as `A. Title (20m)`. Change the rating, title or estimate, or add a date as the last word to move it. The name can't be empty |
| `D` | Delete it, with its steps. The tab asks first: `y` deletes, any other key keeps it |
| `s` | Add steps, one per line; `Esc` finishes. Google Tasks only |
| `l` | Choose the lists shown and the list for new tasks. Reminders only |
| `m` | Move the task to another list. Reminders only |
| `v` | Daily review. In it, `-` drops a task, `]` skips one and `Esc` leaves |
| `V` | Switch view |
| `Enter` | Select the task the Attention item is about |
| `y` `n` | Confirm or reject a report |
| `z` `]` | Hide the Attention item until tomorrow, or show the next one |
| `r` | Fetch the tasks now |
| `L` | Sign in, when the tab asks |
| `?` | List the keys |

The footer shows the keys that suit the selected task. A name too long for
its row is cut with `…`; the selected task shows its whole name, wrapped
under the first line.

### How changes are saved

- A change shows at once, dimmed until the provider has it. Changes are sent
  in the background, in order.
- The tab fetches the tasks every 60 seconds. It reads its state file every 5
  seconds, so a change from a task action shows quickly.
- Each tab keeps its review streak, hidden Attention items, due-date move
  counts and reports in a state file beside `settings.json`:
  `tasks_state.json` for Google Tasks, `reminders_state.json` for Reminders.
  git ignores both.
- The tasks themselves stay with Google or Apple. Google Tasks talks to
  Google's Tasks API. Reminders stays on your Mac, apart from Apple's own sync.

**Upgrading from the single Tasks tab.** Earlier versions had one Tasks tab
with a source picker. It now becomes the tab of the source it used, in the
same place in your tab order, with its streak and reports. There's no `W` key
any more: each tab is its own source.

### Google Tasks

The Tasks tab keeps the rating as a title prefix (`A. Fix the import`)
and has steps.

To set it up yourself, once, in about 10 minutes:

1. Create a project at <https://console.cloud.google.com/projectcreate>. Any
   name works.
2. Open <https://console.cloud.google.com/apis/library/tasks.googleapis.com>,
   check that the new project is selected at the top, and click **Enable**.
3. Open <https://console.cloud.google.com/auth/overview> and click **Get
   started**. App name: anything without the word "Google", such as "Sidecar
   Tasks". Support and contact email: yours. Audience: **External**.
4. Open <https://console.cloud.google.com/auth/audience>. Leave the app in
   **Testing**. Under **Test users**, click **Add users**, add your Google
   address, and click **Save**.
5. Open <https://console.cloud.google.com/auth/clients>, click **Create
   client**, choose **Desktop app**, click **Create**, then **Download JSON**.
6. Store the file in the macOS Keychain, then delete it:

   ```sh
   ~/.config/rex/extensions/rex-sidecar/providers/google-tasks import-client ~/Downloads/client_secret_XXX.json
   rm ~/Downloads/client_secret_XXX.json
   ```

7. In the Tasks tab, press `L` and choose your account. On "Google
   hasn't verified this app", click **Advanced**, then **Continue**, and allow
   access. The tab loads your lists.

If something goes wrong:

| What you see | What to do |
| --- | --- |
| The app name is rejected | Leave "Google" out of the name, for example "G Task Client" |
| **Publish app** fails: "configuration is not complete in Branding" | Leave the app in Testing. It works; you sign in again every 7 days |
| "Error 403: access_denied", or "Sign-in failed: access denied" | Add your account as a test user (step 4), then press `L` again |
| You signed in with the wrong account | Sign out with `security delete-generic-password -s google-tasks-client -a refresh_token`, check that the right account is a test user, press `L` and choose it |
| "Sign-in needed" after a week | Expected while the app is in Testing: press `L` |
| "Google Tasks is not set up" | No client is stored yet: steps 5 and 6 |
| "This file is for a Web application client" | Create a client of type **Desktop app** |
| "HTTP 403 … has not been used in project" | Enable the Tasks API in the client's project (step 2) |

The client and the sign-in are kept in the Keychain under the service
`google-tasks-client`. `providers/google-tasks` also runs from a terminal; its
first lines list its commands.

### Reminders

The Reminders tab needs no setup. macOS asks once for access to Reminders. If
the tab shows "Access to Reminders needed", press `L` to ask again, or allow it
in System Settings → Privacy & Security → Reminders.

**Ratings are priorities.** The tab shows A, B and C, and the `A` `B` `C` keys
set them, but they're saved in the reminder's Priority field: A is High, B is
Medium, C is Low. So Apple's apps show the priority, and titles stay clean.
Typing `A. Title` when adding a task sets High priority. A title that still
starts with `A. ` from before counts as that rating, and the prefix is removed
the next time you rate the task.

**Choosing lists (`l`).** A picker lists all your Reminders lists.

- `Space` shows or hides a list (✓ or ○). At least one list stays shown.
- `d` makes a list the default for new tasks, marked ★, and shows it if it
  was hidden. A hidden default isn't used. Without a default, a new task goes
  to the selected task's list, or the first shown list.
- `Esc` closes the picker.

**Moving a task (`m`).** Pick a list and press `Enter`. EventKit can't change
a saved reminder's list, so the tab copies the reminder into the new list and
deletes the original. The copy gets a new ID, and the tab's reports and
hidden warnings follow it. The title, notes, link, due date, priority, repeats
and alarms are copied. Attachments, tags and subtasks made in Apple's app
can't be read by other programs, so they're lost on a move.

**Not available:** steps, and the "split into steps" warnings. Reminders has no
order other programs can read, so tasks come oldest first.

### Task actions

Three Rex actions let an agent keep your lists in step with its work. Run them
as `rex do tasks_list`. The
[rex-sidecar-task-list](../plugins/rex-sidecar-task-list/README.md) skill
teaches Claude Code to use them. To have any agent use them without being
asked, see [Agents that keep the list without being asked](#agents-that-keep-the-list-without-being-asked).

| Action | What it does |
| --- | --- |
| `tasks_list [provider=...]` | The open tasks of every shown list. Each list has its `provider` (`google` or `apple`), each task its `rating` |
| `tasks_add title=... due=... [list=...] [provider=...] [notes=...] [parent=...]` | Adds a task and returns its ID. The title must start with a rating, unless it's a step under `parent`. `due` is `today`, `tomorrow` or `YYYY-MM-DD` |
| `tasks_report_done id=... [note=...] [provider=...]` | Reports a task done. The report waits in the tab's Attention for `y` or `n`; nothing is completed until then |

- Only the sources of shown tabs are asked. A source you don't use never runs.
- `tasks_add` picks the source from `provider=`, else from the source that has
  `list=`, else the only shown tab, else Tasks.
- In Reminders, the rating becomes the Priority, the task goes to the default
  list unless `list=` says otherwise, and `parent=` is refused: there are no
  steps.

### Agents that keep the list without being asked

By default an agent uses the task actions only when you ask, or when a skill
tells it to. To have it add a task whenever you start a piece of work, and
report the task done when the work is finished, set it up in up to three
steps. Each step is optional, and later steps make the habit more reliable.
The agent still only reports a task done: you confirm it with `y`.

**1. A standing instruction.** Add this to the agent's global instruction
file, so it applies in every folder, inside a repository or not:

```markdown
## Task list

Keep my task list in the Rex sidecar current. Three Rex actions reach it:

- `rex do tasks_list` lists the open tasks as JSON.
- `rex do tasks_add title="A. Fix the CSV import (1h)" due=today` adds a task
  and returns its ID.
- `rex do tasks_report_done id=ID note="One sentence on the result"` reports
  a task done. I confirm it in the sidecar.

When I start a piece of work with you, anything beyond a quick question, run
`tasks_list` and use the open task that describes the work, or add one. A
title starts with a rating (`A. ` for work due today or tomorrow, `B. ` for
longer-term work, `C. ` for low importance) and ends with an estimate such as
`(30m)`. `due` is `today`, `tomorrow` or a date. Add a task for each
follow-up that comes up. When the work is finished and verified, report it
done. If an action fails, say so in one line and continue the work.
```

| Agent | Global instruction file |
| --- | --- |
| Claude Code | `~/.claude/CLAUDE.md`. With the [rex-sidecar-task-list](../plugins/rex-sidecar-task-list/README.md) plugin, the line "Track every piece of work in the sidecar task list with the rex-sidecar-task-list skill" is enough |
| Codex | `~/.codex/AGENTS.md` |
| Antigravity CLI (`agy`) | `~/.gemini/AGENTS.md`. agy also reads `~/.gemini/GEMINI.md`, but Gemini CLI reads that file too. agy adds every rule file it finds, so use one of them |
| Pi | `~/.pi/agent/AGENTS.md` |
| OpenCode | `~/.config/opencode/AGENTS.md` |
| Cursor | The repository's `AGENTS.md`, `CLAUDE.md` or `.cursor/rules/`; `cursor-agent` reads these from the project |

**2. No approval prompts for the actions.** An agent that has to ask before
each `rex do` tends to skip it. In Claude Code, add to `permissions.allow` in
`~/.claude/settings.json`:

```json
"Bash(rex do tasks_list*)", "Bash(rex do tasks_add *)", "Bash(rex do tasks_report_done *)"
```

In agy, add to `permissions.allow` in `~/.gemini/antigravity-cli/settings.json`.
A `command(...)` rule matches the start of a command, word by word, so it
also covers the arguments:

```json
"command(rex do tasks_list)", "command(rex do tasks_add)", "command(rex do tasks_report_done)"
```

Codex, Pi, OpenCode and Cursor have their own approval settings; allow the same
three commands there.

**3. A reminder with every prompt (Claude Code).** An instruction read once at
the start of a session can be lost in a long one. A `UserPromptSubmit` hook
repeats it before each prompt you send. Add to `hooks` in
`~/.claude/settings.json`:

```json
"UserPromptSubmit": [
  {
    "hooks": [
      {
        "type": "command",
        "command": "command -v rex >/dev/null && echo 'Task tracking: if this prompt starts or finishes a piece of work, keep the sidecar task list current: match or add a task when work starts, report it done when the work is finished and verified.' || true",
        "timeout": 5
      }
    ]
  }
]
```

The reminder adds about 40 words to each prompt, and only where the `rex`
command exists.

agy has no event for a submitted prompt. Its `PreInvocation` hook runs
before every model call, several times in one turn, and the text it injects
stays in the conversation. So in agy, rely on the rule file from step 1,
which is active in every conversation. To stop, remove what you added; the tasks themselves stay.

### Providers

A provider is a command in `providers/`, named in `task-providers.lua`, which
also names each one's tab and state file. The contract is at the top of
`tasks-core.lua`:

- `tasks [--completed-since DATE]`, `add`, `update`, `delete` and `login`;
- JSON on standard output;
- exit code 3 when sign-in is needed, and 4 when the provider isn't set up.

The Apple provider also takes `--priority A|B|C|none` on `add` and `update`,
returns each task's `priority`, and has `move LIST TASK NEWLIST`, which prints
the moved copy's ID.

## Folding

Click a box's top line to fold or unfold it. Or highlight it with `n` and `p`
and press `Enter`. A folded box is one line. Folds are saved in
`settings.json`, as `{"folded": {"Gate": true}}`, and every sidecar pane
picks them up within a couple of seconds.

## Keys and mouse

You can click a tab, a scope, `≣`, a file, a box's top line, a member, a chat
message, a GATE family, an agent lane, a Hub run and its buttons, or tests or
failed commands. Keys need the pane focused.

| Key | What it does |
| --- | --- |
| `1` to `9`, `Tab`, `←` `→` | Switch tabs |
| `s` | Next scope on Changes |
| `f` `s` `o` | On Session, list the last file, shell or other permission checks |
| `t` | List or tree on Changes; saved in `settings.json` |
| `j` `k`, `↑` `↓` | Move the selection on Changes, folders included in the tree. Scroll on Session |
| `n` `p` | Highlight the next or previous box on Session |
| `Enter` | On Changes, open the selected file's diff, or fold the selected folder. On Session, fold the highlighted box, or open the Agent Dashboard from CHAT |
| `Esc` | Unpin the [selected agent](#the-selected-agent), so it follows the focus again |
| `Space` `b`, `Page Down` `Page Up` | Scroll a page |
| `g` | Back to the top |
| `,` | Open the [tab settings](#tab-settings), as the `⚙` at the right of the tab bar does |

The task tabs have [keys of their own](#keys). A tab gets each key before
the pane does.

The wheel scrolls. The pane takes clicks and drags for itself, so a plain drag
doesn't select text in it.

## Tab settings

`,`, or a click on the `⚙` at the right of the tab bar, lists every tab. A shown tab has `✓`. Session always shows, but can be
moved like the others.

- `j` `k` select a tab.
- `Space`, or a click, shows or hides it.
- `J` `K`, `Shift+↑` `Shift+↓`, or a click on `↑` `↓`, move it.
- `Esc` or `,` closes the list.

The result is saved in `settings.json` as
`{"tabs": {"order": [...], "hidden": {"Reminders": true}}}`, and every sidecar
pane picks it up within a couple of seconds. Tabs the order doesn't name, such
as a new plugin's, come after it. Tasks and Reminders are hidden until
you show them.

## Tab plugins

Changes, Tasks and Reminders are tab plugins in this folder's
`tabs/`. The two task tabs share their code in `tasks-core.lua`.

Each `*.lua` file in `tabs/`, then in `~/.config/rex/sidecar-tabs/`, adds a
tab, in file name order. The pane reads them when it starts. A file gets the
panel module as its argument (`local sidecar = ...`) and returns a table:

| Field | What it is |
| --- | --- |
| `name` | The tab's title, not one already in use. Required |
| `view(cols)` | Returns `{ lines, actions, pinned, hits, sections, selected, selected_last }`. Required. See below |
| `refresh()` | Runs as a background task when the pane starts, then every `interval` seconds, unless a key was pressed in the last second. A hidden tab doesn't refresh |
| `interval` | Seconds between refreshes, 60 by default |
| `hidden` | True to hide the tab until it's shown in the tab settings |
| `activate()` | Runs when the tab opens. It must not wait for a command |
| `badge()` | The count beside the tab's title, or nil |
| `key(k)` | Gets each key while the tab is open, before the pane: a character, `up`, `down`, `left`, `right`, `pageup`, `pagedown` or `escape`. Returns true when it used the key |
| `act(action)` | Runs for a click on a line or column with an action. Actions of kind `tab` and `fold` belong to the pane |

**The view.**

- `actions[line]` is what a click on that line passes to `act`. An action
  with `ranges = { { from, to, action } }` acts by column.
- `pinned` lines stay above the others, and `hits[n]` holds the clickable
  column ranges of pinned line `n`.
- `sections`, made with `sidecar.section`, are the boxes `n`, `p` and `Enter`
  fold.
- `selected`, a line number, is scrolled into view after a key. When the
  selected item takes several lines, `selected_last` is its last line, and
  the lines from `selected` to `selected_last` are scrolled into view.

**Running commands.** `sidecar.run(argv, limit)` runs a command and returns
`{ ok, code, stdout }`, or nil after `limit` seconds (5 by default).
`sidecar.spawn(name, fn)` runs `fn` as a background task, unless a task named
`name` already runs. Inside a task, `run` waits without stopping the pane.
Anywhere else it stops the pane for up to 5 seconds. So `view`, `key` and
`act` never run commands themselves: they draw what the last refresh found,
and start commands with `spawn`. A task must not call `run` inside `pcall`.

**Drawing.** Use `sidecar.box`, `sidecar.clip`, `sidecar.width`,
`sidecar.wrap` and `sidecar.colours`, which come from the shared
[`ui/`](../ui/init.lua) module. The built-in tabs also use
`sidecar.panel`, the pane's state, and other fields the module lists for them.

**Errors.** A file that doesn't load gets a tab, named after the file, showing
the error. An error in `view` shows on its tab. An error in a task, `key` or
`act` becomes the pane's notice. The other tabs keep working.

## Install

Requires macOS, Rex and at least one supported agent CLI. Follow the
[repository install guide](../README.md#install) to keep this folder,
`agents/` and the bundled viewer scripts together under
`~/.config/rex/extensions/`, then add this to your Rex `init.lua`:

```lua
require("extensions.rex-sidecar")
```

Then run `rex config reload`.

### Agent setup

None of these optional steps are required to open a sidecar pane, but they
unlock extra Session fields or improve session matching:

| Agent | Optional setup for rex-sidecar | What it adds |
| --- | --- | --- |
| **Claude Code** | Set `"diffSidebarOpen": false` in `~/.claude.json`; save status line input (`jq`). [Setup →](../agents/README.md#claude-code) | Hides Claude's built-in diff sidebar; adds context % and 5h/7d usage limits |
| **Codex** | None | Works out of the box (sessions and limits read via macOS `sqlite3` and rollouts). [Details →](../agents/README.md#codex) |
| **Antigravity CLI (`agy`)** | Configure `agy-statusline.sh` (`jq`). [Setup →](../agents/README.md#antigravity-cli-agy) | 5h/7d usage quota bars and permission mode; context % for non-Gemini models and effort for models without an effort suffix |
| **Pi** | Link `pi-rex-status.ts` into Pi's extensions. [Setup →](../agents/README.md#pi) | Exact session matching (including `--session` / `/resume`), context %, thinking level, and working/idle reported to Rex (status spinner, Dashboard state) |
| **OpenCode** | None | Works out of the box with OpenCode 2.x. [Details →](../agents/README.md#opencode) |
| **Cursor** | None | Works out of the box. [Details →](../agents/README.md#cursor) |

See [dependencies by feature](../README.md#dependencies-by-feature)
for optional diff and Markdown tools.

This isn't a native Rex extension format: a config module starts a separate,
event-driven `rex do` watcher. `rex config reload` doesn't restart it: the
new copy quits while the old one runs. To load a changed `watcher.lua`, stop
the running watcher first, or restart Rex Server:

```sh
pkill -f 'rex-sidecar/watcher\.lua'; rex config reload
```

**Tip:** for a notification when an agent needs you, turn on notifications
in Rex's Settings → Program Activity. Rex sends them from the same program
status that MEMBERS and the Agent Dashboard show.

## Palette actions

| Action | What it does |
| --- | --- |
| Toggle Sidecar Pane | Opens the tab's pane when the tab runs a supported agent, or closes it when it's open |
| Sidecar Pane Auto-Show | Asks On or Off: whether a pane opens by itself when a supported agent starts in a tab. On by default. From the CLI: `rex do rex_sidecar_auto_show on=false` |
| Rex View: Install leaf | Installs [leaf](https://leaf.dipxsy.app) with Homebrew, for diffs, Markdown and pictures |
| Tasks: List Open Tasks, Add Task, Report Task Done | The [task actions](#task-actions) |

- Auto-show is saved as `{"auto_show": false}` in `settings.json`. It applies
  from the next agent that starts; open panes stay. No config reload is
  needed.
- To bind keys with `rex.bind`, the action names are `rex_sidecar_toggle`,
  `rex_sidecar_auto_show` and `rex_sidecar_leaf_install`. The Agent
  Dashboard's `rex_sidecar_dashboard` is now in
  [rex-flow](../rex-flow/README.md#agent-dashboard).

## Behavior

- Claude is recognised by its program name, `claude`, Codex by `codex`,
  the Antigravity CLI by `agy`, Pi by `pi`, OpenCode by `opencode` and Cursor by `cursor-agent` or `agent`, in any case, in the foreground or as the parent of the foreground command. A
  pane started as `rex split -- claude` is found by a second look a second
  after its shell starts.
- There's one pane per tab, on the right, full height. It takes 30% of the
  width, and focus stays where it was. Its label is `Sidecar: ` and the tab's
  name, or the repository's folder when the tab has no name.
- Hub agents in floats share their tab's pane: they show in MEMBERS, and
  all but partners in AGENT CALLS, and never open a pane of their own.
- Changes follows the selected agent's folder. After `/cd`, the scopes switch
  to the new folder's repository within a couple of seconds. They cover the
  whole repository, not only the agent's folder.
- A pane you close stays closed until the tab has no agent left and one
  starts again, or you run Toggle Sidecar Pane. A pane the toggle opens closes
  with the tab's last agent, like the ones that open by themselves.
- When the watcher starts, it replaces leftover sidecar panes with new ones,
  including `Changes:` panes from before this extension was renamed.
- rex-resume doesn't save sidecar panes. They come back with the resumed
  agent.
- In a tab you aren't looking at, the pane pauses its animations and most of
  its polling. While a turn runs, the turn box animates at about 60 frames a
  second, patched in place.
- Errors go to `~/.config/rex/state/rex-sidecar.log`. The pane shows its own.

## Where Session gets its data

Session reads the agent's local session files and transcript. Basic parsing
needs no hook or prompt; optional status line data adds the fields described
below. For Claude Code:

- Claude's session file (`~/.claude/sessions/<pid>.json`, or under
  `$CLAUDE_CONFIG_DIR`) names its transcript
  (`projects/<project>/<session>.jsonl`). The transcript is read from where the
  last read stopped.
- Subagents come from the `subagents` folder beside the transcript.
- Context and limits come from the status line's saved input,
  `state/statusline/<session>.json`.
- Claude's live shells come from `ps`, by program name only.

Only events the agent records as data can be shown: a decision made in plain
conversation does not become an approval event. Parsing uses no AI. For
network access by task providers and GitHub lookups, see [Privacy](../README.md#privacy).

For Codex, the session is its thread in `~/.codex/state_<n>.sqlite`, found as
[agents/README.md](../agents/README.md#codex) describes. The transcript is the
thread's rollout. Subagents are the threads it spawned, and usage limits come
from the rollout that changed last.

For agy, the session is the conversation whose lock its process holds open,
found as [agents/README.md](../agents/README.md#antigravity-cli-agy)
describes. The transcript is the conversation's `transcript_full.jsonl`.

For Pi, the session is the file the Pi extension records for the process, or
else the folder's newest one, as [agents/README.md](../agents/README.md#pi)
describes. Subagents are the pi-subagents runs saved beside it.

For OpenCode, the session is the folder's newest in OpenCode's database, as
[agents/README.md](../agents/README.md#opencode) describes. The transcript is
a copy of its messages in `~/.config/rex/state/opencode/`, and subagents are
its child sessions.

For Cursor, the session is the chat named with `--resume`, or the folder's
newest one, as [agents/README.md](../agents/README.md#cursor) describes. The
transcript is a copy of its messages in `~/.config/rex/state/cursor/`, and
subagents are the chats beside it that name it as their parent. A new
Cursor pane has no session until your first prompt.

## Troubleshooting

| Symptom | What to check |
| --- | --- |
| The pane stays closed | Run **Toggle Sidecar Pane** with an agent tab focused. A manually closed pane stays closed until the tab has no agent left; check auto-show for new panes. |
| Last Turn is empty but files changed | Shell edits may not produce file-change events. Use Uncommitted inside a git repository. |
| Session is missing boxes | Empty boxes are hidden. Check the agent-specific limits above and status line setup before treating this as a parsing failure. |
| Task tabs are absent | Press `,` and show Tasks or Reminders. Follow that provider's setup above. |
| New watcher code is not loaded | Stop the watcher with the command under Install, then reload config, or restart Rex Server. |

Inspect watcher errors with `tail -n 50 ~/.config/rex/state/rex-sidecar.log`.
Tab errors also appear in the pane. Settings and task review state live in
this folder; see [uninstall](../README.md#uninstall) to disable the extension
without deleting them.

## Files

- `init.lua` starts the watcher and adds the palette actions.
- `watcher.lua` opens and closes the panes, one per tab.
- `panel.lua` runs in each pane. It reads git, `gh`, `ps` and the transcript in
  background tasks, so keys keep working, and draws the tabs.
- `transcript.lua` reads an agent's transcript with its parser. The Agent
  Dashboard in rex-flow uses it too. The drawing helpers are in
  [`../ui/`](../ui/init.lua).
- `tabs/` holds the Changes, Tasks and Reminders tabs.
  `tasks-core.lua` is the code the two task tabs share.
- `task-providers.lua` names the task providers in `providers/`, their tabs
  and state files, and moves the old Tasks tab's settings.
- `plan.lua` finds the plan of the PLAN box.
- `task-actions.lua` defines the task actions.
- `../agents/` finds a pane's agent, its session and its subagents.
- `parsers/claude.lua`, `parsers/codex.lua`, `parsers/agy.lua`, `parsers/pi.lua`,
  `parsers/opencode.lua` and `parsers/cursor.lua` read each agent's transcript.
- `settings.lua` reads and writes `settings.json` (auto-show, tabs and folds),
  and finds a tab's sidecar pane.
- `diff-view` draws one diff in the floating pane, and `viewer` shows one
  file there, such as a Hub run's answer. `leaf.lua` finds and offers
  [leaf](https://leaf.dipxsy.app).

## Tests

```sh
rex do ~/.config/rex/extensions/rex-sidecar/test.lua
```

The tests mock Rex and use a made-up transcript and made-up tasks. They don't
touch live sessions or run a task provider.
