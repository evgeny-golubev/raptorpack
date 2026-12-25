-- After a restart of Rex Server, types each pane's command from the record the
-- daemon keeps (internal/resume) into the panes that are back at an idle shell.
-- Only rex.after steps: the plugin's blocks can't draw while a task waits.
local snap = require("extensions.raptorpack.snap")

local M = {}

-- Seconds from the plugin's load to the first look.
M.START = 2
-- The session list settles once it stays the same this long, or after the limit.
M.SETTLED = 3
M.SETTLE_LIMIT = 20
-- Seconds between looks at a session's panes, and how long a pane gets to
-- reach its shell.
M.POLL = 0.5
M.SHELL_LIMIT = 10
-- Extra seconds before a claude pane is typed into, as Rex may restart Claude
-- itself.
M.CLAUDE_WAIT = 5
-- Seconds after Rex's start in which panes are typed into, as resumeTypes in
-- internal/daemon/resume.go: later the user works in them.
M.LIMIT = 300
-- Empties the prompt, where the user may have typed already. i Esc d d i does it in
-- vi mode, and Ctrl-E Ctrl-U in any other: Ctrl-U alone leaves what is after the
-- cursor in bash. In bash's vi command mode a first Esc would eat the d after it, and
-- Ctrl-E would leave vi mode. Ctrl-C would also end the startup files of a shell that
-- still starts.
M.CLEAR = "i\27ddi\5\21"

local terminal = "com.superlogical.terminal"
local shells = { zsh = true, bash = true, fish = true, sh = true, dash = true, ksh = true, tcsh = true }

local started -- Rex's start, as server.status gives it: "2026-12-24T13:30:43.262898Z"

local function log(text)
	rex.log("raptorpack: resume " .. text)
end

local function state_file(name)
	return snap.dir(os.getenv):gsub("snap$", "") .. name
end

local function read(name)
	local f = io.open(state_file(name), "r")
	if not f then
		return nil
	end
	local text = f:read("*a")
	f:close()
	return text
end

local function mark_done(instance)
	local f, err = io.open(state_file("resume.done"), "w")
	if not f then
		return false, err
	end
	local ok, write_err = f:write(instance)
	local closed, close_err = f:close()
	return ok and closed, write_err or close_err
end

--- The record of the instance before `instance`, or nil and why not.
local function record(instance)
	for _, name in ipairs({ "resume.json", "resume.prev.json" }) do
		local text = read(name)
		if text then
			local ok, rec = pcall(rex.json.decode, text)
			if
				not ok
				or type(rec) ~= "table"
				or rec.version ~= 1
				or type(rec.instance) ~= "string"
				or type(rec.panes) ~= "table"
			then
				return nil, name .. " can't be read"
			end
			if rec.instance ~= instance then
				return rec
			end
		end
	end
	return nil, "has no record from before"
end

--- Whether Rex started less than M.LIMIT ago. UTC times in this form sort as text.
local function in_time()
	local now, form = os.time(), "!%Y-%m-%dT%H:%M:%S"
	return type(started) == "string"
		and started:sub(-1) == "Z"
		and started:sub(1, 19) > os.date(form, now - M.LIMIT)
		and started:sub(1, 19) <= os.date(form, now)
end

local function is_shell(proc)
	local name = proc.argv0 or proc.name or ""
	return name:sub(1, 1) == "-" or shells[name:match("[^/]*$")] == true
end

--- Whether the pane's own shell is in the foreground, not a script or a shell
--- inside it.
local function idle(process)
	local fg = process and process.foreground
	if not fg or fg.script or not is_shell(fg) then
		return false
	end
	for _, parent in ipairs(process.ancestors or {}) do
		if is_shell(parent) then
			return false
		end
	end
	return true
end

