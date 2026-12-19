-- Opens a "Sidecar" pane on the right of every tab that runs a coding agent
-- (Claude Code, Codex, agy, Pi, OpenCode or Cursor; see agents/init.lua) in
-- a split, and closes it when the tab's last agent exits. The pane runs
-- panel.lua, which shows what changed and the session's activity and context.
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

--- What panes were labelled before the rename; only ever closed.
local old_label_prefix = "Changes: "

--- Agent pane block ID -> { session_id, window_id, or false in a float, or
--- nil while the session's view couldn't be read, cwd }.
local claude_panes = {}
--- Window ID -> { session_id, agents = count, sidecar = block ID, or false
--- once the user closed it }. A pane the user closes stays closed until the
--- tab has no agent left.
local tabs = {}
--- Sidecar pane block ID -> its window ID.
local owners = {}

local function check(value, err)
	if err ~= nil then
		error(err, 0)
	end
	return value
end

--- Whether an agent runs in the pane: in the foreground, under a command it
--- started in the foreground, or as a child of the foreground (e.g. under a
--- login wrapper where Rex reports no ancestors).
local function runs_claude(process)
	return agents.in_process(process) ~= nil
end

local function is_sidecar_label(label)
	return settings.is_sidecar(label) or (label ~= nil and label:sub(1, #old_label_prefix) == old_label_prefix)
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

local function session_view(session_id)
	local r, err = rex.call("session.view", { session_id = session_id })
	return r and (r.view or r), err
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
			ratio = settings.ratio,
		})
		if err ~= nil then
			rex.log("warn", "sizing a sidecar pane: " .. err)
		end
	end)
end

--- Opens the tab's sidecar pane right of everything in it, in the agent's
--- repository root or its own directory, and returns its block ID.
local function open(session_id, window_id, agent, cwd, retried)
	-- The tab's later view events don't open it again, as its agent stays put.
	local function retry()
		rex.after(1, function()
			local tab = tabs[window_id]
			if tab and tab.sidecar == nil then
				tab.sidecar = open(session_id, window_id, agent, cwd, true)
			end
		end)
	end
	local view, view_err = session_view(session_id)
	if not view then
		rex.log("warn", "opening a sidecar pane: reading the session's view: " .. tostring(view_err))
		if not retried then
			retry()
		end
		return nil
	end
	local window = settings.window(view, window_id)
	local anchor = settings.tab_root(window)
	if not anchor then
		return nil
	end
	local root = repo_root(cwd) or cwd or home
	local result, err = rex.call(
		"session.new_split",
		settings.split(session_id, anchor, window_id, settings.tab_name(window, root), root, rex_binary, viewer, terminal)
	)
	if err ~= nil then
		-- The crab pane opening in the same tab at once replaces the split this
		-- one was anchored to: try again once the tab has settled.
		if not retried and tostring(err):find("not_found", 1, true) then
			retry()
		else
			rex.log("warn", "opening a sidecar pane: " .. err)
		end
		return nil
	end
	local sidecar = result.block_ids[1]
	-- Panes this connection owns stay at 80x24; the app sizes them once it
	-- owns them.
	local _, disown_err = rex.call("session.disown_block", { session_id = session_id, block_ids = { sidecar } })
	if disown_err ~= nil then
		rex.log("warn", "handing a sidecar pane to the app: " .. disown_err)
	end
	owners[sidecar] = window_id
	keep_ratio(session_id, agent, sidecar)
	return sidecar
end

local function close_sidecar(tab)
	if tab.sidecar then
		owners[tab.sidecar] = nil
		local _, err = rex.call("block.close", { session_id = tab.session_id, block_id = tab.sidecar })
		if err ~= nil then
			rex.log("warn", "closing a sidecar pane: " .. err)
		end
	end
end

--- Counts an agent pane in its tab, opening the tab's sidecar pane when it
--- has none yet.
local function join(session_id, window_id, block_id, cwd)
	local tab = tabs[window_id]
	if not tab then
		tab = { session_id = session_id, agents = 0 }
		tabs[window_id] = tab
	end
	tab.agents = tab.agents + 1
	if tab.sidecar == nil then
		if settings.auto_show(base) then
			tab.sidecar = open(session_id, window_id, block_id, cwd)
		else
			tab.sidecar = false
		end
	end
end

--- Takes an agent pane off its tab's count; the sidecar goes with the last.
local function leave(window_id)
	local tab = tabs[window_id]
	if not tab then
		return
	end
	tab.agents = tab.agents - 1
	if tab.agents <= 0 then
		close_sidecar(tab)
		tabs[window_id] = nil
	end
end

--- The tab an agent pane counts in: its window when it is tiled, false in a
--- float.
local function tiled_in(view, block_id)
	local window = settings.tab_of(view, block_id)
	return window and window.window_id or false
end

local relayout

local function claude_started(session_id, block_id, cwd)
	local view = session_view(session_id)
	local window_id = view and tiled_in(view, block_id)
	claude_panes[block_id] = { session_id = session_id, window_id = window_id, cwd = cwd }
	if window_id then
		join(session_id, window_id, block_id, cwd)
	elseif not view then
		rex.after(1, function()
			relayout(session_id)
		end)
	end
end

local function claude_stopped(block_id)
	local pane = claude_panes[block_id]
	claude_panes[block_id] = nil
	if pane and pane.window_id then
		leave(pane.window_id)
	end
