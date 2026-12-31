-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local real = rex
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local BIN = "/stub/raptorpack"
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
	"pond_sprites",
	"pond_scene",
	"pond_draw",
	"pond",
	"routine_steps",
	"prompt_steps",
	"routine_form",
	"question_form",
	"resume",
	"version",
}

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local getenv = os.getenv
local home = getenv("RAPTORPACK_HOME")
-- The server's own plugin has loaded before this runs.
assert(io.open(home .. "/state/plugin.loaded", "r"), "the real plugin saved no plugin.loaded"):close()
os.getenv = function(name)
	if name == "RAPTORPACK_BIN" then
		return BIN
	elseif name == "RAPTORPACK_HOME" then
		return home
	end
	return getenv(name)
end

-- Loads init.lua with a fake rex and runs the tasks it queued for now.
-- exec.start raises `fail` when set.
local function load(fail)
	local st = { types = {}, logs = {}, started = {}, tasks = {}, later = {} }
	rex = setmetatable({
		log = function(msg)
			st.logs[#st.logs + 1] = msg
		end,
		block_type = function(def)
			st.types[#st.types + 1] = def.name
		end,
		after = function(delay, fn)
			if delay > 0 then
				st.later[#st.later + 1] = delay
			else
				st.tasks[#st.tasks + 1] = fn
			end
		end,
		call = function(method)
			error("a Rex call at load: " .. method)
		end,
		block = {
			call = function(_, method)
				error("a block call at load: " .. method)
			end,
		},
		exec = {
			start = function(argv, opts)
				st.started[#st.started + 1] = { argv = argv, opts = opts }
				if fail then
					error(fail)
				end
				return {
					wait = function()
						return { ok = true, code = 0, stderr = "" }
					end,
				}
			end,
		},
	}, { __index = real })
	for _, name in ipairs(modules) do
		package.loaded["extensions.raptorpack." .. name] = nil
		package.preload["extensions.raptorpack." .. name] = function()
			return dofile(dir .. name .. ".lua")
		end
	end
	dofile(dir .. "init.lua")
	equal(#st.started, 0, "ensure waits for a task")
	for _, fn in ipairs(st.tasks) do
		fn()
	end
	return st
end

local tests = {}

function tests.registers_and_ensures_once()
	local st = load()
	equal(
		table.concat(st.types, " "),
		"dev.raptorpack.sidecar dev.raptorpack.dashboard dev.raptorpack.pond dev.raptorpack.routine dev.raptorpack.question",
		"block types"
	)
	equal(#st.started, 1, "exec.start calls")
	equal(table.concat(st.started[1].argv, " "), BIN .. " daemon --ensure", "argv")
	equal(st.started[1].opts.detach, nil, "detach")
	equal(table.concat(st.later, " "), "2", "the resume task's delay")
	equal(#st.logs, 1, "logs")
	equal(st.logs[1], "raptorpack: loaded", "loaded logged")
end

function tests.failed_start_still_loads()
	local st = load("no such file")
	equal(#st.started, 1, "exec.start calls")
	equal(#st.logs, 2, "logs")
	equal(st.logs[1], "raptorpack: loaded", "loaded logged")
	equal(st.logs[2]:find("could not start the daemon: ", 1, true) ~= nil, true, "error logged: " .. st.logs[2])
end

function tests.saves_its_version()
	local path = home .. "/state/plugin.loaded"
	os.remove(path)
	load()
	local f = assert(io.open(path, "r"))
	equal(f:read("*a"), dofile(dir .. "version.lua"), "plugin.loaded")
	f:close()
	equal(io.open(path .. ".tmp", "r"), nil, "the temp file")
end

function tests.unwritable_state_still_loads()
	local own = home
	home = "/nonexistent"
	local ok, st = pcall(load)
	home = own
	assert(ok, st)
	equal(#st.started, 1, "exec.start calls")
	equal(#st.logs, 2, "logs")
	equal(st.logs[1]:find("could not save plugin.loaded: ", 1, true) ~= nil, true, "error logged: " .. st.logs[1])
	equal(st.logs[2], "raptorpack: loaded", "loaded logged")
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
local ok, err = pcall(function()
	for _, name in ipairs(names) do
		tests[name]()
	end
end)
rex, os.getenv = real, getenv
for _, name in ipairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = nil
	package.preload["extensions.raptorpack." .. name] = nil
end
assert(ok, err)
print("test_init: " .. #names .. " passed")
