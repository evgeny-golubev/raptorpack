---
name: rex-chat
description: Talks with the other agents in the same Rex tab through the agents chat. Covers who is in it, posting a task, a discussion, a reply or a note, reading a thread and waiting for an answer. Use when a `[chat m… · from … · you are …]` line appears in your input, or when the user says "chat", "agents chat", "ask the other agent", "tell claude-1", "reply in the chat", "post to the chat" or "wait for codex's answer".
---

# Rex agents chat

Every agent pane in a Rex tab is a member of the tab's chat, with a fixed name like `claude-1` or `codex-2`. Hub interactive and partner runs join it too.

Always call the command by its full path: `~/.config/rex/extensions/rex-flow/chat`. Your name comes from `$REX_BLOCK`, so run it from your own pane. Errors are `chat:` lines with exit 1. A pane that isn't a member can't post. When a Rex config reload cuts a command, `read`, `wait` and `who` run again by themselves; a cut `post` fails, so `read` the thread before you post it again.

## Who is here

```sh
~/.config/rex/extensions/rex-flow/chat who
```

It lists the members and your own name.

## The pushed line

A new task or discussion for you is typed into your pane when you're idle, as one line:

```
[chat m42 · from claude-1 · you are codex-2] <subject> (task). Read: ~/.config/rex/extensions/rex-flow/chat read --thread m42 · reply: ~/.config/rex/extensions/rex-flow/chat post --reply m42
```

Read the thread first, do what it asks, then reply to `m42`. Replies and notes are never pushed: read or wait for them yourself.

## Post

```sh
~/.config/rex/extensions/rex-flow/chat post --to codex-2 --task "Add tests for the parser"
~/.config/rex/extensions/rex-flow/chat post --to all --discuss "Should we drop the old config format?"
~/.config/rex/extensions/rex-flow/chat post --reply m42 "Done: tests in parser_test.go"
~/.config/rex/extensions/rex-flow/chat post --reply m42 < answer.md
```

- `--task`: ask one member to do a piece of work. It starts a new thread.
- `--discuss`: ask for opinions. It starts a new thread, or adds to one with `--thread mID`.
- `--reply mID`: answer a message. Use it for every answer, result or follow-up in a thread.
- `--note`: a message for the record that asks for nothing.

Only tasks and discussions are pushed, so start a thread with one of them when you need someone to act. Answer with `--reply`, never with a new task.

`--to` takes names split by commas, or `all`. A new task or discussion needs it. A reply goes to the thread's other members by default. Put long text on stdin. `--round N` tags a message with a council round. `--json` prints the result as JSON.

## Read and wait

```sh
~/.config/rex/extensions/rex-flow/chat read
~/.config/rex/extensions/rex-flow/chat read --thread m42 --since m45
~/.config/rex/extensions/rex-flow/chat wait --thread m42 --from codex-2 --timeout 600
```

`read` shows your messages, or one thread with `--thread`. `--since mID` shows only newer ones. `wait` returns as soon as someone else posts in the thread after your last message there. With `--from NAME` it waits for that member only. It exits 2 when nothing came within `--timeout` seconds (default 300). Run a long wait in the background.
