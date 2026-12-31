-- Run: sh tools/test-server.sh (a throwaway Rex Server, TZ=UTC).
-- UPDATE=1 rewrites the goldens testdata/snap/dashboard/page.*.txt.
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
	"tabs",
	"settings_page",
	"dashboard_data",
	"dashboard_cards",
	"dashboard_chat",
	"dashboard_routines",
	"dashboard_view",
}
local modules = {}
for _, name in ipairs(names) do
	modules[name] = dofile(dir .. name .. ".lua")
	package.loaded["extensions.raptorpack." .. name] = modules[name]
end
for _, name in ipairs(names) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
local f, D, V, tabs = modules.format, modules.dashboard_data, modules.dashboard_view, modules.tabs

local snap_dir = dir .. "../../testdata/snap/"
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
local question = rex.json.decode(assert(read(snap_dir .. "dashboard_question.json"))).data
local autopilot = rex.json.decode(assert(read(snap_dir .. "dashboard_autopilot.json"))).data

local function state(fields)
	local st = { all = true, own_session = "session:2", want = data.start_tab, focus = "tabs" }
	for k, v in pairs(fields or {}) do
		st[k] = v
	end
	return st
end

local function page(d, st, cols, height, cache, notices)
	cache = cache or {}
	cache.home = "/src"
	return V.rows(d, st, cache, cols, height, notices or {})
end

