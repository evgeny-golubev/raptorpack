-- Run: sh tools/test-server.sh (a throwaway Rex Server, TZ=UTC).
-- UPDATE=1 rewrites the goldens testdata/snap/boxes/chat_*.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local f = dofile(dir .. "format.lua")
package.loaded["extensions.raptorpack.format"] = f
local box = dofile(dir .. "box_chat.lua")
package.loaded["extensions.raptorpack.format"] = nil

local snap_dir = dir .. "../../testdata/snap/"
local update = os.getenv("UPDATE") == "1"
-- 2026-12-23T09:00:00Z, half an hour before the golden clock.
local nine = 1798016400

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

local function at(m)
	return nine + m * 60
end

-- 2.0's chatCouncil.
local function council_talk()
	return {
		chat = {
			{
				post = 5,
				from = "you",
				to = "claude-1, codex-1, pi-1, web/agy-1",
				asked = 4,
				at = at(1),
				text = "Which cache do we take?",
			},
			{ post = 5, reply = true, from = "claude-1", state = "delivered", at = at(3) },
			{ post = 6, reply = true, from = "unknown for codex-1", at = at(2), text = "Redis, we run it already" },
			{ post = 5, reply = true, from = "pi-1", state = "away", at = at(3) },
			{ post = 5, reply = true, from = "web/agy-1", state = "expired", at = at(3) },
			{ post = 5, reply = true, from = "opencode-1", state = "failed", at = at(4) },
		},
	}
end

local tests = {}

