-- The Dashboard's page: the tab bar with the scope, the header, the TABS box,
-- the selected tab's agent cards, its CHAT and LAST ACTIVITY, from a dashboard
-- snapshot's data. A row is a list of spans { text, style, id = click id or
-- nil }, at most `cols` cells wide.
--
-- `st`, the block's saved state, of which M.reselect sets the selection:
--   all          all sessions are shown, else only `own_session`'s
--   own_session  the Dashboard's own session id
--   home         the user's home, for folders as ~/…
--   selected     the selected agent's block id
--   index        its place in the shown rows, for when it goes
--   want         the id of a tab to select, when it has agents
--   focus        the box the keys act on: tabs, chat or activity
--   folded       box ids to true
--   page         the id of the page of M.pages shown, else the first
--
-- `cache`, which M.rows updates:
--   bar          the tab bar's click columns (tabs.bar)
--   chat         box_chat.chat's options for tab `chat_tab`; another tab
--                starts with new ones, at its newest post
--   activity     dashboard_chat.activity's options
--   settings     settings_page's `page` while that shows in place of the boxes
--   posts        the posts of CHAT that can be selected, nil while it is folded
--   boxes        the boxes shown, in the order of `[` and `]`: { id, rows }
--   reveal       the id of the box to keep in view, else the selected card is
--   scroll, page the page's rows above the first shown, and how many show
--   away         the user scrolled that out of view
local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local D = require("extensions.raptorpack.dashboard_data")
local cards = require("extensions.raptorpack.dashboard_cards")
local chat = require("extensions.raptorpack.dashboard_chat")
local box_chat = require("extensions.raptorpack.box_chat")
local tabs_bar = require("extensions.raptorpack.tabs")
local settings_page = require("extensions.raptorpack.settings_page")
local view = require("extensions.raptorpack.view")

local M = {}

M.tab_prefix = "tab:"
M.box_prefix = "box:"
M.scope_id = "scope"
M.pages = { { id = "agents", label = "Agents" } }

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

