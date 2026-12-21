---
name: plan
description: Writes an implementation plan in docs/plans/ with tasks, files, dependencies and tests, then has it reviewed by Claude and the configured external agent before execution. Use when the user says "plan", "make a plan", "write a plan", "plan this feature", or after /raptorpack:brainstorm hands off a design.
argument-hint: <idea, task, or brainstorm handoff>
allowed-tools: Read, Write, Edit, Glob, Grep, Bash, Agent, AskUserQuestion, Skill
---

# Plan

Turn a request into a plan file that `/raptorpack:exec` can run.

## 1. Context and questions

- Read the request and any brainstorm handoff (design, files found, decisions). Never re-ask what they already answer.
- Look at the code quickly with Glob, Grep and Read: the files in the area, `git log --oneline -5`, CLAUDE.md. Read at most about five files.
- Ask only what the request, the code and the handoff leave open, with AskUserQuestion: one question per message, multiple choice with a suggested answer first. Usual gaps: goal, scope, constraints, test approach.

## 2. Write the plan

Create `docs/plans/yyyymmdd-<name>.md` (today's date, short kebab-case name):

```markdown
# <Title>

## Overview
- goal and the problem it solves

## Context
- files and patterns found

## Approach
- the chosen way and the key decisions

## Testing
- how the change is tested and the command that runs the tests

## Tasks

### Task 1: <title>

**Files:**
- Create: `path`
- Modify: `path`

**Depends on:** none

- [ ] implementation step
- [ ] write tests for <behaviour>
- [ ] run tests - must pass
```

Rules:
- Each task is one logical unit: about five checkboxes, within ~500 lines and ~10 files.
- `**Depends on:**` is `none` or `Task K, …`. Tasks that don't depend on each other may run in parallel, so they must not share a file in `**Files:**`; add a dependency when they do.
- Tests are their own checkbox items, and every task that changes code ends with a run-tests item.
- Then a `### Task N: Verify acceptance criteria` task (check each Overview point, run the full test suite), and a last `### Task N: Update documentation` task with the docs it changes in `**Files:**`. `/raptorpack:exec` moves the plan to `docs/plans/completed/` itself.
- YAGNI: no options, layers or features the goal doesn't need.

## 3. Review

1. Read `${CLAUDE_PLUGIN_ROOT}/skills/plan/prompts/plan-review.md`, replace `{{PLAN_FILE}}` with the plan's path, and save it with the Write tool as `/tmp/raptorpack-plan-review-<name>.md`. Never put the prompt in a shell command.
2. In ONE message, start all of these:
   - the `raptorpack:plan-reviewer` agent, with the path of the saved prompt file in its prompt;
   - Bash with `run_in_background: true`:
     `"${CLAUDE_PLUGIN_ROOT}/scripts/review-with.sh" '${user_config.reviewer}' '${user_config.use_hub}' /tmp/raptorpack-plan-review-<name>.md`
     Keep the single quotes.

   **Third opinion:** `${user_config.third_opinion}`. Skip it when that is `off`, empty, an unfilled placeholder, or the same agent as the command above (an unfilled placeholder there means `agy`). Otherwise run that command a second time with this agent as its first argument, in the same message, also with `run_in_background: true`. Its findings join the others in step 4. Each run that fails is reported on its own, with its agent's name, and the other still counts.
3. Wait for all of them. On a non-zero exit, tell the user "External review didn't run: <reason from its `review-with:` stderr line>" and go on without it. A failed external review is never a clean one.

## 4. Apply findings

- Merge the lists and drop duplicates.
- Check each finding against the plan and the code. Apply the real ones to the plan; reject the wrong ones.
- Show the user a short list: what changed, and what was rejected with a one-line reason.

## 5. Next step

Ask with AskUserQuestion:
- **Execute now**: commit the plan, then invoke `/raptorpack:exec <plan path>`.
- **Edit the plan**: take the user's changes, update the plan, ask again.
- **Stop**: commit the plan and finish.

Commit only the plan file, as `docs: add <topic> plan`. Delete `/tmp/raptorpack-plan-review-<name>.md` before finishing.
