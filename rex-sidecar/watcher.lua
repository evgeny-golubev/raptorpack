-- Opens a "Sidecar" pane beside every pane that runs a coding agent (Claude
-- Code or Codex; see agents/init.lua), and closes it when the agent exits. The
-- pane runs panel.lua, which shows what changed and the session's activity
-- and context.
-- init.lua starts it with every config load (`rex do --all watcher.lua`).

local terminal = "com.superlogical.terminal"
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local viewer = dir .. "panel.lua"
local settings = dofile(dir .. "settings.lua")
local agents = dofile(dir .. "../agents/init.lua")
--- Where settings.json lives; the tests point it elsewhere.
local base = REX_SIDECAR_TEST_BASE or dir
local home = os.getenv("HOME") or ""
local rex_binary = home
	.. "/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex"

--- Marks this script's server connection, so a second copy started by
--- `rex config reload` sees the first one and quits.
local client_label = "rex-sidecar"

--- Every sidecar pane's label starts with this; rex-resume skips them.
local label_prefix = "Sidecar: "
--- What panes were labelled before the rename; only ever closed.
local old_label_prefix = "Changes: "
--- Delegated Hub agents run in minimized floats and reuse the parent's sidecar.
local hub_label_prefix = "Hub: "

--- The share of the split the Claude pane keeps.
local claude_ratio = 0.7

--- Claude pane block ID -> { session_id, sidecar = block ID or nil }. An
--- entry stays while Claude runs even without a sidecar pane (the user
--- closed it), so the pane isn't opened again until Claude exits.
local claude_panes = {}
--- Sidecar pane block ID -> its Claude pane's block ID.
local owners = {}

local function check(value, err)
	if err ~= nil then
		error(err, 0)
	end
	return value
end

--- Whether an agent runs in the pane: in the foreground, or under a command
--- it started in the foreground.
local function runs_claude(foreground, ancestors)
	return agents.find(foreground, ancestors) ~= nil
end

