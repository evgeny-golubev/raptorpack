-- A block's `press` method: its keys as actions, whose keys users can change
-- with rex.bind and rex.unbind.
-- And which row a click means.
local M = {}

-- Seconds in which a second click makes a double click.
M.DOUBLE_CLICK = 0.5

-- What a key is called in the name of its action.
local words = {
	[","] = "comma",
	["?"] = "question",
	["+"] = "plus",
	["["] = "left_bracket",
	["]"] = "right_bracket",
	["/"] = "slash",
	["shift+tab"] = "shift_tab",
}

--- `list` has { key, title, another key for it }; `handlers` has a function for
--- each first key.
--- Each key is an action, named `prefix` and the key, such as sidecar_key_tab.
function M.method(prefix, title, list, handlers)
	local actions = {}
	for _, k in ipairs(list) do
		local key = k[1]
		local word = words[key] or key:match("^%u$") and "shift_" .. key:lower() or key
		actions[prefix .. "_key_" .. word] = { title = k[2], args = { key = key }, keys = { key, k[3] } }
	end
	return {
		title = title,
		args = { key = "string?" },
		actions = actions,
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
