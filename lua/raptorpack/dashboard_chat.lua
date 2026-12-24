-- The Dashboard's CHAT of the selected tab and LAST ACTIVITY of the agents
-- shown, from a dashboard snapshot's data. Ported from v3's
-- dashboard_view.lua. A row is a list of spans, at most `cols` cells wide.
local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local D = require("extensions.raptorpack.dashboard_data")
local cards = require("extensions.raptorpack.dashboard_cards")

local M = {}

local c = f.colours
local dim, grey, green = c.dim, c.grey, c.mint
local waits = {
	blocked = { dot = "●", colour = c.red },
	error = { dot = "✕", colour = { fg = 209 } },
}

local function text(s, style)
	return { { s, style } }
end

local function hhmm(at)
	return os.date("%H:%M", tonumber(at) or 0)
end

--- The rows for text inside a box that is `height` rows in all.
local function box_body(cols, height)
	return math.max(1, height - (cols < f.box_min and 1 or 2))
end

--- A grey box, or below format.box_min cells a heading, around `body` rows
--- that `draw(n)` fills for n cells.
local function box(title, right, focus, cols, body, draw)
	local out = {}
	f.section(out, cols, grey, title, right, function(n)
		local rows = draw(n)
		for i = #rows + 1, body do
			rows[i] = {}
		end
		return rows
	end)
	table.remove(out, 1)
	if focus then
		local at = cols < f.box_min and 1 or 2
		out[1][at] = { out[1][at][1], { reverse = true, fg = grey.fg } }
	end
	return out
end

--- A speaker's name: bold, in the colour of the agent it starts with
--- (codex-1, backend/codex-1).
local function speaker(from)
	local name = D.clean(from) or ""
	local kind = name:gsub(" for .*$", ""):match("([^/]*)$"):gsub("[%-%d]+$", "")
	local colours = theme.kinds[kind]
	return { name, { bold = true, fg = colours and colours.accent } }
end

local function state_style(state)
	if state == "held" or state == "away" then
		return c.yellow
	elseif state == "failed" or state == "expired" then
		return c.red
	end
	return dim
end

local function chat_head(l, n)
	local at = hhmm(l.at)
	local left
	if l.reply then
		left = { { "  ↳ " .. at .. " ", dim }, speaker(l.from) }
	else
		left = { { at .. " ", dim }, speaker(l.from), { " → " .. (D.clean(l.to) or "all"), dim } }
	end
	local state = D.clean(l.state)
	return f.spread(left, state and text(state, state_style(state)) or {}, n, true)
end

--- Why the snapshot has no CHAT for the tab. Its agents have the tab's
--- address in the conversation once that knows the tab.
local function no_chat(data, tab_id)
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

local function chat_rows(data, tab_id, n)
	local talk = data.chats and data.chats[tab_id]
	if not talk then
		return { text(no_chat(data, tab_id), dim) }
	end
	local lines = talk.chat or {}
	local out = {}
	if (talk.error or "") ~= "" then
		out = f.wrap(talk.error, n, text("✗ ", c.red), text("  "))
	elseif #lines == 0 then
		return { text("No posts yet.", dim) }
	end
	for i, l in ipairs(lines) do
		if i > 1 and not l.reply then
			out[#out + 1] = {}
		end
		out[#out + 1] = chat_head(l, n)
		for _, row in ipairs(f.wrap(l.text, n, text("    "), text("    "))) do
			out[#out + 1] = row
		end
	end
	return out
end

--- The CHAT box of tab `tab_id`, `height` rows (at least 3): the rows that
--- end st.chat_scroll rows above the newest. st.chat_focus: the keys scroll
--- CHAT. Puts st.chat_scroll in range and sets st.chat_page, the rows of a
--- page.
function M.chat(data, tab_id, st, cols, height)
	local body = box_body(cols, height)
	local lines = chat_rows(data, tab_id, cols < f.box_min and cols or cols - 4)
	st.chat_page = body
	st.chat_scroll = math.max(0, math.min(st.chat_scroll or 0, #lines - body))
	local talk = data.chats and data.chats[tab_id] or {}
	local right = {}
	if st.chat_scroll > 0 then
		right = text("↓ " .. st.chat_scroll .. " more", dim)
	elseif (talk.earlier or 0) > 0 then
		right = text("+" .. talk.earlier .. " earlier", dim)
	end
	return box("CHAT", right, st.chat_focus, cols, body, function()
		local last = #lines - st.chat_scroll
		local shown = {}
		for i = math.max(1, last - body + 1), last do
			shown[#shown + 1] = lines[i]
		end
		return shown
	end)
end

--- A run's mark and what it says on the right; the agent's state wins for
--- its last run.
local function run_end(run, now)
	local state = run.row.state
	local wait = waits[state]
	if run.last and state == "working" then
		local accent = { fg = theme.of(run.row.agent).accent }
		return { "●", accent }, text("running " .. cards.run_length(now - run.at), accent)
	elseif run.last and wait then
		return { wait.dot, wait.colour }, text(D.label(state), wait.colour)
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

--- LAST ACTIVITY of dashboard_data's `rows`, `height` rows (at least 3): the
--- newest runs first.
function M.activity(data, rows, cols, height, now)
	local body = box_body(cols, height)
	local runs = D.activity(rows, now)
	local running = 0
	for _, r in ipairs(rows) do
		if r.state == "working" then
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
	return box("LAST ACTIVITY (1 HOUR)", text(table.concat(right, " · "), dim), false, cols, body, function(n)
		if data.runs_cut then
			return { text("Runs left out: too much data.", dim) }
		elseif #runs == 0 then
			return { text(data.runs_read and "No runs in the last hour." or "Loading runs…", dim) }
		end
		local out, shown = {}, nil
		for i = 1, math.min(#runs, body) do
			local when = hhmm(runs[i].at)
			out[i] = run_row(runs[i], when == shown and "     " or when, now, n)
			shown = when
		end
		return out
	end)
end

return M
