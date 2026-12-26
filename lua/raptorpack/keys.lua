-- A block's `press` method: its keys as defaults that users can change with
-- rex.bind and rex.unbind, from Rex Server 1.1.0-preview.4 on. An older one
-- ignores `keys` here and calls the block type's own key handlers.
-- And which row a click means.
local M = {}

-- Seconds in which a second click makes a double click.
M.DOUBLE_CLICK = 0.5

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

--- The row that a click at `x`, `y` means, of the drawn `rows`: in a double
--- click the first click's, which may have moved since. A key, the wheel or a
--- click on the bar in between has to clear self.cache.click.
function M.clicked_row(self, rows, x, y)
	local last = self.cache.click
	-- The mouse may move a cell between the two.
	if last and last.y == y and math.abs(last.x - x) <= 1 then
		return last.row
	end
	local click = { x = x, y = y, row = (rows or {})[y] }
	self.cache.click = click
	self:after(M.DOUBLE_CLICK, function()
		if self.cache.click == click then
			self.cache.click = nil
		end
	end)
	return click.row
end

return M
