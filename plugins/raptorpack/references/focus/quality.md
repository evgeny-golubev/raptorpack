# Focus: quality

Bugs, security holes and quality problems in the changed code.

## Correctness

- Logic errors: off-by-one, wrong conditions or operators.
- Edge cases: empty input, nil/null, boundaries, concurrent access.
- Errors: every error checked, wrapped with context, none swallowed.
- Resources: closed and released on every path, no leaks.
- Concurrency: races, deadlocks, leaked threads or goroutines.
- Data: input validated, state kept consistent.

## Security

- User input validated before use.
- Auth checks present where needed.
- No SQL, command or path injection.
- No hardcoded secrets or keys.
- No sensitive data in errors, logs or debug output.

## Simplicity

- A direct solution where one works; no patterns or abstractions without a real need.
- No changes beyond the stated problem, no premature optimization.
