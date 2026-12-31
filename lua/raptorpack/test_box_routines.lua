-- Run: sh tools/test-server.sh (a throwaway Rex Server, TZ=UTC).
-- UPDATE=1 rewrites the goldens testdata/snap/boxes/routines_*.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local names = { "format", "theme", "box_routines" }
local modules = {}
for _, name in ipairs(names) do
	modules[name] = dofile(dir .. name .. ".lua")
	package.loaded["extensions.raptorpack." .. name] = modules[name]
end
for _, name in ipairs(names) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
local f, box = modules.format, modules.box_routines

local snap_dir = dir .. "../../testdata/snap/"
local update = os.getenv("UPDATE") == "1"

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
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

local function has(rows, needle)
	if not screen(rows):find(needle, 1, true) then
		error(needle .. ": not in\n" .. screen(rows), 2)
	end
end

local function lacks(rows, needle)
	if screen(rows):find(needle, 1, true) then
		error(needle .. ": in\n" .. screen(rows), 2)
	end
end

local function fits(rows, cols)
	for i, row in ipairs(rows) do
		equal(f.width(row) <= cols, true, "row " .. i .. " in " .. cols .. " cells: " .. text(row))
	end
end

local function style(rows, needle)
	for _, row in ipairs(rows) do
		for _, s in ipairs(row) do
			if s[1] == needle then
				return s[2] or {}
			end
		end
	end
	error("no span " .. needle .. " in\n" .. screen(rows), 2)
end

local function read(path)
	local file = io.open(path, "r")
	if not file then
		return nil
	end
	local s = file:read("*a")
	file:close()
	return s
end

local fixture = rex.json.decode(assert(read(snap_dir .. "routines.json"))).data
local reports = rex.json.decode(assert(read(snap_dir .. "reports.json"))).data

local function golden(name, rows, cols)
	fits(rows, cols)
	local path = snap_dir .. "boxes/" .. name .. ".w" .. cols .. ".txt"
	local got = screen(rows)
	if update then
		local file = assert(io.open(path, "w"))
		file:write(got)
		file:close()
	elseif got ~= read(path) then
		error(path .. ": got\n" .. got .. "want\n" .. tostring(read(path)), 2)
	end
end

--- The box of one routine.
local function one(r, cols, selected)
	return box.box({ routines = { r } }, cols, nil, nil, selected)
end

local tests = {}

function tests.goldens()
	for _, cols in ipairs({ 40, 24 }) do
		golden("routines_routines", box.box(fixture, cols), cols)
		golden("routines_selected", box.box(fixture, cols, nil, "routines", "Flaky tests"), cols)
		golden("routines_reports", box.box(reports, cols), cols)
		golden("routines_report_selected", box.box(reports, cols, nil, nil, "API docs"), cols)
	end
end

