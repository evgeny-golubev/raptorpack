-- The Hub's palette actions and keys, defined when actions.lua loads this file.
-- The names under "Hub" are those of 1.x.
local cli = require("extensions.raptorpack.cli")

-- With 3 the run failed or waits for the user, and with 4 it isn't done yet.
local ANSWER_CODES = { 3, 4 }
-- A run waits 22 s for its answer, and the binary can take 3 more. Rex ends an
-- action after 30 s.
local RUN_TIMEOUT = 28

local function can_ask(ctx)
	return ctx.origin == "key" or ctx.origin == "palette"
end

--- Runs a Hub command and returns its JSON.
local function run_hub(argv, timeout)
	local answer, err = cli.json(argv, { timeout = timeout or cli.ACTION_TIMEOUT, codes = ANSWER_CODES })
	if not answer then
		-- The reason can come after the lines that a new run prints.
		error(("\n" .. err):match("\n(raptorpack hub %l+: [^\n]+)") or err, 0)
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

local function open_runs(ctx, fits)
	local argv, open = { "hub", "status", "--json" }, {}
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
	local argv = { "hub", "run", "--json", "--mode", mode }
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
		add_option(argv, "--wait", "22")
	end
	add_words(argv, agent, task or "")
	return fields(run_hub(argv, RUN_TIMEOUT), "id agent mode status layer_id block_id chat_name note exit_code output")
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
	local argv = { "hub", "send", "--json" }
	add_words(argv, id, message)
	return fields(run_hub(argv), "id sent status")
end

local function read(_, args)
	if args.lines and args.lines <= 0 then
		error("Hub: lines must be from 1", 0)
	end
	local argv = { "hub", "read", "--json" }
	add_option(argv, "--lines", whole(args.lines))
	add_words(argv, args.id)
	return fields(run_hub(argv), "id agent mode status layer_state exit_code output result_file")
end

local function status(ctx, args)
	local argv = { "hub", "status", "--json" }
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
	local argv = { "hub", "toggle", "--json" }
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
	local argv = { "hub", "stop", "--json" }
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
	local argv = { "hub", "dock", "--json" }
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
	local argv = { "hub", "float", "--json" }
	add_words(argv, id)
	return fields(run_hub(argv), "id layer_state layer_id")
end

for _, action in ipairs({
	{
		name = "raptorpack_hub_run",
		title = "RaptorPack: Hub Run Agent",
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
		title = "RaptorPack: Hub Send Message",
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
		title = "RaptorPack: Hub Show Agent",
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
		title = "RaptorPack: Hub Stop Agent",
		v1_name = "hub_stop",
		v1_title = "Hub: Stop Delegated Agent",
		about = "Ends a Hub agent and closes its pane.",
		args = { id = "string?" },
		run = stop,
	},
	{
		name = "raptorpack_hub_dock",
		title = "RaptorPack: Hub Dock Agent",
		v1_name = "hub_dock",
		v1_title = "Hub: Dock Agent in a Split",
		about = "Moves a Hub agent's float into a split beside the pane that opened it.",
		args = { id = "string?", side = "string?", ratio = "number?" },
		run = dock,
	},
	{
		name = "raptorpack_hub_float",
		title = "RaptorPack: Hub Float Agent",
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
			category = "RaptorPack",
			args = action.args,
			run = run,
		})
	end
	if action.v1_name then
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
rex.bind("cmd+ctrl+alt+shift+h>r", "hub_run")
rex.bind("cmd+ctrl+alt+shift+h>s", "hub_send")
rex.bind("cmd+ctrl+alt+shift+h>t", "hub_toggle")
rex.bind("cmd+ctrl+alt+shift+h>x", "hub_stop")
