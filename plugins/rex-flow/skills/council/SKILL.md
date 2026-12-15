---
name: council
description: Asks a question to a council of Claude and the configured external agents (codex, agy and others), runs up to 3 rounds where each side reads the others' answers and argues, then gives one conclusion. Use when the user says "council", "ask the council", "ask codex and agy", "get a group opinion", "debate this" or "what do the other agents think".
argument-hint: "<question or research task>"
allowed-tools: Read, Write, Glob, Grep, Bash, WebSearch, WebFetch
---

# Council

Debate a question with the external agents and settle on one conclusion. This session is the `chair`: it takes part like the others and writes the conclusion. Files in a fresh `/tmp` folder are the channel. Hub agents in this tab's agents chat also get each round there and reply in one thread. Nothing is written to the repo.

The question is `$ARGUMENTS`. When it is empty, ask the user for it and stop.

`council.sh` below means `"${CLAUDE_PLUGIN_ROOT}/scripts/council.sh"`. Run it from the project folder (never `cd` into the council folder): the agents work in the folder it runs from.

The chat command is `~/.config/rex/extensions/rex-flow/chat`; always call it by that full path. When `<dir>/chat` has a `thread <id>` line, the council has a chat thread and `<thread>` is that id. Without that line there is no chat, and you post nothing.

## 1. Agents

- First agent: `${user_config.reviewer}`. An unfilled placeholder (it starts with a dollar sign) means `agy`.
- Second agent: `${user_config.third_opinion}`. Skip it when that is `off`, empty, an unfilled placeholder, or the same agent as the first.

Keep only names from `agy`, `codex`, `claude`, `pi`, `opencode`, `cursor`; tell the user about any other value and leave it out. No agent left → step 7.

## 2. Folder and files

1. `<slug>`: two to four words of the question, lowercase, only `a-z`, `0-9` and `-`. Make the folder with `mktemp -d /tmp/rex-flow-council-<slug>.XXXXXX` and call it `<dir>`.
2. Read `${CLAUDE_PLUGIN_ROOT}/skills/council/prompts/question.md`, replace `{{QUESTION}}` (the question, word for word) and `{{PROJECT}}` (the current working folder), and save it as `<dir>/question.md`.
3. Read `${CLAUDE_PLUGIN_ROOT}/skills/council/prompts/round-1.md`, replace `{{DIR}}` (`<dir>`), and save it as `<dir>/round-1.md`.

Write every file with the Write tool. Never put a prompt or an answer in a shell command.

## 3. Round 1

1. Start the agents with Bash in the foreground:
   `"${CLAUDE_PLUGIN_ROOT}/scripts/council.sh" start <dir> '${user_config.use_hub}' <agent>...`
   Keep the single quotes. Exit 0: `<dir>/runs` lists who started (`<agent> hub <run id>` or `<agent> cli <pid>`); name any agent that the `council:` stderr lines say didn't start. Exit 1 or 2: show the `council:` reason and go to step 7. Hub agents in the chat get the round as a chat discussion and reply there; `wait` copies each reply to its answer file.
2. Run with Bash, `run_in_background: true`:
   `"${CLAUDE_PLUGIN_ROOT}/scripts/council.sh" wait <dir> 1`
   Never kill it: stopping it stops every agent.
3. While it runs, research the question yourself (code, docs, web) and write your own answer to `<dir>/chair-r1.md`, ending with `STATUS: DONE`. With a chat thread, post it too:
   `~/.config/rex/extensions/rex-flow/chat post --reply <thread> --round 1 < <dir>/chair-r1.md`
   A failed post (a `chat:` line) doesn't stop the council: your file counts.
4. When `wait` ends, it prints `<agent> done|died|timeout` per agent. Exit 4 → step 5 for each agent that isn't `done`. Exit 5: a Hub agent waits for the user and `wait` ended early; it prints `<agent> blocked [<kind>]` for it and `done|died|waiting` for the others → step 5 for each agent that is `blocked` or `died`; `waiting` agents are still working.

## 4. Rounds 2 and 3

For round `<N>`:

