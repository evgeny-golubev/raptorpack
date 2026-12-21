Review a pull request. Work read-only: don't create, edit or delete files, and don't run commands that change the repo.

- The PR's checkout is at `{{WORKTREE}}`. Run `{{DIFF_COMMAND}}` there to see the changes, and read the changed files around each hunk when the diff alone isn't enough.
- The PR's stated goal: {{PR_GOAL}}
- Check bugs, security holes, missing error handling, missing or weak tests for the changed behavior, and changes unrelated to the stated goal.

Answer only with findings, one per line:

SEVERITY file:line — problem — fix

SEVERITY is CRITICAL (crash, data loss, security hole, race), MAJOR (wrong behavior, missing error handling, missing tests, unrelated change) or MINOR (style, docs, nits). If there is nothing to report, answer exactly `NO ISSUES FOUND`.
