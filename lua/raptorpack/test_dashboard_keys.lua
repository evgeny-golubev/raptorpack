-- Run: sh tools/test-server.sh (a throwaway Rex Server, TZ=UTC).
local real = rex
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local goldens = dir .. "../../testdata/snap/"

-- The snapshot folder lives in a new folder, never the real state.
local home = assert(real.exec({ "/usr/bin/mktemp", "-d" }), "mktemp")
assert(home.ok, "mktemp: " .. tostring(home.stderr))
home = home.stdout:gsub("%s+$", "")
local snapdir = home .. "/state/snap"
local st, dashboard, snap
-- Loaded for each test, in this order, and dropped at the end.
local modules = {
	"format",
	"theme",
	"snap",
	"keys",
	"cli",
	"tab_runner",
	"box_main",
	"box_gate_plan",
	"box_agents_open",
	"box_turn_log",
	"box_chat",
	"box_routines",
	"view",
	"tabs",
	"settings_page",
	"help_page",
	"sidecar",
	"dashboard_data",
	"dashboard_cards",
	"dashboard_chat",
	"dashboard_routines",
	"dashboard_view",
	"dashboard",
}

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local function has(text, needle)
	if not text:find(needle, 1, true) then
		error(needle .. ": not in\n" .. text, 2)
	end
end

local function read(path)
	local f = assert(io.open(path, "r"))
	local s = f:read("*a")
	f:close()
	return s
end

local function write(path, text)
	local f = assert(io.open(path, "w"))
	f:write(text)
	f:close()
end

local fixture = read(goldens .. "dashboard.json")

--- Writes the snapshot as the daemon does: the .json, then the .seq.
local function publish(seq, hb, change)
	local env = real.json.decode(fixture)
	env.seq, env.heartbeat = seq, hb
	if change then
		change(env)
	end
	write(snapdir .. "/dashboard.json", real.json.encode(env))
	write(snapdir .. "/dashboard.seq", seq .. " " .. hb .. "\n")
end

local env = {
	-- The golden clock, 2026-12-23T09:30:00Z.
	RAPTORPACK_TEST_CLOCK = "1798018200",
	RAPTORPACK_HOME = home,
	HOME = "/src",
}
local getenv = os.getenv
os.getenv = function(name)
	return env[name] or getenv(name)
end

-- Rex draws a block again after each call of a self:every timer, but not of a
-- rex.every one.
local function timer(delay, fn)
	local h = { fn = fn, delay = delay }
	function h.stop()
		h.stopped = true
	end
	st[delay == dashboard.POLL and "poller" or "ticker"] = h
	return h
end