1. Read `${CLAUDE_PLUGIN_ROOT}/skills/council/prompts/round.md`, replace `{{N}}` (`<N>`), `{{DIR}}` (`<dir>`) and `{{PREVIOUS}}` (the full paths of every finished round `<N-1>` answer, `chair-r<N-1>.md` included, one per line), and save it as `<dir>/round-<N>.md`.
2. Send it:
   `"${CLAUDE_PLUGIN_ROOT}/scripts/council.sh" send <dir> <N>`
   Exit 2: a `council:` line that names an agent's failed send (`hub_send to <agent> failed` or `chat post to <agent> failed`) → stop that agent as in step 5. A line that says `runs` can't be written or updated → don't wait; stop the council and go to step 6 with the rounds finished so far. Exit 1 with `every agent … is being stopped`: no agent is left → go to step 6 with the rounds finished so far.
3. Run `"${CLAUDE_PLUGIN_ROOT}/scripts/council.sh" wait <dir> <N>` with `run_in_background: true`.
4. Meanwhile do the round yourself as `round-<N>.md` asks: read the others' answers, argue where you disagree, change your mind where they convince you, and write `<dir>/chair-r<N>.md`, ending with `STATUS: AGREE` or `STATUS: OPEN — <points>`. With a chat thread, post it as in round 1:
   `~/.config/rex/extensions/rex-flow/chat post --reply <thread> --round <N> < <dir>/chair-r<N>.md`
5. When `wait` ends, handle agents that aren't `done` or `waiting` (step 5). Then read every round `<N>` answer. All end with `STATUS: AGREE` → step 6. Else go on to the next round; after round 3, always step 6.

## 5. Timeouts and drop-outs

`<dir>/runs` has the agent's kind (`hub` or `cli`) and id.

A `wait` run again below takes over from the round's `wait`: handle its result the same way before you read the round's answers, check agreement, send the next round or conclude.

- **blocked** (exit 5, `<kind>` is `permission`, `question` or `auth` when the agent says): `rex do hub_read id=<run id>` to see what it asks, and tell the user to open that agent's session in Session → AGENT CALLS and answer it. Then run `wait <dir> <N>` once more in the background for the rest; it won't end early again for that agent unless it gets blocked anew, and it times out as usual when nobody answers.
- **timeout**, the first time this round:
  - a `hub` run: `rex do hub_read id=<run id>`. A permission prompt or a question on screen → tell the user to open that agent's session in Session → AGENT CALLS and answer it, then run `wait <dir> <N>` once more in the background. The agent printed its answer or says it can't write its answer file → don't nudge and don't copy the answer from the screen (the capture is cut short). Tell the user that agent needs write access to the council's `/tmp` folder (the README's "Council agents in Hub" note), then stop it as below with that reason.
  - otherwise one nudge: `"${CLAUDE_PLUGIN_ROOT}/scripts/council.sh" send <dir> <N> <agent>`, then `wait` again in the background.
- **died**, a second timeout, or a failed send: `"${CLAUDE_PLUGIN_ROOT}/scripts/council.sh" stop <dir> <agent>`, go on without it, and note it for the conclusion. A `hub_stop of <agent> failed; it stays listed` line (exit 2) → tell the user that agent's session may still be open in Session → AGENT CALLS, and go on; a later `stop` tries it again. Exit 2 with a line that `runs` can't be updated → don't start another round; go to step 6 with the rounds finished so far.

When no agent is left in `runs` (an empty `wait` is not agreement): step 6 when an agent finished an earlier round, else step 7.

## 6. Conclusion

Use every finished answer, also from agents that dropped out later.

1. `"${CLAUDE_PLUGIN_ROOT}/scripts/council.sh" stop <dir>`. Pass on any `hub_stop of <agent> failed` line as in step 5.
2. Write `<dir>/conclusion.md`:
   - the answer to the question;
   - what everyone agreed on;
   - open disagreements, with who held which view;
   - your verdict on them and why;
   - who dropped out and in which round.
3. Post it to the chat thread:
   `"${CLAUDE_PLUGIN_ROOT}/scripts/council.sh" conclude <dir>`
   Exit 0: posted, or there is no chat. Exit 1: `conclusion.md` is missing; write it and run `conclude` again. Exit 2: the post failed; run it once more, then pass on the `council:` line.
4. Show the conclusion to the user with the folder path, so they can read every round.

## 7. No council

When no agent starts, or every agent drops out before finishing a round, stop what is left (`"${CLAUDE_PLUGIN_ROOT}/scripts/council.sh" stop <dir>` when `<dir>` exists), pass on any `hub_stop of <agent> failed` line as in step 5, finish your own research and answer from it. Say plainly that the external agents didn't take part and why, and still write `<dir>/conclusion.md` when `<dir>` exists, then run `conclude` as in step 6.
