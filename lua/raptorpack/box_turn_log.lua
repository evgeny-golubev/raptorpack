-- The receipt and LOG boxes of the Session tab, ported from v3's
-- box_turn_log.lua to read a sidecar snapshot's data.

local M = {}

local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local c = f.colours
local dim, grey, red = c.dim, c.grey, c.red
local green = { fg = "green" }

local box = f.box_state

local log_mint = { fg = "#86bd86" }
local log_sand = { fg = "#d4b26a" }
local log_rose = { fg = "#d96b6b" }
local log_cyan = { fg = "#7aa8b8" }
local log_teal = { fg = "#6ba8a0" }
local log_blue = { fg = "#7a9ec2" }
local log_mcp = { fg = "#a498c4" }
local log_adv = { fg = "#a98ed4" }

local spinner = { "⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏" }

local function spin(now)
	return spinner[math.floor(now * 12) % #spinner + 1]
end

-- Claude's theme, when the caller passes no colours.
local claude = theme.of("claude")
local default_colours = { accent = { fg = claude.accent }, agent = { fg = claude.agent } }

local function with(style, extra)
	local out = {}
	for k, v in pairs(style or {}) do
		out[k] = v
	end
	for k, v in pairs(extra) do
		out[k] = v
	end
	return out
end

local function count(k, one)
	k = tonumber(k) or 0
	return k .. " " .. one .. (k == 1 and "" or "s")
end

--- The running turn (`turn.at` without `ms`), or the last one: how long,
--- the agents it started, edits and errors; then the test and failed
--- command counts. `accent` is the agent's theme colour as a style.
function M.receipt(data, cols, now, accent, folded, focus)
	data = data or {}
	local turn = type(data.turn) == "table" and data.turn or {}
	local passed, failed = tonumber(data.tests_passed) or 0, tonumber(data.tests_failed) or 0
	local tests = passed + failed
	local failures = tonumber(data.failed_total) or 0
	local at, ms = tonumber(turn.at), tonumber(turn.ms)
	if not at and tests == 0 and failures == 0 then
		return {}
	end
	accent = accent or default_colours.accent
	local title
	if at and not ms then
		title = spin(now) .. " turn " .. f.span(now - at)
	elseif at then
		title = (turn.stopped and "○" or "✓") .. " last turn " .. f.span(ms / 1000)
	else
		title = "turns"
	end
	local out = {}
	f.section(out, cols, accent, title, {}, function(n)
		local rows = {}
		if at then
			local errors = tonumber(turn.errors) or 0
			f.flow(rows, {
				{ { count(turn.agents, "agent") } },
				{ { count(turn.edits, "edit") } },
				{ { count(errors, "error"), errors > 0 and red or nil } },
			}, n)
		end
		local line = { { "tests " .. tests } }
		if tests > 0 then
			line = f.concat(
				line,
				{ { " " }, { "✓" .. passed, green }, { " " }, { "✗" .. failed, failed > 0 and red or dim } }
			)
		end
		f.flow(rows, { line, { { "failed commands " .. failures } } }, n)
		return rows
	end, box("receipt", folded, focus))
	return out
end

--- A path as dim parent/ and a coloured base name, the parent only when
--- both fit in budget cells.
local function log_path(path, colour, budget)
	local parts = {}
	for part in path:gmatch("[^/]+") do
		parts[#parts + 1] = part
	end
	local base = parts[#parts] or path
	local parent = #parts >= 2 and parts[#parts - 1] or nil
	if parent and rex.text.width(parent) + 1 + rex.text.width(base) <= budget then
		return { { parent .. "/", dim }, { base, colour } }
	end
	return { { base, colour } }
end

local function log_mcp_text(text)
	local srv, tool = text:match("^([^·]+)·(.+)$")
	if srv then
		return { { srv .. "·", dim }, { tool } }
	end
	return { { text } }
end

local function log_url(text)
	local host, rest = text:match("^([^/]+)(/.*)$")
	if host then
		return { { host }, { rest, dim } }
	end
	return { { text } }
end

--- A log entry's one-cell icon, its body and its badge colour.
local function log_entry(e, th, budget)
	local text = f.plain(e.text)
	local who, kind = e.who, e.kind
	local function icon(s, style)
		return { { s, style } }
	end
	if who == "gate" or kind == "gate" then
		return icon("✗", log_rose), { { (text:gsub("^✗%s*", "")), log_rose } }, log_rose
	elseif who == "advisor" or kind == "advisor" then
		return icon("♦", log_adv), { { text } }, log_adv
	elseif who == "agent" or kind == "agent" then
		local phase, rest = text:match("^(%a+)%s*·%s*(.+)$")
		local body = phase and { { phase .. " · ", dim }, { rest } } or { { text } }
		return icon("✦", th.agent), body, th.agent
	elseif kind == "test_ok" then
		return icon("✓", log_mint), { { text } }, log_mint
	elseif kind == "cmd" then
		return icon("$", log_cyan), { { text } }, log_cyan
	elseif kind == "web" then
		return icon("↗", log_blue), log_url(text), log_blue
	elseif kind == "search" then
		return icon("◎", log_blue), { { text } }, log_blue
	elseif kind == "mcp" then
		return icon("⬡", log_mcp), log_mcp_text(text), log_mcp
	elseif kind == "workflow" then
		return icon("▷", log_teal), { { text } }, log_teal
	elseif kind == "error" then
		return icon("✗", log_rose), { { (text:gsub("^✗%s*", "")), with(log_rose, { bold = true }) } }, log_rose
	elseif kind == "lifecycle" then
		return icon("⟲", grey), { { text, dim } }, grey
	elseif kind == "explore" then
		local rpath = text:match("^read%s+(.+)$")
		if rpath then
			return icon("◦", dim), { { "read " .. (rpath:match("[^/]+/[^/]+$") or rpath), dim } }, grey
		end
		return icon("◦", dim), { { text, dim } }, grey
	end
	local prompt = text:match("^›%s*(.+)$")
	if prompt then
		return icon("›", with(th.accent, { bold = true })), { { prompt, c.bold } }, th.accent
	end
	local err = text:match("^✗%s*(.+)$")
	if err then
		return icon("✗", log_rose), { { err, with(log_rose, { bold = true }) } }, log_rose
	end
	local verb, rest = text:match("^([%a]+)%s*→%s*(.+)$")
	if verb then
		local v = verb:lower()
		if v == "write" or v == "create" then
			return icon("+", log_mint), log_path(rest, log_mint, budget), log_mint
		elseif v == "delete" or v == "remove" then
			return icon("-", log_rose), log_path(rest, log_rose, budget), log_rose
		elseif v == "edit" or v == "replace" or v == "update" or v == "multiedit" then
			return icon("✎", log_sand), log_path(rest, log_sand, budget), log_sand
		elseif v == "workflow" then
			return icon("▷", log_teal), { { rest } }, log_teal
		elseif v == "agent" then
			return icon("✦", th.agent), { { rest } }, th.agent
		end
		return icon("•", th.accent), log_path(rest, th.accent, budget), th.accent
	end
	if text == "Compacted context" or text == "interrupted" then
		return icon("⟲", grey), { { text, dim } }, grey
	end
	return icon("•", th.accent), { { text } }, th.accent
end

--- "read 4 files" for a burst of reads, else "explored 5".
local function explore_summary(items)
	for _, it in ipairs(items) do
		if not tostring(it.text or ""):match("^read%s+") then
			return "explored " .. #items
		end
	end
	return "read " .. #items .. " files"
end

--- Consecutive explore entries in one group, identical repeats counted
--- (prompts never merge).
local function groups(log)
	local out = {}
	for _, e in ipairs(log) do
		local prev = out[#out]
		local at = tonumber(e.at)
		local is_prompt = tostring(e.text or ""):match("^›") ~= nil
		if e.kind == "explore" then
			if prev and prev.kind == "explore" then
				prev.items[#prev.items + 1] = e
				prev.at = at or prev.at
			else
				out[#out + 1] = { at = at, who = e.who, kind = "explore", items = { e } }
			end
		elseif
			not is_prompt
			and prev
			and prev.kind ~= "explore"
			and prev.who == e.who
			and prev.text == e.text
			and prev.kind == e.kind
		then
			prev.count = prev.count + 1
			prev.at = at or prev.at
		else
			out[#out + 1] = { at = at, who = e.who, text = e.text, kind = e.kind, count = 1 }
		end
	end
	return out
end

-- Lines LOG keeps when the boxes above it fill the screen.
M.LOG_MIN = 3

--- The session log, newest at the bottom: HH:MM once per minute, explore
--- bursts collapsed, identical repeats as ×N. `colours` has the agent
--- theme's accent and subagent colours as styles. With `height`, only the
--- newest lines that fit in so many rows, with the empty one above the box.
function M.log(data, cols, colours, folded, focus, height)
	local log = data and type(data.log) == "table" and data.log or {}
	if #log == 0 then
		return {}
	end
	local th = colours or default_colours
	local grouped = groups(log)
	if height then
		local lines = math.max(M.LOG_MIN, height - (cols < f.box_min and 2 or 3))
		grouped = { unpack(grouped, math.max(1, #grouped - lines + 1)) }
	end
	local out = {}
	f.section(out, cols, grey, "LOG", { { tostring(#log), dim } }, function(n)
		local rows, last_hm = {}, nil
		for _, e in ipairs(grouped) do
			local hm = e.at and os.date("%H:%M", e.at) or "--:--"
			local when = { hm ~= last_hm and hm or "     ", dim }
			last_hm = hm
			if e.kind == "explore" and #e.items == 1 then
				local icon, body = log_entry(e.items[1], th, math.max(8, n - 8))
				rows[#rows + 1] = f.concat({ when, { " " } }, icon, { { " " } }, body)
			elseif e.kind == "explore" then
				rows[#rows + 1] = { when, { " " }, { "▸ " .. explore_summary(e.items), dim } }
			else
				local suffix = e.count > 1 and (" ×" .. e.count) or ""
				local budget = math.max(8, n - 8 - rex.text.width(suffix))
				local icon, body, badge = log_entry(e, th, budget)
				if suffix ~= "" then
					body = f.concat(f.fit(body, budget), { { suffix, with(badge, { dim = true }) } })
				end
				rows[#rows + 1] = f.concat({ when, { " " } }, icon, { { " " } }, body)
			end
		end
		return rows
	end, box("log", folded, focus))
	return out
end

return M
