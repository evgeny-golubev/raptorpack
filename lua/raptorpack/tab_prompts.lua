-- The Prompts tab: the JSON of `raptorpack prompts list --json --cached` as a
-- list to search, and what its keys do. state.query is the search, state.typing
-- true while the user types it, and state.sure the id of the prompt that a
-- second x deletes.
local f = require("extensions.raptorpack.format")
local c = f.colours

local M = {}

M.colour = { fg = 141 }

-- Rows of the selected prompt's text; the others have one.
local shown_rows = 6
local places = { sqlite = "SQLite", notes = "Apple Notes" }

function M.list_argv(refresh)
	return { "prompts", "list", "--json", "--cached", refresh and "--refresh" or nil }
end

--- The prompts that have every word of the search, in any case for a-z.
local function found(state, view)
	local out = {}
	for _, p in ipairs(type(view.prompts) == "table" and view.prompts or {}) do
		local text, all = (p.title .. "\n" .. p.text):lower(), true
		for word in (state.query or ""):lower():gmatch("%S+") do
			all = all and text:find(word, 1, true) ~= nil
		end
		if all then
			out[#out + 1] = p
		end
	end
	return out
end

--- The selected one of `list` and its index: state.selected, else the first.
local function selected(state, list)
	for i, p in ipairs(list) do
		if p.id == state.selected then
			return p, i
		end
	end
	return list[1], 1
end

local function move(state, list, step)
	if #list == 0 then
		return nil
	end
	local _, at = selected(state, list)
	state.selected = list[(at - 1 + step) % #list + 1].id
	return "redraw"
end

--- What key `name` does while the user types the search. Nil leaves it to the
--- sidecar.
function M.type(state, view, name)
	local query = state.query or ""
	if name == "tab" or name == "shift+tab" then
		state.typing = nil
		return nil
	elseif name == "up" or name == "down" then
		return move(state, found(state, view or {}), name == "up" and -1 or 1) or "redraw"
	elseif name == "enter" or name == "escape" then
		state.typing = nil
		state.query = name == "enter" and query:find("%S") and query or nil
		return "redraw"
	elseif name == "backspace" then
		state.query = query:gsub("[%z\1-\127\194-\244][\128-\191]*$", "")
	elseif name == "space" then
		state.query = query .. " "
	elseif name:find("^[%z\1-\127\194-\244][\128-\191]*$") then
		state.query = query .. name
	else
		return "redraw"
	end
	state.selected = nil
	return "redraw"
end

--- What a key does: nil, "redraw", a prompts argv, { "ask", argv } for a call
--- without an answer, { "copy", prompt }, or { "apply", prompt, send }.
function M.key(state, view, name)
	local sure = state.sure
	state.sure, state.notice = nil, nil
	if name == "+" or name == "a" then
		return { "ask", { "prompts", "ask", "add" } }
	elseif name == "r" then
		return M.list_argv(true)
	elseif type(view) ~= "table" then
		return nil
	elseif name == "/" then
		state.typing = true
		return "redraw"
	elseif name == "escape" then
		state.query = nil
		return "redraw"
	end
	local list = found(state, view)
	local p = selected(state, list)
	if not p then
		return sure and "redraw" or nil
	elseif name == "up" or name == "down" then
		return move(state, list, name == "up" and -1 or 1)
	elseif name == "enter" or name == "s" then
		return { "apply", p, name == "s" }
	elseif name == "c" then
		return { "copy", p }
	elseif name == "e" then
		return { "ask", { "prompts", "ask", "edit", "--title", p.title, "--", p.id } }
	elseif name == "x" and sure == p.id then
		return { "prompts", "delete", "--json", "--", p.id }
	elseif name == "x" then
		state.sure = p.id
		return "redraw"
	end
	return sure and "redraw" or nil
end

local function search_row(state)
	if state.typing then
		return { { "/ ", M.colour }, { f.plain(state.query) }, { " ", { reverse = true } } }
	elseif state.query then
		return { { "/ ", M.colour }, { f.plain(state.query) }, { "  Esc clears", c.dim } }
	end
	return { { "/ search", c.dim } }
end

local function text_rows(p, n)
	local rows = f.wrap(p.text, n)
	if #rows > shown_rows then
		rows = { unpack(rows, 1, shown_rows) }
		local last = rows[shown_rows]
		rows[shown_rows] = f.concat(f.clip(last, n - 2), { { " …", c.dim } })
	end
	return rows
end

--- The rows, how many of them stay on top, and the clicks: the prompt's id by
--- the row's index, and `selected`, the selected prompt's last row.
function M.rows(state, view, cols)
	if cols <= 0 then
		return {}, 0, {}
	end
	state.cols = cols
	local out, clicks = {}, {}
	view = type(view) == "table" and view or { loading = true }
	local right = view.target and { { "→ " .. f.plain(view.target), c.dim } } or { { "no agent here", c.dim } }
	out[1] = f.spread({ { "Prompts", c.bold }, { "  " .. (places[view.storage] or ""), c.dim } }, right, cols)
	out[2] = search_row(state)
	for _, text in ipairs({ state.notice or false, view.problem or false }) do
		for _, row in ipairs(text and f.wrap(text, cols) or {}) do
			row[#row][2] = c.yellow
			out[#out + 1] = row
		end
	end
	local pinned = #out
	local list = found(state, view)
	local p = selected(state, list)
	for _, one in ipairs(list) do
		local at = #out + 1
		out[at] = {}
		local picked = one == p
		out[at + 1] = { picked and { "› ", c.aqua } or { "  " }, { f.one_line(one.title), picked and c.bold or nil } }
		if state.sure == one.id then
			out[at + 2] = { { "  x again deletes it", c.yellow } }
		elseif picked then
			for _, row in ipairs(text_rows(one, math.max(1, cols - 2))) do
				out[#out + 1] = f.concat({ { "  " } }, row)
			end
		else
			out[at + 2] = { { "  " .. f.one_line(one.text), c.dim } }
		end
		for i = at + 1, #out do
			clicks[i] = one.id
		end
		if picked then
			clicks.selected = #out
		end
	end
	if #list == 0 then
		local none = view.loading and "Loading prompts…" or state.query and "No prompt has these words."
		out[#out + 1] = {}
		for _, row in ipairs(f.wrap(none or "No prompts yet. + adds one.", cols)) do
			row[#row][2] = c.dim
			out[#out + 1] = row
		end
	end
	out[#out + 1] = {}
	local hints = state.typing and { "↑↓ select", "Enter done", "Esc clear" }
		or p and { "Enter insert", "s send", "c copy", "+ add", "e edit", "x delete" }
		or { "+ add" }
	if view.storage == "notes" and not state.typing then
		hints[#hints + 1] = "r refresh"
	end
	for i, hint in ipairs(hints) do
		hints[i] = { { hint, c.dim } }
	end
	f.flow(out, hints, cols)
	for i, row in ipairs(out) do
		out[i] = f.fit(row, cols)
	end
	return out, pinned, clicks
end

--- A click selects a prompt, and one on the search starts typing.
function M.click(state, view, row)
	local _, _, clicks = M.rows(state, view, state.cols or 40)
	state.sure = nil
	if row == 2 then
		state.typing = true
	elseif clicks[row] then
		state.selected = clicks[row]
	else
		return nil
	end
	return "redraw"
end

return M
