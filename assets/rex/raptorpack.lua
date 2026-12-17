-- Installed by `raptorpack setup`, and loaded by the marked block in init.lua.
local M = {}

-- Into raptorpack's own log, since rex.log does nothing while a config loads.
local function log_error(message, err)
	local state = (os.getenv("HOME") or "") .. "/.local/state/raptorpack"
	local own = os.getenv("RAPTORPACK_HOME")
	if own and own ~= "" then
		state = own .. "/state"
	end
	local file = io.open(state .. "/raptorpack.log", "a")
	if file then
		local detail = tostring(err):gsub("%s+", " ")
		file:write(string.format("%s level=ERROR msg=%q err=%q\n", os.date("!time=%Y-%m-%dT%H:%M:%SZ"), message, detail))
		file:close()
	end
end

--- The tab the action runs in: the focused pane's, or the active one.
local function current_tab(ctx)
	local answer, err = rex.session.view({ session_id = ctx.session_id })
	if not answer then
		error("raptorpack: " .. tostring(err), 0)
	end
	local view = answer.view or answer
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

local function define_doctor(bin)
	rex.action({
		name = "raptorpack_doctor",
		title = "raptorpack: Doctor",
		description = "Checks raptorpack's installation and says how to fix it.",
		category = "raptorpack",
		run = function(ctx)
			local opened, err = rex.session.new_layer({
				session_id = ctx.session_id,
				window_id = current_tab(ctx),
				bounds = { 0.15, 0.1, 0.7, 0.7 },
				focus = true,
				layout = {
					block = {
						flavor = "com.superlogical.terminal.shell",
						label = "raptorpack: Doctor",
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

--- Runs the binary and returns the line it prints. Its time limit is below the
--- 30 seconds that Rex gives an action.
local function run(argv)
	local ran, result, err = pcall(rex.exec, argv, { timeout = 25 })
	if not ran then
		error("raptorpack: " .. tostring(result), 0)
	end
	if not result then
		error("raptorpack: " .. tostring(err), 0)
	end
	if not result.ok then
		error((result.stderr or ""):match("[^\n]+") or "raptorpack: no answer", 0)
	end
	return (result.stdout or ""):match("[^\n]*")
end

--- Runs a command about the tab that `from` names by its session and pane.
local function run_in_tab(argv, from)
	for flag, id in pairs({ ["--session"] = from.session_id, ["--block"] = from.block_id }) do
		argv[#argv + 1] = flag
		argv[#argv + 1] = id
	end
	return run(argv)
end

local function define_sidecar(bin, v1_actions)
	local function toggle(ctx)
		return run_in_tab({ bin, "sidecar", "toggle" }, ctx)
	end

	local function auto_show(ctx, args)
		local on = args and args.on
		if on == nil then
			if ctx.origin ~= "key" and ctx.origin ~= "palette" then
				error("Sidecar Auto-Show: pass on=true or on=false", 0)
			end
			local current = run({ bin, "sidecar", "auto-show" })
			local answer, reason = rex.ui.pick({
				title = "Sidecar Auto-Show",
				items = {
					{ id = "on", title = "On", subtitle = "Open a sidecar in every tab with a coding agent", detail = current == "on" and "current" or nil },
					{ id = "off", title = "Off", subtitle = "Open one only with Toggle Sidecar", detail = current == "off" and "current" or nil },
				},
			})
			if not answer then
				return reason
			end
			on = answer == "on"
		end
		return { auto_show = run({ bin, "sidecar", "auto-show", on and "on" or "off" }) == "on" }
	end

	local about = "Turns on or off opening a sidecar in every tab with a coding agent."
	rex.action({
		name = "raptorpack_sidecar_toggle",
		title = "raptorpack: Toggle Sidecar",
		description = "Opens or closes the tab's sidecar.",
		category = "raptorpack",
		run = toggle,
	})
	rex.action({
		name = "raptorpack_sidecar_auto_show",
		title = "raptorpack: Sidecar Auto-Show",
		description = about,
		category = "raptorpack",
		args = { on = "boolean?" },
		run = auto_show,
	})
	if v1_actions then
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
end

--- The daemon opens these floats.
local function define_floats(bin, v1_actions)
	rex.action({
		name = "raptorpack_settings",
		title = "raptorpack: Settings",
		description = "Opens the settings: when sidecars open, their width and their plugins.",
		category = "raptorpack",
		run = function(ctx)
			run_in_tab({ bin, "settings" }, ctx)
		end,
	})
	local about = "Installs leaf with Homebrew, which shows diffs, Markdown, pictures and documents better."
	local function install_leaf(ctx, args)
		-- Not mixed, since the pane of ctx would win over the session of args.
		local named = args and (args.session_id or args.block_id)
		run_in_tab({ bin, "install-leaf" }, named and args or ctx)
	end
	rex.action({
		name = "raptorpack_install_leaf",
		title = "raptorpack: Install leaf",
		description = about,
		category = "raptorpack",
		run = install_leaf,
	})
	if v1_actions then
		rex.action({
			name = "rex_sidecar_leaf_install",
			title = "Rex View: Install leaf",
			description = about,
			category = "Claude Code",
			args = { session_id = "string?", block_id = "string?" },
			run = install_leaf,
		})
	end
end

--- Starts the daemon and defines the actions. When a daemon already runs, the
--- new one exits by itself.
function M.setup(options)
	local started, err = rex.exec.start({ options.bin, "daemon" }, { cwd = "/", detach = true, stdout = false, stderr = false })
	if not started then
		log_error("the daemon can't be started", err)
	end
	define_doctor(options.bin)
	define_sidecar(options.bin, options.v1_actions)
	define_floats(options.bin, options.v1_actions)
end

return M