--- Lists the box that `rows` ends with in cache.boxes, and has a click on its
--- title find it.
local function add_box(cache, rows)
	for i, row in ipairs(rows) do
		if row.box then
			rows[i] = with_id(row, M.box_prefix .. row.box)
			cache.boxes[#cache.boxes + 1] = { id = row.box, rows = #rows - i + 1 }
		end
	end
	return rows
end

-- The width of TABS beside the cards: a narrower box is only a heading.
local list_width = f.box_min

--- The TABS box of dashboard_data's `tabs`, w cells wide, at most `height`
--- rows, with the tab at `selected` marked: a longer list shows the part
--- around that one.
function M.tabs_box(tabs, w, selected, height, folded, focus)
	local out = {}
	f.section(out, w, f.colours.aqua, "TABS", text(tostring(#tabs), dim), function(n)
		local lines, at = {}, 1
		for k, t in ipairs(tabs) do
			if t.session and (k == 1 or t.session_id ~= tabs[k - 1].session_id) then
				lines[#lines + 1] = text(t.session, dim)
			end
			local mark, style = "  ", nil
			if k == selected then
				mark, style, at = "▸ ", bold, #lines + 1
			end
			local look = theme.looks[t.state]
			local left = { { mark, style }, { look.dot .. " ", look.colour }, { t.tab or "tab", style } }
			lines[#lines + 1] = with_id(f.spread(left, text(tostring(#t.rows), dim), n, true), M.tab_prefix .. t.id)
		end
		local body = math.max(1, height - (w < f.box_min and 1 or 2))
		local from = math.max(1, math.min(at - math.floor(body / 2), #lines - body + 1))
		local shown = {}
		for i = from, math.min(#lines, from + body - 1) do
			shown[#shown + 1] = lines[i]
		end
		return shown
	end, f.box_state("tabs", folded, focus))
	-- The section's blank first row.
	table.remove(out, 1)
	return out
end

local function agent_at(rows, block_id)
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
	local at = want and tabs[want].rows[1] or agent_at(rows, st.selected)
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

--- The first and last row of `lines` to keep in view, or nil.
local function kept_rows(lines, st, cache)
	for _, box in ipairs(cache.boxes) do
		if box.id == cache.reveal then
			local first = rows_with(lines, M.box_prefix .. box.id)[1]
			return { first, first + box.rows - 1 }
		end
	end
	return rows_with(lines, cards.agent_prefix .. tostring(st.selected))
end

--- Puts cache.scroll in range, and on the rows `kept` unless the user
--- scrolled them away.
local function place(cache, kept, total)
	local scroll, page = cache.scroll or 0, cache.page
	if kept and not cache.away then
		scroll = math.max(kept[2] - page, math.min(scroll, kept[1] - 1))
	end
	cache.scroll = math.max(0, math.min(scroll, total - page))
	if not kept or kept[1] > cache.scroll and kept[2] <= cache.scroll + page then
		cache.away = false
	end
end

--- The index of `value` in `list`, or nil.
function M.index_of(list, value)
	for i, v in ipairs(list) do
		if v == value then
			return i
		end
	end
end

--- True while the arrows scroll LAST ACTIVITY.
function M.scrolls_activity(st, cache)
	return st.focus == "activity" and not (st.folded or {}).activity and (cache.activity or {}).more
end

--- The keys that work now, the most important first; the last ones go when
--- `cols` cells don't hold them all. `agent` is the selected row, if any.
local function footer(st, cache, agent, cols)
	local keys = {}
	local function add(on, key)
		if on then
			keys[#keys + 1] = key
		end
	end
	local boxes = #cache.boxes > 0
	local posts = st.focus == "chat" and cache.posts or {}
	add(boxes and st.focus == "tabs", "↑↓ tab")
	add(#posts > 0, "↑↓ message")
	add(boxes and M.scrolls_activity(st, cache), "↑↓ scroll")
	add(boxes, M.index_of(posts, cache.chat and cache.chat.selected) and "Enter open" or "Enter go")
	add(boxes, "[ ] box")
	add(boxes, "←→ agent")
	add(boxes, (st.folded or {})[st.focus] and "z unfold" or "z fold")
	add(#posts > 0, "PgUp PgDn page")
	add(true, "q close")
	add(boxes and (agent.state == "idle" or agent.state == "done"), "m message")
	add(true, "a scope")
	while #keys > 1 and rex.text.width(table.concat(keys, " · ")) > cols do
		table.remove(keys)
	end
	return f.clip(text(table.concat(keys, " · "), dim), cols)
end

--- The posts of a CHAT that box_chat can select: a request's state has no text.
local function posts_of(talk)
	local out = {}
	for _, l in ipairs(talk.chat or {}) do
		if l.text and l.post then
			out[#out + 1] = l.post
		end
	end
	return out
end

--- The selected tab's cards, and CHAT over LAST ACTIVITY in the rest of
--- `height` rows.
local function details(data, st, cache, rows, tab, cols, height)
	if cache.chat_tab ~= tab.id then
		cache.chat_tab, cache.chat = tab.id, { no_link = true }
	end
	cache.activity = cache.activity or {}
	local now = view.clock()
	local out = cards.cards(rows, tab.rows, cols, { all = st.all, now = now, home = st.home, selected = st.selected })
	local function activity(n)
		return chat.activity(data, rows, cols, n, now, st.folded, st.focus, cache.activity)
	end
	-- LAST ACTIVITY gets a third, and what CHAT leaves.
	local rest = math.max(12, height - #out)
	local o = cache.chat
	o.height = rest - #activity(math.max(5, math.min(8, math.floor(rest / 3))))
	o.empty = chat.empty(data, tab.tab_id)
	local said = (data.chats or {})[tab.tab_id] or {}
	cache.posts = not (st.folded or {}).chat and posts_of(said) or nil
	local talk = add_box(cache, box_chat.chat(said, cols, st.folded, st.focus, o))
	return f.concat(out, talk, add_box(cache, activity(rest - #talk)))
end

--- What scrolls. Where a card beside TABS would be narrower than
--- cards.card_min, TABS is above.
local function body(data, st, cache, rows, tabs, tab, cols)
	if not tab then
		cache.chat_tab = nil
		return cards.cards({}, {}, cols, { all = st.all })
	end
	local beside = cols - list_width - 1
	if beside >= cards.card_min then
		local list = add_box(cache, M.tabs_box(tabs, list_width, tab, cache.page, st.folded, st.focus))
		local right = details(data, st, cache, rows, tabs[tab], beside, cache.page)
		return cards.side_by_side({ list, right }, { list_width, beside })
	end
	local height = math.max(5, math.floor(cache.page / 3))
	local list = add_box(cache, M.tabs_box(tabs, cols, tab, height, st.folded, st.focus))
	return f.concat(list, { {} }, details(data, st, cache, rows, tabs[tab], cols, cache.page - #list - 1))
end

-- Wider, a setting's value is far from its label.
local settings_width = 60

--- The Settings page, and the first and last row to keep in view.
local function settings_rows(data, cache, cols)
	local rows = settings_page.rows(cache.settings, data and data.settings, math.min(cols, settings_width))
	-- The section's blank first row.
	table.remove(rows, 1)
	for i, row in ipairs(rows) do
		if row.item == cache.settings.row then
			return rows, { i, i }
		end
	end
	return rows
end

--- The Dashboard's `height` rows, with the rows `notices` under the header;
--- `data` is nil before the first snapshot. Too few rows show the page's start.
function M.rows(data, st, cache, cols, height, notices)
	cols, height = math.max(1, cols), math.max(1, height)
	-- Without the bar, the header, the empty row and the footer.
	cache.page = math.max(1, height - 4 - #notices)
	local rows, tabs, selected, tab = {}, {}, nil, nil
	cache.boxes, cache.posts = {}, nil
	local lines, kept
	if data then
		rows, tabs, selected, tab = M.reselect(st, data)
	end
	if cache.settings then
		lines, kept = settings_rows(data, cache, cols)
	else
		lines = data and body(data, st, cache, rows, tabs, tab, cols)
			or { f.fit(text("Looking for agents…", dim), cols) }
		kept = kept_rows(lines, st, cache)
	end
	place(cache, kept, #lines)
	local position = {}
	if #lines > cache.page then
		position = text(string.format("%d–%d of %d", cache.scroll + 1, cache.scroll + cache.page, #lines), dim)
	end
	local scope = { st.all and "All sessions · a" or "This session · a", dim, id = M.scope_id }
	local bar
	bar, cache.bar = tabs_bar.bar(M.pages, tabs_bar.index(M.pages, st.page), cols, { scope, { "  " }, view.gear_span })
	local at = st.all and "All sessions" or rows[1] and rows[1].session or "This session"
	local out = f.concat({ bar, view.header(at, rows, cols, position) }, notices, { {} })
	for i = cache.scroll + 1, cache.scroll + cache.page do
		out[#out + 1] = lines[i] or {}
	end
	out[#out + 1] = footer(st, cache, rows[selected], cols)
	while #out > height do
		table.remove(out)
	end
	return out
end

return M
