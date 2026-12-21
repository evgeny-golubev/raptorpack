# Focus: implementation

Does the change achieve its goal? Read the plan or PR description for the requirement. Judge the approach, not the style.

- Coverage: every part of the requirement is handled.
- Approach: it solves the right problem and doesn't fail under some conditions.
- Wiring: new pieces are registered, routed, configured and called.
- Completeness: no missing imports, unimplemented interfaces or half-done migrations.
- Data flow: input reaches output correctly; state is managed right.
- Edge cases: empty input, nil/null, boundaries, concurrency, error paths.
