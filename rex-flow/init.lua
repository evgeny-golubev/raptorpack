-- rex-flow: Hub (oneshot, interactive and partner runs, dock and float), the
-- agents chat actions, the Agent Dashboard float, and the watcher start.
--
-- Load from ~/.config/rex/init.lua with:
--   require("extensions.rex-flow")

local home = os.getenv("HOME") or ""
local base = home .. "/.config/rex/extensions/rex-flow/"
local terminal = "com.superlogical.terminal"
local rex_binary = home
	.. "/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex"

-- Starts watcher.lua on every config load. The server runs this file at start
-- and only accepts connections once it is done, so the retries cover a server
-- that isn't listening yet.
rex.exec.start({
	"/bin/sh",
	"-c",
	'mkdir -p ~/.config/rex/state; for i in 1 2 3 4 5 6 7 8 9 10; do "$@" && break; sleep 1; done 2>>~/.config/rex/state/rex-flow.log',
	"sh",
	rex_binary,
	"--autostart=false",
	"do",
	"--all",
	base .. "watcher.lua",
}, { detach = true, stdout = false, stderr = false })

local core = dofile(base .. "core.lua")
local W = dofile(base .. "workspaces.lua")
local chat = dofile(base .. "chat.lua")
local wrapper = base .. "run-wrapper.sh"

-- Run IDs and temp files use math.random.
math.randomseed(os.time())

-- rex.sleep is missing in init.lua (scripts only), so actions wait with /bin/sleep.
local function sleep(seconds)
	rex.exec({ "/bin/sleep", tostring(seconds) }, { timeout = seconds + 2 })
end

local function session_view(session_id)
	local r, err = rex.call("session.view", { session_id = session_id })
	if not r then
		return nil, err
	end
	return r.view or r
end

--- The window holding `block_id`, or nil.
local function window_of(view, block_id)
	if not block_id then
		return nil
	end
	for _, w in ipairs(view.windows or {}) do
		for _, l in ipairs(w.layers or {}) do
			for _, b in ipairs(l.blocks or {}) do
				if b.block_id == block_id then
					return w
				end
			end
		end
	end
end

--- Finds the window holding `block_id`, or the active window of the session.
local function find_window(view, block_id)
	local found = window_of(view, block_id)
	if found then
		return found
	end
	for _, w in ipairs(view.windows or {}) do
		if w.window_id == view.active_window_id then
			return w
		end
	end
	return (view.windows or {})[1]
end

--- Where a run's pane is: its layer and window, found by its block (by the
--- float's layer for a run saved before its block was known).
local function locate(view, run)
	for _, w in ipairs(view.windows or {}) do
		for _, l in ipairs(w.layers or {}) do
			if run.child_block_id then
				for _, b in ipairs(l.blocks or {}) do
					if b.block_id == run.child_block_id then
						return l, w
					end
				end
			elseif l.layer_id == run.layer_id then
				return l, w
			end
		end
	end
end

-- This server's instance; init.lua is loaded again by a new server.
local instance_id

local function server_instance()
	if not instance_id then
		local s = rex.call("server.status", {})
		instance_id = s and s.instance_id
	end
	return instance_id
end

--- The focused block of window `window_id` in `view`, or nil.
local function focused_block(view, window_id)
	for _, w in ipairs(view.windows or {}) do
		if w.window_id == window_id then
			return w.focused_block_id
		end
	end
end

local function block_cwd(session_id, block_id)
	if not session_id or not block_id then
		return nil
	end
	local p = rex.block.call(terminal, "process", { session_id = session_id, block_id = block_id })
	if not p then
		return nil
	end
	if p.foreground and p.foreground.cwd then
		return p.foreground.cwd
	end
	for _, a in ipairs(p.ancestors or {}) do
		if a.cwd then
			return a.cwd
		end
	end
end

local read_window = 65536

--- The newest `lines` lines of a child terminal block's scrollback and screen.
local function capture_block(session_id, block_id, lines)
	if not session_id or not block_id then
		return nil
	end
	local first = rex.block.call(terminal, "format", {
		session_id = session_id,
		block_id = block_id,
		unwrap = true,
		trim = true,
		max_bytes = read_window,
	})
	if not first then
		return nil
	end
	local text, cut = core.read_tail(first, function(offset)
		return rex.block.call(terminal, "blob_read", {
			session_id = session_id,
			block_id = block_id,
			id = first.id,
			offset = offset,
			max_bytes = read_window,
		})
	end, read_window)
	if not text then
		return nil
	end
	return core.last_lines(text, lines, cut)
end

--- Pastes input text into a running child block, then submits it with Enter.
local function send_to_block(session_id, block_id, message)
	if not session_id or not block_id then
		return nil, "the agent's pane isn't ready yet"
	end
	for i, parts in ipairs(core.input_writes(message)) do
		if i > 1 then
			sleep(core.enter_delay)
		end
		local r, err = rex.block.call(terminal, "input", {
			session_id = session_id,
			block_id = block_id,
			parts = parts,
		})
		if not r then
			return nil, err or "failed to send input to block"
		end
	end
	return true
end

--- A finished oneshot run's answer, or its stderr when it gave none and failed.
local function run_output(run)
	local out = core.read_output_file(run.result_file, 32000)
	if (not out or out == "") and run.status ~= "done" and run.result_file then
		out = core.read_output_file(core.error_path(core.state_dir(), run.id), 8000)
	end
	return out
