# RaptorPack task list

> **In RaptorPack 2.5** only the setup skill works. It turns on a task tab and
> signs you in to Google with `raptorpack tasks import-client` and
> `raptorpack tasks login`. The `raptorpack-task-list` skill stays off, since
> the `raptorpack plugin call` actions it uses are still removed.

Start something with Claude and it lands on your to-do list. Finish it, and
Claude reports it done for you to confirm with one key.

- **No bookkeeping:** new work goes to your Google Tasks or Apple Reminders,
  or is matched to a task that's already there.
- **You stay in charge:** Claude only reports a task done. You press `y` to
  confirm or `n` to keep it open.
- **Guided setup:** ask Claude "set up the sidecar Tasks tab", and it walks you
  through it one step at a time. It never asks you to paste a secret into the
  chat.

Version 1.0.0. It has two Claude Code skills, one for setup and one for
keeping the list. They work with RaptorPack's
[Tasks and Reminders plugins](../../docs/raptorpack/tasks.md), which show as
tabs in the sidecar.

Requires macOS, Rex, Claude Code and RaptorPack. This plugin is packaged for
Claude Code, but other agents can call the same `raptorpack plugin call`
actions. Installing the plugin does not install RaptorPack or turn on its
plugins.

**On this page:** [Setup](#setup) · [Keeping the list](#keeping-the-list) ·
[Install](#install) · [Update](#update) · [Troubleshooting](#troubleshooting) ·
[Uninstall](#uninstall)

## Setup

Ask Claude "set up the sidecar Tasks tab". The `raptorpack-tasks-setup`
skill first checks what's already done:

- RaptorPack, and which of its Tasks and Reminders plugins is on;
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
2. **Work ends.** Claude reports the task done, with a one-line note. The
   report waits in the Attention section of the task's tab. Press `y` to
   mark the task done, or `n` to keep it open. Claude never completes a task
   itself.

Where a new task goes:

- With one plugin on, it goes there.
- With both on, Claude picks the list that fits the work.
- In Reminders, it goes to the list you chose as default with `l` in the tab.
  The rating becomes the reminder's Priority: A is High, B Medium, C Low.
- Work over 2 hours gets steps in Google Tasks. Reminders has no steps, so it
  stays one task with its estimate.

The skill uses three actions of each plugin, `list`, `add` and `report_done`,
through `raptorpack plugin call`. A plugin that is off refuses them, so at
least one must be on. With `v1_actions` in RaptorPack's Rex plugin, the
rex-sidecar 1.x actions `tasks_list`, `tasks_add` and `tasks_report_done`
still work too; see [the task tabs guide](../../docs/raptorpack/tasks.md).

The skill runs when Claude judges that the work calls for it. To have Claude
track every piece of work without being asked, add a standing instruction and
allow `raptorpack plugin call`. You can also add a reminder hook.
[The task tabs guide](../../docs/raptorpack/tasks.md) shows how.

## Install

Through this repository's plugin marketplace:

```sh
claude plugin marketplace add evgeny-golubev/raptorpack
claude plugin install raptorpack-task-list@raptorpack
```

Then restart Claude Code, or run `/reload-plugins` in it, and ask Claude
"set up the sidecar Tasks tab".

### Upgrading from rex-sidecar-task-list

The plugin used to be called `rex-sidecar-task-list`, from the marketplace
`rex-extensions`, and its skills `rex-sidecar-task-list` and
`rex-sidecar-tasks-setup`. `raptorpack setup --only claude-plugin` removes the old marketplace, which
uninstalls its plugins, adds it again as `raptorpack`, and installs the plugins
you had under their new names, with their options.

### From a clone, without the marketplace

Link the two skill folders into Claude Code's skills folder:

```sh
mkdir -p ~/.claude/skills
ln -s ~/.config/rex/extensions/plugins/raptorpack-task-list/skills/raptorpack-task-list ~/.claude/skills/raptorpack-task-list
ln -s ~/.config/rex/extensions/plugins/raptorpack-task-list/skills/raptorpack-tasks-setup ~/.claude/skills/raptorpack-tasks-setup
```

Use your configured skills directory instead if you set `$CLAUDE_CONFIG_DIR`.
Choose the marketplace install or these links so each skill has one copy.

## Update

```sh
claude plugin marketplace update raptorpack
claude plugin update raptorpack-task-list@raptorpack
```

Restart Claude Code or run `/reload-plugins`. For a manual linked install,
pull the clone instead; the links continue to point to its skill folders.
Update RaptorPack separately.

## Troubleshooting

| Symptom | What to check |
| --- | --- |
| `raptorpack` is not found | Install RaptorPack and run `raptorpack setup`. The plugin teaches Claude the actions; RaptorPack runs them. |
| "is off, so its actions can't be called" | Turn the plugin on with `raptorpack setup --only plugin-tasks` or `--only plugin-reminders`. |
| Google sign-in fails or expires | Press `L` in the Tasks tab, or run `raptorpack tasks login`. More in [the task tabs guide](../../docs/raptorpack/tasks.md#google-tasks). |
| Reminders access is denied | Allow access in System Settings, Privacy and Security, Reminders, then press `L` in the Reminders tab. |
| A reported task is still open | Select its Attention report in the matching task tab and press `y` to confirm, or `n` to reject it. Reporting alone does not complete it. |

## Uninstall

```sh
claude plugin uninstall raptorpack-task-list@raptorpack
```

For a manual install, remove only the two links you created under the skills
directory instead. Restart Claude Code or run `/reload-plugins`.
Your tasks remain in Google Tasks or Reminders, and the sidecar tabs still
work without the plugin. `raptorpack uninstall` leaves the plugins' state
files, with the review history and the waiting reports; only `--purge`
deletes them.
