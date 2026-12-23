-- The Session box's body: the selected agent's name and state, model, title
-- and branch, from a sidecar snapshot's member and data.

local M = {}

local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local c = f.colours
local plain = f.plain

--- The member's state in v3's words: "needs you", "working", "idle" or "?".
function M.state(m)
	if m.state == "blocked" or (tonumber(m.asked) or 0) > 0 then
		return "needs you"
	elseif m.state == "working" then
		return "working"
	elseif m.state == "idle" or m.state == "done" then
		return "idle"
	end
	return "?"
end

--- The rows of member `m` for n cells; `data` is the snapshot's data, about
--- the selected member. Each row has row.agent = the member's block.
function M.main(m, data, n)
	local colours = theme.of(m.agent)
	local accent = { fg = colours.accent }
	local shown = M.state(m)
	local style = shown == "needs you" and c.red or shown == "working" and accent or c.dim
	local name = plain(m.name or m.agent or "")
	if name == "" then
		name = "agent"
	end
	local rows = {
		f.spread({ { "● ", accent }, { name, c.bold } }, { { shown, style } }, n, true),
	}
	local model = plain(m.model or data.model or "")
	if model ~= "" then
		rows[#rows + 1] = { { model, c.dim } }
	end
	local title = plain(m.title or data.title or "")
	if title ~= "" then
		rows[#rows + 1] = { { title } }
	end
	local branch = plain(data.branch or "")
	if branch ~= "" then
		rows[#rows + 1] = { { "⎇ ", { fg = colours.clock } }, { branch } }
	end
	for _, row in ipairs(rows) do
		row.agent = m.block
	end
	return rows
end

return M
