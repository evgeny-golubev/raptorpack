-- Run: sh tools/test-server.sh (a throwaway Rex Server).
-- UPDATE=1 rewrites the goldens testdata/snap/tabs/changes_*.w40.txt and
-- *.w24.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local modules = { "format", "tabs", "tab_changes" }
local M = {}
for _, name in ipairs(modules) do
	M[name] = dofile(dir .. name .. ".lua")
	package.loaded["extensions.raptorpack." .. name] = M[name]
end
for _, name in ipairs(modules) do
	package.loaded["extensions.raptorpack." .. name] = nil
end
local tab = M.tab_changes
local snap_dir = dir .. "../../testdata/snap/"
local update = os.getenv("UPDATE") == "1"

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
	return rex.json.decode(assert(read(snap_dir .. name .. ".json"), name)).data
end

local function golden(name, got)
	local path = snap_dir .. "tabs/" .. name .. ".txt"
	if update then
		local f = assert(io.open(path, "w"))
		f:write(got)
		f:close()
		return
	end
	local want = read(path)
	if got ~= want then
		error(path .. ": got\n" .. got .. "want\n" .. tostring(want), 2)
	end
end

local cases = {
	{ "changes_changes_repo", "changes_repo", {} },
	{ "changes_tree_changes_repo", "changes_repo", { scope = "uncommitted", tree = true } },
	{ "changes_no_agents", "no_agents", {} },
}

local tests = {}

function tests.goldens()
	if update then
		rex.exec({ "/bin/mkdir", "-p", snap_dir .. "tabs" })
	end
	for _, case in ipairs(cases) do
		local data = load(case[2])
		for _, cols in ipairs({ 40, 24 }) do
			local rows = tab.rows(case[3], data, cols)
			fits(rows, cols, case[1] .. " at " .. cols)
			golden(case[1] .. ".w" .. cols, screen(rows))
		end
	end
end

function tests.goldens_show_the_scope()
	local list = assert(read(snap_dir .. "tabs/changes_changes_repo.w40.txt"))
	for _, needle in ipairs({ "feature/login", "+14 −3", " Last Turn ", "Changed 2", "login_test.go" }) do
		equal(list:find(needle, 1, true) ~= nil, true, needle .. " in the list golden")
	end
	local tree = assert(read(snap_dir .. "tabs/changes_tree_changes_repo.w40.txt"))
	for _, needle in ipairs({ "+52 −19", "Changed 4", "▾ internal", "token.go" }) do
		equal(tree:find(needle, 1, true) ~= nil, true, needle .. " in the tree golden")
	end
end

function tests.loading_without_changes()
	local rows, pinned = tab.rows({}, load("no_agents"), 40)
	equal(screen(rows), "Loading…\n", "loading")
	equal(pinned, 0, "pinned")
	rows = tab.rows({}, nil, 40)
	equal(screen(rows), "Loading…\n", "no data")
end

function tests.scope_falls_back()
	local changes = load("changes_repo").changes
	equal(tab.current({}, changes).id, "turn", "Last Turn by default")
	equal(tab.current({ scope = "branch" }, changes).id, "branch", "wanted")
	equal(tab.current({ scope = "pr" }, changes).id, "turn", "gone: Last Turn")
	table.remove(changes.scopes, 1)
	equal(tab.current({}, changes).id, "uncommitted", "no Last Turn: the first")
	equal(tab.current({}, { scopes = {} }), nil, "none")
end

function tests.more_shows()
	local data = load("changes_repo")
	data.changes.scopes[1].more = 7
	for _, cols in ipairs({ 40, 24 }) do
		local rows = tab.rows({}, data, cols)
		has(rows, "+7 more", "more at " .. cols)
		has(rows, "Changed 9", "total at " .. cols)
	end
end

function tests.versus_note_problem_and_error()
	local data = load("changes_repo")
	local rows = tab.rows({ scope = "branch" }, data, 40)
	has(rows, "No changes on this branch.", "note")
	data.changes.scopes[3].problem = "No upstream for this branch."
	rows = tab.rows({ scope = "branch" }, data, 40)
	has(rows, "No upstream for this branch.", "problem")
	data.changes.scopes[3].problem = nil
	data.changes.scopes[3].files = { { path = "a.go", mark = "M" } }
	rows = tab.rows({ scope = "branch" }, data, 40)
	has(rows, "vs main", "versus")
	data.changes.error = "fatal: not a git repository"
	rows = tab.rows({}, data, 40)
	has(rows, "fatal: not a git repository", "error")
