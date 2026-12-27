-- Remembers every session's tabs, splits and working directories, and brings
-- them back once after the Rex server restarts (reboot, update, crash). Rex
-- now brings sessions back itself, with new IDs and without the programs
-- that ran in them, so for those this only types the programs back into the
-- panes that ran them: an agent's conversation and other programs as
-- settings.json says. Rex can also restart a program itself, at once, when
-- the program reports how, as Claude Code does: for agents that don't, this
-- reports for them (report.lua), and typing stays the fallback.
-- init.lua starts it with every config load (`rex do --all watcher.lua`); it
-- then saves a snapshot a second after each layout, label, directory or
-- program change. `state=/tmp/x.json` points it at another snapshot file.
-- init.lua also loads it with the argument "settings" for its settings and
-- detect rules only.

local dir = debug.getinfo(1, "S").source:match("^@?(.*/)") or "./"
local settings_path = (rex.args or {}).settings or dir .. "settings.json"

local default_programs = {
	"nvim", "vim", "vi", "nano", "less", "man", "htop", "btop", "top",
	"watch", "lazygit", "tig", "k9s", "ssh", "codex", "agy", "pi", "opencode",
	"cursor-agent", "agent",
}
local modes = { allow_name = true, allow_full = true, any_full = true }

--- A file's JSON object, nil when it is missing, and false when it can't be
--- read as one.
local function read_json(file)
	local f = io.open(file)
	if not f then
		return nil
	end
	local text = f:read("*a")
	f:close()
	local ok, value = pcall(rex.json.decode, text)
	return ok and type(value) == "table" and value or false
end

--- settings.json's mode, program list and whether to use Rex's own restart
--- ("native": "prefer" or "off"), with defaults for what it leaves out.
--- Read on every save, so an edit applies without a restart.
local function settings()
	local s = read_json(settings_path)
	if s == false and rex.log then
		rex.log("warn", "rex-resume: " .. settings_path .. " isn't valid JSON, using the defaults")
	end
	s = s or {}
	local mode = modes[s.mode] and s.mode or "allow_full"
	local allowed = {}
	for _, name in ipairs(type(s.programs) == "table" and s.programs or default_programs) do
		allowed[name] = true
	end
	return mode, allowed, s.native ~= "off"
end

--- Programs Rex can restart by itself without a report, as `detect` rules.
--- Those without arguments come back in every mode; nvim, vim and vi with
--- one file under home and ssh with one host only where arguments are kept.
local bare_programs = { "htop", "btop", "top", "lazygit", "tig", "k9s" }
local file_programs = { "nvim", "vim", "vi" }

