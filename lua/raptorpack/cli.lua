-- Runs the `raptorpack` binary, the daemon's CLI.
local M = {}

M.TIMEOUT = 10

local function trim(s)
	return (tostring(s or ""):gsub("^%s+", ""):gsub("%s+$", ""))
end

--- The binary: $RAPTORPACK_BIN, else the path in <snapdir>/bin (the daemon
--- writes it at start), else raptorpack on the login PATH.
function M.bin(getenv, snapdir)
	local own = getenv("RAPTORPACK_BIN")
	if own and own ~= "" then
		return own
	end
	local f = io.open(snapdir .. "/bin", "r")
	if f then
		local path = trim(f:read("*a"))
		f:close()
		if path ~= "" then
			return path
		end
	end
	-- The plugin's PATH is the server's short one.
	local ok, path = pcall(rex.exec.login_path)
	for dir in (ok and path or ""):gmatch("[^:]+") do
		local exe = io.open(dir .. "/raptorpack", "r")
		if exe then
			exe:close()
			return dir .. "/raptorpack"
		end
	end
	return "raptorpack"
end

local function command(argv)
	local snap = require("extensions.raptorpack.snap")
	local full = { M.bin(os.getenv, snap.dir(os.getenv)) }
	for _, a in ipairs(argv) do
		full[#full + 1] = a
	end
	return full
end

--- Runs `raptorpack argv...` and waits. Returns true, or false and the error
--- text: its stderr, else "exit N".
function M.run(argv)
	local ok, h, err = pcall(rex.exec.start, command(argv), { cwd = "/" })
	if not ok then
		return false, tostring(h)
	end
	if not h then
		return false, tostring(err or "could not start raptorpack")
	end
	local r = h:wait(M.TIMEOUT)
	if not r or r.timed_out then
		pcall(h.kill, h)
		return false, "raptorpack " .. tostring(argv[1]) .. ": no answer in " .. M.TIMEOUT .. " s"
	end
	if r.ok then
		return true
	end
	local text = trim(r.stderr)
	return false, text ~= "" and text or "exit " .. tostring(r.code)
end

return M
