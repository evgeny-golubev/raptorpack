-- A block's `press` method: its keys as defaults that users can change with
-- rex.bind and rex.unbind, from Rex Server 1.1.0-preview.4 on. An older one
-- ignores `keys` here and calls the block type's own key handlers.
local M = {}

--- `list` has { key, title } pairs; `handlers` is the block type's `keys`.
function M.method(title, list, handlers)
	local keys = {}
	for i, k in ipairs(list) do
		keys[i] = { key = k[1], args = { key = k[1] }, title = k[2] }
	end
	return {
		title = title,
		-- Optional: preview.2 refuses the block type when a titled method needs one.
		args = { key = "string?" },
		keys = keys,
		run = function(self, args)
			local handler = handlers[args and args.key]
			if handler then
				handler(self)
			end
		end,
	}
end

return M
