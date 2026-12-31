-- Run: sh tools/test-server.sh (a throwaway Rex Server).
-- UPDATE=1 rewrites the goldens testdata/snap/boxes/{agents,open}_*.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local f = dofile(dir .. "format.lua")
package.loaded["extensions.raptorpack.format"] = f
local theme = dofile(dir .. "theme.lua")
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
		return box.open(data, cols, folded, nil, shown_held(data), nil, nil, now)
	end,
}

local tests = {}

function tests.goldens()
	if update then
		rex.exec({ "/bin/mkdir", "-p", snap_dir .. "boxes" })
	end
	local drawn = {
		agents = { "claude_session", "big" },
		open = { "claude_session", "open_items", "chat_talk", "question", "autopilot" },
	}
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
	local hub = load("hub_runs")
	for _, cols in ipairs({ 40, 24 }) do
		local rows = draw.agents(hub, cols)
		fits(rows, cols, "agents of hub_runs at " .. cols)
		golden("agents_hub_runs", rows, cols)
	end
	for _, cols in ipairs({ 40, 24 }) do
		golden("agents_reports", draw.agents(load("reports"), cols), cols)
		local rows = box.agents(load("reports"), cols, now, nil, nil, nil, "claude-good0001")
		golden("agents_report_selected", rows, cols)
	end
	has(draw.agents(load("open_items"), 40), "None in the last day")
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
		has(box.agents(data, 40, now), "No agents in this tab")
		equal(#box.open(data, 40), 0, "open")
	end
	equal(#box.open({ questions = { "", " " }, tasks = { { text = "", status = "pending" } } }, 40), 0, "blank items")
	local old = { agents = { { description = "old", start = now - 90000, last = now - 87000, finished = true } } }
	equal(#box.agents(old, 40, now), 4, "only stale subagents: one row in the box")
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
	for _, name in ipairs({
		"claude_session",
		"open_items",
		"big",
		"chat_talk",
		"hub_runs",
		"question",
		"autopilot",
		"reports",
	}) do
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

function tests.ask_comes_first()
	local data = { ask = { id = "q1", text = "Which color?", count = 3 }, questions = { "Ship it?" } }
	local rows = box.open(data, 40, nil, nil, sample_held(), nil, "q1")
	equal(text(rows[2]):find(" 3 ", 1, true) ~= nil, true, "count on the title: " .. text(rows[2]))
	has({ rows[3] }, "│ ? Which color? +2 ")
	has({ rows[4] }, "? codex-1 holds")
	equal(rows[3].ask, "q1", "its row has its id")
	equal(rows[4].ask, nil, "the request's row has none")
	equal(rows[4].held, 80, "but its number")
	equal(style(rows, "Which color? +2").reverse, true, "selected")
	equal(style(rows, "Ship it?").reverse, nil, "another question")
	equal(style(box.open(data, 40), "Which color? +2").reverse, nil, "not selected")
	data.ask.count = 1
	has(box.open(data, 40), "? Which color?  ")
end

function tests.ask_wraps_whole()
	local ask = { id = "q1", text = "Should the importer keep the old rows, or drop them?", count = 2 }
	local rows = box.open({ ask = ask }, 24, nil, nil, nil, nil, "q1")
	fits(rows, 24, "wrapped")
	has(rows, "+1")
	local marked = 0
	for _, row in ipairs(rows) do
		marked = marked + (row.ask == "q1" and 1 or 0)
	end
	equal(marked, 3, "each of its rows has its id")
end

function tests.countdown_under_the_question()
	local ask = { id = "q1", text = "Which color?", count = 1, answer = "Red" }
	local function open(ends, cols)
		ask.ends = ends
		return box.open({ ask = ask, questions = { "Ship it?" } }, cols or 40, nil, nil, nil, nil, "q1", now)
	end
	for ends, want in pairs({
		[now + 125] = "autopilot · Red in 2m05s",
		[now + 8] = "autopilot · Red in 8s",
		[now + 1] = "autopilot · Red in 1s",
		[now] = "autopilot · Red now",
		[now - 5] = "autopilot · Red now",
	}) do
		local rows = open(ends)
		has({ rows[4] }, "│   " .. want .. " ")
		equal(rows[4].ask, "q1", "a click on it opens the question too")
		equal(style(rows, want).fg, theme.auto[2].fg, "its colour")
		has({ rows[5] }, "? Ship it?")
	end
	equal(screen(open(nil)):find("autopilot", 1, true), nil, "no clock")
	ask.answer = "decides itself"
	has(open(now + 8), "autopilot · decides itself in 8s")
	ask.answer = "Keep the old rows; Import the archived ones too"
	local rows = open(now + 8, 24)
	fits(rows, 24, "a long answer")
	has(rows, "archived ones too in\n  8s")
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

--- The rows of run `id`, by row.run.
local function rows_of(rows, id)
	local out = {}
	for _, row in ipairs(rows) do
		if row.run == id then
			out[#out + 1] = row
		end
	end
	return out
end

local function run(fields)
	local r = { id = "r1", external = true, agent = "codex", kind = "oneshot", start = now - 60 }
	for k, v in pairs(fields) do
		r[k] = v
	end
	return r
end

--- hub_runs with its interactive runs in AGENTS too, as while they start.
local function all_runs()
	local data = load("hub_runs")
	for _, r in ipairs(data.runs) do
		r.external = r.kind ~= "partner"
	end
	return data
end

function tests.hub_runs_rows()
	local rows = draw.agents(all_runs(), 120)
	has(rows, "AGENTS · 3 running")
	has(rows, "0 own · ↗ 5 external")
	has(rows, "● 5: ↗⇄⧉ codex-2 Fix the flaky token test")
	has(rows, "● 4: ↗ codex Run the whole test suite")
	has(rows, "? 3: ↗⇄ pi-1 Draft the release notes")
	has(rows, "✓ 2: ↗ claude Review the login change")
	has(rows, "✗ 1: ↗ agy Summarize the open issues")
	equal(screen(rows):find("claude-2", 1, true), nil, "the partner is a member, not a run row")
	equal(style(rows, "↗⇄⧉ codex-2").fg, theme.of("codex").accent, "the name in the agent's accent")
	equal(style(rows, "↗ agy").fg, theme.of("agy").accent, "agy's accent")
	equal(style(rows, "?").fg, "red", "blocked")
	equal(style(rows, "✗").fg, "red", "failed")
	equal(style(rows, "●").bold, true, "live, bold on an even second")
end

function tests.hub_runs_marks()
	local function mark(fields)
		local rows = box.agents({ runs = { run(fields) } }, 60, now + 1)
		return text(rows[3]):match("^│ (%S+)")
	end
	equal(mark({ state = "running" }), "●", "running")
	equal(mark({ state = "running", blocked = true }), "?", "blocked")
	equal(mark({ state = "done", ["end"] = now }), "✓", "done")
	equal(mark({ state = "failed", ["end"] = now }), "✗", "failed")
	equal(mark({ state = "timeout", ["end"] = now }), "✗", "timeout")
	equal(mark({ state = "stopped", ["end"] = now }), "■", "stopped")
	local rows = box.agents({ runs = { run({ state = "running" }) } }, 60, now + 1)
	equal(style(rows, "●").bold, nil, "not bold on an odd second")
end

function tests.reports()
	local good, bad = { kind = "good", text = "Fixed" }, { kind = "bad", text = "2 fail" }
	local neutral, stage = { kind = "neutral", text = "Nothing" }, { kind = "implementing", text = "an index" }
	local ended = "ended without a result"
	local mint, red, grey = f.colours.mint.fg, "red", f.colours.grey.fg
	for _, case in ipairs({
		{ { state = "running", stage = stage }, "●", theme.of("codex").accent, "implementing · an index" },
		{ { state = "running", blocked = true, stage = stage }, "?", red, "implementing · an index" },
		{ { state = "running", result = good }, "✓", mint, '"Fixed"' },
		{ { state = "done", result = good }, "✓", mint, '"Fixed"' },
		{ { state = "done", result = bad }, "✗", red, '"2 fail"' },
		{ { state = "done", result = neutral }, "■", grey, '"Nothing"' },
		{ { state = "done", no_result = true }, "■", "yellow", ended },
		{ { state = "failed", result = good }, "✗", red, '"Fixed"' },
		{ { state = "timeout", result = good }, "✗", red, '"Fixed"' },
		{ { state = "stopped", result = good }, "■", nil, '"Fixed"' },
		{ { state = "done" }, "✓", mint, "Find it" },
	}) do
		local fields, mark, colour, said = unpack(case)
		fields.task, fields["end"] = "Find it", now
		local what = fields.state .. " " .. said
		local rows = box.agents({ runs = { run(fields) } }, 60, now + 1)
		equal(#rows, 4, what .. " is one row")
		has({ rows[3] }, "│ " .. mark .. " 1: ↗ codex " .. said .. " ")
		equal(style(rows, mark).fg, colour, what .. "'s mark")
		equal(style(rows, " " .. said).fg, said == ended and "yellow" or nil, what .. " in its colour")
	end
end

function tests.a_long_report_takes_the_time_axis()
	local long = { kind = "good", text = "The search takes 20 ms and all of the tests pass" }
	local fields = { state = "done", ["end"] = now, result = long, task = "Make it faster" }
	local rows = box.agents({ runs = { run(fields) } }, 40, now)
	has(rows, '│ ✓ 1: ↗ codex "The search takes… 1:00 │')
	rows = box.agents({ runs = { run(fields) } }, 40, now, nil, nil, nil, "r1")
	has(rows, "    Make it faster ")
	has(rows, '    "The search takes 20 ms and all ')
	has(rows, '    of the tests pass" ')
	equal(#rows_of(rows, "r1"), 5, "the row, state · place, the task and the report on two")
	rows = box.agents({ runs = { run(fields) } }, 80, now, nil, nil, nil, "r1")
	equal(#rows_of(rows, "r1"), 3, "one that fits without the axis shows once")
	rows = box.agents({ runs = { run(fields) } }, 24, now)
	has(rows, "✓ 1: ↗ codex ")
	has(rows, " 1:00")
	fields.result = { kind = "good", text = "Fixed" }
	rows = box.agents({ runs = { run(fields) } }, 60, now, nil, nil, nil, "r1")
	has({ rows[3] }, "───")
	equal(#rows_of(rows, "r1"), 3, "a report that fits shows once")
end

function tests.progress_row()
	local data = all_runs()
	local rows = draw.agents(data, 80)
	local codex = rows_of(rows, "codex-running01")
	equal(#codex, 2, "the running oneshot and its output")
	equal(screen({ codex[2] }), "│    stub line 2" .. string.rep(" ", 62) .. " │\n", "progress row")
	equal(codex[2][2][2].dim, true, "dim")
	equal(#rows_of(rows, "codex-docked001"), 1, "no progress row for an interactive run")
	equal(#rows_of(rows, "pi-blocked0001"), 1, "none for the blocked one")
	equal(#rows_of(rows, "claude-done0001"), 1, "none for an ended run")
end

function tests.selected_run_detail()
	local data = all_runs()
	local rows = box.agents(data, 80, now, nil, nil, nil, "codex-running01")
	local codex = rows_of(rows, "codex-running01")
	equal(#codex, 3, "the row, state · place, output")
	has(codex, "running · float closed")
	equal(select(2, screen(rows):gsub("stub line 2", "")), 1, "the output once")
	equal(style(rows, "↗ codex").reverse, true, "its label reversed")
	equal(style(rows, " Run the whole test suite").reverse, true, "its task reversed")
	equal(style(rows, "↗⇄⧉ codex-2").reverse, nil, "another run")
	local places = {
		["codex-docked001"] = "running · docked",
		["pi-blocked0001"] = "running · float minimized",
		["claude-done0001"] = "done · float closed",
	}
	for id, want in pairs(places) do
		local own = rows_of(box.agents(data, 80, now, nil, nil, nil, id), id)
		has(own, want)
	end
	local done = rows_of(box.agents(data, 80, now, nil, nil, nil, "claude-done0001"), "claude-done0001")
	equal(#done, 3, "an ended run's answer when selected")
	has(done, "The change looks right.")
	local open = { runs = { run({ kind = "interactive", state = "running", open = true }) } }
	has(box.agents(open, 80, now, nil, nil, nil, "r1"), "running · float open")
end

function tests.runs_without_subagents()
	local rows = box.agents({ runs = { run({ state = "running" }) } }, 60, now)
	has(rows, "AGENTS · 1 running")
	has(rows, "0 own · ↗ 1 external")
	local agents = { { description = "own one", start = now - 30, last = now, finished = true } }
	rows = box.agents({ agents = agents, runs = { run({ state = "running" }) } }, 60, now)
	has(rows, "1 own · ↗ 1 external")
	has(rows, "✓ 2: own one")
	has(rows, "● 1: ↗ codex")
end

function tests.runs_without_external_never_show()
	local data = load("hub_runs")
	for _, r in ipairs(data.runs) do
		r.external = false
	end
	has(draw.agents(data, 40), "None in the last day")
	equal(#box.run_ids(data, now), 0, "no ids")
	local partner = { id = "p", agent = "claude", kind = "partner", state = "running", start = now - 5 }
	equal(#box.agents({ runs = { partner } }, 40, now), 4, "a partner is not in it")
end

function tests.long_run_name_fits()
	local long = run({ state = "running", name = string.rep("n", 80), task = string.rep("t ", 50), output = "x" })
	for cols = 1, 60 do
		fits(box.agents({ runs = { long } }, cols, now, nil, nil, nil, "r1"), cols, "long name at " .. cols)
	end
	fits(draw.agents(load("hub_runs"), 24), 24, "hub_runs")
end

function tests.run_ids_in_drawn_order()
	local data = all_runs()
	local ids = box.run_ids(data, now)
	local drawn, seen = {}, {}
	for _, row in ipairs(draw.agents(data, 40)) do
		if row.run and not seen[row.run] then
			seen[row.run] = true
			drawn[#drawn + 1] = row.run
		end
	end
	equal(table.concat(ids, " "), table.concat(drawn, " "), "drawn order")
	equal(ids[1], "codex-docked001", "the newest first")
	equal(#ids, 5, "every external run")
	equal(#box.run_ids(data, now, { agents = true }), 0, "folded")
	equal(#box.run_ids(data, now, { open = true }), 5, "another box folded")
	equal(#box.run_ids(nil, now), 0, "no data")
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
