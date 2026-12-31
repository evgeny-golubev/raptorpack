-- Run: sh tools/test-server.sh (a throwaway Rex Server).
-- UPDATE=1 rewrites the goldens testdata/snap/dashboard/cards.*.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local modules = { "format", "theme", "box_agents_open", "dashboard_data", "dashboard_cards" }
local M = {}
for _, name in ipairs(modules) do
	M[name] = dofile(dir .. name .. ".lua")
	package.loaded["extensions.raptorpack." .. name] = M[name]
end
for _, name in ipairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
local f, D, C = M.format, M.dashboard_data, M.dashboard_cards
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

local function has(rows, needle, want)
	local found = screen(rows):find(needle, 1, true) ~= nil
	if found ~= (want ~= false) then
		error(needle .. (found and ": in\n" or ": not in\n") .. screen(rows), 2)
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
local rows = D.rows(data)
local every = {}
for i in ipairs(rows) do
	every[i] = i
end

local function card(fields, w, o)
	o = o or {}
	o.now = now
	return C.card(D.rows({ agents = { fields } })[1], w, o)
end

local reports = D.rows(rex.json.decode(assert(read(snap_dir .. "dashboard_reports.json"))).data)

local tests = {}

function tests.goldens()
	for _, case in ipairs({
		{ rows, 80, "cards.w80" },
		{ rows, 120, "cards.w120" },
		{ reports, 80, "cards.reports.w80" },
		{ reports, 120, "cards.reports.w120" },
		{ reports, 40, "cards.reports.w40" },
	}) do
		local got = screen(C.cards(case[1], every, case[2], { all = true, now = now, home = "/src" }))
		local path = snap_dir .. "dashboard/" .. case[3] .. ".txt"
		if update then
			local file = assert(io.open(path, "w"))
			file:write(got)
			file:close()
		else
			local want = read(path)
			if got ~= want then
				error(path .. ": got\n" .. got .. "want\n" .. tostring(want))
			end
		end
	end
end

function tests.fits_any_width()
	for cols = 1, 200 do
		for _, items in ipairs({ every, {} }) do
			local drawn = C.cards(rows, items, cols, { all = true, now = now, selected = "block:4" })
			for i, row in ipairs(drawn) do
				local w = rex.text.width(text(row))
				if w > cols then
					error("row " .. i .. " is " .. w .. " cells, more than " .. cols)
				end
			end
		end
	end
end

function tests.clicks()
	for _, w in ipairs({ C.card_min, 30 }) do
		for i, row in ipairs(C.card(rows[5], w, { now = now })) do
			equal(rex.text.width(text(row)), w, "card row " .. i .. " width at " .. w)
			for _, s in ipairs(row) do
				equal(s.id, "agent:block:4", "card row " .. i .. " id at " .. w)
			end
		end
	end
	local grid = C.cards(rows, every, 2 * C.card_min + 1, { now = now })
	equal(f.id_at(grid[1], 1), "agent:block:1", "the first column's card")
	equal(f.id_at(grid[1], C.card_min + 1), nil, "the gap")
	equal(f.id_at(grid[1], C.card_min + 2), "agent:block:6", "the second column's card")
end

function tests.selected_card_marked()
	for _, w in ipairs({ C.card_min, 30 }) do
		local drawn = C.card(rows[1], w, { now = now, selected = "block:1" })
		has({ drawn[1] }, "▸ claude-1 · Fix the")
		equal(rex.text.width(text(drawn[1])), w, "its width at " .. w)
	end
	has(C.cards(rows, every, 120, { now = now }), "▸", false)
	has(card({ agent = "claude" }, 52), "▸", false)
end

