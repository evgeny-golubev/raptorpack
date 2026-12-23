-- The GATE and PLAN boxes of the Session tab, as rows of spans from a
-- sidecar snapshot's data (format.lua).

local M = {}

local f = require("extensions.raptorpack.format")
local width, concat, section, clip, flow = f.width, f.concat, f.section, f.clip, f.flow
local c = f.colours
local bold, dim, grey, blue, aqua, mint, red = c.bold, c.dim, c.grey, c.blue, c.aqua, c.mint, c.red

local box = f.box_state

local verdict_colours = { allowed = mint, classifier = aqua, you = blue, denied = red }

-- The most task rows PLAN shows.
local max_rows = 8

local function sub_style(colour, sub)
	return sub and { fg = colour.fg, dim = true } or colour
end

--- A cell for each latest permission check, the totals and the families.
function M.gate(data, cols, folded, focus)
	local gate = data and data.gate
	if not gate or (gate.total or 0) == 0 then
		return {}
	end
	local out = {}
	section(out, cols, mint, "GATE · permissions", { { gate.total .. " checks", dim } }, function(n)
		local rows, row = {}, {}
		local checks = gate.checks or {}
		for i = math.max(1, #checks - n * 2 + 1), #checks do
			local ch = checks[i]
			local colour = verdict_colours[ch.verdict] or grey
			row[#row + 1] = { ch.verdict == "denied" and "✗" or "⣿", sub_style(colour, ch.sub) }
			if #row == n then
				rows[#rows + 1], row = row, {}
			end
		end
		if #row > 0 then
			rows[#rows + 1] = row
		end
		local v = gate.verdicts or {}
		local you, denied = v.you or 0, v.denied or 0
		flow(rows, {
			{ { "■", mint }, { " " .. (v.allowed or 0) .. " allowed" } },
			{ { "■", aqua }, { " " .. (v.classifier or 0) .. " classifier" } },
			you > 0 and { { "■", blue }, { " " .. you .. " you" } } or nil,
			{ { "✗", denied > 0 and red or dim }, { " " .. denied .. " denied" } },
		}, n)
		local families = gate.families or {}
		local line = {}
		for _, fam in ipairs({ { "f", "file" }, { "s", "shell" }, { "o", "other" } }) do
			if #line > 0 then
				line[#line + 1] = { "  " }
			end
			line[#line + 1] = { fam[1] .. ": " .. fam[2] .. " " .. (families[fam[2]] or 0) }
		end
		rows[#rows + 1] = line
		return rows
	end, box("gate", folded, focus))
	return out
end

--- The tasks the box lists, in plan order, and how many done and waiting ones
--- it leaves out: a long plan keeps its running tasks, then the next waiting.
local function shown(tasks)
	if #tasks <= max_rows then
		return tasks, 0, 0
	end
	local room = max_rows - 1
	for _, t in ipairs(tasks) do
		room = room - (t.state == "running" and 1 or 0)
	end
	local out, done, waiting = {}, 0, 0
	for _, t in ipairs(tasks) do
		if t.state == "running" then
			out[#out + 1] = t
		elseif t.state == "done" then
			done = done + 1
		elseif room > 0 then
			room = room - 1
			out[#out + 1] = t
		else
			waiting = waiting + 1
		end
	end
	return out, done, waiting
end

--- The plan the agent runs or just finished: its progress, review phase and
--- tasks. `accent` is the agent's theme colour as a style.
function M.plan(data, cols, accent, folded, focus)
	local view = data and data.plan
	if not view then
		return {}
	end
	accent = accent or blue
	local status = view.state == "done" and { { "✓ done", mint } }
		or view.state == "running" and { { "● running", accent } }
		or { { "paused", dim } }
	local out = {}
	section(out, cols, accent, "PLAN", status, function(n)
		local rows = { clip({ { f.plain(view.name), bold } }, n) }
		local done_n, total = view.done or 0, view.total or 0
		if total > 0 then
			local count = { { done_n .. "/" .. total, bold } }
			local w = math.max(3, math.min(20, n - width(count) - 1))
			local k = math.max(0, math.min(w, math.floor(done_n / total * w + 0.5)))
			local gauge =
				concat({ { string.rep("▰", k), accent }, { string.rep("▱", w - k), dim }, { " " } }, count)
			flow(rows, { gauge, view.phase and { { f.plain(view.phase), dim } } }, n)
		end
		local list, done, waiting = shown(view.tasks or {})
		for _, t in ipairs(list) do
			local mark = t.state == "running" and { "●", accent }
				or t.state == "done" and { "✓", mint }
				or { "○", grey }
			local text = f.plain(t.id .. " " .. t.title)
			rows[#rows + 1] = clip({ mark, { " " }, { text, t.state == "done" and dim or nil } }, n)
		end
		local rest = {}
		if waiting > 0 then
			rest[#rest + 1] = "+" .. waiting .. " waiting"
		end
		if done > 0 then
			rest[#rest + 1] = "+" .. done .. " done"
		end
		if #rest > 0 then
			rows[#rows + 1] = { { table.concat(rest, " · "), dim } }
		end
		return rows
	end, box("plan", folded, focus))
	return out
end

return M