end

--- Asks the attached client to run one of its actions once this one returns.
--- rex.client.queue raises when no client is attached; that is skipped quietly.
local function queue_client(name, args)
	if rex.client and rex.client.queue then
		pcall(rex.client.queue, name, args)
	end
end

--- Saves `run`, or raises `name`'s error when it can't.
local function save(name, dir, run)
	local ok, err = core.save_run(dir, run)
	if not ok then
		error(name .. ": could not save run " .. tostring(run.id) .. ": " .. tostring(err), 0)
	end
end

--- The first time a run is seen ended, saves that and marks the parent tab.
local function settle(dir, run)
	local finish = core.on_finish(run)
	if not finish then
		return
	end
	save("hub", dir, run)
	if finish.unread then
		queue_client("client.tab.unread", { block_id = run.parent_block_id, unread = true })
	end
end

--- Refreshes a run's live state against Rex: where its pane is (a float,
--- minimized or normal, or docked in a split) or that it's closed. A stopped
--- run whose pane is gone is marked `user_closed` when the server that opened
--- it still runs, and not when the server restarted.
local function refresh_run(run)
	local dir = core.state_dir()
	local fresh = core.load_run(dir, run.id) or run
	settle(dir, fresh)
	if not (fresh.child_block_id or fresh.layer_id) then
		return fresh
	end
	local ended = fresh.layer_state == "closed" and fresh.status ~= "running"
	local undecided = fresh.status == "stopped" and fresh.user_closed == nil and fresh.instance_id ~= nil
	if ended and not undecided then
		return fresh
	end
	local view, err = session_view(fresh.session_id)
	-- Only a session that is gone for good closes its runs; other errors change nothing.
	if not view and not tostring(err):find("not_found", 1, true) then
		return fresh
	end
	local layer, window = nil, nil
	if view then
		layer, window = locate(view, fresh)
	end
	if layer then
		-- Still closing: the wrapper records its exit before the pane goes.
		if ended then
			return fresh
		end
		fresh.window_id = window.window_id
		if layer.kind == "tiled" then
			fresh.layer_state = "docked"
		else
			-- Only a float's layer is kept: closing a tiled one closes the whole tab.
			fresh.layer_id = layer.layer_id
			fresh.layer_state = layer.state == "minimized" and "minimized" or "normal"
		end
		return fresh
	end
	-- Re-read: the wrapper may have recorded its exit while session.view ran.
	fresh = core.load_run(dir, run.id) or fresh
	fresh.layer_state = "closed"
	local changed = false
	-- The wrapper records its own exit before the pane closes, so a run
	-- still marked running here was killed with its pane.
	if fresh.status == "running" then
		fresh.status = "stopped"
		fresh.finished = fresh.finished or os.time()
		changed = true
	end
	if fresh.status == "stopped" and fresh.user_closed == nil and fresh.instance_id then
		local now = server_instance()
		if now then
			fresh.user_closed = now == fresh.instance_id
			changed = true
		end
	end
	if changed then
		save("hub", dir, fresh)
	end
	settle(dir, fresh)
	return fresh
end

--- Adds what the agent in an open float reports (OSC 7501): agent_state,
--- and the kind and msg of a block.
local function with_agent_state(run)
	if run.layer_state == "closed" or not run.child_block_id then
		return run
	end
	local r = rex.block.call(terminal, "program_status", {
		session_id = run.session_id,
		block_id = run.child_block_id,
	})
	local status = core.pick_status(r and r.records)
	if status then
		run.agent_state, run.kind, run.msg = status.state, status.kind, status.msg
	end
	return run
end

