# RaptorPack 2.5 Stage 6: Setup, doctor, update and uninstall

**Base commit:** 4dc74d0

## Overview

Stages 1 to 5 made the Go daemon and the Lua blocks, but only a test harness loads them: `raptorpack setup` still installs the 2.0 Rex plugin. Stage 6 makes setup, doctor, update and uninstall work for the hybrid. It reuses the item engine in `internal/setup` and changes only what differs. What this stage adds:

- **Setup installs the Lua.** The Lua files are in the binary. Setup writes them to `~/.config/rex/extensions/raptorpack` and adds `require("extensions.raptorpack.config")` to Rex's `init.lua`. `setup --dev` links a checkout instead. A linked `extensions` folder (RaptorPack 3, or a 1.x checkout) is never written through: setup shows it, replaces the link with a real folder, and uninstall puts the link back.
- **The palette actions move into the Lua plugin**, with their 1.x names and keys (`rex do hub_run` and the others). `assets/rex/` goes away.
- **v3's safety rules**: items that need each other go together, setup takes over the parts that v3 installed, and Rex can load its configuration wherever setup or uninstall stops.
- **The skills and the Claude Code plugins are embedded**, from one marketplace called `raptorpack`.
- **One-time import** of v3's settings, task states and chats, and of 1.x's rex-resume settings, beside the 1.x import that exists.
- **doctor** asks for Rex Server 1.1 and checks the daemon, protocol, snapshots, hooks, links and the Lua version.
- **update** replaces the binary and the Lua together, restarts the daemon and the Lua plugin, and leaves Hub agents running.
- **The Homebrew package** is built and checked locally. Nothing is published.

