-- The steps of adding or editing a prompt, as routine_steps.lua has those of a
-- routine for routine_form.lua.
local routine_steps = require("extensions.raptorpack.routine_steps")

local M = { shown = routine_steps.shown }

local function blank(why)
	return function(text)
		return not text:find("%S") and why
	end
end

local steps = {
	{ id = "title", label = "Title", hint = "Such as Review my changes", check = blank("give a title") },
	{
		id = "text",
		label = "Prompt",
		kind = "lines",
		hint = "What the agent gets. Shift+Enter starts a new line",
		check = blank("write the prompt"),
	},
}

function M.list()
	return steps
end

function M.find(id)
	for _, step in ipairs(steps) do
		if step.id == id then
			return step
		end
	end
end

--- The answers that prompt `p` stands for.
function M.values(p)
	return { title = p.title, text = p.text }
end

-- A lone - would mean standard input.
local function words(text)
	return text == "-" and " -" or text
end

function M.add_argv(values)
	return { "prompts", "add", "--", values.title, words(values.text) }
end

--- Changes prompt `id`, or nil when nothing differs from `before`.
function M.edit_argv(id, before, values)
	if values.title == before.title and values.text == before.text then
		return nil
	end
	return { "prompts", "edit", "--title", values.title, "--text", words(values.text), "--", id }
end

return M
