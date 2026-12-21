# Focus: critical

Only problems that break things, from the quality and implementation checks. Read the plan or PR description for the goal. Ignore style, nits and suggestions.

- Bugs: logic errors, crashes, unhandled edge cases on real paths.
- Security: injection, missing auth checks, exposed secrets.
- Data loss or corruption; races and deadlocks.
- Broken functionality: the goal isn't met, pieces aren't wired, required parts are missing.
- Missing error handling where a failure goes unnoticed.

SEVERITY is CRITICAL or MAJOR only. Drop anything smaller.
