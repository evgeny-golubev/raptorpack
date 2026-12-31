-- Run: sh tools/test-server.sh (a throwaway Rex Server).
-- UPDATE=1 rewrites the goldens testdata/snap/boxes/settings_*.w40.txt and *.w24.txt.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
package.loaded["extensions.raptorpack.format"] = dofile(dir .. "format.lua")
local page = dofile(dir .. "settings_page.lua")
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

--- The rows as a golden file: trailing spaces cut, one line each.
local function screen(rows)
	local lines = {}
	for i, row in ipairs(rows) do
		lines[i] = (text(row):gsub("%s+$", ""))
	end
	return table.concat(lines, "\n") .. "\n"
end

local function fits(rows, cols)
	for i, row in ipairs(rows) do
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

local function settings()
	local name = "claude_session"
	return rex.json.decode(assert(read(snap_dir .. name .. ".json"), name)).data.settings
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

local tests = {}

function tests.goldens()
	for _, cols in ipairs({ 40, 24 }) do
		local rows = page.rows({ row = 1 }, settings(), cols)
		fits(rows, cols)
		golden("settings_claude_session.w" .. cols, rows)
	end
end

function tests.item_rows_carry_their_item()
	for _, cols in ipairs({ 40, 24 }) do
		local items = settings()
		table.insert(items, 1, table.remove(items, 2))
		local rows = page.rows({ row = 1 }, items, cols)
		local found = {}
		for _, row in ipairs(rows) do
			if row.item then
				found[#found + 1] = row.item .. ":" .. text(row):match("[%a][%a%-]*")
			end
		end
		equal(
			table.concat(found, " "),
			"1:Width 2:Auto-show 3:Changes 4:Tasks 5:Reminders 6:Prompts 7:Prompts 8:Dashboard 9:Pond 10:Resume 11:Resume 12:Autopilot 13:Autopilot",
			cols .. " columns: item rows"
		)
	end
end

function tests.choice_rows()
	local items = settings()
	local found = {}
	for _, row in ipairs(page.rows({ row = 1 }, items, 40)) do
		local item = row.item and items[row.item]
		if item and item.kind == "choice" then
			found[#found + 1] = text(row):gsub("│", ""):gsub("%s+", " "):match("^ ?(.-) ?$")
		end
	end
	equal(
		table.concat(found, "|"),
		"Prompts kept in sqlite|Dashboard opens in float|Resume programs allow_full",
		"choice rows"
	)
	local open = items[8]
	equal(open.key, "dashboard.open", "the eighth item")
	equal(page.change(open, "right"), "tab", "→ on dashboard.open")
	equal(page.change(open, "left"), "tab", "← on the first choice wraps to the last")
end

function tests.units()
	local out = screen(page.rows({ row = 1 }, settings(), 40)):gsub("%s+", " ")
	equal(out:find("Width 30%", 1, true) ~= nil, true, "a percentage")
	equal(out:find("Autopilot answers after 10s", 1, true) ~= nil, true, "seconds")
end

function tests.without_settings()
	local rows = page.rows({ row = 1 }, nil, 40)
	equal(screen(rows):find("Settings show once the daemon", 1, true) ~= nil, true, "waiting text")
	for _, row in ipairs(rows) do
		equal(row.item, nil, "no item rows")
	end
end

function tests.keys_move_and_change()
	local page_of, items = { row = 1 }, settings()
	local function press(name)
		return table.concat(page.keys[name](page_of, items) or {}, " ")
	end
	equal(press("up"), "", "nothing above")
	equal(page_of.row, 1, "stays")
	equal(press("space"), "settings set sidecar.auto_show false", "space")
	equal(press("left"), "", "a switch has no left")
	equal(press("down"), "", "down")
	equal(page_of.row, 2, "moves")
	equal(press("left"), "settings set sidecar.width 25", "left")
	equal(press("right"), "settings set sidecar.width 35", "right")
	page_of.row = 99
	page.rows(page_of, items, 40)
	equal(page_of.row, #items, "a draw puts the row in range")
	press("down")
	equal(page_of.row, #items, "nothing below")
	equal(page.keys.space({ row = 1 }, nil), nil, "without settings")
	equal(page.click(page_of, items, {}), nil, "a click on no item")
	equal(page_of.row, #items, "keeps the selection")
	equal(table.concat(page.click(page_of, items, { item = 1 }), " "), "settings set sidecar.auto_show false", "on one")
	equal(page_of.row, 1, "selects it")
end

function tests.change_each_kind()
	local flag = { kind = "bool", value = true }
	local off = { kind = "bool", value = false }
	local width = function(v)
		return { kind = "int", value = v, min = 10, max = 90, step = 5 }
	end
	local open = function(v)
		return { kind = "choice", value = v, choices = { "float", "tab" } }
	end
	local mode = function(v)
		return { kind = "choice", value = v, choices = { "allow_full", "allow_name", "any_full" } }
	end
	local cases = {
		{ flag, "toggle", "false" },
		{ off, "toggle", "true" },
		{ flag, "left", nil },
		{ flag, "right", nil },
		{ width(30), "left", "25" },
		{ width(30), "right", "35" },
		{ width(30), "toggle", "35" },
		{ width(10), "left", nil },
		{ width(90), "right", nil },
		{ width(90), "toggle", "10" },
		{ width(88), "toggle", "10" },
		{ open("float"), "right", "tab" },
		{ open("float"), "toggle", "tab" },
		{ open("tab"), "toggle", "float" },
		{ open("tab"), "right", "float" },
		{ open("float"), "left", "tab" },
		{ mode("allow_full"), "left", "any_full" },
		{ mode("allow_full"), "right", "allow_name" },
		{ mode("any_full"), "right", "allow_full" },
		{ mode("allow_name"), "left", "allow_full" },
		{ { kind = "choice", value = "x", choices = {} }, "right", nil },
		{ { kind = "choice", value = "x", choices = { "x" } }, "toggle", nil },
	}
	for _, case in ipairs(cases) do
		local item, how, want = case[1], case[2], case[3]
		local what = item.kind .. " " .. tostring(item.value) .. " " .. how
		equal(page.change(item, how), want, what)
	end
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
print(string.format("test_settings_page: %d passed, %d failed", #names - failed, failed))
if failed > 0 then
	error("test_settings_page failed", 0)
end