end

--- Moves the session's agent panes that went to another tab, or between a
--- split and a float, to the count of the tab they are in now.
relayout = function(session_id)
	local view
	for block_id, pane in pairs(claude_panes) do
		if pane.session_id == session_id then
			if not view then
				-- Without a view every pane would read as floating and lose its sidecar.
				view = session_view(session_id)
				if not view then
					return
				end
			end
			local window_id = tiled_in(view, block_id)
			if window_id ~= pane.window_id then
				local was = pane.window_id
				pane.window_id = window_id
				if window_id then
					join(session_id, window_id, block_id, pane.cwd)
				end
				if was then
					leave(was)
				end
			end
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
			update(session_id, block_id, r, true)
		end
	end)
end

update = function(session_id, block_id, process, rechecked)
	if owners[block_id] then
		return
	end
	if runs_claude(process) then
		local adapter, p = agents.in_process(process)
		local fg = process and process.foreground or {}
		local cwd = (p and p.cwd) or fg.cwd
		if not claude_panes[block_id] then
			claude_started(session_id, block_id, cwd)
		end
	elseif claude_panes[block_id] then
		claude_stopped(block_id)
	elseif not rechecked then
		recheck_later(session_id, block_id)
	end
end

--- Makes `block_id` the tab's sidecar pane, or closes it when the tab has
--- one already. Returns whether it was taken.
local function take(session_id, block_id, window_id)
	local tab = tabs[window_id]
	if tab and tab.sidecar and tab.sidecar ~= block_id then
		local _, err = rex.call("block.close", { session_id = session_id, block_id = block_id })
		if err ~= nil then
			rex.log("warn", "closing a second sidecar pane: " .. err)
		end
		return false
	end
	if not tab then
		tab = { session_id = session_id, agents = 0 }
		tabs[window_id] = tab
	end
	tab.sidecar = block_id
	owners[block_id] = window_id
	return true
end

--- "Toggle Sidecar Pane" opens sidecar panes itself; they are taken on here so
--- they still close with the tab's last agent and the tab doesn't get a
--- second one.
local function adopt(session_id, block_id)
	if owners[block_id] then
		return
	end
	local block
	local listed = rex.call("session.list_blocks", { session_id = session_id })
	for _, b in ipairs(listed and listed.blocks or {}) do
		if b.block_id == block_id then
			block = b
		end
	end
	if not (block and settings.is_sidecar(block.label) and block.window_id) then
		return
	end
	if take(session_id, block_id, block.window_id) then
		for agent, pane in pairs(claude_panes) do
			if pane.window_id == block.window_id then
				keep_ratio(session_id, agent, block_id)
				break
			end
		end
	end
end

for _, c in ipairs(check(rex.call("client.list")).clients) do
	if c.info and c.info.label == client_label then
		rex.stop(0)
	end
end
check(rex.call("client.set_label", { label = client_label }))

-- A sidecar pane left by an earlier copy is kept when its command line names
-- its tab; others (a tab's second one, or one opened per agent before
-- sidecars were per tab) are closed. One left in a tab without an agent goes
-- too.
for _, s in ipairs(check(rex.call("session.list")).sessions) do
	-- Block methods only reach sessions this connection is attached to.
	check(rex.call("session.attach", { session_id = s.session_id }))
	local blocks = check(rex.call("session.list_blocks", { session_id = s.session_id })).blocks
	for _, b in ipairs(blocks) do
		if is_sidecar_label(b.label) then
			local r = rex.block.call(terminal, "process", { session_id = s.session_id, block_id = b.block_id })
			local owner = settings.is_sidecar(b.label) and settings.owner(agents.util.args(r and r.foreground and r.foreground.pid))
			if owner and owner == b.window_id then
				take(s.session_id, b.block_id, owner)
			else
				rex.call("block.close", { session_id = s.session_id, block_id = b.block_id })
			end
		end
	end
	for _, b in ipairs(blocks) do
		if b.creator_name == terminal and b.placement == "placed" and not is_sidecar_label(b.label) then
			local r = rex.block.call(terminal, "process", { session_id = s.session_id, block_id = b.block_id })
			if r then
				update(s.session_id, b.block_id, r, true)
			end
		end
	end
	-- An agent whose tab is still unknown may be in a tab with no count yet.
	local unsure = false
	for _, pane in pairs(claude_panes) do
		if pane.session_id == s.session_id and pane.window_id == nil then
			unsure = true
		end
	end
	for window_id, tab in pairs(tabs) do
		if not unsure and tab.session_id == s.session_id and tab.agents <= 0 then
			close_sidecar(tab)
			tabs[window_id] = nil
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
	update(ctx.session_id, ctx.block_id, ev, false)
end)

rex.on("block_created", function(ctx, ev)
	adopt(ev.session_id or ctx.session_id, ev.block_id)
end)

rex.on("session_view_changed", function(ctx, ev)
	relayout(ev.session_id or ctx.session_id)
end)

rex.on("block_closed", function(_, ev)
	local id = ev.block_id
	if owners[id] then
		local window_id = owners[id]
		local tab = tabs[window_id]
		owners[id] = nil
		if tab then
			tab.sidecar = false
			if tab.agents <= 0 then
				tabs[window_id] = nil
			end
		end
	elseif claude_panes[id] then
		claude_stopped(id)
	end
end)