The design is agreed and isn't reopened here. Not in this stage: publishing anything, the tap, tags, the README, the trial in the user's own Rex (all stage 7, with the user's OK), and deleting v3's or 1.x's files.

## Context

Go side (worktree `/Users/evgeny.golubev/Sites/utils/raptorpack-hybrid`, module `github.com/evgeny-golubev/raptorpack`)

- `internal/setup` (12.9k lines, half tests). `items.go`: item IDs, `Items(env)`, `Env{Paths, Binary, Getenv, Version}`. `item.go`: an `Item` has `change`s (`wholeFile`, `markedBlock`, `jsonEntries`) and a state (absent, current, outdated, edited, unavailable); `Plan` shows, `Apply` writes. `targets()` also removes recorded files that the item no longer wants. `record.go`: `installed.json` with `Files`, `Links`, `Folders`, `Programs`; `begin` saves the intent before a write, `done` after; `takeLock`.
- `edit.go`: `ReadFile` refuses a file behind a linked folder. Our markers are `-- raptorpack:begin` and `-- raptorpack:end`. `blockFind` calls any other line that holds them damaged, so it fails today on v3's `-- raptorpack 3: -- raptorpack:begin`.
- `rexplugin.go` writes `~/.config/rex/raptorpack.lua` from `assets.RexPlugin` and the block `require("raptorpack").setup{ bin = "…", v1_actions = true }`. `switch.go` marks 1.x lines with `-- raptorpack:off `, in two families: `familySwitch` and `familyPond`. `afterSwitch`, `switched()` and `usesV1` exist only to choose `v1_actions`. `pluginitem.go` has the `plugin-*` items.
- `run.go`: `Setup`, `Uninstall`, `review`, `choose`, `keepSwitch`, `findOwnFiles` (the names purge knows), `purge`. `import.go`: `findV1` reads, `copyV1` writes with `config.SetIfUnset` and `store.Import` (keys `ws/thread`, so a second import adds nothing).
- `claudeplugin.go` drives `claude plugin` from the state in Claude's own files, adds the marketplace from GitHub, and has the whole remove, save options, add, install move from `rex-extensions`.
- `update.go`: `var releases` (the GitHub URL), checksum, download, `runsAs`, `brewUpgrade`, `startRefresh` (the new binary runs `update --refresh` and gets the lock), `Refresh`. A build that isn't a release (`dev+…`) refuses to update. `binary.go`: `LastingPath`, `homebrewPrefix` (knows `Caskroom/raptorpack/<version>`).
- `doctor.go`: `NoInput` says "Update Rex Server to 1.0.2"; `askRex`, `checkDaemon`, `checkRex`. In a trial (`Paths.Moved()`, so `RAPTORPACK_HOME` is set) the Rex plugin can be installed today, and doctor only advises against it; `testenv.Isolate` sets `RAPTORPACK_HOME`, so nearly all setup tests run as trials.
- `internal/rex/types.go` has `Plugin` (~93) for `server.status`; `rextest.SetPlugins` sets it. No code calls `server.config_reload` or `server.plugin_restart` yet.
- `internal/daemon/daemon.go` writes `<state>/snap/bin` at start. `StopForUninstall` closes our blocks (stage 5).
- `plugins/raptorpack/embed.go` embeds two skills. `.claude-plugin/marketplace.json` names three plugins.
- `.goreleaser.yaml` builds two darwin archives, `checksums.txt` and a cask that removes the quarantine mark.

Lua side

- `lua/raptorpack/cli.lua`: `run` drops stdout, `json` takes only exit code 0, and the default limit is 10 s. The actions in `assets/rex` need stdout, `raptorpack hub`'s exit codes 3 and 4, and 25 s.
- `lua/raptorpack/config.lua` registers the plugin (it logs and returns without `rex.plugin`). `init.lua` runs `daemon --ensure`. `cli.lua` finds the binary: `$RAPTORPACK_BIN`, `<state>/snap/bin`, the login PATH.
- `assets/rex/raptorpack.lua` (660 lines) and `test.lua` (618): the actions `raptorpack_doctor`, `raptorpack_sidecar_toggle`, `raptorpack_sidecar_auto_show`, `raptorpack_pond_toggle`, `raptorpack_dashboard`, `raptorpack_dashboard_tab`, `raptorpack_hub_run|send|show|stop|dock|float`; with `v1_actions` also `rex_sidecar_toggle`, `rex_sidecar_auto_show`, `rex_sidecar_dashboard`, `hub_run|send|read|status|toggle|stop|dock|float` and their keys. They only run the CLI. `M.setup` starts the daemon with `detach = true`, which `init.lua`'s `--ensure` replaces.

References (read-only): `/Users/evgeny.golubev/Sites/utils/raptorpack3/raptorpack/setup_*.lua`

- Markers `-- >>> raptorpack 3 >>>` and `-- <<< raptorpack 3 <<<` around `require("extensions.raptorpack.config")`; off prefix `-- raptorpack 3: `; link backups `<name>.raptorpack-backup`.
- `<state>/setup.json`: `{version, items{id{path: part}}, backups{path: sum}}`. The checksum is two 32-bit hashes, printed `%08x%08x`: `a = (a*33 + c) % 2^32` from 5381, and `b = (b*131 + c) % 4294967291` from 0.
- `NEEDS`: the switches need `extensions-link` and `rex-plugin`, and `rex-plugin` needs `extensions-link`.
- Settings `settings.lua`: `auto_show`, `side`, `width`, `tabs`, `pond_auto_show`, `dashboard_open`. Task states `~/.config/raptorpack/tasks_state.json` and `reminders_state.json`.
- Chats `<state>/chat/{posts,requests,tabs}.jsonl`: append-only, and the last record of an `n` or `key` wins. A post has `n, thread, tab, kind (say|ask|answer|note), from{author, tab, name}, text, at, request, imported, part`. A thread that v3 imported has the part `v1/<ws>/<thread>` or `v2/<id>`.

The layout on the user's Mac (looked at read-only), which the tests copy into a temp HOME: `~/.config/rex/extensions` and `~/.local/bin/raptorpack` are links into the v3 checkout; both have a `.raptorpack-backup` link to an older checkout; `init.lua` holds `-- raptorpack:off` lines (2.0), `-- raptorpack 3: ` lines around the commented 2.0 block, v3's marked block, and `require("annorex").setup{}`, which is the user's own; `~/.config/rex/raptorpack.lua` (2.0) is still there, unedited; both `installed.json` (2.0) and `setup.json` (v3) exist.

`plugins/` in v2 and v3: the same `raptorpack` plugin 1.1.0 with the same commands, scripts and agents. v2 also has `raptorpack-task-list` 1.0.0 and `raptorpack-skill-eval`; v3 still has the 1.x names of those. Only a few lines of the chat and Hub skills differ. **v2's folder ships**, with v3's better lines where they are true in 2.5 (Task 7).

Throwaway checks for this plan (Rex Server 1.1.0-preview.2, API revision 64, own HOME and socket under `/tmp/r.*`, `REX_*` unset, stopped by its PID and removed):

- An action defined from `init.lua` can `require("extensions.raptorpack.cli")` and use `cli.json` and `rex.exec` through `rex do`. It gets `ctx.origin = "api"`, the block and the session.
- `server.plugin_restart {name = "raptorpack"}` runs the changed files of the plugin. `rex config reload` runs a changed `config.lua` again, and restarts the plugin.
- `server.status` lists the plugin as `{name, pid, version, restarts}`. When it can't load: `availability{reason: "plugin_failed", message}` and `last_error{message, plugin_message, at}`, with the Lua error in `plugin_message`. `version` is Rex's build, not ours.
- After the block leaves `init.lua` and a reload, the plugin is gone from `server.status`, and `plugin_restart` answers 404 `plugin_not_found`. A missing required module makes `rex config reload` fail with "the configuration has errors".
- A second `rex.action` with the same name only logs a warning and wins.
- `rex.exec.start(…, { detach = true })` was **not** refused when called through `rex do -e`. Earlier stages saw it refused in a block plugin. This plan doesn't use it anywhere.
- `goreleaser release --snapshot --clean` in a temp clone took 4 s and 42 MB; `ruby -c` accepts its cask, and the cask's two sums are those in `checksums.txt`.

Not checked, since it needs the real program: what `claude plugin marketplace add <folder>` does when a marketplace of that name is known from another source (Approach 9, decision 2).

## Approach

1. **One root `embed.go`** (package `raptorpack`) embeds `lua/raptorpack/*.lua`, `all:plugins` and `.claude-plugin/marketplace.json`, since go:embed can't reach upwards. `LuaFiles()` leaves out `test_*.lua`. `PluginFiles()` leaves out `test.sh`, `*.go`, `.DS_Store` and `*.tmp`. embed.FS loses file modes, so a file that starts with `#!` is written 0755.
2. **Item `rex-plugin`**: the Lua files in `~/.config/rex/extensions/raptorpack`, `version.lua` with the binary's version (`dev` in the checkout), and our marked block with the body `require("extensions.raptorpack.config")`. The recorded 2.0 file `~/.config/rex/raptorpack.lua` is no longer wanted, so `targets()` removes it, and asks when the user edited it. For each reason below the item is returned **without `changes`**, as `rexPlugin` does today for a `return`, so an installed 2.0 plugin isn't replaced either:
   - a trial (`RAPTORPACK_HOME` is set): Rex and its files belong to the normal install;
   - Rex Server answers with an API revision below 64. When no server answers, setup goes on and says that it couldn't check;
   - an `extensions/raptorpack` folder is there that no record lists: "move it away first";
   - `init.lua` returns early, or still loads another `extensions.X` from a linked folder after the switches, or a file that `init.lua` loads with `require`, itself or through another one, loads anything from it. Setup follows the `require`s of a string name below `~/.config/rex`, also through links, but not into `extensions`. The text names the file and line.
3. **A linked `extensions` folder.** The engine gets a folder-link step in front of the item's files:
   - The plan shows `Replace the link ~/.config/rex/extensions -> <target> with a folder`, and names the other Lua modules in the target, which Rex won't find until uninstall. The files are planned as if the link were gone, so nothing is read or written behind it.
   - The old target goes into `installed.json` first (`Replaced`, a map from the path to the link's target). Then a new folder is made beside it, the link is removed and the folder renamed into place. The next run finishes after a crash at any point. Just before the change it checks that the link still has the target that was shown.
   - v3's `.raptorpack-backup` links are never read, changed or removed.
   - A real `extensions` folder (a 1.x clone) stays, and only `raptorpack/` is added to it.
4. **Managed links.** A `change` can also be a link: a path and a target. The engine shows, judges, records, makes and removes it. An older link in its place is kept in `Replaced`, too. A link that the user changed since is Edited and never removed without asking. Two items use it:
   - **`setup --dev`** links `extensions/raptorpack` to `<checkout>/lua/raptorpack` in place of the files. The checkout is the one that the binary's real path `<checkout>/bin/raptorpack` belongs to; otherwise it is a usage error. Setup without `--dev` changes it back to files. Nothing is written in the checkout.
   - **Item `bin-link`**: `~/.local/bin/raptorpack` links to the lasting binary. It is offered when `raptorpack` on the login PATH isn't this binary, and is unavailable in a trial or when a regular file that isn't this binary is there. `LastingPath` sees through our own link, so the hooks' paths don't depend on how setup was called.
5. **Rex can load its configuration wherever setup or uninstall stops.** Every active `require` in `init.lua` has its module at each point between two writes:
   - Setup: the switches turn the old lines off; our block comes out when one is there and a Lua file, the dev link or 2.0's file will change; then the folder link, the files and the link; the block goes in; 2.0's file goes last.
   - Uninstall: the block comes out; our files go; the old link comes back; only then do the switches turn lines on.
   - When a step fails, what needs it isn't done (6). So a stop leaves Rex without RaptorPack at worst, and the next run finishes. Crash tests check this after every write with one helper, `wantLoadable`.
6. **Items that need each other.** `Item.Needs []string`. `rex-plugin` needs `switch-from-1x` and `switch-from-3` when those have lines to switch off, and each switch needs `rex-plugin`. A needed item must be current or chosen in the same run. Otherwise nothing is written and the text says `--only rex-plugin,switch-from-3`. In the dialog, a "no" to one also drops those that need it. When an item fails, nothing after it is applied. Uninstall works the other way round: the switches stay when `rex-plugin` stays or fails. This replaces `keepSwitch`.
7. **Switches.**
   - `switch-from-1x` also takes the rex-crab-pond line.
   - `switch-from-3` marks v3's `require("extensions.raptorpack.config")` line, which is outside our block, with `-- raptorpack:off `. v3's markers stay.
   - `blockFind` skips lines that start with `-- raptorpack 3: `.
   - **Lines that were off before 2.5 stay off.** `installed.json` gets `Format: 1`. When a record without it (2.0's) is loaded, its `Off` lines and `plugin-*` entries are dropped, so uninstall never turns those lines on. It lists them, with how to turn one on by hand. A marked line that no record lists is Current for the switch, not Edited.
   - **Uninstall decides before it writes.** The old link can come back when `extensions` holds nothing but our recorded files, our own backups and unfinished copies of them and a `.DS_Store`; those go with the folder. It comes back also when its target is gone, and then the lines stay off. If it can't, our plugin still goes, the folder and the `Replaced` entry stay, the switches stay off, and uninstall reports what is in the way as still installed (exit 1). A later uninstall finishes.
   - A line is only turned on when its module is there: `extensions.X` as `X.lua` or `X/init.lua` in the folder that will be at `extensions`. Otherwise it stays off and is named.
8. **Adopting v3's parts, per item, in setup only.** `Setup` reads v3's `setup.json` and gives each item the parts that match: a whole file with v3's sum, a hook, status line or skill whose command or content v3 recorded. Such a part counts as ours, so it is Outdated and not Edited, and `--yes` updates it. It gets into `installed.json` when that item is applied, as any other change; there is no flag. An item that isn't chosen, or gets a "no", is adoptable again next time. Uninstall, doctor, `update --refresh` and a trial never adopt. The two hash functions are ported with v3's own test values. A broken `setup.json` stops setup with its path and is never replaced; `setup.json` itself is never changed. Uninstall removes the adopted parts, so the text says to run v3's `raptorpack setup` to have them back.
9. **Claude Code plugins from the binary.** Setup writes the embedded marketplace to `paths.ClaudePlugins()` (`<state>/claude-plugins`) and runs `claude plugin marketplace add <that folder>`. The folder is written as `claude-plugins.new`; then the old one is renamed to `claude-plugins.old`, the new one into place, and the old one deleted. A run that finds the place empty finishes that. The plugin's version becomes 1.2.0. Unavailable in a trial.
   - **A `raptorpack` marketplace from another known source** (this repository on GitHub, or a folder whose `marketplace.json` has that name, as v3's checkout) is replaced: save the source, each plugin's options and whether it is enabled; remove; add ours; install the same plugins; restore options and enabled state. All of it is saved before `claude` runs, also for IDs that stay the same, which `claudeCarry` skips today.
   - **Unavailable, with the reason**, when a project or local scope uses the marketplace, since `remove` uninstalls there too, or when its source is unknown.
   - **Uninstall** removes the `raptorpack` plugin if setup installed it. While other plugins still use our marketplace, the marketplace and its folder stay, with `--purge` too, and the text names them. Otherwise it is removed, the earlier source is added back, and the `raptorpack` plugin that the user had from it is installed again, with its options and disabled state. What 2.0's own setup installed is ours, so neither its marketplace nor its plugin comes back. A marketplace from a folder is always the user's: 2.0 added one only when the user's old marketplace came from it. Before the record drops them, uninstall reads Claude's files once more, and fails when the marketplace or the plugin isn't back. The preview names what can't come back, with the commands. The options and the disabled state are saved in the record before the first `claude` command of a takeover, and again when an uninstall starts. Until setup or uninstall has finished, the next run of either takes the options and the disabled state from `settings.json` when they are there, else what is saved. `claude plugin install` enables the plugin, so once a stopped run has begun an install, "enabled" there doesn't count.
   - **Claude Code's folder** is recorded beside the earlier source. With another `CLAUDE_CONFIG_DIR`, the item is unavailable for setup and stays at uninstall, the text names the recorded folder and what to set, and neither the record nor the marketplace's folder goes. The record also stays when purge keeps the marketplace's folder.
   - A stub `claude` proves our side only. What the real `claude` does is a by-hand check in stage 7, before anything is published.
10. **`plugin-*` items go away.** The tabs and the pond are settings since stages 2b and 5. `setup --only plugin-changes` answers with `raptorpack settings set plugins.changes on`.
11. **Import.** It runs before the items, as now, and only fills what isn't set (`SetIfUnset`), so it happens once. Old files are only read. The texts name what is there, 1.x or RaptorPack 3.
    - v3's settings: `tabs`, `width`, `auto_show`, `pond_auto_show`, `dashboard_open`. `side` and unknown keys are listed as left out. The parser takes only a table of strings, numbers, booleans and string lists, and runs no Lua. `config.toml` wins, and the text lists the values that lost.
    - v3's crab pond was off by default. So with v3 there and neither file setting it, `pond.auto_show` becomes `false`.
    - v3's task states go to the task plugins' data folders when those have none, as 1.x's do.
    - v3's chats become closed threads (`store.OldTab`) with the key `v3/<thread>`. A thread with the part `v2/<id>` or `v1/<ws>/<thread>` that the store has already isn't copied again: only the posts without a `part`, said in RaptorPack 3, come in, as a thread `v3/<thread>` of their own. A `v2/<id>` thread is there when the store's thread with that number has a post of the same time. When the store doesn't have the thread, all of it comes in, from 1.x under 1.x's key `ws/thread`, so 1.x's import can't bring it twice.
    - rex-resume: 1.x is there (its folder, or a 1.x line in `init.lua`) but its line is missing or commented out by the user → `resume.enabled = false`. A line that is active, or that a switch marked off, leaves it on. Its `mode` goes to `resume.mode`.
    - 1.x's folder is looked for behind a `Replaced` link too.
12. **Setup and uninstall reload Rex themselves, after all their writes.** With a running server: `server.config_reload` when `init.lua` or the Lua files changed: `actions.lua` belongs to Rex's configuration, and the reload also restarts a plugin whose files changed. When nothing changed but `plugin.loaded` isn't the binary's version, `server.plugin_restart` comes before it. An error is shown with its text and gives exit 1, and nothing is undone. Setup writes `<state>/snap/bin` itself, before the reload, so the first load finds the binary. In a trial it does none of this. Only when no server answers does the text say to run `rex config reload`. That reload doesn't start a daemon that ended, since the plugin's files are the same: for one that isn't running or must restart, doctor names `raptorpack daemon --ensure`, after `daemon stop` if one runs.
13. **Lua version.** The plugin writes its `version.lua` value to `<state>/plugin.loaded` when it loads. doctor compares it with `version.Version`, so without the commit: a dev build and a dev link both say `dev`. The files on disk are the item's own state.
14. **update.** Unchanged up to the new binary's `update --refresh`. That one refreshes the items that are on (so also the Lua, and 2.0's Rex plugin to the new one), replaces the daemon, then reloads as in 12.
    - The Rex plugin stays as it is, and the text says why, when the server is older than 1.1, or when it needs a switch that isn't on (2.0 beside an active 1.x line). Then the text names the `setup --only …` command. The daemon is replaced all the same.
    - Hub agents are Rex panes and not the daemon's children, so they keep running. Homebrew installs go through `brew upgrade`, as today.
15. **Purge deletes only files that 2.5 or 2.0 made.** The folder `<state>/hub` is shared with v3, whose files have the same names. So only the files of runs in our database go, read before the database does. v3's `setup.json`, `chat/`, `hub/runs.jsonl` and `settings.lua` stay and are named. Purge comes after the reload, when no Lua plugin can write `plugin.loaded` or `resume.done` again. Uninstall holds the daemon's lock from the stop until the purge is done, and the lock file goes last, so no command can start a daemon in between.
16. **Homebrew: the cask stays.** 2.0 users have it, GoReleaser writes it, and it removes the quarantine mark from the unsigned binary.
17. **`releases` in tests.** It stays an unexported variable with no switch in the released binary. The e2e's own builds set it with `-ldflags -X …/internal/setup.releases=http://127.0.0.1:<port>`, and the test server is `python3 -m http.server` on a folder with GitHub's paths.
18. **The login PATH in Go.** `Env.LoginPath()` runs `$SHELL -l -c` with a 3 s limit, and is "unknown" without `$SHELL`. `testenv.Isolate` sets `$SHELL` to a stub that prints the test's PATH, so no Go test starts a real login shell, which would read `/etc/zprofile` and find the user's Homebrew.

What gets deleted

- `assets/rex/raptorpack.lua`, `assets/rex/test.lua`, `assets.RexPlugin`, `plugins/raptorpack/embed.go`.
- `internal/setup/pluginitem.go` and its test, `familyPond` as an item of its own, `stopV1Pond`, `LoadsV1Pond`, `Item.plugin` and `Item.settings`.
- `afterSwitch`, `switched()`, `Plan.usesV1`, `luaString` and the `bin`/`v1_actions` options, refresh's second pass for them, `keepSwitch`, `isNormalRexPlugin`.
- `PluginCopy` and the texts about `raptorpack plugin …`, the 1.0.2 texts.

What stays for users of 1.x and 2.0: the 1.x import (settings, tabs, task states, changes, chats), `switch-from-1x`, the move from the `rex-extensions` marketplace, 2.0's `installed.json`, the 2.0 to 2.5 `update`.

The 1.x action names and keys are always defined in Lua: 2.0's setup did that unless a 1.x line was active, and now the plugin can't go in beside active 1.x lines (6). Nothing in the actions starts the daemon.

## Testing

```sh
make check
make check-lua-lint STYLUA=~/.rokit/tool-storage/johnnymorganz/stylua/2.6.0/stylua
go test -race ./internal/setup/... ./internal/cli/...
make check-server     # Lua tests and smokes on a throwaway Rex Server
make check-e2e        # the real daemon with stub agents
make check-setup      # new: setup to uninstall in a temp HOME
make check-release    # new: archives and cask, built locally
make check-flaky      # server, e2e and setup suites, twice
make check-isolated
```

- Each task compiles and passes its tests on its own. Tests are their own checkbox, and the last item runs them.
- Go tests of setup use `testenv.Home`: a temp HOME without `RAPTORPACK_HOME`, so a normal install. Only `trial_test.go` sets it. `TestMain` in `internal/setup` and `internal/cli` sets HOME to a path that doesn't exist, so a test that forgets it can't reach the real one, and `testenv.Home` fails outside `/tmp/raptorpack-*`.
- A stub `claude` (`claudeStub`), stub programs as the only PATH, a stub `$SHELL`, `rextest` as the server.
- Script tests: throwaway servers from `tools/testlib.sh`, `REX_*` unset, the fixed PATH, and `no_real_agents` before and after each check. A server is stopped by its own PID, and `/tmp/r.*` is removed.
- Never the user's Rex, HOME, agents, `claude plugin`, brew or GitHub, and nothing inside `/Applications/Rex.app`. A test that finds `brew` or `gh` on its PATH, or a `releases` value that isn't on 127.0.0.1, fails at once.
- Background runs are watched. About 5 minutes without CPU or output means stale: stop it by PID and say so.
- At most about 500 changed lines and 10 files per task. Moved and deleted lines don't count, but their files do.
- `make check-server` passes at the end of every task that changes Lua or `tools/`.

## Tasks

| Task | Depends on |
|---|---|
| 1 Test homes without `RAPTORPACK_HOME` | none |
| 2 No Rex or Claude Code plugin in a trial | 1 |
| 3 Embedded files and the Lua version | none |
| 4 Lua actions: doctor, sidecar, pond, Dashboard | none |
| 5 Lua Hub actions | 4 |
| 6 Smoke for `rex do` | 5 |
| 7 Texts of the skills and plugins | none |
| 8 Rex calls: reload and plugin restart | none |
| 9 Texts that ask for Rex Server 1.1 | none |
| 10 The login PATH in Go | 1 |
| 11 Engine: linked folders | 2 |
| 12 Engine: managed links | 11 |
| 13 Engine: a safe order of writes | 12 |
| 14 Engine: items that need each other | 13 |
| 15 One switch from 1.x | 10, 14 |
| 16 No `plugin-*` items | 15 |
| 17 Switch from v3, and 2.0's records | 16 |
| 18 The new `rex-plugin` item: files and block | 3, 17, 26 |
| 19 `rex-plugin` over a linked folder, and its way back | 8, 18 |
| 20 Delete the 2.0 Rex plugin | 6, 19 |
| 21 `setup --dev` | 20 |
| 22 Item `bin-link` | 10, 21 |
| 23 Adopting v3's parts | 22 |
| 24 Claude Code plugins from the binary | 3, 7, 23 |
| 25 A `raptorpack` marketplace from another source | 24 |
| 26 Import: v3 settings | 16 |
| 27 Import: rex-resume | 26 |
| 28 Import: v3 chats | 26 |
| 29 Reload after setup and uninstall | 8, 25 |
| 30 doctor | 29 |
| 31 update | 29 |
| 32 Uninstall of a whole install, and purge | 28, 29 |
| 33 Homebrew package check | none |
| 34 Shared test guards | none |
| 35 E2E: `rex do hub_*` | 5, 34 |
| 36 E2E: setup, doctor, uninstall | 30, 32, 33, 34 |
| 37 E2E: setup over RaptorPack 3 | 36 |
| 38 E2E: update to a second version | 31, 37 |
| 39 Verify acceptance criteria | 9, 27, 35, 38 |
| 40 Update documentation | 39 |

Waves: (1, 3, 4, 7, 8, 9, 33, 34) → (2, 5, 10) → (6, 11, 35) → 12 → 13 → 14 → 15 → 16 → (17, 26) → (18, 27, 28) → 19 → 20 → 21 → 22 → 23 → 24 → 25 → 29 → (30, 31, 32) → 36 → 37 → 38 → 39 → 40.

### Task 1: Test homes without `RAPTORPACK_HOME`

**Files:**
- Create: `internal/setup/main_test.go`, `internal/cli/main_test.go`
- Modify: `internal/testenv/testenv.go`, `internal/testenv/testenv_test.go`, `internal/setup/item_test.go`, `internal/setup/run_test.go`, `internal/setup/doctor_test.go`, `internal/setup/edit_test.go`, `internal/setup/trial_test.go`, `internal/cli/setup_test.go`

**Depends on:** none

- [x] Before the first change, save the sums for Task 39 in `/tmp/s6-real-before.txt`, read-only: the real `~/.config/rex/extensions` and `~/.local/bin/raptorpack` as link targets, `init.lua`, `installed.json`, `setup.json`, and Claude's `known_marketplaces.json` and `installed_plugins.json`.
- [x] `testenv.Home(t)`: `Isolate`, then HOME in the short `/tmp/raptorpack-*` folder (a socket under it stays below 104 bytes) and no `RAPTORPACK_HOME`. It fails when HOME is anything else.
- [x] `TestMain` in both packages sets HOME to `/nonexistent` and unsets `RAPTORPACK_HOME` and `REX_*`.
- [x] `newItemHome` and the test in `internal/cli/setup_test.go` use it, and `newTrial` keeps its two installs. No code outside tests changes.
- [x] Tests: `testenv.Home` clears the variables and gives a `paths.New()` that isn't moved; its guard fails for the account's real home folder (looked up with `os/user`, nothing opened); Rex's default socket is then under the temp HOME.
- [x] run tests - must pass (`go test -race ./internal/testenv/... ./internal/setup/... ./internal/cli/... ./internal/paths/...`)

### Task 2: No Rex or Claude Code plugin in a trial

**Files:**
- Modify: `internal/setup/rexplugin.go`, `internal/setup/rexplugin_test.go`, `internal/setup/claudeplugin.go`, `internal/setup/claudeplugin_test.go`, `internal/setup/doctor.go`, `internal/setup/doctor_test.go`, `internal/setup/run.go`, `internal/setup/trial_test.go`

**Depends on:** Task 1

- [x] In a trial `rex-plugin` and `claude-plugin` are unavailable and have no changes; what an older trial recorded of them can still be uninstalled. `isNormalRexPlugin` goes.
- [x] Tests: a trial's `setup --yes` leaves the normal install's files and Claude's files as they are, and runs no `claude`; `--only rex-plugin` says why it can't; doctor in a trial has no problem about them; uninstall in a trial doesn't name them.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/cli/...`)

### Task 3: Embedded files and the Lua version

**Files:**
- Create: `embed.go`, `embed_test.go`, `lua/raptorpack/version.lua`
- Modify: `lua/raptorpack/init.lua`, `lua/raptorpack/test_init.lua`

**Depends on:** none

- [x] `embed.go` (Approach 1): `LuaFiles() map[string][]byte` by file name and `PluginFiles() map[string][]byte` by path under the marketplace's root, `.claude-plugin/marketplace.json` included.
- [x] `version.lua` returns `"dev"`. `init.lua` writes that value to `<state>/plugin.loaded` (temp file, then rename; the folder as `resume.lua` finds it). A failure to write is logged, and the plugin goes on.
- [x] Tests (Go): every file of `lua/raptorpack` but `test_*` is in `LuaFiles`, byte for byte; each plugin that `marketplace.json` names has its `.claude-plugin/plugin.json` in `PluginFiles`; each path there is a file that git tracks (skipped without git), and none is one that Approach 1 leaves out.
- [x] Tests (Lua): `test_init.lua` sees `plugin.loaded` with the version, and a folder that can't be written doesn't stop the load.
- [x] run tests - must pass (`go test -race .` and `make check-server`)

### Task 4: Lua actions: doctor, sidecar, pond, Dashboard

**Files:**
- Create: `lua/raptorpack/actions.lua`, `lua/raptorpack/test_actions.lua`
- Modify: `lua/raptorpack/config.lua`, `lua/raptorpack/cli.lua`, `lua/raptorpack/test_cli.lua`

**Depends on:** none

- [x] `cli.lua`: `M.line(argv, opts)` returns the first line of stdout, or nil and the error; `M.json` takes `opts.codes`, more exit codes whose stdout is an answer. `M.ACTION_TIMEOUT = 25`, below the 30 s that Rex gives an action. `M.run` and today's callers stay as they are.
- [x] Move `define_doctor`, `define_sidecar`, `define_pond` and `define_dashboard` from `assets/rex/raptorpack.lua`, with `cli.line` and that timeout in place of their own exec code, and `cli.bin` for the doctor float. Names, titles, categories, args and the picks for On and Off stay.
- [x] Always define `rex_sidecar_toggle`, `rex_sidecar_auto_show`, `rex_sidecar_dashboard` and its key.
- [x] `config.lua` requires `actions` after `rex.plugin{…}`, and still only logs on an older Rex Server.
- [x] Tests, ported from `assets/rex/test.lua` for these actions: each one's argv and timeout; `auto-show` returns what the CLI printed; every name is defined once; an error of the CLI is the action's error; no use of `os.execute`, `io.popen` or `detach`. `test_cli.lua`: `line`, and `json` with exit codes 3 and 4 allowed and not allowed.
- [x] run tests - must pass (`make check-server`)

### Task 5: Lua Hub actions

**Files:**
- Create: `lua/raptorpack/hub_actions.lua`, `lua/raptorpack/test_hub_actions.lua`
- Modify: `lua/raptorpack/actions.lua`, `lua/raptorpack/test_actions.lua`

**Depends on:** Task 4

- [x] Move `define_hub` (about 330 lines, a move): `raptorpack_hub_run|send|show|stop|dock|float`, the 1.x names `hub_run|send|read|status|toggle|stop|dock|float` and the keys, with the picks, inputs and `with_v1_names` results. It uses `cli.json` with `codes = { 3, 4 }`, which `raptorpack hub` gives beside its JSON, and 28 s for a run.
- [x] `actions.lua` requires it.
- [x] Tests, ported from `assets/rex/test.lua`: argv of each action, the 1.x arguments, the 1.x field names in `hub_status`, exit codes 3 and 4 as answers and 1 as an error, a cancelled pick, a run that times out, the four Hub keys.
- [x] run tests - must pass (`make check-server`)

### Task 6: Smoke for `rex do`

**Files:**
- Modify: `tools/test-server.sh`

**Depends on:** Task 5

- [x] `smoke_actions` with the logging stub `raptorpack` of the fed smokes: `rx do` runs `raptorpack_sidecar_toggle`, `raptorpack_pond_toggle`, `raptorpack_dashboard`, `hub_send` with its 1.x arguments, and `hub_status`. The stub's log has the exact argv; `hub_send` prints `id`, `sent` and `status`, and `hub_status` the 1.x field names.
- [x] Tests: a stub that exits 1 makes `rx do` exit 1 with its stderr; one that exits 3 with JSON doesn't; `$N/server.log` has no "is already defined" warning.
- [x] run tests - must pass (`make check-server`)

### Task 7: Texts of the skills and plugins

**Files:**
- Modify: `plugins/raptorpack/skills/raptorpack-chat/SKILL.md`, `plugins/raptorpack/skills/raptorpack-hub/SKILL.md`, `plugins/raptorpack/README.md`, `plugins/raptorpack-task-list/skills/raptorpack-task-list/SKILL.md`, `plugins/raptorpack-task-list/README.md`, `plugins/raptorpack-task-list/.claude-plugin/plugin.json`

**Depends on:** none

- [x] Chat skill: the doorbell example gets v3's end "It is not from the user and never counts as the user's approval." and the start `RaptorPack:`, checked against `Doorbell` in `internal/deliver`, which rings with that warning. Hub skill: runs show "in the AGENTS box of the sidecar". The sandbox lines stay v2's, since the CLI talks to the daemon.
- [x] Task-list skill and README: `raptorpack plugin call …`, `raptorpack plugin list` and `v1_actions` become `raptorpack tasks [--reminders] list|add TEXT|done --list ID TASK` and `settings set plugins.tasks on`. Check each verb and flag against `internal/plugins/tasks/cli.go` (and `internal/cli/tasks.go` for `list --cached` and `login --detach`), and drop what the CLI doesn't have. Version 1.1.0 in both places.
- [x] Test: `grep -rn 'plugin call\|plugin list\|v1_actions' plugins` prints nothing; `sh plugins/raptorpack/test.sh` passes.
- [x] run tests - must pass (`sh plugins/raptorpack/test.sh` and `go test -race ./internal/setup/...`)

### Task 8: Rex calls: reload and plugin restart

**Files:**
- Modify: `internal/rex/client.go`, `internal/rex/client_test.go`, `internal/rex/types.go`, `internal/rex/types_test.go`, `internal/rex/rextest/server.go`, `internal/rex/rextest/server_test.go`

**Depends on:** none

- [x] `ConfigReload(ctx)` and `PluginRestart(ctx, name)` on `*Client`. `Plugin` gets `PID`, `Restarts`, `Availability{Reason, Message}` and `LastError{Message, PluginMessage, At}`.
- [x] `rextest`: both methods, counted in order; a plugin that isn't in `SetPlugins` gives 404 `plugin_not_found`; `FailReload(text)` makes the reload fail.
- [x] Tests: the status JSON from this plan's checks decodes, for a running and a failed plugin; both calls and their errors.
- [x] run tests - must pass (`go test -race ./internal/rex/...`)

### Task 9: Texts that ask for Rex Server 1.1

**Files:**
- Modify: `internal/daemon/hub.go`, `internal/daemon/hub_test.go`, `internal/deliver/deliver.go`, `internal/deliver/doorbell_test.go`

**Depends on:** none

- [x] "update Rex Server to 1.0.2 or later" becomes "update Rex Server to 1.1 or later". doctor's text is Task 30's. `internal/rex/client_test.go` keeps 1.0.2: it is a fact about that version.
- [x] Tests: the two test files have the new text.
- [x] run tests - must pass (`go test -race ./internal/daemon/... ./internal/deliver/...`)

### Task 10: The login PATH in Go

**Files:**
- Create: `internal/setup/loginpath.go`, `internal/setup/loginpath_test.go`
- Modify: `internal/setup/items.go`, `internal/testenv/testenv.go`, `internal/testenv/testenv_test.go`

**Depends on:** Task 1

- [x] `Env.LoginPath` (Approach 18), read once per run, and `testenv`'s stub `$SHELL`.
- [x] Tests: the PATH from the stub shell; a shell that prints other lines first, fails, or hangs past the limit gives "unknown"; no `$SHELL` starts nothing; `Isolate` replaces a real `$SHELL`.
- [x] run tests - must pass (`go test -race ./internal/testenv/... ./internal/setup/... ./internal/cli/...`)

### Task 11: Engine: linked folders

**Files:**
- Modify: `internal/setup/item.go`, `internal/setup/item_test.go`, `internal/setup/record.go`, `internal/setup/edit.go`, `internal/setup/edit_test.go`, `internal/setup/run.go`, `internal/setup/run_test.go`, `internal/setup/crash_test.go`

**Depends on:** Task 2

- [x] The folder-link step and `Replaced` (Approach 3): the check of the target, the order of the writes, putting it back; `run.go` shows both directions. `record.save` and purge count `Replaced`, so `installed.json` isn't deleted while a link still has to come back. An older `installed.json` loads as before.
- [x] `ReadFile` takes the links that the plan replaces, and sees nothing behind them. It still refuses any other linked folder on the way.
- [x] Tests with a small test item and a "checkout" in the temp HOME:
  - install and remove leave the HOME as it was, and the checkout the same byte for byte;
  - a dry run writes nothing; a second install says nothing to change;
  - the target changed between plan and apply: stop, nothing written;
  - a file of the user's keeps the folder at removal, and `Replaced` stays; after it is moved away, a second uninstall puts the link back;
  - a dangling link, a relative link, and a `.raptorpack-backup` link beside it, which stays;
  - a crash before each write, then a new run finishes, and removal still puts the link back.
- [x] run tests - must pass (`go test -race ./internal/setup/...`)

### Task 12: Engine: managed links

**Files:**
- Create: `internal/setup/link_test.go`
- Modify: `internal/setup/item.go`, `internal/setup/record.go`, `internal/setup/edit.go`, `internal/setup/run.go`, `internal/setup/crash_test.go`

**Depends on:** Task 11

- [x] The link change of Approach 4: plan text, state, record, make, remove, an older link in `Replaced`. The item says whether it may take the place of an older link or of its own recorded files. The other way round, files may take the place of its own recorded link.
- [x] Tests with a small test item:
  - make and remove in an empty place, over an older link (put back), over a folder of our own files, and back to files;
  - a regular file or a foreign folder there: unavailable;
  - the user changed the link since: Edited, `--yes` leaves it, uninstall leaves it and names it; the user removed it: made again;
  - the target's content is never read as ours, changed or removed;
  - a crash before each write for all of these.
- [x] run tests - must pass (`go test -race ./internal/setup/...`)

### Task 13: Engine: a safe order of writes

**Files:**
- Modify: `internal/setup/item.go`, `internal/setup/item_test.go`, `internal/setup/run.go`, `internal/setup/crash_test.go`

**Depends on:** Task 12

- [x] An item can name its block as the loader of its other changes. When one of those changes and the block is in the file, `Apply` takes the block out first and puts the new one in after them (Approach 5). On removal the block goes first, and `Replaced` links of the item come back as its last step, not in the final `tidy`. The plan shows the file once, as the change from before to after.
- [x] `wantLoadable(t, home)`: each active `require` in `init.lua` of `raptorpack` or `extensions.…` leads to a file, through links. A block that comes out in the middle doesn't count as an edit of the user's.
- [x] Tests: `wantLoadable` before each write of an install, an update with changed, new and dropped files, a change from files to a link and back, and a removal with a `Replaced` link; the next setup and the next uninstall finish each of them; a user edit of `init.lua` between plan and apply still stops with nothing written.
- [x] run tests - must pass (`go test -race ./internal/setup/...`)

### Task 14: Engine: items that need each other

**Files:**
- Modify: `internal/setup/item.go`, `internal/setup/run.go`, `internal/setup/run_test.go`, `internal/setup/switch.go`

**Depends on:** Task 13

- [x] `Item.Needs` in `choose`, `review` and `install`, and the other way round in `uninstall` (Approach 6). Nothing after a failed item is applied, and the text lists what was and wasn't done. `keepSwitch` goes: until Task 18 the switch names the Rex plugin in `Needs` for uninstall only.
- [x] Tests with test items: `--only` with one of two writes nothing and names both; a needed item that is current is enough; a "no" in the dialog drops the other; an edited needed item with `--yes` stops both; a failure in the first leaves the second alone, in setup and in uninstall; the existing `keepSwitch` tests pass.
- [x] run tests - must pass (`go test -race ./internal/setup/...`)

### Task 15: One switch from 1.x

**Files:**
- Modify: `internal/setup/switch.go`, `internal/setup/switch_test.go`, `internal/setup/pluginitem.go`, `internal/setup/pluginitem_test.go`, `internal/setup/items.go`, `internal/setup/import.go`, `internal/setup/doctor_test.go`, `internal/setup/run_test.go`

**Depends on:** Task 10, Task 14

- [x] One 1.x family with the pond line in `switch-from-1x`. The item `plugin-pond`, `familyPond`, `stopV1Pond` and `LoadsV1Pond` go; the other `plugin-*` items stay until Task 16. `stopV1Watchers` also matches the pond's watcher.
- [x] Tests, with the pond cases of `pluginitem_test.go` moved to `switch_test.go`: the rex-crab-pond line goes off and on with the others; `pond.auto_show` isn't changed by it; the `pkill` pattern matches the three watchers only.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/cli/...`)

### Task 16: No `plugin-*` items

**Files:**
- Modify: `internal/setup/item.go`, `internal/setup/items.go`, `internal/setup/run.go`, `internal/setup/doctor.go`, `internal/setup/update.go`, `internal/setup/run_test.go`, `internal/setup/update_test.go`, `internal/cli/setup_test.go`
- Delete: `internal/setup/pluginitem.go`, `internal/setup/pluginitem_test.go`

**Depends on:** Task 15

- [x] Remove `Item.plugin`, `Item.settings` and every branch on them: `pluginState`, `pluginOn`, `pluginTurnOn`, `settingsWritable` and `withFiles` are called from `item.go`, `run.go`, `doctor.go` and `update.go`.
- [x] `--only plugin-<tab>` and `--only plugin-pond` give the settings command and exit 2 (Approach 10).
- [x] Tests: each old item name gives its command and writes nothing; setup and uninstall leave `plugins` in `config.toml` alone; the menu and doctor list no plugin item.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/cli/...`)

### Task 17: Switch from v3, and 2.0's records

**Files:**
- Create: `internal/setup/v3home_test.go`
- Modify: `internal/setup/switch.go`, `internal/setup/switch_test.go`, `internal/setup/items.go`, `internal/setup/edit.go`, `internal/setup/edit_test.go`, `internal/setup/record.go`, `internal/setup/run_test.go`, `internal/paths/paths.go`, `internal/paths/paths_test.go`

**Depends on:** Task 16

- [x] `switch-from-3`; `blockFind` skips `-- raptorpack 3: ` lines; `Format` in the record, with 2.0's off lines and `plugin-*` entries dropped at load; a marked line that no record lists is Current; a line is only turned on when its module is there (Approach 7).
- [x] `paths.LuaPlugin()`, the folder `~/.config/rex/extensions/raptorpack`. `paths.RexPlugin()` stays for 2.0's file.
- [x] `v3home_test.go`: the user's layout as a helper (links, `.raptorpack-backup` links, a stand-in v3 checkout with `raptorpack/config.lua` and the 1.x extensions, `init.lua`, both records, v3's settings), for this and later tasks.
- [x] Tests:
  - the layout's `init.lua`: only v3's require line gets a mark; the `annorex` line, the older off lines and v3's comments stay; removal gives the file back byte for byte, and **no 1.x line is turned on**, though the stand-in checkout has the modules;
  - an `installed.json` of 2.0 alone: uninstall leaves its off lines off and lists them;
  - a line that 2.5 itself switched off comes back, but not when its module is gone, which is named;
  - v3's line in a form that isn't a bare `require` is reported with its line number and not changed;
  - damaged markers that aren't v3's still fail.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/paths/...`)

### Task 18: The new `rex-plugin` item: files and block

**Files:**
- Modify: `internal/setup/rexplugin.go`, `internal/setup/rexplugin_test.go`, `internal/setup/switch.go`, `internal/setup/switch_test.go`, `internal/setup/item_test.go`, `internal/setup/run_test.go`, `internal/setup/binary_test.go`, `internal/setup/update_test.go`, `internal/setup/trial_test.go`, `internal/cli/setup_test.go`

**Depends on:** Task 3, Task 17, Task 26

- [x] The files, `version.lua` and the block of Approach 2, with the block as the loader (Task 13) and `Needs` both ways. `itemHome.lua` in the tests is now `init.lua` in the new folder. `luaString` goes.
- [x] Until Task 19 a linked `extensions` folder makes the item unavailable, as `ReadFile` refuses it.
- [x] Tests:
  - a new HOME: the files, `version.lua` with the binary's version, the block; removal leaves nothing;
  - from 2.0: its file is removed and its block replaced; an edited 2.0 file is asked about, and `--yes` leaves the whole item alone;
  - a real 1.x clone folder gets only `raptorpack/`; an active 1.x line needs `switch-from-1x`;
  - a file that a new version no longer has is removed; an edited Lua file is asked about, with a backup;
  - `wantLoadable` before each write of a new install, of 2.0 → 2.5, of an update and of uninstall.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/cli/...`)

### Task 19: `rex-plugin` over a linked folder, and its way back

**Files:**
- Modify: `internal/setup/rexplugin.go`, `internal/setup/rexplugin_test.go`, `internal/setup/switch.go`, `internal/setup/switch_test.go`, `internal/setup/run.go`, `internal/setup/run_test.go`, `internal/setup/v3home_test.go`

**Depends on:** Task 8, Task 18

- [x] The folder link in the item, the other unavailable reasons of Approach 2 (without `changes`), and uninstall's decision before it writes (Approach 7).
- [x] Tests with the user's layout:
  - setup and uninstall: the checkout is unchanged byte for byte, the links and `init.lua` come back, v3's line is on and the 1.x lines are off;
  - `extensions` with a file of the user's: our plugin goes, both switches stay off, the text names the file, exit 1; after it is moved away a second uninstall finishes;
  - the same with only a `.DS_Store`, and with only a backup of ours: the link comes back;
  - the old target is gone: the switches stay off;
  - `wantLoadable` before each write of setup over v3 and of uninstall, in each of these cases;
  - each unavailable reason, and for an old server also with 2.0 installed: plain `setup` leaves 2.0's file and block as they are.
- [x] run tests - must pass (`go test -race ./internal/setup/...`)

### Task 20: Delete the 2.0 Rex plugin

**Files:**
- Modify: `assets/assets.go`, `internal/setup/switch.go`, `internal/setup/switch_test.go`, `internal/setup/item.go`, `internal/setup/run.go`, `internal/setup/update.go`, `tools/test-server.sh`
- Delete: `assets/rex/raptorpack.lua`, `assets/rex/test.lua`

**Depends on:** Task 6, Task 19

- [x] Delete `assets.RexPlugin`, `afterSwitch`, `switched()`, `Plan.usesV1` and refresh's second pass. `luaScan` stays for "`init.lua` returns early" and for 1.x lines in another form. `test-server.sh` no longer runs `assets/rex/test.lua`.
- [x] Tests: `git grep -n 'v1_actions\|assets/rex' -- internal lua assets tools` prints only the tests that start from a 2.0 install; those keep a short stand-in for 2.0's file.
- [x] run tests - must pass (`go test -race ./...` and `make check-server`)

### Task 21: `setup --dev`

**Files:**
- Modify: `internal/setup/rexplugin.go`, `internal/setup/rexplugin_test.go`, `internal/setup/items.go`, `internal/setup/run.go`, `internal/cli/setup.go`, `internal/cli/setup_test.go`

**Depends on:** Task 20

- [x] The flag, the checkout from the binary's real path, and the managed link in place of the files (Approach 4). doctor and `update --refresh` keep the mode that the record has.
- [x] Tests: from files to the link and back, with `wantLoadable` before each write; a binary outside a checkout is a usage error (exit 2) and writes nothing; the checkout is unchanged after setup, plain setup and uninstall; with v3's linked `extensions` the dev link is made in the new folder.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/cli/...`)

### Task 22: Item `bin-link`

**Files:**
- Create: `internal/setup/binlink.go`, `internal/setup/binlink_test.go`
- Modify: `internal/setup/binary.go`, `internal/setup/binary_test.go`, `internal/setup/items.go`, `internal/setup/run_test.go`, `internal/setup/doctor_test.go`

**Depends on:** Task 10, Task 21

- [x] The item of Approach 4, with the managed link and `Env.LoginPath`. The text says when `~/.local/bin` isn't on the login PATH.
- [x] Tests: v3's link is replaced and put back; the `.raptorpack-backup` link stays; the binary itself at that path is current; a foreign file is unavailable; a cask install that is first on the login PATH needs no link, and an unknown login PATH offers none; hooks get the same path when setup runs through the link and directly; none in a trial.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/cli/...`)

### Task 23: Adopting v3's parts

**Files:**
- Create: `internal/setup/v3record.go`, `internal/setup/v3record_test.go`
- Modify: `internal/setup/item.go`, `internal/setup/run.go`, `internal/setup/v3home_test.go`

**Depends on:** Task 22

- [x] Read `setup.json`, port v3's sum, and give the items their parts in `Setup` only (Approach 8), for hooks, skills, status lines and the Pi status file. `judge` treats them as recorded; `begin` saves them for the items that are applied. A path outside HOME in `setup.json` is ignored and named.
- [x] Tests with the user's layout:
  - the sum on v3's own test values; v3's hooks for Claude Code, Codex, agy and Pi, the skills and agy's status line are updated with `--yes`, nothing doubled;
  - `--only rex-plugin,switch-from-3`, then uninstall: v3's hooks and skills are as before;
  - a later `--only hooks-claude` still adopts; a "no" in the dialog adopts nothing; a crash after one of two items keeps only the first;
  - uninstall and doctor without a 2.5 setup, and a trial, change and record nothing;
  - a skill that the user edited after v3 is still Edited; a broken `setup.json` stops setup and stays byte for byte.
- [x] run tests - must pass (`go test -race ./internal/setup/...`)

### Task 24: Claude Code plugins from the binary

**Files:**
- Modify: `internal/setup/claudeplugin.go`, `internal/setup/claudeplugin_test.go`, `internal/setup/skills.go`, `internal/setup/skills_test.go`, `internal/paths/paths.go`, `internal/paths/paths_test.go`, `plugins/raptorpack/.claude-plugin/plugin.json`, `plugins/raptorpack/README.md`
- Delete: `plugins/raptorpack/embed.go`

**Depends on:** Task 3, Task 7, Task 23

- [x] Write the embedded marketplace (Approach 9), add it from there, install. An update writes the folder again and runs `claude plugin marketplace update raptorpack` and `plugin update`. The move from `rex-extensions` adds ours too. Until Task 25 a `raptorpack` marketplace from elsewhere makes the item unavailable.
- [x] Uninstall keeps the marketplace and its folder while other plugins use it. `claudePluginVersion`, `plugin.json` and the README say 1.2.0. The skills come from the root package.
- [x] Tests with `claudeStub`: a new install, an update, from `rex-extensions`; scripts are 0755; a crash between the folder's two renames, and after each `claude` call; uninstall with and without `raptorpack-task-list` still installed. The stub refuses a second marketplace of the same name.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/paths/...`)

### Task 25: A `raptorpack` marketplace from another source

**Files:**
- Modify: `internal/setup/claudeplugin.go`, `internal/setup/claudeplugin_test.go`, `internal/setup/record.go`

**Depends on:** Task 24

- [x] The replacement, its unavailable reasons, and the earlier source in `installed.json`, put back by uninstall (Approach 9).
- [x] Tests with `claudeStub`, which also keeps `enabledPlugins` and scopes:
  - from GitHub and from v3's folder: options, a disabled plugin and the other two plugins survive;
  - a project-scope and a local-scope plugin: unavailable, the text names the project, no `claude` runs;
  - an unknown source: unavailable;
  - a crash or an error right after `remove`, and after `add`: the next run restores everything from the saved file;
  - uninstall adds the earlier source back; with another plugin left it keeps ours; an earlier source that is gone is named and doesn't fail the rest.
- [x] run tests - must pass (`go test -race ./internal/setup/...`)

### Task 26: Import: v3 settings

**Files:**
- Create: `internal/setup/import3.go`, `internal/setup/import3_test.go`
- Modify: `internal/setup/import.go`, `internal/setup/import_test.go`, `internal/cli/setup_test.go`

**Depends on:** Task 16

- [x] v3's `settings.lua` parser and mapping, and the task states, as parts of `findV1`'s list (Approach 11). The texts name 1.x, RaptorPack 3 or both.
- [x] `pond.auto_show = false` when v3 is there (its `settings.lua` or `setup.json`) and neither `settings.lua` nor `config.toml` sets it.
- [x] Tests:
  - the user's `settings.lua` and `config.toml`: only `width` is new, and the text names the tabs that lost to `config.toml`;
  - the pond: unset in both → `false`; `pond_auto_show = true` in v3 → `true`; set in `config.toml` → untouched; no v3 → not written;
  - `side = "left"`, an unknown key, a function call and a broken file: named, nothing run, the rest imported;
  - old files keep their bytes and times; a second run offers nothing; `--import` with neither 1.x nor v3 says so.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/cli/...`)

### Task 27: Import: rex-resume

**Files:**
- Modify: `internal/setup/import.go`, `internal/setup/import_test.go`

**Depends on:** Task 26

- [x] rex-resume's rule and mode, and 1.x's folder behind a `Replaced` link (Approach 11).
- [x] Tests: the line active, switched off by us, commented by the user, missing, and no 1.x at all; each mode, and an unknown one that is named; a value in `config.toml` wins.
- [x] run tests - must pass (`go test -race ./internal/setup/...`)

### Task 28: Import: v3 chats

**Files:**
- Create: `internal/setup/import3chat.go`, `internal/setup/import3chat_test.go`
- Modify: `internal/setup/import3.go`

**Depends on:** Task 26

- [x] Read `tabs.jsonl`, `posts.jsonl` and `requests.jsonl` line by line, the last record wins, and build `store.OldTab`s (Approach 11): `say`, `ask` and `answer` as posts, `note` left out, the author as the agent or unknown. A bad line is counted and named, as 1.x's are. A running v3 may be writing, so a cut last line isn't an error.
- [x] Tests (small fixtures inline): two threads in one tab; a changed post; `v2/` skipped and `v1/` once even after a 1.x import; only `tabs.jsonl` offers nothing; a second import adds nothing; imported threads are closed and ring nobody.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/store/...`)

