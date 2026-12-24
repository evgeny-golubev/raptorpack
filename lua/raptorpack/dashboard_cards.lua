-- The Dashboard's agent cards, from dashboard_data's rows. A row is a list of
-- spans { text, style, id = click id or nil } (format.lua). Ported from v3's
-- dashboard_view.lua.
local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local D = require("extensions.raptorpack.dashboard_data")

local M = {}

M.card_min = 52
M.agent_prefix = "agent:"

local c = f.colours
local dim, bold = c.dim, c.bold

-- How each state looks.
M.looks = {
	blocked = { colour = c.red, dot = "●" },
	error = { colour = { fg = 209 }, dot = "✕" },
	working = { colour = c.blue, dot = "●" },
	done = { colour = c.mint, dot = "✓" },
	idle = { colour = c.grey, dot = "○" },
}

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

local function short_path(path, home)
	if home and home ~= "" and (path == home or path:sub(1, #home + 1) == home .. "/") then
		return "~" .. path:sub(#home + 1)
	end
	return path
end

local function agent_name(r)
	return r.name or r.agent or "agent"
end

local function title(r)
	local name = agent_name(r) .. (r.hub and " ⇄" or "")
	local about = r.title or r.task
	return about and name .. " · " .. about or name
end

local function badge(r, th, now)
	local look = M.looks[r.state]
	local colour = r.state == "working" and { fg = th.accent } or look.colour
	local out = { { look.dot .. " " .. D.label(r.state), colour } }
	local age = (r.updated or 0) > 0 and M.age(now - r.updated) or ""
	if age ~= "" then
		out[2] = { " · " .. age, dim }
	end
	return out
end

local function doing(r)
	if r.state == "blocked" or r.state == "error" then
		return { { r.msg or D.label(r.state), M.looks[r.state].colour } }
	elseif r.msg then
		return { { r.msg } }
	end
	return { { r.state == "working" and "Working" or "Waiting for a prompt", dim } }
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
	local folder = r.folder and { { "⌂ ", { fg = th.clock } }, { short_path(r.folder, home) } } or {}
	local names = { all and r.session or nil }
	names[#names + 1] = r.tab
	return f.spread(folder, #names > 0 and { { table.concat(names, " › "), dim } } or {}, n, true)
end

--- An agent's card, w cells wide. `o` = { all (sessions are shown), selected
--- (a block id), now, home }.
function M.card(r, w, o)
	local th = theme.of(r.agent)
	local accent = { fg = th.accent }
	local rows = {}
	f.section(rows, w, accent, title(r), badge(r, th, o.now), function(n)
		return { doing(r), model(r, th, n), place(r, th, o.all, n, o.home) }
	end)
	-- The section's blank first row.
	table.remove(rows, 1)
	if r.block_id ~= nil and r.block_id == o.selected then
		rows[1][w < f.box_min and 1 or 2][2] = { reverse = true, fg = th.accent }
	end
	for i, row in ipairs(rows) do
		rows[i] = f.pad(row, w)
		for _, s in ipairs(rows[i]) do
			s.id = M.agent_prefix .. tostring(r.block_id)
		end
	end
	return rows
end

--- Columns of cards in cols cells: one a state shown, at least three, no
--- more than fit.
function M.columns(cols, states)
	local fit = math.max(1, math.floor((cols + 1) / (M.card_min + 1)))
	return math.min(fit, math.max(3, states))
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

--- The items by state, in their order: { state, items }.
local function by_state(rows, items)
	local out, last = {}, nil
	for _, i in ipairs(items) do
		if not last or last.state ~= rows[i].state then
			last = { state = rows[i].state, items = {} }
			out[#out + 1] = last
		end
		last.items[#last.items + 1] = i
	end
	return out
end

--- A state's heading and the cards of its agents, w cells wide.
local function column(rows, group, w, o)
	local out = {
		{
			{ D.label(group.state):upper(), { bold = true, fg = M.looks[group.state].colour.fg } },
			{ " · " .. #group.items, dim },
		},
	}
	for _, i in ipairs(group.items) do
		for _, row in ipairs(M.card(rows[i], w, o)) do
			out[#out + 1] = row
		end
	end
	return out
end

--- The cards of rows[i] for i in `items` (in Go's order), under a heading
--- each state, the states side by side as far as they fit. `o` as for M.card.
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
	local groups = by_state(rows, items)
	local fit = M.columns(cols, #groups)
	local per = math.min(#groups, fit)
	local w = math.floor((cols - (fit - 1)) / fit)
	local out = {}
	for start = 1, #groups, per do
		if #out > 0 then
			out[#out + 1] = {}
		end
		local columns, widths = {}, {}
		for g = start, math.min(#groups, start + per - 1) do
			columns[#columns + 1], widths[#widths + 1] = column(rows, groups[g], w, o), w
		end
		for _, row in ipairs(M.side_by_side(columns, widths)) do
			out[#out + 1] = row
		end
	end
	return out
end

return M
