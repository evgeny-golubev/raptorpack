# Tasks and Reminders

> [!NOTE]
> **In RaptorPack 2.5** the Tasks and Reminders tabs are smaller. They show
> only the Today view: the Today box with its progress line, then Coming up.
> `↑` `↓` select a task, `x` marks it done, `a` adds one, `r` fetches now and
> `L` signs in. There are no badges. Turn a tab on with `,` in the sidecar, or
> with `raptorpack settings set plugins.tasks on` (`plugins.reminders` for
> Reminders). `raptorpack tasks [--reminders] list|add|done|login|import-client`
> reads and changes the tasks as JSON, see
> [Tasks from the command line](#tasks-from-the-command-line). It replaces 2.0's
> task actions, and agents' reports are gone. That part, [Turning them
> on](#turning-them-on), [Google Tasks](#google-tasks) and the part about agents are
> for 2.5; the rest of this page describes 2.0.

Two sidecar tabs show the day's work: **Tasks**, from Google Tasks, and
**Reminders**, from Apple Reminders. Both are plugins in the RaptorPack binary,
and both are off until you turn them on. They work the same way, and you can use
both.

The tasks stay with Google or Apple, so your lists still work in their own apps.

**On this page:** [Turning them on](#turning-them-on) ·
[How tasks are read](#how-tasks-are-read) · [Views](#views) · [Keys](#keys) ·
[How changes are saved](#how-changes-are-saved) · [Google Tasks](#google-tasks) ·
[Reminders](#reminders) ·
[Tasks from the command line](#tasks-from-the-command-line) ·
[Agents that keep the list without being asked](#agents-that-keep-the-list-without-being-asked)

## Turning them on

The fastest way: ask Claude Code **"set up the sidecar Tasks tab"**. With the
[raptorpack-task-list](../../plugins/raptorpack-task-list/README.md) plugin
installed, Claude checks what's done and walks you through the rest, one step at
a time.

To do it yourself, install RaptorPack with
`brew install evgeny-golubev/tap/raptorpack`, as the
[README](../../README.md#install) says, and run `raptorpack setup` once. Then turn
on the tab you want:

```sh
raptorpack settings set plugins.tasks on       # Google Tasks
raptorpack settings set plugins.reminders on   # Apple Reminders
```

You can also press `,` in the sidecar and turn them on there. The tab comes after
the other tabs. Then:

- **Reminders** needs no more setup. macOS asks once for access; see
  [Reminders](#reminders).
- **Google Tasks** needs a Google client of your own, about 10 minutes, once; see
  [Google Tasks](#google-tasks). A client and a sign-in from rex-sidecar 1.x still
  work, so with those you're done.

`raptorpack uninstall` leaves these settings, and `uninstall --purge` deletes them.
Turn a tab off with `,` in the sidecar.

## How tasks are read

| What | How it's kept |
| --- | --- |
| Rating | A, B or C. A tasks come first. Google Tasks keeps it as a title prefix (`A. `); Reminders keeps it in its Priority field |
| Estimate | The end of the title: `(30m)`, `(2h)` or `(1h30)` |
| Planned day | The due date |
| Steps | Subtasks, one level deep. Google Tasks only |

A task counts as **recurring** when its title, without rating and estimate, was
completed twice in the last 60 days, or once while a task with that title is
open, or when Reminders says it repeats. It shows in the accent colour with `↻`.

A task's mark is `○` while it's open and `✓` once it's done today. A name too long
for its row is cut with `…`. The selected task shows its whole name, wrapped.

## Views

| View | What's in it |
| --- | --- |
| **Now** | **Next**: the one thing to do next. That's the first task due by today, or else the first A task, or its first open step. **Today**: today's tasks with a progress bar and the time left. **Attention**: one warning at a time |
| **Today** | What's due by today, then the next 7 days |
| **All** | Every open task, grouped by rating |

Click a view's name in the header, or press `V`, to switch. The header also shows
the day and your review streak.

**Attention** lists, most important first:

- a report from an agent that a task is done, to confirm with `y` or reject with
  `n` (2.0 only);
- the daily review, once you've pressed a key in the tab or sent the tab's agent a
  prompt today;
- an A task that's 3 days past due, or was moved 3 times;
- a day with more than 6 hours of work, or more than 6 hours of A work. A task
  without an estimate counts as 72 minutes of the day and 2 hours of A work; a
  recurring one counts as 15 minutes;
- in Google Tasks, a task to split into steps: estimated above 2 hours, or 7 days
  past due with no estimate.

**The daily review** starts with `v`. It goes through each one-off task that's past
due, one at a time. For each one, plan it for today, give it a new date, rate it,
estimate it, split it into steps (Google Tasks), mark it done, or drop it with `-`.
The tab asks first: `y` drops it, any other key keeps it. A dropped task is
completed with the note "Dropped in review". `]` skips a task.

Next, if A work is more than a day, the review shows the A tasks to rate B or C.
Last comes today's list. `Enter` goes on, and on today's list finishes the review.
`Esc` leaves it, and so does a click on a view's name. Only a finished review
counts for the streak, which is the number of days in a row with a review.

## Keys

| Key | What it does |
| --- | --- |
| `j` `k` | Select a task. A click on a task selects it too, in All when the view doesn't list it, such as Next's A task without a date |
| `x`, or a click on `○` | Mark it done, with its open steps. On a task done today (`✓`), mark it not done again |
| `a` | Add a task, typed as `A. Title (20m) fri`. The last word can be a date. Without one, the task is due today, or has no date in All |
| `A` `B` `C` | Rate it |
| `t` | Plan it for today |
| `d` | Give it a new date: `today`, `tomorrow`, a weekday (at least 3 letters, always a coming day), `+3` or `2026-12-01`. Empty clears it |
| `e` | Estimate it: `15m`, `1h`, `1h30`, `1.5h`, or a number of minutes. Empty clears it |
| `E` | Edit it: the line starts as `A. Title (20m)`. Change the rating, title or estimate, or add a date as the last word to move it. The name can't be empty |
| `D` | Delete it, with its steps. The tab asks first: `y` deletes, any other key keeps it |
| `s` | Add steps, one per line, each typed like a task; `Esc` finishes. On a step, it adds steps to its task. Google Tasks only |
| `m` | Move the task to another list. Reminders only |
| `l` | Choose the lists shown and the list for new tasks. Reminders only |
| `v` | Start the daily review |
| `V` | Switch view |
| `Enter` | Select the task the Attention item is about. When Now doesn't list it, the tab switches to All |
| `y` `n` | Confirm or reject the report that Attention shows |
| `z` | Hide the Attention item until tomorrow |
| `]` | Show the next Attention item |
| `r` | Fetch the tasks now |
| `L` | Sign in, or ask macOS for access to Reminders, when the tab asks |
| `?` | List the keys that work right now. `?` or `Esc` closes the list |

- `Enter`, `y`, `n`, `z` and `]` act on Attention only in the Now view.
- When you type something the tab can't read, such as a wrong date, it asks again
  with the reason and what you typed. `Esc` cancels.
- The footer shows the selected task's name and the keys that suit it.
- Other keys do what they do on Session, such as scrolling, and `,` opens the
  settings.

## How changes are saved

- A change shows at once, dimmed until Google or Apple has it. Changes are sent in
  the background, in order. A change that fails is undone in the tab, which says
  why under its header.
- When the sidecar closes, the changes not yet sent get about 1.5 seconds to go
  out. Any that fail, or are still unsent after that, are lost, and only the
  daemon's log says so. After a quick change and a close, look at the tasks before
  you trust it.
- While a tab is shown, it fetches the tasks every 60 seconds. It reads its state
  file every 5 seconds, also while hidden, so its badge shows an agent's report. A
  change from an agent, or from a tab in another sidecar, makes a shown tab fetch
  at once. A hidden tab that was shown before fetches once for a report of a task
  that it hasn't fetched yet, such as one the agent just added. When that fetch
  fails, it tries again every 60 seconds until one works.
- Each tab keeps its review streak, hidden Attention items, due-date move counts,
  waiting reports, and for Reminders the lists shown and the default list, in a
  state file in the plugin's data folder:
  `~/.local/state/raptorpack/plugins/tasks/tasks_state.json` for Google Tasks and
  `~/.local/state/raptorpack/plugins/reminders/reminders_state.json` for
  Reminders. All sidecars and the agents' actions share it.
- `raptorpack uninstall` leaves these files. Only `uninstall --purge` deletes them.
- Google Tasks talks to Google's Tasks API. Reminders stays on your Mac, apart from
  Apple's own sync.

## Google Tasks

The Tasks tab keeps the rating as a title prefix (`A. Fix the import`) and has
steps.

To set it up yourself, once, in about 10 minutes:

1. Create a project at <https://console.cloud.google.com/projectcreate>. Any name
   works.
2. Open <https://console.cloud.google.com/apis/library/tasks.googleapis.com>, check
   that the new project is selected at the top, and click **Enable**.
3. Open <https://console.cloud.google.com/auth/overview> and click **Get
   started**. App name: anything without the word "Google", such as "Sidecar
   Tasks". Support and contact email: yours. Audience: **External**.
4. Open <https://console.cloud.google.com/auth/audience>. Leave the app in
   **Testing**. Under **Test users**, click **Add users**, add your Google address,
   and click **Save**.
5. Open <https://console.cloud.google.com/auth/clients>, click **Create client**,
   choose **Desktop app**, click **Create**, then **Download JSON**.
6. Store the file in the macOS Keychain, then delete it:

   ```sh
   raptorpack tasks import-client ~/Downloads/client_secret_XXX.json
   rm ~/Downloads/client_secret_XXX.json
   ```

7. Sign in: press `L` in the Tasks tab, or run `raptorpack tasks login` in a
   terminal. Your browser opens. Choose your account. On "Google hasn't verified this
   app", click **Advanced**, then **Continue**, and allow access. The browser
   then says "This window can be closed", and the tab loads your lists.

The sign-in waits up to 5 minutes for the browser. Only your own Mac can answer
it, on `127.0.0.1`.

If something goes wrong:

| What you see | What to do |
| --- | --- |
| The app name is rejected | Leave "Google" out of the name, for example "G Task Client" |
| **Publish app** fails: "configuration is not complete in Branding" | Leave the app in Testing. It works; you sign in again every 7 days |
| "Error 403: access_denied" in the browser, or "Sign-in failed: access denied" | Add your account as a test user (step 4), then press `L` again |
| "no answer from the browser within 5 minutes" | Google likely refused the account: check step 4, then sign in again |
| You signed in with the wrong account | Sign out with `security delete-generic-password -s google-tasks-client -a refresh_token`, check that the right account is a test user, press `L` and choose it |
| "Sign-in needed" after a week, with "Google ended the last sign-in" | Expected while the app is in Testing: press `L` |
| "Google Tasks is not set up" | No client is stored yet: steps 5 and 6. `r` checks again |
| "this file is for a Web application client" | Create a client of type **Desktop app** |
| "this file is not an OAuth client's JSON file" | Download the client's JSON again from step 5 |
| "google tasks answered HTTP 403" and "has not been used in project" | Enable the Tasks API in the client's project (step 2) |

The client and the sign-in are kept in the Keychain under the service
`google-tasks-client`, as in rex-sidecar 1.x.

## Reminders

The Reminders tab needs no setup. macOS asks once for access to your reminders:
allow it. Which program name macOS shows in that question is still to be
confirmed. If the tab shows "Access to Reminders needed", press `L` to ask
again, or allow it in System Settings → Privacy & Security → Reminders.

**Ratings are priorities.** The tab shows A, B and C, and the `A` `B` `C` keys set
them, but they're saved in the reminder's Priority field: A is High, B is Medium,
C is Low. So Apple's apps show the priority, and titles stay clean. Typing
`A. Title` when adding a task sets High priority. A title that still starts with
`A. ` from before counts as that rating, and the prefix goes the next time you
change the task's rating, title or estimate.

**Choosing lists (`l`).** A picker lists all your Reminders lists. `j` and `k`
select one.

- `Space`, or a click, shows or hides a list (✓ or ○). At least one list stays
  shown.
- `d` makes a list the default for new tasks, marked ★, and shows it if it was
  hidden. Without a default, a new task goes to the selected task's list, or the
  first shown list.
- `Esc`, `Enter` or `l` closes the picker.

**Moving a task (`m`).** Pick a list and press `Enter`, or click it. `Esc` cancels.
EventKit can't change a saved reminder's list, so the tab copies the reminder into
the new list and deletes the original. The copy gets a new ID, and the tab's
reports and records follow it. The title, notes, link, due date, priority, repeats
and alarms are copied. Attachments, tags and subtasks made in Apple's app can't be
read by other programs, so they're lost on a move.

**Not available:** steps, and the "split into steps" warnings. Reminders has no
order other programs can read, so tasks come oldest first.

## Tasks from the command line

Agents and scripts reach your lists with `raptorpack tasks`:

```sh
raptorpack tasks list
raptorpack tasks add "A. Fix the CSV import (1h) today"
raptorpack tasks done --list LIST_ID -- TASK_ID
```

For Apple Reminders put `--reminders` first, as in `raptorpack tasks --reminders
list`. The [raptorpack-task-list](../../plugins/raptorpack-task-list/README.md) skill
teaches Claude Code to use them.

| Command | What it does |
| --- | --- |
| `list` | Prints the Today view as JSON: `today_items` with the tasks due by today and those done today, and `coming` with the next 7 days. A task has its `id`, its `list` (the list's ID), `title`, `rating`, `estimate` in minutes and `due_label` |
| `add TEXT` | Adds a task to the default list. The text has the rating, the title, the estimate in parentheses and the due date, in this order. The date is `today`, `tomorrow`, a weekday such as `fri`, `+3`, or a date such as `2026-12-01` |
| `done --list ID TASK` | Completes the task at once. There is no report to confirm, so an agent asks you first |

- A sign-in or setup problem isn't a failed command: it exits 0, with the reason in
  `problem`, such as `sign_in` or `not_set_up`.
- After a failed `add`, run `list` before you add the task again. It may be there all
  the same.
- In Codex and agy, the sandbox can block Google, the Keychain and Reminders. Run the
  command again outside the sandbox then.

The Rex actions `tasks_list`, `tasks_add` and `tasks_report_done` of 1.x and 2.0 are
gone.

## Agents that keep the list without being asked

By default an agent uses `raptorpack tasks` only when you ask, or when a skill tells
it to. To have it add a task whenever you start a piece of work, and ask to mark it
done when the work is finished, set it up in up to three steps. Each step is optional,
and later steps make the habit more reliable.

**1. A standing instruction.** Add this to the agent's global instruction file, so
it applies in every folder:

```markdown
## Task list

Keep my task list in the Rex sidecar current with `raptorpack tasks`. For Apple
Reminders, write `raptorpack tasks --reminders` instead:

- `raptorpack tasks list` prints today's tasks and the next 7 days as JSON.
- `raptorpack tasks add "A. Fix the CSV import (1h) today"` adds a task.
- `raptorpack tasks done --list LIST_ID -- TASK_ID` completes one. `list` has both IDs.

When I start a piece of work with you, anything beyond a quick question, run
`list` and use the open task that describes the work, or add one. A title
starts with a rating (`A. ` for work due today or tomorrow, `B. ` for
longer-term work, `C. ` for low importance), then comes an estimate such as
`(30m)`, and last the due date: `today`, `tomorrow` or a date. Add a task for each
follow-up that comes up. When the work is finished and verified, ask me whether to
mark the task done, and run `done` only after I say yes. If a command fails, say so
in one line and continue the work.
```

| Agent | Global instruction file |
| --- | --- |
| Claude Code | `~/.claude/CLAUDE.md`. With the [raptorpack-task-list](../../plugins/raptorpack-task-list/README.md) plugin, the line "Track every piece of work in the sidecar task list with the raptorpack-task-list skill" is enough |
| Codex | `~/.codex/AGENTS.md` |
| Antigravity CLI (`agy`) | `~/.gemini/AGENTS.md`. agy also reads `~/.gemini/GEMINI.md`, but Gemini CLI reads that file too. agy adds every rule file it finds, so use one of them |
| Pi | `~/.pi/agent/AGENTS.md` |
| OpenCode | `~/.config/opencode/AGENTS.md` |
| Cursor | The repository's `AGENTS.md`, `CLAUDE.md` or `.cursor/rules/`; `cursor-agent` reads these from the project |

**2. No approval prompts for `list` and `add`.** An agent that has to ask before each
call tends to skip it. `done` isn't here, so you still approve that one. In Claude Code, add to `permissions.allow` in
`~/.claude/settings.json`:

```json
"Bash(raptorpack tasks list)", "Bash(raptorpack tasks add *)",
"Bash(raptorpack tasks --reminders list)", "Bash(raptorpack tasks --reminders add *)"
```

In agy, add to `permissions.allow` in `~/.gemini/antigravity-cli/settings.json`. A
`command(...)` rule matches the start of a command, word by word, so it also covers
the arguments:

```json
"command(raptorpack tasks list)", "command(raptorpack tasks add)",
"command(raptorpack tasks --reminders list)", "command(raptorpack tasks --reminders add)"
```

Codex, Pi, OpenCode and Cursor have their own approval settings; allow the same
commands there.

**3. A reminder with every prompt (Claude Code).** An instruction read once at the
start of a session can be lost in a long one. A `UserPromptSubmit` hook repeats it
before each prompt you send. Add to `hooks` in `~/.claude/settings.json`:

```json
"UserPromptSubmit": [
  {
    "hooks": [
      {
        "type": "command",
        "command": "command -v raptorpack >/dev/null && echo 'Task tracking: if this prompt starts or finishes a piece of work, keep the sidecar task list current: match or add a task when work starts, and ask the user whether to mark it done when the work is finished and verified.' || true",
        "timeout": 5
      }
    ]
  }
]
```

The reminder adds about 40 words to each prompt, and only where the `raptorpack`
command exists.

agy has no event for a submitted prompt. Its `PreInvocation` hook runs before every
model call, several times in one turn, and the text it injects stays in the
conversation. So in agy, rely on the rule file from step 1. To stop, remove what
you added; the tasks themselves stay.