local function load()
	st = { tasks = {}, logs = {}, runs = {}, resolved = 0, session = "session:2", ok = true }
	os.remove(snapdir .. "/dashboard.json")
	os.remove(snapdir .. "/dashboard.seq")
	rex = setmetatable({
		every = timer,
		log = function(msg)
			st.logs[#st.logs + 1] = msg
		end,
		call = function(method, args)
			equal(method, "target.resolve", "the only Rex call")
			equal(args.queries[1], "dash", "the block asked for")
			st.resolved = st.resolved + 1
			if not st.session then
				return { results = { { status = "not_found" } } }
			end
			return {
				results = { { status = "resolved", target = { session_id = st.session, window_id = "window:9" } } },
			}
		end,
		block_type = function(def)
			st.def = def
		end,
		tui = {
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
	snap = package.loaded["extensions.raptorpack.snap"]
	dashboard = package.loaded["extensions.raptorpack.dashboard"]
	package.loaded["extensions.raptorpack.cli"].run = function(argv, opts)
		for i, a in ipairs(argv) do
			equal(type(a), "string", "argv " .. i)
		end
		st.runs[#st.runs + 1] = table.concat(argv, " ") .. " timeout=" .. tostring((opts or {}).timeout)
		return st.ok, st.err or "the agent is gone"
	end
end

local function block()
	return {
		id = "dash",
		state = {},
		cache = {},
		redraws = 0,
		after = function(_, delay, fn)
			st.tasks[#st.tasks + 1] = { delay = delay, fn = fn }
		end,
		every = function(self, delay, fn)
			return timer(delay, function()
				local redraws = self.redraws
				fn()
				self.redraws = math.max(self.redraws, redraws + 1)
			end)
		end,
		redraw = function(self)
			self.redraws = self.redraws + 1
		end,
	}
end

--- The drawn screen without trailing blanks, one "\n" after each row.
local function draw(b, width, height)
	local frame = { width = width or 120, height = height or 45 }
	local lines = {}
	for y = 1, frame.height do
		lines[y] = ""
	end
	function frame:print(_, y, ...)
		assert(y >= 1 and y <= self.height, "a row outside the frame")
		lines[y] = table.concat({ ... }):gsub("%s+$", "")
	end
	st.def.draw(b, frame)
	return table.concat(lines, "\n") .. "\n"
end

--- Runs the queued tasks with a delay below `upto` (1 by default).
local function run(upto)
	local tasks = st.tasks
	st.tasks = {}
	for _, t in ipairs(tasks) do
		if t.delay < (upto or 1) then
			t.fn()
		else
			st.tasks[#st.tasks + 1] = t
		end
	end
end

local function poll()
	st.poller.fn()
	run()
end

--- A Dashboard drawn once, its session found, showing seq 10.
local function ready()
	load()
	local b = block()
	draw(b)
	run()
	publish(10, 100)
	poll()
	draw(b)
	return b
end

--- Sends a key as Rex does: to `key`, and to its action if that leaves it.
local function send_key(b, name)
	if st.def.key and st.def.key(b, { key = name }) then
		return
	end
	local method = st.def.methods.dashboard_press
	for _, action in pairs(method.actions) do
		if action.keys[1] == name or action.keys[2] == name then
			method.run(b, action.args)
			return
		end
	end
	error("nothing takes the key " .. name)
end

--- Presses each key in turn, drawing and running its task after each.
local function press(b, ...)
	for _, name in ipairs({ ... }) do
		send_key(b, name)
		run()
		draw(b)
	end
end

--- Left-clicks the first cell where the screen shows `needle`; `double` clicks
--- there again at once, or after it ran when it's a function.
local function click(b, needle, width, height, double)
	local y = 0
	for line in draw(b, width, height):gmatch("([^\n]*)\n") do
		y = y + 1
		local at = line:find(needle, 1, true)
		if at then
			local x = real.text.width(line:sub(1, at - 1)) + 1
			for i = 1, double and 2 or 1 do
				if i == 2 and type(double) == "function" then
					double()
				end
				st.def.on.mouse(b, { kind = "press", button = "left", x = x, y = y })
				run(0.1)
				draw(b, width, height)
			end
			run()
			return
		end
	end
	error(needle .. ": not on the screen", 2)
end

local function selects(b, block_id, what)
	equal(b.state.selected, block_id, what)
end

local tests = {}

function tests.up_and_down_walk_tabs()
	local b = ready()
	selects(b, "block:1", "the start tab, the first one")
	press(b, "up")
	selects(b, "block:1", "no tab above")
	press(b, "down")
	selects(b, "block:5", "docs' most urgent agent")
	press(b, "j")
	selects(b, "block:6", "j: another session's tab")
	press(b, "down")
	selects(b, "block:6", "no tab below")
	press(b, "k", "up")
	selects(b, "block:1", "k and up")
	equal(#st.runs, 0, "no CLI call while walking")
end

function tests.left_and_right_walk_agents()
	local b = ready()
	press(b, "left")
	selects(b, "block:1", "the first card")
	press(b, "right")
	selects(b, "block:2", "right")
	press(b, "l", "right")
	selects(b, "block:3", "the last card")
	press(b, "h")
	selects(b, "block:2", "h")
	equal(#st.runs, 0, "no CLI call while walking")
end

function tests.a_toggles_the_scope()
	local b = ready()
	press(b, "a")
	equal(b.state.all, false, "own session")
	selects(b, "block:6", "the newest of session:2")
	has(draw(b), "This session · a")
	equal(draw(b):find("● api", 1, true), nil, "only its tabs")
	press(b, "a")
	selects(b, "block:6", "still shown, so kept")
	has(draw(b), "● api")
	equal(#st.runs, 0, "no CLI call")
end

--- Shows 30 more posts, "Post 1" to "Post 30", the last one with a longer text.
local function long_chat(b)
	publish(11, 101, function(e)
		local chat = e.data.chats["window:1"].chat
		for i = 1, 30 do
			chat[#chat + 1] = { post = 10 + i, from = "you", at = 1798017900, text = "Post " .. i }
		end
		chat[#chat].full = "The whole post"
	end)
	poll()
	draw(b)
end

function tests.brackets_focus_a_box()
	local b = ready()
	equal(b.state.focus, "tabs", "TABS at first")
	press(b, "[")
	equal(b.state.focus, "tabs", "no box before it")
	press(b, "]", "]")
	equal(b.state.focus, "chat", "]")
	press(b, "]", "]")
	equal(b.state.focus, "activity", "the last box")
	press(b, "up", "down")
	selects(b, "block:1", "nothing to select in LAST ACTIVITY")
	press(b, "[")
	equal(b.state.focus, "chat", "[")
	press(b, "right")
	selects(b, "block:2", "the arrows walk agents from each box")
	b.state.focus = "gone"
	press(b, "]")
	equal(b.state.focus, "tabs", "a box that isn't shown: the first")
	b.state.focus = "gone"
	press(b, "[")
	equal(b.state.focus, "activity", "or the last")
	equal(#st.runs, 0, "no CLI call")
end

function tests.brackets_bring_the_box_into_view()
	local b = ready()
	local function at(key, title)
		send_key(b, key)
		has(draw(b, 80, 16), title)
	end
	at("]", "╭ ROUTINES")
	at("]", "╭ CHAT")
	at("]", "╭ LAST ACTIVITY")
	at("up", "╭ LAST ACTIVITY")
	at("right", "╭ ▸ codex-1")
	at("[", "╭ CHAT")
	at("[", "╭ ROUTINES")
	at("[", "╭ TABS")
end

function tests.arrows_scroll_the_focused_activity()
	local b = ready()
	publish(11, 101, function(e)
		local runs = {}
		for i = 1, 40 do
			runs[i] = { at = 1798018200 - 60 * i, text = "Run " .. i .. ".", ms = 5000 }
		end
		e.data.agents[1].runs = runs
	end)
	poll()
	draw(b)
	press(b, "]", "]", "]")
	has(draw(b), "Run 1.")
	has(draw(b), "↑↓ scroll · Enter go")
	press(b, "down")
	equal(draw(b):find("Run 1.", 1, true), nil, "down hides the newest")
	for _ = 1, 50 do
		press(b, "j")
	end
	has(draw(b), "Run 40.")
	local o = b.cache.activity
	local last = o.scroll
	press(b, "up")
	equal(o.scroll, last - 1, "up, from the last run")
	press(b, "z", "down")
	equal(o.scroll, last - 1, "not while it is folded")
	press(b, "z", "[", "down", "up")
	equal(o.scroll, last - 1, "nor from another box")
	equal(#st.runs, 0, "no CLI call")
end

function tests.settings_keys()
	local b = ready()
	press(b, ",")
	has(draw(b), "╭ SETTINGS")
	has(draw(b), "▸ Auto-show sidecar")
	equal(draw(b):find("CHAT", 1, true), nil, "in place of the boxes")
	press(b, "space")
	equal(st.runs[1], "settings set sidecar.auto_show false timeout=nil", "Space")
	press(b, "up", "down", "left", "l", "enter")
	equal(st.runs[2], "settings set sidecar.width 25 timeout=nil", "left")
	equal(st.runs[3], "settings set sidecar.width 35 timeout=nil", "l")
	equal(st.runs[4], st.runs[3], "Enter")
	selects(b, "block:1", "the agent stays")
	press(b, "]", "z", "a")
	equal(b.state.focus, "tabs", "no box to focus")
	equal(next(b.state.folded or {}), nil, "or to fold")
	equal(b.state.all, false, "a still changes the scope")
	press(b, "a", "escape")
	equal(b.cache.settings, nil, "Esc closes the page")
	has(draw(b), "╭ CHAT")
	equal(#st.runs, 4, "not the Dashboard")
	press(b, "escape")
	equal(st.runs[5], "dashboard close --block dash timeout=5", "then the Dashboard")
	press(b, ",", ",")
	equal(b.cache.settings, nil, ", closes it too")
	press(b, ",", "q")
	equal(st.runs[6], st.runs[5], "q closes the Dashboard")
end

function tests.settings_changes_wait_for_each_other()
	local b = ready()
	press(b, ",")
	for _, name in ipairs({ "space", "down", "right" }) do
		send_key(b, name)
	end
	run()
	equal(st.runs[1], "settings set sidecar.auto_show false timeout=nil", "the first")
	equal(st.runs[2], "settings set sidecar.width 35 timeout=nil", "the second")
end

function tests.settings_clicks()
	local b = ready()
	click(b, "⚙")
	has(draw(b), "╭ SETTINGS")
	click(b, "Dashboard opens in")
	equal(st.runs[1], "settings set dashboard.open tab timeout=nil", "a click on a setting")
	has(draw(b), "▸ Dashboard opens in")
	click(b, "applies to new")
	click(b, "SETTINGS")
	equal(#st.runs, 1, "a note and the title do nothing")
	click(b, "⚙")
	has(draw(b), "╭ CHAT")
	click(b, "⚙")
	click(b, "Agents")
	has(draw(b), "╭ CHAT")
end

function tests.a_failed_setting_toasts()
	local b = ready()
	st.ok = false
	press(b, ",", "space")
	has(draw(b), "\n! the agent is gone\n")
	has(draw(b), "Auto-show sidecar")
	click(b, "Width")
	has(draw(b), "▸ Width")
	run(snap.TOAST + 1)
	equal(draw(b):find("is gone", 1, true), nil, "gone after 4 s")
	st.ok = true
	press(b, "space")
	equal(#st.runs, 3, "a change works again")
end

function tests.settings_changed_elsewhere()
	local b = ready()
	press(b, ",", "down")
	publish(11, 101, function(e)
		e.data.settings[2].value = 50
	end)
	poll()
	has(draw(b), "50%")
	has(draw(b), "▸ Width")
	press(b, "right")
	equal(st.runs[1], "settings set sidecar.width 55 timeout=nil", "from the new value")
	publish(12, 102, function(e)
		e.data.settings = { e.data.settings[1] }
	end)
	poll()
	has(draw(b), "▸ Auto-show sidecar")
	publish(13, 103, function(e)
		e.data.settings = nil
	end)
	poll()
	has(draw(b), "Settings show once the daemon answers")
	press(b, "down", "space")
	equal(#st.runs, 1, "nothing to change")
end

function tests.z_folds_the_focused_box()
	local b = ready()
	press(b, "z")
	has(draw(b), "╶ ▸ TABS")
	press(b, "up", "down")
	selects(b, "block:5", "TABS still walks, as MEMBERS does")
	press(b, "z")
	has(draw(b), "╭ TABS")
	equal(next(b.state.folded), nil, "nothing folded")
	press(b, "up", "]", "]", "z")
	equal(b.state.folded.chat, true, "in the saved state")
	has(draw(b), "╶ ▸ CHAT")
	press(b, "up")
	equal(b.cache.chat.selected, nil, "nothing to select in a folded CHAT")
	press(b, "enter")
	equal(st.runs[1], "focus --agent block:1 --dashboard dash timeout=5", "Enter goes to the agent")
	b.state.focus = "gone"
	press(b, "z")
	equal(b.state.focus, "tabs", "a box that isn't shown: the first")
	equal(b.state.folded.tabs, true, "is folded")
end

function tests.chat_selects_and_opens_posts()
	local b = ready()
	long_chat(b)
	press(b, "]", "]", "up")
	local o = b.cache.chat
	equal(o.selected, 40, "the newest at first")
	press(b, "down")
	equal(o.selected, 40, "none below")
	equal(draw(b):find("The whole post", 1, true), nil, "closed")
	press(b, "enter")
	has(draw(b), "    The whole post")
	press(b, "enter")
	equal(draw(b):find("The whole post", 1, true), nil, "closed again")
	press(b, "k")
	equal(o.selected, 39, "k")
	press(b, "j")
	equal(o.selected, 40, "j")
	for _ = 1, 40 do
		press(b, "up")
	end
	equal(o.selected, 1, "the oldest")
	has(draw(b), "Keep main green today")
	equal(#st.runs, 0, "no CLI call")
	press(b, "[", "[", "enter")
	equal(st.runs[1], "focus --agent block:1 --dashboard dash timeout=5", "from TABS Enter goes to the agent")
end

function tests.chat_clicks_open_posts()
	local b = ready()
	long_chat(b)
	click(b, "Post 30")
	equal(b.state.focus, "chat", "CHAT gets the keys")
	has(draw(b), "    The whole post")
	click(b, "The whole post")
	equal(draw(b):find("The whole post", 1, true), nil, "closed again")
	click(b, "Post 29")
	equal(b.cache.chat.open, 39, "another one")
	equal(#st.runs, 0, "no CLI call")
end

function tests.routines_box_keys()
	local b = ready()
	press(b, "r", "x", "e")
	equal(#st.runs, 0, "nothing without a selected routine")
	press(b, "]")
	equal(b.state.focus, "routines", "after TABS")
	press(b, "r")
	send_key(b, "space")
	run()
	equal(#st.runs, 0, "none is selected yet")
	equal(b.cache.away, true, "Space pages down")
	press(b, "down")
	equal(b.cache.routine, "API docs", "the first one")
	press(b, "up", "j")
	equal(b.cache.routine, "Changelog", "j, and none above the first")
	press(b, "right")
	selects(b, "block:2", "the arrows walk agents")
	press(b, "space", "enter", "r", "x", "e")
	equal(st.runs[1], "routine off -- Changelog timeout=5", "Space")
	equal(st.runs[2], "routine open --block dash -- Changelog timeout=5", "Enter")
	equal(st.runs[3], "routine run --no-wait -- Changelog timeout=5", "r")
	equal(st.runs[4], "routine ask delete --block dash -- Changelog timeout=5", "x")
	equal(st.runs[5], "routine ask edit --block dash -- Changelog timeout=5", "e")
	st.runs = {}
	press(b, "[", "enter")
	equal(st.runs[1], "focus --agent block:2 --dashboard dash timeout=5", "from TABS Enter goes to the agent")
	press(b, "]", "z", "space", "r", "e", "x")
	equal(#st.runs, 1, "nothing while it is folded")
	press(b, ",", "r", "+")
	equal(st.runs[2], "routine ask add --block dash timeout=5", "+, also from the settings")
	equal(#st.runs, 2, "but no r there")
end

function tests.routines_box_skips_and_asks()
	local b = ready()
	click(b, "● Triage")
	press(b, "x")
	equal(st.runs[1], "routine skip -- Triage timeout=5", "x of a missed one")
	click(b, "○ Dependencies")
	press(b, "space", "r", "x")
	equal(st.runs[2], "routine ask on --block dash -- Dependencies timeout=5", "Space of an agent's new one")
	equal(st.runs[3], "routine ask run --block dash -- Dependencies timeout=5", "r of one")
	equal(st.runs[4], "routine ask delete --block dash -- Dependencies timeout=5", "x of one")
end

function tests.routines_box_clicks()
	local b = ready()
	click(b, "● Triage")
	equal(b.cache.routine, "Triage", "a click selects")
	equal(b.state.focus, "routines", "and has the keys act on it")
	equal(#st.runs, 0, "and runs nothing")
	click(b, "● Triage")
	equal(st.runs[1], "routine open --block dash -- Triage timeout=5", "a second one opens")
	click(b, "+ add")
	equal(st.runs[2], "routine ask add --block dash timeout=5", "the link adds")
	equal(next(b.state.folded or {}), nil, "and doesn't fold")
	click(b, "╭ ROUTINES")
	equal(b.state.folded.routines, true, "the title folds")
end

function tests.a_routine_stays_where_it_was_clicked()
	local b = ready()
	for i, name in ipairs({ "● Changelog", "● API docs" }) do
		b.cache.scroll, b.cache.away = 5, true
		click(b, name, 80, 12)
		equal(b.cache.scroll, 5, "the page doesn't move")
		equal(#st.runs, i - 1, "a click selects")
		click(b, name, 80, 12)
		equal(#st.runs, i, "a second one opens")
	end
end

local function on_routines()
	local b = ready()
	press(b, "tab")
	equal(b.state.page, "routines", "the page")
	return b
end

--- Has the snapshot show 30 routines and as many tabs, of one agent each.
local function long_lists(b)
	publish(11, 101, function(e)
		local agent = e.data.agents[1]
		e.data.agents, e.data.routines = {}, {}
		for i = 1, 30 do
			local a = real.json.decode(real.json.encode(agent))
			a.tab_id, a.tab, a.block_id, a.order = "window:" .. i, "tab-" .. i, "block:" .. i, i
			e.data.agents[i] = a
			e.data.routines[i] = { name = "Job " .. i, on = true, folder = "/src", next = "by hand" }
		end
	end)
	poll()
	draw(b)
end

function tests.a_double_click_stays_on_its_row()
	for _, case in ipairs({ { ready, "Job 6" }, { on_routines, "Job 15" } }) do
		local open, name = unpack(case)
		local b = open()
		long_lists(b)
		click(b, "● " .. name, 160, 24, true)
		equal(b.cache.routine, name, "the routine clicked")
		equal(st.runs[1], "routine open --block dash -- " .. name .. " timeout=5", "opens")
		equal(#st.runs, 1, "alone")
	end
	local b = ready()
	long_lists(b)
	click(b, "tab-15 ", 160, 45, true)
	selects(b, "block:15", "the tab clicked")
end

function tests.a_double_click_on_a_routine_that_goes_does_nothing()
	local b = ready()
	click(b, "● Triage", 160, 45, function()
		publish(11, 101, function(e)
			for i = #e.data.routines, 1, -1 do
				if e.data.routines[i].name == "Triage" then
					table.remove(e.data.routines, i)
				end
			end
		end)
		st.poller.fn()
		run(0.1)
		equal(draw(b, 160):find("● Triage", 1, true), nil, "it is gone")
	end)
	equal(#st.runs, 0, "no jump to an agent")
end

function tests.a_page_switch_ends_a_double_click()
	local b = ready()
	click(b, "● Triage", 160, 45, function()
		send_key(b, "tab")
		draw(b, 160)
	end)
	equal(b.state.page, "routines", "the page")
	equal(#st.runs, 0, "the old page's row isn't opened")
end

function tests.a_double_click_on_the_page_opens_only_what_is_there()
	for needle, change in pairs({
		["● Nightly review"] = function(routines, i)
			table.remove(routines, i)
		end,
		["yesterday 07:00"] = function(routines, i)
			table.remove(routines[i].runs, 2)
		end,
	}) do
		local b = on_routines()
		if needle == "yesterday 07:00" then
			press(b, "down", "down", "down")
		end
		click(b, needle, 160, 45, function()
			publish(11, 101, function(e)
				for i = #e.data.routines, 1, -1 do
					if e.data.routines[i].name == "Nightly review" then
						change(e.data.routines, i)
					end
				end
			end)
			st.poller.fn() -- and no draw before the second click
		end)
		equal(#st.runs, 0, needle .. " is gone, and nothing else opens")
	end
end

function tests.only_a_click_near_the_first_one_is_its_second()
	local function at(b, x)
		st.def.on.mouse(b, { kind = "press", button = "left", x = x, y = 20 })
		draw(b, 160, 24)
	end
	local id_at = package.loaded["extensions.raptorpack.format"].id_at
	local function clicked(between, x)
		local b = on_routines()
		long_lists(b)
		draw(b, 160, 24)
		at(b, 5)
		local first = b.cache.routine
		between(b)
		draw(b, 160, 24)
		local now = id_at(b.cache.lines[20], x)
		equal(now ~= nil and now ~= "routine:" .. first, true, "another row is there now")
		at(b, x)
		return "routine:" .. b.cache.routine, "routine:" .. first, now
	end
	local got, first, now = clicked(function() end, 6)
	equal(got, first, "one cell beside it")
	got, _, now = clicked(function() end, 12)
	equal(got, now, "farther away")
	got, _, now = clicked(function(b)
		send_key(b, "up")
	end, 5)
	equal(got, now, "after a key")
	got, _, now = clicked(function(b)
		st.def.on.mouse(b, { kind = "wheel", dy = 1 })
	end, 5)
	equal(got, now, "after the wheel")
end

function tests.a_later_click_takes_the_row_shown_now()
	local b = on_routines()
	long_lists(b)
	local mouse = { kind = "press", button = "left", x = 5, y = 20 }
	draw(b, 160, 24)
	st.def.on.mouse(b, mouse)
	draw(b, 160, 24)
	local first = b.cache.routine
	run()
	local shown = package.loaded["extensions.raptorpack.format"].id_at(b.cache.lines[20], 5)
	st.def.on.mouse(b, mouse)
	equal("routine:" .. b.cache.routine, shown, "the row there now")
	equal(b.cache.routine ~= first, true, "is another one")
end

function tests.a_hidden_routines_box_gets_no_keys()
	local b = ready()
	click(b, "● Triage")
	publish(11, 101, function(e)
		e.data.agents = {}
	end)
	poll()
	press(b, "down", "r", "space", "x", "enter")
	equal(b.cache.routine, "Triage", "the arrows don't move in it")
	equal(#st.runs, 0, "and no key acts")
end

function tests.routines_page_keys()
	local b = on_routines()
	equal(b.cache.routine, "API docs", "the first one is selected")
	press(b, "down", "down", "k", "j", "j")
	equal(b.cache.routine, "Nightly review", "by folder, then by name")
	press(b, "space", "enter", "r", "e", "x")
	equal(st.runs[1], "routine off -- Nightly review timeout=5", "Space")
	equal(st.runs[2], "routine open --block dash -- Nightly review timeout=5", "Enter")
	equal(st.runs[3], "routine run --no-wait -- Nightly review timeout=5", "r")
	equal(st.runs[4], "routine ask edit --block dash -- Nightly review timeout=5", "e")
	equal(st.runs[5], "routine ask delete --block dash -- Nightly review timeout=5", "x")
	press(b, "]", "down", "enter")
	equal(st.runs[6], "routine open --run 2 --block dash -- Nightly review timeout=5", "a certain run")
	press(b, "down", "down")
	equal(b.cache.run, 1, "none below the last")
	press(b, "up", "up", "up")
	equal(b.cache.run, 3, "none above the newest")
	press(b, "left", "right", "[", "down")
	equal(b.cache.routine, "Release check", "back in the list")
	press(b, "down", "x")
	equal(st.runs[7], "routine skip -- Triage timeout=5", "x of a missed one")
	press(b, "l")
	equal(b.cache.run, nil, "no runs to go to")
	press(b, "+")
	equal(st.runs[8], "routine ask add --block dash timeout=5", "+")
	press(b, "m", "z")
	equal(#st.runs, 8, "no message to an agent that isn't shown")
	equal(next(b.state.folded or {}), nil, "nothing folds")
	press(b, "a")
	equal(b.state.all, false, "a changes the scope")
	press(b, "a", ",", "up", "down")
	equal(b.cache.routine, "Triage", "the settings' keys move there")
	press(b, "escape", "tab")
	equal(b.state.page, "agents", "back on the agents")
	press(b, "tab", "q")
	equal(st.runs[9], "dashboard close --block dash timeout=5", "q")
end

function tests.routines_page_clicks()
	local b = on_routines()
	click(b, "● Nightly review", 160)
	equal(b.cache.routine, "Nightly review", "a click selects")
	click(b, "yesterday 07:00", 160)
	equal(b.cache.run, 2, "a run")
	equal(#st.runs, 0, "and runs nothing")
	click(b, "Nothing risky", 160)
	equal(st.runs[1], "routine open --run 2 --block dash -- Nightly review timeout=5", "a second one opens")
	click(b, "● Nightly review", 160)
	equal(b.cache.run, nil, "the list has the keys again")
	click(b, "● Nightly review", 160)
	equal(st.runs[2], "routine open --block dash -- Nightly review timeout=5", "a second one opens")
	click(b, "+ add", 160)
	equal(st.runs[3], "routine ask add --block dash timeout=5", "the link")
	press(b, "]")
	click(b, "Agents")
	equal(b.state.page, "agents", "the bar")
end

function tests.routines_page_when_they_change()
	local b = on_routines()
	press(b, "down")
	local function change(seq, fn)
		publish(seq, 101, fn)
		poll()
		draw(b)
	end
	change(11, function(e)
		table.remove(e.data.routines, 2)
	end)
	equal(b.cache.routine, "Dependencies", "the one now in its place")
	change(12, function(e)
		e.data.routines = nil
	end)
	has(draw(b), "Press + to add one")
	press(b, "up", "down", "]", "space", "enter", "r", "x", "e", "[")
	equal(#st.runs, 0, "nothing to act on")
	click(b, "+ add")
	equal(st.runs[1], "routine ask add --block dash timeout=5", "but one can be added")
	load()
	b = block()
	b.state.page = "routines"
	has(draw(b), "Looking for routines…")
	press(b, "down", "space", "x")
	equal(#st.runs, 0, "before the first snapshot")
end

function tests.pages_scroll_the_focused_chat()
	local b = ready()
	long_chat(b)
	press(b, "]", "]", "up", "pageup")
	local o = b.cache.chat
	equal(o.scroll, o.page - 1, "PgUp")
	equal(o.selected, 40, "the selection stays")
	press(b, "pagedown", "pagedown")
	equal(o.scroll, 0, "PgDn, not below the newest")
	press(b, "z")
	send_key(b, "pagedown")
	equal(b.cache.away, true, "a folded CHAT: the page")
end

function tests.tab_switches_pages()
	local b = ready()
	press(b, "tab")
	equal(b.state.page, "routines", "the next page")
	press(b, "tab")
	equal(b.state.page, "agents", "around the end")
	equal(b.state.focus, "tabs", "the box keeps the keys")
	press(b, "shift+tab")
	equal(b.state.page, "routines", "and back")
	click(b, "Agents")
	equal(b.state.page, "agents", "a click")
	click(b, "Routines")
	equal(b.state.page, "routines", "a click")
	press(b, ",", "tab")
	equal(b.state.page, "agents", "from the settings")
	equal(b.cache.settings, nil, "which it closes")
	b.cache.scroll, b.cache.away = 20, true
	click(b, "Routines", 80, 12)
	has(draw(b, 80, 12), "● " .. b.cache.routine)
	press(b, "tab")
	equal(#st.runs, 0, "no CLI call")
end

function tests.a_click_on_a_title_folds()
	local b = ready()
	for _, width in ipairs({ 120, 80 }) do
		for id, title in pairs({ tabs = "TABS", routines = "ROUTINES", chat = "CHAT", activity = "LAST ACTIVITY" }) do
			click(b, "╭ " .. title, width, 60)
			equal(b.state.folded[id], true, title .. " is folded")
			click(b, "╶ ▸ " .. title, width, 60)
			equal(b.state.folded[id], nil, title .. " is open")
		end
	end
	equal(b.state.focus, "tabs", "the focus stays")
	selects(b, "block:1", "and the agent")
	equal(#st.runs, 0, "no CLI call")
end

function tests.a_key_brings_the_selection_back()
	local b = ready()
	send_key(b, "pagedown")
	equal(b.cache.away, true, "scrolled away")
	press(b, "right")
	equal(b.cache.away, false, "a walk shows the selected card")
end

function tests.enter_goes_to_the_agent()
	local b = ready()
	press(b, "right", "enter")
	equal(st.runs[1], "focus --agent block:2 --dashboard dash timeout=5", "the call")
	send_key(b, "enter")
	send_key(b, "enter")
	run()
	equal(#st.runs, 2, "one call at a time")
	press(b, "]", "]", "enter")
	equal(#st.runs, 3, "also from CHAT without a selected message")
end

local to_float = "question ask q1 --block dash timeout=5"

--- ready with a held question of codex-1.
local function asking()
	local b = ready()
	publish(11, 101, function(e)
		e.data.agents[2].ask = { id = "q1", text = "Which color?", count = 3 }
	end)
	poll()
	has(draw(b), "? Which color? +2")
	return b
end

function tests.enter_opens_the_question()
	local b = asking()
	press(b, "enter")
	equal(st.runs[1], "focus --agent block:1 --dashboard dash timeout=5", "an agent without one")
	press(b, "right", "enter")
	equal(st.runs[2], to_float, "the agent that asks")
	press(b, "]", "]", "enter")
	equal(st.runs[3], to_float, "also from CHAT without a selected message")
	publish(12, 102)
	poll()
	press(b, "enter")
	equal(st.runs[4], "focus --agent block:2 --dashboard dash timeout=5", "once the question is over")
	equal(#st.runs, 4, "one call each")
end

function tests.a_second_click_opens_the_question()
	local b = asking()
	click(b, "Which color?")
	selects(b, "block:2", "the first click selects")
	equal(#st.runs, 0, "and opens nothing")
	st.ok = false
	click(b, "Which color?")
	equal(st.runs[1], to_float, "the second opens it")
	equal(#st.runs, 1, "and doesn't go")
	has(draw(b), "\n! the agent is gone\n")
	st.ok = true
	b.state.selected = "block:1"
	click(b, "Which color?", 120, 45, true)
	equal(st.runs[2], to_float, "a double click")
	equal(#st.runs, 2, "opens it once")
end

function tests.o_goes_to_the_agent()
	local b = asking()
	press(b, "o", "right", "o")
	equal(st.runs[1], "focus --agent block:1 --dashboard dash timeout=5", "an agent without a question")
	equal(st.runs[2], "focus --agent block:2 --dashboard dash timeout=5", "the agent that asks")
	press(b, "]", "down", "o")
	equal(st.runs[3], st.runs[2], "from ROUTINES too")
	press(b, ",", "o", ",", "tab", "o")
	equal(#st.runs, 3, "not where no agent shows")
end

function tests.autopilot_key_switches_the_selected_agent()
	local b = ready()
	has(draw(b), "←→ agent · A auto")
	press(b, "A")
	equal(st.runs[1], "question autopilot toggle --agent block:1 timeout=5", "the selected agent")
	equal(b.cache.toast, nil, "nothing to say")
	equal(b.state.all, true, "the scope stays")
	press(b, "]", "]", "down", "A")
	equal(st.runs[2], st.runs[1], "from CHAT too")
	press(b, "right")
	equal(draw(b):find("A auto", 1, true), nil, "no key for codex")
	local reason = "only Claude can be on Autopilot, and this agent is codex"
	st.ok, st.err = false, "raptorpack question autopilot: " .. reason
	press(b, "A")
	equal(st.runs[3], "question autopilot toggle --agent block:2 timeout=5", "the next one")
	has(draw(b, 80), "\n! " .. reason .. "\n")
	has(draw(b, 40), "\n! only Claude can be on Autopilot")
	equal(#st.runs, 3, "one call each")
end

function tests.autopilot_key_only_where_agents_show()
	local b = ready()
	press(b, ",", "A", ",", "tab", "A")
	equal(b.state.page, "routines", "on the Routines page")
	b = ready()
	function b.input()
		return nil
	end
	press(b, "right", "m", "]", "down")
	publish(11, 101, function(e)
		e.data.agents = {}
	end)
	poll()
	press(b, "A")
	load()
	b = block()
	draw(b)
	press(b, "A")
	equal(#st.runs, 0, "no CLI call")
end

function tests.autopilot_counts_down_each_second()
	local b = ready()
	local slow = st.ticker
	equal(slow.delay, dashboard.TICK, "slow without a clock")
	local function clocked(seq, ends)
		publish(seq, seq, function(e)
			local a = e.data.agents[1]
			a.state, a.autopilot = "blocked", true
			a.ask = { id = "q1", text = "Which color?", count = 1, ends = ends, answer = ends and "Red" }
		end)
		poll()
		return draw(b)
	end
	has(clocked(11, 1798018208), "autopilot · Red in 8s")
	equal(slow.stopped, true, "one ticker")
	local fast = st.ticker
	equal(fast.delay, 1, "once a second")
	has(clocked(12, 1798018208), "in 8s")
	equal(st.ticker, fast, "the same one after a snapshot")
	local ok, err = pcall(function()
		for seconds, want in pairs({ [1] = "Red in 7s", [8] = "Red now", [10] = "Red now" }) do
			env.RAPTORPACK_TEST_CLOCK = tostring(1798018200 + seconds)
			local redraws = b.redraws
			fast.fn()
			equal(b.redraws, redraws + 1, "a redraw")
			has(draw(b), "autopilot · " .. want)
		end
	end)
	env.RAPTORPACK_TEST_CLOCK = "1798018200"
	assert(ok, err)
	press(b, "tab")
	equal(st.ticker.delay, dashboard.TICK, "slow on the other page")
	press(b, "tab")
	equal(st.ticker.delay, 1, "and back")
	fast = st.ticker
	local out = clocked(13)
	equal(out:find("autopilot ·", 1, true), nil, "the clock stopped")
	has(out, "? Which color?")
	equal(fast.stopped, true, "the fast one stops")
	equal(st.ticker.delay, dashboard.TICK, "slow again")
	st.def.close(b)
	equal(st.ticker.stopped, true, "closed")
end

function tests.enter_without_agents_does_nothing()
	load()
	local b = block()
	draw(b)
	press(b, "up", "right", "]", "up", "z", "pageup", "a", "enter", "o")
	b.state.all = true
	publish(10, 100, function(e)
		e.data.agents = {}
	end)
	poll()
	draw(b)
	press(b, "up", "right", "]", "up", "z", "pageup", "a", "enter", "o")
	equal(#st.runs, 0, "no CLI call")
end

function tests.a_failure_toasts_and_stays()
	local b = ready()
	st.ok = false
	press(b, "enter")
	has(draw(b), "\n! the agent is gone\n")
	equal(b.cache.closed, nil, "the Dashboard stays")
	click(b, "codex-1 ⇄")
	selects(b, "block:2", "clicks count the toast's row")
	run(snap.TOAST + 1)
	equal(draw(b):find("is gone", 1, true), nil, "gone after 4 s")
	press(b, "enter")
	equal(#st.runs, 2, "Enter works again")
end

function tests.m_sends_a_message()
	local b = ready()
	local asked, answer = {}, "-go `$HOME`\non"
	function b:input(spec)
		asked[#asked + 1] = spec
		return answer
	end
	b.state.selected = "block:3"
	send_key(b, "m")
	equal(#asked, 0, "the input is asked in a task")
	run()
	equal(asked[1].title, "Message to claude-2", "input title")
	equal(asked[1].text, nil, "Rex refuses this field")
	equal(st.runs[1], "message --dashboard dash --agent block:3 -- " .. answer .. " timeout=nil", "the call")
	has(draw(b), "\n! Sent to claude-2\n")
	b.state.selected, b.state.focus = "block:4", "chat"
	press(b, "m")
	has(st.runs[2], "--agent block:4 ")
	answer = " \n"
	press(b, "m")
	answer = nil
	press(b, "m")
	equal(#asked, 4, "each asks")
	equal(#st.runs, 2, "an empty or cancelled input sends nothing")
	press(b, ",", "m", ",")
	equal(#asked, 4, "not in the settings")
	answer, st.ok = "x", false
	press(b, "m")
	has(draw(b), "\n! the agent is gone\n")
end

--- An agent's own state decides, not the open requests to it.
function tests.m_with_an_open_request()
	local b = ready()
	publish(11, 101, function(e)
		for _, a in ipairs(e.data.agents) do
			a.asked = 1
		end
	end)
	poll()
	function b.input()
		return "go on"
	end
	b.state.selected = "block:3"
	has(draw(b), "Has an open request")
	has(draw(b), "m message")
	press(b, "m")
	has(st.runs[1], "--agent block:3 ")
	b.state.selected = "block:1"
	press(b, "m")
	has(draw(b), "\n! claude-1 is working, so it takes no message now\n")
	equal(#st.runs, 1, "one call")
end

function tests.m_is_refused()
	local b = ready()
	function b.input()
		error("asked")
	end
	for id, why in pairs({
		["block:1"] = "claude-1 is working",
		["block:5"] = "pi-1 has failed",
		["block:6"] = "codex-1 needs you",
	}) do
		b.state.selected = id
		press(b, "m")
		has(draw(b), "\n! " .. why .. ", so it takes no message now\n")
	end
	b.state.selected = "block:3"
	b.input = nil
	press(b, "m")
	has(draw(b), "\n! No text field here: write in the pane of claude-2\n")
	b.cache.toast = nil
	function b.input()
		return nil, "input refused"
	end
	press(b, "m")
	has(draw(b), "\n! No text field here: write in the pane of claude-2\n")
	publish(11, 101, function(e)
		e.data.agents = {}
	end)
	poll()
	press(b, "m")
	equal(#st.runs, 0, "nothing sent")
end

function tests.q_and_escape_close()
	local b = ready()
	press(b, "q", "escape")
	equal(st.runs[1], "dashboard close --block dash timeout=5", "q")
	equal(st.runs[2], st.runs[1], "Esc")
	st.ok = false
	send_key(b, "q")
	st.def.close(b)
	run()
	equal(b.cache.toast, nil, "no toast once closed")
end

function tests.a_click_selects_and_a_second_goes()
	local b = ready()
	click(b, "codex-1 ⇄")
	selects(b, "block:2", "the first click selects")
	equal(#st.runs, 0, "and doesn't go")
	click(b, "Working")
	equal(st.runs[1], "focus --agent block:2 --dashboard dash timeout=5", "the second goes")
	press(b, "]", "]")
	click(b, "claude-1 · Fix")
	selects(b, "block:1", "from CHAT too")
	click(b, "claude-1 · Fix")
	equal(st.runs[2], "focus --agent block:1 --dashboard dash timeout=5", "the second goes")
	equal(b.state.focus, "chat", "the focus stays")
end

function tests.clicks_on_tabs_and_the_scope()
	local b = ready()
	click(b, "● site")
	selects(b, "block:6", "a tab's most urgent agent")
	click(b, "● api")
	press(b, "right")
	click(b, "● api")
	selects(b, "block:2", "a click on the selected tab keeps its agent")
	click(b, "All sessions · a")
	equal(b.state.all, false, "the scope")
	click(b, "This session · a")
	equal(b.state.all, true, "the scope")
	local redraws = b.redraws
	st.def.on.mouse(b, { kind = "press", button = "left", x = 50, y = 1 })
	st.def.on.mouse(b, { kind = "press", button = "left", x = 2, y = 2 })
	st.def.on.mouse(b, { kind = "press", button = "left", x = 2, y = 99 })
	st.def.on.mouse(b, { kind = "press", button = "right", x = 119, y = 1 })
	equal(b.redraws, redraws, "nothing there")
	equal(b.state.all, true, "only the left button")
	equal(#st.runs, 0, "no CLI call")
end

function tests.press_method_runs_the_keys()
	local b = ready()
	local method = st.def.methods.dashboard_press
	local titles = {}
	equal(st.def.keys, nil, "Rex refuses a block type with a keys table")
	for _, action in pairs(method.actions) do
		titles[action.keys[1]] = action.title
	end
	for _, key in ipairs({
		",",
		"[",
		"]",
		"z",
		"up",
		"down",
		"enter",
		"o",
		"A",
		"m",
		"tab",
		"shift+tab",
		"space",
		"r",
		"x",
		"e",
		"+",
	}) do
		equal(type(titles[key]), "string", "the title of " .. key)
	end
	local all = b.state.all
	method.run(b, { key = "a" })
	equal(b.state.all, not all, "a changes the scope")
end

function tests.drawing_leaves_the_state_alone()
	local b = ready()
	local before = real.json.encode(b.state)
	publish(11, 101)
	poll()
	draw(b)
	equal(real.json.encode(b.state), before, "the state after a draw of a new snapshot")
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
real.exec({ "/bin/mkdir", "-p", snapdir })
local ok, err = pcall(function()
	for _, name in ipairs(names) do
		tests[name]()
	end
end)
rex, os.getenv = real, getenv
for _, name in ipairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
real.exec({ "/bin/rm", "-rf", home })
assert(ok, err)
print("test_dashboard_keys: " .. #names .. " passed")
