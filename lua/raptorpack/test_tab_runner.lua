-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

-- A fake cli: each json call is recorded and gets `answer`'s result.
local calls, answer = {}, nil
package.loaded["extensions.raptorpack.cli"] = {
	json = function(argv, opts)
		calls[#calls + 1] = { argv = argv, opts = opts }
		return answer(argv)
	end,
}
local runner = dofile(dir .. "tab_runner.lua")

local now, tasks = 1000, {}
runner.now = function()
	return now
end
local function after(delay, fn)
	tasks[#tasks + 1] = { delay = delay, fn = fn }
end
local function run()
	local list = tasks
	tasks = {}
	for _, t in ipairs(list) do
		t.fn()
	end
end

local function reset()
	calls, tasks, now = {}, {}, 1000
	answer = function()
		return { ok = true }
	end
end

local tests = {}

function tests.verb_and_list_argv()
	equal(runner.verb({ "tasks", "list" }), "list", "tasks")
	equal(runner.verb({ "tasks", "--reminders", "login" }), "login", "reminders")
	equal(table.concat(runner.list_argv("tasks"), " "), "tasks list", "tasks list")
	equal(table.concat(runner.list_argv("reminders"), " "), "tasks --reminders list", "reminders list")
end

function tests.start_runs_in_a_task_and_hands_over_the_view()
	reset()
	local mark, got = {}, nil
	equal(
		runner.start(mark, after, { "tasks", "list" }, function(view, err)
			got = { view = view, err = err }
		end),
		true,
		"started"
	)
	equal(#calls, 0, "the call runs in the task")
	equal(#tasks, 1, "one task")
	equal(tasks[1].delay, 0, "at once")
	run()
	equal(calls[1].opts, nil, "the default limit")
	equal(got.view.ok, true, "the view")
	equal(mark.busy, nil, "the mark clears")
	answer = function()
		return nil, "exit 1"
	end
	runner.start(mark, after, { "tasks", "list" }, function(view, err)
		got = { view = view, err = err }
	end)
	run()
	equal(got.view, nil, "no view")
	equal(got.err, "exit 1", "the error")
end

function tests.one_call_at_a_time_until_stale()
	reset()
	local mark, ended = {}, 0
	local function done()
		ended = ended + 1
	end
	equal(runner.start(mark, after, { "tasks", "list" }, done), true, "first")
	equal(runner.start(mark, after, { "tasks", "list" }, done), false, "a second while it runs")
	local stuck = tasks
	tasks = {}
	now = now + runner.STALE - 1
	equal(runner.start(mark, after, { "tasks", "list" }, done), false, "busy before 400 s")
	now = now + 1
	equal(runner.start(mark, after, { "tasks", "list" }, done), true, "stale after 400 s")
	tasks[#tasks + 1] = stuck[1]
	-- The new call ends first; the stale one that ends late keeps no mark.
	tasks[1].fn()
	equal(mark.busy, nil, "the new call clears its mark")
	equal(runner.start(mark, after, { "tasks", "list" }, done), true, "free again")
	local token = mark.token
	tasks[2].fn()
	equal(mark.token, token, "the stale call leaves the next one's mark")
	equal(ended, 2, "both ended")
end

function tests.login_gets_330_s()
	reset()
	runner.start({}, after, { "tasks", "--reminders", "login" }, function() end)
	runner.start({}, after, { "tasks", "login" }, function() end)
	run()
	equal(calls[1].opts.timeout, 330, "reminders login")
	equal(calls[2].opts.timeout, 330, "tasks login")
end

function tests.due_every_60_s()
	reset()
	local mark = {}
	equal(runner.due(mark), true, "never asked")
	runner.start(mark, after, { "tasks", "add", "x" }, function() end)
	run()
	now = now + 59
	equal(runner.due(mark), false, "before 60 s")
	now = now + 1
	equal(runner.due(mark), true, "after 60 s")
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
local ok, err = pcall(function()
	for _, name in ipairs(names) do
		tests[name]()
	end
end)
package.loaded["extensions.raptorpack.cli"] = nil
assert(ok, err)
print("test_tab_runner: " .. #names .. " passed")
