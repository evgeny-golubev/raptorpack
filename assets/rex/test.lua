-- Run: make check-lua
-- It runs in the real Rex, so everything that could start a program or write a
-- file is replaced first.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)") or "./"
local M = dofile(dir .. "raptorpack.lua")

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local real_rex, real_getenv, real_open = rex, os.getenv, io.open
local real_execute, real_popen = os.execute, io.popen

local starts, opened, written, closed = {}, {}, {}, 0
local env, start_error, no_folder = {}, nil, false

local function forbidden(name)
	return function()
		error(name .. " was called", 2)
	end
end

local ok, err = pcall(function()
	-- Any other use of rex is an error, as only these fields exist.
	rex = {
		exec = setmetatable({
			start = function(argv, options)
				starts[#starts + 1] = { argv = argv, options = options }
				if start_error then
					return nil, start_error
				end
				return { wait = forbidden("wait") }
			end,
		}, { __call = forbidden("rex.exec") }),
	}
	os.execute, io.popen = forbidden("os.execute"), forbidden("io.popen")
	os.getenv = function(name)
		return env[name]
	end
	io.open = function(path, mode)
		opened[#opened + 1] = path .. " " .. mode
		if no_folder then
			return nil, "No such file or directory"
		end
		return {
			write = function(_, text)
				written[#written + 1] = text
				return true
			end,
			close = function()
				closed = closed + 1
				return true
			end,
		}
	end

	env = { HOME = "/Users/me" }
	local bin = "/opt/my \"own\" $(tools)/raptorpack"
	M.setup({ bin = bin })
	equal(#starts, 1, "one start")
	equal(#starts[1].argv, 2, "no shell")
	equal(starts[1].argv[1], bin, "the path as it is")
	equal(starts[1].argv[2], "daemon", "the command")
	equal(starts[1].options.detach, true, "it outlives the config load")
	equal(starts[1].options.stdout, false, "no output is kept")
	equal(starts[1].options.stderr, false, "no errors are kept")
	equal(#opened, 0, "nothing to log")

	M.setup({ bin = bin, v1_actions = true })
	equal(#starts, 2, "every config load starts it")

	start_error = "no such file:\n\"raptorpack\""
	M.setup({ bin = bin })
	equal(#starts, 3, "no second try")
	equal(opened[1], "/Users/me/.local/state/raptorpack/raptorpack.log a", "the log")
	equal(#written, 1, "one write")
	equal(select(2, written[1]:gsub("\n", "")), 1, "one line")
	equal(written[1]:sub(-1), "\n", "a whole line")
	equal(written[1]:match("^time=%d+%-%d%d%-%d%dT%d%d:%d%d:%d%dZ level=ERROR msg=") ~= nil, true, "the daemon's log format")
	equal(written[1]:find('err="no such file: \\"raptorpack\\""', 1, true) ~= nil, true, "the reason")
	equal(closed, 1, "the log is closed")

	env.RAPTORPACK_HOME = "/tmp/trial"
	M.setup({ bin = bin })
	equal(opened[2], "/tmp/trial/state/raptorpack.log a", "the log of a trial")

	env.RAPTORPACK_HOME, no_folder = "", true
	M.setup({ bin = bin })
	equal(opened[3], "/Users/me/.local/state/raptorpack/raptorpack.log a", "an empty RAPTORPACK_HOME")
	equal(#written, 2, "without the folder there is no log, and no error")
end)

rex, os.getenv, io.open = real_rex, real_getenv, real_open
os.execute, io.popen = real_execute, real_popen
if not ok then
	error(err, 0)
end
return "raptorpack: all tests passed"
