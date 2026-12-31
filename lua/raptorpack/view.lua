-- The sidecar's rows from a snapshot envelope (snap.lua). A row is a list of
-- spans { text, style } (format.lua), at most `cols` cells wide.

local M = {}

local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local box_main = require("extensions.raptorpack.box_main")
local gate_plan = require("extensions.raptorpack.box_gate_plan")
local agents_open = require("extensions.raptorpack.box_agents_open")
local turn_log = require("extensions.raptorpack.box_turn_log")
local box_chat = require("extensions.raptorpack.box_chat")
local box_routines = require("extensions.raptorpack.box_routines")
local snap = require("extensions.raptorpack.snap")
local c = f.colours
local plain, fit = f.plain, f.fit
local bold, dim = c.bold, c.dim

--- Seconds since 1970; RAPTORPACK_TEST_CLOCK fixes it for tests.
function M.clock()
	return tonumber(os.getenv("RAPTORPACK_TEST_CLOCK")) or os.time()
end

--- The settings button, and its span, last on the tab bar or else the header.
M.gear = "⚙"
M.gear_span = { M.gear, c.aqua, id = "gear" }

--- The header's name: the base name of the repository or worktree, else the
--- tab's name, else RaptorPack.
local function place(data)
	for _, key in ipairs({ "repo", "worktree" }) do
		local name = plain(tostring(data[key] or ""):match("([^/]+)/*$") or "")
		if name ~= "" then
			return name
		end
	end
	local tab = plain(data.tab or "")
	return tab ~= "" and tab or "RaptorPack"
end

