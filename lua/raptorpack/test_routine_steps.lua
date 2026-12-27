-- Run: sh tools/test-server.sh (a throwaway Rex Server, TZ=UTC).
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
package.loaded["extensions.raptorpack.format"] = dofile(dir .. "format.lua")
local steps = dofile(dir .. "routine_steps.lua")
package.loaded["extensions.raptorpack.format"] = nil

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local function ids(action, values)
	local out = {}
	for i, step in ipairs(steps.list(action, values)) do
		out[i] = step.id
	end
	return table.concat(out, " ")
end

--- A routine as the binary gives it, with the fields of `change`.
local function routine(change)
	local r = {
		name = "nightly",
		agent = "codex",
		model = "",
		mode = "oneshot",
		existing = false,
		folder = "/src/api",
		session = "work",
		tab_name = "",
		schedule = "0 9 * * *",
		limit = 0,
		prompt = "fix it",
	}
	for k, v in pairs(change or {}) do
		r[k] = v
	end
	return r
end

--- The argv of an edit that sets `change` in the answers of routine `r`.
local function edited(r, change)
	local before, values = steps.values(r), steps.values(r)
	for k, v in pairs(change) do
		values[k] = v
	end
	local argv = steps.edit_argv("nightly", before, values)
	return argv and table.concat(argv, "|")
end

local all = {
	name = "nightly",
	folder = "/src",
	prompt = "fix it",
	agent = "codex",
	mode = "oneshot",
	schedule = "daily",
	time = "9:05",
}

local function added(change, done, check)
	local values = {}
	for k, v in pairs(all) do
		values[k] = v
	end
	for k, v in pairs(change) do
		values[k] = v
	end
	return table.concat(steps.add_argv(values, done or {}, "work", check), "|")
end

local tests = {}

function tests.answers_decide_the_steps()
	equal(ids("add", {}), "name folder prompt agent mode schedule", "nothing answered")
	equal(
		ids("add", { mode = "interactive", schedule = "weekly" }),
		"name folder prompt agent mode whom schedule day time",
		"an interactive one on a weekday"
	)
	equal(ids("add", { schedule = "once" }), "name folder prompt agent mode schedule date", "once")
	equal(ids("add", { schedule = "cron" }), "name folder prompt agent mode schedule cron", "a cron line")
	equal(
		ids("edit", steps.values(routine())),
		"folder prompt agent mode schedule time model session tab limit",
		"an edit"
	)
end

function tests.a_wrong_answer_says_why()
	for id, cases in pairs({
		folder = { ["src"] = "full path", ["/src"] = false },
		time = {
			["9:05"] = false,
			[" 23:59 "] = false,
			["24:00"] = "isn't a time",
			["9:5"] = "isn't a time",
			["9"] = "isn't a time",
		},
		date = { ["2027-01-02 09:00"] = false, ["2027-01-02"] = "a date and a time" },
		cron = { ["0 9 * * 1-5"] = false, ["0 9 * *"] = "five fields" },
	}) do
		for text, why in pairs(cases) do
			local got = steps.find(id).check(text)
			equal(got and got:find(why or "nothing", 1, true) ~= nil, why and true or false, id .. " " .. text)
		end
	end
end

function tests.schedules_read_back()
	for text, want in pairs({
		[""] = "hand",
		["0 9 * * *"] = "daily 09:00",
		["5 18 * * 1-5"] = "weekdays 18:05",
		["5 18 * * 0"] = "weekly 0 18:05",
		["2027-01-02 09:00"] = "once 2027-01-02 09:00",
		["*/5 * * * *"] = "cron */5 * * * *",
		["0 9 * * 1,3"] = "cron 0 9 * * 1,3",
	}) do
		local r = routine({ schedule = text })
		local v = steps.values(r)
		local got = { v.schedule }
		for _, id in ipairs({ "day", "time", "date", "cron" }) do
			got[#got + 1] = v[id]
		end
		equal(table.concat(got, " "), want, text)
		equal(edited(r, {}), nil, text .. " unchanged")
	end
end

function tests.add_sends_all_answers()
	equal(
		added({}),
		"routine|add|--on|--session|work|--folder|/src|--agent|codex|--mode|oneshot|--schedule|5 9 * * *|--|nightly|fix it",
		"a oneshot"
	)
	equal(
		added({ mode = "interactive", whom = "existing", schedule = "hand", name = "-x", prompt = "-" }),
		"routine|add|--on|--session|work|--folder|/src|--agent|codex|--mode|interactive|--existing|--schedule||--|-x| -",
		"an existing agent, by hand"
	)
end

function tests.a_check_sends_only_checked_answers()
	equal(
		added({}, { name = true }, true),
		"routine|add|--check|--session|work|--folder|/|--agent|claude|--mode|oneshot|--|nightly| -",
		"the name"
	)
	equal(
		added({}, { name = true, folder = true, schedule = true }, true),
		"routine|add|--check|--session|work|--folder|/src|--agent|claude|--mode|oneshot|--|nightly| -",
		"a schedule without its time"
	)
	equal(
		added({}, { schedule = true, time = true }, true),
		"routine|add|--check|--session|work|--folder|/|--agent|claude|--mode|oneshot|--schedule|5 9 * * *|--|new| -",
		"with it"
	)
end

function tests.edit_sends_what_changed()
	equal(edited(routine(), { folder = "/x" }), "routine|edit|--folder|/x|--|nightly", "the folder")
	equal(edited(routine(), { prompt = "-" }), "routine|edit|--|nightly| -", "the prompt")
	equal(
		edited(routine({ model = "o3" }), { agent = "claude" }),
		"routine|edit|--agent|claude|--model||--|nightly",
		"another agent doesn't know the model"
	)
	equal(
		edited(routine({ model = "o3" }), { agent = "claude", model = "opus" }),
		"routine|edit|--agent|claude|--model|opus|--|nightly",
		"with its own model"
	)
	equal(
		edited(routine({ limit = 90 }), { mode = "interactive", whom = "new" }),
		"routine|edit|--mode|interactive|--existing=false|--|nightly",
		"interactive has no limit"
	)
	equal(edited(routine({ limit = 90 }), { limit = "" }), "routine|edit|--limit|0|--|nightly", "the usual limit")
	equal(edited(routine(), { schedule = "hand" }), "routine|edit|--schedule||--|nightly", "by hand")
	equal(edited(routine(), { time = "10:00" }), "routine|edit|--schedule|0 10 * * *|--|nightly", "the time")
end

function tests.paths_and_shown_values()
	equal(steps.full_path(" ~/src ", "/home/me"), "/home/me/src", "the home folder")
	equal(steps.full_path("~", "/home/me"), "/home/me", "alone")
	equal(steps.full_path("~x", "/home/me"), "~x", "another user's")
	equal(steps.shown(steps.find("folder"), "/home/me/src", "/home/me"), "~/src", "a folder")
	equal(steps.shown(steps.find("day"), "0"), "Sunday", "an item")
	equal(steps.shown(steps.find("prompt"), "a\nb"), "a b", "lines")
end

for name, test in pairs(tests) do
	local ok, err = pcall(test)
	if not ok then
		error(name .. ": " .. tostring(err), 0)
	end
end
