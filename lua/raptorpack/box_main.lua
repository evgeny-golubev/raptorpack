-- The Session box's body (M.main) and the agent box (M.box, ported from v3
-- box_main.lua): model, session title and branch, then effort, mode,
-- requests and time worked, the context and the usage limits.

local M = {}

local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local c = f.colours
local plain = f.plain
local bold, dim = c.bold, c.dim
local efforts, level, percent = f.efforts, f.level, f.percent

--- The member's state in v3's words: "needs you", "working", "idle" or "?".
function M.state(m)
	if m.state == "blocked" or (tonumber(m.asked) or 0) > 0 then
		return "needs you"
	elseif m.state == "working" then
		return "working"
	elseif m.state == "idle" or m.state == "done" then
		return "idle"
	end
	return "?"
end

--- The rows of member `m` for n cells; `data` is the snapshot's data, about
--- the selected member. Each row has row.agent = the member's block.
function M.main(m, data, n)
	local colours = theme.of(m.agent)
	local accent = { fg = colours.accent }
	local shown = M.state(m)
	local style = shown == "needs you" and c.red or shown == "working" and accent or c.dim
	local name = plain(m.name or m.agent or "")
	if name == "" then
		name = "agent"
	end
	local rows = {
		f.spread({ { "● ", accent }, { name, c.bold } }, { { shown, style } }, n, true),
	}
	local model = plain(m.model or data.model or "")
	if model ~= "" then
		rows[#rows + 1] = { { model, c.dim } }
	end
	local title = plain(m.title or data.title or "")
	if title ~= "" then
		rows[#rows + 1] = { { title } }
	end
	local branch = plain(data.branch or "")
	if branch ~= "" then
		rows[#rows + 1] = { { "⎇ ", { fg = colours.clock } }, { branch } }
	end
	for _, row in ipairs(rows) do
		row.agent = m.block
	end
	return rows
end

--- n cells, a fraction of them lit in `colour`, the rest dimmed.
local function gauge(fraction, n, colour, on, off)
	local lit = math.max(0, math.min(n, math.floor(fraction * n + 0.5)))
	local out = { { string.rep(on, lit), colour } }
	if lit < n then
		out[#out + 1] = { string.rep(off, n - lit), dim }
	end
	return out
end

--- The parts that aren't nil or empty, `between` between them.
local function join(between, parts)
	local out = {}
	for i = 1, table.maxn(parts) do
		local p = parts[i]
		if p and #p > 0 then
			if #out > 0 then
				out = f.concat(out, between)
			end
			out = f.concat(out, p)
		end
	end
	return out
end

local function dots(...)
	return join({ { " · ", dim } }, { ... })
end

--- Left and right at the two ends of a row of n cells, or a row each when
--- fewer than two cells are left between them; either may be empty.
local function pair(rows, left, right, n)
	local wl, wr = f.width(left), f.width(right)
	if #left > 0 and #right > 0 and n - wl - wr >= 2 then
		rows[#rows + 1] = f.concat(left, { { string.rep(" ", n - wl - wr) } }, right)
		return
	end
	for _, part in ipairs({ left, right }) do
		if #part > 0 then
			rows[#rows + 1] = part
		end
	end
end

local function places(data, colours)
	local rows = {}
	local title = plain(data.title or "")
	if title ~= "" then
		rows[#rows + 1] = { { title } }
	end
	local branch = plain(data.branch or "")
	if branch ~= "" then
		rows[#rows + 1] = { { "⎇ ", { fg = colours.clock } }, { branch } }
	end
	return rows
end

local function meters(m, data, now, accent, n)
	local rows = {}
	local effort, mode, requests, worked
	local e = efforts[tostring(data.effort or "")]
	if e then
		effort = f.concat(gauge(e / 5, 5, accent, "▮", "▯"), { { " " .. data.effort, bold } })
	end
	if plain(data.mode or "") ~= "" then
		mode = { { plain(data.mode), dim } }
	end
	local req = tonumber(data.requests) or 0
	if req > 0 then
		requests = { { req .. " req", dim } }
	end
	local ms = tonumber(data.worked_ms) or 0
	if ms > 0 then
		worked = { { f.duration(ms), dim } }
	end
	pair(rows, dots(effort, mode), dots(requests, worked), n)

	local context, window = tonumber(data.context), tonumber(data.window)
	local size, compactions
	if context and context > 0 and window and window > 0 then
		size = { { f.tokens(context) .. "/" .. f.tokens(window), dim } }
	end
	-- MEMBERS' percent: the member's, else the turn's.
	local used = tonumber(m.used) or size and context / window * 100 or nil
	local ctx = {}
	if used then
		ctx = f.concat(
			{ { "ctx ", dim } },
			gauge(used / 100, 8, level(used), "▰", "▱"),
			{ { " " .. percent(used), bold } }
		)
	elseif context and context > 0 then
		ctx = { { "ctx ", dim }, { f.tokens(context) } }
	end
	local k = tonumber(data.compactions) or 0
	if k > 0 then
		compactions = { { "⟲ " .. k, dim } }
	end
	pair(rows, ctx, join({ { "  " } }, { size, compactions }), n)

	local limits = {}
	for _, limit in ipairs(type(data.limits) == "table" and data.limits or {}) do
		local p = tonumber(limit.used)
		if p then
			local resets = tonumber(limit.resets_at)
			local reset = {}
			if resets and resets - now > 0 then
				reset = { { " ↻" .. f.time_left(resets - now), dim } }
			elseif resets then
				p = 0
			end
			limits[#limits + 1] = f.concat(
				{ { plain(limit.label or "") .. " ", dim } },
				gauge(p / 100, 5, level(p), "▰", "▱"),
				{ { " " .. percent(p) } },
				reset
			)
		end
	end
	if #limits == 2 then
		pair(rows, limits[1], limits[2], n)
	else
		f.flow(rows, limits, n)
	end
	return rows
end

--- The member the snapshot is about: the selected one, else the first.
local function selected(data)
	local members = type(data.members) == "table" and data.members or {}
	for _, m in ipairs(members) do
		if type(m) == "table" and m.block == data.selected then
			return m
		end
	end
	return type(members[1]) == "table" and members[1] or {}
end

--- The agent box of the snapshot's `data`, as rows, for `cols` cells.
--- `folded` maps box ids to true, `focus` is the focused box's id; this
--- box's id is `main`.
function M.box(data, cols, folded, focus)
	local out = {}
	local m = selected(data)
	local colours = theme.of(m.agent)
	local accent = { fg = colours.accent }
	local name = plain(m.name or m.agent or "")
	if name == "" then
		name = "agent"
	end
	local model = plain(data.model or m.model or "")
	if model == "" then
		model = name
	end
	local shown = M.state(m)
	local status = shown == "needs you" and { { "● needs you", c.red } }
		or shown == "working" and { { "● working", accent } }
		or { { "○ " .. shown, dim } }
	-- view.clock(), read here as view.lua requires this module.
	local now = tonumber(os.getenv("RAPTORPACK_TEST_CLOCK")) or os.time()
	f.section(out, cols, accent, model .. " · main", status, function(n)
		local rows = {}
		local reading = tonumber(data.reading)
		if reading then
			rows[1] = { { "reading " .. percent(reading), dim } }
		end
		for _, row in ipairs(places(data, colours)) do
			rows[#rows + 1] = row
		end
		local more = meters(m, data, now, accent, n)
		if #rows > 0 and #more > 0 then
			rows[#rows + 1] = {}
		end
		for _, row in ipairs(more) do
			rows[#rows + 1] = row
		end
		if #rows == 0 then
			rows[1] = { { "Nothing from " .. name .. " yet.", dim } }
		end
		return rows
	end, f.box_state("main", folded, focus))
	return out
end

return M
