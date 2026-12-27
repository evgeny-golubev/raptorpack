-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local real = rex
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local goldens = dir .. "../../testdata/snap/"

-- The snapshot folder lives in a new folder, never the real state.
local home = assert(real.exec({ "/usr/bin/mktemp", "-d" }), "mktemp")
assert(home.ok, "mktemp: " .. tostring(home.stderr))
home = home.stdout:gsub("%s+$", "")
local snapdir = home .. "/state/snap"
local st, pond, snap, cli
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
	"pond_sprites",
	"pond_scene",
	"pond_draw",
	"pond",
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

local fixture = read(goldens .. "pond_members.json")
local golden = read(goldens .. "pond/members.w40.txt")
local empty = string.rep("\n", 20)

--- Writes the snapshot as the daemon does: the .json, then the .seq.
local function publish(seq, hb, change)
	local env = real.json.decode(fixture)
	env.seq, env.heartbeat = seq, hb
	if change then
		change(env)
	end
	write(snapdir .. "/window_9.json", real.json.encode(env))
	write(snapdir .. "/window_9.seq", seq .. " " .. hb .. "\n")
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
	st.timers[delay] = h
	return h
end

local function load()
	st = { tasks = {}, logs = {}, runs = {}, timers = {}, resolved = 0, window = "window:9", ok = true }
	os.remove(snapdir .. "/window_9.json")
	os.remove(snapdir .. "/window_9.seq")
	rex = setmetatable({
		every = timer,
		log = function(msg)
			st.logs[#st.logs + 1] = msg
		end,
		call = function(method, args)
			equal(method, "target.resolve", "the only Rex call")
			equal(args.queries[1], "pond", "the block asked for")
			st.resolved = st.resolved + 1
			if not st.window then
				return { results = { { status = "not_found" } } }
			end
			return {
				results = { { status = "resolved", target = { session_id = "session:2", window_id = st.window } } },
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
	cli = package.loaded["extensions.raptorpack.cli"]
	pond = package.loaded["extensions.raptorpack.pond"]
	cli.run = function(argv, opts)
		st.runs[#st.runs + 1] = table.concat(argv, " ")
		st.timeout = opts and opts.timeout
		return st.ok, "it failed"
	end
end

local function block()
	return {
		id = "pond",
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
	local frame = { width = width or 40, height = height or 20 }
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

local function fire(every)
	st.timers[every].fn()
	run()
end

local function poll()
	fire(pond.POLL)
end

--- A pond drawn with seq 10, its window found.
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

local function press(b, x, y, button)
	st.def.on.mouse(b, { kind = "press", button = button or "left", x = x, y = y })
	run()
end

--- The row (from 1) of the screen that shows `needle`.
local function row_of(screen, needle)
	local y = 0
	for line in screen:gmatch("([^\n]*)\n") do
		y = y + 1
		if line:find(needle, 1, true) then
			return y
		end
	end
	error(needle .. ": not in\n" .. screen, 2)
end

local tests = {}

function tests.draws_the_golden()
	load()
	equal(st.def.name, "dev.raptorpack.pond", "block type")
	equal(st.def.title, "Crabs", "title")
	equal(st.def.methods.size, nil, "Rex answers size")
	local b = block()
	equal(draw(b), empty, "no snapshot yet")
	equal(st.resolved, 0, "no Rex call inside draw")
	run()
	equal(state(b).window, "window:9", "window")
	publish(10, 100)
	poll()
	equal(state(b).seq, 10, "seq read")
	equal(state(b).drawn_seq, nil, "not drawn yet")
	equal(draw(b), golden, "40 columns")
	equal(state(b).drawn_seq, 10, "drawn")
	equal(#st.runs, 0, "no CLI call")
end

function tests.a_new_seq_redraws()
	local b = ready()
	local redraws = b.redraws
	publish(10, 101)
	poll()
	equal(b.redraws, redraws, "same seq: no redraw")
	publish(11, 102, function(e)
		e.data.members[1].name = "renamed-1"
	end)
	poll()
	equal(b.redraws, redraws + 1, "a new one: one redraw")
	has(draw(b), "renamed-1")
end

function tests.ticker_stops_without_draws()
	local b = ready()
	local ticker = st.timers[pond.STEP]
	local redraws = b.redraws
	fire(pond.STEP)
	equal(b.redraws, redraws + 1, "a step redraws")
	equal(draw(b) ~= golden, true, "the crabs move")
	fire(pond.STEP)
	equal(ticker.stopped, nil, "drawn: it goes on")
	redraws = b.redraws
	fire(pond.STEP)
	equal(ticker.stopped, true, "no draw since the last step: stopped")
	equal(b.redraws, redraws, "and no redraw")
	draw(b)
	equal(st.timers[pond.STEP] ~= ticker, true, "a draw starts it again")
	draw(b)
	fire(pond.STEP)
	equal(b.redraws, redraws + 1, "it redraws again")
end

function tests.a_fixed_step_for_the_pictures()
	env.RAPTORPACK_TEST_TICK = "0"
	local b = ready()
	fire(pond.STEP)
	local screen = draw(b)
	env.RAPTORPACK_TEST_TICK = nil
	equal(screen, golden, "the crabs stay")
end

function tests.click_focuses_the_agent()
	local b = ready()
	local y = row_of(draw(b), "codex-1")
	press(b, 2, y)
	equal(table.concat(st.runs, "\n"), "focus --agent block:2", "a crab")
	equal(st.timeout, cli.TALK_TIMEOUT, "timeout")
	press(b, 40, y)
	press(b, 2, y, "right")
	st.def.on.mouse(b, { kind = "release", button = "left", x = 2, y = y })
	st.def.on.mouse(b, { kind = "wheel", dy = 1 })
	st.def.on.mouse(b, nil)
	run()
	equal(#st.runs, 1, "empty space and other events do nothing")
	local click = { kind = "press", button = "left", x = 2, y = y }
	st.def.on.mouse(b, click)
	st.def.on.mouse(b, click)
	run()
	equal(#st.runs, 2, "a click while another one's call runs")
	press(b, 2, y)
	equal(#st.runs, 3, "a click after it")
end

function tests.failed_click_toasts()
	local b = ready()
	st.ok = false
	press(b, 2, row_of(draw(b), "codex-1"))
	equal(draw(b):match("^[^\n]*"), "! it failed", "the toast's row")
	run(snap.TOAST + 1)
	equal(draw(b), golden, "gone after 4 s")
end

function tests.stale_snapshot_empties_the_pond()
	local b = ready()
	for _ = 1, snap.STALE_POLLS - 1 do
		poll()
	end
	equal(draw(b), golden, "not stale yet")
	poll()
	equal(st.runs[1], "daemon --ensure", "the daemon is started")
	equal(draw(b), empty, "stale")
	press(b, 2, 2)
	equal(#st.runs, 1, "nothing to click")
	publish(10, 200)
	poll()
	equal(draw(b), golden, "the heartbeat is back")
end

function tests.unknown_schema_is_an_empty_pond()
	local b = ready()
	publish(11, 101, function(e)
		e.schema = 2
	end)
	poll()
	equal(draw(b), empty, "another schema")
end

function tests.unreadable_snapshot_is_read_again()
	local b = ready()
	write(snapdir .. "/window_9.json", "{not json")
	write(snapdir .. "/window_9.seq", "11 101\n")
	poll()
	poll()
	equal(#st.logs, 1, "logged once")
	has(st.logs[1], "raptorpack: pond: ")
	equal(draw(b), golden, "the last good one stays")
	publish(11, 102)
	poll()
	draw(b)
	equal(state(b).drawn_seq, 11, "the good one is drawn")
end

function tests.looks_for_the_window_again()
	load()
	st.window = nil
	local b = block()
	draw(b)
	run()
	poll()
	equal(draw(b), empty, "no window")
	equal(state(b).window, nil, "Rex can't tell yet")
	st.window = "window:9"
	fire(pond.LOCATE)
	equal(state(b).window, "window:9", "asked again")
	publish(10, 100)
	fire(pond.LOCATE)
	equal(st.resolved, 2, "with a snapshot: not asked again")
	poll()
	equal(draw(b), golden, "drawn")
end

function tests.close_stops_the_timers()
	local b = ready()
	st.def.close(b)
	for every, timer in pairs(st.timers) do
		equal(timer.stopped, true, "the timer of " .. every .. " s")
	end
	draw(b)
	equal(b.cache.ticker, nil, "a late draw starts none")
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
print("test_pond: " .. #names .. " passed")