end

function tests.a_problem_hides_the_files_from_keys()
	local data = load("changes_repo")
	data.changes.scopes[1].problem = "git failed"
	local state = {}
	equal(tab.key(state, data, "down"), nil, "nothing to select")
	equal(tab.key(state, data, "enter"), nil, "nothing to open")
end

function tests.empty_branch_falls_back_to_the_folder()
	local data = load("changes_repo")
	data.changes.branch, data.changes.root = "", "/src/app"
	has(tab.rows({}, data, 40), "app", "the folder")
	data.changes.root = ""
	has(tab.rows({}, data, 40), "Changes", "no folder")
end

function tests.targets()
	local data = load("changes_repo")
	local rows, pinned, targets = tab.rows({ selected = { turn = "internal/auth/login.go" } }, data, 40)
	equal(targets.scope_row, 2, "wide scope row")
	equal(#targets.scopes, 3, "scope hits")
	local bar = text(rows[2])
	for _, h in ipairs(targets.scopes) do
		local cell = rex.text.truncate(bar, h[2])
		equal(rex.text.width(cell), h[2], h[3] .. " hit inside the bar")
	end
	equal(targets.scopes[1][3], "turn", "first scope")
	equal(text(rows[1]):sub(-#"≣ ╮"):find("≣", 1, true) ~= nil, true, "switch on the title row")
	equal(targets.switch[1], 1, "switch row")
	equal(rex.text.width(rex.text.truncate(text(rows[1]), targets.switch[2])), targets.switch[2], "switch col")
	local files = {}
	for y, e in pairs(targets.lines) do
		equal(y > pinned, true, "file rows below the pinned ones")
		equal(text(rows[y]):find(e.name, 1, true) ~= nil, true, e.name .. " on its row")
		files[#files + 1] = e.key
	end
	table.sort(files)
	equal(table.concat(files, " "), "internal/auth/login.go internal/auth/login_test.go", "file targets")
	has(rows, "› M login.go", "selection")
	rows, _, targets = tab.rows({}, data, 24)
	equal(targets.scope_row, 3, "narrow scope row")
	equal(text(rows[3]):find("Turn", 1, true) ~= nil, true, "short names: " .. text(rows[3]))
end

function tests.folded_folder()
	local data = load("changes_repo")
	local rows = tab.rows({ scope = "uncommitted", tree = true, folded = { internal = true } }, data, 40)
	has(rows, "▸ internal (2)", "folded")
	equal(screen(rows):find("token.go", 1, true), nil, "hidden")
end

function tests.fits_any_width()
	local data = load("changes_repo")
	data.changes.scopes[1].more = 12
	data.changes.error = "an error that is rather long and goes on"
	for _, state in ipairs({ {}, { scope = "uncommitted", tree = true }, { scope = "branch" } }) do
		for cols = 1, 60 do
			fits(tab.rows(state, data, cols), cols, "width " .. cols)
		end
	end
end

function tests.left_right_wrap_and_keep_selection()
	local data = load("changes_repo")
	local state = { scroll = 5 }
	equal(tab.key(state, data, "down"), "redraw", "down")
	equal(state.selected.turn, "internal/auth/login.go", "first file")
	equal(tab.key(state, data, "left"), "redraw", "left")
	equal(state.scope, "branch", "left wraps to the last")
	equal(state.scroll, 0, "scroll back to the top")
	tab.key(state, data, "right")
	equal(state.scope, "turn", "right wraps to the first")
	tab.key(state, data, "right")
	equal(state.scope, "uncommitted", "right")
	tab.key(state, data, "down")
	tab.key(state, data, "down")
	equal(state.selected.uncommitted, "docs/old.md", "uncommitted's own selection")
	tab.key(state, data, "left")
	equal(state.selected.turn, "internal/auth/login.go", "Last Turn's selection kept")
	has(tab.rows(state, data, 40), "› M login.go", "selection drawn")
	tab.key(state, data, "down")
	tab.key(state, data, "down")
	equal(state.selected.turn, "internal/auth/login_test.go", "down stops at the last")
	tab.key(state, data, "up")
	equal(state.selected.turn, "internal/auth/login.go", "up")
	equal(tab.key(state, data, "q"), nil, "other keys")
	equal(tab.key({}, load("no_agents"), "down"), nil, "no changes")
end

function tests.selected_row()
	local data = load("changes_repo")
	local state = { selected = { turn = "internal/auth/login_test.go" } }
	local rows, _, targets = tab.rows(state, data, 40)
	equal(targets.lines[targets.selected].key, "internal/auth/login_test.go", "selected target")
	equal(text(rows[targets.selected]):find("› A login_test.go", 1, true) ~= nil, true, "selected row")
end

function tests.t_toggles_tree()
	local data = load("changes_repo")
	local state = {}
	equal(tab.key(state, data, "t"), "redraw", "t")
	equal(state.tree, true, "tree on")
	tab.key(state, data, "t")
	equal(state.tree, false, "tree off")
end

function tests.enter_folds_folders_and_opens_files()
	local data = load("changes_repo")
	local state = { scope = "uncommitted", tree = true }
	equal(tab.key(state, data, "down"), "redraw", "down")
	equal(state.selected.uncommitted, "\0dir\0docs", "the docs folder")
	equal(tab.key(state, data, "enter"), "redraw", "enter on a folder")
	equal(state.folded.docs, true, "folded")
	has(tab.rows(state, data, 40), "▸ docs (2)", "drawn folded")
	tab.key(state, data, "space")
	equal(state.folded.docs, nil, "space unfolds")
	tab.key(state, data, "down")
	tab.key(state, data, "down")
	local action = tab.key(state, data, "enter")
	equal(type(action), "table", "a file gives an action")
	equal(table.concat(action, " "), "diff uncommitted docs/guide/login.md", "diff action")
	action = tab.key({}, data, "enter")
	equal(table.concat(action, " "), "diff turn internal/auth/login.go", "no selection: the first file")
	equal(tab.key({ scope = "branch" }, data, "enter"), nil, "no files")
end

function tests.clicks()
	local data = load("changes_repo")
	for _, cols in ipairs({ 40, 24 }) do
		local state = {}
		local _, _, targets = tab.rows(state, data, cols)
		local h = targets.scopes[2]
		equal(tab.click(state, data, targets.scope_row, h[1]), "redraw", "scope click at " .. cols)
		equal(state.scope, "uncommitted", "scope switched at " .. cols)
		equal(tab.click(state, data, targets.scope_row, targets.scopes[3][2]), "redraw", "last scope")
		equal(state.scope, "branch", "branch at " .. cols)
		equal(tab.click(state, data, targets.switch[1], targets.switch[2]), "redraw", "switch at " .. cols)
		equal(state.tree, true, "tree at " .. cols)
	end
	local state = {}
	local _, _, targets = tab.rows(state, data, 40)
	equal(tab.click(state, data, targets.scope_row, 1), nil, "beside the scopes")
	for y, e in pairs(targets.lines) do
		if e.key == "internal/auth/login_test.go" then
			local action = tab.click(state, data, y, 5)
			equal(table.concat(action, " "), "diff turn internal/auth/login_test.go", "file click")
			equal(state.selected.turn, e.key, "click selects")
		end
	end
	state = { scope = "uncommitted", tree = true }
	_, _, targets = tab.rows(state, data, 40)
	for y, e in pairs(targets.lines) do
		if e.dir == "internal" then
			equal(tab.click(state, data, y, 5), "redraw", "folder click")
			equal(state.folded.internal, true, "folder folded")
		end
	end
	equal(tab.click(state, data, 99, 1), nil, "below the rows")
end

function tests.gone_scope_falls_back()
	local data = load("changes_repo")
	local state = { scope = "pr", selected = { turn = "internal/auth/login_test.go" } }
	equal(table.concat(tab.key(state, data, "enter"), " "), "diff turn internal/auth/login_test.go", "Last Turn")
	tab.key(state, data, "right")
	equal(state.scope, "uncommitted", "steps from Last Turn")
	state.scope = "pr"
	table.remove(data.changes.scopes, 1)
	tab.key(state, data, "right")
	equal(state.scope, "branch", "no Last Turn: steps from the first")
	state.selected.branch = "gone.go"
	data.changes.scopes[2].files = { { path = "a.go", mark = "M" }, { path = "b.go", mark = "M" } }
	tab.key(state, data, "down")
	equal(state.selected.branch, "a.go", "a gone selection starts at the top")
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
for _, name in ipairs(names) do
	tests[name]()
end
print("test_tab_changes: " .. #names .. " passed")
