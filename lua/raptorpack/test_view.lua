-- Run: sh tools/test-server.sh (a throwaway Rex Server).
-- UPDATE=1 rewrites the goldens testdata/snap/*.w40.txt and *.w24.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local modules = {
	"format",
	"theme",
	"snap",
	"box_main",
	"box_gate_plan",
	"box_agents_open",
	"box_turn_log",
	"tabs",
	"settings_page",
	"box_chat",
	"box_routines",
	"view",
	"dashboard_data",
	"dashboard_cards",
}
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

-- The golden clock, 2026-12-23 09:30 UTC; tools/testlib.sh sets TZ=UTC.
local clock = "1798018200"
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
		if name and name ~= "names" and load(name).kind == "sidecar" then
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
		for _, needle in ipairs({ "Opus 4.7 · main", "⎇ main", "43%" }) do
			equal(golden:find(needle, 1, true) ~= nil, true, needle .. " in one_agent.w" .. cols)
		end
	end
end

function tests.fits_any_width()
	for _, name in ipairs(fixtures()) do
		local env = load(name)
		for cols = 1, 60 do
			fits(
				view.rows(env, cols, { banner = "reconnecting…", toast = "an error that is rather long" }),
				cols,
				name
			)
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
		local rows = view.rows(env, 40, { banner = banner })
		equal(text(rows[2]), banner, "row under the header")
		local want = banner == "reconnecting…" and "yellow" or "red"
		equal(rows[2][1][2].fg, want, banner .. " colour")
	end
	local rows = view.rows(env, 40, { toast = "focus failed" })
	equal(text(rows[2]), "! focus failed", "toast")
end

function tests.error_without_a_toast()
	local env = load("one_agent")
	env.data.error = "transcript unreadable"
	local rows = view.rows(env, 40, {})
	equal(text(rows[2]), "! transcript unreadable", "error row")
	rows = view.rows(env, 40, { toast = "focus failed" })
	equal(text(rows[2]), "! focus failed", "toast first")
	equal(text(rows[3]), "! transcript unreadable", "then the error")
end

function tests.other_schema_shows_no_data()
	local env = load("one_agent")
	env.schema, env.data.members = 2, { "not a member" }
	local rows = view.rows(env, 40, { banner = "RaptorPack updated: restart the plugin" })
	equal(text(rows[2]), "RaptorPack updated: restart the plugin", "banner")
	has(rows, "No agents in this tab")
end

function tests.no_snapshot_yet()
	local rows = view.rows(nil, 40, { banner = "reconnecting…" })
	equal(text(rows[2]), "reconnecting…", "banner")
	has(rows, "No agents in this tab")
end

local function boxes_of(rows)
	local ids = {}
	for _, row in ipairs(rows) do
		if row.box then
			ids[#ids + 1] = row.box
		end
	end
	return table.concat(ids, " ")
end

function tests.folded_main()
	local rows = view.rows(load("one_agent"), 40, { folded = { main = true } })
	has(rows, "▸ Opus 4.7 · main")
	equal(boxes_of(rows), "main agents routines", "title rows' boxes")
	equal(screen(rows):find("Fix the login", 1, true), nil, "folded body")
end

function tests.folded_members()
	local rows = view.rows(load("two_agents"), 40, { folded = { members = true } })
	has(rows, "▸ MEMBERS")
	for _, row in ipairs(rows) do
		equal(row.agent, nil, "folded MEMBERS has no member rows")
	end
end

function tests.one_member_has_no_members_box()
	for _, name in ipairs({ "one_agent", "open_items", "big" }) do
		local rows = view.rows(load(name), 40, {})
		equal(screen(rows):find("MEMBERS", 1, true), nil, name)
		for _, row in ipairs(rows) do
			equal(row.agent, nil, name .. ": a member row")
		end
	end
end

function tests.box_order()
	local rows = view.rows(load("claude_session"), 40, {})
	local ids = {}
	for _, row in ipairs(rows) do
		if row.box then
			ids[#ids + 1] = row.box
		end
	end
	equal(table.concat(ids, " "), "members main gate plan agents open routines receipt log", "boxes")
	local env = load("open_items")
	env.data.log = { { at = tonumber(clock), who = "claude", text = "hidden", kind = "prompt" } }
	ids = {}
	for _, row in ipairs(view.rows(env, 40, {})) do
		ids[#ids + 1] = row.box
	end
	equal(table.concat(ids, " "), "main agents open routines", "no turn and no gate: no LOG")
end

local function held_rows(rows)
	local out = {}
	for _, row in ipairs(rows) do
		if row.held then
			out[#out + 1] = row
		end
	end
	return out
end

function tests.chat_between_the_last_turn_and_log()
	local env = load("claude_session")
	env.data.talk = load("chat_talk").data.talk
	equal(boxes_of(view.rows(env, 40, {})), "members main gate plan agents open routines receipt chat log", "boxes")
end

function tests.chat_under_open()
	for _, cols in ipairs({ 40, 24 }) do
		local golden = screen(view.rows(load("chat_talk"), cols, {}))
		local open, chat = golden:find("OPEN", 1, true), golden:find("CHAT", 1, true)
		equal(open ~= nil and chat ~= nil and open < chat, true, "OPEN then CHAT at " .. cols)
		equal(golden:find("holds", 1, true) ~= nil, true, "held row at " .. cols)
	end
	local rows = view.rows(load("chat_talk"), 40, {})
	equal(boxes_of(rows), "members main agents open routines chat", "boxes")
	equal(#held_rows(rows) > 0, true, "held rows")
	for _, row in ipairs(held_rows(rows)) do
		equal(row.held, 5, "row.held")
	end
end

function tests.chat_for_a_member_without_held()
	local env = load("chat_talk")
	env.data.selected = "block:1"
	local rows = view.rows(env, 40, {})
	equal(#held_rows(rows), 0, "no held row for claude-1")
	equal(screen(rows):find("holds request", 1, true), nil, "no held text")
	has(rows, "CHAT")
end

function tests.held_without_a_request_number()
	local env = load("chat_talk")
	local held = env.data.talk.held
	held[#held + 1] = { name = held[1].name, from = "x", why = "no number" }
	held[#held + 1] = { name = held[1].name, request = "x", why = "not a number" }
	local rows = view.rows(env, 40, {})
	equal(#held_rows(rows) > 0, true, "the good one stays")
	for _, row in ipairs(held_rows(rows)) do
		equal(row.held, 5, "row.held")
	end
	equal(screen(rows):find("number", 1, true), nil, "the bad ones left out")
end

function tests.held_selection_is_reversed()
	local function reversed(rows)
		for _, row in ipairs(held_rows(rows)) do
			for _, span in ipairs(row) do
				if span[2] and span[2].reverse then
					return true
				end
			end
		end
		return false
	end
	local env = load("chat_talk")
	equal(reversed(view.rows(env, 40, {})), false, "not selected")
	equal(reversed(view.rows(env, 40, { held = 5 })), true, "selected")
	equal(reversed(view.rows(env, 40, { held = 6 })), false, "another request")
end

function tests.ask_selection_is_reversed()
	local env = load("question")
	local function ask_row(o)
		for _, row in ipairs(view.rows(env, 40, o)) do
			if row.ask then
				equal(row.ask, env.data.ask.id, "row.ask")
				return row
			end
		end
		error("no row of the question")
	end
	local function reversed(row)
		for _, span in ipairs(row) do
			if span[2] and span[2].reverse then
				return true
			end
		end
		return false
	end
	has({ ask_row({}) }, "? Keep the CSV format? +1")
	equal(reversed(ask_row({})), false, "not selected")
	equal(reversed(ask_row({ ask = env.data.ask.id })), true, "selected")
	equal(reversed(ask_row({ ask = "another" })), false, "another question")
end

local function run_rows(rows)
	local out = {}
	for _, row in ipairs(rows) do
		if row.run then
			out[#out + 1] = row
		end
	end
	return out
end

local function reversed_text(rows)
	local out = {}
	for _, row in ipairs(rows) do
		for _, span in ipairs(row) do
			if span[2] and span[2].reverse then
				out[#out + 1] = span[1]
			end
		end
	end
	return table.concat(out)
end

function tests.hub_runs_goldens_show_the_runs()
	for _, cols in ipairs({ 40, 24 }) do
		local golden = assert(read(snap_dir .. "hub_runs.w" .. cols .. ".txt"))
		for _, needle in ipairs({ "AGENTS · 1 r", "↗ codex", "stub line 2" }) do
			equal(golden:find(needle, 1, true) ~= nil, true, needle .. " in hub_runs.w" .. cols)
		end
	end
	local golden = assert(read(snap_dir .. "hub_runs.w40.txt"))
	equal(golden:find("0 own · ↗ 3 external", 1, true) ~= nil, true, "the title's count")
	for _, name in ipairs({ "codex-2 ↗", "pi-1 ↗", "claude-2 ↗" }) do
		equal(golden:find(name, 1, true) ~= nil, true, name .. " in MEMBERS")
	end
	for _, task in ipairs({ "Pair on the token", "Fix the flaky", "Draft the" }) do
		equal(golden:find(task, 1, true), nil, task .. " stays out of AGENTS")
	end
end

function tests.runs_without_external()
	local env = load("hub_runs")
	for _, r in ipairs(env.data.runs) do
		r.external = false
	end
	for _, m in ipairs(env.data.members) do
		m.hub = nil
	end
	local rows = view.rows(env, 40, {})
	equal(#run_rows(rows), 0, "no run rows")
	equal(screen(rows):find("↗", 1, true), nil, "no ↗")
end

function tests.runs_without_a_turn()
	local env = load("hub_runs")
	env.data.turn, env.data.gate = nil, nil
	local rows = view.rows(env, 40, {})
	equal(boxes_of(rows), "members main agents routines", "boxes")
	equal(#run_rows(rows) > 0, true, "run rows")
end

function tests.run_selection_is_reversed()
	local env = load("hub_runs")
	equal(reversed_text(view.rows(env, 40, {})), "", "not selected")
	local rows = view.rows(env, 40, { run = "codex-running01" })
	equal(reversed_text(rows):find("↗ codex", 1, true) ~= nil, true, "selected: " .. reversed_text(rows))
	has(rows, "running · float closed")
	for _, row in ipairs(run_rows(rows)) do
		if text(row):find("running · float closed", 1, true) then
			equal(row.run, "codex-running01", "detail row.run")
		end
	end
	rows = view.rows(env, 40, { run = "nope" })
	equal(reversed_text(rows), "", "an unknown run")
end

function tests.held_beside_a_selected_run()
	local env = load("hub_runs")
	env.data.talk = {
		held = { { name = "claude-1", request = 7, from = "codex-1", why = "deploy" } },
	}
	local rows = view.rows(env, 40, { held = 7 })
	equal(#held_rows(rows) > 0, true, "held rows")
	equal(reversed_text(held_rows(rows)) ~= "", true, "held reversed")
	equal(reversed_text(run_rows(rows)), "", "no run reversed")
	rows = view.rows(env, 40, { run = "codex-running01" })
	equal(reversed_text(held_rows(rows)), "", "held not reversed")
	equal(reversed_text(run_rows(rows)) ~= "", true, "run reversed")
end

function tests.routines_come_after_open()
	local env = load("routines")
	env.data.tasks = { { text = "Write it", status = "pending" } }
	equal(boxes_of(view.rows(env, 40, {})), "members main agents open routines", "no turn")
	env.data.turn, env.data.talk = load("claude_session").data.turn, load("chat_talk").data.talk
	local order = boxes_of(view.rows(env, 40, {}))
	equal(order:find("open routines receipt chat", 1, true) ~= nil, true, "after a turn: " .. order)
	env.data.members = nil
	equal(boxes_of(view.rows(env, 40, {})), "agents routines chat", "without members")
	local rows = view.rows(env, 40, { routine = "Triage" })
	for _, row in ipairs(rows) do
		if row.routine == "Triage" then
			equal(row[3][2].reverse, true, "the selected one is reversed")
			return
		end
	end
	error("no Triage row")
end

function tests.agents_and_routines_always_show()
	for _, cols in ipairs({ 40, 24 }) do
		for _, name in ipairs({ "one_agent", "no_agents" }) do
			local rows = view.rows(load(name), cols, {})
			equal(boxes_of(rows):match("agents routines$"), "agents routines", name)
			has(rows, name == "no_agents" and "No agents in this tab" or "None in the last day")
			has(rows, "No routines yet")
			has(rows, "+ add")
			rows = view.rows(load(name), cols, { folded = { agents = true, routines = true } })
			equal(screen(rows):find("No routines yet", 1, true), nil, "folded")
		end
	end
end

function tests.chat_without_members()
	local env = load("chat_talk")
	env.data.members = nil
	local rows = view.rows(env, 40, {})
	has(rows, "No agents in this tab")
	has(rows, "CHAT")
	equal(boxes_of(rows), "agents routines chat", "no agent's boxes")
end

function tests.counts()
	local env = load("claude_session")
	env.data.members[3] = { block = "block:3", agent = "pi", state = "idle", asked = 2, name = "pi-1" }
	local row = text(view.sidecar_header(env.data, 60))
	equal(row:find("1 needs you · 1 working · 1 idle  " .. view.gear, 1, true) ~= nil, true, "counts: " .. row)
	row = text(view.sidecar_header(load("one_agent").data, 40))
	equal(row:find("1 working  " .. view.gear, 1, true) ~= nil, true, "one member: " .. row)
	row = text(view.sidecar_header(env.data, 30))
	equal(row:find("needs you", 1, true), nil, "narrow drops the counts: " .. row)
	equal(row:sub(-#view.gear), view.gear, "the gear stays")
	equal(text(view.sidecar_header({}, 40)):find("·", 1, true), nil, "no members: no counts")
	row = text(view.sidecar_header(env.data, 60, true))
	equal(row:find(view.gear, 1, true), nil, "no gear: " .. row)
	equal(row:find("1 idle", 1, true) ~= nil, true, "no gear keeps the counts: " .. row)
end

function tests.counts_order()
	local members = {}
	for i, state in ipairs({ "idle", "done", "working", "error", "blocked", "done" }) do
		members[i] = { block = "block:" .. i, agent = "pi", state = state }
	end
	local colours = {}
	local row = view.sidecar_header({ members = members }, 80)
	for _, s in ipairs(row) do
		if s[1]:find("^%d+ ") then
			colours[#colours + 1] = tostring(s[2].fg)
		end
	end
	has({ row }, "1 needs you · 1 failed · 1 working · 2 done · 1 idle  " .. view.gear)
	equal(table.concat(colours, " "), "red 209 75 114 245", "colours")
end

function tests.header_with_the_dashboards_agents()
	local agents = M.dashboard_data.rows(load("dashboard").data)
	local all = "2 needs you · 1 failed · 1 working · 1 done · 2 idle"
	local row = text(view.header("All sessions", agents, 80, {}))
	equal(row:find("◷ 09:30  All sessions ", 1, true), 1, "the place: " .. row)
	equal(row:sub(-#all), all, "the counts end the row: " .. row)
	row = text(view.header("All sessions", agents, 90, { { "1–9 of 12" } }))
	equal(row:find(all .. "  1–9 of 12", 1, true) ~= nil, true, "the right end after the counts: " .. row)
	row = text(view.header("All sessions", agents, 40, { { "1–9 of 12" } }))
	equal(row:find("needs you", 1, true), nil, "narrow drops the counts: " .. row)
	equal(row:sub(-#"1–9 of 12"), "1–9 of 12", "narrow keeps the right end")
	equal(text(view.header("home", {}, 40, {})), "◷ 09:30  home", "no agents")
end

--- The same agent has one state in both panels, also in the counts and in TABS.
function tests.the_panels_agree()
	local function spans(rows, needle)
		local out = {}
		for _, row in ipairs(rows) do
			for _, s in ipairs(row) do
				if s[1]:find(needle) then
					out[#out + 1] = s[1]:gsub("^ ", "") .. " " .. tostring((s[2] or {}).fg)
				end
			end
		end
		return table.concat(out, ", ")
	end
	local states = { "blocked", "error", "working", "done", "idle", "unknown" }
	for _, state in ipairs(states) do
		for _, asked in ipairs({ 0, 2 }) do
			for _, asks in ipairs({ false, true }) do
				local what = state .. ", asked " .. asked .. ", asks " .. tostring(asks)
				local function agent(of)
					of.agent, of.name, of.state = "claude", "claude-1", state
					of.asked, of.asks = asked > 0 and asked or nil, asks or nil
					return of
				end
				local members = { agent({ block = "block:1" }) }
				local env = load("two_agents")
				env.data.members[1] = members[1]
				local rows = M.dashboard_data.rows({
					agents = { agent({ block_id = "block:1", session_id = "s", tab_id = "w" }) },
				})
				local look = M.theme.looks[rows[1].state]
				local member
				for _, row in ipairs(view.rows(env, 60, {})) do
					member = row.agent == "block:1" and row or member
				end
				local card = M.dashboard_cards.card(rows[1], 60, { now = 0 })
				local badge = M.theme.badge(M.theme.state(members[1]), "claude", asks)[1]
				has({ member }, badge, what .. " in MEMBERS")
				has({ card[1] }, badge, what .. " on the card")
				equal(spans({ card[1] }, "^ ?%?%d"), spans({ member }, "^ ?%?%d"), what .. ": the open requests")
				local header = text(view.sidecar_header({ members = members }, 60, true))
				local counts = "1 " .. look.label
				equal(header:sub(-#counts), counts, what .. ": the sidecar's counts")
				header = text(view.header("All", rows, 60, {}))
				equal(header:sub(-#counts), counts, what .. ": the Dashboard's counts")
				equal(M.dashboard_data.tabs(rows)[1].state, M.theme.state(members[1]), what .. ": the tab's mark")
			end
		end
	end
end

function tests.notices()
	equal(#view.notices(40), 0, "none")
	equal(#view.notices(40, nil, "", " "), 0, "empty texts")
	local rows = view.notices(40, "reconnecting…", "focus\nfailed", "no link")
	equal(screen(rows), "reconnecting…\n! focus failed\n! no link\n", "their order")
	equal(rows[1][1][2].fg, "yellow", "reconnecting")
	equal(rows[2][1][2].fg, "red", "toast")
	fits(view.notices(12, "Rex link down: run raptorpack doctor", "an error that is long"), 12, "narrow")
end

function tests.gear_row()
	for _, name in ipairs({ "no_agents", "one_agent", "two_agents" }) do
		local rows, gear = view.rows(load(name), 40, { banner = "reconnecting…" })
		equal(gear, 1, name .. " gear row")
		equal(text(rows[gear]):sub(-#view.gear), view.gear, name .. " gear on its row")
		rows, gear = view.rows(load(name), 40, { no_gear = true })
		equal(gear, nil, name .. " no gear row")
		equal(text(rows[1]):find(view.gear, 1, true), nil, name .. " no gear")
	end
end

function tests.big_is_fast()
	local env = load("big")
	local worst = 0
	for _ = 1, 5 do
		local start = os.clock()
		view.rows(env, 40, {})
		worst = math.max(worst, os.clock() - start)
	end
	equal(worst < 0.1, true, "big in " .. math.floor(worst * 1000) .. " ms")
end

function tests.place()
	local function header(data)
		return text(view.sidecar_header(data, 40))
	end
	local data = { repo = "/src/app/", worktree = "/wt/feature", tab = "demo" }
	equal(header(data):find("09:30  app", 1, true) ~= nil, true, "repo: " .. header(data))
	data.repo = nil
	equal(header(data):find("09:30  feature", 1, true) ~= nil, true, "worktree: " .. header(data))
	data.worktree = nil
	equal(header(data):find("09:30  demo", 1, true) ~= nil, true, "tab: " .. header(data))
	equal(header({}):find("RaptorPack", 1, true) ~= nil, true, "fallback")
	equal(header(data):sub(-#view.gear), view.gear, "gear last")
end

function tests.member_rows()
	local function members(picked, cols)
		local out = {}
		for _, row in ipairs(view.rows(load("two_agents"), cols or 40, { picked = picked })) do
			if row.agent then
				out[#out + 1] = row.agent .. "=" .. text(row)
			end
		end
		return table.concat(out, "\n")
	end
	equal(
		members(),
		"block:1=│   ● claude-1  ● working  Fix the 43% │\n"
			.. "block:2=│ ▸ ● codex-1  ○ idle  Write the test  │",
		"selected"
	)
	equal(members("block:1"):find("block:1=│ ▸ ● claude-1", 1, true) ~= nil, true, "picked")
	equal(members(nil, 24):find("block:1=  ● claude-1  ● wor… 43%", 1, true) ~= nil, true, members(nil, 24))
	local env = load("two_agents")
	env.data.members[2].asked = 3
	env.data.members[2].used = 95
	local rows = view.rows(env, 40, {})
	has(rows, "?3 95%", "asked and ctx")
	has(rows, "needs you", "asked is needs you")
end

function tests.autopilot_in_members()
	local env = load("autopilot")
	for _, cols in ipairs({ 40, 24 }) do
		env.data.members[1].asked, env.data.members[1].used = nil, nil
		for _, row in ipairs(view.rows(env, cols, {})) do
			if row.agent then
				local at = text(row):find("AUTO", 1, true)
				equal(at ~= nil, row.agent == "block:1", row.agent .. "'s mark at " .. cols)
			end
		end
		env.data.members[1].asked, env.data.members[1].used = 2, 43
		has(view.rows(env, cols, {}), "AUTO ?2 43%")
	end
end

function tests.reports_in_members()
	local env = load("reports")
	local function member(cols, fields)
		local m =
			{ block = "block:2", agent = "codex", name = "codex-1", hub = true, title = "Write it", state = "idle" }
		for k, v in pairs(fields) do
			m[k] = v
		end
		env.data.members[2] = m
		local rows = view.rows(env, cols, {})
		fits(rows, cols, "members at " .. cols)
		for _, row in ipairs(rows) do
			if row.agent == "block:2" then
				return row, (text(row):gsub("^│ ", ""):gsub(" │$", ""))
			end
		end
	end
	local function says(what, want, cols, fields)
		local _, got = member(cols, fields)
		equal(got, want, what)
	end
	local stage = { kind = "implementing", text = "an index" }
	local good = { kind = "good", text = "Fixed" }
	local bad = { kind = "bad", text = "2 of the tests still fail" }
	says(
		"a stage",
		"  ● codex-1 ↗  ● working  implementing · an index       ",
		60,
		{ state = "working", stage = stage }
	)
	says(
		"a cut stage",
		"  ● codex-1 ↗  ● working  impleme… 43%",
		42,
		{ state = "working", stage = stage, used = 43 }
	)
	says(
		"blocked",
		"  ● codex-1 ↗  ● needs you  implementing · an index     ",
		60,
		{ state = "blocked", stage = stage }
	)
	says("a result", '  ● codex-1 ↗  ✓ idle  "Fixed"      ', 40, { result = good })
	says("a done agent", '  ● codex-1 ↗  ✗ done  "2 of the t… ', 40, { state = "done", result = bad })
	says("before the model", '  ● codex-1 ↗  ✗ idle  "2 of the t… ', 40, { result = bad, model = "GPT 5.5" })
	says(
		"the model where all fits",
		'  ● codex-1 ↗ · GPT 5.5  ✓ idle  "Fixed"                ',
		60,
		{ result = good, model = "GPT 5.5" }
	)
	says("with the context", '  ● codex-1 ↗  ✗ idle  "2 of th… 43%', 40, { result = bad, used = 43 })
	says("a failed agent", '  ● codex-1 ↗  ✕ failed  "Fixed"    ', 40, { state = "error", result = good })
	says("one that asks", '  ● codex-1 ↗  ? asks you  "Fixed"  ', 40, { asks = true, result = good })
	says("one with requests", '  ● codex-1 ↗  ● needs you  "Fix… ?1', 40, { asked = 1, result = good })
	says("at 24", "  ● codex-1 ↗  ✓ idle   ", 24, { result = good })
	local row = member(40, { result = bad })
	for _, s in ipairs(row) do
		if s[1] == "✗" then
			equal(s[2].fg, "red", "the mark's colour")
		elseif s[1]:find("tests", 1, true) then
			equal(s[2], nil, "its words in none")
		end
	end
end

function tests.states()
	for _, case in ipairs({
		{ "blocked", "● needs you", "red" },
		{ "error", "✕ failed", 209 },
		{ "working", "● working", M.theme.of("codex").accent },
		{ "done", "✓ done", 114 },
		{ "idle", "○ idle", 245 },
		{ "unknown", "○ idle", 245 },
	}) do
		local env = load("two_agents")
		env.data.members[2].state = case[1]
		local colour
		for _, row in ipairs(view.rows(env, 40, {})) do
			for _, s in ipairs(row.agent == "block:2" and row or {}) do
				if s[1] == case[2] then
					colour = s[2].fg
				end
			end
		end
		equal(colour, case[3], case[1] .. "'s mark, name and colour in MEMBERS")
	end
	equal(M.theme.state({ state = "idle", asked = 1 }), "blocked", "asked")
end

function tests.asks()
	local function drawn(state, asks, asked)
		local env = load("two_agents")
		local m = env.data.members[2]
		m.state, m.asks, m.asked = state, asks, asked
		local rows = view.rows(env, 60, {})
		for _, row in ipairs(rows) do
			if row.agent == "block:2" then
				return row, text(rows[1])
			end
		end
	end
	for _, state in ipairs({ "done", "idle" }) do
		local row, header = drawn(state, true)
		has({ row }, "? asks you")
		equal(text(row):find(state, 1, true), nil, state .. " in MEMBERS")
		for _, s in ipairs(row) do
			if s[1] == "? asks you" then
				equal(s[2].fg, "yellow", "its colour")
			end
		end
		local _, plain_header = drawn(state)
		equal(header, plain_header, "the counts of a " .. state .. " agent that asks")
		has({ { { header } } }, "1 " .. state)
	end
	for _, case in ipairs({
		{ "blocked", "● needs you" },
		{ "working", "● working" },
		{ "idle", "● needs you", 1 },
	}) do
		local row = drawn(case[1], true, case[3])
		has({ row }, case[2])
		equal(text(row):find("asks you", 1, true), nil, case[1] .. " asks")
	end
end

function tests.tabs()
	local tabs = M.tabs
	local list = tabs.list()
	equal(#list, 1, "one tab")
	equal(list[1].label, "Session", "label")
	equal(tabs.index(list, "session"), 1, "index")
	equal(tabs.index(list, "nope"), 1, "unknown index")
	local row, hits = tabs.bar(list, 1, 40, {})
	equal(text(row), " Session ", "bar")
	equal(tabs.hit(hits, 3), 1, "hit")
	equal(tabs.hit(hits, 20), nil, "miss")
	row = tabs.bar(list, 1, 5, {})
	equal(rex.text.width(text(row)) <= 5, true, "narrow bar")
end

function tests.settings_page()
	local rows = M.settings_page.rows({}, nil, 40)
	has(rows, "SETTINGS")
	has(rows, "Settings show once the daemon")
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
