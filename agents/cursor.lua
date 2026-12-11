-- The Cursor CLI adapter (cursor-agent). Each chat is a SQLite file,
-- ~/.cursor/chats/<md5 of the workspace path>/<chatId>/store.db: `meta` key
-- "0" holds hex JSON (agentId, latestRootBlobId, name, createdAt in ms,
-- lastUsedModel), and `blobs` holds the root blob, a protobuf list of
-- message ids (field 1, 32-byte sha256 each), and the messages as AI-SDK
-- JSON. A pane's chat is:
--   1. the one named with --resume on its command line;
--   2. else the folder's newest chat created since this cursor-agent started
--      that isn't a subagent's (meta subagentInfo) and another live pane
--      doesn't hold.
-- The sidecar reads transcripts from JSONL files, so the chat's messages are
-- copied in order to ~/.config/rex/state/cursor/<chatId>.jsonl, again
-- whenever the chat's root blob changes, each with a rexId and, when known,
-- a rexAt time; see M.sync.
return function(U)
	local M = {
		id = "cursor",
		name = "Cursor",
		theme = {
			accent = "#2DD4BF", -- Teal
			agent = "#99F6E4", -- Seafoam
			clock = "#14B8A6", -- Deep Teal
			gradient = { "#0D9488", "#2DD4BF", "#99F6E4" },
		},
	}

	M.cache_ttl = 3
	local start_slack = 2
	local batch = 200

	function M.chats_dir()
		return U.home .. "/.cursor/chats"
	end

	function M.state_dir()
		return U.home .. "/.config/rex/state/cursor"
	end

	function M.matches(p)
		if p == nil or p.argv0 == nil then
			return false
		end
		local name = U.basename(p.argv0):lower()
		return name == "cursor-agent" or name == "agent"
	end

	--- The chat ID given with --resume on a command line, or nil.
	function M.resume_arg(args)
		args = " " .. tostring(args or "") .. " "
		return args:match("%s%-%-resume[= ]+(%w[%w%-]*)")
	end

	local hashes = {}
	--- The folder Cursor keeps a workspace's chats in.
	function M.folder(cwd)
		if not hashes[cwd] then
			local r = U.exec({ "/sbin/md5", "-q", "-s", cwd })
			local hash = r and r.ok and r.stdout:match("^(%x+)")
			if not hash then
				return nil
			end
			hashes[cwd] = hash
		end
		return M.chats_dir() .. "/" .. hashes[cwd]
	end

	local function unhex(s)
		return (s:gsub("%x%x", function(h)
			return string.char(tonumber(h, 16))
		end))
	end

	--- A chat's meta table, or nil.
	function M.meta(db)
		local rows = U.sqlite(db, "SELECT value FROM meta WHERE key = '0'")
		local hex = rows and rows[1] and rows[1].value
		if type(hex) ~= "string" or hex == "" or #hex % 2 == 1 or hex:find("[^%x]") then
			return nil
		end
		local ok, meta = pcall(rex.json.decode, unhex(hex))
		return ok and type(meta) == "table" and meta or nil
	end

	--- The message ids of a root blob given as hex, in order, or nil when it
	--- doesn't start with one. Fields after the ids are other chat state.
	function M.root_ids(hex)
		hex = tostring(hex or ""):lower()
		local ids, at = {}, 1
		while hex:sub(at, at + 3) == "0a20" do
			local id = hex:sub(at + 4, at + 67)
			if #id < 64 then
				return nil
			end
			ids[#ids + 1] = id
			at = at + 68
		end
		return #ids > 0 and ids or nil
	end

	--- The root blob each chat was last copied at, and whether old copies
	--- were cleared this run. Blob ids are content hashes, so a chat whose
	--- root is unchanged has the same messages.
	local synced, pruned = {}, false

	--- Copies the chat's messages, in root order, to its JSONL file and
	--- returns the path, or nil when the chat can't be read.
	function M.sync(id, dir, root)
		local path = M.state_dir() .. "/" .. id .. ".jsonl"
		if root and synced[id] == root then
			return path
		end
		local db = dir .. "/store.db"
		local rows = U.sqlite(db, "SELECT hex(data) AS data FROM blobs WHERE id = " .. U.quote(tostring(root or "")))
		local ids = rows and rows[1] and M.root_ids(rows[1].data)
		if not ids then
			return nil
		end
		local data = {}
		for first = 1, #ids, batch do
			local quoted = {}
			for i = first, math.min(first + batch - 1, #ids) do
				quoted[#quoted + 1] = U.quote(ids[i])
			end
			local found = U.sqlite(db, "SELECT id, CAST(data AS TEXT) AS data FROM blobs WHERE id IN (" .. table.concat(quoted, ",") .. ")")
			if not found then
				return nil
			end
			for _, row in ipairs(found) do
				data[row.id] = row.data
			end
		end
		-- Each line starts with its message's id and, for a message that came
		-- after the first copy, when a copy first saw it: Cursor keeps no times.
		local seen, old = {}, io.open(path, "rb")
		if old then
			for line in old:lines() do
				local mid, at = line:match('^{"rexId":"(%x+)","rexAt":(%d+),')
				if mid then
					seen[mid] = tonumber(at)
				else
					mid = line:match('^{"rexId":"(%x+)",')
					if mid then
						seen[mid] = false
					end
				end
			end
			old:close()
		end
		-- A copy in the older format, with no ids, counts as no copy.
		local stamp = next(seen) and tostring(os.time())
		local lines = {}
		for _, mid in ipairs(ids) do
			local text = data[mid]
			if text == nil then
				-- A message not in the store yet: the last full copy stays
				-- until the next look.
				return old and path or nil
			end
			if type(text) == "string" and text:find("^%s*{") then
				local at = seen[mid]
				if at == nil then
					at = stamp
				end
				-- Raw newlines in JSON can only be whitespace between tokens.
				local body = text:gsub("[\r\n]", " "):gsub("^%s*{%s*", "")
				if not body:find("^}") then
					lines[#lines + 1] = '{"rexId":"' .. mid .. '",' .. (at and ('"rexAt":' .. at .. ",") or "") .. body
				end
			end
		end
		local state = M.state_dir()
		if not pruned then
			pruned = true
			U.exec({ "/usr/bin/find", state, "-name", "*.jsonl", "-mtime", "+30", "-delete" })
		end
		U.exec({ "/bin/mkdir", "-p", state })
		local tmp = path .. "." .. tostring(math.random(1, 1e9)) .. ".tmp"
		local f = io.open(tmp, "wb")
		if not f then
			return nil
		end
		local wrote = f:write(table.concat(lines, "\n"), #lines > 0 and "\n" or "")
		local closed = f:close()
		if not (wrote and closed) or not os.rename(tmp, path) then
			os.remove(tmp)
			return nil
		end
		synced[id] = root
		return path
	end

	--- The chat a live pane holds: chat ID -> { pid, started, choices }, where
	--- choices counts the new chats it could pick from. Only panes this Lua
	--- process looked at are known.
	local held = {}
	local cache = {}

	--- Whether `pid` may take a chat: it isn't held by another live pane, or
	--- the holder started before it and has another chat to fall back on (a
	--- later pane is the closer match for a chat both could have started).
	local function free(chat, pid, started)
		local h = held[chat]
		if not h or h.pid == pid then
			return true
		end
		if not U.started(h.pid) then
			held[chat] = nil
			return true
		end
		return (h.started or 0) < (started or 0) and (h.choices or 0) > 1
	end

	local function hold(chat, pid, started, choices)
		for id, h in pairs(held) do
			if h.pid == pid and id ~= chat then
				held[id] = nil
			end
		end
		local h = held[chat]
		if not h then
			-- Checked only when a pane takes a new chat, as each check runs ps.
			for id, other in pairs(held) do
				if other.pid ~= pid and not U.started(other.pid) then
					held[id] = nil
				end
			end
		end
		if h and h.pid ~= pid then
			-- The earlier holder looks again rather than keep a cached chat.
			local prefix = tostring(h.pid) .. "\0"
			for key in pairs(cache) do
				if key:sub(1, #prefix) == prefix then
					cache[key] = nil
				end
			end
		end
		held[chat] = { pid = pid, started = started, choices = choices }
	end

	--- The folders of the chats whose database changed since `since`.
	local function recent(folder, since)
		local r = U.exec({ "/usr/bin/find", folder, "-mindepth", "2", "-maxdepth", "2", "(", "-name", "store.db", "-o", "-name",
			"store.db-wal", ")", "-exec", "/usr/bin/stat", "-f", "%m %N", "{}", "+" })
		local latest = {}
		for mtime, file in ((r and r.stdout) or ""):gmatch("(%d+) ([^\n]+)") do
			local dir = file:match("^(.*)/store%.db")
			local t = tonumber(mtime)
			if dir and t >= since and t > (latest[dir] or 0) then
				latest[dir] = t
			end
		end
		local out = {}
		for dir in pairs(latest) do
			out[#out + 1] = dir
		end
		return out
	end

	function M.session(pane)
		local key = tostring(pane.pid) .. "\0" .. tostring(pane.cwd)
		local now = os.time()
		local hit = cache[key]
		if hit and now - hit.at < M.cache_ttl then
			return hit.sess
		end
		local started = U.started(pane.pid, now)
		local folder = pane.cwd and M.folder(pane.cwd)
		local chat, dir, meta
		local choices = 0
		local resume = M.resume_arg(U.args(pane.pid))
		if resume then
			dir = folder and folder .. "/" .. resume
			meta = dir and M.meta(dir .. "/store.db")
			chat = meta and resume
		elseif folder and started then
			local best
			for _, d in ipairs(recent(folder, started - start_slack)) do
				local m = M.meta(d .. "/store.db")
				local created = m and tonumber(m.createdAt)
				local id = U.basename(d)
				-- The ID names a file and is typed into a shell on restore.
				-- A subagent's chat sits beside its parent's.
				if id:match("^%w[%w%-]*$") and created and created / 1000 >= started - start_slack and not m.subagentInfo then
					choices = choices + 1
					if (not best or created > best.created) and free(id, pane.pid, started) then
						best = { id = id, dir = d, meta = m, created = created }
					end
				end
			end
			if best then
				chat, dir, meta = best.id, best.dir, best.meta
			end
		end
		local sess
		if chat then
			hold(chat, pane.pid, started, choices)
			local transcript = M.sync(chat, dir, meta.latestRootBlobId)
			if transcript then
				sess = {
					id = chat,
					pid = pane.pid,
					cwd = pane.cwd,
					transcript = transcript,
					name = meta.name,
					started = started,
					model = meta.lastUsedModel,
					model_label = M.model_label(meta.lastUsedModel),
					status = { limits = {} },
				}
			end
		end
		U.expire(cache, now, M.cache_ttl)
		cache[key] = { at = now, sess = sess }
		return sess
	end

	--- "Auto" for Cursor's auto-* picks, else the model as Cursor names it.
	function M.model_label(model)
		if type(model) ~= "string" then
			return nil
		end
		return model:match("^auto") and "Auto" or model
	end

	--- The Task call `call_id` in a parent's copy and whether its result is
	--- there.
	local function task_call(path, call_id)
		local f = io.open(path, "rb")
		if not f then
			return nil, false
		end
		local args, done = nil, false
		local needle = '"toolCallId":"' .. call_id .. '"'
		for line in f:lines() do
			if line:find(needle, 1, true) then
				local ok, r = pcall(rex.json.decode, line)
				for _, part in ipairs(ok and type(r) == "table" and type(r.content) == "table" and r.content or {}) do
					if type(part) == "table" and part.toolCallId == call_id then
						if part.type == "tool-call" and type(part.args) == "table" then
							args = part.args
						elseif part.type == "tool-result" then
							done = true
						end
					end
				end
			end
		end
		f:close()
		return args, done
	end

	--- Whether a copy's last message ends the turn: true for an answer that
	--- calls no tools, false for any other message, nil when it has none.
	local function turn_ended(path)
		local f = path and io.open(path, "rb")
		if not f then
			return nil
		end
		local last
		for line in f:lines() do
			if line:find("%S") then
				last = line
			end
		end
		f:close()
		local ok, r = pcall(rex.json.decode, last or "")
		if not (ok and type(r) == "table") then
			return nil
		end
		if r.role ~= "assistant" then
			return false
		end
		if type(r.content) == "string" then
			return r.content:find("%S") ~= nil
		end
		local text = false
		for _, part in ipairs(type(r.content) == "table" and r.content or {}) do
			if type(part) == "table" and part.type == "tool-call" then
				return false
			end
			text = text or (type(part) == "table" and part.type == "text" and tostring(part.text or ""):find("%S") ~= nil)
		end
		return text
	end

	--- Whether the last turn has ended, from the end of the chat's copy.
	function M.idle(sess)
		return turn_ended(sess.transcript)
	end

	function M.resume_argv(sess)
		return sess.id and { "cursor-agent", "--resume", sess.id } or nil
	end

	--- The subagents a chat started: chats in its folder whose meta names it
	--- as their parent. One is finished once its copy ends with an answer or
	--- the parent has the Task call's result; Cursor saves the parent's call
	--- only then, so the description comes late. Cursor may remove a
	--- finished subagent's chat.
	function M.subagents(sess, _, done)
		local folder = sess and sess.cwd and M.folder(sess.cwd)
		if not folder then
			return {}
		end
		done = done or {}
		local out = {}
		for _, d in ipairs(recent(folder, (sess.started or os.time()) - start_slack)) do
			local id = U.basename(d)
			local m = id:match("^%w[%w%-]*$") and M.meta(d .. "/store.db")
			local info = m and type(m.subagentInfo) == "table" and m.subagentInfo
			if info and info.parentAgentId == sess.id then
				local args, finished = task_call(sess.transcript, tostring(info.toolCallId or ""))
				local transcript = done[id] and (M.state_dir() .. "/" .. id .. ".jsonl") or M.sync(id, d, m.latestRootBlobId)
				finished = finished or turn_ended(transcript) == true
				out[#out + 1] = {
					id = id,
					transcript = transcript,
					type = info.typeName,
					description = args and args.description or nil,
					finished = finished,
					running = not finished,
					started = tonumber(m.createdAt) and m.createdAt / 1000 or nil,
				}
			end
		end
		table.sort(out, function(a, b)
			return (a.started or 0) < (b.started or 0)
		end)
		return out
	end

	return M
end
