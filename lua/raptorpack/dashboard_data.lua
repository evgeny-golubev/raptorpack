-- The Dashboard's agents, tabs and runs from a dashboard snapshot's data. Go
-- has collected, sorted and cut them already. Ported from v3's
-- dashboard_data.lua.
local f = require("extensions.raptorpack.format")

local M = {}

M.hour = 3600

M.states = { "blocked", "error", "working", "done", "idle" }
local labels = { blocked = "needs you", error = "failed", working = "working", done = "done", idle = "idle" }
local ranks = {}
for i, s in ipairs(M.states) do
	ranks[s] = i
end

--- A state's place in M.states; an unknown one is idle.
function M.rank(state)
	return ranks[state] or #M.states
end

--- How the Dashboard names a state.
function M.label(state)
	return labels[M.states[M.rank(state)]]
end

--- An agent's text on one line, without terminal controls; nil when empty.
function M.clean(s)
	s = f.plain(s):gsub("%s+", " ")
	return s ~= "" and s or nil
end

local function row(a)
	local runs = {}
	for i, r in ipairs(a.runs or {}) do
		runs[i] = { at = r.at, text = M.clean(r.text) or "", ms = r.ms, last = r.last }
	end
	return {
		session_id = a.session_id,
		session = M.clean(a.session),
		tab_id = a.tab_id,
		tab = M.clean(a.tab),
		block_id = a.block_id,
		agent = a.agent,
		hub = a.hub,
		name = M.clean(a.name),
		title = M.clean(a.title),
		task = M.clean(a.task),
		state = M.states[M.rank(a.state)],
		msg = M.clean(a.msg),
		updated = a.updated,
		model = M.clean(a.model),
		effort = M.clean(a.effort),
		used = a.used,
		folder = M.clean(a.folder),
		runs = runs,
		order = a.order,
	}
end

--- The agents to show, in Go's order: every session's, or with scope "own"
--- those of `own_session`.
function M.rows(data, scope, own_session)
	local rows = {}
	for _, a in ipairs(data and data.agents or {}) do
		if scope ~= "own" or a.session_id == own_session then
			rows[#rows + 1] = row(a)
		end
	end
	return rows
end

--- The index of the agent that reported last, else 1.
function M.newest(rows)
	local best = 1
	for i, r in ipairs(rows) do
		if (r.updated or 0) > (rows[best].updated or 0) then
			best = i
		end
	end
	return best
end

--- The states that agents are in, in the order of M.states: { state, n, label }.
function M.counts(rows)
	local n = {}
	for _, r in ipairs(rows) do
		n[r.state] = (n[r.state] or 0) + 1
	end
	local out = {}
	for _, s in ipairs(M.states) do
		if n[s] then
			out[#out + 1] = { state = s, n = n[s], label = labels[s] }
		end
	end
	return out
end

local function before(a, b)
	if a.rank ~= b.rank then
		return a.rank < b.rank
	end
	return a.order < b.order
end

--- The tabs with agents: { id, session_id, session, tab_id, tab, state (of
--- its most urgent agent), rows (indexes in `rows`) }. By session, the one
--- with the most urgent agent first, and in a session the same way; ties keep
--- Rex's order.
function M.tabs(rows)
	local tabs, places, by_id, sessions = {}, {}, {}, {}
	local function add(place, r)
		place = place or { rank = #M.states, order = math.huge }
		place.rank = math.min(place.rank, M.rank(r.state))
		place.order = math.min(place.order, r.order or 0)
		return place
	end
	for i, r in ipairs(rows) do
		local id = tostring(r.session_id) .. "/" .. tostring(r.tab_id)
		local t = by_id[id]
		if not t then
			t = {
				id = id,
				session_id = r.session_id,
				session = r.session,
				tab_id = r.tab_id,
				tab = r.tab,
				rows = {},
			}
			by_id[id] = t
			tabs[#tabs + 1] = t
		end
		t.rows[#t.rows + 1] = i
		places[t] = add(places[t], r)
		sessions[r.session_id] = add(sessions[r.session_id], r)
	end
	table.sort(tabs, function(a, b)
		if a.session_id ~= b.session_id then
			return before(sessions[a.session_id], sessions[b.session_id])
		end
		return before(places[a], places[b])
	end)
	for _, t in ipairs(tabs) do
		t.state = M.states[places[t].rank]
	end
	return tabs
end

--- Whether a run counts at `now`: one of the last hour, or the agent's last
--- one while that still goes on, whenever it began.
local function shown_run(run, state, now)
	local at = run.at or 0
	local current = run.last and (state == "working" or state == "blocked")
	return at ~= 0 and (at >= now - M.hour or current)
end

--- LAST ACTIVITY: the rows' runs, the newest first: { at, text, ms, last, row }.
function M.activity(rows, now)
	local out, place = {}, {}
	for _, r in ipairs(rows) do
		for _, run in ipairs(r.runs) do
			if shown_run(run, r.state, now) then
				local x = { at = run.at, text = run.text, ms = run.ms, last = run.last, row = r }
				out[#out + 1] = x
				place[x] = #out
			end
		end
	end
	table.sort(out, function(a, b)
		if a.at ~= b.at then
			return a.at > b.at
		end
		return place[a] < place[b]
	end)
	return out
end

return M