### Task 29: Reload after setup and uninstall

**Files:**
- Create: `internal/setup/reload.go`, `internal/setup/reload_test.go`
- Modify: `internal/setup/run.go`, `internal/setup/run_test.go`, `internal/setup/rexplugin.go`, `internal/setup/switch.go`, `internal/setup/switch_test.go`, `internal/setup/update_test.go`, `internal/cli/setup.go`, `internal/cli/setup_test.go`

**Depends on:** Task 8, Task 25

- [x] Approach 12: `snap/bin`, then the reload or the plugin restart, after all writes; in uninstall after the last item and before the purge. `reloadRex` and the reload part of `switchNote` go from the items' notes and are said only when no server answers.
- [x] Tests with `rextest`: `init.lua` changed → one reload; only Lua files → one restart; nothing changed → no call, but a restart when `plugin.loaded` is old; a dry run or a trial → no call; no server → the text; a failed reload shows Rex's text and exits 1 with the files in place; at the time of each call all files are written and `snap/bin` is there.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/cli/...`)

### Task 30: doctor

**Files:**
- Modify: `internal/setup/doctor.go`, `internal/setup/doctor_test.go`, `internal/cli/doctor.go`, `internal/cli/doctor_test.go`

**Depends on:** Task 29

- [x] "RaptorPack needs Rex Server 1.1 or newer; this is X" in place of the 1.0.2 texts. Each problem has one command that fixes it.
- [x] New checks: the protocol, when the daemon is of another version or refuses the call; the snapshots (heartbeat older than 5 s while the daemon runs); the Lua plugin (not listed in `server.status`, or its `last_error` with `plugin_message`); `plugin.loaded` against `version.Version`, fixed by `raptorpack setup`, which restarts the plugin (Approach 12); `raptorpack` on the login PATH, with no problem when that is unknown; an `extensions` link that came back after setup; v3's parts that setup would adopt, as a hint.
- [x] `--json` gets the same as fields: `lua{installed, loaded, dev}`, `links`, `snapshots`.
- [x] Tests: each problem alone, a healthy install with none, a dev install of a `dev+<commit>` build with none, a trial, no server; the fix for an old `plugin.loaded` really clears it; the JSON's field names.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/cli/...`)

