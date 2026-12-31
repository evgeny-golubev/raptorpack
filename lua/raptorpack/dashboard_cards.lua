-- The Dashboard's agent cards, from dashboard_data's rows. A row is a list of
-- spans { text, style, id = click id or nil } (format.lua). Ported from v3's
-- dashboard_view.lua.
local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local agents_open = require("extensions.raptorpack.box_agents_open")

local M = {}

M.card_min = 52
M.agent_prefix = "agent:"

local c = f.colours
local dim, bold = c.dim, c.bold

--- How long ago a report came: now, 12m, 3h, 2d; "" for the future.
function M.age(seconds)
	if seconds < 0 then
		return ""
	elseif seconds < 60 then
		return "now"
	elseif seconds < 3600 then
		return math.floor(seconds / 60) .. "m"
	elseif seconds < 86400 then
		return math.floor(seconds / 3600) .. "h"
	end
	return math.floor(seconds / 86400) .. "d"
end

--- How long a run took: 55s, 12m, 1h05m.
function M.run_length(seconds)
	local s = math.max(0, math.floor(seconds))
	if s < 60 then
		return s .. "s"
	elseif s < 3600 then
		return math.floor(s / 60) .. "m"
	end
	return string.format("%dh%02dm", math.floor(s / 3600), math.floor(s % 3600 / 60))
end

local function gauge(fraction, n, colour, on, off)
	local lit = math.min(math.max(math.floor(fraction * n + 0.5), 0), n)
	return { { string.rep(on, lit), colour }, { string.rep(off, n - lit), dim } }
end

function M.agent_name(r)
	return r.name or r.agent or "agent"
end

local function title(r)
	local name = M.agent_name(r) .. (r.hub and " ⇄" or "")
	local about = r.title or r.task
	return about and name .. " · " .. about or name
end

