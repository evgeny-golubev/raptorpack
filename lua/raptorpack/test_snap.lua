-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local snap = dofile(dir .. "snap.lua")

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

local folder = assert(rex.exec({ "/usr/bin/mktemp", "-d" }), "mktemp")
assert(folder.ok, "mktemp: " .. tostring(folder.stderr))
folder = folder.stdout:gsub("%s+$", "")
local tmp = folder .. "/test_snap"
local tests = {}

function tests.dir()
	local env = { HOME = "/h" }
	local function getenv(name)
		return env[name]
	end
	equal(snap.dir(getenv), "/h/.local/state/raptorpack/snap", "default")
	env.RAPTORPACK_HOME = "/rp"
	equal(snap.dir(getenv), "/rp/state/snap", "RAPTORPACK_HOME")
end

function tests.file_name_matches_go()
	local f = assert(io.open(dir .. "../../testdata/snap/names.json", "r"))
	local names = rex.json.decode(f:read("*a"))
	f:close()
	local n = 0
	for window, want in pairs(names) do
		equal(snap.file_name(window), want, "file_name(" .. window .. ")")
		n = n + 1
	end
	equal(n > 0, true, "names in names.json")
end

function tests.read_seq()
	write(tmp .. ".seq", "1766000000002 1766000000000\n")
	local seq, hb = snap.read_seq(tmp .. ".seq")
	equal(seq, 1766000000002, "seq")
	equal(hb, 1766000000000, "heartbeat")
	write(tmp .. ".seq", "garbage\n")
	equal(snap.read_seq(tmp .. ".seq"), nil, "bad line")
	os.remove(tmp .. ".seq")
	equal(snap.read_seq(tmp .. ".seq"), nil, "missing file")
end

function tests.load()
	local env = assert(snap.load(dir .. "../../testdata/snap/one_agent.json"))
	equal(env.schema, snap.SCHEMA, "schema")
	equal(env.kind, "sidecar", "kind")
	equal(env.data.selected, "block:1", "data")
	local none, err = snap.load(tmp .. ".missing.json")
	equal(none, nil, "missing file")
	equal(type(err), "string", "missing file error")
	write(tmp .. ".json", "{not json")
	none, err = snap.load(tmp .. ".json")
	equal(none, nil, "bad json")
	equal(type(err), "string", "bad json error")
	os.remove(tmp .. ".json")
end

function tests.seq_changes()
	local m = snap.monitor.new()
	equal(m:poll(5, 100), true, "first seq")
	equal(m:poll(5, 101), false, "same seq")
	equal(m:poll(6, 101), true, "new seq")
	equal(m:poll(nil, nil), false, "missing file")
	equal(m:poll(6, 102), false, "seq back after a missing file")
	m:retry(5)
	equal(m:poll(6, 103), true, "seq to read again")
end

local function polls_until_stale(seq, hb)
	local m = snap.monitor.new()
	m:poll(1, 1)
	for i = 1, 100 do
		local _, stale = m:poll(seq, hb)
		if stale then
			return i
		end
	end
end

function tests.stale_after_25_polls()
	equal(polls_until_stale(1, 1), 25, "same heartbeat")
	equal(polls_until_stale(nil, nil), 25, "missing file")
	local m = snap.monitor.new()
	for i = 1, 24 do
		m:poll(1, 1)
	end
	local _, stale = m:poll(1, 2)
	equal(stale, false, "a new heartbeat resets the count")
end

function tests.backoff()
	local m = snap.monitor.new()
	local ensures, last = {}, nil
	for i = 1, 25 + 5 * (1 + 2 + 5 + 30 + 30) do
		local _, _, want = m:poll(nil, nil)
		if want then
			if last then
				ensures[#ensures + 1] = (i - last) / snap.POLLS_PER_SECOND
			end
			last = i
		end
	end
	equal(table.concat(ensures, " "), "1 2 5 30 30", "gaps in seconds")
	local _, stale, want = m:poll(1, 99)
	equal(stale or want, false, "back alive")
	for _ = 1, 24 do
		m:poll(1, 99)
	end
	_, stale, want = m:poll(1, 99)
	equal(stale and want, true, "stale again ensures at once")
	for _ = 1, 4 do
		_, _, want = m:poll(1, 99)
		equal(want, false, "backoff restarts at 1 s")
	end
	_, _, want = m:poll(1, 99)
	equal(want, true, "1 s later")
end

function tests.banner()
	local ok = { schema = 1, rex_link = true }
	local down = { schema = 1, rex_link = false }
	local newer = { schema = 2, rex_link = false }
	equal(snap.banner(ok, false), nil, "all good")
	equal(snap.banner(nil, false), nil, "no snapshot yet")
	equal(snap.banner(down, false), "Rex link down: run raptorpack doctor", "link down")
	equal(snap.banner(down, true), "reconnecting…", "stale over link down")
	equal(snap.banner(nil, true), "reconnecting…", "stale without a snapshot")
	equal(snap.banner(newer, true), "RaptorPack updated: restart the plugin", "unknown schema first")
end

--- A block whose after() runs only when the test advances its clock.
local function fake_block()
	local b = { cache = {}, now = 0, timers = {}, redraws = 0 }
	function b:redraw()
		self.redraws = self.redraws + 1
	end
	function b:after(delay, fn)
		self.timers[#self.timers + 1] = { at = self.now + delay, fn = fn }
	end
	function b:run(seconds)
		self.now = self.now + seconds
		local due = {}
		for i = #self.timers, 1, -1 do
			if self.timers[i].at <= self.now then
				table.insert(due, 1, table.remove(self.timers, i))
			end
		end
		for _, t in ipairs(due) do
			t.fn()
		end
	end
	return b
end

function tests.toast_expires_after_4_s()
	local b = fake_block()
	snap.toast(b, "first")
	equal(b.cache.toast.text, "first", "shown")
	equal(b.redraws, 1, "redrawn")
	b:run(snap.TOAST - 1)
	equal(b.cache.toast.text, "first", "still shown")
	b:run(1)
	equal(b.cache.toast, nil, "gone after 4 s")
	snap.toast(b, "old")
	b:run(2)
	snap.toast(b, "new")
	b:run(2)
	equal(b.cache.toast.text, "new", "the old toast's timer leaves a newer one")
	b:run(2)
	equal(b.cache.toast, nil, "the newer one goes 4 s after it came")
end

function tests.ensure_runs_one_at_a_time_and_toasts_a_failure()
	local key = "extensions.raptorpack.cli"
	local saved = package.loaded[key]
	local runs, result = {}, { true }
	package.loaded[key] = {
		run = function(argv)
			runs[#runs + 1] = table.concat(argv, " ")
			return result[1], result[2]
		end,
	}
	local ok, err = pcall(function()
		local b = fake_block()
		snap.ensure(b)
		snap.ensure(b)
		b:run(0)
		equal(table.concat(runs, ","), "daemon --ensure", "one run")
		equal(b.cache.toast, nil, "no toast on success")
		result = { false, "daemon would not start" }
		snap.ensure(b)
		b:run(0)
		equal(#runs, 2, "a new run after the last ended")
		equal(b.cache.toast.text, "daemon would not start", "failure toasts")
		b.cache.toast, b.cache.closed = nil, true
		snap.ensure(b)
		b:run(0)
		equal(b.cache.toast, nil, "no toast once closed")
	end)
	package.loaded[key] = saved
	assert(ok, err)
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
rex.exec({ "/bin/rm", "-rf", folder })
assert(ok, err)
print("test_snap: " .. #names .. " passed")