--- The states in the order of the cards, row by row.
function tests.order()
	local last = 0
	for _, row in ipairs(C.cards(rows, every, 160, { now = now })) do
		local at = 1
		while true do
			local best
			for rank, state in ipairs(M.theme.states) do
				local look = M.theme.looks[state]
				local from, to = text(row):find(look.dot .. " " .. look.label .. " ·", at, true)
				if from and (not best or from < best.from) then
					best = { from = from, to = to, rank = rank }
				end
			end
			if not best then
				break
			end
			equal(best.rank >= last, true, "after a less urgent one: " .. text(row))
			last, at = best.rank, best.to
		end
	end
	equal(last, #M.theme.states, "up to idle")
end

function tests.asks()
	for state, want in pairs({
		done = "? asks you",
		idle = "? asks you",
		blocked = "● needs you",
		error = "✕ failed",
		working = "● working",
	}) do
		local top = { card({ agent = "claude", state = state, asks = true, updated = now - 120 }, 80)[1] }
		has(top, want .. " · 2m")
		has(top, "asks you", want == "? asks you")
		for _, s in ipairs(top[1]) do
			if s[1] == "? asks you" then
				equal(s[2].fg, "yellow", "its colour")
			end
		end
	end
end

function tests.long_title_clipped()
	for _, w in ipairs({ C.card_min, 30 }) do
		has({ C.card(rows[5], w, { now = now })[1] }, "…")
	end
	has({ C.card(rows[5], 160, { now = now })[1] }, "keep their settings ─")
end

function tests.texts()
	local r = {
		session = "work",
		tab = "api",
		block_id = "b",
		agent = "claude",
		hub = true,
		name = "claude-1",
		task = "Review",
		state = "blocked",
		updated = now - 120,
		model = "Opus",
		effort = "high",
		used = 41,
		folder = "/h/me/app",
	}
	local drawn = card(r, 100, { all = true, home = "/h/me" })
	for _, part in ipairs({
		"claude-1 ⇄ · Review",
		"● needs you · 2m",
		"│ needs you",
		"Opus  ▮▮▮▯▯ high",
		"ctx ▰▰▰▱▱▱▱▱ 41%",
		"⌂ ~/app",
		"work › api",
	}) do
		has(drawn, part)
	end
	drawn = card(r, 100, { home = "/h/m" })
	has(drawn, "work ›", false)
	has(drawn, "⌂ /h/me/app")

	drawn = card({ agent = "pi", state = "working", updated = now + 60, effort = "odd" }, 60)
	has(drawn, "● working ╮")
	has(drawn, "│ Working")
	has(drawn, "ctx -")
	has(drawn, "odd", false)
	has(drawn, "⌂", false)
	has(card({ agent = "pi", state = "idle" }, 60), "Waiting for a prompt")
end

function tests.ask()
	local r = { agent = "claude", state = "blocked", block_id = "b", msg = "Needs an answer" }
	has(card(r, 60), "│ Needs an answer")
	r.ask = { id = "q1", text = "Which color?", count = 1 }
	local drawn = card(r, 60)
	has(drawn, "│ ? Which color?  ")
	has(drawn, "Needs an answer", false)
	has(drawn, "● needs you")
	equal(#drawn, #card({ agent = "claude" }, 60), "as tall as other cards")
	for _, s in ipairs(drawn[2]) do
		if s[1] == "? " then
			equal(s[2].fg, "yellow", "the mark's colour")
		end
	end
	r.ask.count = 3
	has(card(r, 60), "│ ? Which color? +2  ")
	r.ask.text = string.rep("Which color? ", 10)
	has({ card(r, 60)[2] }, "… +2 │")
	for w = 1, 60 do
		for _, row in ipairs(card(r, w)) do
			equal(rex.text.width(text(row)), w, "a row's width")
		end
	end
end

function tests.auto_mark()
	local r = { agent = "claude", name = "claude-1", title = "Fix the login", block_id = "b", state = "blocked" }
	r.asked, r.updated = 1, now - 720
	has(card(r, 60), "AUTO", false)
	r.autopilot = true
	local drawn = card(r, 60)
	has({ drawn[1] }, "Fix the login ─")
	has({ drawn[1] }, " AUTO ● needs you ?1 · 12m ╮")
	for _, s in ipairs(drawn[1]) do
		if s[1] == "AUTO" then
			equal(s[2].fg, M.theme.auto[2].fg, "its colour")
		end
	end
	for w = f.box_min + 1, 40 do
		has({ card(r, w, { selected = "b" })[1] }, "▸ claude-1")
		has({ card(r, w, { selected = "b" })[1] }, " AUTO ● needs you ?1 ╮")
	end
	r.title = nil
	has({ card(r, 35)[1] }, "claude-1    AUTO ● needs you ?1 · 12m", false)
	has({ card(r, 35)[1] }, "claude-1")
	has({ card(r, 35)[1] }, " AUTO")
	has({ card(r, 24)[1] }, "claude-1            AUTO")
end

function tests.auto_mark_of_two_cards()
	local two = D.rows({
		agents = {
			{ agent = "claude", block_id = "a", state = "idle", autopilot = true },
			{ agent = "claude", block_id = "b", state = "idle", autopilot = true },
		},
	})
	local top = C.cards(two, { 1, 2 }, 2 * C.card_min + 1, { now = now })[1]
	local at = text(top):find("AUTO", 1, true)
	local x = rex.text.width(text(top):sub(1, at - 1)) + 1
	equal(f.id_at(top, x), "agent:a", "a click on the first one's mark")
	equal(f.id_at(top, x + C.card_min + 1), "agent:b", "and on the second one's")
end

function tests.countdown()
	local r = { agent = "claude", state = "blocked", block_id = "b", autopilot = true, folder = "/src/app" }
	r.ask = { id = "q1", text = "Which color?", count = 1 }
	has(card(r, 60), "autopilot ·", false)
	r.ask.ends, r.ask.answer = now + 8, "Red"
	local drawn = card(r, 60)
	has({ drawn[2] }, "│ ? Which color?  ")
	has({ drawn[3] }, "│   autopilot · Red in 8s  ")
	has({ drawn[4] }, "⌂ /src/app")
	r.ask.ends = now
	has(card(r, 60), "│   autopilot · Red now  ")

	r.ask.answer = "Yes; Until the next major release"
	for _, left in ipairs({ 0, 157 }) do
		r.ask.ends = now + left
		drawn = card(r, 40)
		has({ drawn[3] }, "│   autopilot · Yes; Until the next")
		has({ drawn[4] }, left == 0 and "│   major release now  " or "│   major release in 2m37s  ")
	end
	for _, answer in ipairs({ string.rep("Yes, ", 24), string.rep("y", 120), string.rep("é", 120) }) do
		r.ask.answer = answer
		drawn = card(r, 40)
		has({ drawn[3] }, "│   autopilot ·")
		has({ drawn[4] }, "…")
		has({ drawn[4] }, " in 2m37s │")
	end
	for n = 1, 120 do
		r.ask.answer = string.rep("yes no ", 20):sub(1, n)
		for w = 1, 60 do
			drawn = card(r, w)
			equal(#drawn, #card({ agent = "claude" }, w), "as tall as other cards")
			for _, row in ipairs(drawn) do
				equal(rex.text.width(text(row)), w, "a row's width")
			end
			if w >= f.box_min then
				has(drawn, "2m37s")
			end
		end
	end
end

function tests.reports()
	local c = f.colours
	local good, bad = { kind = "good", text = "Fixed" }, { kind = "bad", text = "2 fail" }
	local neutral, stage = { kind = "neutral", text = "None" }, { kind = "planning", text = "Reading it" }
	local said = "planning · Reading it"
	for _, case in ipairs({
		{ { state = "working", stage = stage, msg = "Reads" }, said, "● working", M.theme.of("pi").accent },
		{ { state = "working", stage = stage, asked = 1 }, said, "● needs you", "red" },
		{ { state = "blocked", stage = stage }, said, "● needs you", "red" },
		{ { state = "done", result = good, msg = "Ready" }, '"Fixed"', "✓", c.mint.fg, "done" },
		{ { state = "idle", result = bad }, '"2 fail"', "✗", "red", "idle" },
		{ { state = "done", result = neutral }, '"None"', "■", c.grey.fg, "done" },
		{ { state = "done", result = bad, asks = true }, '"2 fail"', "? asks you", "yellow" },
		{ { state = "error", result = good }, '"Fixed"', "✕ failed", 209 },
	}) do
		local r, words, mark, colour, label = unpack(case)
		r.agent, r.folder, r.model = "pi", "/src/app", "GPT 5.5"
		local drawn = card(r, 60)
		has({ drawn[1] }, "─ " .. mark .. (label and " " .. label or ""))
		has({ drawn[2] }, "│ " .. words .. "  ")
		has({ drawn[3] }, "GPT 5.5")
		has({ drawn[4] }, "⌂ /src/app")
		local got
		for _, s in ipairs(drawn[1]) do
			got = got or s[1] == mark and s[2].fg
		end
		equal(got, colour, mark .. "'s colour")
	end
end

function tests.a_report_has_two_rows()
	local r = { agent = "pi", state = "done", folder = "/src/app", model = "GPT 5.5" }
	r.result = { kind = "good", text = "The search takes 20 ms and all of the tests pass" }
	local drawn = card(r, 40)
	has({ drawn[2] }, '│ "The search takes 20 ms and all of ')
	has({ drawn[3] }, '│ the tests pass"  ')
	has({ drawn[4] }, "⌂ /src/app")
	r.result.text = string.rep("word ", 40)
	drawn = card(r, 40)
	has({ drawn[3] }, "word … │")
	has({ drawn[4] }, "⌂ /src/app")
	for n = 1, 120 do
		r.result.text = string.rep("yes no é ", 20):sub(1, n)
		for w = 1, 60 do
			drawn = card(r, w)
			equal(#drawn, #card({ agent = "pi" }, w), "as tall as other cards")
			for _, row in ipairs(drawn) do
				equal(rex.text.width(text(row)), w, "a row's width")
			end
		end
	end
end

function tests.what_the_user_has_to_know_stays_above_a_report()
	local r = { agent = "claude", state = "blocked", msg = "Push it?", folder = "/src/app" }
	r.stage = { kind = "waiting", text = "Only the push is left" }
	local drawn = card(r, 60)
	has({ drawn[2] }, "│ Push it?  ")
	has({ drawn[3] }, "│ waiting · Only the push is left  ")
	has({ drawn[4] }, "⌂ /src/app")
	r.state, r.stage, r.result = "error", nil, { kind = "good", text = "Fixed" }
	drawn = card(r, 60)
	has({ drawn[2] }, "│ Push it?  ")
	has({ drawn[3] }, '│ "Fixed"  ')
	has(drawn, "✓", false)
	r.state, r.result, r.stage = "blocked", nil, { kind = "waiting", text = "For an answer" }
	r.block_id, r.ask = "b", { id = "q1", text = "Which color?", count = 1 }
	drawn = card(r, 60)
	has({ drawn[2] }, "│ ? Which color?  ")
	has({ drawn[3] }, "│ waiting · For an answer  ")
	r.autopilot, r.ask.ends, r.ask.answer = true, now + 8, "Red"
	drawn = card(r, 60)
	has({ drawn[3] }, "│   autopilot · Red in 8s  ")
	has({ drawn[4] }, "⌂ /src/app")
	has(drawn, "For an answer", false)
end

function tests.states()
	for _, case in ipairs({
		{ "blocked", "● needs you", "red" },
		{ "error", "✕ failed", 209 },
		{ "working", "● working", M.theme.of("pi").accent },
		{ "done", "✓ done", 114 },
		{ "idle", "○ idle", 245 },
		{ "unknown", "○ idle", 245 },
	}) do
		local colour
		for _, s in ipairs(card({ agent = "pi", state = case[1] }, 60)[1]) do
			if s[1] == case[2] then
				colour = s[2].fg
			end
		end
		equal(colour, case[3], case[1] .. "'s mark, name and colour")
	end
end

function tests.no_agents()
	equal(screen(C.cards({}, {}, 100, { all = true })), "No coding agents are running in Rex.\n", "all sessions")
	equal(
		screen(C.cards({}, {}, 100, {})),
		"No coding agents are running in this session. Press a for all sessions.\n",
		"own session"
	)
end

function tests.widths()
	for _, case in ipairs({
		{ 30, 2, "30" },
		{ 104, 2, "104" },
		{ 105, 1, "105" },
		{ 105, 2, "52 52" },
		{ 122, 3, "61 60" },
		{ 160, 7, "53 53 52" },
		{ 300, 2, "150 149" },
	}) do
		equal(table.concat(C.widths(case[1], case[2]), " "), case[3], case[2] .. " cards in " .. case[1])
	end
end

function tests.age()
	for _, case in ipairs({
		{ -1, "" },
		{ 0, "now" },
		{ 59, "now" },
		{ 60, "1m" },
		{ 3599, "59m" },
		{ 3600, "1h" },
		{ 86399, "23h" },
		{ 86400, "1d" },
	}) do
		equal(C.age(case[1]), case[2], "age of " .. case[1])
	end
end

function tests.run_length()
	for _, case in ipairs({
		{ -5, "0s" },
		{ 59.9, "59s" },
		{ 60, "1m" },
		{ 3599, "59m" },
		{ 3600, "1h00m" },
		{ 3900, "1h05m" },
		{ 90000, "25h00m" },
	}) do
		equal(C.run_length(case[1]), case[2], "length of " .. case[1])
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
print("test_dashboard_cards: " .. #names .. " passed")
