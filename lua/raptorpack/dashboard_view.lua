-- The Dashboard's page: the title, the counts, the tab list, the selected
-- tab's agent cards, its CHAT and LAST ACTIVITY, from a dashboard snapshot's
-- data. Ported from v3's dashboard_view.lua. A row is a list of spans
-- { text, style, id = click id or nil }, at most `cols` cells wide.
--
-- `st`, the block's state, which M.rows updates:
--   all          all sessions are shown, else only `own_session`'s
--   own_session  the Dashboard's own session id
--   home         the user's home, for folders as ~/…
--   selected     the selected agent's block id
--   index        its place in the shown rows, for when it goes
--   want         the id of a tab to select, when it has agents
--   chat_focus   the keys scroll CHAT
--   chat_scroll  CHAT's rows back from the newest
--   chat_page    the rows of a page of CHAT
--   chat_tab     the tab CHAT shows; another one starts at the newest
--   scroll, page the page's rows above the first shown, and how many show
--   away         the user scrolled the selection out of view
local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local D = require("extensions.raptorpack.dashboard_data")
local cards = require("extensions.raptorpack.dashboard_cards")
local chat = require("extensions.raptorpack.dashboard_chat")

local M = {}

M.tab_prefix = "tab:"
M.scope_id = "scope"

local dim, bold = f.colours.dim, f.colours.bold

local function text(s, style)
	return { { s, style } }
end

local function with_id(row, id)
	local out = {}
	for i, s in ipairs(row) do
		out[i] = { s[1], s[2], id = id }
	end
	return out
end

--- `left`, and `right` at the end of cols cells when both fit two apart.
local function ends(left, right, cols)
	if f.width(left) + 2 + rex.text.width(right) <= cols then
		return f.spread(left, text(right, dim), cols)
	end
	return f.fit(left, cols)
end

-- The cells between the tab list and the cards; side_by_side adds one of them.
local gap = 3

--- The width of the tab list beside the cards, in a Dashboard cols wide.
local function list_width(cols)
	return math.min(30, math.max(20, math.floor(cols / 5)))
end

