---
name: council
description: Asks a question to a council of Claude and the configured external agents (codex, agy and others), runs up to 3 rounds where each side reads the others' answers and argues, then gives one conclusion. Use when the user says "council", "ask the council", "ask codex and agy", "get a group opinion", "debate this" or "what do the other agents think".
argument-hint: "<question or research task>"
allowed-tools: Read, Write, Glob, Grep, Bash, WebSearch, WebFetch
---

# Council

Debate a question with the external agents and settle on one conclusion. This session is the `chair`: it takes part like the others and writes the conclusion. The council is one thread in this Rex tab's agent conversation: the agents run as interactive Hub runs, each round is one `ask` to them, and the conclusion is a `say`. Nothing is written to the repo.

The question is `$ARGUMENTS`. When it is empty, ask the user for it and stop.

Rules for the whole council:

- Talk to the agents only with `raptorpack ask`, never with `hub send`.
- Wait by request numbers, never with `raptorpack wait tN`.
- Write every text you send with the Write tool into `<dir>` (step 2), and pass it on standard input. Never put a prompt or an answer in a shell command.

## 1. Agents

- First agent: `${user_config.reviewer}`. An unfilled placeholder (it starts with a dollar sign) means `agy`.
- Second agent: `${user_config.third_opinion}`. Skip it when that is `off`, empty, an unfilled placeholder, or the same agent as the first.

Take `cursor`, from older settings, as `grok`. Keep only names from `agy`, `codex`, `claude`, `pi`, `opencode`, `grok`; tell the user about any other value and leave it out.

There are no external agents, so go to step 6, when:

- `${user_config.use_hub}` is `off` (an unfilled placeholder means `auto`). The council runs its agents only in Hub; it no longer runs their command lines.
- no agent is left.
- `command -v raptorpack` finds nothing.

## 2. Start

1. Make a folder for your texts: `mktemp -d /tmp/raptorpack-council.XXXXXX`. Call it `<dir>`.
2. Start each agent with Bash, without a task, where `<folder>` is the current working folder:
   `raptorpack hub run --mode interactive --cwd <folder> <agent>`
   Exit 0: a line such as `codex-k3n7q2xw4a (interactive, codex-2, minimized): running` gives its run ID first, then its name after the mode. Keep both. Any other exit code: tell the user which agent didn't start and why, and go on without it.
3. None started → step 6. Else tell the user in one line which agents run, with their IDs, and that `raptorpack hub stop <ID>` ends one if the council is cut off.

From now on, stop every run you started before you finish in any way (the conclusion, step 6, the user stops the council, an error): `raptorpack hub stop <ID>` for each. Stop only those runs. When a stop fails, give the user its ID and the error, so they can close it.

## 3. Rounds

At most 3 rounds. In round 1 everyone answers on their own. In rounds 2 and 3 everyone reads the last round's answers in the thread and argues.

For round `<N>`:

1. Write the round's text to `<dir>/round-<N>.md`:
   - Round 1: read `${CLAUDE_PLUGIN_ROOT}/skills/council/prompts/question.md` and replace `{{QUESTION}}` (the question, word for word) and `{{PROJECT}}` (the current working folder). Read `${CLAUDE_PLUGIN_ROOT}/skills/council/prompts/round-1.md` and replace `{{QUESTION}}` with that text.
   - Later rounds: read `${CLAUDE_PLUGIN_ROOT}/skills/council/prompts/round.md` and replace `{{N}}` (`<N>`), `{{LAST}}` (`<N-1>`) and `{{THREAD}}` (`<thread>`).
2. Ask with Bash, `run_in_background: true`. `<names>` are the agents' names, joined by commas.
   - Round 1: `raptorpack ask --wait 600 <names> - < <dir>/round-1.md`. Its first lines say `Asked in thread tN` and each request's number. That thread is the council's `<thread>`.
   - Later rounds, only the agents that answered round `<N-1>`: `raptorpack ask --thread <thread> --wait 600 <names> - < <dir>/round-<N>.md`
