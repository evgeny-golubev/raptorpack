-- Installed by `raptorpack setup`, and loaded by the marked block in init.lua.
local M = {}

-- Into raptorpack's own log, since rex.log does nothing while a config loads.
local function log_error(message, err)
	local state = (os.getenv("HOME") or "") .. "/.local/state/raptorpack"
	local own = os.getenv("RAPTORPACK_HOME")
	if own and own ~= "" then
		state = own .. "/state"
	end
	local file = io.open(state .. "/raptorpack.log", "a")
	if file then
		local detail = tostring(err):gsub("%s+", " ")
		file:write(string.format("%s level=ERROR msg=%q err=%q\n", os.date("!time=%Y-%m-%dT%H:%M:%SZ"), message, detail))
		file:close()
	end
end

--- The action's session as Rex has it now.
local function session_view(ctx)
	local answer, err = rex.session.view({ session_id = ctx.session_id })
	if not answer then
		error("raptorpack: " .. tostring(err), 0)
	end
	return answer.view or answer
end

--- The tab the action runs in: the focused pane's, or the active one.
local function current_tab(ctx)
	local view = session_view(ctx)
	local active
	for _, window in ipairs(view.windows or {}) do
		for _, layer in ipairs(window.layers or {}) do
			for _, block in ipairs(layer.blocks or {}) do
				if ctx.block_id and block.block_id == ctx.block_id then
					return window.window_id
				end
			end
		end
		if window.window_id == view.active_window_id then
			active = window.window_id
		end
	end
	return active or error("raptorpack: no tab to open in", 0)
end

local function define_doctor(bin)
	rex.action({
		name = "raptorpack_doctor",
		title = "raptorpack: Doctor",
		description = "Checks raptorpack's installation and says how to fix it.",
		category = "raptorpack",
		run = function(ctx)
			local opened, err = rex.session.new_layer({
				session_id = ctx.session_id,
				window_id = current_tab(ctx),
				bounds = { 0.15, 0.1, 0.7, 0.7 },
				focus = true,
				layout = {
					block = {
						flavor = "com.superlogical.terminal.shell",
						label = "raptorpack: Doctor",
						options = { command = { bin, "doctor", "--wait" } },
					},
				},
			})
			if not opened then
				error("raptorpack: " .. tostring(err), 0)
			end
		end,
	})
end

--- Runs the binary. Its time limit is below the 30 seconds that Rex gives an action.
local function exec(argv, timeout)
	local ran, result, err = pcall(rex.exec, argv, { timeout = timeout or 25 })
	if not ran then
		error("raptorpack: " .. tostring(result), 0)
	end
	if not result then
		error("raptorpack: " .. tostring(err), 0)
	end
	return result
end

--- Runs the binary and returns the line it prints.
local function run(argv)
	local result = exec(argv)
	if not result.ok then
		error((result.stderr or ""):match("[^\n]+") or "raptorpack: no answer", 0)
	end
	return (result.stdout or ""):match("[^\n]*")
end

