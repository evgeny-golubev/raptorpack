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

--- The held requests of the shown member, as the view passes them.
local function shown_held(data)
	local name
	for _, m in ipairs(data.members or {}) do
		if m.block == data.selected then
			name = m.name
		end
	end
	local out = {}
	for _, h in ipairs(data.talk and data.talk.held or {}) do
		if h.name == name then
			out[#out + 1] = h
		end
	end
	return out
end

--- The style of the span whose text is `needle`.
local function style(rows, needle)
	for _, row in ipairs(rows) do
		for _, s in ipairs(row) do
			if s[1] == needle then
				return s[2] or {}
			end
		end
	end
	error(needle .. ": no such span in\n" .. screen(rows), 2)
end

local draw = {
	agents = function(data, cols, folded)
		return box.agents(data, cols, now, theme.of("claude").agent, folded)
	end,
	open = function(data, cols, folded)
		return box.open(data, cols, folded, nil, shown_held(data))
	end,
}

local tests = {}

function tests.goldens()
	if update then
		rex.exec({ "/bin/mkdir", "-p", snap_dir .. "boxes" })
	end
	local drawn = { agents = { "claude_session", "big" }, open = { "claude_session", "open_items", "chat_talk" } }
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
	for _, name in ipairs({ "claude_session", "open_items", "big", "chat_talk" }) do
		local data = load(name)
		for cols = 1, 60 do
			fits(draw.agents(data, cols), cols, "agents of " .. name)
			fits(draw.open(data, cols), cols, "open of " .. name)
		end
	end
end

local function sample_held()
	return {
		{
			request = 80,
			name = "codex-1",
			from = "claude-1",
			why = "It still has 12 rows from this week. Shall I keep a copy?",
		},
	}
end

function tests.chat_talk_held_row()
	local rows = draw.open(load("chat_talk"), 40)
	has(rows, "? codex-1 holds request 5 from")
	has(rows, "claude-1: Pushing to main")
	equal(text(rows[2]):find("1", 1, true) ~= nil, true, "count on the title: " .. text(rows[2]))
end

function tests.held_requests_first_and_counted()
	local rows = box.open({ questions = { "Ship it?" } }, 40, nil, nil, sample_held())
	fits(rows, 40, "held")
	local want = table.concat({
		"",
		"╭ OPEN ───────────────────────────── 2 ╮",
		"│ ? codex-1 holds request 80 from      │",
		"│   claude-1: It still has 12 rows     │",
		"│   from this week. Shall I keep a     │",
		"│   copy?                              │",
		"│ ? Ship it?                           │",
		"╰──────────────────────────────────────╯",
	}, "\n") .. "\n"
	equal(screen(rows):gsub("\194\160", " "), want, "held at 40")
end

function tests.held_wrap_keeps_the_number()
	local rows = box.open(nil, 40, nil, nil, sample_held())
	local held = 0
	for _, row in ipairs(rows) do
		if row.held then
			equal(row.held, 80, "row's request")
			held = held + 1
		end
	end
	equal(held, 4, "each of its rows has its number")
	equal(rows[2].held, nil, "not the title")
	equal(rows[#rows].held, nil, "not the bottom")
end

function tests.selected_held_request_is_reversed()
	local rows = box.open({ questions = { "Ship it?" } }, 80, nil, nil, sample_held(), 80)
	local first = "codex-1 holds request 80 from claude-1: It still has 12 rows from this"
	equal(style(rows, first).reverse, true, "its text")
	equal(style(rows, "week. Shall I keep a copy?").reverse, true, "its second row")
	equal(style(rows, "Ship it?").reverse, nil, "a question")
	local other = box.open(nil, 80, nil, nil, sample_held(), 81)
	equal(style(other, "week. Shall I keep a copy?").reverse, nil, "another request selected")
end

function tests.held_names_stay_on_one_row()
	local held = { { request = 7, name = "a long tab label/codex-1", from = "you", why = "why" } }
	local rows = box.open(nil, 40, nil, nil, held)
	fits(rows, 40, "long label")
	has(rows, "? a\194\160long\194\160tab\194\160label/codex-1 holds")
end

function tests.held_long_name_is_cut()
	local held = { { request = 7, name = string.rep("n", 60), from = "claude-1", why = "why" } }
	for _, cols in ipairs({ 40, 24 }) do
		local rows = box.open(nil, cols, nil, nil, held)
		fits(rows, cols, "long name at " .. cols)
		has(rows, "? nnnn")
		has(rows, "n…")
		equal(screen(rows):find(string.rep("n", cols - 3), 1, true), nil, "cut at " .. cols)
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
