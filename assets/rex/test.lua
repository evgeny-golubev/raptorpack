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
local input, asked, keys = nil, nil, {}

local function forbidden(name)
	return function()
		error(name .. " was called", 2)
	end
end

--- Runs setup with no actions from before and returns the new ones by name.
local function setup(options)
	actions, exec, keys = {}, nil, {}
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
				return exec(argv)
			end,
		}),
		ui = {
			pick = function(args)
				picked = args
				return pick()
			end,
			input = function(args)
				asked = args
				return input()
			end,
		},
		json = real_rex.json,
		bind = function(key, name)
			keys[#keys + 1] = key .. " " .. name
		end,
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

	equal(count, 15, "the actions without v1_actions")
	equal(#keys, 0, "no keys without v1_actions")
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

	do
		local toggle, auto_show = defined.raptorpack_pond_toggle, defined.raptorpack_pond_auto_show
		equal(toggle.title .. ", " .. toggle.category, "raptorpack: Toggle Crabs Pane, raptorpack", "the pond toggle in the palette")
		equal(auto_show.title .. ", " .. auto_show.category, "raptorpack: Crabs Pane Auto-Show, raptorpack", "the pond setting in the palette")
		equal(auto_show.args.on, "boolean?", "the pond setting's argument")
		local from = { session_id = "s1", block_id = "b2", origin = "cli" }
		for _, word in ipairs({ "shown", "hidden" }) do
			answers({ ok = true, code = 0, stdout = word .. "\n", stderr = "" })
			equal(toggle.run(from), word, "the pond toggle's result")
		end
		local argv = runs[#runs].argv
		equal(#argv, 8, "no shell for the pond")
		equal(argv[1], bin, "the pond's binary as it is")
		equal(argv[2] .. " " .. argv[3] .. " " .. argv[4], "strip toggle pond", "the pond's command")
		local ids = { [argv[5]] = argv[6], [argv[7]] = argv[8] }
		equal(ids["--session"], "s1", "the pond's session")
		equal(ids["--block"], "b2", "the pond's pane")
		answers({ ok = false, code = 1, stdout = "", stderr = "raptorpack strip: pond is off\n" })
		equal(failure_of(toggle, from), "raptorpack strip: pond is off", "the pond toggle's reason")

		answers({ ok = true, code = 0, stdout = "off\n", stderr = "" })
		equal(auto_show.run(from, { on = false }).auto_show, false, "the pond off")
		equal(last_run(), bin .. " strip auto-show off", "the command for the pond off")
		answers({ ok = true, code = 0, stdout = "on\n", stderr = "" })
		equal(auto_show.run(from, { on = true }).auto_show, true, "the pond on")
		equal(last_run(), bin .. " strip auto-show on", "the command for the pond on")

		local before = #runs
		pick = forbidden("rex.ui.pick")
		equal(failure_of(auto_show, from, {}), "Crabs Pane Auto-Show: pass on=true or on=false", "nobody to ask about the pond")
		equal(#runs, before, "nothing ran for the pond")
		answers({ ok = true, code = 0, stdout = "off\n", stderr = "" })
		pick = function()
			return nil, "cancelled"
		end
		equal(auto_show.run({ origin = "palette" }), "cancelled", "a dismissed pond question")
		equal(last_run(), bin .. " strip auto-show", "it only asked about the pond")
		equal(picked.title, "Crabs Pane Auto-Show", "the pond question's title")
		equal(picked.items[1].detail, nil, "the pond on isn't current")
		equal(picked.items[2].detail, "current", "the pond off is")
		pick = function()
			return "on"
		end
		answers({ ok = true, code = 0, stdout = "on\n", stderr = "" })
		equal(auto_show.run({ origin = "key" }, {}).auto_show, true, "the pond answer's result")
		equal(last_run(), bin .. " strip auto-show on", "the pond answer")
	end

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

	view = {
		active_window_id = "w2",
		windows = {
			{ window_id = "w1", layers = { { kind = "tiled", blocks = { { block_id = "b1" }, { block_id = "b2" } } } } },
			{
				window_id = "w2",
				layers = { { kind = "float", blocks = { { block_id = "b4" } } }, { kind = "tiled", blocks = { { block_id = "b3" } } } },
			},
		},
	}
	--- What a Dashboard action runs. `place` is the flag it always passes.
	local function dashboard(action, place)
		answers({ ok = true, code = 0, stdout = "", stderr = "" })
		equal(action.run({ session_id = "s1", block_id = "b2" }), nil, action.name .. " has no result")
		equal(last_run(), bin .. " dashboard" .. place .. " --for b2", "it opens by the focused pane")
		action.run({ session_id = "s1" })
		equal(last_run(), bin .. " dashboard" .. place .. " --for b3", "without one, by a tiled pane of the active tab")
		answers({ ok = false, code = 1, stdout = "", stderr = "raptorpack dashboard: the pane b2 isn't in Rex\n" })
		equal(failure_of(action, { session_id = "s1", block_id = "b2" }), "raptorpack dashboard: the pane b2 isn't in Rex", "the binary's reason")
	end
	equal(defined.raptorpack_dashboard.title, "raptorpack: Agent Dashboard", "the Dashboard's title")
	equal(defined.raptorpack_dashboard_tab.title, "raptorpack: Agent Dashboard in a Tab", "the title of the one in a tab")
	dashboard(defined.raptorpack_dashboard, "")
	dashboard(defined.raptorpack_dashboard_tab, " --tab")
	equal(#layers, floats_before, "the daemon opens the Dashboard")

	--- The answer to a Hub command, as the binary prints it.
	local function says(value, code)
		return { ok = not code, code = code or 0, stdout = rex.json.encode(value, { indent = true }) .. "\n", stderr = "" }
	end

	--- What one action gives for an answer of the binary, whose argv must be `command`.
	local function hub(action, ctx, args, answer, command)
		local before = #runs
		answers(answer)
		local result = action.run(ctx, args)
		equal(#runs, before + 1, command .. " is one call")
		equal(last_run(), bin .. " hub " .. command, "the command")
		equal(runs[#runs].options.timeout < 30, true, "Rex ends an action after 30 seconds")
		return result
	end

	--- An action's result as "name=value", sorted.
	local function shown(result)
		local parts = {}
		for name, value in pairs(result) do
			parts[#parts + 1] = name .. "=" .. tostring(value)
		end
		table.sort(parts)
		return table.concat(parts, " ")
	end

	local from = { session_id = "s1", block_id = "b2", origin = "api" }
	local palette = { session_id = "s1", block_id = "b2", origin = "palette" }
	local listed = {
		runs = {
			{ id = "pi-1", agent = "pi", mode = "oneshot", status = "done", layer_state = "closed" },
			{ id = "agy-2", agent = "agy", mode = "oneshot", task = "  Review\n the  diff", status = "running", layer_state = "minimized" },
			{ id = "codex-3", agent = "codex", mode = "partner", chat_name = "codex-1", status = "running", agent_state = "blocked", layer_state = "docked" },
			{ id = "claude-4", agent = "claude", mode = "interactive", task = ("я"):rep(61), status = "running", layer_state = "normal" },
			{ id = "cursor-5", agent = "cursor", mode = "oneshot", status = "done" }, -- the daemon couldn't ask Rex
		},
	}

	--- Answers with the runs to a question for them, and else with `answer`.
	local function lists(answer)
		exec = function(argv)
			return says(argv[3] == "status" and listed or answer)
		end
	end

	local function chooses(id, reason)
		pick = function()
			return id, reason
		end
	end

	local function offered()
		local ids = {}
		for _, item in ipairs(picked.items) do
			ids[#ids + 1] = item.id
		end
		return table.concat(ids, " ")
	end

	local function hub_run(run)
		pick, input = forbidden("rex.ui.pick"), forbidden("rex.ui.input")
		local ids = "--session s1 --parent b2"
		local started = {
			id = "codex-1", agent = "codex", mode = "oneshot", status = "running", layer_id = "l1", block_id = "b7",
			cwd = "/a", started = 5, session_id = "s1", window_id = "w1", layer_state = "minimized", note = "Wait on",
		}
		local result = hub(run, from, { agent = "codex", task = "-h" }, says(started, 4),
			"run --json --mode oneshot " .. ids .. " --wait 22 -- codex -h")
		equal(shown(result), "agent=codex block_id=b7 id=codex-1 layer_id=l1 mode=oneshot note=Wait on status=running", "a run that goes on")
		local argv = runs[#runs].argv
		equal(argv[#argv], "-h", "the task is one argument after the options")

		local ended = { id = "codex-1", agent = "codex", mode = "oneshot", status = "failed", exit_code = 127, output = "a\nb", cwd = "/a" }
		result = hub(run, from, { agent = "codex", task = "x", wait = true }, says(ended, 3),
			"run --json --mode oneshot " .. ids .. " --wait 22 -- codex x")
		equal(shown(result), "agent=codex exit_code=127 id=codex-1 mode=oneshot output=a\nb status=failed", "a failed run is a result")

		local all = {
			agent = "claude", task = "Fix $(it) \"now\"", mode = "oneshot", cwd = "/a b", model = "opus", args = "--effort high",
			wait = false, timeout = 90.7, parent = "b9", session = "s9", readonly = true, announce = false,
		}
		hub(run, from, all, says(started), "run --json --mode oneshot --session s9 --parent b9 --cwd /a b --model opus"
			.. " --args --effort high --timeout 90 --readonly --announce false -- claude Fix $(it) \"now\"")
		equal(#runs[#runs].argv, 24, "no shell, and one argument for each value")
		hub(run, from, { agent = "codex", task = "x", wait = false, timeout = 0.5, readonly = false, announce = true }, says(started),
			"run --json --mode oneshot " .. ids .. " --timeout 1 -- codex x")
		equal(failure_of(run, from, { agent = "codex", task = "x", timeout = 0 }), "Hub: timeout must be more than 0 seconds", "no time")
		hub(run, from, { agent = "codex", task = "x", wait = false, parent = "b9" }, says(started), "run --json --mode oneshot --parent b9 -- codex x")
		hub(run, from, { agent = "codex", task = "x", wait = false, session = "s9" }, says(started), "run --json --mode oneshot --session s9 -- codex x")

		local partner = { id = "pi-2", agent = "pi", mode = "partner", status = "running", layer_id = "l2", block_id = "b8", chat_name = "pi-1" }
		result = hub(run, from, { agent = "pi", mode = "partner", wait = true }, says(partner),
			"run --json --mode partner " .. ids .. " -- pi ")
		equal(shown(result), "agent=pi block_id=b8 chat_name=pi-1 id=pi-2 layer_id=l2 mode=partner status=running", "a partner isn't waited for")
		hub(run, {}, { agent = "pi", task = "-" }, says(started), "run --json --mode oneshot --wait 22 -- pi  -")

		local before = #runs
		equal(failure_of(run, from, {}), "Hub: pass the agent to run, such as agent=codex", "no agent and nobody to ask")
		equal(failure_of(run, from, { agent = "pi", cwd = "src" }), "Hub: cwd must be the full path of a folder", "a relative folder")
		equal(#runs, before, "nothing ran")

		answers({ ok = false, code = 2, stdout = "", stderr = "raptorpack hub run: name the agent\nUsage: raptorpack hub run AGENT\n" })
		equal(failure_of(run, from, { agent = "x" }), "raptorpack hub run: name the agent", "only the reason")
		local progress = "codex-1 (oneshot, minimized): running\nIt goes on. Wait with `/opt/raptorpack hub read codex-1 --wait 600`.\n"
		answers({ ok = false, code = 1, stdout = "", stderr = progress .. "raptorpack hub run: lost. The run goes on\n" })
		equal(failure_of(run, from, { agent = "x" }), "raptorpack hub run: lost. The run goes on", "the reason after the progress")
		answers({ ok = false, code = -1, timed_out = true, stdout = "", stderr = progress })
		equal(failure_of(run, from, { agent = "x" }), progress, "a command that was cut off names its run")
		answers({ ok = true, code = 0, stdout = "", stderr = "" })
		equal(failure_of(run, from, { agent = "x" }), "raptorpack: no answer", "no JSON")

		chooses("agy")
		input = function()
			return "Check it"
		end
		hub(run, palette, {}, says(partner), "run --json --mode interactive " .. ids .. " -- agy Check it")
		equal(table.concat(picked.items, " "), "claude codex agy pi opencode cursor", "the agents to pick from")
		equal(asked.title, "Hub: Task for agy", "the question for the task")
		hub(run, palette, { agent = "pi", task = "x", mode = "oneshot" }, says(started), "run --json --mode oneshot " .. ids .. " -- pi x")
		before = #runs
		input = function()
			return nil, "timeout"
		end
		equal(run.run(palette, {}), nil, "no task")
		chooses(nil, "cancelled")
		equal(run.run(palette, {}), nil, "no agent")
		chooses(nil, "busy")
		equal(failure_of(run, palette, {}), "Hub: the palette gave no answer: busy", "a palette that can't ask")
		equal(#runs, before, "nothing ran")
	end

	--- What all actions do that pick one run. `ids` are the runs to pick from.
	local function picks(action, ids, args)
		pick = forbidden("rex.ui.pick")
		local before = #runs
		equal(failure_of(action, from, {}), "Hub: pass the run's id", "no run and nobody to ask")
		equal(#runs, before, "nothing ran")
		chooses(nil, "cancelled")
		lists({})
		equal(action.run(palette, args), nil, "no run picked")
		equal(last_run(), bin .. " hub status --json --session s1", "it only asked for the session's runs")
		equal(offered(), ids, action.name .. " offers these, the newest first")
		answers(says({ runs = {} }))
		equal(failure_of(action, palette, args), "Hub: there is no open agent for this in the session", "nothing to pick")
	end

	local function hub_send(send)
		local sent = { id = "codex-3", sent = true, status = "running", mode = "partner" }
		local result = hub(send, from, { id = "codex-3", message = "--json" }, says(sent), "send --json -- codex-3 --json")
		equal(shown(result), "id=codex-3 sent=true status=running", "a sent message")
		hub(send, from, { id = "codex-3", message = "-" }, says(sent), "send --json -- codex-3  -")
		equal(failure_of(send, from, { id = "codex-3" }), "Hub: pass the message", "no message and nobody to ask")
		picks(send, "claude-4 codex-3", {})
		lists(sent)
		chooses("codex-3")
		input = function()
			return "Go on"
		end
		send.run({ session_id = "s1", origin = "key" }, {})
		equal(last_run(), bin .. " hub send --json -- codex-3 Go on", "the picked run and the message")
		equal(asked.title, "Hub: Message to codex-3", "the question for the message")
		equal(picked.items[1].title .. " " .. picked.items[1].detail, "claude running", "a run without a name")
		equal(picked.items[1].subtitle, ("я"):rep(60) .. "…", "a long task is cut between letters")
		equal(picked.items[2].title .. " " .. picked.items[2].detail, "codex-1 blocked", "a name, and what the agent reports")
		input = function()
			return nil, "cancelled"
		end
		equal(send.run(palette, {}), nil, "no message")
		equal(last_run(), bin .. " hub status --json --session s1", "nothing was sent")
	end

	local function hub_stop(stop)
		local result = hub(stop, from, { id = "pi-1" }, says({ id = "pi-1", status = "stopped", layer_state = "closed", mode = "partner" }),
			"stop --json -- pi-1")
		equal(shown(result), "id=pi-1 layer_state=closed status=stopped", "a stopped run")
		picks(stop, "claude-4 codex-3 agy-2", {})
		equal(picked.items[3].subtitle, " Review the diff", "a task on one line")
		lists({ id = "agy-2" })
		chooses("agy-2")
		stop.run(palette, {})
		equal(last_run(), bin .. " hub stop --json -- agy-2", "the picked run")
		stop.run(palette, nil)
		equal(last_run(), bin .. " hub stop --json -- agy-2", "the picked run, from a key without args")
	end

	local function hub_dock(dock)
		local docked = { id = "pi-1", layer_state = "docked", anchor_block_id = "b2", dock_side = "left" }
		local result = hub(dock, from, { id = "pi-1", side = "left", ratio = 33.4 }, says(docked), "dock --json --side left --ratio 33 -- pi-1")
		equal(shown(result), "anchor_block_id=b2 id=pi-1 layer_state=docked", "a docked run")
		hub(dock, from, { id = "pi-1" }, says(docked), "dock --json -- pi-1")
		equal(failure_of(dock, from, { id = "pi-1", ratio = 0 }), "Hub: ratio must be from 1 to 99", "no share")
		picks(dock, "claude-4 agy-2", {})
	end

	local function hub_float(to_float)
		local result = hub(to_float, from, { id = "pi-1" }, says({ id = "pi-1", layer_state = "minimized", layer_id = "l3", block_id = "b1" }),
			"float --json -- pi-1")
		equal(shown(result), "id=pi-1 layer_id=l3 layer_state=minimized", "a run in a float")
		picks(to_float, "codex-3", {})
	end

	--- `options` is what the action always passes.
	local function hub_show(show, options)
		local visible = { id = "pi-1", layer_state = "normal", layer_id = "l3" }
		local result = hub(show, from, { id = "pi-1" }, says(visible), "toggle --json" .. options .. " -- pi-1")
		equal(shown(result), "id=pi-1 layer_state=normal", "a shown run")
		hub(show, from, {}, says(visible), "toggle --json" .. options .. " --session s1")
		lists(visible)
		chooses("agy-2")
		show.run(palette, {})
		equal(offered(), "claude-4 codex-3 agy-2", "it asks for one of several")
		equal(last_run(), bin .. " hub toggle --json" .. options .. " -- agy-2", "the picked run")
		chooses(nil, "cancelled")
		equal(show.run(palette, {}), nil, "no run picked")
		pick = forbidden("rex.ui.pick")
		exec = function(argv)
			return says(argv[3] == "status" and { runs = { listed.runs[1], listed.runs[2] } } or visible)
		end
		show.run(palette, {})
		equal(last_run(), bin .. " hub toggle --json" .. options .. " --session s1", "it doesn't ask for the only one")
	end

	local function hub_changes(prefix, by_name)
		hub_run(by_name[prefix .. "run"])
		hub_send(by_name[prefix .. "send"])
		hub_stop(by_name[prefix .. "stop"])
		hub_dock(by_name[prefix .. "dock"])
		hub_float(by_name[prefix .. "float"])
	end

	hub_changes("raptorpack_hub_", defined)
	hub_show(defined.raptorpack_hub_show, " --open")
	for name, action in pairs(defined) do
		if name:match("^raptorpack_hub_") then
			equal(action.title:match("^raptorpack: Hub ") ~= nil, true, name .. " has its title in the palette")
		end
	end

	defined, count = setup({ bin = bin, v1_actions = true })
	equal(#starts, 2, "every config load starts it")
	equal(count, 30, "the actions with v1_actions")
	equal(defined.rex_crab_pond_toggle, nil, "no pond action of 1.x")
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

	local v1_dashboard = defined.rex_sidecar_dashboard
	equal(v1_dashboard.title .. ", " .. v1_dashboard.category, "Agent Dashboard, Claude Code", "the Dashboard of 1.x")
	dashboard(v1_dashboard, "")
	answers({ ok = true, code = 0, stdout = "", stderr = "" })
	v1_dashboard.run({ session_id = "s1", block_id = "b3" }, { workspace = "w1" })
	equal(last_run(), bin .. " dashboard --for b1", "the workspace is a tab, which the pane can be outside of")
	equal(failure_of(v1_dashboard, { session_id = "s1", block_id = "b3" }, { workspace = "ws-ab12" }),
		"raptorpack: no tab ws-ab12 to open in", "a workspace that isn't a tab of the session")

	--- An action's arguments as "name:type", sorted.
	local function takes(name)
		return (shown(defined[name].args):gsub("=", ":"))
	end
	equal(takes("hub_run"), "agent:string? announce:boolean? args:string? cwd:string? mode:string? model:string? parent:string?"
		.. " readonly:boolean? session:string? task:string? timeout:number? wait:boolean?", "the arguments of 1.x for run")
	equal(takes("hub_send"), "id:string? message:string?", "and for send")
	equal(takes("hub_read"), "id:string lines:number?", "and for read")
	equal(takes("hub_status"), "id:string? parent:string?", "and for status")
	equal(takes("hub_toggle"), "id:string? open:boolean?", "and for toggle")
	equal(takes("hub_stop"), "id:string?", "and for stop")
	equal(takes("hub_dock"), "id:string? ratio:number? side:string?", "and for dock")
	equal(takes("hub_float"), "id:string?", "and for float")
	equal(takes("rex_sidecar_dashboard"), "workspace:string?", "and for the Dashboard")
	local hyper_h = "cmd+ctrl+alt+shift+h>"
	equal(table.concat(keys, ", "), "cmd+ctrl+alt+shift+d rex_sidecar_dashboard, " .. hyper_h .. "r hub_run, "
		.. hyper_h .. "s hub_send, " .. hyper_h .. "t hub_toggle, " .. hyper_h .. "x hub_stop", "the keys of 1.x")

	hub_changes("hub_", defined)
	hub_show(defined.hub_toggle, "")
	hub(defined.hub_toggle, from, { id = "pi-1", open = true }, says({ id = "pi-1" }), "toggle --json --open -- pi-1")

	local output = { id = "pi-1", agent = "pi", mode = "oneshot", status = "failed", layer_state = "closed", exit_code = 1, output = "no", cwd = "/a",
		result_file = "/s/pi-1.md" }
	local read = hub(defined.hub_read, from, { id = "pi-1" }, says(output, 3), "read --json -- pi-1")
	equal(shown(read), "agent=pi exit_code=1 id=pi-1 layer_state=closed mode=oneshot output=no result_file=/s/pi-1.md status=failed", "a failed run's answer")
	hub(defined.hub_read, from, { id = "pi-1", lines = 20.5 }, says(output), "read --json --lines 20 -- pi-1")
	equal(failure_of(defined.hub_read, from, { id = "pi-1", lines = 0 }), "Hub: lines must be from 1", "no lines")

	local function status_of(record)
		return shown(hub(defined.hub_status, from, { id = "pi-1" }, says(record), "status --json -- pi-1"))
	end
	equal(status_of({ id = "pi-1", block_id = "b7", layer_state = "docked", dock_side = "left", dock_ratio = 30, agent_state = "blocked" }),
		"agent_state=blocked block_id=b7 child_block_id=b7 dock_ratio=30 dock_side=left id=pi-1 layer_state=docked placement=docked",
		"a docked run with the names of 1.x")
	equal(status_of({ id = "pi-1", result_file = "/s/pi-1.md" }), "id=pi-1 result_file=/s/pi-1.md", "the file with a oneshot's answer")
	equal(status_of({ stopped_by = "hub" }), "explicit_stop=true stopped_by=hub user_closed=true", "stopped with hub_stop")
	equal(status_of({ stopped_by = "user" }), "stopped_by=user user_closed=true", "closed by the user")
	equal(status_of({ stopped_by = "rex" }), "stopped_by=rex user_closed=false", "ended with Rex")
	local two = { runs = { { id = "pi-1", block_id = "b7" }, { id = "pi-2", block_id = "b8" } } }
	local all = hub(defined.hub_status, from, {}, says(two), "status --json --session s1")
	equal(#all.runs .. " " .. all.runs[2].child_block_id, "2 b8", "the session's runs")
	hub(defined.hub_status, from, { parent = "b9" }, says(two), "status --json --parent b9")
	equal(#hub(defined.hub_status, {}, {}, says({}), "status --json").runs, 0, "no runs")

	equal(takes("tasks_list"), "provider:string?", "the arguments of 1.x for tasks_list")
	equal(takes("tasks_add"), "due:string list:string? notes:string? parent:string? provider:string? title:string", "and for tasks_add")
	equal(takes("tasks_report_done"), "id:string note:string? provider:string?", "and for tasks_report_done")
	local task_lists = {
		tasks = { { id = "g1", title = "My Tasks", tasks = { { id = "t1", title = "A. Write it (1h)", rating = "A" } } } },
		reminders = { { id = "r1", title = "Home", tasks = { { id = "t2", title = "Shop", rating = "B" } } } },
	}
	local plugins_on, signed_out = {}, {}
	exec = function(argv)
		if argv[3] == "list" then
			return says({ plugins = {
				{ name = "changes", enabled = true },
				{ name = "reminders", enabled = plugins_on.reminders == true },
				{ name = "tasks", enabled = plugins_on.tasks == true },
			} })
		end
		local plugin, action, args = argv[4], argv[5], {}
		for i = 6, #argv do
			local key, value = argv[i]:match("^([^=]+)=(.*)$")
			args[key] = value
		end
		if signed_out[plugin] then
			return { ok = false, code = 1, stdout = "", stderr = "raptorpack plugin: sign-in needed: " .. plugin .. "\n" }
		elseif action == "list" then
			return says(task_lists[plugin])
		elseif action == "add" then
			return says({ id = "n1", list = args.list or "first", title = args.title })
		end
		return says({ reported = args.id, title = "Shop" })
	end
	local task_actions_from, limits = #runs, ""
	--- The commands since the last call of this, without the binary.
	local function task_commands()
		local out, seconds = {}, {}
		for i = task_actions_from + 1, #runs do
			out[#out + 1] = table.concat(runs[i].argv, " ", 2)
			seconds[#seconds + 1] = tostring(runs[i].options.timeout)
			equal(runs[i].argv[1], bin, "the binary's path as it is")
			equal(runs[i].options.timeout < 30, true, "Rex ends an action after 30 seconds")
		end
		task_actions_from, limits = #runs, table.concat(seconds, " ")
		return table.concat(out, " | ")
	end
	--- The time limits of those commands.
	local function task_limits()
		return limits
	end
	local tasks_list, tasks_add, tasks_report_done = defined.tasks_list, defined.tasks_add, defined.tasks_report_done
	local list_on = "plugin list --json"

	-- Both on
	plugins_on = { tasks = true, reminders = true }
	local shown_lists = tasks_list.run(from, {})
	equal(task_commands(), list_on .. " | plugin call tasks list | plugin call reminders list", "both are asked, Google first")
	equal(task_limits(), "2 13 13", "within Rex's 30 seconds")
	equal(#shown_lists, 2, "the lists of both")
	equal(shown_lists[1].provider .. " " .. shown_lists[1].id .. " " .. shown_lists[1].tasks[1].id, "google g1 t1", "Google's list with its provider")
	equal(shown_lists[2].provider .. " " .. shown_lists[2].id .. " " .. shown_lists[2].tasks[1].rating, "apple r1 B", "the Reminders list with its provider")
	shown_lists = tasks_list.run(from, { provider = "apple" })
	equal(task_commands(), "plugin call reminders list", "only the provider asked for")
	equal(#shown_lists .. " " .. shown_lists[1].provider, "1 apple", "its lists")
	equal(failure_of(tasks_list, from, { provider = "outlook" }), "A provider is google or apple, not outlook", "an unknown provider")
	equal(task_commands(), "", "nothing ran")

	local added = tasks_add.run(from, { title = "A. Fix a=b (30m)", due = "today" })
	equal(task_commands(), list_on .. " | plugin call tasks add due=today title=A. Fix a=b (30m)", "without list, to Google Tasks at once")
	equal(#runs[#runs].argv, 7, "one argument for each value, and none for those not set")
	equal(shown(added), "id=n1 list=first provider=google title=A. Fix a=b (30m)", "the result of 1.x")
	added = tasks_add.run(from, { title = "B. Paint", due = "tomorrow", list = "r1", notes = "-blue" })
	equal(task_commands(), list_on .. " | plugin call tasks list | plugin call reminders list"
		.. " | plugin call reminders add due=tomorrow list=r1 notes=-blue title=B. Paint", "to the provider of the list")
	equal(task_limits(), "2 5 5 16", "the lookups and the add within Rex's 30 seconds, and more than the plugin's 15 for the add")
	equal(shown(added), "id=n1 list=r1 provider=apple title=B. Paint", "added to Reminders")
	added = tasks_add.run(from, { title = "Draft", due = "today", parent = "t1" })
	equal(task_commands(), list_on .. " | plugin call tasks list | plugin call reminders list"
		.. " | plugin call tasks add due=today parent=t1 title=Draft", "a step goes to the provider of its task")
	equal(added.provider, "google", "a step in Google Tasks")
	equal(failure_of(tasks_add, from, { title = "Draft", due = "today", parent = "t2" }),
		"Reminders has no steps: add the step as a task of its own.", "no steps in Reminders")
	equal(task_commands(), list_on .. " | plugin call tasks list | plugin call reminders list", "nothing was added")
	tasks_add.run(from, { title = "A. X", due = "today", list = "nope" })
	equal(task_commands(), list_on .. " | plugin call tasks list | plugin call reminders list"
		.. " | plugin call tasks add due=today list=nope title=A. X", "an unknown list goes to Google Tasks, which says so")

	local reported = tasks_report_done.run(from, { id = "t2", note = "Bought" })
	equal(task_commands(), list_on .. " | plugin call tasks list | plugin call reminders list"
		.. " | plugin call reminders report_done id=t2 note=Bought", "the provider of the task")
	equal(shown(reported), "provider=apple reported=t2 title=Shop", "the result of 1.x")
	equal(failure_of(tasks_report_done, from, { id = "t9" }), "no open task with ID \"t9\"", "a task that neither has")
	equal(task_commands(), list_on .. " | plugin call tasks list | plugin call reminders list", "nothing was reported")
	tasks_report_done.run(from, { id = "t9", provider = "google" })
	equal(task_commands(), "plugin call tasks report_done id=t9", "the provider asked for, which checks the ID itself")

	-- A change cut off before the binary gave a reason
	local answer_tasks = exec
	exec = function(argv)
		if argv[5] == "add" then
			return nil, "timeout"
		end
		return answer_tasks(argv)
	end
	equal(failure_of(tasks_add, from, { title = "A. X", due = "today", provider = "google" }),
		"raptorpack: timeout. The action may have been done all the same", "an add cut off")
	exec = function(argv)
		if argv[5] == "report_done" or argv[5] == "list" then
			return { ok = false, code = 1, stdout = "", stderr = "" }
		end
		return answer_tasks(argv)
	end
	equal(failure_of(tasks_report_done, from, { id = "t2", provider = "apple" }),
		"raptorpack: no answer. The action may have been done all the same", "a report cut off")
	equal(failure_of(tasks_list, from, { provider = "apple" }), "raptorpack: no answer", "a list changes nothing")
	exec = answer_tasks
	task_commands()

	-- One signed out
	signed_out.tasks = true
	shown_lists = tasks_list.run(from, {})
	equal(task_commands(), list_on .. " | plugin call tasks list | plugin call reminders list", "it goes on after Google")
	equal(#shown_lists .. " " .. shown_lists[1].provider, "1 apple", "only the Reminders lists")
	reported = tasks_report_done.run(from, { id = "t2" })
	equal(task_commands(), list_on .. " | plugin call tasks list | plugin call reminders list"
		.. " | plugin call reminders report_done id=t2", "found in the one that answers")
	equal(reported.provider, "apple", "reported in Reminders")
	equal(failure_of(tasks_report_done, from, { id = "t1" }), "raptorpack plugin: sign-in needed: tasks",
		"a task that isn't found may be in the one that didn't answer")
	equal(failure_of(tasks_add, from, { title = "A. X", due = "today", list = "g1" }), "raptorpack plugin: sign-in needed: tasks",
		"and so may a list")
	equal(failure_of(tasks_add, from, { title = "A. X", due = "today" }), "raptorpack plugin: sign-in needed: tasks",
		"a task without list still goes to Google Tasks")
	signed_out.reminders = true
	equal(failure_of(tasks_list, from, {}), "raptorpack plugin: sign-in needed: tasks", "neither answers: the first error")
	signed_out = {}
	task_commands()

	-- Only one on, and no provider
	plugins_on = { reminders = true }
	shown_lists = tasks_list.run(from, {})
	equal(task_commands(), list_on .. " | plugin call reminders list", "only the one that is on")
	equal(shown_lists[1].provider, "apple", "its lists")
	tasks_add.run(from, { title = "C. Call", due = "2026-12-24", list = "r1" })
	equal(task_commands(), list_on .. " | plugin call reminders add due=2026-12-24 list=r1 title=C. Call", "no need to look for the list")
	tasks_report_done.run(from, { id = "t2" })
	equal(task_commands(), list_on .. " | plugin call reminders report_done id=t2", "nor for the task")
	plugins_on = {}
	equal(failure_of(tasks_list, from, {}), "No task plugin is on: turn on Tasks or Reminders with `raptorpack setup`.", "none on")
	equal(task_commands(), list_on, "it only asked which are on")
	answers({ ok = true, code = 0, stdout = "", stderr = "" })
	equal(failure_of(tasks_list, from, {}), "raptorpack: no answer", "no JSON")
	answers({ ok = false, code = 1, stdout = "", stderr = "raptorpack plugin: the plugin \"reminders\" is off, so its actions can't be called\n" })
	equal(failure_of(tasks_report_done, from, { id = "t2", provider = "apple" }),
		"raptorpack plugin: the plugin \"reminders\" is off, so its actions can't be called", "the binary's reason")
	task_commands()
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
