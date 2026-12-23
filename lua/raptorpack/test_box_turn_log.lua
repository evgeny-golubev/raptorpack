-- Run: sh tools/test-server.sh (a throwaway Rex Server, TZ=UTC).
-- UPDATE=1 rewrites the goldens testdata/snap/boxes/{receipt,log}_*.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local modules = { "format", "theme", "box_turn_log" }
local M = {}
for _, name in ipairs(modules) do
	M[name] = dofile(dir .. name .. ".lua")
	package.loaded["extensions.raptorpack." .. name] = M[name]
end
for _, name in ipairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
local box, theme = M.box_turn_log, M.theme
local snap_dir = dir .. "../../testdata/snap/"
local update = os.getenv("UPDATE") == "1"

-- The golden clock, 2026-12-23 09:30 UTC.
local golden_now = 1798018200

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

local function all(rows)
	local out = {}
	for _, row in ipairs(rows) do
		out[#out + 1] = text(row)
	end
	return table.concat(out, "\n")
end

local function fits(rows, cols)
	for i, row in ipairs(rows) do
		for _, s in ipairs(row) do
			equal(type(s[1]), "string", "row " .. i .. " span text")
			equal(s[2] == nil or type(s[2]) == "table", true, "row " .. i .. " span style")
		end
		if rex.text.width(text(row)) > cols then
			error("row " .. i .. " is wider than " .. cols .. ": " .. text(row), 2)
		end
	end
end

--- The rows, after the blank row a section starts with, are `lines`.
local function golden(rows, lines, what)
	equal(#rows > 0 and text(rows[1]) or nil, "", what .. " blank first row")
	local got = {}
	for i = 2, #rows do
		got[#got + 1] = text(rows[i])
	end
	equal(table.concat(got, "\n"), table.concat(lines, "\n"), what)
end

--- The style of the span whose text is s.
local function style_of(rows, s)
	for _, row in ipairs(rows) do
		for _, span in ipairs(row) do
			if span[1] == s then
				return span[2] or {}
			end
		end
	end
	error(s .. ": no such span\n" .. all(rows), 2)
end

--- A box of cols cells around body lines.
local function framed(cols, title, right, body)
	local tail = right and (" " .. right .. " ") or ""
	local lines = {
		"╭ "
			.. title
			.. " "
			.. string.rep("─", cols - 4 - rex.text.width(title) - rex.text.width(tail))
			.. tail
			.. "╮",
	}
	for _, l in ipairs(body) do
		lines[#lines + 1] = "│ " .. l .. string.rep(" ", cols - 4 - rex.text.width(l)) .. " │"
	end
	lines[#lines + 1] = "╰" .. string.rep("─", cols - 2) .. "╯"
	return lines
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

local function screen(rows)
	local lines = {}
	for i, row in ipairs(rows) do
		lines[i] = (text(row):gsub("%s+$", ""))
	end
	return table.concat(lines, "\n") .. "\n"
end

local function compare(path, got)
	if update then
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

local now = os.time({ year = 2026, month = 12, day = 22, hour = 18, min = 4, sec = 0 })

local function finished()
	return {
		turn = { at = now - 400, ms = 157000, agents = 1, edits = 4, errors = 1 },
		tests_passed = 9,
		tests_failed = 3,
		failed_total = 12,
	}
end

local function every_kind()
	local log = {
		{ text = "› retry", at = now - 240 },
		{ text = "› retry", at = now - 239 },
		{ text = "Edit → internal/very/deep/src/panel.go", at = now - 238 },
		{ text = "Edit → internal/very/deep/src/panel.go", at = now - 237 },
		{ text = "Edit → internal/very/deep/src/panel.go", at = now - 236 },
		{ text = "Write → /tmp/out/new.go", at = now - 235 },
		{ text = "Delete → old.go", at = now - 234 },
		{ text = "NotebookEdit → a/b/plot.ipynb", at = now - 233 },
		{ text = "Workflow → build", at = now - 232 },
		{ text = "Compacted context", kind = "lifecycle" },
		{ text = "interrupted" },
		{ who = "gate", text = "✗ Write /etc/hosts" },
		{ who = "agent", text = "started · Review the parser" },
		{ text = "read /x/SKILL.md", kind = "explore" },
		{ text = "Summarise hot threads", kind = "cmd" },
		{ text = "go test ./...", kind = "test_ok" },
		{ text = "✗ make lint", kind = "error" },
		{ text = "read src/a.go", kind = "explore" },
		{ text = "grep TODO", kind = "explore" },
		{ text = "developers.example.com/codex/cli", kind = "web" },
		{ text = "go slices package", kind = "search" },
		{ text = "atlassian·createJiraIssue", kind = "mcp" },
		{ text = "execute", kind = "workflow" },
	}
	for i, e in ipairs(log) do
		e.id = i
		e.at = e.at or now - 60 + i - 1
		e.who = e.who or "main"
	end
	return { log = log }
end

local function log_lines(cols)
	local url = cols == 40 and "developers.example.com/code…" or "developers.example.com/codex/cli"
	return {
		"18:00 › retry",
		"      › retry",
		"      ✎ src/panel.go ×3",
		"      + out/new.go",
		"      - old.go",
		"      • b/plot.ipynb",
		"      ▷ build",
		"18:03 ⟲ Compacted context",
		"      ⟲ interrupted",
		"      ✗ Write /etc/hosts",
		"      ✦ started · Review the parser",
		"      ◦ read x/SKILL.md",
		"      $ Summarise hot threads",
		"      ✓ go test ./...",
		"      ✗ make lint",
		"      ▸ explored 2",
		"      ↗ " .. url,
		"      ◎ go slices package",
		"      ⬡ atlassian·createJiraIssue",
		"      ▷ execute",
	}
end

local tests = {}

function tests.receipt_empty()
	equal(#box.receipt(nil, 40, now), 0, "no data")
	equal(#box.receipt({}, 40, now), 0, "no turn")
	equal(#box.receipt({ turn = {} }, 40, now), 0, "an empty turn")
end

function tests.receipt_finished_and_running()
	local head = { "1 agent  4 edits  1 error", "tests 12 ✓9 ✗3  failed commands 12" }
	for _, cols in ipairs({ 40, 80 }) do
		golden(box.receipt(finished(), cols, now), framed(cols, "✓ last turn 2m37s", nil, head), "finished." .. cols)
		local running = { turn = { at = now - 30 } }
		golden(
			box.receipt(running, cols, now),
			framed(cols, "⠋ turn 30s", nil, { "0 agents  0 edits  0 errors", "tests 0  failed commands 0" }),
			"running." .. cols
		)
	end
end

function tests.receipt_styles()
	local rows = box.receipt(finished(), 40, now)
	equal(style_of(rows, "1 error").fg, "red", "errors in red")
	equal(style_of(rows, "✗3").fg, "red", "failed tests in red")
	equal(style_of(rows, "✓9").fg, "green", "passed tests in green")
	equal(style_of(rows, "╭ ").fg, theme.of("claude").accent, "Claude's accent by default")
	rows = box.receipt(finished(), 40, now, { fg = theme.of("codex").accent })
	equal(style_of(rows, "╭ ").fg, theme.of("codex").accent, "the given accent")
end

function tests.receipt_stopped()
	local stopped = finished()
	stopped.turn.stopped = true
	equal(all(box.receipt(stopped, 40, now)):find("○ last turn 2m37s", 1, true) ~= nil, true, "a stopped turn")
end

function tests.receipt_tests_without_a_turn()
	local only_tests = { tests_passed = 1 }
	golden(
		box.receipt(only_tests, 40, now),
		framed(40, "turns", nil, { "tests 1 ✓1 ✗0  failed commands 0" }),
		"tests without a turn"
	)
end

function tests.receipt_running_at_a_fixed_clock()
	local running = { turn = { at = now - 30, agents = 2, edits = 1, errors = 0 } }
	equal(text(box.receipt(running, 40, now + 1)[2]):find("turn 31s", 1, true) ~= nil, true, "the clock ticks")
	equal(
		text(box.receipt(running, 40, now + 1)[3]),
		framed(40, "x", nil, { "2 agents  1 edit  0 errors" })[2],
		"counts"
	)
	local rows = box.receipt(load("claude_session"), 40, golden_now)
	equal(text(rows[2]):find("turn 2m20s", 1, true) ~= nil, true, "claude_session runs: " .. text(rows[2]))
end

function tests.receipt_narrow()
	local rows = box.receipt(finished(), 24, now)
	fits(rows, 24)
	equal(text(rows[2]), "▾ ✓ last turn 2m37s", "narrow heading")
	equal(text(rows[3]), "1 agent  4 edits", "narrow counts wrap")
	equal(text(rows[4]), "1 error", "narrow counts wrap")
	equal(text(rows[5]), "tests 12 ✓9 ✗3", "narrow tests line wraps")
	equal(text(rows[6]), "failed commands 12", "narrow failed count whole")
	for _, cols in ipairs({ 24, 40, 80 }) do
		fits(box.receipt(finished(), cols, now), cols)
	end
end

function tests.receipt_folded_and_focused()
	local want = {
		[40] = "╶ ▸ ✓ last turn 2m37s ─────────────────╴",
		[80] = "╶ ▸ ✓ last turn 2m37s ─────────────────────────────────────────────────────────╴",
	}
	for cols, line in pairs(want) do
		local rows = box.receipt(finished(), cols, now, nil, { receipt = true })
		golden(rows, { line }, "folded." .. cols)
		equal(rows[2].box, "receipt", "receipt title row id")
	end
	equal(box.receipt(finished(), 40, now, nil, { log = true })[2].box, "receipt", "open receipt keeps its id")
	equal(#box.receipt(finished(), 40, now, nil, { log = true }), 1 + 4, "another box's fold leaves it open")
	local title = "✓ last turn 2m37s"
	equal(style_of(box.receipt(finished(), 40, now, nil, nil, "receipt"), title).reverse, true, "focused title")
	equal(style_of(box.receipt(finished(), 40, now, nil, nil, "log"), title).reverse, nil, "not focused")
end

function tests.log_empty()
	equal(#box.log(nil, 40), 0, "no data")
	equal(#box.log({ log = {} }, 40), 0, "an empty log")
end

function tests.log_every_kind()
	for _, cols in ipairs({ 40, 80 }) do
		golden(box.log(every_kind(), cols), framed(cols, "LOG", "23", log_lines(cols)), "log." .. cols)
	end
	local rows = box.log(every_kind(), 60)
	equal(style_of(rows, "✎").fg, "#d4b26a", "edit colour")
	equal(style_of(rows, " ×3").dim, true, "the count is dim")
	equal(style_of(rows, " ×3").fg, "#d4b26a", "the count in the badge colour")
	equal(style_of(rows, "make lint").bold, true, "errors bold")
	equal(style_of(rows, "started · ").dim, true, "agent phase dim")
	equal(style_of(rows, "✦").fg, theme.of("claude").agent, "Claude's agent colour by default")
	equal(style_of(rows, "atlassian·").dim, true, "mcp server dim")
	equal(style_of(rows, "/codex/cli").dim, true, "url path dim")
end

function tests.log_without_a_time()
	local t = all(box.log({ log = { { id = 1, who = "main", text = "interrupted" } } }, 60))
	equal(t:find("--:-- ⟲ interrupted", 1, true) ~= nil, true, "no time")
end

function tests.log_explore_burst()
	local burst = { log = {} }
	for i = 1, 15 do
		burst.log[i] =
			{ id = i, who = "main", kind = "explore", text = "read /src/" .. (i - 1) .. ".go", at = now - 60 + i }
	end
	local t = all(box.log(burst, 60))
	equal(t:find("▸ read 15 files", 1, true) ~= nil, true, "a burst of reads")
	equal(t:find(".go", 1, true), nil, "the burst is collapsed")
	for _, cols in ipairs({ 24, 40, 80 }) do
		fits(box.log(burst, cols), cols)
	end
end

function tests.log_long_repeat()
	local long = string.rep("word ", 20)
	local rows = box.log({
		log = {
			{ id = 1, who = "main", kind = "cmd", text = long, at = now },
			{ id = 2, who = "main", kind = "cmd", text = long, at = now },
		},
	}, 40)
	equal(text(rows[3]):sub(-#" ×2 │"), " ×2 │", "the count stays at the end")
end

function tests.log_no_escapes()
	local t = all(box.log({ log = { { id = 1, who = "main", kind = "cmd", text = "a\27[31mb\7c", at = now } } }, 40))
	equal(t:find("\27", 1, true), nil, "no escapes")
end

function tests.log_narrow()
	local rows = box.log(every_kind(), 24)
	fits(rows, 24)
	equal(text(rows[2]), "▾ LOG                 23", "narrow heading")
	equal(text(rows[3]), "18:00 › retry", "narrow first entry")
	for _, cols in ipairs({ 24, 40, 80 }) do
		fits(box.log(every_kind(), cols), cols)
	end
end

function tests.log_folded_and_focused()
	local want = {
		[40] = "╶ ▸ LOG ─────────────────────────── 23 ╴",
		[80] = "╶ ▸ LOG ─────────────────────────────────────────────────────────────────── 23 ╴",
	}
	for cols, line in pairs(want) do
		local rows = box.log(every_kind(), cols, nil, { log = true })
		golden(rows, { line }, "log_folded." .. cols)
		equal(rows[2].box, "log", "log title row id")
	end
	local rows = box.log(every_kind(), 24, nil, { log = true })
	equal(#rows .. " " .. text(rows[2]), "2 ▸ LOG                 23", "narrow folded log")
	equal(style_of(box.log(every_kind(), 40, nil, nil, "log"), "LOG").reverse, true, "focused log title reversed")
end

-- `rex do` runs this file with the caller's TZ, not the server's TZ=UTC,
-- so the goldens' HH:MM is drawn in UTC here.
local function in_utc(fn)
	local date = os.date
	os.date = function(fmt, t)
		return date(fmt == "%H:%M" and "!%H:%M" or fmt, t)
	end
	local ok, err = pcall(fn)
	os.date = date
	if not ok then
		error(err, 0)
	end
end

function tests.goldens()
	in_utc(function()
		for _, name in ipairs({ "claude_session", "big" }) do
			local data = load(name)
			local accent = { fg = theme.of("claude").accent }
			for _, cols in ipairs({ 40, 24 }) do
				local receipt = box.receipt(data, cols, golden_now, accent)
				local log = box.log(data, cols)
				equal(#receipt > 0 and #log > 0, true, name .. " draws both boxes")
				fits(receipt, cols)
				fits(log, cols)
				compare(snap_dir .. "boxes/receipt_" .. name .. ".w" .. cols .. ".txt", screen(receipt))
				compare(snap_dir .. "boxes/log_" .. name .. ".w" .. cols .. ".txt", screen(log))
			end
		end
	end)
end

function tests.big_log_is_fast()
	local data = load("big")
	local worst = 0
	for _ = 1, 5 do
		local start = os.clock()
		box.log(data, 40)
		worst = math.max(worst, os.clock() - start)
	end
	equal(worst < 0.05, true, "big log in " .. math.floor(worst * 1000) .. " ms")
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
for _, name in ipairs(names) do
	tests[name]()
end
print("test_box_turn_log: " .. #names .. " passed")
