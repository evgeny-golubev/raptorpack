# Hook checks

Run these by hand. They show whether an agent takes a text from raptorpack
through its hooks. Delivery uses a route only when it passed here. Nothing has
been checked yet.

## Before you start

The trial has its own settings, state and daemon in `/tmp/raptorpack-trial`.
**The agents' settings are still your real ones.**

| Command | Your real files that it changes |
| --- | --- |
| `raptorpack setup --only hooks-claude` | `~/.claude/settings.json` |
| `raptorpack setup --only hooks-codex` | `~/.codex/hooks.json` |
| `raptorpack setup --only hooks-agy` | `~/.gemini/config/hooks.json` |
| `raptorpack setup --only hooks-pi` | `~/.pi/agent/extensions/raptorpack.ts` |
| `raptorpack setup --only hooks-opencode` | `~/.config/opencode/plugins/raptorpack.ts` |
| `raptorpack uninstall` | The same files, back to how they were |

- `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `PI_CODING_AGENT_DIR` and `XDG_CONFIG_HOME`
  move these files. Setup shows the full paths and asks before it writes.
- Beside a changed file you get a copy, `<file>.raptorpack-backup`.
- Every Claude, Codex, agy, Pi or OpenCode on this Mac loads the new hooks, also
  outside the trial. There they find no daemon and do nothing.
- **Don't run `raptorpack setup` without `--only` in the trial.** It would also
  install the Rex plugin into `~/.config/rex`. Rex doesn't know the trial's
  `RAPTORPACK_HOME`, so the plugin would start a daemon with your normal state
  folder.

## Start the trial

1. Open a Rex pane in the raptorpack checkout and run:

   ```sh
   make build
   export RAPTORPACK_HOME=/tmp/raptorpack-trial
   export PATH="$PWD/bin:$PATH"
   raptorpack daemon
   ```

   The daemon stays in this pane. Ctrl-C stops it.
2. Open a second pane in the same folder, for commands. Repeat both `export` lines.
3. Run `raptorpack setup --only hooks-<agent>` there, read the changes and answer `y`.
   Skip the `rex config reload` that it prints: the trial doesn't touch Rex.
4. Open a third pane for the agent and run
   `export RAPTORPACK_HOME=/tmp/raptorpack-trial`. Then start the agent **from
   that shell**, so that its hooks get the variable. An agent that already runs,
   or that a Rex action starts, doesn't have it.
5. Run `raptorpack status` in the second pane. Find the agent, and copy the ID
   at the start of its PANE column. It is `<pane>` below.

Don't build again during a check. Hooks and daemon must have the same version,
so after a new `make build` restart the daemon and the agent.

## How to read a check

Send a text with:

```sh
raptorpack hook-test <pane> "Reply with only this word: pineapple"
```

- **Passed:** the agent answers with the word, once, and without you typing
  anything into its pane, unless the check says so.
- **LAST HOOK** in `raptorpack status` shows when a hook last reached the daemon,
  and which one. `-` means that none did.
- A text waits in the daemon's memory. After a daemon restart, send it again.
- Use another word each time.

When LAST HOOK stays `-`, look for these:

- The agent wasn't started from a shell with `RAPTORPACK_HOME`. Check with
  `echo $RAPTORPACK_HOME` before you start it.
- The versions differ, see above.
- The agent runs as two processes with its name, such as a `codex` wrapper and
  the real `codex`. The hook may then report another PID than Rex shows. Compare
  the PID in `raptorpack status` with `ps -ax | grep <agent>`, and note both.

## Claude Code

A waiting hook, the waiter, starts with the session and again after each turn.
While it's open it takes a text at once, also when Claude is busy. Once it has
woken Claude, there is none until the turn ends.

- **Idle.** Let Claude finish a turn. LAST HOOK says `wait`. Send a text. Claude
  wakes and answers.
- **Busy, waiter open.** Type a prompt: "Run `sleep 10` three times, as separate
  commands." Send a text during the first one. Claude gets it during the turn.
- **Busy, no waiter.** With Claude idle, send "Run `sleep 10` three times, as
  separate commands." That uses up the waiter. During the first `sleep`, send a
  second text. Claude gets it after a command, and LAST HOOK says `post-tool`.
- **Subagent.** With Claude idle, send "Start one subagent that runs `sleep 10`
  three times, as separate commands." While it works, send a second text. The
  main agent answers it, and the subagent's result doesn't have the word.
- **Daemon restart while idle.** Stop the daemon with Ctrl-C and start it again.
  Wait until LAST HOOK says `wait`, then send a text. Claude wakes.
- **10 quick wake-ups.** Send 10 texts with different words, each right after the
  answer to the one before. Don't type anything in between. Note how many woke
  Claude. It may stop after 8 in a row; `CLAUDE_CODE_STOP_HOOK_BLOCK_CAP`
  changes that limit.
- **`/restart`.** Type `/restart` while Claude is idle. Check the PID in
  `raptorpack status`, then send a text. It arrives once, and isn't lost to the
  old waiter.
- **An idle hour.** Leave Claude alone for an hour, then send a text. Claude wakes.

Known limit: after an update of raptorpack, an idle Claude has no waiter until
its next turn ends.

## Codex

First type `/hooks` in Codex and trust the new hooks. Codex skips them until
then. It knows each hook by its content, so another path to the binary needs
trusting again.

Then run `$SHELL -lc true | wc -c`. It has to print 0. Codex runs hooks in your
login shell, and a profile that prints something spoils their answer.

- **Busy.** Type "Run `sleep 10` three times, as separate commands." Send a text
  during the first one. Codex gets it at the next command, and LAST HOOK says
  `pre-tool` or `post-tool`.
- **End of a turn.** Type "Count to 200 in words, without commands." Send a text
  while Codex writes. It goes on with the text after that, and LAST HOOK says `stop`.
- **Idle.** Send a text while Codex is idle. Nothing happens, which is right: it
  has no hook for that. Type any prompt. Codex gets the text during that turn or
  at its end.
- **Subagent.** Type "Start one subagent that runs `sleep 10` three times, as
  separate commands, and wait for it." Send a text meanwhile. The main agent
  answers it, and not the subagent.
- **Daemon restart while idle.** Restart the daemon, send a text, then type any
  prompt. Codex gets the text.
- **With and without `--no-daemon`.** Do all the checks once with
  `codex --no-daemon` and once with plain `codex`. On 2026-12-15, Codex 0.177.4
  had a shared `codex app-server` outside every pane. Hooks that it runs don't
  belong to the pane's Codex, and may not have `RAPTORPACK_HOME`. LAST HOOK then
  stays `-`, or no text comes.

## Antigravity (agy)

- **Without a text.** Do a turn while no text waits. It ends normally, and agy
  shows no hook error: our hooks then print nothing.
- **Main conversation.** After that turn, LAST HOOK isn't `-`. If it is,
  `ANTIGRAVITY_ROOT_CONVERSATION_ID` may differ from the hook's `conversationId`
  in the main conversation too, and our hook takes it for a subagent. Note the
  agy version: 1.5.22 and later also send `rootConversationId`, which could
  replace the variable.
- **Busy.** Type "Run `sleep 10` three times, as separate commands." Send a text
  during the first one. LAST HOOK says `pre-invocation`.
- **End of a turn.** Type "Count to 200 in words, without commands." Send a text
  while agy writes. It goes on with the text, and LAST HOOK says `stop`.
- **Idle.** Send a text while agy is idle. Nothing happens, which is right. Type
  any prompt. agy gets the text in that turn.
- **Subagent.** Type "Start one subagent that runs `sleep 10` three times, as
  separate commands, and wait for it." Send a text meanwhile. The main agent
  answers it.
- **Daemon restart while idle.** Restart the daemon, send a text, then type any
  prompt. agy gets the text.

## Pi

The extension asks every 5 seconds while Pi is idle. LAST HOOK says `poll`.

- **Idle.** Send a text. Pi answers within about 5 seconds.
- **Busy.** Type "Run `sleep 10` three times, as separate commands." Send a text
  during the first one. Pi gets it during the turn.
- **Subagent.** Only if you use an extension that has subagents: start one, and
  send a text meanwhile. The main agent answers it.
- **Daemon restart while idle.** Restart the daemon, wait until LAST HOOK says
  `poll`, then send a text. Pi answers.
- **Compacting.** Type `/compact` in a long session and send a text meanwhile.
  It arrives once, afterwards.

Known limits: the extension holds texts back for at most 120 seconds while Pi
compacts, and that number is a guess. Without a model or a key, Pi can lose a
text that it already took.

## OpenCode

Only OpenCode 1. OpenCode 2 doesn't run the plugin. The plugin asks for one text
each time a turn ends.

- **End of a turn.** Type "Run `sleep 10` three times, as separate commands."
  Send a text during the first one. OpenCode answers it after the turn, and
  LAST HOOK says `poll`.
- **Idle.** Send a text while OpenCode is idle. Nothing happens, which is right.
  Type any prompt. The text is answered after that turn.
- **Subagent.** Let OpenCode start a subagent, and send a text meanwhile. The
  main session answers it.
- **Daemon restart while idle.** Restart the daemon, send a text, then type any
  prompt. The text is answered after that turn.
- **Cancelled turn.** Send a text while OpenCode is busy, then cancel the turn.
  Known limit: the waiting text may start OpenCode again. Note what happens.

## Cursor

Cursor has no hooks of ours, so there is nothing to check here.

## Undo

1. Quit the agents of the trial.
2. In a shell with both `export` lines, run `raptorpack uninstall --purge`. It
   asks, stops the trial's daemon, takes our part out of your real files, and
   deletes the trial's settings and state.
3. If it names something that is still installed, do what it says and run it
   again.
4. Run `rmdir /tmp/raptorpack-trial`.

Skip the `rex config reload` here too. Codex keeps your trust in the hooks in its
own files, and uninstall leaves that.

Uninstall before you restart the Mac, and don't delete `/tmp/raptorpack-trial`
by hand: the list of what is installed is in there. If it's gone, run
`raptorpack setup --only hooks-<agent>` for each agent, with the same `export`
lines and the same build folder, and then uninstall. That takes our hooks out
too, but empty lists such as `"SessionStart": []` stay, and so does the
`.raptorpack-backup` file. It has the file as it was before the first setup.

## Results

| Agent | Check | Version | Date | Result |
| --- | --- | --- | --- | --- |
| Claude Code | Idle | | | not checked |
| Claude Code | Busy, waiter open | | | not checked |
| Claude Code | Busy, no waiter | | | not checked |
| Claude Code | Subagent | | | not checked |
| Claude Code | Daemon restart while idle | | | not checked |
| Claude Code | 10 quick wake-ups | | | not checked |
| Claude Code | `/restart` | | | not checked |
| Claude Code | An idle hour | | | not checked |
| Codex with `--no-daemon` | Busy | | | not checked |
| Codex with `--no-daemon` | End of a turn | | | not checked |
| Codex with `--no-daemon` | Idle | | | not checked |
| Codex with `--no-daemon` | Subagent | | | not checked |
| Codex with `--no-daemon` | Daemon restart while idle | | | not checked |
| Codex | Busy | | | not checked |
| Codex | End of a turn | | | not checked |
| Codex | Idle | | | not checked |
| Codex | Subagent | | | not checked |
| Codex | Daemon restart while idle | | | not checked |
| agy | Without a text | | | not checked |
| agy | Main conversation | | | not checked |
| agy | Busy | | | not checked |
| agy | End of a turn | | | not checked |
| agy | Idle | | | not checked |
| agy | Subagent | | | not checked |
| agy | Daemon restart while idle | | | not checked |
| Pi | Idle | | | not checked |
| Pi | Busy | | | not checked |
| Pi | Subagent | | | not checked |
| Pi | Daemon restart while idle | | | not checked |
| Pi | Compacting | | | not checked |
| OpenCode 1 | End of a turn | | | not checked |
| OpenCode 1 | Idle | | | not checked |
| OpenCode 1 | Subagent | | | not checked |
| OpenCode 1 | Daemon restart while idle | | | not checked |
| OpenCode 1 | Cancelled turn | | | not checked |
