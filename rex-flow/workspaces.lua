-- Workspaces (one per Rex tab) and their chat members, kept in
-- <state>/workspaces.json. The rex-flow watcher is the only writer; chat and
-- Hub load the file and read it with the functions here.
--
-- State: { workspaces = { [ws_id] = ws } }, where ws is
--   session_id, session_label, window_id, label, position (tab index),
--   instance_id (the server it was bound under), gone_at (os.time) when its
--   tab is gone, closed when its tab was closed (never matched again),
--   counters = { [agent] = last number },
--   members = { [block_id] = { name, agent, role, cwd } },
--   left = { member, ... } members from before a restart, not yet back.
-- role is nil for an agent pane, or "hub" or "partner".

local W = {}

local gone_for = 7 * 24 * 3600

--- rex-flow's state folder; REX_FLOW_STATE_DIR in tests.
function W.state_dir()
	return REX_FLOW_STATE_DIR or os.getenv("REX_FLOW_STATE_DIR") or ((os.getenv("HOME") or "") .. "/.config/rex/state/rex-flow")
end

function W.path()
	return W.state_dir() .. "/workspaces.json"
end

function W.empty()
	return { workspaces = {} }
end

--- The state in `path`; a missing or corrupt file reads as empty.
function W.load(path)
	local f = io.open(path, "r")
	if not f then
		return W.empty()
	end
	local text = f:read("*a")
	f:close()
	local ok, value = pcall(rex.json.decode, text)
	if not ok or type(value) ~= "table" or type(value.workspaces) ~= "table" then
		return W.empty()
	end
	return value
end

--- Writes the state through a temp file in the same folder and a rename.
function W.save(path, state)
	local tmp = path .. ".tmp"
	local f, err = io.open(tmp, "w")
	if not f then
		return nil, err
	end
	local wrote, werr = f:write(rex.json.encode(state))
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

--- Panes that are never members: the extensions' own.
function W.helper(label)
	label = label or ""
	return label == "Crabs" or label == "Agent Dashboard" or label:sub(1, 9) == "Sidecar: "
		or label:sub(1, 6) == "Diff: " or label:sub(1, 6) == "View: "
end

--- Hub panes join only through register, with their role.
local function hub_pane(label)
	return label ~= nil and label:sub(1, 5) == "Hub: "
end

--- A tab's own name, or nil for Rex's default `Window <hex>`.
local function named(label)
	if label == nil or label == "" or label:match("^Window %x+$") then
		return nil
	end
	return label
end

local function new_id(state)
	while true do
		local id = string.format("ws-%04x", math.random(0, 0xffff))
		if not state.workspaces[id] then
			return id
		end
	end
end

--- The live workspace of a window: its ID and record, or nil.
function W.workspace_of(state, window_id)
	for id, ws in pairs(state.workspaces) do
		if ws.window_id == window_id and not ws.gone_at then
			return id, ws
		end
	end
end

--- The member in a pane, and its workspace's ID, or nil.
function W.member_of(state, block_id)
	for id, ws in pairs(state.workspaces) do
		local m = ws.members and ws.members[block_id]
		if m and not ws.gone_at then
			return m, id
		end
	end
end

