-- Run: sh tools/test-server.sh (a throwaway Rex Server, TZ=UTC).
-- UPDATE=1 rewrites the goldens testdata/snap/dashboard/page.w80.txt and .w120.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local names = { "format", "theme", "dashboard_data", "dashboard_cards", "dashboard_chat", "dashboard_view" }
local modules = {}
for _, name in ipairs(names) do
	modules[name] = dofile(dir .. name .. ".lua")
	package.loaded["extensions.raptorpack." .. name] = modules[name]
end
for _, name in ipairs(names) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
local f, D, V = modules.format, modules.dashboard_data, modules.dashboard_view

local snap_dir = dir .. "../../testdata/snap/"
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

--- The first row with `needle`, or nil.
local function find(rows, needle)
	for i, row in ipairs(rows) do
		if text(row):find(needle, 1, true) then
			return i
		end
	end
end

local function has(rows, needle)
	return find(rows, needle) or error(needle .. ": not in\n" .. screen(rows), 2)
end

local function lacks(rows, needle)
	if find(rows, needle) then
		error(needle .. ": in\n" .. screen(rows), 2)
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

local data = rex.json.decode(assert(read(snap_dir .. "dashboard.json"))).data

local function state(fields)
	local st = { all = true, home = "/src", own_session = "session:2", want = data.start_tab }
	for k, v in pairs(fields or {}) do
		st[k] = v
	end
	return st
end

local tests = {}

function tests.goldens()
	for _, cols in ipairs({ 80, 120 }) do
		local got = screen(V.rows(data, state(), cols, 45, now))
		local path = snap_dir .. "dashboard/page.w" .. cols .. ".txt"
		if os.getenv("UPDATE") == "1" then
			local file = assert(io.open(path, "w"))
			file:write(got)
			file:close()
		elseif got ~= read(path) then
			error(path .. ": got\n" .. got .. "want\n" .. tostring(read(path)))
		end
	end
end

