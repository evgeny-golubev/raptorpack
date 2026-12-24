# RaptorPack 2.5, stage 7: Docs, pictures and release preparation

**Base commit:** 98b8bc1

## Overview

- Make 2.5.0 ready to publish: every page a user or developer reads describes 2.5, the pictures show the Lua panels, the changelog has one entry for users, and the release build is checked.
- Fix the one finding that the last stage 6 review left.
- Nothing is pushed, tagged, published or merged, and the user's own Rex, HOME and agents aren't touched. Those steps are listed under "After this plan" and need the user's OK, one by one.

## Context

- Branch `v2`, worktree `/Users/evgeny.golubev/Sites/utils/raptorpack-hybrid`, 346 commits ahead of `origin/v2`. `main` is 1.x in Lua, and v1.10.0 is GitHub's latest release. v2.0.0 is a pre-release. RaptorPack 3 was never released.
- `README.md` (644 lines) is 2.0's text with a "2.5 is in progress" note. Wrong in it: Rex Server 1.0.2, `~/.config/rex/raptorpack.lua`, the `plugin-*` items, `raptorpack plugin …`, `raptorpack strip …`, `plugin call tasks`, custom plugins, "rex-resume is gone", "setup never runs `rex config reload`", the marketplace from GitHub, "close the sidecars after an update", `internal/plugins/pond/outfits.go`, the palette names of the pond, and all of "Reading the crabs": 2.5's pond draws only the tab's agents and the shown one's running subagents.
- `docs/raptorpack/plugins.md` (677 lines) describes 2.0's plugin protocol, which 2.5 doesn't have. No stage brings it back.
- `docs/raptorpack/design.md` (2,585 lines) is titled "RaptorPack 2.0.0 design", with 2.5's stages in front of 2.0's text.
- `CHANGELOG.md` has seven stage entries under "v2.5.0 — unreleased", with test details.
- Pictures: `docs/header.png` is fine. `sidecar.png`, `pond.png`, `dashboard.png` and `reminders.png` came from 2.0's Go panes. `tools/ans2html.py` reads `internal/plugins/pond/glyphs.go`, which is gone.
- What pictures can use: `testdata/snap/*.json` with made-up data, the blocks drawn from them on a throwaway Rex Server (`tools/test-server.sh` does that for its goldens, with `RAPTORPACK_TEST_CLOCK`), and `rex capture --format=html`. That keeps RGB colours, but palette colours are `var(--vt-palette-N)` without a definition, and the page has no background or font. Playwright's headless Chromium is in `~/Library/Caches/ms-playwright`, and Pillow is installed.
- `goreleaser` is installed. `make check-release` and `make snapshot` publish nothing.

## Approach

