-- The AGENTS and OPEN boxes of the Session tab, from a sidecar snapshot's
-- data, as rows of spans. AGENTS always shows, OPEN only with something open.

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

--- A Hub run that the shown agent opened, as an external row: ↗ and its
--- name, else its agent, in the agent's accent; ⇄ when interactive, ⧉ when
--- docked. What its agent reports takes the place of the task.
local function external_row(r, now)
	local live = r.state == "running"
	local failed = r.state == "failed" or r.state == "timeout"
	local colour = { fg = theme.of(r.agent).accent }
	local start = tonumber(r.start)
	if start == 0 then
		start = nil
	end
	local symbols = "↗" .. (r.kind == "interactive" and "⇄" or "") .. (r.docked and "⧉" or "")
	local said, judged = f.report(r)
	local mark = failed and { "✗", c.red }
		or live and (r.blocked and { "?", c.red } or judged or { "●", colour })
		or r.state == "done" and (judged or { "✓", c.mint })
		or { "■", c.dim }
	local task = f.plain(r.task):gsub("%s+", " ")
	local place = r.docked and "docked"
		or not r.open and "float closed"
		or r.minimized and "float minimized"
		or "float open"
	return {
		run = r.id,
		live = live,
		start = start,
		stop = live and now or (tonumber(r["end"]) or start),
		mark = mark,
		lane = live and colour
			or mark[1] == "✗" and c.red
			or mark[1] == "✓" and { fg = c.mint.fg, dim = true }
			or c.dim,
		label = {
			{ symbols .. " " .. f.plain(r.name or r.agent or "agent"), colour },
			said and { " " .. said[1], said[2] } or { " " .. task },
		},
		report = said and said[1],
		task = task,
		detail = f.plain(r.state) .. " · " .. place,
		output = f.plain(r.output):gsub("%s+", " "),
	}
end

