---
name: rex-sidecar-task-list
description: Keeps the user's task list (shown in the Rex sidecar's Tasks or Reminders tab, from Google Tasks or Apple Reminders) in step with the work done in this session. Use it when the user starts a piece of work with you (fix, build, investigate, write, review), to add the work to the task list or match it to a task already there, and when that work is finished, to report the task done for the user to confirm. Do not use it for quick questions.
---

# Rex sidecar task list

The user reviews their tasks in the Rex sidecar, in the **Tasks** tab (Google
Tasks), the **Reminders** tab (Apple Reminders), or both. Each tab is a
raptorpack plugin with three actions. Run them with Bash:

```sh
raptorpack plugin call tasks list                    # open tasks as JSON, with each list's ID
raptorpack plugin call tasks add title="A. Fix the CSV import (1h)" due=today   # rating and due are required
raptorpack plugin call tasks report_done id=TASK_ID note="Import fixed; tests pass"
```

Use `reminders` instead of `tasks` for Apple Reminders. Each task in `list`
has its `rating`. To see which plugins are on, run `raptorpack plugin list`.

- When `raptorpack` isn't found, use its full path.
- In Codex and agy, the sandbox doesn't let raptorpack reach its daemon. The
  command then says to run it again outside the sandbox: do that.

## When work starts

1. Run `list` for each plugin that is on. If an open task already describes
   the work, use it. Do not add a duplicate.
2. Otherwise add one with `add`:
   - Title: a short imperative naming the outcome, such as "Fix the CSV
     import". Start it with a rating: `A. ` for work due today or tomorrow,
     `B. ` for longer-term work, `C. ` for low importance. The rating is
     required. End it with an estimate in parentheses, such as `(30m)` or
     `(1h30)`.
   - Always pass `due`: `today` when the work is being done now, otherwise
     the date the user wants it finished by, or your best estimate of it.
     The action rejects a task without a rating or a due date.
   - Where it goes: with one plugin on, it goes there. With both, choose the
     one whose list fits the work, and pass `list=<ID>` from `list`. Without
     `list`, the task goes to the first list, and in Reminders to the list
     the user chose as default. In Reminders the rating becomes the
     reminder's Priority (A High, B Medium, C Low).
   - Work estimated above 2h, in Google Tasks: add a task for the whole and
     one step per part of at most 2h, each with `parent=<ID of the task>`.
     Reminders has no steps: add one task and keep its estimate.
3. Keep the task ID and its plugin for the rest of the session. Tell the user
   in one line what was added, for example: "Added to your tasks: A. Fix the
   CSV import (1h)."

## When work ends

When the work is finished and verified, run `report_done` on the task's
plugin, with the task ID and a one-sentence note on the result. Report the
task, not a step: the action refuses a step's ID. This does not
complete the task: the report waits in the Attention section of the task's
tab, where the user presses `y` to mark it done or `n` to keep it open. Tell
the user in one line that the report is waiting there.

Report only work that is finished. If the work stops part way, leave the
task open and say what remains.

## Errors

- "is off, so its actions can't be called", or "not set up": offer to set up
  a task tab with the rex-sidecar-tasks-setup skill.
- "sign-in needed" or "access to Reminders needed": ask the user to press `L`
  in the tab the error names. If that fails, use the rex-sidecar-tasks-setup
  skill.
- After a failed `add`, run `list` before you add the task again: it may be
  there all the same, also when the error doesn't say so.
- Any other error: tell the user in one line and continue the work; the task
  list must not block it.
