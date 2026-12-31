-- The dev.raptorpack.dashboard block, labelled `Agent Dashboard`: every agent
-- in Rex on one screen (dashboard_view.lua), from the dashboard snapshot the
-- daemon writes under <state>/snap/ (snap.lua) while a Dashboard is open.
-- self.state is dashboard_view's `st`, and start_tab, the last tab the
-- snapshot asked to start on. self.cache is its `cache`, and lines, the drawn
-- rows, for clicks.
local snap = require("extensions.raptorpack.snap")
local block_keys = require("extensions.raptorpack.keys")
local cli = require("extensions.raptorpack.cli")
local format = require("extensions.raptorpack.format")
local view = require("extensions.raptorpack.view")
local page = require("extensions.raptorpack.dashboard_view")
local cards = require("extensions.raptorpack.dashboard_cards")
local sidecar = require("extensions.raptorpack.sidecar")
local tabs_bar = require("extensions.raptorpack.tabs")
local settings_page = require("extensions.raptorpack.settings_page")
local box_chat = require("extensions.raptorpack.box_chat")
local box_routines = require("extensions.raptorpack.box_routines")
local routines_page = require("extensions.raptorpack.dashboard_routines")

local M = {}

M.flavor = "dev.raptorpack.dashboard"
M.POLL = 1 / snap.POLLS_PER_SECOND
-- Seconds between redraws for the ages and running times.
M.TICK = 3
-- And while a card shown counts down Autopilot's clock.
M.COUNTDOWN = 1

local wheel_rows = 3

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
	local redraw = snap.poll(self, "dashboard", snap.dir(os.getenv) .. "/dashboard", function()
		start_on(self)
	end)
	if redraw then
		self:redraw()
	end
end

--- Redraws every `delay` seconds from now on.
local function tick_every(self, delay)
	if self.cache.tick == delay then
		return
	end
	if self.cache.ticker then
		self.cache.ticker:stop()
	end
	self.cache.tick = delay
	self.cache.ticker = rex.every(delay, function()
		if not self.state.own_session then
			find_session(self)
		end
		self:redraw()
	end)
end

local function start(self)
	self.cache.started = true
	self.cache.stale = false
	self.cache.monitor = snap.monitor.new()
	find_session(self)
	-- Not self:every, after which Rex draws the block again each time.
	self.cache.poller = rex.every(M.POLL, function()
		poll(self)
	end)
	tick_every(self, M.TICK)
end

local function banner(self)
	return snap.banner(self.cache.env, self.cache.stale)
end

--- Scrolls the page `n` rows; the next draw keeps it within the page.
local function scroll_by(self, n)
	self.cache.scroll = math.max(0, (self.cache.scroll or 0) + n)
	self.cache.away = true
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

--- Opens the float for the held question of agent pane `block`, else goes to
--- the pane.
local function open_agent(self, block)
	local rows, _, at = page.reselect(self.state, data(self))
	local r = rows[at]
	if r and r.block_id == block and r.ask then
		run_cli(self, { "question", "ask", r.ask.id, "--block", self.id })
	else
		go(self, block)
	end
end

--- The block id of the agent selected on the Agents page, or nil: the settings
--- and the Routines page show no agent.
local function shown_agent(self)
	if #(self.cache.boxes or {}) > 0 then
		local _, _, at = page.reselect(self.state, data(self))
		return at and self.state.selected
	end
end

--- Switches Autopilot of the selected agent; the mark changes with the next
--- snapshot.
local function switch_autopilot(self)
	local block = shown_agent(self)
	if not block then
		return
	end
	sidecar.run_cli(self, { { "question", "autopilot", "toggle", "--agent", block } }, function(ok, err)
		if not ok then
			-- The command's name would leave no room for the reason.
			snap.toast(self, (err:gsub("^raptorpack question autopilot: ", "")))
		end
	end)
end

-- Why an agent that reports one of these states takes no message.
local refusals = { blocked = "needs you", error = "has failed", working = "is working" }

--- Asks for a message to the selected agent and has the daemon type it there.
local function write_message(self)
	if self.cache.settings then
		return
	end
	local rows, _, at = page.reselect(self.state, data(self))
	local to = rows[at]
	if not to then
		return
	end
	local name = cards.agent_name(to)
	if refusals[to.own_state] then
		snap.toast(self, name .. " " .. refusals[to.own_state] .. ", so it takes no message now")
		return
	end
	local hint = "No text field here: write in the pane of " .. name
	sidecar.ask_text(self, "Message to " .. name, hint, function(text)
		local ok, failure = cli.run({ "message", "--dashboard", self.id, "--agent", to.block_id, "--", text })
		if not self.cache.closed then
			snap.toast(self, ok and "Sent to " .. name or failure)
		end
	end)
