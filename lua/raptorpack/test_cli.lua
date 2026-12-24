-- Run: sh tools/test-server.sh (a throwaway Rex Server).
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

-- A new folder is both the login PATH folder and the snap folder.
local tmp = assert(real.exec({ "/usr/bin/mktemp", "-d" }), "mktemp")
assert(tmp.ok, "mktemp: " .. tostring(tmp.stderr))
tmp = tmp.stdout:gsub("%s+$", "")
local login, snapdir = tmp, tmp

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
	write(snapdir .. "/old", "")
	write(snapdir .. "/bin", snapdir .. "/old\n")
	local env = { RAPTORPACK_BIN = "/env/raptorpack" }
	local function getenv(name)
		return env[name]
	end
	fake("/nowhere:" .. login)
	equal(cli.bin(getenv, snapdir), "/env/raptorpack", "env first")
	env.RAPTORPACK_BIN = ""
	equal(cli.bin(getenv, snapdir), snapdir .. "/old", "snap/bin next")
	os.remove(snapdir .. "/old")
	equal(cli.bin(getenv, snapdir), login .. "/raptorpack", "login PATH when snap/bin's file is gone")
	os.remove(snapdir .. "/bin")
	equal(cli.bin(getenv, snapdir), login .. "/raptorpack", "login PATH last")
	fake("/nowhere")
	equal(cli.bin(getenv, snapdir), "raptorpack", "not found")
	os.remove(login .. "/raptorpack")
end

-- cli.run finds the binary as the plugin does: through the real snap/bin
-- when it names a file, else in `login`.
local function with_bin(f)
	write(login .. "/raptorpack", "")
	fake(login)
	local snap = package.loaded["extensions.raptorpack.snap"]
	f(cli.bin(os.getenv, snap.dir(os.getenv)))
	os.remove(login .. "/raptorpack")
end

function tests.run_start_error()
	with_bin(function()
		handle = "no such file"
		local ok, err = cli.run({ "daemon", "--ensure" })
		equal(ok, false, "failed")
		equal(err:find("no such file", 1, true) ~= nil, true, "error text: " .. tostring(err))
	end)
end

local function run_with(result)
	local killed = false
	handle = {
		wait = function(_, timeout)
			equal(timeout, killed and 0.5 or cli.TIMEOUT, "wait timeout")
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
		equal(started[1].opts.cwd, "/", "cwd")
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

local function json_with(result, opts)
	local waited
	handle = {
		wait = function(_, timeout)
			waited = waited or timeout
			return result
		end,
		kill = function() end,
	}
	local data, err = cli.json({ "tasks", "--reminders", "list" }, opts)
	return data, err, waited
end

function tests.json()
	with_bin(function(bin)
		local data, err, waited =
			json_with({ ok = true, code = 0, stdout = '{"problem":"","coming":[1,2]}', stderr = "" })
		equal(err, nil, "no error")
		equal(data.problem, "", "decoded")
		equal(#data.coming, 2, "decoded list")
		equal(waited, cli.TIMEOUT, "default timeout")
		equal(table.concat(started[1].argv, " "), bin .. " tasks --reminders list", "argv")
		data, err = json_with({ ok = true, code = 0, stdout = "not json", stderr = "" })
		equal(data, nil, "bad JSON")
		equal(err, "bad JSON from raptorpack tasks", "bad JSON text")
		data, err = json_with({ ok = true, code = 0, stdout = "", stderr = "" })
		equal(err, "bad JSON from raptorpack tasks", "empty stdout")
		data, err = json_with({ ok = false, code = 1, stdout = "", stderr = "raptorpack: tasks: offline\n" })
		equal(data, nil, "exit 1")
		equal(err, "raptorpack: tasks: offline", "stderr text")
		data, err = json_with({ ok = false, code = 1, stdout = "", stderr = "" })
		equal(err, "exit 1", "exit code without stderr")
		data, err, waited = json_with({ timed_out = true }, { timeout = 330 })
		equal(waited, 330, "own timeout")
		equal(err, "raptorpack tasks: no answer in 330 s", "timeout text")
	end)
end

function tests.json_codes()
	with_bin(function()
		for _, code in ipairs({ 3, 4 }) do
			local result = { ok = false, code = code, stdout = '{"id":"pi-1"}', stderr = "raptorpack: not done\n" }
			local data, err = json_with(result, { codes = { 3, 4 } })
			equal(err, nil, "allowed exit " .. code)
			equal(data.id, "pi-1", "the answer of exit " .. code)
			data, err = json_with(result)
			equal(data, nil, "exit " .. code .. " not allowed")
			equal(err, "raptorpack: not done", "stderr text of exit " .. code)
		end
		local data, err = json_with({ ok = false, code = 1, stdout = "{}", stderr = "" }, { codes = { 3, 4 } })
		equal(data, nil, "exit 1 isn't in the list")
		equal(err, "exit 1", "exit 1's text")
	end)
end

function tests.line()
	with_bin(function(bin)
		local waited
		local function line_with(result, opts)
			waited = nil
			handle = {
				wait = function(_, timeout)
					waited = waited or timeout
					return result
				end,
				kill = function() end,
			}
			return cli.line({ "sidecar", "auto-show" }, opts)
		end
		equal(line_with({ ok = true, code = 0, stdout = "on\nmore\n", stderr = "" }), "on", "the first line")
		equal(waited, cli.TIMEOUT, "default timeout")
		equal(table.concat(started[1].argv, " "), bin .. " sidecar auto-show", "argv")
		equal(line_with({ ok = true, code = 0, stdout = "", stderr = "" }), "", "no output")
		local out, err = line_with({ ok = false, code = 1, stdout = "on\n", stderr = "raptorpack: offline\n" })
		equal(out, nil, "exit 1")
		equal(err, "raptorpack: offline", "stderr text")
		out, err = line_with({ timed_out = true }, { timeout = cli.ACTION_TIMEOUT })
		equal(out, nil, "timed out")
		equal(waited, 25, "an action's limit, below Rex's 30 s")
		equal(err, "raptorpack sidecar: no answer in 25 s", "timeout text")
	end)
end

-- What Rex really has of a program that it stops waiting for.
function tests.timeout_keeps_stderr()
	with_bin(function()
		handle = assert(real.exec.start({ "/bin/sh", "-c", "echo 'pi-1: running' >&2; exec /bin/sleep 20" }))
		local ok, err = cli.run({ "hub", "run" }, { timeout = 1 })
		equal(ok, false, "timed out")
		equal(err, "raptorpack hub: no answer in 1 s\npi-1: running", "timeout text")
	end)
end

function tests.run_timeout()
	with_bin(function()
		local waited
		handle = {
			wait = function(_, timeout)
				waited = timeout
				return { ok = true, code = 0, stdout = "", stderr = "" }
			end,
		}
		equal(cli.run({ "focus" }, { timeout = 3 }), true, "ok")
		equal(waited, 3, "own timeout")
		equal(cli.TALK_TIMEOUT, 5, "talk limit above Go's 3 s")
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
real.exec({ "/bin/rm", "-rf", tmp })
assert(ok, err)
print("test_cli: " .. #names .. " passed")
