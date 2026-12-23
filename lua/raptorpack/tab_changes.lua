-- The Changes tab: the shown member's changes from the snapshot's `changes`
-- (Last Turn, Uncommitted, and Branch or PR), as a list (file name, then
-- its folder) or a folder tree. A port of v3's tab_changes.lua.
local F = require("extensions.raptorpack.format")
local tabs = require("extensions.raptorpack.tabs")

local c = F.colours

local M = {}

local function split(path)
	local parts, paths, at = {}, {}, nil
	for part in path:gmatch("[^/]+") do
		parts[#parts + 1] = part
		at = at and (at .. "/" .. part) or part
		paths[#paths + 1] = at
	end
	return parts, paths
end

--- The tree of `files`: folders before files at each level, each by name, a
--- folder a row of its own that hides what's under it when folded. Entries
--- are { key, depth, name, dir, closed, count } or { key, depth, name, file }.
function M.tree(files, folded)
	folded = folded or {}
	local sorted = {}
	for i, file in ipairs(files) do
		sorted[i] = file
	end
	table.sort(sorted, function(a, b)
		local left, right = split(a.path), split(b.path)
		-- Folder before file even for equal names (a deleted file "b" next
		-- to an untracked "b/x"), so the order stays consistent.
		for i = 1, math.min(#left, #right) do
			local left_dir, right_dir = i < #left, i < #right
			if left_dir ~= right_dir then
				return left_dir
			end
			if left[i] ~= right[i] then
				return left[i] < right[i]
			end
		end
		return false
	end)
	local counts = {}
	for _, file in ipairs(sorted) do
		local _, paths = split(file.path)
		for depth = 1, #paths - 1 do
			counts[paths[depth]] = (counts[paths[depth]] or 0) + 1
		end
	end
	local out, open = {}, {}
	for _, file in ipairs(sorted) do
		local parts, paths = split(file.path)
		local hidden = false
		for depth = 1, #parts - 1 do
			local path = paths[depth]
			if open[depth] ~= parts[depth] then
				open[depth] = parts[depth]
				for deeper = depth + 1, #open do
					open[deeper] = nil
				end
				if not hidden then
					out[#out + 1] = {
						key = "\0dir\0" .. path,
						depth = depth - 1,
						name = F.plain(parts[depth]),
						dir = path,
						closed = folded[path] == true,
						count = counts[path],
					}
				end
			end
			hidden = hidden or folded[path] == true
		end
		for deeper = #parts, #open do
			open[deeper] = nil
		end
		if not hidden then
			out[#out + 1] =
				{ key = file.path, depth = #parts - 1, name = F.plain(parts[#parts] or file.path), file = file }
		end
	end
	return out
end

--- The list of `files`, sorted by path: entries { key, depth, name, folder, file }.
function M.list(files)
	local sorted = {}
	for i, file in ipairs(files) do
		sorted[i] = file
	end
	table.sort(sorted, function(a, b)
		return a.path < b.path
	end)
	local out = {}
	for i, file in ipairs(sorted) do
		-- git ends the path of a repository inside this one with a slash.
		local folder, name = file.path:gsub("/$", ""):match("^(.-)/?([^/]*)$")
		if folder == "" and file.path:sub(1, 1) == "/" then
			folder = "/"
		end
		out[i] = {
			key = file.path,
			depth = 0,
			name = F.plain(name),
			folder = folder ~= "" and F.plain(folder) or nil,
			file = file,
		}
	end
	return out
end

local scope_short = { turn = "Turn", uncommitted = "Local" }

--- The scope bar and each scope's columns { from, to, id }; short names
--- when the full ones don't fit.
function M.scope_bar(scopes, active, cols)
	local function build(short)
		local row, hits, x = {}, {}, 1
		for i, scope in ipairs(scopes) do
			if i > 1 then
				row[#row + 1] = { " " }
				x = x + 1
			end
			local label = " " .. F.plain(short and scope_short[scope.id] or scope.name or scope.id) .. " "
			local w = rex.text.width(label)
			row[#row + 1] = { label, scope.id == active and tabs.active_style or tabs.other_style }
			hits[#hits + 1] = { x, x + w - 1, scope.id }
			x = x + w
		end
		return row, hits, x - 1
	end
	local row, hits, used = build(false)
	if used > cols then
		row, hits = build(true)
	end
	return F.clip(row, cols), hits
end

--- The scope shown: `state.scope` while the data has it, else Last Turn,
--- else the first; nil when there are no scopes.
function M.current(state, changes)
	local scopes = changes.scopes or {}
	local turn
	for _, s in ipairs(scopes) do
		if s.id == state.scope then
			return s
		end
		turn = turn or (s.id == "turn" and s or nil)
	end
	return turn or scopes[1]
end

local function bold(colour)
	return { bold = true, fg = colour.fg }
end
local mark_styles = { A = bold(c.mint), D = bold(c.red), R = bold(c.aqua), C = bold(c.aqua), U = bold(c.red) }
local other_mark, title_style = bold(c.yellow), bold(c.aqua)
local fold_marks = { [true] = "▸ ", [false] = "▾ " }

local function entry_row(e, selected, n, tree)
	local chosen = e.key == selected
	local head = { chosen and { "› ", c.aqua } or { "  " }, { string.rep("  ", e.depth) } }
	if e.dir then
		local text = fold_marks[e.closed] .. e.name .. (e.closed and (" (" .. e.count .. ")") or "")
		return F.concat(head, { { text, c.dim } })
	end
	local mark = F.plain(e.file.mark)
	if not tree then
		local row =
			F.concat(head, { { mark, mark_styles[mark] or other_mark }, { " " .. e.name, chosen and c.bold or nil } })
		if e.folder then
			row[#row + 1] = { "  " .. e.folder, c.dim }
		end
		return F.clip(row, n)
	end
	local room = math.max(1, n - F.width(head) - 2)
	local name = F.fit({ { e.name, chosen and c.bold or nil } }, room)
	return F.concat(
		head,
		name,
		{ { string.rep(" ", room - F.width(name) + 1) }, { mark, mark_styles[mark] or other_mark } }
	)
end

--- The column of the span marked `switch` in `row`, if it is there.
local function switch_col(row)
	local x = 1
	for _, s in ipairs(row) do
		if s.switch then
			return x
		end
		x = x + rex.text.width(s[1])
	end
end

--- The header box: the title with the totals and the list/tree switch, the
--- scope bar inside; when narrow the title row, a blank and the scope bar.
local function header(out, state, changes, scope, cols, targets)
	-- The daemon sends "" for no branch, as outside a repository.
	local branch = (changes.branch or "") ~= "" and changes.branch or nil
	local title = F.plain(branch or (changes.root or ""):match("[^/]+$") or "Changes")
	local right = {}
	local added, removed = scope and scope.added or 0, scope and scope.removed or 0
	if added > 0 or removed > 0 then
		right = { { "+" .. added, c.mint }, { " " }, { "−" .. removed, c.red }, { "  " } }
	end
	right[#right + 1] = { "≣", state.tree and c.aqua or c.dim, switch = true }
	local scopes = changes.scopes or {}
	local hits, bar_row, offset = {}, nil, 0
	if cols < F.box_min then
		out[#out + 1] = F.spread({ { title, title_style } }, F.concat({ { " " } }, right), cols, true)
		if #scopes > 0 then
			local bar
			bar, hits = M.scope_bar(scopes, scope and scope.id, cols)
			out[#out + 1] = {}
			out[#out + 1] = bar
			bar_row = 3
		end
	else
		local rows = {}
		F.section(rows, cols, c.aqua, title, right, function(n)
			if #scopes == 0 then
				return {}
			end
			local bar
			bar, hits = M.scope_bar(scopes, scope and scope.id, n)
			return { bar }
		end)
		-- No blank row above the header.
		for i = 2, #rows do
			out[#out + 1] = rows[i]
		end
		bar_row, offset = #scopes > 0 and 2 or nil, 2
	end
	for i, h in ipairs(hits) do
		hits[i] = { h[1] + offset, h[2] + offset, h[3] }
	end
	targets.scope_row, targets.scopes = bar_row, hits
	local col = switch_col(out[1])
	targets.switch = col and { 1, col } or nil
end

--- The tab's rows for `data` (a snapshot's data), how many on top stay
--- pinned, and the click targets: { scope_row, scopes = { { from, to, id } },
--- switch = { row, col }, lines = { [row] = entry }, selected = row }.
function M.rows(state, data, cols)
	-- click gets no width, and the targets depend on it.
	state.cols = cols
	local targets = { scopes = {}, lines = {} }
	local changes = type(data) == "table" and data.changes
	if type(changes) ~= "table" then
		return { { { "Loading…", c.dim } } }, 0, targets
	end
	local scope = M.current(state, changes)
	local out = {}
	header(out, state, changes, scope, cols, targets)
	if changes.error and changes.error ~= "" then
		out[#out + 1] = F.fit({ { F.plain(changes.error), c.red } }, cols)
	end
	out[#out + 1] = {}
	local pinned = #out
	if not scope then
		return out, pinned, targets
	end

	local files = scope.files or {}
	local problem = scope.problem ~= "" and scope.problem or nil
	if problem or #files == 0 then
		for _, row in ipairs(F.wrap(problem or scope.note or "No changes.", cols)) do
			out[#out + 1] = { { row[1][1], c.dim } }
		end
		return out, pinned, targets
	end
	local selected = (state.selected or {})[scope.id]
	local entries = state.tree and M.tree(files, state.folded) or M.list(files)
	local more = tonumber(scope.more) or 0
	local versus = scope.versus ~= "" and scope.versus or nil
	local rows = {}
	F.section(
		rows,
		cols,
		c.aqua,
		"Changed " .. (#files + more),
		versus and { { "vs " .. F.plain(versus), c.dim } } or {},
		function(n)
			local body = {}
			for i, e in ipairs(entries) do
				body[i] = entry_row(e, selected, n, state.tree)
			end
			if more > 0 then
				body[#body + 1] = { { "  +" .. more .. " more", c.dim } }
			end
			return body
		end
	)
	-- The pinned blank row stands for the section's own.
	local base = #out
	for i = 2, #rows do
		out[#out + 1] = rows[i]
	end
	for i, e in ipairs(entries) do
		targets.lines[base + 1 + i] = e
		if e.key == selected then
			targets.selected = base + 1 + i
		end
	end
	return out, pinned, targets
end

local function entries_of(state, scope)
	local files = scope and scope.files or {}
	return state.tree and M.tree(files, state.folded) or M.list(files)
end

local function set_scope(state, id)
	state.scope, state.scroll = id, 0
end

local function choose(state, scope, e)
	state.selected = state.selected or {}
	state.selected[scope.id] = e.key
end

local function toggle_dir(state, e)
	state.folded = state.folded or {}
	state.folded[e.dir] = not state.folded[e.dir] or nil
end

--- Folds a folder, or gives the file's diff action.
local function activate(state, scope, e)
	choose(state, scope, e)
	if e.dir then
		toggle_dir(state, e)
		return "redraw"
	end
	return { "diff", scope.id, e.file.path }
end

--- Handles key `name`: nil, "redraw", or { "diff", scope_id, path }.
function M.key(state, data, name)
	local changes = type(data) == "table" and type(data.changes) == "table" and data.changes or nil
	if not changes then
		return nil
	end
	local scope = M.current(state, changes)
	if not scope then
		return nil
	end
	if name == "left" or name == "right" then
		local scopes = changes.scopes
		for i, s in ipairs(scopes) do
			if s == scope then
				local step = name == "right" and 1 or -1
				set_scope(state, scopes[(i - 1 + step) % #scopes + 1].id)
				break
			end
		end
		return "redraw"
	elseif name == "t" then
		state.tree = not state.tree
		return "redraw"
	end
	-- A problem shows instead of the files, so none can be picked.
	local entries = (scope.problem or "") ~= "" and {} or entries_of(state, scope)
	local key = (state.selected or {})[scope.id]
	local e, at
	for i, x in ipairs(entries) do
		if x.key == key then
			e, at = x, i
			break
		end
	end
	if name == "up" or name == "down" then
		if #entries == 0 then
			return nil
		end
		local step = name == "down" and 1 or -1
		choose(state, scope, entries[math.max(1, math.min(#entries, (at or 0) + step))])
		return "redraw"
	elseif name == "space" then
		if e and e.dir then
			toggle_dir(state, e)
			return "redraw"
		end
	elseif name == "enter" then
		if not e then
			for _, x in ipairs(entries) do
				if x.file then
					e = x
					break
				end
			end
		end
		if e then
			return activate(state, scope, e)
		end
	end
	return nil
end

--- Handles a click at `row`, `col` of the rows `M.rows` last drew: nil,
--- "redraw", or { "diff", scope_id, path }.
function M.click(state, data, row, col)
	local _, _, targets = M.rows(state, data, state.cols or 40)
	if targets.switch and row == targets.switch[1] and col == targets.switch[2] then
		state.tree = not state.tree
		return "redraw"
	elseif row == targets.scope_row then
		local id = tabs.hit(targets.scopes, col)
		if not id then
			return nil
		end
		set_scope(state, id)
		return "redraw"
	end
	local e = targets.lines[row]
	if e then
		return activate(state, M.current(state, data.changes), e)
	end
	return nil
end

return M