--- A workspace's members, by name, each with its block_id.
function W.members(state, ws_id)
	local ws = state.workspaces[ws_id]
	local out = {}
	for block_id, m in pairs(ws and ws.members or {}) do
		out[#out + 1] = { block_id = block_id, name = m.name, agent = m.agent, role = m.role, cwd = m.cwd }
	end
	table.sort(out, function(a, b)
		return a.name < b.name
	end)
	return out
end

--- Takes the left member called `name`, or else, for a plain agent pane, the
--- first plain one of `agent` that worked in `cwd`, or else any. A Hub pane
--- comes back only by its name, so a new run never takes an old one's.
local function reclaim(ws, agent, role, cwd, name)
	local left = ws.left or {}
	local pick
	for i, m in ipairs(left) do
		if name and m.name == name then
			pick = i
			break
		elseif not name and role == nil and m.agent == agent and m.role == nil
			and (pick == nil or (m.cwd == cwd and left[pick].cwd ~= cwd)) then
			pick = i
		end
	end
	if pick then
		return table.remove(left, pick)
	end
end

--- Makes the pane a member of the workspace and returns it. A pane already in
--- it keeps its name and takes the new role; a new one gets `name`, or the
--- name its agent had before a restart, or the agent's next number.
function W.register(state, ws_id, block_id, agent, role, cwd, name)
	local ws = assert(state.workspaces[ws_id], "no workspace " .. tostring(ws_id))
	ws.members = ws.members or {}
	local m = ws.members[block_id]
	if m and m.agent == agent then
		m.role, m.cwd = role, cwd or m.cwd
		return m
	end
	local back = reclaim(ws, agent, role, cwd, name)
	if not name and back then
		name = back.name
	end
	if not name then
		ws.counters = ws.counters or {}
		local n = (ws.counters[agent] or 0) + 1
		ws.counters[agent] = n
		name = agent .. "-" .. n
	end
	m = { name = name, agent = agent, role = role, cwd = cwd }
	ws.members[block_id] = m
	return m
end

--- Drops the pane's member; its name is not given out again.
function W.unregister(state, block_id)
	for _, ws in pairs(state.workspaces) do
		if ws.members and ws.members[block_id] then
			ws.members[block_id] = nil
			return true
		end
	end
	return false
end

--- Each window's blocks, in all layers, and the folders of its panes.
local function window_blocks(w, panes)
	local blocks, folders = {}, {}
	for _, l in ipairs(w.layers or {}) do
		for _, b in ipairs(l.blocks or {}) do
			blocks[#blocks + 1] = b
			local p = panes[b.block_id]
			if p and p.cwd then
				folders[p.cwd] = true
			end
		end
	end
	return blocks, folders
end

--- How well a workspace from an earlier server fits a window: how many of its
--- members' folders the tab has, then whether it sits in the same place.
local function fit(ws, folders, position)
	local seen, n = {}, 0
	local function count(m)
		if m.cwd and folders[m.cwd] and not seen[m.cwd] then
			seen[m.cwd], n = true, n + 1
		end
	end
	for _, m in pairs(ws.members or {}) do
		count(m)
	end
	for _, m in ipairs(ws.left or {}) do
		count(m)
	end
	return n, ws.position == position and 1 or 0
end

--- Which workspace from an earlier server each unbound window is, by
--- position: same session label and tab name, best fit first across all the
--- windows, so a window with no folder of its own yet doesn't take one that
--- fits a later window better. An unnamed tab needs a folder or place to
--- match.
local function matches(state, session, windows, folders, unbound, instance_id)
	local fits = {}
	for position, w in ipairs(windows) do
		if unbound[position] then
			for id, ws in pairs(state.workspaces) do
				if not ws.closed and ws.instance_id ~= instance_id and ws.session_label == session.label
					and named(ws.label) == named(w.label) then
					local n, p = fit(ws, folders[position], position)
					if named(w.label) or n > 0 or p > 0 then
						fits[#fits + 1] = { position = position, id = id, n = n, p = p }
					end
				end
			end
		end
	end
	table.sort(fits, function(a, b)
		if a.n ~= b.n then
			return a.n > b.n
		elseif a.p ~= b.p then
			return a.p > b.p
		elseif a.position ~= b.position then
			return a.position < b.position
		end
		return a.id < b.id
	end)
	local chosen, taken = {}, {}
	for _, f in ipairs(fits) do
		if not chosen[f.position] and not taken[f.id] then
			chosen[f.position], taken[f.id] = f.id, true
		end
	end
	return chosen
end

--- The workspace this server bound the window to, gone or not.
local function bound(state, window_id, instance_id)
	for id, ws in pairs(state.workspaces) do
		if ws.window_id == window_id and ws.instance_id == instance_id then
			return id, ws
		end
	end
end

--- Detaches a rebound workspace's members: their panes are gone, but each
--- agent can take its name back with register. Hub runs never come back
--- after a restart, so theirs are dropped.
local function detach(ws)
	ws.left = ws.left or {}
	for _, m in pairs(ws.members or {}) do
		if m.role ~= "hub" then
			ws.left[#ws.left + 1] = m
		end
	end
	ws.members = {}
end

--- Brings one session's tabs and agent panes up to date: every tab gets a
--- workspace (its own, one from before a restart that fits, or a new one),
--- agent panes join, and members whose pane is gone or no longer runs its
--- agent leave. Tabs of this session no longer there are marked gone and
--- closed.
--- `session` is { session_id, label }; `view` is session.view's; `panes`
--- maps a terminal pane's block ID to { cwd, agent = adapter ID or nil },
--- and leaves out panes Rex couldn't tell about.
function W.sync(state, session, view, panes, instance_id, now)
	local windows, blocks, folders, unbound = view.windows or {}, {}, {}, {}
	for position, w in ipairs(windows) do
		blocks[position], folders[position] = window_blocks(w, panes)
		unbound[position] = bound(state, w.window_id, instance_id) == nil
	end
	local matched = matches(state, session, windows, folders, unbound, instance_id)
	-- Hub members by pane, read before any leave, so one moved to another tab joins there.
	local hubs = {}
	for _, ws in pairs(state.workspaces) do
		for block_id, m in pairs(ws.members or {}) do
			if m.role and ws.instance_id == instance_id and not ws.gone_at then
				hubs[block_id] = m
			end
		end
	end
	local seen = {}
	for position, w in ipairs(windows) do
		local id, ws = bound(state, w.window_id, instance_id)
		if not id then
			id = matched[position]
			if id then
				ws = state.workspaces[id]
				detach(ws)
			else
				id = new_id(state)
				ws = { counters = {}, members = {} }
				state.workspaces[id] = ws
			end
		end
		seen[id] = true
		ws.session_id, ws.session_label, ws.window_id = session.session_id, session.label, w.window_id
		ws.label, ws.position, ws.instance_id, ws.gone_at, ws.closed = w.label, position, instance_id, nil, nil

		local here = {}
		for _, b in ipairs(blocks[position]) do
			here[b.block_id] = true
			local p = panes[b.block_id]
			local m = ws.members[b.block_id]
			if p and p.agent and not W.helper(b.label) and not hub_pane(b.label) then
				W.register(state, id, b.block_id, p.agent, m and m.agent == p.agent and m.role or nil, p.cwd)
			elseif not m and hubs[b.block_id] and hub_pane(b.label) then
				local h = hubs[b.block_id]
				W.register(state, id, b.block_id, h.agent, h.role, h.cwd)
			elseif m and not m.role and p then
				ws.members[b.block_id] = nil
			end
		end
		for block_id in pairs(ws.members) do
			if not here[block_id] then
				ws.members[block_id] = nil
			end
		end
	end
	for id, ws in pairs(state.workspaces) do
		if not seen[id] and ws.session_id == session.session_id and not ws.gone_at then
			ws.gone_at, ws.closed = now, true
		end
	end
end

--- Marks gone the workspaces of sessions that aren't open (`live` is a set
--- of session IDs). Those from an earlier server can still be matched when
--- their session comes back.
function W.end_sessions(state, live, now)
	for _, ws in pairs(state.workspaces) do
		if not live[ws.session_id] and not ws.gone_at then
			ws.gone_at = now
		end
	end
end

--- Drops workspaces gone for 7 days and returns their IDs.
function W.prune(state, now)
	local dropped = {}
	for id, ws in pairs(state.workspaces) do
		if ws.gone_at and now - ws.gone_at >= gone_for then
			state.workspaces[id] = nil
			dropped[#dropped + 1] = id
		end
	end
	return dropped
end

return W