function tests.no_routines_says_so()
	for _, data in ipairs({ {}, { routines = {} }, { routines = { "odd", {} } } }) do
		local rows = box.box(data, 40)
		equal(#rows, 4, "a blank row, the title, one row and the bottom")
		has(rows, "No routines yet")
		has(rows, "+ add")
	end
end

function tests.each_state()
	local want = {
		done = { "tomorrow 07:00  ✓", "✓" },
		failed = { "tomorrow 07:00  ✕ failed", "✕ failed" },
		running = { "tomorrow 07:00  running", "running" },
		blocked = { "tomorrow 07:00  needs you", "needs you" },
		missed = { "tomorrow 07:00  ! missed", "! missed" },
		skipped = { "tomorrow 07:00  skipped", "skipped" },
	}
	for state, w in pairs(want) do
		local r = { name = "CI", on = true, next = "tomorrow 07:00", state = state }
		has(one(r, 40), "● CI")
		has(one(r, 40), w[1])
		has(one(r, 24), w[2])
		lacks(one(r, 24), "tomorrow")
	end
	has(one({ name = "CI", on = true, next = "by hand" }, 40), "by hand │")
	has(one({ name = "CI", on = true, next = "by hand", state = "later" }, 40), "by hand │")
	local off = one({ name = "CI", on = false, next = "by hand", state = "done" }, 40)
	has(off, "○ CI")
	has(off, "off  ✓")
	local new = { name = "CI", on = false, state = "new", added_by = "claude-1" }
	has(one(new, 40), "off  new, from claude-1")
	has(
		one({ name = "Dependencies", on = false, state = "new", added_by = "claude-1" }, 40),
		"○ Dependencies    new, from claude-1"
	)
	has(one({ name = "Dependencies", on = false, state = "new", added_by = "a-long-agent-name" }, 40), "off  new │")
end

function tests.reports()
	local c = f.colours
	local good, stage = { kind = "good", text = "Fixed" }, { kind = "planning", text = "Reading it" }
	for _, case in ipairs({
		{ { state = "done", result = good }, '✓ "Fixed"', "✓", c.mint },
		{ { state = "done", result = { kind = "bad", text = "2 fail" } }, '✗ "2 fail"', "✗", c.red },
		{ { state = "done", result = { kind = "neutral", text = "None" } }, '■ "None"', "■", c.grey },
		{ { state = "done", no_result = true }, "■ ended without a result", "■", c.yellow },
		{ { state = "running", stage = stage }, "planning · Reading it", "planning · Reading it", c.blue },
		{ { state = "running", result = good }, '✓ "Fixed"', "✓", c.mint },
	}) do
		local r, said, mark, colour = unpack(case)
		r.name, r.on, r.next = "CI", true, "by hand"
		local rows = one(r, 60, "CI")
		has(rows, "by hand  " .. said .. " │")
		equal(style(rows, mark).fg, colour.fg, said .. "'s colour")
		equal(#rows, #one(r, 60), said .. " shows once")
		has(one(r, 30), said)
	end
end

function tests.a_report_that_does_not_fit_comes_with_the_selection()
	local r = { name = "CI", on = true, next = "tomorrow 07:00", state = "done" }
	r.result = { kind = "bad", text = "2 of the tests still fail" }
	has(one(r, 40), "tomorrow 07:00  ✗ │")
	equal(#one(r, 40), 4, "one row")
	has(one(r, 40, "CI"), '│   "2 of the tests still fail"')
	has(one(r, 24, "CI"), '\n  tomorrow 07:00\n  "2 of the tests still')
	r.result, r.no_result = nil, true
	has(one(r, 40), "tomorrow 07:00  ■ │")
	has(one(r, 40, "CI"), "│   ended without a result")
	r.no_result, r.state, r.stage = nil, "running", { kind = "planning", text = "Reading all of it" }
	has(one(r, 40), "tomorrow 07:00  running │")
	has(one(r, 40, "CI"), "│   planning · Reading all of it")
	r.state = "blocked"
	has(one(r, 60, "CI"), "needs you │")
	has(one(r, 60, "CI"), "│   planning · Reading all of it")
	r.stage, r.state, r.result = nil, "failed", { kind = "good", text = "Fixed" }
	has(one(r, 60, "CI"), "✕ failed │")
	has(one(r, 60, "CI"), '│   "Fixed"')
	lacks(one(r, 60, "CI"), "✓")
	r.on, r.state = false, "done"
	has(one(r, 24), '○ CI           ✓ "Fixed"')
	for cols = 1, 60 do
		fits(box.box(reports, cols, nil, nil, "Flaky tests"), cols)
	end
end

function tests.a_result_shrinks_before_the_name_is_cut()
	local r = { name = "Release check", on = true, next = "tomorrow 08:15", state = "blocked" }
	has(one(r, 40), "● Release check    tomorrow 08:15  ?")
	lacks(one(r, 40), "needs you")
	has(one(r, 40, r.name), "│   needs you")
	has(one(r, 24, r.name), "\n  tomorrow 08:15\n  needs you")
	has(one(r, 60), "tomorrow 08:15  needs you")
	equal(#one(r, 60, r.name), #one(r, 60), "nothing left out: no more rows")
	equal(style(one(r, 40), "?").fg, "red", "needs you is red")
	r.name = "Look through every open pull request and sum it up"
	local rows = one(r, 40)
	fits(rows, 40)
	has(rows, "● Look through ev… tomorrow 08:15  ?")
	has(one(r, 40, r.name), "  Look through every open pull")
	fits(one(r, 24, r.name), 24)
	has(one(r, 24), "…")
	fits(one({ name = string.rep("日本", 20), on = true, next = "Mon 28 Dec 06:00", state = "failed" }, 40), 40)
end

function tests.texts_are_plain()
	local r =
		{ name = "a\27[31mb\nc", on = true, next = "today 17:00", state = "failed", error = "no\27]0;x\7 way\nout" }
	local rows = one(r, 40, r.name)
	has(rows, "● ab c")
	has(rows, "  no way out")
	equal(screen(rows):find("\27", 1, true), nil, "no escape sequence")
	equal(rows[3].routine, r.name, "the row has the name as it is")
	local new = { name = "n", on = false, state = "new", added_by = "\27[1mpi\n-1" }
	has(one(new, 40), "new, from pi -1")
end

function tests.selected()
	local rows = box.box(fixture, 40, nil, "routines", "Flaky tests")
	equal(style(rows, "Flaky tests").reverse, true, "the name is reversed")
	equal(style(rows, "Triage").reverse, nil, "no other one is")
	equal(style(rows, "ROUTINES").reverse, true, "the focused title")
	has(rows, "codex: can't sign in")
	lacks(box.box(fixture, 40), "can't sign in")
	local n = 0
	for _, row in ipairs(rows) do
		n = n + (row.routine == "Flaky tests" and 1 or 0)
	end
	equal(n > 2, true, "its rows below it too")
end

function tests.says_how_many_the_snapshot_left_out()
	local more = rex.json.decode(rex.json.encode(fixture))
	more.routines_more = 5
	for _, cols in ipairs({ 40, 24 }) do
		golden("routines_more", box.box(more, cols), cols)
		has(box.box(more, cols, { routines = true }), "+5 more")
	end
	equal(box.on_add(box.box(more, 40)[2], 34), true, "with the link where it fits")
	more.routines_more = 1234
	for cols = 1, 60 do
		fits(box.box(more, cols), cols)
	end
end

function tests.a_name_that_fits_exactly_shows_once()
	local r = { name = string.rep("n", 22), on = true, next = "by hand" }
	equal(#one(r, 24, r.name), #one(r, 24) + 1, "only its next start below it")
	r.name = r.name .. "n"
	equal(#one(r, 24, r.name), #one(r, 24) + 3, "a cut name too, on two rows")
end

function tests.folded_and_names()
	local folded = { routines = true }
	local rows = box.box(fixture, 40, folded)
	equal(#rows, 2, "a blank row and the title")
	equal(rows[2].box, "routines", "its box")
	has(rows, "7 · + add")
	equal(#box.names(fixture, folded), 0, "nothing to select")
	equal(#box.names(fixture), 7, "all of them")
	equal(box.names(fixture, {})[2], "Changelog", "in their order")
	equal(#box.names({}), 0, "no routines")
	equal(box.find(fixture, "Triage").state, "missed", "found")
	equal(box.find(fixture, "triage"), nil, "not found")
end

function tests.the_title_adds()
	for _, cols in ipairs({ 40, 24 }) do
		for _, folded in ipairs({ {}, { routines = true } }) do
			local title = box.box(fixture, cols, folded)[2]
			local from = assert(text(title):find("+ add", 1, true))
			local x = rex.text.width(text(title):sub(1, from - 1)) + 1
			equal(box.on_add(title, x), true, "on the link at " .. cols)
			equal(box.on_add(title, x + 4), true, "on its last cell")
			equal(box.on_add(title, x - 1), false, "before it")
			equal(box.on_add(title, 3), false, "on the title")
		end
	end
end

--- What the keys run for routine `r`.
local function presses(r, keys)
	local ran = {}
	for _, key in ipairs(keys) do
		box.press({ id = "side", cache = {} }, key, r, function(_, list)
			ran[#ran + 1] = table.concat(list[1], " ")
		end)
	end
	return table.concat(ran, "|")
end

function tests.keys()
	local r = { name = "Nightly review", on = true, state = "done" }
	local ran = presses(r, { "space", "enter", "r", "x", "e", "q" })
	equal(
		ran,
		"routine off -- Nightly review|routine open --block side -- Nightly review|routine run --no-wait -- Nightly review|"
			.. "routine ask delete --block side -- Nightly review|routine ask edit --block side -- Nightly review",
		"on and done"
	)
	r.on, r.state = false, "missed"
	ran = presses(r, { "space", "r", "x" })
	equal(
		ran,
		"routine on -- Nightly review|routine run --no-wait -- Nightly review|routine skip -- Nightly review",
		"off and missed"
	)
	r.state = "new"
	equal(
		presses(r, { "space", "r", "x" }),
		"routine ask on --block side -- Nightly review|routine ask run --block side -- Nightly review|"
			.. "routine ask delete --block side -- Nightly review",
		"an agent's new one is asked about"
	)
	box.ask_add({ id = "side" }, function(_, list)
		equal(table.concat(list[1], " "), "routine ask add --block side", "add")
	end)
end

function tests.a_height_shows_the_part_around_the_selected_one()
	for _, cols in ipairs({ 40, 24 }) do
		equal(#box.box(fixture, cols, nil, nil, nil, 30), #box.box(fixture, cols), "one that fits")
		for _, name in ipairs(box.names(fixture)) do
			local rows = box.box(fixture, cols, nil, nil, name, 7)
			equal(#rows, 7, "the height")
			equal(rows[2].box, "routines", "the title")
			has(rows, rex.text.truncate(name, 10))
			local selected
			for _, row in ipairs(rows) do
				selected = selected or row.routine == name
			end
			equal(selected, true, "the rows still have their names")
		end
	end
	has(box.box(fixture, 40, nil, nil, "Flaky tests", 5), "● Flaky tests")
	equal(#box.box(fixture, 40, { routines = true }, nil, nil, 7), 2, "a folded one")
end

local list = {}
for name in pairs(tests) do
	list[#list + 1] = name
end
table.sort(list)
for _, name in ipairs(list) do
	tests[name]()
end
print("test_box_routines: " .. #list .. " passed")