3. While it runs, do the round yourself and write your answer to `<dir>/chair-r<N>.md`. Its first line is `Round <N>, the chair's answer`.
   - Round 1: research the question yourself (code, docs, web). End with `STATUS: DONE`.
   - Later rounds: read every answer of round `<N-1>`, argue where you disagree, and change your mind where they convince you. End with `STATUS: AGREE`, or `STATUS: OPEN — <points>`.
4. When the ask has ended, handle it as step 4 says. Then post your answer, so the others can read it in the next round: `raptorpack say --thread <thread> - < <dir>/chair-r<N>.md`. A failed post doesn't stop the council.
5. Read every answer of this round. Then:
   - all, yours too, end with `STATUS: AGREE` → step 5.
   - no agent answered this round → step 5 when an agent answered an earlier round, else step 6.
   - after round 3 → step 5.
   - else the next round.

## 4. Waiting

The ask, and each `wait` below, prints each request's state and the answers. When it says the answers are too long, or the output is cut short, read each answer with `raptorpack read --request <number>`. Run every `wait` with `--wait 600` and `run_in_background: true`. Use at most 3 `wait` commands per round, then go on with the answers there are.

- **Exit 0:** all have answered.
- **Exit 3,** it ended early. For each agent without an answer:
  - `blocked until the user does something in its pane`, or `on hold until the user decides`: tell the user its name and to open it with `raptorpack hub toggle --open <ID>`.
  - `its agent isn't running`, `failed` or `expired`: leave it out from now on, and note the round for the conclusion.

  When the output says `Wait for the others with …`, run that `wait` command.
- **Exit 4,** the time is up: run `raptorpack hub read <ID>` for each agent without an answer. When its screen asks the user something, tell the user as for exit 3. Then run the `wait` command that the output names. When the time is up again in this round, go on without those agents.
- **Exit 1 or 2:** show the error. When it says that what was asked stays open, run the `wait` command it names, and never ask again. Else nothing was asked: go on as when no agent answered this round (step 3).

Before you go on, try once more each agent that waited for the user and whose request is still open: `raptorpack wait --wait 300 <number>`. When it ends with exit 3 again, it still waits: go on without it in this round.

## 5. Conclusion

Use every answer in the thread, also late ones, and those of agents that dropped out later.

1. Stop every run you started.
2. Write `<dir>/conclusion.md`:
   - the answer to the question;
   - what everyone agreed on;
   - open disagreements, with who held which view;
   - your verdict on them and why;
   - who dropped out, in which round and why (waits for the user, closed, no answer in time).
3. Post it: `raptorpack say --thread <thread> - < <dir>/conclusion.md`. When that fails, say so to the user.
4. Show the conclusion to the user, and say that the whole debate is thread `<thread>`, in the sidecar's CHAT box or with `raptorpack read --thread <thread>`.

## 6. Claude alone

When there are no external agents, or every agent dropped out before it answered a round:

1. Stop every run you started.
2. Research the question yourself and answer from that.
3. Say plainly that the external agents didn't take part, and why: `use_hub` is `off`, RaptorPack isn't installed, the agents didn't start (each one's reason), or they dropped out.
4. When there is a thread, post your answer there with `say`, as in step 5.

## Cases

How the steps go in each case:

- **All agree:** both agents start. Round 1 ends with exit 0, and you post your answer. In round 2 everyone ends with `STATUS: AGREE`. The conclusion goes to the thread with `say`, and both runs are stopped.
- **One blocked:** round 1 ends with exit 3, as `codex-2` waits for the user. The user is told to open it, and the `wait` for the others goes on. Then `codex-2` is tried once more. When it still waits, round 2 asks only the others, and the conclusion names it. Both runs are stopped.
- **One closed:** an agent's run ends, so its request fails and the wait ends with exit 3. It isn't asked again, its earlier answers still count, and the conclusion names it. The other agent goes on. At the end both runs get `hub stop`.
- **None started:** `use_hub` is `off`, RaptorPack isn't found, or every `hub run` fails. There is no thread: Claude answers alone and says why. When only some started, the council runs with those, the others are named at the start, and only the started runs are stopped.
