-- The rex-flow watcher. init.lua starts this file with every config load
-- (`rex do --all watcher.lua`). Chat posts wake it with
-- `client.perform { action = "chat.nudge" }` on the client labelled rex-flow,
-- and it writes a heartbeat to <state>/watcher.json every 5 s, so the UIs can
-- show when delivery is paused. It also keeps <state>/workspaces.json (see
-- workspaces.lua) up to date from pane events, as its only writer, and
-- deletes the chat logs of workspaces gone for 7 days. It pushes each task
-- and discussion into its recipients' panes as one notice line (push.lua),
-- after a nudge, on pane events and every 2 s. hub_run asks it, with
-- `hub.join`, to make a Hub interactive or partner pane a member. It keeps
-- how each running partner resumes on its run record, and after a restart
-- opens the partners of the earlier server again (restore.lua).

local terminal = "com.superlogical.terminal"
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local agents = dofile(dir .. "../agents/init.lua")
local W = dofile(dir .. "workspaces.lua")
local chat = dofile(dir .. "chat.lua")
local core = dofile(dir .. "core.lua")
local P = dofile(dir .. "push.lua")
local R = dofile(dir .. "restore.lua")
local home = os.getenv("HOME") or ""
local state_dir = W.state_dir()
local heartbeat_path = state_dir .. "/watcher.json"
local heartbeat_every = 5
local workspaces_path = W.path()
local push_every = 2
local hub_dir = core.state_dir()
local log_path = (state_dir:match("^(.*)/[^/]+/?$") or ".") .. "/rex-flow.log"

--- Marks this script's server connection: chat posts find the watcher by it,
--- and a second copy started by `rex config reload` sees the first one and quits.
local client_label = "rex-flow"

local function check(value, err)
	if err ~= nil then
		error(err, 0)
	end
	return value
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
rex.exec({ "/bin/mkdir", "-p", state_dir .. "/chat" }, { timeout = 5 })

local function write_heartbeat()
	local tmp = heartbeat_path .. ".tmp." .. tostring(pid)
	local f, err = io.open(tmp, "w")
	if not f then
		rex.log("warn", "rex-flow: writing the heartbeat: " .. tostring(err))
		return
	end
	local wrote, werr = f:write(rex.json.encode({ pid = pid, at = os.time(), instance_id = instance_id }))
	local closed, cerr = f:close()
	if not (wrote and closed) then
		os.remove(tmp)
		rex.log("warn", "rex-flow: writing the heartbeat: " .. tostring(werr or cerr))
		return
	end
	local renamed, rerr = os.rename(tmp, heartbeat_path)
	if not renamed then
		os.remove(tmp)
		rex.log("warn", "rex-flow: writing the heartbeat: " .. tostring(rerr))
	end
end

-- Read before this watcher's first heartbeat replaces it.
local last_alive = R.last_alive(heartbeat_path, instance_id)

local remember_partners, restore_partners

local function heartbeat()
	rex.after(heartbeat_every, heartbeat)
	write_heartbeat()
	if remember_partners then
		local ok, err = pcall(remember_partners)
		if not ok then
			rex.log("warn", "rex-flow: saving how partners resume: " .. tostring(err))
		end
	end
end
heartbeat()

local function save_acks(path, acks)
	local ok, err = P.save_acks(path, acks)
	if not ok then
		rex.log("warn", "rex-flow: writing acks: " .. tostring(err))
	end
	return ok
end

local state = W.load(workspaces_path)
local written = rex.json.encode(state)

--- Gives new members their ack entry, at the log's last id, and returns
--- the workspace's members, messages and acks.
local function join(ws_id)
	local members = W.members(state, ws_id)
	local messages = chat.load(chat.path(state_dir, ws_id))
	local path = chat.acks_path(state_dir, ws_id)
	local acks = P.load_acks(path)
	if #members > 0 and P.join(acks, members, messages[#messages] and chat.num(messages[#messages].id) or 0) then
		save_acks(path, acks)
	end
	return members, messages, acks, path
end

