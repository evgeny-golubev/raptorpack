-- The routines' palette actions, defined when actions.lua loads this file. The
-- daemon opens the float that asks (routine_form.lua).
local cli = require("extensions.raptorpack.cli")
local session = require("extensions.raptorpack.session")

for _, action in ipairs({
	{
		ask = "add",
		name = "raptorpack_routine_add",
		title = "RaptorPack: Add Routine…",
		about = "Saves a task for an agent, which starts on a schedule or by hand.",
	},
	{
		ask = "edit",
		name = "raptorpack_routine_edit",
		title = "RaptorPack: Edit Routine…",
		about = "Changes a routine.",
	},
	{
		ask = "run",
		name = "raptorpack_routine_run",
		title = "RaptorPack: Run Routine…",
		about = "Starts a routine now, also one that is off.",
	},
	{
		ask = "delete",
		name = "raptorpack_routine_delete",
		title = "RaptorPack: Delete Routine…",
		about = "Deletes a routine with its runs.",
	},
	{
		ask = "missed",
		name = "raptorpack_routines_missed",
		title = "RaptorPack: Missed Routines",
		about = "Runs or skips the starts that were missed while the Mac slept or Rex was closed.",
	},
}) do
	rex.action({
		name = action.name,
		title = action.title,
		description = action.about,
		category = "RaptorPack",
		run = function(ctx)
			local ok, err = cli.run({ "routine", "ask", action.ask, "--block", session.pane(ctx) })
			if not ok then
				local line = err:match("[^\n]+")
				error(line:match("^raptorpack routine %l+: (.+)$") or line, 0)
			end
		end,
	})
end