--- Runs a command about the tab that `from` names by its session and pane.
local function run_in_tab(argv, from)
	for flag, id in pairs({ ["--session"] = from.session_id, ["--block"] = from.block_id }) do
		argv[#argv + 1] = flag
		argv[#argv + 1] = id
	end
	return run(argv)
end

local function can_ask(ctx)
	return ctx.origin == "key" or ctx.origin == "palette"
end

--- The run of an auto-show action for `bin command auto-show`. Without `on` it
--- asks, when someone is there to answer.
local function auto_show_run(bin, command, title, on_subtitle, off_subtitle)
	return function(ctx, args)
		local on = args and args.on
		if on == nil then
			if not can_ask(ctx) then
				error(title .. ": pass on=true or on=false", 0)
			end
			local current = run({ bin, command, "auto-show" })
			local answer, reason = rex.ui.pick({
				title = title,
				items = {
					{ id = "on", title = "On", subtitle = on_subtitle, detail = current == "on" and "current" or nil },
					{ id = "off", title = "Off", subtitle = off_subtitle, detail = current == "off" and "current" or nil },
				},
			})
			if not answer then
				return reason
			end
			on = answer == "on"
		end
		return { auto_show = run({ bin, command, "auto-show", on and "on" or "off" }) == "on" }
	end
end

local function define_sidecar(bin, v1_actions)
	local function toggle(ctx)
		return run_in_tab({ bin, "sidecar", "toggle" }, ctx)
	end

	local auto_show = auto_show_run(bin, "sidecar", "Sidecar Auto-Show",
		"Open a sidecar in every tab with a coding agent", "Open one only with Toggle Sidecar")

	local about = "Turns on or off opening a sidecar in every tab with a coding agent."
	rex.action({
		name = "raptorpack_sidecar_toggle",
		title = "raptorpack: Toggle Sidecar",
		description = "Opens or closes the tab's sidecar.",
		category = "raptorpack",
		run = toggle,
	})
	rex.action({
		name = "raptorpack_sidecar_auto_show",
		title = "raptorpack: Sidecar Auto-Show",
		description = about,
		category = "raptorpack",
		args = { on = "boolean?" },
		run = auto_show,
	})
	if v1_actions then
		rex.action({ name = "rex_sidecar_toggle", title = "Toggle Sidecar Pane", category = "Claude Code", run = toggle })
		rex.action({
			name = "rex_sidecar_auto_show",
			title = "Sidecar Pane Auto-Show",
			description = about,
			category = "Claude Code",
			args = { on = "boolean?" },
			run = auto_show,
		})
	end
end

local function define_pond(bin)
	rex.action({
		name = "raptorpack_pond_toggle",
		title = "raptorpack: Toggle Crabs Pane",
		description = "Opens or closes the tab's crabs pane.",
		category = "raptorpack",
		run = function(ctx)
			return run_in_tab({ bin, "strip", "toggle", "pond" }, ctx)
		end,
	})
	rex.action({
		name = "raptorpack_pond_auto_show",
		title = "raptorpack: Crabs Pane Auto-Show",
		description = "Turns on or off opening the crabs pane in every tab with an agent.",
		category = "raptorpack",
		args = { on = "boolean?" },
		run = auto_show_run(bin, "strip", "Crabs Pane Auto-Show",
			"Open the crabs pane in every tab with an agent", "Open it only with Toggle Crabs Pane"),
	})
end

--- The daemon opens these floats.
local function define_floats(bin, v1_actions)
	rex.action({
		name = "raptorpack_settings",
		title = "raptorpack: Settings",
		description = "Opens the settings: when sidecars open, their width and their plugins.",
		category = "raptorpack",
		run = function(ctx)
			run_in_tab({ bin, "settings" }, ctx)
		end,
	})
	local about = "Installs leaf with Homebrew, which shows diffs, Markdown, pictures and documents better."
	local function install_leaf(ctx, args)
		-- Not mixed, since the pane of ctx would win over the session of args.
		local named = args and (args.session_id or args.block_id)
		run_in_tab({ bin, "install-leaf" }, named and args or ctx)
	end
	rex.action({
		name = "raptorpack_install_leaf",
		title = "raptorpack: Install leaf",
		description = about,
		category = "raptorpack",
		run = install_leaf,
	})
	if v1_actions then
		rex.action({
			name = "rex_sidecar_leaf_install",
			title = "Rex View: Install leaf",
			description = about,
			category = "Claude Code",
			args = { session_id = "string?", block_id = "string?" },
			run = install_leaf,
		})
	end
end

--- The action's pane, else a pane of tab `tab` or of the active tab. A tiled one,
--- so that it's never the Dashboard's own float.
local function pane_in_tab(ctx, tab)
	if not tab and ctx.block_id then
		return ctx.block_id
	end
	local view = session_view(ctx)
	tab = tab or view.active_window_id
	for _, window in ipairs(view.windows or {}) do
		for _, layer in ipairs(window.window_id == tab and window.layers or {}) do
			local first = (layer.blocks or {})[1]
			if first and layer.kind == "tiled" then
				return first.block_id
			end
		end
	end
	error("raptorpack: no tab " .. (tab and tab .. " " or "") .. "to open in", 0)
end

--- The daemon opens the Dashboard by a pane, on that pane's tab.
local function define_dashboard(bin, v1_actions)
	local about = "Shows every coding agent in Rex, the ones that need you first, and goes to the one you pick."
	local function open(ctx, place, tab)
		local argv = { bin, "dashboard" }
		if place then
			argv[#argv + 1] = place
		end
		argv[#argv + 1] = "--for"
		argv[#argv + 1] = pane_in_tab(ctx, tab)
		run(argv)
	end
	rex.action({
		name = "raptorpack_dashboard",
		title = "raptorpack: Agent Dashboard",
		description = about,
		category = "raptorpack",
		run = function(ctx)
			open(ctx)
		end,
	})
	rex.action({
		name = "raptorpack_dashboard_tab",
		title = "raptorpack: Agent Dashboard in a Tab",
		description = about,
		category = "raptorpack",
		run = function(ctx)
			open(ctx, "--tab")
		end,
	})
	if v1_actions then
		rex.action({
			name = "rex_sidecar_dashboard",
			title = "Agent Dashboard",
			description = about,
			category = "Claude Code",
			args = { workspace = "string?" },
			run = function(ctx, args)
				open(ctx, nil, args and args.workspace)
			end,
		})
		rex.bind("cmd+ctrl+alt+shift+d", "rex_sidecar_dashboard")
	end
end

--- Runs a Hub command and returns its JSON.
local function run_hub(argv, timeout)
	local result = exec(argv, timeout)
	-- With 3 the run failed or waits for the user, and with 4 it isn't done yet.
	local printed = result.ok or result.code == 3 or result.code == 4
	local answer = printed and rex.json.decode(result.stdout or "")
	if not answer then
		-- The reason can come after the lines that a new run prints.
		local stderr = result.stderr or ""
		local reason = ("\n" .. stderr):match("\n(raptorpack hub %l+: [^\n]+)")
		error(reason or stderr:match("%S.*") or "raptorpack: no answer", 0)
	end
	return answer
end

local function add_option(argv, flag, value)
	if value ~= nil then
		argv[#argv + 1] = flag
		argv[#argv + 1] = value
	end
end

--- Ends the options, so that none of `words` is taken for one.
local function add_words(argv, ...)
	argv[#argv + 1] = "--"
	for _, word in ipairs({ ... }) do
		-- A lone - would mean standard input.
		argv[#argv + 1] = word == "-" and " -" or word
	end
end

--- The binary takes only whole numbers from 1.
local function whole(number)
	return number and string.format("%d", math.max(1, math.floor(number)))
end

local function fields(answer, names)
	local result = {}
	for name in names:gmatch("%S+") do
		result[name] = answer[name]
	end
	return result
end

--- What was asked for in the palette, or nil when the user closed it.
local function answered(value, reason)
	if value == nil and reason ~= "cancelled" and reason ~= "timeout" then
		error("Hub: the palette gave no answer: " .. tostring(reason), 0)
	end
	return value
end

local function pick_run(title, runs)
	if #runs == 0 then
		error("Hub: there is no open agent for this in the session", 0)
	end
	local items = {}
	for i = #runs, 1, -1 do
		local task = (runs[i].task or ""):gsub("%s+", " ")
		local start = task:match("^" .. ("[%z\1-\127\194-\244][\128-\191]*"):rep(60))
		items[#items + 1] = {
			id = runs[i].id,
			title = runs[i].chat_name or runs[i].agent,
			subtitle = start and start ~= task and start .. "…" or task,
			detail = runs[i].agent_state or runs[i].status,
		}
	end
	return answered(rex.ui.pick({ title = title, items = items }))
end

--- A run with the names that 1.x has for its fields too.
local function with_v1_names(record)
	record.child_block_id = record.block_id
	record.placement = record.dock_side and "docked"
	if record.stopped_by then
		record.user_closed = record.stopped_by ~= "rex"
		record.explicit_stop = record.stopped_by == "hub" or nil
	end
	return record
end

local function define_hub(bin, v1_actions)
	local function open_runs(ctx, fits)
		local argv, open = { bin, "hub", "status", "--json" }, {}
		add_option(argv, "--session", ctx.session_id)
		for _, r in ipairs(run_hub(argv).runs or {}) do
			-- Without Rex the daemon can't tell, and leaves layer_state out.
			if r.layer_state and r.layer_state ~= "closed" and (not fits or fits(r)) then
				open[#open + 1] = r
			end
		end
		return open
	end

	--- The ID in args. Without one a key or the palette asks for a run that `fits`.
	local function run_id(ctx, args, title, fits)
		if args.id == nil and can_ask(ctx) then
			return pick_run(title, open_runs(ctx, fits))
		end
		return args.id or error("Hub: pass the run's id", 0)
	end

	local function run_agent(ctx, args)
		local asks = can_ask(ctx)
		local agent, task = args.agent, args.task
		if agent == nil and asks then
			agent = answered(rex.ui.pick({
				title = "Hub: Run which agent?",
				items = { "claude", "codex", "agy", "pi", "opencode", "cursor" },
			}))
			if agent == nil then
				return nil
			end
		end
		if agent == nil then
			error("Hub: pass the agent to run, such as agent=codex", 0)
		end
		if args.cwd and args.cwd:sub(1, 1) ~= "/" then
			error("Hub: cwd must be the full path of a folder", 0)
		end
		if args.timeout and args.timeout <= 0 then
			error("Hub: timeout must be more than 0 seconds", 0)
		end
		if task == nil and asks then
			task = answered(rex.ui.input({ title = "Hub: Task for " .. agent, placeholder = "What should the agent do?" }))
			if task == nil then
				return nil
			end
		end

		-- The float of a oneshot closes with its answer, which nobody would see after a key.
		local mode = args.mode or (asks and "interactive" or "oneshot")
		local wait = args.wait
		if wait == nil then
			wait = not asks
		end
		local argv = { bin, "hub", "run", "--json", "--mode", mode }
		-- Not mixed, as the daemon looks for the parent only in the session.
		local session, parent = args.session, args.parent
		if session == nil and parent == nil then
			session, parent = ctx.session_id, ctx.block_id
		end
		add_option(argv, "--session", session)
		add_option(argv, "--parent", parent)
		add_option(argv, "--cwd", args.cwd)
		add_option(argv, "--model", args.model)
		add_option(argv, "--args", args.args)
		add_option(argv, "--timeout", whole(args.timeout))
		if args.readonly then
			argv[#argv + 1] = "--readonly"
		end
		if args.announce == false then
			add_option(argv, "--announce", "false")
		end
		if wait and mode == "oneshot" then
			-- After it the binary can take 3 more seconds, for the end of a stopped run's answer.
			add_option(argv, "--wait", "22")
		end
		add_words(argv, agent, task or "")
		return fields(run_hub(argv, 28), "id agent mode status layer_id block_id chat_name note exit_code output")
	end

	local function send(ctx, args)
		local id = run_id(ctx, args, "Hub: Send to which agent?", function(r)
			return r.mode ~= "oneshot"
		end)
		if id == nil then
			return nil
		end
		local message = args.message
		if message == nil and can_ask(ctx) then
			message = answered(rex.ui.input({ title = "Hub: Message to " .. id }))
			if message == nil then
				return nil
			end
		end
		if message == nil then
			error("Hub: pass the message", 0)
		end
		local argv = { bin, "hub", "send", "--json" }
		add_words(argv, id, message)
		return fields(run_hub(argv), "id sent status")
	end

	local function read(_, args)
		if args.lines and args.lines <= 0 then
			error("Hub: lines must be from 1", 0)
		end
		local argv = { bin, "hub", "read", "--json" }
		add_option(argv, "--lines", whole(args.lines))
		add_words(argv, args.id)
		return fields(run_hub(argv), "id agent mode status layer_state exit_code output result_file")
	end

	local function status(ctx, args)
		local argv = { bin, "hub", "status", "--json" }
		if args.id then
			add_words(argv, args.id)
			return with_v1_names(run_hub(argv))
		end
		if args.parent then
			add_option(argv, "--parent", args.parent)
		else
			add_option(argv, "--session", ctx.session_id)
		end
		local runs = run_hub(argv).runs or {}
		for _, r in ipairs(runs) do
			with_v1_names(r)
		end
		return { runs = runs }
	end

	local function toggle(ctx, args)
		local id = args.id
		if id == nil and can_ask(ctx) then
			local runs = open_runs(ctx)
			if #runs > 1 then
				id = pick_run("Hub: Show which agent?", runs)
				if id == nil then
					return nil
				end
			end
		end
		local argv = { bin, "hub", "toggle", "--json" }
		if args.open then
			argv[#argv + 1] = "--open"
		end
		if id then
			add_words(argv, id)
		else -- the newest
			add_option(argv, "--session", ctx.session_id)
		end
		return fields(run_hub(argv), "id layer_state")
	end

	local function show(ctx, args)
		return toggle(ctx, { id = args.id, open = true })
	end

	local function stop(ctx, args)
		local id = run_id(ctx, args, "Hub: Stop which agent?")
		if id == nil then
			return nil
		end
		local argv = { bin, "hub", "stop", "--json" }
		add_words(argv, id)
		return fields(run_hub(argv), "id status layer_state")
	end

	local function dock(ctx, args)
		if args.ratio and args.ratio <= 0 then
			error("Hub: ratio must be from 1 to 99", 0)
		end
		local id = run_id(ctx, args, "Hub: Dock which agent?", function(r)
			return r.layer_state ~= "docked"
		end)
		if id == nil then
			return nil
		end
		local argv = { bin, "hub", "dock", "--json" }
		add_option(argv, "--side", args.side)
		add_option(argv, "--ratio", whole(args.ratio))
		add_words(argv, id)
		return fields(run_hub(argv), "id layer_state anchor_block_id")
	end

	local function float(ctx, args)
		local id = run_id(ctx, args, "Hub: Float which agent?", function(r)
			return r.layer_state == "docked"
		end)
		if id == nil then
			return nil
		end
		local argv = { bin, "hub", "float", "--json" }
		add_words(argv, id)
		return fields(run_hub(argv), "id layer_state layer_id")
	end

	for _, action in ipairs({
		{
			name = "raptorpack_hub_run",
			title = "raptorpack: Hub Run Agent",
			v1_name = "hub_run",
			v1_title = "Hub: Run Agent",
			about = "Starts another agent in a minimized float of this tab.",
			args = {
				agent = "string?",
				task = "string?",
				mode = "string?",
				cwd = "string?",
				model = "string?",
				args = "string?",
				wait = "boolean?",
				timeout = "number?",
				parent = "string?",
				session = "string?",
				readonly = "boolean?",
				announce = "boolean?",
			},
			run = run_agent,
		},
		{
			name = "raptorpack_hub_send",
			title = "raptorpack: Hub Send Message",
			v1_name = "hub_send",
			v1_title = "Hub: Send Message to Agent",
			about = "Types a message into the pane of an interactive Hub agent or a partner.",
			args = { id = "string?", message = "string?" },
			run = send,
		},
		{
			v1_name = "hub_read",
			v1_title = "Hub: Read Agent Output",
			about = "Gives a Hub agent's answer, or the end of its screen.",
			args = { id = "string", lines = "number?" },
			run = read,
		},
		{
			v1_name = "hub_status",
			v1_title = "Hub: Agent Status",
			about = "Gives one Hub run, or the session's runs.",
			args = { id = "string?", parent = "string?" },
			run = status,
		},
		{
			name = "raptorpack_hub_show",
			title = "raptorpack: Hub Show Agent",
			about = "Shows a Hub agent's float, or goes to its split.",
			args = { id = "string?" },
			run = show,
		},
		{
			v1_name = "hub_toggle",
			v1_title = "Hub: Toggle Delegated Agent",
			about = "Shows or minimizes a Hub agent's float, or goes to its split.",
			args = { id = "string?", open = "boolean?" },
			run = toggle,
		},
		{
			name = "raptorpack_hub_stop",
			title = "raptorpack: Hub Stop Agent",
			v1_name = "hub_stop",
			v1_title = "Hub: Stop Delegated Agent",
			about = "Ends a Hub agent and closes its pane.",
			args = { id = "string?" },
			run = stop,
		},
		{
			name = "raptorpack_hub_dock",
			title = "raptorpack: Hub Dock Agent",
			v1_name = "hub_dock",
			v1_title = "Hub: Dock Agent in a Split",
			about = "Moves a Hub agent's float into a split beside the pane that opened it.",
			args = { id = "string?", side = "string?", ratio = "number?" },
			run = dock,
		},
		{
			name = "raptorpack_hub_float",
			title = "raptorpack: Hub Float Agent",
			v1_name = "hub_float",
			v1_title = "Hub: Float Docked Agent",
			about = "Moves a docked Hub agent back into a minimized float.",
			args = { id = "string?" },
			run = float,
		},
	}) do
		-- A key or the palette can give no args.
		local function run(ctx, args)
			return action.run(ctx, args or {})
		end
		if action.name then
			rex.action({
				name = action.name,
				title = action.title,
				description = action.about,
				category = "raptorpack",
				args = action.args,
				run = run,
			})
		end
		if action.v1_name and v1_actions then
			rex.action({
				name = action.v1_name,
				title = action.v1_title,
				description = action.about,
				category = "Hub",
				args = action.args,
				run = run,
			})
		end
	end
	if v1_actions then
		rex.bind("cmd+ctrl+alt+shift+h>r", "hub_run")
		rex.bind("cmd+ctrl+alt+shift+h>s", "hub_send")
		rex.bind("cmd+ctrl+alt+shift+h>t", "hub_toggle")
		rex.bind("cmd+ctrl+alt+shift+h>x", "hub_stop")
	end
end

--- The tasks_* actions of 1.x, through the Tasks and Reminders plugins.
local function define_tasks(bin)
	local plugins = { google = "tasks", apple = "reminders" }
	-- Seconds for each run of the binary. Those of an action add up to less than
	-- Rex's 30, so that the action answers itself: the plugins that are on, two
	-- lookups and the change, or the plugins and two lists. A change gets more
	-- than the plugin's 15, so its own answer comes.
	local plugins_limit, lookup_limit, change_limit, list_limit = 2, 5, 16, 13

	--- Runs the binary and returns the JSON it prints. When it gave no reason, a
	--- change may have been made all the same, as it may have been cut off.
	local function run_json(argv, timeout, changes)
		local ran, result = pcall(exec, argv, timeout)
		local answer = ran and result.ok and rex.json.decode(result.stdout or "")
		if answer then
			return answer
		end
		local why = ran and (result.stderr or ""):match("[^\n]+")
		if why then
			error(why, 0)
		end
		why = ran and "raptorpack: no answer" or result
		if changes then
			why = why .. ". The action may have been done all the same"
		end
		error(why, 0)
	end

	--- Calls a plugin's action, with the arguments that are set.
	local function call(provider, action, args, timeout)
		local argv, keys = { bin, "plugin", "call", plugins[provider], action }, {}
		for key in pairs(args) do
			keys[#keys + 1] = key
		end
		table.sort(keys)
		for _, key in ipairs(keys) do
			argv[#argv + 1] = key .. "=" .. args[key]
		end
		return run_json(argv, timeout, action ~= "list")
	end

	--- `wanted` alone when given, else the providers whose plugin is on, Google first.
	local function sources(wanted)
		if wanted and wanted ~= "" then
			if not plugins[wanted] then
				error("A provider is google or apple, not " .. wanted, 0)
			end
			return { wanted }
		end
		local on, out = {}, {}
		for _, p in ipairs(run_json({ bin, "plugin", "list", "--json" }, plugins_limit).plugins or {}) do
			on[p.name] = p.enabled
		end
		for _, provider in ipairs({ "google", "apple" }) do
			if on[plugins[provider]] then
				out[#out + 1] = provider
			end
		end
		if #out == 0 then
			error("No task plugin is on: turn on Tasks or Reminders with `raptorpack setup`.", 0)
		end
		return out
	end

	--- The lists of each provider that answers, each with its provider, and the
	--- first error. A signed-out Google doesn't hide the Reminders tasks.
	local function all_lists(providers, timeout)
		local out, answered, first_error = {}, 0, nil
		for _, provider in ipairs(providers) do
			local ok, lists = pcall(call, provider, "list", {}, timeout)
			if ok then
				answered = answered + 1
				for _, list in ipairs(lists) do
					list.provider = provider
					out[#out + 1] = list
				end
			else
				first_error = first_error or lists
			end
		end
		if answered == 0 then
			error(first_error, 0)
		end
		return out, first_error
	end

	--- The provider with the list `list_id` or the open task `task_id`. When
	--- none has it, the error of one that didn't answer, which may have it.
	local function owner(providers, list_id, task_id)
		local lists, failed = all_lists(providers, lookup_limit)
		for _, list in ipairs(lists) do
			if list.id == list_id then
				return list.provider
			end
			for _, t in ipairs(list.tasks or {}) do
				if t.id == task_id then
					return list.provider
				end
			end
		end
		if failed then
			error(failed, 0)
		end
	end

	rex.action({
		name = "tasks_list",
		title = "Tasks: List Open Tasks",
		description = "Lists the open tasks of the Tasks and Reminders plugins that are on, each list with its provider.",
		category = "Tasks",
		args = { provider = "string?" },
		run = function(_, args)
			return (all_lists(sources(args and args.provider), list_limit))
		end,
	})

	rex.action({
		name = "tasks_add",
		title = "Tasks: Add Task",
		description = "Adds a task. The title starts with a rating, \"A. \", \"B. \" or \"C. \", and may end with an estimate, \"(30m)\". "
			.. "A due date is required. provider is google or apple; without it, the only one on, else the provider of list or parent, else Google Tasks.",
		category = "Tasks",
		args = { title = "string", due = "string", notes = "string?", list = "string?", parent = "string?", provider = "string?" },
		run = function(_, args)
			local candidates = sources(args.provider)
			local provider = #candidates == 1 and candidates[1]
			if not provider and (args.list or args.parent) then
				provider = owner(candidates, args.list, args.parent)
			end
			provider = provider or "google"
			if provider == "apple" and args.parent then
				error("Reminders has no steps: add the step as a task of its own.", 0)
			end
			local added = call(provider, "add", { title = args.title, due = args.due, notes = args.notes, list = args.list, parent = args.parent },
				change_limit)
			added.provider = provider
			return added
		end,
	})

	rex.action({
		name = "tasks_report_done",
		title = "Tasks: Report Task Done",
		description = "Reports a task done. The report waits in the Attention section of its task tab until the user confirms it with y or rejects it with n.",
		category = "Tasks",
		args = { id = "string", note = "string?", provider = "string?" },
		run = function(_, args)
			local candidates = sources(args.provider)
			local provider = #candidates == 1 and candidates[1] or owner(candidates, nil, args.id)
			if not provider then
				error("no open task with ID \"" .. args.id .. "\"", 0)
			end
			local reported = call(provider, "report_done", { id = args.id, note = args.note }, change_limit)
			reported.provider = provider
			return reported
		end,
	})
end

--- Starts the daemon and defines the actions. When a daemon already runs, the
--- new one exits by itself.
function M.setup(options)
	local started, err = rex.exec.start({ options.bin, "daemon" }, { cwd = "/", detach = true, stdout = false, stderr = false })
	if not started then
		log_error("the daemon can't be started", err)
	end
	define_doctor(options.bin)
	define_sidecar(options.bin, options.v1_actions)
	define_pond(options.bin)
	define_floats(options.bin, options.v1_actions)
	define_dashboard(options.bin, options.v1_actions)
	define_hub(options.bin, options.v1_actions)
	if options.v1_actions then
		define_tasks(options.bin)
	end
end

return M