1. **Docs say what the code does.** Each writer checks commands, item ids, settings, palette titles, paths and messages against the code or `go run ./cmd/raptorpack help`, never against the plans. Plain, natural English, short sentences. "Rex Server 1.1 or later" for the requirement, "RaptorPack" in prose, lowercase in commands.
2. **README keeps its structure and voice.** It is shortened where 2.5 is simpler. Readers: someone new, someone on 1.x, someone on 2.0, and someone who runs a RaptorPack 3 checkout (one short paragraph, since it was never released). rex-resume gets a section, taken from its 1.x README text and what 2.5's settings do.
3. **Custom plugins are gone, and the docs say so.** `docs/raptorpack/plugins.md` is deleted. The README and the changelog say that 2.0's own plugins don't run in 2.5, that their files stay, and link 2.0's page at the tag `v2.0.0`.
4. **`design.md` becomes "RaptorPack design".** The 2.5 part stays in front. Sections that only describe removed things (the Go panes, the plugin protocol, strips, trial panes) go, or shrink to a line. Sections that still hold stay. No rewrite beyond that.
5. **One changelog entry for 2.5.0**, for users: what's new from 2.0, what changed, what's gone, how to move from 1.x, 2.0 and RaptorPack 3. Stage headings and test lists go: git has them. The date stays "unreleased" until the day.
6. **Pictures come from a script,** `tools/pictures.sh`: throwaway Rex Server, made-up snapshots, fixed clock, a wide enough pane per picture, `rex capture --format=html`, headless Chromium, crop. It sources `testlib.sh`, so all its guards hold. No daemon, no provider and no agent runs. The Reminders picture is drawn from a snapshot and a stub `raptorpack` that prints made-up Reminders tasks, as `smoke_fed_tasks_tab` in `tools/test-server.sh` does for Google's, and never asks Apple. Fonts lack the pond's 2 × 4 glyphs, so they are drawn as SVG, from `M.glyphs` in `lua/raptorpack/pond_sprites.lua`. The script writes into a folder that is given, and the pictures in `docs/` are replaced only after they were looked at.
7. **The finding of stage 6:** uninstall leaves the Claude Code plugin when only 2.0's list names it and its marketplace is a folder, the same rule that setup follows.
8. **Release steps** in `developing.md` are rewritten for 2.5.0 on the branch `v2`: what is one-time and done, what to check, tag, publish, tap, check, and only then the question of `main`. Whether `main` moves to 2.5 is the maintainer's choice and is written as such. Whether 2.5.0 is GitHub's latest release isn't a free choice: `raptorpack update` reads `releases/latest/download/checksums.txt`, which v1.10.0 doesn't have, so it fails until a RaptorPack release is the latest. goreleaser's `prerelease: auto` publishes the tag `v2.5.0` as a normal release. The steps say so, with the command for a pre-release and what it costs: 2.0.0 and 2.5.0 users then update with `brew upgrade` only.

## Testing

```sh
make check STYLUA=~/.rokit/tool-storage/johnnymorganz/stylua/2.6.0/stylua
make check-server && make check-e2e && make check-setup
make check-release
make check-isolated
```

- Docs: a script checks relative links and anchors in every Markdown file of the repository outside `docs/plans`, the changelog included. More checks run over the README and the guides, without the changelog: every `raptorpack <verb>` names a command of `commands()`, every setup item id exists, every settings key exists, and every palette title is in the Lua. They are Go tests, so the docs can't drift again.
- The rules of the earlier stages hold: nothing reaches the real HOME, Rex, agents, `claude`, brew, GitHub, Google or Apple.

## Tasks

### Task 1: Uninstall leaves a plugin from the user's folder

**Files:**
- Modify: `internal/setup/run.go`, `internal/setup/claudeplugin.go`, `internal/setup/claudeplugin_test.go`, `docs/raptorpack/design.md`

**Depends on:** none

- [x] In `leaveV3`: when `Marketplace` and `ClaudeFolder` are empty and the `raptorpack` marketplace is a folder that isn't ours, the plugin stays, the item leaves the list, and the text names the folder and the command that removes the plugin.
- [x] Test: 2.0's record, a folder source and no entry in `setup.json`, `uninstall --yes` without a setup before it; the same after a setup that was killed before it first saved the record. 2.0's GitHub source is still removed.
- [x] `go test -race ./internal/setup/... ./internal/cli/...`, golangci-lint.

### Task 2: The script for the pictures

**Files:**
- Create: `tools/pictures.sh`
- Modify: `tools/crop.py`, `Makefile`, `testdata/README.md` if there is one
- Replace: `tools/ans2html.py` with `tools/pictures.py`
- Create: `testdata/pictures/*.json` where the snapshots in `testdata/snap` don't show enough

**Depends on:** none

