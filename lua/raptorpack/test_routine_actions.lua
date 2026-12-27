-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local real = rex
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local actions, ran, failure = {}, {}, nil
package.loaded["extensions.raptorpack.session"] = dofile(dir .. "session.lua")
package.loaded["extensions.raptorpack.cli"] = {
	run = function(argv)
		ran[#ran + 1] = table.concat(argv, " ")
		return not failure, failure
	end,
}
-- Nothing else of rex is there: the palette asks nothing.
rex = {
	action = function(action)
		equal(actions[action.name], nil, action.name .. " is defined once")
		equal(action.category, "RaptorPack", action.name .. "'s category")
		actions[action.name] = action
	end,
}
local ok, err = pcall(function()
	dofile(dir .. "routine_actions.lua")
	local ctx = { session_id = "s1", block_id = "b2", origin = "palette" }
	for name, ask in pairs({
		raptorpack_routine_add = "add",
		raptorpack_routine_edit = "edit",
		raptorpack_routine_run = "run",
		raptorpack_routine_delete = "delete",
		raptorpack_routines_missed = "missed",
	}) do
		actions[name].run(ctx)
		equal(ran[#ran], "routine ask " .. ask .. " --block b2", name)
	end
	failure = "raptorpack routine ask: no routine has a missed start to run now\nmore"
	local passed, why = pcall(actions.raptorpack_routines_missed.run, ctx)
	equal(passed, false, "a refusal fails the action")
	equal(why, "no routine has a missed start to run now", "and says why")
end)
rex = real
package.loaded["extensions.raptorpack.session"] = nil
package.loaded["extensions.raptorpack.cli"] = nil
if not ok then
	error(err, 0)
end
