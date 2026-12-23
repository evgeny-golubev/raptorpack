-- Run: sh tools/test-server.sh (a throwaway Rex Server).
-- UPDATE=1 rewrites the goldens testdata/snap/*.w40.txt and *.w24.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local modules = { "format", "theme", "snap", "box_main", "tabs", "settings_page", "view" }
local M = {}
for _, name in ipairs(modules) do
	M[name] = dofile(dir .. name .. ".lua")
	package.loaded["extensions.raptorpack." .. name] = M[name]
end
for _, name in ipairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
local view, snap_dir = M.view, dir .. "../../testdata/snap/"
local update = os.getenv("UPDATE") == "1"

-- os.time of a table is local time, so the header shows 09:30 in any zone.
local clock = tostring(os.time({ year = 2026, month = 12, day = 23, hour = 9, min = 30 }))
local getenv = os.getenv
os.getenv = function(name)
	if name == "RAPTORPACK_TEST_CLOCK" then
		return clock
	end
	return getenv(name)
end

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

local function has(rows, needle, what)
	for _, row in ipairs(rows) do
		if text(row):find(needle, 1, true) then
			return
		end
	end
	error((what or needle) .. ": not in\n" .. screen(rows), 2)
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
	local f = io.open(path, "r")
	if not f then
		return nil
	end
	local s = f:read("*a")
	f:close()
	return s
end

local function load(name)
	return rex.json.decode(assert(read(snap_dir .. name .. ".json"), name))
end

local function fixtures()
	local names = {}
	local r = rex.exec({ "/bin/ls", snap_dir })
	assert(r and r.ok, "ls " .. snap_dir .. ": " .. tostring(r and r.stderr))
	for file in r.stdout:gmatch("[^\n]+") do
		local name = file:match("^(.+)%.json$")
		if name and name ~= "names" then
			names[#names + 1] = name
		end
	end
	return names
end

local tests = {}

function tests.clock_from_env()
	equal(view.clock(), tonumber(clock), "RAPTORPACK_TEST_CLOCK")
end

function tests.goldens()
	local names = fixtures()
	equal(#names > 0, true, "fixtures")
	for _, name in ipairs(names) do
		local env = load(name)
		for _, cols in ipairs({ 40, 24 }) do
			local rows = view.rows(env, cols, {})
			fits(rows, cols, name .. " at " .. cols)
			local path = snap_dir .. name .. ".w" .. cols .. ".txt"
			local got = screen(rows)
			if update then
				local f = assert(io.open(path, "w"))
				f:write(got)
				f:close()
			else
				local want = read(path)
				if got ~= want then
					error(path .. ": got\n" .. got .. "want\n" .. tostring(want))
				end
			end
		end
	end
end

function tests.goldens_show_the_agent()
	for _, cols in ipairs({ 40, 24 }) do
		local golden = assert(read(snap_dir .. "one_agent.w" .. cols .. ".txt"))
		for _, needle in ipairs({ "claude-1", "working", "⎇ main" }) do
			equal(golden:find(needle, 1, true) ~= nil, true, needle .. " in one_agent.w" .. cols)
		end
	end
end

function tests.fits_any_width()
	for _, name in ipairs(fixtures()) do
		local env = load(name)
		for cols = 1, 60 do
			fits(view.rows(env, cols, {}, "reconnecting…", "an error that is rather long"), cols, name)
		end
	end
	equal(#view.rows(load("one_agent"), 0, {}), 0, "no columns")
end

function tests.banner_on_top()
	local env = load("one_agent")
	for _, banner in ipairs({
		"RaptorPack updated: restart the plugin",
		"reconnecting…",
		"Rex link down: run raptorpack doctor",
	}) do
		local rows = view.rows(env, 40, {}, banner)
		equal(text(rows[2]), banner, "row under the header")
		local want = banner == "reconnecting…" and "yellow" or "red"
		equal(rows[2][1][2].fg, want, banner .. " colour")
	end
	local rows = view.rows(env, 40, {}, nil, "focus failed")
	equal(text(rows[2]), "! focus failed", "toast")
end

function tests.error_without_a_toast()
	local env = load("one_agent")
	env.data.error = "transcript unreadable"
	local rows = view.rows(env, 40, {})
	equal(text(rows[2]), "! transcript unreadable", "error row")
	rows = view.rows(env, 40, {}, nil, "focus failed")
	equal(text(rows[2]), "! focus failed", "toast first")
	equal(text(rows[3]), "! transcript unreadable", "then the error")
end

function tests.other_schema_shows_no_data()
	local env = load("one_agent")
	env.schema, env.data.members = 2, { "not a member" }
	local rows = view.rows(env, 40, {}, "RaptorPack updated: restart the plugin")
	equal(text(rows[2]), "RaptorPack updated: restart the plugin", "banner")
	has(rows, "No agents in this tab")
end

function tests.no_snapshot_yet()
	local rows = view.rows(nil, 40, {}, "reconnecting…")
	equal(text(rows[2]), "reconnecting…", "banner")
	has(rows, "No agents in this tab")
end

function tests.folded_session()
	local rows = view.rows(load("one_agent"), 40, { session = true })
	local last = text(rows[#rows])
	equal(last:find("▸ SESSION", 1, true) ~= nil, true, "folded title: " .. last)
	equal(rows[#rows].box, "session", "title row's box")
	equal(screen(rows):find("claude-1", 1, true), nil, "folded body")
end

function tests.place()
	local function header(data)
		return text(view.header(data, 40))
	end
	local data = { repo = "/src/app/", worktree = "/wt/feature", tab = "demo" }
	equal(header(data):find("09:30  app", 1, true) ~= nil, true, "repo: " .. header(data))
	data.repo = nil
	equal(header(data):find("09:30  feature", 1, true) ~= nil, true, "worktree: " .. header(data))
	data.worktree = nil
	equal(header(data):find("09:30  demo", 1, true) ~= nil, true, "tab: " .. header(data))
	equal(header({}):find("RaptorPack", 1, true) ~= nil, true, "fallback")
	equal(header(data):sub(-#view.gear), view.gear, "gear last")
	equal(text(view.header(data, 40, true)):find(view.gear, 1, true), nil, "no gear")
end

function tests.agent_rows()
	local rows = view.rows(load("two_agents"), 40, {})
	local found
	for _, row in ipairs(rows) do
		if text(row):find("codex-1", 1, true) then
			found = row.agent
		end
	end
	equal(found, "block:2", "the selected member's name row")
	equal(rows[1].agent, nil, "header")
end

function tests.states()
	local state = M.box_main.state
	equal(state({ state = "blocked" }), "needs you", "blocked")
	equal(state({ state = "idle", asked = 1 }), "needs you", "asked")
	equal(state({ state = "working" }), "working", "working")
	equal(state({ state = "done" }), "idle", "done")
	equal(state({ state = "unknown" }), "?", "unknown")
end

function tests.tabs()
	local tabs = M.tabs
	local list = tabs.list()
	equal(#list, 1, "one tab")
	equal(list[1].label, "Session", "label")
	equal(tabs.index(list, "session"), 1, "index")
	equal(tabs.index(list, "nope"), 1, "unknown index")
	local row, hits = tabs.bar(list, 1, 40)
	equal(text(row), " Session ", "bar")
	equal(tabs.hit(hits, 3), 1, "hit")
	equal(tabs.hit(hits, 20), nil, "miss")
	row = tabs.bar(list, 1, 5)
	equal(rex.text.width(text(row)) <= 5, true, "narrow bar")
end

function tests.settings_page()
	local rows = M.settings_page.rows({}, 40)
	has(rows, "SETTINGS")
	has(rows, "Settings arrive in a later update")
	fits(rows, 40, "settings")
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
local ok, err = pcall(function()
	for _, name in ipairs(names) do
		tests[name]()
	end
end)
os.getenv = getenv
if not ok then
	error(err, 0)
end
print("test_view: " .. #names .. " passed")
