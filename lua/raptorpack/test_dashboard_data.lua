-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
package.loaded["extensions.raptorpack.format"] = dofile(dir .. "format.lua")
package.loaded["extensions.raptorpack.theme"] = dofile(dir .. "theme.lua")
package.loaded["extensions.raptorpack.box_agents_open"] = dofile(dir .. "box_agents_open.lua")
local D = dofile(dir .. "dashboard_data.lua")
package.loaded["extensions.raptorpack.format"] = nil
package.loaded["extensions.raptorpack.theme"] = nil
package.loaded["extensions.raptorpack.box_agents_open"] = nil

-- The golden clock, 2026-12-23T09:30:00Z.
local now = 1798018200

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local function list(items, show)
	local out = {}
	for i, item in ipairs(items) do
		out[i] = tostring(show(item))
	end
	return table.concat(out, ", ")
end

local function block(r)
	return r.block_id
end

local file = assert(io.open(dir .. "../../testdata/snap/dashboard.json", "r"))
local data = rex.json.decode(file:read("*a")).data
file:close()

-- Every session's agents, the most urgent first.
local rows = D.rows(data, "all", "session:1")
equal(
	list(rows, block),
	"block:1, block:6, block:5, block:2, block:4, block:7, block:3",
	"every session's agents in order"
)
equal(rows[2].msg, "Push to https://•••@git.example/site?", "what it needs")
equal(rows[1].model, "Opus 4.7", "the model")
equal(rows[1].used, 42.5, "the context in use")
equal(rows[4].hub, true, "a Hub run")
equal(rows[4].task, "Review the login change", "its task")
equal(rows[4].title, nil, "no title")
equal(#rows[4].runs, 0, "no runs")

equal(D.newest(rows), 1, "the agent that reported last")

-- Tabs: the session with the most urgent agent first, then its tabs.
local tabs = D.tabs(rows)
local function tab(t)
	return t.id .. " " .. t.state .. " " .. table.concat(t.rows, "+")
end
equal(
	list(tabs, tab),
	"session:1/window:1 blocked 1+4+7, session:1/window:2 error 3+5, session:2/window:3 blocked 2+6",
	"tab order"
)
equal(tabs[3].session .. " › " .. tabs[3].tab, "home › site", "a tab's labels")

-- Scope "own": the Dashboard's session only.
local own = D.rows(data, "own", "session:1")
equal(list(own, block), "block:1, block:5, block:2, block:4, block:3", "the own session's agents")
equal(list(D.tabs(own), tab), "session:1/window:1 blocked 1+3+5, session:1/window:2 error 2+4", "its tabs")
equal(#D.rows(data, "own", nil), 0, "own session unknown")

-- LAST ACTIVITY: the newest first, with lengths.
local activity = D.activity(rows)
equal(
	list(activity, function(x)
		return x.row.block_id .. " " .. x.text .. " " .. tostring(x.ms)
	end),
	"block:1 Now fix it and run all the tests nil, "
		.. "block:6 Build the site and push it nil, "
		.. "block:4 Write the upgrade guide 1080000, "
		.. "block:7 Try a dark theme 300000, "
		.. "block:1 Add a test for the expired token 720000",
	"the runs"
)
equal(activity[1].last, true, "an agent's latest run")
equal(activity[5].last, nil, "an earlier run")

-- Runs that began at the same time keep the rows' order.
local ties = D.rows({
	agents = {
		{ block_id = "a", state = "idle", runs = { { at = now, text = "one" } } },
		{ block_id = "b", state = "idle", runs = { { at = now, text = "two" }, { at = now + 1, text = "new" } } },
	},
})
equal(
	list(D.activity(ties), function(x)
		return x.text
	end),
	"new, one, two",
	"ties"
)

-- Tabs that are as urgent keep Rex's order, whatever reported last.
local function agent(session, window, order, state)
	return { session_id = session, tab_id = window, block_id = "b" .. order, order = order, state = state }
end
local even = D.tabs(D.rows({
	agents = {
		agent("s2", "w4", 3, "working"),
		agent("s1", "w2", 1, "working"),
		agent("s1", "w1", 0, "working"),
		agent("s1", "w3", 2, "idle"),
	},
}))
equal(
	list(even, function(t)
		return t.id
	end),
	"s1/w1, s1/w2, s1/w3, s2/w4",
	"ties in Rex's order"
)

-- An agent that asks counts and sorts as the state it has.
local asking = D.rows({
	agents = {
		agent("s1", "w1", 0, "idle"),
		{ session_id = "s1", tab_id = "w2", block_id = "b1", order = 1, state = "idle", asks = true },
		agent("s1", "w3", 2, "done"),
	},
})
equal(asking[2].asks, nil, "doesn't ask")
equal(asking[3].asks, true, "asks")
equal(list(D.tabs(asking), tab), "s1/w3 done 1, s1/w1 idle 2, s1/w2 idle 3", "the tabs' order and states")

-- In a state the latest report first, then Rex's order; open requests to an
-- agent make it as urgent as one that needs the user.
local function report(id, state, updated, asked)
	return { session_id = "s1", tab_id = id, block_id = id, state = state, updated = updated, asked = asked }
end
local sorted = D.rows({
	agents = {
		report("idle", "idle", 9),
		report("old", "done", 1),
		report("asked", "working", 2, 1),
		report("new", "done", 5),
		report("same", "done", 5),
		report("failed", "error"),
		report("blocked", "blocked", 3),
	},
})
equal(list(sorted, block), "blocked, asked, failed, new, same, old, idle", "the order")
equal(sorted[2].state .. " " .. sorted[2].own_state, "blocked working", "its own state stays")

-- States.
equal(D.rank("blocked"), 1, "needs you first")
equal(D.rank("idle"), 5, "idle last")
equal(D.rank("nonsense"), 5, "an unknown state ranks as idle")

-- Unknown fields are ignored, an unknown state is idle, and texts are on one
-- line without escape sequences.
local odd = D.rows({
	later = { 1 },
	agents = {
		{
			session_id = "s",
			tab_id = "w",
			block_id = "b",
			state = "nonsense",
			later = true,
			title = "Fix\27]0;owned\7\nthe \27[2Jlogin",
			msg = " \n ",
			runs = { { at = now, text = "Run\nit\27[31m", later = 1 } },
		},
	},
})
equal(odd[1].later, nil, "an unknown field")
equal(odd[1].runs[1].later, nil, "a run's unknown field")
equal(odd[1].state, "idle", "an unknown state")
equal(odd[1].title, "Fix the login", "a clean title")
equal(odd[1].msg, nil, "a blank text")
equal(odd[1].runs[1].text, "Run it", "a clean prompt")
equal(#D.tabs(odd), 1, "its tab")

-- A held question, and ones that can't be shown or opened.
local held = D.rows({
	agents = {
		{ block_id = "a", ask = { id = "q1", text = "Which\n\27[31mcolor?", count = 3, later = 1 } },
		{ block_id = "b", ask = { id = "q2", text = " \27[2J" } },
		{ block_id = "c", ask = { text = "Which size?" } },
		{ block_id = "d" },
	},
})
equal(held[1].ask.id .. " " .. held[1].ask.text .. " " .. held[1].ask.count, "q1 Which color? 3", "the question")
equal(held[1].ask.later, nil, "a question's unknown field")
for i = 2, 4 do
	equal(held[i].ask, nil, "no question in " .. held[i].block_id)
end

-- Autopilot, with and without a clock.
local auto = D.rows({
	agents = {
		{ block_id = "a", autopilot = true, ask = { id = "q1", text = "Which?", ends = now + 8, answer = "Red" } },
		{ block_id = "b", autopilot = true, ask = { id = "q2", text = "Which?" } },
		{ block_id = "c" },
	},
})
equal(auto[1].autopilot, true, "on Autopilot")
equal(auto[1].ask.ends - now .. " " .. auto[1].ask.answer, "8 Red", "its clock")
equal(auto[2].autopilot, true, "on without a clock")
equal(auto[2].ask.ends or auto[2].ask.answer, nil, "no clock")
equal(auto[3].autopilot, nil, "not on Autopilot")

-- What the agents report.
local reported = D.rows({
	agents = {
		{ block_id = "a", stage = { kind = "planning", text = "Reading it" } },
		{ block_id = "b", result = { kind = "good", text = "Fixed" } },
		{ block_id = "c" },
	},
})
equal(reported[1].stage.text, "Reading it", "a stage")
equal(reported[2].result.kind .. " " .. reported[2].result.text, "good Fixed", "a result")
equal(reported[3].stage or reported[3].result, nil, "no report")

-- An empty snapshot.
for _, empty in ipairs({ {}, { agents = {}, runs_read = true } }) do
	local none = D.rows(empty)
	equal(#none, 0, "no rows")
	equal(#D.tabs(none), 0, "no tabs")
	equal(#D.activity(none), 0, "no activity")
	equal(D.newest(none), 1, "newest of none")
end
equal(#D.rows(nil), 0, "no data")

print("test_dashboard_data: ok")
