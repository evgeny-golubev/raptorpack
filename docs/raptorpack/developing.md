# Developing raptorpack

How raptorpack works is in [design.md](design.md). This page is about building,
testing and trying it.

## Building

You need Go (the version in `go.mod`) and `golangci-lint`. Node is optional: it
runs the tests of the Pi and OpenCode files.

```sh
make build
bin/raptorpack help
```

The version is `2.0.0-dev` plus the commit. Uncommitted changes don't show in it.
Hooks and `hook-test` refuse a daemon of another version, but two builds of the
same commit look the same. So restart the daemon after every build.

`assets/` is embedded in the binary. After a change there, build again and run
`setup --only <item>` again for the item that you changed.

## Make targets

| Target | What it does | What it touches |
| --- | --- | --- |
| `make build` | Builds `bin/raptorpack` | `bin/`, which git ignores |
| `make check` | `go vet`, the linter, the Go tests, and the Node tests when Node is installed | Only temporary folders and the Go and linter caches |
| `make check-isolated` | `make check` with a home folder that can't be read and a wrong `REX_SERVER`, and without cached test results | The same |
| `make check-live` | Tries the Rex client. Prints a `GUESS` line for what nobody has checked in the real Rex yet | **The real Rex.** Creates a session, opens panes in it and destroys it |
| `make check-lua` | Tests `assets/rex/raptorpack.lua` | **Runs in the real Rex,** with every call faked |

Run `make check` after every change, and `make check-isolated` before a stage is
done. Run the last two by hand only, when it's fine to use your Rex. If
`check-live` can't destroy its session, it prints the label of the one to close.

For one package: `go test -race ./internal/daemon`.

## Tests stay away from your Rex and home

- Start a test with `testenv.Isolate(t)` when its package could reach Rex, the
  home folder or an agent. It gives the test an empty `HOME`, its own
  `RAPTORPACK_HOME` and a `PATH` with one empty folder, and clears the variables
  of Rex and the agents.
- Put stub programs into that folder.
- Use `rextest.New(t)` as Rex. In a test `rex.Endpoint` refuses every socket
  outside the temporary folders.
- `assets/rex/test.lua` replaces `rex` and everything that could start a program
  or write a file, before it calls the plugin's `setup`.

## Running a build beside 1.x

Your Rex may run the 1.x Lua from another checkout. Give the build its own folder:

```sh
make build
export RAPTORPACK_HOME="$HOME/.raptorpack-trial"
bin/raptorpack daemon
```

The daemon stays in this pane, and Ctrl-C stops it. In a second pane, with the
same `export`:

```sh
bin/raptorpack status
bin/raptorpack doctor
```

The log is `~/.raptorpack-trial/state/raptorpack.log`, and the settings file is
`~/.raptorpack-trial/config/config.toml`. Don't use a folder in `/tmp`: macOS deletes
old files there, and with them the list of what is installed.

- `RAPTORPACK_HOME` moves only raptorpack's own files. `setup` still changes the
  real files of Rex and the agents. `setup --dry-run` shows what it would change.
- Don't run `setup` without `--only` in a trial. It would install the Rex plugin,
  and Rex doesn't have your `RAPTORPACK_HOME`, so the plugin would start a daemon
  with the normal folders.
- Run `bin/raptorpack uninstall --purge` at the end. Don't delete the folder before
  that: the list of what is installed is in it.

## Live checks

Tests can't show whether Rex and the agents do what we expect. These checks do.
They use your real programs, so run them yourself or agree on it first.

- **Rex:** `make check-live`. Compare its `GUESS` lines with "Not checked live yet"
  in the design, and correct the design, the client and `rextest` where they differ.
- **Agents' hooks:** follow [hook-checks.md](hook-checks.md) and fill in its table.
  It changes the agents' real settings, and says how to undo that.
- **Each stage:** see "Live checks" in its plan in `docs/plans/`.
