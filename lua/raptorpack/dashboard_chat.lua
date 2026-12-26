-- The Dashboard's LAST ACTIVITY of the agents shown, and why a tab has no
-- CHAT (box_chat.lua draws it), from a dashboard snapshot's data. A row is a
-- list of spans, at most `cols` cells wide.
local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local D = require("extensions.raptorpack.dashboard_data")
local cards = require("extensions.raptorpack.dashboard_cards")

local M = {}

local c = f.colours
local dim, grey, green = c.dim, c.grey, c.mint

local function text(s, style)
	return { { s, style } }
end

--- What CHAT says for tab `tab_id` without lines. The tab's agents have its
--- address in the conversation once that knows the tab.
function M.empty(data, tab_id)
	if data.chats and data.chats[tab_id] then
		return "No posts yet."
	end
	for _, a in ipairs(data.agents or {}) do
		if a.tab_id == tab_id and (a.chat or "") ~= "" then
			if data.runs_cut and not data.chats then
				return "Chat left out: too much data."
			end
			return "This tab's chat can't be read."
		end
	end
	return "No chat: RaptorPack doesn't know this tab yet."
end

--- A run's mark and what it says on the right; the agent's state wins for
--- its last run.
local function run_end(run, now)
	local state = run.row.own_state
	local wait = (state == "blocked" or state == "error") and theme.looks[state]
	if run.last and state == "working" then
		local accent = { fg = theme.of(run.row.agent).accent }
		return { "●", accent }, text("running " .. cards.run_length(now - run.at), accent)
	elseif run.last and wait then
		return { wait.dot, wait.colour }, text(wait.label, wait.colour)
	elseif run.ms then
		return { "✓", green }, text(cards.run_length(run.ms / 1000), dim)
	elseif run.last and state == "done" then
		return { "✓", green }, {}
	end
	return { "○", grey }, text("stopped", dim)
end

local function run_row(run, when, now, n)
	local r = run.row
	local colours = theme.of(r.agent)
	local mark, right = run_end(run, now)
	local name = r.name or r.agent or "agent"
	return f.spread({
		{ when .. " ", dim },
		mark,
		{ " " },
		{ r.session or name, { fg = colours.accent } },
		{ " · ", dim },
		{ r.title or r.task or name, { fg = colours.agent } },
		{ " › " .. run.text, dim },
	}, right, n, true)
end

--- LAST ACTIVITY of dashboard_data's `rows`, foldable as "activity": the
--- newest runs first, in at most `height` rows (at least 4) with the empty one
--- above the box. o.scroll is the runs above the first one shown, which this
--- puts in range; it sets o.more when not all runs show.
function M.activity(data, rows, cols, height, now, folded, focus, o)
	o = o or {}
	local body = math.max(1, height - (cols < f.box_min and 2 or 3))
	local runs = D.activity(rows)
	local from = math.max(0, math.min(o.scroll or 0, #runs - body))
	o.scroll, o.more = from, #runs > body
	local running = 0
	for _, r in ipairs(rows) do
		if r.own_state == "working" then
			running = running + 1
		end
	end
	local right = {}
	if running > 0 then
		right[1] = running .. " running"
	end
	if not data.runs_cut and (data.runs_read or #runs > 0) then
		right[#right + 1] = #runs .. (#runs == 1 and " run" or " runs")
	end
	local title = cols < cards.card_min and "LAST ACTIVITY" or "LAST ACTIVITY (1 HOUR)"
	if o.more and not (folded or {}).activity then
		local shown = string.format("%d–%d of %s", from + 1, from + body, right[#right])
		right[#right] = shown
		-- The title and 7 cells of the box's frame come first.
		if rex.text.width(title .. table.concat(right, " · ")) + 7 > cols then
			right = { shown }
		end
	end
	right = #right > 0 and text(table.concat(right, " · "), dim) or {}
	local out = {}
	f.section(out, cols, grey, title, right, function(n)
		if data.runs_cut then
			return { text("Runs left out: too much data.", dim) }
		elseif #runs == 0 then
			return { text(data.runs_read and "No runs in the last hour." or "Loading runs…", dim) }
		end
		local lines, shown = {}, nil
		for i = from + 1, math.min(#runs, from + body) do
			local when = os.date("%H:%M", tonumber(runs[i].at) or 0)
			lines[#lines + 1] = run_row(runs[i], when == shown and "     " or when, now, n)
			shown = when
		end
		return lines
	end, f.box_state("activity", folded, focus))
	return out
end

return M
