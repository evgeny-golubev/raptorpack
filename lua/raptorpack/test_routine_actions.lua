-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local real, real_getenv = rex, os.getenv
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
package.loaded["extensions.raptorpack.snap"] = dofile(dir .. "snap.lua")
local cli = dofile(dir .. "cli.lua")
package.loaded["extensions.raptorpack.cli"] = cli
package.loaded["extensions.raptorpack.format"] = dofile(dir .. "format.lua")
package.loaded["extensions.raptorpack.session"] = dofile(dir .. "session.lua")

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local BIN = '/opt/my "own" $(tools)/raptorpack'

-- What the fake rex got, and what it answers with.
local actions, ran, asked, replies, refusals

local nightly = {
	name = "nightly",
	enabled = true,
	agent = "codex",
	model = "",
	mode = "oneshot",
	existing = false,
	folder = "/home/me/src/api",
	session = "work",
	tab_name = "",
	schedule = "0 9 * * *",
	limit = 0,
	prompt = "fix it",
}

--- The binary: `refusals` has why the next calls that change or check something
--- fail, or false for one that works.
local function answer_of(argv)
	local verb = argv[3]
	local value
	if verb == "folders" then
		value = { folders = { "/home/me/src/api", "/home/me", "/srv" } }
	elseif verb == "list" then
		value = { routines = { nightly, { name = "-old", agent = "pi", folder = "/srv", enabled = false } } }
	elseif verb == "show" then
		value = nightly
	else
		local why = table.remove(refusals, 1)
		if why then
			return { ok = false, code = 1, stderr = why }
		end
		return { ok = true, code = 0, stdout = "it's done\nand more" }
	end
	return { ok = true, code = 0, stdout = real.json.encode(value) }
end

