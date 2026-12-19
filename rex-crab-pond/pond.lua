-- rex-crab-pond moved to raptorpack's pond plugin. A 1.x crab watcher that
-- still runs after a `git pull` opens this file in the strip at the bottom of
-- each new tab with an agent, so it says where the pond went and how to stop
-- that watcher. The strip is a few rows high, so the notice is short and ends
-- with the command. It waits for Enter, or the pane would close before anyone
-- reads it.
local stop = [=[pkill -f '/rex --autostart=false do --all .*/\.config/rex/extensions/rex-crab-pond/watcher\.lua$']=]

local line = "rex-crab-pond moved to raptorpack (github.com/evgeny-golubev/raptorpack) as its pond plugin and does nothing any more. "
	.. "Install it with `brew install evgeny-golubev/tap/raptorpack`, then run `raptorpack setup` and choose \"Pond plugin\". "
	.. "Tag v1.10.0 and branch v1 keep the old rex-crab-pond. "
	.. "The 1.x crab watcher runs until Rex Server restarts; to stop it now, run `"
	.. stop
	.. "`."

local notice = table.concat({
	"  rex-crab-pond moved to raptorpack (github.com/evgeny-golubev/raptorpack). Tag v1.10.0 and branch v1 keep the old rex-crab-pond.",
	"  Install it with brew install evgeny-golubev/tap/raptorpack, then run raptorpack setup and choose \"Pond plugin\".",
	"  The 1.x watcher that opened this pane runs until Rex Server restarts. To stop it now, run:",
	"    " .. stop,
	"  Press Enter to close this pane.",
	"",
}, "\n")

pcall(function()
	rex.log("warn", line)
end)
pcall(function()
	io.write(notice)
	io.read()
end)
