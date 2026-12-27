-- The steps of a routine's setup: what each one takes, and the CLI's argv for
-- the answers. `values` has them by step id: an item's id, or the text.
local f = require("extensions.raptorpack.format")

local M = {}

local agents = { "claude", "codex", "agy", "pi", "opencode", "cursor" }
local modes = {
	{ id = "oneshot", title = "Oneshot", about = "does the task and ends" },
	{ id = "interactive", title = "Interactive", about = "asks an agent that stays open" },
}
local whom = {
	{ id = "existing", title = "An existing agent", about = "in the tab, or a new one without one there" },
	{ id = "new", title = "A new agent each time", about = "each stays open until you close it" },
}
local times = {
	{ id = "hand", title = "By hand", about = "starts only when you run it" },
	{ id = "daily", title = "Every day" },
	{ id = "weekdays", title = "Weekdays", about = "Monday to Friday" },
	{ id = "weekly", title = "Weekly", about = "on one day of the week" },
	{ id = "once", title = "Once", about = "at one date and time" },
	{ id = "cron", title = "Cron line", about = "minute, hour, day, month and weekday" },
}
local week = {
	{ id = "1", title = "Monday" },
	{ id = "2", title = "Tuesday" },
	{ id = "3", title = "Wednesday" },
	{ id = "4", title = "Thursday" },
	{ id = "5", title = "Friday" },
	{ id = "6", title = "Saturday" },
	{ id = "0", title = "Sunday" },
}
local cron_days = { daily = "*", weekdays = "1-5" }

for i, agent in ipairs(agents) do
	agents[i] = { id = agent, title = agent }
end

local function clock(text)
	local hour, minute = text:match("^%s*(%d%d?):(%d%d)%s*$")
	hour, minute = tonumber(hour), tonumber(minute)
	if hour and hour <= 23 and minute <= 59 then
		return hour, minute
	end
end

local function fields(text)
	return select(2, text:gsub("%S+", ""))
end

local function is(id, value)
	return function(values)
		return values[id] == value
	end
end

--- `check` says why a value is wrong before the binary is asked.
local steps = {
	{ id = "name", label = "Name", hint = "Such as nightly review", only = "add" },
	{
		id = "folder",
		label = "Folder",
		kind = "folder",
		hint = "Type to filter, or a full path",
		-- The binary runs in / and would take it from there.
		check = function(folder)
			return folder:sub(1, 1) ~= "/" and "give a full path, such as ~/src/shop"
		end,
	},
	{
		id = "prompt",
		label = "Prompt",
		kind = "lines",
		hint = "The task. Shift+Enter starts a new line",
	},
	{ id = "agent", label = "Agent", items = agents },
	{ id = "mode", label = "Mode", items = modes },
	{ id = "whom", label = "Asks", items = whom, when = is("mode", "interactive") },
	{ id = "schedule", label = "Schedule", items = times },
	{ id = "day", label = "Day", items = week, when = is("schedule", "weekly") },
	{
		id = "time",
		label = "Time",
		hint = "Such as 09:00",
		when = function(values)
			return cron_days[values.schedule] ~= nil or values.schedule == "weekly"
		end,
		check = function(text)
			return not clock(text) and ('"%s" isn\'t a time such as 09:00'):format(text)
		end,
	},
	{
		id = "date",
		label = "Date",
		hint = "YYYY-MM-DD HH:MM",
		when = is("schedule", "once"),
		check = function(text)
			return fields(text) ~= 2 and "give a date and a time, such as " .. M.tomorrow()
		end,
	},
	{
		id = "cron",
		label = "Cron line",
		hint = "Such as 0 9 * * 1-5",
		when = is("schedule", "cron"),
		check = function(text)
			return fields(text) ~= 5 and "give five fields, such as 0 9 * * 1-5"
		end,
	},
	{ id = "model", label = "Model", hint = "The agent's own name for it. Empty for the usual one", only = "edit" },
	{ id = "session", label = "Session", hint = "The session of Rex to run in", only = "edit" },
	{ id = "tab", label = "Tab", hint = "Empty for one called as the folder, or with an agent there", only = "edit" },
	{
		id = "limit",
		label = "Limit",
		hint = "Seconds for a oneshot. Empty for the usual 600",
		only = "edit",
		when = is("mode", "oneshot"),
	},
}

function M.tomorrow()
	return os.date("%Y-%m-%d 09:00", os.time() + 24 * 60 * 60)
end

