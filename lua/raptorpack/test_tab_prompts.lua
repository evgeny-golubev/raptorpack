-- Run: sh tools/test-server.sh (a throwaway Rex Server, TZ=UTC).
-- UPDATE=1 rewrites the goldens testdata/snap/tabs/prompts_*.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local modules = { "format", "tab_prompts" }
local M = {}
for _, name in ipairs(modules) do
	M[name] = dofile(dir .. name .. ".lua")
	package.loaded["extensions.raptorpack." .. name] = M[name]
end
for _, name in ipairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
local tab = M.tab_prompts
local root = dir .. "../../testdata/"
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

local function screen(rows)
	local lines = {}
	for i, row in ipairs(rows) do
		lines[i] = (text(row):gsub("%s+$", ""))
	end
	return table.concat(lines, "\n") .. "\n"
end

local function fits(rows, cols, what)
	for i, row in ipairs(rows) do
		local w = rex.text.width(text(row))
		if w > cols then
			error(what .. ": row " .. i .. " is " .. w .. " cells, more than " .. cols .. ": " .. text(row), 2)
		end
	end
end

local function read(path)
	local fh = io.open(path, "r")
	if not fh then
		return nil
	end
	local s = fh:read("*a")
	fh:close()
	return s
end

local function load()
	return rex.json.decode(assert(read(root .. "prompts/list.json")))
end

local function has(rows, needle, what)
	if not screen(rows):find(needle, 1, true) then
		error((what or needle) .. ": not in\n" .. screen(rows), 2)
	end
end

local tests = {}

function tests.goldens()
	local views = {
		list = { {}, load() },
		search = { { query = "changes find", typing = true }, load() },
		sure = { { selected = "3", sure = "3" }, load() },
		empty = { {}, { storage = "notes", prompts = {}, problem = "macOS doesn't allow it to use Notes." } },
	}
	views.list[2].target = "claude-1"
	for name, view in pairs(views) do
		for _, cols in ipairs({ 40, 24 }) do
			local rows = tab.rows(view[1], view[2], cols)
			fits(rows, cols, name .. " at " .. cols)
			local path = root .. "snap/tabs/prompts_" .. name .. ".w" .. cols .. ".txt"
			local got = screen(rows)
			if update then
				local fh = assert(io.open(path, "w"))
				fh:write(got)
				fh:close()
			else
				equal(got, read(path), path)
			end
		end
	end
	for cols = 0, 12 do
		fits((tab.rows({}, load(), cols)), cols, "narrow")
	end
end

local function type(state, ...)
	for _, key in ipairs({ ... }) do
		tab.type(state, load(), key)
	end
end

function tests.search()
	local state, view = {}, load()
	equal(tab.key(state, view, "/"), "redraw", "/ starts it")
	type(state, "D", "I", "F", "F", "space", "x", "backspace", "m", "y")
	equal(state.query, "DIFF my", "the text")
	local rows = tab.rows(state, view, 40)
	has(rows, "Review my diff")
	equal(screen(rows):find("Explain", 1, true), nil, "only what has every word")
	type(state, "enter")
	equal(state.typing, nil, "Enter ends it")
	equal(tab.key(state, view, "enter")[2].id, "2", "and the found one is selected")
	tab.key(state, view, "escape")
	equal(state.query, nil, "Esc shows all again")

	tab.key(state, view, "/")
	type(state, "О", "б", "ъ", "backspace")
	equal(state.query, "Об", "a letter of two bytes")
	type(state, "zzz")
	equal(state.query, "Об", "no key's name")
	has((tab.rows(state, view, 40)), "Объясни код")
	type(state, "q")
	has((tab.rows(state, view, 40)), "No prompt has these words.")
	equal(tab.key(state, view, "x"), nil, "nothing to delete")
	type(state, "escape")
	equal(state.query, nil, "Esc drops it")
	equal(tab.type(state, view, "tab"), nil, "Tab is the sidecar's")
end

function tests.selection_and_clicks()
	local state, view = {}, load()
	tab.key(state, view, "up")
	equal(state.selected, "3", "up from the first is the last")
	tab.key(state, view, "down")
	equal(state.selected, "1", "and back")
	local rows, pinned, clicks = tab.rows(state, view, 40)
	equal(pinned, 2, "the title and the search stay")
	for i in ipairs(rows) do
		if clicks[i] == "2" then
			equal(tab.click(state, view, i), "redraw", "a click")
			break
		end
	end
	equal(state.selected, "2", "selects it")
	equal(tab.click(state, view, 1), nil, "the title does nothing")
	tab.click(state, view, 2)
	equal(state.typing, true, "a click on the search")
end

function tests.before_the_first_answer()
	has((tab.rows({}, nil, 40)), "Loading prompts")
	equal(tab.key({}, nil, "enter"), nil, "Enter")
	equal(tab.key({}, nil, "+")[1], "ask", "+ works")
	equal(tab.type({ typing = true }, nil, "down"), "redraw", "typing")
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
for _, name in ipairs(names) do
	tests[name]()
end
print("test_tab_prompts: " .. #names .. " passed")
