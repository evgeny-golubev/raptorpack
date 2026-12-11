-- The rex-flow watcher. init.lua starts this file with every config load
-- (`rex do --all watcher.lua`). Chat posts wake it with
-- `client.perform { action = "chat.nudge" }` on the client labelled rex-flow,
-- and it writes a heartbeat to <state>/watcher.json every 5 s, so the UIs can
-- show when delivery is paused.

local home = os.getenv("HOME") or ""
local state_dir = REX_FLOW_STATE_DIR or os.getenv("REX_FLOW_STATE_DIR") or (home .. "/.config/rex/state/rex-flow")
local heartbeat_path = state_dir .. "/watcher.json"
local heartbeat_every = 5

--- Marks this script's server connection: chat posts find the watcher by it,
--- and a second copy started by `rex config reload` sees the first one and quits.
local client_label = "rex-flow"

local function check(value, err)
	if err ~= nil then
		error(err, 0)
	end
	return value
end

--- Runs on every chat change. Later tasks hook delivery in here.
local function wake(args)
	rex.log("debug", "rex-flow: wake " .. rex.json.encode(args or {}))
end

for _, c in ipairs(check(rex.call("client.list")).clients) do
	if c.info and c.info.label == client_label then
		rex.stop(0)
	end
end
check(rex.call("client.set_label", { label = client_label }))

-- The shell's parent is this `rex do` process.
local pid = tonumber((rex.exec({ "/bin/sh", "-c", "echo $PPID" }).stdout or ""):match("%d+"))
local instance_id = check(rex.call("server.status", {})).instance_id
rex.exec({ "/bin/mkdir", "-p", state_dir }, { timeout = 5 })

local function write_heartbeat()
	local tmp = heartbeat_path .. ".tmp." .. tostring(pid)
	local f, err = io.open(tmp, "w")
	if not f then
		rex.log("warn", "rex-flow: writing the heartbeat: " .. tostring(err))
		return
	end
	f:write(rex.json.encode({ pid = pid, at = os.time(), instance_id = instance_id }))
	f:close()
	os.rename(tmp, heartbeat_path)
end

local function heartbeat()
	rex.after(heartbeat_every, heartbeat)
	write_heartbeat()
end
heartbeat()

-- Requests to this client wait in line, so every one gets a reply.
rex.on("client_perform_requested", function(_, ev)
	if ev.action ~= "chat.nudge" then
		rex.call("client.reply", {
			call_id = ev.call_id,
			error = { code = "not_supported", message = "rex-flow offers only chat.nudge" },
		})
		return
	end
	local ok, err = pcall(wake, ev.args)
	if not ok then
		rex.log("warn", "rex-flow: wake: " .. tostring(err))
	end
	rex.call("client.reply", { call_id = ev.call_id, result = { ok = ok } })
end)