--- The steps to answer for `action`, add or edit, with these answers.
function M.list(action, values)
	local out = {}
	for _, step in ipairs(steps) do
		if (step.only or action) == action and (not step.when or step.when(values)) then
			out[#out + 1] = step
		end
	end
	return out
end

function M.find(id)
	for _, step in ipairs(steps) do
		if step.id == id then
			return step
		end
	end
end

--- How a step's value shows when another one is asked.
function M.shown(step, value, home)
	for _, item in ipairs(step.items or {}) do
		if item.id == value then
			return item.title
		end
	end
	return f.one_line(step.kind == "folder" and f.short_path(value, home) or value)
end

function M.full_path(text, home)
	text = text:match("^%s*(.-)%s*$")
	if home and home ~= "" and (text == "~" or text:sub(1, 2) == "~/") then
		return home .. text:sub(2)
	end
	return text
end

--- The schedule for the binary.
local function schedule(values)
	local kind = values.schedule
	if kind == "once" or kind == "cron" then
		return kind == "once" and values.date or values.cron
	end
	local days = cron_days[kind] or kind == "weekly" and values.day
	if not days then
		return ""
	end
	local hour, minute = clock(values.time)
	return ("%d %d * * %s"):format(minute, hour, days)
end

local function read_schedule(values, text)
	local minute, hour, days = text:match("^(%d+) (%d+) %* %* (%S+)$")
	values.schedule = text == "" and "hand" or fields(text) == 2 and "once" or "cron"
	if values.schedule == "once" then
		values.date = text
	elseif days == "*" or days == "1-5" or days and days:match("^[0-6]$") then
		values.schedule = days == "*" and "daily" or days == "1-5" and "weekdays" or "weekly"
		values.day = values.schedule == "weekly" and days or nil
		values.time = ("%02d:%02d"):format(hour, minute)
	elseif values.schedule == "cron" then
		values.cron = text
	end
end

--- The answers that routine `r` stands for.
function M.values(r)
	local values = {
		folder = r.folder,
		prompt = r.prompt,
		agent = r.agent,
		mode = r.mode,
		whom = r.mode == "interactive" and (r.existing and "existing" or "new") or nil,
		model = r.model,
		session = r.session,
		tab = r.tab_name,
		limit = r.limit ~= 0 and string.format("%d", r.limit) or "",
	}
	read_schedule(values, r.schedule)
	return values
end

--- Ends the options, so that the user's words are never taken for one.
local function add_words(argv, name, prompt)
	argv[#argv + 1] = "--"
	argv[#argv + 1] = name
	-- A lone - would mean standard input.
	argv[#argv + 1] = prompt == "-" and " -" or prompt
	return argv
end

--- Adds the routine, or with `check` only has the binary look at the answers in
--- `done`, and at what it takes in place of the others.
function M.add_argv(values, done, session, check)
	local function given(id, instead)
		return (not check or done[id]) and values[id] or instead
	end
	local argv = { "routine", "add", check and "--check" or "--on", "--session", session }
	local function option(name, value)
		argv[#argv + 1] = name
		argv[#argv + 1] = value
	end
	option("--folder", given("folder", "/"))
	option("--agent", given("agent", agents[1].id))
	option("--mode", given("mode", modes[1].id))
	if given("mode") == "interactive" and given("whom") == "existing" then
		argv[#argv + 1] = "--existing"
	end
	local last = done.time or done.date or done.cron or values.schedule == "hand"
	if not check or done.schedule and last then
		option("--schedule", schedule(values))
	end
	return add_words(argv, given("name", "new"), given("prompt", " -"))
end

--- Changes what differs from `before` in routine `name`, or nil.
function M.edit_argv(name, before, values)
	local argv = { "routine", "edit" }
	local function option(id, value)
		argv[#argv + 1] = "--" .. id
		argv[#argv + 1] = value
	end
	for _, id in ipairs({ "folder", "agent", "mode", "model", "session", "tab" }) do
		if values[id] ~= before[id] then
			option(id, values[id])
		end
	end
	if values.agent ~= before.agent and values.model == before.model and before.model ~= "" then
		option("model", "") -- another agent doesn't know it
	end
	if values.mode == "interactive" and (values.mode ~= before.mode or values.whom ~= before.whom) then
		argv[#argv + 1] = "--existing=" .. tostring(values.whom == "existing")
	end
	if values.mode == "oneshot" and values.limit ~= before.limit then
		option("limit", values.limit == "" and "0" or values.limit)
	end
	if schedule(values) ~= schedule(before) then
		option("schedule", schedule(values))
	end
	local prompt = values.prompt ~= before.prompt and values.prompt or nil
	return (#argv > 2 or prompt) and add_words(argv, name, prompt) or nil
end

return M
