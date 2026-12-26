-- The routines' palette actions, defined when actions.lua loads this file.

-- Below the 10 minutes that the daemon waits, so that it still gets the reason.
local PICK_TIMEOUT = 590

-- The daemon performs it with its list. Rex has no way to keep an action out of the
-- palette, so a person can pick it there, without a list.
rex.action({
	name = "raptorpack_routines_missed",
	title = "RaptorPack: Missed Routines",
	description = "RaptorPack asks this by itself when routines missed their start.",
	category = "RaptorPack",
	args = { items = "array" },
	run = function(_, args)
		if not (args and args.items) then
			error("RaptorPack asks this by itself when routines missed their start", 0)
		end
		local choice, reason, detail = rex.ui.pick({
			title = "Missed routines",
			items = args.items,
			timeout = PICK_TIMEOUT,
		})
		if choice == nil then
			return { reason = reason, detail = detail }
		end
		return { choice = choice }
	end,
})
