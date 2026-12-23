-- Run: sh tools/test-server.sh (a throwaway Rex Server).
-- UPDATE=1 rewrites the goldens testdata/snap/boxes/{agents,open}_*.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local f = dofile(dir .. "format.lua")
local theme = dofile(dir .. "theme.lua")
package.loaded["extensions.raptorpack.format"] = f
package.loaded["extensions.raptorpack.theme"] = theme
local box = dofile(dir .. "box_agents_open.lua")
package.loaded["extensions.raptorpack.format"] = nil
package.loaded["extensions.raptorpack.theme"] = nil

local snap_dir = dir .. "../../testdata/snap/"
local update = os.getenv("UPDATE") == "1"
-- The golden clock, 2026-12-23T09:30:00Z.
local now = 1798018200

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

local function fits(rows, cols, what)
	for i, row in ipairs(rows) do
		local w = f.width(row)
		if w > cols then
			error(what .. ": row " .. i .. " is " .. w .. " cells, more than " .. cols .. ": " .. text(row), 2)
		end
	end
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

local function load(name)
	return rex.json.decode(assert(read(snap_dir .. name .. ".json"), name)).data
end

local function golden(name, rows, cols)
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

local draw = {
	agents = function(data, cols, folded)
		return box.agents(data, cols, now, theme.of("claude").agent, folded)
	end,
	open = function(data, cols, folded)
		return box.open(data, cols, folded)
	end,
}

local tests = {}

function tests.goldens()
	if update then
		rex.exec({ "/bin/mkdir", "-p", snap_dir .. "boxes" })
	end
	local drawn = { agents = { "claude_session", "big" }, open = { "claude_session", "open_items" } }
	for which, names in pairs(drawn) do
		for _, name in ipairs(names) do
			local data = load(name)
			for _, cols in ipairs({ 40, 24 }) do
				local rows = draw[which](data, cols)
				equal(#rows > 0, true, which .. " of " .. name)
				fits(rows, cols, which .. " of " .. name .. " at " .. cols)
				golden(which .. "_" .. name, rows, cols)
			end
		end
	end
	equal(#draw.agents(load("open_items"), 40), 0, "open_items has no subagents")
	equal(#draw.open(load("big"), 40), 0, "big has nothing open")
end

function tests.claude_session_subagent_runs()
	local rows = draw.agents(load("claude_session"), 40)
	has(rows, "AGENTS · 1 running")
	has(rows, "1 total")
	has(rows, "● 1: Task 2")
	has(rows, "━")
end

function tests.quiet_unfinished_subagent_is_not_running()
	local a = { start = now - 900, last = now - 301 }
	equal(box.running(a, now), false, "quiet for 301 s")
	a.last = now - 300
	equal(box.running(a, now), true, "heard from 300 s ago")
	equal(box.running({ start = now - 10 }, now), true, "no last yet")
	equal(box.running({ start = now - 10, last = now, finished = true }, now), false, "finished")
	local rows = box.agents({ agents = { { description = "quiet", start = now - 900, last = now - 400 } } }, 40, now)
	has(rows, "AGENTS · 0 running")
	has(rows, "○ 1: quiet")
end

function tests.more_than_five_keep_the_running()
	local agents = {}
	for i = 1, 8 do
		agents[i] =
			{ description = "done " .. i, start = now - 1000 + i * 10, last = now - 900 + i * 10, finished = true }
	end
	agents[2] = { description = "live A", start = now - 980, last = now - 5 }
	agents[3] = { description = "live B", start = now - 970, last = now - 5 }
	local rows = box.agents({ agents = agents }, 40, now)
	has(rows, "AGENTS · 2 running")
	has(rows, "8 total")
	has(rows, "live A")
	has(rows, "live B")
	equal(#rows, 2 + 5 + 1, "blank, title, 5 lanes, bottom")
	has(rows, "done 8")
	equal(screen(rows):find("done 4", 1, true), nil, "older past ones dropped")
end

function tests.big_shows_five()
	local rows = draw.agents(load("big"), 40)
	has(rows, "AGENTS · 1 running")
	has(rows, "50 total")
	equal(#rows, 2 + 5 + 1, "blank, title, 5 lanes, bottom")
end

function tests.empty_data_draws_nothing()
	for _, data in ipairs({ nil, {}, { agents = {}, questions = {}, tasks = {} } }) do
		equal(#box.agents(data, 40, now), 0, "agents")
		equal(#box.open(data, 40), 0, "open")
	end
	equal(#box.open({ questions = { "", " " }, tasks = { { text = "", status = "pending" } } }, 40), 0, "blank items")
	local old = { agents = { { description = "old", start = now - 90000, last = now - 87000, finished = true } } }
	equal(#box.agents(old, 40, now), 0, "only stale subagents")
end

function tests.open_order_and_marks()
	local rows = draw.open(load("open_items"), 40)
	has(rows, "? Plan awaiting approval: Import the")
	has(rows, "▸ Read the old importer")
	has(rows, "○ Write the new parser")
	equal(text(rows[2]):find("5", 1, true) ~= nil, true, "count on the title: " .. text(rows[2]))
	local s = screen(rows)
	equal(s:find("Plan awaiting", 1, true) < s:find("Read the old", 1, true), true, "questions first")
end

function tests.open_wraps_whole()
	local q = "Should the panel keep its scroll position when you come back to a tab, or start at the top?"
	local rows = box.open({ questions = { q } }, 40)
	has(rows, "? Should the panel keep its scroll")
	has(rows, "  tab, or start at the top?")
	fits(rows, 40, "wrapped")
end

function tests.folded()
	local rows = draw.agents(load("claude_session"), 40, { agents = true })
	equal(#rows, 2, "agents title only")
	equal(rows[2].box, "agents", "agents box id")
	has(rows, "╶ ▸ AGENTS · 1 running")
	rows = draw.open(load("open_items"), 40, { open = true })
	equal(#rows, 2, "open title only")
	equal(rows[2].box, "open", "open box id")
	has(rows, "╶ ▸ OPEN")
end

function tests.focus_reverses_the_title()
	local rows = box.agents(load("claude_session"), 40, now, nil, {}, "agents")
	equal(rows[2][2][2].reverse, true, "agents title")
	rows = box.open(load("open_items"), 40, {}, "open")
	equal(rows[2][2][2].reverse, true, "open title")
end

function tests.fits_any_width()
	for _, name in ipairs({ "claude_session", "open_items", "big" }) do
		local data = load(name)
		for cols = 1, 60 do
			fits(draw.agents(data, cols), cols, "agents of " .. name)
			fits(draw.open(data, cols), cols, "open of " .. name)
		end
	end
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
for _, name in ipairs(names) do
	tests[name]()
end
print("test_box_agents_open: " .. #names .. " passed")
