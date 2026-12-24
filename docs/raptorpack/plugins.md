# Writing a sidecar plugin

> [!NOTE]
> **Removed in RaptorPack 2.5.** The plugin runtime, strips and the `plugin`
> commands are gone while the sidecar moves to Lua. They come back in a later
> stage. This page describes 2.0.

A plugin is a tab in RaptorPack's sidecar, beside Session, or a strip along the
bottom of each tab, see [Strips](#strips). It is a folder with a `plugin.toml` and
a program in any language. The program reads JSON lines from its
standard input and writes JSON lines to its standard output. RaptorPack draws the
tab, so the program never has to know anything about terminals.

A plugin is a program that runs as you. It can read and change all that you can,
and nothing limits it. So install only what you would also run by hand.

## A small one

`plugin.toml`:

```toml
name = "hello"
protocol = 1
title = "Hello"
command = ["python3", "hello.py"]
```

`hello.py`, in the same folder:

```python
import json, sys

def send(**message):
    print(json.dumps(message), flush=True)

for line in sys.stdin:
    message = json.loads(line)
    if message["type"] == "context":
        send(type="render", rows=[[{"text": "Agent: " + (message["agent"] or "none")}]])
    elif message["type"] == "key":
        send(type="unused", key=message["key"])
```

Install it and turn it on:

```sh
raptorpack plugin install ./hello
raptorpack plugin enable hello
```

A few seconds later each open sidecar has a tab Hello. In a tab with an agent but
without a sidecar, `raptorpack sidecar toggle` opens one.

You can also try it without RaptorPack:

```sh
echo '{"type":"context","agent":"claude","turn_files":[]}' | python3 hello.py
```

## The manifest

`plugin.toml` has these keys, all in lower case. Any other key is an error.

| Key | Value |
| --- | --- |
| `name` | Needed. `a-z`, `0-9` and `-`, starting with a letter or digit. Not `changes`, `tasks`, `reminders` or `pond`, which are built in |
| `protocol` | Needed. Always `1` |
| `title` | Needed. The text of the tab, or the label of the strip's pane |
| `command` | Needed. The program and its arguments, as a list |
| `version` | Any text. `plugin list` shows it |
| `place` | `"tab"`, the default, for a tab in the sidecar, or `"pane"` for a strip, see [Strips](#strips) |
| `needs` | A list with `"agent"`, `"repo"`, `"actions"` or `"tab"`. The first two only tell the user at the installation what the plugin is about. `"tab"` brings the [`tab`](#to-the-plugin) message |
| `[[actions]]` | Only with `"actions"` in `needs`, and then at least one |

The first word of `command` is one of these:

- **With a `/`,** such as `./hello`: a file in the plugin's folder. It must be
  executable (`chmod +x`). It can't be a full path, or lead out of the folder, also
  not through a link.
- **Without a `/`,** such as `python3`: a program on `PATH`.

The plugin starts in its own folder, so `["python3", "hello.py"]` finds its file. No
shell is used.

The `PATH`, like all other variables, is that of RaptorPack's daemon, which Rex
starts. It isn't the one of your shell. RaptorPack adds `/opt/homebrew/bin`,
`/usr/local/bin`, `~/.local/bin` and `~/.cargo/bin`. `plugin install` also looks on
your shell's `PATH`. So it can accept a program, for example one from nvm, that the
daemon doesn't find later. The tab says so then.

An action has a `name` and the names of its arguments. Both may have `a-z`, `0-9`,
`-` and `_`, and start with a letter or digit. No name may be there twice. The values
of arguments are always text.

```toml
name = "notes"
version = "1.2.0"
protocol = 1
title = "Notes"
command = ["python3", "notes.py"]
needs = ["repo", "actions"]

[[actions]]
name = "add"
args = ["text", "due_date"]

[[actions]]
name = "list"
```

Agents and scripts call an action with `raptorpack plugin call`, see
[Actions](#actions).

## Installing

| Command | What it does |
| --- | --- |
| `raptorpack plugin install <folder or git URL>` | Copies the plugin, checks the copy, shows what is in it, and asks. `--yes` skips the question, and is needed without a terminal |
| `raptorpack plugin enable <name>` | Adds its tab after the others, or its strip |
| `raptorpack plugin disable <name>` | Removes the tab and ends the plugin. Its files stay |
| `raptorpack plugin remove <name>` | Turns it off and deletes its folder, without a question. Its data stays |
| `raptorpack plugin list [--json]` | Shows all plugins, and why one can't be loaded |
| `raptorpack plugin call <name> <action> [key=value…]` | Calls an action of a plugin that is on, see [Actions](#actions) |

- The installed copy is in `~/.config/raptorpack/plugins/<name>/`. `.git` isn't
  copied. A link that has a full path, or leads out of the plugin's folder or to
  nothing, is refused.
- A git URL has a `:`, such as `https://…` or `git@host:…`. Only the newest commit is
  fetched, without submodules.
- **To update,** install it again. The new copy replaces the whole folder, so never
  save anything there. A process of the old version that still runs has lost its
  files, so close each open sidecar that runs the plugin and open it again.
- The setting is the list `plugins` in `~/.config/raptorpack/config.toml`, in the
  order of the tabs. Press `,` in the sidecar to turn plugins on and off and to move
  them. Open sidecars follow a change within a few seconds.
- The plugin's own data is in `~/.local/state/raptorpack/plugins/<name>/`, its
  `data_dir`. It stays after an update and after `plugin remove`, which prints the
  folder. `raptorpack uninstall --purge` leaves the plugins that you installed and
  their data, and names them. In 2.5 it deletes only the data of Changes, Tasks,
  Reminders and the pond.

**While you work on a plugin,** link your folder instead of copying it. The link
needs the plugin's name:

```sh
mkdir -p ~/.config/raptorpack/plugins
ln -s "$PWD/hello" ~/.config/raptorpack/plugins/hello
raptorpack plugin enable hello
```

After a change, close the sidecar and open it again.

## The life of the process

**One process per open sidecar.** It starts when the user first shows the plugin's
tab in that sidecar, and runs until the sidecar closes, the plugin is turned off or
the daemon stops. So before the first visit a tab has no badge. A plugin with actions
can also have one process for them, see [Actions](#actions). All processes of a
plugin share one `data_dir`: write files there through a lock, or through a temporary
file and a rename. A strip has its own life, see [Strips](#strips).

**The start.** The first messages are always `init`, `context`, `resize` and
`visible`. A plugin with `"tab"` in `needs` that is shown also gets `tab` before
`visible`, once RaptorPack has one. Then come keys, clicks and the other messages
as they happen. Until the first `render` the tab says `Starting Hello…`.

**While the tab is hidden** the process goes on. It can still send a badge or new
rows, but should do less. While the sidecar itself is behind another tab of Rex, no
new `context` comes.

**The end.** The plugin gets `shutdown`, and then its input ends. A program that
reads until the end of its input needs nothing else. After 2 seconds RaptorPack
sends `TERM` to the plugin's process group, and 1 second later `KILL`. The same group
is ended when the program ends and leaves others behind. A program that the plugin
started in a session of its own isn't reached.

**A crash** is every end that RaptorPack didn't ask for, also one with exit code 0.

- The tab shows the last line that the program wrote to standard error, else the exit
  code. So write the reason last. The error stays until the next `render`.
- The plugin starts again after 1, 2 and 4 seconds, with the same first messages. The
  fourth crash is final.
- When the user shows another tab and then this one again, or comes back from another
  tab of Rex, it starts at once and the count begins anew.

**Limits:**

| Limit | Then |
| --- | --- |
| `plugin.toml` has at most 1 MiB | The plugin can't be loaded |
| A line has at most 1 MiB (1,048,576 bytes), with its line end | A longer one from the plugin ends it, as a crash. A `call` that would be longer fails at once, and the plugin doesn't get it |
| A plugin has to take each message within 10 seconds | It is ended, as a crash. Do slow work in another thread |
| 400 MB in 10 seconds. Each message counts as 100,000 bytes more, so that is about 4,000 short messages | It is ended, as a crash |
| A tab has at most 5,000 rows | The rest is left out |
| At most 256 keys, clicks and answers wait for a slow plugin | Later ones are lost, and a key does what it does on Session |
| The text of an input has at most 10,000 bytes, also its `value` | The rest is cut |
| A `notify` shows at most 4 rows | The rest is cut |

**The log** is `~/.local/state/raptorpack/raptorpack.log`. Standard error, `log`
messages and lines that RaptorPack couldn't read go there, up to 500 bytes of each
and up to 100 a minute.

## Messages

Each message is one line of JSON in UTF-8 with a `type`. Send a line end after each,
and flush your output, as many languages keep it back when it goes to a program.
Ignore types and fields that you don't know, since later versions may add some.
RaptorPack does the same with yours. A line that isn't JSON, or has a wrong value in
a field, is only logged.

### To the plugin

| Type | When |
| --- | --- |
| `init` | First, once |
| `context` | At the start, and when something in it changes |
| `resize` | At the start, and when the room for rows changes |
| `visible` | At the start, and when the tab is shown or hidden |
| `tab` | Only with `"tab"` in `needs`: the agents and panes of the plugin's Rex tab, at the start and when they change |
| `key` | A key was pressed in the tab |
| `click` | A part of a row with an `id` was clicked |
| `input` | The user answered an `ask_input` |
| `call` | An action is called, see [Actions](#actions) |
| `shutdown` | The plugin has to end |

A `context`, `resize`, `visible` or `tab` that you haven't read yet is replaced by a
newer one.

**`init`**

```json
{"type":"init","protocol":1,"theme":"claude","cols":52,"rows":40,"data_dir":"/Users/me/.local/state/raptorpack/plugins/hello"}
```

`theme` is the agent at the start, as in `context`. `cols` and `rows` are the same as
in `resize`. `data_dir` exists already.

**`context`** is about the agent that the sidecar shows.

```json
{"type":"context","agent":"claude","cwd":"/work/shop/api","repo":"/work/shop","turn_files":[{"path":"/work/shop/api/cart.go","status":"M","added":1,"removed":1,"patch":"diff --git a/api/cart.go b/api/cart.go\n--- a/api/cart.go\n+++ b/api/cart.go\n@@ -3,1 +3,1 @@\n-const limit = 10\n+const limit = 20\n"},{"path":"/work/shop/api/cart_test.go","status":"A","added":4000,"removed":0,"patch":"","cut":true}],"last_prompt_at":1797512400,"session_id":"s1","window_id":"w3"}
```

| Field | Value |
| --- | --- |
| `agent` | `claude`, `codex`, `agy`, `pi`, `opencode` or `cursor`. Empty without an agent |
| `cwd` | The folder that the agent works in |
| `repo` | The top folder of its git repository. Empty outside git |
| `turn_files` | The files that the agent changed in its last turn, or so far in the running one. Always a list |
| `turn_unknown` | `true` while RaptorPack has not found or not read the agent's session, so `turn_files` is empty. Else it isn't there |
| `last_prompt_at` | When the user last sent a prompt, in seconds since 1970, or 0 |
| `session_id`, `window_id` | Rex's IDs of the session and the tab |

What isn't known is empty or 0. Each of `turn_files` has:

| Field | Value |
| --- | --- |
| `path` | The full path |
| `status` | As in git: `A` for a new file, `M` for a changed one, `D` for a deleted one |
| `added`, `removed` | Numbers of lines |
| `patch` | What changed, as a unified diff that can be saved as a file |
| `cut` | `true` when some or all of the patch is missing. Else it isn't there |

A patch is cut when the turn changed a lot, when the message would be over 1 MiB, or
when the agent didn't say what it changed. With very many files the last ones are
missing too. `repo` has links resolved and `path` may not, so resolve both before you
compare them.

**`resize`**

```json
{"type":"resize","cols":52,"rows":39}
```

`cols` is how wide a row can be, and RaptorPack cuts a longer one. `rows` is how many
of your rows fit at once, with the pinned ones and without the footer. So the first
`footer` brings a `resize` with one row less. An open input and a notice also change
`rows` for a moment.

**`visible`**

```json
{"type":"visible","visible":false}
```

**`tab`** is about the Rex tab that the plugin is in: the tab of its sidecar, or of
its strip. It comes only with `"tab"` in `needs`, at most every 250 ms, and only
while the plugin is shown. Then it comes before `visible`, so you can draw the new
tab at once. A plugin that starts hidden gets its first `tab` when it is shown.

```json
{"type":"tab","agents":[{"block":"b2","agent":"claude","name":"Fix the cart","model":"claude-opus-4-1","effort":"high","state":"working","started":1797512400,"pid":4242,"transcript":"/Users/me/.claude/projects/-work-shop/5f1c.jsonl","cwd":"/work/shop","focused":true,"subagents":[{"type":"Explore","description":"Find the cart tests","started":1797512460}]}],"panes":[{"block":"b2","label":"","program":"claude","pid":4242,"started":1797512400,"cwd":"/work/shop","exit":null,"port":0,"focused":true},{"block":"b3","label":"","program":"bun","pid":4300,"started":1797512100,"cwd":"/work/shop/web","exit":null,"port":3000,"focused":false},{"block":"b4","label":"","program":"zsh","pid":4100,"started":1797511000,"cwd":"/work/shop","exit":1,"port":0,"focused":false}]}
```

`agents` has each agent of the tab, `panes` each pane, also those of the agents.
Both leave out the plugin's own pane, every plugin's strip, sidecars, the Agent
Dashboard, the settings float, and View and Diff panes. Both are always lists.
Times are in seconds since 1970, and what isn't known is empty, 0 or `null`. When the
message would be over 1 MiB, the last subagents are missing, and then the last panes
and agents.

| Field of an agent | Value |
| --- | --- |
| `block` | Rex's ID of its pane |
| `agent` | `claude`, `codex`, `agy`, `pi`, `opencode` or `cursor` |
| `name` | The session's title |
| `model`, `effort` | As the agent reports them |
| `state` | `working`, `idle`, `blocked` (waiting for the user), `done`, `error` or `unknown` |
| `started` | When it started |
| `pid` | Its process |
| `transcript` | The path of its session's transcript |
| `cwd` | The folder that it works in |
| `focused` | Whether its pane has the focus |
| `subagents` | Its running subagents, each with `type`, `description` and `started` |

| Field of a pane | Value |
| --- | --- |
| `block` | Rex's ID of the pane |
| `label` | The pane's label in Rex |
| `program` | The program in front, such as `nvim`, or the shell |
| `pid`, `started`, `cwd` | That program's process, when it started, and its folder |
| `exit` | The shell's last exit code, `null` when unknown |
| `port` | A port that the program listens on, or 0 |
| `focused` | Whether the pane has the focus |

**`key`**

```json
{"type":"key","key":"enter"}
```

**`click`** has the `id` from the row.

```json
{"type":"click","id":"file-3"}
```

**`input`** has the `id` of the `ask_input`. There is no `text` when the user
cancelled it. An empty answer has an empty `text`.

```json
{"type":"input","id":"rename","text":"New name"}
{"type":"input","id":"rename"}
```

**`call`** asks for an action. Answer with a `result` that has the same `id`.
`args` has only the arguments that were given, and may be missing.

```json
{"type":"call","id":"7","action":"add","args":{"text":"Buy milk"}}
```

**`shutdown`**

```json
{"type":"shutdown"}
```

### From the plugin

| Type | What it does |
| --- | --- |
| `render` | Sets all that the tab shows |
| `unused` | Gives a key back to RaptorPack |
| `badge` | Sets a short text beside the tab's title |
| `open` | Shows a file or a diff in a float |
| `ask_input` | Asks the user for a line of text |
| `notify` | Shows a text at the bottom of the sidecar for 5 seconds |
| `log` | Writes a line to RaptorPack's log |
| `result` | Answers a `call` |
| `focus` | Focuses a pane of the plugin's tab |

**`render`** always has the whole tab, also the rows that don't fit. RaptorPack
scrolls.

```json
{"type":"render","rows":[[{"text":"main","style":"accent bold"}],[{"text":"cart.go ","style":"reverse","id":"file-1"},{"text":"+1","style":"add reverse","id":"file-1"}],[]],"footer":[{"text":"Enter opens the diff","style":"dim"}],"pinned":1,"selected":[1,1]}
```

| Field | Value |
| --- | --- |
| `rows` | A list of rows. A row is a list of parts, and an empty list is an empty row |
| `footer` | One row that stays at the bottom |
| `pinned` | How many of the first rows stay on top while the others scroll. With too little room they scroll too |
| `selected` | The first and the last selected row, counted from 0, with the pinned ones. RaptorPack scrolls them into view, but doesn't mark them: give them a style yourself |

Only `rows` is needed. A part has a `text`, and can have a `style`, an `id`, and
colours `fg` and `bg`. Control characters and escape codes are removed from texts,
and a tab or a line end becomes a space.

When the user scrolls the selected rows out of view, they stay out of view until a
key or a click selects something else.

When several `render` come within 50 ms, only the last one is drawn. The same goes
for `badge`, `ask_input` and `notify`. Of several `open` at once, only the last one
opens.

**Styles** are names with spaces between them:

| Name | Looks |
| --- | --- |
| `accent` | The colour of the shown agent, such as orange for Claude and blue for Codex |
| `add` | Green |
| `del`, `error` | Red |
| `warn` | Yellow |
| `bold`, `dim`, `reverse` | Can be combined with a colour |

The last colour wins, and unknown names do nothing. When another agent is shown,
RaptorPack draws `accent` in its colour without a new `render`.

**Colours.** `fg` is the colour of the text and `bg` that of the background, each as
`#rrggbb`. They win over the colour of `style`, whose `bold`, `dim` and `reverse`
still count. Another value does nothing.

```json
{"type":"render","rows":[[{"text":"▄▀▄","fg":"#d97757","bg":"#1e1e2e"},{"text":" claude","style":"bold"}]]}
```

**Clicks.** A left click on a part with an `id` sends a `click`. Any text can be an
`id`, and several parts can have the same one. When all parts of a row have the same
`id`, the empty rest of the row belongs to it too.

**`unused`** has to follow every `key` that your plugin has no use for. Else scrolling
and the settings key don't work in your tab.

```json
{"type":"unused","key":"pgdown"}
```

RaptorPack then does what the key does on Session:

| Key | What it does |
| --- | --- |
| `j`, `down`, `k`, `up` | Scroll by a row |
| `space`, `pgdown`, `b`, `pgup` | Scroll by a page |
| `g` | Goes to the top |
| `esc` | Shows the agent of the focused pane again |
| `,` | Opens the settings |

These keys never reach a plugin: `1` to `9`, `tab`, `left` and `right`, which change
the tab, and `ctrl+c`, which closes the sidecar.

A letter or sign is the key itself, also a capital one: `a`, `A`, `?`. Others have
names: `enter`, `esc`, `space`, `backspace`, `delete`, `up`, `down`, `home`, `end`,
`pgup`, `pgdown`, `f1`. With modifiers they are `ctrl+a`, `alt+enter`, `shift+up`,
`shift+tab`. Pasted text only goes into an open input.

**`badge`** has at most 20 columns. An empty text removes it.

```json
{"type":"badge","text":"3"}
```

**`ask_input`** opens an input in place of the footer. `value` is the text to start
with, and can be left out.

```json
{"type":"ask_input","id":"rename","title":"New name","value":"Old name"}
```

Until it is answered, all keys go to the input. `Enter` accepts, and `Esc` or a change
of the tab cancels. When your tab is hidden, the input waits there. A second
`ask_input` replaces the open one, which then gets no `input`.

**`notify`** also shows while another tab of the sidecar is shown. It doesn't say which
plugin it is from.

```json
{"type":"notify","text":"Saved the notes"}
```

**`log`**

```json
{"type":"log","text":"fetched 12 items"}
```

**`result`** has the `id` of the `call`, and any JSON as `result` or a text as `error`.

```json
{"type":"result","id":"7","result":{"added":true}}
{"type":"result","id":"7","error":"there is no list with this name"}
```

**`focus`** gives the focus to a pane, by the `block` from `tab`. A pane outside the
plugin's tab isn't focused, and that is only logged.

```json
{"type":"focus","block":"b3"}
```

### Opening files and diffs

**`open`** shows something in a float over the tab. A second one replaces the first.
When the user closes it, the sidecar gets the focus back.

```json
{"type":"open","kind":"file","path":"/work/shop/README.md","line":12}
{"type":"open","kind":"diff","path":"api/cart.go","mode":"head"}
{"type":"open","kind":"diff","path":"api/cart.go","mode":"base","base":"origin/main"}
{"type":"open","kind":"patch","path":"/Users/me/.local/state/raptorpack/plugins/hello/patch-x1/cart.go.patch"}
```

| `kind` | Shows |
| --- | --- |
| `file` | The file, from `line` on when there is one. Lines count from 1 |
| `diff` | What git says about the file, by `mode` |
| `patch` | A patch file that your plugin wrote |

| `mode` | Compares |
| --- | --- |
| `staged` | The index with the last commit |
| `unstaged` | The file with the index |
| `head` | The file with the last commit. Fails in a repository without commits |
| `base` | The file with the commit in `base`, which can also be a branch. It can't start with `-` or have a space |
| `untracked` | The file with nothing, so all of it is new. For files that git doesn't have yet |

**Paths.** A path is a full one, or relative to `repo`, or to `cwd` outside git. A
`file` or `diff` has to be in `repo`, in `cwd` or in your `data_dir`, and a `patch` in
`data_dir`. Links are followed first, so a `file` or `patch` that leads outside is
refused. The `diff` of a link only shows where it leads, so only the folder of the link
counts. A deleted file can have a diff. When RaptorPack refuses to open something, it says why at
the bottom of the sidecar.

**Patch files.** Each patch needs a file of its own, with a full path in `data_dir`.
RaptorPack deletes it when the float closes or can't open, so a file that you use
again could be deleted too early. The float's title is the file's name without
`.patch`. To have a nice one, give each patch its own folder:

```python
import os, tempfile

def open_patch(data_dir, name, patch):
    folder = tempfile.mkdtemp(prefix="patch-", dir=data_dir)
    path = os.path.join(folder, name + ".patch")
    with open(path, "w", encoding="utf-8") as file:
        file.write(patch)
    send(type="open", kind="patch", path=path)
```

RaptorPack deletes only the file. Your plugin has to remove the empty folders, for
example before the next patch. Leave folders that are less than a minute old, since
the process of another sidecar may be about to use one.

## Strips

With `place = "pane"` the plugin has no tab in the sidecar. It gets a strip instead:
a pane along the bottom of each Rex tab with an agent, as wide as the tab, about 9% of
its height and at least 3 rows high. Its label is the plugin's `title`. The built-in
crab pond is such a plugin.

```toml
name = "clock"
protocol = 1
title = "Clock"
command = ["python3", "clock.py"]
place = "pane"
needs = ["tab"]
```

- **Opening.** While auto-show is on, a strip opens when its tab gets its first
  agent. It closes after the last one. One that the user closed stays closed until
  the tab has no agent. Auto-show is one setting for all strips:
  `raptorpack strip auto-show on|off`, or `[pond] auto_show` in `config.toml`.
  `raptorpack strip toggle <name>` opens or closes one by hand, also in a tab without
  an agent. The Agent Dashboard's tab gets
  none, and nor does a tab that has a pane with the same label that RaptorPack didn't
  open.
- **One process per open strip.** It starts when the strip opens and ends when it
  closes, and `raptorpack pane plugin <name>` in the strip draws it. `visible` is
  `true` while the strip's Rex tab is the one shown.
- **What it gets.** The same first messages, with an empty `context`, since a strip
  belongs to no agent: use `tab`. `resize` has the strip's whole size.
- **What it draws.** Only `rows`, from the top, as many as fit: nothing scrolls.
  `footer`, `pinned` and `selected` do nothing, and so do `badge`, `open`,
  `ask_input`, `notify` and `unused`. Every key but `ctrl+c`, which closes the
  strip, comes as a `key`, and clicks come as in a tab. `focus` and `log` work.
- **A crash** shows in the strip as in a tab. After the fourth, it starts again when
  the user shows another Rex tab and then this one.

## Actions

An agent, a script or the user calls an action of the manifest with:

```sh
raptorpack plugin call notes add text="Buy milk" due_date=2026-12-20
```

- Each argument is `key=value`, with each key once. The value can be empty, and can
  start with `-`.
- The command starts the daemon when it isn't running. It prints the `result` as
  JSON and exits 0. A plugin's `error`, and every other failure, goes to standard
  error with exit code 1. A call without a plugin or action, an argument without
  `=`, or a key given twice exits 2.
- The daemon checks the call against the manifest before the plugin sees it. It
  refuses an unknown plugin or action, and an argument that the action doesn't list.
  Any argument may be left out, so check yourself that the ones you need are there.
- It refuses a plugin that is off, so an agent can't make a plugin run that the user
  turned off.

**Where the call goes.** To the plugin's process in an open sidecar, when one runs
there. Else the daemon starts a process of its own for actions. It gets the same
first messages, but with 0 `cols` and `rows`, an empty `context` and `visible`
`false`. It is never shown, so it gets no keys, and what it sends for a tab is
dropped. It ends after 5 minutes without a call, when the plugin is turned off, and
with the daemon. After a crash it isn't started again: the next call starts a new
one.

**Time.** The daemon waits 20 seconds for the `result`. Then the call fails, and a
`result` that comes later is dropped. When the process ends before it answers, the
call fails with the reason that the tab would show. In both cases it isn't tried
again, and the error ends with "The action may have been done all the same". Calls
can overlap, each with its own `id`. A plugin has to take each message within 10
seconds, so do a slow action in another thread, and send its `result` from there.

## A complete plugin

It shows the agent and the files of its last turn. `j` and `k` select a file, and
`Enter` or a click opens its diff.

`plugin.toml`:

```toml
name = "last-turn"
version = "1.0.0"
protocol = 1
title = "Last turn"
command = ["./last-turn.py"]
needs = ["agent", "repo"]
```

`last-turn.py`, after `chmod +x last-turn.py`:

```python
#!/usr/bin/env python3
import json, os, sys

agent, files, at = "", [], 0

def send(**message):
    print(json.dumps(message), flush=True)

def draw():
    rows = [[{"text": agent or "No agent", "style": "accent bold"}], []]
    for f in files:
        here = " reverse" if f is files[at] else ""
        parts = [(f["status"] + " ", "dim"), (os.path.basename(f["path"]), ""),
                 (f" +{f['added']}", "add"), (f" -{f['removed']}", "del")]
        rows.append([{"text": t, "style": s + here, "id": f["path"]} for t, s in parts])
    chosen = {"selected": [at + 2, at + 2]} if files else {}
    send(type="render", rows=rows, pinned=2, footer=[{"text": "Enter opens", "style": "dim"}], **chosen)

def open_file():
    mode = "untracked" if files[at]["status"] == "A" else "head"
    send(type="open", kind="diff", path=files[at]["path"], mode=mode)

for line in sys.stdin:
    message = json.loads(line)
    kind, key = message["type"], message.get("key")
    if kind == "context":
        agent, files = message["agent"], message["turn_files"]
        at = max(0, min(at, len(files) - 1))
    elif kind == "key" and files and key in ("j", "k"):
        at = max(0, min(at + (1 if key == "j" else -1), len(files) - 1))
    elif kind == "key" and files and key == "enter":
        open_file()
    elif kind == "key":
        send(type="unused", key=key)
    elif kind == "click" and message["id"] in [f["path"] for f in files]:
        at = [f["path"] for f in files].index(message["id"])
        open_file()
    draw()
```

The diff comes from git, so it also has changes from before the last turn. Once the
agent has committed, that of a changed file is empty, but a new file always shows
whole. To show only the turn, save the file's `patch` as above, unless it has `cut`.
