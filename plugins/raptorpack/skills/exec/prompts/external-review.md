Review the code changes on this branch. Work read-only: don't create, edit or delete files, and don't run commands that change the repo.

- Run `{{DIFF_COMMAND}}` to see the changes. Read the changed files around each hunk when the diff alone isn't enough.
- Read the plan at `{{PLAN_FILE}}` for the goal, so you can tell intended design from real defects.
- Focus: {{FOCUS}}. If it's a file path, read it and check only what it lists. If it's `comprehensive`, check bugs, security, races, error handling, whether the goal is met, tests and needless complexity.
- Previous fixes, from the last review round (`none` on the first round). Don't repeat a finding listed here as fixed or rejected unless the fix is wrong or incomplete; then say why.

{{PREVIOUS}}

Answer only with findings, one per line:

SEVERITY file:line — problem — fix

SEVERITY is CRITICAL (crash, data loss, security hole, race), MAJOR (wrong behavior, missing error handling, broken contract) or MINOR (style, docs, nits). If there is nothing to report, answer exactly `NO ISSUES FOUND`.
