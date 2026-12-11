-- The workspace chat: one append-only log per workspace at
-- <state>/chat/<ws>.jsonl, one message per line:
--   { id = "m<n>", ts, from, to = { name, ... } or "all", thread, kind, text, round? }
-- kind is task, discussion, reply or note. A task or discussion without a
-- thread starts one: its thread is its own id.

local C = {}

--- Lock attempts, 0.1 s apart, before a post gives up (5 s).
C.lock_tries = 50

-- rex.sleep is missing in init.lua (scripts only), so callers wait with /bin/sleep.
function C.sleep(seconds)
	rex.exec({ "/bin/sleep", tostring(seconds) }, { timeout = seconds + 2 })
end

local logged = {}

local function warn(msg)
	if rex.log then
		rex.log("warn", msg)
	end
end

function C.path(state_dir, ws)
	return state_dir .. "/chat/" .. ws .. ".jsonl"
end

function C.acks_path(state_dir, ws)
	return state_dir .. "/chat/" .. ws .. ".acks.json"
end

--- Deletes a workspace's chat files.
function C.remove(state_dir, ws)
	os.remove(C.path(state_dir, ws))
	os.remove(C.acks_path(state_dir, ws))
end

--- The number in an id like m42, or nil.
function C.num(id)
	return tonumber(tostring(id or ""):match("^m(%d+)$"))
end

local function decode(line)
	local ok, m = pcall(rex.json.decode, line)
	if ok and type(m) == "table" and C.num(m.id) then
		return m
	end
end

