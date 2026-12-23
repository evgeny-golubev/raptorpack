-- The plugin's entry: registers the sidecar block type and starts the daemon,
-- which opens the sidecars and writes their snapshots.
require("extensions.raptorpack.sidecar")
local cli = require("extensions.raptorpack.cli")

-- Not cli.start: a block plugin can't run a detached command. `daemon
-- --ensure` returns once the daemon answers, and the daemon runs in its own
-- session, so it outlives this command.
rex.after(0, function()
	local ok, err = cli.run({ "daemon", "--ensure" })
	if not ok then
		rex.log("raptorpack: could not start the daemon: " .. tostring(err))
	end
end)
rex.log("raptorpack: loaded")