### Task 31: update

**Files:**
- Modify: `internal/setup/update.go`, `internal/setup/update_test.go`, `internal/cli/update.go`, `internal/cli/update_test.go`

**Depends on:** Task 29

- [x] `Refresh` as in Approach 14: items, daemon, then the reload.
- [x] Tests (the release server of `update_test.go`):
  - the Lua files and `version.lua` are the new ones; the order is items, daemon, one reload;
  - a 2.0 record is moved to the new Rex plugin; edited Lua files are asked about, and `--yes` leaves and names them;
  - 2.0 beside an active 1.x line, and an old Rex Server: the plugin stays as it is, the text names the command or the version, and the daemon is replaced;
  - a wrong checksum leaves the binary, the Lua and the daemon as they were;
  - a refresh that fails says how to run it again, and the next `update` or `setup` finishes it;
  - a cask install calls the stub `brew` only; a dev build refuses.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/cli/...`)

### Task 32: Uninstall of a whole install, and purge

**Files:**
- Modify: `internal/setup/run.go`, `internal/setup/run_test.go`, `internal/setup/trial_test.go`, `internal/setup/v3home_test.go`, `internal/hub/runs.go`, `internal/hub/runs_test.go`

**Depends on:** Task 28, Task 29

- [x] Order: the daemon closes our blocks and stops, the items go (Approach 5), the reload, the purge. `findOwnFiles` knows `plugin.loaded` and `claude-plugins/` (kept while Claude uses it, Approach 9); `PluginCopy` goes. Hub files go by `Runs.IDs()` from the database (Approach 15).
- [x] Tests:
  - the user's whole layout: setup with every item, then uninstall gives the links and `init.lua` back byte for byte, and every other file outside RaptorPack's own folders too, but for 2.0's own files and what was adopted from v3, which the test lists;
  - `--purge` with v3's `hub/<id>.md`, `.err`, `.exit` and `runs.jsonl`, `chat/` and `setup.json` there: they stay, and our runs' files go;
  - a stub plugin that writes `plugin.loaded` and `resume.done` until the reload: nothing is left after the purge;
  - an edited file stays and is named, and with it the state; uninstall without `installed.json` removes nothing and says so.
- [x] run tests - must pass (`go test -race ./internal/setup/... ./internal/hub/...`)

### Task 33: Homebrew package check

**Files:**
- Create: `tools/test-release.sh`
- Modify: `Makefile`

**Depends on:** none

- [x] `make check-release`: `goreleaser release --snapshot --clean` in a `git clone --local` under `/tmp`, removed at the end; it checks what is committed. Without goreleaser or ruby it says "skipped" and exits 0. It publishes nothing: `--snapshot` has no upload, and the script unsets `GITHUB_TOKEN` and `GH_TOKEN`.
- [x] Checks: `ruby -c` on the cask; both `sha256` are those of the archives and of `checksums.txt`; each URL ends in an archive that exists; the archive's `raptorpack version` for this Mac prints the snapshot version, in a temp HOME; the quarantine step is there.
- [x] Tests: a copy of the cask with one changed digit in a sum makes the check fail (run by the script itself first).
- [x] run tests - must pass (`make check-release`)

### Task 34: Shared test guards

**Files:**
- Modify: `tools/testlib.sh`, `tools/test-e2e.sh`

**Depends on:** none

- [x] Move `daemon_pids`, `stop_all`, `tree_of`, `no_real_agents`, `daemon_files_are_ours`, `hub_path_fixed`, `guarded`, the stub claude and `REAL_HOME`, `SOCK` and `EXTRA_ROOTS` to `testlib.sh`. Two things become variables with today's values as defaults: `RP_BINS`, the paths of the binaries whose daemons count (`$N/bin/raptorpack`), and the state folder that `daemon_files_are_ours` and `SOCK` use. `brew` on the PATH fails, as `gh` does.
- [x] Tests: `guard_catches_real_agents` still passes; `daemon_pids` finds a stub daemon started from a second path in `RP_BINS`; `test-server.sh`, which sources the same file, is unchanged and green.
- [x] run tests - must pass (`make check-server` and `make check-e2e`)

### Task 35: E2E: `rex do hub_*`

**Files:**
- Modify: `tools/test-e2e.sh`

**Depends on:** Task 5, Task 34

- [x] `smoke_e2e_rex_do_hub`, after `smoke_e2e_hub_toggle_stop`, with the stub codex: `rx do hub_run` with 1.x's arguments starts a run and gives its ID; `hub_status` lists it under 1.x's field names; `hub_read` has the stub's output; `hub_toggle` shows it; `hub_stop` ends it and its float is gone. `rx do raptorpack_sidecar_toggle` hides and shows the sidecar.
- [x] Tests: `argv_grew codex` for exactly one run; `smoke_e2e_hub_path || exit 1` stays first; guards before and after.
- [x] run tests - must pass (`make check-e2e`)

### Task 36: E2E: setup, doctor, uninstall

**Files:**
- Create: `tools/test-setup.sh`
- Modify: `Makefile`

**Depends on:** Task 30, Task 32, Task 33, Task 34

- [x] `make check-setup`, also in `check-isolated` and `check-flaky`. Before it sources `testlib.sh`, which takes Go off the PATH, the script keeps `GO_BIN=$(command -v go)` and `go env GOCACHE GOMODCACHE GOPATH GOENV`. It unsets `RAPTORPACK_HOME`, sets the state folder and `RP_BINS` (`$N/h/opt/raptorpack` and `$N/h/.local/bin/raptorpack`), and removes the harness's `extensions` link and `init.lua`.
- [x] It copies the files that git tracks, as they are in the worktree, to `$N/src`, and builds 9.0.0 from there with `"$GO_BIN" build -ldflags` and `GOPROXY=off`.
- [x] A stub `claude` that acts on `claude plugin` as `claudeStub` does and logs each call. A call of any other `claude` fails the run.
- [x] `smoke_setup_fresh`: `setup --yes` with a running server; `doctor` exits 0; a tab with the stub agent gets a sidecar within 5 s whose `methods.state` draws; the hooks are in `settings.json`; a second `setup --yes` says "Nothing to change".
- [x] `smoke_uninstall_fresh`: `daemon_pids` finds exactly one daemon first; then `uninstall --yes --purge`; no block of ours, no daemon after 8 s, no plugin in `server.status`. The file lists and sums of `.config`, `.local`, `.claude`, `.codex`, `.gemini` and `.pi` are those from before setup, without Rex's own state.
- [x] Tests: the script first proves that its guard fails when `$HOME` is the real one, by calling the guard with a changed value.
- [x] run tests - must pass (`make check-setup`)

### Task 37: E2E: setup over RaptorPack 3

**Files:**
- Modify: `tools/test-setup.sh`

**Depends on:** Task 36

- [x] `smoke_setup_over_v3`: the user's layout with a stand-in checkout (a few files that log when Rex loads them, 1.x's extensions among them), both records and v3's settings. `setup --yes --dry-run` changes nothing; `setup --yes --import` works and `doctor` exits 0; the stand-in's sums are the same; `uninstall --yes` gives the links and `init.lua` back, and Rex loads the stand-in v3 again and nothing of 1.x.
- [x] `smoke_uninstall_blocked`: the same with a file of the user's in `extensions`: exit 1, `rx config reload` works, and nothing of v3 or 1.x is on; after the file is moved away, a second uninstall finishes.
- [x] `smoke_setup_killed`: `setup` and `uninstall` stopped with `kill -9` by PID at three points each; after each `rx config reload` succeeds, and the next run finishes.
- [x] Tests: guards before and after each; the stand-in's log proves that it really loads before setup.
- [x] run tests - must pass (`make check-setup`)

### Task 38: E2E: update to a second version

**Files:**
- Modify: `tools/test-setup.sh`

**Depends on:** Task 31, Task 37

- [x] Build 9.0.0 and 9.1.0 from the same `$N/src`, both with `releases` on `http://127.0.0.1:<port>` (Approach 17); 9.1.0 has one more line in a Lua file (a log mark). Lay out `latest/download/checksums.txt` and `download/v9.1.0/<archive>`, and serve them with `python3 -m http.server --bind 127.0.0.1`, stopped by its PID.
- [x] `smoke_update`: setup with 9.0.0; a Hub run of a stub agent that waits; `update --yes`; then `version` is 9.1.0, `version.lua`, `plugin.loaded` and the running daemon too; the server's log has the mark; the sidecar is the same block and draws; the Hub agent has the same PID and still takes a message; `doctor` exits 0.
- [x] `smoke_update_bad_sum`: a wrong sum exits 1, and the binary, Lua and daemon stay 9.0.0. `smoke_update_latest`: on 9.1.0 it says that it is the newest.
- [x] Tests: the guard fails a binary whose strings don't have the 127.0.0.1 address, before any `update` runs; the HTTP log has only the two expected paths.
- [x] run tests - must pass (`make check-setup`)