--- The subagents and the runs with `external` set, merged by start, and the
--- indexes of those AGENTS shows (latest_rows); nil when none is running or
--- ended within a day.
local function lanes(data, now, agent_c)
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
	local own = #agents
	for _, r in ipairs(data and data.runs or {}) do
		if type(r) == "table" and r.external then
			agents[#agents + 1] = external_row(r, now)
		end
	end
	if #agents > own then
		for i, a in ipairs(agents) do
			a.order = i
		end
		table.sort(agents, function(a, b)
			local x, y = a.start or a.stop or now, b.start or b.stop or now
			if x ~= y then
				return x < y
			end
			return a.order < b.order
		end)
	end
	local fresh = false
	for _, a in ipairs(agents) do
		fresh = fresh or a.live or now - (a.stop or now) <= 86400
	end
	if not fresh then
		return agents, own, nil
	end
	return agents, own, latest_rows(agents)
end

--- The IDs of the runs AGENTS shows, in its order; none while it is folded.
function M.run_ids(data, now, folded)
	local out = {}
	if folded and folded.agents then
		return out
	end
	local agents, _, rows = lanes(data, now, {})
	for _, i in ipairs(rows or {}) do
		if agents[i].run then
			out[#out + 1] = agents[i].run
		end
	end
	return out
end

--- The subagents and the Hub runs the shown agent opened (`external`) as
--- swimlanes on one time axis: the running ones and the latest past ones up
--- to 5, newest first, numbered oldest first. A ● is bold on even seconds.
--- `colour` is the agent kind's subagent colour, Claude's by default. A
--- running run's latest output line goes under it; run `selected` instead
--- gets its state and place, then its output, and its label reversed. A
--- report that needs the room takes that of the time axis, and the selected run
--- then also gets its task and a report that was cut. Every row of a run has
--- row.run = its id. With nothing to show, one row says so.
function M.agents(data, cols, now, colour, folded, focus, selected)
	local agent_c = { fg = colour or theme.of("claude").agent }
	local agents, own, rows = lanes(data, now, agent_c)
	if not rows then
		local none = #(data and data.members or {}) == 0 and "No agents in this tab" or "None in the last day"
		local out = {}
		f.section(out, cols, agent_c, "AGENTS", {}, function()
			return { { { none, c.dim } } }
		end, box("agents", folded, focus))
		return out
	end
	local running = 0
	for _, a in ipairs(agents) do
		running = running + (a.live and 1 or 0)
	end
	local external = #agents - own
	local from, to = math.huge, 0
	for _, i in ipairs(rows) do
		local a = agents[i]
		if a.start then
			from, to = math.min(from, a.start), math.max(to, a.stop)
		end
	end
	local total = external > 0 and (own .. " own · ↗ " .. external .. " external") or (#agents .. " total")
	local out, ids = {}, {}
	f.section(out, cols, agent_c, "AGENTS · " .. running .. " running", { { total } }, function(n)
		local body = {}
		local label_w = math.max(8, math.floor(n * (external > 0 and 0.5 or 0.4)))
		local bar_w = n - label_w - 7 - 2
		for _, i in ipairs(rows) do
			local a = agents[i]
			local picked = a.run ~= nil and a.run == selected
			local mark = a.mark
			if a.live and mark[1] == "●" and math.floor(now) % 2 == 0 then
				mark = { mark[1], { fg = mark[2].fg, bold = true } }
			end
			local label = { mark, { " " .. i .. ": " .. (a.text or "") } }
			for _, s in ipairs(a.label or {}) do
				label[#label + 1] = { s[1], picked and { reverse = true, fg = s[2] and s[2].fg } or s[2] }
			end
			local took = a.start and f.clock(a.stop - a.start) or ""
			local long = a.report and f.width(label) > label_w
			local row = long and label or f.pad(label, label_w)
			if bar_w >= 4 and not long then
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
			body[#body + 1] = f.spread(row, { { took } }, n, true)
			ids[#body] = a.run
			local extra = {}
			if picked then
				extra[1] = a.detail
				if a.report and a.task ~= "" then
					extra[2] = a.task
				end
				local cut = a.report and f.width(label) + 1 + #took > n
				for _, line in ipairs(cut and f.wrap(a.report, n - 3) or {}) do
					extra[#extra + 1] = line[1][1]
				end
			end
			if a.run and a.output ~= "" and (picked or a.live) then
				extra[#extra + 1] = a.output
			end
			for _, line in ipairs(extra) do
				body[#body + 1] = { { "   " .. line, c.dim } }
				ids[#body] = a.run
			end
		end
		return body
	end, box("agents", folded, focus))
	-- A blank row and the title come before the body.
	for k, id in pairs(ids) do
		if out[k + 2] then
			out[k + 2].run = id
		end
	end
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

--- The held question of the shown agent, which the user can answer here, or nil.
function M.ask_of(data)
	local ask = data and data.ask
	if type(ask) == "table" and type(ask.id) == "string" and f.plain(ask.text) ~= "" then
		return ask
	end
end

--- What Autopilot answers to `ask` and when, or nil while its clock doesn't run.
function M.countdown(ask, now)
	local ends = tonumber(ask.ends)
	if not ends then
		return nil
	end
	local left = ends - now
	return "autopilot · " .. f.one_line(ask.answer) .. (left > 0 and " in " .. f.span(left) or " now")
end

--- The held question first, with Autopilot's countdown under it, then requests
--- the agent left to the user (talk.held), then questions waiting for an answer (plans to approve among
--- them), then the open tasks, each wrapped and shown whole. The question's
--- rows have row.ask = its id, a held request's row.held = its number; those
--- of request `selected` or question `selected_ask` are reversed.
function M.open(data, cols, folded, focus, held, selected, selected_ask, now)
	data = data or {}
	local items = {}
	local function add(mark, text)
		if f.plain(text) ~= "" then
			items[#items + 1] = { mark, text }
		end
	end
	local ask = M.ask_of(data)
	if ask then
		local more = (tonumber(ask.count) or 1) - 1
		add({ "?", c.yellow }, ask.text .. (more > 0 and " +" .. more or ""))
		items[1].ask, items[1].countdown = ask.id, M.countdown(ask, now)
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
	local out, from = {}, {}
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
				if request and request == selected or item.ask and item.ask == selected_ask then
					row[#row][2] = { reverse = true }
				end
				body[#body + 1] = row
				from[#body] = item
			end
			for _, row in ipairs(item.countdown and f.wrap(item.countdown, n, { { "  " } }, { { "  " } }) or {}) do
				row[#row][2] = theme.auto[2]
				body[#body + 1] = row
				from[#body] = item
			end
		end
		return body
	end, box("open", folded, focus))
	-- A blank row and the title come before the body.
	for k, item in pairs(from) do
		if out[k + 2] then
			out[k + 2].held, out[k + 2].ask = item[3], item.ask
		end
	end
	return out
end

return M
