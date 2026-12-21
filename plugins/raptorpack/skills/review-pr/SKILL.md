---
name: review-pr
description: Reviews a GitHub PR with Claude reviewers and the configured external agent, or reads an issue, then drafts a review or reply in the user's voice and posts it only after the user approves. Use when the user says "review pr 123", "review this PR", "check this PR", "look at PR <url>", "comment on issue 42" or "reply to issue 42".
argument-hint: "<PR or issue number or URL> [quick]"
allowed-tools: Read, Write, Glob, Grep, Bash, Agent, AskUserQuestion
---

# Review PR

Review a PR or answer an issue, then draft a comment for the user. Nothing is ever posted without the user's OK.

## 1. Fetch

1. **Target.** From `$ARGUMENTS` take the number. A URL with `/pull/` is a PR, `/issues/` is an issue; for a bare number, `gh pr view <N> --json number` succeeding means a PR, else it's an issue. When the URL's `owner/repo` isn't this repo's (`gh repo view --json nameWithOwner`), pass `-R owner/repo` to every `gh pr` and `gh issue` call (`gh api` has no `-R`: its paths below always name `<owner>/<repo>`) and use Quick mode.
2. **Issue:** `gh issue view <N> --json title,body,author,state,labels,comments`. Read the thread, and the code it talks about when that helps the answer. Draft a reply (section 3) and skip section 2.
3. **PR:**
   - `gh pr view <N> --json title,body,author,baseRefName,headRefName,headRefOid,additions,deletions,files,comments,reviews,mergeable,mergeStateStatus,statusCheckRollup`
   - inline review comments: `gh api repos/<owner>/<repo>/pulls/<N>/comments --jq '.[] | "[\(.user.login) on \(.path):\(.line // .original_line)] \(.body)"'`
   - `gh pr diff <N>`
   Note what others already raised, so the draft doesn't repeat it, and any failing checks or merge conflicts.

## 2. Review

**Quick mode** when the user asked for it (`quick` in `$ARGUMENTS`) or the diff is under ~150 changed lines: read the diff, and each changed file at the PR head (`gh api "repos/<owner>/<repo>/contents/<path>?ref=<headRefOid>" -H 'Accept: application/vnd.github.raw'`; the local checkout may be on another commit), flag real problems and changes unrelated to the PR's goal, then draft.

**Full mode** otherwise:

1. **Worktree.** Never switch the user's checkout. Let `<WT>` be `/tmp/raptorpack-pr-<N>`:
   `git fetch origin <baseRefName> "pull/<N>/head:raptorpack-pr-<N>" && git worktree add <WT> raptorpack-pr-<N>`
   If the branch or `<WT>` is left from an earlier run, remove them first (section 5). The diff command is `git diff origin/<baseRefName>...raptorpack-pr-<N>`, run inside `<WT>`.
2. **External prompt.** Read `${CLAUDE_PLUGIN_ROOT}/skills/review-pr/prompts/external-review.md`, replace `{{WORKTREE}}` (`<WT>`), `{{DIFF_COMMAND}}` and `{{PR_GOAL}}` (the PR title and one sentence from its body), and save it with the Write tool as `/tmp/raptorpack-pr-<N>-external.md`. Never put the prompt in a shell command.
3. **Reviews, all in ONE message:**
   - `raptorpack:reviewer` agents with focus `quality` and `implementation`, plus `testing` when the PR changes tests or should have. Each prompt names the focus file `${CLAUDE_PLUGIN_ROOT}/references/focus/<focus>.md`, the diff command, that it runs inside `<WT>`, and the PR's goal.
   - the external review with Bash, `run_in_background: true`:
     `"${CLAUDE_PLUGIN_ROOT}/scripts/review-with.sh" '${user_config.reviewer}' '${user_config.use_hub}' /tmp/raptorpack-pr-<N>-external.md`
     Run it from `<WT>`. Keep the single quotes. On a non-zero exit, tell the user "External review didn't run: <reason from its `review-with:` stderr line>" and go on without it.

     **Third opinion:** `${user_config.third_opinion}`. Skip it when that is `off`, empty, an unfilled placeholder, or the same agent as the command above (an unfilled placeholder there means `agy`). Otherwise run that command a second time with this agent as its first argument, in the same message, also with `run_in_background: true`. Run it from `<WT>` too. Each run that fails is reported on its own, with its agent's name, and the other still counts.
4. **Scope.** While they run, compare the changed files with the PR's stated goal and note changes that don't belong to it.
5. **Verify.** Merge the findings, drop duplicates, and check each one against the code in `<WT>`. Drop the false ones and keep a short note why, to show the user with the draft.

## 3. Draft

Write the draft in the user's voice, following `~/.agents/rules/pr-reviews.md` and "Code review style" in `~/.claude/CLAUDE.md` when they exist:

- Start with "Hi <author's first name, or handle without @>", and at most one short line on progress.
- Short paragraphs of plain prose, most important first. Each point: a short bold label, what goes wrong, `file:line`, and one fix. Tell a scenario in two or three sentences, no step lists.
- Everyday words, talk to the author ("I'd…", "Could we…?"). A question is fine when unsure.
- Small things go into one "up to you" paragraph at the end.
- No headings, tables, emoji, @mentions or verdict line, and no list of what's fine. A short "looks good" is fine.
- End with "Nothing blocks the merge from my side." when nothing does.

For an issue, the reply follows the same voice: answer the question or say what you found, briefly.

Read it as the author would and rewrite anything that sounds machine-written. Save it with the Write tool as `/tmp/raptorpack-pr-<N>-draft.md`.

## 4. Post

Show the user the draft, the dropped findings with reasons, failing checks or conflicts, and any external review that didn't run. Then ask with AskUserQuestion:

- PR: Post as comment / Request changes / Approve / Don't post
- Issue: Post / Don't post

Never post without that answer. If the user asks for changes, edit the draft and ask again. Post with `gh pr review <N> --comment|--request-changes|--approve --body-file /tmp/raptorpack-pr-<N>-draft.md` or `gh issue comment <N> --body-file /tmp/raptorpack-pr-<N>-draft.md`, and show the link.

## 5. Clean up

Always, also after a failure or "Don't post":

```
git worktree remove --force /tmp/raptorpack-pr-<N>
git branch -D raptorpack-pr-<N>
rm -f /tmp/raptorpack-pr-<N>-external.md /tmp/raptorpack-pr-<N>-draft.md
```

Ignore errors for things that don't exist. If an external review is still running, stop its background Bash task; `review-with.sh` then stops its own Hub run.