--- Loads routine_actions.lua into a rex with only the fields that it uses: any
--- other use is an error. The user gives `answers` in turn, and then closes the palette.
local function define(answers)
	actions, ran, asked, replies, refusals = {}, {}, {}, answers or {}, {}
	local function ask(question)
		equal(question.timeout, 590, "each question's time limit, below the daemon's")
		asked[#asked + 1] = question
		local reply = table.remove(replies, 1)
		if reply == nil then
			return nil, "cancelled"
		end
		return reply
	end
	rex = {
		exec = {
			start = function(argv)
				equal(argv[1] .. " " .. argv[2], BIN .. " routine", "the binary's path as it is")
				if not (argv[3] == "folders" or argv[3] == "list" or argv[3] == "show") then
					ran[#ran + 1] = table.concat(argv, "|", 3)
				end
				return {
					wait = function()
						return answer_of(argv)
					end,
				}
			end,
		},
		session = {
			view = function(args)
				equal(args.session_id, "s1", "the action's session")
				return {
					view = {
						label = "work",
						active_window_id = "w1",
						windows = {
							{ window_id = "w1", layers = { { kind = "tiled", blocks = { { block_id = "b7" } } } } },
						},
					},
				}
			end,
		},
		ui = {
			pick = function(question)
				equal(type(question.items), "table", question.title .. " has a list")
				return ask(question)
			end,
			input = function(question)
				equal(question.items, nil, question.title .. " has no list")
				return ask(question)
			end,
		},
		json = real.json,
		action = function(action)
			equal(actions[action.name], nil, action.name .. " is defined once")
			actions[action.name] = action
			actions[#actions + 1] = action
		end,
	}
	dofile(dir .. "routine_actions.lua")
end

local ctx = { session_id = "s1", block_id = "b2", origin = "palette" }

local function perform(name, args)
	return actions["raptorpack_routine_" .. name].run(ctx, args)
end

local function titles()
	local all = {}
	for _, question in ipairs(asked) do
		all[#all + 1] = question.title
	end
	return table.concat(all, "\n")
end

--- The last call of the binary.
local function last(expected, what)
	equal(ran[#ran], expected, what)
end

local function items_of(question)
	local all = {}
	for _, item in ipairs(question.items) do
		all[#all + 1] = type(item) == "string" and item or item.id
	end
	return table.concat(all, " ")
end

local tests = {}

function tests.definitions()
	define()
	local names = {}
	for _, action in ipairs(actions) do
		names[#names + 1] = action.title
		equal(action.category, "RaptorPack", action.name .. "'s category")
	end
	equal(
		table.concat(names, "\n"),
		"RaptorPack: Add Routine…\nRaptorPack: Edit Routine…\nRaptorPack: Run Routine…\n"
			.. "RaptorPack: Delete Routine…\nRaptorPack: Missed Routines",
		"the palette"
	)
	equal(actions.raptorpack_routines_missed.args.items, "array?", "its list, which a person doesn't give")
end

function tests.add_by_hand()
	define({ "nightly", "/srv", "fix it\n'all' $HOME", "codex", "oneshot", "hand" })
	equal(perform("add", {}), nil, "no result")
	equal(
		titles(),
		"Routine name\nRoutine folder\nRoutine prompt\nRoutine agent\nRoutine mode\nRoutine schedule",
		"the questions"
	)
	equal(items_of(asked[2]), "/home/me/src/api /home/me /srv", "the open folders in the binary's order")
	equal(asked[2].items[1].title .. " " .. asked[2].items[2].title, "~/src/api ~", "with ~ for the home")
	equal(asked[2].allow_other, true, "or typed text")
	equal(items_of(asked[4]), "claude codex agy pi opencode cursor", "the agents")
	equal(items_of(asked[5]), "oneshot interactive", "the modes")
	equal(items_of(asked[6]), "hand daily weekdays weekly once cron", "the schedules")
	equal(
		ran[1],
		"add|--check|--session|work|--folder|/|--agent|claude|--mode|oneshot|--|nightly| -",
		"the name is checked with values that fit"
	)
	last(
		"add|--on|--session|work|--folder|/srv|--agent|codex|--mode|oneshot|--schedule||--|nightly|fix it\n'all' $HOME",
		"it's added and on"
	)
end

function tests.add_schedules()
	local function schedule(expected, ...)
		define({ "nightly", { text = " ~/src " }, "-", "pi", "interactive", "existing", ... })
		equal(perform("add"), nil, "no result")
		equal(#replies, 0, "all was asked for " .. expected)
		last(
			"add|--on|--session|work|--folder|/home/me/src|--agent|pi|--mode|interactive|--schedule|"
				.. expected
				.. "|--existing|--|nightly| -",
			"the schedule"
		)
	end
	schedule("0 9 * * *", "daily", "09:00")
	schedule("5 7 * * 1-5", "weekdays", " 7:05 ")
	schedule("59 23 * * 0", "weekly", "0", "23:59")
	equal(items_of(asked[8]), "1 2 3 4 5 6 0", "the week")
	schedule("2027-01-06 08:00", "once", "2027-01-06 08:00")
	equal(asked[8].value, os.date("%Y-%m-%d 09:00", os.time() + 86400), "tomorrow, to change")
	schedule("0 9 1 * *", "cron", "0 9 1 * *")

	define({ "nightly", "/srv", "x", "pi", "interactive", "new", "hand" })
	perform("add")
	equal(items_of(asked[6]), "existing new", "an existing agent first")
	equal(asked[6].items[2].subtitle:find("leaves another agent open", 1, true) ~= nil, true, "what new leaves behind")
	equal(ran[#ran]:find("--existing", 1, true), nil, "a new agent")
end

function tests.add_cancelled()
	local answers = { "nightly", "/srv", "x", "pi", "interactive", "existing", "weekly", "1", "09:00" }
	for given = 0, #answers - 1 do
		define({ table.unpack(answers, 1, given) })
		equal(perform("add").reason, "cancelled", "closed after " .. given .. " answers")
		equal(#asked, given + 1, "nothing more is asked")
		for _, call in ipairs(ran) do
			equal(call:match("^add|%-%-check|") ~= nil, true, "nothing is added: " .. call)
		end
	end
	define()
	rex.ui.input = function()
		return nil, "failed", "no palette"
	end
	local none = perform("add")
	equal(none.reason .. ": " .. none.detail, "failed: no palette", "why it couldn't ask")
end

function tests.add_asks_again()
	define({
		"old",
		"nightly",
		{ text = "~/nope" },
		"/srv",
		"",
		"x",
		"pi",
		"oneshot",
		"daily",
		"25:00",
		"soon",
		"9:60",
		"9:30",
		"10:00",
	})
	refusals = {
		'raptorpack routine add: there is a routine "old" already\n',
		false,
		"raptorpack routine add: the folder can't be used\nmore",
		false,
		"raptorpack routine add: a routine needs a prompt",
		false,
		false,
		"no daemon",
	}
	equal(perform("add"), nil, "no result")
	equal(#replies, 0, "all was asked")
	equal(
		titles(),
		table.concat({
			"Routine name",
			'Routine name: there is a routine "old" already',
			"Routine folder",
			"Routine folder: the folder can't be used",
			"Routine prompt",
			"Routine prompt: a routine needs a prompt",
			"Routine agent",
			"Routine mode",
			"Routine schedule",
			"Time of day",
			'Time of day: "25:00" isn\'t a time such as 09:00',
			'Time of day: "soon" isn\'t a time such as 09:00',
			'Time of day: "9:60" isn\'t a time such as 09:00',
			"Time of day: no daemon",
		}, "\n"),
		"the reasons"
	)
	equal(
		asked[2].value .. " " .. asked[4].value .. " " .. asked[11].value,
		"old ~/nope 25:00",
		"what was wrong, to change"
	)
	last(
		"add|--on|--session|work|--folder|/srv|--agent|pi|--mode|oneshot|--schedule|0 10 * * *|--|nightly|x",
		"it's added"
	)

	define({ "nightly", "/srv", "x", "pi", "oneshot", "once", " ", "2020-01-01 09:00", "2099-01-01 09:00" })
	refusals = { false, false, false, false, "raptorpack routine add: no start in the future" }
	perform("add")
	equal(
		asked[8].title,
		"Date and time: give a date and a time, such as " .. asked[7].value,
		"an empty date is no start by hand"
	)
	equal(asked[9].title, "Date and time: no start in the future", "a passed date")
	equal(ran[#ran]:find("|2099-01-01 09:00|", 1, true) ~= nil, true, "the next one")

	define({ "nightly", "/srv", "x", "pi", "oneshot", "hand", "hand" })
	refusals = { false, false, false, false, "raptorpack routine add: gone" }
	perform("add")
	equal(asked[7].title, "Routine schedule: gone", "a start by hand that failed")
end

function tests.add_takes_only_a_full_folder()
	local getenv = os.getenv
	os.getenv = function(name)
		return name == "HOME" and "" or getenv(name)
	end
	define({ "nightly", { text = "." }, { text = "tmp" }, { text = " " }, { text = "~/x" }, { text = "/srv" } })
	perform("add")
	os.getenv = getenv
	for i = 3, 6 do
		equal(asked[i].title, "Routine folder: give a full path, such as ~/src/shop", "question " .. i)
	end
	equal(asked[3].value .. " " .. asked[6].value, ". ~/x", "what was wrong, to change")
	equal(#ran, 2, "the binary, which runs in /, gets none of them")
	equal(ran[2]:find("|--folder|/srv|", 1, true) ~= nil, true, "a full one")
end

function tests.add_keeps_once_and_cron_apart()
	local first = { "nightly", "/srv", "x", "pi", "oneshot" }
	local function schedule(...)
		define({ table.unpack(first) })
		for _, answer in ipairs({ ... }) do
			replies[#replies + 1] = answer
		end
		perform("add")
		equal(#ran, 5, "only the last one is tried")
		return asked[8].title
	end
	equal(
		schedule("once", "0 9 * * *", "2099-01-01 09:00"),
		"Date and time: give a date and a time, such as " .. os.date("%Y-%m-%d 09:00", os.time() + 86400),
		"a cron line for once"
	)
	for _, text in ipairs({ "2099-01-01 09:00", "" }) do
		equal(
			schedule("cron", text, " 0 9  * * 1 "),
			"Cron line: give five fields, such as 0 9 * * 1-5",
			"no cron line: " .. text
		)
	end
end

function tests.edit()
	local function edits(expected, what, ...)
		define({ what, ... })
		equal(perform("edit", { name = "nightly" }), nil, "no result")
		equal(#replies, 0, "all was asked for " .. what)
		equal(#ran, 1, "one change")
		last("edit|" .. expected, what)
	end
	edits("--schedule|0 7 * * 1-5|--|nightly", "schedule", "weekdays", "07:00")
	equal(asked[1].title, "Change what in nightly?", "the list")
	equal(items_of(asked[1]), "schedule prompt folder agent mode model session tab limit", "its parts")
	equal(asked[1].items[3].subtitle, "~/src/api", "with what they are")
	edits("--schedule||--|nightly", "schedule", "hand")
	edits("--|nightly|look", "prompt", "look")
	equal(asked[2].value, "fix it", "the prompt to change")
	edits("--folder|/home/me/x|--|nightly", "folder", { text = "~/x" })
	edits("--agent|pi|--|nightly", "agent", "pi")
	edits("--mode|oneshot|--existing=false|--|nightly", "mode", "oneshot")
	edits("--mode|interactive|--existing=true|--|nightly", "mode", "interactive", "existing")
	edits("--mode|interactive|--existing=false|--|nightly", "mode", "interactive", "new")
	edits("--model|big|--|nightly", "model", "big")
	edits("--session||--|nightly", "session", "")
	equal(asked[2].value, "work", "the session to change")
	edits("--tab|api|--|nightly", "tab", "api")
	edits("--limit|0|--|nightly", "limit", "")

	nightly.model, nightly.prompt = "big", ("é"):rep(70) .. "\nmore"
	edits("--agent|pi|--model||--|nightly", "agent", "pi")
	equal(asked[1].items[2].subtitle, ("é"):rep(60) .. "…", "the prompt's start")
	edits("--agent|codex|--|nightly", "agent", "codex")
	edits("--|nightly|look", "prompt", "look")
	equal(asked[2].value, nil, "one line would lose the line ends")
	nightly.model, nightly.prompt = "", "fix it"

	define({ "-old", "limit", "soon", "9" })
	refusals = { 'raptorpack routine edit: "soon" isn\'t a number from 1\nUsage' }
	equal(perform("edit", {}), nil, "no result")
	equal(asked[1].title .. " " .. items_of(asked[1]), "Edit which routine? nightly -old", "the routines")
	equal(asked[4].title, 'Routine limit: "soon" isn\'t a number from 1', "the reason")
	last("edit|--limit|9|--|-old", "a name isn't an option")

	for given = 0, 2 do
		define({ table.unpack({ "nightly", "mode", "interactive" }, 1, given) })
		equal(perform("edit").reason, "cancelled", "closed after " .. given .. " answers")
		equal(#ran, 0, "nothing is changed")
	end
end

function tests.run()
	define({ "-old" })
	equal(perform("run", {}), nil, "no result")
	equal(asked[1].items[2].subtitle .. ", " .. asked[1].items[2].detail, "pi in /srv, off", "a routine")
	last("ask|run|--block|b2|--|-old", "the daemon starts it, or asks about it first")

	define({ "nightly" })
	actions.raptorpack_routine_run.run({ session_id = "s1" }, {})
	last("ask|run|--block|b7|--|nightly", "without a focused pane, by one of the active tab")

	define()
	equal(perform("run", { title = "nightly" }).reason, "cancelled", "it always asks")
	equal(#ran, 0, "nothing starts")

	define({ "nightly" })
	refusals = { "raptorpack routine ask: it is still going" }
	local done, failure = pcall(perform, "run", {})
	equal(tostring(done) .. " " .. failure, "false it is still going", "why not")
end

function tests.run_asks_about_a_new_one()
	local items = { { id = "yes", title = "Switch on" }, { id = "no", title = "Leave it off" } }
	define({ "yes" })
	equal(perform("run", { title = "claude-1 added it?", items = items }).choice, "yes", "the choice")
	equal(asked[1].title, "claude-1 added it?", "the daemon's title")
	equal(asked[1].items, items, "and its list")
	equal(perform("run", { title = "claude-1 added it?", items = items }).reason, "cancelled", "closed")
	equal(#ran, 0, "the daemon does it, not the action")
end

function tests.delete()
	define({ "delete" })
	equal(perform("delete", { name = "nightly" }), nil, "no result")
	equal(asked[1].title, "Delete nightly?", "it asks first")
	last("delete|--|nightly", "it's gone")

	define({ "nightly", "keep" })
	equal(perform("delete"), nil, "no result")
	equal(titles(), "Delete which routine?\nDelete nightly?", "the questions")
	equal(#ran, 0, "it stays")

	define({ "delete" })
	refusals = { "raptorpack routine delete: gone" }
	equal(perform("delete", { name = "nightly" }).reason, "cancelled", "closed")
	equal(asked[2].title, "Delete nightly? gone", "why not")
end

function tests.missed()
	local items = { { id = "r1", title = "Nightly" } }
	define({ "r1" })
	local run = actions.raptorpack_routines_missed.run
	local answer = run({}, { items = items })
	equal(asked[1].items, items, "the list as it is")
	equal(asked[1].title, "Missed routines", "the title")
	equal(answer.choice, "r1", "the choice")
	equal(answer.reason, nil, "no reason with a choice")

	rex.ui.pick = function()
		return nil, "failed", "no palette"
	end
	answer = run({}, { items = items })
	equal(answer.choice, nil, "no choice")
	equal(answer.reason .. ": " .. answer.detail, "failed: no palette", "why there is none")
end

function tests.missed_without_a_list()
	define()
	local run = actions.raptorpack_routines_missed.run
	equal(run(ctx, {}), nil, "no result")
	last("ask|missed|--block|b2", "the daemon asks")
	equal(run(ctx), nil, "no arguments")
	last("ask|missed|--block|b2", "the same")
	equal(run({ session_id = "s1" }), nil, "no focused pane")
	last("ask|missed|--block|b7", "by one of the active tab")
	refusals = { "raptorpack routine ask: no routine has a missed start" }
	local done, failure = pcall(run, ctx, {})
	equal(tostring(done) .. " " .. failure, "false no routine has a missed start", "why not")
	equal(#asked, 0, "it asks nothing itself")
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
local ok, err = pcall(function()
	os.getenv = function(name)
		return ({ RAPTORPACK_BIN = BIN, HOME = "/home/me" })[name] or real_getenv(name)
	end
	for _, name in ipairs(names) do
		tests[name]()
	end
end)
rex, os.getenv = real, real_getenv
assert(ok, err)
print("test_routine_actions: " .. #names .. " passed")
