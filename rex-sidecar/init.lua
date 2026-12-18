-- rex-sidecar moved to raptorpack. 1.x checkouts track main, so after a `git pull`
-- this stub is what their Rex config loads. rex.log shows nothing while a
-- config loads, so it also defines one palette action that says how to
-- install raptorpack; rex-sidecar, rex-flow and rex-hub all define it.
-- Everything is in pcall, so the rest of the config still loads.
local message = [=[rex-sidecar moved to raptorpack (github.com/evgeny-golubev/raptorpack) and does nothing any more. Install it with `brew install evgeny-golubev/tap/raptorpack`, then run `raptorpack setup`. Tag v1.10.0 and branch v1 keep the old rex-sidecar. The 1.x sidecar and rex-flow watchers run until Rex Server restarts; to stop them now, run `pkill -f '/rex --autostart=false do --all .*/\.config/rex/extensions/rex-(sidecar|flow)/watcher\.lua$'`.]=]
local stop = [=[pkill -f '/rex --autostart=false do --all .*/\.config/rex/extensions/rex-(sidecar|flow)/watcher\.lua$']=]

pcall(function()
	rex.log("warn", message)
end)

-- How Rex treats a second action of the same name isn't known for every
-- version, so the first stub that defines it marks it in package.loaded.
pcall(function()
	local loaded = package and package.loaded or {}
	if loaded.rex_extensions_moved then
		return
	end
	rex.action({
		name = "rex_extensions_moved",
		title = "rex-extensions moved to raptorpack: how to install",
		description = "rex-sidecar, rex-flow and rex-hub moved to raptorpack. Shows how to install it, how to stay on 1.x and how to stop the 1.x watchers.",
		category = "Claude Code",
		run = function()
			local items = {
				{ id = "install", title = "Install: brew install evgeny-golubev/tap/raptorpack", subtitle = "Then run raptorpack setup. github.com/evgeny-golubev/raptorpack" },
				{ id = "v1", title = "Stay on 1.x: tag v1.10.0 and branch v1 keep the old extensions", subtitle = "git -C ~/.config/rex/extensions checkout v1" },
				{ id = "stop", title = "Stop the 1.x sidecar and rex-flow watchers, which run until Rex Server restarts", subtitle = stop },
			}
			pcall(function()
				rex.ui.pick({ title = "rex-extensions moved to raptorpack", items = items })
			end)
			local text = {}
			for _, item in ipairs(items) do
				text[#text + 1] = item.title .. ": " .. item.subtitle
			end
			return table.concat(text, "\n")
		end,
	})
	loaded.rex_extensions_moved = true
end)
