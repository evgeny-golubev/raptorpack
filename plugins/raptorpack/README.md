# RaptorPack plugin for Claude Code

Brainstorm a design, turn it into a plan, run the plan with parallel
subagents, review a PR and cut a release, or have a council of agents debate a
question. Every external review goes to the agent you pick (agy by default),
in a pane of RaptorPack's Hub that you can watch. A second agent can review
too, for a third opinion.

| Skill | Command | What it does |
| --- | --- | --- |
| [brainstorm](#brainstorm) | `/raptorpack:brainstorm <idea>` | Turns an idea into a design, one question at a time |
| [plan](#plan) | `/raptorpack:plan <task>` | Writes a plan in `docs/plans/` and has it reviewed |
| [exec](#exec) | `/raptorpack:exec [plan file]` | Runs the plan in waves of parallel workers, one commit per task, then reviews it |
| [review-pr](#review-pr) | `/raptorpack:review-pr <PR or issue> [quick]` | Reviews a PR or reads an issue, and drafts a comment in your voice |
| [release](#release) | `/raptorpack:release [patch\|minor\|major\|vX.Y.Z]` | Writes the changelog entry and publishes a GitHub release after you confirm |
| [council](#council) | `/raptorpack:council <question>` | Debates a question with the external agents for up to 3 rounds, then gives one conclusion |
| [raptorpack-hub](#raptorpack-hub) | `/raptorpack:raptorpack-hub <task>` | Runs another coding agent in a minimized pane of RaptorPack's Hub instead of a blind shell command, and saves work for later as a routine |
| [raptorpack-chat](#raptorpack-chat) | `/raptorpack:raptorpack-chat` | Talks with the other agents in the same Rex tab through RaptorPack |

Claude also picks a skill by itself when your request fits, such as "let's
brainstorm", "execute the plan", "review pr 123" or "ask the council".

Version 1.3.0. Requires Claude Code, `git`, `jq` and the CLI of your reviewer
agent. review-pr and release also need [`gh`](https://cli.github.com), signed
in. Hub reviews, councils and the raptorpack-hub and raptorpack-chat skills
need Rex with RaptorPack.

**On this page:** [Install](#install) · [Settings](#settings) ·
[Skills](#skills) · [External reviews](#external-reviews) ·
[Read-only rules](#read-only-rules-for-the-reviewer) · [Files](#files) ·
[Tests](#tests)

## Install

```sh
raptorpack setup --only claude-plugin
```

The plugin comes with RaptorPack. Setup writes RaptorPack's plugins to
`~/.local/state/raptorpack/claude-plugins`, adds that folder to Claude Code as
the marketplace `raptorpack`, and installs or updates the plugin from it.
Restart Claude Code or run `/reload-plugins`, then ask Claude
"brainstorm <your idea>".

`raptorpack uninstall` removes the plugin again. The marketplace and its folder
go too, unless you installed another plugin from it.

### Renamed from rex-flow

The plugin was `rex-flow@rex-extensions` in 1.x and up to 2.0.0-beta.3, and
its skills were `/rex-flow:exec` and so on. `raptorpack setup --only claude-plugin` removes the
old marketplace, which uninstalls its plugins, adds RaptorPack's own as
`raptorpack`, and installs the plugins you had under their new names, with
their options.

### Replacing umputun's cc-thingz plugins

The plugin replaces the `brainstorm`, `planning`, `release-tools` and `review`
plugins from `umputun-cc-thingz`. Remove the ones you have, so the same
requests don't start two skills:

```sh
claude plugin uninstall brainstorm@umputun-cc-thingz
claude plugin uninstall planning@umputun-cc-thingz
claude plugin uninstall release-tools@umputun-cc-thingz
claude plugin uninstall review@umputun-cc-thingz
```

Its `skill-eval` plugin is replaced by
[raptorpack-skill-eval](../raptorpack-skill-eval/README.md).

## Settings

Change them in `/config`, under the plugin's options.

| Setting | Values | Default | What it does |
| --- | --- | --- | --- |
| `reviewer` | `agy`, `codex`, `claude`, `pi`, `opencode`, `cursor` | `agy` | The agent that runs external reviews, and the first agent in a council |
| `third_opinion` | `off`, `agy`, `codex`, `claude`, `pi`, `opencode`, `cursor` | `off` | A second external agent that reviews alongside `reviewer`, at the same time, so you get three opinions with Claude's. It also joins councils |
| `use_hub` | `auto`, `on`, `off` | `auto` | `auto` uses a Hub pane when Hub is available, and the agent's CLI otherwise. `on` requires Hub. `off` always uses the CLI. Councils run their agents only in Hub, so with `off` Claude answers a council alone |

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
run `/raptorpack:exec` again to pick up a stopped run.

After the tasks, four review phases run on `git diff <base>...HEAD`. `<base>`
is the commit on the plan's `**Base commit:**` line when it has one, such as
on a branch with earlier work, and else the default branch:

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
`~/.claude/CLAUDE.md` when you have them. A finding on a line the PR changes
also gets an inline comment for that line. Nothing is posted until you pick
Post as comment, Request changes or Approve (Post for an issue), and, when
there are inline comments, "Inline where possible" or "All in one comment".
Inline posts one review: a short summary, and each point on its line. The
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
who dropped out.

With RaptorPack, each agent runs as an interactive Hub run in a minimized float
of the tab, and the council is one thread of the tab's agent conversation. Each
round is one `raptorpack ask` to the agents, who answer it there, and Claude
posts its own answers and the conclusion with `raptorpack say`. Follow the
debate in the sidecar's CHAT box or the Agent Dashboard, or with
`raptorpack read --thread tN`. Nothing is written to the repo.

A round waits up to 600 seconds.

- If an agent waits for you, such as on a permission prompt or a folder-trust
  question, Claude names it and gives you the command that opens it,
  `raptorpack hub toggle --open <ID>`.
- An agent that closes is left out.
- At the end, Claude stops the runs it started, even when the council stops
  early.
- Codex and agy ask you before each `raptorpack` command, so a council with
  them waits for you in each round.

Without RaptorPack, or with `use_hub` set to `off`, there are no external
agents: Claude answers alone and says so. 1.x could also run a council through
the agents' command lines. That is gone.

### raptorpack-hub

When you ask Claude to consult or hand work to another agent ("ask codex to
review this"), it starts that agent with `raptorpack hub run` in a minimized
float of the tab, and reads its answer with `raptorpack hub read`. A model or
extra CLI options you ask for go in as `--model` and `--args`. Its own
subagents still run the usual way. When you want an agent to stay beside you,
it starts a `partner`, and docks or floats it with `raptorpack hub dock` and
`raptorpack hub float` when you ask. Interactive and partner runs join the
tab's agent conversation, and Claude talks to them there.

When you want work done later or again and again ("every weekday at 9, check
the dependencies with codex"), it saves a routine with `raptorpack routine add`.
The routine is off, and Claude gives you the command that switches it on.

`raptorpack setup` also copies the skill to Codex, agy, Pi, OpenCode and
Cursor, in the items `skills-<agent>`.

### raptorpack-chat

Teaches the agent the tab's agent conversation: who's in it
(`raptorpack who`), how to ask the others (`raptorpack ask`), answer a request
(`raptorpack answer`) and leave a note (`raptorpack say`), and how to read a
thread or wait for answers (`raptorpack read`, `raptorpack wait`). When
RaptorPack tells the agent that it has a request, the agent reads it, does
what it asks and answers. `raptorpack setup` copies it to the other agents
like the raptorpack-hub skill.

## External reviews

Every review skill reaches the reviewer through one script,
[`scripts/review-with.sh`](scripts/review-with.sh). The prompt names the diff
command (`git diff <base>...HEAD`) instead of pasting the diff, and the
reviewer reads the code itself.

- **In Rex with RaptorPack:** the review runs in a minimized Hub float, shown
  in the AGENTS box of the sidecar, where you can open, watch or stop it. With
  `use_hub=auto`, Hub is used when `REX_BLOCK` is set and
  `raptorpack hub status` answers. If a run fails, is stopped, or waits for
  you (such as on a permission prompt), it is stopped and counts as a Hub
  failure. Then `auto` runs the CLI once, and `on` exits with code 3.
  `use_hub=on` without RaptorPack exits with code 3 too.
- **Elsewhere, or with `use_hub=off`:** the review runs the agent's CLI in
  print mode: `agy -p`, `codex exec`, `claude -p`, `pi -p`, `opencode run` or
  `cursor-agent -p --trust --mode ask`.

With Hub, `review-with.sh` waits for the run with
`raptorpack hub read ID --wait <timeout+10>` instead of polling it, so that Hub
ends a late run as timed out first.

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
| 1 | Wrong arguments, a `REVIEW_TIMEOUT` that isn't whole seconds above 0, or the prompt file can't be read |
| 2 | The agent isn't installed, or isn't one of the six (`cursor` must be installed as `cursor-agent`) |
| 3 | Hub failed with `use_hub=on`, or `use_hub=on` without RaptorPack |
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
(`--readonly`) or the command line. `--mode ask` keeps it read-only.
`--trust` is needed for a headless run and trusts the folder without asking;
the run is on your own checkout. Cursor's `-p` can leave a
`worker-server` process running after it ends; that's Cursor's own
behaviour.

**pi** and **opencode:** set read-only access the way each agent's own docs
describe.

**Council agents** run as interactive Hub runs, not in print mode, and answer
with `raptorpack` commands, so allow `raptorpack` too, or answer each prompt.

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
| `test.sh` | Tests for `review-with.sh`, and checks that the `raptorpack` commands and options the skills name exist |

## Tests

```sh
sh plugins/raptorpack/test.sh
```

It needs Go, to build RaptorPack for its help, and `make check` runs it. It puts
fake `raptorpack`, `rex` and agent commands on `PATH`, so no agent or Hub run
starts.
