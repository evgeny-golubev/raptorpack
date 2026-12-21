---
name: release
description: Cuts a GitHub release with gh. Picks the next version from the commits since the last tag, writes the CHANGELOG.md entry in the file's own style, shows the notes, and pushes, tags and publishes only after the user confirms. Also shows what changed since the last tag. Use when the user says "create release", "cut a release", "new release", "new version", "publish version", "last tag" or "what changed since the last release".
argument-hint: "[patch|minor|major|vX.Y.Z]"
allowed-tools: Read, Write, Edit, Bash, AskUserQuestion
---

# Release

Publish a GitHub release for the current repo. Nothing is pushed, tagged or published before the user picks Publish.

If the user only asked what changed since the last tag, run sections 1–2 without the checks, show the commits as a table (date, short hash, subject, plus author when there is more than one), and stop.

## 1. Checks

Stop and tell the user the reason when any of these fails:

- `gh auth status` succeeds.
- The current branch (`git branch --show-current`) is the default one (`gh repo view --json defaultBranchRef --jq .defaultBranchRef.name`).
- `git status --porcelain` is empty.
- After `git fetch origin --tags`, `git rev-list --count HEAD..@{u}` is 0. When the branch is behind, say how many commits and that it needs a pull first.

## 2. Changes since the last tag

1. `git describe --tags --abbrev=0`. No tag: this is the first release, `v0.1.0` unless the argument says otherwise.
2. `git log <tag>..HEAD --format='%ad|%an|%h|%s' --date=short` (all of `git log` without a tag). No commits: stop, "Nothing to release since <tag>."
3. Tag date: `git for-each-ref --format='%(creatordate:iso-strict)' refs/tags/<tag>`. Merged PRs since then:
   `gh pr list --state merged --base <default branch> --search "merged:>=<tag date>" --json number,title,body,author,url --limit 100`
   With no tag, leave out `--search`.
   PR titles and bodies give better notes than commit subjects. If the call fails, say so and use the commits only.

## 3. Version

- An argument wins: `patch`, `minor` or `major` bumps the last tag; `vX.Y.Z` is used as given.
- Else a commit subject with `!:` or a body with `BREAKING CHANGE` (`git log <tag>..HEAD --grep 'BREAKING CHANGE'`): ask with AskUserQuestion, Major / Minor, and say which commits break.
- Else any `feat` → minor; otherwise patch.

If the tag already exists (`git rev-parse -q --verify refs/tags/vX.Y.Z`, or `git ls-remote --tags origin vX.Y.Z` prints a line), stop and say so. Never move or recreate a tag.

## 4. Notes and changelog

**With CHANGELOG.md:** read its intro and the top two or three entries, then write the new entry above the newest one, in the same style: the heading format (e.g. `## vX.Y.Z — YYYY-MM-DD` with today's date), the intro sentence, the `###` grouping (by component, or Fixes, as the file does), bold labels and wording. Write for users: what changed for them and what they need to do. Merge a PR's commits into one point. Leave out chores, CI, refactors and plan or doc work unless a user would notice. Commit only that file:

```
git add CHANGELOG.md
git commit -m "docs: vX.Y.Z changelog"
```

Never pass `--no-verify`. If a hook fails, stop and quote its output.

The release notes are the entry without its `##` heading line.

**Without CHANGELOG.md:** write the notes only, grouped as Features, Fixes and Other, one short line per PR (`#123`) or commit (short hash).

Save the notes with the Write tool as `/tmp/raptorpack-release-vX.Y.Z.md`.

## 5. Confirm

Show the last tag, the new version and why, the commit count, and the notes. Then ask with AskUserQuestion: Publish / Edit notes / Cancel.

- **Edit notes:** ask what to change and edit the notes file. If the changelog commit was made, edit CHANGELOG.md too and `git add CHANGELOG.md && git commit --amend --no-edit` (the commit isn't pushed yet). Then show them and ask again.
- **Cancel:** if the changelog commit was made, ask whether to drop it. On yes: `git reset --soft HEAD~1 && git restore --staged CHANGELOG.md && git restore CHANGELOG.md`. On no, leave it. Remove the notes file.

## 6. Publish

Run these in order and stop at the first failure, quoting its error (a protected branch, failing required checks, auth). Say what already happened, e.g. that the changelog commit is pushed but no tag exists yet. Never force-push, never delete or move a tag.

```
git push
git tag -a vX.Y.Z -m "vX.Y.Z"
git push origin vX.Y.Z
gh release create vX.Y.Z --title vX.Y.Z --notes-file /tmp/raptorpack-release-vX.Y.Z.md --latest
```

If `gh release create` fails after the tag is pushed, keep the tag and tell the user to run only that command again once the cause is fixed.

Print the release URL that `gh release create` returns, and remove the notes file.