function tests.fits_any_size()
	for cols = 1, 200 do
		for _, focus in ipairs({ false, true }) do
			for _, d in ipairs({ data, { runs_read = true } }) do
				local out = V.rows(d, state({ chat_focus = focus }), cols, 30, now)
				equal(#out, 30, "rows at " .. cols)
				for i, row in ipairs(out) do
					if f.width(row) > cols then
						error("row " .. i .. " is wider than " .. cols .. ": " .. text(row))
					end
				end
			end
		end
	end
	for height = 1, 60 do
		equal(#V.rows(data, state(), 80, height, now), height, "the height")
	end
end

function tests.narrow_stacks_the_list()
	local beside = V.rows(data, state(), 75, 60, now)
	equal(has(beside, "TABS · 3"), has(beside, "WORKING · 2"), "side by side at 75")
	local out = V.rows(data, state(), 74, 60, now)
	local list, card = has(out, "TABS · 3"), has(out, "WORKING · 2")
	equal(list, 5, "the list at 74")
	equal(card > has(out, "› ● api"), true, "the cards under it")
	equal(f.width(out[card + 1]), 74, "a card as wide as the page")
	equal(has(out, "╭ CHAT") > card, true, "CHAT under the cards")
	equal(has(out, "╭ LAST ACTIVITY") > has(out, "╭ CHAT"), true, "LAST ACTIVITY last")
	out = V.rows(data, state(), 60, 14, now)
	has(out, "╭ claude-1 · Fix the login")
end

function tests.gap_beside_the_list()
	for cols = 75, 200 do
		local out = V.rows(data, state(), cols, 60, now)
		local row = text(out[has(out, "● site")])
		local count = row:match("^  ● site +2( +)")
		equal(count and #count, 3, "the gap at " .. cols)
	end
end

function tests.click_ids()
	for _, cols in ipairs({ 40, 120 }) do
		local out = V.rows(data, state(), cols, 60, now)
		equal(f.id_at(out[3], 1), "scope", "the counts")
		equal(f.id_at(out[3], cols), "scope", "the end of the counts row")
		equal(f.id_at(out[has(out, "› ● api")], 3), "tab:session:1/window:1", "the selected tab")
		equal(f.id_at(out[has(out, "● site")], 20), "tab:session:2/window:3", "another tab")
		equal(f.id_at(out[has(out, "TABS")], 1), nil, "the heading")
		local card = out[has(out, "╭ claude-1 · Fix the")]
		equal(f.id_at(card, cols), "agent:block:1", "a card")
	end
end

function tests.counts_and_scope()
	local st = state()
	local out = V.rows(data, st, 120, 40, now)
	has(out, "1 needs you · 1 failed · 2 working · 1 done · 2 idle")
	has({ out[3] }, "All sessions · a")
	st = state({ all = false })
	out = V.rows(data, st, 120, 40, now)
	has(out, "1 needs you · 1 idle")
	has({ out[3] }, "This session · a")
	has(out, "TABS · 1")
	equal(st.selected, "block:6", "the tab asked for isn't shown: the newest")
	lacks(V.rows(data, state(), 50, 40, now), "sessions · a")
	out = V.rows(data, state({ all = false, own_session = "none" }), 120, 40, now)
	has(out, "No agents")
	has(out, "Press a for all sessions.")
end

function tests.before_the_first_snapshot()
	local st = state()
	local out = V.rows(nil, st, 80, 20, now)
	has(out, "Looking for agents…")
	lacks(out, "No agents")
	equal(st.want, "window:1", "the tab asked for is kept")
end

function tests.selection()
	local st = state()
	V.rows(data, st, 120, 40, now)
	equal(st.selected, "block:1", "the most urgent agent of the tab asked for")
	equal(st.want, nil, "asked for once")
	st = state({ want = false })
	V.rows(data, st, 120, 40, now)
	equal(st.selected, "block:1", "the newest at first")
	st = state({ want = "window:none", selected = "block:7" })
	V.rows(data, st, 120, 40, now)
	equal(st.selected, "block:7", "kept while shown")
	equal(st.index, 6, "its place")
	st.selected = "gone"
	V.rows(data, st, 120, 40, now)
	equal(st.selected, "block:7", "the one now in its place")
	st.selected, st.index = "gone", 99
	V.rows(data, st, 120, 40, now)
	equal(st.selected, D.rows(data)[7].block_id, "the last one")
end

function tests.long_list_shows_the_selected_tab()
	local agents = {}
	for i = 1, 20 do
		agents[i] = { session_id = "s", session = "s", tab_id = "w" .. i, tab = "tab " .. i, state = "idle", order = i }
	end
	local tabs = D.tabs(D.rows({ agents = agents }))
	equal(#V.tab_lines(tabs, 24, 1, 23), 23, "the whole list")
	local out = V.tab_lines(tabs, 24, 12, 7)
	equal(#out, 7, "a part of it")
	has({ out[1] }, "TABS · 20")
	has(out, "› ○ tab 12")
	has(V.tab_lines(tabs, 24, 20, 7), "› ○ tab 20")
	agents[1].tab = string.rep("n", 40)
	out = V.tab_lines(D.tabs(D.rows({ agents = agents })), 24, 1, 23)
	has(out, "n… 1")
end

function tests.another_tab_starts_at_the_newest_post()
	local st = state()
	V.rows(data, st, 120, 24, now)
	st.chat_scroll = 2
	V.rows(data, st, 120, 24, now)
	equal(st.chat_scroll, 2, "the same tab keeps its place")
	st.selected = "block:4"
	V.rows(data, st, 120, 24, now)
	equal(st.chat_scroll, 0, "another tab")
	st.selected = "block:1"
	V.rows(data, st, 120, 24, now)
	equal(st.chat_scroll, 0, "and back")
end

function tests.scroll_follows_the_selection()
	local st = state({ selected = "block:3", want = false })
	local out = V.rows(data, st, 80, 16, now)
	equal(st.page, 11, "a page")
	has(out, "╭ claude-2 · Release notes")
	has({ out[1] }, " of ")
	local kept = st.scroll

	st.scroll, st.away = 0, true
	out = V.rows(data, st, 80, 16, now)
	equal(st.scroll, 0, "scrolled away")
	lacks(out, "claude-2 · Release notes")
	st.away = false
	V.rows(data, st, 80, 16, now)
	equal(st.scroll, kept, "back at the selection")

	st.chat_focus = true
	out = V.rows(data, st, 80, 16, now)
	has(out, "╭ CHAT")
	has(out, "PgUp PgDn")
	lacks(V.rows(data, state(), 120, 60, now), " of ")
	st.scroll, st.away = 1000, true
	has(V.rows(data, st, 80, 16, now), "╰")
	equal(st.scroll < 1000, true, "not past the end")
end

--- At 160 cells the states are side by side, and block:9 is in the second.
function tests.scroll_follows_the_second_column()
	local agents = {}
	for i = 1, 9 do
		agents[i] = {
			session_id = "s",
			tab_id = "w",
			block_id = "block:" .. i,
			name = "agent-" .. i,
			state = i < 5 and "working" or "idle",
			order = i,
		}
	end
	local st = { all = true, selected = "block:9" }
	local out = V.rows({ agents = agents, runs_read = true }, st, 160, 16, now)
	equal(st.scroll > 0, true, "scrolled")
	equal(text(out[has(out, "╭ agent-9")]):find("agent-9", 1, true) > 60, true, "in the second column")
end

local order = {}
for name in pairs(tests) do
	order[#order + 1] = name
end
table.sort(order)
for _, name in ipairs(order) do
	tests[name]()
end
print("test_dashboard_view: " .. #order .. " passed")
