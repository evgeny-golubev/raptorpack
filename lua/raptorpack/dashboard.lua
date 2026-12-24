-- The dev.raptorpack.dashboard block, labelled `Agent Dashboard`: every agent
-- in Rex on one screen (dashboard_view.lua), from the dashboard snapshot the
-- daemon writes under <state>/snap/ (snap.lua) while a Dashboard is open.
-- self.state is dashboard_view's `st`, and start_tab, the last tab the
-- snapshot asked to start on. self.cache.lines is the drawn rows, for clicks.
local snap = require("extensions.raptorpack.snap")
local cli = require("extensions.raptorpack.cli")
local format = require("extensions.raptorpack.format")
local view = require("extensions.raptorpack.view")
local page = require("extensions.raptorpack.dashboard_view")
local cards = require("extensions.raptorpack.dashboard_cards")
local sidecar = require("extensions.raptorpack.sidecar")

local M = {}

M.flavor = "dev.raptorpack.dashboard"
M.POLL = 1 / snap.POLLS_PER_SECOND
-- Seconds between redraws for the ages and running times.
M.TICK = 3

local wheel_rows = 3

local function path(ext)
	return snap.dir(os.getenv) .. "/dashboard" .. ext
end

local function find_session(self)
	self:after(0, function()
		if self.cache.closed then
			return
		end
		local session = sidecar.locate(self.id)
		if session and session ~= self.state.own_session then
			self.state.own_session = session
			self:redraw()
		end
	end)
end

--- The snapshot's data, or nil before the first one or with another schema.
local function data(self)
	local env = self.cache.env
	return env and env.schema == snap.SCHEMA and type(env.data) == "table" and env.data or nil
end

--- Has the page select the tab the Dashboard was opened for, once. The first
--- snapshot read can be a closed Dashboard's, so another tab counts anew.
local function start_on(self)
	local tab = (data(self) or {}).start_tab
	if tab and tab ~= self.state.start_tab then
		self.state.start_tab, self.state.want = tab, tab
	end
end

local function poll(self)
	local changed, stale, want_ensure = self.cache.monitor:poll(snap.read_seq(path(".seq")))
	local redraw = stale ~= self.cache.stale
	self.cache.stale = stale
	if changed then
		local env, err = snap.load(path(".json"))
		if env then
			self.cache.env, self.cache.load_err = env, nil
			start_on(self)
			redraw = true
		else
			-- Read it again at the next poll, but log the error once.
			self.cache.monitor:retry(self.cache.env and self.cache.env.seq)
			if err ~= self.cache.load_err then
				rex.log("raptorpack: dashboard: " .. tostring(err))
			end
			self.cache.load_err = err
		end
	end
	if want_ensure then
		snap.ensure(self)
	end
	if redraw then
		self:redraw()
	end
end

local function start(self)
	self.cache.started = true
	self.cache.stale = false
	self.cache.monitor = snap.monitor.new()
	find_session(self)
	self.cache.poller = self:every(M.POLL, function()
		poll(self)
	end)
	self.cache.ticker = self:every(M.TICK, function()
		if not self.state.own_session then
			find_session(self)
		end
		self:redraw()
	end)
end

local function banner(self)
	return snap.banner(self.cache.env, self.cache.stale)
end

