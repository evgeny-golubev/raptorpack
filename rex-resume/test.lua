-- Run: rex do ~/.config/rex/extensions/rex-resume/test.lua
-- Mocks the Rex API around real files in a temporary directory: it doesn't
-- touch live sessions or the real snapshot.
local real, real_getenv = rex, os.getenv
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local tmp = (assert(real.exec({ "/usr/bin/mktemp", "-d" })).stdout:gsub("%s+$", ""))
local snapshot = tmp .. "/sessions.json"
local settings = tmp .. "/settings.json"

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

-- report.lua signs reports with the real shasum, before Rex is faked.
local report = dofile(dir .. "report.lua")
equal(report.base64("abc"), "YWJj", "base64")
equal(report.base64("/src/app"), "L3NyYy9hcHA=", "base64 with padding")
equal(
	report.body(7, { "agy", "--conversation", "abc" }, "/src/app", "dummy-token-replace-me-0123", 1795543200),
	"pid=7:time=1795543200:argv=YWd5,LS1jb252ZXJzYXRpb24=,YWJj:cwd=L3NyYy9hcHA="
		.. ":mac=1b313fe780ba2fcc6747ab4118517687f79a7be69cefc60e7114f28f5432ff9b",
	"signed report"
)

local function write(path, text)
	local f = assert(io.open(path, "w"))
	f:write(text)
	f:close()
end

local function read_json(path)
	local f = io.open(path)
	if not f then
		return nil
	end
	local text = f:read("*a")
	f:close()
	return assert(real.json.decode(text))
end

local function shell(id, label)
	return {
		block_id = id,
		label = label,
		flavor = "com.superlogical.terminal.shell",
		creator_name = "com.superlogical.terminal",
	}
end

local clients, views, processes, created, timers, stopped, written, ps_calls, codex_thread, codex_asked
local records, reports, records_asked, handlers, logs, ps_line
REX_RESUME_REPORTER = {
	report = function(pid, argv, cwd)
		table.insert(reports, { pid = pid, command = table.concat(argv, " "), cwd = cwd })
		return true
	end,
}
REX_RESUME_CODEX = {
	session = function(pane)
		codex_asked = pane
		return codex_thread
	end,
}
local agy_conversation, pi_session, opencode_session, cursor_chat
REX_RESUME_AGY = {
	session = function()
		return agy_conversation
	end,
}
REX_RESUME_PI = {
	session = function()
		return pi_session
	end,
}
REX_RESUME_OPENCODE = {
	session = function()
		return opencode_session
	end,
}
REX_RESUME_CURSOR = {
	session = function()
		return cursor_chat
	end,
}

local function reset()
	clients, created, timers, stopped, written, ps_calls = {}, {}, {}, false, {}, {}
	codex_thread, codex_asked = nil, nil
	records, reports, records_asked, handlers, logs = {}, {}, 0, {}, {}
	ps_line = "nvim src/main.lua\n"
	views = {
		["session:1"] = {
			session_id = "session:1",
			label = "work",
			windows = { {
				label = "Window 89abcdef",
				layers = { {
					kind = "tiled",
					blocks = { shell("block:1", "shell"), shell("block:2", "agent") },
					layout = {
						split = {
							direction = "right",
							ratio = 0.5,
							before = { block_id = "block:1" },
							after = { block_id = "block:2" },
						},
					},
				} },
			} },
		},
	}
	processes = {
		["block:1"] = { foreground = { pid = 41, argv0 = "nvim", cwd = "/src/app" } },
		["block:2"] = { foreground = { pid = 42, argv0 = "claude", cwd = "/src/app/sub" } },
	}
	os.remove(snapshot)
	os.remove(snapshot .. ".prev")
	os.remove(snapshot .. ".bad")
	os.remove(settings)
end

local function run()
	local ok, err = pcall(assert(loadfile(dir .. "watcher.lua")))
	if not ok and err ~= "STOP" then
		error(err, 0)
	end
end

--- Runs the timers that are due, as rex.after would.
local function fire()
	local due = timers
	timers = {}
	for _, t in ipairs(due) do
		if not t.cancelled then
			t.fn()
		end
	end
end

local function agent_options()
	return read_json(snapshot).sessions[1].initial_windows[1].layout.split.after.block.options
end

local function shell_options()
	return read_json(snapshot).sessions[1].initial_windows[1].layout.split.before.block.options
end

