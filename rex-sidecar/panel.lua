-- rex-sidecar moved to raptorpack. A 1.x sidecar watcher that still runs after
-- a `git pull` opens this file in a pane for each new tab with an agent, so
-- it says where the sidecar went and how to stop that watcher. It waits for
-- Enter, or the pane would close before anyone reads it.
local stop = [=[pkill -f '/rex --autostart=false do --all .*/\.config/rex/extensions/rex-(sidecar|flow)/watcher\.lua$']=]

local line = "rex-sidecar moved to raptorpack (github.com/evgeny-golubev/raptorpack) and does nothing any more. "
	.. "Install it with `brew install evgeny-golubev/tap/raptorpack`, then run `raptorpack setup`. "
	.. "Tag v1.10.0 and branch v1 keep the old rex-sidecar. "
	.. "The 1.x sidecar and rex-flow watchers run until Rex Server restarts; to stop them now, run `"
	.. stop
	.. "`."

local notice = table.concat({
	"",
	"  rex-sidecar moved to raptorpack (github.com/evgeny-golubev/raptorpack).",
	"",
	"  Install it with:",
	"    brew install evgeny-golubev/tap/raptorpack",
	"    raptorpack setup",
	"",
	"  Tag v1.10.0 and branch v1 keep the old rex-sidecar.",
	"",
	"  The 1.x watcher that opened this pane runs until Rex Server restarts.",
	"  To stop it and the rex-flow one now, run:",
	"    " .. stop,
	"",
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