--- The banner's and the toast's rows, above the page.
local function notices(self, cols)
	local out = {}
	local text = banner(self)
	if text then
		local colour = text == snap.RECONNECTING and format.colours.yellow or format.colours.red
		out[1] = format.fit({ { text, colour } }, cols)
	end
	local toast = self.cache.toast and format.plain(self.cache.toast.text) or ""
	if toast ~= "" then
		out[#out + 1] = format.fit({ { "! " .. toast, format.colours.red } }, cols)
	end
	return out
end

--- Scrolls the page `n` rows; the next draw keeps it within the page.
local function scroll_by(self, n)
	self.state.scroll = math.max(0, (self.state.scroll or 0) + n)
	self.state.away = true
	self:redraw()
end

--- Runs argv in a task, unless its verb still runs; a failure toasts.
local function run_cli(self, argv)
	local calls, verb = self.cache.calls or {}, argv[1]
	self.cache.calls = calls
	if calls[verb] then
		return
	end
	calls[verb] = true
	self:after(0, function()
		local ok, err = cli.run(argv, { timeout = cli.TALK_TIMEOUT })
		calls[verb] = nil
		if not ok and not self.cache.closed then
			snap.toast(self, err)
		end
	end)
end

--- Goes to agent pane `block`; the daemon then closes a Dashboard float.
local function go(self, block)
	run_cli(self, { "focus", "--agent", block, "--dashboard", self.id })
end

--- Selects tab `k`'s most urgent agent, unless the tab is selected already.
local function select_tab(self, rows, tabs, k, selected)
	if tabs[k] and k ~= selected then
		self.state.selected = rows[tabs[k].rows[1]].block_id
	end
end

local function step_tab(self, step)
	local rows, tabs, at, tab = page.reselect(self.state, data(self))
	if at then
		select_tab(self, rows, tabs, tab + step, tab)
	end
end

local function step_agent(self, step)
	if self.state.chat_focus then
		return
	end
	local rows, tabs, at, tab = page.reselect(self.state, data(self))
	local items = at and tabs[tab].rows or {}
	for i, j in ipairs(items) do
		if j == at then
			self.state.selected = rows[items[math.max(1, math.min(#items, i + step))]].block_id
		end
	end
end

--- Shows all sessions or only the Dashboard's own. A selected agent the new
--- scope lacks gives way to the newest one.
local function toggle_scope(self)
	local st = self.state
	local selected = st.selected
	st.all = not st.all
	page.reselect(st, data(self))
	if st.selected ~= selected then
		st.selected = nil
	end
end

--- A page's scroll step: its rows less one, at least 1.
local function step_of(rows)
	return math.max(1, (rows or 1) - 1)
end

local own_keys = {
	up = function(self)
		step_tab(self, -1)
	end,
	down = function(self)
		step_tab(self, 1)
	end,
	left = function(self)
		step_agent(self, -1)
	end,
	right = function(self)
		step_agent(self, 1)
	end,
	tab = function(self)
		self.state.chat_focus = not self.state.chat_focus
	end,
	enter = function(self)
		local _, _, at = page.reselect(self.state, data(self))
		if at then
			go(self, self.state.selected)
		end
	end,
	a = toggle_scope,
	q = function(self)
		run_cli(self, { "dashboard", "close", "--block", self.id })
	end,
}
own_keys.k, own_keys.j, own_keys.h, own_keys.l = own_keys.up, own_keys.down, own_keys.left, own_keys.right
own_keys.escape = own_keys.q

--- How many rows back from the newest each key moves CHAT while it has the keys.
local chat_keys = {
	up = function()
		return 1
	end,
	down = function()
		return -1
	end,
	pageup = function(st)
		return step_of(st.chat_page)
	end,
	pagedown = function(st)
		return -step_of(st.chat_page)
	end,
}
chat_keys.k, chat_keys.j = chat_keys.up, chat_keys.down

local function page_down(self)
	scroll_by(self, step_of(self.state.page))
end

local function page_up(self)
	scroll_by(self, -step_of(self.state.page))
end

local scroll_keys = {
	pagedown = page_down,
	space = page_down,
	pageup = page_up,
	b = page_up,
	g = function(self)
		scroll_by(self, -(self.state.scroll or 0))
	end,
}

local function press(self, name)
	local st = self.state
	if st.chat_focus and chat_keys[name] then
		st.chat_scroll = math.max(0, (st.chat_scroll or 0) + chat_keys[name](st))
	elseif own_keys[name] then
		own_keys[name](self)
	else
		scroll_keys[name](self)
		return
	end
	st.away = false
	self:redraw()
end

local keys = {}
for _, set in ipairs({ own_keys, chat_keys, scroll_keys }) do
	for name in pairs(set) do
		keys[name] = function(self)
			press(self, name)
		end
	end
end

--- The rest of `id` after `prefix`, or nil.
local function after_prefix(id, prefix)
	return id:sub(1, #prefix) == prefix and id:sub(#prefix + 1) or nil
end

--- A click on a card selects its agent, a second one goes to it; on a tab
--- selects the tab; on the counts changes the scope.
local function click(self, id)
	local st = self.state
	local block, tab_id = after_prefix(id, cards.agent_prefix), after_prefix(id, page.tab_prefix)
	if block then
		-- While CHAT has the keys no card looks selected, so a click only selects.
		if block == st.selected and not st.chat_focus then
			go(self, block)
		end
		st.selected, st.chat_focus = block, false
	elseif tab_id then
		local rows, tabs, _, tab = page.reselect(st, data(self))
		for k, t in ipairs(tabs) do
			if t.id == tab_id then
				select_tab(self, rows, tabs, k, tab)
			end
		end
	elseif id == page.scope_id then
		toggle_scope(self)
	end
	st.away = false
	self:redraw()
end

M.type = {
	name = M.flavor,
	title = "Agent Dashboard",
	draw = function(self, frame)
		if not self.cache.started then
			start(self)
		end
		local st = self.state
		st.drawn_seq = self.cache.env and self.cache.env.seq
		if st.all == nil then
			st.all = true
		end
		if frame.width < 1 or frame.height < 1 then
			return
		end
		st.home = os.getenv("HOME")
		local rows = notices(self, frame.width)
		if #rows < frame.height then
			rows = format.concat(rows, page.rows(data(self), st, frame.width, frame.height - #rows, view.clock()))
		end
		self.cache.lines = rows
		for y = 1, math.min(#rows, frame.height) do
			format.print_row(frame, y, rows[y])
		end
	end,
	close = function(self)
		self.cache.closed = true
		for _, key in ipairs({ "poller", "ticker" }) do
			if self.cache[key] then
				self.cache[key]:stop()
				self.cache[key] = nil
			end
		end
	end,
	keys = keys,
	on = {
		mouse = function(self, ev)
			if ev and ev.kind == "wheel" and ev.dy then
				scroll_by(self, ev.dy * wheel_rows)
			elseif ev and ev.kind == "press" and ev.button == "left" then
				local id = format.id_at((self.cache.lines or {})[ev.y], ev.x)
				if id then
					click(self, id)
				end
			end
		end,
	},
	methods = {
		state = function(self)
			return {
				session = self.state.own_session,
				seq = self.cache.monitor and self.cache.monitor.seq,
				banner = banner(self),
				drawn_seq = self.state.drawn_seq,
			}
		end,
	},
}

rex.block_type(M.type)

return M
