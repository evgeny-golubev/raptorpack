-- The CHAT box of the Session tab, from a sidecar snapshot's data.talk: the
-- tab's conversation, the newest line last. Go has built the lines already
-- (order, replies, states, the cap, masking, one-line texts).
--
-- talk = {
--   chat    { post, reply, from, to, asked, state, at, text }
--   earlier lines left out of chat
--   error   why the conversation can't be read
-- }

local M = {}

local f = require("extensions.raptorpack.format")
local c = f.colours
local gold = { fg = 221 }
local teal = { fg = 73 }

M.name_max = 24 -- columns, as Go's ChatName
local chat_text = 12 -- columns a question needs beside the names

local function name(s)
	return f.fit({ { tostring(s or ""), c.bold } }, M.name_max)[1]
end

--- A request state's colour.
local function state_style(state)
	if state == "held" or state == "away" then
		return c.yellow
	elseif state == "failed" or state == "expired" then
		return c.red
	end
	return c.dim
end

local function row_of(l, n)
	local at = { { os.date("%H:%M", tonumber(l.at) or 0), c.dim } }
	if l.state then
		at = f.concat({ { l.state, state_style(l.state) }, { " " } }, at)
	end
	local room = n - f.width(at) - 1
	local from = name(l.from)
	local row
	if l.reply then
		row = { { "  ↳ ", c.dim }, from }
	elseif (tonumber(l.asked) or 0) == 0 then
		row = { { "● ", c.grey }, from, { " → all", c.dim } }
	else
		row = { { "● ", gold }, from, { " → ", c.dim } }
		local to = { l.to or "", c.dim }
		if l.asked > 1 and room - f.width(row) - rex.text.width(to[1]) < chat_text then
			to = { l.asked .. " agents", c.dim }
		end
		row[#row + 1] = to
	end
	local left = room - f.width(row)
	if l.text and l.text ~= "" and left > 4 then
		row = f.concat(row, { { "  " } }, f.clip({ { l.text } }, left - 2))
	end
	return f.concat(f.pad(row, room, true), { { " " } }, at)
end

--- The CHAT box, foldable as "chat"; no rows without lines or an error.
function M.chat(talk, cols, folded, focus)
	local lines = talk and talk.chat or {}
	local err = talk and talk.error or ""
	if #lines == 0 and err == "" then
		return {}
	end
	local right = {}
	if (tonumber(talk.earlier) or 0) > 0 then
		right = { { "+" .. talk.earlier .. " earlier", c.dim } }
	end
	local out = {}
	f.section(out, cols, teal, "CHAT", right, function(n)
		local body = {}
		if err ~= "" then
			body = f.wrap(err, n, { { "✗ ", c.red } }, { { "  " } })
		end
		for _, l in ipairs(lines) do
			body[#body + 1] = row_of(l, n)
		end
		return body
	end, f.box_state("chat", folded, focus))
	return out
end

return M
