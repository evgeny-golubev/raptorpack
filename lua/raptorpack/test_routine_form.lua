-- Run: sh tools/test-server.sh (a throwaway Rex Server, TZ=UTC).
local real, getenv = rex, os.getenv
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local modules = { "format", "theme", "snap", "cli", "box_routines", "routine_steps", "prompt_steps", "routine_form" }
local st, form

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

os.getenv = function(name)
	return name == "HOME" and "/home/me" or getenv(name)
end

--- Rex's text field, as far as the float uses it.
local function field(opts)
	local fd = { text = opts.text }
	function fd:key(ev)
		if ev.key == "backspace" then
			self.text = self.text:sub(1, -2)
		elseif ev.text then
			self.text = self.text .. ev.text
		else
			return false
		end
		return true
	end
	function fd:insert(text)
		equal(text:find("\n", 1, true), nil, "Rex drops a newline")
		self.text = self.text .. text
	end
	return fd
end

local function load(answer)
	st = { tasks = {}, runs = {}, answer = answer, refusals = {} }
	rex = setmetatable({
		every = function(delay, fn)
			equal(delay, form.POLL, "the only timer")
			st.poll = fn
			return {
				stop = function()
					st.stopped = true
				end,
			}
		end,
		call = function(method, args)
			equal(args.session_id, "s1", "the float's session")
			if method == "session.view" then
				return { view = { windows = { { focused_block_id = "b2" }, { focused_block_id = st.focus or "b7" } } } }
			end
			equal(method, "session.focus_block", "the only other call")
			st.back = args.block_id
		end,
		block_type = function(def)
			st.def = def
		end,
		tui = {
			field = field,
			style = function()
				return function(text)
					return text
				end
			end,
		},
	}, { __index = real })
	for _, name in ipairs(modules) do
		package.loaded["extensions.raptorpack." .. name] = dofile(dir .. name .. ".lua")
	end
	form = package.loaded["extensions.raptorpack.routine_form"]
	local cli = package.loaded["extensions.raptorpack.cli"]
	cli.json = function(argv)
		st.asked = table.concat(argv, " ")
		return st.answer, "the daemon is gone\nmore"
	end
	cli.run = function(argv)
		st.runs[#st.runs + 1] = table.concat(argv, "|")
		local why = table.remove(st.refusals, 1)
		return not why, why
	end
end

local function run(upto)
	while #st.tasks > 0 do
		local tasks, left = st.tasks, {}
		st.tasks = {}
		local ran = false
		for _, t in ipairs(tasks) do
			if t.delay < (upto or 1) then
				ran = true
				t.fn()
			else
				left[#left + 1] = t
			end
		end
		for _, t in ipairs(st.tasks) do
			left[#left + 1] = t
		end
		st.tasks = left
		if not ran then
			return
		end
	end
end

--- A part of the screen, `cut` and drawn into as Rex's frame.
local function part(screen, x, y, width, height)
	local p = { width = width, height = height }
	function p:cut_top(n)
		return part(screen, x, y, width, n), part(screen, x, y + n, width, height - n)
	end
	function p:cut_left(n)
		return part(screen, x, y, n, height), part(screen, x + n, y, width - n, height)
	end
	function p:field(fd)
		assert(width > 0 and height == 1, "the field's place")
		screen.field = { x = x, y = y, text = fd.text }
	end
	function p:print(_, row, ...)
		screen[row] = table.concat({ ... })
	end
	return p
end

--- The screen, with the field's text in its place.
local function draw(b, width, height)
	local screen = {}
	st.def.draw(b, part(screen, 0, 0, width or 60, height or 24))
	local lines = {}
	for y = 1, height or 24 do
		local line = screen[y] or ""
		if screen.field and screen.field.y == y - 1 then
			local fd = screen.field
			local left = real.text.truncate(line, fd.x)
			local rest = line:sub(#left + 1)
			assert(rest:sub(1, #fd.text):match("^ *$"), "the field covers text")
			line = left .. fd.text .. rest:sub(#fd.text + 1)
		end
		lines[y] = line:gsub("%s+$", "")
	end
	return (table.concat(lines, "\n"):gsub("\n+$", "\n"))
end

local function reopen(state, action, name)
	local options = { action = action, name = name, session = "work", session_id = "s1", back = "b1" }
	local b = { id = "b7", options = options, state = state, cache = {} }
	b.after = function(_, delay, fn)
		st.tasks[#st.tasks + 1] = { delay = delay, fn = fn }
	end
	b.redraw = function() end
	b.close = function(self)
		st.closed = true
		st.def.close(self)
	end
	draw(b)
	run()
	return b
end

local function open(action, name, answer)
	load(answer)
	return reopen({}, action, name or "")
end

local function press(b, ...)
	for _, key in ipairs({ ... }) do
		st.def.key(b, { key = key, text = #key == 1 and key or nil })
		run()
	end
end

local function typed(b, text)
	for ch in text:gmatch(".") do
		st.def.key(b, { key = ch == " " and "space" or ch, text = ch })
	end
end

local function click(b, needle)
	local y = 0
	for line in draw(b):gmatch("([^\n]*)\n") do
		y = y + 1
		local at = line:find(needle, 1, true)
		if at then
			st.def.on.mouse(b, { kind = "press", button = "left", x = real.text.width(line:sub(1, at - 1)) + 1, y = y })
			run()
			return
		end
	end
	error(needle .. ": not on the screen", 2)
end

local function has(b, needle)
	local screen = draw(b)
	if not screen:find(needle, 1, true) then
		error(needle .. ": not in\n" .. screen, 2)
	end
end

local folders = { folders = { "/home/me/src/api", "/srv" } }
local nightly = {
	name = "nightly",
	agent = "codex",
	model = "",
	mode = "oneshot",
	existing = false,
	folder = "/home/me/src/api",
	session = "work",
	tab_name = "",
	schedule = "0 9 * * *",
	limit = 0,
	prompt = "fix it\nthen test",
	enabled = true,
	added_by = "",
}

local function answer(change)
	local a = { folders = folders.folders }
	for k, v in pairs(change) do
		a[k] = v
	end
	return a
end

local tests = {}

function tests.add_goes_step_by_step()
	local b = open("add", "", folders)
	equal(st.asked, "routine form add --block b7", "what it shows")
	has(b, "Such as nightly review")
	typed(b, "Nightly review")
	press(b, "enter")
	press(b, "down")
	equal(
		draw(b),
		[[
╭ ADD ROUTINE ──────────────────────────────── step 2 of 6 ╮
│ ✓ Name       Nightly review                              │
│ ▸ Folder                                                 │
│              Type to filter, or a full path              │
│              ~/src/api                                   │
│            ▸ /srv                                        │
│   Prompt                                                 │
│   Agent                                                  │
│   Mode                                                   │
│   Schedule                                               │
│                                                          │
│    Add routine                                           │
╰──────────────────────────────────────────────────────────╯

Enter next  Shift+Tab back  Esc close
]],
		"the second step"
	)
	press(b, "enter")
	typed(b, "fix it")
	press(b, "enter", "enter", "enter", "enter")
	equal(b.state.at, "save", "all answered")
	equal(st.closed, nil, "nothing is added before the last Enter")
	press(b, "enter")
	equal(
		st.runs[#st.runs],
		"routine|add|--on|--session|work|--folder|/srv|--agent|claude|--mode|oneshot|--schedule||--|Nightly review|fix it",
		"the routine"
	)
	equal(st.closed, true, "then it closes")
end

function tests.a_refused_answer_stays_with_its_reason()
	local b = open("add", "", folders)
	st.refusals = { 'raptorpack routine add: there is a routine "a" already\nmore' }
	press(b, "a", "enter")
	equal(b.state.at, "name", "the same step")
	has(b, 'there is a routine "a" already')
	press(b, "b")
	equal(draw(b):find("already", 1, true), nil, "typing takes the reason away")
	press(b, "enter")
	equal(b.state.values.name, "ab", "the new answer")
	equal(b.state.at, "folder", "goes on")
	typed(b, "nope")
	press(b, "enter")
	has(b, "give a full path")
end

function tests.the_focus_goes_back()
	local b = open("missed", "", folders)
	equal(st.back, "b1", "to the pane that had it")
	load(folders)
	st.focus = "b3"
	reopen({}, "missed", "")
	equal(st.closed, true, "a float without the focus closes too")
	equal(st.back, nil, "and leaves the focus where the user is")
	press(b, "esc")
end

function tests.keys_typed_during_a_check_wait_for_it()
	local b = open("add", "", folders)
	typed(b, "a")
	st.def.key(b, { key = "enter" })
	typed(b, "/x")
	run()
	equal(b.state.at, "folder", "the next step")
	equal(b.cache.field.text, "/x", "has them")
end

function tests.finished_steps_can_change()
	local b = open("add", "", folders)
	press(b, "a", "enter", "enter", "p", "enter")
	equal(b.state.at, "agent", "the fourth step")
	press(b, "up")
	equal(b.state.at, "prompt", "up on the first item goes back")
	click(b, "Name")
	equal(b.cache.field.text, "a", "a click opens a step with its answer")
	press(b, "b", "shift+tab")
	equal(b.state.at, "name", "the first step has none before it")
	press(b, "enter")
	equal(b.state.at, "agent", "then the next one without an answer")
	equal(b.state.values.name, "ab", "with the change")
	click(b, "opencode")
	equal(b.state.values.agent, "opencode", "a click on an item takes it")
	click(b, "Add routine")
	equal(b.state.at, "schedule", "saving goes to what is still open")
	equal(b.state.values.mode, "oneshot", "and takes the answer it was on")
end

function tests.the_prompt_has_lines()
	local b = open("add", "", folders)
	press(b, "a", "enter", "enter")
	typed(b, "one")
	press(b, "shift+enter")
	typed(b, "two")
	st.def.on.paste(b, { text = " x\r\nthree\nfour" })
	local screen = draw(b)
	for _, line in ipairs({
		"▸ Prompt     one ",
		"│              two x ",
		"│              three ",
		"│              four ",
	}) do
		equal(screen:find(line, 1, true) ~= nil, true, line .. "in\n" .. screen)
	end
	press(b, "backspace", "backspace", "backspace", "backspace", "backspace", "!", "enter")
	equal(b.state.values.prompt, "one\ntwo x\nthree!", "Backspace on an empty line goes to the one above")
end

function tests.leaving_asks_first()
	local b = open("add", "", folders)
	press(b, "esc")
	equal(st.closed, true, "nothing to lose")
	b = open("add", "", folders)
	press(b, "a", "esc")
	has(b, "Drop your answers?")
	press(b, "enter")
	equal(b.cache.field.text, "a", "kept")
	equal(#st.runs, 0, "and that Enter answers nothing else")
	press(b, "escape", "escape")
	equal(st.closed, true, "dropped")
end

function tests.answers_survive_a_reload()
	local b = open("add", "", folders)
	press(b, "a", "enter")
	typed(b, "/x")
	run(form.SAVE + 1)
	local state = real.json.decode(real.json.encode(b.state))
	load(folders)
	b = reopen(state, "add", "")
	equal(b.state.at, "folder", "the same step")
	equal(b.cache.field.text, "/x", "with what was typed")
	has(b, "✓ Name       a")
end

function tests.edit_sends_the_change()
	local b = open("edit", "nightly", answer({ routines = { nightly } }))
	equal(st.asked, "routine form edit --block b7 -- nightly", "its answers")
	equal(
		draw(b),
		[[
╭ EDIT nightly ────────────────────────────── step 1 of 10 ╮
│ ▸ Folder     ~/src/api                                   │
│              ~/src/api                                   │
│ ✓ Prompt     fix it then test                            │
│ ✓ Agent      codex                                       │
│ ✓ Mode       Oneshot                                     │
│ ✓ Schedule   Every day                                   │
│ ✓ Time       09:00                                       │
│ ✓ Model                                                  │
│ ✓ Session    work                                        │
│ ✓ Tab                                                    │
│ ✓ Limit                                                  │
│                                                          │
│    Save changes                                          │
╰──────────────────────────────────────────────────────────╯

Enter next  Shift+Tab back  Ctrl+S save  Esc close
]],
		"all filled in"
	)
	press(b, "esc")
	equal(st.closed, true, "unchanged, so nothing to lose")
	b = open("edit", "nightly", answer({ routines = { nightly } }))
	click(b, "Time")
	press(b, "backspace", "5", "ctrl+s")
	equal(st.runs[1], "routine|edit|--schedule|5 9 * * *|--|nightly", "only the time")
	equal(#st.runs, 1, "once")
	equal(st.closed, true, "saved")
	b = open("edit", "nightly", answer({ routines = { nightly } }))
	click(b, "Schedule")
	press(b, "down", "down", "ctrl+s")
	equal(b.state.at, "day", "a new step first needs its answer")
	press(b, "ctrl+s")
	equal(st.runs[1], "routine|edit|--schedule|0 9 * * 1|--|nightly", "with it")
end

function tests.missed_ones_run_or_wait()
	local two = answer({
		routines = { { name = "nightly" }, { name = "-old" } },
		missed = { "1 since today 09:00", "2 since Fri 09:00" },
	})
	local b = open("missed", "", two)
	equal(
		draw(b),
		[[
╭ MISSED ROUTINES ─────────────────────────────────────────╮
│ ▸ nightly  missed 1 since today 09:00                    │
│   -old  missed 2 since Fri 09:00                         │
╰──────────────────────────────────────────────────────────╯

Enter run  x skip  R run all  S skip all  Esc later
]],
		"the list"
	)
	click(b, "-old")
	equal(#st.runs, 0, "a click selects")
	press(b, "x")
	equal(st.runs[1], "routine|skip|--|-old", "x")
	press(b, "S")
	equal(st.runs[2] .. " " .. st.runs[3], "routine|skip|--|nightly routine|skip|--|-old", "S")
	press(b, "up")
	st.answer = answer({ routines = { { name = "nightly" } }, missed = { "1 since today 09:00" } })
	press(b, "enter")
	equal(st.runs[4], "routine|run|--no-wait|--|nightly", "Enter")
	equal(st.closed, nil, "one is left")
	st.answer = folders
	st.poll()
	run()
	equal(st.closed and st.stopped, true, "none is left, so it closes and stops looking")
	b = open("missed", "", two)
	press(b, "esc")
	equal(#st.runs, 0, "Esc changes nothing")
	equal(st.closed, true, "and closes")
end

function tests.pick_then_ask()
	local list = answer({ routines = { nightly, { name = "new", agent = "pi", folder = "/srv", enabled = false } } })
	local b = open("delete", "", list)
	has(b, "DELETE WHICH ROUTINE?")
	has(b, "▸ nightly  codex in ~/src/api")
	has(b, "new  pi in /srv, off")
	press(b, "enter")
	has(b, "DELETE nightly?")
	equal(#st.runs, 0, "it asks first")
	press(b, "down", "enter")
	equal(#st.runs == 0 and st.closed, true, "Keep")
	b = open("delete", "nightly", answer({ routines = { nightly } }))
	st.refusals = { "it runs now" }
	press(b, "enter")
	has(b, "it runs now")
	press(b, "enter")
	equal(st.runs[2], "routine|delete|--|nightly", "again")
	equal(st.closed, true, "deleted")
	b = open("run", "", list)
	press(b, "enter")
	equal(st.runs[1], "routine|run|--no-wait|--|nightly", "the user's own one runs at once")
	b = open("edit", "", list)
	st.answer = answer({ routines = { nightly } })
	press(b, "enter")
	has(b, "EDIT nightly")
	b = open("edit", "", folders)
	has(b, "No routines yet")
	press(b, "enter")
	equal(b.state.name, "", "nothing to pick")
end

function tests.an_agents_routine_is_read_first()
	local new = answer({
		routines = { { name = "nightly", added_by = "claude-1", schedule = "0 9 * * *" } },
		facts = { { "Agent", "codex, oneshot" }, { "Prompt", "fix it" } },
		seen = "a1",
	})
	local b = open("on", "nightly", new)
	equal(
		draw(b),
		[[
╭ SWITCH ON nightly? ──────────────────────────────────────╮
│ ▸ Switch on  it then starts by its schedule              │
│   Leave it  changes nothing                              │
│                                                          │
│ claude-1 added it, and it never ran. This is what it     │
│ does:                                                    │
│ Agent      codex, oneshot                                │
│ Prompt     fix it                                        │
╰──────────────────────────────────────────────────────────╯

Enter choose  ↑↓ select  Esc close
]],
		"what it does"
	)
	st.refusals = { "raptorpack routine on: it was changed, so read it again" }
	new.seen = "b2"
	press(b, "enter")
	has(b, "it was changed, so read it again")
	press(b, "enter")
	equal(st.runs[2], "routine|on|--seen|b2|--|nightly", "agrees to what it shows now")
	b = open("run", "nightly", new)
	press(b, "enter")
	equal(st.runs[1], "routine|run|--no-wait|--seen|b2|--|nightly", "a run")
end

function tests.adds_a_prompt()
	local b = open("add-prompt", "", nil)
	has(b, "ADD PROMPT")
	press(b, "enter")
	has(b, "give a title")
	typed(b, "Review")
	press(b, "enter")
	st.def.on.paste(b, { text = "one\ntwo\nthree" })
	press(b, "up", "up")
	typed(b, "!")
	press(b, "down")
	typed(b, "?")
	press(b, "enter")
	has(b, " Add prompt ")
	press(b, "enter")
	equal(st.runs[1], "prompts|add|--|Review|one!\ntwo?\nthree", "argv")
	equal(#st.runs, 1, "nothing before it")
	equal(st.closed, true, "closed")
end

function tests.edits_a_prompt()
	local prompt = { id = "x-coredata://1", title = "Review", text = "one\ntwo" }
	local b = open("edit-prompt", prompt.id, prompt)
	equal(st.asked, "prompts show --json -- x-coredata://1", "reads it")
	has(b, "EDIT Review")
	press(b, "ctrl+s")
	equal(#st.runs, 0, "nothing changed")
	b = open("edit-prompt", prompt.id, prompt)
	press(b, "enter", "backspace", "backspace", "backspace", "backspace", "ctrl+s")
	equal(st.runs[1], "prompts|edit|--title|Review|--text|one|--|x-coredata://1", "argv")
end

function tests.a_small_or_failed_float()
	local b = open("add", "", folders)
	for width = 1, 40 do
		for _, height in ipairs({ 1, 3, 8 }) do
			draw(b, width, height)
		end
	end
	b = open("add", "", nil)
	has(b, "the daemon is gone")
	press(b, "a", "enter", "esc")
	equal(st.closed, true, "Esc still closes it")
end

local failed
for name, test in pairs(tests) do
	local ok, err = pcall(test)
	if not ok then
		failed = (failed and failed .. "\n" or "") .. name .. ": " .. tostring(err)
	end
end
rex, os.getenv = real, getenv
for _, name in ipairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
if failed then
	error(failed, 0)
end
