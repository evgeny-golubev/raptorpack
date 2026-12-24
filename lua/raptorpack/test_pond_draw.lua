-- Run: sh tools/test-server.sh (a throwaway Rex Server).
-- UPDATE=1 rewrites the golden testdata/snap/pond/members.w40.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local modules = { "format", "theme", "box_agents_open", "pond_scene", "pond_sprites" }
for _, name in ipairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = dofile(dir .. name .. ".lua")
end
local P = dofile(dir .. "pond_draw.lua")
for _, name in ipairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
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

local function read(path)
	local file = io.open(path, "r")
	if not file then
		return nil
	end
	local s = file:read("*a")
	file:close()
	return s
end

--- The cell (from 1) where `needle` starts on the screen.
local function find(rows, needle)
	for y, row in ipairs(rows) do
		local line = text(row)
		local at = line:find(needle, 1, true)
		if at then
			return rex.text.width(line:sub(1, at - 1)) + 1, y
		end
	end
	error(needle .. ": not in\n" .. screen(rows), 2)
end

local data = rex.json.decode(assert(read(snap_dir .. "pond_members.json"))).data

local tests = {}

function tests.golden()
	local got = screen((P.draw(data, 40, 20, 0, now)))
	local path = snap_dir .. "pond/members.w40.txt"
	if os.getenv("UPDATE") == "1" then
		local file = assert(io.open(path, "w"))
		file:write(got)
		file:close()
		return
	end
	local want = read(path)
	if got ~= want then
		error(path .. ": got\n" .. got .. "want\n" .. tostring(want))
	end
end

function tests.ticks_animate()
	local first = screen((P.draw(data, 40, 20, 0, now)))
	equal(first ~= screen((P.draw(data, 40, 20, 1, now))), true, "another tick, other rows")
	equal(first, screen((P.draw(data, 40, 20, 0, now))), "the same tick, the same rows")
end

function tests.fits_any_size()
	local wide = {
		members = {
			{
				block = "b1",
				agent = "claude",
				name = "日本語の名前がとても長いので切られる",
				state = "working",
			},
			{ block = "b2", agent = "codex", name = "x日本語の名前がとても長い", state = "idle" },
		},
	}
	for _, d in ipairs({ data, wide }) do
		for cols = 1, 130 do
			for _, height in ipairs({ 1, 2, 3, 7, 12 }) do
				local rows = P.draw(d, cols, height, cols, now)
				equal(#rows, height, "rows at " .. cols .. "x" .. height)
				for i, row in ipairs(rows) do
					local w = rex.text.width(text(row))
					if w > cols then
						error("row " .. i .. " is " .. w .. " cells, more than " .. cols)
					end
				end
			end
		end
	end
	equal(#P.draw(data, 0, 0, 0, now), 0, "no size, no rows")
end

function tests.quick()
	local best = math.huge
	for tick = 1, 5 do
		local start = os.clock()
		P.draw(data, 120, 12, tick, now)
		best = math.min(best, os.clock() - start)
	end
	if best >= 0.02 then
		error(string.format("a 120x12 frame took %.1f ms, want under 20", best * 1000))
	end
end

function tests.colours()
	local rows = P.draw(data, 120, 3, 0, now)
	local seen = {}
	for _, row in ipairs(rows) do
		for _, s in ipairs(row) do
			seen[s[2] and s[2].fg or ""] = true
		end
	end
	equal(seen["#d97757"], true, "the busy main crab in Claude's accent")
	equal(seen["#D97757"], true, "its name too")
end

--- How many cells of the row have this colour.
local function cells(row, colour)
	local n = 0
	for _, s in ipairs(row) do
		if s[2] and (s[2].fg == colour or s[2].bg == colour) then
			n = n + rex.text.width(s[1])
		end
	end
	return n
end

function tests.hat_and_eyes_in_every_step()
	local function draw(model, effort, tick)
		local member = { block = "b", agent = "claude", name = "c", state = "working", model = model, effort = effort }
		return P.draw({ members = { member } }, 40, 3, tick, now)
	end
	for tick = 0, 11 do
		equal(cells(draw("Opus", "high", tick)[1], "#f5c542"), 4, "the crown at step " .. tick)
		for _, effort in ipairs({ "max", "xhigh", "high", "medium", "low" }) do
			equal(cells(draw("Opus", effort, tick)[2], "#1f1e1d"), 2, effort .. "'s eyes at step " .. tick)
		end
		for _, model in ipairs({ "Fable", "Sonnet", "Haiku" }) do
			equal(cells(draw(model, nil, tick)[2], "#1f1e1d"), 2, model .. "'s eyes at step " .. tick)
		end
	end
end

function tests.empty_pond()
	for _, d in ipairs({ false, {} }) do
		local rows, hits = P.draw(d or nil, 40, 6, 0, now)
		equal(#rows, 6, "every row")
		equal(screen(rows), string.rep("\n", 6), "no crabs")
		equal(#hits, 0, "nothing to click")
	end
end

function tests.counts_the_rest()
	local rows, hits = P.draw(data, 40, 8, 0, now)
	find(rows, "+4")
	find(rows, "more crabs")
	equal(#hits, 1, "only the main crab has a block")
end

function tests.clicks()
	local rows, hits = P.draw(data, 40, 20, 0, now)
	for name, block in pairs({ ["claude-1"] = "block:1", ["codex-1"] = "block:2", ["pi-1"] = "block:3" }) do
		local x, y = find(rows, name)
		equal(P.block_at(hits, x, y), block, name .. "'s label")
		equal(P.block_at(hits, 1, y + 2), block, name .. "'s crab")
		equal(P.block_at(hits, 40, y), nil, "right of " .. name)
		equal(P.block_at(hits, 1, y + 3), nil, "below " .. name)
	end
	local x, y = find(rows, "Fix the token")
	equal(P.block_at(hits, x, y), nil, "a subagent")
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
for _, name in ipairs(names) do
	tests[name]()
end
print("test_pond_draw: " .. #names .. " passed")
