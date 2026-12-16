# Transcript cases

One folder per agent: `claude`, `codex`, `agy`, `pi`, `opencode`, `cursor`.
Each case is two files with the same name:

- `<case>.jsonl`: the transcript, one record per line
- `<case>.json`: what the parser must make of it

`claude/basic` is the example. Only made-up transcripts go in here, never any part
of a real one.

## The transcript

- Every line ends with a newline, the last one too: a reader keeps a line
  without one until its end arrives.
- Write records compactly, with `type` first if the agent does so. Some parsers
  skip records by how the line starts.
- A line may be broken JSON on purpose, when the case is about that.
- Use paths such as `/src/app/a.lua`, outside any home folder.

## The expected state

    { "lua": "where the case comes from", "state": { … } }

- `lua` names the test in `rex-sidecar/test.lua` at `v1.10.0`, by its comment or
  the text of its check. Line numbers go stale.
- `state` has the fields of the Lua state (`M.new_state` in
  `rex-sidecar/transcript.lua`, and what the parsers add), with the same names.
  Hunks keep Claude Code's names, such as `oldStart`.
- Values are as in Lua: `prompts[].at` is the transcript's own time stamp, every
  other time is in seconds since 1970, and `ms` is in milliseconds. Text has no
  colour codes.
- Leave out the reader's own fields: `offset`, `partial`, `pending`, `tail`.

A subagent's own transcript is a case too. It has `agent` instead of `state`,
with the fields of `M.new_agent`. If its permission checks matter, `gate` beside
it has the session's gate after them.

`claude/team_done` has a notice that starts with "Another Claude session sent a
message:" as a prompt. 1.x does the same, and it's kept on purpose.

Write the expected state by hand from what the Lua test checks. Never generate
it from the Go parser's output.

## Comparing

Only what the expected state names is compared:

- Object: each key given, by these same rules. Other keys are ignored.
- List: the same length, and each item by these same rules.
- Empty value (`null`, `{}`, `[]`, `""`, `0`, `false`): the field is missing or
  has any empty value. So `"tools": { "e1": null }` says that `e1` is gone, and
  `"tools": {}` that none is left.
- Anything else: equal.

## Running a case

Read each transcript whole, then again in two pieces, split at every byte, and
once byte by byte. A split may fall inside a character. The result must match
each time.

A Lua test that checks, reads more and checks again becomes several cases, each
with the transcript up to that check. Drawn rows and rewritten files aren't cases.