--- What to type for `pane` into a shell in folder `cwd`, or nil.
local function input(pane, cwd)
	local parts = {}
	if (pane.cwd or "") ~= "" and pane.cwd ~= cwd then
		parts[1] = "cd '" .. pane.cwd:gsub("'", "'\\''") .. "'"
	end
	parts[#parts + 1] = pane.command
	return parts[1] and table.concat(parts, " && ") .. "\r"
end

local function program(pane)
	return (pane.command or ""):match("^%S+")
end

local function type_into(pane, process)
	local text = input(pane, process.foreground.cwd)
	if not text then
		return
	end
	-- A control character in a folder's name would act as a key, even in quotes.
	if text:sub(1, -2):find("%c") then
		log("skipped " .. pane.block_id .. ": a control character in its folder or command")
		return
	end
	if not in_time() then
		log("skipped " .. pane.block_id .. ": too long after Rex's start")
		return
	end
	local _, err = rex.block.call(
		terminal,
		"write",
		{ session_id = pane.session_id, block_id = pane.block_id, data = M.CLEAR .. text }
	)
	if err then
		log("skipped " .. pane.block_id .. ": " .. tostring(err))
	else
		log("typed " .. (program(pane) or "cd") .. " into " .. pane.block_id)
	end
end

local function runs_claude(process)
	local fg = process and process.foreground
	return fg ~= nil and (fg.argv0 or fg.name or ""):match("[^/]*$") == "claude"
end

--- One look at the pane of `entry`: whether it's done with.
local function look(entry, elapsed)
	local waited = elapsed - entry.start
	local pane = entry.pane
	local process, err = rex.block.call(terminal, "process", { session_id = pane.session_id, block_id = pane.block_id })
	if program(pane) == "claude" and runs_claude(process) then
		log("skipped " .. pane.block_id .. ": Claude runs in it already")
		return true
	end
	if waited < 0 then
		return false
	end
	if idle(process) then
		if entry.was_idle then
			type_into(pane, process)
			return true
		end
		entry.was_idle = true
		return false
	end
	if process and entry.was_idle then
		log("skipped " .. pane.block_id .. ": a program started in it")
		return true
	end
	if waited >= M.SHELL_LIMIT then
		log("skipped " .. pane.block_id .. ": " .. (process and "not at an idle shell" or tostring(err)))
		return true
	end
	return false
end

local function poll(entries, elapsed, done)
	local left = {}
	for _, entry in ipairs(entries) do
		if not look(entry, elapsed) then
			left[#left + 1] = entry
		end
	end
	if #left == 0 then
		done()
		return
	end
	rex.after(M.POLL, function()
		poll(left, elapsed + M.POLL, done)
	end)
end

--- The blocks of an attached session, by ID.
local function blocks(attached)
	local out = {}
	for _, w in ipairs(attached.view.windows or {}) do
		for _, l in ipairs(w.layers or {}) do
			for _, b in ipairs(l.blocks or {}) do
				out[b.block_id] = true
			end
		end
	end
	return out
end

--- Resumes the sessions from the i-th on, one at a time: a terminal answers
--- only while its session is attached.
local function resume(sessions, i)
	local session = sessions[i]
	if not session then
		return
	end
	local attached, err = rex.call("session.attach", { session_id = session.id })
	local back = attached and blocks(attached) or {}
	local entries = {}
	for _, pane in ipairs(session.panes) do
		if back[pane.block_id] then
			entries[#entries + 1] = { pane = pane, start = program(pane) == "claude" and M.CLAUDE_WAIT or 0 }
		else
			log("skipped " .. pane.block_id .. ": " .. tostring(err or "Rex didn't bring it back"))
		end
	end
	poll(entries, 0, function()
		if attached then
			rex.call("session.detach", { session_id = session.id })
		end
		resume(sessions, i + 1)
	end)
end

local function by_session(panes)
	local sessions, known = {}, {}
	for _, pane in ipairs(panes) do
		local session = known[pane.session_id]
		if not session then
			session = { id = pane.session_id, panes = {} }
			known[pane.session_id] = session
			sessions[#sessions + 1] = session
		end
		table.insert(session.panes, pane)
	end
	return sessions
end

--- Calls `done` once the session list has settled: Rex brings its sessions
--- back a moment after it starts.
local function settle(done, elapsed, last, since)
	local r = rex.call("session.list")
	local ids = {}
	for _, s in ipairs(r and r.sessions or {}) do
		ids[#ids + 1] = s.session_id
	end
	table.sort(ids)
	local list = r and table.concat(ids, " ")
	if not list or list ~= last then
		since = elapsed
	end
	if elapsed - since >= M.SETTLED or elapsed >= M.SETTLE_LIMIT then
		done()
		return
	end
	rex.after(1, function()
		settle(done, elapsed + 1, list, since)
	end)
end

rex.after(M.START, function()
	local status, err = rex.call("server.status")
	local instance = status and status.instance_id
	if not instance then
		log("found no Rex instance: " .. tostring(err))
		return
	end
	if read("resume.done") == instance then
		return
	end
	started = status.started_at
	if not in_time() then
		log("typed nothing: too long after Rex's start")
		return
	end
	settle(function()
		-- Read only now, when a running daemon has moved the old record away,
		-- or removed it because resume is off.
		local rec, why = record(instance)
		if not rec then
			log(why)
			return
		end
		local ok, write_err = mark_done(instance)
		if not ok then
			log("typed nothing, resume.done not saved: " .. tostring(write_err))
			return
		end
		resume(by_session(rec.panes), 1)
	end, 0)
end)

return M
