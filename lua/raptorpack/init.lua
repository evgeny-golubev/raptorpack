-- The plugin's entry: registers the block types, brings programs back after a
-- restart of Rex, and starts the daemon, which opens the blocks and writes
-- their snapshots.
require("extensions.raptorpack.sidecar")
require("extensions.raptorpack.dashboard")
require("extensions.raptorpack.pond")
require("extensions.raptorpack.resume")
local cli = require("extensions.raptorpack.cli")

-- A block plugin can't run a detached command. `daemon --ensure` returns
-- once the daemon answers, and the daemon runs in its own session, so it
-- outlives this command.
rex.after(0, function()
	local ok, err = cli.run({ "daemon", "--ensure" })
	if not ok then
		rex.log("raptorpack: could not start the daemon: " .. tostring(err))
	end
end)
rex.log("raptorpack: loaded")