--- The right end of a card's title, w cells wide with `left` before it. The
--- mark of a result takes that of done or idle.
local function badge(r, now, w, left)
	local out = { theme.badge(r.state, r.agent, r.asks) }
	local _, mark = f.report(r)
	if mark and not r.asks and (r.state == "done" or r.state == "idle") then
		local look = theme.looks[r.state]
		out = { mark, { " " .. look.label, look.colour } }
	end
	if (r.asked or 0) > 0 then
		out[#out + 1] = { " ?" .. r.asked, c.yellow }
	end
	local age = (r.updated or 0) > 0 and M.age(now - r.updated) or ""
	local aged = age ~= "" and f.concat(out, { { " · " .. age, dim } }) or out
	if not r.autopilot then
		return aged
	end
	-- AUTO takes the age's place before it cuts the agent's name, and in a
	-- narrow heading the state's.
	local auto = { theme.auto, { " " } }
	if w < f.box_min then
		local room = w - 1 - rex.text.width(left)
		return f.width(auto) + f.width(aged) <= room and f.concat(auto, aged) or { theme.auto }
	end
	local room = w - 8 - rex.text.width("▸ " .. M.agent_name(r))
	return f.concat(auto, f.width(auto) + f.width(aged) <= room and aged or out)
end

--- The held question of an agent, with how many more come with it.
local function question(ask, n)
	local more = (tonumber(ask.count) or 1) - 1
	local rest = more > 0 and " +" .. more or ""
	return f.concat({ { "? ", c.yellow } }, f.fit({ { ask.text } }, n - 2 - #rest), { { rest } })
end

--- What Autopilot answers and when, on at most two rows, or none without a
--- clock. A longer answer is cut, not the time.
local function countdown(r, n, now)
	local text = r.ask and agents_open.countdown(r.ask, now)
	if not text then
		return {}
	end
	local indent = { { "  " } }
	local rows = f.wrap(text, n, indent, indent)
	if #rows > 2 then
		local time = text:match("in %S+$") or "now"
		local answer = f.wrap(text:sub(1, -#time - 2), n, indent, indent)
		local last = f.concat(answer[2] or {}, answer[3] and { { " …" } } or {})
		rows = { answer[1], f.spread(last, { { time } }, n, true) }
	end
	for _, row in ipairs(rows) do
		for _, s in ipairs(row) do
			s[2] = theme.auto[2]
		end
	end
	return rows
end

local function doing(r, n)
	if r.ask then
		return question(r.ask, n)
	elseif r.own_state == "blocked" or r.own_state == "error" then
		local look = theme.looks[r.own_state]
		return { { r.msg or look.label, look.colour } }
	elseif r.msg then
		return { { r.msg } }
	end
	local text = r.own_state == "working" and "Working" or r.state == "blocked" and "Has an open request"
	return { { text or "Waiting for a prompt", dim } }
end

--- What the agent reports, on at most two rows, or none.
local function report(r, n)
	local said = f.report(r)
	local rows = f.wrap(said and said[1], n)
	if #rows > 2 then
		rows = { rows[1], f.fit(f.concat(rows[2], { { " …" } }), n) }
	end
	return rows
end

local function model(r, th, n)
	local left = { { r.model or r.agent or "agent", { fg = th.agent } } }
	local level = f.efforts[r.effort]
	if level then
		left = f.concat(
			left,
			{ { "  " } },
			gauge(level / 5, 5, { fg = th.accent }, "▮", "▯"),
			{ { " " .. r.effort, bold } }
		)
	end
	local used = { { "-", dim } }
	if r.used then
		used = f.concat(gauge(r.used / 100, 8, f.level(r.used), "▰", "▱"), { { " " .. f.percent(r.used), bold } })
	end
	return f.spread(left, f.concat({ { "ctx ", dim } }, used), n, true)
end

local function place(r, th, all, n, home)
	local folder = r.folder and { { "⌂ ", { fg = th.clock } }, { f.short_path(r.folder, home) } } or {}
	local names = { all and r.session or nil }
	names[#names + 1] = r.tab
	return f.spread(folder, #names > 0 and { { table.concat(names, " › "), dim } } or {}, n, true)
end

--- An agent's card, w cells wide. `o` = { all (sessions are shown), selected
--- (a block id), now, home }.
function M.card(r, w, o)
	local th = theme.of(r.agent)
	local accent = { fg = th.accent }
	local mark = r.block_id ~= nil and r.block_id == o.selected and "▸ " or ""
	local heading = mark .. title(r)
	local rows = f.top_section(w, accent, heading, badge(r, o.now, w, heading), function(n)
		local body = { doing(r, n), model(r, th, n), place(r, th, o.all, n, o.home) }
		-- In place of other rows, so that all cards are as tall. What the user
		-- has to know stays above a report.
		local over, from = countdown(r, n, o.now), 2
		if #over == 0 then
			local stopped = r.own_state == "blocked" or r.own_state == "error"
			over, from = report(r, n), (r.ask or stopped and r.msg) and 2 or 1
		end
		for i, row in ipairs(over) do
			body[from + i - 1] = row
		end
		return body
	end)
	for i, row in ipairs(rows) do
		rows[i] = f.with_id(f.pad(row, w), M.agent_prefix .. tostring(r.block_id))
	end
	return rows
end

--- The widths of the columns of `n` cards, one space apart, that fill cols
--- cells; a card has M.card_min at least, or all of a narrower page.
function M.widths(cols, n)
	local count = math.max(1, math.min(n, math.floor((cols + 1) / (M.card_min + 1))))
	local cells = cols - count + 1
	local out = {}
	for i = 1, count do
		out[i] = math.floor(cells / count) + (i <= cells % count and 1 or 0)
	end
	return out
end

--- Columns of rows one space apart, each as wide as `widths` says.
function M.side_by_side(columns, widths)
	local height = 0
	for _, col in ipairs(columns) do
		height = math.max(height, #col)
	end
	local out = {}
	for j = 1, height do
		local row = {}
		for k, col in ipairs(columns) do
			local cell = col[j] or {}
			if k < #columns then
				row = f.concat(row, f.pad(cell, widths[k]), { { " " } })
			else
				row = f.concat(row, f.clip(cell, widths[k]))
			end
		end
		out[j] = row
	end
	return out
end

--- The cards of rows[i] for i in `items` (the most urgent first), side by side as far as they fit. `o` as for M.card.
function M.cards(rows, items, cols, o)
	if #items == 0 then
		local s = o.all and "No coding agents are running in Rex."
			or "No coding agents are running in this session. Press a for all sessions."
		local out = f.wrap(s, cols)
		for _, row in ipairs(out) do
			row[1][2] = dim
		end
		return out
	end
	local widths = M.widths(cols, #items)
	local out = {}
	for start = 1, #items, #widths do
		local columns = {}
		for i = start, math.min(#items, start + #widths - 1) do
			columns[#columns + 1] = M.card(rows[items[i]], widths[#columns + 1], o)
		end
		for _, row in ipairs(M.side_by_side(columns, widths)) do
			out[#out + 1] = row
		end
	end
	return out
end

return M
