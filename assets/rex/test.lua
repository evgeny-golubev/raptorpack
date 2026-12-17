-- Run: make check-lua
-- It runs in the real Rex, so everything that could start a program or write a
-- file is replaced first.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)") or "./"
local M = dofile(dir .. "raptorpack.lua")

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local real_rex, real_getenv, real_open = rex, os.getenv, io.open
local real_execute, real_popen = os.execute, io.popen

local starts, opened, written, closed = {}, {}, {}, 0
local env, start_error, no_folder = {}, nil, false
local actions, layers, view, layer_error = {}, {}, nil, nil
local runs, exec, pick, picked = {}, nil, nil, nil

local function forbidden(name)
	return function()
		error(name .. " was called", 2)
	end
end

--- Runs setup with no actions from before and returns the new ones by name.
local function setup(options)
	actions, exec = {}, nil
	M.setup(options)
	local by_name, count = {}, 0
	for _, action in ipairs(actions) do
		equal(by_name[action.name], nil, action.name .. " is defined once")
		by_name[action.name], count = action, count + 1
	end
	return by_name, count
end

--- The binary's answer to one call.
local function answers(result, err)
	exec = function()
		return result, err
	end
end

local function last_run()
	return table.concat(runs[#runs].argv, " ")
end

--- The error of an action, which must fail.
local function failure_of(action, ctx, args)
	local done, failure = pcall(action.run, ctx, args)
	equal(done, false, action.name .. " fails")
	return failure
end

local ok, err = pcall(function()
	-- Any other use of rex is an error, as only these fields exist.
	rex = {
		exec = setmetatable({
			start = function(argv, options)
				starts[#starts + 1] = { argv = argv, options = options }
				if start_error then
					return nil, start_error
				end
				return { wait = forbidden("wait") }
			end,
		}, {
			__call = function(_, argv, options)
				if not exec then
					error("rex.exec was called", 2)
				end
				runs[#runs + 1] = { argv = argv, options = options }
				return exec()
			end,
		}),
		ui = {
			pick = function(args)
				picked = args
				return pick()
			end,
		},
		action = function(action)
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
	os.execute, io.popen = forbidden("os.execute"), forbidden("io.popen")
	os.getenv = function(name)
		return env[name]
	end
	io.open = function(path, mode)
		opened[#opened + 1] = path .. " " .. mode
		if no_folder then
			return nil, "No such file or directory"
		end
		return {
			write = function(_, text)
				written[#written + 1] = text
				return true
			end,
			close = function()
				closed = closed + 1
				return true
			end,
		}
	end

	env = { HOME = "/Users/me" }
	local bin = "/opt/my \"own\" $(tools)/raptorpack"
	local defined, count = setup({ bin = bin })
	equal(#starts, 1, "one start")
	equal(#starts[1].argv, 2, "no shell")
	equal(starts[1].argv[1], bin, "the path as it is")
	equal(starts[1].argv[2], "daemon", "the command")
	equal(starts[1].options.detach, true, "it outlives the config load")
	equal(starts[1].options.stdout, false, "no output is kept")
	equal(starts[1].options.stderr, false, "no errors are kept")
	equal(#opened, 0, "nothing to log")

	equal(count, 5, "the actions without v1_actions")
	for name in pairs(defined) do
		equal(name:match("^raptorpack_") ~= nil, true, name .. " isn't a name of 1.x")
	end
	local doctor = defined.raptorpack_doctor
	equal(doctor.title, "raptorpack: Doctor", "the palette's title")
	equal(#layers, 0, "no float until the action runs")
	view = {
		active_window_id = "w2",
		windows = {
			{ window_id = "w1", layers = { { blocks = { { block_id = "b1" } } }, { blocks = { { block_id = "b2" } } } } },
			{ window_id = "w2", layers = { { blocks = { { block_id = "b3" } } } } },
		},
	}
	doctor.run({ session_id = "s1", block_id = "b2" })
	equal(#layers, 1, "one float")
	equal(layers[1].session_id, "s1", "the float's session")
	equal(layers[1].window_id, "w1", "the focused pane's tab")
	equal(layers[1].focus, true, "the float takes the key")
	local command = layers[1].layout.block.options.command
	equal(#command, 3, "no shell in the float")
	equal(command[1], bin, "the float's path as it is")
	equal(command[2] .. " " .. command[3], "doctor --wait", "the float's command")
	doctor.run({ session_id = "s1" })
	equal(layers[2].window_id, "w2", "the active tab without a pane")
	equal(#starts, 1, "the action starts nothing itself")

	layer_error = "refused"
	local done, failure = pcall(doctor.run, { session_id = "s1" })
	equal(done, false, "a float that can't open")
	equal(failure, "raptorpack: refused", "its reason")
	view = { windows = {} }
	done, failure = pcall(doctor.run, { session_id = "s1" })
	equal(failure, "raptorpack: no tab to open in", "no tab")
	view = nil
	done, failure = pcall(doctor.run, { session_id = "s1" })
	equal(failure, "raptorpack: no session", "no view")

	local function sidecar(toggle, auto_show)
		equal(auto_show.args.on, "boolean?", "the argument of 1.x")
		local from = { session_id = "s1", block_id = "b2", origin = "cli" }
		for _, word in ipairs({ "shown", "hidden" }) do
			answers({ ok = true, code = 0, stdout = word .. "\n", stderr = "" })
			equal(toggle.run(from), word, "the result of 1.x")
		end
		local argv = runs[#runs].argv
		equal(#argv, 7, "no shell")
		equal(argv[1], bin, "the binary's path as it is")
		equal(argv[2] .. " " .. argv[3], "sidecar toggle", "the command")
		local ids = { [argv[4]] = argv[5], [argv[6]] = argv[7] }
		equal(ids["--session"], "s1", "the session")
		equal(ids["--block"], "b2", "the pane")
		equal(runs[#runs].options.timeout < 30, true, "Rex ends an action after 30 seconds")
		toggle.run({ session_id = "s1" })
		equal(last_run(), bin .. " sidecar toggle --session s1", "without a pane")

		answers({ ok = false, code = 1, stdout = "", stderr = "raptorpack sidecar: no agent\nmore\n" })
		equal(failure_of(toggle, from), "raptorpack sidecar: no agent", "the binary's reason")
		answers({ ok = false })
		equal(failure_of(toggle, from), "raptorpack: no answer", "no reason")
		answers(nil, "no such file")
		equal(failure_of(toggle, from), "raptorpack: no such file", "a missing binary")
		exec = function()
			error("can't run", 0)
		end
		equal(failure_of(toggle, from), "raptorpack: can't run", "an error from rex.exec")

		answers({ ok = true, code = 0, stdout = "off\n", stderr = "" })
		equal(auto_show.run(from, { on = false }).auto_show, false, "off")
		equal(last_run(), bin .. " sidecar auto-show off", "the command for off")
		answers({ ok = true, code = 0, stdout = "on\n", stderr = "" })
		equal(auto_show.run(from, { on = true }).auto_show, true, "on")
		equal(last_run(), bin .. " sidecar auto-show on", "the command for on")

		local before = #runs
		pick = forbidden("rex.ui.pick")
		equal(failure_of(auto_show, from, {}), "Sidecar Auto-Show: pass on=true or on=false", "nobody to ask")
		equal(#runs, before, "nothing ran")
		pick = function()
			return nil, "cancelled"
		end
		equal(auto_show.run({ origin = "palette" }), "cancelled", "a dismissed question")
		equal(last_run(), bin .. " sidecar auto-show", "it only asked")
		equal(picked.items[1].detail, "current", "on is current")
		equal(picked.items[2].detail, nil, "off isn't")
		pick = function()
			return "off"
		end
		auto_show.run({ origin = "key" }, {})
		equal(last_run(), bin .. " sidecar auto-show off", "the answer")
	end
	equal(defined.raptorpack_sidecar_toggle.title, "raptorpack: Toggle Sidecar", "the toggle's title")
	equal(defined.raptorpack_sidecar_auto_show.title, "raptorpack: Sidecar Auto-Show", "the setting's title")
	sidecar(defined.raptorpack_sidecar_toggle, defined.raptorpack_sidecar_auto_show)

	local function float(action, command)
		answers({ ok = true, code = 0, stdout = "", stderr = "" })
		equal(action.run({ session_id = "s1", block_id = "b2" }), nil, command .. " has no result")
		local argv = runs[#runs].argv
		equal(#argv, 6, "no shell")
		equal(argv[1] .. " " .. argv[2], bin .. " " .. command, "the command")
		local ids = { [argv[3]] = argv[4], [argv[5]] = argv[6] }
		equal(ids["--session"], "s1", "the session")
		equal(ids["--block"], "b2", "the pane")
		answers({ ok = false, code = 1, stdout = "", stderr = "raptorpack: no tab\n" })
		equal(failure_of(action, { session_id = "s1" }), "raptorpack: no tab", "the binary's reason")
		equal(last_run(), bin .. " " .. command .. " --session s1", "without a pane")
	end
	equal(defined.raptorpack_settings.title, "raptorpack: Settings", "the settings' title")
	equal(defined.raptorpack_install_leaf.title, "raptorpack: Install leaf", "leaf's title")
	local floats_before = #layers
	float(defined.raptorpack_settings, "settings")
	float(defined.raptorpack_install_leaf, "install-leaf")
	equal(#layers, floats_before, "the daemon opens the floats")

	defined, count = setup({ bin = bin, v1_actions = true })
	equal(#starts, 2, "every config load starts it")
	equal(count, 8, "the actions with v1_actions")
	sidecar(defined.rex_sidecar_toggle, defined.rex_sidecar_auto_show)
	local leaf = defined.rex_sidecar_leaf_install
	equal(leaf.args.session_id .. leaf.args.block_id, "string?string?", "the arguments of 1.x")
	float(leaf, "install-leaf")
	answers({ ok = true, code = 0, stdout = "", stderr = "" })
	leaf.run({ session_id = "s1", block_id = "b1" }, { session_id = "s2" })
	equal(last_run(), bin .. " install-leaf --session s2", "the session of the arguments")
	leaf.run({ session_id = "s1", block_id = "b1" }, { block_id = "b2" })
	equal(last_run(), bin .. " install-leaf --block b2", "the pane of the arguments")
	leaf.run({ session_id = "s1" }, {})
	equal(last_run(), bin .. " install-leaf --session s1", "no arguments")
	equal(#starts, 2, "the actions start no daemon themselves")

	start_error = "no such file:\n\"raptorpack\""
	M.setup({ bin = bin })
	equal(#starts, 3, "no second try")
	equal(opened[1], "/Users/me/.local/state/raptorpack/raptorpack.log a", "the log")
	equal(#written, 1, "one write")
	equal(select(2, written[1]:gsub("\n", "")), 1, "one line")
	equal(written[1]:sub(-1), "\n", "a whole line")
	equal(written[1]:match("^time=%d+%-%d%d%-%d%dT%d%d:%d%d:%d%dZ level=ERROR msg=") ~= nil, true, "the daemon's log format")
	equal(written[1]:find('err="no such file: \\"raptorpack\\""', 1, true) ~= nil, true, "the reason")
	equal(closed, 1, "the log is closed")

	env.RAPTORPACK_HOME = "/tmp/trial"
	M.setup({ bin = bin })
	equal(opened[2], "/tmp/trial/state/raptorpack.log a", "the log of a trial")

	env.RAPTORPACK_HOME, no_folder = "", true
	M.setup({ bin = bin })
	equal(opened[3], "/Users/me/.local/state/raptorpack/raptorpack.log a", "an empty RAPTORPACK_HOME")
	equal(#written, 2, "without the folder there is no log, and no error")
end)

rex, os.getenv, io.open = real_rex, real_getenv, real_open
os.execute, io.popen = real_execute, real_popen
if not ok then
	error(err, 0)
end
return "raptorpack: all tests passed"
