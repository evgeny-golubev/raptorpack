-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local real = rex
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")

local S, W, BIN = "session:1", "window:1", "/stub/raptorpack"
-- The snapshot folder lives in a new folder, never the real state.
local home = assert(real.exec({ "/usr/bin/mktemp", "-d" }), "mktemp")
assert(home.ok, "mktemp: " .. tostring(home.stderr))
home = home.stdout:gsub("%s+$", "")
local snapdir = home .. "/state/snap"
local st, sidecar, snap
-- Loaded for each test, in this order, and dropped at the end.
local modules = {
	"format",
	"theme",
	"snap",
	"cli",
	"box_main",
	"box_gate_plan",
	"box_agents_open",
	"box_turn_log",
	"view",
	"tabs",
	"settings_page",
}

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local function write(path, text)
	local f = assert(io.open(path, "w"))
	f:write(text)
	f:close()
end

local function read_fixture(name)
	local f = assert(io.open(dir .. "../../testdata/snap/" .. name .. ".json", "r"))
	local s = f:read("*a")
	f:close()
	return s
end
local fixture = read_fixture("one_agent")
local two_agents = real.json.decode(read_fixture("two_agents"))

--- Writes the window's snapshot as the daemon does: the .json, then the .seq.
local function publish(seq, hb, change)
	local env = real.json.decode(fixture)
	env.seq, env.heartbeat = seq, hb
	if change then
		change(env)
	end
	local name = snapdir .. "/" .. snap.file_name(W)
	write(name .. ".json", real.json.encode(env))
	write(name .. ".seq", seq .. " " .. hb .. "\n")
end

local clock = tostring(os.time({ year = 2026, month = 12, day = 23, hour = 9, min = 30 }))
local getenv = os.getenv
os.getenv = function(name)
	if name == "RAPTORPACK_TEST_CLOCK" then
		return clock
	elseif name == "RAPTORPACK_HOME" then
		return home
	elseif name == "RAPTORPACK_BIN" then
		return BIN
	end
	return getenv(name)
end

