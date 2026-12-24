-- Reads the snapshot files the daemon writes under <state>/snap/: one
-- <window>.json envelope { schema, kind, seq, heartbeat, rex_link, data }
-- and one <window>.seq line "<seq> <heartbeat>\n" per window, and the
-- Dashboard's dashboard.json and dashboard.seq. Also what the blocks share:
-- the toast and `daemon --ensure`.
local M = {}

M.SCHEMA = 1
-- The blocks poll the .seq file every 0.2 s.
M.POLLS_PER_SECOND = 5
-- Polls without a heartbeat change before the daemon counts as gone.
M.STALE_POLLS = 25
-- Seconds between `daemon --ensure` runs while stale; the last one repeats.
M.BACKOFF = { 1, 2, 5, 30 }
-- The banner while the daemon is gone.
M.RECONNECTING = "reconnecting…"
-- Seconds a block's toast row shows.
M.TOAST = 4

--- The snapshot folder, as Go's paths.Snap.
function M.dir(getenv)
	local own = getenv("RAPTORPACK_HOME")
	if own and own ~= "" then
		return own .. "/state/snap"
	end
	return (getenv("HOME") or "") .. "/.local/state/raptorpack/snap"
end

--- A window id as a file name, as Go's snap.FileName: bytes outside
--- [A-Za-z0-9._-] become "_".
function M.file_name(window)
	return (tostring(window):gsub("[^A-Za-z0-9._-]", "_"))
end

--- The seq and heartbeat in a .seq file, or nil.
function M.read_seq(path)
	local f = io.open(path, "r")
	if not f then
		return nil
	end
	local line = f:read("*l")
	f:close()
	local seq, hb = (line or ""):match("^(%d+) (%d+)")
	if not seq then
		return nil
	end
	return tonumber(seq), tonumber(hb)
end

--- The envelope in a .json file, or nil and the error.
function M.load(path)
	local f, err = io.open(path, "r")
	if not f then
		return nil, err
	end
	local text = f:read("*a")
	f:close()
	local ok, env = pcall(rex.json.decode, text or "")
	if not ok then
		return nil, path .. ": " .. tostring(env)
	end
	if type(env) ~= "table" then
		return nil, path .. ": not a snapshot"
	end
	return env
end

M.monitor = {}
M.monitor.__index = M.monitor

function M.monitor.new()
	return setmetatable({ still = 0, step = 0, wait = 0 }, M.monitor)
end

--- One poll of the .seq file; seq and hb are nil when it's missing.
--- Returns changed (a new seq), stale (the heartbeat stopped) and
--- want_ensure (time to run `daemon --ensure`).
function M.monitor:poll(seq, hb)
	local changed = seq ~= nil and seq ~= self.seq
	if seq ~= nil then
		self.seq = seq
	end
	if hb ~= nil and hb ~= self.hb then
		self.hb, self.still, self.step, self.wait = hb, 0, 0, 0
	else
		self.still = self.still + 1
	end
	local stale = self.still >= M.STALE_POLLS
	local want_ensure = false
	if stale then
		self.wait = self.wait - 1
		if self.wait <= 0 then
			want_ensure = true
			self.step = math.min(self.step + 1, #M.BACKOFF)
			self.wait = M.BACKOFF[self.step] * M.POLLS_PER_SECOND
		end
	end
	return changed, stale, want_ensure
end

--- Makes the next poll count any seq but `seq` (nil for none) as new.
function M.monitor:retry(seq)
	self.seq = seq
end

--- The banner for envelope `env` (or nil), most important first.
function M.banner(env, stale)
	if env and env.schema ~= M.SCHEMA then
		return "RaptorPack updated: restart the plugin"
	elseif stale then
		return M.RECONNECTING
	elseif env and env.rex_link == false then
		return "Rex link down: run raptorpack doctor"
	end
	return nil
end

--- Shows `text` in block `self`'s toast row (self.cache.toast) for M.TOAST
--- seconds.
function M.toast(self, text)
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

--- Runs `daemon --ensure` for block `self` unless one runs; a failure toasts.
function M.ensure(self)
	if self.cache.ensuring then
		return
	end
	self.cache.ensuring = true
	self:after(0, function()
		-- Required here: cli.lua requires this module.
		local ok, err = require("extensions.raptorpack.cli").run({ "daemon", "--ensure" })
		self.cache.ensuring = nil
		if not ok and not self.cache.closed then
			M.toast(self, err)
		end
	end)
end

--- One poll of block `self`'s snapshot, at `path` without its extension (nil
--- before the window is known): sets self.cache.env and .stale, then calls
--- on_load() if given. Returns whether to redraw. `name` is for the log.
function M.poll(self, name, path, on_load)
	local cache = self.cache
	local seq, hb
	if path then
		seq, hb = M.read_seq(path .. ".seq")
	end
	local changed, stale, want_ensure = cache.monitor:poll(seq, hb)
	local redraw = stale ~= cache.stale
	cache.stale = stale
	if changed then
		local env, err = M.load(path .. ".json")
		if env then
			cache.env, cache.load_err = env, nil
			if on_load then
				on_load()
			end
			redraw = true
		else
			-- Read it again at the next poll, but log the error once.
			cache.monitor:retry(cache.env and cache.env.seq)
			if err ~= cache.load_err then
				rex.log("raptorpack: " .. name .. ": " .. tostring(err))
			end
			cache.load_err = err
		end
	end
	if want_ensure then
		M.ensure(self)
	end
	return redraw
end

return M
