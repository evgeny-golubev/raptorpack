-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local real = rex
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local actions, pick, picked

--- Loads routine_actions.lua into a rex with only the fields that it uses: any
--- other use is an error.
local function define()
	actions, pick, picked = {}, nil, nil
	rex = {
		ui = {
			pick = function(args)
				picked = args
				return pick()
			end,
		},
		action = function(action)
			equal(actions[action.name], nil, action.name .. " is defined once")
			actions[action.name] = action
			actions[#actions + 1] = action
		end,
	}
	dofile(dir .. "routine_actions.lua")
end

local tests = {}

function tests.definitions()
	define()
	equal(#actions, 1, "the actions")
	local missed = actions.raptorpack_routines_missed
	equal(missed.title .. ", " .. missed.category, "RaptorPack: Missed Routines, RaptorPack", "the palette")
	equal(missed.args.items, "array", "its list")
end

function tests.missed()
	define()
	local run = actions.raptorpack_routines_missed.run
	local items = { { id = "r1", title = "Nightly" } }
	pick = function()
		return "r1"
	end
	local answer = run({}, { items = items })
	equal(picked.items, items, "the list as it is")
	equal(picked.title, "Missed routines", "the title")
	equal(picked.timeout, 590, "the time limit, below the daemon's")
	equal(answer.choice, "r1", "the choice")
	equal(answer.reason, nil, "no reason with a choice")

	pick = function()
		return nil, "failed", "no palette"
	end
	answer = run({}, { items = items })
	equal(answer.choice, nil, "no choice")
	equal(answer.reason .. ": " .. answer.detail, "failed: no palette", "why there is none")
end

function tests.missed_without_a_list()
	define()
	for _, args in ipairs({ false, {} }) do
		local done, failure = pcall(actions.raptorpack_routines_missed.run, {}, args or nil)
		equal(done, false, "it fails")
		equal(failure, "RaptorPack asks this by itself when routines missed their start", "the reason")
	end
	equal(picked, nil, "nobody was asked")
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
local ok, err = pcall(function()
	for _, name in ipairs(names) do
		tests[name]()
	end
end)
rex = real
assert(ok, err)
print("test_routine_actions: " .. #names .. " passed")
