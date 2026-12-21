# raptorpack skill eval

**Points Claude at the right skill in one short line.** When your prompt
shares words with a skill's name and description, Claude gets a line like
"Skills that match this prompt: raptorpack:exec, deploy." When nothing
matches, it adds nothing.

**Try it:**

```sh
claude plugin marketplace add 'evgeny-golubev/raptorpack#v2'
claude plugin install raptorpack-skill-eval@raptorpack
```

Restart Claude Code or run `/reload-plugins`, then send a prompt that names
what a skill does.

Version 0.1.0. Requires Claude Code and `jq`.

**On this page:** [Install](#install) · [How it works](#how-it-works) ·
[Settings](#settings) · [Files](#files) · [Tests](#tests)

## Install

```sh
claude plugin marketplace add 'evgeny-golubev/raptorpack#v2'
claude plugin install raptorpack-skill-eval@raptorpack
```

It replaces the `skill-eval` plugin from `umputun-cc-thingz`. Remove that
one, so each prompt doesn't get two hints:

```sh
claude plugin uninstall skill-eval@umputun-cc-thingz
```

It was called `rex-skill-eval`, from the marketplace `rex-extensions`.
`raptorpack setup --only claude-plugin` removes the old marketplace, which
uninstalls its plugins, adds it again as `raptorpack`, and installs the plugins
you had under their new names, with their options.

## How it works

A `UserPromptSubmit` hook runs on every prompt.

1. **Index, once per session.** It reads the frontmatter `name` and
   `description` of every skill in:
   - `~/.claude/skills/*/SKILL.md`;
   - `.claude/skills/*/SKILL.md` in the project;
   - the installed version of each plugin, user-wide or installed for this
     project, named as `plugin:skill`.

   A skill's body is never read, so words in it don't match. Index files
   older than 3 days are removed when a new one is made.
2. **Match.** It counts the distinct words of 4 or more letters that the
   prompt shares with each skill, leaving out common words like "this" or
   "please".
3. **Name.** Skills that reach the [threshold](#settings) are named, at most
   3, best first.

Any error ends the hook quietly, so a prompt is never blocked.

## Settings

Change it in `/config`, under the plugin's options.

| Setting | Default | What it does |
| --- | --- | --- |
| `threshold` | `2` | How many prompt words a skill's name and description must share before it is named |

## Files

| Path | What it is |
| --- | --- |
| `.claude-plugin/plugin.json` | Manifest and the `threshold` setting |
| `hooks/hooks.json` | Registers the `UserPromptSubmit` hook |
| `hooks/match.sh` | Builds the index and prints the matches |
| `test.sh` | Tests for `match.sh` |

The session index is kept in the plugin's data folder as
`index-<session id>.tsv`.

## Tests

```sh
sh plugins/raptorpack-skill-eval/test.sh
```

It uses a made-up home folder, project and plugin cache, so your own skills
aren't read.
