-- Runs the `raptorpack` binary, the daemon's CLI.
local M = {}

local snap = require("extensions.raptorpack.snap")

M.TIMEOUT = 10
-- `diff` waits up to 20 s for the daemon to read the diff.
M.DIFF_TIMEOUT = 22
-- The blocks' short calls, one daemon round trip each: capped at 3 s in Go,
-- `focus` at 5 s.
M.TALK_TIMEOUT = 5

local function trim(s)
	return (tostring(s or ""):gsub("^%s+", ""):gsub("%s+$", ""))
end

local function exists(path)
	local f = io.open(path, "r")
	if f then
		f:close()
	end
	return f ~= nil
end

--- The binary: $RAPTORPACK_BIN, else the path in <snapdir>/bin (the daemon
--- writes it at start) while that file exists, else raptorpack on the login
--- PATH.
function M.bin(getenv, snapdir)
	local own = getenv("RAPTORPACK_BIN")
	if own and own ~= "" then
		return own
	end
	local f = io.open(snapdir .. "/bin", "r")
	if f then
		local path = trim(f:read("*a"))
		f:close()
		if path ~= "" and exists(path) then
			return path
		end
	end
	-- The plugin's PATH is the server's short one.
	local ok, path = pcall(rex.exec.login_path)
	for dir in (ok and path or ""):gmatch("[^:]+") do
		if exists(dir .. "/raptorpack") then
			return dir .. "/raptorpack"
		end
	end
	return "raptorpack"
end

local function command(argv)
	local full = { M.bin(os.getenv, snap.dir(os.getenv)) }
	for _, a in ipairs(argv) do
		full[#full + 1] = a
	end
	return full
end

-- Runs `raptorpack argv...` and waits up to `timeout` s. Returns the result,
-- or nil and the error text.
local function exec(argv, timeout)
	local ok, h, err = pcall(rex.exec.start, command(argv), { cwd = "/" })
	if not ok then
		return nil, tostring(h)
	end
	if not h then
		return nil, tostring(err or "could not start raptorpack")
	end
	local r = h:wait(timeout)
	if not r or r.timed_out then
		pcall(h.kill, h)
		return nil, "raptorpack " .. tostring(argv[1]) .. ": no answer in " .. timeout .. " s"
	end
	if r.ok then
		return r
	end
	local text = trim(r.stderr)
	return nil, text ~= "" and text or "exit " .. tostring(r.code)
end

--- Runs `raptorpack argv...` and waits up to `opts.timeout` s (M.TIMEOUT).
--- Returns true, or false and the error text: its stderr, else "exit N".
function M.run(argv, opts)
	local r, err = exec(argv, (opts or {}).timeout or M.TIMEOUT)
	if not r then
		return false, err
	end
	return true
end

--- As M.run, but returns the decoded stdout, or nil and the error text.
function M.json(argv, opts)
	local r, err = exec(argv, (opts or {}).timeout or M.TIMEOUT)
	if not r then
		return nil, err
	end
	local ok, data = pcall(rex.json.decode, r.stdout or "")
	if not ok or type(data) ~= "table" then
		return nil, "bad JSON from raptorpack " .. tostring(argv[1])
	end
	return data
end

return M
