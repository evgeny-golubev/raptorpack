-- The dev.raptorpack.sidecar block: draws the snapshot the daemon writes for
-- its window under <state>/snap/ (snap.lua). It never changes Rex itself:
-- clicks run the raptorpack CLI, and the daemon acts. Folded boxes are kept
-- by id in self.state.folded; the Settings page shows while self.cache.page
-- is set.
local snap = require("extensions.raptorpack.snap")
local cli = require("extensions.raptorpack.cli")
local view = require("extensions.raptorpack.view")
local tabs = require("extensions.raptorpack.tabs")
local settings_page = require("extensions.raptorpack.settings_page")
local format = require("extensions.raptorpack.format")

local M = {}

M.flavor = "dev.raptorpack.sidecar"
M.POLL = 1 / snap.POLLS_PER_SECOND
-- Seconds between window lookups while the window has no snapshot file.
M.LOCATE = 5
M.TOAST = 4

--- The session and window holding block `id`; it calls Rex, so only in a task.
-- target.resolve, not session.view: a block task's stream is attached to no
-- session, and session.view and list_blocks refuse it with 409 conflict.
function M.locate(id)
	local r = rex.call("target.resolve", { kinds = { "block" }, queries = { id } })
	local hit = r and r.results and r.results[1]
	local t = hit and hit.status == "resolved" and hit.target
	if t then
		return t.session_id, t.window_id
	end
end

local function path(self, ext)
	return snap.dir(os.getenv) .. "/" .. snap.file_name(self.cache.window) .. ext
end

--- Shows `text` in a row under the header for M.TOAST seconds.
local function toast(self, text)
	local t = { text = tostring(text) }
	self.cache.toast = t
	self:redraw()
	self:after(M.TOAST, function()
		if self.cache.toast == t then
			self.cache.toast = nil
			self:redraw()
		end
	end)
end

local function find_window(self)
	self:after(0, function()
		if self.cache.closed then
			return
		end
		local _, window = M.locate(self.id)
		if window and window ~= self.cache.window then
			self.cache.window = window
			self:redraw()
		end
	end)
end

local function ensure(self)
	if self.cache.ensuring then
		return
	end
	self.cache.ensuring = true
	self:after(0, function()
		local ok, err = cli.run({ "daemon", "--ensure" })
		self.cache.ensuring = nil
		if not ok and not self.cache.closed then
			toast(self, err)
		end
	end)
end

local function poll(self)
	local seq, hb
	if self.cache.window then
		seq, hb = snap.read_seq(path(self, ".seq"))
	end
	local changed, stale, want_ensure = self.cache.monitor:poll(seq, hb)
	local redraw = stale ~= self.cache.stale
	self.cache.stale = stale
	if changed then
		local env, err = snap.load(path(self, ".json"))
		if env then
			self.cache.env, self.cache.load_err = env, nil
			redraw = true
		else
			-- Read it again at the next poll, but log the error once.
			self.cache.monitor:retry(self.cache.env and self.cache.env.seq)
			if err ~= self.cache.load_err then
				rex.log("raptorpack: sidecar: " .. tostring(err))
			end
			self.cache.load_err = err
		end
	end
	if want_ensure then
		ensure(self)
	end
	-- The header's clock shows minutes.
	if redraw or os.date("%H:%M", view.clock()) ~= self.cache.minute then
		self:redraw()
	end
end

local function start(self)
	self.cache.started = true
	self.cache.monitor = snap.monitor.new()
	find_window(self)
	self.cache.locator = self:every(M.LOCATE, function()
		if not self.cache.window or not snap.read_seq(path(self, ".seq")) then
			find_window(self)
		end
	end)
	self.cache.poller = self:every(M.POLL, function()
		poll(self)
	end)
end

local function banner(self)
	return snap.banner(self.cache.env, self.cache.stale)
end

local function toggle_page(self, open)
	if open == nil then
		open = not self.cache.page
	end
	self.cache.page = open and {} or nil
	self:redraw()
end

local function fold(self, id)
	local folded = self.state.folded or {}
	folded[id] = not folded[id] or nil
	self.state.folded = folded
	self:redraw()
end

local function focus(self, agent)
	self:after(0, function()
		local ok, err = cli.run({ "focus", "--agent", agent })
		if not ok and not self.cache.closed then
			toast(self, err)
		end
	end)
end

local function switch(self, step)
	local list = tabs.list()
	if #list > 1 then
		local i = tabs.index(list, self.state.tab) + step
		self.state.tab = list[(i - 1) % #list + 1].id
		self.cache.page = nil
		self:redraw()
	end
end

local function rows(self, cols)
	local env = self.cache.env
	if self.cache.page then
		if cols < 1 then
			return {}
		end
		local out = settings_page.rows(self.cache.page, cols)
		table.insert(out, 1, view.header(view.data(env), cols))
		return out
	end
	local t = self.cache.toast
	return view.rows(env, cols, self.state.folded or {}, banner(self), t and t.text)
end

M.type = {
	name = M.flavor,
	title = "RaptorPack",
	draw = function(self, frame)
		if not self.cache.started then
			start(self)
		end
		local drawn = {}
		self.cache.width, self.cache.drawn = frame.width, drawn
		self.cache.minute = os.date("%H:%M", view.clock())
		local out = rows(self, frame.width)
		for y = 1, math.min(frame.height, #out) do
			drawn[y] = out[y]
			format.print_row(frame, y, out[y])
		end
		self.state.drawn_seq = self.cache.env and self.cache.env.seq
	end,
	close = function(self)
		self.cache.closed = true
		for _, key in ipairs({ "poller", "locator" }) do
			if self.cache[key] then
				self.cache[key]:stop()
				self.cache[key] = nil
			end
		end
	end,
	keys = {
		[","] = function(self)
			toggle_page(self)
		end,
		escape = function(self)
			toggle_page(self, false)
		end,
		tab = function(self)
			switch(self, 1)
		end,
	},
	on = {
		mouse = function(self, ev)
			if not ev or ev.kind ~= "press" or ev.button ~= "left" then
				return
			end
			-- The gear is the header's last cell; the one before it counts
			-- too, so it is easier to hit.
			if (self.cache.width or 0) >= 1 and ev.y == 1 and ev.x >= self.cache.width - 1 then
				toggle_page(self)
				return
			end
			local row = not self.cache.page and (self.cache.drawn or {})[ev.y]
			if row and row.box then
				fold(self, row.box)
			elseif row and row.agent then
				focus(self, row.agent)
			end
		end,
	},
	methods = {
		state = function(self)
			return {
				window = self.cache.window,
				seq = self.cache.monitor and self.cache.monitor.seq,
				banner = banner(self),
				drawn_seq = self.state.drawn_seq,
			}
		end,
	},
}

rex.block_type(M.type)

return M
