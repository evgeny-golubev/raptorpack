-- The dev.raptorpack.dashboard block, labelled `Agent Dashboard`: every agent
-- in Rex on one screen (dashboard_view.lua), from the dashboard snapshot the
-- daemon writes under <state>/snap/ (snap.lua) while a Dashboard is open.
-- self.state is dashboard_view's `st`, and start_tab, the last tab the
-- snapshot asked to start on.
local snap = require("extensions.raptorpack.snap")
local format = require("extensions.raptorpack.format")
local view = require("extensions.raptorpack.view")
local page = require("extensions.raptorpack.dashboard_view")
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

local function page_step(self)
	return math.max(1, (self.state.page or 1) - 1)
end

local function page_down(self)
	scroll_by(self, page_step(self))
end

local function page_up(self)
	scroll_by(self, -page_step(self))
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
		if frame.width < 1 or frame.height < 1 then
			return
		end
		if st.all == nil then
			st.all = true
		end
		st.home = os.getenv("HOME")
		local rows = notices(self, frame.width)
		if #rows < frame.height then
			rows = format.concat(rows, page.rows(data(self), st, frame.width, frame.height - #rows, view.clock()))
		end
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
	keys = {
		pagedown = page_down,
		space = page_down,
		pageup = page_up,
		b = page_up,
		g = function(self)
			scroll_by(self, -(self.state.scroll or 0))
		end,
	},
	on = {
		mouse = function(self, ev)
			if ev and ev.kind == "wheel" and ev.dy then
				scroll_by(self, ev.dy * wheel_rows)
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