- [x] `make pictures OUT=<folder>` draws `sidecar.png` (Session and Changes side by side), `dashboard.png`, `pond.png` and `reminders.png` as Approach 6 says, at 2x. What each shows, in 2.5's own boxes: the sidecar's Session with three members, CHAT with a held request, the main box, GATE, AGENTS with own subagents and a Hub run, the last turn and LOG; the Dashboard with TABS, cards, CHAT and LAST ACTIVITY; the pond with four agents and two subagents; Reminders with Today and Coming up. The worker reports an alt text for each.
- [x] The HTML gets a style with the 256 palette colours (`xterm()` in `ans2html.py` has them), background, text colour, font and line height.
- [x] Chromium's path and Pillow's folder are found before `testlib.sh` changes `HOME`, and only those two are passed on. Chromium runs with a profile under `$N`.
- [x] The dead `go vet -tags pictures` line leaves the Makefile.
- [x] The guards of `testlib.sh` hold: `no_real_agents` before and after, a fixed PATH with stubs only, and nothing asks Google or Apple. Without Chromium or Pillow it says what is missing and exits 1.
- [x] No name, path, account or text of the user in a picture. The made-up data are the fixtures'.
- [x] Two runs give the same pixels. The pond moves every 0.25 s, so its frame is chosen: captured until it equals one named tick. `shellcheck -x` is clean.
- [x] The worker looks at each picture (Read shows it) and corrects cut-off text, missing glyphs and wrong colours.

### Task 3: README, from the top to Hub

**Files:**
- Modify: `README.md` (from the top to the end of "Hub")

**Depends on:** none

