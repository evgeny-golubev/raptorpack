-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local tabs = dofile(dir .. "tabs.lua")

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
	local row, hits = tabs.bar(list, 2, 24)
	equal(rex.text.width(text(row)) <= 24, true, "fits: " .. text(row))
	equal(#hits, 4, "every tab has a hit")
	equal(row[2][2], tabs.active_style, "active style")
	equal(row[1][2], tabs.other_style, "other style")
	for i, h in ipairs(hits) do
		equal(h[3], i, "hit index")
		equal(tabs.hit(hits, h[1]), i, "hit at its start")
	end
	row = tabs.bar(list, 1, 40)
	equal(text(row), " Session  Changes  Tasks  Reminders ", "wide bar")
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
