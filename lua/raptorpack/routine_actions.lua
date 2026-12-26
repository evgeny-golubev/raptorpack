-- The routines' palette actions, defined when actions.lua loads this file. The
-- daemon performs them too, for the panels.
local cli = require("extensions.raptorpack.cli")
local format = require("extensions.raptorpack.format")
local session = require("extensions.raptorpack.session")

-- Below the hour that the daemon gives a whole action, so that it still gets the reason.
local ASK_TIMEOUT = 590

local AGENTS = { "claude", "codex", "agy", "pi", "opencode", "cursor" }
local MODES = {
	{ id = "oneshot", title = "Oneshot", subtitle = "Does the task and ends" },
	{ id = "interactive", title = "Interactive", subtitle = "Asks an agent that stays open" },
}
local WHOM = {
	{
		id = "existing",
		title = "An existing agent",
		subtitle = "Asks one of this kind that is in the tab. Without one there it starts a new one",
	},
	{
		id = "new",
		title = "A new agent each time",
		subtitle = "Each start leaves another agent open, until you close it",
	},
}
local TIMES = {
	{ id = "hand", title = "By hand", subtitle = "Starts only when you run it" },
	{ id = "daily", title = "Every day" },
	{ id = "weekdays", title = "Weekdays", subtitle = "Monday to Friday" },
	{ id = "weekly", title = "Weekly", subtitle = "On one day of the week" },
	{ id = "once", title = "Once", subtitle = "At one date and time" },
	{ id = "cron", title = "Cron line", subtitle = "Five fields: minute, hour, day, month and weekday" },
}
local WEEK = {
	{ id = "1", title = "Monday" },
	{ id = "2", title = "Tuesday" },
	{ id = "3", title = "Wednesday" },
	{ id = "4", title = "Thursday" },
	{ id = "5", title = "Friday" },
	{ id = "6", title = "Saturday" },
	{ id = "0", title = "Sunday" },
}

--- What the binary said, without the command's name.
local function reason_in(err)
	local line = err:match("[^\n]+") or err
	return line:match("^raptorpack routine %l+: (.+)$") or line
end

--- Runs `raptorpack routine` and returns why it failed, or nil.
local function refusal(argv, opts)
	local ok, err = cli.run(argv, opts)
	return not ok and reason_in(err) or nil
end

local function read_json(argv)
	local answer, err = cli.json(argv)
	return answer or error(reason_in(err), 0)
end

local function titled(title, why)
	return title .. (why and (title:find("?", 1, true) and " " or ": ") .. why or "")
end

--- Each question gives the answer, or nil and what the action then returns.
local function pick(title, items, why, more)
	local question = { title = titled(title, why), items = items, timeout = ASK_TIMEOUT }
	for name, value in pairs(more or {}) do
		question[name] = value
	end
	local choice, reason, detail = rex.ui.pick(question)
	if choice == nil then
		return nil, { reason = reason, detail = detail }
	end
	return choice
end

local function input(title, placeholder, value, why)
	local text, reason, detail = rex.ui.input({
		title = titled(title, why),
		placeholder = placeholder,
		value = value,
		timeout = ASK_TIMEOUT,
	})
	if text == nil then
		return nil, { reason = reason, detail = detail }
	end
	return text
end

--- Asks again until `save` takes the answer: it returns why not, for the title.
local function settle(ask, save)
	local why, wrong
	while true do
		local answer, none = ask(why, wrong)
		if answer == nil then
			return nil, none
		end
		why, wrong = save(answer), answer
		if not why then
			return answer
		end
	end
end

local function ask_text(title, placeholder, value, save)
	return settle(function(why, wrong)
		return input(title, placeholder, wrong or value, why)
	end, save)
end

local function short_path(path)
	return format.short_path(path, os.getenv("HOME"))
end

local function full_path(text)
	text = text:match("^%s*(.-)%s*$")
	local home = os.getenv("HOME") or ""
	if home ~= "" and (text == "~" or text:sub(1, 2) == "~/") then
		return home .. text:sub(2)
	end
	return text
end

