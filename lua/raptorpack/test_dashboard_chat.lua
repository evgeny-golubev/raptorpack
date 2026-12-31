-- Run: sh tools/test-server.sh (a throwaway Rex Server, TZ=UTC).
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local modules = {}
for _, name in ipairs({ "format", "theme", "box_agents_open", "dashboard_data", "dashboard_cards", "dashboard_chat" }) do
	modules[name] = dofile(dir .. name .. ".lua")
	package.loaded["extensions.raptorpack." .. name] = modules[name]
end
for name in pairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
local f, D, V = modules.format, modules.dashboard_data, modules.dashboard_chat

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

local function lacks(rows, needle)
	if screen(rows):find(needle, 1, true) then
		error(needle .. ": in\n" .. screen(rows), 2)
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

local function style(rows, needle)
	for _, row in ipairs(rows) do
		for _, s in ipairs(row) do
			if s[1] == needle then
				return s[2] or {}
			end
		end
	end
	error("no span " .. needle, 2)
end

local function read(path)
	local file = assert(io.open(path, "r"))
	local s = file:read("*a")
	file:close()
	return s
end

local data = rex.json.decode(read(dir .. "../../testdata/snap/dashboard.json")).data
local rows = D.rows(data)

local tests = {}

function tests.a_cut_row_says_so()
	local r = D.rows({
		agents = {
			{
				agent = "pi",
				state = "idle",
				title = string.rep("t", 90),
				runs = { { at = now, text = "Run", ms = 5000 } },
			},
		},
	})
	local out = V.activity({ runs_read = true }, r, 60, 5, now)
	fits(out, 60, "a long run")
	has(out, "t… 5s │")
end

function tests.why_chat_is_empty()
	local unknown = "No chat: RaptorPack doesn't know this tab yet."
	equal(V.empty(data, "window:3"), unknown, "an unknown tab")
	equal(V.empty({}, "w"), unknown, "no agents")
	equal(V.empty({ chats = { w = {} } }, "w"), "No posts yet.", "an empty chat")
	local known = { { tab_id = "w", block_id = "b", chat = "api" } }
	equal(V.empty({ agents = known, chats = {} }, "w"), "This tab's chat can't be read.", "a known tab")
	equal(V.empty({ agents = known, runs_cut = true }, "w"), "Chat left out: too much data.", "a cut snapshot")
end

function tests.activity_runs()
	local r = D.rows({
		agents = {
			{ session = "a", agent = "pi", state = "working", runs = { { at = now - 65, text = "Go", last = true } } },
			{ session = "b", agent = "pi", state = "blocked", runs = { { at = now - 65, text = "Ask", last = true } } },
			{ session = "c", agent = "pi", state = "error", runs = { { at = now - 200, text = "Fail", last = true } } },
			{
				session = "d",
				agent = "pi",
				hub = true,
				task = "Review",
				state = "done",
				runs = { { at = now - 900, text = "Stop" }, { at = now - 300, text = "End", ms = 65500, last = true } },
			},
		},
	})
	local out = V.activity({ runs_read = true }, r, 80, 20, now)
	equal(#out, 8, "as many rows as runs, and the frame")
	has(out, "1 running · 5 runs")
	has(out, "09:28 ● b · pi › Ask")
	has(out, "running 1m")
	has(out, "      ● a · pi › Go")
	has(out, "needs you")
	has(out, "09:26 ✕ c · pi › Fail")
	has(out, "failed")
	has(out, "09:25 ✓ d · Review › End")
	has(out, "09:15 ○ d · Review › Stop")
	has(out, "stopped")
	has(V.activity({ runs_read = true }, { r[2] }, 80, 5, now), "─ 1 run ╮")
	local short = V.activity({ runs_read = true }, r, 80, 5, now)
	equal(#short, 5, "a short box")
	lacks(short, "Fail")
end

function tests.activity_scrolls()
	local runs = {}
	for i = 1, 9 do
		runs[i] = { at = now - 60 * i, text = "Run " .. i, ms = 5000 }
	end
	local r = D.rows({ agents = { { session = "a", agent = "pi", state = "working", runs = runs } } })
	local o = {}
	local function draw(cols, folded)
		local out = V.activity({ runs_read = true }, r, cols, 7, now, folded, "activity", o)
		fits(out, cols, "at " .. cols)
		return out
	end
	local out = draw(80)
	equal(#out, 7, "a short box")
	has(out, "1 running · 1–4 of 9 runs ╮")
	has(out, "Run 4")
	lacks(out, "Run 5")
	equal(o.more, true, "more runs")
	o.scroll = 99
	out = draw(80)
	equal(o.scroll, 5, "kept in range")
	has(out, "6–9 of 9 runs")
	has(out, "Run 9")
	lacks(out, "Run 5")
	has(draw(40), "╭ LAST ACTIVITY ─")
	has(draw(40), "─ 6–9 of 9 runs ╮")
	lacks(draw(40), "1 running")
	has(draw(80, { activity = true }), "1 running · 9 runs ╴")
	V.activity({ runs_read = true }, r, 80, 20, now, nil, "activity", o)
	equal(o.scroll, 0, "all in view")
	equal(o.more, false, "no more")
end

function tests.activity_without_runs()
	has(V.activity({ runs_read = true }, {}, 80, 5, now), "No runs in the last hour.")
	local out = V.activity({ runs_read = false }, {}, 80, 5, now)
	has(out, "Loading runs…")
	lacks(out, "No runs")
	lacks(out, "0 runs")
	out = V.activity({ runs_read = true, runs_cut = true }, {}, 80, 5, now)
	has(out, "Runs left out: too much data.")
	lacks(out, "No runs")
	lacks(out, "0 runs")
end

function tests.folds_and_shows_the_focus()
	for _, cols in ipairs({ 80, 40, 35 }) do
		local out = V.activity(data, rows, cols, 7, now, { activity = true }, "activity")
		equal(#out, 2, "only the title at " .. cols)
		equal(out[2].box, "activity", "its box at " .. cols)
		local title = cols == 80 and "▸ LAST ACTIVITY (1 HOUR)" or "▸ LAST ACTIVITY"
		equal(style(out, title).reverse, true, "the focus at " .. cols)
	end
	equal(style(V.activity(data, rows, 80, 7, now), "LAST ACTIVITY (1 HOUR)").reverse, nil, "without it")
end

function tests.fits_any_width()
	for cols = 1, 80 do
		local activity = V.activity(data, rows, cols, 7, now)
		equal(#activity, 7, "rows at " .. cols)
		fits(activity, cols, "at " .. cols)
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
print("test_dashboard_chat: " .. #names .. " passed")
