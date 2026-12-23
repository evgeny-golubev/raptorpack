-- The sidecar's rows from a snapshot envelope (snap.lua). A row is a list of
-- spans { text, style } (format.lua), at most `cols` cells wide.

local M = {}

local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local box_main = require("extensions.raptorpack.box_main")
local snap = require("extensions.raptorpack.snap")
local c = f.colours
local plain = f.plain

--- Seconds since 1970; RAPTORPACK_TEST_CLOCK fixes it for tests.
function M.clock()
	return tonumber(os.getenv("RAPTORPACK_TEST_CLOCK")) or os.time()
end

--- The settings button, last on the header row.
M.gear = "⚙"

--- The header's name: the base name of the repository or worktree, else the
--- tab's name, else RaptorPack.
local function place(data)
	for _, key in ipairs({ "repo", "worktree" }) do
		local name = plain(tostring(data[key] or ""):match("([^/]+)/*$") or "")
		if name ~= "" then
			return name
		end
	end
	local tab = plain(data.tab or "")
	return tab ~= "" and tab or "RaptorPack"
end

--- The clock row: the clock and the place, then the gear.
function M.header(data, cols)
	local left = {
		{ "◷ ", c.blue },
		{ os.date("%H:%M", M.clock()), c.bold },
		{ "  " },
		{ place(data), c.bold },
	}
	return f.spread(left, { { M.gear, c.aqua } }, cols, true)
end

--- The member the snapshot is about: the selected one, else the first.
local function selected(data)
	local members = data.members or {}
	for _, m in ipairs(members) do
		if m.block == data.selected then
			return m
		end
	end
	return members[1]
end

--- The data of envelope `env`, or {}. Data of another schema may not have the
--- shape this code reads.
function M.data(env)
	return env and env.schema == snap.SCHEMA and type(env.data) == "table" and env.data or {}
end

--- The rows of envelope `env` (nil before the first snapshot). `folded` maps
--- box ids to true; `banner` (snap.banner) and `toast` are texts or nil.
--- Rows about an agent have row.agent = its block.
function M.rows(env, cols, folded, banner, toast)
	if cols < 1 then
		return {}
	end
	local data = M.data(env)
	local out = { M.header(data, cols) }
	if banner then
		local colour = banner == snap.RECONNECTING and c.yellow or c.red
		out[#out + 1] = f.fit({ { banner, colour } }, cols)
	end
	for _, text in ipairs({ toast or "", data.error or "" }) do
		if plain(text) ~= "" then
			out[#out + 1] = f.fit({ { "! " .. plain(text), c.red } }, cols)
		end
	end
	local m = selected(data)
	if not m then
		out[#out + 1] = {}
		out[#out + 1] = f.fit({ { "No agents in this tab", c.dim } }, cols)
		return out
	end
	local body
	local start = #out
	f.section(out, cols, { fg = theme.of(m.agent).accent }, "SESSION", {}, function(n)
		body = box_main.main(m, data, n)
		return body
	end, f.box_state("session", folded))
	-- The section copies the body's rows without their fields; its blank row
	-- and title come first.
	for i, row in ipairs(body or {}) do
		out[start + 2 + i].agent = row.agent
	end
	return out
end

return M
