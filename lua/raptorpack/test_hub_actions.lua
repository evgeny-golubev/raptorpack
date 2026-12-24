-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local real, real_getenv = rex, os.getenv
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
package.loaded["extensions.raptorpack.snap"] = dofile(dir .. "snap.lua")
local cli = dofile(dir .. "cli.lua")
package.loaded["extensions.raptorpack.cli"] = cli

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local BIN = '/opt/my "own" $(tools)/raptorpack'

-- What the fake rex got, and what it answers with.
local actions, keys, runs
local exec, pick, picked, input, asked

local function forbidden(name)
	return function()
		error(name .. " was called", 2)
	end
end

--- Loads hub_actions.lua into a rex with only the fields that it uses: any
--- other use is an error.
local function define()
	actions, keys, runs = {}, {}, {}
	exec, picked, asked = nil, nil, nil
	pick, input = forbidden("rex.ui.pick"), forbidden("rex.ui.input")
	rex = {
		exec = {
			start = function(argv, opts)
				local ran = { argv = argv, opts = opts }
				runs[#runs + 1] = ran
				return {
					wait = function(_, timeout)
						ran.timeout = timeout
						return exec(argv)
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
			input = function(args)
				asked = args
				return input()
			end,
		},
		json = real.json,
		bind = function(key, name)
			keys[#keys + 1] = key .. " " .. name
		end,
		action = function(action)
			equal(actions[action.name], nil, action.name .. " is defined once")
			actions[action.name] = action
			actions[#actions + 1] = action
		end,
	}
	dofile(dir .. "hub_actions.lua")
end

--- The binary's answer to every call.
local function answers(result)
	exec = function()
		return result
	end
end

--- The last call without the binary, whose path must be as it is.
local function last_run()
	local argv = runs[#runs].argv
	equal(argv[1], BIN, "the binary's path as it is")
	return table.concat(argv, " ", 2)
end

--- The error of an action, which must fail.
local function failure_of(action, ctx, args)
	local done, failure = pcall(action.run, ctx, args)
	equal(done, false, action.name .. " fails")
	return failure
end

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
	equal(last_run(), "hub " .. command, "the command")
	local limit = runs[#runs].argv[3] == "run" and 28 or cli.ACTION_TIMEOUT
	equal(runs[#runs].timeout, limit, "the time limit, below the 30 seconds that Rex gives an action")
	equal(runs[#runs].opts.detach, nil, "it isn't detached")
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
		{
			id = "agy-2",
			agent = "agy",
			mode = "oneshot",
			task = "  Review\n the  diff",
			status = "running",
			layer_state = "minimized",
		},
		{
			id = "codex-3",
			agent = "codex",
			mode = "partner",
			chat_name = "codex-1",
			status = "running",
			agent_state = "blocked",
			layer_state = "docked",
		},
		{
			id = "claude-4",
			agent = "claude",
			mode = "interactive",
			task = ("я"):rep(61),
			status = "running",
			layer_state = "normal",
		},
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
		id = "codex-1",
		agent = "codex",
		mode = "oneshot",
		status = "running",
		layer_id = "l1",
		block_id = "b7",
		cwd = "/a",
		started = 5,
		session_id = "s1",
		window_id = "w1",
		layer_state = "minimized",
		note = "Wait on",
	}
	local result = hub(
		run,
		from,
		{ agent = "codex", task = "-h" },
		says(started, 4),
		"run --json --mode oneshot " .. ids .. " --wait 22 -- codex -h"
	)
	equal(
		shown(result),
		"agent=codex block_id=b7 id=codex-1 layer_id=l1 mode=oneshot note=Wait on status=running",
		"a run that goes on"
	)
	local argv = runs[#runs].argv
	equal(argv[#argv], "-h", "the task is one argument after the options")

	local ended = {
		id = "codex-1",
		agent = "codex",
		mode = "oneshot",
		status = "failed",
		exit_code = 127,
		output = "a\nb",
		cwd = "/a",
	}
	result = hub(
		run,
		from,
		{ agent = "codex", task = "x", wait = true },
		says(ended, 3),
		"run --json --mode oneshot " .. ids .. " --wait 22 -- codex x"
	)
	equal(
		shown(result),
		"agent=codex exit_code=127 id=codex-1 mode=oneshot output=a\nb status=failed",
		"a failed run is a result"
	)

	local all = {
		agent = "claude",
		task = 'Fix $(it) "now"',
		mode = "oneshot",
		cwd = "/a b",
		model = "opus",
		args = "--effort high",
		wait = false,
		timeout = 90.7,
		parent = "b9",
		session = "s9",
		readonly = true,
		announce = false,
	}
	hub(
		run,
		from,
		all,
		says(started),
		"run --json --mode oneshot --session s9 --parent b9 --cwd /a b --model opus"
			.. ' --args --effort high --timeout 90 --readonly --announce false -- claude Fix $(it) "now"'
	)
	equal(#runs[#runs].argv, 24, "no shell, and one argument for each value")
	hub(
		run,
		from,
		{ agent = "codex", task = "x", wait = false, timeout = 0.5, readonly = false, announce = true },
		says(started),
		"run --json --mode oneshot " .. ids .. " --timeout 1 -- codex x"
	)
	equal(
		failure_of(run, from, { agent = "codex", task = "x", timeout = 0 }),
		"Hub: timeout must be more than 0 seconds",
		"no time"
	)
	hub(
		run,
		from,
		{ agent = "codex", task = "x", wait = false, parent = "b9" },
		says(started),
		"run --json --mode oneshot --parent b9 -- codex x"
	)
	hub(
		run,
		from,
		{ agent = "codex", task = "x", wait = false, session = "s9" },
		says(started),
		"run --json --mode oneshot --session s9 -- codex x"
	)

	local partner = {
		id = "pi-2",
		agent = "pi",
		mode = "partner",
		status = "running",
		layer_id = "l2",
		block_id = "b8",
		chat_name = "pi-1",
	}
	result = hub(
		run,
		from,
		{ agent = "pi", mode = "partner", wait = true },
		says(partner),
		"run --json --mode partner " .. ids .. " -- pi "
	)
	equal(
		shown(result),
		"agent=pi block_id=b8 chat_name=pi-1 id=pi-2 layer_id=l2 mode=partner status=running",
		"a partner isn't waited for"
	)
	hub(run, {}, { agent = "pi", task = "-" }, says(started), "run --json --mode oneshot --wait 22 -- pi  -")

	local before = #runs
	equal(failure_of(run, from, {}), "Hub: pass the agent to run, such as agent=codex", "no agent and nobody to ask")
	equal(
		failure_of(run, from, { agent = "pi", cwd = "src" }),
		"Hub: cwd must be the full path of a folder",
		"a relative folder"
	)
	equal(#runs, before, "nothing ran")

	answers({
		ok = false,
		code = 2,
		stdout = "",
		stderr = "raptorpack hub run: name the agent\nUsage: raptorpack hub run AGENT\n",
	})
	equal(failure_of(run, from, { agent = "x" }), "raptorpack hub run: name the agent", "only the reason")
	local progress =
		"codex-1 (oneshot, minimized): running\nIt goes on. Wait with `/opt/raptorpack hub read codex-1 --wait 600`.\n"
	answers({ ok = false, code = 1, stdout = "", stderr = progress .. "raptorpack hub run: lost. The run goes on\n" })
	equal(
		failure_of(run, from, { agent = "x" }),
		"raptorpack hub run: lost. The run goes on",
		"the reason after the progress"
	)
	answers({ ok = false, code = 1, stdout = rex.json.encode(started), stderr = "" })
	equal(failure_of(run, from, { agent = "x" }), "exit 1", "with exit code 1 the output is no answer")
	answers({ ok = false, code = -1, timed_out = true, stdout = "", stderr = progress })
	equal(
		failure_of(run, from, { agent = "x" }),
		"raptorpack hub: no answer in 28 s\n" .. progress:gsub("%s+$", ""),
		"a timeout"
	)
	equal(runs[#runs].killed, true, "killed after a timeout")
	answers({ ok = true, code = 0, stdout = "", stderr = "" })
	equal(failure_of(run, from, { agent = "x" }), "bad JSON from raptorpack hub", "no JSON")

	chooses("agy")
	input = function()
		return "Check it"
	end
	hub(run, palette, {}, says(partner), "run --json --mode interactive " .. ids .. " -- agy Check it")
	equal(table.concat(picked.items, " "), "claude codex agy pi opencode cursor", "the agents to pick from")
	equal(asked.title, "Hub: Task for agy", "the question for the task")
	hub(
		run,
		palette,
		{ agent = "pi", task = "x", mode = "oneshot" },
		says(started),
		"run --json --mode oneshot " .. ids .. " -- pi x"
	)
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
	equal(last_run(), "hub status --json --session s1", "it only asked for the session's runs")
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
	equal(last_run(), "hub send --json -- codex-3 Go on", "the picked run and the message")
	equal(asked.title, "Hub: Message to codex-3", "the question for the message")
	equal(picked.items[1].title .. " " .. picked.items[1].detail, "claude running", "a run without a name")
	equal(picked.items[1].subtitle, ("я"):rep(60) .. "…", "a long task is cut between letters")
	equal(
		picked.items[2].title .. " " .. picked.items[2].detail,
		"codex-1 blocked",
		"a name, and what the agent reports"
	)
	input = function()
		return nil, "cancelled"
	end
	equal(send.run(palette, {}), nil, "no message")
	equal(last_run(), "hub status --json --session s1", "nothing was sent")
end

local function hub_stop(stop)
	local result = hub(
		stop,
		from,
		{ id = "pi-1" },
		says({ id = "pi-1", status = "stopped", layer_state = "closed", mode = "partner" }),
		"stop --json -- pi-1"
	)
	equal(shown(result), "id=pi-1 layer_state=closed status=stopped", "a stopped run")
	picks(stop, "claude-4 codex-3 agy-2", {})
	equal(picked.items[3].subtitle, " Review the diff", "a task on one line")
	lists({ id = "agy-2" })
	chooses("agy-2")
	stop.run(palette, {})
	equal(last_run(), "hub stop --json -- agy-2", "the picked run")
	stop.run(palette, nil)
	equal(last_run(), "hub stop --json -- agy-2", "the picked run, from a key without args")
end

local function hub_dock(dock)
	local docked = { id = "pi-1", layer_state = "docked", anchor_block_id = "b2", dock_side = "left" }
	local result = hub(
		dock,
		from,
		{ id = "pi-1", side = "left", ratio = 33.4 },
		says(docked),
		"dock --json --side left --ratio 33 -- pi-1"
	)
	equal(shown(result), "anchor_block_id=b2 id=pi-1 layer_state=docked", "a docked run")
	hub(dock, from, { id = "pi-1" }, says(docked), "dock --json -- pi-1")
	equal(failure_of(dock, from, { id = "pi-1", ratio = 0 }), "Hub: ratio must be from 1 to 99", "no share")
	picks(dock, "claude-4 agy-2", {})
end

local function hub_float(to_float)
	local result = hub(
		to_float,
		from,
		{ id = "pi-1" },
		says({ id = "pi-1", layer_state = "minimized", layer_id = "l3", block_id = "b1" }),
		"float --json -- pi-1"
	)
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
	equal(last_run(), "hub toggle --json" .. options .. " -- agy-2", "the picked run")
	chooses(nil, "cancelled")
	equal(show.run(palette, {}), nil, "no run picked")
	pick = forbidden("rex.ui.pick")
	exec = function(argv)
		return says(argv[3] == "status" and { runs = { listed.runs[1], listed.runs[2] } } or visible)
	end
	show.run(palette, {})
	equal(last_run(), "hub toggle --json" .. options .. " --session s1", "it doesn't ask for the only one")
end

local tests = {}

function tests.definitions()
	define()
	local listed_actions = {}
	for _, action in ipairs(actions) do
		listed_actions[#listed_actions + 1] = action.name .. ": " .. action.title .. ", " .. action.category
	end
	table.sort(listed_actions)
	equal(
		table.concat(listed_actions, "\n"),
		table.concat({
			"hub_dock: Hub: Dock Agent in a Split, Hub",
			"hub_float: Hub: Float Docked Agent, Hub",
			"hub_read: Hub: Read Agent Output, Hub",
			"hub_run: Hub: Run Agent, Hub",
			"hub_send: Hub: Send Message to Agent, Hub",
			"hub_status: Hub: Agent Status, Hub",
			"hub_stop: Hub: Stop Delegated Agent, Hub",
			"hub_toggle: Hub: Toggle Delegated Agent, Hub",
			"raptorpack_hub_dock: RaptorPack: Hub Dock Agent, RaptorPack",
			"raptorpack_hub_float: RaptorPack: Hub Float Agent, RaptorPack",
			"raptorpack_hub_run: RaptorPack: Hub Run Agent, RaptorPack",
			"raptorpack_hub_send: RaptorPack: Hub Send Message, RaptorPack",
			"raptorpack_hub_show: RaptorPack: Hub Show Agent, RaptorPack",
			"raptorpack_hub_stop: RaptorPack: Hub Stop Agent, RaptorPack",
		}, "\n"),
		"the palette"
	)
	for name, args in pairs({
		hub_run = "agent=string? announce=boolean? args=string? cwd=string? mode=string? model=string? parent=string?"
			.. " readonly=boolean? session=string? task=string? timeout=number? wait=boolean?",
		hub_send = "id=string? message=string?",
		hub_read = "id=string lines=number?",
		hub_status = "id=string? parent=string?",
		hub_toggle = "id=string? open=boolean?",
		hub_stop = "id=string?",
		hub_dock = "id=string? ratio=number? side=string?",
		hub_float = "id=string?",
	}) do
		equal(shown(actions[name].args), args, "the arguments of 1.x for " .. name)
	end
	local hyper_h = "cmd+ctrl+alt+shift+h>"
	equal(
		table.concat(keys, ", "),
		hyper_h .. "r hub_run, " .. hyper_h .. "s hub_send, " .. hyper_h .. "t hub_toggle, " .. hyper_h .. "x hub_stop",
		"the keys of 1.x"
	)
	equal(#runs, 0, "nothing runs while the config loads")
end

--- Checks the action under both of its names.
local function both(name, check)
	for _, prefix in ipairs({ "raptorpack_hub_", "hub_" }) do
		define()
		check(actions[prefix .. name])
	end
end

function tests.run()
	both("run", hub_run)
end

function tests.send()
	both("send", hub_send)
end

function tests.stop()
	both("stop", hub_stop)
end

function tests.dock()
	both("dock", hub_dock)
end

function tests.float()
	both("float", hub_float)
end

function tests.show_and_toggle()
	define()
	hub_show(actions.raptorpack_hub_show, " --open")
	define()
	hub_show(actions.hub_toggle, "")
	hub(actions.hub_toggle, from, { id = "pi-1", open = true }, says({ id = "pi-1" }), "toggle --json --open -- pi-1")
end

function tests.read()
	define()
	local output = {
		id = "pi-1",
		agent = "pi",
		mode = "oneshot",
		status = "failed",
		layer_state = "closed",
		exit_code = 1,
		output = "no",
		cwd = "/a",
		result_file = "/s/pi-1.md",
	}
	local read = hub(actions.hub_read, from, { id = "pi-1" }, says(output, 3), "read --json -- pi-1")
	equal(
		shown(read),
		"agent=pi exit_code=1 id=pi-1 layer_state=closed mode=oneshot output=no result_file=/s/pi-1.md status=failed",
		"a failed run's answer"
	)
	hub(actions.hub_read, from, { id = "pi-1", lines = 20.5 }, says(output), "read --json --lines 20 -- pi-1")
	equal(failure_of(actions.hub_read, from, { id = "pi-1", lines = 0 }), "Hub: lines must be from 1", "no lines")
end

function tests.status()
	define()
	local function status_of(record)
		return shown(hub(actions.hub_status, from, { id = "pi-1" }, says(record), "status --json -- pi-1"))
	end
	equal(
		status_of({
			id = "pi-1",
			block_id = "b7",
			layer_state = "docked",
			dock_side = "left",
			dock_ratio = 30,
			agent_state = "blocked",
		}),
		"agent_state=blocked block_id=b7 child_block_id=b7 dock_ratio=30 dock_side=left id=pi-1 layer_state=docked placement=docked",
		"a docked run with the names of 1.x"
	)
	equal(
		status_of({ id = "pi-1", result_file = "/s/pi-1.md" }),
		"id=pi-1 result_file=/s/pi-1.md",
		"the file with a oneshot's answer"
	)
	equal(
		status_of({ stopped_by = "hub" }),
		"explicit_stop=true stopped_by=hub user_closed=true",
		"stopped with hub_stop"
	)
	equal(status_of({ stopped_by = "user" }), "stopped_by=user user_closed=true", "closed by the user")
	equal(status_of({ stopped_by = "rex" }), "stopped_by=rex user_closed=false", "ended with Rex")
	local two = { runs = { { id = "pi-1", block_id = "b7" }, { id = "pi-2", block_id = "b8" } } }
	local all = hub(actions.hub_status, from, {}, says(two), "status --json --session s1")
	equal(#all.runs .. " " .. all.runs[2].child_block_id, "2 b8", "the session's runs")
	hub(actions.hub_status, from, { parent = "b9" }, says(two), "status --json --parent b9")
	equal(#hub(actions.hub_status, {}, {}, says({}), "status --json").runs, 0, "no runs")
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
print("test_hub_actions: " .. #names .. " passed")
