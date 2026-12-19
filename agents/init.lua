-- The coding agents the extensions know, behind one interface, so rex-sidecar
-- and rex-crab-pond work the same for each. Load with
--   local agents = dofile(<repo> .. "agents/init.lua")
--
-- Every adapter has:
--   id, name                 "claude", "Claude"
--   theme                    { accent, agent, clock, gradient } hex colour strings
--   matches(p)               whether a process from Rex's `process` call is it
--   session(pane)            the pane's session, or nil; `pane` has pid, cwd,
--                            session_id and block_id
--   subagents(sess, now)     the session's subagents, oldest first
--   idle(sess)               whether the last turn has ended, or nil when unknown
--   resume_argv(sess)        the command that resumes the conversation, or nil
--
-- A session has id, pid, transcript (a JSONL path), cwd, and when known name,
-- started (seconds since 1970), working, model, model_label, effort and
-- status = { window = context tokens, used = percent of it in use, limits =
-- { { label, used, resets_at } } }.
-- A subagent has id, transcript, type, description, finished, running, and
-- when known model, started and updated.
--
-- The transcript readers for the sidecar panel are in rex-sidecar/parsers/,
-- one per adapter ID.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)") or "./"

local A = {}
A.util = dofile(dir .. "util.lua")
local U = A.util
A.claude = dofile(dir .. "claude.lua")(A.util)
A.codex = dofile(dir .. "codex.lua")(A.util)
A.agy = dofile(dir .. "agy.lua")(A.util)
A.pi = dofile(dir .. "pi.lua")(A.util)
A.opencode = dofile(dir .. "opencode.lua")(A.util)
A.cursor = dofile(dir .. "cursor.lua")(A.util)
A.list = { A.claude, A.codex, A.agy, A.pi, A.opencode, A.cursor }
A.by_id = { claude = A.claude, codex = A.codex, agy = A.agy, pi = A.pi, opencode = A.opencode, cursor = A.cursor }

--- The agent a process is, or nil.
function A.of(p)
	for _, adapter in ipairs(A.list) do
		if adapter.matches(p) then
			return adapter
		end
	end
end

--- The agent running in a pane, from its foreground program or one it runs
--- under, and that program's process.
function A.find(foreground, ancestors)
	local adapter = A.of(foreground)
	if adapter then
		return adapter, foreground
	end
	for _, p in ipairs(ancestors or {}) do
		adapter = A.of(p)
		if adapter then
			return adapter, p
		end
	end
end

--- The agent in a `process` call's result, its process, and that process's ID.
function A.in_process(process)
	if not process then
		return nil
	end
	local adapter, p = A.find(process.foreground, process.ancestors)
	if adapter then
		return adapter, p, p and p.pid
	end
	-- The agent may run as a child of the reported foreground (e.g. under a macOS
	-- login-wrapper shell), where Rex reports the wrapper as foreground and has no
	-- ancestors. Scan direct children before giving up.
	local fg = process.foreground
	if not (fg and fg.pid) then
		return nil
	end
	local r = U.exec({ "/usr/bin/pgrep", "-P", tostring(fg.pid) })
	local pids = r and r.ok and r.stdout:gsub("%s+$", ""):gsub("%s+", ",")
	local ps = pids and pids ~= "" and U.exec({ "/bin/ps", "-ww", "-o", "pid=,args=", "-p", pids })
	for line in (ps and ps.ok and ps.stdout or ""):gmatch("[^\n]+") do
		local pid, argv0 = line:match("^%s*(%d+)%s+(%S+)")
		local child = pid and { pid = tonumber(pid), argv0 = argv0, name = argv0:match("[^/]+$"), cwd = fg.cwd }
		local child_adapter = child and A.of(child)
		if child_adapter then
			if not child.cwd then
				local lsof = U.exec({ "/usr/sbin/lsof", "-a", "-p", tostring(child.pid), "-d", "cwd", "-Fn" })
				local cwd = lsof and lsof.ok and lsof.stdout:match("\nn([^\n]+)")
				child.cwd = cwd or fg.cwd
			end
			return child_adapter, child, child.pid
		end
	end
	return nil
end

--- Whether a pane's label is a Hub run's.
function A.is_hub(label)
	return tostring(label or ""):sub(1, 5) == "Hub: "
end

--- A `process` result for a Hub pane, whose agent is a job of run-wrapper.sh,
--- the pane's foreground, with that agent as the foreground; else `process`.
--- `exec` (util.exec, or a non-blocking runner) runs pgrep and ps, so callers
--- going over every pane pass only Hub panes (A.is_hub).
function A.hub_process(process, exec)
	local fg = process and process.foreground
	if not (fg and fg.pid) or A.in_process(process) then
		return process
	end
	local r = exec({ "/usr/bin/pgrep", "-P", tostring(fg.pid) })
	local pids = r and r.ok and r.stdout:gsub("%s+$", ""):gsub("%s+", ",")
	local ps = pids and pids ~= "" and exec({ "/bin/ps", "-ww", "-o", "pid=,args=", "-p", pids })
	for line in (ps and ps.ok and ps.stdout or ""):gmatch("[^\n]+") do
		local pid, argv0 = line:match("^%s*(%d+)%s+(%S+)")
		local child = pid and { pid = tonumber(pid), argv0 = argv0, name = argv0:match("[^/]+$"), cwd = fg.cwd }
		if child and A.of(child) then
			return { foreground = child, ancestors = { fg } }
		end
	end
	return process
end

--- A pane's agent and its session, from a `process` call's result.
function A.session(process, session_id, block_id)
	local adapter, p = A.in_process(process)
	if not adapter or not p.pid then
		return adapter
	end
	local fg = process.foreground or {}
	local sess = adapter.session({ pid = p.pid, cwd = p.cwd or fg.cwd, session_id = session_id, block_id = block_id })
	if sess then
		sess.agent = adapter
	end
	return adapter, sess
end

--- The session holding a block. Rex no longer sets REX_SESSION in a pane, and
--- session calls need a session ID, so it's looked up from the block's ID.
function A.session_of(block_id)
	local env = os.getenv("REX_SESSION")
	if env and env ~= "" then
		return env
	end
	local ok, list = pcall(rex.call, "session.list", {})
	for _, s in ipairs(ok and list and list.sessions or {}) do
		local found, blocks = pcall(rex.call, "session.list_blocks", { session_id = s.session_id })
		for _, b in ipairs(found and blocks and blocks.blocks or {}) do
			if b.block_id == block_id then
				return s.session_id
			end
		end
	end
	return nil
end

--- The theme for an adapter or adapter ID, falling back to Claude's.
function A.theme(agent)
	local adapter = type(agent) == "table" and agent or A.by_id[agent]
	return (adapter and adapter.theme) or A.claude.theme
end

return A
