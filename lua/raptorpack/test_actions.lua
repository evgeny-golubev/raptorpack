-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local real, real_getenv = rex, os.getenv
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
package.loaded["extensions.raptorpack.snap"] = dofile(dir .. "snap.lua")
local cli = dofile(dir .. "cli.lua")
package.loaded["extensions.raptorpack.cli"] = cli
package.loaded["extensions.raptorpack.format"] = dofile(dir .. "format.lua")
package.loaded["extensions.raptorpack.session"] = dofile(dir .. "session.lua")
-- test_hub_actions.lua has the Hub's and test_routine_actions.lua the routines';
-- tests.config loads them all together.
package.loaded["extensions.raptorpack.hub_actions"] = true
package.loaded["extensions.raptorpack.routine_actions"] = true

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local BIN = '/opt/my "own" $(tools)/raptorpack'

-- What the fake rex got, and what it answers with.
local actions, keys, runs, layers, logged, plugins
local result, start_error, view, layer_error, pick, picked

--- A rex with only the fields that the actions use: any other use is an error.
local function fake()
	actions, keys, runs, layers, logged, plugins = {}, {}, {}, {}, {}, {}
	result, start_error, view, layer_error, pick, picked = nil, nil, nil, nil, nil, nil
	rex = {
		exec = {
			start = function(argv, opts)
				if start_error then
					return nil, start_error
				end
				local ran = { argv = argv, opts = opts }
				runs[#runs + 1] = ran
				return {
					wait = function(_, timeout)
						ran.timeout = timeout
						return result
					end,
					kill = function()
						ran.killed = true
					end,
				}
			end,
		},
		ui = {
			pick = function(args)
				picked = args
				return pick()
			end,
		},
		log = function(text)
			logged[#logged + 1] = text
		end,
		plugin = function(plugin)
			equal(#actions, 0, "the plugin comes before the actions")
			plugins[#plugins + 1] = plugin
		end,
		bind = function(key, name)
			keys[#keys + 1] = key .. " " .. name
		end,
		action = function(action)
			equal(actions[action.name], nil, action.name .. " is defined once")
			actions[action.name] = action
			actions[#actions + 1] = action
		end,
		session = {
			view = function(args)
				equal(args.session_id, "s1", "the action's session")
				if not view then
					return nil, "no session"
				end
				return { view = view }
			end,
			new_layer = function(args)
				layers[#layers + 1] = args
				if layer_error then
					return nil, layer_error
				end
				return { layer_id = "l9" }
			end,
		},
	}
end

local function define()
	fake()
	dofile(dir .. "actions.lua")
	return actions
end

local function prints(stdout)
	result = { ok = true, code = 0, stdout = stdout, stderr = "" }
end

local function fails(stderr)
	result = { ok = false, code = 1, stdout = "", stderr = stderr }
end

--- Checks the last call: its arguments, one by one, and how it ran.
local function ran(expected, what)
	local last = runs[#runs]
	equal(last.argv[1], BIN, what .. ": the binary's path as it is")
	equal(table.concat(last.argv, "|", 2), expected, what)
	equal(last.timeout, cli.ACTION_TIMEOUT, what .. ": the time limit")
	equal(last.opts.detach, nil, what .. ": it isn't detached")
end

--- The error of an action, which must fail.
local function failure_of(action, ctx, args)
	local done, failure = pcall(action.run, ctx, args)
	equal(done, false, action.name .. " fails")
	return failure
end

local tests = {}

function tests.definitions()
	define()
	local shown = {}
	for _, action in ipairs(actions) do
		shown[#shown + 1] = action.name .. ": " .. action.title .. ", " .. action.category
	end
	table.sort(shown)
	equal(
		table.concat(shown, "\n"),
		table.concat({
			"raptorpack_dashboard: RaptorPack: Agent Dashboard, RaptorPack",
			"raptorpack_dashboard_tab: RaptorPack: Agent Dashboard in a Tab, RaptorPack",
			"raptorpack_doctor: RaptorPack: Doctor, RaptorPack",
			"raptorpack_pond_toggle: RaptorPack: Toggle Pond, RaptorPack",
			"raptorpack_sidecar_auto_show: RaptorPack: Sidecar Auto-Show, RaptorPack",
			"raptorpack_sidecar_toggle: RaptorPack: Toggle Sidecar, RaptorPack",
			"rex_sidecar_auto_show: Sidecar Pane Auto-Show, Claude Code",
			"rex_sidecar_dashboard: Agent Dashboard, Claude Code",
			"rex_sidecar_toggle: Toggle Sidecar Pane, Claude Code",
		}, "\n"),
		"the palette"
	)
	equal(actions.raptorpack_sidecar_auto_show.args.on, "boolean?", "auto-show's argument")
	equal(actions.rex_sidecar_auto_show.args.on, "boolean?", "auto-show's argument in 1.x")
	equal(actions.rex_sidecar_dashboard.args.workspace, "string?", "the Dashboard's argument in 1.x")
	equal(table.concat(keys, ", "), "cmd+ctrl+alt+shift+d rex_sidecar_dashboard", "the key of 1.x")
	equal(#runs, 0, "nothing runs while the config loads")
end

function tests.doctor()
	local doctor = define().raptorpack_doctor
	view = {
		active_window_id = "w2",
		windows = {
			{
				window_id = "w1",
				layers = { { blocks = { { block_id = "b1" } } }, { blocks = { { block_id = "b2" } } } },
			},
			{ window_id = "w2", layers = { { blocks = { { block_id = "b3" } } } } },
		},
	}
	doctor.run({ session_id = "s1", block_id = "b2" })
	equal(#layers, 1, "one float")
	equal(layers[1].session_id, "s1", "the float's session")
	equal(layers[1].window_id, "w1", "the focused pane's tab")
	equal(layers[1].focus, true, "the float takes the keys")
	local command = layers[1].layout.block.options.command
	equal(table.concat(command, "|"), BIN .. "|doctor|--wait", "the float's command")
	doctor.run({ session_id = "s1" })
	equal(layers[2].window_id, "w2", "the active tab without a pane")
	equal(#runs, 0, "the action runs nothing itself")

	layer_error = "refused"
	equal(failure_of(doctor, { session_id = "s1" }), "raptorpack: refused", "a float that can't open")
	view = { windows = {} }
	equal(failure_of(doctor, { session_id = "s1" }), "raptorpack: no tab to open in", "no tab")
	view = nil
	equal(failure_of(doctor, { session_id = "s1" }), "raptorpack: no session", "no view")
end

--- What both toggles do for `command`.
local function toggles(action, command)
	local from = { session_id = "s1", block_id = "b2", origin = "api" }
	for _, word in ipairs({ "shown", "hidden" }) do
		prints(word .. "\n")
		equal(action.run(from), word, action.name .. "'s result")
	end
	ran(command .. "|toggle|--session|s1|--block|b2", action.name)
	action.run({ session_id = "s1" })
	ran(command .. "|toggle|--session|s1", action.name .. " without a pane")

	fails("raptorpack " .. command .. ": no agent\nmore\n")
	equal(failure_of(action, from), "raptorpack " .. command .. ": no agent", "the binary's reason")
	fails("")
	equal(failure_of(action, from), "exit 1", "no reason")
	result = { timed_out = true }
	equal(failure_of(action, from), "raptorpack " .. command .. ": no answer in 25 s", "a timeout")
	equal(runs[#runs].killed, true, "killed after a timeout")
	start_error = "no such file"
	equal(failure_of(action, from), "no such file", "a missing binary")
	start_error = nil
end

function tests.toggles()
	define()
	toggles(actions.raptorpack_sidecar_toggle, "sidecar")
	toggles(actions.rex_sidecar_toggle, "sidecar")
	toggles(actions.raptorpack_pond_toggle, "pond")
end

function tests.auto_show()
	define()
	for _, name in ipairs({ "raptorpack_sidecar_auto_show", "rex_sidecar_auto_show" }) do
		local action = actions[name]
		local from = { session_id = "s1", block_id = "b2", origin = "api" }
		prints("off\n")
		equal(action.run(from, { on = false }).auto_show, false, "off")
		ran("sidecar|auto-show|off", "the command for off")
		equal(action.run(from, { on = true }).auto_show, false, "what the binary printed, not what was asked")
		prints("on\n")
		equal(action.run(from, { on = true }).auto_show, true, "on")
		ran("sidecar|auto-show|on", "the command for on")
		fails("raptorpack sidecar: offline\n")
		equal(failure_of(action, from, { on = true }), "raptorpack sidecar: offline", "the binary's reason")

		local before = #runs
		pick = function()
			error("rex.ui.pick was called")
		end
		equal(failure_of(action, from, {}), "Sidecar Auto-Show: pass on=true or on=false", "nobody to ask")
		equal(#runs, before, "nothing ran")

		prints("on\n")
		pick = function()
			return nil, "cancelled"
		end
		equal(action.run({ origin = "palette" }), "cancelled", "a dismissed question")
		ran("sidecar|auto-show", "it only asked")
		equal(picked.items[1].title .. " " .. picked.items[1].detail, "On current", "on is current")
		equal(picked.items[2].title, "Off", "the other pick")
		equal(picked.items[2].detail, nil, "off isn't current")
		pick = function()
			return "off"
		end
		action.run({ origin = "key" }, {})
		ran("sidecar|auto-show|off", "the answer")
	end
end

function tests.dashboard()
	define()
	view = {
		active_window_id = "w2",
		windows = {
			{
				window_id = "w1",
				layers = { { kind = "tiled", blocks = { { block_id = "b1" }, { block_id = "b2" } } } },
			},
			{
				window_id = "w2",
				layers = {
					{ kind = "float", blocks = { { block_id = "b4" } } },
					{ kind = "tiled", blocks = { { block_id = "b3" } } },
				},
			},
		},
	}
	for name, place in pairs({
		raptorpack_dashboard = "",
		raptorpack_dashboard_tab = "|--tab",
		rex_sidecar_dashboard = "",
	}) do
		local action = actions[name]
		prints("")
		equal(action.run({ session_id = "s1", block_id = "b2" }), nil, name .. " has no result")
		ran("dashboard" .. place .. "|--for|b2", name .. " opens by the focused pane")
		action.run({ session_id = "s1" })
		ran("dashboard" .. place .. "|--for|b3", name .. " without one, by a tiled pane of the active tab")
		fails("raptorpack dashboard: the pane b2 isn't in Rex\n")
		equal(
			failure_of(action, { session_id = "s1", block_id = "b2" }),
			"raptorpack dashboard: the pane b2 isn't in Rex",
			"the binary's reason"
		)
	end
	equal(#layers, 0, "the daemon opens the Dashboard")

	local v1 = actions.rex_sidecar_dashboard
	prints("")
	v1.run({ session_id = "s1", block_id = "b3" }, { workspace = "w1" })
	ran("dashboard|--for|b1", "the workspace is a tab, which the pane can be outside of")
	equal(
		failure_of(v1, { session_id = "s1", block_id = "b3" }, { workspace = "ws-ab12" }),
		"raptorpack: no tab ws-ab12 to open in",
		"a workspace that isn't a tab of the session"
	)
end

function tests.config()
	for _, name in ipairs({ "actions", "hub_actions", "routine_actions" }) do
		package.preload["extensions.raptorpack." .. name] = assert(loadfile(dir .. name .. ".lua"))
		package.loaded["extensions.raptorpack." .. name] = nil
	end
	fake()
	dofile(dir .. "config.lua")
	equal(#plugins, 1, "one plugin")
	equal(plugins[1].name .. " " .. plugins[1].module, "raptorpack extensions.raptorpack", "the plugin")
	equal(actions.raptorpack_doctor ~= nil, true, "the actions are defined")
	equal(actions.raptorpack_hub_run ~= nil, true, "and the Hub's")
	equal(actions.raptorpack_routines_missed ~= nil, true, "and the routines'")
	equal(#logged, 0, "nothing to log")

	fake()
	package.loaded["extensions.raptorpack.actions"] = nil
	rex.plugin = nil
	dofile(dir .. "config.lua")
	equal(#logged, 1, "an older Rex Server only gets a log line")
	equal(#actions, 0, "and no actions")
end

function tests.starts_programs_only_through_cli()
	for _, name in ipairs({ "actions.lua", "hub_actions.lua", "routine_actions.lua" }) do
		local f = assert(io.open(dir .. name))
		local source = f:read("*a")
		f:close()
		for _, word in ipairs({ "os.execute", "io.popen", "detach", "rex.exec" }) do
			equal(source:find(word, 1, true), nil, word .. " in " .. name)
		end
	end
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
local ok, err = pcall(function()
	os.getenv = function(name)
		return name == "RAPTORPACK_BIN" and BIN or real_getenv(name)
	end
	for _, name in ipairs(names) do
		tests[name]()
	end
end)
rex, os.getenv = real, real_getenv
assert(ok, err)
print("test_actions: " .. #names .. " passed")
