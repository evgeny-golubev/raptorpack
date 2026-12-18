-- Run: make check-lua
-- Loads the stubs that replace the 1.x extensions with a fake rex, io, os and
-- package, so nothing reaches the real Rex, a program or a file.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)") or "./"
local root = dir .. "../"

-- stopV1Watchers in internal/setup/switch.go.
local stop = [=[pkill -f '/rex --autostart=false do --all .*/\.config/rex/extensions/rex-(sidecar|flow)/watcher\.lua$']=]

local real_rex, real_io, real_os, real_package = rex, io, os, package
local real_require, real_dofile, real_loadfile = require, dofile, loadfile

local function restore()
	rex, io, os, package = real_rex, real_io, real_os, real_package
	require, dofile, loadfile = real_require, real_dofile, real_loadfile
end

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local function has(text, part, what)
	if not text:find(part, 1, true) then
		error(what .. ": no " .. part .. " in " .. text, 2)
	end
end

local function pack(...)
	return { n = select("#", ...), ... }
end

--- fields, where any other field is noted in used and is an error.
local function strict(name, fields, used)
	return setmetatable(fields, {
		__index = function(_, key)
			used[#used + 1] = name .. "." .. tostring(key)
			error(name .. "." .. tostring(key) .. " was used", 2)
		end,
	})
end

local function new_did()
	return { logs = {}, actions = {}, loaded = {}, used = {}, writes = {}, reads = 0 }
end

--- Runs a stub with rex = fake_rex(did) and returns what it did. Stubs that
--- share a did share package.loaded, as in one config.
local function run(file, fake_rex, did)
	local chunk = assert(real_loadfile(root .. file))
	did = did or new_did()
	local function forbidden(name)
		return function()
			did.used[#did.used + 1] = name
			error(name .. " was called", 2)
		end
	end
	local fake_io = strict("io", {
		write = function(...)
			for _, s in ipairs({ ... }) do
				did.writes[#did.writes + 1] = s
			end
		end,
		read = function()
			did.reads = did.reads + 1
		end,
	}, did.used)

	rex, io, os = fake_rex(did), fake_io, strict("os", {}, did.used)
	package = strict("package", { loaded = did.loaded }, did.used)
	require, dofile, loadfile = forbidden("require"), forbidden("dofile"), forbidden("loadfile")
	local before = {}
	for key in pairs(_G) do
		before[key] = true
	end
	local result = pack(pcall(chunk))
	local globals = {}
	for key in pairs(_G) do
		if not before[key] then
			globals[#globals + 1] = tostring(key)
		end
		before[key] = nil
	end
	for key in pairs(before) do
		globals[#globals + 1] = tostring(key)
	end
	restore()

	equal(result[1], true, file .. " loads (" .. tostring(result[2]) .. ")")
	equal(result.n, 1, file .. " returns nothing")
	equal(table.concat(globals, " "), "", file .. " changes no global")
	equal(table.concat(did.used, " "), "", file .. " uses nothing else")
	return did
end

local function logger(did)
	return function(level, text)
		did.logs[#did.logs + 1] = { level = level, text = text }
	end
end

local function definer(did)
	return function(action)
		did.actions[#did.actions + 1] = action
	end
end

local function logging(did)
	return strict("rex", { log = logger(did), action = definer(did) }, did.used)
end

local function no_action(did)
	return { log = logger(did) }
end

local function action_fails(did)
	return strict("rex", {
		log = logger(did),
		action = function()
			error("no action")
		end,
	}, did.used)
end

local function silent()
	return nil
end

local function empty()
	return {}
end

local function failing(did)
	return strict("rex", {
		log = function()
			error("no log")
		end,
		action = definer(did),
	}, did.used)
end

--- Checks the one line a stub logs for what every stub must say.
local function check_line(file, name, did)
	equal(#did.logs, 1, file .. " logs one line")
	equal(did.logs[1].level, "warn", file .. " logs a warning")
	local line = did.logs[1].text
	equal(line:find("\n", 1, true), nil, file .. " logs a single line")
	has(line, name .. " moved to raptorpack", file)
	has(line, "github.com/evgeny-golubev/raptorpack", file)
	has(line, "brew install evgeny-golubev/tap/raptorpack", file)
	has(line, "raptorpack setup", file)
	has(line, "Tag v1.10.0 and branch v1", file)
	has(line, stop, file .. " logs how to stop the watchers")
end

--- Checks a text for what the action must show.
local function check_text(text, what)
	has(text, "raptorpack", what)
	has(text, "github.com/evgeny-golubev/raptorpack", what)
	has(text, "brew install evgeny-golubev/tap/raptorpack", what)
	has(text, "raptorpack setup", what)
	has(text, "tag v1.10.0 and branch v1", what)
	has(text, stop, what)
end

--- Checks the one action the stubs define, and returns it.
local function check_action(file, did)
	equal(#did.actions, 1, file .. " defines one action")
	local action = did.actions[1]
	equal(action.name, "rex_extensions_moved", file .. " action name")
	has(action.title, "moved to raptorpack", file .. " action title")
	equal(type(action.description), "string", file .. " action description")
	equal(action.category, "Claude Code", file .. " action category")
	equal(type(action.run), "function", file .. " action run")
	equal(did.loaded.rex_extensions_moved, true, file .. " marks the action as defined")
	return action
end

--- Runs the action with rex = fake and returns its result.
local function perform(action, fake)
	rex = fake
	local result = pack(pcall(action.run, { origin = "palette" }))
	restore()
	equal(result[1], true, "the action runs (" .. tostring(result[2]) .. ")")
	equal(type(result[2]), "string", "the action returns its text")
	return result[2]
end

local ok, err = pcall(function()
	local action
	for _, name in ipairs({ "rex-sidecar", "rex-flow", "rex-hub" }) do
		local file = name .. "/init.lua"
		local did = run(file, logging)
		check_line(file, name, did)
		action = check_action(file, did)
		equal(#did.writes + did.reads, 0, file .. " uses no terminal")

		run(file, silent)
		run(file, empty)
		did = run(file, failing)
		check_action(file, did)
		did = run(file, no_action)
		equal(#did.logs, 1, file .. " logs without rex.action")
		equal(did.loaded.rex_extensions_moved, nil, file .. " marks no action without rex.action")
		did = run(file, action_fails)
		equal(#did.logs, 1, file .. " logs when rex.action fails")
		equal(did.loaded.rex_extensions_moved, nil, file .. " marks no action when rex.action fails")
	end

	local did = new_did()
	for _, name in ipairs({ "rex-sidecar", "rex-flow", "rex-hub" }) do
		run(name .. "/init.lua", logging, did)
	end
	equal(#did.logs, 3, "each stub logs its line")
	equal(#did.actions, 1, "the three stubs define one action")

	local picks, used = {}, {}
	local text = perform(action, strict("rex", {
		ui = strict("rex.ui", {
			pick = function(options)
				picks[#picks + 1] = options
			end,
		}, used),
	}, used))
	equal(table.concat(used, " "), "", "the action uses only rex.ui.pick")
	equal(#picks, 1, "the action shows one pick")
	local shown = { picks[1].title }
	for _, item in ipairs(picks[1].items) do
		equal(type(item.id), "string", "each item has an id")
		shown[#shown + 1] = item.title
		shown[#shown + 1] = item.subtitle
	end
	check_text(table.concat(shown, "\n"), "the pick")
	check_text(text, "the action's result")
	equal(perform(action, {}), text, "the action without rex.ui")
	equal(perform(action, { ui = { pick = error } }), text, "the action when the pick fails")

	local file = "rex-sidecar/panel.lua"
	local did = run(file, logging)
	check_line(file, "rex-sidecar", did)
	equal(#did.actions, 0, file .. " defines no action")
	local notice = table.concat(did.writes)
	has(notice, "rex-sidecar moved to raptorpack", file)
	has(notice, "brew install evgeny-golubev/tap/raptorpack", file)
	has(notice, "raptorpack setup", file)
	has(notice, "Tag v1.10.0 and branch v1", file)
	has(notice, stop, file .. " shows how to stop the watchers")
	has(notice, "Press Enter", file)
	equal(did.reads, 1, file .. " waits for Enter")
	for _, fake in ipairs({ silent, empty, failing }) do
		did = run(file, fake)
		has(table.concat(did.writes), stop, file .. " shows the notice without a log")
		equal(did.reads, 1, file .. " waits for Enter without a log")
	end
end)

restore()
if not ok then
	error(err, 0)
end
return "stubs: all tests passed"
