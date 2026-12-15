-- Installed by `raptorpack setup`, and loaded by the marked block in init.lua.
local M = {}

-- Into raptorpack's own log, since rex.log does nothing while a config loads.
local function log_error(message, err)
	local state = (os.getenv("HOME") or "") .. "/.local/state/raptorpack"
	local own = os.getenv("RAPTORPACK_HOME")
	if own and own ~= "" then
		state = own .. "/state"
	end
	local file = io.open(state .. "/raptorpack.log", "a")
	if file then
		local detail = tostring(err):gsub("%s+", " ")
		file:write(string.format("%s level=ERROR msg=%q err=%q\n", os.date("!time=%Y-%m-%dT%H:%M:%SZ"), message, detail))
		file:close()
	end
end

--- Starts the daemon. When one already runs, the new one exits by itself.
function M.setup(options)
	local started, err = rex.exec.start({ options.bin, "daemon" }, { cwd = "/", detach = true, stdout = false, stderr = false })
	if not started then
		log_error("the daemon can't be started", err)
	end
end

return M
