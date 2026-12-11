-- Starts watcher.lua, which opens a sidecar pane beside each Claude Code pane,
-- on every config load. The server runs this file at start and only accepts
-- connections once it is done, so the retries cover a server that isn't
-- listening yet.
local home = os.getenv("HOME")
local rex_binary = home
	.. "/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex"

rex.exec.start({
	"/bin/sh",
	"-c",
	'mkdir -p ~/.config/rex/state; for i in 1 2 3 4 5 6 7 8 9 10; do "$@" && break; sleep 1; done 2>>~/.config/rex/state/rex-sidecar.log',
	"sh",
	rex_binary,
	"--autostart=false",
	"do",
	"--all",
	home .. "/.config/rex/extensions/rex-sidecar/watcher.lua",
}, { detach = true, stdout = false, stderr = false })

local base = home .. "/.config/rex/extensions/rex-sidecar/"
local settings = dofile(base .. "settings.lua")

-- tasks_list, tasks_add and tasks_report_done, for the Tasks tab's list.
assert(loadfile(base .. "task-actions.lua"))(base)

-- Floats opened here share the "View: " label, so each replaces the one before.
local agents = dofile(base .. "../agents/init.lua")
local terminal = "com.superlogical.terminal"
local view_prefix = "View: "

local function window_of(view, block_id)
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

local function session_view(ctx)
	local r, err = rex.session.view({ session_id = ctx.session_id })
	if not r then
		error("Rex View: " .. tostring(err), 0)
	end
	return r.view or r
end

