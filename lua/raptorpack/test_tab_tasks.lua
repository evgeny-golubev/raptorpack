-- Run: sh tools/test-server.sh (a throwaway Rex Server, TZ=UTC).
-- UPDATE=1 rewrites the goldens testdata/snap/tabs/tasks_*.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local modules = { "format", "tab_tasks" }
local M = {}
for _, name in ipairs(modules) do
	M[name] = dofile(dir .. name .. ".lua")
	package.loaded["extensions.raptorpack." .. name] = M[name]
end
for _, name in ipairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
local tab_tasks = M.tab_tasks
local root = dir .. "../../testdata/"
local update = os.getenv("UPDATE") == "1"

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ":\n" .. tostring(actual) .. "\n~=\n" .. tostring(expected), 2)
	end
end

local function text(row)
	local parts = {}
	for _, s in ipairs(row) do
		parts[#parts + 1] = s[1]
	end
	return table.concat(parts)
end

local function screen(rows)
	local lines = {}
	for i, row in ipairs(rows) do
		lines[i] = (text(row):gsub("%s+$", ""))
	end
	return table.concat(lines, "\n") .. "\n"
end

local function fits(rows, cols, what)
	for i, row in ipairs(rows) do
		local w = rex.text.width(text(row))
		if w > cols then
			error(what .. ": row " .. i .. " is " .. w .. " cells, more than " .. cols .. ": " .. text(row), 2)
		end
	end
end

local function read(path)
	local fh = io.open(path, "r")
	if not fh then
		return nil
	end
	local s = fh:read("*a")
	fh:close()
	return s
end

local function load(name)
	return rex.json.decode(assert(read(root .. "tasks/" .. name .. ".json"), name))
end

--- The style of the first span whose text has `needle`.
local function style_of(rows, needle)
	for _, row in ipairs(rows) do
		for _, span in ipairs(row) do
			if span[1]:find(needle, 1, true) then
				return span[2] or {}
			end
		end
	end
	error(needle .. ": no such span\n" .. screen(rows), 2)
end

local tests = {}

function tests.goldens()
	local tab = tab_tasks.new("tasks")
	for _, name in ipairs({ "today", "empty", "sign_in", "not_set_up" }) do
		local view = load(name)
		for _, cols in ipairs({ 40, 24 }) do
			local rows = tab.rows({}, view, cols)
			fits(rows, cols, name .. " at " .. cols)
			local path = root .. "snap/tabs/tasks_" .. name .. ".w" .. cols .. ".txt"
			local got = screen(rows)
			if update then
				local fh = assert(io.open(path, "w"))
				fh:write(got)
				fh:close()
			else
				local want = read(path)
				if got ~= want then
					error(path .. ": got\n" .. got .. "want\n" .. tostring(want))
				end
			end
		end
	end
end

function tests.today_view()
	local rows, pinned, clicks = tab_tasks.new("tasks").rows({}, load("today"), 40)
	local s = screen(rows)
	equal(pinned, 1, "the header stays on top")
	equal(s:find("Google Tasks", 1, true) ~= nil and s:find("Wed 23 Dec", 1, true) ~= nil, true, "header\n" .. s)
	for _, needle in ipairs({
		"1 of 6 done · 1h55 left · 1 no est",
		"✓ B Call mum",
		"› ○ A Write the report",
		"    ○   Book the hotel",
		"Water the plants ↻",
		"2d past",
		"Coming up",
		"Dentist",
		"Sat 26",
		"x done · a add · r refresh",
	}) do
		equal(s:find(needle, 1, true) ~= nil, true, needle .. " in\n" .. s)
	end
	equal(style_of(rows, "2d past").fg, 208, "late is orange")
	equal(style_of(rows, "Water the plants").fg, 73, "recurring is teal")
	equal(style_of(rows, "Call mum").dim, true, "done is dim")
	local ids = {}
	for i = 1, #rows do
		if clicks[i] then
			ids[#ids + 1] = clicks[i]
			equal(text(rows[i]):find("○", 1, true) ~= nil, true, "click on an open task row: " .. text(rows[i]))
		end
	end
	equal(table.concat(ids, " "), "t1 t4 t5 t2 t6 t3 t8", "clicks on open rows in row order")
	equal(clicks[clicks.selected], "t1", "the selected row")
end

function tests.click_selects_a_task()
	local view, tab = load("today"), tab_tasks.new("tasks")
	local state = {}
	local _, _, clicks = tab.rows(state, view, 40)
	local row
	for i in pairs(clicks) do
		if clicks[i] == "t8" then
			row = i
		end
	end
	equal(tab.click(state, view, row), "redraw", "a task row")
	equal(state.selected, "t8", "selected")
	equal(tab.click(state, view, 1), nil, "the name row")
	equal(state.selected, "t8", "kept")
	local rows = tab.rows(state, view, 40)
	for i, r in ipairs(rows) do
		if text(r):find("Call mum", 1, true) then
			equal(tab.click(state, view, i), nil, "a done row")
		end
	end
	equal(state.selected, "t8", "kept after a done row")
end

function tests.selection()
	local view = load("today")
	equal(tab_tasks.selected({}, view), "t1", "first open task")
	equal(tab_tasks.selected({ selected = "t8" }, view), "t8", "kept")
	equal(tab_tasks.selected({ selected = "t7" }, view), "t1", "a done task isn't selected")
	equal(tab_tasks.selected({}, load("empty")), nil, "nothing to select")
	local s = screen(tab_tasks.new("tasks").rows({ selected = "t8" }, view, 40))
	equal(s:find("› ○   Dentist", 1, true) ~= nil, true, "selected row\n" .. s)
	equal(s:find("› ○ A Write", 1, true), nil, "one selected row\n" .. s)
end

function tests.reminders_heading()
	local view = load("sign_in")
	view.problem = "access"
	local rows, pinned = tab_tasks.new("reminders").rows({}, view, 60)
	equal(text(rows[1]), "Access to Reminders needed · press L to allow it", "heading")
	equal(pinned, 1, "the heading stays on top")
	equal(rows[1][1][2].fg, 208, "orange")
	rows = tab_tasks.new("tasks").rows({}, load("sign_in"), 60)
	equal(text(rows[1]), "Sign-in needed · press L to sign in", "tasks heading")
	equal(text(rows[2]), "Or run raptorpack tasks login.", "line")
	equal(rows[2][1][2].dim, true, "lines dim")
	rows = tab_tasks.new("tasks").rows({}, load("not_set_up"), 60)
	equal(text(rows[1]), "Google Tasks is not set up", "not set up")
end

function tests.loading_and_notice()
	local rows, pinned = tab_tasks.new("tasks").rows({}, nil, 40)
	equal(screen(rows), "Loading tasks…\n", "loading")
	equal(pinned, 0, "nothing pinned")
	rows = tab_tasks.new("tasks").rows({}, { provider = "google", problem = "", loading = true }, 40)
	equal(screen(rows), "Loading tasks…\n", "the loading view")
	rows, pinned = tab_tasks.new("tasks").rows({ notice = "exit 1" }, nil, 40)
	equal(screen(rows), "exit 1\nLoading tasks…\n", "notice first")
	equal(rows[1][1][2].fg, "yellow", "notice yellow")
	equal(pinned, 1, "notice pinned")
	rows, pinned = tab_tasks.new("tasks").rows({ notice = "Google said no" }, load("today"), 40)
	equal(text(rows[2]), "Google said no", "notice under the header")
	equal(pinned, 2, "header and notice pinned")
end

function tests.fits_any_width()
	local tab = tab_tasks.new("tasks")
	for _, name in ipairs({ "today", "empty", "sign_in", "not_set_up" }) do
		local view = load(name)
		for cols = 1, 60 do
			fits(tab.rows({ notice = "a notice that is rather long for the tab" }, view, cols), cols, name)
		end
	end
	equal(#tab.rows({}, load("today"), 0), 0, "no columns")
end

function tests.provider_text_is_plain()
	local view = load("today")
	view.today_items[2].title = "Evil\27[31m red\n"
	view.lines = { "\27]0;x\7line" }
	local s = screen(tab_tasks.new("tasks").rows({}, view, 40))
	equal(s:find("\27", 1, true), nil, "no escape in\n" .. s)
	view.problem = "sign_in"
	s = screen(tab_tasks.new("tasks").rows({}, view, 40))
	equal(s:find("\27", 1, true), nil, "no escape in lines\n" .. s)
end

local function joined(v)
	return type(v) == "table" and table.concat(v, " ") or tostring(v)
end

function tests.up_down_skip_done_and_wrap()
	local tab, view, state = tab_tasks.new("tasks"), load("today"), {}
	local seen = {}
	for _ = 1, 8 do
		equal(tab.key(state, view, "down"), "redraw", "down redraws")
		seen[#seen + 1] = state.selected
	end
	equal(table.concat(seen, " "), "t4 t5 t2 t6 t3 t8 t1 t4", "down skips t7 and wraps")
	state = {}
	equal(tab.key(state, view, "up"), "redraw", "up redraws")
	equal(state.selected, "t8", "up from the first wraps to the last")
	equal(tab.key(state, view, "up"), "redraw", "up again")
	equal(state.selected, "t3", "up")
	equal(tab.key({}, load("empty"), "down"), nil, "nothing to move to")
	equal(tab.key({}, nil, "down"), nil, "loading")
end

function tests.done_key()
	local tab, view = tab_tasks.new("tasks"), load("today")
	equal(joined(tab.key({}, view, "x")), "tasks done --list L1 -- t1", "first open task")
	local state = { selected = "t8" }
	equal(joined(tab.key(state, view, "x")), "tasks done --list " .. view.coming[1].list .. " -- t8", "selected task")
	equal(joined(tab.key({ selected = "t7" }, view, "x")), "tasks done --list L1 -- t1", "a done task: the shown one")
	equal(joined(tab.key({ selected = "gone" }, view, "x")), "tasks done --list L1 -- t1", "a vanished task")
	equal(tab.key({}, load("empty"), "x"), nil, "no tasks")
	equal(tab.key({}, load("sign_in"), "x"), nil, "problem screen")
	equal(tab.key({}, nil, "x"), nil, "loading")
	equal(joined(tab_tasks.new("reminders").key({}, view, "x")), "tasks --reminders done --list L1 -- t1", "reminders")
end

function tests.argv_shapes()
	for _, case in ipairs({
		{ "tasks", "a", "tasks add" },
		{ "tasks", "r", "tasks list --cached --refresh" },
		{ "tasks", "L", "tasks login --detach" },
		{ "reminders", "a", "tasks --reminders add" },
		{ "reminders", "r", "tasks --reminders list --cached --refresh" },
		{ "reminders", "L", "tasks --reminders login --detach" },
	}) do
		local tab = tab_tasks.new(case[1])
		for _, view in ipairs({ load("today"), load("sign_in") }) do
			equal(joined(tab.key({}, view, case[2])), case[3], case[1] .. " " .. case[2])
		end
		equal(joined(tab.key({}, nil, case[2])), case[3], case[1] .. " " .. case[2] .. " while loading")
	end
	equal(tab_tasks.new("tasks").key({}, load("today"), "z"), nil, "other keys")
end

function tests.minutes_and_day()
	equal(tab_tasks.minutes(45), "45m", "minutes")
	equal(tab_tasks.minutes(120), "2h", "hours")
	equal(tab_tasks.minutes(90), "1h30", "both")
	equal(tab_tasks.day("2026-12-23"), "Wed 23 Dec", "day")
	equal(tab_tasks.day("2027-01-05"), "Tue 5 Jan", "no zero")
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
for _, name in ipairs(names) do
	tests[name]()
end
print("test_tab_tasks: " .. #names .. " passed")
