-- Run: sh tools/test-server.sh (a throwaway Rex Server).
-- Commands for real agents only reach the fake's list of writes.
local real = rex
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")

-- The state folder is a new one, never the real state.
local home = assert(real.exec({ "/usr/bin/mktemp", "-d" }), "mktemp")
assert(home.ok, "mktemp: " .. tostring(home.stderr))
home = home.stdout:gsub("%s+$", "")
local state = home .. "/state/"

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local function read(path)
	local f = io.open(path, "r")
	if not f then
		return nil
	end
	local s = f:read("*a")
	f:close()
	return s
end

local function write(path, text)
	local f = assert(io.open(path, "w"))
	f:write(text)
	f:close()
end

local fixture = assert(read(dir .. "../../testdata/resume/record.json"), "record.json")
local CLAUDE = "claude --resume 0b7c1f52-claude"
local NVIM = "nvim +12 internal/auth/login.go"
local CLEAR = "i\27ddi\5\21"

local getenv, time = os.getenv, os.time
local STARTED = 1798018200 -- 2026-12-23T09:30:00Z
os.getenv = function(name)
	if name == "RAPTORPACK_HOME" then
		return home
	end
	return getenv(name)
end

--- Saves the fixture as `name`, changed by `change`.
local function save(name, change)
	local rec = real.json.decode(fixture)
	if change then
		change(rec)
	end
	write(state .. name, real.json.encode(rec))
end

--- A login shell in folder `cwd`, as Rex starts one.
local function shell(cwd)
	return {
		foreground = { argv0 = "-zsh", name = "zsh", cwd = cwd },
		ancestors = { { name = "login" } },
		child = { name = "login" },
	}
end

local function running(name)
	return {
		foreground = { argv0 = name, name = name, cwd = "/src/app" },
		ancestors = { { argv0 = "-zsh", name = "zsh" }, { name = "login" } },
	}
end

--- A Rex restarted as `instance-new` with every pane of the fixture at a shell
--- in its folder, and no files. st.panes gives a block's `process` answer, or a
--- function of the clock that does, or gives nil and an error. st.status_error
--- fails `server.status`, st.started is Rex's start in it, and `session.list` fails before the clock st.list_from.
local st
local function reset()
	for _, name in ipairs({ "resume.json", "resume.prev.json", "resume.done" }) do
		os.remove(state .. name)
	end
	st = {
		now = 0,
		started = "2026-12-23T09:30:00.262898Z",
		tasks = {},
		logs = {},
		calls = {}, -- "<clock> <method> <id>"
		first = {}, -- the clock of each block's first `process`
		looks = {}, -- the number of them
		writes = {},
		wrote = {}, -- the clock of each block's write
		sessions = { ["session:1"] = { "block:1", "block:2" }, ["session:2"] = { "block:3" } },
		panes = { ["block:1"] = shell("/src/app"), ["block:2"] = shell("/src/app"), ["block:3"] = shell("/src/notes") },
	}
end

