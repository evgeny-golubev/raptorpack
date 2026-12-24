# RaptorPack task list

Start something with Claude and it lands on your to-do list. Finish it, and
Claude marks it done once you say yes.

- **No bookkeeping:** new work goes to your Google Tasks or Apple Reminders,
  or is matched to a task that's already there.
- **You stay in charge:** Claude asks before it marks a task done.
- **Guided setup:** ask Claude "set up the sidecar Tasks tab", and it walks you
  through it one step at a time. It never asks you to paste a secret into the
  chat.

Version 1.1.0. It has two Claude Code skills, one for setup and one for
keeping the list. They work with RaptorPack's
[Tasks and Reminders tabs](../../docs/raptorpack/tasks.md) in the sidecar.

Requires macOS, Rex, Claude Code and RaptorPack 2.5 or later. This plugin is packaged
for Claude Code, but other agents can run the same `raptorpack tasks`
commands. Installing the plugin does not install RaptorPack or turn on its
task tabs.

**On this page:** [Setup](#setup) · [Keeping the list](#keeping-the-list) ·
[Install](#install) · [Update](#update) · [Troubleshooting](#troubleshooting) ·
[Uninstall](#uninstall)

## Setup

Ask Claude "set up the sidecar Tasks tab". The `raptorpack-tasks-setup`
skill first checks what's already done:

- RaptorPack, and which of its Tasks and Reminders tabs is on;
- for Google Tasks, the stored client and the sign-in.

Then it walks you through the rest, one step at a time, and waits for you
after each step.

- **Reminders** needs little setup: you turn it on with
  `raptorpack settings set plugins.reminders on` and allow macOS access to
  Reminders once.
- **Google Tasks** takes about 10 minutes, once. You turn it on with
  `raptorpack settings set plugins.tasks on`. The skill gives you the exact
  Google Cloud pages and values. It finds the downloaded client file, stores
  it in the macOS Keychain with `raptorpack tasks import-client <file>`,
  deletes the download, signs you in with `raptorpack tasks login` and checks
  that your lists load. A sign-in from rex-sidecar 1.x still works.

You can turn on both at once.

## Keeping the list

The `raptorpack-task-list` skill keeps your tasks in step with the work you
do with Claude.

1. **Work starts.** Claude looks for an open task that already describes it.
   If there's none, it adds one, with a rating (`A`, `B` or `C`), an estimate
   and a due date.
2. **Work ends.** Claude tells you the result and asks whether to mark the
   task done. It does so only after you say yes. You can also press `x` on
   the task in its tab.

Where a new task goes:

- With one tab on, it goes there. With both on, Claude picks the one that fits
  the work.
- It goes to the tab's default list: the one you chose in an earlier version,
  or else the first list.
- In Reminders, the rating becomes the reminder's Priority: A is High, B
  Medium, C Low.

The skill uses these commands, with `--reminders` for Apple Reminders:

```sh
raptorpack tasks [--reminders] list
raptorpack tasks [--reminders] add "A. Fix the CSV import (1h) today"
raptorpack tasks [--reminders] done --list LIST_ID -- TASK_ID
```

`list` shows what the tab shows: the tasks due by today and in the next 7 days.
So Claude doesn't see a task that is due later or has no date. At least one tab
must be on.

The skill runs when Claude judges that the work calls for it. To have Claude
track every piece of work without being asked, add a standing instruction and
allow `raptorpack tasks list` and `raptorpack tasks add`. You can also add a
reminder hook. [The task tabs guide](../../docs/raptorpack/tasks.md) shows how.

## Install

The plugin comes with RaptorPack. Setup adds RaptorPack's marketplace to Claude
Code and installs the main `raptorpack` plugin; then install this one from it:

```sh
raptorpack setup --only claude-plugin
claude plugin install raptorpack-task-list@raptorpack
```

Then restart Claude Code, or run `/reload-plugins` in it, and ask Claude
"set up the sidecar Tasks tab".

### Upgrading from rex-sidecar-task-list

The plugin used to be called `rex-sidecar-task-list`, from the marketplace
`rex-extensions`, and its skills `rex-sidecar-task-list` and
`rex-sidecar-tasks-setup`. `raptorpack setup --only claude-plugin` removes the
old marketplace, which uninstalls its plugins, adds RaptorPack's own as
`raptorpack`, and installs the plugins you had under their new names, with
their options.

### From a clone, without the marketplace

In a clone of this repository, link the two skill folders into Claude Code's
skills folder:

```sh
mkdir -p ~/.claude/skills
ln -s "$PWD/plugins/raptorpack-task-list/skills/raptorpack-task-list" ~/.claude/skills/raptorpack-task-list
ln -s "$PWD/plugins/raptorpack-task-list/skills/raptorpack-tasks-setup" ~/.claude/skills/raptorpack-tasks-setup
```

Use your configured skills directory instead if you set `$CLAUDE_CONFIG_DIR`.
Choose the marketplace install or these links so each skill has one copy.

## Update

Update RaptorPack first, since the plugin comes with it:

```sh
raptorpack setup --only claude-plugin
claude plugin update raptorpack-task-list@raptorpack
```

Restart Claude Code or run `/reload-plugins`. For a manual linked install,
pull the clone instead; the links continue to point to its skill folders.

## Troubleshooting

| Symptom | What to check |
| --- | --- |
| `raptorpack` is not found | Install RaptorPack and run `raptorpack setup`. The plugin teaches Claude the commands; RaptorPack runs them. |
| Claude says that no task tab is on | Turn one on with `raptorpack settings set plugins.tasks on` or `plugins.reminders on`. |
| Google sign-in fails or expires | Press `L` in the Tasks tab, or run `raptorpack tasks login`. More in [the task tabs guide](../../docs/raptorpack/tasks.md#google-tasks). |
| Reminders access is denied | Allow access in System Settings, Privacy and Security, Reminders, then press `L` in the Reminders tab. |
| A finished task is still open | Tell Claude to mark it done, or select it in its tab and press `x`. Claude doesn't complete a task before you say yes. |

## Uninstall

```sh
claude plugin uninstall raptorpack-task-list@raptorpack
```

For a manual install, remove only the two links you created under the skills
directory instead. Restart Claude Code or run `/reload-plugins`.
Your tasks remain in Google Tasks or Reminders, and the sidecar tabs still
work without the plugin. `raptorpack uninstall` leaves the tabs' state files;
only `--purge` deletes them.
