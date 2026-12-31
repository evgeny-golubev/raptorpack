-- The Session tab's help: a page with every key and what a click does, and
-- the footer with the keys that work now.
local f = require("extensions.raptorpack.format")
local box_routines = require("extensions.raptorpack.box_routines")
local c = f.colours

local M = {}

-- Cells of the key column.
local KEYS = 12

local sections = {
	{
		"MOVE",
		c.aqua,
		{
			{ "↑ ↓", "Select an agent, a run, a question, a request or a routine" },
			{ "[ ]", "The box above or below" },
			{ "z", "Fold or unfold the box" },
			{ "PgUp PgDn", "Scroll a page" },
			{ "Home End", "Scroll to the top or bottom" },
		},
	},
	{
		"AGENTS",
		c.mint,
		{
			{ "Enter", "Go to the agent's pane, or show or hide the selected run" },
			{ "x", "Stop the selected run. Press it twice for a run in MEMBERS" },
			{ "A", "Switch Autopilot on or off for the selected Claude" },
		},
	},
	{
		"OPEN",
		c.yellow,
		{
			{ "Enter", "Answer the selected question or request" },
			{ "x", "Cancel the selected request" },
		},
	},
	{
		"ROUTINES",
		box_routines.colour,
		{
			{ "+", "Add a routine" },
			{ "Enter", "Open the selected routine's run" },
			{ "Space", "Switch it on or off" },
			{ "r", "Run it now" },
			{ "e", "Edit it" },
			{ "x", "Delete it, or skip its missed starts" },
		},
	},
	{
		"PANEL",
		c.blue,
		{
			{ "Tab", "The next tab", tabs = true },
			{ "Shift+Tab", "The previous tab", tabs = true },
			{ ",", "Settings" },
			{ "?", "This help" },
			{ "Esc", "Close help or settings" },
		},
	},
	{
		"CLICKS",
		c.grey,
		{
			{ "Box title", "Fold or unfold it" },
			{ "Agent", "Go to its pane" },
			{ "Run", "Show or hide it" },
			{ "Question", "Answer it" },
			{ "Request", "Answer it" },
			{ "Routine", "Select it, and again to open its run" },
			{ "Message", "Open or close it in CHAT" },
			{ "+ add", "Add a routine" },
			{ "Dashboard ↗", "Open the Agent Dashboard" },
			{ "⚙", "Settings" },
			{ "Tab's name", "Open the tab", tabs = true },
			{ "Wheel", "Scroll" },
		},
	},
}

--- The page's rows; the keys for tabs only when there are several `tabs`.
function M.rows(cols, tabs)
	local out = {}
	for _, s in ipairs(sections) do
		f.section(out, cols, s[2], s[1], {}, function(n)
			local rows = {}
			for _, item in ipairs(s[3]) do
				if tabs or not item.tabs then
					local key = f.pad({ { item[1], c.bold } }, KEYS)
					for _, row in ipairs(f.wrap(item[2], n, key, { { string.rep(" ", KEYS) } })) do
						rows[#rows + 1] = row
					end
				end
			end
			return rows
		end)
	end
	return out
end

--- The footer, `keys` after "? help" or what `first` says; the last ones go
--- when they don't fit.
function M.footer(cols, keys, first)
	local list = { first or "? help" }
	for _, key in ipairs(keys) do
		list[#list + 1] = key
	end
	while #list > 1 and rex.text.width(table.concat(list, " · ")) > cols do
		table.remove(list)
	end
	local row = f.clip({ { table.concat(list, " · "), c.dim } }, cols)
	row.help = true
	return row
end

return M
