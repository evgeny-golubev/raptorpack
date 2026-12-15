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

--- Starts the daemon and defines the actions. When a daemon already runs, the
--- new one exits by itself.
function M.setup(options)
	local started, err = rex.exec.start({ options.bin, "daemon" }, { cwd = "/", detach = true, stdout = false, stderr = false })
	if not started then
		log_error("the daemon can't be started", err)
	end
	define_doctor(options.bin)
end

return M
