-- Run: sh tools/test-server.sh (a throwaway Rex Server).
-- UPDATE=1 rewrites the goldens testdata/snap/boxes/main_*.w40.txt and *.w24.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
package.loaded["extensions.raptorpack.format"] = dofile(dir .. "format.lua")
package.loaded["extensions.raptorpack.theme"] = dofile(dir .. "theme.lua")
local theme = package.loaded["extensions.raptorpack.theme"]
local box = dofile(dir .. "box_main.lua")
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

local function has(rows, needle, want)
	local found = screen(rows):find(needle, 1, true) ~= nil
	if found ~= want then
		error(needle .. (want and ": not in\n" or ": in\n") .. screen(rows), 2)
	end
end

-- The colour of the span with this text.
local function colour(rows, needle)
	for _, row in ipairs(rows) do
		for _, s in ipairs(row) do
			if s[1] == needle then
				return s[2].fg
			end
		end
	end
end

local function fits(rows, cols, what)
	for i, row in ipairs(rows) do
		local w = rex.text.width(text(row))
		if w > cols then
			error(what .. ": row " .. i .. " is " .. w .. " cells, more than " .. cols, 2)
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

local tests = {}

function tests.goldens()
	for _, name in ipairs({ "claude_session", "codex_limits", "long_names", "autopilot" }) do
		local data = load(name)
		for _, cols in ipairs({ 40, 24 }) do
			local rows = box.box(data, cols, now, {})
			fits(rows, cols, name .. " at " .. cols)
			local path = snap_dir .. "boxes/main_" .. name .. ".w" .. cols .. ".txt"
			local got = screen(rows)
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
end

function tests.codex_box()
	local rows = box.box(load("codex_limits"), 40, now, {})
	equal(text(rows[2]):find("gpt-test · main", 1, true) ~= nil, true, "title: " .. text(rows[2]))
	equal(rows[2].box, "main", "title row's box")
	has(rows, "50k/200k", true)
	has(rows, "⟲ 1", true)
	has(rows, "↻2h10m", true)
	has(rows, "↻3d3h", true)
	has(rows, "codex-1", false)
end

function tests.state_on_the_right()
	local data = load("claude_session")
	local m = data.members[1]
	for _, case in ipairs({
		{ "blocked", "● needs you", "red" },
		{ "error", "✕ failed", 209 },
		{ "working", "● working", theme.of("claude").accent },
		{ "done", "✓ done", 114 },
		{ "idle", "○ idle", 245 },
		{ "unknown", "○ idle", 245 },
	}) do
		m.state = case[1]
		local rows = box.box(data, 40, now, {})
		has(rows, case[2], true)
		equal(colour(rows, case[2]), case[3], case[1] .. "'s colour")
	end
	m.asked = 1
	has(box.box(data, 40, now, {}), "● needs you", true)
end

function tests.asks()
	local data = load("claude_session")
	local m = data.members[1]
	m.asks = true
	for state, want in pairs({
		done = "? asks you",
		idle = "? asks you",
		unknown = "? asks you",
		blocked = "● needs you",
		error = "✕ failed",
		working = "● working",
	}) do
		m.state = state
		local rows = box.box(data, 40, now, {})
		has(rows, want, true)
		has(rows, "asks you", want == "? asks you")
		equal(colour(rows, "? asks you"), want == "? asks you" and "yellow" or nil, state .. "'s colour")
	end
	m.state, m.asked = "idle", 1
	local rows = box.box(data, 40, now, {})
	has(rows, "● needs you", true)
	has(rows, "asks you", false)
end

function tests.autopilot()
	local data = load("autopilot")
	local rows = box.box(data, 40, now, {})
	has(rows, "AUTO ● needs you", true)
	equal(colour(rows, "AUTO"), theme.auto[2].fg, "its colour")
	data.members[1].state = "idle"
	rows = box.box(data, 24, now, {})
	has(rows, "AUTO", true)
	has(rows, "○ idle", false)
	has(box.box(data, 30, now, {}), "AUTO ○ idle", true)
	has(box.box(data, 24, now, { main = true }), "AUTO", true)
	data.autopilot = nil
	has(box.box(data, 40, now, {}), "AUTO", false)
	has(box.box(data, 24, now, {}), "○ idle", true)
end

function tests.folded()
	local rows = box.box(load("codex_limits"), 40, now, { main = true })
	equal(#rows, 2, "blank row and title")
	equal(text(rows[2]):find("╶ ▸ gpt-test · main", 1, true) ~= nil, true, "folded title: " .. text(rows[2]))
	equal(rows[2].box, "main", "folded title's box")
	rows = box.box(load("codex_limits"), 24, now, { main = true })
	equal(#rows, 2, "narrow folded")
	equal(text(rows[2]):find("▸ gpt-test", 1, true), 1, "narrow folded title")
end

function tests.focused_title_reversed()
	local rows = box.box(load("codex_limits"), 40, now, {}, "main")
	equal(rows[2][2][2].reverse, true, "reversed title")
	rows = box.box(load("codex_limits"), 40, now, {}, "gate")
	equal(rows[2][2][2].reverse, nil, "another box's focus")
end

function tests.no_limits_row()
	local data = load("codex_limits")
	data.limits = nil
	local rows = box.box(data, 40, now, {})
	has(rows, "5h", false)
	has(rows, "↻", false)
	has(box.box(load("claude_session"), 40, now, {}), "↻", false)
end

function tests.reading()
	local rows = box.box(load("error_reading"), 40, now, {})
	equal(text(rows[3]):find("reading 40%", 1, true) ~= nil, true, "reading row: " .. text(rows[3]))
	equal(rows[3][2][2].dim, true, "dim")
	has(box.box(load("claude_session"), 40, now, {}), "reading", false)
end

function tests.nothing_yet()
	local rows = box.box(
		{ members = { { block = "b", agent = "codex", name = "codex-1", state = "idle" } } },
		40,
		now,
		{}
	)
	has(rows, "codex-1 · main", true)
	has(rows, "Nothing from codex-1 yet.", true)
	has(box.box({}, 40, now, {}), "agent · main", true)
end

function tests.fits_any_width()
	for _, name in ipairs({ "claude_session", "codex_limits", "long_names", "error_reading", "big", "autopilot" }) do
		local data = load(name)
		for cols = 1, 60 do
			fits(box.box(data, cols, now, {}), cols, name)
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
print("test_box_main: " .. #names .. " passed")
