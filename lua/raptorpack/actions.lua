-- The palette actions and keys, defined when config.lua loads this file. The
-- names under "Claude Code" are those of 1.x.
local cli = require("extensions.raptorpack.cli")
local snap = require("extensions.raptorpack.snap")

--- The action's session as Rex has it now.
local function session_view(ctx)
	local answer, err = rex.session.view({ session_id = ctx.session_id })
	if not answer then
		error("raptorpack: " .. tostring(err), 0)
	end
	return answer.view or answer
end

--- The tab the action runs in: the focused pane's, or the active one.
local function current_tab(ctx)
	local view = session_view(ctx)
	local active
	for _, window in ipairs(view.windows or {}) do
		for _, layer in ipairs(window.layers or {}) do
			for _, block in ipairs(layer.blocks or {}) do
				if ctx.block_id and block.block_id == ctx.block_id then
					return window.window_id
				end
			end
		end
		if window.window_id == view.active_window_id then
			active = window.window_id
		end
	end
	return active or error("raptorpack: no tab to open in", 0)
end

--- Runs the binary and returns the line it prints.
local function run(argv)
	local line, err = cli.line(argv, { timeout = cli.ACTION_TIMEOUT })
	if not line then
		error(err:match("[^\n]+"), 0)
	end
	return line
end

--- Runs a command about the tab that `from` names by its session and pane.
local function run_in_tab(argv, from)
	for _, option in ipairs({ { "--session", from.session_id }, { "--block", from.block_id } }) do
		if option[2] then
			argv[#argv + 1] = option[1]
			argv[#argv + 1] = option[2]
		end
	end
	return run(argv)
end

local function can_ask(ctx)
	return ctx.origin == "key" or ctx.origin == "palette"
end

local function define_doctor()
	rex.action({
		name = "raptorpack_doctor",
		title = "RaptorPack: Doctor",
		description = "Checks RaptorPack's installation and says how to fix it.",
		category = "RaptorPack",
		run = function(ctx)
			local bin = cli.bin(os.getenv, snap.dir(os.getenv))
			local opened, err = rex.session.new_layer({
				session_id = ctx.session_id,
				window_id = current_tab(ctx),
				bounds = { 0.15, 0.1, 0.7, 0.7 },
				focus = true,
				layout = {
					block = {
						flavor = "com.superlogical.terminal.shell",
						label = "RaptorPack: Doctor",
						options = { command = { bin, "doctor", "--wait" } },
					},
				},
			})
			if not opened then
				error("raptorpack: " .. tostring(err), 0)
			end
		end,
	})
end

local function define_sidecar()
	local function toggle(ctx)
		return run_in_tab({ "sidecar", "toggle" }, ctx)
	end

	--- Without `on` it asks, when someone is there to answer.
	local function auto_show(ctx, args)
		local title = "Sidecar Auto-Show"
		local on = args and args.on
		if on == nil then
			if not can_ask(ctx) then
				error(title .. ": pass on=true or on=false", 0)
			end
			local current = run({ "sidecar", "auto-show" })
			local answer, reason = rex.ui.pick({
				title = title,
				items = {
					{
						id = "on",
						title = "On",
						subtitle = "Open a sidecar in every tab with a coding agent",
						detail = current == "on" and "current" or nil,
					},
					{
						id = "off",
						title = "Off",
						subtitle = "Open one only with Toggle Sidecar",
						detail = current == "off" and "current" or nil,
					},
				},
			})
			if not answer then
				return reason
			end
			on = answer == "on"
		end
		return { auto_show = run({ "sidecar", "auto-show", on and "on" or "off" }) == "on" }
	end

	local about = "Turns on or off opening a sidecar in every tab with a coding agent."
	rex.action({
		name = "raptorpack_sidecar_toggle",
		title = "RaptorPack: Toggle Sidecar",
		description = "Opens or closes the tab's sidecar.",
		category = "RaptorPack",
		run = toggle,
	})
	rex.action({
		name = "raptorpack_sidecar_auto_show",
		title = "RaptorPack: Sidecar Auto-Show",
		description = about,
		category = "RaptorPack",
		args = { on = "boolean?" },
		run = auto_show,
	})
	rex.action({ name = "rex_sidecar_toggle", title = "Toggle Sidecar Pane", category = "Claude Code", run = toggle })
	rex.action({
		name = "rex_sidecar_auto_show",
		title = "Sidecar Pane Auto-Show",
		description = about,
		category = "Claude Code",
		args = { on = "boolean?" },
		run = auto_show,
	})
end

local function define_pond()
	rex.action({
		name = "raptorpack_pond_toggle",
		title = "RaptorPack: Toggle Pond",
		description = "Opens or closes the tab's crab pond.",
		category = "RaptorPack",
		run = function(ctx)
			return run_in_tab({ "pond", "toggle" }, ctx)
		end,
	})
end

--- The action's pane, else a pane of tab `tab` or of the active tab. A tiled one,
--- so that it's never the Dashboard's own float.
local function pane_in_tab(ctx, tab)
	if not tab and ctx.block_id then
		return ctx.block_id
	end
	local view = session_view(ctx)
	tab = tab or view.active_window_id
	for _, window in ipairs(view.windows or {}) do
		for _, layer in ipairs(window.window_id == tab and window.layers or {}) do
			local first = (layer.blocks or {})[1]
			if first and layer.kind == "tiled" then
				return first.block_id
			end
		end
	end
	error("raptorpack: no tab " .. (tab and tab .. " " or "") .. "to open in", 0)
end

--- The daemon opens the Dashboard by a pane, on that pane's tab.
local function define_dashboard()
	local about = "Shows every coding agent in Rex, the ones that need you first, and goes to the one you pick."
	local function open(ctx, place, tab)
		local argv = { "dashboard" }
		if place then
			argv[#argv + 1] = place
		end
		argv[#argv + 1] = "--for"
		argv[#argv + 1] = pane_in_tab(ctx, tab)
		run(argv)
	end
	rex.action({
		name = "raptorpack_dashboard",
		title = "RaptorPack: Agent Dashboard",
		description = about,
		category = "RaptorPack",
		run = function(ctx)
			open(ctx)
		end,
	})
	rex.action({
		name = "raptorpack_dashboard_tab",
		title = "RaptorPack: Agent Dashboard in a Tab",
		description = about,
		category = "RaptorPack",
		run = function(ctx)
			open(ctx, "--tab")
		end,
	})
	rex.action({
		name = "rex_sidecar_dashboard",
		title = "Agent Dashboard",
		description = about,
		category = "Claude Code",
		args = { workspace = "string?" },
		run = function(ctx, args)
			open(ctx, nil, args and args.workspace)
		end,
	})
	rex.bind("cmd+ctrl+alt+shift+d", "rex_sidecar_dashboard")
end

define_doctor()
define_sidecar()
define_pond()
define_dashboard()
require("extensions.raptorpack.hub_actions")
require("extensions.raptorpack.routine_actions")
