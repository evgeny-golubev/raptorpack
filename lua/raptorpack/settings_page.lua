-- The sidecar's Settings page; its items come in a later update.

local M = {}

local f = require("extensions.raptorpack.format")
local c = f.colours

--- The page's rows under the header. `page` is the sidecar's page state.
function M.rows(_, cols)
	local out = {}
	f.section(out, cols, c.aqua, "SETTINGS", {}, function()
		return { { { "Settings arrive in a later update", c.dim } } }
	end)
	return out
end

--- The item at a row of M.rows: none yet.
function M.item_at()
	return nil
end

return M
