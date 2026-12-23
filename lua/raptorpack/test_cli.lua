-- Run: rex do lua/raptorpack/test_cli.lua (tools/test-server.sh does).
local real = rex
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
package.loaded["extensions.raptorpack.snap"] = dofile(dir .. "snap.lua")
local cli = dofile(dir .. "cli.lua")

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local function write(path, text)
	local f = assert(io.open(path, "w"))
	f:write(text)
	f:close()
end

local home = os.getenv("HOME")
-- The test HOME is both the login PATH folder and the snap folder.
local login, snapdir = home, home

-- A rex whose exec.start records its calls and returns `handle`, and whose
-- login PATH is `path`.
local started, handle
local function fake(path)
	started = {}
	rex = setmetatable({
		exec = {
			login_path = function()
				return path
			end,
			start = function(argv, opts)
				started[#started + 1] = { argv = argv, opts = opts }
				if type(handle) == "string" then
					error(handle)
				end
				return handle
			end,
		},
	}, { __index = real })
end

local tests = {}

function tests.bin_order()
	write(login .. "/raptorpack", "")
	write(snapdir .. "/bin", "/snap/raptorpack\n")
	local env = { RAPTORPACK_BIN = "/env/raptorpack" }
	local function getenv(name)
		return env[name]
	end
	fake("/nowhere:" .. login)
	equal(cli.bin(getenv, snapdir), "/env/raptorpack", "env first")
	env.RAPTORPACK_BIN = ""
	equal(cli.bin(getenv, snapdir), "/snap/raptorpack", "snap/bin next")
	os.remove(snapdir .. "/bin")
	equal(cli.bin(getenv, snapdir), login .. "/raptorpack", "login PATH last")
	fake("/nowhere")
	equal(cli.bin(getenv, snapdir), "raptorpack", "not found")
	os.remove(login .. "/raptorpack")
end

local function with_bin(f)
	write(login .. "/raptorpack", "")
	fake(login)
	f(login .. "/raptorpack")
	os.remove(login .. "/raptorpack")
end

function tests.start_detaches()
	with_bin(function(bin)
		handle = {}
		equal(cli.start({ "focus", "--agent", "block:7" }), true, "started")
		equal(#started, 1, "calls")
		local argv = started[1].argv
		equal(table.concat(argv, " "), bin .. " focus --agent block:7", "argv")
		equal(started[1].opts.detach, true, "detach")
		equal(started[1].opts.cwd, "/", "cwd")
	end)
end

function tests.start_error()
	with_bin(function()
		handle = "no such file"
		local ok, err = cli.start({ "daemon", "--ensure" })
		equal(ok, false, "failed")
		equal(err:find("no such file", 1, true) ~= nil, true, "error text: " .. tostring(err))
	end)
end

local function run_with(result)
	local killed = false
	handle = {
		wait = function(_, timeout)
			equal(timeout, cli.TIMEOUT, "wait timeout")
			return result
		end,
		kill = function()
			killed = true
		end,
	}
	local ok, err = cli.run({ "focus", "--agent", "block:1" })
	return ok, err, killed
end

function tests.run_errors()
	with_bin(function(bin)
		equal(run_with({ ok = true, code = 0, stdout = "", stderr = "" }), true, "ok")
		equal(table.concat(started[1].argv, " "), bin .. " focus --agent block:1", "argv")
		equal(started[1].opts.detach, nil, "run waits")
		local ok, err = run_with({ ok = false, code = 1, stdout = "", stderr = "raptorpack: no agent block:1\n" })
		equal(ok, false, "stderr fails")
		equal(err, "raptorpack: no agent block:1", "stderr text")
		ok, err = run_with({ ok = false, code = 3, stdout = "out", stderr = "  " })
		equal(err, "exit 3", "exit code without stderr")
		local killed
		ok, err, killed = run_with({ timed_out = true })
		equal(err, "raptorpack focus: no answer in 10 s", "timeout text")
		equal(killed, true, "killed after a timeout")
		ok, err, killed = run_with(nil)
		equal(ok, false, "no result")
		equal(killed, true, "killed without a result")
	end)
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
local ok, err = pcall(function()
	for _, name in ipairs(names) do
		tests[name]()
	end
end)
rex = real
os.remove(login .. "/raptorpack")
os.remove(snapdir .. "/bin")
assert(ok, err)
print("test_cli: " .. #names .. " passed")
