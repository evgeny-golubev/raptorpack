-- Span helpers shared by the sidecar's view and boxes. A row is a list of
-- spans { text, style }, style a table of rex.tui.style fields or nil.
-- Widths are terminal cells, measured and cut with rex.text.

local M = {}

M.colours = {
	bold = { bold = true },
	dim = { dim = true },
	grey = { fg = 245 },
	blue = { fg = 75 },
	aqua = { fg = 87 },
	mint = { fg = 114 },
	red = { fg = "red" },
	yellow = { fg = "yellow" },
}

-- Below this width, sections are a heading with their lines under it.
M.box_min = 36

--- The `box` argument of M.section for box `id`: `folded` maps box ids to
--- true, `focus` is the id of the box the keys act on.
function M.box_state(id, folded, focus)
	return { id = id, folded = folded and folded[id], focus = focus == id }
end

--- The spans cut to n cells and padded to n; `mark` ends a cut in "…".
function M.pad(spans, n, mark)
	if n <= 0 then
		return {}
	end
	local out = mark and M.fit(spans, n) or M.clip(spans, n)
	return M.concat(out, { { string.rep(" ", n - M.width(out)) } })
end

--- Prints `row` on line y of a block's frame.
function M.print_row(frame, y, row)
	local spans = {}
	for i, s in ipairs(row) do
		spans[i] = s[2] and rex.tui.style(s[2])(s[1]) or s[1]
	end
	frame:print(1, y, unpack(spans))
end

function M.width(spans)
	local w = 0
	for _, s in ipairs(spans) do
		w = w + rex.text.width(s[1])
	end
	return w
end

--- The spans cut to n cells, ending in "…" when something was left out.
--- A row's `box` field is kept.
function M.fit(spans, n)
	if M.width(spans) <= n then
		return spans
	end
	local out, room = { box = spans.box }, n - 1
	for _, s in ipairs(spans) do
		local w = rex.text.width(s[1])
		if w > room then
			out[#out + 1] = { rex.text.truncate(s[1], math.max(0, room)) .. "…", s[2] }
			break
		end
		out[#out + 1] = s
		room = room - w
	end
	return out
end

--- The spans cut to n cells, without a mark. A row's `box` field and the
--- cut span's `id` are kept.
function M.clip(spans, n)
	local out, room = { box = spans.box }, n
	for _, s in ipairs(spans) do
		local w = rex.text.width(s[1])
		if w > room then
			out[#out + 1] = { rex.text.truncate(s[1], math.max(0, room)), s[2], id = s.id }
			break
		end
		out[#out + 1] = s
		room = room - w
	end
	return out
end

function M.concat(...)
	local out = {}
	for _, spans in ipairs({ ... }) do
		for _, s in ipairs(spans) do
			out[#out + 1] = s
		end
	end
	return out
end

--- Left and right parts on one row of n cells. A right part that doesn't
--- fit is dropped, unless `keep_right`, which cuts the left part instead.
function M.spread(left, right, n, keep_right)
	local wl, wr = M.width(left), M.width(right)
	if wr == 0 then
		return M.fit(left, n)
	elseif wl + 1 + wr <= n then
		return M.concat(left, { { string.rep(" ", n - wl - wr) } }, right)
	end
	if keep_right and wr + 2 <= n then
		local cut = M.fit(left, n - wr - 1)
		return M.concat(cut, { { string.rep(" ", n - M.width(cut) - wr) } }, right)
	end
	return M.fit(left, n)
end

-- The second byte's range for leads whose range is narrower than 128-191:
-- no overlong forms, UTF-16 surrogates or code points above U+10FFFF.
local second_byte = { [224] = { 160, 191 }, [237] = { 128, 159 }, [240] = { 144, 191 }, [244] = { 128, 143 } }

local function valid_utf8(seq)
	local lead, second = seq:byte(1, 2)
	local need = lead >= 194 and lead <= 223 and 1
		or lead >= 224 and lead <= 239 and 2
		or lead >= 240 and lead <= 244 and 3
	local range = second_byte[lead]
	if not need or #seq - 1 < need or range and (second < range[1] or second > range[2]) then
		return "\239\191\189" .. string.rep("\239\191\189", #seq - 1)
	end
	return seq:sub(1, need + 1) .. string.rep("\239\191\189", #seq - 1 - need)
end

--- Text an agent sent, without escape sequences or control characters.
--- Invalid UTF-8 becomes U+FFFD and C1 controls a space, so no removal can
--- join the bytes around it into a new sequence.
function M.plain(s)
	s = tostring(s or "")
		:gsub("[\128-\255][\128-\191]*", valid_utf8)
		:gsub("\27%][^\7\27]*\7", "")
		:gsub("\27%][^\27]*\27\\", "")
		:gsub("\27%[[%d:;<=>?]*[ -/]*[@-~]", "")
		:gsub("\27[@-_]", "")
		:gsub("\194[\128-\159]", " ")
		:gsub("[%z\1-\31\127]+", " ")
	return (s:gsub("^%s+", ""):gsub("%s+$", ""))
end

--- A section: a box from M.box_min cells, else a heading. `colour` is a
--- style; `body(n)` returns the rows for n cells. With `box` = { id, folded,
--- focus } the title row gets `row.box = id`, a folded section is only its
--- title row (body isn't called), a narrow heading gets ▾ or ▸, and focus
--- reverses the title.
function M.section(out, cols, colour, title, right, body, box)
	out[#out + 1] = {}
	local folded = box and box.folded
	local narrow = cols < M.box_min
	local mark = folded and "▸ " or box and narrow and "▾ " or ""
	local style = box and box.focus and { reverse = true, fg = colour.fg } or { bold = true, fg = colour.fg }
	local heading = { { mark .. title, style } }
	local top
	if narrow then
		top = M.spread(heading, right, cols, folded)
	else
		local tail = #right > 0 and M.concat({ { " " } }, right, { { " " } }) or {}
		local room = cols - 5 - M.width(tail)
		if room < 4 then
			tail, room = {}, cols - 5
		end
		heading = M.fit(heading, room)
		local fill = cols - 4 - M.width(heading) - M.width(tail)
		local start, finish = "╭ ", "╮"
		if folded then
			start, finish = "╶ ", "╴"
		end
		top = M.concat(
			{ { start, colour } },
			heading,
			{ { " " .. string.rep("─", fill), colour } },
			tail,
			{ { finish, colour } }
		)
	end
	top.box = box and box.id
	out[#out + 1] = top
	if folded then
		return
	end
	if narrow then
		for _, row in ipairs(body(cols)) do
			out[#out + 1] = M.fit(row, cols)
		end
		return
	end
	local n = cols - 4
	for _, row in ipairs(body(n)) do
		row = M.fit(row, n)
		out[#out + 1] = M.concat(
			{ { "│ ", colour } },
			row,
			{ { string.rep(" ", n - M.width(row)) }, { " │", colour } }
		)
	end
	out[#out + 1] = { { "╰" .. string.rep("─", cols - 2) .. "╯", colour } }
end

return M