--- The tab list of dashboard_data's `tabs`, w cells wide, with the one at
--- `selected` marked. Taller than `height`, it keeps its heading and shows
--- the part around the selected tab.
function M.tab_lines(tabs, w, selected, height)
	local out = { f.clip({ { "TABS", bold }, { " · " .. #tabs, dim } }, w) }
	local at = 1
	for k, t in ipairs(tabs) do
		if k == 1 or t.session_id ~= tabs[k - 1].session_id then
			out[#out + 1] = {}
			if t.session then
				out[#out + 1] = f.fit(text(t.session, dim), w)
			end
		end
		local mark, style = "  ", nil
		if k == selected then
			mark, style, at = "› ", bold, #out + 1
		end
		local look = theme.looks[t.state]
		local left = { { mark, style }, { look.dot .. " ", look.colour }, { t.tab or "tab", style } }
		out[#out + 1] = with_id(f.spread(left, text(tostring(#t.rows), dim), w, true), M.tab_prefix .. t.id)
	end
	if #out <= height then
		return out
	end
	local body = math.max(1, height - 1)
	local from = math.max(2, math.min(at - math.floor(body / 2), #out - body + 1))
	local shown = { out[1] }
	for i = from, from + body - 1 do
		shown[#shown + 1] = out[i]
	end
	return shown
end

local function index_of(rows, block_id)
	for i, r in ipairs(rows) do
		if block_id ~= nil and r.block_id == block_id then
			return i
		end
	end
end

--- The index of the tab for which `found(tab)` holds, or nil.
local function find_tab(tabs, found)
	for k, t in ipairs(tabs) do
		if found(t) then
			return k
		end
	end
end

--- The agents of st's scope, their tabs, and the selected agent's and tab's
--- indexes (nil without agents). Keeps the selected agent while shown; else
--- takes st.want's most urgent agent, else the newest at first, else the one
--- now in its place.
function M.reselect(st, data)
	local rows = D.rows(data, st.all and "all" or "own", st.own_session)
	local tabs = D.tabs(rows)
	if #rows == 0 then
		return rows, tabs
	end
	local want = st.want and find_tab(tabs, function(t)
		return t.tab_id == st.want
	end)
	st.want = nil
	local at = want and tabs[want].rows[1] or index_of(rows, st.selected)
	if not at then
		at = st.selected == nil and D.newest(rows) or math.min(st.index or 1, #rows)
	end
	st.selected, st.index = rows[at].block_id, at
	return rows,
		tabs,
		at,
		find_tab(tabs, function(t)
			return t.session_id == rows[at].session_id and t.tab_id == rows[at].tab_id
		end)
end

--- The first and last row with a span of this id, or nil.
local function rows_with(rows, id)
	local first, last
	for i, row in ipairs(rows) do
		for _, s in ipairs(row) do
			if s.id == id then
				first, last = first or i, i
			end
		end
	end
	return first and { first, last }
end

--- Puts st.scroll in range, and on the selected rows unless the user
--- scrolled them away.
local function place(st, selected, total)
	local scroll = st.scroll or 0
	if selected and not st.away then
		scroll = math.max(selected[2] - st.page, math.min(scroll, selected[1] - 1))
	end
	st.scroll = math.max(0, math.min(scroll, total - st.page))
	if not selected or selected[1] > st.scroll and selected[2] <= st.scroll + st.page then
		st.away = false
	end
end

local function summary(st, rows, cols)
	local counts = {}
	for _, n in ipairs(D.counts(rows)) do
		if #counts > 0 then
			counts[#counts + 1] = { " · ", dim }
		end
		counts[#counts + 1] = { n.n .. " " .. n.label, theme.looks[n.state].colour }
	end
	if #counts == 0 then
		counts = text("No agents", dim)
	end
	local scope = st.all and "All sessions · a" or "This session · a"
	return with_id(f.pad(ends(counts, scope, cols), cols), M.scope_id)
end

local function footer(st, cols)
	local keys = "↑↓ tab · ←→ agent · Tab chat · Enter go · a scope · q close"
	local short = "↑↓ · ←→ · Tab chat · Enter go · a scope"
	if st.chat_focus then
		keys = "↑↓ scroll · PgUp PgDn page · Tab agents · Enter go · a scope · q close"
		short = "↑↓ PgUp PgDn · Tab agents · Enter go · a scope"
	end
	return f.clip(text(rex.text.width(keys) <= cols and keys or short, dim), cols)
end

--- The selected tab's cards, and CHAT over LAST ACTIVITY in the rest of
--- `height` rows; and the first and last row of the selected card, or of
--- CHAT while it has the keys.
local function details(data, st, rows, tab, cols, height, now)
	if st.chat_tab ~= tab.id then
		st.chat_tab, st.chat_scroll = tab.id, 0
	end
	local out = cards.cards(rows, tab.rows, cols, {
		all = st.all,
		now = now,
		home = st.home,
		selected = not st.chat_focus and st.selected or nil,
	})
	local selected = rows_with(out, cards.agent_prefix .. tostring(st.selected))
	local rest = math.max(8, height - 1 - #out)
	local below = math.max(3, math.min(7, math.floor(rest / 3)))
	local talk = chat.chat(data, tab.tab_id, st, cols, rest - below - 1)
	if st.chat_focus then
		selected = { #out + 2, #out + 1 + #talk }
	end
	return f.concat(out, { {} }, talk, { {} }, chat.activity(data, rows, cols, below, now)), selected
end

--- What scrolls, and the rows of it to keep in view. Where a card beside the
--- tab list would be narrower than cards.card_min, the list is above.
local function body(data, st, cols, now)
	if not data then
		return { f.fit(text("Looking for agents…", dim), cols) }
	end
	local rows, tabs, at, tab = M.reselect(st, data)
	if not at then
		st.chat_tab = nil
		return cards.cards({}, {}, cols, { all = st.all }), nil, rows
	end
	local w = list_width(cols)
	local beside = cols - w - gap
	if beside >= cards.card_min then
		local right, selected = details(data, st, rows, tabs[tab], beside, st.page, now)
		return cards.side_by_side({ M.tab_lines(tabs, w, tab, st.page), right }, { w + gap - 1, beside }),
			selected,
			rows
	end
	local list = M.tab_lines(tabs, cols, tab, math.max(4, math.floor(st.page / 3)))
	local under, selected = details(data, st, rows, tabs[tab], cols, st.page - #list - 1, now)
	local above = #list + 1
	return f.concat(list, { {} }, under), selected and { selected[1] + above, selected[2] + above }, rows
end

--- The Dashboard's `height` rows at `now`; `data` is nil before the first
--- snapshot. Fewer than 6 rows show the page's end.
function M.rows(data, st, cols, height, now)
	cols, height = math.max(1, cols), math.max(1, height)
	st.page = math.max(1, height - 5)
	local lines, selected, rows = body(data, st, cols, now)
	place(st, selected, #lines)
	local position = ""
	if #lines > st.page then
		position = string.format("%d–%d of %d", st.scroll + 1, st.scroll + st.page, #lines)
	end
	local out = {
		ends(text(" Agent Dashboard ", { reverse = true }), position, cols),
		{},
		rows and summary(st, rows, cols) or {},
		{},
	}
	for i = st.scroll + 1, st.scroll + st.page do
		out[#out + 1] = lines[i] or {}
	end
	out[#out + 1] = footer(st, cols)
	while #out > height do
		table.remove(out, 1)
	end
	return out
end

return M
