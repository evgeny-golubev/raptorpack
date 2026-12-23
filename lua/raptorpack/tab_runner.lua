-- Runs a Tasks or Reminders tab's `raptorpack tasks …` calls, each in its own
-- task, never in the sidecar's run_cli queue. The block handles no keys and
-- draws nothing while a task waits on a command, and neither a handle's
-- wait(0) from a later task (the process ends with the task that started it)
-- nor rex.sleep lets it go on, so calls stay short: the tab lists with `list
-- --cached`, which prints the saved view at once and refreshes it in the
-- background, and signs in with `login --detach`, which returns at once. Add
-- and done make one change, which Go limits to 8 s, inside cli.TIMEOUT. A
-- tab keeps one mark table: `busy` while a call runs, `asked` when the last
-- one started.
local cli = require("extensions.raptorpack.cli")

local M = {}

-- Seconds a busy mark lasts. Rex calls fail inside pcall, so a task that
-- errors can't clear it; an older mark no longer blocks.
M.STALE = 60
-- The time limit of `tasks list`; other calls get cli.TIMEOUT.
M.LIST_TIMEOUT = 5
-- Seconds between `list --cached` calls while the tab shows.
M.EVERY = 5
M.now = os.time

--- The verb of a tasks argv: what follows "tasks" and "--reminders".
function M.verb(argv)
	return argv[2] == "--reminders" and argv[3] or argv[2]
end

--- True when the tab's last call started M.EVERY s ago or more, or never.
function M.due(mark)
	return not mark.asked or M.now() - mark.asked >= M.EVERY
end

--- Starts `argv` in a task made with after(0, fn), unless a call of `mark`
--- runs. done(view, err) gets the decoded JSON, or nil and the error text.
--- Returns true when the call started.
function M.start(mark, after, argv, done)
	local now = M.now()
	if mark.busy and now - mark.busy < M.STALE then
		return false
	end
	-- A stale call that ends late must not clear the mark of the next one.
	local token = {}
	mark.busy, mark.token, mark.asked = now, token, now
	after(0, function()
		local opts = M.verb(argv) == "list" and { timeout = M.LIST_TIMEOUT } or nil
		local view, err = cli.json(argv, opts)
		if mark.token == token then
			mark.busy, mark.token = nil, nil
		end
		done(view, err)
	end)
	return true
end

return M
