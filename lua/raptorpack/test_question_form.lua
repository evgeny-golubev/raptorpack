-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local real = rex
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local modules = {
	"format",
	"theme",
	"snap",
	"cli",
	"box_routines",
	"routine_steps",
	"prompt_steps",
	"routine_form",
	"question_form",
}
local st, form

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

--- Rex's text field, as far as the float uses it.
local function field(opts)
	local fd = { text = opts.text }
	function fd:key(ev)
		if ev.key == "backspace" then
			self.text = self.text:sub(1, -2)
		elseif ev.text then
			self.text = self.text .. ev.text
		end
	end
	function fd:insert(text)
		self.text = self.text .. text
	end
	return fd
end

local function load(questions)
	st = { tasks = {}, runs = {}, shown = { state = "open", questions = questions }, refusals = {} }
	rex = setmetatable({
		call = function(method, args)
			if method == "session.view" then
				return { view = { windows = { { focused_block_id = "b7" } } } }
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
	form = package.loaded["extensions.raptorpack.question_form"]
	local cli = package.loaded["extensions.raptorpack.cli"]
	cli.json = function(argv)
		equal(table.concat(argv, " "), "question show q1", "what it reads")
		return st.shown, "raptorpack question show: the daemon has just started\nmore"
	end
	cli.run = function(argv, opts)
		equal(table.concat(argv, " ", 1, 4), "question answer q1 --answers", "the command")
		equal(opts.timeout, form.SEND, "its time")
		st.runs[#st.runs + 1] = argv[5]
		if st.during then
			st.during()
		end
		local why = table.remove(st.refusals, 1)
		return not why, why
	end
end

--- Runs the tasks that are due within `seconds`, each once.
local function run(seconds)
	local tasks = st.tasks
	st.tasks = {}
	for _, t in ipairs(tasks) do
		if t.delay <= (seconds or 0) then
			t.fn()
		else
			st.tasks[#st.tasks + 1] = t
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
		screen.field = { x = x, y = y + 1, text = fd.text }
	end
	function p:print(_, row, ...)
		screen[row] = table.concat({ ... })
	end
	return p
end

--- The screen, with the field's text in its place.
local function draw(b, width, height)
	local screen, lines = {}, {}
	st.def.draw(b, part(screen, 0, 0, width or 50, height or 24))
	for y = 1, height or 24 do
		local line, fd = screen[y] or "", screen.field
		if fd and fd.y == y then
			local left = real.text.truncate(line, fd.x)
			line = left .. fd.text .. line:sub(#left + #fd.text + 1)
		end
		lines[y] = line:gsub("%s+$", "")
	end
	return (table.concat(lines, "\n"):gsub("\n+$", "\n"))
end

local function reopen(state)
	local b = { id = "b7", options = { name = "q1", session_id = "s1", back = "b1" }, state = state, cache = {} }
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

local function open(questions)
	load(questions)
	return reopen({})
end

local function press(b, ...)
	for _, key in ipairs({ ... }) do
		st.def.key(b, { key = key, text = #key == 1 and key or key == "space" and " " or nil })
		run()
		run() -- closing is a task of the one that sent
	end
end

local function click(b, needle, width, height)
	local y = 0
	for line in draw(b, width, height):gmatch("([^\n]*)\n") do
		y = y + 1
		local at = line:find(needle, 1, true)
		if at then
			st.def.on.mouse(b, { kind = "press", button = "left", x = real.text.width(line:sub(1, at - 1)) + 1, y = y })
			run()
			run()
			return
		end
	end
	error(needle .. ": not on the screen", 2)
end

local function has(b, needle, width, height)
	local screen = draw(b, width, height)
	if not screen:find(needle, 1, true) then
		error(needle .. ": not in\n" .. screen, 2)
	end
end

local store = {
	question = "Which database should the new service use?",
	header = "Database",
	multiSelect = false,
	options = {
		{ label = "Postgres (Recommended)", description = "One is running already, and the team knows it" },
		{ label = "SQLite", description = "" },
	},
}
local fruit = {
	question = "Which fruits?",
	header = "Fruit",
	multiSelect = true,
	options = {
		{ label = "Apple", description = "red" },
		{ label = "Plum", description = "blue" },
		{ label = "Pear", description = "green" },
	},
}

local tests = {}

function tests.one_question()
	local b = open({ store })
	equal(
		draw(b),
		[[
╭ Database ──────────────────────────────────────╮
│ Which database should the new service use?     │
│                                                │
│ ▸ Postgres (Recommended)                       │
│   One is running already, and the team knows   │
│   it                                           │
│   SQLite                                       │
│   Type something else                          │
╰────────────────────────────────────────────────╯

Enter send  ↑↓ select  Esc close
]],
		"the question"
	)
	press(b, "up", "down", "backspace", "enter", "enter")
	equal(st.runs[1], '[{"options":[2]}]', "the answer")
	equal(#st.runs, 1, "once")
	equal(st.closed, true, "then it closes")
	equal(st.back, "b1", "and the focus goes back")
	b = open({ store })
	press(b, "down", "esc")
	equal(#st.runs == 0 and st.closed, true, "Esc answers nothing")
end

function tests.several_questions()
	local b = open({ store, fruit, store })
	has(b, " 1 of 3 ")
	click(b, "SQLite")
	has(b, " 2 of 3 ")
	press(b, "enter")
	has(b, "tick an option with Space")
	press(b, "space", "down", "down", "space", "up", "space", "space")
	has(b, "[x] Apple")
	has(b, "▸ [ ] Plum")
	has(b, "[x] Pear")
	press(b, "enter", "backspace")
	has(b, "[x] Apple")
	press(b, "backspace")
	has(b, "▸ SQLite")
	press(b, "enter")
	click(b, "Plum")
	click(b, "Apple")
	equal(b.state.at, 2, "a click only ticks")
	click(b, "Enter next")
	equal(#st.runs, 0, "nothing is sent before the last one")
	press(b, "enter")
	local sent = real.json.decode(st.runs[1])
	equal(
		sent[1].options[1] .. " " .. table.concat(sent[2].options, ",") .. " " .. sent[3].options[1],
		"2 3,2 1",
		"all"
	)
end

function tests.a_typed_answer()
	local b = open({ fruit, store })
	press(b, "space")
	click(b, "Type something else")
	has(b, "[ ] Apple")
	press(b, "enter")
	has(b, "type an answer")
	press(b, "a", "space")
	st.def.on.paste(b, { text = "b\r\nc" })
	has(b, "▸ a b c ")
	press(b, "enter", "down", "down", "enter", "x", "backspace", "backspace")
	has(b, "▸ Type something else")
	press(b, "backspace")
	has(b, "▸ a b c ")
	press(b, "up")
	has(b, "Type something else  a b c")
	press(b, "down", "enter", "enter", "up", "enter")
	equal(st.runs[1], '[{"text":"a b c"},{"options":[2]}]', "the answers")
end

function tests.the_draft_survives_a_reload()
	local b = open({ fruit, store })
	press(b, "space", "enter", "down", "down", "enter", "h", "i")
	local state = real.json.decode(real.json.encode(b.state))
	load({ fruit, store })
	b = reopen(state)
	has(b, "▸ hi ")
	press(b, "!", "enter")
	equal(st.runs[1], '[{"options":[1]},{"text":"hi!"}]', "the answers")
end

function tests.over_while_typing()
	local b = open({ store })
	press(b, "down", "down", "enter", "a")
	run(form.POLL)
	has(b, "▸ a ")
	st.shown = { state = "over" }
	run(form.POLL)
	has(b, "answered in the terminal")
	press(b, "b", "enter")
	equal(#st.runs, 0, "nothing is sent")
	run(form.POLL)
	equal(st.closed, nil, "it stays for a moment")
	run(form.GONE)
	run()
	equal(st.closed, true, "then it closes")
	load({ store })
	st.shown.state = "answered"
	has(reopen({}), "answered already")
end

function tests.a_failed_send()
	local b = open({ store })
	st.refusals = { "raptorpack question answer: the answer didn't reach Claude in time\nmore" }
	st.during = function()
		has(b, "Sending…")
		press(b, "down", "enter")
	end
	press(b, "down", "enter")
	st.during = nil
	has(b, "the answer didn't reach Claude in time")
	equal(draw(b):find("more", 1, true), nil, "only the first line")
	run(form.POLL)
	equal(#st.runs, 1, "it doesn't send by itself")
	has(b, "▸ SQLite")
	equal(st.closed, nil, "still open")
	press(b, "enter")
	equal(st.runs[2], '[{"options":[2]}]', "the same answer again")
	equal(st.closed, true, "sent")
end

function tests.a_daemon_that_is_gone()
	local b = open({ store })
	st.shown = nil
	run(form.POLL)
	has(b, "▸ Postgres")
	load(nil)
	st.shown = nil
	b = reopen({})
	has(b, "the daemon has just started")
	press(b, "enter")
	st.shown = { state = "open", questions = { store } }
	run(form.POLL)
	has(b, "▸ Postgres")
	equal(#st.runs, 0, "an early Enter answers nothing")
end

function tests.a_page_key_before_the_question_is_drawn()
	local b = open({ store })
	press(b, "pageup", "pagedown")
	has(b, "▸ ")
end

function tests.a_small_float()
	local long =
		{ question = "First " .. string.rep("word ", 100) .. "last?", header = "", multiSelect = false, options = {} }
	for i = 1, 30 do
		long.options[i] = { label = "Option " .. i, description = "About " .. i }
	end
	local b = open({ long, fruit })
	has(b, "▸ Option 1", 40, 12)
	has(b, "PgUp PgDn scroll", 40, 12)
	for _ = 1, 5 do
		press(b, "pageup")
		draw(b, 40, 12)
	end
	has(b, "First word", 40, 12)
	press(b, "down")
	has(b, "▸ Option 2", 40, 12)
	for _ = 3, 30 do
		press(b, "down")
	end
	has(b, "▸ Option 30", 40, 12)
	has(b, "About 30", 40, 12)
	press(b, "down", "enter", "x")
	has(b, "▸ x ", 40, 12)
	for width = 1, 40 do
		for _, height in ipairs({ 1, 3, 8 }) do
			draw(b, width, height)
		end
	end
	draw(b, 40, 12)
	press(b, "up")
	click(b, "Option 29", 40, 12)
	equal(b.state.given[1].row, 29, "a click picks what is there")
	equal(b.state.at, 2, "and goes on")
end

local failed
for name, test in pairs(tests) do
	local ok, err = pcall(test)
	if not ok then
		failed = (failed and failed .. "\n" or "") .. name .. ": " .. tostring(err)
	end
end
rex = real
for _, name in ipairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
if failed then
	error(failed, 0)
end