end

--- Selects tab `k`'s most urgent agent, unless the tab is selected already.
local function select_tab(self, rows, tabs, k, selected)
	if tabs[k] and k ~= selected then
		self.state.selected = rows[tabs[k].rows[1]].block_id
	end
end

local function step_tab(self, step)
	self.cache.reveal = nil
	local rows, tabs, at, tab = page.reselect(self.state, data(self))
	if at then
		select_tab(self, rows, tabs, tab + step, tab)
	end
end

local function step_agent(self, step)
	self.cache.reveal = nil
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
	self.cache.reveal = nil
	st.all = not st.all
	page.reselect(st, data(self))
	if st.selected ~= selected then
		st.selected = nil
	end
end

--- CHAT's options and posts while it has the keys and isn't folded, or nil.
local function open_chat(self)
	if self.state.focus == "chat" and self.cache.posts then
		return self.cache.chat, self.cache.posts
	end
end

--- Selects the post `step` on, the newest one at first.
local function step_post(self, step)
	local o, posts = open_chat(self)
	if o and #posts > 0 then
		local at = format.index_of(posts, o.selected)
		o.selected = posts[at and math.max(1, math.min(#posts, at + step)) or #posts]
		o.reveal, self.cache.reveal = true, "chat"
	end
end

--- Selects the routine `step` on, the first one at first.
local function step_routine(self, step)
	local names = page.routine_names(data(self) or {}, self.state, self.cache)
	local at = format.index_of(names, self.cache.routine)
	self.cache.routine = names[at and math.max(1, math.min(#names, at + step)) or 1] or self.cache.routine
	self.cache.reveal = "routines"
end

--- Has `key` act on the routine selected in ROUTINES. False without one.
local function press_routine(self, key)
	local r = not self.cache.settings and page.selected_routine(data(self) or {}, self.state, self.cache)
	if r then
		box_routines.press(self, key, r, sidecar.run_cli)
	end
	return r and true or false
end

--- Moves in the focused box; LAST ACTIVITY only scrolls.
local function move(self, step)
	if self.state.focus == "tabs" then
		step_tab(self, step)
	elseif self.state.focus == "routines" then
		step_routine(self, step)
	elseif page.scrolls_activity(self.state, self.cache) then
		local o = self.cache.activity
		o.scroll = math.max(0, o.scroll + step)
		self.cache.reveal = "activity"
	else
		step_post(self, step)
	end
end

local function focus_index(self)
	for i, box in ipairs(self.cache.boxes or {}) do
		if box.id == self.state.focus then
			return i
		end
	end
end

--- Moves the focus `step` boxes on, and that box into view.
local function focus_step(self, step)
	local boxes = self.cache.boxes or {}
	if #boxes > 0 then
		local i = focus_index(self)
		i = i and math.max(1, math.min(#boxes, i + step)) or step > 0 and 1 or #boxes
		self.state.focus = boxes[i].id
		self.cache.reveal = self.state.focus
	end
end

local function fold(self, id)
	local folded = self.state.folded or {}
	folded[id] = not folded[id] or nil
	self.state.folded = folded
end

local function show_page(self, i)
	self.state.page = page.pages[i].id
	self.cache.settings, self.cache.away = nil, false
end

local function toggle_settings(self)
	self.cache.settings = not self.cache.settings and { row = 1 } or nil
end

--- Has the CLI save the change `argv` of a setting, if any.
local function set(self, argv)
	if argv then
		sidecar.run_cli(self, { argv })
	end
end

local function switch(self, step)
	local list = page.pages
	if #list > 1 then
		show_page(self, (tabs_bar.index(list, self.state.page) - 1 + step) % #list + 1)
	end
end

local own_keys = {
	up = function(self)
		move(self, -1)
	end,
	down = function(self)
		move(self, 1)
	end,
	left = function(self)
		step_agent(self, -1)
	end,
	right = function(self)
		step_agent(self, 1)
	end,
	["["] = function(self)
		focus_step(self, -1)
	end,
	["]"] = function(self)
		focus_step(self, 1)
	end,
	z = function(self)
		if not focus_index(self) then
			focus_step(self, 1)
		end
		if focus_index(self) then
			fold(self, self.state.focus)
			self.cache.reveal = self.state.focus
		end
	end,
	tab = function(self)
		switch(self, 1)
	end,
	["shift+tab"] = function(self)
		switch(self, -1)
	end,
	enter = function(self)
		if press_routine(self, "enter") then
			return
		end
		local o, posts = open_chat(self)
		if o and format.index_of(posts, o.selected) then
			o.open = o.open ~= o.selected and o.selected or nil
			o.reveal, self.cache.reveal = true, "chat"
			return
		end
		local _, _, at = page.reselect(self.state, data(self))
		if at then
			open_agent(self, self.state.selected)
		end
	end,
	o = function(self)
		local block = shown_agent(self)
		if block then
			go(self, block)
		end
	end,
	r = function(self)
		press_routine(self, "r")
	end,
	["+"] = function(self)
		box_routines.ask_add(self, sidecar.run_cli)
	end,
	x = function(self)
		press_routine(self, "x")
	end,
	e = function(self)
		press_routine(self, "e")
	end,
	m = write_message,
	a = toggle_scope,
	A = switch_autopilot,
	[","] = toggle_settings,
	q = function(self)
		run_cli(self, { "dashboard", "close", "--block", self.id })
	end,
}
own_keys.escape = function(self)
	if self.cache.settings then
		toggle_settings(self)
	else
		own_keys.q(self)
	end
end

local letters = { k = "up", j = "down", h = "left", l = "right" }
for letter, arrow in pairs(letters) do
	own_keys[letter] = own_keys[arrow]
end

--- A page's scroll step: its rows less one, at least 1.
local function step_of(rows)
	return math.max(1, (rows or 1) - 1)
end

local function page_down(self)
	scroll_by(self, step_of(self.cache.page))
end

local function page_up(self)
	scroll_by(self, -step_of(self.cache.page))
end

--- Scrolls CHAT `step` pages back while it has the keys; false when it hasn't.
local function page_chat(self, step)
	local o = open_chat(self)
	if not o then
		return false
	end
	o.scroll = math.max(0, (o.scroll or 0) + step * step_of(o.page))
	self.cache.reveal, self.cache.away = "chat", false
	self:redraw()
	return true
end

local scroll_keys = {
	pagedown = function(self)
		if not page_chat(self, -1) then
			page_down(self)
		end
	end,
	space = function(self)
		if not press_routine(self, "space") then
			page_down(self)
		end
	end,
	pageup = function(self)
		if not page_chat(self, 1) then
			page_up(self)
		end
	end,
	b = page_up,
	g = function(self)
		scroll_by(self, -(self.cache.scroll or 0))
	end,
}

--- The Settings page's keys come first while it shows, then the Routines page's.
local function press(self, name)
	local key = letters[name] or name
	local setting = self.cache.settings and settings_page.keys[key]
	local routines = not self.cache.settings and self.state.page == "routines" and routines_page.keys[key]
	if setting then
		set(self, setting(self.cache.settings, (data(self) or {}).settings))
	elseif routines then
		routines(self, data(self), sidecar.run_cli)
	elseif scroll_keys[name] then
		scroll_keys[name](self)
		return
	else
		own_keys[name](self)
	end
	self.cache.away = false
	self:redraw()
end

local keys = {}
for _, list in ipairs({ scroll_keys, own_keys }) do
	for name in pairs(list) do
		keys[name] = function(self)
			self.cache.click = nil
			press(self, name)
		end
	end
end

local bindable = {
	{ "tab", "Next Page" },
	{ "shift+tab", "Previous Page" },
	{ "[", "Previous Box" },
	{ "]", "Next Box" },
	{ "z", "Fold Box" },
	{ "up", "Select Previous" },
	{ "down", "Select Next" },
	{ "left", "Previous Agent or Leave Runs" },
	{ "right", "Next Agent or Runs of Routine" },
	{ "enter", "Open Selected, Answer Question or Go to Agent" },
	{ "o", "Go to Agent" },
	{ "space", "Switch Routine On or Off or Page Down" },
	{ "r", "Run Routine" },
	{ "x", "Delete or Skip Routine" },
	{ "e", "Edit Routine" },
	{ "+", "Add Routine" },
	{ "m", "Message to Agent" },
	{ "a", "All Sessions or This One" },
	{ "A", "Switch Autopilot" },
	{ "q", "Close Dashboard" },
	{ ",", "Settings" },
	{ "escape", "Close Settings or Dashboard" },
	{ "pageup", "Page Up" },
	{ "pagedown", "Page Down" },
	{ "g", "Scroll to Top" },
}

--- The rest of `id` after `prefix`, or nil.
local function after_prefix(id, prefix)
	return id:sub(1, #prefix) == prefix and id:sub(#prefix + 1) or nil
end

--- A click on a card selects its agent, a second one opens its question or goes
--- to it; on a tab selects the tab; on a routine or a run selects it, and a
--- second one opens it; on a message opens or closes it; on a box's title folds
--- the box.
local function click(self, id)
	local st = self.state
	local box = after_prefix(id, page.box_prefix)
	if box then
		fold(self, box)
		self:redraw()
		return
	end
	if id == box_routines.add then
		press(self, "+")
		return
	end
	local post = box_chat.post_of(id)
	if post then
		st.focus = "chat"
		self.cache.chat.selected = post
		press(self, "enter")
		return
	end
	local on_page = st.page == "routines"
	local routine, run = after_prefix(id, routines_page.routine_prefix), after_prefix(id, routines_page.run_prefix)
	if routine then
		local again = routine == self.cache.routine and (on_page or st.focus == "routines") and not self.cache.run
		self.cache.routine, self.cache.run = routine, nil
		if not on_page then
			st.focus = "routines"
		end
		if again and on_page then
			routines_page.select(data(self), self.cache)
			if self.cache.routine == routine then
				press(self, "enter")
			end
		elseif again then
			press_routine(self, "enter")
		end
	elseif run then
		local again = tonumber(run) == self.cache.run
		self.cache.run = tonumber(run)
		routines_page.select(data(self), self.cache)
		if again and self.cache.run then
			press(self, "enter")
		end
	end
	local block, tab_id = after_prefix(id, cards.agent_prefix), after_prefix(id, page.tab_prefix)
	if block then
		if block == st.selected then
			open_agent(self, block)
		end
		st.selected = block
	elseif tab_id then
		local rows, tabs, _, tab = page.reselect(st, data(self))
		for k, t in ipairs(tabs) do
			if t.id == tab_id then
				select_tab(self, rows, tabs, k, tab)
			end
		end
	end
	-- A second click has to find the routine where the first one did.
	local in_box = routine ~= nil and not on_page
	self.cache.reveal, self.cache.away = in_box and "routines" or nil, in_box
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
		-- In the cache, as Rex saves each change of the state to disk.
		self.cache.drawn_seq = self.cache.env and self.cache.env.seq
		if st.all == nil then
			st.all = true
		end
		st.focus = st.focus or "tabs"
		if frame.width < 1 or frame.height < 1 then
			return
		end
		self.cache.home = os.getenv("HOME")
		local toast = self.cache.toast
		local notices = view.notices(frame.width, banner(self), toast and toast.text)
		local rows = page.rows(data(self), st, self.cache, frame.width, frame.height, notices)
		self.cache.lines = rows
		tick_every(self, self.cache.counting and M.COUNTDOWN or M.TICK)
		for y, row in ipairs(rows) do
			format.print_row(frame, y, row)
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
				self.cache.click = nil
				scroll_by(self, ev.dy * wheel_rows)
			elseif ev and ev.kind == "press" and ev.button == "left" then
				if ev.y == 1 then
					self.cache.click = nil
					local hit = tabs_bar.hit(self.cache.bar, ev.x)
					if hit == page.scope_id then
						press(self, "a")
					elseif hit == view.gear_span.id then
						press(self, ",")
					elseif hit then
						show_page(self, hit)
						self:redraw()
					end
					return
				end
				if self.cache.settings then
					local row = (self.cache.lines or {})[ev.y]
					set(self, settings_page.click(self.cache.settings, (data(self) or {}).settings, row))
					self:redraw()
					return
				end
				local id = format.id_at(block_keys.clicked_row(self, self.cache.lines, ev.x, ev.y) or {}, ev.x)
				if id then
					click(self, id)
				end
			end
		end,
	},
	methods = {
		dashboard_press = block_keys.method("Press a Dashboard Key", bindable, keys),
		state = function(self)
			return {
				session = self.state.own_session,
				seq = self.cache.monitor and self.cache.monitor.seq,
				banner = banner(self),
				drawn_seq = self.cache.drawn_seq,
			}
		end,
	},
}

rex.block_type(M.type)

return M
