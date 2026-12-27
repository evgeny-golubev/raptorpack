# Rex Flow

**From idea to release, with a second agent checking the work.** Brainstorm a
design, turn it into a plan, run the plan with parallel subagents, review a
PR and cut a release, or have a council of agents debate a question. Every
external review goes to the agent you pick (agy by default), in a Rex Hub
pane you can watch, and optionally to a second agent for a third opinion.

| Skill | Command | What it does |
| --- | --- | --- |
| [brainstorm](#brainstorm) | `/rex-flow:brainstorm <idea>` | Turns an idea into a design, one question at a time |
| [plan](#plan) | `/rex-flow:plan <task>` | Writes a plan in `docs/plans/` and has it reviewed |
| [exec](#exec) | `/rex-flow:exec [plan file]` | Runs the plan in waves of parallel workers, one commit per task, then reviews it |
| [review-pr](#review-pr) | `/rex-flow:review-pr <PR or issue> [quick]` | Reviews a PR or reads an issue, and drafts a comment in your voice |
| [release](#release) | `/rex-flow:release [patch\|minor\|major\|vX.Y.Z]` | Writes the changelog entry and publishes a GitHub release after you confirm |
| [council](#council) | `/rex-flow:council <question>` | Debates a question with the external agents for up to 3 rounds, then gives one conclusion |
| [rex-hub](#rex-hub) | `/rex-flow:rex-hub <task>` | Runs another coding agent in a minimized Rex Hub pane instead of a blind shell command |
| [rex-chat](#rex-chat) | `/rex-flow:rex-chat` | Talks with the other agents in the same Rex tab through the agents chat |

Claude also picks a skill by itself when your request fits, such as "let's
brainstorm", "execute the plan", "review pr 123" or "ask the council".

**Try it:**

```sh
claude plugin marketplace add 'https://github.com/evgeny-golubev/raptorpack.git#v1'
claude plugin install rex-flow@rex-extensions
```

Restart Claude Code or run `/reload-plugins`, then ask Claude
"brainstorm <your idea>".

Version 0.2.1. Requires Claude Code, `git`, `jq` and the CLI of your reviewer
agent. review-pr and release need [`gh`](https://cli.github.com), signed in.
Hub reviews and the rex-hub and rex-chat skills need Rex with the
[rex-flow](../../rex-flow/README.md) extension.

**On this page:** [Install](#install) · [Settings](#settings) ·
[Skills](#skills) · [External reviews](#external-reviews) ·
[Read-only rules](#read-only-rules-for-the-reviewer) · [Files](#files) ·
[Tests](#tests)

## Install

```sh
claude plugin marketplace add 'https://github.com/evgeny-golubev/raptorpack.git#v1'
claude plugin install rex-flow@rex-extensions
```

Restart Claude Code or run `/reload-plugins`.

### Replacing umputun's cc-thingz plugins

rex-flow replaces the `brainstorm`, `planning`, `release-tools` and `review`
plugins from `umputun-cc-thingz`. Remove the ones you have, so the same
requests don't start two skills:

```sh
claude plugin uninstall brainstorm@umputun-cc-thingz
claude plugin uninstall planning@umputun-cc-thingz
claude plugin uninstall release-tools@umputun-cc-thingz
claude plugin uninstall review@umputun-cc-thingz
```

Its `skill-eval` plugin is replaced by
[rex-skill-eval](../rex-skill-eval/README.md).

## Settings

Change them in `/config`, under the plugin's options.

| Setting | Values | Default | What it does |
| --- | --- | --- | --- |
| `reviewer` | `agy`, `codex`, `claude`, `pi`, `opencode`, `cursor` | `agy` | The agent that runs external reviews, and the first agent in a council |
| `third_opinion` | `off`, `agy`, `codex`, `claude`, `pi`, `opencode`, `cursor` | `off` | A second external agent that reviews alongside `reviewer`, at the same time, so you get three opinions with Claude's. It also joins councils |
| `use_hub` | `auto`, `on`, `off` | `auto` | `auto` uses a Hub pane when Hub is there, else the agent's CLI. `on` requires Hub. `off` always uses the CLI. Councils follow it too |

## Skills

### brainstorm

Asks one question per message until the idea is clear, then offers two or
three approaches with the one it recommends first. You can ask for a short
second opinion from the external reviewer. The design is shown in sections
of 200–300 words, each confirmed by you. At the end you pick: write a plan,
enter plan mode, or start now.

### plan

Reads the request and any brainstorm handoff, looks at the code, and asks
only what's still open. It writes `docs/plans/yyyymmdd-<name>.md` with tasks,
the files each one touches, what it depends on, and test steps. The plan is
reviewed by the `plan-reviewer` agent and the external reviewer at the same
time. You see what changed and what was rejected, then pick: execute now,
edit the plan, or stop. Only the plan file is committed.

### exec

Runs a plan's tasks with `task-worker` subagents. Tasks whose dependencies
are done and whose files don't overlap run in parallel, as one wave. Each
task that passes the tests is committed on its own as `<type>: <task title>`.
A failed task gets one retry; a second failure stops the run. Inside Rex,
the tests run in a split beside Claude that you can watch, zoomed in when
they fail.

On the default branch it first makes a branch named after the plan, or a
worktree if you ask for one. The plan's checkboxes are the only state:
run `/rex-flow:exec` again to pick up a stopped run.

After the tasks, four review phases run on `git diff <default>...HEAD`:

1. **Comprehensive:** five `reviewer` agents (quality, implementation,
   testing, simplification, documentation) and the external review, then a
   `fixer` and up to 3 critical re-checks.
2. **Smells:** one reviewer for code smells.
3. **External adversarial:** the external review alone, up to 3 loops.
4. **Critical:** two reviewers, one pass.

The `fixer` checks each finding, fixes the real ones and commits them as
`fix: <what>`. At the end the plan moves to `docs/plans/completed/`, and you
get a summary of commits, findings, and anything left open. exec never
pushes or opens a PR.

### review-pr

Takes a PR or issue number or URL. A small PR (under about 150 changed
lines), a PR from another repo, or `quick` gets a quick review in the
session. A larger one is checked out in a temporary worktree under `/tmp`,
so your checkout stays as it is, and reviewed by `reviewer` agents and the
external reviewer at once. False findings are dropped, with a reason shown to
you.

The draft follows `~/.agents/rules/pr-reviews.md` and "Code review style" in
`~/.claude/CLAUDE.md` when you have them. Nothing is posted until you pick
Post as comment, Request changes or Approve (Post for an issue). The
worktree, branch and temporary files are always removed.

### release

Checks that `gh` is signed in, you're on the default branch, the tree is
clean and nothing is waiting to be pulled. It picks the next version from
the commits since the last tag (`feat` → minor, otherwise patch; it asks on
breaking changes), or takes yours. It writes the `CHANGELOG.md` entry in the
file's own style and commits it, then shows the notes. Only after you pick
Publish does it push, tag and run `gh release create`. It never moves a tag
or force-pushes.

Ask "what changed since the last release" to only see the commits.

### council

Asks any question or research task to Claude and the external agents at
once. The agents are `reviewer` and, when it is set to another agent,
`third_opinion`. Claude is the chair: it researches the question itself
while the agents do the same, read-only.

- **Round 1:** everyone writes their own answer.
- **Rounds 2 and 3:** everyone reads the others' last answers, argues where
  they disagree and changes their mind where convinced. Each answer ends
  with `STATUS: AGREE` or `STATUS: OPEN — <points>`.
- It stops when everyone agrees, and always after round 3.

You get one conclusion in your Claude session: the answer, what everyone
agreed on, open disagreements with who held which view, Claude's verdict, and
who dropped out. The whole record (question, every round of every agent,
conclusion) stays in `/tmp/rex-flow-council-<slug>.XXXXXX`, whose path
Claude shows. Nothing is written to the repo.

With Hub (see `use_hub`), each agent runs as a live session in the
sidecar's **Session → AGENTS** box, where you can watch it or step in. Without
Hub, each round runs the agent's CLI once on the same files. When an agent
can't write its answer file (`codex exec`, `cursor-agent --mode ask`, or
`agy -p` and `claude -p` under the read-only rules below),
[`scripts/council.sh`](scripts/council.sh) keeps what it prints as its
answer.

**Over the agents chat.** Hub agents that join the tab's
[agents chat](../../rex-flow/README.md#the-agents-chat) get each round as one
chat discussion, all in one thread, and reply there. Claude posts its own
answers to the thread too. [`scripts/council.sh`](scripts/council.sh) copies
each Hub reply to the round's answer file, `<agent>-rN.md`, so `STATUS` lines
work as before, and posts each CLI agent's answer once as a note from
`<agent>-cli`, so everyone in the thread sees every answer. A Hub agent
that wrote its answer file but never replied gets the same note. At the end,
`council.sh conclude` posts the conclusion to the thread. You can follow the
whole debate in the sidecar's CHAT box or the Agent Dashboard. When the chat
isn't running, Hub agents get each round typed in with `hub_send`, and a
council without Hub agents runs without the chat.

A round waits up to 600 seconds (`COUNCIL_TIMEOUT`), checking every 5
seconds (`COUNCIL_POLL`). A Hub agent that tells Rex it waits for you, such
as Claude Code on a permission prompt, is reported at once: Claude reads its
screen and tells you which session to open, then waits for the rest. When an
agent times out in Hub, Claude reads its screen and asks you to answer any
prompt there; otherwise it nudges the agent once. One that times out again or dies is left out. When no agent
takes part, Claude answers from its own research and says so.

With Hub, the first council in a folder codex, Claude or Cursor doesn't
trust yet stops on that agent's folder-trust question. Open its session in
**Session → AGENTS** and answer once; the agent saves it. Codex and Cursor
don't tell Rex they wait, so for them the round waits the full timeout
before Claude reads the screen and tells you.

### rex-hub

When you ask Claude to consult or hand work to another agent ("ask codex to
review this"), it starts that agent through Rex Hub (`rex do hub_run`,
`hub_send`, `hub_read`, `hub_stop`) and reads its answer. A model or extra
CLI options you ask for go in as `model=` and `args=`. Its own subagents
still run the usual way. When you want an agent to stay beside you, it starts
a `partner`, and it docks or floats it with `hub_dock` and `hub_float` when
you ask. Interactive and partner runs join the agents chat, and Claude talks
to them there. It needs the rex-flow extension in `init.lua`.

For the [Antigravity CLI](https://github.com/google-antigravity/antigravity-cli)
(`agy`), link the skill folder:

```sh
mkdir -p ~/.gemini/config/skills
ln -s ~/.config/rex/extensions/plugins/rex-flow/skills/rex-hub ~/.gemini/config/skills/rex-hub
```

### rex-chat

Teaches the agent the tab's
[agents chat](../../rex-flow/README.md#the-agents-chat): who's in it
(`chat who`), how to start a task or a discussion, reply and leave a note
(`chat post`), and how to read a thread or wait for an answer (`chat read`,
`chat wait`). When a `[chat m42 · from claude-1 · you are codex-2] …` line is
typed into its pane, the agent reads the thread, does what it asks and
replies. It always calls the command by its full path,
`~/.config/rex/extensions/rex-flow/chat`. It needs the rex-flow extension in
`init.lua`. For agy, link its folder like the rex-hub skill's:

```sh
ln -s ~/.config/rex/extensions/plugins/rex-flow/skills/rex-chat ~/.gemini/config/skills/rex-chat
```

## External reviews

Every review skill reaches the reviewer through one script,
[`scripts/review-with.sh`](scripts/review-with.sh). The prompt names the diff
command (`git diff <base>...HEAD`) instead of pasting the diff, and the
reviewer reads the code itself.

- **In Rex with rex-flow:** the review runs in a minimized Hub pane, shown in
  the sidecar's **Session → AGENTS** box, where you can open, watch or stop it.
  With `use_hub=auto`, Hub is used when `REX_BLOCK` is set and
  `rex do hub_status` answers. A failed or stopped Hub run falls back to the
  CLI once.
- **Elsewhere, or with `use_hub=off`:** the agent's CLI in print mode:
  `agy -p`, `codex exec`, `claude -p`, `pi -p`, `opencode run` or
  `cursor-agent -p --trust --mode ask`.

With Hub, `review-with.sh` waits for the run with `rex wait` instead of
polling it.

**Third opinion.** With `third_opinion` set to an agent other than
`reviewer`, each skill runs the script twice at once, once per agent, and
merges the findings. In exec's adversarial phase both run each loop, and it
stops when neither finds anything CRITICAL or MAJOR. A run that fails is
reported with its agent's name; the other still counts.

A review times out after 900 seconds (`REVIEW_TIMEOUT`). With
`use_hub=auto`, the CLI fallback gets its own 900 seconds, so a Hub run that
fails late can make a review take up to twice that. A review that didn't run is reported
as "External review didn't run: <reason>" and is never counted as clean.
The skill goes on with Claude's reviews.

| Exit | Meaning |
| --- | --- |
| 0 | Review printed |
| 1 | Wrong arguments, a `REVIEW_TIMEOUT` that isn't whole seconds, or the prompt file can't be read |
| 2 | The agent isn't installed, or isn't one of the six (`cursor` must be installed as `cursor-agent`) |
| 3 | Hub failed with `use_hub=on` |
| 4 | Timed out |
| 5 | The agent failed, gave empty output, or gave no `CRITICAL`, `MAJOR`, `MINOR` or `NO ISSUES FOUND` |

The reason goes to stderr as `review-with: <reason>`, with the agent's last
error line.

## Read-only rules for the reviewer

In print mode nobody is there to approve a tool call, so the reviewer needs
rules that let it read the repo. Give it read-only commands only.

**agy** runs with `~/.gemini/antigravity-cli/settings.json`. Add rules to
`permissions.allow` there; `command(<prefix>)` allows commands that start
with that prefix. For example:

```json
"permissions": {
  "allow": [
    "read_file(*)",
    "command(git diff)",
    "command(git log)",
    "command(git show)",
    "command(cat)",
    "command(rg)"
  ],
  "deny": ["write_file(*)"]
}
```

See agy's docs for the full rule syntax.

**codex:** `codex exec` runs in a read-only sandbox by default. Nothing to
add.

**claude:** `claude -p` only runs the tools your settings allow. Add the
read commands to `permissions.allow` in `~/.claude/settings.json`, for
example `"Bash(git diff:*)"`, `"Bash(git log:*)"`, `"Bash(git show:*)"` and
`"Bash(rg:*)"`. `Read`, `Grep` and `Glob` don't need a rule.

**cursor:** a review runs `cursor-agent -p --trust --mode ask`, through Hub
(`readonly=true`) or the command line. `--mode ask` keeps it read-only.
`--trust` is needed for a headless run and trusts the folder without asking;
the run is on your own checkout. Cursor's `-p` can leave a
`worker-server` process running after it ends; that's Cursor's own
behaviour.

**pi** and **opencode:** set read-only access the way each agent's own docs
describe.

**Council agents in Hub** run as live sessions, not in print mode, and must be
allowed to write their one answer file in the council's `/tmp` folder. In the
agents chat they also post it with
`~/.config/rex/extensions/rex-flow/chat post`, so allow that command too.

## Files

| Path | What it is |
| --- | --- |
| `.claude-plugin/plugin.json` | Manifest and the `reviewer`, `third_opinion` and `use_hub` settings |
| `skills/<name>/SKILL.md` | The skills |
| `skills/plan/prompts/plan-review.md` | External prompt for plan reviews |
| `skills/exec/prompts/external-review.md` | External prompt for exec reviews |
| `skills/review-pr/prompts/external-review.md` | External prompt for PR reviews |
| `skills/council/prompts/*.md` | Council templates: the question, round 1, and rounds 2 and 3 |
| `agents/task-worker.md` | Does one plan task, with tests; never commits |
| `agents/reviewer.md` | Read-only review of a diff for one focus |
| `agents/plan-reviewer.md` | Read-only review of a plan |
| `agents/fixer.md` | Checks findings, fixes the real ones |
| `references/focus/*.md` | One checklist per focus: quality, implementation, testing, simplification, documentation, smells, critical |
| `scripts/review-with.sh` | Runs one external review through Hub or the CLI |
| `scripts/council.sh` | Starts, messages, waits for and stops a council's agents through Hub, the agents chat or the CLI, and posts the conclusion to the chat (`conclude`) |
| `test.sh` | Tests for `review-with.sh`, and checks that the commands and actions the skills name exist |
| `test-council.sh` | Tests for `council.sh` |

## Tests

```sh
sh plugins/rex-flow/test.sh
sh plugins/rex-flow/test-council.sh
```

Both put fake `rex` and agent commands on `PATH`, so no agent or Hub run
starts.
