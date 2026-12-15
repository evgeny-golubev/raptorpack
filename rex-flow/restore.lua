-- Hub partner runs across a Rex restart. While a partner runs, the watcher
-- keeps on its record how its agent resumes (`remember`). When the watcher
-- starts under a new server, after the workspaces are matched, it opens the
-- partners of an earlier server again (`wanted`, `reopen`): minimized or
-- docked as before, with the same run id and chat name.

local R = {}

local terminal = "com.superlogical.terminal"

-- How each hub_dock side maps onto session.move_block: the split's direction,
-- the docked pane's part, and whether that part comes before the anchor.
R.dock_sides = {
	right = { direction = "horizontal", side = "after" },
	left = { direction = "horizontal", side = "before" },
	bottom = { direction = "vertical", side = "after" },
	top = { direction = "vertical", side = "before" },
}

--- move_block's ratio, the share of the part before the split, for a docked
--- pane taking `percent` of it on `place`'s side.
function R.dock_ratio(place, percent)
	return place.side == "before" and percent / 100 or (100 - percent) / 100
end

--- How long before the old watcher's last heartbeat a close still counts
--- as the shutdown's (the heartbeat comes every 5 s).
R.shutdown_grace = 10

--- The last heartbeat at `path` of an earlier server's watcher, as
--- { instance_id, at }, or nil. Read before this watcher writes its own.
function R.last_alive(path, instance_id)
	local f = io.open(path, "r")
	if not f then
		return nil
	end
	local text = f:read("*a")
	f:close()
	local ok, beat = pcall(rex.json.decode, text)
	if ok and type(beat) == "table" and beat.instance_id ~= instance_id and tonumber(beat.at) then
		return { instance_id = beat.instance_id, at = tonumber(beat.at) }
	end
end

--- Whether a run is a partner of an earlier server to open again. As Rex
--- quits, the wrapper pokes hub_status, and a server that already dropped
--- the pane marks the run user_closed; a close that came after the old
--- watcher's last heartbeat (or just before it) is taken as the shutdown's.
--- A run stopped with hub_stop (`explicit_stop`) never is.
function R.wanted(run, instance_id, last)
	if run.mode ~= "partner" or not run.instance_id or run.instance_id == instance_id then
		return false
	end
	if run.explicit_stop or (run.status ~= "running" and run.status ~= "stopped") then
		return false
	end
	if run.user_closed ~= true then
		return true
	end
	return last ~= nil and last.instance_id == run.instance_id and (run.finished or 0) >= last.at - R.shutdown_grace
end

--- Puts the agent's resume command, conversation and transcript, and the
--- opener's chat name on `run`. A session not known yet keeps what was
--- saved. Returns whether anything changed.
function R.remember(run, argv, sess, opener_name)
	local changed = false
	local function set(key, value)
		if value ~= nil and rex.json.encode(value) ~= rex.json.encode(run[key]) then
			run[key], changed = value, true
		end
	end
	set("resume_argv", argv)
	if argv then
		set("conversation_id", sess and sess.id)
		set("transcript", sess and sess.transcript)
	end
	set("opener_name", opener_name)
	return changed
end

--- The command that opens a partner again: its resume command, or a fresh
--- start with its task and the chat how-to. Both keep the run's extra args.
function R.command(core, run, chat_command)
	if run.resume_argv then
		local argv = {}
		for _, word in ipairs(run.resume_argv) do
			argv[#argv + 1] = word
		end
		for _, word in ipairs(core.split_args(run.args) or {}) do
			argv[#argv + 1] = word
		end
		return argv
	end
	local task = tostring(run.task or "")
	task = (task ~= "" and task .. "\n\n" or "") .. core.chat_howto(chat_command)
	return core.build_command(run.agent, "partner", task, run.model, nil, run.args)
end

--- The pane to dock beside: the opener's pane when it is in the tab's
--- layout, else the tab's first tiled pane. An opener in a float would take
--- the partner into that float.
function R.anchor(view, window_id, opener)
	local first
	for _, w in ipairs(view.windows or {}) do
		if w.window_id == window_id then
			for _, l in ipairs(w.layers or {}) do
				if l.kind == "tiled" then
					for _, b in ipairs(l.blocks or {}) do
						if opener and b.block_id == opener then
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

--- What to do with the pane Rex brought back for a partner's old pane, with
--- only a shell in it: "close" it at its idle login shell, "wait" while the
--- shell starts, or nil to leave it (gone, renamed or running something).
function R.leftover(view, window_id, block_id, process)
	for _, w in ipairs(view.windows or {}) do
		for _, l in ipairs(w.window_id == window_id and w.layers or {}) do
			for _, b in ipairs(l.blocks or {}) do
				if b.block_id == block_id and (b.label or ""):sub(1, 5) == "Hub: " then
					local fg = process and process.foreground
					if not fg or fg.name == "login" then
						return "wait"
					end
					return (fg.argv0 or ""):sub(1, 1) == "-" and "close" or nil
				end
			end
		end
	end
end

--- Opens `run` again in the window `o.window_id` of session `o.session_id`
--- with the argv `o.command` (wrapper first), docked beside `o.anchor` when
--- it was docked, else minimized. Returns the layer and block IDs and the
--- layer state, or nil and the reason. A failed dock leaves the agent
--- running in its float and returns the reason as a third value.
function R.reopen(run, o)
	local created, err = rex.call("session.new_layer", {
		session_id = o.session_id,
		window_id = o.window_id,
		bounds = { 0.1, 0.08, 0.8, 0.78 },
		focus = false,
		layout = { block = { flavor = terminal .. ".shell", label = o.label, options = { command = o.command, cwd = o.cwd } } },
	})
	if not created then
		return nil, "could not open its float: " .. tostring(err)
	end
	local block = created.block_ids and created.block_ids[1]
	local dock_err
	if run.placement == "docked" then
		local place = R.dock_sides[run.dock_side or "right"] or R.dock_sides.right
		local ratio = tonumber(run.dock_ratio) or 40
		if not o.anchor then
			dock_err = "no pane in the tab to dock beside"
		else
			local _, merr = rex.call("session.move_block", {
				session_id = o.session_id,
				block_id = block,
				anchor_block_id = o.anchor,
				direction = place.direction,
				side = place.side,
				ratio = R.dock_ratio(place, ratio),
			})
			if merr == nil then
				return { layer_id = created.layer_id, block_id = block, layer_state = "docked" }
			end
			dock_err = tostring(merr)
		end
	end
	rex.call("session.set_layer_state", { session_id = o.session_id, layer_id = created.layer_id, state = "minimized" })
	return { layer_id = created.layer_id, block_id = block, layer_state = "minimized" }, nil, dock_err
end

return R