- [x] The notices: 2.5 needs Rex Server 1.1 or later. The in-progress note goes. What a user on 1.x sees first is one short paragraph with a link.
- [x] Install, First run (the item table from the code, `rex config reload` is setup's job now, the command link, `--dry-run`, `--only`), The sidecar (boxes, keys, tabs and folding as the Lua has them), Tabs instead of Plugins, Crab pond, rex-resume as "After a restart of Rex Server", Talking, Hub.
- [x] "Custom plugins" as Approach 3 says, in two or three sentences.
- [x] "Reading the crabs" is written from `pond_scene.lua` and `pond_draw.lua`.

### Task 4: README, from the Dashboard to the end

**Files:**
- Modify: `README.md` (from "Agent Dashboard" to the end, and the Contents line)

**Depends on:** Task 3

- [x] Agent Dashboard, Tasks and Reminders (`raptorpack tasks`), Settings, Claude Code plugins from the binary's own marketplace, Coming from 1.x, Coming from 2.0, Coming from a RaptorPack 3 checkout, Update, Troubleshooting, Privacy, Uninstall (what stays, `--purge`), Repository layout, Tests.
- [x] Update and Coming from 2.0 are true today and after the release (Approach 8): `brew upgrade raptorpack`, then `raptorpack update`.
- [x] Staying on 1.x: true for `main` as it is today, and for a `main` that has 2.5.
- [x] Links and anchors resolve.

### Task 5: The other guides

**Files:**
- Delete: `docs/raptorpack/plugins.md`
- Modify: `docs/raptorpack/design.md`, `docs/raptorpack/tasks.md`, `docs/raptorpack/hook-checks.md`, `agents/README.md`, `plugins/raptorpack/README.md`, `plugins/raptorpack-task-list/README.md`, `plugins/raptorpack-skill-eval/README.md`, `plugins/raptorpack-skill-eval/.claude-plugin/plugin.json`

**Depends on:** Task 1

- [x] `design.md` as Approach 4 says. Nothing in it links to `plugins.md`.
- [x] `agents/README.md`, `tasks.md` and the plugins' READMEs: commands, paths, versions and names are 2.5's.
- [x] `raptorpack-skill-eval` goes from 0.1.0 to 0.1.1 if its files differ from the tag `v2.0.0`. The other two were raised already (1.2.0, which `internal/setup/claudeplugin.go` also names, and 1.1.0) and stay.
- [x] Links resolve, and `plugins/raptorpack/test.sh` passes.

### Task 6: Changelog

**Files:**
- Modify: `CHANGELOG.md`

**Depends on:** Task 4, Task 5

- [ ] One v2.5.0 entry as Approach 5 says, in the style of v2.0.0's. Entries below it stay as they are, except that v2.0.0-beta.2's link to `plugins.md` goes to that page at the tag `v2.0.0`.
- [ ] Known limits, briefly: custom plugins are gone, Rex needs a reload for what, and the open points that a user can meet (a hand-opened sidecar with auto-show off closes after a Rex restart; a daemon restart within 5 minutes of a Rex restart forgets commands not typed yet).

### Task 7: Developing and releasing

**Files:**
- Modify: `docs/raptorpack/developing.md`

**Depends on:** Task 2, Task 5

- [ ] "Pictures": `make pictures`, what it needs, how to change a picture.
- [ ] "Making a release" as Approach 8 says, each step with its command and who must agree. The betas' one-time steps shrink to a line.
- [ ] The trial of a release candidate in the maintainer's own Rex: `raptorpack setup --dry-run` first, what to back up, the switch, what to look at, and the way back to RaptorPack 3 or 2.0.
- [ ] The by-hand check of the real `claude plugin` in a throwaway `HOME` and `CLAUDE_CONFIG_DIR`: a fresh install; replacing a checkout's marketplace that has options, a disabled plugin and a second plugin; uninstall gives them back; a stopped uninstall followed by setup. For each, the assumption about the real `claude` that it proves (the six in the last stage 6 review).

### Task 8: A test that keeps the README true

**Files:**
- Create: `internal/setup/docs_test.go` (item ids, which only that package knows in full), `internal/cli/docs_test.go` (the rest)
- Modify: the docs that it finds wrong: `README.md`, `docs/raptorpack/*.md`, `agents/README.md`, `plugins/*/README.md`, `CHANGELOG.md` (links only)

**Depends on:** Task 4, Task 5, Task 6, Task 7

- [ ] The checks from Testing: commands, item ids, settings keys, palette titles, in `README.md`, `docs/raptorpack/*.md`, `agents/README.md` and the plugins' READMEs, and links with anchors there and in `CHANGELOG.md`. Text that is marked as about 2.0 or 1.x may name old things: keep the marking simple, such as a heading or a short list in the test.
- [ ] It fails for a made-up wrong name of each kind (seen once, not kept as a test of the test).
- [ ] What it finds in the docs is corrected.

### Task 9: New pictures in the README

**Files:**
- Modify: `docs/sidecar.png`, `docs/dashboard.png`, `docs/pond.png`, `docs/reminders.png`, `README.md` (the pictures' alt texts and what the text says about them)

**Depends on:** Task 2, Task 8

- [ ] `make pictures` into a scratch folder. Each picture is looked at, compared with the README's text and alt text, and copied to `docs/`.
- [ ] Each file is under 700 KB.

### Task 10: Verify acceptance criteria

**Files:** none (read and run only)

**Depends on:** Task 1, Task 2, Task 3, Task 4, Task 5, Task 6, Task 7, Task 8, Task 9

- [ ] All commands from Testing are green.
- [ ] `git grep -n '1\.0\.2\|plugin-changes\|plugin-pond\|raptorpack plugin \|raptorpack strip\|raptorpack\.lua' -- README.md docs/raptorpack agents plugins` shows only what is about 2.0 or older.
- [ ] A build with the version 2.5.0, in a throwaway clone (`go build -ldflags "-X github.com/evgeny-golubev/raptorpack/internal/version.Version=2.5.0"`, never a tag in this repository): `version`, `help`, and the README's First run, Update and Uninstall followed step by step in a throwaway HOME on a throwaway Rex Server, through the guards of `tools/test-setup.sh`. Stand-ins: the build itself for `brew install`, a server on 127.0.0.1 through the `releases` ldflag for `update`. `brew uninstall` is skipped.
- [ ] The user's real files have the sums of `/tmp/s6-real-before.txt`. Then that file goes. No `/tmp/r.*`, `/tmp/raptorpack-*` or `dist/` is left.

### Task 11: Update documentation

**Files:**
- Modify: `docs/raptorpack/design.md`

**Depends on:** Task 10

- [ ] "Stages" in `design.md`: stage 7 is done, and what is left is the release itself.

## After this plan (each step only with the user's OK)

1. The by-hand check of the real `claude plugin` in a throwaway HOME (Task 7 describes it).
2. The switch of the user's own Rex from RaptorPack 3 to 2.5, with `--dry-run` shown first, and a few days of use.
3. Push `v2`, tag `v2.5.0`, `goreleaser release --clean`, the Homebrew tap. As GitHub's latest release, which `raptorpack update` needs, or as a pre-release.
4. Whether `main` moves from 1.x to 2.5.
5. Announcements.