local function ask_folder(ctx, save)
	local items = {}
	local argv = { "routine", "folders" }
	if ctx.block_id then
		argv = { "routine", "folders", "--block", ctx.block_id }
	end
	for _, folder in ipairs(read_json(argv).folders) do
		items[#items + 1] = { id = folder, title = short_path(folder), icon = "folder" }
	end
	return settle(function(why, wrong)
		local choice, none = pick("Routine folder", items, why, {
			placeholder = "Filter, or type a path",
			value = wrong and short_path(wrong),
			allow_other = true,
		})
		return type(choice) == "table" and full_path(choice.text) or choice, none
	end, function(folder)
		-- The binary runs in / and would take it from there.
		if folder:sub(1, 1) ~= "/" then
			return "give a full path, such as ~/src/shop"
		end
		return save(folder)
	end)
end

--- `value` is the prompt until now. The field has one line, so one with more would
--- lose its line ends there.
local function ask_prompt(value, save)
	local placeholder = "What should the agent do?"
	if value and value:find("\n") then
		value, placeholder = nil, "Replaces the whole prompt, which has several lines"
	end
	return ask_text("Routine prompt", placeholder, value, save)
end

local function ask_agent(save)
	return settle(function(why)
		return pick("Routine agent", AGENTS, why)
	end, save)
end

--- `save` gets the mode, and whether an existing agent is asked.
local function ask_mode(save)
	local mode, none = settle(function(why)
		return pick("Routine mode", MODES, why)
	end, function(mode)
		return mode == "oneshot" and save(mode, false) or nil
	end)
	if mode ~= "interactive" then
		return mode, none
	end
	return settle(function(why)
		return pick("Which agent should the routine ask?", WHOM, why)
	end, function(whom)
		return save(mode, whom == "existing")
	end)
end

--- `save` gets the schedule for the binary.
local function ask_schedule(save)
	local kind, none = settle(function(why)
		return pick("Routine schedule", TIMES, why)
	end, function(kind)
		return kind == "hand" and save("") or nil
	end)
	if kind == nil or kind == "hand" then
		return kind, none
	end

	local days = ({ daily = "*", weekdays = "1-5" })[kind]
	if kind == "weekly" then
		days, none = pick("Day of the week", WEEK)
		if days == nil then
			return nil, none
		end
	end
	if days then
		return ask_text("Time of day", "Such as 09:00", nil, function(text)
			local hour, minute = text:match("^%s*(%d%d?):(%d%d)%s*$")
			hour, minute = tonumber(hour), tonumber(minute)
			if not hour or hour > 23 or minute > 59 then
				return ('"%s" isn\'t a time such as 09:00'):format(text)
			end
			return save(("%d %d * * %s"):format(minute, hour, days))
		end)
	end
	local title, placeholder, value = "Cron line", "Such as 0 9 * * 1-5", nil
	if kind == "once" then
		title, placeholder = "Date and time", "YYYY-MM-DD HH:MM"
		value = os.date("%Y-%m-%d 09:00", os.time() + 24 * 60 * 60)
	end
	return ask_text(title, placeholder, value, function(text)
		-- The binary takes either one, and nothing for a start by hand.
		local _, fields = text:gsub("%S+", "")
		if kind == "once" and fields ~= 2 then
			return "give a date and a time, such as " .. value
		elseif kind == "cron" and fields ~= 5 then
			return "give five fields, such as 0 9 * * 1-5"
		end
		return save(text)
	end)
end

--- Ends the options, so that the user's words are never taken for one.
local function add_words(argv, name, prompt)
	argv[#argv + 1] = "--"
	argv[#argv + 1] = name
	-- A lone - would mean standard input.
	argv[#argv + 1] = prompt == "-" and " -" or prompt
	return argv
end

local function add(ctx)
	-- With values that the binary takes, until the user has given theirs.
	local new = { folder = "/", prompt = "-", agent = AGENTS[1], mode = "oneshot" }
	local label = session.view(ctx).label or ""
	local function add_it(option)
		local argv = { "routine", "add", option, "--session", label }
		for _, name in ipairs({ "folder", "agent", "mode", "schedule" }) do
			if new[name] then
				argv[#argv + 1] = "--" .. name
				argv[#argv + 1] = new[name]
			end
		end
		if new.existing then
			argv[#argv + 1] = "--existing"
		end
		return refusal(add_words(argv, new.name, new.prompt))
	end
	local function checked(name)
		return function(value)
			new[name] = value
			return add_it("--check")
		end
	end

	local answer, none = ask_text("Routine name", "Such as nightly review", nil, checked("name"))
	if answer ~= nil then
		answer, none = ask_folder(ctx, checked("folder"))
	end
	if answer ~= nil then
		answer, none = ask_prompt(nil, checked("prompt"))
	end
	if answer ~= nil then
		answer, none = ask_agent(checked("agent"))
	end
	if answer ~= nil then
		answer, none = ask_mode(function(mode, existing)
			new.mode, new.existing = mode, existing
		end)
	end
	if answer ~= nil then
		_, none = ask_schedule(function(schedule)
			new.schedule = schedule
			return add_it("--on")
		end)
	end
	return none
end

--- The start of a text, on one line.
local function start_of(text)
	text = text:gsub("%s+", " ")
	local start = text:match("^" .. ("[%z\1-\127\194-\244][\128-\191]*"):rep(60))
	return start and start ~= text and start .. "…" or text
end

local function pick_routine(title)
	local items = {}
	for _, r in ipairs(read_json({ "routine", "list", "--json" }).routines) do
		items[#items + 1] = {
			id = r.name,
			title = r.name,
			subtitle = r.agent .. " in " .. short_path(r.folder),
			detail = r.enabled and "on" or "off",
		}
	end
	if #items == 0 then
		error("there are no routines yet: add one with RaptorPack: Add Routine…", 0)
	end
	return pick(title, items)
end

--- A part that is typed, from the routine's `field`.
local function typed(id, title, field, placeholder)
	local function shown(r)
		return tostring(r[field])
	end
	return {
		id = id,
		title = title,
		shown = shown,
		ask = function(_, r, change)
			return ask_text("Routine " .. id, placeholder, shown(r), function(text)
				return change("--" .. id, id == "limit" and text == "" and "0" or text)
			end)
		end,
	}
end

-- What Edit offers.
local PARTS = {
	{
		id = "schedule",
		title = "Schedule",
		shown = function(r)
			return r.schedule ~= "" and r.schedule or "by hand"
		end,
		ask = function(_, _, change)
			return ask_schedule(function(schedule)
				return change("--schedule", schedule)
			end)
		end,
	},
	{
		id = "prompt",
		title = "Prompt",
		shown = function(r)
			return start_of(r.prompt)
		end,
		ask = function(_, r, change)
			return ask_prompt(r.prompt, function(prompt)
				return change(nil, nil, prompt)
			end)
		end,
	},
	{
		id = "folder",
		title = "Folder",
		shown = function(r)
			return short_path(r.folder)
		end,
		ask = function(ctx, _, change)
			return ask_folder(ctx, function(folder)
				return change("--folder", folder)
			end)
		end,
	},
	{
		id = "agent",
		title = "Agent",
		shown = function(r)
			return r.agent
		end,
		ask = function(_, _, change)
			return ask_agent(function(agent)
				return change("--agent", agent)
			end)
		end,
	},
	{
		id = "mode",
		title = "Mode",
		shown = function(r)
			return r.mode == "oneshot" and r.mode or r.mode .. (r.existing and ", existing agent" or ", new agent")
		end,
		ask = function(_, _, change)
			return ask_mode(function(mode, existing)
				return change("--mode", mode, nil, existing)
			end)
		end,
	},
	typed("model", "Model", "model", "The agent's own name for it. Empty for the usual one"),
	typed("session", "Session", "session", "The session of Rex to run in"),
	typed("tab", "Tab", "tab_name", "Its name. Empty for one that is called as the folder or has an agent there"),
	typed("limit", "Limit", "limit", "Seconds for a oneshot. 0 for the usual 600"),
}

local function edit(ctx, args)
	local name, none = args.name, nil
	if not name then
		name, none = pick_routine("Edit which routine?")
		if name == nil then
			return none
		end
	end
	local routine = read_json({ "routine", "show", "--json", "--", name })
	local items, parts = {}, {}
	for _, part in ipairs(PARTS) do
		items[#items + 1] = { id = part.id, title = part.title, subtitle = part.shown(routine) }
		parts[part.id] = part
	end
	local what
	what, none = pick("Change what in " .. name .. "?", items)
	if what == nil then
		return none
	end
	--- `prompt` is nil for no change, as `existing`.
	local function change(option, value, prompt, existing)
		local argv = { "routine", "edit" }
		if option then
			argv[#argv + 1] = option
			argv[#argv + 1] = value
		end
		if existing ~= nil then
			argv[#argv + 1] = "--existing=" .. tostring(existing)
		end
		if option == "--agent" and value ~= routine.agent and routine.model ~= "" then
			argv[#argv + 1] = "--model" -- another agent doesn't know it
			argv[#argv + 1] = ""
		end
		return refusal(add_words(argv, name, prompt))
	end
	_, none = parts[what].ask(ctx, routine, change)
	return none
end

--- Gives the daemon what the user chose from its list.
local function choose(title, items)
	local choice, none = pick(title, items)
	return choice == nil and none or { choice = choice }
end

--- With a list, the daemon asks about an agent's new routine. Else it always asks
--- which one, since an agent can perform an action too.
local function run(ctx, args)
	if args.items then
		return choose(args.title or "Run this routine?", args.items)
	end
	local name, none = pick_routine("Run which routine?")
	if name == nil then
		return none
	end
	local why = refusal(
		{ "routine", "ask", "run", "--block", session.pane(ctx), "--", name },
		{ timeout = cli.ACTION_TIMEOUT }
	)
	return why and error(why, 0) or nil
end

local function delete(_, args)
	local name, none = args.name, nil
	if not name then
		name, none = pick_routine("Delete which routine?")
		if name == nil then
			return none
		end
	end
	_, none = settle(function(why)
		return pick("Delete " .. name .. "?", {
			{ id = "delete", title = "Delete", subtitle = "With its runs and their answers" },
			{ id = "keep", title = "Keep" },
		}, why)
	end, function(answer)
		return answer == "delete" and refusal({ "routine", "delete", "--", name }) or nil
	end)
	return none
end

for _, action in ipairs({
	{
		name = "raptorpack_routine_add",
		title = "RaptorPack: Add Routine…",
		about = "Saves a task for an agent, which starts on a schedule or by hand.",
		run = add,
	},
	{
		name = "raptorpack_routine_edit",
		title = "RaptorPack: Edit Routine…",
		about = "Changes one thing of a routine.",
		args = { name = "string?" },
		run = edit,
	},
	{
		name = "raptorpack_routine_run",
		title = "RaptorPack: Run Routine…",
		about = "Starts a routine now, also one that is off.",
		args = { title = "string?", items = "array?" },
		run = run,
	},
	{
		name = "raptorpack_routine_delete",
		title = "RaptorPack: Delete Routine…",
		about = "Deletes a routine with its runs.",
		args = { name = "string?" },
		run = delete,
	},
}) do
	rex.action({
		name = action.name,
		title = action.title,
		description = action.about,
		category = "RaptorPack",
		args = action.args,
		run = function(ctx, args)
			return action.run(ctx, args or {})
		end,
	})
end

-- The daemon performs it with its list. Rex has no way to keep an action out of the
-- palette, so a person can pick it there, without a list: the daemon then asks as well.
rex.action({
	name = "raptorpack_routines_missed",
	title = "RaptorPack: Missed Routines",
	description = "Runs or skips the starts that were missed while the Mac slept or Rex was closed.",
	category = "RaptorPack",
	args = { items = "array?" },
	run = function(ctx, args)
		if not (args and args.items) then
			local why = refusal({ "routine", "ask", "missed", "--block", session.pane(ctx) })
			return why and error(why, 0) or nil
		end
		return choose("Missed routines", args.items)
	end,
})
