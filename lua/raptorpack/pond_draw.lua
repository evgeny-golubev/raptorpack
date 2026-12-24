-- Draws the crab pond: pond_scene.lua's crabs with their labels, as rows of
-- spans with 24-bit colours. Ported from v3's pond_scene.lua; the crabs bob,
-- step and wave as the tick grows.
local f = require("extensions.raptorpack.format")
local scene = require("extensions.raptorpack.pond_scene")
local sprites = require("extensions.raptorpack.pond_sprites")

local M = {}

local colors = { shell = "#8C8C8C", text = "#D6D6D6", dim = "#8A8A8A" }

-- A crab's width in cells, and the most cells of a label.
local crab_cols = math.ceil(sprites.width / 2)
local tile_label, main_label = 16, 32

-- What a pixel belongs to. In a cell with more colours than it can show, the
-- higher one wins a tie, and an eye always shows.
local BODY, OUTFIT, EYE = 1, 2, 3

local shades = {}
local function shade(color, factor)
	local key = color .. factor
	if not shades[key] then
		local parts = {}
		for pair in color:gmatch("%x%x") do
			parts[#parts + 1] = string.format("%02x", math.floor(tonumber(pair, 16) * factor))
		end
		shades[key] = "#" .. table.concat(parts)
	end
	return shades[key]
end

--- A canvas of cols x rows cells, each 2 x 4 pixels, with text on top.
--- `row_max` holds the last used column of each row.
local function canvas(cols, rows)
	return { cols = cols, rows = rows, width = cols * 2, height = rows * 4, px = {}, part = {}, text = {}, row_max = {} }
end

local function plot(c, x, y, color, part)
	if x >= 0 and x < c.width and y >= 0 and y < c.height then
		c.px[y * c.width + x], c.part[y * c.width + x] = color, part
		local row = math.floor(y / 4)
		c.row_max[row] = math.max(c.row_max[row] or 0, math.floor(x / 2))
	end
end

--- Writes text from a cell, cut to `room` cells and the canvas.
local function write(c, col, row, text, style, room)
	room = math.min(room, c.cols - col)
	if row < 0 or row >= c.rows or room <= 0 or text == "" then
		return
	end
	text = f.fit({ { text } }, room)[1][1]
	local first, w = row * c.cols + col, rex.text.width(text)
	if w == 0 then
		return
	end
	c.text[first] = { text, style }
	for i = 1, w - 1 do
		c.text[first + i] = { "", style }
	end
	c.row_max[row] = math.max(c.row_max[row] or 0, col + w - 1)
end

--- Where each of a crab's pixel rows lands in a pane `height` pixels tall,
--- and how many rows the crab keeps.
local function row_map(height)
	local dropped = {}
	for i = 1, sprites.height - height do
		dropped[sprites.drop_order[i]] = true
	end
	local map, kept = {}, 0
	for y = 0, sprites.height - 1 do
		if not dropped[y] then
			map[y] = kept
			kept = kept + 1
		end
	end
	return map, kept
end

--- Draws a crab with its left edge at cell column col and its kept pixel
--- rows starting at pixel row oy. Busy crabs bob, step and wave; idle ones
--- blink and fade.
local function draw_crab(c, col, oy, crab, frame, map)
	local busy = crab.state == "busy"
	local factor = busy and 1 or 0.6
	local body = shade(crab.color, factor)
	local function put(x, y, color, shift, part)
		if map[y] then
			plot(c, col * 2 + x, oy + map[y] + shift, color, part or BODY)
		end
	end

	local bob = busy and (frame % 4 == 1 or frame % 4 == 2) and -1 or 0
	local lifted = busy and frame % 2 + 1 or 0
	for pair, columns in ipairs(sprites.legs) do
		for _, x in ipairs(columns) do
			for y = pair == lifted and sprites.leg_top + 1 or sprites.leg_top, sprites.height - 1 do
				put(x, y, body, 0)
			end
			if bob < 0 then
				put(x, sprites.leg_top, body, -1)
			end
		end
	end

	local shut = not busy and frame % 20 == 0
	local fills = { c = body, k = shut and shade(crab.color, factor * 0.7) or shade(sprites.eye, 1) }
	for dy, line in ipairs(sprites.body.rows) do
		for dx = 1, #line do
			local key = line:sub(dx, dx)
			if fills[key] then
				put(dx - 1, sprites.body.y + dy - 1, fills[key], bob, key == "k" and EYE or BODY)
			end
		end
	end

	local arms = sprites.arms
	for side, x in ipairs({ arms.left, arms.right }) do
		local shift = bob - (busy and frame % 2 == side - 1 and 1 or 0)
		for dx = 0, arms.size - 1 do
			for dy = 0, arms.size - 1 do
				put(x + dx, arms.y + dy, body, shift)
			end
		end
	end

	for _, part in ipairs(sprites.outfits[crab.outfit] or {}) do
		local rows = part.rows or part.frames[math.floor(frame / (busy and 2 or 4)) % #part.frames + 1]
		for dy, line in ipairs(rows) do
			for dx = 1, #line do
				local color = part.legend[line:sub(dx, dx)]
				if color then
					local kind = color == "body" and BODY or OUTFIT
					if color == "body" then
						color = crab.color
					end
					put(part.x + dx - 1, part.y + dy - 1, shade(color, factor), part.fixed and 0 or bob, kind)
				end
			end
		end
	end
end

--- The octant character and the colours of the cell whose first pixel is
--- `first`: its two most common colours, or an eye as the second, the rest
--- taking the background.
local function cell(c, first)
	local pixels, counts, parts, empty = {}, {}, {}, 0
	for n = 0, 7 do
		local at = first + math.floor(n / 2) * c.width + n % 2
		local p = c.px[at]
		pixels[n] = p
		if p then
			counts[p] = (counts[p] or 0) + 1
			parts[p] = math.max(parts[p] or 0, c.part[at])
		else
			empty = empty + 1
		end
	end
	local function before(a, b)
		if not b or counts[a] ~= counts[b] then
			return not b or counts[a] > counts[b]
		elseif parts[a] ~= parts[b] then
			return parts[a] > parts[b]
		end
		return a < b
	end
	local fg, bg
	for color in pairs(counts) do
		if before(color, fg) then
			fg = color
		end
	end
	for color in pairs(counts) do
		if color ~= fg and (parts[color] == EYE or parts[bg] ~= EYE and before(color, bg)) then
			bg = color
		end
	end
	if not fg then
		return " "
	end
	-- The terminal's background counts as a colour too, and wins a tie, so a
	-- crab's edge doesn't take a neighbour's colour.
	if empty >= (counts[bg] or 0) then
		bg = nil
	end
	local mask = 0
	for n = 0, 7 do
		if pixels[n] == fg then
			mask = mask + 2 ^ n
		end
	end
	return sprites.glyphs[mask + 1], fg, bg
end

--- The canvas as rows of spans, text on top of the pixels.
local function spans(c)
	local out, styles = {}, {}
	for row = 0, c.rows - 1 do
		local line, parts, current = {}, {}, nil
		local function flush()
			if #parts > 0 then
				line[#line + 1] = { table.concat(parts), current }
			end
		end
		for col = 0, c.row_max[row] or -1 do
			local ch, style
			local text = c.text[row * c.cols + col]
			if text then
				ch, style = text[1], text[2]
			else
				local fg, bg
				ch, fg, bg = cell(c, row * 4 * c.width + col * 2)
				if fg then
					local key = fg .. (bg or "")
					styles[key] = styles[key] or { fg = fg, bg = bg }
					style = styles[key]
				end
			end
			if style ~= current then
				flush()
				parts, current = {}, style
			end
			parts[#parts + 1] = ch
		end
		flush()
		out[row + 1] = line
	end
	return out
end

--- The cells a crab's label takes, up to `most`.
local function label_width(crab, most)
	local w = 0
	for _, text in ipairs({ crab.name, crab.detail or "", crab.extra or "" }) do
		w = math.max(w, rex.text.width(text))
	end
	return math.min(w, most)
end

--- Lays out the pond, left to right: the main crab with its name and model,
--- then the other crabs. They wrap onto more rows of crabs as the pane has
--- room, the rows sitting at the bottom of the pane, above a blank row if
--- there's room for one; when they still don't fit, the last place shows a
--- plain crab counting the rest. Returns the canvas and the clickable areas.
local function layout(cols, rows, view, tick)
	local c, hits = canvas(cols, rows), {}
	local crab_rows = math.min(rows, 3)
	local map, kept = row_map(crab_rows * 4)
	local main, crabs = view.main, view.crabs
	local main_width = main and label_width(main, main_label)

	-- Where the other crabs go: after the main crab on the first row, then
	-- from the left on the rows below. A crab goes on a row only with room
	-- for its label, except at the start of a row in a pane too narrow for one.
	local need = crab_cols + 1 + tile_label
	local slots = {}
	for line = 0, math.max(1, math.floor((rows + 1) / 4)) - 1 do
		local x = line == 0 and main and crab_cols + 1 + main_width + 3 or 0
		if x == 0 and cols >= crab_cols and cols < need then
			slots[#slots + 1] = { x = 0, line = line }
		end
		while x + need <= cols do
			slots[#slots + 1] = { x = x, line = line }
			x = x + need + 2
		end
	end
	local shown = math.min(#crabs, #slots)
	local used = shown > 0 and slots[shown].line + 1 or 1
	-- Rex pads above the text and not below it, so a spare row goes underneath.
	local base = math.max(0, rows - used * 4)

	local function place(crab, col, line, frame, width, detail_color)
		local top = base + line * 4
		draw_crab(c, col, (top + crab_rows) * 4 - kept, crab, frame, map)
		local x = col + crab_cols + 1
		write(c, x, top, crab.name, { fg = crab.color, bold = true }, width)
		write(c, x, top + 1, crab.detail or "", { fg = detail_color }, width)
		write(c, x, top + 2, crab.extra or "", { fg = colors.dim }, width)
		if crab.block then
			hits[#hits + 1] = { x = col + 1, y = top + 1, w = crab_cols + 1 + width, h = crab_rows, block = crab.block }
		end
	end

	if main then
		place(main, 0, 0, tick, main_width, colors.text)
	end
	for n = 1, shown do
		local crab = crabs[n]
		if n == shown and #crabs > shown then
			crab = {
				outfit = "plain",
				state = "idle",
				color = colors.shell,
				name = "+" .. (#crabs - shown + 1),
				detail = "more crabs",
			}
		end
		place(crab, slots[n].x, slots[n].line, tick + n, label_width(crab, tile_label), colors.dim)
	end
	return c, hits
end

--- The pond for a window snapshot's data as `rows` rows of spans, up to
--- `cols` cells wide, at animation step `tick`, and the hits for M.block_at.
function M.draw(data, cols, rows, tick, now)
	if cols <= 0 or rows <= 0 then
		return {}, {}
	end
	local c, hits = layout(cols, rows, scene.view(data, now), tick)
	return spans(c), hits
end

--- The block of the member whose crab or label is at cell x, y (from 1), or nil.
function M.block_at(hits, x, y)
	for _, h in ipairs(hits) do
		if x >= h.x and x < h.x + h.w and y >= h.y and y < h.y + h.h then
			return h.block
		end
	end
end

return M
