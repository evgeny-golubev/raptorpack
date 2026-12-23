-- The sidecar's tabs. Stage 1 has only Session.

local M = {}

function M.list()
	return { { id = "session", label = "Session" } }
end

--- The index of tab `id` in `list`, else 1 (Session).
function M.index(list, id)
	for i, t in ipairs(list) do
		if t.id == id then
			return i
		end
	end
	return 1
end

--- The styles of the active tab and the others.
M.active_style, M.other_style = { bold = true, fg = 87 }, { dim = true }

--- The tab bar row and, for clicks, each tab's columns { from, to, index }.
--- Labels are cut to an equal share of `cols` when they don't all fit; each
--- keeps one cell at least.
function M.bar(list, active, cols)
	local width = rex.text.width
	local total, least = 0, 0
	for _, t in ipairs(list) do
		total = total + width(t.label) + 2
		least = least + 1 + 2
	end
	local share = 1 + math.floor(math.max(0, cols - least) / #list)
	local row, hits, x = {}, {}, 1
	for i, t in ipairs(list) do
		local label = t.label
		if total > cols then
			label = rex.text.truncate(label, share)
		end
		local text = " " .. label .. " "
		local w = width(text)
		if x + w - 1 > cols then
			break
		end
		row[#row + 1] = { text, i == active and M.active_style or M.other_style }
		hits[#hits + 1] = { x, x + w - 1, i }
		x = x + w
	end
	return row, hits
end

--- The tab index at column `x` of the bar, if any.
function M.hit(hits, x)
	for _, h in ipairs(hits or {}) do
		if x >= h[1] and x <= h[2] then
			return h[3]
		end
	end
end

return M
