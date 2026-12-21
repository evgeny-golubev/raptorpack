---
name: exec
description: Runs a plan from docs/plans/ in waves of parallel task-worker agents, commits each task separately, reviews the result with Claude and the configured external agent, and moves the plan to completed/. Use when the user says "exec", "exec plan", "execute the plan", "run the plan", "implement the plan", or after /raptorpack:plan chooses "Execute now".
argument-hint: "[plan file]"
allowed-tools: Read, Write, Edit, Glob, Grep, Bash, Agent, AskUserQuestion, EnterWorktree
---

# Exec

Run a plan's tasks with subagents. This session is the orchestrator: it picks tasks, starts workers, ticks checkboxes and commits. It never reads code to debug, never fixes code and never implements anything itself; all code work happens in workers.

The plan's checkboxes are the only state. A stopped run is resumed by running `/raptorpack:exec` again: it picks up from the first unchecked task.

## 1. Start

1. **Plan.** Use `$ARGUMENTS` if it names a file. Else list `docs/plans/*.md` (not `completed/`): one file → use it; several or none → ask with AskUserQuestion.
2. **Clean tree.** If `git status --porcelain` shows changes, show them and ask: continue (those changes are left alone and never committed by this run) or stop.
3. **Branch.** `<name>` is the plan's file name without `.md` and the date prefix (`20260329-auth-fix.md` → `auth-fix`). Find the default branch (`git symbolic-ref --short refs/remotes/origin/HEAD`, minus `origin/`; else `main` or `master`, whichever exists).
   - On the default branch: if the user asked for a worktree, call EnterWorktree with `<name>`, then `git branch -m <name>` inside it; else `git checkout <name>` when that branch exists (a resumed run), or `git checkout -b <name>`.
   - On another branch: stay there.
   - **Review base.** `<base>` is the commit on the plan's `**Base commit:**` line when it has one, else `<default>`.
4. **Test command.** Take it from the plan (Testing section or run-tests items), else CLAUDE.md, else the project's usual one (`Makefile`, `package.json`, `go test ./...`). Note it, or note that there is none. Run it once and note the tests that already fail.
   - **How tests run.** Inside Rex (`REX_BLOCK` is set), close the previous test split first (`rex block close <block>`), then run `rex split -b "$REX_BLOCK" -c "$PWD" --keep-open --focus=false --json -- sh -c '<cmd>'` and note the new block's id (`block_ids[0]` in its JSON). `rex wait --for 9m <block>` (Bash `timeout: 600000`) returns the tests' exit status; exit 1 at the limit while the block's process still runs means they timed out. Read the result with `rex capture -b <block> --unwrap`; when the tests fail, `rex zoom -b <block> --on` so the user sees them. Outside Rex, run them with Bash as before.

## 2. Wave loop

Repeat until no task has an unchecked box, at most 50 waves. At 50, stop and report.

1. **Pick the wave.** Re-read the plan. A task is ready when it has `[ ]` boxes and every task in its `**Depends on:**` is fully checked. Go through the ready tasks in plan order and add each one whose `**Files:**` don't overlap any task already in the wave.
   - A task without `**Files:**` or without `**Depends on:**` runs alone, in order.
   - The "Verify acceptance criteria" and documentation tasks run alone, after every other task is done.
2. **Announce it**: for each task, its number, title and unchecked items.
3. **Start the workers.** One `raptorpack:task-worker` agent per task, all in ONE message, each with the description `Task N: <title>` (the PLAN box marks a task running by it). Each prompt holds:
   - the plan path and the task's full section text;
   - its `**Files:**` list, and that it must not touch any other file;
   - the test command, or that none is known;
   - that it must not edit the plan or commit;
   - when the wave has more than one task: that other workers change other files at the same time, so it runs only the tests for its own files and never edits outside `**Files:**`. Step 4 runs the full suite.
4. **Check.** When all workers are back, run the tests once (as in Start step 4). A task failed if its worker reported failure or open items, or new failing tests (not failing at Start) are in its files. New failures outside every task's files fail the whole wave; its retries (step 7) run one at a time.
5. **Commit each task that passed**, one at a time in plan order:
   - tick its boxes in the plan;
   - `git add` only its `**Files:**` (for a task without `**Files:**`, the files its worker reported changing) and the plan;
   - commit `<type>: <task title>` (type `feat`, `fix`, `refactor`, `docs`, `test`, `chore` or `perf`, from the task). Follow the user's commit rules: about 500 lines and 10 files at most, never `--no-verify`. If a hook fails, pass its output to a retry worker for that task.
