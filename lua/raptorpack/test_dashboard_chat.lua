-- Run: sh tools/test-server.sh (a throwaway Rex Server, TZ=UTC).
-- UPDATE=1 rewrites the golden testdata/snap/dashboard/chat.w80.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local modules = {}
for _, name in ipairs({ "format", "theme", "dashboard_data", "dashboard_cards", "dashboard_chat" }) do
	modules[name] = dofile(dir .. name .. ".lua")
	package.loaded["extensions.raptorpack." .. name] = modules[name]
end
for name in pairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
local f, D, V = modules.format, modules.dashboard_data, modules.dashboard_chat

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

local data = rex.json.decode(assert(read(snap_dir .. "dashboard.json"))).data
local rows = D.rows(data)

-- A snapshot whose tab "w" has this CHAT.
local function with(talk)
	return { runs_read = true, chats = { w = talk } }
end

local tests = {}

function tests.golden()
	local out = V.chat(data, "window:1", {}, 80, 17)
	equal(#out, 17, "CHAT's height")
	out[#out + 1] = {}
	for _, row in ipairs(V.activity(data, rows, 80, 7, now)) do
		out[#out + 1] = row
	end
	equal(#out, 25, "with LAST ACTIVITY's")
	fits(out, 80, "golden")
	local path = snap_dir .. "dashboard/chat.w80.txt"
	local got = screen(out)
	if os.getenv("UPDATE") == "1" then
		rex.exec({ "/bin/mkdir", "-p", snap_dir .. "dashboard" })
		local file = assert(io.open(path, "w"))
		file:write(got)
		file:close()
	elseif got ~= read(path) then
		error(path .. ": got\n" .. got .. "want\n" .. tostring(read(path)))
	end
end

function tests.scroll_by_row_and_page()
	local talk = { earlier = 4, chat = {} }
	for i = 1, 10 do
		talk.chat[i] = { post = i, reply = true, from = "pi-1", at = now, text = "post " .. i .. "." }
	end
	local st = {}
	local out = V.chat(with(talk), "w", st, 80, 8)
	equal(st.chat_page, 6, "a page")
	equal(st.chat_scroll, 0, "starts at the newest")
	has(out, "post 10.")
	has(out, "+4 earlier")
	lacks(out, "post 7.")

	st.chat_scroll = 1
	out = V.chat(with(talk), "w", st, 80, 8)
	has(out, "↓ 1 more")
	lacks(out, "earlier")
	lacks(out, "post 10.")
	has(out, "post 9.")

	st.chat_scroll = st.chat_page
	out = V.chat(with(talk), "w", st, 80, 8)
	has(out, "post 5.")
	has(out, "post 7.")
	lacks(out, "post 8.")

	st.chat_scroll = 1000
	out = V.chat(with(talk), "w", st, 80, 8)
	equal(st.chat_scroll, 14, "the oldest of 20 rows")
	has(out, "post 1.")
	equal(#out, 8, "the height")

	st.chat_scroll = -5
	V.chat(with(talk), "w", st, 80, 8)
	equal(st.chat_scroll, 0, "not past the newest")
end

function tests.focus()
	equal(style(V.chat(data, "window:1", {}, 80, 12), "CHAT").reverse, nil, "without the keys")
	for _, cols in ipairs({ 80, 30 }) do
		equal(style(V.chat(data, "window:1", { chat_focus = true }, cols, 12), "CHAT").reverse, true, "with the keys")
	end
end

function tests.names_and_states()
	local out = V.chat(
		with({
			chat = {
				{ post = 1, from = "backend/codex-1", at = now, text = "Hi\27[31m all" },
				{ post = 2, from = "you", to = "pi-1, agy-1", asked = 2, at = now, text = "Who?" },
				{ post = 2, reply = true, from = "pi-1", at = now, state = "held" },
				{ post = 2, reply = true, from = "agy-1 for pi-1", at = now, state = "failed" },
			},
		}),
		"w",
		{},
		60,
		20
	)
	has(out, "09:30 backend/codex-1 → all")
	has(out, "    Hi all")
	has(out, "09:30 you → pi-1, agy-1")
	has(out, "  ↳ 09:30 pi-1")
	equal(style(out, "backend/codex-1").fg, modules.theme.of("codex").accent, "an agent of another tab")
	equal(style(out, "agy-1 for pi-1").fg, modules.theme.of("agy").accent, "one that answers for another")
	equal(style(out, "you").fg, nil, "the user")
	equal(style(out, "held").fg, "yellow", "held")
	equal(style(out, "failed").fg, "red", "failed")
end

function tests.a_cut_row_says_so()
	local long = string.rep("n", 24)
	local asks = { post = 1, from = long, to = long .. ", " .. long, asked = 2, at = now, state = "pending" }
	local out = V.chat(with({ chat = { asks } }), "w", {}, 60, 6)
	fits(out, 60, "a long head")
	has(out, "n… pending │")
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
	out = V.activity({ runs_read = true }, r, 60, 5, now)
	fits(out, 60, "a long run")
	has(out, "t… 5s │")
end

function tests.without_chat()
	has(V.chat(data, "window:3", {}, 80, 6), "No chat: RaptorPack doesn't know this tab yet.")
	has(V.chat({}, "w", {}, 80, 6), "No chat: RaptorPack doesn't know this tab yet.")
	has(V.chat(with({}), "w", {}, 80, 6), "No posts yet.")

	local known = { { tab_id = "w", block_id = "b", chat = "api" } }
	has(V.chat({ agents = known, chats = {} }, "w", {}, 80, 6), "This tab's chat can't be read.")
	has(V.chat({ agents = known, runs_cut = true }, "w", {}, 80, 6), "Chat left out: too much data.")

	local out = V.chat(with({ error = "the store is\27[2J locked" }), "w", {}, 80, 6)
	has(out, "✗ the store is locked")
	lacks(out, "No posts")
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
	local out = V.activity({ runs_read = true }, r, 80, 9, now)
	equal(#out, 9, "the height")
	has(out, "1 running · 5 runs")
	has(out, "09:28 ● a · pi › Go")
	has(out, "running 1m")
	has(out, "      ● b · pi › Ask")
	has(out, "needs you")
	has(out, "09:26 ✕ c · pi › Fail")
	has(out, "failed")
	has(out, "09:25 ✓ d · Review › End")
	has(out, "09:15 ○ d · Review › Stop")
	has(out, "stopped")
	has(V.activity({ runs_read = true }, { r[2] }, 80, 5, now), "─ 1 run ╮")
	local short = V.activity({ runs_read = true }, r, 80, 4, now)
	equal(#short, 4, "a short box")
	lacks(short, "Fail")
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

function tests.fits_any_width()
	for cols = 1, 80 do
		local chat = V.chat(data, "window:1", { chat_scroll = 2, chat_focus = true }, cols, 9)
		local activity = V.activity(data, rows, cols, 7, now)
		equal(#chat, 9, "CHAT's rows at " .. cols)
		equal(#activity, 7, "LAST ACTIVITY's rows at " .. cols)
		fits(chat, cols, "CHAT at " .. cols)
		fits(activity, cols, "LAST ACTIVITY at " .. cols)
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
