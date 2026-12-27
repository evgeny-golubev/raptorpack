# Tasks and Reminders

Two sidecar tabs show the day's work: **Tasks**, from Google Tasks, and
**Reminders**, from Apple Reminders. Both are part of RaptorPack, and both are off
until you turn them on. They work the same way, and you can use both.

The tasks stay with Google or Apple, so your lists still work in their own apps.

**On this page:** [Turning them on](#turning-them-on) ·
[What the tab shows](#what-the-tab-shows) · [Keys](#keys) ·
[How tasks are read](#how-tasks-are-read) ·
[When the tab updates](#when-the-tab-updates) · [Google Tasks](#google-tasks) ·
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

You can also press `,` in the sidecar and turn them on there. The tabs always come in
the same order: Session, Changes, Tasks, Reminders. Then:

- **Reminders** needs no more setup. macOS asks once for access; see
  [Reminders](#reminders).
- **Google Tasks** needs a Google client of your own, about 10 minutes, once; see
  [Google Tasks](#google-tasks). A client and a sign-in from rex-sidecar 1.x still
  work, so with those you're done.

`raptorpack uninstall` leaves these settings, and `uninstall --purge` deletes them.
Turn a tab off with `,` in the sidecar.

## What the tab shows

- **Today:** a progress bar with how many tasks are done, the time left and how many
  tasks have no estimate. Below it are the tasks done today, then the open ones that
  are due by today, A tasks first.
- **Coming up:** what is due in the next 7 days.

Under a task with steps you see its first open step. A task's mark is `○` while it's
open and `✓` once it's done today. `›` marks the selected one. A date that has passed
is orange. A name too long for its row is cut with `…`, and a narrow sidecar leaves the
estimates out.

Tasks without a date, or due later than that, aren't in the tab.

## Keys

| Key | What it does |
| --- | --- |
| `↑` `↓`, or a click | Select an open task |
| `x` | Mark it done |
| `a` | Add a task, typed as `A. Title (20m) fri`. Without a date it's due today |
| `r` | Fetch the tasks now |
| `L` | Sign in to Google, or ask macOS for access to Reminders |

- The tab can't mark a task as not done again. Do that in Google's or Apple's app.
- The other keys do what they do on Session: `tab` and `shift+tab` switch tabs, `,`
  opens the settings, and `PgUp` `PgDn` and the mouse wheel scroll.

Earlier versions could also rate, move, edit and delete tasks in the tab, and had a
daily review and reports from agents. Since 2.5 it doesn't. Use the app of Google or Apple
for the rest.

## How tasks are read

| What | How it's kept |
| --- | --- |
| Rating | A, B or C. A tasks come first. Google Tasks keeps it as a title prefix (`A. `); Reminders keeps it in its Priority field |
| Estimate | The end of the title: `(30m)`, `(2h)` or `(1h30)` |
| Planned day | The due date |
| Steps | Subtasks, one level deep. Google Tasks only |

When you add a task, the date is the last word: `today`, `tomorrow`, a weekday (at
least 3 letters, always a coming day), `+3` or `2026-12-01`.

A task counts as **recurring** when its title, without rating and estimate, was
completed twice in the last 60 days, or once while a task with that title is
open, or when Reminders says it repeats. It shows in its own colour with `↻`.

## When the tab updates

- While a tab is shown, it fetches the tasks about once a minute, in the background.
  Until then it shows the ones from last time. A hidden tab fetches nothing.
- `x` and `a` wait until Google or Apple has the change, up to 8 seconds. If that
  fails, the tab says why. Look at the tasks before you try again, since the change may
  have been saved all the same.
- Each tab keeps its last view in `~/.local/state/raptorpack/plugins/tasks/` or
  `reminders/`. A state file there is from an earlier version, and the tab only reads
  its hidden lists and default list. `raptorpack uninstall` leaves these files, and
  `uninstall --purge` deletes them.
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

**Ratings are priorities.** The rating is the reminder's Priority: A is High, B is
Medium, C is Low. So Apple's apps show the priority, and titles stay clean. Typing
`A. Title` when adding a task sets High priority. A title that still starts with
`A. ` from before counts as that rating.

**Lists.** The tab shows all your lists, except those that you hid in an earlier
version. A new task goes to the default list that you chose there, or else to the first
list shown.

**Not available:** steps. Reminders has no order other programs can read, so within a
rating tasks come oldest first.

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
| `list` | Prints what the tab shows as JSON: `today_items` with the tasks due by today and those done today, and `coming` with the next 7 days. A task has its `id`, its `list` (the list's ID), `title`, `rating`, `estimate` in minutes and `due_label` |
| `add TEXT` | Adds a task to the default list: the one you chose in an earlier version, or else the first. The text has the rating, the title, the estimate in parentheses and the due date, in this order. The date is `today`, `tomorrow`, a weekday such as `fri`, `+3`, or a date such as `2026-12-01` |
| `done --list ID TASK` | Completes the task at once, so an agent asks you first |
| `login` | Signs in to Google, or asks macOS for access to Reminders |
| `import-client FILE` | Stores a Google client in the Keychain, see [Google Tasks](#google-tasks) |

- A sign-in or setup problem isn't a failed command: it exits 0, with the reason in
  `problem`, such as `sign_in` or `not_set_up`.
- After a failed `add`, run `list` before you add the task again. It may be there all
  the same.
- In Codex and agy, the sandbox can block Google, the Keychain and Reminders. Run the
  command again outside the sandbox then.

The Rex actions `tasks_list`, `tasks_add` and `tasks_report_done` of earlier versions
are gone.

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
