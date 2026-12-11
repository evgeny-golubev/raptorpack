-- The rex-flow watcher. init.lua starts this file with every config load
-- (`rex do --all watcher.lua`). Chat posts wake it with
-- `client.perform { action = "chat.nudge" }` on the client labelled rex-flow,
-- and it writes a heartbeat to <state>/watcher.json every 5 s, so the UIs can
-- show when delivery is paused. It also keeps <state>/workspaces.json (see
-- workspaces.lua) up to date from pane events, as its only writer, and
-- deletes the chat logs of workspaces gone for 7 days.

local terminal = "com.superlogical.terminal"
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local agents = dofile(dir .. "../agents/init.lua")
local W = dofile(dir .. "workspaces.lua")
local chat = dofile(dir .. "chat.lua")
local home = os.getenv("HOME") or ""
local state_dir = REX_FLOW_STATE_DIR or os.getenv("REX_FLOW_STATE_DIR") or (home .. "/.config/rex/state/rex-flow")
local heartbeat_path = state_dir .. "/watcher.json"
local heartbeat_every = 5
local workspaces_path = state_dir .. "/workspaces.json"

--- Marks this script's server connection: chat posts find the watcher by it,
--- and a second copy started by `rex config reload` sees the first one and quits.
local client_label = "rex-flow"

local function check(value, err)
	if err ~= nil then
		error(err, 0)
	end
	return value
end

--- Runs on every chat change. Later tasks hook delivery in here.
local function wake(args)
	rex.log("debug", "rex-flow: wake " .. rex.json.encode(args or {}))
end

for _, c in ipairs(check(rex.call("client.list")).clients) do
	if c.info and c.info.label == client_label then
		rex.stop(0)
	end
end
check(rex.call("client.set_label", { label = client_label }))

-- The shell's parent is this `rex do` process.
local pid = tonumber((rex.exec({ "/bin/sh", "-c", "echo $PPID" }).stdout or ""):match("%d+"))
local instance_id = check(rex.call("server.status", {})).instance_id
rex.exec({ "/bin/mkdir", "-p", state_dir }, { timeout = 5 })

local function write_heartbeat()
	local tmp = heartbeat_path .. ".tmp." .. tostring(pid)
	local f, err = io.open(tmp, "w")
	if not f then
		rex.log("warn", "rex-flow: writing the heartbeat: " .. tostring(err))
		return
	end
	f:write(rex.json.encode({ pid = pid, at = os.time(), instance_id = instance_id }))
	f:close()
	os.rename(tmp, heartbeat_path)
end

local function heartbeat()
	rex.after(heartbeat_every, heartbeat)
	write_heartbeat()
end
heartbeat()

local state = W.load(workspaces_path)
local written = rex.json.encode(state)

--- Drops workspaces gone for 7 days, with their chat logs, then writes the
--- state when it changed.
local function save()
	for _, ws in ipairs(W.prune(state, os.time())) do
		chat.remove(state_dir, ws)
	end
	local text = rex.json.encode(state)
	if text == written then
		return
	end
	local ok, err = W.save(workspaces_path, state)
	if ok then
		written = text
	else
		rex.log("warn", "rex-flow: writing workspaces: " .. tostring(err))
	end
end

--- A session's view and, per terminal pane, its folder and agent.
local function scan(session)
	local r, err = rex.call("session.view", { session_id = session.session_id })
	if not r then
		error(err or "no view", 0)
	end
	local view = r.view or r
	local panes = {}
	for _, w in ipairs(view.windows or {}) do
		for _, l in ipairs(w.layers or {}) do
			for _, b in ipairs(l.blocks or {}) do
				if (b.creator_name == nil or b.creator_name == terminal) and not W.helper(b.label) then
					local p = rex.block.call(terminal, "process", { session_id = session.session_id, block_id = b.block_id })
					if p then
						local adapter, proc = agents.in_process(p)
						local fg = p.foreground or {}
						panes[b.block_id] = { cwd = (proc and proc.cwd) or fg.cwd, agent = adapter and adapter.id }
					end
				end
			end
		end
	end
	return view, panes
end

local function sync(session)
	local ok, err = pcall(function()
		local view, panes = scan(session)
		W.sync(state, session, view, panes, instance_id, os.time())
	end)
	if not ok then
		rex.log("warn", "rex-flow: registering " .. tostring(session.session_id) .. ": " .. tostring(err))
	end
	save()
end

local function sessions()
	local r = rex.call("session.list", {})
	return r and r.sessions or {}
end

--- Events come in bursts, and a pane started with a command reports its
--- shell before it execs the agent without another event, so a session is
--- looked at once, a second after its first event.
local pending = {}
local function sync_later(session_id)
	if not session_id or pending[session_id] then
		return
	end
	pending[session_id] = true
	rex.after(1, function()
		pending[session_id] = nil
		for _, s in ipairs(sessions()) do
			if s.session_id == session_id then
				sync(s)
			end
		end
	end)
end

local function session_of_block(block_id)
	local _, ws_id = W.member_of(state, block_id)
	return ws_id and state.workspaces[ws_id].session_id
end

local started, start_err = pcall(function()
	local live = {}
	for _, s in ipairs(sessions()) do
		live[s.session_id] = true
		-- Block methods only reach sessions this connection is attached to.
		rex.call("session.attach", { session_id = s.session_id })
		sync(s)
	end
	W.end_sessions(state, live, os.time())
	save()
end)
if not started then
	rex.log("warn", "rex-flow: registering workspaces: " .. tostring(start_err))
end

rex.on("session_created", function(_, ev)
	local _, err = rex.call("session.attach", { session_id = ev.session_id })
	if err ~= nil then
		rex.log("warn", "rex-flow: attaching to a new session: " .. err)
	end
	sync_later(ev.session_id)
end)

rex.on("block_created", function(ctx, ev)
	sync_later(ev.session_id or ctx.session_id)
end)

rex.on("terminal.process_changed", function(ctx)
	sync_later(ctx.session_id)
end)

rex.on("block_closed", function(ctx, ev)
	local session_id = ev.session_id or ctx.session_id or session_of_block(ev.block_id)
	if W.unregister(state, ev.block_id) then
		save()
	end
	sync_later(session_id)
end)

-- Requests to this client wait in line, so every one gets a reply.
rex.on("client_perform_requested", function(_, ev)
	if ev.action ~= "chat.nudge" then
		rex.call("client.reply", {
			call_id = ev.call_id,
			error = { code = "not_supported", message = "rex-flow offers only chat.nudge" },
		})
		return
	end
	local ok, err = pcall(wake, ev.args)
	if not ok then
		rex.log("warn", "rex-flow: wake: " .. tostring(err))
	end
	rex.call("client.reply", { call_id = ev.call_id, result = { ok = ok } })
end)