--- The detect rules settings allow, as a list of { name, rule }.
local function detect_rules(mode, allowed, native)
	local rules = {}
	if not native then
		return rules
	end
	local function add(name, command)
		if mode == "any_full" or allowed[name] then
			rules[#rules + 1] = { name, { command = command, detect = true } }
		end
	end
	for _, name in ipairs(bare_programs) do
		add(name, { name })
	end
	if mode ~= "allow_name" then
		for _, name in ipairs(file_programs) do
			add(name, { name, rex.match.under("~") })
		end
		add("ssh", { "ssh", rex.match.any })
	end
	return rules
end

if ... == "settings" then
	return { settings = settings, detect_rules = detect_rules }
end

local terminal = "com.superlogical.terminal"
local home = os.getenv("HOME")
local path = rex.args.state or (home .. "/.config/rex/state/sessions.json")

--- Marks this script's server connection, so a second copy started by
--- `rex config reload` sees the first one and quits.
local client_label = "rex-resume"

--- An agent has no session until its first prompt, so a save that finds one
--- without it is repeated, up to this many times 5 seconds apart, and then
--- every 30 seconds while the agent runs.
local retries = 6
local waits = {}
local waiting = false

--- Rex answers a report with a `terminal.program_resume_changed` event,
--- except one it ignores (bad signature or time), so a report with no
--- answer is sent once more with the next save.
local report_retries = 1
local starting = false

--- The adapters that find a Codex, agy, Pi, OpenCode or Cursor pane's
--- session; the tests put in their own.
local faked = REX_RESUME_CODEX or REX_RESUME_AGY or REX_RESUME_PI or REX_RESUME_OPENCODE or REX_RESUME_CURSOR
local agents = faked and {} or dofile(dir .. "../agents/init.lua")
local codex = REX_RESUME_CODEX or agents.codex
local agy = REX_RESUME_AGY or agents.agy
local pi = REX_RESUME_PI or agents.pi
local opencode = REX_RESUME_OPENCODE or agents.opencode
local cursor = REX_RESUME_CURSOR or agents.cursor
local reporter = REX_RESUME_REPORTER or dofile(dir .. "report.lua")

local function quoted(s)
	return "'" .. tostring(s):gsub("'", "'\\''") .. "'"
end

--- id when it is safe to type unquoted, else nil.
local function word(id)
	return type(id) == "string" and id:match("^[%w_%-]+$") or nil
end

--- Each agent that comes back in its own conversation: its adapter and the
--- command that resumes a session, as argv for Rex and as typed input,
--- found by the program names in `names` (else its key). `plain` is the
--- command kept until the session is known, where the process's own command
--- line is a launcher's, not what was typed.
local resumable = {
	codex = {
		adapter = function() return codex end,
		argv = function(s) return { "codex", "resume", s.id } end,
		command = function(s) return word(s.id) and "codex resume " .. s.id end,
	},
	agy = {
		names = { "agy", "antigravity" },
		plain = "agy",
		adapter = function() return agy end,
		argv = function(s) return { "agy", "--conversation", s.id } end,
		command = function(s) return word(s.id) and "agy --conversation " .. s.id end,
	},
	pi = {
		adapter = function() return pi end,
		argv = function(s) return { "pi", "--session", s.transcript } end,
		command = function(s) return "pi --session " .. quoted(s.transcript) end,
	},
	opencode = {
		adapter = function() return opencode end,
		argv = function(s) return { "opencode", "--session", s.id } end,
		command = function(s) return word(s.id) and "opencode --session " .. s.id end,
	},
	cursor = {
		names = { "cursor-agent", "agent" },
		plain = "cursor-agent",
		adapter = function() return cursor end,
		argv = function(s) return { "cursor-agent", "--resume", s.id } end,
		command = function(s) return word(s.id) and "cursor-agent --resume " .. s.id end,
	},
}
local resumable_by_program = {}
for key, agent in pairs(resumable) do
	for _, name in ipairs(agent.names or { key }) do
		resumable_by_program[name] = agent
	end
end

local shells = { zsh = true, bash = true, fish = true, sh = true, dash = true, ksh = true, tcsh = true }

local function program(r)
	local argv0 = r and r.foreground and r.foreground.argv0
	return argv0 and (argv0:match("[^/]*$"):gsub("^%-", ""):lower())
end

local function check(value, err)
	if err ~= nil then
		error(err, 0)
	end
	return value
end

--- The snapshot, or nil. A corrupt one is moved aside to `<path>.bad`, so
--- the next save starts afresh.
local function read_snapshot()
	local snapshot = read_json(path)
	if snapshot == false then
		rex.log("warn", "rex-resume: " .. path .. " isn't valid JSON, moved to .bad")
		os.rename(path, path .. ".bad")
		return nil
	end
	return snapshot
end

--- The local directory of a terminal's foreground process, or of the shell
--- under it (a root-owned `sudo` has none). Unlike the OSC 7 `pwd`, this is
--- known as soon as the shell starts and stays local while ssh is running.
local function cwd(r)
	if r.foreground and r.foreground.cwd then
		return r.foreground.cwd
	end
	for _, p in ipairs(r.ancestors or {}) do
		if p.cwd then
			return p.cwd
		end
	end
end

--- The command line that started pid. Only called for programs settings.json
--- allows, since arguments can hold secrets.
local function command_line(pid)
	local r = rex.exec({ "/bin/ps", "-ww", "-o", "args=", "-p", tostring(pid) })
	local line = r and r.ok and r.stdout and r.stdout:gsub("%s+$", "") or ""
	return line ~= "" and line or nil
end

--- The command that brings back a pane's other foreground program, or nil.
local function program_input(r)
	local name = program(r)
	if not name or shells[name] then
		return nil
	end
	local mode, allowed = settings()
	if mode ~= "any_full" and not allowed[name] then
		return nil
	end
	local line = mode == "allow_name" and name or command_line(r.foreground.pid)
	line = line and line:gsub("^%-", "")
	-- ps drops the quoting, so a line with shell syntax in it could run
	-- differently when typed back: `ssh h 'a && b'` would run b here.
	if line and line:find("[^%w%-%._/:=@,+%%~ ]") then
		line = name
	end
	return line and (line .. "\n")
end

--- Whether settings.json lets an agent come back: any of its program names
--- listed allows it.
local function allowed_agent(agent, key)
	local mode, allowed = settings()
	if mode == "any_full" then
		return true
	end
	for _, name in ipairs(agent.names or { key }) do
		if allowed[name] then
			return true
		end
	end
	return false
end

--- What Rex already knows about resuming process pid: whether Rex will
--- restart it itself (a trusted, chosen record), whether a record is the
--- program's own, which this then leaves alone, whether that own record
--- is the trusted one, and whether a detect rule made it.
local sent, report_tries = {}, {}
--- The last report this sent in each pane, by block ID: its pid and key.
local reported = {}
local schedule
local function native_record(session_id, block_id, pid, argv)
	local r = rex.block.call(terminal, "program_resume_records", { session_id = session_id, block_id = block_id })
	local want = argv and table.concat(argv, "\0")
	local trusted, own, own_trusted, detected = false, false, false, false
	for _, rec in ipairs(r and r.records or {}) do
		if rec.owner and rec.owner.pid == pid then
			local command = table.concat(rec.command or {}, "\0")
			local chosen = rec.trusted and rec.chosen
			if chosen and (not want or command == want) then
				trusted = true
			end
			if not (sent[pid] and sent[pid][command]) then
				own = true
				own_trusted = own_trusted or chosen
				detected = detected or (chosen and rec.source == "detected")
			end
		end
	end
	return trusted, own, own_trusted, detected
end

--- Reports argv as the way to resume an agent that has no record of its own,
--- and returns whether Rex will restart it. Rex's answer comes as an event
--- (see the handler at the end); without one, the report is sent once more.
local function report_agent(session_id, block_id, pid, argv, dir)
	local trusted, own = native_record(session_id, block_id, pid, argv)
	if trusted or own then
		return trusted
	end
	local key = pid .. "\0" .. table.concat(argv, "\0")
	local tries = report_tries[key] or 0
	if tries > report_retries then
		return false
	end
	report_tries[key] = tries + 1
	if reporter.report(pid, argv, dir) then
		sent[pid] = sent[pid] or {}
		sent[pid][table.concat(argv, "\0")] = true
		reported[block_id] = { pid = pid, key = key }
		starting = true
	else
		report_tries[key] = math.huge
	end
	return false
end

--- Sends no more reports in a pane, logging why when given.
local function stop_reporting(block_id, why)
	local r = reported[block_id]
	if r and not r.stopped then
		r.stopped = true
		report_tries[r.key] = math.huge
		if why then
			rex.log("warn", "Rex won't resume the program in " .. block_id .. ": " .. why)
		end
	end
end

--- Follows Rex's answer to the reports in a pane: a trusted, chosen record
--- needs no more reports, a rejected or untrusted one won't be taken, and
--- after a clear or exit the pane is typed back again. Every change is saved.
local function resume_changed(ctx, ev)
	local block_id = ctx.block_id
	local r = reported[block_id]
	-- The event is per terminal: a clear, exit or rejection is ours only when
	-- our pid has no record left.
	local listed = false
	for _, rec in ipairs(ev.records or {}) do
		listed = listed or (r ~= nil and rec.owner ~= nil and rec.owner.pid == r.pid)
	end
	if ev.reason == "rejected" and not listed then
		stop_reporting(block_id, "report rejected")
	elseif (ev.reason == "clear" or ev.reason == "owner_exited") and not listed then
		if r then
			report_tries[r.key] = math.huge
			sent[r.pid] = nil
			reported[block_id] = nil
		end
	elseif r then
		for _, rec in ipairs(ev.records or {}) do
			if rec.owner and rec.owner.pid == r.pid then
				if rec.untrusted_reason then
					stop_reporting(block_id, rec.untrusted_reason)
				elseif rec.trusted and rec.chosen then
					stop_reporting(block_id)
				end
			end
		end
	end
	schedule(1)
end

--- A terminal's `session.create` options: its directory, and the command that
--- brings back its foreground program: an agent's conversation when
--- settings.json allows the agent, or another program it allows. The command
--- is typed into a shell, so quitting the program leaves the shell, as before.
--- A program that told Rex itself how to resume, like Claude Code, gets no
--- command: Rex restarts it, and typing it too would start a second one.
--- One a detect rule caught keeps its command for when Rex doesn't.
--- The second value says whether Rex will restart the program itself.
local function terminal_options(session_id, block_id)
	local r = rex.block.call(terminal, "process", { session_id = session_id, block_id = block_id })
	if not r then
		return {}
	end
	local fg = r.foreground
	local _, _, native = settings()
	local own_trusted, detected
	if native and fg and not shells[program(r) or ""] then
		own_trusted, detected = select(3, native_record(session_id, block_id, fg.pid))
	end
	if own_trusted then
		if detected then
			return { cwd = cwd(r), initial_input = program_input(r) }, true
		end
		return { cwd = cwd(r) }
	end
	local agent = fg and resumable_by_program[program(r) or ""]
	if agent and allowed_agent(agent, program(r)) then
		local ok, sess = pcall(agent.adapter().session, { pid = fg.pid, cwd = cwd(r), session_id = session_id, block_id = block_id })
		local command = ok and sess and sess.id and agent.command(sess)
		if command then
			local dir = sess.cwd or cwd(r)
			local trusted = native and report_agent(session_id, block_id, fg.pid, agent.argv(sess), dir)
			return { cwd = dir, initial_input = command .. "\n" }, trusted
		end
		-- Until the session is known, the plain command is kept.
		local n = waits[fg.pid] or 0
		if n < retries then
			waits[fg.pid] = n + 1
			starting = true
		else
			waiting = true
		end
		if agent.plain then
			return { cwd = cwd(r), initial_input = agent.plain .. "\n" }
		end
	end
	return { cwd = cwd(r), initial_input = program_input(r) }
end

local function is_helper(label)
	return label ~= nil and (label:sub(1, 9) == "Sidecar: " or label == "Crabs" or label:sub(1, 5) == "Hub: ")
end

--- Turns a `session.view` layout node into a `session.create` layout node, or
--- nil when nothing in it is kept. Sidecar panes are left out: the
--- rex-sidecar extension opens them again beside the resumed agent.
local function capture(node, view, blocks)
	if node.split then
		local s = node.split
		local before, after = capture(s.before, view, blocks), capture(s.after, view, blocks)
		if not (before and after) then
			return before or after
		end
		return {
			split = {
				direction = s.direction,
				ratio = s.ratio,
				before = before,
				after = after,
			},
		}
	end
	local b = blocks[node.block_id]
	if is_helper(b.label) then
		return nil
	end
	local block = { flavor = b.flavor, label = b.label, options = {} }
	if b.creator_name == terminal then
		local options, native = terminal_options(view.session_id, node.block_id)
		block.options, block.native = options, native or nil
	end
	return { block = block }
end

--- One session as `session.create` arguments, or nil when it has no tiled tab.
local function capture_session(s)
	local view = check(rex.call("session.attach", { session_id = s.session_id })).view
	local windows = {}
	for _, w in ipairs(view.windows) do
		for _, l in ipairs(w.layers) do
			if l.kind == "tiled" and l.layout then
				local blocks = {}
				for _, b in ipairs(l.blocks) do
					blocks[b.block_id] = b
				end
				local layout = capture(l.layout, view, blocks)
				if layout then
					local window = { layout = layout }
					if not w.label:match("^Window %x+$") then
						window.window_label = w.label
					end
					table.insert(windows, window)
				end
			end
		end
	end
	if #windows == 0 then
		return nil
	end
	return { label = view.label, initial_windows = windows }
end

local pending
local function save()
	starting, waiting, pending = false, false, nil
	local out = { instance_id = check(rex.call("server.status")).instance_id, sessions = {} }
	for _, s in ipairs(check(rex.call("session.list")).sessions) do
		table.insert(out.sessions, capture_session(s))
	end
	local f = assert(io.open(path .. ".tmp", "w"))
	f:write(check(rex.json.encode(out, { indent = true })))
	f:close()
	check(os.rename(path .. ".tmp", path))
	if starting then
		schedule(5)
	elseif waiting and not pending then
		schedule(30)
	end
end

-- Changes come in bursts (one split fires several events), so save once
-- a second after the last one.
schedule = function(delay)
	if pending then
		pending:cancel()
	end
	pending = rex.after(delay, save)
end

-- Restoring ------------------------------------------------------------------

--- The sessions once their list has stayed the same for 3 seconds, as Rex's
--- own restore adds them a moment after the server starts; at most 20.
local function settled_sessions()
	local last, same = nil, 0
	for _ = 1, 20 do
		local list = check(rex.call("session.list")).sessions
		local ids = {}
		for _, s in ipairs(list) do
			ids[#ids + 1] = s.session_id
		end
		table.sort(ids)
		local key = table.concat(ids, ",")
		if key == last then
			same = same + 1
			if same >= 3 then
				return list
			end
		else
			last, same = key, 0
		end
		rex.sleep(1)
	end
	return check(rex.call("session.list")).sessions
end

--- A snapshot layout's blocks, in order.
local function saved_panes(node, out)
	out = out or {}
	if node.split then
		saved_panes(node.split.before, out)
		saved_panes(node.split.after, out)
	elseif node.block then
		out[#out + 1] = node.block
	end
	return out
end

--- An open layout's terminal block IDs, in order, without helper panes.
local function open_panes(node, blocks, out)
	out = out or {}
	if node.split then
		open_panes(node.split.before, blocks, out)
		open_panes(node.split.after, blocks, out)
	else
		local b = blocks[node.block_id]
		if b and b.creator_name == terminal and not is_helper(b.label) then
			out[#out + 1] = node.block_id
		end
	end
	return out
end

local function quote(text)
	return "'" .. text:gsub("'", "'\\''") .. "'"
end

--- Half-second steps left to wait for Rex to restart programs itself: 10
--- seconds in all, shared by every pane, so nothing waits long when Rex
--- restarts none.
local native_wait = 20

--- Types a saved command into an open pane once its shell is up: a pane
--- already running a program is left alone. Where Rex was to restart the
--- program itself, it gets its time to do so first.
local function resume_in(session_id, block_id, saved, native)
	local r
	for _ = 1, 20 do
		r = rex.block.call(terminal, "process", { session_id = session_id, block_id = block_id })
		if r and r.foreground then
			break
		end
		rex.sleep(0.5)
	end
	while native and native_wait > 0 and shells[program(r) or ""] do
		native_wait = native_wait - 1
		rex.sleep(0.5)
		r = rex.block.call(terminal, "process", { session_id = session_id, block_id = block_id })
	end
	if not shells[program(r) or ""] then
		return false
	end
	local input = saved.initial_input
	local here = r and cwd(r)
	if saved.cwd and here ~= saved.cwd then
		input = "cd " .. quote(saved.cwd) .. " && " .. input
	end
	local _, err = rex.block.call(terminal, "write", { session_id = session_id, block_id = block_id, data = input })
	if err ~= nil then
		rex.log("warn", "resuming a program: " .. err)
		return false
	end
	return true
end

--- Resumes the programs of a saved session in the open one Rex brought back.
--- Each saved tab is matched by its label, or else its place; each program's
--- pane in it by its directory, or else its place.
local function resume_programs(open, saved)
	local _, _, native = settings()
	local view = check(rex.call("session.attach", { session_id = open.session_id })).view
	local windows = {}
	for _, w in ipairs(view.windows) do
		for _, l in ipairs(w.layers) do
			if l.kind == "tiled" and l.layout then
				local blocks = {}
				for _, b in ipairs(l.blocks) do
					blocks[b.block_id] = b
				end
				windows[#windows + 1] = { label = w.label, panes = open_panes(l.layout, blocks) }
			end
		end
	end
	local taken = {}
	for i, sw in ipairs(saved.initial_windows or {}) do
		local window
		for _, w in ipairs(windows) do
			if sw.window_label and w.label == sw.window_label and not taken[w] then
				window = w
			end
		end
		window = window or (not taken[windows[i]] and windows[i]) or nil
		if window then
			taken[window] = true
			local used, dirs = {}, {}
			local function dir_of(id)
				if dirs[id] == nil then
					local r = rex.block.call(terminal, "process", { session_id = open.session_id, block_id = id })
					dirs[id] = r and cwd(r) or false
				end
				return dirs[id]
			end
			for j, block in ipairs(saved_panes(sw.layout)) do
				local o = block.options or {}
				if o.initial_input then
					local target
					for _, id in ipairs(window.panes) do
						if not target and not used[id] and dir_of(id) == o.cwd then
							target = id
						end
					end
					local at = window.panes[j]
					target = target or (at and not used[at] and at) or nil
					if target then
						used[target] = true
						resume_in(open.session_id, target, o, native and block.native)
					end
				end
			end
		end
	end
end

for _, c in ipairs(check(rex.call("client.list")).clients) do
	if c.info and c.info.label == client_label then
		rex.stop(0)
	end
end
check(rex.call("client.set_label", { label = client_label }))
check(rex.exec({ "mkdir", "-p", (path:match("^(.*)/")) }))

local status = check(rex.call("server.status"))
local snapshot = read_snapshot()

if snapshot and snapshot.instance_id ~= status.instance_id then
	local open = {}
	for _, s in ipairs(settled_sessions()) do
		open[s.label] = s
	end
	for _, s in ipairs(snapshot.sessions) do
		if open[s.label] then
			local ok, err = pcall(resume_programs, open[s.label], s)
			if not ok then
				rex.log("warn", "resuming in " .. s.label .. ": " .. tostring(err))
			end
		else
			for _, w in ipairs(s.initial_windows or {}) do
				for _, block in ipairs(saved_panes(w.layout)) do
					block.native = nil
				end
			end
			local _, err = rex.call("session.create", s)
			if err ~= nil then
				rex.log("warn", "restoring " .. s.label .. ": " .. err)
			end
		end
	end
	-- A session that failed to restore would vanish with the next save.
	os.rename(path, path .. ".prev")
	-- New shells have no process, and so no cwd to capture, for a moment.
	rex.sleep(2)
end
save()

for _, event in ipairs({
	"session_created",
	"session_destroyed",
	"session_label_changed",
	"session_view_changed",
	"window_label_changed",
	"terminal.pwd_changed",
	"terminal.process_changed",
}) do
	rex.on(event, function()
		schedule(1)
	end)
end
rex.on("terminal.program_resume_changed", resume_changed)
