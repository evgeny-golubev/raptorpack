-- The session of Rex that an action runs in.
local M = {}

--- The action's session as Rex has it now.
function M.view(ctx)
	local answer, err = rex.session.view({ session_id = ctx.session_id })
	if not answer then
		error("raptorpack: " .. tostring(err), 0)
	end
	return answer.view or answer
end

--- The action's pane, else a pane of tab `tab` or of the active tab. A tiled one,
--- so that it's never the Dashboard's own float.
function M.pane(ctx, tab)
	if not tab and ctx.block_id then
		return ctx.block_id
	end
	local view = M.view(ctx)
	tab = tab or view.active_window_id
	for _, window in ipairs(view.windows or {}) do
		for _, layer in ipairs(window.window_id == tab and window.layers or {}) do
			local first = (layer.blocks or {})[1]
			if first and layer.kind == "tiled" then
				return first.block_id
			end
		end
	end
	error("raptorpack: no tab " .. (tab and tab .. " " or "") .. "to open in", 0)
end

return M
