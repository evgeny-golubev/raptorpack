-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
package.loaded["extensions.raptorpack.format"] = dofile(dir .. "format.lua")
package.loaded["extensions.raptorpack.theme"] = dofile(dir .. "theme.lua")
local D = dofile(dir .. "dashboard_data.lua")
package.loaded["extensions.raptorpack.format"] = nil
package.loaded["extensions.raptorpack.theme"] = nil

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

-- Every session's agents, in Go's order.
local rows = D.rows(data, "all", "session:1")
equal(
	list(rows, block),
	"block:6, block:5, block:1, block:2, block:4, block:7, block:3",
	"every session's agents in the snapshot's order"
)
equal(rows[1].msg, "Push to https://•••@git.example/site?", "what it needs")
equal(rows[3].model, "Opus 4.7", "the model")
equal(rows[3].used, 42.5, "the context in use")
equal(rows[4].hub, true, "a Hub run")
equal(rows[4].task, "Review the login change", "its task")
equal(rows[4].title, nil, "no title")
equal(#rows[4].runs, 0, "no runs")

equal(D.newest(rows), 3, "the agent that reported last")

-- Tabs: the session with the most urgent agent first, then its tabs.
local tabs = D.tabs(rows)
local function tab(t)
	return t.id .. " " .. t.state .. " " .. table.concat(t.rows, "+")
end
equal(
	list(tabs, tab),
	"session:2/window:3 blocked 1+6, session:1/window:2 error 2+5, session:1/window:1 working 3+4+7",
	"tab order"
)
equal(tabs[1].session .. " › " .. tabs[1].tab, "home › site", "a tab's labels")

-- Scope "own": the Dashboard's session only.
local own = D.rows(data, "own", "session:1")
equal(list(own, block), "block:5, block:1, block:2, block:4, block:3", "the own session's agents")
equal(list(D.tabs(own), tab), "session:1/window:2 error 1+4, session:1/window:1 working 2+3+5", "its tabs")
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
equal(asking[1].asks, nil, "doesn't ask")
equal(asking[2].asks, true, "asks")
equal(list(D.tabs(asking), tab), "s1/w3 done 3, s1/w1 idle 1, s1/w2 idle 2", "the tabs' order and states")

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
