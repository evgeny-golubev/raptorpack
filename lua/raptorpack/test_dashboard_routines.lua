-- Run: sh tools/test-server.sh (a throwaway Rex Server, TZ=UTC). The page's
-- goldens are in test_dashboard_view.lua, and its keys in
-- test_dashboard_keys.lua.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local names = {
	"format",
	"theme",
	"snap",
	"box_main",
	"box_gate_plan",
	"box_agents_open",
	"box_turn_log",
	"box_chat",
	"box_routines",
	"view",
	"dashboard_cards",
	"dashboard_routines",
}
local modules = {}
for _, name in ipairs(names) do
	modules[name] = dofile(dir .. name .. ".lua")
	package.loaded["extensions.raptorpack." .. name] = modules[name]
end
for _, name in ipairs(names) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
local f, routines = modules.format, modules.dashboard_routines

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local function screen(rows)
	local lines = {}
	for i, row in ipairs(rows) do
		local parts = {}
		for j, s in ipairs(row) do
			parts[j] = s[1]
		end
		lines[i] = table.concat(parts)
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

local clock = modules.view.clock()

local function routine(fields)
	local r = { name = "CI", on = true, next = "today 17:00", prompt = "fix it", folder = "/src/api", agent = "codex" }
	r.schedule = "every day 17:00"
	for k, v in pairs(fields or {}) do
		r[k] = v
	end
	return r
end

local function run(id, fields)
	local r =
		{ id = id, state = "done", when = "today 07:00", started = clock - 600, ended = clock - 240, answer = "ok" }
	for k, v in pairs(fields or {}) do
		r[k] = v
	end
	return r
end

--- The page of these routines, and the id of the row to keep in view.
local function page(list, cols, cache, height)
	return routines.rows({ routines = list }, cache or {}, cols or 120, height or 40, "/src")
end

local tests = {}

function tests.groups_by_folder()
	local list = {
		routine({ name = "b", folder = "/src/web" }),
		routine({ name = "c", folder = "/other" }),
		routine({ name = "d", folder = "/src/web" }),
		routine({ name = "e" }),
	}
	local order = {}
	for i, r in ipairs((routines.select({ routines = list }, {}))) do
		order[i] = r.name
	end
	equal(table.concat(order, " "), "c e b d", "by folder, then as they come")
	local out = screen(page(list, 80))
	equal(select(2, out:gsub("│ ~/web ", "")), 1, "one heading for both")
	local other, api = out:find("│ /other", 1, true), out:find("│ ~/api", 1, true)
	equal(other < api, true, "their headings")
end

function tests.the_facts()
	local out = page({ routine() })
	for _, want in ipairs({
		"fix it",
		"● on ╮",
		"Folder      ~/api",
		"Agent       codex",
		"Schedule    every day 17:00",
		"Next start  today 17:00",
		"Added by    you",
		"No runs yet. r runs it now.",
	}) do
		has(out, want)
	end
	lacks(out, "Missed")
	out = page({ routine({ on = false, state = "new", added_by = "claude-1", missed = "2 since today 09:00" }) })
	has(out, "○ off · new ╮")
	has(out, "Next start  none while it is off")
	has(out, "Added by    claude-1")
	has(out, "Missed      2 since today 09:00")
	out = page({ routine({ schedule = "", next = "by hand" }) })
	has(out, "Schedule    none, starts by hand")
	lacks(out, "Next start")
	has(page({ routine({ next = "" }) }), "Next start  none")
end

function tests.the_prompt_keeps_its_lines()
	local prompt = "Do this:\n\n  - one " .. string.rep("word ", 30) .. "\27[31m\n  - two\n" .. string.rep("x", 100)
	for _, cols in ipairs({ 120, 80, 40, 30 }) do
		local rows = page({ routine({ prompt = prompt }) }, cols)
		local out = screen(rows)
		for i, row in ipairs(rows) do
			equal(f.width(row) <= cols, true, "row " .. i .. " at " .. cols)
		end
		has(rows, "  - one word")
		has(rows, "  - two")
		equal(out:find("\27", 1, true), nil, "no escape sequence")
		equal(out:find("Do this:.-\n[^\n]*%- one") ~= nil, true, "in its order")
		equal(out:find("Do this:[^\n]*\n[^\n]*%- one"), nil, "with its empty line")
	end
end

function tests.runs()
	local out = page({
		routine({
			state = "blocked",
			runs = {
				run(8, { state = "running", ended = false, answer = false, by_hand = true }),
				run(7, { state = "skipped", answer = false }),
				run(6, { answer = "2 commits.\nall fine" }),
				run(5, { state = "failed", error = "no login", answer = "half" }),
			},
		}),
	}, 160)
	has(out, "● on · needs you ╮")
	has(out, "today 07:00  needs you  10m  by hand")
	has(out, "today 07:00  skipped         the run before it was still going")
	has(out, "today 07:00  ✓ done     6m   2 commits. all fine")
	has(out, "today 07:00  ✕ failed   6m   no login")
	has(out, "─ 4 ╮")
	local ten = {}
	for i = 1, 10 do
		ten[i] = run(11 - i)
	end
	has(page({ routine({ runs = ten }) }), "─ the last 10 ╮")
	out = page({ routine({ runs = { run(1, { answer = "the answer" }) } }) }, 40)
	has(out, "\n│   the answer ")
end

function tests.what_to_keep_in_view()
	local list = { routine({ runs = { run(3), run(2) } }), routine({ name = "b" }) }
	local _, id = page(list, 120, { routine = "b" })
	equal(id, "routine:b", "the selected routine")
	local cache = { routine = "CI", run = 2 }
	_, id = page(list, 120, cache)
	equal(id, "run:2", "or run")
	table.remove(list[1].runs)
	_, id = page(list, 120, cache)
	equal(id, "routine:CI", "a run that is gone")
	equal(cache.run, nil, "the list has the keys again")
	list = {}
	for i = 1, 40 do
		list[i] = routine({ name = "r" .. i })
	end
	for _, cols in ipairs({ 120, 80 }) do
		local out = page(list, cols, { routine = "r30" }, 20)
		has(out, "● r30 ")
		lacks(out, "● r1 ")
	end
end

function tests.the_footer()
	local function footer(r, cache)
		return table.concat(routines.footer({ routines = { r } }, cache or {}), " · ")
	end
	equal(footer(), "+ add", "no routines")
	equal(footer(routine()), "↑↓ routine · Space switch off · r run · e edit · x delete · + add", "no runs")
	equal(
		footer(routine({ on = false, state = "missed", runs = { run(1) } })),
		"↑↓ routine · Enter open · ] runs · Space switch on · r run · e edit · x skip · + add",
		"a missed one"
	)
	local cache = { routine = "CI", run = 1 }
	equal(
		footer(routine({ runs = { run(1) } }), cache):find("↑↓ run · Enter open · [ back", 1, true),
		1,
		"in RUNS"
	)
end

local list = {}
for name in pairs(tests) do
	list[#list + 1] = name
end
table.sort(list)
for _, name in ipairs(list) do
	tests[name]()
end
print("test_dashboard_routines: " .. #list .. " passed")
