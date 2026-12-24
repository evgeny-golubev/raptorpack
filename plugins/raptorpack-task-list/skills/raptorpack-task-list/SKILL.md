---
name: raptorpack-task-list
description: Keeps the user's task list (shown in the Rex sidecar's Tasks or Reminders tab, from Google Tasks or Apple Reminders) in step with the work done in this session. Use it when the user starts a piece of work with you (fix, build, investigate, write, review), to add the work to the task list or match it to a task already there, and when that work is finished, to mark the task done once the user confirms. Do not use it for quick questions.
---

# Rex sidecar task list

The user reviews their tasks in the Rex sidecar, in the **Tasks** tab (Google
Tasks), the **Reminders** tab (Apple Reminders), or both. `raptorpack tasks`
reads and changes the same tasks. Run it with Bash:

```sh
raptorpack settings get plugins.tasks       # "value":true when the Tasks tab is on
raptorpack settings get plugins.reminders   # the same for the Reminders tab
raptorpack tasks list
raptorpack tasks add "A. Fix the CSV import (1h) today"
raptorpack tasks done --list LIST_ID -- TASK_ID
```

For Apple Reminders, put `--reminders` first, such as
`raptorpack tasks --reminders list`. Use only the tabs that are on.

Each command prints the tab's view as JSON. `today_items` has the tasks due by
today and those done today, and `coming` has the next 7 days. A task has its
`id`, its `list` (the list's ID), `title`, `rating`, `estimate` in minutes and
`due_label`. `"done":true` marks a finished task, and `"step":true` a step of
the task above it. Tasks that are due later or have no date aren't in the view.

- When `raptorpack` isn't found, use its full path.
- In Codex and agy, the sandbox can block Google, the Keychain and Reminders.
  When a command fails there, run it again outside the sandbox.

## When work starts

1. Run `list` for each tab that is on. If an open task already describes the
   work, use it. Do not add a duplicate.
2. Otherwise add one with `add`. Its text is one quoted argument, with these
   parts in this order:
   - A rating: `A. ` for work due today or tomorrow, `B. ` for longer-term
     work, `C. ` for low importance. In Reminders it becomes the reminder's
     Priority (A High, B Medium, C Low).
   - A title: a short imperative naming the outcome, such as "Fix the CSV
     import".
   - An estimate in parentheses, such as `(30m)` or `(1h30)`.
   - The due date as the last word: `today` when the work is being done now,
     otherwise the date the user wants it finished by, or your best estimate
     of it. It can be `today`, `tomorrow`, a weekday such as `fri`, `+3` for
     3 days from now, or a date such as `2026-12-01`.

   With both tabs on, choose the one that fits the work. The task goes to
   that tab's default list.
3. Find the new task by its title in what `add` printed. When it isn't there,
   run `list`. Keep its `id`, its `list` and its tab for the rest of the
   session. Tell the user in one line what was added, for example: "Added to
   your tasks: A. Fix the CSV import (1h)."

## When work ends

`done` completes the task at once, so the user confirms first. When the work
is finished and verified, tell the user the result in one sentence and ask
whether to mark the task done. Run `done` only after they say yes. They can
also mark it done themselves with `x` in the task's tab.

Ask only about work that is finished. If the work stops part way, leave the
task open and say what remains.

## Errors

A sign-in or setup problem isn't a failed command: it exits 0, with the reason
in `problem`. Check that `problem` is empty after each command.

- Both tabs are off, or `"problem":"not_set_up"`: offer to set up a task tab
  with the raptorpack-tasks-setup skill.
- `"problem":"sign_in"`, `"sign_in_expired"` or `"access"`: ask the user to
  press `L` in that tab. If that fails, use the raptorpack-tasks-setup skill.
- After a failed `add`, run `list` before you add the task again: it may be
  there all the same, also when the error doesn't say so.
- Any other error: tell the user in one line and continue the work; the task
  list must not block it.
