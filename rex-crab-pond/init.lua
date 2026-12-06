-- Starts watcher.lua, which opens a crab pane along the bottom of each tab
-- with Claude Code, on every config load. The server runs this file at start
-- and only accepts connections once it is done, so the retries cover a server
-- that isn't listening yet.
local home = os.getenv("HOME")
local rex_binary = home
	.. "/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex"

rex.exec.start({
	"/bin/sh",
	"-c",
	'mkdir -p ~/.config/rex/state; for i in 1 2 3 4 5 6 7 8 9 10; do "$@" && break; sleep 1; done 2>>~/.config/rex/state/rex-crab-pond.log',
	"sh",
	rex_binary,
	"--autostart=false",
	"do",
	"--all",
	home .. "/.config/rex/extensions/rex-crab-pond/watcher.lua",
}, { detach = true, stdout = false, stderr = false })

local dir = REX_CRAB_POND_TEST_DIR or (home .. "/.config/rex/extensions/rex-crab-pond/")
--- Where settings.json lives; the tests point it elsewhere.
local base = REX_CRAB_POND_TEST_BASE or dir
local settings = dofile(dir .. "settings.lua")
--- Delegated Hub agents run in minimized floats and get no crabs pane.
local hub_label_prefix = "Hub: "

local function check(value, err)
	if err ~= nil then
		error(err, 0)
	end
	return value
end

-- The watcher adopts the panes this opens, so they still close with the
-- tab's last agent.
rex.action({
	name = "rex_crab_pond_toggle",
	title = "Toggle Crabs Pane",
	category = "Claude Code",
	run = function(ctx)
		if not ctx.session_id or not ctx.block_id then
			error("no focused pane to toggle the crabs pane for", 0)
		end
		local blocks = check(rex.call("session.list_blocks", { session_id = ctx.session_id })).blocks
		local window_id
		for _, b in ipairs(blocks) do
			if b.block_id == ctx.block_id then
				if b.label and b.label:sub(1, #hub_label_prefix) == hub_label_prefix then
					return { shown = false }
				end
				window_id = b.window_id
			end
		end
		if not window_id then
			error("the focused pane isn't in a tab", 0)
		end
		for _, b in ipairs(blocks) do
			if b.window_id == window_id and b.label == settings.label then
				check(rex.call("block.close", { session_id = ctx.session_id, block_id = b.block_id }))
				return { shown = false }
			end
		end
		local view = check(rex.call("session.view", { session_id = ctx.session_id }))
		local anchor = settings.tab_root(view, window_id)
		if not anchor then
			error("the focused tab has no tiled layout", 0)
		end
		check(rex.call("session.new_split", settings.split(ctx.session_id, anchor, rex_binary, dir)))
		return { shown = true }
	end,
})

rex.action({
	name = "rex_crab_pond_auto_show",
	title = "Crabs Pane Auto-Show",
	category = "Claude Code",
	args = { on = "boolean?" },
	run = function(ctx, args)
		local on = args and args.on
		if on == nil and (ctx.origin == "key" or ctx.origin == "palette") then
			local current = settings.auto_show(base)
			local on_detail = current and "current" or nil
			local off_detail = (not current) and "current" or nil
			local choice = rex.ui.pick({
				title = "Crabs Pane Auto-Show",
				items = {
					{ id = "on", title = "On", subtitle = "Open the crabs pane in every tab with an agent", detail = on_detail },
					{ id = "off", title = "Off", subtitle = "Open it only with Toggle Crabs Pane", detail = off_detail },
				},
			})
			if choice == nil then
				return { auto_show = current }
			end
			on = choice == "on"
		end
		if on ~= nil then
			settings.set_auto_show(base, on)
		end
		return { auto_show = settings.auto_show(base) }
	end,
})