local function call(method, args)
	st.calls[#st.calls + 1] = ("%g %s %s"):format(st.now, method, args and args.session_id or "")
	if method == "server.status" then
		if st.status_error then
			return nil, st.status_error
		end
		return { instance_id = "instance-new", started_at = st.started }
	elseif method == "session.list" then
		if st.now < (st.list_from or 0) then
			return nil, "not ready"
		end
		local list = {}
		for id in pairs(st.sessions) do
			list[#list + 1] = { session_id = id }
		end
		if st.growing then
			list[#list + 1] = { session_id = "session:at-" .. st.now }
		end
		return { sessions = list }
	elseif method == "session.attach" then
		local ids = st.sessions[args.session_id]
		if not ids then
			return nil, "no such session"
		end
		equal(st.attached, nil, "a session still attached")
		st.attached = args.session_id
		local blocks = {}
		for _, id in ipairs(ids) do
			blocks[#blocks + 1] = { block_id = id }
		end
		return { view = { windows = { { layers = { { blocks = blocks } } } } } }
	elseif method == "session.detach" then
		equal(args.session_id, st.attached, "detached session")
		st.attached = nil
		return {}
	end
	error("unexpected call " .. method)
end

local function block_call(kind, method, args)
	equal(kind, "com.superlogical.terminal", "block kind")
	if args.session_id ~= st.attached then
		return nil, "stream is not attached to session"
	end
	local id = args.block_id
	if method == "process" then
		st.first[id] = st.first[id] or st.now
		st.looks[id] = (st.looks[id] or 0) + 1
		local pane, err = st.panes[id], nil
		if type(pane) == "function" then
			pane, err = pane(st.now)
		end
		if err then
			return nil, err
		end
		return pane or {}
	elseif method == "write" then
		if st.write_error then
			return nil, st.write_error
		end
		st.done_at_write = read(state .. "resume.done")
		st.writes[id] = (st.writes[id] or "") .. args.data
		st.wrote[id] = st.now
		return { bytes_written = #args.data }
	end
	error("unexpected block call " .. method)
end

local function refuse(what)
	return function()
		error(what .. " holds up the plugin's blocks")
	end
end

--- Loads resume.lua and runs its tasks in the order of their time.
local function run()
	-- Rex refuses its API inside pcall; a fake can't, so it's checked here.
	local guarded = false
	local plain = pcall
	local function api(fn)
		return function(...)
			assert(not guarded, "a Rex call inside pcall")
			return fn(...)
		end
	end
	pcall = function(...)
		guarded = true
		local ok, value = plain(...)
		guarded = false
		return ok, value
	end
	rex = setmetatable({
		log = function(text)
			st.logs[#st.logs + 1] = text
		end,
		after = function(delay, fn)
			st.tasks[#st.tasks + 1] = { at = st.now + delay, fn = fn }
		end,
		sleep = refuse("rex.sleep"),
		exec = setmetatable({ start = refuse("a process") }, { __call = refuse("a process") }),
		call = api(call),
		block = { call = api(block_call) },
	}, { __index = real })
	os.time = function()
		return STARTED + math.floor(st.now)
	end
	package.loaded["extensions.raptorpack.snap"] = dofile(dir .. "snap.lua")
	local ok, err = plain(function()
		dofile(dir .. "resume.lua")
		equal(#st.calls, 0, "Rex calls at load")
		while #st.tasks > 0 do
			local next = 1
			for i, task in ipairs(st.tasks) do
				if task.at < st.tasks[next].at then
					next = i
				end
			end
			local task = table.remove(st.tasks, next)
			st.now = task.at
			assert(st.now < 420, "the tasks don't end")
			task.fn()
		end
	end)
	pcall, rex, os.time = plain, real, time
	assert(ok, err)
	equal(st.attached, nil, "a session left attached")
	for _, text in ipairs(st.logs) do
		for _, secret in ipairs({ "--resume", "0b7c1f52", "login.go", "/src" }) do
			equal(text:find(secret, 1, true), nil, "an argument in the log: " .. text)
		end
	end
end

local function called(what)
	for _, line in ipairs(st.calls) do
		if line:find(what, 1, true) then
			return tonumber(line:match("^%S+"))
		end
	end
end

local function logged(block, what)
	for _, text in ipairs(st.logs) do
		if
			text:find("raptorpack: resume ", 1, true) == 1
			and text:find(block, 1, true)
			and text:find(what, 1, true)
		then
			return
		end
	end
	error("no '" .. what .. "' for " .. block .. " in the log:\n" .. table.concat(st.logs, "\n"), 2)
end

local function wrote_nothing()
	equal(next(st.writes), nil, "writes")
end

local tests = {}

function tests.types_one_session_at_a_time()
	save("resume.json", function(rec)
		rec.panes[3].kind, rec.panes[3].command = "program", "htop"
	end)
	run()
	equal(st.writes["block:1"], CLEAR .. CLAUDE .. "\r", "claude")
	equal(st.writes["block:2"], CLEAR .. NVIM .. "\r", "nvim")
	equal(st.writes["block:3"], CLEAR .. "htop\r", "htop")
	equal(called("session.attach session:1"), 5, "attached after 2 s and 3 s of the same list")
	equal(st.first["block:2"], 5, "nvim's first look")
	equal(st.wrote["block:2"], 5.5, "nvim typed at the second look")
	equal(st.wrote["block:1"], 10.5, "claude typed 5 s later")
	equal(called("session.attach session:2"), st.wrote["block:1"], "the second session waits for the first")
	equal(#st.logs, 3, "logs")
	logged("block:1", "typed claude")
	logged("block:2", "typed nvim")
	logged("block:3", "typed htop")
end

function tests.marks_done_before_typing()
	save("resume.json")
	run()
	equal(st.done_at_write, "instance-new", "resume.done at the write")
	st.writes, st.calls, st.now, st.logs = {}, {}, 0, {}
	run()
	wrote_nothing()
	equal(called("session.attach"), nil, "attached again")
	equal(#st.logs, 0, "logs")
end

function tests.done_for_another_instance_types()
	save("resume.json")
	write(state .. "resume.done", "instance-old")
	run()
	equal(st.writes["block:2"], CLEAR .. NVIM .. "\r", "nvim")
end

function tests.changes_to_the_folder()
	save("resume.json", function(rec)
		rec.panes[2].cwd = "/src/it's"
	end)
	st.panes["block:1"] = shell("/Users/me")
	st.panes["block:3"] = shell("/Users/me")
	run()
	equal(st.writes["block:1"], CLEAR .. "cd '/src/app' && " .. CLAUDE .. "\r", "claude")
	equal(st.writes["block:2"], CLEAR .. "cd '/src/it'\\''s' && " .. NVIM .. "\r", "a quote in the folder")
	equal(st.writes["block:3"], CLEAR .. "cd '/src/notes'\r", "a shell")
	logged("block:3", "typed cd")
end

function tests.shell_in_its_folder_gets_nothing()
	save("resume.json")
	run()
	equal(st.writes["block:3"], nil, "a shell")
end

function tests.control_characters_are_never_typed()
	save("resume.json", function(rec)
		rec.panes[2].cwd = "/tmp/a\3b"
	end)
	run()
	equal(st.writes["block:2"], nil, "nvim")
	logged("block:2", "skipped")
	equal(st.writes["block:1"], CLEAR .. CLAUDE .. "\r", "claude")
end

function tests.program_started_before_the_write()
	save("resume.json")
	st.panes["block:1"] = function(now)
		return now > 10 and running("claude") or shell("/src/app")
	end
	run()
	equal(st.writes["block:1"], nil, "claude")
	logged("block:1", "skipped")
end

function tests.claude_that_rex_restarted_holds_up_nothing()
	save("resume.json")
	st.panes["block:1"] = function(now)
		return now >= 6 and running("/Users/me/.local/bin/claude") or shell("/src/app")
	end
	run()
	equal(st.writes["block:1"], nil, "claude")
	logged("block:1", "Claude runs in it already")
	equal(called("session.attach session:2"), 6, "the second session")
end

function tests.failed_look_is_tried_again()
	save("resume.json")
	st.panes["block:2"] = function(now)
		if now == 5.5 then
			return nil, "timed out"
		end
		return shell("/src/app")
	end
	st.panes["block:3"] = function()
		return nil, "timed out"
	end
	run()
	equal(st.wrote["block:2"], 6, "typed after a look that failed")
	equal(st.looks["block:3"], 21, "looks in 10 s")
	logged("block:3", "timed out")
end

function tests.falls_back_to_the_previous_record()
	save("resume.json", function(rec)
		rec.instance = "instance-new"
		rec.panes[2].command = "less wrong"
	end)
	save("resume.prev.json")
	run()
	equal(st.writes["block:2"], CLEAR .. NVIM .. "\r", "nvim")
end

function tests.previous_record_alone()
	save("resume.prev.json")
	run()
	equal(st.writes["block:2"], CLEAR .. NVIM .. "\r", "nvim")
end

function tests.records_of_this_instance()
	local function current(rec)
		rec.instance = "instance-new"
	end
	save("resume.json", current)
	save("resume.prev.json", current)
	run()
	wrote_nothing()
	equal(called("session.attach"), nil, "attached")
end

function tests.running_program_is_left_alone()
	save("resume.json")
	st.panes["block:2"] = running("nvim")
	-- A script, and a shell inside the pane's own, aren't idle shells.
	st.panes["block:1"] = { foreground = { argv0 = "sh", name = "sh", script = "/src/build.sh", cwd = "/src/app" } }
	st.panes["block:3"] = running("bash")
	run()
	wrote_nothing()
	for _, block in ipairs({ "block:1", "block:2", "block:3" }) do
		logged(block, "skipped")
	end
end

function tests.waits_for_a_starting_shell()
	save("resume.json")
	st.panes["block:2"] = function(now)
		return now >= 8 and shell("/src/app") or nil
	end
	run()
	equal(st.wrote["block:2"], 8.5, "typed once the shell is up")
	equal(st.looks["block:2"], 8, "a look every 0.5 s")
end

function tests.gives_up_on_a_shell_that_never_starts()
	save("resume.json")
	st.panes["block:2"] = nil
	run()
	equal(st.looks["block:2"], 21, "looks in 10 s")
	equal(st.writes["block:2"], nil, "nvim")
	logged("block:2", "skipped")
	equal(st.writes["block:1"], CLEAR .. CLAUDE .. "\r", "claude")
end

function tests.skips_what_is_not_back()
	save("resume.json")
	st.sessions = { ["session:1"] = { "block:1" } }
	run()
	equal(st.looks["block:2"], nil, "looks at a missing block")
	equal(st.writes["block:1"], CLEAR .. CLAUDE .. "\r", "claude")
	logged("block:2", "skipped")
	logged("block:3", "skipped")
end

function tests.changing_session_list()
	save("resume.json")
	st.growing = true
	run()
	equal(called("session.attach session:1"), 22, "attached after 2 s and 20 s")
	equal(st.writes["block:2"], CLEAR .. NVIM .. "\r", "nvim")
end

function tests.failed_write_is_logged()
	save("resume.json")
	st.write_error = "conflict"
	run()
	logged("block:1", "conflict")
	logged("block:2", "conflict")
end

function tests.unsaved_marker_types_nothing()
	save("resume.json")
	real.exec({ "/bin/mkdir", state .. "resume.done" })
	run()
	wrote_nothing()
	equal(called("session.attach"), nil, "attached")
	logged("resume.done", "not saved")
end

function tests.no_answer_about_the_instance()
	save("resume.json")
	st.status_error = "not ready"
	run()
	wrote_nothing()
	equal(#st.calls, 1, "calls")
	logged("not ready", "no Rex instance")
end

-- A plugin that starts hours after Rex, or without a start it can trust.
function tests.too_late_types_nothing()
	for what, started in pairs({
		["5 minutes ago"] = "2026-12-23T09:25:02.9Z",
		["in the future"] = "2026-12-23T09:30:03Z",
		["not in UTC"] = "2026-12-23T09:30:00+02:00",
		["not known"] = false,
	}) do
		reset()
		save("resume.prev.json")
		st.started = started or nil
		run()
		wrote_nothing()
		equal(called("session.list"), nil, "a session list with a start " .. what)
		logged("Rex's start", "typed nothing")
	end
end

function tests.stops_typing_at_the_limit()
	save("resume.json")
	st.started = "2026-12-23T09:25:09Z" -- 5 minutes ago at the clock 9
	run()
	equal(st.writes["block:2"], CLEAR .. NVIM .. "\r", "nvim at 5.5")
	equal(st.writes["block:1"], nil, "claude at 10.5")
	logged("block:1", "too long after")
end

function tests.failing_session_list()
	save("resume.json")
	st.list_from = 4
	run()
	equal(called("session.attach session:1"), 7, "attached after 3 s of the same list")
	reset()
	save("resume.json")
	st.list_from = 100
	run()
	equal(called("session.attach session:1"), 22, "attached after 2 s and 20 s")
	equal(st.writes["block:2"], CLEAR .. NVIM .. "\r", "nvim")
end

function tests.missing_or_broken_record()
	for _, text in ipairs({ "", "{", "[]", '{"version":2,"instance":"instance-old","panes":[]}' }) do
		reset()
		if text ~= "" then
			write(state .. "resume.json", text)
			save("resume.prev.json")
		end
		run()
		wrote_nothing()
		equal(#st.logs, 1, "logs for " .. text)
		equal(read(state .. "resume.done"), nil, "resume.done")
	end
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
real.exec({ "/bin/mkdir", "-p", state })
local ok, err = pcall(function()
	for _, name in ipairs(names) do
		reset()
		tests[name]()
	end
end)
rex, os.getenv = real, getenv
package.loaded["extensions.raptorpack.snap"] = nil
real.exec({ "/bin/rm", "-rf", home })
assert(ok, err)
print("test_resume: " .. #names .. " passed")
