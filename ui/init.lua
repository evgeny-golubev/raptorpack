-- Drawing helpers shared by the sidecar and the other panes: text width and
-- clipping, colours, agent themes, gradients, boxes, gauges and the tab bar.
-- They only build strings and make no Rex calls.

local M = {}

local home = os.getenv("HOME") or ""
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)") or "./"
local agents = dofile(dir .. "../agents/init.lua")

local reset, bold, dim = "\27[0m", "\27[1m", "\27[2m"
local red, green, yellow, cyan = "\27[31m", "\27[32m", "\27[33m", "\27[36m"

--- Display width, counting each UTF-8 character as one column.
function M.width(s)
	local _, n = s:gsub("\27%[[%d;?]*%a", ""):gsub("[^\128-\191]", "")
	return n
end

--- Cuts a line, which may hold colour codes, to n columns. Lines can quote
--- terminal output, so anything else that could move the cursor or erase the
--- screen is dropped.
function M.clip(s, n)
	local out, w, i = {}, 0, 1
	while i <= #s do
		local esc = s:match("^\27%[[%d;?]*%a", i)
		if esc then
			if esc:sub(-1) == "m" then
				out[#out + 1] = esc
			end
			i = i + #esc
		elseif s:find("^[%z\1-\31\127]", i) then
			i = i + 1
		else
			if w >= n then
				out[#out + 1] = reset
				break
			end
			local c = s:match("^[\192-\255][\128-\191]*", i) or s:sub(i, i)
			out[#out + 1] = c
			w = w + 1
			i = i + #c
		end
	end
	return table.concat(out)
end

local function short_path(path, root)
	if root and path:sub(1, #root + 1) == root .. "/" then
		return path:sub(#root + 2)
	elseif home ~= "" and path:sub(1, #home) == home then
		return "~" .. path:sub(#home + 1)
	end
	return path
end

local fold_marks = { [true] = "▸ ", [false] = "▾ " }

local function rgb(r, g, b)
	return string.format("\27[38;2;%d;%d;%dm", r, g, b)
end

local gradient_luts = setmetatable({}, { __mode = "k" })

--- Builds (once per gradient table) a 256-entry lookup table of truecolor ANSI
--- foreground codes so 60 Hz gradient sweeps do zero per-cell lerp or formatting.
local function gradient_lut(stops)
	local lut = gradient_luts[stops]
	if lut then
		return lut
	end
	lut = {}
	local span = #stops - 1
	if span <= 0 then
		local solid = rgb(stops[1][1], stops[1][2], stops[1][3])
		for idx = 0, 255 do
			lut[idx] = solid
		end
	else
		for idx = 0, 255 do
			local pos = (idx / 255) * span
			local i = math.min(span, math.floor(pos) + 1)
			local f = pos - (i - 1)
			local a, b = stops[i], stops[i + 1]
			lut[idx] = rgb(
				math.floor(a[1] + (b[1] - a[1]) * f + 0.5),
				math.floor(a[2] + (b[2] - a[2]) * f + 0.5),
				math.floor(a[3] + (b[3] - a[3]) * f + 0.5)
			)
		end
	end
	gradient_luts[stops] = lut
	return lut
end

--- Interpolates a truecolor ANSI foreground code along `stops` at t in [0, 1].
local function gradient_at(stops, t)
	if t <= 0 then
		return gradient_lut(stops)[0]
	elseif t >= 1 then
		return gradient_lut(stops)[255]
	end
	return gradient_lut(stops)[math.floor(t * 255 + 0.5)]
end

--- Colours each UTF-8 glyph of plain `text` along `stops` across columns [from_col .. total_cols].
--- When `phase` is given, smoothly shifts the gradient in a seamless ping-pong wave.
local function paint_gradient(text, stops, from_col, total_cols, prefix, phase)
	local lut = gradient_lut(stops)
	local out, n, col, denom = {}, 0, from_col, math.max(1, total_cols - 1)
	local prev_c
	prefix = prefix or ""
	if prefix ~= "" then
		n = 1
		out[1] = prefix
	end
	for ch in text:gmatch("[%z\1-\127\194-\244][\128-\191]*") do
		local t = (col - 1) / denom
		if phase then
			t = 1 - math.abs((t - phase) % 2 - 1)
		end
		local idx = t <= 0 and 0 or (t >= 1 and 255 or math.floor(t * 255 + 0.5))
		local c = lut[idx]
		if c ~= prev_c then
			n = n + 1
			out[n] = c
			prev_c = c
		end
		n = n + 1
		out[n] = ch
		col = col + 1
	end
	n = n + 1
	out[n] = reset
	return table.concat(out)
end

--- Fast-path gradient fill for `count` copies of a single glyph (e.g. `"─"`),
--- avoiding `string.rep` + UTF-8 regex scanning on every 60 Hz animation frame.
local function paint_rule(glyph, count, stops, from_col, total_cols, phase)
	if count <= 0 then
		return ""
	end
	local lut = gradient_lut(stops)
	local out, n, denom = {}, 0, math.max(1, total_cols - 1)
	local prev_c
	for i = 0, count - 1 do
		local t = (from_col + i - 1) / denom
		if phase then
			t = 1 - math.abs((t - phase) % 2 - 1)
		end
		local idx = t <= 0 and 0 or (t >= 1 and 255 or math.floor(t * 255 + 0.5))
		local c = lut[idx]
		if c ~= prev_c then
			n = n + 1
			out[n] = c
			prev_c = c
		end
		n = n + 1
		out[n] = glyph
	end
	n = n + 1
	out[n] = reset
	return table.concat(out)
end

local orange, lavender, mint, purple = "\27[38;5;209m", "\27[38;5;147m", "\27[38;5;114m", "\27[38;5;141m"
local gold, teal, blue, grey = "\27[38;5;221m", "\27[38;5;80m", "\27[38;5;75m", "\27[38;5;245m"
local aqua = "\27[38;5;87m"
local function hex_ansi(hex)
	local c = agents.util.rgb(hex)
	return rgb(c[1], c[2], c[3])
end

--- Compiles an agent's hex theme ({ accent, agent, clock, gradient }) into
--- ANSI codes and RGB gradient stops for the sidecar.
function M.compile_theme(spec)
	local grad
	if type(spec.gradient) == "table" and #spec.gradient > 0 then
		grad = {}
		for i, hex in ipairs(spec.gradient) do
			grad[i] = agents.util.rgb(hex)
		end
	end
	return {
		accent = hex_ansi(spec.accent),
		agent = hex_ansi(spec.agent or spec.accent),
		clock = hex_ansi(spec.clock or spec.accent),
		gradient = grad,
	}
end

M.themes = {}
for _, adapter in ipairs(agents.list) do
	M.themes[adapter.id] = M.compile_theme(agents.theme(adapter))
end

M.colours = {
	orange = orange, lavender = lavender, mint = mint, purple = purple, gold = gold, teal = teal, blue = blue, grey = grey, aqua = aqua,
	reset = reset, bold = bold, dim = dim, red = red, green = green, yellow = yellow, cyan = cyan,
}

--- Below this width, sections are plain headings instead of boxes.
M.box_min = 36

--- A line clipped or padded to n columns.
local function pad(s, n)
	local c = M.clip(s, n)
	return c .. reset .. string.rep(" ", math.max(0, n - M.width(c)))
end

--- A box's top line, or its only line when folded: the title on the left and
--- `right` at the end, joined by the border.
local function box_top(colour, title, right, cols, folded, gradient, phase)
	local tail = right ~= "" and (" " .. right .. " ") or ""
	local room = cols - 5 - M.width(tail)
	if room < 4 then
		tail, room = "", cols - 5
	end
	title = M.clip(title, room) .. reset
	local title_w = M.width(title)
	local fill = cols - 4 - title_w - M.width(tail)
	local left, close = folded and "╶ " or "╭ ", folded and "╴" or "╮"
	if gradient then
		local left_s = paint_gradient(left, gradient, 1, cols, "", phase)
		local fill_s = paint_rule("─", fill, gradient, 4 + title_w, cols, phase)
		local close_s = paint_rule(close, 1, gradient, cols, cols, phase)
		return left_s .. title .. " " .. fill_s .. tail .. close_s
	end
	return colour .. left .. reset .. title .. " " .. colour .. string.rep("─", fill) .. reset .. tail .. colour .. close .. reset
end

--- Adds a box: a blank row first, the top line, what `body(inner_cols)` adds,
--- framed, and the bottom line. Clicks stored by line in `actions` keep working,
--- and their column ranges move with the frame. Narrower than M.box_min, the
--- box is a heading with its lines under it. Returns the top line's number.
function M.box(out, actions, cols, colour, title, right, body, folded, gradient)
	right = right or ""
	if #out > 0 then
		out[#out + 1] = ""
	end
	if cols < M.box_min then
		out[#out + 1] = title .. reset .. (right ~= "" and (" " .. dim .. right .. reset) or "")
		local head = #out
		if not folded then
			body(cols)
		end
		return head
	end
	out[#out + 1] = box_top(colour, title, right, cols, folded, gradient)
	local head = #out
	if folded then
		return head
	end
	local first = #out + 1
	body(cols - 4)
	local left_c = gradient and gradient_at(gradient, 0) or colour
	local right_c = gradient and gradient_at(gradient, 1) or colour
	for i = first, #out do
		out[i] = left_c .. "│ " .. reset .. pad(out[i], cols - 4) .. right_c .. " │" .. reset
		local a = actions and actions[i]
		for _, r in ipairs(a and a.ranges or {}) do
			r.from, r.to = r.from + 2, r.to + 2
		end
	end
	if gradient then
		out[#out + 1] = left_c .. "╰" .. paint_rule("─", cols - 2, gradient, 2, cols) .. right_c .. "╯" .. reset
	else
		out[#out + 1] = colour .. "╰" .. string.rep("─", cols - 2) .. "╯" .. reset
	end
	return head, #out
end

--- A box that folds: a click on its top line, or Enter on it after n and p,
--- folds it. opts: colour, gradient, title (the name by default), icon, right
--- (shown dim), or status (shown as it is).
local function section(out, cols, name, opts, body)
	local folded = out.folded[name] == true
	local colour = opts.colour or grey
	local gradient = opts.gradient
	local title = (opts.icon and (opts.icon .. " ") or "") .. (opts.title or name)
	if folded or cols < M.box_min then
		title = fold_marks[folded] .. title
	end
	if gradient and out.focus ~= name and not title:find("\27", 1, true) then
		title = paint_gradient(title, gradient, 3, cols, bold)
	else
		title = (out.focus == name and "\27[7m" or bold) .. colour .. title .. reset
	end
	local right = opts.status or ((opts.right or "") ~= "" and (dim .. opts.right .. reset)) or ""
	local head, bottom = M.box(out, out.actions, cols, colour, title, right, body, folded, gradient)
	out.actions[head] = { kind = "fold", name = name }
	out.sections[#out.sections + 1] = { name = name, line = head }
	return head, bottom or head
end

--- A gauge of n cells, `fraction` of them on.
local function cells(fraction, n, colour, on, off, gradient)
	local k = math.max(0, math.min(n, math.floor(fraction * n + 0.5)))
	local lit
	if gradient and k > 0 then
		lit = paint_gradient(string.rep(on or "▰", k), gradient, 1, n)
	else
		lit = colour .. string.rep(on or "▰", k) .. reset
	end
	return lit .. dim .. string.rep(off or "▱", n - k) .. reset
end

local function level_colour(percent)
	return percent >= 90 and red or percent >= 70 and yellow or mint
end

--- "Opus 5.5" from "claude-opus-5-5", "Gemini 4 Neon" from "gemini-4-neon-high".
local EFFORT_SUFFIX = { low = true, medium = true, high = true, xhigh = true, max = true }

function M.model_name(id)
	local s = tostring(id or "")
	local name, major, minor = s:match("^claude%-(%a+)%-(%d+)%-(%d+)")
	if name then
		return name:sub(1, 1):upper() .. name:sub(2) .. " " .. major .. "." .. minor
	end
	if s:match("^gemini%-") then
		local parts = {}
		for part in s:gmatch("[^%-]+") do
			parts[#parts + 1] = part
		end
		if #parts > 2 and EFFORT_SUFFIX[parts[#parts]:lower()] then
			parts[#parts] = nil
		end
		for i, part in ipairs(parts) do
			if part:match("^%a") then
				parts[i] = part:sub(1, 1):upper() .. part:sub(2)
			end
		end
		return table.concat(parts, " ")
	end
	return id
end

local efforts = { low = 1, medium = 2, high = 3, xhigh = 4, max = 5 }

--- The tab bar, with where the shown lines are when they don't all fit, and the
--- columns each tab takes. With `gear`, a ⚙ at the right end opens the tab
--- settings; `gear.on` shows them open.
function M.tab_bar(tabs, active, cols, position, badges, gear)
	local parts, ranges, column = {}, {}, 1
	for _, name in ipairs(tabs) do
		local badge = badges and badges[name]
		local label = " " .. name .. " " .. (badge and (badge .. " ") or "")
		parts[#parts + 1] = (name == active and ("\27[7m" .. label .. reset) or (dim .. label .. reset))
		ranges[#ranges + 1] = { from = column, to = column + M.width(label) - 1, action = { kind = "tab", tab = name } }
		column = column + M.width(label) + 1
	end
	local bar = table.concat(parts, " ")
	local room = gear and cols - 3 or cols
	local hint = position or ""
	if hint ~= "" and M.width(bar) + M.width(hint) + 2 <= room then
		bar = bar .. string.rep(" ", room - M.width(bar) - M.width(hint)) .. dim .. hint .. reset
	end
	bar = M.clip(bar, room)
	if gear then
		local w = M.width(bar)
		bar = bar .. string.rep(" ", room - w) .. " " .. (gear.on and ("\27[7m⚙" .. reset) or (dim .. "⚙" .. reset)) .. " "
		for i = #ranges, 1, -1 do
			if ranges[i].from > room then
				table.remove(ranges, i)
			else
				ranges[i].to = math.min(ranges[i].to, room)
			end
		end
		ranges[#ranges + 1] = { from = room + 1, to = cols, action = { kind = "tab_settings" } }
	end
	return bar, ranges
end

M.short_path, M.fold_marks, M.rgb, M.gradient_at = short_path, fold_marks, rgb, gradient_at
M.paint_gradient, M.paint_rule, M.pad, M.box_top = paint_gradient, paint_rule, pad, box_top
M.section, M.cells, M.level_colour, M.efforts = section, cells, level_colour, efforts

return M
