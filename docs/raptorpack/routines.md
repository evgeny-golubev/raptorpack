# Routines

A routine is a saved task for an agent, such as "every weekday at 9, look for
outdated dependencies". It has a prompt, a project folder, an agent and, if you
want, a schedule. RaptorPack starts the agent for you and keeps the answers.

**On this page:** [Your first routine](#your-first-routine) ·
[Schedules](#schedules) · [Missed starts](#missed-starts) ·
[Oneshot or interactive](#oneshot-or-interactive) ·
[Where it runs](#where-it-runs) · [Results](#results) · [Keys](#keys) ·
[Command line](#command-line) · [Agents and routines](#agents-and-routines) ·
[Permissions](#permissions) · [Limits](#limits)

![The Dashboard's Routines page with made-up data. Left: four routines by folder. Right: the prompt, folder, agent, schedule and next start of "Dependency check", its result, and its last four runs: two with their results, one failed and one that ended without a result](../routines.png)

## Your first routine

Run **RaptorPack: Add Routine…** from the palette, or press `+` in the sidecar or
the [Dashboard](../../README.md#agent-dashboard). A float then takes you through the
steps. For a check of your dependencies, answer:

| Step | Answer |
| --- | --- |
| Name | `Dependency check` |
| Folder | Pick the project's folder, or type its path |
| Prompt | `Look for outdated dependencies with known security problems. Change nothing. List each one with the fixed version. If there are none, say so.` |
| Agent | `codex` |
| Mode | Oneshot |
| Schedule | Weekdays |
| Time | `09:00` |

`Enter` goes to the next step, and `Shift+Tab` goes back. You can also click a step to
change it. In the prompt, `Shift+Enter` starts a new line. With **Add routine** at the
end the routine is saved, and it's on.

You can click elsewhere or switch tabs meanwhile: the float stays, with your answers.
`Esc` closes it, and asks first if that would drop them.

To change a routine later, select it in a panel and press `e`, or run
**RaptorPack: Edit Routine…**. It's the same float with your answers filled in, and also
has the model, session, tab and time limit. `Ctrl+S` saves from any step.

To try it now, run **RaptorPack: Run Routine…** and pick it. The answer comes to the
[CHAT](../../README.md#the-sidecar) of the tab where it ran, and to the Dashboard's
Routines page.

The agent sees nothing of your other conversations. So write a prompt that stands on
its own: what to look at, what it may change, and what to report.

## Schedules

You can start a routine by hand, every day, on weekdays, once a week or once at a
date. For anything else, give a cron line with five fields: minute, hour, day, month
and weekday.

| Schedule | Starts |
| --- | --- |
| `0 9 * * 1-5` | Weekdays at 09:00 |
| `30 6 * * 1` | Mondays at 06:30 |
| `0 */2 * * *` | Every two hours |
| `2027-01-15 09:00` | Once, on 15 January 2027. Then the routine switches itself off |

- Times are those of your Mac's clock. When the clocks change, a time that is left out
  starts as much later, and one that comes twice starts once.
- A routine starts only while your Mac is awake and Rex Server runs. RaptorPack
  doesn't wake your Mac.
- When the last run still goes on at the next start, that start is skipped.
- A routine that is off still starts by hand.

## Missed starts

A start that is 5 minutes late or more is missed, for example after your Mac slept.
RaptorPack doesn't run it by itself. Once Rex is open, a float lists what was missed. It
doesn't take the keyboard, so click it first:

| Key | Does |
| --- | --- |
| `Enter`, `x` | Runs or skips the selected routine |
| `R`, `S` | Runs or skips all of them |
| `Esc` | Closes the float, and runs nothing |

- However many starts a routine missed, it runs once.
- After `Esc`, RaptorPack asks again when another start is
  missed, after its daemon restarts, or when you run **RaptorPack: Missed Routines** from
  the palette.
- In the panels a missed routine says `! missed`. `r` runs it, and `x` skips it.

## Oneshot or interactive

- **Oneshot** does the task and ends. It has 10 minutes, unless you set another
  limit. This is right for most routines.
- **Interactive** asks an agent that stays open, so you can go on with it. The run ends
  when the agent answers.

For interactive, choose which agent it asks:

- **An existing agent** of that kind in the tab, an idle one first. If there is
  none, a new one starts.
- **A new agent each time.** Each start leaves one more agent open, until you close
  it.

## Where it runs

A routine runs in the session of Rex where you added it. There it takes the first of
these:

1. The tab with the name you set as the routine's tab, or else with the folder's name.
2. A tab with an agent in that folder.
3. A new tab in the background. If the session is gone, it's created again.

The agent works in the routine's folder. A oneshot and a new agent run in a minimized
float, as in the [Hub](../../README.md#hub). Your active tab and the focus stay where
they are. To choose another session or tab, use **RaptorPack: Edit Routine…**.

## Results

- **In the panels,** a routine shows its last result: `✓`, `✕ failed`, `running`,
  `needs you`, `skipped` or `! missed`. While it runs, it also shows the agent's stage.
- **In CHAT,** a oneshot leaves the first lines of its answer, up to 10. They wake no
  agent. An interactive agent answers there as it does any question.
- **On the Dashboard's Routines page** are the last 10 runs of each routine. `Enter`
  opens the whole answer, or the reason why it failed. While a run goes on, `Enter`
  goes to its agent.

**What the agent says of its work.** RaptorPack asks it to end with a line such as `RESULT good:
No outdated dependencies`. The mark of a done run then follows that line: `✓` for good,
`✗` for bad and `■` for neutral. `ended without a result` means that the line is missing, so
read the answer. The result is the agent's own claim, and RaptorPack doesn't check it.
`raptorpack routine show` prints it too. A prompt that starts with `/` gets no such request.

Older runs are deleted. The answers stay after the Hub has deleted its own files, and
go when you delete the routine.

The sidecar shows the routines of the tab's repository and its worktrees, at most 20,
and how many more there are. The Dashboard shows all of them.

## Keys

In the ROUTINES box of the sidecar and the Dashboard, and on the Routines page:

| Key | What it does |
| --- | --- |
| `↑` `↓` | Select a routine. On the Dashboard, `]` goes to the ROUTINES box first |
| `Space` | Switch it on or off |
| `r` | Run it now |
| `Enter` | Go to the agent that runs, or open the newest run. If that one was skipped, pick an earlier one on the Routines page |
| `x` | Delete it, after a question. If it missed starts, `x` skips those instead |
| `+` | Add a routine. `+ add` in the box's title does the same |
| `e` | Edit it |
| `]` `[` | Go to its runs and back, on the Routines page only. There `↑` `↓` select a run, and `Enter` opens it |

With the mouse, a click selects a routine or a run, and a second click opens it.

## Command line

```sh
raptorpack routine add "Dependency check" --agent codex --folder ~/src/shop \
  --schedule "0 9 * * 1-5" --on -- "Look for outdated dependencies. Change nothing."
raptorpack routine list
raptorpack routine show "Dependency check"            # its settings and last runs
raptorpack routine show "Dependency check" --run 12   # one run with its whole answer
raptorpack routine run "Dependency check"
raptorpack routine open "Dependency check"            # go to its agent, or open the answer in a float
raptorpack routine edit "Dependency check" --schedule "0 8 * * *"
raptorpack routine off "Dependency check"
raptorpack routine on "Dependency check"
raptorpack routine skip "Dependency check"            # forget its missed starts
raptorpack routine delete "Dependency check"
```

Without `--on`, a new routine is off. Without `--folder` it gets the folder you are in.
A long prompt can come from a file: `- < prompt.md` in place of the text.
`raptorpack routine add --help` lists all options, such as `--mode`, `--model` and
`--limit`.

## Agents and routines

You can ask an agent for a routine: "every Friday at 4, draft the release notes". The
raptorpack-hub skill teaches it how.

- What an agent adds is off. It shows as `new, from claude-1`.
- Before its first start, `Space`, `r` and **RaptorPack: Run Routine…** show you its
  prompt, folder, agent and schedule, and the session, tab, model and limit when they
  are set. It starts, or is switched on, only if you agree.
  In a terminal, `raptorpack routine on` and `run` print the same facts but don't ask,
  so read it with `raptorpack routine show` first.
- The float masks secrets and cuts a long prompt, and says so when it does. The agent
  gets the real text, which `raptorpack routine show` prints in full, with a code such
  as `\x1b` for each character you can't see.
- Agents may list, show and add routines, and switch them off. RaptorPack refuses
  the rest.

**This is a guard against mistakes, not a security barrier.** Any program in Rex can
type into any pane, so it could also run these commands there as you. And a plain
`codex` runs its commands outside its pane, so RaptorPack doesn't always recognise it.

## Permissions

The agent runs with its own permissions, the same as when you start it yourself in that
folder. RaptorPack adds none. It answers no question for you unless you turned
[Autopilot](../../README.md#autopilot) on, and never a permission prompt or a plan.

- A oneshot has nobody to ask. Usually it goes without what its settings don't allow.
  So try a new routine once by hand.
- **With `autopilot.all` on,** an interactive `claude` doesn't wait with its questions. It gets
  the option that it recommends, also a merge, a push or a delete.
- An interactive agent waits for you, and the routine shows `needs you`. A new
  `claude` or `grok` in a new folder first asks whether you trust the folder.
- A `grok` oneshot in a folder that you haven't trusted runs without that project's own
  hooks and servers. Routines that were saved for `cursor` now start `grok`.

You aren't there when a routine starts. Give it only what it needs, and say in the prompt
what it must not change.

## Limits

- A routine starts by time or by hand, not after an event such as a commit.
- It works in the folder as it is, and makes no worktree of its own.
- A run fails when you close its pane, or when Rex Server restarts while its oneshot
  or new agent works. It isn't started again by itself.
- An interactive agent has 24 hours to answer. Until then, further starts are skipped.
- Of an answer longer than 32,000 bytes, a oneshot keeps the end.
