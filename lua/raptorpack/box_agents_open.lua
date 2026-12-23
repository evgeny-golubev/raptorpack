-- The AGENTS and OPEN boxes of the Session tab, from a sidecar snapshot's
-- data, as rows of spans. No data gives no rows.

local M = {}

local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local c = f.colours
local gold = { fg = 221 }

local box = f.box_state

--- As Go's session.AgentRunning: not finished, and heard from within 300 s.
function M.running(a, now)
	local last = tonumber(a.last) or 0
	return not a.finished and (last == 0 or now - last <= 300)
end

--- The rows of a list, oldest first, that its box shows: every live one, and
--- the latest past ones up to 5 rows in all. Returns their indexes, newest
--- first.
local function latest_rows(list)
	local room = 5
	for _, a in ipairs(list) do
		room = room - (a.live and 1 or 0)
	end
	local out = {}
	for i = #list, 1, -1 do
		if list[i].live then
			out[#out + 1] = i
		elseif room > 0 then
			room = room - 1
			out[#out + 1] = i
		end
	end
	return out
end

--- The subagents as swimlanes on one time axis: the running ones and the
--- latest past ones up to 5, newest first, numbered oldest first. A running
--- one has a ● that is bold on even seconds. `colour` is the agent kind's
--- subagent colour, Claude's by default.
function M.agents(data, cols, now, colour, folded, focus)
	local agent_c = { fg = colour or theme.of("claude").agent }
	local agents = {}
	for _, a in ipairs(data and data.agents or {}) do
		local live = M.running(a, now)
		local start = tonumber(a.start)
		if start == 0 then
			start = nil
		end
		agents[#agents + 1] = {
			live = live,
			start = start,
			stop = live and now or (tonumber(a.last) or start),
			mark = a.finished and { "✓", c.mint } or live and { "●", agent_c } or { "○", c.dim },
			lane = live and agent_c or a.finished and { fg = c.mint.fg, dim = true } or c.dim,
			text = f.plain(a.description or a.type or "agent"),
		}
	end
	local fresh, running = false, 0
	for _, a in ipairs(agents) do
		running = running + (a.live and 1 or 0)
		fresh = fresh or a.live or now - (a.stop or now) <= 86400
	end
	if not fresh then
		return {}
	end
	local rows = latest_rows(agents)
	local from, to = math.huge, 0
	for _, i in ipairs(rows) do
		local a = agents[i]
		if a.start then
			from, to = math.min(from, a.start), math.max(to, a.stop)
		end
	end
	local out = {}
	f.section(out, cols, agent_c, "AGENTS · " .. running .. " running", { { #agents .. " total" } }, function(n)
		local body = {}
		local label_w = math.max(8, math.floor(n * 0.4))
		local bar_w = n - label_w - 7 - 2
		for _, i in ipairs(rows) do
			local a = agents[i]
			local mark = a.mark
			if a.live and math.floor(now) % 2 == 0 then
				mark = { mark[1], { fg = mark[2].fg, bold = true } }
			end
			local row = f.pad({ mark, { " " .. i .. ": " .. a.text } }, label_w)
			if bar_w >= 4 then
				local span = math.max(1, to - from)
				local s = a.start and math.floor((a.start - from) / span * (bar_w - 1)) + 1 or 1
				local e = a.start and math.max(s, math.floor((a.stop - from) / span * (bar_w - 1)) + 1) or 0
				row[#row + 1] = { " " }
				for cell = 1, bar_w do
					if cell >= s and cell <= e then
						row[#row + 1] = { a.live and "━" or "─", a.lane }
					else
						row[#row + 1] = { "·", c.dim }
					end
				end
			end
			local took = a.start and f.clock(a.stop - a.start) or ""
			body[#body + 1] = f.spread(row, { { took } }, n, true)
		end
		return body
	end, box("agents", folded, focus))
	return out
end

local task_marks = { in_progress = { "▸", c.yellow } }

--- A name on one row of n cells: cut, and its blanks made non-breaking.
local function one_row_name(s, n)
	s = f.plain(s):gsub("%s+", " ")
	if rex.text.width(s) > math.max(1, n - 3) then
		s = rex.text.truncate(s, math.max(1, n - 4)) .. "…"
	end
	return (s:gsub(" ", "\194\160"))
end

--- Requests the agent left to the user (talk.held), then questions waiting
--- for an answer (plans to approve among them), then the open tasks, each
--- wrapped and shown whole. A held request's rows have row.held = its
--- number; those of request `selected` are reversed.
function M.open(data, cols, folded, focus, held, selected)
	data = data or {}
	local items = {}
	local function add(mark, text)
		if f.plain(text) ~= "" then
			items[#items + 1] = { mark, text }
		end
	end
	for _, h in ipairs(held or {}) do
		items[#items + 1] = { { "?", c.yellow }, h, h.request }
	end
	for _, q in ipairs(data.questions or {}) do
		add({ "?", c.yellow }, q)
	end
	for _, t in ipairs(data.tasks or {}) do
		add(task_marks[t.status] or { "○" }, t.text)
	end
	if #items == 0 then
		return {}
	end
	local out, ids = {}, {}
	f.section(out, cols, gold, "OPEN", { { tostring(#items) } }, function(n)
		local body = {}
		for _, item in ipairs(items) do
			local text, request = item[2], item[3]
			if request then
				text = string.format(
					"%s holds request %d from %s: %s",
					one_row_name(text.name, n),
					request,
					one_row_name(text.from, n),
					text.why or ""
				)
			end
			for _, row in ipairs(f.wrap(text, n, { item[1], { " " } }, { { "  " } })) do
				if request and request == selected then
					row[#row][2] = { reverse = true }
				end
				body[#body + 1] = row
				ids[#body] = request
			end
		end
		return body
	end, box("open", folded, focus))
	-- A blank row and the title come before the body.
	for k, id in pairs(ids) do
		if out[k + 2] then
			out[k + 2].held = id
		end
	end
	return out
end

return M
