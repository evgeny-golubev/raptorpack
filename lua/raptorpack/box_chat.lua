-- The CHAT box of the Session tab, from a sidecar snapshot's data.talk: the
-- tab's conversation, the newest line last. Go has built the lines already
-- (order, replies, states, the cap, masking, one-line texts).
--
-- talk = {
--   chat    { post, reply, from, to, asked, state, at, text, full }
--   earlier lines left out of chat
--   error   why the conversation can't be read
-- }

local M = {}

local f = require("extensions.raptorpack.format")
local c = f.colours
local plain = f.one_line
local gold = { fg = 221 }
local teal = { fg = 73 }

local name_max = 24 -- columns, as Go's ChatName
local chat_text = 12 -- columns a question needs beside the names

local function name(s)
	return f.fit({ { plain(s), c.bold } }, name_max)[1]
end

--- A request state's colour.
local function state_style(state)
	if state == "held" or state == "away" then
		return c.yellow
	elseif state == "failed" or state == "expired" then
		return c.red
	end
	return c.dim
end

local function row_of(l, n, picked)
	local at = { { os.date("%H:%M", tonumber(l.at) or 0), c.dim } }
	local state = plain(l.state)
	if state ~= "" then
		at = f.concat({ { state, state_style(state) }, { " " } }, at)
	end
	local room = n - f.width(at) - 1
	local from = name(l.from)
	if picked then
		from = { from[1], { bold = true, reverse = true } }
	end
	local asked = tonumber(l.asked) or 0
	local row
	if l.reply then
		row = { { "  ↳ ", c.dim }, from }
	elseif asked == 0 then
		row = { { "● ", c.grey }, from, { " → all", c.dim } }
	else
		row = { { "● ", gold }, from, { " → ", c.dim } }
		local to = { plain(l.to), c.dim }
		if asked > 1 and room - f.width(row) - rex.text.width(to[1]) < chat_text then
			to = { asked .. " agents", c.dim }
		end
		row[#row + 1] = to
	end
	local left = room - f.width(row)
	local text = plain(l.text)
	if text ~= "" and left > 4 then
		row = f.concat(row, { { "  " } }, f.clip({ { text } }, left - 2))
	end
	return f.concat(f.pad(row, room, true), { { " " } }, at)
end

M.dashboard = "dashboard"
local post_prefix = "post:"

--- The post that a click at cell x (from 1) of a drawn row opens, or nil.
function M.post_at(row, x)
	return M.post_of(f.id_at(row, x))
end

function M.post_of(id)
	return tonumber(tostring(id):match("^" .. post_prefix .. "(%d+)$"))
end

--- True when cell x (from 1) of a drawn row is on its Dashboard link.
function M.on_dashboard(row, x)
	return f.id_at(row, x) == M.dashboard
end

--- CHAT's rows for n cells, and the first and last row of post o.selected,
--- whose name is reversed while CHAT is `focused`.
local function lines_of(talk, n, o, focused)
	local out, first, last = {}, nil, nil
	if (talk.error or "") ~= "" then
		out = f.wrap(talk.error, n, { { "✗ ", c.red } }, { { "  " } })
	end
	for _, l in ipairs(talk.chat or {}) do
		-- A request's state has the post that asks, but no text.
		local post = l.text and l.post
		local picked = post and post == o.selected
		local first_row = #out + 1
		out[first_row] = row_of(l, n, picked and focused)
		if picked then
			first = #out
		end
		if post and post == o.open then
			for _, row in ipairs(f.wrap(l.full or l.text, n, { { "    " } }, { { "    " } })) do
				out[#out + 1] = row
			end
		end
		if picked then
			last = #out
		end
		for i = first_row, post and #out or 0 do
			out[i] = f.with_id(out[i], post_prefix .. post)
		end
	end
	if #out == 0 then
		out[1] = { { o.empty, c.dim } }
	end
	return out, first, last
end

--- The part of `rows` that o.height leaves room for. Row `first` stays in
--- view before row `last` does when o.reveal is set.
local function window(rows, o, frame, first, last)
	local page = math.max(1, o.height - frame)
	local scroll = o.scroll or 0
	if o.reveal and first then
		scroll = math.min(scroll, #rows - last)
		scroll = math.max(scroll, #rows - first - page + 1)
	end
	scroll = math.max(0, math.min(scroll, #rows - page))
	o.scroll, o.page, o.reveal = scroll, page, nil
	local shown = {}
	for i = math.max(1, #rows - scroll - page + 1), #rows - scroll do
		shown[#shown + 1] = rows[i]
	end
	return shown
end

--- The CHAT box, foldable as "chat", its title with the Dashboard link; no
--- rows without lines or an error. `o`, all optional:
---   height    at most so many rows, with the empty one above the box
---   scroll    with height: the rows below the last one shown
---   reveal    with height: scroll to the selected post, its first row first
---   selected  the post whose name is reversed while the box has the focus
---   open      the post with its whole text under its line
---   no_link   no Dashboard link in the title
---   empty     what an empty CHAT says, in place of no rows
--- With height it puts o.scroll in range, sets o.page, the rows of a page,
--- and clears o.reveal; a folded box leaves them.
function M.chat(talk, cols, folded, focus, o)
	o = o or {}
	if #(talk.chat or {}) == 0 and (talk.error or "") == "" and not o.empty then
		return {}
	end
	local state = f.box_state("chat", folded, focus)
	local rows, below = {}, 0
	if not state.folded then
		local narrow = cols < f.box_min
		local first, last
		rows, first, last = lines_of(talk, narrow and cols or cols - 4, o, state.focus)
		if o.height then
			rows = window(rows, o, narrow and 2 or 3, first, last)
			below = o.scroll
		end
	end
	local right = o.no_link and {} or { { "Dashboard ↗", teal, id = M.dashboard } }
	local more
	if below > 0 then
		more = { { "↓ " .. below .. " more", c.dim } }
	elseif (tonumber(talk.earlier) or 0) > 0 then
		more = { { "+" .. talk.earlier .. " earlier", c.dim } }
	end
	if more then
		right = #right > 0 and f.concat(right, { { " · ", c.dim } }, more) or more
		-- f.section drops a title's right part when CHAT has less than 4 cells.
		if f.width(right) > cols - 11 then
			right = more
		end
	end
	local out = {}
	f.section(out, cols, teal, "CHAT", right, function()
		return rows
	end, state)
	return out
end

return M