6. **Stray changes.** If `git status` then shows changes that weren't staged in step 5 (other than changes the user chose to keep at start), tell the user the paths and leave them uncommitted.
7. **Retry.** A failed task gets ONE retry: a fresh worker with the same prompt plus the error text (worker report, test output or hook output). If the retry fails too, stop and report the task, the error and what was committed so far.

Keep every `[decision]` and `[deviation]` line the workers report, with its task number, for the summary.

## 3. Reviews

Runs after all tasks are done and before the finish. The diff is always `git diff <base>...HEAD` (`<base>` from Start step 3); prompts name that command and never paste the diff. Announce each phase as `--- Review phase N: <name> ---`.

**Reviewer.** A `raptorpack:reviewer` agent whose prompt names the focus file `${CLAUDE_PLUGIN_ROOT}/references/focus/<focus>.md`, the diff command and the plan path.

**External.** Read `${CLAUDE_PLUGIN_ROOT}/skills/exec/prompts/external-review.md`, replace `{{DIFF_COMMAND}}`, `{{PLAN_FILE}}`, `{{FOCUS}}` (`comprehensive`) and `{{PREVIOUS}}` (`none`, or the last fixer's FIXED/REJECTED), and save it with the Write tool as `/tmp/raptorpack-external-review-<name>.md` (`<name>` from Start step 3). Never put the prompt in a shell command. Run with Bash, `run_in_background: true`:
`"${CLAUDE_PLUGIN_ROOT}/scripts/review-with.sh" '${user_config.reviewer}' '${user_config.use_hub}' /tmp/raptorpack-external-review-<name>.md`
Keep the single quotes. On a non-zero exit, tell the user "External review didn't run: <reason from its `review-with:` stderr line>" and go on without it. A failed external review is never a clean one.

**Third opinion:** `${user_config.third_opinion}`. Skip it when that is `off`, empty, an unfilled placeholder, or the same agent as the command above (an unfilled placeholder there means `agy`). Otherwise run that command a second time with this agent as its first argument, in the same message, also with `run_in_background: true`. "The external review" below means both runs, and their findings go to the fixer together, each marked with its agent. Each run that fails is reported on its own, with its agent's name, and the other still counts.

**Fixer.** A `raptorpack:fixer` agent whose prompt holds the full findings (never summarized or filtered: the fixer decides what's real), the plan path and the test command, and tells it to commit its fixes as `fix: <what>`, staging only the files it changed by explicit path, never with `--no-verify`. Show its FIXED and REJECTED lists. Then run `git status --porcelain`; if it shows paths, warn that they're uncommitted and missing from the diff the next review sees.

Phases:

1. **Comprehensive.** In ONE message, start five reviewers (focus `quality`, `implementation`, `testing`, `simplification`, `documentation`) and the external review. Collect every finding. None → "Phase 1: clean". Else run the fixer, then critical re-checks: two reviewers (focus `critical`) → fixer, until they find nothing or after 3 loops.
2. **Smells.** One reviewer (focus `smells`) → fixer if it found anything.
3. **External adversarial.** The external review alone, up to 3 loops, each with the previous loop's fixer results in `{{PREVIOUS}}`. After each loop with findings, run the fixer. Stop when a loop has no CRITICAL or MAJOR finding (minor-only findings still get that loop's fixer pass), or when no external review ran.
4. **Critical.** Two reviewers (focus `critical`) → fixer if they found anything. One pass.

Delete `/tmp/raptorpack-external-review-<name>.md` when the phases are done.

## 4. Finish

1. **Close the test split** if one is open (`rex block close <block>`).
2. **Move the plan.** `mkdir -p docs/plans/completed`, `git mv <plan> docs/plans/completed/`, commit `docs: complete <plan name> plan`.
3. **Summary** for the user:
   - tasks done and the commits made (`git log --oneline <base>..HEAD`);
   - review findings fixed and rejected, with reasons;
   - anything left open: failed tasks, stray changes, external reviews that didn't run;
   - every `[decision]` and `[deviation]` from the workers, or "no decisions or deviations were reported";
   - in a worktree, its path and branch.

Never push and never open a PR. Tell the user that `/ship` or `/raptorpack:release` take it from here when they're ready.