local function members_of(data)
	local out = {}
	for _, m in ipairs(type(data.members) == "table" and data.members or {}) do
		if type(m) == "table" then
			out[#out + 1] = m
		end
	end
	return out
end

--- "N needs you · N working · N idle", the states that have agents, in the
--- order of theme.states.
local function counts(agents)
	local n = {}
	for _, m in ipairs(agents) do
		local s = theme.state(m)
		n[s] = (n[s] or 0) + 1
	end
	local out = {}
	for _, s in ipairs(theme.states) do
		if n[s] then
			if #out > 0 then
				out[#out + 1] = { " · ", dim }
			end
			out[#out + 1] = { n[s] .. " " .. theme.looks[s].label, theme.looks[s].colour }
		end
	end
	return out
end

--- The clock row of both panels: the clock and the name `at`, then the
--- counts of `agents` (members, or dashboard_data's rows) and the spans
--- `right`; the counts go first when it gets narrow.
function M.header(at, agents, cols, right)
	local left = {
		{ "◷ ", c.blue },
		{ os.date("%H:%M", M.clock()), bold },
		{ "  " },
		{ at, bold },
	}
	local tail = counts(agents)
	if #tail > 0 and #right > 0 then
		tail[#tail + 1] = { "  " }
	end
	tail = f.concat(tail, right)
	if f.width(left) + 1 + f.width(tail) > cols then
		tail = right
	end
	return f.spread(left, tail, cols, true)
end

--- The sidecar's header, with the gear unless `no_gear` (a tab bar has it).
function M.sidecar_header(data, cols, no_gear)
	return M.header(place(data), members_of(data), cols, no_gear and {} or { M.gear_span })
end

--- The rows under the header of both panels: `banner` (snap.banner), then
--- `toast` and `err`, the texts that aren't nil or empty.
function M.notices(cols, banner, toast, err)
	local out = {}
	if banner then
		out[1] = fit({ { banner, banner == snap.RECONNECTING and c.yellow or c.red } }, cols)
	end
	for _, text in ipairs({ toast or "", err or "" }) do
		if plain(text) ~= "" then
			out[#out + 1] = fit({ { "! " .. plain(text), c.red } }, cols)
		end
	end
	return out
end

--- A MEMBERS row of n cells: the model goes first when it gets narrow,
--- then the title in the gap, or what the agent reports in its place. The mark
--- of a result takes that of done or idle. A ↗ marks one that runs in Hub.
local function member_row(m, picked, n)
	local accent = { fg = theme.of(m.agent).accent }
	local name = plain(m.name or m.agent or "")
	local row = {
		{ picked and "▸ " or "  ", bold },
		{ "● ", accent },
		{ name ~= "" and name or "agent", bold },
		{ m.hub and " ↗" or "", accent },
	}
	local model = plain(m.model or "") ~= "" and { { " · " .. plain(m.model), dim } } or {}
	local state = theme.state(m)
	local st = { { "  " }, theme.badge(state, m.agent, m.asks) }
	local said, mark = f.report(m)
	if mark and not m.asks and (state == "done" or state == "idle") then
		st = { { "  " }, mark, { " " .. theme.looks[state].label, theme.looks[state].colour } }
	end
	local right = {}
	local function add(span)
		if #right > 0 then
			right[#right + 1] = { " " }
		end
		right[#right + 1] = span
	end
	if m.autopilot then
		add(theme.auto)
	end
	local asked = tonumber(m.asked) or 0
	if asked > 0 then
		add({ "?" .. asked, c.yellow })
	end
	local used = tonumber(m.used)
	if used then
		add({ f.percent(used), f.level(used) })
	end
	local room = n - f.width(right) - 1
	local out = f.concat(row, model, st)
	if f.width(out) + (said and 2 + f.width({ said }) or 0) > room then
		out = f.concat(row, st)
	end
	local title = plain(m.title or "")
	local left = room - f.width(out)
	if left > 6 and said then
		out = f.concat(out, { { "  " } }, f.fit({ said }, left - 2))
	elseif left > 4 and not said and title ~= "" then
		out = f.concat(out, { { "  " } }, f.clip({ { title } }, left - 2))
	end
	return fit(f.concat(f.pad(out, room, true), { { " " } }, right), n)
end

local function members_box(out, members, picked, cols, folded, focus)
	local start = #out
	f.section(out, cols, c.aqua, "MEMBERS", { { tostring(#members), dim } }, function(n)
		local rows = {}
		for i, m in ipairs(members) do
			rows[i] = member_row(m, m.block == picked, n)
		end
		return rows
	end, f.box_state("members", folded, focus))
	-- The section copies the body's rows without their fields; its blank row
	-- and title come first.
	if #out > start + 2 then
		for i, m in ipairs(members) do
			out[start + 2 + i].agent = m.block
		end
	end
end

local function filled(t)
	return type(t) == "table" and next(t) ~= nil
end

local function talk_of(data)
	return type(data.talk) == "table" and data.talk or {}
end

--- The held requests of the member named `name`, as OPEN shows them.
function M.held_of(data, name)
	local out, held = {}, talk_of(data).held
	for _, h in ipairs(type(held) == "table" and held or {}) do
		if type(h) == "table" and h.name ~= nil and h.name == name and tonumber(h.request) then
			out[#out + 1] = h
		end
	end
	return out
end

--- The selected member's boxes: the agent box, GATE, PLAN, AGENTS, OPEN,
--- the project's ROUTINES, the last turn, the tab's CHAT and LOG; with no turn
--- and no gate only AGENTS, OPEN, ROUTINES and CHAT. `o` as for M.rows.
local function boxes(out, data, m, cols, o)
	local folded, focus = o.folded, o.focus
	local th = theme.of(m.agent)
	local accent = { fg = th.accent }
	local now = M.clock()
	local agents = agents_open.agents(data, cols, now, th.agent, folded, focus, o.run)
	local open = agents_open.open(data, cols, folded, focus, M.held_of(data, m.name), o.held, o.ask, now)
	local chat = box_chat.chat(talk_of(data), cols, folded, focus, { open = o.post })
	local routines = box_routines.box(data, cols, folded, focus, o.routine)
	local list = { agents, open, routines, chat }
	local with_log = filled(data.turn) or filled(data.gate)
	if with_log then
		list = {
			gate_plan.gate(data, cols, folded, focus),
			gate_plan.plan(data, cols, accent, folded, focus),
			agents,
			open,
			routines,
			turn_log.receipt(data, cols, now, accent, folded, focus),
			chat,
		}
	end
	table.insert(list, 1, box_main.box(data, cols, now, folded, focus))
	for _, rows in ipairs(list) do
		for _, row in ipairs(rows) do
			out[#out + 1] = row
		end
	end
	if with_log then
		local colours = { accent = accent, agent = { fg = th.agent } }
		for _, row in ipairs(turn_log.log(data, cols, colours, folded, focus, o.height and o.height - #out)) do
			out[#out + 1] = row
		end
	end
end

--- The data of envelope `env`, or {}. Data of another schema may not have the
--- shape this code reads.
function M.data(env)
	return env and env.schema == snap.SCHEMA and type(env.data) == "table" and env.data or {}
end

--- The rows of envelope `env` (nil before the first snapshot), and the
--- gear's row, if any. A row has the field agent (its member's block), ask,
--- held, run or routine where a click selects that. `o`, all optional:
---   folded   box ids to true
---   focus    the focused box's id
---   banner   snap.banner's text
---   toast    a text
---   no_gear  the tab bar has the gear
---   picked   the member just picked, marked until a snapshot selects it
---   ask      the selected question's id, reversed in OPEN
---   held     the selected held request's number, reversed in OPEN
---   run      the selected Hub run's id, reversed in AGENTS
---   routine  the selected routine's name, reversed in ROUTINES
---   post     the post in CHAT that shows its whole text
---   height   the screen's rows: LOG shows only the lines that fit in them
function M.rows(env, cols, o)
	if cols < 1 then
		return {}
	end
	local data = M.data(env)
	local out = f.concat({ M.sidecar_header(data, cols, o.no_gear) }, M.notices(cols, o.banner, o.toast, data.error))
	local folded, focus = o.folded, o.focus
	local gear = not o.no_gear and 1 or nil
	local members = members_of(data)
	if #members == 0 then
		for _, rows in ipairs({
			agents_open.agents(data, cols, M.clock(), nil, folded, focus, o.run),
			box_routines.box(data, cols, folded, focus, o.routine),
			box_chat.chat(talk_of(data), cols, folded, focus, { open = o.post }),
		}) do
			for _, row in ipairs(rows) do
				out[#out + 1] = row
			end
		end
		return out, gear
	end
	if #members > 1 then
		members_box(out, members, o.picked or data.selected, cols, folded, focus)
	end
	local shown = members[1]
	for _, m in ipairs(members) do
		if m.block == data.selected then
			shown = m
		end
	end
	boxes(out, data, shown, cols, o)
	return out, gear
end

return M
