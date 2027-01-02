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
	local h = { fn = fn }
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
	package.loaded["extensions.raptorpack.cli"].run = function(argv)
		st.runs[#st.runs + 1] = table.concat(argv, " ")
		return st.ok, "daemon would not start"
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

local function state(b)
	return st.def.methods.state(b)
end

local tests = {}

function tests.draws_the_goldens()
	load()
	equal(st.def.name, "dev.raptorpack.dashboard", "block type")
	equal(st.def.title, "Agent Dashboard", "title")
	local b = block()
	has(draw(b), "Looking for agents…")
	equal(st.resolved, 0, "no Rex call inside draw")
	run()
	equal(b.state.own_session, "session:2", "own session")
	publish(10, 100)
	poll()
	equal(draw(b), read(goldens .. "dashboard/page.w120.txt"), "120 columns")
	equal(draw(b, 80), read(goldens .. "dashboard/page.w80.txt"), "80 columns")
	equal(#st.runs, 0, "no CLI call")
end

function tests.a_new_seq_redraws()
	local b = ready()
	equal(state(b).drawn_seq, 10, "drawn seq")
	local redraws = b.redraws
	publish(10, 101)
	poll()
	equal(b.redraws, redraws, "same seq: no redraw")
	publish(11, 102, function(e)
		e.data.agents[1].title = "A new title"
		e.data.start_tab = "window:3"
	end)
	poll()
	equal(b.redraws, redraws + 1, "a new one: one redraw")
	equal(state(b).seq, 11, "seq read")
	equal(state(b).drawn_seq, 10, "not drawn yet")
	has(draw(b), "A new title")
	equal(state(b).drawn_seq, 11, "drawn")
	equal(state(b).session, "session:2", "session")
end

function tests.start_tab_is_selected_once()
	local b = ready()
	equal(b.state.selected, "block:1", "the start tab's most urgent agent")
	b.state.selected = "block:5"
	publish(11, 101)
	poll()
	draw(b)
	equal(b.state.selected, "block:5", "the selection stays")
	b.cache = {}
	draw(b)
	poll()
	draw(b)
	equal(b.state.selected, "block:5", "also after a plugin restart")
	publish(12, 102, function(e)
		e.data.start_tab = "window:3"
	end)
	poll()
	draw(b)
	equal(b.state.selected, "block:6", "the first snapshot was a closed Dashboard's")
end

function tests.no_start_tab_selects_the_newest()
	load()
	local b = block()
	publish(10, 100, function(e)
		e.data.start_tab = nil
	end)
	draw(b)
	poll()
	draw(b)
	equal(b.state.selected, "block:1", "the newest")
	equal(b.state.want, nil, "no tab asked for")
end

function tests.stale_reconnects_with_backoff()
	local b = ready()
	local ensures = {}
	for i = 1, 25 + 5 * (1 + 2 + 5 + 30) do
		local before = #st.runs
		poll()
		if i == 24 then
			equal(state(b).banner, nil, "24 polls: not stale yet")
		end
		if #st.runs > before then
			equal(st.runs[#st.runs], "daemon --ensure", "argv")
			ensures[#ensures + 1] = i
		end
	end
	equal(table.concat(ensures, " "), "25 30 40 65 215", "polls that ran it")
	equal(state(b).banner, "reconnecting…", "banner")
	local lines = draw(b)
	equal(lines:match("^[^\n]*\n[^\n]*\n[^\n]*\n([^\n]*)"), "reconnecting…", "the banner's row")
	has(lines, "a scope\n")
	publish(10, 200)
	poll()
	equal(state(b).banner, nil, "the heartbeat is back")
	equal(draw(b), read(goldens .. "dashboard/page.w120.txt"), "the banner's row goes")
end

function tests.all_sessions_before_a_size()
	load()
	local b = block()
	draw(b, 0, 5)
	equal(b.state.all, true, "the scope that a key would change")
end

function tests.failed_ensure_toasts()
	local b = ready()
	st.ok = false
	for _ = 1, 25 do
		poll()
	end
	has(draw(b), "reconnecting…\n! daemon would not start\n")
	has(draw(b, 40, 5), "reconnecting…\n! daemon would not start\n")
	draw(b, 0, 5)
	run(snap.TOAST + 1)
	equal(draw(b):find("would not start", 1, true), nil, "gone after 4 s")
end

function tests.schema_and_link_banners()
	local b = ready()
	publish(11, 101, function(e)
		e.schema = 2
	end)
	poll()
	local lines = draw(b)
	has(lines, "RaptorPack updated: restart the plugin\n")
	equal(lines:find("claude-1", 1, true), nil, "data of another schema isn't drawn")
	publish(12, 102, function(e)
		e.rex_link = false
	end)
	poll()
	lines = draw(b)
	has(lines, "Rex link down: run raptorpack doctor\n")
	has(lines, "claude-1")
end

function tests.unreadable_snapshot_is_read_again()
	local b = ready()
	write(snapdir .. "/dashboard.json", "{not json")
	write(snapdir .. "/dashboard.seq", "11 101\n")
	poll()
	poll()
	equal(#st.logs, 1, "logged once")
	has(st.logs[1], "raptorpack: dashboard: ")
	has(draw(b), "claude-1")
	publish(11, 102)
	poll()
	draw(b)
	equal(state(b).drawn_seq, 11, "the good one is drawn")
end

function tests.ticks_redraw_and_find_the_session()
	load()
	st.session = nil
	local b = block()
	draw(b)
	run()
	equal(b.state.own_session, nil, "Rex can't tell yet")
	st.session = "session:1"
	st.ticker.fn()
	run()
	equal(b.state.own_session, "session:1", "asked again")
	local redraws = b.redraws
	st.ticker.fn()
	run()
	equal(st.resolved, 2, "known: not asked again")
	equal(b.redraws, redraws + 1, "a tick redraws the ages")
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

function tests.keys_and_wheel_scroll()
	local b = ready()
	b.state.selected = "block:6"
	draw(b, 80, 16)
	local function press(name)
		send_key(b, name)
		draw(b, 80, 16)
		return b.cache.scroll
	end
	local step = b.cache.page - 1
	equal(press("g"), 0, "g: the top")
	equal(press("pagedown"), step, "PgDn")
	equal(press("space"), math.min(2 * step, b.cache.scroll), "Space")
	equal(b.cache.scroll > step, true, "Space moves on")
	press("g")
	press("space")
	equal(press("pageup"), 0, "PgUp")
	press("pagedown")
	equal(press("b"), 0, "b")
	st.def.on.mouse(b, { kind = "wheel", dy = 1 })
	draw(b, 80, 16)
	equal(b.cache.scroll, 3, "the wheel")
	st.def.on.mouse(b, { kind = "wheel", dy = -2 })
	draw(b, 80, 16)
	equal(b.cache.scroll, 0, "not above the top")
	st.def.on.mouse(b, nil)
	equal(#st.runs, 0, "no CLI call")
end

function tests.close_stops_the_timers()
	local b = ready()
	st.def.close(b)
	equal(st.poller.stopped, true, "poller")
	equal(st.ticker.stopped, true, "ticker")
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
print("test_dashboard: " .. #names .. " passed")
