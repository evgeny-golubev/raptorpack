-- rex-crab-pond moved to raptorpack's pond plugin. 1.x checkouts track main, so
-- after a `git pull` this stub is what their Rex config loads. rex.log shows
-- nothing while a config loads, so it also defines the palette action that
-- rex-sidecar, rex-flow and rex-hub define, which says how to install
-- raptorpack. Everything is in pcall, so the rest of the config still loads.
local stop = [=[pkill -f '/rex --autostart=false do --all .*/\.config/rex/extensions/rex-crab-pond/watcher\.lua$']=]

local message = "rex-crab-pond moved to raptorpack (github.com/evgeny-golubev/raptorpack) as its pond plugin and does nothing any more. "
	.. "Install it with `brew install evgeny-golubev/tap/raptorpack`, then run `raptorpack setup` and choose \"Pond plugin\". "
	.. "Tag v1.10.0 and branch v1 keep the old rex-crab-pond. "
	.. "The 1.x crab watcher runs until Rex Server restarts; to stop it now, run `"
	.. stop
	.. "`."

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
		description = "rex-crab-pond moved to raptorpack's pond plugin. Shows how to install it, how to stay on 1.x and how to stop the 1.x crab watcher.",
		category = "Claude Code",
		run = function()
			local items = {
				{ id = "install", title = "Install: brew install evgeny-golubev/tap/raptorpack", subtitle = "Then run raptorpack setup and choose \"Pond plugin\". github.com/evgeny-golubev/raptorpack" },
				{ id = "v1", title = "Stay on 1.x: tag v1.10.0 and branch v1 keep the old extensions", subtitle = "git -C ~/.config/rex/extensions checkout v1" },
				{ id = "stop", title = "Stop the 1.x crab watcher, which runs until Rex Server restarts", subtitle = stop },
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
