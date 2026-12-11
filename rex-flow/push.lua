-- Push delivery: which chat message each member's pane gets next, whether
-- the pane can take it now, and the one line typed into it. The watcher does
-- the Rex calls and the typing; this file only decides.
--
-- Acks live in <state>/chat/<ws>.acks.json, per member name:
--   { [name] = { joined = n, acked = n } }
-- acked is the number of the last message typed into that member's pane;
-- messages go one at a time in id order, so every earlier one is done too.
-- joined is the last id when the watcher first saw the member: older
-- messages to "all" aren't pushed to it, while ones naming it still are.

local P = {}

--- The chat command, as the notice tells agents to run it.
P.command = (os.getenv("HOME") or "") .. "/.config/rex/extensions/rex-flow/chat"

--- Seconds a pane is left alone after a push: its status and transcript lag
--- behind the Enter, and would still read as idle.
P.cooldown = 10

local function num(id)
	return tonumber(tostring(id or ""):match("^m(%d+)$")) or 0
end

function P.acks_path(state_dir, ws)
	return state_dir .. "/chat/" .. ws .. ".acks.json"
end

--- The acks in `path`; a missing or corrupt file reads as none.
function P.load_acks(path)
	local f = io.open(path, "r")
	if not f then
		return {}
	end
	local text = f:read("*a")
	f:close()
	local ok, value = pcall(rex.json.decode, text)
	return ok and type(value) == "table" and value or {}
end

function P.save_acks(path, acks)
	local tmp = path .. ".tmp"
	local f, err = io.open(tmp, "w")
	if not f then
		return nil, err
	end
	local wrote, werr = f:write(rex.json.encode(acks))
	local closed, cerr = f:close()
	local renamed, rerr = true, nil
	if wrote and closed then
		renamed, rerr = os.rename(tmp, path)
	end
	if not (wrote and closed and renamed) then
		os.remove(tmp)
		return nil, werr or cerr or rerr
	end
	return true
end

--- Gives members seen for the first time an ack entry at the log's last id
--- `last`. Returns whether it added one.
function P.join(acks, members, last)
	local added = false
	for _, m in ipairs(members) do
		if not acks[m.name] then
			acks[m.name] = { joined = last, acked = 0 }
			added = true
		end
	end
	return added
end

--- Whether `m` is pushed to `name`: a task or discussion from someone else,
--- naming it, or to "all" and newer than when it joined.
local function due(m, name, ack)
	if (m.kind ~= "task" and m.kind ~= "discussion") or m.from == name or num(m.id) <= (ack.acked or 0) then
		return false
	end
	if m.to == "all" then
		return num(m.id) > (ack.joined or 0)
	end
	for _, n in ipairs(type(m.to) == "table" and m.to or {}) do
		if n == name then
			return true
		end
	end
	return false
end

--- The next message to push to `name`, oldest first, or nil.
function P.next(messages, name, ack)
	ack = ack or { joined = 0, acked = 0 }
	for _, m in ipairs(messages) do
		if due(m, name, ack) then
			return m
		end
	end
end

--- A member the watcher hasn't seen yet joins after every message so far.
local unseen = { joined = math.huge, acked = 0 }

--- The ids of the tasks and discussions some of `members` still wait for,
--- by the watcher's `acks`.
function P.waiting(messages, members, acks)
	local out = {}
	for _, m in ipairs(messages) do
		for _, member in ipairs(members) do
			if due(m, member.name, acks[member.name] or unseen) then
				out[m.id] = true
				break
			end
		end
	end
	return out
end

--- Seconds after the watcher's last heartbeat that delivery counts as paused.
P.heartbeat_stale = 15

--- Whether the watcher, which pushes tasks and discussions, has stopped: its
--- heartbeat in `state_dir` is missing, unreadable or stale.
function P.delivery_paused(state_dir, now)
	local f = io.open(state_dir .. "/watcher.json", "r")
	if not f then
		return true
	end
	local text = f:read("*a")
	f:close()
	local ok, beat = pcall(rex.json.decode, text)
	local at = ok and type(beat) == "table" and tonumber(beat.at)
	return not at or now - at > P.heartbeat_stale
end

--- "push", "wait" or "never" for a pane:
---   { focused, state = program status (raised or root), idle = adapter's, agent = an agent runs, pushed_at }
--- A pane that's focused, blocked or failed never gets one; an idle one does,
--- by Rex's status or by the agent's transcript; anything else waits.
function P.decide(pane, now)
	if pane.focused or pane.state == "blocked" or pane.state == "error" then
		return "never"
	end
	if not pane.agent or (pane.pushed_at and now - pane.pushed_at < P.cooldown) then
		return "wait"
	end
	if pane.state == "idle" or pane.state == "done" or pane.idle == true then
		return "push"
	end
	return "wait"
end

--- Text that can't restyle the screen or send keys: no escapes or control
--- characters.
local function plain(s)
	s = tostring(s or "")
		:gsub("\27%][^\7\27]*\7", "")
		:gsub("\27%][^\27]*\27\\", "")
		:gsub("\27%[[%d:;<=>?]*[ -/]*[@-~]", "")
		:gsub("\27[@-_]", "")
		:gsub("\194[\128-\159]", "")
		:gsub("[%z\1-\31\127]+", " ")
	return (s:gsub("^%s+", ""):gsub("%s+$", ""))
end

--- The text's first non-empty line, clipped to 80 characters.
function P.subject(text)
	local line = plain(tostring(text or ""):match("^%s*([^\n]*)"))
	local chars = {}
	for ch in line:gmatch("[%z\1-\127\194-\244][\128-\191]*") do
		chars[#chars + 1] = ch
	end
	if #chars > 80 then
		return table.concat(chars, "", 1, 79) .. "…"
	end
	return line
end

--- The line typed into `name`'s pane for message `m`.
function P.notice(m, name)
	return plain(string.format("[chat %s · from %s · you are %s] %s (%s). Read: %s read --thread %s · reply: %s post --reply %s",
		m.id, tostring(m.from), name, P.subject(m.text), m.kind, P.command, m.thread or m.id, P.command, m.id))
end

return P
