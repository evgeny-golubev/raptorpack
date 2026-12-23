-- Run: sh tools/test-server.sh (a throwaway Rex Server).
-- UPDATE=1 rewrites the goldens testdata/snap/boxes/{gate,plan}_*.w40.txt and *.w24.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
package.loaded["extensions.raptorpack.format"] = dofile(dir .. "format.lua")
local theme = dofile(dir .. "theme.lua")
local box = dofile(dir .. "box_gate_plan.lua")
package.loaded["extensions.raptorpack.format"] = nil
local snap_dir = dir .. "../../testdata/snap/"
local update = os.getenv("UPDATE") == "1"

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ":\n" .. tostring(actual) .. "\n~=\n" .. tostring(expected), 2)
	end
end

local function text(row)
	local parts = {}
	for _, s in ipairs(row) do
		parts[#parts + 1] = s[1]
	end
	return table.concat(parts)
end

--- The rows as text, one line each, without the blank row above the box.
local function render(rows)
	local lines = {}
	for i, row in ipairs(rows) do
		if i > 1 or #row > 0 then
			lines[#lines + 1] = text(row)
		end
	end
	return table.concat(lines, "\n")
end

--- The rows as a golden file: trailing spaces cut, one line each.
local function screen(rows)
	local lines = {}
	for i, row in ipairs(rows) do
		lines[i] = (text(row):gsub("%s+$", ""))
	end
	return table.concat(lines, "\n") .. "\n"
end

local function has(rows, needle)
	if not render(rows):find(needle, 1, true) then
		error(needle .. ": not in\n" .. render(rows), 2)
	end
end

local function fits(rows, cols)
	for i, row in ipairs(rows) do
		for _, s in ipairs(row) do
			equal(type(s[1]), "string", "row " .. i .. " span text")
			equal(s[2] == nil or type(s[2]) == "table", true, "row " .. i .. " span style")
		end
		local w = rex.text.width(text(row))
		if w > cols then
			error("row " .. i .. " is " .. w .. " cells, more than " .. cols .. ": " .. text(row), 2)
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

local function golden(name, rows)
	local path = snap_dir .. "boxes/" .. name .. ".txt"
	local got = screen(rows)
	if update then
		rex.exec({ "/bin/mkdir", "-p", snap_dir .. "boxes" })
		local file = assert(io.open(path, "w"))
		file:write(got)
		file:close()
		return
	end
	local want = read(path)
	if got ~= want then
		error(path .. ": got\n" .. got .. "want\n" .. tostring(want), 2)
	end
end

-- v2's gateSession: 100 checks, more than two rows of cells at 40 but not 80.
local function gate_data()
	local checks = {}
	for i = 0, 99 do
		local ch =
			{ verdict = "allowed", family = "file", tool = "Read", target = "src/page" .. i .. ".ts", sub = i % 9 == 0 }
		local k = i % 10
		if k == 2 or k == 5 or k == 8 then
			ch.family, ch.tool, ch.target =
				"shell", "Bash", "npm test -- page" .. i .. " --reporter=dot --coverage --run"
			ch.verdict = "classifier"
		elseif k == 7 then
			ch.family, ch.tool, ch.target, ch.verdict = "other", "WebFetch", "docs.example.com", "you"
		end
		if i == 45 or i == 95 then
			ch.verdict = "denied"
		end
		checks[#checks + 1] = ch
	end
	return {
		gate = {
			total = 100,
			checks = checks,
			verdicts = { allowed = 60, classifier = 28, you = 10, denied = 2 },
			families = { file = 60, shell = 30, other = 10 },
		},
	}
end

-- v2's planSession.
local function plan_data()
	local tasks = {}
	for i = 1, 12 do
		tasks[i] = {
			id = tostring(i),
			title = "Draw part " .. i .. " of the tab bar and its keys",
			state = i <= 4 and "done" or i == 5 and "running" or "waiting",
		}
	end
	return {
		plan = {
			name = "20261202-tabs",
			state = "running",
			phase = "review 2: Smells",
			done = 9,
			total = 24,
			tasks = tasks,
		},
	}
end

-- v3's goldens, from v2's internal/session/testdata.
local v3 = {
	["gate_closed.40"] = [[
╭ GATE · permissions ────── 100 checks ╮
│ ⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿✗⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿ │
│ ⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿⣿✗⣿⣿⣿⣿ │
│ ■ 60 allowed  ■ 28 classifier        │
│ ■ 10 you  ✗ 2 denied                 │
│ f: file 60  s: shell 30  o: other 10 │
╰──────────────────────────────────────╯]],
	["plan_open.40"] = [[
╭ PLAN ───────────────────── ● running ╮
│ 20261202-tabs                        │
│ ▰▰▰▰▰▰▰▰▱▱▱▱▱▱▱▱▱▱▱▱ 9/24            │
│ review 2: Smells                     │
│ ● 5 Draw part 5 of the tab bar and i │
│ ○ 6 Draw part 6 of the tab bar and i │
│ ○ 7 Draw part 7 of the tab bar and i │
│ ○ 8 Draw part 8 of the tab bar and i │
│ ○ 9 Draw part 9 of the tab bar and i │
│ ○ 10 Draw part 10 of the tab bar and │
│ ○ 11 Draw part 11 of the tab bar and │
│ +1 waiting · +4 done                 │
╰──────────────────────────────────────╯]],
}

local tests = {}

function tests.fixture_goldens()
	local accent = { fg = theme.of("claude").accent }
	for _, cols in ipairs({ 40, 24 }) do
		local w = ".w" .. cols
		for _, name in ipairs({ "claude_session", "big" }) do
			local rows = box.gate(load(name), cols)
			fits(rows, cols)
			golden("gate_" .. name .. w, rows)
		end
		local rows = box.plan(load("claude_session"), cols, accent)
		fits(rows, cols)
		golden("plan_claude_session" .. w, rows)
		equal(#box.plan(load("big"), cols, accent), 0, "big has no plan")
	end
end

function tests.match_v3_goldens()
	local rows = box.gate(gate_data(), 40)
	equal(#rows[1], 0, "blank row above the box")
	equal(render(rows), v3["gate_closed.40"], "gate_closed.40")
	equal(render(box.plan(plan_data(), 40)), v3["plan_open.40"], "plan_open.40")
end

function tests.folded_as_v3()
	local folded = { gate = true, plan = true }
	local gate = box.gate(gate_data(), 40, folded)
	equal(render(gate), "╶ ▸ GATE · permissions ──── 100 checks ╴", "gate_folded.40")
	equal(gate[2].box, "gate", "gate title row id")
	local plan = box.plan(plan_data(), 40, nil, folded)
	equal(
		render(plan),
		"╶ ▸ PLAN ─────────────────── ● running ╴",
		"plan_folded.40"
	)
	equal(plan[2].box, "plan", "plan title row id")
	equal(render(box.gate(gate_data(), 24, folded)), "▸ GATE · per… 100 checks", "narrow folded gate")
	equal(render(box.plan(plan_data(), 24, nil, folded)), "▸ PLAN         ● running", "narrow folded plan")
end

function tests.fold_and_focus_by_id()
	equal(render(box.gate(gate_data(), 40, { plan = true })), v3["gate_closed.40"], "another box's fold")
	equal(box.gate(gate_data(), 40, nil, "gate")[2][2][2].reverse, true, "focused gate title reversed")
	equal(box.gate(gate_data(), 40, nil, "plan")[2][2][2].reverse, nil, "unfocused gate title")
	equal(box.plan(plan_data(), 40, nil, nil, "plan")[2][2][2].reverse, true, "focused plan title reversed")
end

function tests.no_data_no_rows()
	for _, cols in ipairs({ 24, 40 }) do
		equal(#box.gate({}, cols), 0, "no gate")
		equal(#box.gate({ gate = { total = 0, checks = {}, verdicts = {}, families = {} } }, cols), 0, "no checks")
		equal(#box.plan({}, cols), 0, "no plan")
		equal(#box.gate(nil, cols) + #box.plan(nil, cols), 0, "no data")
	end
end

function tests.gate_cell_styles()
	local data = {
		gate = {
			total = 5,
			checks = {
				{ verdict = "classifier" },
				{ verdict = "allowed" },
				{ verdict = "you" },
				{ verdict = "denied" },
				{ verdict = "allowed", sub = true },
			},
			verdicts = { allowed = 2, classifier = 1, you = 1, denied = 1 },
			families = { file = 2, shell = 2, other = 1 },
		},
	}
	local rows = box.gate(data, 60)
	has(rows, "│ ⣿⣿⣿✗⣿ ")
	has(rows, "■ 2 allowed  ■ 1 classifier  ■ 1 you  ✗ 1 denied")
	has(rows, "f: file 2  s: shell 2  o: other 1")
	local cells = rows[3]
	equal(cells[2][2].fg, 87, "classifier aqua")
	equal(cells[3][2].fg, 114, "allowed mint")
	equal(cells[4][2].fg, 75, "you blue")
	equal(cells[5][1] .. cells[5][2].fg, "✗red", "denied")
	equal(cells[6][2].dim and cells[6][2].fg, 114, "a subagent's is dim")
	local one =
		{ gate = { total = 1, checks = { { verdict = "allowed" } }, verdicts = { allowed = 1 }, families = {} } }
	has(box.gate(one, 60), "■ 1 allowed  ■ 0 classifier  ✗ 0 denied")
end

local function plan_of(states)
	local tasks = {}
	for i, state in ipairs(states) do
		tasks[i] = { id = tostring(i), title = "T" .. i, state = state }
	end
	return { plan = { name = "p", state = "running", done = 0, total = 0, tasks = tasks } }
end

--- The task ids PLAN lists and its "+N" row, as one string.
local function listed(states)
	local out = {}
	for _, row in ipairs(box.plan(plan_of(states), 40)) do
		local id = text(row):match("^│ %S+ (%d+) ")
		local rest = text(row):match("^│ (%+[^│]-)%s*│$")
		out[#out + 1] = id or rest
	end
	return table.concat(out, " ")
end

function tests.shown_tasks()
	local d, r, w = "done", "running", "waiting"
	equal(listed({ d, r, w }), "1 2 3", "all fit")
	equal(listed({ d, d, d, d, d, d, d, d }), "1 2 3 4 5 6 7 8", "eight fit")
	equal(listed({ d, d, d, d, r, w, w, w, w }), "5 6 7 8 9 +4 done", "done ones left out")
	equal(listed({ r, w, w, w, w, w, w, w, w, w }), "1 2 3 4 5 6 7 +3 waiting", "waiting ones left out")
	equal(listed({ d, d, r, r, w, w, w, w, w, w }), "3 4 5 6 7 8 9 +1 waiting · +2 done", "running kept")
end

function tests.plan_marks_and_status()
	local accent = { fg = "#d97757" }
	local data = plan_of({ "done", "running", "waiting" })
	data.plan.state = "paused"
	local rows = box.plan(data, 60, accent)
	has(rows, "─ paused ╮")
	has(rows, "● 2 T2")
	equal(render(rows):find("0/0", 1, true), nil, "no progress without counts")
	equal(render(rows):find("+", 1, true), nil, "nothing left out")
	equal(rows[4][2][1] .. rows[4][2][2].fg, "✓114", "done mark")
	equal(rows[4][4][1] .. tostring(rows[4][4][2].dim), "1 T1true", "done title dim")
	equal(rows[5][2][1] .. rows[5][2][2].fg, "●#d97757", "running mark")
	equal(rows[6][2][1] .. rows[6][2][2].fg, "○245", "waiting mark")
	data.plan.state, data.plan.done, data.plan.total = "done", 4, 4
	rows = box.plan(data, 60, accent)
	has(rows, "✓ done ╮")
	has(rows, string.rep("▰", 20) .. " 4/4")
end

function tests.narrow_and_wide_fit()
	for cols = 1, 60 do
		fits(box.gate(gate_data(), cols), cols)
		fits(box.plan(plan_data(), cols), cols)
		fits(box.gate(load("big"), cols), cols)
	end
	local gate = box.gate(gate_data(), 24)
	equal(text(gate[2]):find("▾ GATE · permissions", 1, true), 1, "narrow gate heading")
	has(gate, "■ 60 allowed")
	local plan = box.plan(plan_data(), 24)
	equal(text(plan[2]):find("▾ PLAN", 1, true), 1, "narrow plan heading")
	has(plan, "● 5 Draw part 5")
	has(plan, "+1 waiting · +4 done")
	local wide = plan_data()
	wide.plan.name = "計画の名前がとても長いです本当に"
	wide.plan.tasks[5].title = "漢字のタイトルがとても長いです本当に長い"
	fits(box.plan(wide, 24), 24)
	fits(box.plan(wide, 40), 40)
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
local failed = 0
for _, name in ipairs(names) do
	local ok, err = pcall(tests[name])
	if ok then
		print("ok   " .. name)
	else
		failed = failed + 1
		print("FAIL " .. name .. ": " .. tostring(err))
	end
end
print(string.format("test_box_gate_plan: %d passed, %d failed", #names - failed, failed))
if failed > 0 then
	error("test_box_gate_plan failed", 0)
end
