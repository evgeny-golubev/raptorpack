-- Runs a Tasks or Reminders tab's `raptorpack tasks …` calls, each in its own
-- task, never in the sidecar's run_cli queue: a `login` can wait minutes for
-- the browser and must not hold up select, focus or settings set. A tab
-- keeps one mark table: `busy` while a call runs, `asked` when the last one
-- started.
local cli = require("extensions.raptorpack.cli")

local M = {}

-- Seconds a busy mark lasts. Rex calls fail inside pcall, so a task that
-- errors can't clear it; an older mark no longer blocks.
M.STALE = 400
-- The time limit of `tasks login`, which waits for the browser's sign-in.
M.LOGIN_TIMEOUT = 330
-- Seconds between `list` calls while the tab shows.
M.EVERY = 60
M.now = os.time

--- The verb of a tasks argv: what follows "tasks" and "--reminders".
function M.verb(argv)
	return argv[2] == "--reminders" and argv[3] or argv[2]
end

--- The `list` argv of tab `id` ("tasks" or "reminders").
function M.list_argv(id)
	if id == "reminders" then
		return { "tasks", "--reminders", "list" }
	end
	return { "tasks", "list" }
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
		local opts = M.verb(argv) == "login" and { timeout = M.LOGIN_TIMEOUT } or nil
		local view, err = cli.json(argv, opts)
		if mark.token == token then
			mark.busy, mark.token = nil, nil
		end
		done(view, err)
	end)
	return true
end

return M
