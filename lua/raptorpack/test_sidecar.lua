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
	"tab_changes",
	"tab_tasks",
	"tab_prompts",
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
local changes_repo = read_fixture("changes_repo")
local chat_talk = read_fixture("chat_talk")

local function read_tasks(name)
	local f = assert(io.open(dir .. "../../testdata/tasks/" .. name .. ".json", "r"))
	local s = f:read("*a")
	f:close()
	return s
end
local tasks_today = read_tasks("today")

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

-- The golden clock, 2026-12-23 09:30 UTC, as in test_view.lua.
local clock = "1798018200"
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

-- Rex draws a block again after each call of a self:every timer, but not of a
-- rex.every one.
local function timer(delay, fn)
	local h = { delay = delay, fn = fn }
	function h.stop()
		h.stopped = true
	end
	local name = delay == sidecar.POLL and "poller" or delay == sidecar.LOCATE and "locator" or "ticker"
	st[name] = h
	return h
end

local function fake_rex()
	st = {
		tasks = {},
		logs = {},
		started = {},
		loads = 0,
		now = 1000,
		result = { ok = true, code = 0, stderr = "" },
	}
	rex = setmetatable({
		every = timer,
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
				local s = { argv = argv, opts = opts }
				st.started[#st.started + 1] = s
				return {
					wait = function(_, timeout)
						s.timeout = timeout
						return type(st.result) == "function" and st.result(argv) or st.result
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
	package.loaded["extensions.raptorpack.tab_runner"].now = function()
		return st.now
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

local function draw(b, width)
	local lines = {}
	local frame = { width = width or 40, height = st.height or 20 }
	function frame:print(_, y, ...)
		lines[y] = table.concat({ ... })
	end
	st.def.draw(b, frame)
	local last = 0
	for y in pairs(lines) do
		last = math.max(last, y)
	end
	for y = 1, last do
		lines[y] = lines[y] or ""
	end
	return table.concat(lines, "\n"), lines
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

--- The CLI calls started so far, without the binary, joined by "|".
local function argvs()
	local out = {}
	for _, s in ipairs(st.started) do
		equal(s.argv[1], BIN, "binary")
		out[#out + 1] = table.concat(s.argv, " ", 2)
	end
	return table.concat(out, "|")
end

--- Sends a key as Rex does: to `key`, and to its action if that leaves it.
local function send_key(b, name)
	if st.def.key and st.def.key(b, { key = name }) then
		return
	end
	local method = st.def.methods.sidecar_press
	for _, action in pairs(method.actions) do
		if action.keys[1] == name or action.keys[2] == name then
			method.run(b, action.args)
			return
		end
	end
	error("nothing takes the key " .. name)
end

local function press(b, name)
	send_key(b, name)
end

--- A ready sidecar showing two_agents with a third member, block:3.
local function three_agents()
	local b = ready()
	publish(11, 101, function(env)
		env.data = real.json.decode(real.json.encode(two_agents.data))
		local m = env.data.members
		m[3] = { block = "block:3", agent = "codex", state = "idle", name = "codex-2" }
	end)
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
	equal(b.cache.drawn_seq, 10, "drawn seq")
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
	equal(b.cache.drawn_seq, 10, "drawn seq")
	poll()
	equal(st.loads, 3, "read again")
	equal(#st.logs, 1, "the same error is logged once")
	publish(11, 102)
	poll()
	draw(b)
	equal(b.cache.drawn_seq, 11, "the good snapshot is drawn")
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
	send_key(b, ",")
	local header = draw(b):match("^[^\n]*")
	equal(header:find("demo", 1, true), nil, "the page's header reads data of another schema")
	equal(draw(b, 0), "", "the page in no width")
	send_key(b, "escape")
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
	send_key(b, ",")
	has(draw(b), "SETTINGS", "comma opens")
	send_key(b, "escape")
	equal(b.cache.page, nil, "escape closes")
	send_key(b, "tab")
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
	equal(#st.started, 0, "select and focus run in a task")
	run()
	equal(argvs(), "select --sidecar side --agent block:1|focus --agent block:1", "select, then focus")
	st.result = { ok = false, code = 1, stderr = "raptorpack: no agent block:1" }
	click(b, 5, y)
	run()
	equal(#st.started, 3, "a failing select stops before focus")
	has(draw(b), "! raptorpack: no agent block:1", "toast")
	run(sidecar.TOAST + 1)
	equal(draw(b):find("no agent", 1, true), nil, "toast gone after 4 s")
end

function tests.queued_call_that_throws_does_not_block_the_next()
	local b = ready()
	publish(11, 101, function(env)
		env.data = two_agents.data
	end)
	poll()
	draw(b)
	local y = row_where(b, "agent")
	local calls = 0
	st.result = function()
		calls = calls + 1
		if calls == 1 then
			local redraw = b.redraw
			b.redraw = function(self)
				b.redraw = redraw
				error("redraw broke", 0)
			end
			return { ok = false, code = 1, stderr = "raptorpack: no agent block:1" }
		end
		return { ok = true, code = 0, stderr = "" }
	end
	click(b, 5, y)
	click(b, 5, y)
	run()
	equal(
		argvs(),
		"select --sidecar side --agent block:1|select --sidecar side --agent block:1|focus --agent block:1",
		"the second call runs"
	)
	has(draw(b), "! redraw broke", "the error toasts")
	equal(#b.cache.queue, 0, "queue empty")
	click(b, 5, (row_where(b, "agent")))
	run()
	equal(#st.started, 5, "a later call still runs")
end

function tests.queued_call_whose_error_toast_throws_does_not_block_the_next()
	local b = ready()
	publish(11, 101, function(env)
		env.data = two_agents.data
	end)
	poll()
	draw(b)
	local y = row_where(b, "agent")
	st.result = { ok = false, code = 1, stderr = "raptorpack: no agent block:1" }
	click(b, 5, y)
	click(b, 5, y)
	local redraw, throws = b.redraw, 2
	b.redraw = function(self)
		if throws > 0 then
			throws = throws - 1
			error("redraw broke", 0)
		end
		return redraw(self)
	end
	run()
	equal(#st.started, 2, "the second call runs")
	equal(#b.cache.queue, 0, "queue empty")
	click(b, 5, y)
	run()
	equal(#st.started, 3, "a later call still runs")
end

local function select_snapshot(seq, selected, gone)
	publish(seq, seq + 90, function(env)
		env.data = real.json.decode(real.json.encode(two_agents.data))
		env.data.selected = selected
		if not gone then
			env.data.members[3] = { block = "block:3", agent = "codex", state = "idle", name = "codex-2" }
		end
	end)
	poll()
end

function tests.up_down_pick_members_and_wrap()
	local b = three_agents()
	press(b, "down")
	equal(b.cache.picked, "block:3", "down from the selected block:2")
	equal(#st.started, 0, "select runs in a task")
	run()
	press(b, "down")
	run()
	equal(b.cache.picked, "block:1", "down wraps to the first")
	press(b, "up")
	equal(b.cache.picked, "block:3", "up wraps to the last")
	has(draw(b), "▸ ● codex-2", "the picked member is marked")
	select_snapshot(12, "block:1")
	equal(b.cache.picked, "block:3", "a snapshot before the select's answer keeps the pick")
	equal(
		argvs(),
		"select --sidecar side --agent block:3|select --sidecar side --agent block:1|select --sidecar side --agent block:3",
		"select argv"
	)
	select_snapshot(13, "block:1")
	equal(b.cache.picked, nil, "a snapshot after the answer clears the pick")
	press(b, "down")
	select_snapshot(14, "block:2")
	equal(b.cache.picked, nil, "the snapshot selects it: the pick clears")
	press(b, "down")
	select_snapshot(15, "block:2", true)
	equal(b.cache.picked, nil, "the picked member left the tab: the pick clears")
end

function tests.a_snapshot_written_before_the_answer_keeps_the_pick()
	local b = three_agents()
	press(b, "down")
	publish(12, 102, function(env)
		env.data = real.json.decode(real.json.encode(b.cache.env.data))
	end)
	run()
	poll()
	equal(b.cache.picked, "block:3", "read after the answer, but written before it")
	select_snapshot(13, "block:2")
	equal(b.cache.picked, nil, "written after the answer")
end

function tests.quick_selects_run_in_order()
	local b = three_agents()
	press(b, "down")
	press(b, "down")
	equal(#st.tasks, 1, "one task runs both")
	run()
	equal(argvs(), "select --sidecar side --agent block:3|select --sidecar side --agent block:1", "in the order picked")
	press(b, "down")
	run()
	equal(#st.started, 3, "a later pick starts a new task")
end

function tests.failed_select_or_the_selected_member_leave_no_pick()
	local b = three_agents()
	st.result = { ok = false, code = 1, stderr = "raptorpack: no agent block:3" }
	press(b, "down")
	run()
	equal(b.cache.picked, nil, "the failed select's pick clears")
	has(draw(b), "! raptorpack: no agent block:3", "toast")
	st.result = { ok = true, code = 0, stderr = "" }
	press(b, "enter")
	equal(b.cache.picked, nil, "enter on the selected member picks nothing")
end

function tests.one_member_up_down_do_nothing()
	local b = ready()
	press(b, "down")
	press(b, "up")
	run()
	equal(#st.started, 0, "no select")
end

function tests.enter_selects_then_focuses_and_failure_toasts()
	local b = three_agents()
	press(b, "enter")
	run()
	equal(argvs(), "select --sidecar side --agent block:2|focus --agent block:2", "the selected member")
	press(b, "down")
	run()
	st.started = {}
	press(b, "enter")
	run()
	equal(argvs(), "select --sidecar side --agent block:3|focus --agent block:3", "the picked member")
	st.result = function(argv)
		if argv[2] == "focus" then
			return { ok = false, code = 1, stderr = "raptorpack: focus failed" }
		end
		return { ok = true, code = 0, stderr = "" }
	end
	press(b, "enter")
	run()
	has(draw(b), "! raptorpack: focus failed", "a failing focus toasts")
end

function tests.scroll_clamps()
	local b = ready()
	publish(11, 101, function(env)
		env.data = real.json.decode(read_fixture("claude_session")).data
	end)
	poll()
	draw(b)
	local bottom = b.cache.bottom
	assert(bottom > 0, "claude_session is taller than 20 rows")
	press(b, "pagedown")
	equal(b.state.scroll, math.min(bottom, 18), "page down")
	press(b, "end")
	equal(b.state.scroll, bottom, "end")
	press(b, "pagedown")
	equal(b.state.scroll, bottom, "clamped at the bottom")
	press(b, "home")
	equal(b.state.scroll, 0, "home")
	press(b, "pageup")
	equal(b.state.scroll, 0, "clamped at the top")
	st.def.on.mouse(b, { kind = "wheel", dy = 1, x = 1, y = 5 })
	equal(b.state.scroll, 3, "a wheel notch scrolls 3 rows")
	st.def.on.mouse(b, { kind = "wheel", dy = -5, x = 1, y = 5 })
	equal(b.state.scroll, 0, "the wheel clamps too")
end

function tests.gear_follows_the_scroll()
	local b = ready()
	publish(11, 101, function(env)
		env.data = real.json.decode(read_fixture("claude_session")).data
	end)
	poll()
	draw(b)
	equal(b.cache.gear_row, 1, "the clock row")
	press(b, "pagedown")
	draw(b)
	equal(b.cache.gear_row, nil, "scrolled off")
	click(b, 40, 1)
	equal(b.cache.page, nil, "a gear click after a scroll does nothing on row 1")
	press(b, "home")
	draw(b)
	click(b, 40, 1)
	equal(b.cache.page ~= nil, true, "the gear opens the page again")
end

function tests.brackets_pick_a_box_and_z_folds_it()
	local b = ready()
	publish(11, 101, function(env)
		env.data = real.json.decode(read_fixture("claude_session")).data
	end)
	poll()
	draw(b)
	press(b, "z")
	equal(b.cache.focus, "members", "z with no pick picks the first box")
	equal(b.state.folded.members, true, "and folds it")
	press(b, "z")
	equal(b.state.folded.members, nil, "z again opens it")
	draw(b)
	local boxes = b.cache.boxes
	assert(#boxes > 1, "claude_session has more than one box")
	press(b, "]")
	equal(b.cache.focus, boxes[2], "] picks the next box")
	press(b, "z")
	equal(b.state.folded[boxes[2]], true, "z folds the picked box")
	press(b, "[")
	press(b, "[")
	equal(b.cache.focus, boxes[1], "[ stops at the first")
end

function tests.leaves_keys_to_rex()
	local b = ready()
	equal(st.def.keys, nil, "Rex refuses a block type with a keys table")
	for _, name in ipairs({ ",", "q", "n", "f5" }) do
		equal(st.def.key(b, { key = name }), nil, name .. " is for the actions and the user's own")
	end
end

function tests.press_method_runs_the_keys()
	local b = ready()
	local method = st.def.methods.sidecar_press
	local names = {}
	for name, action in pairs(method.actions) do
		equal(name:match("^sidecar_key_[a-z_]+$"), name, "a name that Rex takes")
		equal(action.args.key, action.keys[1], "its argument")
		names[action.keys[1]] = name
	end
	equal(names.a, "sidecar_key_a", "a")
	equal(names.A, "sidecar_key_shift_a", "A is another action")
	method.run(b, { key = "," })
	equal(b.cache.page ~= nil, true, ", opens the settings")
	method.run(b, { key = "escape" })
	equal(b.cache.page, nil, "escape closes them")
	method.run(b, {})
	method.run(b, { key = "no such key" })
end

function tests.drawing_leaves_the_state_alone()
	local b = ready()
	local before = real.json.encode(b.state)
	publish(11, 101)
	poll()
	draw(b)
	equal(real.json.encode(b.state), before, "the state after a draw of a new snapshot")
end

function tests.ticker_redraws_while_a_turn_runs()
	local b = ready()
	equal(st.ticker, nil, "nothing runs: no ticker")
	local session = real.json.decode(read_fixture("claude_session")).data
	session.agents = nil
	publish(11, 101, function(env)
		env.data = session
	end)
	poll()
	draw(b)
	local ticker = st.ticker
	assert(ticker and not ticker.stopped, "a running turn starts the ticker")
	equal(ticker.delay, 1, "once a second")
	local redraws = b.redraws
	ticker.fn()
	ticker.fn()
	equal(b.redraws, redraws + 2, "a redraw each second")
	draw(b)
	equal(st.ticker, ticker, "one ticker at a time")
	publish(12, 102, function(env)
		session.turn.ms = 5000
		env.data = session
	end)
	poll()
	redraws = b.redraws
	ticker.fn()
	equal(ticker.stopped, true, "the turn ended: the ticker stops")
	equal(b.redraws, redraws, "no redraw once stopped")
	equal(b.cache.ticker, nil, "dropped")
	session.turn.ms = nil
	publish(13, 103, function(env)
		env.data = session
	end)
	poll()
	draw(b)
	st.def.close(b)
	equal(st.ticker.stopped, true, "close stops it")
end

function tests.subagent_runs_the_ticker()
	local b = ready()
	local session = real.json.decode(read_fixture("claude_session")).data
	session.turn.ms = 5000
	publish(11, 101, function(env)
		env.data = session
	end)
	poll()
	draw(b)
	assert(st.ticker and not st.ticker.stopped, "a running subagent starts the ticker")
end

--- Publishes changes_repo's data (or the JSON `base`'s) with the
--- `plugins.<id>` items in `on` set, then draws.
local function with_tabs(b, seq, on, base)
	publish(seq, seq + 90, function(env)
		env.data = real.json.decode(base or changes_repo).data
		for _, item in ipairs(env.data.settings) do
			local id = item.key:match("^plugins%.(.*)")
			if id then
				item.value = on[id] == true
			end
		end
	end)
	poll()
	return draw(b)
end

local function lines_of(text)
	local lines = {}
	for line in (text .. "\n"):gmatch("(.-)\n") do
		lines[#lines + 1] = line
	end
	return lines
end

function tests.a_tab_on_shows_the_bar_and_off_returns_to_session()
	local b = ready()
	local lines = lines_of(with_tabs(b, 11, { changes = true }))
	has(lines[1], " Session  Changes ", "the bar")
	has(lines[1], "⚙", "the gear on the bar")
	equal(lines[2], "", "an empty row under the bar")
	has(lines[3], "◷", "the clock row under it")
	equal(lines[3]:find("⚙", 1, true), nil, "no second gear on the clock row")
	click(b, 40, 3)
	equal(b.cache.page, nil, "no gear on the clock row")
	click(b, 38, 1)
	equal(b.cache.page, nil, "a click left of the gear")
	click(b, 40, 1)
	lines = lines_of(draw(b))
	has(lines[1], " Session  Changes ", "the bar over the settings")
	has(lines[5], "SETTINGS", "the gear on the bar opens the settings")
	click(b, 39, 1)
	equal(b.cache.page, nil, "the cell before the gear closes them")
	draw(b)
	click(b, 12, 1)
	equal(b.state.tab, "changes", "a click on the bar shows Changes")
	lines = lines_of(draw(b))
	equal(lines[2], "", "an empty row under the bar")
	has(lines[3], "feature/login", "the Changes tab from row 3")
	b.state.tabs.changes.tree = true
	click(b, 3, 1)
	equal(b.state.tab, nil, "a click on Session")
	click(b, 12, 1)
	lines = lines_of(with_tabs(b, 12, {}))
	equal(b.state.tab, nil, "turned off: back to Session")
	equal(b.state.tabs.changes, nil, "its state is dropped")
	equal(b.cache.bar, nil, "no bar")
	has(lines[1], "⚙", "the gear on the clock row")
	equal(b.cache.gear_row, 1, "the gear's row")
	with_tabs(b, 13, { changes = true })
	press(b, "tab")
	draw(b)
	equal(b.state.tabs.changes.tree, nil, "on again: a fresh state")
end

function tests.tab_and_shift_tab_wrap_through_the_tabs()
	local b = ready()
	with_tabs(b, 11, { changes = true, tasks = true })
	local seen = {}
	for _ = 1, 3 do
		press(b, "tab")
		seen[#seen + 1] = b.state.tab or "session"
	end
	equal(table.concat(seen, " "), "changes tasks session", "tab")
	press(b, "shift+tab")
	equal(b.state.tab, "tasks", "shift+tab wraps to the last")
	has(draw(b), "Loading tasks…", "the Tasks tab draws")
	press(b, "x")
	run()
	equal(argvs(), "tasks list --cached", "one list; x without a view does nothing")
end

function tests.brackets_on_the_changes_tab_pick_no_box()
	local b = ready()
	with_tabs(b, 11, { changes = true })
	press(b, "tab")
	draw(b)
	press(b, "]")
	press(b, "[")
	equal(b.cache.focus, nil, "no Session box picked")
end

function tests.changes_enter_and_click_run_diff()
	local b = ready()
	with_tabs(b, 11, { changes = true })
	press(b, "tab")
	draw(b)
	press(b, "down")
	press(b, "enter")
	equal(#st.started, 0, "diff runs in a task")
	run()
	local argv = st.started[1].argv
	equal(
		table.concat(argv, " "),
		BIN .. " diff --sidecar side --scope turn -- internal/auth/login.go",
		"enter on the first file"
	)
	equal(#argv, 8, "the path is one argument")
	equal(st.started[1].timeout, 22, "the diff limit")
	local _, lines = draw(b)
	local y
	for i, line in ipairs(lines) do
		if line:find("login_test.go", 1, true) then
			y = i
		end
	end
	assert(y, "the second file is drawn")
	click(b, 5, y)
	run()
	equal(
		table.concat(st.started[2].argv, " ", 2),
		"diff --sidecar side --scope turn -- internal/auth/login_test.go",
		"a click"
	)
end

function tests.failing_diff_shows_the_toast()
	local b = ready()
	with_tabs(b, 11, { changes = true })
	press(b, "tab")
	st.result = { ok = false, code = 1, stderr = "raptorpack: no sidecar side" }
	press(b, "enter")
	run()
	local lines = lines_of(draw(b))
	has(lines[3], "! raptorpack: no sidecar side", "the toast under the bar")
	has(table.concat(lines, "\n"), "feature/login", "the tab still draws")
	run(sidecar.TOAST + 1)
	equal(draw(b):find("no sidecar", 1, true), nil, "toast gone after 4 s")
end

function tests.comma_opens_the_page_from_the_changes_tab()
	local b = ready()
	with_tabs(b, 11, { changes = true })
	press(b, "tab")
	press(b, ",")
	has(draw(b), "SETTINGS", "the page")
	press(b, "escape")
	has(draw(b), "feature/login", "back on the Changes tab")
end

--- Answers each tasks call with tasks_today, other calls with success.
local function tasks_answer(argv)
	if argv[2] == "tasks" then
		return { ok = true, code = 0, stdout = tasks_today, stderr = "" }
	end
	return { ok = true, code = 0, stdout = "", stderr = "" }
end

function tests.tasks_tab_lists_when_shown_and_every_5_s()
	local b = ready()
	st.result = tasks_answer
	with_tabs(b, 11, { tasks = true })
	poll()
	equal(#st.started, 0, "hidden: no list")
	press(b, "tab")
	equal(#st.started, 0, "the list runs in a task")
	poll()
	equal(argvs(), "tasks list --cached", "shown: one list")
	equal(st.started[1].timeout, 5, "the list limit")
	has(draw(b), "Write the report", "the view is drawn")
	st.now = st.now + 4
	poll()
	equal(#st.started, 1, "not again before 5 s")
	st.now = st.now + 1
	poll()
	equal(argvs(), "tasks list --cached|tasks list --cached", "again after 5 s")
	press(b, "tab")
	st.now = st.now + 120
	poll()
	equal(#st.started, 2, "hidden: no list")
	press(b, ",")
	press(b, "tab")
	poll()
	equal(#st.started, 3, "shown again: a list")
	press(b, ",")
	st.now = st.now + 60
	poll()
	equal(#st.started, 3, "the Settings page hides it: no list")
end

function tests.tasks_tab_fills_in_after_loading()
	local b = ready()
	local loading = real.json.encode({ provider = "google", name = "Google Tasks", problem = "", loading = true })
	st.result = function(argv)
		return { ok = true, code = 0, stdout = loading, stderr = "" }
	end
	with_tabs(b, 11, { tasks = true })
	press(b, "tab")
	run()
	has(draw(b), "Loading tasks…", "the loading view")
	st.result = tasks_answer
	st.now = st.now + 5
	poll()
	has(draw(b), "Write the report", "the saved view at the next poll")
end

function tests.tasks_tab_whose_module_fails_runs_nothing()
	local b = ready()
	package.loaded["extensions.raptorpack.tab_tasks"] = {
		new = function()
			error("broken")
		end,
	}
	with_tabs(b, 11, { tasks = true })
	press(b, "tab")
	run()
	equal(#st.started, 0, "no tasks call")
	draw(b)
end

function tests.tasks_tab_runs_one_call_at_a_time()
	local b = ready()
	st.result = tasks_answer
	with_tabs(b, 11, { tasks = true })
	press(b, "tab")
	run()
	equal(argvs(), "tasks list --cached", "shown: a list")
	press(b, "r")
	press(b, "r")
	run()
	equal(#st.started, 2, "a second r while a call runs starts nothing")
	-- A call that never ends (its task errored) blocks for 60 s.
	press(b, "r")
	st.tasks = {}
	st.now = st.now + 59
	press(b, "r")
	equal(#st.tasks, 0, "still busy before 60 s")
	equal(b.cache.toast, nil, "an r says nothing")
	press(b, "x")
	run()
	equal(#st.started, 2, "an x starts nothing")
	has(draw(b), "A tasks call runs", "but toasts")
	st.now = st.now + 1
	press(b, "r")
	run()
	equal(
		argvs(),
		"tasks list --cached|tasks list --cached --refresh|tasks list --cached --refresh",
		"after 60 s the mark is stale"
	)
end

function tests.tasks_x_finishes_the_task_and_draws_the_answer()
	local b = ready()
	st.result = tasks_answer
	with_tabs(b, 11, { tasks = true })
	press(b, "tab")
	run()
	local done = real.json.decode(tasks_today)
	done.today_items[2].done, done.today_items[2].title = true, "Report sent"
	st.result = function(argv)
		return { ok = true, code = 0, stdout = real.json.encode(done), stderr = "" }
	end
	press(b, "x")
	run()
	equal(table.concat(st.started[2].argv, " ", 2), "tasks done --list L1 -- t1", "done argv")
	equal(st.started[2].timeout, 10, "the default limit")
	has(draw(b), "Report sent", "the returned view")
end

local prompts = {
	storage = "sqlite",
	prompts = {
		{ id = "2", title = "Explain", text = "Explain this code" },
		{ id = "1", title = "Review", text = "Review my diff\nand test it" },
	},
}

function tests.prompts_go_to_the_agent_the_clipboard_and_the_float()
	local b = ready()
	st.result = function(argv)
		local out = argv[2] == "prompts" and real.json.encode(prompts) or ""
		return { ok = true, code = 0, stdout = out, stderr = "" }
	end
	with_tabs(b, 11, { prompts = true })
	press(b, "tab")
	run()
	equal(argvs(), "prompts list --json --cached", "shown: a list")
	has(draw(b), "Explain this code", "the prompts")
	equal(b.state.tabs.prompts.view, nil, "Rex doesn't save them with the state")
	local agent = real.json.decode(changes_repo).data.members[1]
	has(draw(b), "→ " .. agent.name, "who gets it")
	local function after(what, want, ...)
		st.started = {}
		for _, key in ipairs({ ... }) do
			press(b, key)
			run()
		end
		equal(argvs(), want, what)
	end
	local message = "message %s--sidecar " .. b.id .. " --agent " .. agent.block .. " -- "
	after("Enter", message:format("--insert ") .. "Explain this code|focus --agent " .. agent.block, "enter")
	after("s", message:format("") .. "Review my diff\nand test it", "down", "s")
	has(draw(b), "Sent to " .. agent.name, "a toast")
	after("c", "prompts copy -- 1", "c")
	has(draw(b), "Copied Review", "a toast")
	after("+", "prompts ask add --block " .. b.id, "+")
	after("e", "prompts ask edit --block " .. b.id .. " --title Review -- 1", "e")
	after("one x", "", "x")
	has(draw(b), "x again deletes it", "it asks")
	after("another key", "", "up", "x", "down", "x")
	after("a second x", "prompts delete --json -- 1", "x")
	after("a search", "", "/", "?", "+", ",", "tab")
	equal(b.state.tabs.prompts.query, "?+,", "every key is text")
	equal(b.state.tab, nil, "but Tab changes the tab")
end

function tests.prompts_refused_by_the_daemon_stay_here()
	local b = ready()
	st.result = function(argv)
		if argv[2] == "message" then
			return { ok = false, code = 1, stdout = "", stderr = "raptorpack message: nothing was typed" }
		end
		return { ok = true, code = 0, stdout = real.json.encode(prompts), stderr = "" }
	end
	with_tabs(b, 11, { prompts = true })
	press(b, "tab")
	run()
	press(b, "enter")
	run()
	equal(#st.started, 2, "no focus")
	has(draw(b), "nothing was typed", "why")
end

function tests.tasks_a_asks_for_the_text()
	local b = ready()
	st.result = tasks_answer
	with_tabs(b, 11, { tasks = true })
	press(b, "tab")
	run()
	local asked = {}
	local answer = "Buy milk"
	function b:input(spec)
		asked[#asked + 1] = spec
		return answer
	end
	press(b, "a")
	equal(#asked, 0, "the input is asked in a task")
	run()
	equal(asked[1].title, "New task", "input title")
	equal(asked[1].text, nil, "Rex refuses this field")
	run()
	equal(argvs(), "tasks list --cached|tasks add Buy milk", "add argv")
	equal(#st.started[2].argv, 4, "the text is one argument")
	answer = "  "
	press(b, "a")
	run()
	run()
	answer = nil
	press(b, "a")
	run()
	run()
	equal(#st.started, 2, "an empty or cancelled input starts nothing")
	b.input = nil
	press(b, "a")
	has(draw(b), "! Run raptorpack tasks add TEXT", "no input: the toast")
	function b:input()
		return nil, "input refused"
	end
	run(sidecar.TOAST + 1)
	press(b, "a")
	run()
	has(draw(b), "! Run raptorpack tasks add TEXT", "a refused input: the toast")
end

function tests.reminders_login_runs_detached()
	local b = ready()
	st.result = tasks_answer
	with_tabs(b, 11, { reminders = true })
	press(b, "tab")
	run()
	press(b, "L")
	run()
	local login = st.started[2]
	equal(table.concat(login.argv, " ", 2), "tasks --reminders login --detach", "login argv")
	equal(login.timeout, 10, "the default limit")
end

function tests.failing_tasks_call_shows_the_toast()
	local b = ready()
	st.result = { ok = false, code = 1, stderr = "tasks: provider down" }
	with_tabs(b, 11, { tasks = true })
	press(b, "tab")
	run()
	local text = draw(b)
	has(text, "! tasks: provider down", "the toast")
	has(text, "Loading tasks…", "no view yet")
	equal(b.state.tabs.tasks.notice, "tasks: provider down", "the notice")
	run(sidecar.TOAST + 1)
	has(draw(b), "tasks: provider down", "the notice stays after the toast")
end

--- A ready sidecar showing chat_talk: codex-1 (block:2) is selected and
--- holds request 5. `change` may edit the data first.
local function held_ready(change)
	local b = ready()
	publish(11, 101, function(env)
		env.data = real.json.decode(chat_talk).data
		if change then
			change(env.data)
		end
	end)
	poll()
	draw(b)
	return b
end

local function all_strings()
	for _, s in ipairs(st.started) do
		for i, a in ipairs(s.argv) do
			equal(type(a), "string", "argv[" .. i .. "]")
		end
	end
end

function tests.held_down_walks_into_the_request_then_on()
	local b = held_ready()
	press(b, "down")
	run()
	equal(b.cache.held, 5, "down selects the held request")
	equal(#st.started, 0, "no CLI call")
	draw(b)
	local _, row = row_where(b, "held")
	equal(row.held, 5, "row.held")
	press(b, "up")
	equal(b.cache.held, nil, "up goes back to the member")
	press(b, "down")
	press(b, "down")
	equal(b.cache.held, nil, "past the last one: the next member")
	equal(b.cache.picked, "block:1", "down wraps to claude-1")
	run()
	equal(argvs(), "select --sidecar side --agent block:1", "select argv")
	draw(b)
	press(b, "down")
	equal(b.cache.held, nil, "claude-1's rows hold nothing while it is picked")
end

function tests.held_folded_open_holds_nothing()
	local b = held_ready()
	press(b, "down")
	equal(b.cache.held, 5, "down selects the held request")
	b.cache.focus = "open"
	press(b, "z")
	equal(b.state.folded.open, true, "OPEN folded")
	equal(b.cache.held, nil, "folding OPEN clears the selection")
	press(b, "down")
	equal(b.cache.held, nil, "down skips the hidden request")
	equal(b.cache.picked, "block:1", "and goes on to the next member")
end

function tests.held_one_member_walks_only_the_request()
	local b = held_ready(function(data)
		data.members = { data.members[2] }
	end)
	press(b, "down")
	equal(b.cache.held, 5, "down selects the request")
	press(b, "down")
	equal(b.cache.held, 5, "no member past it")
	press(b, "up")
	equal(b.cache.held, nil, "up goes back")
	press(b, "up")
	run()
	equal(#st.started, 0, "no CLI call")
end

function tests.held_member_click_clears_the_selection()
	local b = held_ready()
	press(b, "down")
	draw(b)
	click(b, 5, (row_where(b, "agent")))
	equal(b.cache.held, nil, "picking claude-1 clears it")
	run()
	equal(argvs(), "select --sidecar side --agent block:1|focus --agent block:1", "focus argv")
end

function tests.held_enter_and_click_answer()
	local b = held_ready()
	local asked, answer = {}, "yes"
	function b:input(spec)
		asked[#asked + 1] = spec
		return answer
	end
	press(b, "down")
	press(b, "enter")
	equal(#asked, 0, "the input is asked in a task")
	run()
	equal(asked[1].title, "Answer request 5", "input title")
	equal(asked[1].text, nil, "Rex refuses this field")
	run()
	equal(argvs(), "answer --sidecar side -- 5 yes", "answer argv")
	equal(st.started[1].timeout, 5, "the talk limit")
	b.cache.held = nil
	draw(b)
	click(b, 5, (row_where(b, "held")))
	equal(b.cache.held, 5, "the click selects it")
	run()
	run()
	equal(argvs(), "answer --sidecar side -- 5 yes|answer --sidecar side -- 5 yes", "the click answers")
	all_strings()
	answer = "  "
	press(b, "enter")
	run()
	run()
	answer = nil
	press(b, "enter")
	run()
	run()
	equal(#st.started, 2, "an empty or cancelled input runs nothing")
	function b:input()
		return nil, "input refused"
	end
	press(b, "enter")
	run()
	has(draw(b), "! Answer with raptorpack answer 5 TEXT", "a refused input: the toast")
end

function tests.chat_click_opens_a_message()
	local full = {}
	for i = 1, 30 do
		full[i] = "line " .. i
	end
	local b = held_ready(function(data)
		data.talk.chat[1].full = table.concat(full, "\n")
	end)
	local function click_line(needle)
		local _, lines = draw(b)
		for y, line in ipairs(lines) do
			if line:find(needle, 1, true) then
				click(b, 8, y)
				b.cache.click = nil
				return y
			end
		end
		error(needle .. " isn't on the screen")
	end
	st.height = 80
	click_line("you → all")
	equal(b.cache.post, 1, "opened")
	has(draw(b), "line 30", "its whole text")
	click_line("you → 2 agents")
	local text = draw(b)
	has(text, "    Who takes the token refresh?", "another one, without more text")
	equal(text:find("line 30", 1, true), nil, "closes the first")
	click_line("    Who takes the token refresh?")
	equal(b.cache.post, nil, "a click on its text closes it")
	click_line("delivered")
	equal(b.cache.post, nil, "a request's state has no text")
	run()
	equal(#st.started, 0, "no CLI call")
	st.height = 20
	draw(b)
	press(b, "end")
	click_line("codex-1 → claude-1")
	has(draw(b), "    Can I rename the token package?", "the opened text is in view")
end

--- The drawn CHAT title's row and the first cell of its Dashboard link.
local function dashboard_link(b)
	for y, row in ipairs(b.cache.drawn) do
		if row.box == "chat" then
			local x = 1
			for _, span in ipairs(row) do
				if span.id == "dashboard" then
					return x, y
				end
				x = x + real.text.width(span[1])
			end
		end
	end
	error("no Dashboard link drawn")
end

function tests.chat_dashboard_link_opens_the_dashboard()
	local b = held_ready()
	b.state.folded = { main = true, agents = true, open = true }
	draw(b)
	local x, y = dashboard_link(b)
	click(b, x, y)
	equal(b.state.folded.chat, nil, "the link doesn't fold CHAT")
	run()
	equal(argvs(), "dashboard --sidecar side --for block:2", "dashboard argv")
	equal(st.started[1].timeout, 5, "the talk limit")
	all_strings()
	click(b, x - 2, y)
	equal(b.state.folded.chat, true, "the rest of the title folds")
	equal(#st.started, 1, "and runs nothing")
	st.result = { ok = false, code = 1, stderr = "raptorpack: the daemon isn't running" }
	x, y = dashboard_link(b)
	click(b, x, y)
	run()
	has(draw(b), "! raptorpack: the daemon isn't running", "a failure toasts")
end

function tests.chat_dashboard_link_without_members()
	local b = held_ready(function(data)
		data.members = {}
	end)
	click(b, dashboard_link(b))
	run()
	equal(argvs(), "dashboard --sidecar side", "no member: no --for")
end

function tests.held_x_cancels()
	local b = held_ready()
	press(b, "x")
	run()
	equal(#st.started, 0, "x on a member does nothing")
	press(b, "down")
	press(b, "x")
	run()
	equal(argvs(), "cancel --sidecar side -- 5", "cancel argv")
	equal(st.started[1].timeout, 5, "the talk limit")
	all_strings()
	st.result = {
		ok = false,
		code = 1,
		stderr = "raptorpack: only a sidecar that RaptorPack opened can speak for you",
	}
	press(b, "x")
	run()
	has(draw(b), "! raptorpack: only a sidecar", "a failing call: the toast")
end

function tests.held_gone_from_the_snapshot_clears_the_selection()
	local b = held_ready()
	press(b, "down")
	publish(12, 102, function(env)
		env.data = real.json.decode(chat_talk).data
	end)
	poll()
	equal(b.cache.held, 5, "still there: kept")
	publish(13, 103, function(env)
		env.data = real.json.decode(chat_talk).data
		env.data.talk.held = {}
	end)
	poll()
	equal(b.cache.held, nil, "gone: cleared")
	press(b, "x")
	run()
	equal(#st.started, 0, "x then does nothing")
end

--- held_ready with a held question of codex-1, the shown agent.
local function ask_ready(change)
	return held_ready(function(data)
		data.ask = { id = "q1", text = "Which color?", count = 3 }
		if change then
			change(data)
		end
	end)
end

function tests.ask_down_walks_into_the_question_first()
	local b = ask_ready()
	press(b, "down")
	equal(b.cache.ask, "q1", "down selects the question")
	equal(b.cache.held, nil, "and not the request")
	local screen = draw(b)
	has(screen, "? help · Enter answer", "the footer")
	equal(screen:find("x cancel", 1, true), nil, "nothing to cancel")
	press(b, "down")
	equal(b.cache.ask, nil, "off the question")
	equal(b.cache.held, 5, "on to the request")
	press(b, "up")
	equal(b.cache.ask, "q1", "and back")
	press(b, "up")
	equal(b.cache.ask, nil, "up goes back to the member")
	run()
	equal(#st.started, 0, "no CLI call")
	press(b, "down")
	b.cache.focus = "open"
	press(b, "z")
	equal(b.cache.ask, nil, "folding OPEN clears the selection")
	press(b, "down")
	equal(b.cache.picked, "block:1", "down goes on to the next member")
	press(b, "z")
	press(b, "down")
	equal(b.cache.ask, nil, "the question isn't claude-1's")
end

function tests.ask_enter_and_click_open_the_float()
	local b = ask_ready()
	press(b, "down")
	press(b, "enter")
	run()
	equal(argvs(), "question ask q1 --block side", "Enter")
	equal(st.started[1].timeout, 5, "the talk limit")
	press(b, "down")
	draw(b)
	click(b, 5, (row_where(b, "ask")))
	equal(b.cache.ask, "q1", "a click selects it")
	equal(b.cache.held, nil, "and leaves the request")
	st.started = {}
	st.result = { ok = false, code = 1, stderr = "raptorpack question ask: this question is over" }
	run()
	equal(argvs(), "question ask q1 --block side", "the click opens it too")
	has(draw(b, 80), "! raptorpack question ask: this question is over", "a failure toasts")
end

function tests.ask_x_leaves_the_members_run()
	local b = ask_ready(function(data)
		data.runs = {
			{ id = "r1", agent = "codex", kind = "interactive", state = "running", open = true, block = "block:2" },
		}
	end)
	press(b, "down")
	equal(b.cache.ask, "q1", "the question")
	press(b, "x")
	press(b, "x")
	run()
	equal(#st.started, 0, "x stops nothing")
	equal(b.cache.toast, nil, "and doesn't ask to")
end

function tests.ask_that_ends_clears_the_selection()
	local b = ask_ready()
	local function show(seq, ask)
		publish(seq, 102, function(env)
			env.data = real.json.decode(chat_talk).data
			env.data.ask = ask
		end)
		poll()
	end
	press(b, "down")
	show(12, { id = "q1", text = "Which color?", count = 3 })
	equal(b.cache.ask, "q1", "still there: kept")
	show(13, { id = "q2", text = "Which size?", count = 1 })
	equal(b.cache.ask, nil, "a newer one isn't selected")
	press(b, "down")
	equal(b.cache.ask, "q2", "down selects it")
	show(14, nil)
	equal(b.cache.ask, nil, "gone: cleared")
	press(b, "enter")
	run()
	equal(argvs(), "select --sidecar side --agent block:2|focus --agent block:2", "Enter goes to the pane again")
end

--- A ready sidecar showing the fixture autopilot: claude-1 is selected, with
--- 8 seconds left on the clock of its question.
local function autopilot_ready()
	local b = ready()
	publish(11, 101, function(env)
		env.data = real.json.decode(read_fixture("autopilot")).data
	end)
	poll()
	draw(b)
	return b
end

function tests.autopilot_key_switches_the_selected_agent()
	local b = autopilot_ready()
	has(draw(b), "? help · ↑↓ select · Enter go · A auto", "the footer")
	press(b, "A")
	run()
	equal(argvs(), "question autopilot toggle --agent block:1", "the shown agent")
	equal(st.started[1].timeout, 5, "the talk limit")
	equal(b.cache.toast, nil, "nothing to say")
	press(b, "down")
	has(draw(b), "? help · Enter answer · A auto", "the question's footer")
	press(b, "down")
	run()
	equal(b.cache.picked, "block:2", "codex-1 is picked")
	equal(draw(b):find("A auto", 1, true), nil, "no key for codex")
	st.started = {}
	local reason = "only Claude can be on Autopilot, and this agent is codex"
	st.result = { ok = false, code = 1, stderr = "raptorpack question autopilot: " .. reason .. "\n" }
	press(b, "A")
	run()
	equal(argvs(), "question autopilot toggle --agent block:2", "the picked one, before its snapshot")
	equal(b.cache.toast.text, reason, "why not")
	has(draw(b), "! only Claude can be on Autopilot", "readable in a narrow sidecar")
end

function tests.autopilot_key_without_agents_or_on_a_page()
	local b = ready()
	publish(11, 101, function(env)
		env.data = { tab = "demo" }
	end)
	poll()
	press(b, "A")
	b = autopilot_ready()
	press(b, "?")
	has((draw(b, 60)), "Esc close", "the help")
	press(b, "A")
	run()
	equal(#st.started, 0, "no CLI call")
end

function tests.autopilot_counts_down_each_second()
	local b = autopilot_ready()
	local golden_clock = clock
	local function after(seconds)
		clock = tostring(golden_clock + seconds)
		local redraws = b.redraws
		st.ticker.fn()
		equal(b.redraws, redraws + 1, "a redraw after " .. seconds .. " s")
		return draw(b, 60)
	end
	local ok, err = pcall(function()
		st.height = 40
		has(draw(b, 60), "autopilot · Yes; Skip them in 8s", "at first")
		equal(st.ticker.delay, 1, "once a second")
		has(after(1), "Skip them in 7s", "a second later")
		has(after(8), "Skip them now", "at its end")
		has(after(10), "Skip them now", "until the answer went out")
		publish(12, 102, function(env)
			env.data = real.json.decode(read_fixture("autopilot")).data
			env.data.ask = nil
		end)
		poll()
		equal(draw(b, 60):find("autopilot ·", 1, true), nil, "answered")
		local redraws = b.redraws
		st.ticker.fn()
		equal(st.ticker.stopped, true, "the ticker stops")
		equal(b.redraws, redraws, "no more redraws")
	end)
	clock = golden_clock
	assert(ok, err)
	b = ask_ready()
	equal(st.ticker, nil, "a question without a clock starts no ticker")
end

local hub_runs = read_fixture("hub_runs")
local hub_order = { "codex-running01", "claude-done0001", "agy-failed0001" }

--- A ready sidecar showing hub_runs: claude-1 (block:1) is selected and
--- opened the runs in hub_order. `change` may edit the data first.
local function hub_ready(change)
	local b = ready()
	publish(11, 101, function(env)
		env.data = real.json.decode(hub_runs).data
		if change then
			change(env.data)
		end
	end)
	poll()
	draw(b)
	return b
end

local function with_claude_held(data)
	data.talk = { held = { { request = 7, name = "claude-1", from = "codex-1", why = "Push to main?" } } }
end

--- Selects the run `id` with down from the member.
local function down_to(b, id)
	for _, want in ipairs(hub_order) do
		press(b, "down")
		if want == id then
			return
		end
	end
end

function tests.hub_down_walks_runs_then_held_then_on()
	local b = hub_ready(with_claude_held)
	for i, id in ipairs(hub_order) do
		press(b, "down")
		equal(b.cache.hub_run, id, "down " .. i)
		equal(b.cache.held, nil, "no held with a run")
	end
	run()
	equal(#st.started, 0, "no CLI call while walking")
	press(b, "down")
	equal(b.cache.hub_run, nil, "past the runs")
	equal(b.cache.held, 7, "the held request")
	press(b, "up")
	equal(b.cache.hub_run, hub_order[3], "up: back to the last run")
	equal(b.cache.held, nil, "and off the request")
	for i = 2, 1, -1 do
		press(b, "up")
		equal(b.cache.hub_run, hub_order[i], "up to " .. i)
	end
	press(b, "up")
	equal(b.cache.hub_run, nil, "up from the first run: the member")
	run()
	equal(#st.started, 0, "still no CLI call")
	for _ = 1, 5 do
		press(b, "down")
	end
	equal(b.cache.hub_run, nil, "past the request")
	equal(b.cache.held, nil, "nothing selected")
	equal(b.cache.picked, "block:2", "the next member")
	run()
	equal(argvs(), "select --sidecar side --agent block:2", "select argv")
end

function tests.hub_one_member_walks_only_runs_and_held()
	local b = hub_ready(function(data)
		with_claude_held(data)
		data.members = { data.members[1] }
	end)
	for _ = 1, 8 do
		press(b, "down")
	end
	equal(b.cache.held, 7, "down stops at the request")
	for _ = 1, 8 do
		press(b, "up")
	end
	equal(b.cache.hub_run, nil, "up stops at the member")
	equal(b.cache.held, nil, "nothing selected")
	run()
	equal(#st.started, 0, "no CLI call")
end

function tests.hub_run_off_the_screen_is_reached()
	local b = hub_ready()
	local _, lines = draw(b)
	for _, line in ipairs(lines) do
		equal(line:find("agy", 1, true), nil, "the agy row is below the screen")
	end
	down_to(b, "agy-failed0001")
	equal(b.cache.hub_run, "agy-failed0001", "reached by down")
end

function tests.hub_enter_and_click_toggle_an_open_run()
	local b = hub_ready(function(data)
		for _, r in ipairs(data.runs) do
			r.open = r.open or r.id == "codex-running01"
		end
	end)
	press(b, "down")
	press(b, "enter")
	run()
	local toggle = "hub toggle --sidecar side -- codex-running01"
	equal(argvs(), toggle, "enter toggles")
	equal(st.started[1].timeout, 5, "the talk limit")
	draw(b)
	local y, row = row_where(b, "run")
	equal(row.run, "codex-running01", "the first run row")
	b.cache.hub_run = nil
	click(b, 5, y)
	equal(b.cache.hub_run, "codex-running01", "the click selects it")
	run()
	equal(argvs(), toggle .. "|" .. toggle, "the click toggles")
	all_strings()
end

function tests.hub_enter_and_click_on_an_ended_run_toast()
	-- One member: no MEMBERS box, so the done claude row is on the screen.
	local b = hub_ready(function(data)
		data.members = { data.members[1] }
	end)
	down_to(b, "claude-done0001")
	press(b, "enter")
	run()
	equal(#st.started, 0, "nothing runs")
	has(draw(b), "! The run has ended", "the toast")
	local y
	for at, row in ipairs(b.cache.drawn) do
		if row.run == "claude-done0001" then
			y = at
		end
	end
	assert(y, "the done claude row is drawn")
	click(b, 5, y)
	run()
	equal(#st.started, 0, "the click runs nothing either")
end

function tests.hub_x_stops_a_running_run()
	local b = hub_ready()
	press(b, "x")
	run()
	equal(#st.started, 0, "x on the member does nothing")
	down_to(b, "codex-running01")
	press(b, "x")
	run()
	equal(argvs(), "hub stop --sidecar side -- codex-running01", "stop argv")
	equal(st.started[1].timeout, 5, "the talk limit")
	all_strings()
	press(b, "down")
	equal(b.cache.hub_run, "claude-done0001", "the done claude row")
	press(b, "x")
	run()
	equal(#st.started, 1, "x on an ended run does nothing")
	b.cache.hub_run = "codex-running01"
	st.result = { ok = false, code = 1, stderr = "raptorpack: no daemon answered" }
	press(b, "x")
	run()
	has(draw(b), "! raptorpack: no daemon answered", "a failing call: the toast")
end

--- hub_runs with the member in pane `block` selected.
local function hub_member(block)
	return hub_ready(function(data)
		data.selected = block
		for _, r in ipairs(data.runs) do
			r.external = nil
		end
	end)
end

function tests.hub_member_keys_act_on_its_interactive_run()
	local b = hub_member("block:3")
	press(b, "enter")
	run()
	equal(argvs(), "hub toggle --sidecar side -- codex-docked001", "Enter")
	press(b, "x")
	run()
	equal(#st.started, 1, "the first x only asks")
	has(draw(b), "Press x again to stop", "what it asks")
	press(b, "x")
	run()
	equal(#st.started, 2, "the second x")
	equal(
		table.concat(st.started[2].argv or {}, " "):find("hub stop --sidecar side -- codex-docked001", 1, true) ~= nil,
		true,
		"stops"
	)
	press(b, "x")
	run()
	equal(#st.started, 2, "and the next one asks again")
end

function tests.hub_member_x_asks_for_each_run()
	local b = hub_member("block:3")
	press(b, "x")
	b.cache.picked = "block:4"
	press(b, "x")
	run()
	equal(#st.started, 0, "another run is asked about first")
	press(b, "x")
	run()
	equal(argvs(), "hub stop --sidecar side -- pi-blocked0001", "then stopped")
end

function tests.hub_partner_keeps_its_keys()
	local b = hub_member("block:5")
	press(b, "x")
	press(b, "x")
	run()
	equal(#st.started, 0, "x does nothing")
	press(b, "enter")
	run()
	equal(argvs(), "select --sidecar side --agent block:5|focus --agent block:5", "Enter goes to it")
end

function tests.hub_selection_clears()
	local b = hub_ready()
	down_to(b, "codex-running01")
	publish(12, 102, function(env)
		env.data = real.json.decode(hub_runs).data
	end)
	poll()
	equal(b.cache.hub_run, "codex-running01", "still there: kept")
	publish(13, 103, function(env)
		env.data = real.json.decode(hub_runs).data
		for i, r in ipairs(env.data.runs) do
			if r.id == "codex-running01" then
				table.remove(env.data.runs, i)
			end
		end
	end)
	poll()
	equal(b.cache.hub_run, nil, "gone: cleared")
	press(b, "x")
	run()
	equal(#st.started, 0, "x then does nothing")

	press(b, "down")
	b.cache.focus = "agents"
	press(b, "z")
	equal(b.state.folded.agents, true, "AGENTS folded")
	equal(b.cache.hub_run, nil, "folding AGENTS clears it")
	press(b, "z")
	press(b, "down")
	equal(b.cache.hub_run, hub_order[2], "unfolded: down selects again")
	draw(b)
	click(b, 5, (row_where(b, "agent")))
	equal(b.cache.hub_run, nil, "a MEMBERS click clears it")

	b = hub_ready(function(data)
		with_claude_held(data)
		data.members = { data.members[1] }
	end)
	press(b, "down")
	draw(b)
	click(b, 5, (row_where(b, "held")))
	equal(b.cache.hub_run, nil, "a held click clears it")
	equal(b.cache.held, 7, "and selects the request")
end

function tests.hub_running_external_run_runs_the_ticker()
	local data = real.json.decode(hub_runs).data
	data.turn, data.agents = nil, nil
	local now = tonumber(clock)
	fake_rex()
	equal(sidecar.running(data, now), true, "a running external run")
	for _, r in ipairs(data.runs) do
		if r.external and r.state == "running" then
			r.state = "done"
		end
	end
	equal(sidecar.running(data, now), false, "only ended runs")
	data.runs = { { id = "p", kind = "partner", state = "running" } }
	equal(sidecar.running(data, now), false, "a run without external")
end

--- A ready sidecar with its Settings page open.
--- A ready sidecar showing the routines fixture: claude-1 (block:1) is
--- selected. `change` may edit the data first.
local function routines_ready(change)
	local b = ready()
	st.height = 25
	publish(11, 101, function(env)
		env.data = real.json.decode(read_fixture("routines")).data
		if change then
			change(env.data)
		end
	end)
	poll()
	draw(b)
	return b
end

--- Presses down until routine `name` is selected.
local function down_to_routine(b, name)
	for _ = 0, 20 do
		if b.cache.routine == name then
			return
		end
		press(b, "down")
	end
	error("down never reaches " .. name)
end

function tests.routines_down_walks_them_after_the_held()
	local b = routines_ready(function(data)
		data.talk.held = { { request = 5, name = "claude-1", from = "codex-1", why = "Which one?" } }
	end)
	press(b, "down")
	equal(b.cache.held, 5, "first the held request")
	press(b, "down")
	equal(b.cache.held, nil, "the request is left")
	equal(b.cache.routine, "API docs", "then the first routine")
	press(b, "up")
	equal(b.cache.routine, nil, "up leaves the routine")
	equal(b.cache.held, 5, "back to the request")
	down_to_routine(b, "Triage")
	equal(#st.started, 0, "no CLI call")
	press(b, "down")
	equal(b.cache.routine, nil, "past the last one")
	equal(b.cache.picked, "block:2", "the next member")
end

function tests.routines_selected_one_is_in_view()
	local b = routines_ready()
	has(draw(b), "╭ ROUTINES", "the box")
	equal(draw(b):find("Triage", 1, true) ~= nil, true, "all fit")
	b = routines_ready(function(data)
		for i = 1, 13 do
			data.routines[7 + i] =
				{ name = "Z" .. i, on = true, next = "by hand", state = "failed", error = "why " .. i }
		end
	end)
	equal(draw(b):find("Z13", 1, true), nil, "the last one is below the screen")
	down_to_routine(b, "Z13")
	has(draw(b), "Z13", "scrolled to it")
	has(draw(b), "why 13", "with its rows")
	b.state.scroll = 0
	press(b, "]")
	b.cache.focus = "main"
	has(draw(b), "Fix the login", "a focused box is revealed as before")
	press(b, "up")
	has(draw(b), "Z12", "and the routine again")
end

function tests.routines_keys_act_on_the_selected_one()
	local b = routines_ready()
	for _, key in ipairs({ "space", "r", "x", "e" }) do
		press(b, key)
	end
	run()
	equal(#st.started, 0, "nothing without a selected routine")
	down_to_routine(b, "Dependencies")
	for _, key in ipairs({ "space", "x", "e", "enter" }) do
		press(b, key)
	end
	run()
	equal(
		argvs(),
		"routine ask on --block side -- Dependencies|routine ask delete --block side -- Dependencies|"
			.. "routine ask edit --block side -- Dependencies|routine open --block side -- Dependencies",
		"a new one"
	)
	equal(st.started[1].timeout, 5, "a short call")
	st.started = {}
	down_to_routine(b, "Triage")
	press(b, "space")
	press(b, "x")
	run()
	equal(argvs(), "routine off -- Triage|routine skip -- Triage", "a missed one")
	all_strings()
end

function tests.routines_run_comes_back_at_once()
	local b = routines_ready()
	down_to_routine(b, "Triage")
	press(b, "r")
	run()
	equal(argvs(), "routine run --no-wait -- Triage", "the start")
	equal(st.started[1].timeout, 5, "a short call")
	st.result = { ok = false, code = 1, stderr = "raptorpack: the last run of Triage is still going" }
	press(b, "r")
	run()
	has(draw(b), "! raptorpack: the last run of Triage", "a second one is refused with a toast")
end

function tests.routines_selection_stays_on_the_name()
	local b = routines_ready()
	down_to_routine(b, "Changelog")
	local function show(seq, change)
		publish(seq, 101, function(env)
			env.data = real.json.decode(read_fixture("routines")).data
			change(env.data)
		end)
		poll()
		draw(b)
	end
	show(12, function(data)
		table.remove(data.routines, 1)
		table.insert(data.routines, { name = "Zebra", on = false })
	end)
	equal(b.cache.routine, "Changelog", "it moved up")
	press(b, "space")
	run()
	equal(argvs(), "routine off -- Changelog", "the keys still mean it")
	show(13, function(data)
		table.remove(data.routines, 2)
	end)
	equal(b.cache.routine, nil, "it is gone")
	press(b, "r")
	run()
	equal(#st.started, 1, "and no other one takes its place")
	down_to_routine(b, "API docs")
	b.cache.focus = "routines"
	press(b, "z")
	equal(b.cache.routine, nil, "folding clears it")
	press(b, "down")
	equal(b.cache.picked, "block:2", "down skips the folded box")
end

function tests.routines_clicks()
	local b = routines_ready()
	local y = row_where(b, "routine")
	click(b, 5, y)
	run()
	equal(b.cache.routine, "API docs", "a click selects")
	equal(#st.started, 0, "and runs nothing")
	draw(b)
	click(b, 5, y)
	run()
	equal(argvs(), "routine open --block side -- API docs", "a second one opens")
	click(b, 5, y - 1)
	equal(b.state.folded.routines, true, "the title folds")
	draw(b)
	st.started = {}
	click(b, 37, y - 1)
	run()
	equal(b.state.folded.routines, true, "the link doesn't fold")
	equal(argvs(), "routine ask add --block side", "it asks")
	b.cache.routine = nil
	click(b, 5, y - 1)
	draw(b)
	click(b, 5, y)
	click(b, 5, (row_where(b, "agent")))
	equal(b.cache.routine, nil, "picking a member clears it")
end

local function moving_routines(with_bar)
	return routines_ready(function(data)
		for _ = 1, 3 do
			table.remove(data.routines, 1)
		end
		for i = 1, with_bar and 9 or 1 do
			table.insert(data.routines, { name = "Zebra " .. i, on = false })
		end
		for _, item in ipairs(data.settings) do
			item.value = with_bar and item.key == "plugins.changes" or item.value
		end
	end)
end

function tests.a_double_click_stays_on_its_routine()
	local b = moving_routines()
	local function y_of(name)
		for y, row in ipairs(b.cache.drawn) do
			if row.routine == name then
				return y
			end
		end
	end
	down_to_routine(b, "Flaky tests")
	draw(b)
	local y = y_of("Nightly review")
	click(b, 5, y)
	draw(b)
	equal(y_of("Nightly review") < y, true, "the rows under the failed one are gone")
	click(b, 5, y)
	run()
	equal(argvs(), "routine open --block side -- Nightly review", "the second click opens it")
	local there = b.cache.drawn[y].routine
	equal(there ~= nil and there ~= "Nightly review", true, "another routine is there now")
	click(b, 5, y)
	equal(b.cache.routine, there, "a later click takes that one")
end

function tests.only_a_click_near_the_first_one_is_its_second()
	for what, between in pairs({
		["one cell beside it"] = false,
		["farther away"] = function() end,
		["after a key"] = function(b)
			send_key(b, "a")
		end,
		["after the wheel"] = function(b)
			st.def.on.mouse(b, { kind = "wheel", dy = 0, x = 5, y = 5 })
		end,
		["after a tab switch"] = function(b)
			click(b, 2, 1)
		end,
	}) do
		local b = moving_routines(true)
		down_to_routine(b, "Flaky tests")
		draw(b)
		local y
		for i, row in pairs(b.cache.drawn) do
			y = row.routine == "Nightly review" and i or y
		end
		click(b, 5, y)
		draw(b)
		local there = b.cache.drawn[y].routine
		equal(there ~= nil and there ~= "Nightly review", true, "another routine is there now")
		if between then
			between(b)
			draw(b)
		end
		click(b, what == "farther away" and 12 or what == "one cell beside it" and 6 or 5, y)
		equal(b.cache.routine, between and there or "Nightly review", what)
	end
end

function tests.plus_adds_a_routine_from_everywhere()
	local b = ready()
	press(b, "+")
	run()
	equal(argvs(), "routine ask add --block side", "without a routine")
	equal(st.started[1].timeout, 5, "a short call")
	press(b, ",")
	press(b, "+")
	run()
	equal(#st.started, 2, "from the settings")
	press(b, "escape")
	with_tabs(b, 11, { changes = true })
	press(b, "tab")
	equal(b.state.tab, "changes", "the Changes tab")
	st.result = { ok = false, code = 1, stderr = "raptorpack: no Rex app is open to ask in" }
	press(b, "+")
	run()
	equal(#st.started, 3, "from the Changes tab")
	has(draw(b), "! raptorpack: no Rex app is open", "why it can't ask")
end

local function settings_open(change)
	local b = ready()
	if change then
		publish(11, 101, change)
		poll()
	end
	send_key(b, ",")
	draw(b)
	return b
end

function tests.page_space_and_item_click_set_a_setting()
	local b = settings_open()
	press(b, "space")
	equal(#st.started, 0, "set runs in a task")
	run()
	equal(argvs(), "settings set sidecar.auto_show false", "space sets the selected item")
	has(draw(b), "Auto-show sidecar", "the page stays open")
	b = settings_open(function(env)
		local list = env.data.settings
		table.insert(list, 1, table.remove(list, 2))
	end)
	local y, row = row_where(b, "item")
	equal(row.item, 1, "the first item row")
	local text = select(2, draw(b))
	has(text[y], "Width", "the Width row")
	has(text[y + 1], "applies to new sidecars", "its note under it")
	click(b, 5, y + 2)
	run()
	equal(argvs(), "settings set sidecar.auto_show false", "a click on the row below the note")
	equal(b.cache.page.row, 2, "the clicked item is selected")
	click(b, 5, y + 1)
	run()
	equal(#st.started, 1, "a click on the note does nothing")
end

function tests.page_right_on_a_choice_sets_the_next()
	local b = settings_open()
	for _ = 1, 7 do
		press(b, "down")
	end
	equal(b.cache.page.row, 8, "on dashboard.open")
	press(b, "right")
	run()
	equal(argvs(), "settings set dashboard.open tab", "right on dashboard.open")
end

function tests.page_keys_step_the_width()
	local b = settings_open(function(env)
		env.data.settings[2].value = 10
	end)
	for _ = 1, 13 do
		press(b, "down")
	end
	equal(b.cache.page.row, 13, "down stops at the last item")
	for _ = 1, 11 do
		press(b, "up")
	end
	equal(b.cache.page.row, 2, "up to Width")
	press(b, "left")
	run()
	equal(#st.started, 0, "Left at 10% sends nothing")
	press(b, "right")
	press(b, "enter")
	run()
	equal(argvs(), "settings set sidecar.width 15|settings set sidecar.width 15", "right and enter step up")
	press(b, "up")
	press(b, "up")
	equal(b.cache.page.row, 1, "up stops at the first item")
	press(b, "escape")
	equal(b.cache.page, nil, "escape closes the page")
end

function tests.page_failing_set_shows_the_toast()
	local b = settings_open()
	st.result = { ok = false, code = 2, stderr = "raptorpack: unknown setting" }
	press(b, "space")
	run()
	has(draw(b), "! raptorpack: unknown setting", "toast on the page")
	run(sidecar.TOAST + 1)
	equal(draw(b):find("unknown setting", 1, true), nil, "toast gone after 4 s")
end

function tests.close_drops_queued_calls()
	local b = ready()
	publish(11, 101, function(env)
		env.data = two_agents.data
	end)
	poll()
	draw(b)
	local y = row_where(b, "agent")
	st.result = function()
		st.def.close(b)
		return { ok = true, code = 0, stderr = "" }
	end
	click(b, 5, y)
	click(b, 5, y)
	run()
	equal(argvs(), "select --sidecar side --agent block:1|focus --agent block:1", "only the running call ends")
end

function tests.close_stops_polling()
	local b = ready()
	st.def.close(b)
	equal(st.poller.stopped, true, "poller stopped")
	equal(st.locator.stopped, true, "locator stopped")
end

function tests.help_opens_scrolls_and_closes()
	local b = ready()
	local _, lines = draw(b)
	has(lines[20], "? help · ↑↓ select · Enter go", "the footer is the last row")
	press(b, "?")
	_, lines = draw(b)
	has(table.concat(lines, "\n"), "╭ MOVE", "the first section")
	has(lines[20], "Esc close · ↑↓ scroll", "its footer")
	equal(table.concat(lines, "\n"):find("The next tab", 1, true), nil, "one tab: no keys for tabs")
	press(b, "end")
	has(draw(b), "Wheel", "the end of the last section")
	equal(b.state.scroll, 0, "the Session tab's scroll stays")
	press(b, "up")
	local scroll = b.cache.page.scroll
	st.def.on.mouse(b, { kind = "wheel", dy = -1, x = 1, y = 5 })
	equal(b.cache.page.scroll, scroll - 3, "the wheel scrolls it")
	draw(b)
	click(b, 5, 5)
	press(b, "x")
	run()
	equal(#st.started, 0, "nothing runs under the help")
	press(b, "?")
	equal(b.cache.page, nil, "? closes it")
	draw(b)
	click(b, 2, 20)
	equal(b.cache.page.kind, "help", "a click on the footer opens it")
	press(b, ",")
	has(draw(b), "SETTINGS", ", goes on to the settings")
	press(b, "?")
	draw(b)
	click(b, 2, 20)
	equal(b.cache.page, nil, "a click on its footer closes it")
	press(b, "?")
	press(b, "escape")
	equal(b.cache.page, nil, "so does escape")
end

function tests.help_fits_any_width_and_names_tab_keys()
	local b = ready()
	st.height = 100
	press(b, "?")
	for _, cols in ipairs({ 60, 40, 24, 12 }) do
		local _, lines = draw(b, cols)
		for _, line in ipairs(lines) do
			equal(real.text.width(line) <= cols, true, "a row of " .. cols .. " cells: " .. line)
		end
	end
	publish(12, 102, function(env)
		env.data.settings = real.json.decode(changes_repo).data.settings
		for _, s in ipairs(env.data.settings) do
			s.value = s.key == "plugins.changes" or s.value
		end
	end)
	poll()
	has(draw(b), "The next tab", "several tabs: their keys")
	press(b, "escape")
	press(b, "tab")
	press(b, "?")
	equal(b.cache.page, nil, "no help on another tab")
end

function tests.footer_names_the_selected_rows_keys()
	local b = routines_ready()
	down_to_routine(b, "Triage")
	local _, lines = draw(b, 60)
	has(lines[25], "? help · Enter open · e edit · x skip · r run", "a missed routine")
	b = held_ready()
	press(b, "down")
	has(draw(b), "? help · Enter answer · x cancel", "a held request")
	b = hub_ready()
	press(b, "down")
	has(draw(b), "? help · x stop", "a run without a float")
	b = hub_member("block:3")
	has(draw(b, 80), "↑↓ select · Enter show or hide · x stop", "a member that is a run")
end

function tests.log_fits_the_screen()
	local b = ready()
	local function show(height, seq, n)
		st.height = height
		publish(seq, 101, function(env)
			env.data.turn = { at = 1798018100, ms = 1000 }
			env.data.log = {}
			for i = 1, n do
				env.data.log[i] = { id = i, who = "main", kind = "cmd", text = "step " .. i, at = 1798018000 }
			end
		end)
		poll()
		return select(2, draw(b))
	end
	local lines = show(40, 11, 90)
	has(lines[38], "step 90", "the newest one ends the page")
	has(lines[39], "╰", "over the footer")
	equal(b.cache.bottom, 0, "nothing to scroll")
	lines = show(40, 12, 2)
	has(table.concat(lines, "\n"), "step 1", "a short log shows whole")
	show(10, 13, 90)
	press(b, "end")
	local text = draw(b)
	has(text, "step 88", "a full screen keeps three lines")
	equal(text:find("step 87", 1, true), nil, "and no more")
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