--- Every message in the log, oldest first. A line still being written (no
--- newline yet) is left for the next read; a bad line is skipped and logged once.
function C.load(path)
	local f = io.open(path, "rb")
	if not f then
		return {}
	end
	local text = f:read("*a")
	f:close()
	local out = {}
	for line in text:gmatch("([^\n]*)\n") do
		if line:find("%S") then
			local m = decode(line)
			if m then
				out[#out + 1] = m
			elseif not logged[path .. "\n" .. line] then
				logged[path .. "\n" .. line] = true
				warn("rex-flow: skipping a bad chat line in " .. path .. ": " .. line:sub(1, 120))
			end
		end
	end
	return out
end

--- The message with `id`, or nil.
function C.find(messages, id)
	for _, m in ipairs(messages) do
		if m.id == id then
			return m
		end
	end
end

--- The last id's number, from the newest good line, and whether the file
--- ends with a newline (a crashed write may have left a partial line).
local function last_id(path)
	local f = io.open(path, "rb")
	if not f then
		return 0, true
	end
	local size = f:seek("end")
	local from = math.max(0, size - 65536)
	f:seek("set", from)
	local tail = f:read("*a") or ""
	f:close()
	local ends = size == 0 or tail:sub(-1) == "\n"
	local lines = {}
	for line in tail:gmatch("[^\n]+") do
		lines[#lines + 1] = line
	end
	for i = #lines, 1, -1 do
		local m = decode(lines[i])
		if m then
			return C.num(m.id), ends
		end
	end
	local all = from > 0 and C.load(path) or {}
	return all[#all] and C.num(all[#all].id) or 0, ends
end

local function lock(path)
	local dir = path .. ".lock"
	for i = 1, C.lock_tries do
		if rex.exec({ "/bin/mkdir", dir }, { timeout = 5 }).ok then
			return dir
		end
		if i < C.lock_tries then
			C.sleep(0.1)
		end
	end
	-- A post killed while holding the lock leaves it behind; it is held for
	-- milliseconds, so one older than a minute is taken over. The takeover
	-- has its own lock, and checks the age again under it, so two waiters
	-- can't both remove and take it. A takeover killed midway leaves its own
	-- lock behind; it isn't cleared here, as checking its age and removing it
	-- can't be done as one step, so two waiters could both take it over.
	local took = rex.exec({
		"/bin/sh",
		"-c",
		'if [ -n "$(/usr/bin/find "$1.takeover" -maxdepth 0 -mmin +1 2>/dev/null)" ]; then\n'
			.. '  if [ -n "$(/usr/bin/find "$1" -maxdepth 0 -mmin +1 2>/dev/null)" ]; then echo stale; fi; exit 1\n'
			.. 'fi\n'
			.. 'mkdir "$1.takeover" 2>/dev/null || exit 1; rc=1\n'
			.. 'if [ -n "$(/usr/bin/find "$1" -maxdepth 0 -mmin +1 2>/dev/null)" ] && rmdir "$1" && mkdir "$1"; then rc=0; fi\n'
			.. 'rmdir "$1.takeover"; exit $rc',
		"sh",
		dir,
	}, { timeout = 5 })
	if took.ok then
		return dir
	end
	if (took.stdout or ""):find("stale", 1, true) then
		local msg = "the chat log is locked by a killed post: remove " .. dir .. " and " .. dir .. ".takeover"
		warn("rex-flow: " .. msg)
		return nil, msg
	end
	return nil, "the chat log is busy (lock " .. dir .. ")"
end

--- Appends `msg` with the next id under the log's lock and returns it.
function C.append(path, msg)
	rex.exec({ "/bin/mkdir", "-p", (path:match("^(.*)/")) }, { timeout = 5 })
	local held, err = lock(path)
	if not held then
		return nil, err
	end
	local ok, res, werr = pcall(function()
		local n, ends = last_id(path)
		msg.id = "m" .. (n + 1)
		msg.thread = msg.thread or msg.id
		local f, oerr = io.open(path, "ab")
		if not f then
			return nil, oerr
		end
		local wrote, write_err = f:write((ends and "" or "\n") .. rex.json.encode(msg) .. "\n")
		local closed, close_err = f:close()
		if not (wrote and closed) then
			return nil, write_err or close_err
		end
		return msg
	end)
	rex.exec({ "/bin/rmdir", held }, { timeout = 5 })
	if not ok then
		return nil, tostring(res)
	end
	return res, werr
end

--- Messages after the cursor `opts.since` that match `opts`: thread, round,
--- from, and not_from. Returns them and
--- the new cursor: the last id read, or `since` when there is none.
function C.read(path, opts)
	opts = opts or {}
	local since = C.num(opts.since) or 0
	local out, cursor = {}, opts.since
	for _, m in ipairs(C.load(path)) do
		if C.num(m.id) > since then
			cursor = m.id
			if (opts.thread == nil or m.thread == opts.thread)
				and (opts.round == nil or m.round == opts.round)
				and (opts.from == nil or m.from == opts.from)
				and (opts.not_from == nil or m.from ~= opts.not_from) then
				out[#out + 1] = m
			end
		end
	end
	return out, cursor
end

--- Everyone who posted in or was addressed in `thread`, except `name`, in
--- order of appearance; "all" when the thread went to all or there is no
--- one else.
function C.participants(messages, thread, name)
	local seen, out = { [name or ""] = true, all = true }, {}
	local function add(n)
		if not seen[n] then
			seen[n] = true
			out[#out + 1] = n
		end
	end
	for _, m in ipairs(messages) do
		if m.thread == thread then
			if m.to == "all" then
				return "all"
			end
			add(m.from)
			for _, n in ipairs(type(m.to) == "table" and m.to or {}) do
				add(n)
			end
		end
	end
	return #out > 0 and out or "all"
end

--- `s` without terminal escape sequences or C1 controls.
function C.strip_escapes(s)
	return (tostring(s or "")
		:gsub("\27%][^\7\27]*\7", "")
		:gsub("\27%][^\27]*\27\\", "")
		:gsub("\27%[[%d:;<=>?]*[ -/]*[@-~]", "")
		:gsub("\27[@-_]", "")
		:gsub("\194[\128-\159]", ""))
end

--- One line that can't restyle the screen or send keys; tabs stay.
local function inert(s)
	return (C.strip_escapes(s):gsub("[%z\1-\8\10-\31\127]", ""))
end

local function to_text(to)
	return inert(type(to) == "table" and table.concat(to, ", ") or tostring(to))
end

--- Messages as text: a header line each, then the text indented.
function C.format(messages)
	local out = {}
	for _, m in ipairs(messages) do
		local about = { inert(m.kind or "?") }
		if m.thread and m.thread ~= m.id then
			about[1] = about[1] .. " in " .. inert(m.thread)
		end
		if m.round then
			about[#about + 1] = "round " .. inert(m.round)
		end
		out[#out + 1] = string.format("[%s] %s → %s (%s) %s", inert(m.id), inert(m.from), to_text(m.to),
			table.concat(about, ", "), os.date("%H:%M", tonumber(m.ts) or 0))
		for line in (tostring(m.text or "") .. "\n"):gmatch("([^\n]*)\n") do
			out[#out + 1] = "  " .. inert(line)
		end
		out[#out + 1] = ""
	end
	return table.concat(out, "\n")
end

return C