rex = {
	args = { state = snapshot, settings = settings },
	call = function(method, params)
		if method == "client.list" then
			return { clients = clients }
		elseif method == "client.set_label" then
			return {}
		elseif method == "server.status" then
			return { instance_id = "server-2" }
		elseif method == "session.list" then
			local list = {}
			for id, v in pairs(views) do
				table.insert(list, { session_id = id, label = v.label })
			end
			return { sessions = list }
		elseif method == "session.attach" then
			return { view = views[params.session_id] }
		elseif method == "session.create" then
			table.insert(created, params)
			return { session_id = "session:new" }
		end
		error("unexpected call " .. method)
	end,
	block = {
		call = function(_, method, params)
			if method == "write" then
				table.insert(written, { block_id = params.block_id, data = params.data })
				return {}
			elseif method == "program_resume_records" then
				records_asked = records_asked + 1
				return { records = records[params.block_id] or {} }
			end
			return processes[params.block_id]
		end,
	},
	exec = function(argv)
		if argv[1] == "/bin/ps" then
			table.insert(ps_calls, argv[#argv])
			local f = processes["block:1"].foreground
			return { ok = true, stdout = f.pid == 41 and ps_line or "" }
		end
		return { ok = true }
	end,
	json = real.json,
	on = function(event, fn)
		handlers[event] = fn
	end,
	after = function(delay, fn)
		local t = { delay = delay, fn = fn }
		function t:cancel()
			self.cancelled = true
		end
		table.insert(timers, t)
		return t
	end,
	match = {
		any = "<any>",
		uuid = "<uuid>",
		under = function(d)
			return "<under " .. d .. ">"
		end,
	},
	sleep = function() end,
	log = function(_, text)
		table.insert(logs, text)
	end,
	stop = function()
		stopped = true
		error("STOP", 0)
	end,
}
os.getenv = function(name)
	if name == "HOME" then
		return tmp
	end
	return real_getenv(name)
end

--- Loads init.lua as the config does, with settings.json holding text (or
--- missing for nil), and returns the names of the rules it sets, in order,
--- and the rules by name.
local linked
local function init_rules(text)
	local ext = tmp .. "/.config/rex/extensions/rex-resume/"
	if not linked then
		linked = true
		real.exec({ "/bin/mkdir", "-p", ext })
		real.exec({ "/bin/ln", "-s", dir .. "watcher.lua", ext .. "watcher.lua" })
	end
	os.remove(ext .. "settings.json")
	if text then
		write(ext .. "settings.json", text)
	end
	local names, rules = {}, {}
	logs = {}
	local args, exec = rex.args, rex.exec
	rex.args, rex.exec = nil, { start = function() end }
	rex.set = function(name, value)
		names[#names + 1] = name:gsub("^resume%.trust%.", "")
		rules[names[#names]] = value
	end
	local ok, err = pcall(assert(loadfile(dir .. "init.lua")))
	rex.args, rex.exec, rex.set = args, exec, nil
	if not ok then
		error(err, 0)
	end
	return table.concat(names, " "), rules
end

local ok, err = pcall(function()
	-- init.lua trusts agy and Pi session files without replacing Rex's own
	-- pi rule, and adds detect rules for what settings.json allows; without
	-- one, every listed program that fits.
	local all = "agy cursor pi_file htop btop top lazygit tig k9s nvim vim vi ssh"
	local names, rules = init_rules(nil)
	equal(names, all, "rules without settings")
	equal(rules.pi, nil, "built-in pi rule replaced")
	equal(rules.pi_file.command[1], "pi", "pi file rule")
	equal(table.concat(rules.cursor.command, " "), "cursor-agent --resume <uuid>", "cursor rule")
	equal(rules.htop.detect, true, "htop detected")
	equal(#rules.htop.command, 1, "htop arguments")
	equal(rules.nvim.command[2], "<under ~>", "nvim file under home")
	equal(#rules.nvim.command, 2, "nvim arguments")
	equal(rules.ssh.command[2], "<any>", "ssh host")
	equal(rules.ssh.flags, nil, "ssh flags")
	equal(rules.agy.detect, nil, "agy detected")
	equal(init_rules('{"mode":"allow_full"}'), all, "allow_full rules")
	equal(init_rules('{"mode":"allow_full","programs":["htop","nvim","less"]}'), "agy cursor pi_file htop nvim", "allow_full listed rules")
	equal(init_rules('{"mode":"allow_name"}'), "agy cursor pi_file htop btop top lazygit tig k9s", "allow_name rules")
	equal(init_rules('{"mode":"allow_name","programs":["tig","nvim"]}'), "agy cursor pi_file tig", "allow_name listed rules")
	equal(init_rules('{"mode":"any_full","programs":[]}'), all, "any_full rules")
	equal(init_rules('{"native":"off"}'), "agy cursor pi_file", "native off rules")
	equal(init_rules('{"mode":"any_full","native":"off"}'), "agy cursor pi_file", "native off any_full rules")
	equal(init_rules("not json"), all, "rules with unreadable settings")
	equal(#logs, 1, "unreadable settings logged")

	-- Saves the layout, directories and programs. Claude Code isn't typed
	-- back: Rex restarts it itself.
	reset()
	run()
	local saved = read_json(snapshot)
	equal(saved.instance_id, "server-2", "instance")
	equal(saved.sessions[1].initial_windows[1].window_label, nil, "default window label")
	local split = saved.sessions[1].initial_windows[1].layout.split
	equal(split.before.block.options.cwd, "/src/app", "shell cwd")
	equal(split.before.block.options.initial_input, "nvim src/main.lua\n", "nvim with its arguments")
	equal(split.after.block.options.cwd, "/src/app/sub", "claude pane's cwd")
	equal(split.after.block.options.initial_input, nil, "claude typed back")
	equal(#created, 0, "restored on the same server")
	equal(#timers, 0, "retry without need")

	-- allow_name brings a listed program back without reading its arguments.
	reset()
	write(settings, '{"mode":"allow_name"}')
	run()
	equal(shell_options().initial_input, "nvim\n", "nvim by name")
	equal(#ps_calls, 0, "arguments read in allow_name")

	-- A program missing from the list stays a shell, its arguments unread.
	reset()
	write(settings, '{"mode":"allow_full","programs":[]}')
	run()
	equal(shell_options().initial_input, nil, "unlisted program")
	equal(#ps_calls, 0, "arguments read for an unlisted program")

	-- any_full brings back any program with its arguments, but not a shell.
	reset()
	write(settings, '{"mode":"any_full","programs":[]}')
	processes["block:1"].foreground.argv0 = "/opt/bin/mytool"
	run()
	equal(ps_calls[1], "41", "arguments of an unlisted program")
	equal(shell_options().initial_input, "nvim src/main.lua\n", "any program")
	reset()
	write(settings, '{"mode":"any_full"}')
	processes["block:1"].foreground.argv0 = "-zsh"
	run()
	equal(shell_options().initial_input, nil, "a shell")

	-- ps drops the quoting, so a line with shell syntax in it comes back by
	-- name only, and a plain one in full.
	for _, line in ipairs({
		"ssh host cd /tmp && rm -rf build", "ssh h a;b", "ssh h a|b", "ssh h $(x)", "ssh h it's",
		'ssh h "a b"', "ssh h `x`", "ssh h a>b", "ssh h *", "ssh h a\tb",
	}) do
		reset()
		processes["block:1"].foreground.argv0 = "ssh"
		ps_line = line .. "\n"
		run()
		equal(shell_options().initial_input, "ssh\n", "by name: " .. line)
	end
	reset()
	processes["block:1"].foreground.argv0 = "ssh"
	ps_line = "ssh -p 2222 me@host.example:22 ~/x a=b,c+d 50%\n"
	run()
	equal(shell_options().initial_input, ps_line, "plain line in full")

	-- Unreadable settings fall back to the defaults, and say so.
	reset()
	write(settings, '{"mode":')
	run()
	equal(shell_options().initial_input, "nvim src/main.lua\n", "program with unreadable settings")
	equal(#logs > 0, true, "unreadable settings logged")

	-- Codex comes back in its thread, in the thread's directory.
	reset()
	processes["block:1"].foreground.argv0 = "Codex"
	codex_thread = { id = "thread-7", cwd = "/src/app/api" }
	run()
	equal(codex_asked.pid, 41, "codex pane asked about")
	equal(codex_asked.block_id, "block:1", "codex pane's block")
	equal(shell_options().initial_input, "codex resume thread-7\n", "codex resume")
	equal(shell_options().cwd, "/src/app/api", "codex thread's directory")

	-- agy comes back in its conversation.
	reset()
	processes["block:1"].foreground.argv0 = "agy"
	agy_conversation = { id = "conv-9", cwd = "/src/app/web" }
	run()
	equal(shell_options().initial_input, "agy --conversation conv-9\n", "agy resume")
	equal(shell_options().cwd, "/src/app/web", "agy conversation's directory")
	agy_conversation = nil

	-- Pi comes back in its session file, OpenCode in its session.
	reset()
	processes["block:1"].foreground.argv0 = "pi"
	pi_session = { id = "p1", transcript = "/home/me/.pi/agent/sessions/--x--/it's.jsonl", cwd = "/src/app/pi" }
	run()
	equal(shell_options().initial_input, "pi --session '/home/me/.pi/agent/sessions/--x--/it'\\''s.jsonl'\n", "pi resume, quoted")
	equal(shell_options().cwd, "/src/app/pi", "pi session's directory")
	pi_session = nil
	reset()
	processes["block:1"].foreground.argv0 = "opencode"
	opencode_session = { id = "ses_42", cwd = "/src/app/oc" }
	run()
	equal(shell_options().initial_input, "opencode --session ses_42\n", "opencode resume")
	opencode_session = nil

	-- An id that isn't a plain word is neither typed nor reported.
	local bad = { id = "x; rm -rf ~", cwd = "/src/app/bad" }
	for name, set in pairs({
		codex = function(v) codex_thread = v end,
		agy = function(v) agy_conversation = v end,
		opencode = function(v) opencode_session = v end,
		["cursor-agent"] = function(v) cursor_chat = v end,
	}) do
		reset()
		processes["block:1"].foreground.argv0 = name
		set(bad)
		run()
		equal((shell_options().initial_input or ""):find("rm", 1, true), nil, name .. " bad id typed")
		equal(shell_options().cwd, "/src/app", name .. " bad id's directory")
		equal(#reports, 0, name .. " bad id reported")
		set(nil)
	end

	-- Cursor runs as cursor-agent or agent; either comes back in its chat,
	-- with the default programs and with either name listed, and is typed
	-- back into its pane after a server restart.
	for _, name in ipairs({ "cursor-agent", "agent" }) do
		for _, programs in ipairs({ false, '["cursor-agent"]', '["agent"]' }) do
			local listed = programs and (" with " .. programs) or ""
			local what = "cursor as " .. name .. listed
			reset()
			if programs then
				write(settings, '{"programs":' .. programs .. '}')
			end
			processes["block:1"].foreground.argv0 = "/usr/local/bin/" .. name
			cursor_chat = { id = "cf560696-e87c-4a1b-9d2e-0123456789ab", cwd = "/src/app/cu" }
			run()
			equal(shell_options().initial_input, "cursor-agent --resume cf560696-e87c-4a1b-9d2e-0123456789ab\n", what)
			equal(shell_options().cwd, "/src/app/cu", what .. ": directory")
			equal(reports[1].command, "cursor-agent --resume cf560696-e87c-4a1b-9d2e-0123456789ab", what .. ": report")
			local saved = read_json(snapshot)
			saved.instance_id = "server-1"
			processes["block:1"] = { foreground = { pid = 51, argv0 = "zsh", cwd = "/src/app/cu" } }
			processes["block:2"] = { foreground = { pid = 52, argv0 = "zsh", cwd = "/src/app/sub" } }
			write(snapshot, assert(real.json.encode(saved)))
			run()
			equal(written[1].block_id, "block:1", what .. ": restored pane")
			equal(written[1].data, "cursor-agent --resume cf560696-e87c-4a1b-9d2e-0123456789ab\n", what .. ": restored")
		end
	end
	-- Not listed, it isn't resumed.
	reset()
	write(settings, '{"programs":["nvim"]}')
	processes["block:1"].foreground.argv0 = "agent"
	cursor_chat = { id = "cf560696-e87c-4a1b-9d2e-0123456789ab", cwd = "/src/app/cu" }
	run()
	equal(shell_options().initial_input, nil, "cursor not listed")
	cursor_chat = nil

	-- Codex doesn't tell Rex how to resume it, so this reports for it; a
	-- report Rex says nothing about is sent once more. Once Rex has the
	-- record, the snapshot says Rex restarts it itself.
	reset()
	processes["block:1"].foreground.argv0 = "codex"
	codex_thread = { id = "thread-7", cwd = "/src/app/api" }
	run()
	equal(#reports, 1, "report for codex")
	equal(reports[1].pid, 41, "reported pid")
	equal(reports[1].command, "codex resume thread-7", "reported command")
	equal(reports[1].cwd, "/src/app/api", "reported directory")
	equal(read_json(snapshot).sessions[1].initial_windows[1].layout.split.before.block.native, nil, "native before Rex has it")
	equal(#timers, 1, "check that Rex took the report")
	fire()
	equal(#reports, 2, "report again after no answer")
	records["block:1"] = { {
		owner = { pid = 41 }, chosen = true, trusted = true, rule = "codex", command = { "codex", "resume", "thread-7" },
	} }
	fire()
	equal(#reports, 2, "report once Rex has it")
	equal(read_json(snapshot).sessions[1].initial_windows[1].layout.split.before.block.native, true, "native")
	equal(shell_options().initial_input, "codex resume thread-7\n", "typed command kept as the fallback")

	-- A new thread in the same Codex is reported again.
	codex_thread = { id = "thread-8" }
	handlers["terminal.process_changed"]()
	fire()
	equal(#reports, 3, "report for the new thread")
	equal(reports[3].command, "codex resume thread-8", "new thread reported")

	-- The reports stop for a pane where Rex never answers, after one retry.
	reset()
	processes["block:1"].foreground.argv0 = "codex"
	codex_thread = { id = "thread-7" }
	run()
	for _ = 1, 10 do
		fire()
	end
	equal(#reports, 2, "reports for a pane Rex ignores")
	equal(#timers, 0, "checks after the last report")

	-- Rex's answers to a report, as terminal.program_resume_changed.
	local pane = { session_id = "session:1", block_id = "block:1" }
	local function answer(reason, recs)
		handlers["terminal.program_resume_changed"](pane, { reason = reason, records = recs or {} })
	end
	local function due()
		local n, delay = 0, nil
		for _, t in ipairs(timers) do
			if not t.cancelled then
				n, delay = n + 1, t.delay
			end
		end
		return n, delay
	end
	local function native()
		return read_json(snapshot).sessions[1].initial_windows[1].layout.split.before.block.native
	end
	local function codex_pane()
		reset()
		processes["block:1"].foreground.argv0 = "codex"
		codex_thread = { id = "thread-7", cwd = "/src/app/api" }
		run()
		equal(#reports, 1, "first report")
	end
	local ours = { "codex", "resume", "thread-7" }

	-- A trusted, chosen record marks the pane native at once.
	codex_pane()
	records["block:1"] = { { owner = { pid = 41 }, chosen = true, trusted = true, rule = "codex", command = ours } }
	answer("report", { { owner = { pid = 41 }, chosen = true, trusted = true, rule = "codex" } })
	local n, delay = due()
	equal(n, 1, "saves after the answer")
	equal(delay, 1, "save delay after a trusted record")
	fire()
	equal(native(), true, "native after a trusted record")
	equal(#reports, 1, "reports after a trusted record")

	-- Another program's clear in the same pane leaves ours alone.
	answer("clear", { { owner = { pid = 41 }, chosen = true, trusted = true, rule = "codex" } })
	fire()
	equal(native(), true, "native after another program's clear")
	equal(shell_options().initial_input, "codex resume thread-7\n", "typed fallback kept after another clear")
	equal(#reports, 1, "reports after another program's clear")

	-- A clear drops the native mark and the command is typed back again,
	-- without reporting it anew.
	records["block:1"] = {}
	answer("clear")
	fire()
	equal(native(), nil, "native after clear")
	equal(shell_options().initial_input, "codex resume thread-7\n", "typed fallback after clear")
	equal(#reports, 1, "reports after clear")
	for _ = 1, 3 do
		fire()
	end
	equal(#reports, 1, "reports later after clear")

	-- So does the program's exit.
	codex_pane()
	records["block:1"] = { { owner = { pid = 41 }, chosen = true, trusted = true, command = ours } }
	answer("report", { { owner = { pid = 41 }, chosen = true, trusted = true } })
	fire()
	equal(native(), true, "native before exit")
	records["block:1"] = {}
	answer("owner_exited")
	fire()
	equal(native(), nil, "native after the program exited")
	equal(shell_options().initial_input, "codex resume thread-7\n", "typed fallback after exit")
	equal(#reports, 1, "reports after exit")

	-- A rejected report isn't sent again, and why is logged.
	codex_pane()
	answer("rejected")
	fire()
	fire()
	equal(#reports, 1, "reports after a rejection")
	equal(native(), nil, "native after a rejection")
	equal(#logs, 1, "rejection logged")
	equal(logs[1]:find("rejected", 1, true) ~= nil, true, "rejection log: " .. logs[1])

	-- Nor is one Rex keeps untrusted; its reason is logged.
	codex_pane()
	records["block:1"] = { { owner = { pid = 41 }, command = ours } }
	answer("report", { { owner = { pid = 41 }, untrusted_reason = "no rule matches" } })
	fire()
	fire()
	equal(#reports, 1, "reports for an untrusted record")
	equal(native(), nil, "native for an untrusted record")
	equal(#logs, 1, "untrusted reason logged once")
	equal(logs[1]:find("no rule matches", 1, true) ~= nil, true, "untrusted log: " .. logs[1])

	-- When the rules change, the pane is saved again: now trusted, native.
	records["block:1"] = { { owner = { pid = 41 }, chosen = true, trusted = true, rule = "codex", command = ours } }
	answer("rules_changed", { { owner = { pid = 41 }, chosen = true, trusted = true, rule = "codex" } })
	n = due()
	equal(n, 1, "saves after a rules change")
	fire()
	equal(native(), true, "native after a rules change")
	equal(#reports, 1, "reports after a rules change")

	-- A program that told Rex itself is neither reported for nor typed back.
	reset()
	processes["block:1"].foreground.argv0 = "codex"
	codex_thread = { id = "thread-7" }
	records["block:1"] = { { owner = { pid = 41 }, chosen = true, trusted = true, command = { "codex", "resume", "other" } } }
	run()
	equal(#reports, 0, "report over the program's own record")
	equal(shell_options().initial_input, nil, "typed over the program's own record")

	-- One a detect rule caught keeps its command for when Rex doesn't
	-- restart it.
	reset()
	write(settings, '{"mode":"allow_full"}')
	processes["block:1"].foreground.argv0 = "nvim"
	records["block:1"] = { { owner = { pid = 41 }, chosen = true, trusted = true, source = "detected", command = { "nvim", "src/main.lua" } } }
	run()
	equal(shell_options().initial_input, "nvim src/main.lua\n", "fallback over a detected record")
	equal(native(), true, "native over a detected record")

	-- An untrusted record of its own is left alone, and typing stays.
	reset()
	processes["block:1"].foreground.argv0 = "codex"
	codex_thread = { id = "thread-7" }
	records["block:1"] = { { owner = { pid = 41 }, chosen = false, trusted = false, command = { "codex", "resume", "thread-7" } } }
	run()
	equal(#reports, 0, "report over an untrusted own record")
	equal(shell_options().initial_input, "codex resume thread-7\n", "typed fallback")

	-- So is Claude Code, even where any program comes back.
	reset()
	write(settings, '{"mode":"any_full"}')
	processes["block:1"].foreground.argv0 = "2.1.332"
	records["block:1"] = { { owner = { pid = 41 }, chosen = true, trusted = true, command = { "claude", "--resume", "abc-123" } } }
	run()
	equal(shell_options().initial_input, nil, "claude typed back in any_full")
	equal(#reports, 0, "report for claude")

	-- "native": "off" sends nothing and asks Rex nothing.
	reset()
	write(settings, '{"native":"off"}')
	processes["block:1"].foreground.argv0 = "codex"
	codex_thread = { id = "thread-7" }
	run()
	equal(#reports, 0, "reports with native off")
	equal(records_asked, 0, "records read with native off")

	-- Before Codex has a thread, its command is kept and the save repeated.
	reset()
	processes["block:1"].foreground.argv0 = "codex"
	run()
	equal(shell_options().initial_input, "nvim src/main.lua\n", "codex's own command")
	equal(#timers, 1, "retries for codex's thread")
	codex_thread = { id = "thread-8" }
	fire()
	equal(shell_options().initial_input, "codex resume thread-8\n", "codex resume after retry")

	-- Before Cursor has a chat, `cursor-agent` is kept, not its launcher's
	-- node command line; after the quick retries it is checked every 30
	-- seconds, and its chat is saved once it appears.
	reset()
	processes["block:1"].foreground.argv0 = "/Users/me/.local/bin/cursor-agent"
	run()
	equal(shell_options().initial_input, "cursor-agent\n", "cursor's command before its chat")
	equal(#ps_calls, 0, "cursor's command line not read")
	for _ = 1, 10 do
		if timers[1].delay == 30 then
			break
		end
		fire()
	end
	equal(timers[1].delay, 30, "cursor re-checked after the retries")
	equal(shell_options().initial_input, "cursor-agent\n", "cursor's command after the retries")
	fire()
	equal(timers[1].delay, 30, "cursor still re-checked")
	cursor_chat = { id = "cf560696-e87c-4a1b-9d2e-0123456789ab", cwd = "/src/app/cu" }
	fire()
	equal(shell_options().initial_input, "cursor-agent --resume cf560696-e87c-4a1b-9d2e-0123456789ab\n", "cursor's late chat")
	cursor_chat = nil
	-- Once the agent quits, the re-checks stop.
	reset()
	processes["block:1"].foreground.argv0 = "cursor-agent"
	run()
	for _ = 1, 10 do
		fire()
	end
	equal(timers[1].delay, 30, "re-checked without a chat")
	processes["block:1"].foreground.argv0 = "zsh"
	fire()
	equal(#timers, 0, "re-checks after cursor quit")

	-- Without codex on the list, its thread isn't looked up.
	reset()
	write(settings, '{"programs":["nvim"]}')
	processes["block:1"].foreground.argv0 = "codex"
	codex_thread = { id = "thread-9" }
	run()
	equal(codex_asked, nil, "codex thread looked up")
	equal(shell_options().initial_input, nil, "codex not on the list")

	-- Restores the sessions missing from another server's snapshot, once.
	reset()
	local gone = {
		label = "gone",
		initial_windows = { {
			layout = {
				block = {
					flavor = "com.superlogical.terminal.shell",
					native = true,
					options = { cwd = "/x", initial_input = "codex resume thread-7\n" },
				},
			},
		} },
	}
	write(snapshot, assert(real.json.encode({ instance_id = "server-1", sessions = { { label = "work" }, gone } })))
	run()
	equal(#created, 1, "sessions restored")
	equal(created[1].label, "gone", "restored session")
	equal(created[1].initial_windows[1].layout.block.options.initial_input, "codex resume thread-7\n", "restored input")
	equal(created[1].initial_windows[1].layout.block.native, nil, "native mark sent to session.create")
	equal(read_json(snapshot .. ".prev").instance_id, "server-1", "previous snapshot")
	equal(read_json(snapshot).instance_id, "server-2", "new snapshot")

	-- A corrupt snapshot is moved aside and a new one saved.
	reset()
	write(snapshot, "{not json")
	run()
	equal(#created, 0, "sessions restored from a corrupt snapshot")
	local f = assert(io.open(snapshot .. ".bad"))
	equal(f:read("*a"), "{not json", "corrupt snapshot kept")
	f:close()
	equal(read_json(snapshot).instance_id, "server-2", "snapshot after a corrupt one")
	equal(#logs, 1, "corrupt snapshot logged")

	-- In a session Rex brought back itself, a program resumes in the pane
	-- that ran it: matched by directory, once its shell is up.
	local function saved_work(cwd)
		return {
			label = "work",
			initial_windows = { {
				layout = {
					split = {
						direction = "right",
						ratio = 0.5,
						before = { block = { label = "shell", options = { cwd = "/src/app" } } },
						after = { block = { label = "agent", options = { cwd = cwd, initial_input = "codex resume thread-7\n" } } },
					},
				},
			} },
		}
	end
	reset()
	processes["block:1"] = { foreground = { pid = 51, argv0 = "-zsh", cwd = "/src/app" } }
	processes["block:2"] = { foreground = { pid = 52, argv0 = "-zsh", cwd = "/src/app/sub" } }
	write(snapshot, assert(real.json.encode({ instance_id = "server-1", sessions = { saved_work("/src/app/sub") } })))
	run()
	equal(#created, 0, "no session created for an open one")
	equal(#written, 1, "codex resumed")
	equal(written[1].block_id, "block:2", "pane with the same directory")
	equal(written[1].data, "codex resume thread-7\n", "resume command")

	-- In another directory, it changes to the saved one first.
	reset()
	processes["block:1"] = { foreground = { pid = 51, argv0 = "zsh", cwd = "/src/app" } }
	processes["block:2"] = { foreground = { pid = 52, argv0 = "zsh", cwd = "/home" } }
	write(snapshot, assert(real.json.encode({ instance_id = "server-1", sessions = { saved_work("/it's/here") } })))
	run()
	equal(written[1].block_id, "block:2", "pane in the same place")
	equal(written[1].data, "cd '/it'\\''s/here' && codex resume thread-7\n", "cd before resuming")

	-- Where Rex was to restart a program but the pane stayed a shell, it is
	-- still typed back, after giving Rex its time.
	reset()
	processes["block:1"] = { foreground = { pid = 51, argv0 = "zsh", cwd = "/src/app" } }
	processes["block:2"] = { foreground = { pid = 52, argv0 = "zsh", cwd = "/src/app/sub" } }
	local native_work = saved_work("/src/app/sub")
	native_work.initial_windows[1].layout.split.after.block.native = true
	native_work.initial_windows[1].layout.split.before.block.native = true
	native_work.initial_windows[1].layout.split.before.block.options.initial_input = "codex resume thread-8\n"
	local slept = 0
	rex.sleep = function() slept = slept + 1 end
	write(snapshot, assert(real.json.encode({ instance_id = "server-1", sessions = { native_work } })))
	run()
	rex.sleep = function() end
	equal(#written, 2, "typed after Rex's turn")
	equal(written[2].data, "codex resume thread-7\n", "second pane typed")
	equal(slept >= 20 and slept < 30, true, "one shared wait for Rex, slept " .. slept)

	-- A pane already running a program is left alone.
	reset()
	processes["block:1"] = { foreground = { pid = 51, argv0 = "zsh", cwd = "/src/app" } }
	write(snapshot, assert(real.json.encode({ instance_id = "server-1", sessions = { saved_work("/src/app/sub") } })))
	run()
	equal(#written, 0, "pane running a program")

	-- A changes pane isn't saved; the pane beside it takes its place.
	reset()
	local layer = views["session:1"].windows[1].layers[1]
	table.insert(layer.blocks, shell("block:3", "Sidecar: app"))
	layer.layout.split.after = {
		split = { direction = "right", ratio = 0.65, before = { block_id = "block:2" }, after = { block_id = "block:3" } },
	}
	run()
	local kept = read_json(snapshot).sessions[1].initial_windows[1].layout.split.after
	equal(kept.split, nil, "split around the sidecar pane")
	equal(kept.block.label, "agent", "pane beside the changes pane")

	-- Neither is a crab pane along the bottom of the tab.
	reset()
	layer = views["session:1"].windows[1].layers[1]
	table.insert(layer.blocks, shell("block:3", "Crabs"))
	layer.layout = { split = { direction = "down", ratio = 0.9, before = layer.layout, after = { block_id = "block:3" } } }
	run()
	kept = read_json(snapshot).sessions[1].initial_windows[1].layout.split
	equal(kept.direction, "right", "split above the crab pane")
	equal(kept.after.block.label, "agent", "panes above the crab pane")

	-- Nor is a Hub pane docked in a split: rex-flow opens it again.
	reset()
	layer = views["session:1"].windows[1].layers[1]
	table.insert(layer.blocks, shell("block:3", "Hub: app"))
	layer.layout = { split = { direction = "right", ratio = 0.3, before = { block_id = "block:3" }, after = layer.layout } }
	run()
	kept = read_json(snapshot).sessions[1].initial_windows[1].layout.split
	equal(kept.before.block.label, "shell", "pane beside the Hub pane")
	equal(kept.after.block.label, "agent", "panes beside the Hub pane")

	-- Nor is raptorpack's Dashboard, in its own tab or in a split: it would come
	-- back as a shell.
	reset()
	table.insert(views["session:1"].windows, {
		label = "Agents",
		layers = { { kind = "tiled", blocks = { shell("block:3", "Agent Dashboard") }, layout = { block_id = "block:3" } } },
	})
	run()
	equal(#read_json(snapshot).sessions[1].initial_windows, 1, "the Dashboard's tab")
	reset()
	layer = views["session:1"].windows[1].layers[1]
	table.insert(layer.blocks, shell("block:3", "Agent Dashboard"))
	layer.layout = { split = { direction = "down", ratio = 0.5, before = layer.layout, after = { block_id = "block:3" } } }
	run()
	kept = read_json(snapshot).sessions[1].initial_windows[1].layout.split
	equal(kept.direction, "right", "split around the Dashboard")
	equal(kept.after.block.label, "agent", "panes above the Dashboard")

	-- And a program is never typed into an open Hub pane: panes are matched
	-- by place as if it weren't there.
	reset()
	layer = views["session:1"].windows[1].layers[1]
	table.insert(layer.blocks, shell("block:3", "Hub: app"))
	layer.layout = { split = { direction = "right", ratio = 0.3, before = { block_id = "block:3" }, after = layer.layout } }
	processes["block:1"] = { foreground = { pid = 51, argv0 = "zsh", cwd = "/src/app" } }
	processes["block:2"] = { foreground = { pid = 52, argv0 = "zsh", cwd = "/src/app" } }
	processes["block:3"] = { foreground = { pid = 53, argv0 = "zsh", cwd = "/src/app" } }
	write(snapshot, assert(real.json.encode({ instance_id = "server-1", sessions = { saved_work("/elsewhere") } })))
	run()
	equal(#written, 1, "resumed beside the Hub pane")
	equal(written[1].block_id, "block:2", "agent pane by place, not the Hub pane")

	-- A second copy quits and leaves the first one's snapshot alone.
	reset()
	clients = { { info = { label = "rex-resume" } } }
	run()
	equal(stopped, true, "second copy stopped")
	equal(read_json(snapshot), nil, "second copy's snapshot")
end)
rex, os.getenv = real, real_getenv
REX_RESUME_CODEX, REX_RESUME_AGY, REX_RESUME_PI, REX_RESUME_OPENCODE, REX_RESUME_CURSOR = nil, nil, nil, nil, nil
REX_RESUME_REPORTER = nil
real.exec({ "/bin/rm", "-rf", tmp })
if not ok then
	error(err, 0)
end
return "rex-resume: all tests passed"