local function fake_rex()
	st = { tasks = {}, logs = {}, started = {}, loads = 0, result = { ok = true, code = 0, stderr = "" } }
	rex = setmetatable({
		log = function(msg)
			st.logs[#st.logs + 1] = msg
		end,
		call = function(method, args)
			if method == "target.resolve" then
				equal(args.kinds[1], "block", "resolve kind")
				local target = { kind = "block", block_id = args.queries[1], session_id = S, window_id = W }
				return { results = { { query = args.queries[1], status = "resolved", target = target } } }
			end
			error("unexpected " .. method)
		end,
		block_type = function(def)
			st.def = def
		end,
		exec = {
			start = function(argv, opts)
				st.started[#st.started + 1] = { argv = argv, opts = opts }
				return {
					wait = function()
						return st.result
					end,
					kill = function() end,
				}
			end,
		},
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
	local load = snap.load
	snap.load = function(path)
		st.loads = st.loads + 1
		return load(path)
	end
	sidecar = dofile(dir .. "sidecar.lua")
end

local function block()
	return {
		id = "side",
		state = {},
		cache = {},
		redraws = 0,
		after = function(_, delay, fn)
			st.tasks[#st.tasks + 1] = { delay = delay, fn = fn }
		end,
		every = function(_, delay, fn)
			local h = { delay = delay, fn = fn }
			function h.stop()
				h.stopped = true
			end
			st[delay == sidecar.POLL and "poller" or "locator"] = h
			return h
		end,
		redraw = function(self)
			self.redraws = self.redraws + 1
		end,
	}
end

local function draw(b, width)
	local lines = {}
	local frame = { width = width or 40, height = 20 }
	function frame:print(_, y, ...)
		lines[y] = table.concat({ ... })
	end
	st.def.draw(b, frame)
	return table.concat(lines, "\n")
end

--- Runs the tasks queued so far with a delay below `upto` (1 by default).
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

local function click(b, x, y)
	st.def.on.mouse(b, { kind = "press", button = "left", x = x, y = y, mods = "" })
end

local function has(text, needle, what)
	if not text:find(needle, 1, true) then
		error((what or needle) .. ": not in\n" .. text, 2)
	end
end

local function row_where(b, field)
	for y, row in ipairs(b.cache.drawn) do
		if row[field] then
			return y, row
		end
	end
	error("no drawn row with " .. field)
end

--- A sidecar drawn once, its window found, showing seq 10.
local function ready()
	fake_rex()
	local b = block()
	draw(b)
	run()
	equal(b.cache.window, W, "window located")
	publish(10, 100)
	poll()
	draw(b)
	return b
end

local tests = {}

function tests.registers_the_flavor()
	fake_rex()
	equal(st.def.name, "dev.raptorpack.sidecar", "block type")
end

function tests.locates_again_until_a_snapshot_exists()
	fake_rex()
	local b = block()
	draw(b)
	equal(b.cache.window, nil, "no lookup inside draw")
	run()
	equal(b.cache.window, W, "window")
	b.cache.window = nil
	st.locator.fn()
	run()
	equal(b.cache.window, W, "located again")
	publish(1, 1)
	b.cache.window = "other"
	st.locator.fn()
	equal(#st.tasks, 1, "no snapshot of window other: lookup")
	run()
	b.cache.window = W
	st.locator.fn()
	equal(#st.tasks, 0, "a snapshot exists: no lookup")
end

function tests.changed_seq_redraws_and_same_seq_does_not_decode()
	local b = ready()
	equal(st.loads, 1, "first snapshot decoded")
	equal(b.state.drawn_seq, 10, "drawn seq")
	has(draw(b), "Fix the login", "session title")
	local redraws = b.redraws
	publish(10, 101)
	poll()
	equal(st.loads, 1, "same seq: no decode")
	equal(b.redraws, redraws, "same seq: no redraw")
	publish(11, 102)
	poll()
	equal(st.loads, 2, "new seq decoded")
	equal(b.redraws, redraws + 1, "redrawn within one poll")
	draw(b)
	local s = st.def.methods.state(b)
	equal(s.window, W, "state window")
	equal(s.seq, 11, "state seq")
	equal(s.drawn_seq, 11, "state drawn_seq")
	equal(s.banner, nil, "no banner")
end

function tests.unreadable_snapshot_is_read_again()
	local b = ready()
	local name = snapdir .. "/" .. snap.file_name(W)
	write(name .. ".json", "{not json")
	write(name .. ".seq", "11 101\n")
	poll()
	equal(#st.logs, 1, "logged")
	has(st.logs[1], "raptorpack: sidecar: ", "log line")
	has(draw(b), "Fix the login", "the old snapshot stays")
	equal(b.state.drawn_seq, 10, "drawn seq")
	poll()
	equal(st.loads, 3, "read again")
	equal(#st.logs, 1, "the same error is logged once")
	publish(11, 102)
	poll()
	draw(b)
	equal(b.state.drawn_seq, 11, "the good snapshot is drawn")
end

function tests.stale_shows_reconnecting_and_ensures_with_backoff()
	local b = ready()
	local ensures = {}
	for i = 1, 25 + 5 * (1 + 2 + 5 + 30) do
		local before = #st.started
		poll()
		if i == 24 then
			equal(st.def.methods.state(b).banner, nil, "24 polls: not stale yet")
		end
		if #st.started > before then
			equal(table.concat(st.started[#st.started].argv, " "), BIN .. " daemon --ensure", "ensure argv")
			ensures[#ensures + 1] = i
		end
	end
	equal(st.def.methods.state(b).banner, "reconnecting…", "banner")
	has(draw(b), "reconnecting…", "banner row")
	local gaps = {}
	for i = 2, #ensures do
		gaps[#gaps + 1] = (ensures[i] - ensures[i - 1]) / snap.POLLS_PER_SECOND
	end
	equal(ensures[1], 25, "first ensure when stale")
	equal(table.concat(gaps, " "), "1 2 5 30", "ensure gaps in seconds")
	publish(10, 200)
	poll()
	equal(st.def.methods.state(b).banner, nil, "heartbeat back clears the banner")
end

function tests.failed_ensure_shows_a_toast()
	local b = ready()
	st.result = { ok = false, code = 1, stderr = "daemon would not start" }
	for _ = 1, 25 do
		poll()
	end
	has(draw(b), "! daemon would not start", "toast")
end

function tests.schema_and_link_banners()
	local b = ready()
	publish(11, 101, function(env)
		env.schema = 2
	end)
	poll()
	has(draw(b), "RaptorPack updated: restart the plugin", "schema banner")
	st.def.keys[","](b)
	local header = draw(b):match("^[^\n]*")
	equal(header:find("demo", 1, true), nil, "the page's header reads data of another schema")
	equal(draw(b, 0), "", "the page in no width")
	st.def.keys.escape(b)
	publish(12, 102, function(env)
		env.rex_link = false
	end)
	poll()
	has(draw(b), "Rex link down: run raptorpack doctor", "link banner")
end

function tests.gear_opens_and_closes_the_page()
	fake_rex()
	local early = block()
	click(early, 1, 1)
	equal(early.cache.page, nil, "a click before the first draw")
	local b = ready()
	click(b, 40, 1)
	has(draw(b), "SETTINGS", "page open")
	click(b, 39, 1)
	equal(b.cache.page, nil, "gear closes the page")
	draw(b, 0)
	click(b, 1, 1)
	equal(b.cache.page, nil, "a click after a draw in no width")
	st.def.keys[","](b)
	has(draw(b), "SETTINGS", "comma opens")
	st.def.keys.escape(b)
	equal(b.cache.page, nil, "escape closes")
	st.def.keys.tab(b)
	equal(b.cache.page, nil, "one tab: tab does nothing")
end

function tests.heading_click_folds()
	local b = ready()
	local y, row = row_where(b, "box")
	equal(row.box, "main", "the agent box's heading")
	click(b, 3, y)
	equal(b.state.folded.main, true, "folded")
	local text = draw(b)
	equal(text:find("Fix the login", 1, true), nil, "folded body hidden")
	click(b, 3, y)
	equal(b.state.folded.main, nil, "open again")
	has(draw(b), "Fix the login", "body back")
end

function tests.agent_click_focuses_and_failure_toasts()
	local b = ready()
	for _, r in ipairs(b.cache.drawn) do
		equal(r.agent, nil, "one member: no member row")
	end
	publish(11, 101, function(env)
		env.data = two_agents.data
	end)
	poll()
	draw(b)
	local y, row = row_where(b, "agent")
	equal(row.agent, "block:1", "row agent")
	click(b, 5, y)
	equal(#st.started, 0, "focus runs in a task")
	run()
	equal(#st.started, 1, "focus started")
	equal(table.concat(st.started[1].argv, " "), BIN .. " focus --agent block:1", "focus argv")
	st.result = { ok = false, code = 1, stderr = "raptorpack: no agent block:1" }
	click(b, 5, y)
	run()
	has(draw(b), "! raptorpack: no agent block:1", "toast")
	run(sidecar.TOAST + 1)
	equal(draw(b):find("no agent", 1, true), nil, "toast gone after 4 s")
end

function tests.close_stops_polling()
	local b = ready()
	st.def.close(b)
	equal(st.poller.stopped, true, "poller stopped")
	equal(st.locator.stopped, true, "locator stopped")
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
print("test_sidecar: " .. #names .. " passed")