--- The titles of the page's reversed spans.
local function reversed(rows)
	local out = {}
	for _, row in ipairs(rows) do
		for _, s in ipairs(row) do
			if s[2] and s[2].reverse then
				out[#out + 1] = s[1]
			end
		end
	end
	return table.concat(out, "|")
end

local tests = {}

function tests.goldens()
	local every = { tabs = true, routines = true, chat = true, activity = true }
	for _, case in ipairs({
		{ 160, 45, "page.w160" },
		{ 120, 45, "page.w120" },
		{ 80, 45, "page.w80" },
		{ 40, 60, "page.w40" },
		{ 160, 45, "page.question.w160", nil, nil, nil, question },
		{ 120, 45, "page.question.w120", nil, nil, nil, question },
		{ 80, 45, "page.question.w80", nil, nil, nil, question },
		{ 40, 60, "page.question.w40", nil, nil, nil, question },
		{ 160, 45, "page.autopilot.w160", nil, nil, nil, autopilot },
		{ 120, 45, "page.autopilot.w120", nil, nil, nil, autopilot },
		{ 80, 45, "page.autopilot.w80", nil, nil, nil, autopilot },
		{ 40, 60, "page.autopilot.w40", nil, nil, nil, autopilot },
		{ 120, 45, "page.folded.w120", every },
		{ 120, 45, "page.settings.w120", nil, { settings = { row = 1 } } },
		{ 40, 45, "page.settings.w40", nil, { settings = { row = 1 } } },
		{ 160, 45, "page.routines.w160", nil, { routine = "Nightly review" }, "routines" },
		{ 120, 45, "page.routines.runs.w120", nil, { routine = "Nightly review", run = 2 }, "routines" },
		{ 80, 45, "page.routines.w80", nil, { routine = "Nightly review" }, "routines" },
		{ 40, 60, "page.routines.w40", nil, { routine = "Flaky tests" }, "routines" },
		{ 80, 24, "page.routines.none.w80", nil, nil, "routines", { runs_read = true, agents = data.agents } },
	}) do
		local st = state({ folded = case[4], page = case[6] })
		local got = screen(page(case[7] or data, st, case[1], case[2], case[5]))
		local path = snap_dir .. "dashboard/" .. case[3] .. ".txt"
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
		for _, focus in ipairs({ "tabs", "routines", "chat", "activity" }) do
			for _, d in ipairs({ data, { runs_read = true } }) do
				local out = page(d, state({ focus = focus }), cols, 30)
				equal(#out, 30, "rows at " .. cols)
				for i, row in ipairs(out) do
					if f.width(row) > cols then
						error("row " .. i .. " is wider than " .. cols .. ": " .. text(row))
					end
				end
			end
		end
	end
	for cols = 1, 80 do
		for _, d in ipairs({ data, { runs_read = true } }) do
			for _, row in ipairs(page(d, state(), cols, 30, { settings = { row = 1 } })) do
				equal(f.width(row) <= cols, true, "the settings at " .. cols)
			end
		end
	end
	for cols = 1, 200 do
		for _, d in ipairs({ data, { runs_read = true } }) do
			for _, name in ipairs({ "Nightly review", "Flaky tests", "Dependencies" }) do
				for _, row in ipairs(page(d, state({ page = "routines" }), cols, 30, { routine = name, run = 2 })) do
					equal(f.width(row) <= cols, true, "the routines at " .. cols)
				end
			end
		end
	end
	for height = 1, 60 do
		equal(#page(data, state({ page = "routines" }), 80, height), height, "the routines' height")
		equal(#page(data, state(), 80, height, nil, { {} }), height, "the height")
		equal(#page(data, state(), 80, height, { settings = { row = 13 } }), height, "the settings' height")
	end
end

--- The last of the cards side by side ends where CHAT does.
function tests.borders_line_up()
	for cols = 89, 200 do
		local out = page(data, state(), cols, 45)
		equal(f.width(out[has(out, "claude-1 ·")]), cols, "the cards at " .. cols)
		equal(f.width(out[has(out, "╭ CHAT")]), cols, "CHAT at " .. cols)
	end
end

function tests.narrow_is_one_column()
	local beside = page(data, state(), 89, 60)
	equal(has(beside, "╭ TABS"), has(beside, "╭ ▸ claude-1"), "side by side at 89")
	local out = page(data, state(), 88, 60)
	local card = has(out, "╭ ▸ claude-1")
	equal(has(out, "╭ TABS"), 5, "TABS at 88")
	equal(card > has(out, "▸ ● api"), true, "the cards under it")
	equal(f.width(out[card]), 88, "a card as wide as the page")
	equal(has(out, "╭ CHAT") > card, true, "CHAT under the cards")
	equal(has(out, "╭ LAST ACTIVITY") > has(out, "╭ CHAT"), true, "LAST ACTIVITY last")
	has(page(data, state(), 60, 14), "╭ ▸ claude-1 · Fix the login")
end

function tests.click_ids()
	for _, cols in ipairs({ 40, 120 }) do
		local cache = {}
		local out = page(data, state(), cols, 60, cache)
		equal(tabs.hit(cache.bar, cols), "gear", "the end of the tab bar")
		equal(tabs.hit(cache.bar, cols - 3), "scope", "before the gear")
		equal(tabs.hit(cache.bar, 2), 1, "Agents")
		equal(tabs.hit(cache.bar, 12), 2, "Routines")
		local title = out[has(out, "╭ ROUTINES")]
		equal(f.id_at(title, 3), "box:routines", "the ROUTINES title")
		equal(f.id_at(title, 38), "add", "its link")
		equal(f.id_at(out[has(out, "● Changelog")], 8), "routine:Changelog", "a routine")
		equal(f.id_at(out[has(out, "▸ ● api")], 3), "tab:session:1/window:1", "the selected tab")
		equal(f.id_at(out[has(out, "● site")], 20), "tab:session:2/window:3", "another tab")
		equal(f.id_at(out[has(out, "╭ TABS")], 3), "box:tabs", "a box's title")
		equal(f.id_at(out[has(out, "╭ CHAT")], cols), "box:chat", "another box's title")
		equal(f.id_at(out[has(out, "claude-1 ·")], cols), "agent:block:1", "a card")
	end
end

function tests.header_and_scope()
	local out = page(data, state(), 120, 40)
	has({ out[1] }, " Agents ")
	has({ out[1] }, "All sessions · a")
	equal(#out[2], 0, "an empty row under the tabs")
	has({ out[3] }, "◷ 09:30  All sessions ")
	has({ out[3] }, "2 needs you · 1 failed · 1 working · 1 done · 2 idle")
	equal(#out[4], 0, "an empty row")
	local st = state({ all = false })
	out = page(data, st, 120, 40)
	has({ out[1] }, "This session · a")
	has({ out[3] }, "◷ 09:30  home ")
	has({ out[3] }, "1 needs you · 1 idle")
	equal(st.selected, "block:6", "the tab asked for isn't shown: the newest")
	out = page(data, state({ all = false, own_session = "none" }), 120, 40)
	has({ out[3] }, "This session")
	has(out, "Press a for all sessions.")
end

function tests.notices_under_the_header()
	local out = page(data, state(), 80, 24, nil, { { { "a banner" } }, { { "! a toast" } } })
	equal(#out, 24, "the height")
	has({ out[3] }, "◷ 09:30")
	has({ out[4] }, "a banner")
	has({ out[5] }, "! a toast")
	equal(#out[6], 0, "then the empty row")
	has({ out[7] }, "TABS")
end

function tests.before_the_first_snapshot()
	local st = state()
	local out = page(nil, st, 80, 20)
	has(out, "Looking for agents…")
	lacks(out, "No ")
	equal(st.want, "window:1", "the tab asked for is kept")
end

function tests.selection()
	local st = state()
	page(data, st, 120, 40)
	equal(st.selected, "block:1", "the most urgent agent of the tab asked for")
	equal(st.want, nil, "asked for once")
	st = state({ want = false })
	page(data, st, 120, 40)
	equal(st.selected, "block:1", "the newest at first")
	st = state({ want = "window:none", selected = "block:7" })
	page(data, st, 120, 40)
	equal(st.selected, "block:7", "kept while shown")
	equal(st.index, 6, "its place")
	st.selected = "gone"
	page(data, st, 120, 40)
	equal(st.selected, "block:7", "the one now in its place")
	st.selected, st.index = "gone", 99
	page(data, st, 120, 40)
	equal(st.selected, D.rows(data)[7].block_id, "the last one")
end

function tests.long_list_shows_the_selected_tab()
	local agents = {}
	for i = 1, 20 do
		agents[i] = { session_id = "s", session = "s", tab_id = "w" .. i, tab = "tab " .. i, state = "idle", order = i }
	end
	local list = D.tabs(D.rows({ agents = agents }))
	for _, w in ipairs({ 36, 30 }) do
		local frame = w < f.box_min and 1 or 2
		equal(#V.tabs_box(list, w, 1, 40), 21 + frame, "the whole list")
		local out = V.tabs_box(list, w, 12, 7)
		equal(#out, 7, "a part of it")
		has({ out[1] }, "TABS")
		has({ out[1] }, "20")
		has(out, "▸ ○ tab 12")
		has(V.tabs_box(list, w, 20, 7), "▸ ○ tab 20")
	end
	agents[1].tab = string.rep("n", 40)
	has(V.tabs_box(D.tabs(D.rows({ agents = agents })), 36, 1, 23), "n… 1 │")
end

function tests.focus_and_folding()
	for box, title in pairs({ tabs = "TABS", routines = "ROUTINES", chat = "CHAT", activity = "LAST ACTIVITY (1 HOUR)" }) do
		for _, cols in ipairs({ 120, 80 }) do
			local open = page(data, state({ focus = box }), cols, 60)
			equal(reversed(open), title, "only the focused box's title")
			has(open, "╭ " .. title)
			local folded = page(data, state({ folded = { [box] = true } }), cols, 60)
			has(folded, "╶ ▸ " .. title)
			has(folded, "▸ claude-1 · Fix the login")
		end
	end
	lacks(page(data, state({ folded = { tabs = true } }), 120, 60), "● site")
	lacks(page(data, state({ folded = { chat = true } }), 120, 60), "Keep main green")
	lacks(page(data, state({ folded = { activity = true } }), 120, 60), "running 4m")
end

function tests.boxes_shown()
	local function ids(cache)
		local out = {}
		for i, box in ipairs(cache.boxes) do
			out[i] = box.id
		end
		return table.concat(out, " ")
	end
	for _, cols in ipairs({ 120, 80, 30 }) do
		for _, folded in ipairs({ false, true }) do
			local cache = {}
			page(data, state({ folded = { tabs = folded, chat = folded, activity = folded } }), cols, 60, cache)
			equal(ids(cache), "tabs routines chat activity", "the boxes at " .. cols)
			equal(cache.posts == nil, folded, "no posts while CHAT is folded")
		end
	end
	local cache = {}
	page({ runs_read = true }, state(), 120, 60, cache)
	equal(ids(cache), "", "no boxes without agents")
	cache = {}
	page(data, state(), 120, 60, cache)
	equal(table.concat(cache.posts, " "), "1 2 3 4", "each post once, no request's state")
end

function tests.footer_names_the_keys_that_work()
	local function footer(st, cols, d, cache)
		local out = page(d or data, st, cols, 46, cache)
		return text(out[#out])
	end
	local tabs_keys = "↑↓ tab · Enter go · [ ] box · ←→ agent"
	equal(footer(state(), 80), tabs_keys .. " · A auto · Tab page · q close · z fold", "TABS at 80")
	equal(
		footer(state({ selected = "block:2", want = false }), 80),
		tabs_keys .. " · Tab page · q close · z fold · a scope",
		"no A for codex"
	)
	equal(footer(state(), 40), tabs_keys, "TABS at 40")
	local st, cache = state({ focus = "chat" }), {}
	local chat_keys = "↑↓ message · Enter go · [ ] box · ←→ agent · A auto · PgUp PgDn scroll"
	equal(footer(st, 120, nil, cache), chat_keys .. " · Tab page · q close · z fold · a scope", "CHAT")
	cache.chat.selected = 3
	equal(footer(st, 80, nil, cache), chat_keys:gsub("go", "open"), "a message at 80")
	equal(footer(st, 40, nil, cache), "↑↓ message · Enter open · [ ] box", "a message at 40")
	st.folded = { chat = true }
	local rest = " · [ ] box · ←→ agent · A auto · Tab page · q close · z unfold · a scope"
	equal(footer(st, 80, nil, cache), "Enter go" .. rest, "folded")
	equal(
		footer(state({ focus = "activity", folded = { routines = true } }), 80),
		"Enter go" .. rest:gsub("unfold", "fold"),
		"nothing to select in LAST ACTIVITY"
	)
	for _, id in ipairs({ "block:3", "block:4" }) do
		local keys = footer(state({ selected = id, want = false }), 80)
		equal(keys, tabs_keys .. " · A auto · Tab page · q close · m message", "an idle and a done agent")
	end
	local answer_keys = "Enter answer · o go · [ ] box · ←→ agent"
	equal(
		footer(state(), 80, question),
		"↑↓ tab · " .. answer_keys .. " · A auto · Tab page · q close",
		"a question"
	)
	equal(footer(state({ selected = "block:2", want = false }), 40, question), tabs_keys, "another agent")
	st, cache = state({ focus = "chat" }), {}
	has({ { { footer(st, 120, question, cache) } } }, "↑↓ message · " .. answer_keys)
	cache.chat.selected = 3
	has({ { { footer(st, 120, question, cache) } } }, "↑↓ message · Enter open · o go")
	equal(footer(state(), 80, { runs_read = true }), "Tab page · q close · a scope", "no agents")

	st, cache = state({ focus = "routines" }), {}
	local routine_keys = " · [ ] box · ←→ agent · A auto · Tab page · q close · z fold · a scope"
	equal(footer(st, 100, nil, cache), "↑↓ routine · Enter go" .. routine_keys, "no routine selected")
	cache.routine = "Triage"
	equal(
		footer(st, 160, nil, cache),
		"↑↓ routine · Space switch off · r run · e edit · x skip · Enter open" .. routine_keys,
		"a selected routine that missed a start"
	)
	cache.routine = "Dependencies"
	has({ { { footer(st, 160, nil, cache) } } }, "Space switch on · r run · e edit · x delete · Enter open")
	st.folded = { routines = true }
	equal(footer(st, 100, nil, cache):find("routine", 1, true), nil, "folded")
	equal(footer(state(), 100, { runs_read = true, agents = data.agents }):find("+", 1, true), nil, "no routines")
end

function tests.counting_only_while_a_card_shown_has_a_clock()
	local function counting(d, st, cache)
		cache = cache or {}
		page(d, st, 120, 45, cache)
		return cache.counting
	end
	equal(counting(autopilot, state()), true, "a clock")
	equal(counting(question, state()), false, "a question without one")
	equal(counting(autopilot, state({ want = false, selected = "block:6" })), false, "on another tab")
	equal(counting(autopilot, state({ page = "routines" })), false, "on the Routines page")
	equal(counting(autopilot, state(), { settings = { row = 1 } }), false, "in the settings")
	equal(counting(nil, state()), false, "before the first snapshot")
end

function tests.routines_box()
	local st, cache = state({ focus = "routines" }), { routine = "Flaky tests" }
	local out = page(data, st, 120, 45, cache)
	equal(reversed(out), "ROUTINES|Flaky tests", "the selected one")
	has(out, "codex: can't sign in")
	st.focus = "tabs"
	equal(reversed(page(data, st, 120, 45, cache)), "TABS", "not while another box has the keys")
	lacks(page({ runs_read = true, agents = data.agents }, st, 120, 45), "ROUTINES")

	st.focus = "routines"
	equal(V.selected_routine(data, st, cache).name, "Flaky tests", "the one for the keys")
	page({ runs_read = true, routines = data.routines }, st, 120, 45, cache)
	equal(V.selected_routine(data, st, cache), nil, "none while no agents hide the box")

	local many = { runs_read = true, agents = data.agents, routines = {} }
	for i = 1, 40 do
		many.routines[i] =
			{ name = "routine " .. i, on = true, next = "by hand", state = "failed", error = "why " .. i }
	end
	st, cache = state({ focus = "routines" }), {}
	for _, cols in ipairs({ 120, 80, 30 }) do
		cache.routine = "routine 1"
		out = page(many, st, cols, 45, cache)
		has(out, "routine 1")
		lacks(out, "routine 40")
		if cols == 120 then
			equal(#text(out[45]) > 0, true, "the footer")
			lacks(out, " of ")
		end
		for i = 1, 40 do
			cache.routine = "routine " .. i
			out = page(many, st, cols, 45, cache)
			has(out, "● routine " .. i)
			has(out, "why " .. i)
		end
	end
end

--- The sidecar's Settings page and the Dashboard's, from their titles.
function tests.settings_are_the_sidecars()
	for _, cols in ipairs({ 60, 40, 24 }) do
		local side = modules.settings_page.rows({ row = 3 }, data.settings, cols)
		local dash = page(data, state(), cols, 60, { settings = { row = 3 } })
		for i = 2, #side do
			equal(rex.json.encode(dash[i + 3]), rex.json.encode(side[i]), "row " .. i .. " at " .. cols)
		end
	end
	has(page(nil, state(), 80, 20, { settings = { row = 1 } }), "Settings show once the daemon answers")
end

function tests.settings_scroll_to_the_selected_one()
	local cache = { settings = { row = 13 } }
	local out = page(data, state(), 80, 12, cache)
	has(out, "▸ Autopilot answers after")
	lacks(out, "SETTINGS")
	equal(text(out[#out]), "Tab page · q close · a scope", "no box's keys")
	cache.settings.row = 1
	has(page(data, state(), 80, 12, cache), "▸ Auto-show sidecar")
end

function tests.a_card_taller_than_the_page_shows_its_title()
	for _, scroll in ipairs({ 0, 40 }) do
		has(
			page(data, state({ selected = "block:2", want = false }), 80, 8, { scroll = scroll }),
			"╭ ▸ codex-1 ⇄"
		)
	end
end

--- The sidecar's CHAT and the Dashboard's, below their titles.
function tests.chat_is_the_sidecars()
	for _, cols in ipairs({ 80, 40, 30 }) do
		local side = modules.view.rows({
			schema = 1,
			rex_link = true,
			data = { talk = data.chats["window:1"], members = {} },
		}, cols, {})
		local dash = page(data, state(), cols, 80)
		local a, b = has(side, "CHAT"), has(dash, "CHAT")
		equal(#side - a > 4, true, "rows to compare at " .. cols)
		for i = 1, #side - a do
			equal(rex.json.encode(dash[b + i]), rex.json.encode(side[a + i]), "row " .. i .. " at " .. cols)
		end
		lacks(dash, "Dashboard ↗")
	end
	has(
		page(data, state({ want = false, selected = "block:7" }), 80, 60),
		"│ No chat: RaptorPack doesn't know this tab yet."
	)
end

function tests.another_tab_starts_at_the_newest_post()
	local st, cache = state(), {}
	page(data, st, 120, 24, cache)
	cache.chat.scroll = 1
	page(data, st, 120, 24, cache)
	equal(cache.chat.scroll, 1, "the same tab keeps its place")
	st.selected = "block:4"
	page(data, st, 120, 24, cache)
	equal(cache.chat.scroll, 0, "another tab")
	st.selected = "block:1"
	page(data, st, 120, 24, cache)
	equal(cache.chat.scroll, 0, "and back")
end

function tests.scroll_follows_the_selection()
	local st, cache = state({ selected = "block:3", want = false }), {}
	local out = page(data, st, 80, 17, cache)
	equal(cache.page, 12, "a page")
	has(out, "╭ ▸ claude-2 · Release notes")
	has({ out[3] }, " of ")
	local kept = cache.scroll

	cache.scroll, cache.away = 0, true
	out = page(data, st, 80, 17, cache)
	equal(cache.scroll, 0, "scrolled away")
	lacks(out, "claude-2 · Release notes")
	cache.away = false
	page(data, st, 80, 17, cache)
	equal(cache.scroll, kept, "back at the selection")

	for box, title in pairs({ tabs = "╭ TABS", chat = "╭ CHAT", activity = "╭ LAST ACTIVITY" }) do
		cache.reveal = box
		out = page(data, st, 80, 17, cache)
		has(out, title)
		if box ~= "tabs" then
			has({ out[#out - 1] }, "╰")
		end
	end
	lacks(page(data, state(), 120, 60), " of ")
	cache.scroll, cache.away = 1000, true
	has(page(data, st, 80, 17, cache), "╰")
	equal(cache.scroll < 1000, true, "not past the end")
end

--- At 160 cells two cards are side by side, and block:8 is in the second column.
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
	local cache = {}
	local out = page({ agents = agents, runs_read = true }, state({ selected = "block:8" }), 160, 16, cache)
	equal(cache.scroll > 0, true, "scrolled")
	equal(text(out[has(out, "▸ agent-8")]):find("agent-8", 1, true) > 60, true, "in the second column")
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
