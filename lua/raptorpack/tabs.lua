-- The sidecar's tabs: Session, then each tab whose `plugins.<id>` setting
-- is on, in a fixed order; and the tab bar of both panels.

local M = {}

local f = require("extensions.raptorpack.format")

M.optional = {
	{ id = "changes", label = "Changes", module = "tab_changes" },
	{ id = "tasks", label = "Tasks", module = "tab_tasks" },
	{ id = "reminders", label = "Reminders", module = "tab_tasks" },
	{ id = "prompts", label = "Prompts", module = "tab_prompts" },
}

--- The tabs for `settings` (the snapshot's `data.settings` items).
function M.list(settings)
	local on = {}
	for _, item in ipairs(settings or {}) do
		if type(item) == "table" and item.value == true then
			on[item.key] = true
		end
	end
	local list = { { id = "session", label = "Session" } }
	for _, t in ipairs(M.optional) do
		if on["plugins." .. t.id] then
			list[#list + 1] = { id = t.id, label = t.label, module = t.module }
		end
	end
	return list
end

--- The module of tab `t`, loaded on first use and kept in `t.mod`; one with
--- `new` is built with new(id). Nil for Session or a module that fails
--- (logged).
function M.load(t)
	if t.mod or not t.module then
		return t.mod
	end
	local ok, mod = pcall(require, "extensions.raptorpack." .. t.module)
	if ok and type(mod) == "table" and mod.new then
		ok, mod = pcall(mod.new, t.id)
	end
	if not ok or type(mod) ~= "table" then
		pcall(rex.log, "raptorpack: tabs: " .. t.id .. ": " .. tostring(mod))
		return nil
	end
	t.mod = mod
	return mod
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

--- The tab bar row, with the spans `right` at its end, and for clicks the
--- columns { from, to, what }: a tab's index, or the `id` of a span on the
--- right, which also has the cell before it, so that it is easier to hit.
--- When the labels don't all fit, `right` is cut down to its last span, then
--- the labels to an equal share; each keeps one cell at least.
function M.bar(list, active, cols, right)
	local width = rex.text.width
	local total, least = 0, 0
	for _, t in ipairs(list) do
		total = total + width(t.label) + 2
		least = least + 1 + 2
	end
	right = f.concat(right)
	while #right > 1 and total + 1 + f.width(right) > cols do
		table.remove(right, 1)
	end
	local all = cols
	cols = all - 1 - f.width(right)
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
	row = f.spread(row, right, all)
	x = cols + 2
	for _, s in ipairs(right) do
		local w = width(s[1])
		if s.id then
			hits[#hits + 1] = { x - 1, x + w - 1, s.id }
		end
		x = x + w
	end
	return row, hits
end

--- The tab index or the span id at column `x` of the bar, if any.
function M.hit(hits, x)
	for _, h in ipairs(hits or {}) do
		if x >= h[1] and x <= h[2] then
			return h[3]
		end
	end
end

return M