--- The session's runs whose float is still open, oldest first.
local function open_runs(session_id)
	local runs = core.list_runs(core.state_dir(), session_id and { session_id = session_id } or nil)
	local open = {}
	for _, r in ipairs(runs) do
		r = refresh_run(r)
		if r.layer_state ~= "closed" then
			open[#open + 1] = r
		end
	end
	return open
end

--- A palette prompt's answer, or nil when the person dismissed it.
local function answered(name, value, why)
	if value ~= nil then
		return value
	end
	if why == "cancelled" or why == "timeout" then
		return nil
	end
	error(name .. ": the palette gave no answer: " .. tostring(why), 0)
end

--- Asks which of `runs` to act on; returns its id, or nil when dismissed.
local function pick_run(name, title, runs)
	if #runs == 0 then
		error(name .. ": no active delegated agent found", 0)
	end
	return answered(name, rex.ui.pick({ title = title, items = core.run_pick_items(runs) }))
end

--- Asks the rex-flow watcher to run one of its actions (see watcher.lua) and
--- returns its result, or nil when the watcher can't be reached.
local function watcher_perform(action, args, timeout_ms)
	local ok, res = pcall(function()
		local r = rex.call("target.resolve", { kinds = { "client" }, queries = { "rex-flow" } })
		local hit = r and r.results and r.results[1]
		local client_id = hit and hit.target and hit.target.client_id
		if not client_id then
			return nil
		end
		local p = rex.call("client.perform", { client_id = client_id, action = action, args = args, timeout_ms = timeout_ms or 2000 })
		return p and (p.result or {})
	end)
	return ok and res or nil
end

-- 1. hub_run: spawn another agent in a minimized floating layer in the same tab.
-- Interactive and partner runs have no time limit and join the tab's chat.
rex.action({
	name = "hub_run",
	title = "Hub: Run Agent",
	category = "Hub",
	args = {
		agent = "string?",
		task = "string?",
		mode = "string?",
		cwd = "string?",
		model = "string?",
		wait = "boolean?",
		timeout = "number?",
		parent = "string?",
		session = "string?",
		readonly = "boolean?",
		announce = "boolean?",
	},
	run = function(ctx, args)
		-- Rex ends an action called through `rex do` after 30 s, counted from here.
		local began = os.time()
		args = args or {}
		local session_id = args.session or ctx.session_id or os.getenv("REX_SESSION")
		local parent_block_id = args.parent or ctx.block_id or os.getenv("REX_BLOCK")
		if not session_id then
			error("hub_run: no Rex session_id available", 0)
		end

		-- From a key or the palette, ask for what's missing and run an
		-- interactive agent: a oneshot answer would close with its float unseen.
		local prompt = core.can_prompt(ctx.origin)
		local agent = args.agent
		if agent == nil and prompt then
			agent = answered("hub_run", rex.ui.pick({ title = "Hub: Run which agent?", items = core.agents }))
			if agent == nil then
				return nil
			end
		end
		if agent == nil then
			error("hub_run: agent is required", 0)
		end
		agent = tostring(agent):lower()
		local mode = args.mode or (prompt and "interactive") or "oneshot"
		local task = args.task
		if task == nil and prompt then
			local title = "Hub: Task for " .. agent
			task = answered("hub_run", rex.ui.input({ title = title, placeholder = "What should the agent do?" }))
			if task == nil then
				return nil
			end
		end
		task = tostring(task or "")
		local joins = mode ~= "oneshot"
		local first_prompt = task
		if joins then
			first_prompt = (task ~= "" and task .. "\n\n" or "") .. core.chat_howto(base .. "chat")
		end
		local argv, err = core.build_command(agent, mode, first_prompt, args.model, args.readonly)
		if not argv then
			error("hub_run: " .. err, 0)
		end

		local view, verr = session_view(session_id)
		if not view then
			error("hub_run: " .. tostring(verr), 0)
		end
		local window = find_window(view, parent_block_id)
		if not window then
			error("hub_run: no window found in session", 0)
		end

		local cwd = args.cwd or block_cwd(session_id, parent_block_id) or home
		local dir = core.state_dir()
		core.prune(dir, 7)
		local id = core.new_id(agent, dir)
		-- Only oneshot runs tee their output to a file.
		local result_file = mode == "oneshot" and core.result_path(dir, id) or nil

		-- The wrapper ends a oneshot run after `timeout` seconds; the others have none.
		local limit = mode == "oneshot" and math.max(1, math.floor(args.timeout or 600)) or 0
		local label = core.hub_label(agent, task)
		local cmd = { wrapper, dir, id, mode, cwd, tostring(limit), label, "--" }
		for _, a in ipairs(argv) do
			cmd[#cmd + 1] = a
		end

		-- Saved before the agent starts, so the wrapper can record even an instant failure.
		local run = {
			id = id,
			agent = agent,
			mode = mode,
			task = task,
			model = args.model,
			cwd = cwd,
			session_id = session_id,
			window_id = window.window_id,
			parent_block_id = parent_block_id,
			result_file = result_file,
			instance_id = server_instance(),
			started = os.time(),
			status = "running",
			layer_state = "minimized",
		}
		save("hub_run", dir, run)

		-- No `shell = "none"`: the command needs the login shell's PATH (e.g. ~/.local/bin/agy).
		local created, cerr = rex.call("session.new_layer", {
			session_id = session_id,
			window_id = window.window_id,
			bounds = { 0.1, 0.08, 0.8, 0.78 },
			focus = false,
			layout = {
				block = {
					flavor = terminal .. ".shell",
					label = label,
					options = {
						command = cmd,
						cwd = cwd,
					},
				},
			},
		})
		if not created then
			run.status = "failed"
			run.layer_state = "closed"
			run.finished = os.time()
			-- The error reaches the caller; no tab mark needed.
			run.finish_seen = true
			local saved, serr = core.save_run(dir, run)
			local msg = "hub_run: could not open floating layer: " .. tostring(cerr)
			if not saved then
				msg = msg .. "; could not save run " .. id .. ": " .. tostring(serr)
			end
			error(msg, 0)
		end

		local layer_id = created.layer_id
		local child_block_id = created.block_ids and created.block_ids[1]

		-- Minimize immediately so the delegated agent runs out of the way in the same tab.
		rex.call("session.set_layer_state", {
			session_id = session_id,
			layer_id = layer_id,
			state = "minimized",
		})

		-- The watcher is the only writer of the chat's members, so it registers
		-- the pane and posts the task. Without it the run starts outside the chat.
		local joined = joins
			and watcher_perform("hub.join", {
				session = session_id,
				window = window.window_id,
				block = child_block_id,
				agent = agent,
				role = mode == "partner" and "partner" or "hub",
				cwd = cwd,
				opener = parent_block_id,
				task = args.announce ~= false and task ~= "" and task or nil,
			}, 10000) -- a sync of an unknown tab, or a push typing, can come first

		run = core.load_run(dir, id) or run
		if run.status ~= "running" then
			-- Stopped by hub_stop while the float was opening, or already ended.
			-- The wrapper may save the run while the float closes, so it is
			-- read again after.
			local closed = rex.call("session.close_layer", { session_id = session_id, layer_id = layer_id })
			run = core.load_run(dir, id) or run
			-- A float left open stays "minimized", so refresh_run checks it again.
			run.layer_state = closed and "closed" or "minimized"
		else
			run.layer_state = "minimized"
		end
		run.layer_id = layer_id
		run.child_block_id = child_block_id
		if joined and joined.name then
			run.chat_name, run.ws_id = joined.name, joined.ws
		end
		local saved, serr = core.save_run(dir, run)
		if not saved then
			-- Nothing could find or stop the float without its saved layer_id.
			local msg = "hub_run: could not save run " .. id .. ": " .. tostring(serr)
			if run.layer_state ~= "closed" then
				local closed, cerr = rex.call("session.close_layer", { session_id = session_id, layer_id = layer_id })
				if not closed then
					msg = msg .. "; could not close its float either: " .. tostring(cerr)
				end
			end
			error(msg, 0)
		end
		settle(dir, run)

		local should_wait = args.wait
		if should_wait == nil then
			should_wait = mode == "oneshot" and not prompt
		end

		if not should_wait then
			return {
				id = id,
				agent = agent,
				mode = mode,
				status = run.status,
				layer_id = layer_id,
				block_id = child_block_id,
				chat_name = run.chat_name,
			}
		end

		-- A longer run is handed back still running, for the caller to wait on.
		local deadline = began + 25
		run = refresh_run(run)
		while run.status == "running" and os.time() < deadline do
			sleep(1)
			run = refresh_run(run)
		end
		if run.status == "running" then
			return {
				id = id,
				agent = agent,
				mode = mode,
				status = "running",
				layer_id = layer_id,
				block_id = child_block_id,
				chat_name = run.chat_name,
				note = "Still running after 25 s. Wait with `rex wait --for <dur> "
					.. tostring(child_block_id)
					.. "`, then `rex do hub_read id="
					.. id
					.. "`.",
			}
		end

		local output = run_output(run)
			or (run.layer_state ~= "closed" and capture_block(session_id, child_block_id, 120))
			or ""

		return {
			id = run.id,
			agent = run.agent,
			mode = run.mode,
			status = run.status,
			exit_code = run.exit_code,
			output = output,
			chat_name = run.chat_name,
		}
	end,
})

-- 2. hub_send: send a follow-up message to an interactive Hub agent.
rex.action({
	name = "hub_send",
	title = "Hub: Send Message to Agent",
	category = "Hub",
	args = {
		id = "string?",
		message = "string?",
	},
	run = function(ctx, args)
		args = args or {}
		local prompt = core.can_prompt(ctx.origin)
		local id = args.id
		if id == nil and prompt then
			id = pick_run("hub_send", "Hub: Send to which agent?", open_runs(ctx.session_id))
			if id == nil then
				return nil
			end
		end
		if id == nil then
			error("hub_send: id is required", 0)
		end
		local run = core.load_run(core.state_dir(), id)
		if not run then
			error("hub_send: unknown run id: " .. tostring(id), 0)
		end
		run = refresh_run(run)
		if run.layer_state == "closed" then
			error("hub_send: agent layer is already closed", 0)
		end
		local message = args.message
		if message == nil and prompt then
			local title = "Hub: Message to " .. tostring(run.agent)
			message = answered("hub_send", rex.ui.input({ title = title }))
			if message == nil then
				return nil
			end
		end
		if message == nil then
			error("hub_send: message is required", 0)
		end
		local ok, err = send_to_block(run.session_id, run.child_block_id, message)
		if not ok then
			error("hub_send: " .. tostring(err), 0)
		end
		return { id = run.id, sent = true, status = run.status }
	end,
})

-- 3. hub_read: read output/screen from a Hub agent (oneshot result or interactive capture).
rex.action({
	name = "hub_read",
	title = "Hub: Read Agent Output",
	category = "Hub",
	args = {
		id = "string",
		lines = "number?",
	},
	run = function(_, args)
		args = args or {}
		local run = core.load_run(core.state_dir(), args.id)
		if not run then
			error("hub_read: unknown run id: " .. tostring(args.id), 0)
		end
		run = refresh_run(run)
		local output
		if run.mode == "oneshot" and run.status ~= "running" then
			output = run_output(run)
		end
		if not output and run.layer_state ~= "closed" then
			output = capture_block(run.session_id, run.child_block_id, args.lines or 120)
		end
		if not output then
			output = run_output(run) or ""
		end
		return {
			id = run.id,
			agent = run.agent,
			mode = run.mode,
			status = run.status,
			layer_state = run.layer_state,
			exit_code = run.exit_code,
			output = output,
		}
	end,
})

-- 4. hub_status: list Hub runs or inspect one run.
rex.action({
	name = "hub_status",
	title = "Hub: Agent Status",
	category = "Hub",
	args = {
		id = "string?",
		parent = "string?",
	},
	run = function(ctx, args)
		args = args or {}
		local dir = core.state_dir()
		if args.id then
			local run = core.load_run(dir, args.id)
			if not run then
				error("hub_status: unknown run id: " .. tostring(args.id), 0)
			end
			return with_agent_state(refresh_run(run))
		end
		local filter = {}
		if args.parent then
			filter.parent_block_id = args.parent
		elseif ctx.session_id or os.getenv("REX_SESSION") then
			filter.session_id = ctx.session_id or os.getenv("REX_SESSION")
		end
		local runs = core.list_runs(dir, filter)
		local out = {}
		for _, r in ipairs(runs) do
			out[#out + 1] = with_agent_state(refresh_run(r))
		end
		return { runs = out }
	end,
})

-- 5. hub_toggle: expand & focus a minimized Hub float, or minimize it back;
-- focus a docked pane.
-- open=true always expands and focuses it.
rex.action({
	name = "hub_toggle",
	title = "Hub: Toggle Delegated Agent",
	category = "Hub",
	args = {
		id = "string?",
		open = "boolean?",
	},
	run = function(ctx, args)
		args = args or {}
		local dir = core.state_dir()
		local run
		if args.id then
			run = core.load_run(dir, args.id)
		else
			-- The newest open run in the session; a key or the palette asks
			-- when there are several.
			local runs = open_runs(ctx.session_id or os.getenv("REX_SESSION"))
			if #runs > 1 and core.can_prompt(ctx.origin) then
				local id = pick_run("hub_toggle", "Hub: Toggle which agent?", runs)
				if id == nil then
					return nil
				end
				run = core.load_run(dir, id)
			else
				run = runs[#runs]
			end
		end
		if not run then
			error("hub_toggle: no active delegated agent found", 0)
		end
		run = refresh_run(run)
		if run.layer_state == "closed" then
			error("hub_toggle: agent layer is closed", 0)
		end
		if run.layer_state == "docked" then
			local _, err = rex.call("session.focus_block", { session_id = run.session_id, block_id = run.child_block_id })
			if err then
				error("hub_toggle: " .. tostring(err), 0)
			end
			return { id = run.id, layer_state = "docked" }
		end
		local target = (args.open or run.layer_state == "minimized") and "normal" or "minimized"
		local _, err = rex.call("session.set_layer_state", {
			session_id = run.session_id,
			layer_id = run.layer_id,
			state = target,
			focus = target == "normal" or nil,
		})
		if err then
			error("hub_toggle: " .. tostring(err), 0)
		end
		run = core.load_run(dir, run.id) or run
		-- The wrapper may have exited (and closed the float) meanwhile.
		if run.layer_state ~= "closed" then
			run.layer_state = target
			save("hub_toggle", dir, run)
		end
		return { id = run.id, layer_state = run.layer_state }
	end,
})

-- 6. hub_stop: close an interactive (or stuck oneshot) Hub agent and its floating layer.
rex.action({
	name = "hub_stop",
	title = "Hub: Stop Delegated Agent",
	category = "Hub",
	args = {
		id = "string?",
	},
	run = function(ctx, args)
		args = args or {}
		local dir = core.state_dir()
		local id = args.id
		if id == nil and core.can_prompt(ctx.origin) then
			id = pick_run("hub_stop", "Hub: Stop which agent?", open_runs(ctx.session_id))
			if id == nil then
				return nil
			end
		end
		if id == nil then
			error("hub_stop: id is required", 0)
		end
		local run = core.load_run(dir, id)
		if not run then
			error("hub_stop: unknown run id: " .. tostring(id), 0)
		end
		run = refresh_run(run)
		-- Record the stop before closing: the wrapper's hang-up trap keeps it.
		local focus_back, stop_err = false, nil
		local was = run.status == "running"
			and { status = run.status, finished = run.finished, finish_seen = run.finish_seen, user_closed = run.user_closed, explicit_stop = run.explicit_stop }
		if was then
			run.status = "stopped"
			run.user_closed, run.explicit_stop = true, true
			run.finished = os.time()
			local finish = core.on_finish(run)
			focus_back = finish and finish.focus_back
			-- A failed save still closes the float; the error is raised after.
			stop_err = select(2, core.save_run(dir, run))
		end
		if (run.layer_id or run.child_block_id) and run.session_id and run.layer_state ~= "closed" then
			local before = focus_back and session_view(run.session_id)
			local had_focus = before
				and before.active_window_id == run.window_id
				and focused_block(before, run.window_id) == run.child_block_id
				and window_of(before, run.parent_block_id) ~= nil
			local closed, cerr
			if run.layer_state == "docked" then
				closed, cerr = rex.call("block.close", { session_id = run.session_id, block_id = run.child_block_id })
			else
				closed, cerr = rex.call("session.close_layer", {
					session_id = run.session_id,
					layer_id = run.layer_id,
				})
			end
			if not closed and refresh_run(run).layer_state ~= "closed" then
				-- The agent still runs, so the stop is taken back.
				local fresh = core.load_run(dir, id)
				local msg = "hub_stop: could not close the agent's pane: " .. tostring(cerr)
				if was and fresh and fresh.status == "stopped" then
					fresh.status, fresh.finished, fresh.finish_seen = was.status, was.finished, was.finish_seen
					fresh.user_closed, fresh.explicit_stop = was.user_closed, was.explicit_stop
					local saved, serr = core.save_run(dir, fresh)
					if not saved then
						msg = msg .. "; could not take back its stopped status: " .. tostring(serr)
					end
				end
				error(msg, 0)
			end
			if had_focus then
				-- Rex may already have moved focus back to the parent itself.
				local after = session_view(run.session_id)
				if
					after
					and window_of(after, run.parent_block_id)
					and focused_block(after, run.window_id) ~= run.parent_block_id
				then
					queue_client("client.navigate.back")
				end
			end
		end
		run = core.load_run(dir, id) or run
		run.layer_state = "closed"
		run.user_closed, run.explicit_stop = true, true
		local saved, serr = core.save_run(dir, run)
		if stop_err or not saved then
			error("hub_stop: could not save run " .. id .. ": " .. tostring(stop_err or serr), 0)
		end
		return { id = run.id, status = run.status, layer_state = "closed" }
	end,
})

-- How each hub_dock side maps onto session.move_block: the split's direction,
-- the docked pane's part, and whether that part comes before the anchor.
local dock_sides = {
	right = { direction = "horizontal", side = "after" },
	left = { direction = "horizontal", side = "before" },
	bottom = { direction = "vertical", side = "after" },
	top = { direction = "vertical", side = "before" },
}

--- The pane to dock a run beside: its opener when that is in the layout of
--- the run's tab, else the tab's first tiled pane, else nil. An opener in a
--- float would take the run into that float.
local function dock_anchor(view, run)
	local first
	for _, w in ipairs(view.windows or {}) do
		if w.window_id == run.window_id then
			for _, l in ipairs(w.layers or {}) do
				if l.kind == "tiled" then
					for _, b in ipairs(l.blocks or {}) do
						if b.block_id == run.parent_block_id then
							return b.block_id
						end
						first = first or b.block_id
					end
				end
			end
		end
	end
	return first
end

--- The run `args.id` names, refreshed; a key or the palette picks one of the
--- session's open runs that `fits`.
local function run_to_move(name, ctx, args, fits)
	local id = args.id
	if id == nil and core.can_prompt(ctx.origin) then
		local runs = {}
		for _, r in ipairs(open_runs(ctx.session_id or os.getenv("REX_SESSION"))) do
			if fits(r) then
				runs[#runs + 1] = r
			end
		end
		id = pick_run(name, "Hub: Move which agent?", runs)
		if id == nil then
			return nil
		end
	end
	if id == nil then
		error(name .. ": id is required", 0)
	end
	local run = core.load_run(core.state_dir(), id)
	if not run then
		error(name .. ": unknown run id: " .. tostring(id), 0)
	end
	run = refresh_run(run)
	if run.layer_state == "closed" then
		error(name .. ": agent layer is closed", 0)
	end
	return run
end

-- 7. hub_dock: move a Hub float into a split beside its opener's pane.
-- The placement is saved, and outlives the pane, so a restart can dock it again.
rex.action({
	name = "hub_dock",
	title = "Hub: Dock Agent in a Split",
	description = "Moves a Hub agent's float into a split beside the pane that opened it.",
	category = "Hub",
	args = {
		id = "string?",
		side = "string?",
		ratio = "number?",
	},
	run = function(ctx, args)
		args = args or {}
		local side = args.side or "right"
		local ratio = args.ratio or 40
		local place = dock_sides[side]
		if not place then
			error("hub_dock: side must be right, left, top or bottom", 0)
		end
		if type(ratio) ~= "number" or ratio <= 0 or ratio >= 100 then
			error("hub_dock: ratio must be a percentage between 0 and 100", 0)
		end
		local run = run_to_move("hub_dock", ctx, args, function(r)
			return r.layer_state ~= "docked"
		end)
		if not run then
			return nil
		end
		if run.layer_state == "docked" then
			error("hub_dock: agent is already docked", 0)
		end
		local view, verr = session_view(run.session_id)
		if not view then
			error("hub_dock: " .. tostring(verr), 0)
		end
		local anchor = dock_anchor(view, run)
		if not anchor then
			error("hub_dock: no pane in the tab to dock beside", 0)
		end
		-- move_block's ratio is the share of the part before the split.
		local before = place.side == "before" and ratio / 100 or (100 - ratio) / 100
		local _, err = rex.call("session.set_layer_state", {
			session_id = run.session_id,
			layer_id = run.layer_id,
			state = "normal",
		})
		if err then
			error("hub_dock: " .. tostring(err), 0)
		end
		_, err = rex.call("session.move_block", {
			session_id = run.session_id,
			block_id = run.child_block_id,
			anchor_block_id = anchor,
			direction = place.direction,
			side = place.side,
			ratio = before,
		})
		if err then
			rex.call("session.set_layer_state", {
				session_id = run.session_id,
				layer_id = run.layer_id,
				state = run.layer_state,
			})
			error("hub_dock: " .. tostring(err), 0)
		end
		local dir = core.state_dir()
		run = core.load_run(dir, run.id) or run
		run.placement, run.dock_side, run.dock_ratio = "docked", side, ratio
		save("hub_dock", dir, run)
		return { id = run.id, layer_state = "docked", anchor_block_id = anchor }
	end,
})

-- 8. hub_float: move a docked Hub agent back into a minimized float.
rex.action({
	name = "hub_float",
	title = "Hub: Float Docked Agent",
	description = "Moves a docked Hub agent back into a minimized float.",
	category = "Hub",
	args = {
		id = "string?",
	},
	run = function(ctx, args)
		args = args or {}
		local run = run_to_move("hub_float", ctx, args, function(r)
			return r.layer_state == "docked"
		end)
		if not run then
			return nil
		end
		if run.layer_state ~= "docked" then
			error("hub_float: agent is not docked", 0)
		end
		local floated, err = rex.call("session.float_block", {
			session_id = run.session_id,
			block_id = run.child_block_id,
			bounds = { 0.1, 0.08, 0.8, 0.78 },
		})
		if not floated then
			error("hub_float: " .. tostring(err), 0)
		end
		-- Fails when the agent was the tab's last visible pane; it then stays open.
		local minimized = rex.call("session.set_layer_state", {
			session_id = run.session_id,
			layer_id = floated.layer_id,
			state = "minimized",
		})
		local dir = core.state_dir()
		run = core.load_run(dir, run.id) or run
		run.layer_id = floated.layer_id
		run.layer_state = minimized and "minimized" or "normal"
		run.placement, run.dock_side, run.dock_ratio = nil, nil, nil
		save("hub_float", dir, run)
		return { id = run.id, layer_state = run.layer_state, layer_id = run.layer_id }
	end,
})

-- The workspace chat (see chat.lua). The `chat` command passes the caller's
-- pane as block=$REX_BLOCK: `rex do` gives actions the focused block instead.
local function flow_dir()
	return REX_FLOW_STATE_DIR or os.getenv("REX_FLOW_STATE_DIR") or (home .. "/.config/rex/state/rex-flow")
end

--- The caller's member, its workspace ID, the workspaces and the log path.
local function chat_member(name, block)
	if block == nil or block == "" then
		error(name .. ": block is required (the chat command passes $REX_BLOCK)", 0)
	end
	local state = W.load(flow_dir() .. "/workspaces.json")
	local me, ws = W.member_of(state, block)
	if not me then
		error(name .. ": pane " .. tostring(block) .. " isn't a chat member; run it from an agent's pane", 0)
	end
	return me, ws, state, chat.path(flow_dir(), ws)
end

--- The thread `id` belongs to, from the log's messages; raises when unknown.
local function chat_thread(name, messages, id)
	local m = chat.find(messages, id)
	if not m then
		error(name .. ": no message " .. tostring(id), 0)
	end
	return m.thread or m.id
end

--- `to` as given ("all", or names split by commas or spaces), each checked
--- against the workspace's members.
local function chat_recipients(state, ws, to)
	if to == "all" then
		return "all"
	end
	local known, names = {}, {}
	for _, m in ipairs(W.members(state, ws)) do
		known[m.name] = true
		names[#names + 1] = m.name
	end
	local out = {}
	for n in to:gmatch("[^,%s]+") do
		if not known[n] then
			error("chat_post: unknown recipient " .. n .. " (members: " .. table.concat(names, ", ") .. ")", 0)
		end
		out[#out + 1] = n
	end
	if #out == 0 then
		error("chat_post: to is empty", 0)
	end
	return out
end

--- Wakes the rex-flow watcher; false when it can't be reached. The message is
--- already in the log, so a missing watcher never fails a post.
local function chat_nudge(ws)
	return watcher_perform("chat.nudge", { ws = ws }) ~= nil
end

local chat_kinds = { task = true, discussion = true, reply = true, note = true }

rex.action({
	name = "chat_post",
	title = "Chat: Post",
	category = "Hub",
	args = {
		block = "string?",
		kind = "string?",
		to = "string?",
		thread = "string?",
		reply = "string?",
		round = "number?",
		as = "string?",
		text = "string?",
		file = "string?",
	},
	run = function(_, args)
		args = args or {}
		local me, ws, state, path = chat_member("chat_post", args.block)
		local kind = args.kind
		if not chat_kinds[kind] then
			error("chat_post: kind must be task, discussion, reply or note", 0)
		end
		local from = me.name
		if args.as and args.as ~= "" then
			if kind ~= "note" then
				error("chat_post: as is only allowed with a note", 0)
			end
			-- Only for a council's answers from agents outside the chat.
			if not args.as:match("^[%w_.]+%-cli$") then
				error("chat_post: as must be an agent's NAME-cli", 0)
			end
			from = args.as
		end
		local text = args.text
		if args.file then
			local f, ferr = io.open(args.file, "rb")
			if not f then
				error("chat_post: can't read the message file: " .. tostring(ferr), 0)
			end
			text = f:read("*a")
			f:close()
		end
		if not text or not text:find("%S") then
			error("chat_post: the message is empty", 0)
		end
		text = text:gsub("%s+$", "")

		local messages = chat.load(path)
		local thread, round = nil, args.round
		if kind == "reply" then
			thread = chat_thread("chat_post", messages, args.reply or args.thread)
			round = round or chat.find(messages, args.reply or args.thread).round
		elseif args.thread then
			if kind == "task" then
				error("chat_post: a task starts its own thread", 0)
			end
			thread = chat_thread("chat_post", messages, args.thread)
		end
		local to
		if args.to and args.to ~= "" then
			to = chat_recipients(state, ws, args.to)
		elseif thread then
			to = chat.participants(messages, thread, from)
		elseif kind == "note" then
			to = "all"
		else
			error("chat_post: to is required for a new " .. kind, 0)
		end

		local msg, err = chat.append(path, {
			ts = os.time(),
			from = from,
			to = to,
			thread = thread,
			kind = kind,
			text = text,
			round = round,
		})
		if not msg then
			error("chat_post: " .. tostring(err), 0)
		end
		return { id = msg.id, thread = msg.thread, from = from, to = to, ws = ws, nudged = chat_nudge(ws) }
	end,
})

rex.action({
	name = "chat_read",
	title = "Chat: Read",
	category = "Hub",
	args = {
		block = "string?",
		thread = "string?",
		since = "string?",
		round = "number?",
	},
	run = function(_, args)
		args = args or {}
		local _, ws, _, path = chat_member("chat_read", args.block)
		local thread = args.thread and chat_thread("chat_read", chat.load(path), args.thread)
		local got, cursor = chat.read(path, { since = args.since, thread = thread, round = args.round })
		return { ws = ws, messages = got, cursor = cursor, text = chat.format(got) }
	end,
})

-- Waits for the thread's next message from someone else. With no cursor it
-- starts after the caller's last message in the thread, or after its first.
-- Rex ends a `rex do` action after 30 s, so one call waits at most 25 s and
-- returns its cursor for the next call.
rex.action({
	name = "chat_wait",
	title = "Chat: Wait",
	category = "Hub",
	args = {
		block = "string?",
		thread = "string?",
		from = "string?",
		round = "number?",
		since = "string?",
		timeout = "number?",
	},
	run = function(_, args)
		args = args or {}
		local me, ws, _, path = chat_member("chat_wait", args.block)
		if not args.thread then
			error("chat_wait: thread is required", 0)
		end
		local messages = chat.load(path)
		local thread = chat_thread("chat_wait", messages, args.thread)
		local since = args.since
		if not since then
			since = thread
			for _, m in ipairs(messages) do
				if m.thread == thread and m.from == me.name then
					since = m.id
				end
			end
		end
		local deadline = os.time() + math.max(0, math.min(args.timeout or 25, 25))
		while true do
			local got, cursor = chat.read(path, {
				since = since,
				thread = thread,
				round = args.round,
				from = args.from,
				not_from = me.name,
			})
			since = cursor
			if #got > 0 or os.time() >= deadline then
				return { ws = ws, thread = thread, messages = got, cursor = since, text = chat.format(got) }
			end
			chat.sleep(1)
		end
	end,
})

rex.action({
	name = "chat_who",
	title = "Chat: Members",
	category = "Hub",
	args = { block = "string?" },
	run = function(_, args)
		args = args or {}
		local me, ws, state = chat_member("chat_who", args.block)
		local members, lines = W.members(state, ws), {}
		for _, m in ipairs(members) do
			local line = string.format("%-12s %-9s %s", m.name, m.agent or "?", m.role or ""):gsub("%s+$", "")
			lines[#lines + 1] = m.name == me.name and line .. " (you)" or line
		end
		return { ws = ws, me = me.name, members = members, text = table.concat(lines, "\n") }
	end,
})

-- The Agent Dashboard float, in the current tab; a second run closes it,
-- unless it names a workspace: then the float opens again on that one.
-- The action keeps the sidecar's old name, for users' key bindings.
local dashboard_label = "Agent Dashboard"

rex.action({
	name = "rex_sidecar_dashboard",
	title = "Agent Dashboard",
	description = "Shows every coding agent in Rex, the ones that need you first, and goes to the one you pick.",
	category = "Claude Code",
	keywords = "agents dashboard status overview working waiting blocked",
	args = { workspace = "string?" },
	run = function(ctx, args)
		local session_id = ctx.session_id or os.getenv("REX_SESSION")
		local view, err = session_view(session_id)
		local window = view and find_window(view, ctx.block_id)
		if not window then
			error("Agent Dashboard: " .. tostring(err or "no tab to open in"), 0)
		end
		for _, l in ipairs(window.layers or {}) do
			for _, b in ipairs(l.kind ~= "tiled" and l.blocks or {}) do
				if b.label == dashboard_label then
					rex.call("session.close_layer", { session_id = session_id, layer_id = l.layer_id })
					if not (args and args.workspace) then
						return "closed"
					end
				end
			end
		end
		local command = { rex_binary, "--autostart=false", "do", base .. "dashboard-view.lua" }
		if args and args.workspace then
			command[#command + 1] = "workspace=" .. args.workspace
		end
		local r, nerr = rex.call("session.new_layer", {
			session_id = session_id,
			window_id = window.window_id,
			bounds = { 0.05, 0.06, 0.9, 0.86 },
			focus = true,
			layout = { block = { flavor = "com.superlogical.terminal.shell", label = dashboard_label, options = { command = command } } },
		})
		if not r then
			error("Agent Dashboard: " .. tostring(nerr), 0)
		end
		return "opened"
	end,
})

rex.bind("cmd+ctrl+alt+shift+d", "rex_sidecar_dashboard")

-- Hyper+H, then a letter. No args, so each action asks for what it needs.
rex.bind("cmd+ctrl+alt+shift+h>r", "hub_run")
rex.bind("cmd+ctrl+alt+shift+h>s", "hub_send")
rex.bind("cmd+ctrl+alt+shift+h>t", "hub_toggle")
rex.bind("cmd+ctrl+alt+shift+h>x", "hub_stop")