local function is_sidecar_label(label)
	return label ~= nil
		and (label:sub(1, #label_prefix) == label_prefix or label:sub(1, #old_label_prefix) == old_label_prefix)
end

local function repo_root(cwd)
	if not cwd then
		return nil
	end
	local r = rex.exec({ "git", "-C", cwd, "rev-parse", "--show-toplevel" }, { timeout = 5 })
	if r and r.ok then
		return (r.stdout:gsub("%s+$", ""))
	end
end

--- The app re-balances a new split in the tab it shows, so the ratio is set
--- again once it has.
local function keep_ratio(session_id, before, after)
	rex.after(0.5, function()
		local _, err = rex.call("session.resize_pane", {
			session_id = session_id,
			direction = "horizontal",
			before_block_id = before,
			after_block_id = after,
			ratio = claude_ratio,
		})
		if err ~= nil then
			rex.log("warn", "sizing a sidecar pane: " .. err)
		end
	end)
end

--- Opens a sidecar pane to the right of the Claude pane, in its repository's
--- root or its own directory, and returns its block ID.
local function open(session_id, block_id, cwd)
	local root = repo_root(cwd) or cwd or home
	local result, err = rex.call("session.new_split", {
		session_id = session_id,
		anchor_id = block_id,
		direction = "horizontal",
		side = "after",
		ratio = claude_ratio,
		focus = false,
		layout = {
			block = {
				flavor = terminal .. ".shell",
				label = label_prefix .. (root:match("[^/]+$") or root),
				options = {
					command = { rex_binary, "--autostart=false", "do", viewer, "claude=" .. block_id, "cwd=" .. root },
					shell = "none",
					cwd = root,
				},
			},
		},
	})
	if err ~= nil then
		rex.log("warn", "opening a sidecar pane: " .. err)
		return nil
	end
	local sidecar = result.block_ids[1]
	-- Panes this connection owns stay at 80x24; the app sizes them once it
	-- owns them.
	local _, disown_err = rex.call("session.disown_block", { session_id = session_id, block_ids = { sidecar } })
	if disown_err ~= nil then
		rex.log("warn", "handing a sidecar pane to the app: " .. disown_err)
	end
	owners[sidecar] = block_id
	keep_ratio(session_id, block_id, sidecar)
	return sidecar
end

local function close(block_id)
	local pane = claude_panes[block_id]
	claude_panes[block_id] = nil
	if pane and pane.sidecar then
		owners[pane.sidecar] = nil
		local _, err = rex.call("block.close", { session_id = pane.session_id, block_id = pane.sidecar })
		if err ~= nil then
			rex.log("warn", "closing a sidecar pane: " .. err)
		end
	end
end

local update

--- A pane started with a command (`rex split -- claude`) reports its login
--- shell, which then execs Claude without another process_changed event, so
--- a pane without Claude is looked at once more a second later.
local function recheck_later(session_id, block_id)
	rex.after(1, function()
		local r = rex.block.call(terminal, "process", { session_id = session_id, block_id = block_id })
		if r then
			update(session_id, block_id, r.foreground, r.ancestors, true)
		end
	end)
end

local function is_hub_pane(session_id, block_id)
	local result = rex.call("session.list_blocks", { session_id = session_id })
	for _, b in ipairs(result and result.blocks or {}) do
		if b.block_id == block_id then
			return b.label ~= nil and b.label:sub(1, #hub_label_prefix) == hub_label_prefix
		end
	end
	return false
end

update = function(session_id, block_id, foreground, ancestors, rechecked)
	if owners[block_id] then
		return
	end
	if runs_claude(foreground, ancestors) then
		if not claude_panes[block_id] then
			if is_hub_pane(session_id, block_id) then
				return
			end
			local cwd = foreground and foreground.cwd
			local sidecar = settings.auto_show(base) and open(session_id, block_id, cwd) or nil
			claude_panes[block_id] = { session_id = session_id, sidecar = sidecar }
		end
	elseif claude_panes[block_id] then
		close(block_id)
	elseif not rechecked then
		recheck_later(session_id, block_id)
	end
end

--- The agent pane a sidecar pane was split from: the block before it.
local function split_from(session_id, sidecar)
	local r = rex.call("session.view", { session_id = session_id })
	local view = r and (r.view or r) or {}
	for _, w in ipairs(view.windows or {}) do
		for _, l in ipairs(w.layers or {}) do
			local agent = settings.beside(l.layout, sidecar, "after")
			if agent then
				return agent
			end
		end
	end
end

--- "Toggle Sidecar Pane" opens sidecar panes itself; they are taken on here so
--- they still close with their agent. A second one for the same agent is closed.
local function adopt(session_id, block_id)
	if owners[block_id] then
		return
	end
	local label
	local listed = rex.call("session.list_blocks", { session_id = session_id })
	for _, b in ipairs(listed and listed.blocks or {}) do
		if b.block_id == block_id then
			label = b.label
		end
	end
	if not (label and label:sub(1, #label_prefix) == label_prefix) then
		return
	end
	local agent = split_from(session_id, block_id)
	if not agent then
		rex.log("warn", "no agent pane beside the sidecar pane " .. block_id)
		return
	end
	local pane = claude_panes[agent]
	if pane and pane.sidecar then
		local _, err = rex.call("block.close", { session_id = session_id, block_id = block_id })
		if err ~= nil then
			rex.log("warn", "closing a second sidecar pane: " .. err)
		end
		return
	end
	pane = pane or { session_id = session_id }
	claude_panes[agent] = pane
	pane.sidecar = block_id
	owners[block_id] = agent
	keep_ratio(session_id, agent, block_id)
end

for _, c in ipairs(check(rex.call("client.list")).clients) do
	if c.info and c.info.label == client_label then
		rex.stop(0)
	end
end
check(rex.call("client.set_label", { label = client_label }))

-- Sidecar panes left by an earlier copy are closed and opened again, so this
-- copy knows which Claude pane each belongs to.
for _, s in ipairs(check(rex.call("session.list")).sessions) do
	-- Block methods only reach sessions this connection is attached to.
	check(rex.call("session.attach", { session_id = s.session_id }))
	local blocks = check(rex.call("session.list_blocks", { session_id = s.session_id })).blocks
	for _, b in ipairs(blocks) do
		if is_sidecar_label(b.label) then
			rex.call("block.close", { session_id = s.session_id, block_id = b.block_id })
		end
	end
	for _, b in ipairs(blocks) do
		if b.creator_name == terminal and b.placement == "placed" and not is_sidecar_label(b.label) then
			local r = rex.block.call(terminal, "process", { session_id = s.session_id, block_id = b.block_id })
			if r then
				update(s.session_id, b.block_id, r.foreground, r.ancestors, true)
			end
		end
	end
end

rex.on("session_created", function(_, ev)
	local _, err = rex.call("session.attach", { session_id = ev.session_id })
	if err ~= nil then
		rex.log("warn", "attaching to a new session: " .. err)
	end
end)

rex.on("terminal.process_changed", function(ctx, ev)
	update(ctx.session_id, ctx.block_id, ev.foreground, ev.ancestors)
end)

rex.on("block_created", function(ctx, ev)
	adopt(ev.session_id or ctx.session_id, ev.block_id)
end)

rex.on("block_closed", function(_, ev)
	local id = ev.block_id
	if owners[id] then
		local pane = claude_panes[owners[id]]
		if pane then
			pane.sidecar = nil
		end
		owners[id] = nil
	elseif claude_panes[id] then
		close(id)
	end
end)
