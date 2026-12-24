-- The sidecar's Settings page. It draws the settings the daemon sends in the
-- snapshot (`data.settings`: key, label, kind, value, min, max, step, choices,
-- note);
-- a change runs `raptorpack settings set`, and the next snapshot shows it.
local f = require("extensions.raptorpack.format")
local c = f.colours

local M = {}

local function number(v)
	return math.floor(tonumber(v) or 0)
end

local function value(item)
	if item.kind == "bool" then
		return item.value and { "on", c.mint } or { "off", c.dim }
	end
	if item.kind == "choice" then
		return { f.plain(tostring(item.value or "")), c.bold }
	end
	return { number(item.value) .. "%", c.bold }
end

--- `text` word-wrapped to n cells in dim, each row starting with `indent`.
local function dim_rows(text, n, indent)
	local rows = f.wrap(text, n, { { indent } }, { { indent } })
	for _, row in ipairs(rows) do
		row[#row][2] = c.dim
	end
	return rows
end

--- The rows under the header. `page.row` is the selected item; each item's
--- row has row.item = its index in `items`.
function M.rows(page, items, cols)
	local out = {}
	if type(items) ~= "table" then
		f.section(out, cols, c.aqua, "SETTINGS", {}, function(n)
			return dim_rows("Settings show once the daemon answers", n, "")
		end)
		return out
	end
	local at = {}
	f.section(out, cols, c.aqua, "SETTINGS", {}, function(n)
		local rows = {}
		for i, item in ipairs(items) do
			local mark = i == (page.row or 1) and "▸ " or "  "
			local left = { { mark, c.bold }, { f.plain(item.label or item.key or "") } }
			rows[#rows + 1] = f.spread(left, { value(item) }, n, true)
			at[#rows] = i
			if item.note then
				for _, row in ipairs(dim_rows(item.note, n, "  ")) do
					rows[#rows + 1] = row
				end
			end
		end
		return rows
	end)
	-- The section starts with a blank row and its heading.
	for k, i in pairs(at) do
		out[k + 2].item = i
	end
	out[#out + 1] = {}
	out[#out + 1] = f.fit({ { "Space toggles · ←→ change · Esc back", c.dim } }, cols)
	return out
end

--- The new value text for `item` after `how` ("toggle", "left" or "right"),
--- or nil when it doesn't change. A click has no Left or Right, so on a
--- number it steps up and wraps. A choice moves to the next or previous one
--- and wraps both ways.
function M.change(item, how)
	if item.kind == "bool" then
		if how == "toggle" then
			return item.value and "false" or "true"
		end
		return nil
	end
	if item.kind == "choice" then
		local list = type(item.choices) == "table" and item.choices or {}
		if #list == 0 then
			return nil
		end
		local at = 0
		for i, choice in ipairs(list) do
			if choice == item.value then
				at = i
			end
		end
		local to = list[(at - 1 + (how == "left" and -1 or 1)) % #list + 1]
		if to ~= nil and to ~= item.value then
			return tostring(to)
		end
		return nil
	end
	local v, step = number(item.value), number(item.step or 1)
	local min, max = number(item.min or v), number(item.max or v)
	local to
	if how == "toggle" then
		to = v + step > max and min or v + step
	else
		to = math.max(min, math.min(max, v + (how == "left" and -step or step)))
	end
	if to ~= v then
		return tostring(to)
	end
end

return M