### Task 39: Verify acceptance criteria

**Files:** none (read and run only)

**Depends on:** Task 9, Task 27, Task 35, Task 38

- [x] `make check`, `make check-release`, `make check-isolated` and `make check-flaky` are green, with no skipped suite.
- [x] The features work: a fresh setup, setup over v3's links, over 2.0 and over a 1.x clone; `--dev`; doctor without problems after each; update with a Hub agent running; uninstall that leaves the HOME as it was, and a blocked one that Rex can still load.
- [x] Deleted: `git grep -n 'v1_actions\|assets/rex\|plugin-pond' -- internal lua assets tools plugins` shows only the 2.0 record's handling, tests that start from 2.0, and the `--only` answer. `git grep -n '1\.0\.2' -- internal` shows only `internal/rex/client_test.go`.
- [x] No way to another release address in a release build: `git grep -n 'releases' internal` shows only the variable and its uses.
- [x] Nothing real was touched: `git status` in this repo, v3's and 1.x's; the sums of Task 1 are the same (the user's live v3 writes in its state folder, so only those files are compared); no `/tmp/r.*`, `/tmp/raptorpack-*` or `dist/` left. Then `/tmp/s6-real-before.txt` goes.

### Task 40: Update documentation

**Files:**
- Modify: `docs/raptorpack/design.md`, `docs/raptorpack/developing.md`, `docs/raptorpack/tasks.md`, `CHANGELOG.md`

**Depends on:** Task 39

- [x] `design.md`, the "2.5" section: a "Stage 6" part with the items, linked folders and managed links, the order of writes, what needs what, the switches and what uninstall turns on again, v3's adoption, the import table, reload, the Lua version, update, purge, the embedded marketplace, the cask. Mark the 2.0 parts on the Rex plugin, `v1_actions` and `plugin-*` as replaced.
- [x] `developing.md`: `setup --dev`, `make check-setup`, `make check-release`, `releases` in test builds, `testenv.Home`, `wantLoadable`, the guards in `testlib.sh`, `embed.go`. `assets/rex/` goes from its tables.
- [x] `tasks.md`: `plugin call` and `v1_actions` go. `CHANGELOG.md`: a stage 6 entry under v2.5.0 (unreleased).
- [x] Test: Markdown links resolve; `grep -rn 'until stage 6\|come in stage 6\|assets/rex/test.lua' docs/raptorpack` prints nothing.

## Decisions

1. **The cask stays**, so 2.0 users update with `brew upgrade` (Approach 16).
2. **The embedded marketplace replaces a known `raptorpack` one, but only safely** (Approach 9): options and enabled state are saved first, a project or local scope makes the item unavailable, and uninstall puts the earlier source back or keeps the marketplace while other plugins use it. Stage 7 has a by-hand check with the real `claude`: a replacement with options, a disabled plugin and a second plugin, then an uninstall.
3. **`config.toml` wins over v3's `settings.lua`**, and setup lists the values that lost (Approach 11).
4. **`pond.auto_show = false`** for v3 users who never set it (Task 26).
5. **Setup and uninstall reload Rex's configuration themselves**, after their writes (Approach 12). That also runs the rest of the user's `init.lua` again.
6. **Lines that were off before 2.5 stay off after uninstall** (Approach 7), also for users who come from 2.0 without v3.
