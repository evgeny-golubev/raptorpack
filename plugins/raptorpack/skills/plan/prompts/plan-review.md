Review the implementation plan in `{{PLAN_FILE}}` before anyone works on it.

Read the plan, the project's CLAUDE.md or AGENTS.md, and the code the plan touches. Work read-only: don't create, edit or delete files, and don't run commands that change the repo.

Check:
- missing steps that would leave the goal unmet
- wrong files or paths: files to create that already exist, files to modify that don't
- task size: one logical unit each, within ~500 lines and ~10 files
- task order and the `**Depends on:**` lines
- tasks that may run in parallel (neither depends on the other) but share a file in `**Files:**`
- a test item for each task that changes code, and a run-tests item
- YAGNI: abstractions, options or features nothing needs yet

Answer only with findings, one per line:

SEVERITY <plan section or file:line> — problem — fix

SEVERITY is CRITICAL, MAJOR or MINOR. If there is nothing to report, answer exactly `NO ISSUES FOUND`.
