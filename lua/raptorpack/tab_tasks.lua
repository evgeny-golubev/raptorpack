-- The Tasks (Google Tasks) and Reminders tabs: the JSON of `raptorpack tasks
-- [--reminders] list --cached` drawn as v3's Today view, or its sign-in or
-- setup problem.
local f = require("extensions.raptorpack.format")
local c = f.colours

local M = {}

local teal, orange = { fg = 73 }, { fg = 208 }
local rating_style = { A = { bold = true, fg = orange.fg }, B = c.yellow, C = c.grey }
local signed_out = { sign_in = true, sign_in_expired = true, access = true }

M.hints = { "x done", "a add", "r refresh" }

--- Minutes as 45m, 2h or 1h30.
function M.minutes(n)
	n = math.floor(n + 0.5)
	if n < 60 then
		return n .. "m"
	end
	local h, m = math.floor(n / 60), n % 60
	return m == 0 and (h .. "h") or string.format("%dh%02d", h, m)
end

local weekdays = { "Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat" }
local months = { "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec" }

--- "2026-12-23" as "Wed 23 Dec"; other text as it is. The weekday is
--- reckoned here (Sakamoto's method), as Rex's os.date names it wrongly.
function M.day(date)
	local y, m, d = tostring(date or ""):match("^(%d+)-(%d+)-(%d+)$")
	y, m, d = tonumber(y), tonumber(m), tonumber(d)
	if not y or not months[m] then
		return f.plain(date)
	end
	local shift = { 0, 3, 2, 5, 0, 3, 5, 1, 4, 6, 2, 4 }
	local yy = m < 3 and y - 1 or y
	local wday = (yy + math.floor(yy / 4) - math.floor(yy / 100) + math.floor(yy / 400) + shift[m] + d) % 7
	return weekdays[wday + 1] .. " " .. d .. " " .. months[m]
end

--- Text wrapped to n cells in `style`; an empty text is one blank row.
local function styled(out, text, n, style)
	local rows = f.wrap(text, n)
	if #rows == 0 then
		out[#out + 1] = {}
	end
	for _, row in ipairs(rows) do
		row[#row][2] = style
		out[#out + 1] = row
	end
end

local function items(list)
	return type(list) == "table" and list or {}
end

--- The open tasks of the view, in row order.
local function open_tasks(view)
	local out = {}
	for _, key in ipairs({ "today_items", "coming" }) do
		for _, it in ipairs(items(view[key])) do
			if not it.done then
				out[#out + 1] = it
			end
		end
	end
	return out
end

--- The id of the selected task: state.selected while it is an open task of
--- the view, else the first open one.
function M.selected(state, view)
	local open = open_tasks(view)
	for _, it in ipairs(open) do
		if it.id == state.selected then
			return it.id
		end
	end
	return open[1] and open[1].id
end

local function progress(p, n)
	local done, total = tonumber(p.done) or 0, tonumber(p.total) or 0
	local left, unknown = tonumber(p.left) or 0, tonumber(p.unknown) or 0
	local text = done .. " of " .. total .. " done"
	if left > 0 then
		text = text .. " · " .. M.minutes(left) .. " left"
	end
	if unknown > 0 then
		text = text .. " · " .. unknown .. " no est"
	end
	local bar = n - rex.text.width(text) - 1
	if bar < 6 then
		return f.fit({ { text } }, n)
	end
	local filled = total > 0 and math.floor(bar * done / total + 0.5) or 0
	return { { string.rep("█", filled), c.mint }, { string.rep("░", bar - filled), c.grey }, { " " .. text } }
end

--- A task row of n cells, as v3's row_lines.
local function item_row(it, n, selected)
	local right = {}
	local est = tonumber(it.estimate) or 0
	if n >= 36 and est > 0 then
		right[1] = { M.minutes(est), c.dim }
	end
	local due = f.plain(it.due_label)
	if due ~= "" then
		if #right > 0 then
			right[#right + 1] = { "  " }
		end
		right[#right + 1] = { due, it.late and orange or c.dim }
	end
	local rating = rating_style[it.rating] and { { it.rating, rating_style[it.rating] }, { " " } } or { { "  " } }
	local prefix = f.concat(
		{ selected and { "› ", c.aqua } or { "  " } },
		it.step and { { "  " } } or {},
		{ it.done and { "✓", c.mint } or { "○", c.grey }, { " " } },
		rating
	)
	local mark = it.recurring and not it.done and " ↻" or ""
	local style = it.done and c.dim or it.recurring and teal or nil
	local room = math.max(4, n - f.width(prefix) - (#right > 0 and f.width(right) + 1 or 0))
	local name = f.fit({ { f.plain(it.title) } }, room - rex.text.width(mark))[1] or { "" }
	local left = f.concat(prefix, { { name[1] .. mark, style } })
	return f.spread(left, right, n)
end

--- The hints, " · " apart, on as few rows of n cells as fit.
local function hint_rows(out, n)
	local line = ""
	for _, hint in ipairs(M.hints) do
		if line ~= "" and rex.text.width(line .. " · " .. hint) > n then
			out[#out + 1] = { { line, c.dim } }
			line = hint
		else
			line = line == "" and hint or (line .. " · " .. hint)
		end
	end
	out[#out + 1] = { { line, c.dim } }
end

local function boxes(out, clicks, cols, view, chosen)
	local today = items(view.today_items)
	local p = type(view.progress) == "table" and view.progress or {}
	local function add_box(colour, title, right, list, first, empty)
		local start, at = #out, {}
		f.section(out, cols, colour, title, { { right, c.dim } }, function(n)
			local rows = {}
			if first then
				rows[1] = first(n)
			end
			for _, it in ipairs(list) do
				rows[#rows + 1] = item_row(it, n, not it.done and it.id == chosen)
				at[#rows] = it.id
			end
			if #list == 0 then
				styled(rows, empty, n, c.dim)
			end
			return rows
		end)
		-- The section starts with a blank row and its heading.
		for k, id in pairs(at) do
			clicks[start + 2 + k] = id
			if id == chosen then
				clicks.selected = start + 2 + k
			end
		end
	end
	add_box(c.blue, "Today", (tonumber(p.done) or 0) .. "/" .. (tonumber(p.total) or 0), today, function(n)
		return progress(p, n)
	end, "Nothing planned for today. a adds a task.")
	add_box(c.grey, "Coming up", "7 days", items(view.coming), nil, "Nothing due in the next 7 days.")
end

--- The tab for "tasks" or "reminders".
function M.new(id)
	local tab = { id = id }

	local function problem_heading(problem)
		if signed_out[problem] then
			return id == "reminders" and "Access to Reminders needed · press L to allow it"
				or "Sign-in needed · press L to sign in"
		end
		return (id == "reminders" and "Reminders" or "Google Tasks") .. " is not set up"
	end

	--- The argv of `raptorpack tasks [--reminders] args...`.
	function tab.argv(...)
		local out = { "tasks" }
		if id == "reminders" then
			out[2] = "--reminders"
		end
		for _, arg in ipairs({ ... }) do
			out[#out + 1] = arg
		end
		return out
	end

	--- What a key does: nil, "redraw" after a change of state, or the argv
	--- of a tasks call for the sidecar to run. `a` gives { "tasks", "add" }
	--- without the text, which the sidecar asks for.
	function tab.key(state, view, name)
		if name == "a" then
			return tab.argv("add")
		elseif name == "r" then
			return tab.argv("list", "--cached", "--refresh")
		elseif name == "L" then
			return tab.argv("login", "--detach")
		end
		if type(view) ~= "table" or (view.problem or "") ~= "" then
			return nil
		end
		local open = open_tasks(view)
		local chosen = M.selected(state, view)
		if name == "up" or name == "down" then
			if #open == 0 then
				return nil
			end
			local at = 1
			for i, it in ipairs(open) do
				if it.id == chosen then
					at = i
				end
			end
			at = (at - 1 + (name == "down" and 1 or -1)) % #open + 1
			state.selected = open[at].id
			return "redraw"
		elseif name == "x" then
			for _, key in ipairs({ "today_items", "coming" }) do
				for _, it in ipairs(items(view[key])) do
					-- A click may have picked a done row; x then finishes nothing.
					if it.id == state.selected and it.done then
						return nil
					end
				end
			end
			for _, it in ipairs(open) do
				if it.id == chosen then
					return tab.argv("done", "--list", tostring(it.list), "--", tostring(it.id))
				end
			end
		end
		return nil
	end

	--- The rows, how many of them stay on top (pinned), and the clicks: the
	--- task id of each task row by its index.
	local function draw(state, view, cols)
		local out, clicks, pinned = {}, {}, 0
		local function notice()
			if state.notice then
				out[#out + 1] = { { f.plain(state.notice), c.yellow } }
				pinned = #out
			end
		end
		if type(view) ~= "table" or view.loading then
			notice()
			out[#out + 1] = { { "Loading tasks…", c.dim } }
			return out, pinned, clicks
		end
		local problem = view.problem or ""
		if problem ~= "" then
			styled(out, problem_heading(problem), cols, orange)
			pinned = #out
			notice()
			for _, line in ipairs(items(view.lines)) do
				styled(out, line, cols, c.dim)
			end
			return out, pinned, clicks
		end
		out[1] = f.spread({ { f.plain(view.name), c.bold } }, { { M.day(view.today), c.dim } }, cols)
		pinned = 1
		notice()
		boxes(out, clicks, cols, view, M.selected(state, view))
		out[#out + 1] = {}
		hint_rows(out, cols)
		return out, pinned, clicks
	end

	--- The rows of cols cells, how many of them stay on top (pinned), and the
	--- clicks: the task id of each task row by its index, and `selected`, the
	--- selected task's row.
	function tab.rows(state, view, cols)
		if cols <= 0 then
			return {}, 0, {}
		end
		state = state or {}
		state.cols = cols
		local out, pinned, clicks = draw(state, view, cols)
		for i, row in ipairs(out) do
			out[i] = f.fit(row, cols)
		end
		return out, pinned, clicks
	end

	--- A click at `row` of the rows tab.rows last drew selects that task.
	function tab.click(state, view, row)
		local _, _, clicks = tab.rows(state, view, state.cols or 40)
		if clicks[row] then
			state.selected = clicks[row]
			return "redraw"
		end
		return nil
	end

	return tab
end

return M
