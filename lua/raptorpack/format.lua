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

--- A percent's colour: red from 90, yellow from 70, else mint.
function M.level(used)
	local c = M.colours
	return used >= 90 and c.red or used >= 70 and c.yellow or c.mint
end

function M.percent(used)
	return math.floor(used + 0.5) .. "%"
end

-- Effort names and their levels out of 5.
M.efforts = { low = 1, medium = 2, high = 3, xhigh = 4, max = 5 }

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

--- The click id at cell x (from 1) of a row of spans, or nil.
function M.id_at(row, x)
	for _, s in ipairs(row or {}) do
		x = x - rex.text.width(s[1])
		if x < 1 then
			return s.id
		end
	end
end

--- The row with the click id `id` on each span that has none.
function M.with_id(row, id)
	local out = {}
	for i, s in ipairs(row) do
		out[i] = { s[1], s[2], id = s.id or id }
	end
	return out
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

--- Parts (span lists, nil or empty ones skipped) on as few rows of n cells
--- as fit, two spaces apart, added to rows.
function M.flow(rows, parts, n)
	local line = {}
	for i = 1, table.maxn(parts) do
		local p = parts[i]
		if p and #p > 0 then
			if #line > 0 and M.width(line) + 2 + M.width(p) > n then
				rows[#rows + 1] = line
				line = p
			else
				line = #line == 0 and p or M.concat(line, { { "  " } }, p)
			end
		end
	end
	if #line > 0 then
		rows[#rows + 1] = line
	end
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

--- Text from users and agents on one line, without terminal controls.
function M.one_line(s)
	return (M.plain(s):gsub("%s+", " "))
end

local result_marks =
	{ good = { "✓", M.colours.mint }, bad = { "✗", M.colours.red }, neutral = { "■", M.colours.grey } }

--- What the agent of `r` (a run, routine or member) says of its work, as a
--- span: its result in quotes, that it gave none, or its stage. Then the mark
--- that an ended run gets for it. Nothing without a report.
function M.report(r)
	local result, stage = r.result, r.stage
	local mark = type(result) == "table" and result_marks[result.kind]
	if mark then
		return { '"' .. M.one_line(result.text) .. '"' }, mark
	elseif r.no_result then
		return { "ended without a result", M.colours.yellow }, { "■", M.colours.yellow }
	elseif type(stage) == "table" then
		return { M.one_line(stage.kind) .. " · " .. M.one_line(stage.text) }
	end
end

--- A folder as ~/… in the user's home.
function M.short_path(path, home)
	if home and home ~= "" and (path == home or path:sub(1, #home + 1) == home .. "/") then
		return "~" .. path:sub(#home + 1)
	end
	return path
end

--- The index of `value` in `list`, or nil.
function M.index_of(list, value)
	for i, v in ipairs(list) do
		if v == value then
			return i
		end
	end
end

--- At most `height` of `rows`: those around the ones from `first` to `last`,
--- which stay in view.
function M.window(rows, height, first, last)
	local from = math.min(first - math.floor(height / 2), #rows - height + 1)
	from = math.max(1, math.min(first, math.max(from, last - height + 1)))
	local out = {}
	for i = from, math.min(#rows, from + height - 1) do
		out[#out + 1] = rows[i]
	end
	return out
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
	local mark = folded and "▸ " or box and box.id and narrow and "▾ " or ""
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

--- The rows of a section without the blank one above it.
function M.top_section(...)
	local out = {}
	M.section(out, ...)
	table.remove(out, 1)
	return out
end

--- The first k cells of a word and the rest; at least one character, so a
--- wide one in a single cell still moves on.
local function cut(word, k)
	local head = rex.text.truncate(word, k)
	if head == "" then
		head = word:match("^[\192-\255][\128-\191]*") or word:sub(1, 1)
	end
	return head, word:sub(#head + 1)
end

--- Word-wraps text to rows of cols cells. The first row starts with the
--- spans `first`, the rest with `rest`, and each line of the text starts a
--- new row.
function M.wrap(text, cols, first, rest)
	local rows, prefix, line, used = {}, first or {}, "", 0
	local room = math.max(1, cols - M.width(prefix))
	local function next_row()
		rows[#rows + 1] = M.concat(prefix, { { line } })
		prefix, line, used = rest or {}, "", 0
		room = math.max(1, cols - M.width(prefix))
	end
	for paragraph in (tostring(text or "") .. "\n"):gmatch("([^\n]*)\n") do
		for word in M.plain(paragraph):gmatch("%S+") do
			local w = rex.text.width(word)
			if used > 0 and used + 1 + w > room then
				next_row()
			end
			while w > room do
				local head, tail = cut(word, room)
				line = line .. head
				next_row()
				word, w = tail, rex.text.width(tail)
			end
			if w > 0 then
				line = line .. (used > 0 and " " or "") .. word
				used = used + (used > 0 and 1 or 0) + w
			end
		end
		if used > 0 then
			next_row()
		end
	end
	return rows
end

--- A span as 7s, 2m37s or 1h05m.
function M.span(seconds)
	local s = math.max(0, math.floor(seconds))
	if s < 60 then
		return s .. "s"
	elseif s < 3600 then
		return string.format("%dm%02ds", math.floor(s / 60), s % 60)
	end
	return string.format("%dh%02dm", math.floor(s / 3600), math.floor(s % 3600 / 60))
end

--- Tokens as 812, 412k or 1.0M.
function M.tokens(n)
	if n >= 999500 then
		return string.format("%.1fM", n / 1000000)
	elseif n >= 1000 then
		return math.floor(n / 1000 + 0.5) .. "k"
	end
	return tostring(math.floor(n))
end

--- Time worked as 23m or 1h 12m.
function M.duration(ms)
	local m = math.floor(ms / 60000)
	if m >= 60 then
		return string.format("%dh %02dm", math.floor(m / 60), m % 60)
	end
	return m .. "m"
end

--- Time until a limit resets, rounded up: 7m, 2h10m or 3d3h.
function M.time_left(seconds)
	local m = math.max(1, math.ceil(seconds / 60))
	if m >= 1440 then
		return string.format("%dd%dh", math.floor(m / 1440), math.floor(m % 1440 / 60))
	elseif m >= 60 then
		return string.format("%dh%dm", math.floor(m / 60), m % 60)
	end
	return m .. "m"
end

--- A running clock: 0:42, or 1:02:03.
function M.clock(seconds)
	local s = math.max(0, math.floor(seconds))
	if s >= 3600 then
		return string.format("%d:%02d:%02d", math.floor(s / 3600), math.floor(s % 3600 / 60), s % 60)
	end
	return string.format("%d:%02d", math.floor(s / 60), s % 60)
end

return M
