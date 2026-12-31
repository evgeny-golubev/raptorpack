-- The Dashboard's agents, tabs and runs from a dashboard snapshot's data. Go
-- has collected and cut them already. Ported from v3's
-- dashboard_data.lua.
local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local agents_open = require("extensions.raptorpack.box_agents_open")

local M = {}

local ranks = {}
for i, s in ipairs(theme.states) do
	ranks[s] = i
end

--- A state's place in theme.states; an unknown one is idle.
function M.rank(state)
	return ranks[state] or #theme.states
end

--- An agent's text on one line, without terminal controls; nil when empty.
function M.clean(s)
	s = f.one_line(s)
	return s ~= "" and s or nil
end

local function row(a)
	local runs = {}
	for i, r in ipairs(a.runs or {}) do
		runs[i] = { at = r.at, text = M.clean(r.text) or "", ms = r.ms, last = r.last }
	end
	local ask = agents_open.ask_of(a)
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
		state = theme.state(a),
		own_state = theme.state({ state = a.state }), -- without the open requests to it
		asked = a.asked,
		asks = a.asks,
		autopilot = a.autopilot,
		ask = ask and {
			id = ask.id,
			text = M.clean(ask.text),
			count = ask.count,
			ends = ask.ends,
			answer = ask.answer,
		},
		stage = a.stage,
		result = a.result,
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

--- The agents to show: every session's, or with scope "own" those of
--- `own_session`. The most urgent first, in a state the latest report, then in
--- Rex's order.
function M.rows(data, scope, own_session)
	local rows = {}
	for _, a in ipairs(data and data.agents or {}) do
		if scope ~= "own" or a.session_id == own_session then
			rows[#rows + 1] = row(a)
		end
	end
	local places = {}
	for i, r in ipairs(rows) do
		places[r] = i
	end
	table.sort(rows, function(a, b)
		local x, y = ranks[a.state], ranks[b.state]
		if x ~= y then
			return x < y
		end
		x, y = a.updated or 0, b.updated or 0
		if x ~= y then
			return x > y
		end
		return places[a] < places[b]
	end)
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

--- The tabs with agents: { id, session_id, session, tab_id, tab, state (of
--- its most urgent agent), rows (indexes in `rows`) }. By session, the one
--- with the most urgent agent first, and in a session the same way; ties keep
--- Rex's order.
function M.tabs(rows)
	local tabs, places, by_id, sessions = {}, {}, {}, {}
	local function add(place, r)
		place = place or { rank = #theme.states, order = math.huge }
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
		local x, y = places[a], places[b]
		if a.session_id ~= b.session_id then
			x, y = sessions[a.session_id], sessions[b.session_id]
		end
		-- No `return f(x, y)` here: in Rex Server 1.1.0-preview.4 a sort's
		-- function that ends in a call gives that call wrong arguments.
		if x.rank ~= y.rank then
			return x.rank < y.rank
		end
		return x.order < y.order
	end)
	for _, t in ipairs(tabs) do
		t.state = theme.states[places[t].rank]
	end
	return tabs
end

--- LAST ACTIVITY: the rows' runs, the newest first: { at, text, ms, last, row }.
function M.activity(rows)
	local out, place = {}, {}
	for _, r in ipairs(rows) do
		for _, run in ipairs(r.runs) do
			local x = { at = run.at, text = run.text, ms = run.ms, last = run.last, row = r }
			out[#out + 1] = x
			place[x] = #out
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
