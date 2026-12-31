-- The plugin's entry: registers the block types, brings programs back after a
-- restart of Rex, and starts the daemon, which opens the blocks and writes
-- their snapshots.
require("extensions.raptorpack.sidecar")
require("extensions.raptorpack.dashboard")
require("extensions.raptorpack.pond")
require("extensions.raptorpack.routine_form")
require("extensions.raptorpack.question_form")
require("extensions.raptorpack.resume")
local cli = require("extensions.raptorpack.cli")
local snap = require("extensions.raptorpack.snap")
local version = require("extensions.raptorpack.version")

-- `raptorpack doctor` compares this version with the binary's.
local function save_version()
	local path = snap.dir(os.getenv):gsub("snap$", "") .. "plugin.loaded"
	local tmp = path .. ".tmp"
	local f, err = io.open(tmp, "w")
	if not f then
		return false, err
	end
	local ok, write_err = f:write(version)
	local closed, close_err = f:close()
	if not (ok and closed) then
		return false, write_err or close_err
	end
	return os.rename(tmp, path)
end

local saved, save_err = save_version()
if not saved then
	rex.log("raptorpack: could not save plugin.loaded: " .. tostring(save_err))
end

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