function tests.goldens()
	if update then
		rex.exec({ "/bin/mkdir", "-p", snap_dir .. "boxes" })
	end
	local talk = load("chat_talk").talk
	for _, cols in ipairs({ 40, 24 }) do
		local rows = box.chat(talk, cols)
		equal(#rows > 0, true, "chat of chat_talk")
		fits(rows, cols, "chat of chat_talk at " .. cols)
		golden("chat_chat_talk", rows, cols)
	end
end

function tests.who_is_asked()
	local rows = box.chat(load("chat_talk").talk, 40)
	has(rows, "● you → all  Starting")
	has(rows, "● claude-1 → codex-1  Does")
	has(rows, "● you → 2 agents  Who takes")
	has(box.chat(load("chat_talk").talk, 80), "● you → claude-1, codex-1  Who takes")
	has(box.chat(council_talk(), 40), "● you → 4 agents  Which cache")
	has(box.chat(council_talk(), 80), "● you → claude-1, codex-1, pi-1, web/agy-1  Which cache do we take?")
end

function tests.replies_and_states()
	local rows = box.chat(council_talk(), 40)
	fits(rows, 40, "council")
	has(rows, "  ↳ claude-1         delivered 09:03")
	has(rows, "  ↳ unknown for codex-1  Redis 09:02")
	has(rows, "  ↳ pi-1                  away 09:03")
	equal(style(rows, "delivered").dim, true, "delivered")
	equal(style(rows, "away").fg, "yellow", "away")
	equal(style(rows, "expired").fg, "red", "expired")
	equal(style(rows, "failed").fg, "red", "failed")
	equal(style(box.chat(load("chat_talk").talk, 40), "held").fg, "yellow", "held")
end

function tests.earlier_in_the_title()
	local talk = council_talk()
	talk.earlier = 3
	has(box.chat(talk, 40), "╭ CHAT ────── Dashboard ↗ · +3 earlier ╮")
	local top = text(box.chat(talk, 24)[2])
	equal(top:match("^▾ CHAT +%+3 earlier$") ~= nil, true, "narrow heading drops the link first: " .. top)
	local narrow = box.chat(talk, 14)
	fits(narrow, 14, "narrow")
	lacks(narrow, "earlier")
	has(narrow, "▾ CHAT")
	talk.earlier = 0
	lacks(box.chat(talk, 40), "earlier")
end

local function id_cell(row, id)
	local x = 1
	for _, s in ipairs(row) do
		if s.id == id then
			return x
		end
		x = x + rex.text.width(s[1])
	end
end

function tests.dashboard_link()
	local talk = council_talk()
	local top = box.chat(talk, 40)[2]
	has({ top }, "╭ CHAT ─────────────────── Dashboard ↗ ╮")
	equal(box.dashboard, "dashboard", "the span's id")
	local x = id_cell(top, box.dashboard)
	equal(x ~= nil, true, "the span is in the title")
	equal(box.on_dashboard(top, x), true, "its first cell")
	equal(box.on_dashboard(top, x + 10), true, "its last cell")
	equal(box.on_dashboard(top, x - 1), false, "left of it")
	equal(box.on_dashboard(top, x + 11), false, "right of it")
	local narrow = box.chat(talk, 24)[2]
	equal(text(narrow), "▾ CHAT" .. string.rep(" ", 7) .. "Dashboard ↗", "fits at 24 columns")
	equal(box.on_dashboard(narrow, 24), true, "narrow link")
	lacks(box.chat(talk, 16), "Dashboard")
	talk.earlier = 3
	equal(id_cell(box.chat(talk, 24)[2], box.dashboard), nil, "no room: dropped first")
	equal(box.on_dashboard(box.chat(talk, 40, { chat = true })[2], 18), true, "folded title keeps it")
end

function tests.error_alone()
	local rows = box.chat({ error = "the chat store can't be read" }, 40)
	has(rows, "╭ CHAT")
	has(rows, "│ ✗ the chat store can't be read")
	equal(style(rows, "✗ ").fg, "red", "red mark")
	local both = council_talk()
	both.error = "locked"
	local s = screen(box.chat(both, 40))
	equal(s:find("✗ locked", 1, true) < s:find("Which cache", 1, true), true, "the error first")
end

function tests.nothing_without_lines()
	equal(#box.chat({}, 40), 0, "empty talk")
	equal(#box.chat({ chat = {}, earlier = 2, error = "" }, 40), 0, "no lines")
end

function tests.folded_and_focus()
	local rows = box.chat(council_talk(), 40, { chat = true })
	equal(#rows, 2, "title only")
	equal(rows[2].box, "chat", "box id")
	has(rows, "╶ ▸ CHAT")
	rows = box.chat(council_talk(), 40, { open = true })
	equal(#rows > 2, true, "another box's fold")
	equal(style(box.chat(council_talk(), 40, nil, "chat"), "CHAT").reverse, true, "focused title")
end

function tests.long_name_cut()
	local talk = { chat = { { post = 1, reply = true, from = string.rep("n", 30), state = "delivered", at = at(1) } } }
	local rows = box.chat(talk, 40)
	fits(rows, 40, "long name")
	has(rows, "│   ↳ nnnnnnnnnnnnnnn… delivered 09:01 │")
end

function tests.no_terminal_controls()
	local talk = {
		chat = {
			{
				post = 1,
				from = "tab\27[31m\n/claude-1",
				to = "pi-1\r\npi-2",
				asked = 2,
				at = at(1),
				text = "a\27]0;x\7b",
			},
			{ post = 1, reply = true, from = "pi-1", state = "held\t", at = at(2) },
		},
	}
	local rows = box.chat(talk, 60)
	fits(rows, 60, "cleaned")
	for _, row in ipairs(rows) do
		equal(text(row):find("[%c\127]"), nil, "no control characters")
	end
	has(rows, "tab /claude-1 → pi-1 pi-2  ab")
	has(rows, "↳ pi-1")
	has(rows, "held 09:02")
end

function tests.fits_any_width()
	local talks = { load("chat_talk").talk, council_talk(), { error = string.rep("word ", 30) } }
	for i, talk in ipairs(talks) do
		for cols = 1, 80 do
			fits(box.chat(talk, cols), cols, "talk " .. i)
		end
	end
end

-- 10 posts, "post 1." to "post 10.".
local function ten_posts()
	local talk = { chat = {}, earlier = 4 }
	for i = 1, 10 do
		talk.chat[i] = { post = i, reply = true, from = "pi-" .. i, at = at(i), text = "post " .. i .. "." }
	end
	return talk
end

function tests.empty_options_change_nothing()
	for _, talk in ipairs({ load("chat_talk").talk, council_talk() }) do
		for _, cols in ipairs({ 24, 40, 80 }) do
			local encode = rex.json.encode
			equal(encode(box.chat(talk, cols, nil, nil, {})), encode(box.chat(talk, cols)), "at " .. cols)
			equal(encode(box.chat(talk, cols, nil, nil, { height = 50 })), encode(box.chat(talk, cols)), "all fits")
		end
	end
end

function tests.scrolls()
	local talk = ten_posts()
	local o = { height = 8 }
	local rows = box.chat(talk, 60, nil, nil, o)
	equal(#rows, 8, "the height")
	equal(o.page, 5, "a page")
	equal(o.scroll, 0, "starts at the newest")
	has(rows, "post 10.")
	has(rows, "post 6.")
	lacks(rows, "post 5.")
	has(rows, "Dashboard ↗ · +4 earlier")

	o.scroll = 1
	rows = box.chat(talk, 60, nil, nil, o)
	has(rows, "Dashboard ↗ · ↓ 1 more")
	lacks(rows, "earlier")
	lacks(rows, "post 10.")
	has(rows, "post 5.")

	o.scroll = 100
	rows = box.chat(talk, 60, nil, nil, o)
	equal(o.scroll, 5, "not past the oldest")
	has(rows, "post 1.")
	equal(#rows, 8, "the height at the oldest")

	box.chat(talk, 60, { chat = true }, nil, o)
	equal(o.scroll, 5, "a folded box keeps its place")

	o.scroll = -3
	box.chat(talk, 60, nil, nil, o)
	equal(o.scroll, 0, "not past the newest")

	equal(#box.chat(talk, 24, nil, nil, o), 8, "a narrow one's height")
	equal(o.page, 6, "and page")
	box.chat(talk, 60, nil, nil, { height = 1 })
end

function tests.selects()
	local talk = council_talk()
	local rows = box.chat(talk, 40, nil, "chat", { selected = 5 })
	equal(style(rows, "you").reverse, true, "the selected post")
	equal(style(rows, "you").bold, true, "still bold")
	equal(style(rows, "claude-1").reverse, nil, "its request's state")
	equal(screen(rows), screen(box.chat(talk, 40)), "the same text")
	equal(style(box.chat(talk, 40, nil, "chat", { selected = 99 }), "you").reverse, nil, "a post that is gone")
	rows = box.chat(talk, 40, nil, "tabs", { selected = 5 })
	equal(style(rows, "you").reverse, nil, "not while another box has the keys")
end

function tests.reveals_the_selected()
	local talk = ten_posts()
	local o = { height = 8, selected = 3, reveal = true }
	has(box.chat(talk, 60, nil, nil, o), "post 3.")
	equal(o.scroll, 3, "as its first row")
	equal(o.reveal, nil, "only once")
	o.scroll = 0
	lacks(box.chat(talk, 60, nil, nil, o), "post 3.")
	o.scroll, o.selected, o.reveal = 5, 7, true
	box.chat(talk, 60, nil, nil, o)
	equal(o.scroll, 3, "as its last row")
	o.selected, o.reveal = 5, true
	box.chat(talk, 60, nil, nil, o)
	equal(o.scroll, 3, "it is in view")

	talk.chat[8].full = string.rep("line\n", 20)
	o = { height = 8, selected = 8, open = 8, reveal = true }
	local rows = box.chat(talk, 60, nil, nil, o)
	has({ rows[3] }, "post 8.")
	equal(o.scroll, 18, "a post taller than the box: its first rows")
end

function tests.opens()
	local talk = council_talk()
	talk.chat[3].text = "Redis, we…"
	talk.chat[3].full = "Redis, we run it\n\nalready " .. string.rep("and ", 12) .. "so\27[31m on"
	local rows = box.chat(talk, 40, nil, nil, { open = 6 })
	fits(rows, 40, "opened")
	has(
		rows,
		"│   ↳ unknown for codex-1  Redis 09:02 │\n"
			.. "│     Redis, we run it                 │\n"
			.. "│     already and and and and and and  │\n"
			.. "│     and and and and and and so on    │\n"
			.. "│   ↳ pi-1"
	)
	equal(#box.chat(talk, 40, nil, nil, { open = 5 }), #box.chat(talk, 40) + 1, "only the question, not its states")
	has(box.chat(talk, 40, nil, nil, { open = 5 }), "│     Which cache do we take?")
	for cols = 1, 80 do
		fits(box.chat(talk, cols, nil, nil, { open = 6, selected = 6, height = 9 }), cols, "opened")
	end
end

function tests.no_link()
	local talk = council_talk()
	local rows = box.chat(talk, 40, nil, nil, { no_link = true })
	equal(text(rows[2]), "╭ CHAT " .. string.rep("─", 32) .. "╮", "only the title")
	equal(id_cell(rows[2], box.dashboard), nil, "no span to click")
	talk.earlier = 3
	has(box.chat(talk, 40, nil, nil, { no_link = true }), "─ +3 earlier ╮")
end

function tests.error_and_empty_with_options()
	local o = { height = 8, no_link = true, empty = "No posts yet." }
	local rows = box.chat({}, 40, nil, nil, o)
	has(rows, "│ No posts yet.")
	equal(style(rows, "No posts yet.").dim, true, "dim")
	rows = box.chat({ error = "locked" }, 40, nil, nil, o)
	has(rows, "│ ✗ locked")
	lacks(rows, "No posts")
	local talk = ten_posts()
	talk.error = "locked"
	o.scroll = 100
	rows = box.chat(talk, 40, nil, nil, o)
	has({ rows[3] }, "✗ locked")
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
for _, name in ipairs(names) do
	tests[name]()
end
print("test_box_chat: " .. #names .. " passed")
