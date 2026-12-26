-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local format = dofile(dir .. "format.lua")
package.loaded["extensions.raptorpack.format"] = format
local tabs = dofile(dir .. "tabs.lua")
package.loaded["extensions.raptorpack.format"] = nil

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local function ids(list)
	local out = {}
	for _, t in ipairs(list) do
		out[#out + 1] = t.id .. "=" .. t.label .. "/" .. tostring(t.module)
	end
	return table.concat(out, " ")
end

local function text(row)
	local out = {}
	for _, span in ipairs(row) do
		out[#out + 1] = span[1]
	end
	return table.concat(out)
end

local function settings(on)
	local items = {
		{ key = "sidecar.auto_show", kind = "bool", value = true },
		{ key = "sidecar.width", kind = "int", value = 40 },
	}
	-- Out of the tab order, to show the order is fixed.
	for _, id in ipairs({ "reminders", "tasks", "changes" }) do
		items[#items + 1] = { key = "plugins." .. id, kind = "bool", value = on[id] == true }
	end
	return items
end

local tests = {}

function tests.list_without_settings()
	equal(ids(tabs.list()), "session=Session/nil", "nil")
	equal(ids(tabs.list({})), "session=Session/nil", "empty")
end

function tests.list_all_off()
	equal(ids(tabs.list(settings({}))), "session=Session/nil", "all off")
end

function tests.list_one_on()
	equal(ids(tabs.list(settings({ tasks = true }))), "session=Session/nil tasks=Tasks/tab_tasks", "tasks")
end

function tests.list_all_on()
	equal(
		ids(tabs.list(settings({ changes = true, tasks = true, reminders = true }))),
		"session=Session/nil changes=Changes/tab_changes tasks=Tasks/tab_tasks reminders=Reminders/tab_tasks",
		"fixed order"
	)
end

function tests.list_ignores_other_true_items()
	local items = { { key = "sidecar.auto_show", value = true }, { key = "plugins.nope", value = true } }
	equal(ids(tabs.list(items)), "session=Session/nil", "unknown keys")
end

function tests.bar_four_tabs_narrow()
	local list = tabs.list(settings({ changes = true, tasks = true, reminders = true }))
	local row, hits = tabs.bar(list, 2, 24, {})
	equal(rex.text.width(text(row)) <= 24, true, "fits: " .. text(row))
	equal(#hits, 4, "every tab has a hit")
	equal(row[2][2], tabs.active_style, "active style")
	equal(row[1][2], tabs.other_style, "other style")
	for i, h in ipairs(hits) do
		equal(h[3], i, "hit index")
		equal(tabs.hit(hits, h[1]), i, "hit at its start")
	end
	row = tabs.bar(list, 1, 40, {})
	equal(text(row), " Session  Changes  Tasks  Reminders ", "wide bar")
end

function tests.bar_with_the_gear()
	local list = tabs.list(settings({ changes = true, tasks = true, reminders = true }))
	local gear = { "⚙", format.colours.aqua, id = "gear" }
	for cols = 2, 60 do
		local row, hits = tabs.bar(list, 1, cols, { gear })
		equal(rex.text.width(text(row)), cols, "the gear ends the row at " .. cols)
		equal(row[#row], gear, "gear span at " .. cols)
		equal(tabs.hit(hits, cols), "gear", "gear at " .. cols)
		equal(tabs.hit(hits, cols - 1), "gear", "the cell before it at " .. cols)
		equal(tabs.hit(hits, cols - 2) ~= "gear", true, "no more than that at " .. cols)
	end
end

function tests.bar_with_the_dashboards_scope_and_gear()
	local list = { { id = "agents", label = "Agents" }, { id = "routines", label = "Routines" } }
	local function bar(cols)
		return tabs.bar(list, 1, cols, {
			{ "All sessions · a", format.colours.dim, id = "scope" },
			{ "  " },
			{ "⚙", format.colours.aqua, id = "gear" },
		})
	end
	local row, hits = bar(40)
	equal(text(row), " Agents  Routines    All sessions · a  ⚙", "wide")
	equal(row[1][2], tabs.active_style, "active style")
	equal(tabs.hit(hits, 2), 1, "Agents")
	equal(tabs.hit(hits, 18), 2, "Routines")
	equal(tabs.hit(hits, 22), "scope", "the scope's start")
	equal(tabs.hit(hits, 37), "scope", "the scope's end")
	equal(tabs.hit(hits, 38), nil, "between the two")
	equal(tabs.hit(hits, 39), "gear", "the cell before the gear")
	equal(tabs.hit(hits, 40), "gear", "the gear")
	row, hits = bar(30)
	equal(
		text(row),
		" Agents  Routines " .. string.rep(" ", 11) .. "⚙",
		"narrow drops the scope before it cuts a label"
	)
	equal(tabs.hit(hits, 25), nil, "no scope to click")
	equal(tabs.hit(hits, 30), "gear", "the gear stays")
end

function tests.load_on_first_use()
	local built = 0
	package.loaded["extensions.raptorpack.tab_tasks"] = {
		new = function(id)
			built = built + 1
			return { id = id }
		end,
	}
	local list = tabs.list(settings({ reminders = true }))
	equal(tabs.load(list[1]), nil, "Session has no module")
	equal(list[2].mod, nil, "not loaded yet")
	equal(tabs.load(list[2]).id, "reminders", "built with its id")
	tabs.load(list[2])
	equal(built, 1, "loaded once")
	package.loaded["extensions.raptorpack.tab_tasks"] = nil
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
for _, name in ipairs(names) do
	tests[name]()
end
print("test_tabs: " .. #names .. " passed")
