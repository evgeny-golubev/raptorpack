-- The dev.raptorpack.pond block, labelled `Crabs`: the tab's agents and the
-- shown one's running subagents as crabs (pond_draw.lua), from the window
-- snapshot the daemon writes under <state>/snap/ (snap.lua). It has no
-- banners: without a fresh snapshot the pond is empty.
local snap = require("extensions.raptorpack.snap")
local cli = require("extensions.raptorpack.cli")
local format = require("extensions.raptorpack.format")
local view = require("extensions.raptorpack.view")
local pond_draw = require("extensions.raptorpack.pond_draw")
local sidecar = require("extensions.raptorpack.sidecar")

local M = {}

M.flavor = "dev.raptorpack.pond"
M.POLL = 1 / snap.POLLS_PER_SECOND
-- Seconds between animation steps.
M.STEP = 0.25
-- Seconds between window lookups while the window has no snapshot file.
M.LOCATE = 2

local function path(self, ext)
	return snap.dir(os.getenv) .. "/" .. snap.file_name(self.cache.window) .. ext
end

local function find_window(self)
	self:after(0, function()
		if self.cache.closed then
			return
		end
		local _, window = sidecar.locate(self.id)
		self.cache.window = window or self.cache.window
	end)
end

--- The snapshot's data, or nil without one, with another schema or when stale.
local function data(self)
	local env = self.cache.env
	if self.cache.stale or not env or env.schema ~= snap.SCHEMA or type(env.data) ~= "table" then
		return nil
	end
	return env.data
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
				rex.log("raptorpack: pond: " .. tostring(err))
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

local function stop(self, key)
	if self.cache[key] then
		self.cache[key]:stop()
		self.cache[key] = nil
	end
end

-- A block draws only while it has a size, so a step with no draw since the
-- last one stops the animation; the next draw starts it again.
local function animate(self)
	self.cache.ticker = self:every(M.STEP, function()
		if not self.cache.drawn then
			stop(self, "ticker")
			return
		end
		self.cache.drawn = false
		self.cache.tick = (self.cache.tick or 0) + 1
		self:redraw()
	end)
end

local function focus(self, agent)
	if self.cache.focusing then
		return
	end
	self.cache.focusing = true
	self:after(0, function()
		local ok, err = cli.run({ "focus", "--agent", agent }, { timeout = cli.TALK_TIMEOUT })
		self.cache.focusing = nil
		if not ok and not self.cache.closed then
			snap.toast(self, err)
		end
	end)
end

M.type = {
	name = M.flavor,
	title = "Crabs",
	draw = function(self, frame)
		if self.cache.closed then
			return
		end
		if not self.cache.started then
			start(self)
		end
		self.cache.drawn = true
		if not self.cache.ticker then
			animate(self)
		end
		self.cache.drawn_seq = self.cache.env and self.cache.env.seq
		local rows
		rows, self.cache.hits =
			pond_draw.draw(data(self), frame.width, frame.height, self.cache.tick or 0, view.clock())
		local toast = self.cache.toast and format.plain(self.cache.toast.text) or ""
		if toast ~= "" and rows[1] then
			rows[1] = format.fit({ { "! " .. toast, format.colours.red } }, frame.width)
		end
		for y, row in ipairs(rows) do
			format.print_row(frame, y, row)
		end
	end,
	close = function(self)
		self.cache.closed = true
		for _, key in ipairs({ "poller", "locator", "ticker" }) do
			stop(self, key)
		end
	end,
	on = {
		mouse = function(self, ev)
			if not ev or ev.kind ~= "press" or ev.button ~= "left" then
				return
			end
			local agent = pond_draw.block_at(self.cache.hits or {}, ev.x, ev.y)
			if agent then
				focus(self, agent)
			end
		end,
	},
	methods = {
		state = function(self)
			return {
				window = self.cache.window,
				seq = self.cache.monitor and self.cache.monitor.seq,
				drawn_seq = self.cache.drawn_seq,
			}
		end,
	},
}

rex.block_type(M.type)

return M