--- Drops workspaces gone for 7 days, with their chat logs, then writes the
--- state when it changed. New members join the push before chat can see
--- them, so no message to all posted meanwhile is missed.
local function save()
	for _, ws in ipairs(W.prune(state, os.time())) do
		chat.remove(state_dir, ws)
	end
	local text = rex.json.encode(state)
	if text == written then
		return
	end
	for ws_id, ws in pairs(state.workspaces) do
		if not ws.gone_at then
			join(ws_id)
		end
	end
	local ok, err = W.save(workspaces_path, state)
	if ok then
		written = text
	else
		rex.log("warn", "rex-flow: writing workspaces: " .. tostring(err))
	end
end

local function view_of(session_id)
	local r, err = rex.call("session.view", { session_id = session_id })
	return r and (r.view or r), err
end

--- When each pane last got a notice, for push.lua's cooldown.
local pushed = {}

--- The last message id typed to each member, by workspace and name, so a
--- failed acks write doesn't push it again. Ids count per workspace log.
local sent = {}

--- By workspace and pane, the message id whose notice was pasted without
--- its Enter, so it isn't pasted twice.
local unsent = {}

local function focused_in(view, block_id)
	for _, w in ipairs(view.windows or {}) do
		if w.window_id == view.active_window_id and w.focused_block_id == block_id then
			return true
		end
	end
	return false
end

--- Whether the pane is still in the tab, in any of its layers.
local function in_window(view, window_id, block_id)
	for _, w in ipairs(view.windows or {}) do
		if w.window_id == window_id then
			for _, l in ipairs(w.layers or {}) do
				for _, b in ipairs(l.blocks or {}) do
					if b.block_id == block_id then
						return true
					end
				end
			end
		end
	end
	return false
end

--- What push.lua needs to know about a member's pane.
local function pane_of(session_id, view, block_id)
	local focused = focused_in(view, block_id)
	local where = { session_id = session_id, block_id = block_id }
	local status = rex.block.call(terminal, "program_status", where)
	local root, raised = agents.util.root_status(status and status.records)
	-- Members are agent panes, so one without an agent found is a Hub run.
	local process = agents.hub_process(rex.block.call(terminal, "process", where), agents.util.exec)
	local adapter, sess = agents.session(process, session_id, block_id)
	local idle
	if adapter and sess and adapter.idle then
		idle = adapter.idle(sess)
	end
	return { focused = focused, state = (raised or root or {}).state, idle = idle, agent = adapter ~= nil, pushed_at = pushed[block_id] }
end

--- Pastes the line and presses Enter; `pasted` skips the paste. On failure
--- the third result says whether the line sits in the pane's input.
local function type_line(session_id, block_id, line, pasted)
	local writes = core.input_writes(line)
	for i = pasted and 2 or 1, #writes do
		if i > 1 then
			rex.sleep(core.enter_delay)
			-- Someone may have focused the pane during the pause: Enter would send
			-- their input too, so the notice is left pasted for a later Enter.
			local view = view_of(session_id)
			if not view or focused_in(view, block_id) then
				return nil, "the pane was focused before Enter", true
			end
		end
		local r, err = rex.block.call(terminal, "input", { session_id = session_id, block_id = block_id, parts = writes[i] })
		if not r then
			return nil, err or "input failed", i > 1
		end
	end
	return true
end

local function log_size(path)
	local f = io.open(path, "rb")
	if not f then
		return 0
	end
	local size = f:seek("end")
	f:close()
	return size
end

--- Per workspace, the log size and member names when nothing was left to
--- push, so an unchanged quiet workspace isn't read again.
local quiet = {}