--- The focused pane if it runs an agent, or else the first one in the tab that does.
local function tab_claude(ctx, window)
	local blocks = { ctx.block_id }
	for _, l in ipairs(window.layers or {}) do
		if l.kind == "tiled" then
			for _, b in ipairs(l.blocks or {}) do
				blocks[#blocks + 1] = b.block_id
			end
		end
	end
	for _, id in ipairs(blocks) do
		local process = id and rex.block.call(terminal, "process", { session_id = ctx.session_id, block_id = id })
		if agents.in_process(process) then
			return id
		end
	end
end

local function open_float(ctx, window, label, command)
	for _, l in ipairs(window.layers or {}) do
		if l.kind ~= "tiled" then
			for _, b in ipairs(l.blocks or {}) do
				if (b.label or ""):sub(1, #view_prefix) == view_prefix then
					rex.session.close_layer({ session_id = ctx.session_id, layer_id = l.layer_id })
					break
				end
			end
		end
	end
	local r, err = rex.session.new_layer({
		session_id = ctx.session_id,
		window_id = window.window_id,
		bounds = { 0.15, 0.1, 0.7, 0.7 },
		focus = true,
		layout = { block = { flavor = "com.superlogical.terminal.shell", label = view_prefix .. label, options = { command = command } } },
	})
	if not r then
		error("Rex View: " .. tostring(err), 0)
	end
end

--- The tab the action runs in: the focused pane's, or the active one.
local function current_window(ctx)
	local view = session_view(ctx)
	local window = ctx.block_id and window_of(view, ctx.block_id)
	if not window then
		for _, w in ipairs(view.windows or {}) do
			if w.window_id == view.active_window_id then
				window = w
			end
		end
	end
	if not window then
		error("Rex View: no tab to open in", 0)
	end
	return window
end

-- Sidecar panes: the watcher opens them beside new agents and takes on the
-- ones this action opens, so they still close with their agent.
local is_sidecar = settings.is_sidecar

local function close_block(ctx, block_id)
	local _, err = rex.call("block.close", { session_id = ctx.session_id, block_id = block_id })
	if err ~= nil then
		error("Sidecar: " .. tostring(err), 0)
	end
end

local function open_sidecar(ctx, agent)
	local process = rex.block.call(terminal, "process", { session_id = ctx.session_id, block_id = agent })
	local cwd = process and process.foreground and process.foreground.cwd or home
	local git = rex.exec({ "git", "-C", cwd, "rev-parse", "--show-toplevel" }, { timeout = 5 })
	local root = git and git.ok and (git.stdout:gsub("%s+$", "")) or cwd
	local r, err = rex.call("session.new_split", settings.split(ctx.session_id, agent, root, rex_binary, base .. "panel.lua", terminal))
	if not r then
		error("Sidecar: " .. tostring(err), 0)
	end
end

--- Hides the focused sidecar pane, or else shows or hides the sidecar pane of
--- the focused agent, or of the first agent in the tab.
rex.action({
	name = "rex_sidecar_toggle",
	title = "Toggle Sidecar Pane",
	category = "Claude Code",
	run = function(ctx)
		local window = current_window(ctx)
		local labels, tiled, layout, sidecars = {}, {}, nil, {}
		for _, l in ipairs(window.layers or {}) do
			for _, b in ipairs(l.blocks or {}) do
				labels[b.block_id] = b.label
				tiled[b.block_id] = l.kind == "tiled"
				if is_sidecar(b.label) then
					sidecars[#sidecars + 1] = b.block_id
				end
			end
			if l.kind == "tiled" then
				layout = l.layout
			end
		end
		if ctx.block_id and is_sidecar(labels[ctx.block_id]) then
			close_block(ctx, ctx.block_id)
			return "hidden"
		end
		-- Agents in floats are Hub runs, which share their parent's sidecar.
		local focused = tiled[ctx.block_id] and ctx.block_id or nil
		local agent = tab_claude({ session_id = ctx.session_id, block_id = focused }, window)
		if not agent then
			error("Sidecar: no coding agent in this tab", 0)
		end
		local function process(id)
			return rex.block.call(terminal, "process", { session_id = ctx.session_id, block_id = id })
		end
		local shown = settings.sidecar_for(layout, agent, sidecars, function(id)
			local p = process(id)
			return settings.owner(agents.util.args(p and p.foreground and p.foreground.pid))
		end, function(id)
			return id == agent or agents.in_process(process(id)) ~= nil
		end)
		if shown then
			close_block(ctx, shown)
			return "hidden"
		end
		open_sidecar(ctx, agent)
		return "shown"
	end,
})

--- Prompts only show for a person: from a key or the palette.
local function can_prompt(ctx)
	return ctx.origin == "key" or ctx.origin == "palette"
end

rex.action({
	name = "rex_sidecar_auto_show",
	title = "Sidecar Pane Auto-Show",
	description = "Turns on or off opening a sidecar pane beside every new coding agent.",
	category = "Claude Code",
	args = { on = "boolean?" },
	run = function(ctx, args)
		local on = args and args.on
		if on == nil then
			if not can_prompt(ctx) then
				error("Sidecar Pane Auto-Show: pass on=true or on=false", 0)
			end
			local current = settings.auto_show(base) and "on" or "off"
			local answer, reason = rex.ui.pick({
				title = "Sidecar Pane Auto-Show",
				items = {
					{ id = "on", title = "On", subtitle = "Open a sidecar pane beside every new coding agent", detail = current == "on" and "current" or nil },
					{ id = "off", title = "Off", subtitle = "Open one only with Toggle Sidecar Pane", detail = current == "off" and "current" or nil },
				},
			})
			if not answer then
				return reason
			end
			on = answer == "on"
		end
		settings.set_auto_show(base, on)
		return { auto_show = on }
	end,
})

-- The Agent Dashboard: the sidecar's Dashboard tab alone, in a large float.
-- The action opens it, or closes it when this tab already shows it.
local dashboard_label = "Agent Dashboard"

rex.action({
	name = "rex_sidecar_dashboard",
	title = "Agent Dashboard",
	description = "Shows every coding agent in Rex, the ones that need you first, and goes to the one you pick.",
	category = "Claude Code",
	keywords = "agents dashboard status overview working waiting blocked",
	run = function(ctx)
		local window = current_window(ctx)
		for _, l in ipairs(window.layers or {}) do
			for _, b in ipairs(l.kind ~= "tiled" and l.blocks or {}) do
				if b.label == dashboard_label then
					rex.session.close_layer({ session_id = ctx.session_id, layer_id = l.layer_id })
					return "closed"
				end
			end
		end
		local r, err = rex.session.new_layer({
			session_id = ctx.session_id,
			window_id = window.window_id,
			bounds = { 0.05, 0.06, 0.9, 0.86 },
			focus = true,
			layout = { block = { flavor = "com.superlogical.terminal.shell", label = dashboard_label, options = {
				command = { rex_binary, "--autostart=false", "do", base .. "panel.lua", "only=Dashboard" },
			} } },
		})
		if not r then
			error("Agent Dashboard: " .. tostring(err), 0)
		end
		return "opened"
	end,
})

-- The sidecar runs this with `rex do` when it opens a diff or file and leaf
-- is missing, passing its pane, as palette prompts only work in an action.
local leaf = dofile(base .. "leaf.lua")

rex.action({
	name = "rex_sidecar_leaf_install",
	title = "Rex View: Install leaf",
	description = "Installs leaf with Homebrew, to show the sidecar's diffs and Rex View's Markdown, pictures and documents.",
	category = "Claude Code",
	args = { session_id = "string?", block_id = "string?" },
	run = function(ctx, args)
		args = args or {}
		if leaf.path(home) then
			return "leaf is installed"
		end
		local answer, reason = rex.ui.pick({
			title = "Install leaf to show diffs, Markdown and pictures?",
			items = {
				{ id = "install", title = "Install with Homebrew", subtitle = leaf.brew_install },
				{ id = "later", title = "Not now" },
				{ id = "never", title = "Don't ask again", subtitle = "You can still run Rex View: Install leaf from the palette" },
			},
		})
		if answer == "never" then
			settings.set_leaf_ask(base, false)
		elseif answer == "install" then
			settings.set_leaf_ask(base, true)
			local here = { session_id = args.session_id or ctx.session_id, block_id = args.block_id or ctx.block_id }
			open_float(here, current_window(here), "Install leaf", {
				"/bin/bash",
				"-c",
				'export PATH="$PATH:/opt/homebrew/bin:/usr/local/bin"\n'
					.. 'if command -v brew >/dev/null; then ' .. leaf.brew_install .. ' && printf "\\nleaf is installed. Diffs, Markdown and pictures open in it from now on.\\n"\n'
					.. 'else printf "Homebrew is not installed. Install leaf with:\\n  curl -fsSL https://leaf.dipxsy.app | sh\\n"; fi\n'
					.. 'printf "\\nPress any key to close"; read -rsn1',
			})
		end
		return answer or reason
	end,
})

rex.bind("cmd+ctrl+alt+shift+d", "rex_sidecar_dashboard")