local function deliver_ws(ws_id, ws, views, now)
	local names = {}
	for _, m in ipairs(W.members(state, ws_id)) do
		names[#names + 1] = m.name
	end
	local key = log_size(chat.path(state_dir, ws_id)) .. " " .. table.concat(names, " ")
	if #names == 0 or quiet[ws_id] == key then
		return
	end
	local members, messages, acks, acks_path = join(ws_id)
	local pending = false
	for _, member in ipairs(members) do
		local ack = acks[member.name]
		local sent_key = ws_id .. "\0" .. member.name
		local mine = sent[sent_key]
		if mine and mine <= (ack and ack.acked or 0) then
			sent[sent_key], mine = nil, nil
		end
		if mine then
			-- A typed notice whose ack wasn't saved: saved now, or the workspace
			-- isn't left quiet, so a later pass tries again.
			ack = { joined = ack and ack.joined or 0, acked = mine }
			acks[member.name] = ack
			if save_acks(acks_path, acks) then
				sent[sent_key] = nil
			else
				pending = true
			end
		end
		local m = P.next(messages, member.name, ack)
		if m then
			pending = true
			views[ws.session_id] = views[ws.session_id] or view_of(ws.session_id)
			-- Without a view the focused pane can't be told apart, and a pane moved to
			-- another tab waits for the sync that moves its membership; a later pass
			-- tries again.
			local view = views[ws.session_id]
			if view and in_window(view, ws.window_id, member.block_id) and P.decide(pane_of(ws.session_id, view, member.block_id), now) == "push" then
				local left_key = ws_id .. "\0" .. member.block_id
				local ok, err, left = type_line(ws.session_id, member.block_id, P.notice(m, member.name), unsent[left_key] == m.id)
				unsent[left_key] = left and m.id or nil
				-- Typing sleeps, so focus may have moved; the next pane looks again.
				views[ws.session_id] = nil
				if ok then
					pushed[member.block_id] = now
					sent[sent_key] = chat.num(m.id)
					-- Written after typing: a crash in between repeats the notice rather than
					-- losing it. Read again, as a sync may have added members meanwhile.
					acks = P.load_acks(acks_path)
					acks[member.name] = acks[member.name] or { joined = 0 }
					acks[member.name].acked = chat.num(m.id)
					save_acks(acks_path, acks)
				else
					rex.log("warn", "rex-flow: pushing " .. m.id .. " to " .. member.name .. ": " .. tostring(err))
				end
			end
		end
	end
	quiet[ws_id] = not pending and key or nil
end

--- Typing sleeps, so another event can come in meanwhile; it asks for one
--- more pass instead of pushing the same message twice.
local delivering, again = false, false
local function deliver()
	if delivering then
		again = true
		return
	end
	delivering = true
	repeat
		again = false
		local views, now, ids = {}, os.time(), {}
		for ws_id, ws in pairs(state.workspaces) do
			if not ws.gone_at then
				ids[#ids + 1] = ws_id
			end
		end
		for _, ws_id in ipairs(ids) do
			local ws = state.workspaces[ws_id]
			if ws and not ws.gone_at then
				local ok, err = pcall(deliver_ws, ws_id, ws, views, now)
				if not ok then
					rex.log("warn", "rex-flow: delivering in " .. ws_id .. ": " .. tostring(err))
				end
			end
		end
	until not again
	delivering = false
end

local soon_set = false
--- Delivers once the current handler returns, so a nudge's poster isn't kept
--- waiting on the typing.
local function deliver_soon()
	if not soon_set then
		soon_set = true
		rex.after(0.1, function()
			soon_set = false
			deliver()
		end)
	end
end

--- Runs on every chat change.
local function wake(args)
	rex.log("debug", "rex-flow: wake " .. rex.json.encode(args or {}))
	deliver_soon()
end

--- A session's view and, per terminal pane, its folder and agent.
local function scan(session)
	local view, err = view_of(session.session_id)
	if not view then
		error(err or "no view", 0)
	end
	local panes = {}
	for _, w in ipairs(view.windows or {}) do
		for _, l in ipairs(w.layers or {}) do
			for _, b in ipairs(l.blocks or {}) do
				if (b.creator_name == nil or b.creator_name == terminal) and not W.helper(b.label) then
					local p = rex.block.call(terminal, "process", { session_id = session.session_id, block_id = b.block_id })
					if agents.is_hub(b.label) then
						p = agents.hub_process(p, agents.util.exec)
					end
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

--- The server's sessions, or nil when it can't list them.
local function sessions()
	local r = rex.call("session.list", {})
	return r and r.sessions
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
		local list = sessions()
		if list then
			local live = {}
			for _, s in ipairs(list) do
				live[s.session_id] = true
				if s.session_id == session_id then
					sync(s)
				end
			end
			if not live[session_id] then
				W.end_sessions(state, live, os.time())
				save()
			end
		end
		restore_partners()
		deliver_soon()
	end)
end

local function session_of_block(block_id)
	local _, ws_id = W.member_of(state, block_id)
	return ws_id and state.workspaces[ws_id].session_id
end

--- Also written to rex-flow.log, beside the state folder, where the
--- watcher's own errors go.
local function log_failure(msg)
	rex.log("warn", "rex-flow: " .. msg)
	local f = io.open(log_path, "a")
	if f then
		f:write(os.date("%Y-%m-%d %H:%M:%S ") .. "rex-flow: " .. msg .. "\n")
		f:close()
	end
end

remember_partners = function()
	for _, run in ipairs(core.list_runs(hub_dir, { status = "running" })) do
		if run.mode == "partner" and run.instance_id == instance_id and run.child_block_id and run.session_id then
			local p = rex.block.call(terminal, "process", { session_id = run.session_id, block_id = run.child_block_id })
			p = agents.hub_process(p, agents.util.exec)
			local adapter, sess = agents.session(p, run.session_id, run.child_block_id)
			local argv = adapter and sess and adapter.resume_argv and adapter.resume_argv(sess)
			local opener = W.member_of(state, run.parent_block_id)
			-- An opener that came back after its partner, as rex-resume opens it
			-- again, has a new pane.
			local back
			if not opener and run.opener_name then
				for _, m in ipairs(W.members(state, run.ws_id)) do
					if m.name == run.opener_name then
						back = m.block_id
					end
				end
			end
			-- Read again just before saving: init.lua writes the record too.
			local fresh = core.load_run(hub_dir, run.id)
			local changed = fresh and fresh.status == "running" and R.remember(fresh, argv, sess, opener and opener.name)
			if fresh and fresh.status == "running" and back and fresh.parent_block_id ~= back then
				fresh.parent_block_id, changed = back, true
			end
			-- A partner moved to another tab is a member there, under a new name.
			local me, my_ws = W.member_of(state, run.child_block_id)
			if fresh and fresh.status == "running" and me and (fresh.ws_id ~= my_ws or fresh.chat_name ~= me.name) then
				fresh.ws_id, fresh.chat_name, changed = my_ws, me.name, true
			end
			if changed then
				local ok, err = core.save_run(hub_dir, fresh)
				if not ok then
					rex.log("warn", "rex-flow: saving " .. run.id .. ": " .. tostring(err))
				end
			end
		end
	end
end

local function fail(run, why)
	log_failure("restoring partner " .. run.id .. ": " .. why)
	run.status, run.error, run.layer_state = "failed", why, "closed"
	run.finished, run.finish_seen = os.time(), true
	local ok, err = core.save_run(hub_dir, run)
	if not ok then
		log_failure("saving " .. run.id .. ": " .. tostring(err))
	end
end

--- Closes the pane Rex brought back for a partner's old pane, looking again
--- each second, up to `tries` times, while its shell starts.
local function close_leftover(session_id, window_id, block_id, tries)
	local view = view_of(session_id)
	local where = { session_id = session_id, block_id = block_id }
	local what = not view and "wait" or R.leftover(view, window_id, block_id, rex.block.call(terminal, "process", where))
	if what == "close" then
		local _, err = rex.call("block.close", where)
		if err ~= nil then
			log_failure("closing the old pane " .. block_id .. ": " .. tostring(err))
		end
	elseif what == "wait" and tries > 1 then
		rex.after(1, function()
			close_leftover(session_id, window_id, block_id, tries - 1)
		end)
	end
end

--- Opens a partner of an earlier server again in its tab, as the same run
--- and member. Returns whether it joined the workspace.
local function restore(run)
	local ws = run.ws_id and state.workspaces[run.ws_id]
	if not ws or ws.closed then
		fail(run, "its tab is gone")
		return false
	end
	if ws.gone_at or ws.instance_id ~= instance_id then
		-- Its tab isn't back yet; a later start may find it.
		return false
	end
	local command, cerr = R.command(core, run, dir .. "chat")
	if not command then
		fail(run, tostring(cerr))
		return false
	end
	local label = core.hub_label(run.agent, run.task)
	local cwd = run.cwd or home
	local cmd = { dir .. "run-wrapper.sh", hub_dir, run.id, run.mode, cwd, "0", label, "--" }
	for _, a in ipairs(command) do
		cmd[#cmd + 1] = a
	end
	local opener
	for _, m in ipairs(W.members(state, run.ws_id)) do
		if run.opener_name and m.name == run.opener_name then
			opener = m.block_id
		end
	end
	local view = view_of(ws.session_id)
	if not view then
		-- Without it a docked partner would come back minimized; the next sync tries again.
		return false
	end
	-- The wrapper records an exit once, so the old one goes first, and the
	-- record says running before the agent can end.
	os.remove(core.exit_path(hub_dir, run.id))
	run.status, run.instance_id, run.restored = "running", instance_id, os.time()
	run.session_id, run.window_id, run.parent_block_id = ws.session_id, ws.window_id, opener or run.parent_block_id
	local old_block = run.child_block_id
	run.layer_id, run.child_block_id, run.layer_state = nil, nil, "minimized"
	run.finished, run.exit_code, run.finish_seen, run.user_closed, run.error = nil, nil, nil, nil, nil
	local saved, serr = core.save_run(hub_dir, run)
	if not saved then
		log_failure("restoring partner " .. run.id .. ": " .. tostring(serr))
		return false
	end
	local placed, err, dock_err = R.reopen(run, {
		session_id = ws.session_id,
		window_id = ws.window_id,
		command = cmd,
		cwd = cwd,
		label = label,
		anchor = R.anchor(view, ws.window_id, opener),
	})
	if not placed then
		fail(run, err)
		return false
	end
	if old_block then
		close_leftover(ws.session_id, ws.window_id, old_block, 20)
	end
	if dock_err then
		log_failure("docking partner " .. run.id .. " again: " .. dock_err)
	end
	run = core.load_run(hub_dir, run.id) or run
	run.layer_id, run.child_block_id = placed.layer_id, placed.block_id
	if run.status ~= "running" then
		-- Stopped by hub_stop while its pane opened, which hub_stop couldn't find yet.
		local closed, cerr
		if placed.layer_state == "docked" then
			closed, cerr = rex.call("block.close", { session_id = ws.session_id, block_id = placed.block_id })
		else
			closed, cerr = rex.call("session.close_layer", { session_id = ws.session_id, layer_id = placed.layer_id })
		end
		if not closed then
			log_failure("closing partner " .. run.id .. ", stopped as it opened: " .. tostring(cerr))
		end
		-- The wrapper may save the run as its pane closes.
		local fresh = core.load_run(hub_dir, run.id) or run
		fresh.layer_id, fresh.child_block_id = placed.layer_id, placed.block_id
		fresh.layer_state = closed and "closed" or placed.layer_state
		saved, serr = core.save_run(hub_dir, fresh)
		if not saved then
			log_failure("saving partner " .. run.id .. ": " .. tostring(serr))
		end
		return false
	end
	run.layer_state = placed.layer_state
	run.chat_name = W.register(state, run.ws_id, placed.block_id, run.agent, "partner", cwd, run.chat_name).name
	saved, serr = core.save_run(hub_dir, run)
	if not saved then
		log_failure("saving partner " .. run.id .. ": " .. tostring(serr))
	end
	return true
end

local started, start_err = pcall(function()
	local live = {}
	for _, s in ipairs(sessions() or error("can't list the sessions", 0)) do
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

--- Rex may bring a session back after this watcher started, so this runs
--- again after each sync; restored runs belong to this server and aren't
--- wanted again.
restore_partners = function()
	local joined = false
	for _, run in ipairs(core.list_runs(hub_dir)) do
		if R.wanted(run, instance_id, last_alive) then
			local ok, res = pcall(restore, run)
			if ok then
				joined = joined or res
			else
				fail(run, tostring(res))
			end
		end
	end
	if joined then
		save()
	end
end
restore_partners()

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

for _, event in ipairs({ "terminal.program_status_changed", "active_window_changed" }) do
	rex.on(event, deliver_soon)
end

-- A pane moved to another tab changes only the view.
rex.on("session_view_changed", function(ctx, ev)
	sync_later(ev.session_id or ctx.session_id)
	deliver_soon()
end)

--- A stopped partner whose pane closes while this server runs was closed by
--- the person: its wrapper's hub_status poke may have come while the pane
--- was still there and left that undecided. restore.lua still takes a close
--- as Rex quits as the shutdown's.
local function partner_closed(block_id)
	for _, listed in ipairs(core.list_runs(hub_dir)) do
		local run = listed.child_block_id == block_id and core.load_run(hub_dir, listed.id)
		if run and run.mode == "partner" and run.instance_id == instance_id
			and run.status == "stopped" and run.user_closed == nil then
			run.layer_state, run.user_closed = "closed", true
			run.finished = run.finished or os.time()
			local ok, err = core.save_run(hub_dir, run)
			if not ok then
				rex.log("warn", "rex-flow: saving " .. run.id .. ": " .. tostring(err))
			end
		end
	end
end

rex.on("block_closed", function(ctx, ev)
	local session_id = ev.session_id or ctx.session_id or session_of_block(ev.block_id)
	if W.unregister(state, ev.block_id) then
		save()
	end
	local ok, err = pcall(partner_closed, ev.block_id)
	if not ok then
		rex.log("warn", "rex-flow: a closed partner: " .. tostring(err))
	end
	sync_later(session_id)
end)

--- Makes a Hub run's pane a member of its tab's workspace, with its role,
--- and posts its task from the opener's member, when the opener is one.
--- The task already went in as the run's first prompt, so it is acked for
--- the new member and never pushed. Returns { name, ws, task } or {} when
--- the tab has no workspace.
local function hub_join(a)
	local ws_id = W.workspace_of(state, a.window)
	if not ws_id then
		for _, s in ipairs(sessions() or {}) do
			if s.session_id == a.session then
				sync(s)
			end
		end
		ws_id = W.workspace_of(state, a.window)
	end
	if not ws_id then
		return {}
	end
	local m = W.register(state, ws_id, a.block, a.agent, a.role, a.cwd)
	local opener, opener_ws = W.member_of(state, a.opener)
	local task
	if a.task and opener and opener_ws == ws_id and opener.name ~= m.name then
		local msg, err = chat.append(chat.path(state_dir, ws_id), {
			ts = os.time(),
			from = opener.name,
			to = { m.name },
			kind = "task",
			text = a.task,
		})
		if msg then
			task = msg.id
			local path = chat.acks_path(state_dir, ws_id)
			local acks = P.load_acks(path)
			local n = chat.num(msg.id)
			acks[m.name] = acks[m.name] or { joined = n, acked = 0 }
			acks[m.name].acked = math.max(acks[m.name].acked or 0, n)
			save_acks(path, acks)
		else
			rex.log("warn", "rex-flow: posting " .. m.name .. "'s task: " .. tostring(err))
		end
	end
	save()
	return { name = m.name, ws = ws_id, task = task }
end

local performs = { ["chat.nudge"] = wake, ["hub.join"] = hub_join }

-- Requests to this client wait in line, so every one gets a reply.
rex.on("client_perform_requested", function(_, ev)
	local run = performs[ev.action]
	if not run then
		rex.call("client.reply", {
			call_id = ev.call_id,
			error = { code = "not_supported", message = "rex-flow offers only chat.nudge and hub.join" },
		})
		return
	end
	local ok, res = pcall(run, ev.args or {})
	if not ok then
		rex.log("warn", "rex-flow: " .. ev.action .. ": " .. tostring(res))
		rex.call("client.reply", { call_id = ev.call_id, error = { code = "internal", message = tostring(res) } })
		return
	end
	rex.call("client.reply", { call_id = ev.call_id, result = type(res) == "table" and res or { ok = true } })
end)

local function tick()
	rex.after(push_every, tick)
	deliver()
end
tick()
