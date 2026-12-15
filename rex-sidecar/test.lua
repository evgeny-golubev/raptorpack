-- Run: rex do ~/.config/rex/extensions/rex-sidecar/test.lua
-- Mocks the Rex API: it doesn't touch live sessions or panes.
local real = rex
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

--- A pane in a tab; `float` puts it in a floating layer, as Hub runs are.
local function terminal(id, label, window, float)
	return { block_id = id, label = label, creator_name = "com.superlogical.terminal", placement = "placed", window_id = window or "window:1", float = float }
end

local clients, blocks, processes, splits, closed, handlers, timers, stopped, next_id, resized, calls, disown_err, split_err, view_err
--- When set, that many session.view calls succeed and the next one fails.
local view_fails_after

local function reset()
	clients, splits, closed, handlers, timers, stopped, next_id, resized = {}, {}, {}, {}, {}, false, 0, {}
	calls, disown_err, split_err, view_err, view_fails_after = {}, nil, nil, nil, nil
	blocks = {
		terminal("block:1", "shell"),
		terminal("block:2", "shell"),
		terminal("block:3", "shell", "window:2"),
		terminal("block:8", "Sidecar: old"),
		terminal("block:9", "Changes: renamed"),
	}
	processes = {
		["block:1"] = { foreground = { argv0 = "claude", cwd = "/src/app/sub" } },
		["block:2"] = { foreground = { argv0 = "nvim", cwd = "/src/app" } },
	}
end

--- Adds a pane, or moves one to another tab or layer.
local function pane(id, window, float, label)
	for i, b in ipairs(blocks) do
		if b.block_id == id then
			table.remove(blocks, i)
			break
		end
	end
	table.insert(blocks, terminal(id, label or "shell", window, float))
end

--- `session.view` from `blocks`: tab 1 is named "work", tab 2 isn't.
local function view()
	local windows = {}
	for _, id in ipairs({ "window:1", "window:2" }) do
		local tiled, floating = { kind = "tiled", layout = { split = { split_id = "split:" .. id } }, blocks = {} }, { kind = "floating", blocks = {} }
		for _, b in ipairs(blocks) do
			if b.window_id == id then
				table.insert(b.float and floating.blocks or tiled.blocks, { block_id = b.block_id, label = b.label })
			end
		end
		windows[#windows + 1] = { window_id = id, label = id == "window:1" and "work" or "Window 2b", layers = { tiled, floating } }
	end
	return { windows = windows }
end


-- settings.json in a throwaway folder, never the real one.
local test_base = real.exec({ "mktemp", "-d" }).stdout:gsub("%s+$", "") .. "/"
REX_SIDECAR_TEST_BASE = test_base
local S = dofile(dir .. "settings.lua")

local function run()
	local ok, err = pcall(assert(loadfile(dir .. "watcher.lua")))
	if not ok and err ~= "STOP" then
		error(err, 0)
	end
end

local function emit(event, block_id, payload)
	handlers[event]({ session_id = "session:1", block_id = block_id }, payload)
end

--- Sends a foreground change for a block.
local function foreground(block_id, argv0, cwd, ancestors)
	emit("terminal.process_changed", block_id, { foreground = { argv0 = argv0, cwd = cwd }, ancestors = ancestors })
end

--- A pane "Toggle Sidecar Pane" opened, as the watcher hears of it.
local function created(block_id, label, window)
	if label then
		pane(block_id, window, false, label)
	end
	emit("block_created", nil, { block_id = block_id })
end

local function user_closes(block_id)
	emit("block_closed", nil, { block_id = block_id })
end

--- Runs the timers that are due, as rex.after would.
local function fire()
	local due = timers
	timers = {}
	for _, fn in ipairs(due) do
		fn()
	end
end

--- Command lines by process ID, as `ps` prints them.
local command_lines = {
	["2700"] = "rex do /p/panel.lua window=window:1 cwd=/src/app",
	["2701"] = "rex do /p/panel.lua window=window:1 cwd=/src/app",
	["2800"] = "rex do /p/panel.lua claude=block:1 cwd=/src/app",
	["2900"] = "rex do /p/panel.lua window=window:2 cwd=/src/app",
}

rex = {
	call = function(method, params)
		calls[#calls + 1] = { method = method, params = params }
		if method == "client.list" then
			return { clients = clients }
		elseif method == "client.set_label" or method == "session.attach" then
			return {}
		elseif method == "session.list" then
			return { sessions = { { session_id = "session:1" } } }
		elseif method == "session.list_blocks" then
			return { blocks = blocks }
		elseif method == "session.view" then
			if view_err then
				return nil, view_err
			end
			if view_fails_after == 0 then
				view_fails_after = nil
				return nil, "timeout"
			elseif view_fails_after then
				view_fails_after = view_fails_after - 1
			end
			return view()
		elseif method == "session.new_split" then
			if split_err then
				local e = split_err
				split_err = nil
				return nil, e
			end
			next_id = next_id + 1
			table.insert(splits, params)
			return { block_ids = { "block:sidecar" .. next_id } }
		elseif method == "block.close" then
			table.insert(closed, params.block_id)
			return {}
		elseif method == "session.resize_pane" then
			table.insert(resized, params)
			return {}
		elseif method == "session.disown_block" then
			if disown_err then
				return nil, disown_err
			end
			return { blocks = {} }
		end
		error("unexpected call " .. method)
	end,
	block = {
		call = function(_, _, params)
			return processes[params.block_id]
		end,
	},
	exec = function(argv)
		if argv[1] == "/bin/ps" then
			local line = command_lines[argv[#argv]]
			return { ok = true, stdout = line and line .. "\n" or "" }
		end
		local cwd = argv[3]
		if cwd:match("^/src/app") then
			return { ok = true, stdout = "/src/app\n" }
		end
		return { ok = false, stdout = "" }
	end,
	on = function(event, fn)
		handlers[event] = fn
	end,
	every = function() end,
	after = function(_, fn)
		table.insert(timers, fn)
	end,
	log = function() end,
	json = real.json,
	stop = function()
		stopped = true
		error("STOP", 0)
	end,
}

local ok, err = pcall(function()
	-- At start, closes sidecar panes it can't place and opens one on the right
	-- of a tab with an agent.
	reset()
	run()
	equal(closed[1], "block:8", "pane naming no tab closed")
	equal(closed[2], "block:9", "pane from before the rename closed")
	equal(#splits, 1, "panes opened at start")
	local split = splits[1]
	equal(split.anchor_id, "split:window:1", "anchored at the tab's root, full height")
	equal(split.direction, "horizontal", "direction")
	equal(split.side, "after", "side")
	equal(split.ratio, 0.7, "ratio")
	equal(split.focus, false, "focus")
	equal(split.layout.block.label, "Sidecar: work", "labelled with the tab")
	equal(split.layout.block.options.cwd, "/src/app", "cwd is the repository root")
	local command = split.layout.block.options.command
	equal(command[3], "do", "viewer runs with rex do")
	equal(command[4], dir .. "panel.lua", "viewer")
	equal(command[5], "window=window:1", "viewer's tab")
	equal(command[6], "cwd=/src/app", "viewer's repository")
	local disown
	for i, c in ipairs(calls) do
		if c.method == "session.new_split" then
			disown = calls[i + 1]
		end
	end
	equal(disown and disown.method, "session.disown_block", "the new pane is handed to the app right away")
	equal(disown.params.session_id, "session:1", "in its session")
	equal(#disown.params.block_ids, 1, "only the new pane")
	equal(disown.params.block_ids[1], "block:sidecar1", "the new pane")
	fire()
	equal(resized[1].before_block_id, "block:1", "resized beside the agent")
	equal(resized[1].after_block_id, "block:sidecar1", "resized right")
	equal(resized[1].ratio, 0.7, "resized ratio")

	-- The same Claude doesn't get a second pane, and a command it runs in the
	-- foreground doesn't close it.
	foreground("block:1", "claude", "/src/app/sub")
	foreground("block:1", "git", "/src/app", { { argv0 = "claude" }, { argv0 = "-zsh" } })
	equal(#splits, 1, "panes after repeated events")
	equal(#closed, 2, "closed while Claude runs")

	-- A second agent in the tab shares its pane, which closes after the last.
	foreground("block:2", "codex", "/src/app")
	equal(#splits, 1, "two agents, one sidecar")
	foreground("block:1", "-zsh", "/src/app", { { argv0 = "login" } })
	equal(#closed, 2, "kept while an agent runs in the tab")
	foreground("block:2", "-zsh", "/src/app")
	equal(closed[3], "block:sidecar1", "closed after the tab's last agent")

	-- An agent in a float (a Hub run) doesn't open one.
	pane("block:5", "window:1", true)
	foreground("block:5", "claude", "/src/app")
	equal(#splits, 1, "no pane for a float")
	foreground("block:5", "-zsh", "/src/app")

	-- An agent outside a repository, in a tab without a label, gets a pane
	-- named after its directory; closing the agent pane closes it.
	foreground("block:3", "/usr/local/bin/claude", "/tmp")
	equal(#splits, 2, "pane outside a repository")
	equal(splits[2].anchor_id, "split:window:2", "in its own tab")
	equal(splits[2].layout.block.label, "Sidecar: tmp", "label outside a repository")
	equal(splits[2].layout.block.options.command[5], "window=window:2", "its tab")
	equal(splits[2].layout.block.options.command[6], "cwd=/tmp", "directory outside a repository")
	user_closes("block:3")
	equal(closed[4], "block:sidecar2", "pane closed with the agent pane")

	-- A pane the user closes stays closed until the tab's agents are gone.
	foreground("block:1", "claude", "/src/app")
	equal(#splits, 3, "pane for a new Claude")
	user_closes("block:sidecar3")
	foreground("block:2", "claude", "/src/app")
	equal(#splits, 3, "reopened after the user closed it")
	foreground("block:1", "-zsh", "/src/app")
	foreground("block:2", "-zsh", "/src/app")
	equal(#closed, 4, "closed a pane that is already gone")
	foreground("block:1", "claude", "/src/app")
	equal(#splits, 4, "pane for the next Claude")
	foreground("block:1", "-zsh", "/src/app")
	equal(closed[5], "block:sidecar4", "closed on exit")

	-- A pane whose login shell execs Claude is found by the recheck, once,
	-- however its name is cased.
	fire()
	equal(#timers, 0, "rechecks before")
	pane("block:6", "window:2")
	processes["block:6"] = { foreground = { argv0 = "Claude", cwd = "/src/app" } }
	foreground("block:6", "/bin/zsh", "/src/app")
	equal(#splits, 4, "pane before the recheck")
	fire()
	equal(#splits, 5, "pane after the recheck")
	processes["block:6"] = { foreground = { argv0 = "-zsh", cwd = "/src/app" } }
	foreground("block:6", "-zsh", "/src/app")
	equal(closed[6], "block:sidecar5", "rechecked pane closed")
	fire()
	fire()
	equal(#timers, 0, "rechecks repeat")

	-- A split whose anchor the crab pane just replaced is tried again once.
	split_err = "not_found: split"
	foreground("block:1", "claude", "/src/app")
	equal(#splits, 5, "nothing opened on not_found")
	fire()
	equal(#splits, 6, "opened on the retry")
	equal(splits[6].anchor_id, "split:window:1", "the retry anchors at the tab's root")
	fire()
	foreground("block:1", "-zsh", "/src/app")
	equal(closed[7], "block:sidecar6", "the retried pane closes with the agent")

	-- A failed hand-over is logged, and the pane stays.
	local logged = {}
	local log = rex.log
	rex.log = function(level, msg)
		logged[#logged + 1] = level .. ": " .. msg
	end
	disown_err = "bad_request"
	foreground("block:1", "claude", "/src/app")
	rex.log = log
	equal(#splits, 7, "pane opened although the hand-over failed")
	equal(logged[1], "warn: handing a sidecar pane to the app: bad_request", "failed hand-over logged")
	foreground("block:1", "-zsh", "/src/app")
	equal(closed[8], "block:sidecar7", "that pane still closes with its agent")

	-- An agent moved to another tab, or between a split and a float, counts
	-- in the tab it is in now.
	foreground("block:1", "claude", "/src/app")
	equal(#splits, 8, "pane for the agent in tab 1")
	pane("block:1", "window:2")
	emit("session_view_changed", nil, {})
	equal(closed[9], "block:sidecar8", "tab 1's pane closed when its agent moved away")
	equal(#splits, 9, "tab 2 gets a pane")
	equal(splits[9].anchor_id, "split:window:2", "in the tab the agent moved to")
	view_err = "timeout"
	emit("session_view_changed", nil, {})
	view_err = nil
	equal(#closed, 9, "a failed session.view closes no sidecar")
	pane("block:1", "window:2", true)
	emit("session_view_changed", nil, {})
	equal(closed[10], "block:sidecar9", "closed when the agent went to a float")
	pane("block:1", "window:1")
	emit("session_view_changed", nil, {})
	equal(#splits, 10, "a pane again when the float went back to a split")
	foreground("block:1", "-zsh", "/src/app")
	equal(closed[11], "block:sidecar10", "that pane closes with the agent")
	-- A view that fails as the pane opens is tried again a second later.
	view_fails_after = 1
	foreground("block:1", "claude", "/src/app")
	equal(#splits, 10, "no pane while the view fails")
	fire()
	equal(#splits, 11, "the pane opens a second later")
	foreground("block:1", "-zsh", "/src/app")
	equal(closed[12], "block:sidecar11", "and closes with the agent")

	-- After a restart, the tab's own pane is kept and not doubled; a second
	-- one, one opened per agent before, and one in a tab without an agent go.
	reset()
	blocks[4] = terminal("block:8", "Sidecar: work")
	pane("block:10", "window:1", false, "Sidecar: work")
	pane("block:11", "window:1", false, "Sidecar: app")
	pane("block:12", "window:2", false, "Sidecar: tmp")
	processes["block:8"] = { foreground = { pid = 2700 } }
	processes["block:10"] = { foreground = { pid = 2701 } }
	processes["block:11"] = { foreground = { pid = 2800 } }
	processes["block:12"] = { foreground = { pid = 2900 } }
	run()
	equal(#splits, 0, "no second pane after a restart")
	equal(table.concat(closed, " "), "block:9 block:10 block:11 block:12", "the extra panes closed")
	foreground("block:2", "claude", "/src/app")
	equal(#splits, 0, "still one with a second agent")
	foreground("block:1", "-zsh", "/src/app")
	foreground("block:2", "-zsh", "/src/app")
	equal(closed[5], "block:8", "the kept pane closes after the tab's last agent")

	-- A restart while session.view fails keeps the tab's pane, and counts the
	-- agent once the view can be read.
	reset()
	blocks[4] = terminal("block:8", "Sidecar: work")
	processes["block:8"] = { foreground = { pid = 2700 } }
	view_err = "timeout"
	run()
	equal(table.concat(closed, " "), "block:9", "the kept pane isn't closed")
	equal(#splits, 0, "nor a pane opened")
	view_err = nil
	fire()
	equal(#splits, 0, "the agent joins its tab's kept pane")
	foreground("block:1", "-zsh", "/src/app")
	equal(closed[2], "block:8", "which closes with the agent")

	-- A second copy quits.
	reset()
	clients = { { info = { label = "rex-sidecar" } } }
	run()
	equal(stopped, true, "second copy stopped")
	equal(#splits, 0, "second copy's panes")

	-- Settings: on until turned off, other keys kept, bad JSON means on.
	equal(S.auto_show(test_base), true, "on with no settings file")
	local f = assert(io.open(test_base .. "settings.json", "w"))
	f:write('{"other": 1}')
	f:close()
	S.set_auto_show(test_base, false)
	equal(S.auto_show(test_base), false, "saved off")
	f = assert(io.open(test_base .. "settings.json"))
	equal(rex.json.decode(f:read("*a")).other, 1, "other settings kept")
	f:close()
	f = assert(io.open(test_base .. "settings.json", "w"))
	f:write("{broken")
	f:close()
	equal(S.auto_show(test_base), true, "on with a broken file")
	equal(S.tree(test_base), false, "list until the tree is chosen")
	S.set_tree(test_base, true)
	equal(S.tree(test_base), true, "tree saved")

	-- Auto-show off: a tab gets no pane until asked for one.
	S.set_auto_show(test_base, false)
	reset()
	run()
	equal(#splits, 0, "no pane with auto-show off")

	-- A pane the toggle action opened is taken on and sized.
	created("block:20", "Sidecar: work")
	fire()
	equal(resized[1] and resized[1].before_block_id, "block:1", "adopted pane sized beside the tab's agent")
	equal(resized[1].after_block_id, "block:20", "the adopted pane")
	equal(#closed, 2, "adopted pane kept")

	-- A second one in the tab is closed; one in another tab or a non-sidecar
	-- pane is left alone.
	created("block:21", "Sidecar: work")
	equal(closed[3], "block:21", "duplicate closed")
	created("block:2")
	equal(#closed, 3, "nothing closed for other panes")

	-- The adopted pane closes when the tab's last agent exits.
	foreground("block:1", "-zsh", "/src/app")
	equal(closed[4], "block:20", "adopted pane closed on agent exit")

	-- A pane the user closes is forgotten: the next one is taken on, and only
	-- that one closes with the agent.
	foreground("block:1", "claude", "/src/app")
	equal(#splits, 0, "still no pane with auto-show off")
	created("block:22", "Sidecar: work")
	user_closes("block:22")
	created("block:23", "Sidecar: work")
	equal(#closed, 4, "not taken for a duplicate after a manual close")
	foreground("block:1", "-zsh", "/src/app")
	equal(#closed, 5, "one pane closed on exit")
	equal(closed[5], "block:23", "the pane shown last")

	-- The watcher's own panes aren't taken twice or closed as duplicates.
	S.set_auto_show(test_base, true)
	reset()
	run()
	equal(#splits, 1, "own pane opened")
	created("block:sidecar1", "Sidecar: work")
	equal(#closed, 2, "own pane kept")
	foreground("block:1", "-zsh", "/src/app")
	equal(closed[3], "block:sidecar1", "own pane closed on exit")

	-- Per-tab helpers on a view.
	reset()
	pane("block:5", "window:1", true)
	pane("block:20", "window:2", false, "Sidecar: tmp")
	local v = view()
	equal(S.tab_of(v, "block:1").window_id, "window:1", "a tiled pane's tab")
	equal(S.tab_of(v, "block:5"), nil, "a float has no tab here")
	equal(S.tab_of(v, "block:99"), nil, "an unknown pane")
	equal(S.tab_root(S.window(v, "window:2")), "split:window:2", "the tab's root split")
	equal(S.tab_root({ layers = { { kind = "tiled", layout = { block_id = "b" } } } }), "b", "a tab of one pane")
	equal(S.tab_root(nil), nil, "no tab")
	equal(S.tab_name(S.window(v, "window:1"), "/src/app"), "work", "the tab's label")
	equal(S.tab_name(S.window(v, "window:2"), "/src/app"), "app", "the folder without one")
	equal(S.tab_name(nil, "/src/app"), "app", "the folder without a tab")
	equal(S.sidecar_in(S.window(v, "window:1")), "block:8", "tab 1's sidecar")
	equal(S.sidecar_in({ layers = { { kind = "tiled", blocks = { { block_id = "b", label = "shell" } } } } }), nil, "a tab without one")
	equal(S.sidecar_in(S.window(v, "window:2")), "block:20", "tab 2's sidecar")
	local args = S.split("s1", "split:1", "window:1", "work", "/src/app", "/bin/rex", "/p/panel.lua", "term")
	equal(args.anchor_id .. " " .. args.layout.block.label .. " " .. args.ratio, "split:1 Sidecar: work 0.7", "the split")
	equal(table.concat(args.layout.block.options.command, " "), "/bin/rex --autostart=false do /p/panel.lua window=window:1 cwd=/src/app", "its command")
	equal(S.owner("/usr/bin/login -flp me /bin/bash -c x rex-login " .. table.concat(args.layout.block.options.command, " ")), "window:1", "owner from its command line")
	equal(S.owner("rex do /p/panel.lua claude=block:1"), nil, "no owner for a per-agent pane")
	equal(S.owner(nil), nil, "no command line")
end)
rex = real
real.exec({ "rm", "-rf", test_base })
REX_SIDECAR_TEST_BASE = nil
if not ok then
	error(err, 0)
end

-- transcript.lua reads a Claude transcript and draws its log without the panel.
do
	local T = dofile(dir .. "transcript.lua")
	local path = os.tmpname()
	local f = assert(io.open(path, "w"))
	f:write('{"type":"user","timestamp":"2026-12-11T10:00:00Z","message":{"role":"user","content":"fix the bug"}}\n')
	f:write('{"type":"assistant","timestamp":"2026-12-11T10:00:05Z","message":{"role":"assistant","content":[{"type":"text","text":"Done."}]}}\n')
	f:close()
	local state = T.new_state("claude")
	local ok, err = pcall(T.read_new, state, path)
	os.remove(path)
	if not ok then
		error(err, 0)
	end
	equal(state.prompts[1] and state.prompts[1].text, "fix the bug", "transcript.lua reads a prompt")
	equal(state.responses[1] and state.responses[1].text, "Done.", "and the reply")
	local out = T.new_lines({})
	T.log_box(out, state, 60, { rows = 20 })
	equal(table.concat(out, "\n"):gsub("\27%[[%d;?]*%a", ""):find("fix the bug", 1, true) ~= nil, true, "its log box shows the prompt")
end

-- The viewer, on a made-up transcript, with settings.json in a throwaway folder.
local panel_base = real.exec({ "mktemp", "-d" }).stdout:gsub("%s+$", "") .. "/"
REX_SIDECAR_TEST, REX_SIDECAR_TEST_BASE = true, panel_base
-- rex-flow's state too, so no test reads the real workspaces.
REX_FLOW_STATE_DIR = panel_base .. "no-flow"
local P = dofile(dir .. "panel.lua")
REX_SIDECAR_TEST, REX_SIDECAR_TEST_BASE = nil, nil
-- Run inside a Rex pane, the panel would take that pane's size; keep it 80x24.
P.panel.block_id, P.panel.cols, P.panel.rows = nil, 80, 24
P.load_plugins(dir .. "tabs/")
local C = P.plugins.Changes.tab

-- The panel takes its tab as `window=`. Its members are the tab's agent
-- panes, tiled first, then floats such as Hub runs; never its own pane.
do
	local args = rex.args
	rex.args = { window = "window:7", cwd = "/src/app" }
	REX_SIDECAR_TEST, REX_SIDECAR_TEST_BASE = true, panel_base
	local P2 = dofile(dir .. "panel.lua")
	REX_SIDECAR_TEST, REX_SIDECAR_TEST_BASE = nil, nil
	rex.args = args
	equal(P2.panel.window, "window:7", "the panel's tab")
	equal(P2.panel.claude, nil, "no agent pane fixed")
	equal(P2.panel.root, "/src/app", "its folder")
	-- The shown agent's parsed transcript stays when it's first read, so
	-- going back to it doesn't read it again; gone agents' go.
	do
		local members = { { sess = { transcript = "/c" } }, { sess = { transcript = "/x" } }, {} }
		local kept = P2.keep_states({}, members, "/c", "C")
		equal(kept["/c"], "C", "the shown one is kept")
		kept = P2.keep_states(kept, members, "/x", "X")
		equal(kept["/c"], "C", "the one before stays")
		kept = P2.keep_states({ ["/c"] = "C", ["/gone"] = "G" }, members, "/x", "X")
		equal(kept["/gone"], nil, "a gone agent's is dropped")
	end
	-- Focus moving to another agent is seen without waiting for a gather.
	do
		local call = rex.call
		local focused = "b"
		rex.call = function(method)
			if method == "session.view" then
				return { windows = { { window_id = "window:7", focused_block_id = focused } } }
			end
			return call(method)
		end
		P2.panel.session_id, P2.panel.members, P2.panel.claude = "s", { { block_id = "a" }, { block_id = "b" } }, "a"
		equal(P2.focus_moved(), true, "focus moved to agent b")
		P2.panel.claude = "b"
		equal(P2.focus_moved(), false, "b already on show")
		focused = "shell"
		equal(P2.focus_moved(), false, "a non-agent pane keeps the agent")
		focused, P2.panel.pinned = "a", "b"
		equal(P2.focus_moved(), false, "a pinned agent stays")
		rex.call = call
		P2.panel.session_id, P2.panel.members, P2.panel.claude, P2.panel.pinned = nil, nil, nil, nil
	end
	local view = { active_window_id = "window:7", windows = {
		{ window_id = "window:1", layers = { { kind = "tiled", blocks = { { block_id = "x" } } } } },
		{ window_id = "window:7", label = "work", focused_block_id = "b", layers = {
			{ kind = "floating", blocks = { { block_id = "hub", label = "Hub: codex · fix" } } },
			{ kind = "floating", blocks = { { block_id = "diff", label = "Diff: a.lua" } } },
			{ kind = "tiled", blocks = { { block_id = "self", label = "Sidecar: work" }, { block_id = "shell" }, { block_id = "a" }, { block_id = "b" } } },
		} },
	} }
	local agent = { foreground = { argv0 = "claude" } }
	local procs = { x = agent, hub = agent, diff = agent, self = agent, a = agent, b = agent, shell = { foreground = { argv0 = "-zsh" } } }
	local function process_of(b)
		return procs[b]
	end
	local light = {
		a = { name = "Fix login", model = "claude-opus-5-5", working = true, cwd = "/src/a", status = { used = 40 } },
		b = { cwd = "/src/b" },
	}
	local members = P.members(view, "window:7", "self", process_of, function(_, id)
		return P.agents.claude, light[id]
	end)
	local ids = {}
	for _, m in ipairs(members) do
		ids[#ids + 1] = m.block_id .. (m.float and "~" or "") .. (m.hub and "^" or "")
	end
	equal(table.concat(ids, " "), "a b hub~^", "the tab's agents, tiled first, a Hub float marked")
	local m = members[1]
	equal(table.concat({ m.agent, m.model, tostring(m.working), m.title, m.used, m.cwd }, "|"), "claude|Opus 5.5|true|Fix login|40|/src/a", "a member's light state")
	equal(members[2].working, false, "idle without a working flag")
	equal(#P.members(view, "window:9", "self", process_of, function() end), 0, "none in an unknown tab")
	equal(P.select(members, "b", "a").block_id, "b", "the focused agent")
	equal(P.select(members, "shell", "a").block_id, "a", "a non-agent focus keeps the last")
	equal(P.select(members, "b", "a", "hub").block_id, "hub", "a pinned member wins")
	equal(P.select(members, "self", "gone", "gone").block_id, "a", "else the first")

	-- gather, with Rex and the adapters faked: the selection follows the focus,
	-- a pin holds it until Esc, only the selected transcript is read, and
	-- Changes follows the selected agent.
	local function transcript(text)
		local path = os.tmpname()
		local f = assert(io.open(path, "w"))
		f:write('{"type":"user","timestamp":"2026-12-11T10:00:00Z","message":{"role":"user","content":"' .. text .. '"}}\n')
		f:close()
		return path
	end
	local paths = { a = transcript("task a"), b = transcript("task b"), hub = transcript("task hub") }
	local fake = { id = "claude", name = "Claude", subagents = function()
		return {}
	end }
	local session, read_new, hub_dir = P2.agents.session, P2.read_new, REX_HUB_STATE_DIR
	local read, gits, statuses = {}, {}, {}
	P2.agents.session = function(p, _, id)
		return P2.agents.claude, { transcript = paths[id], cwd = "/src/" .. id, agent = fake }
	end
	P2.read_new = function(state, path)
		read[#read + 1] = path
		return read_new(state, path)
	end
	P2.load_plugins(dir .. "tabs/")
	local C2 = P2.plugins.Changes.tab
	REX_HUB_STATE_DIR = panel_base .. "no-hub"
	local real_rex = rex
	rex = setmetatable({
		call = function(method)
			if method == "session.view" then
				return view
			end
		end,
		block = { call = function(_, method, a)
			if method == "process" then
				return procs[a.block_id]
			elseif method == "program_status" then
				return statuses[a.block_id]
			end
		end },
		exec = function(argv)
			if argv[1] == "/bin/sh" and argv[5] == REX_HUB_STATE_DIR then
				return real_rex.exec(argv)
			end
			gits[#gits + 1] = argv
			return { ok = false, stdout = "" }
		end,
	}, { __index = real_rex })
	P2.panel.session_id, P2.panel.block_id = "s", "self"
	local function step(focus)
		view.windows[2].focused_block_id = focus
		read = {}
		P2.gather()
	end
	local ok, err = pcall(function()
		step("b")
		equal(P2.panel.claude, "b", "the focused agent pane is shown")
		equal(#P2.panel.members, 3, "with the tab's three members")
		equal(table.concat(read, " "), paths.b, "only its transcript is read")
		equal(P2.panel.state.prompts[1].text, "task b", "its session")
		equal(P2.panel.root, "/src/b", "Changes' folder is its folder")
		gits = {}
		C2.refresh()
		equal(gits[1] and gits[1][3], "/src/b", "Changes asks git in its folder")
		step("shell")
		equal(P2.panel.claude, "b", "a non-agent focus keeps it")
		procs.a, procs.b, procs.hub = nil, nil, nil
		step("b")
		equal(P2.panel.claude .. " " .. P2.panel.state.prompts[1].text, "b task b", "no agent found keeps the last one on show")
		procs.a, procs.b, procs.hub = agent, agent, agent
		step("a")
		equal(P2.panel.claude, "a", "the selection follows the focus")
		equal(table.concat(read, " "), paths.a, "and only the new one is read")
		gits = {}
		C2.refresh()
		equal(gits[1] and gits[1][3], "/src/a", "Changes follows it")
		P2.act({ kind = "member", id = "hub" })
		equal(P2.panel.pinned, "hub", "a clicked member is pinned")
		step("a")
		equal(P2.panel.claude, "hub", "and shown")
		step("b")
		equal(P2.panel.claude, "hub", "and stays while another pane has focus")
		P2.key("escape")
		equal(P2.panel.pinned, nil, "Esc unpins")
		step("b")
		equal(P2.panel.claude, "b", "back to the focused pane")

		-- MEMBERS: a click on a row pins that member; program_status says
		-- which one needs you.
		statuses.a = { records = { { state = "blocked", msg = "approve?" } } }
		step("b")
		equal(P2.panel.members[1].blocked, true, "a blocked member")
		equal(P2.panel.members[2].blocked, false, "a member without a record")
		P2.panel.cache = nil
		local c = P2.current()
		local text = table.concat(c.lines, "\n"):gsub("\27%[[%d;?]*%a", "")
		equal(text:find("1 needs you · 2 idle", 1, true) ~= nil, true, "the header's counts")
		equal(text:find("◷ %d%d:%d%d  work") ~= nil, true, "the clock and the tab's name")
		local hub_line
		for i, l in ipairs(c.lines) do
			if l:find("⇄", 1, true) then
				hub_line = i
			end
		end
		local layout = { tabs = {}, hits = {}, pinned = 0, actions = c.actions, scroll = 0 }
		local action = P2.hit(layout, 10, hub_line + 2)
		equal(action and action.kind .. ":" .. action.id, "member:hub", "a click on the Hub row")
		P2.act(action)
		equal(P2.panel.pinned, "hub", "pins it")
		P2.key("escape")
		-- A member with no session yet still gets the tab's MEMBERS.
		local path_a = paths.a
		paths.a = nil
		step("a")
		paths.a = path_a
		P2.panel.cache = nil
		local fresh = table.concat(P2.current().lines, "\n")
		equal(fresh:find("MEMBERS", 1, true) ~= nil, true, "MEMBERS with no transcript")
		equal(fresh:find("session found", 1, true), nil, "and no notice")

		-- rex-flow's workspaces.json gives the tab its workspace and the members
		-- their chat names and roles; the CHAT box reads the workspace's log.
		local flow = panel_base .. "flow"
		REX_FLOW_STATE_DIR = flow
		real.exec({ "mkdir", "-p", flow .. "/chat" })
		local function write(path, text)
			local f = assert(io.open(path, "w"))
			f:write(text)
			f:close()
		end
		write(flow .. "/workspaces.json", real.json.encode({ workspaces = {
			["ws-old1"] = { window_id = "window:7", gone_at = 5, members = { a = { name = "claude-9", agent = "claude" } } },
			["ws-ab12"] = { window_id = "window:7", label = "work", members = {
				a = { name = "claude-1", agent = "claude" },
				hub = { name = "codex-1", agent = "codex", role = "partner" },
			} },
		} }))
		write(flow .. "/chat/ws-ab12.jsonl", '{"id":"m1","ts":100,"from":"claude-1","to":["codex-1"],"thread":"m1","kind":"task","text":"Review it"}\n')
		write(flow .. "/watcher.json", real.json.encode({ pid = 1, at = os.time(), instance_id = "i" }))
		step("b")
		equal(P2.panel.ws, "ws-ab12", "the tab's live workspace")
		equal(tostring(P2.panel.tiled_ids.a) .. " " .. tostring(P2.panel.tiled_ids.hub), "true nil", "the tab's tiled panes, for docked runs")
		equal(P2.panel.members[1].chat_name .. " " .. P2.panel.members[3].chat_name .. " " .. P2.panel.members[3].role, "claude-1 codex-1 partner", "chat names and roles")
		equal(P2.panel.members[2].chat_name, nil, "a pane not yet registered keeps its agent's name")
		local hub_state = REX_HUB_STATE_DIR
		REX_HUB_STATE_DIR = flow .. "/hub"
		real.exec({ "mkdir", "-p", REX_HUB_STATE_DIR })
		write(REX_HUB_STATE_DIR .. "/codex-1.json", real.json.encode({ id = "codex-1", agent = "codex", mode = "partner", status = "running", child_block_id = "hub" }))
		write(REX_HUB_STATE_DIR .. "/codex-2.json", real.json.encode({ id = "codex-2", agent = "codex", mode = "interactive", status = "running", child_block_id = "a" }))
		step("b")
		equal(tostring(P2.panel.members[3].partner_run) .. " " .. tostring(P2.panel.members[1].partner_run), "codex-1 nil", "a partner's pane knows its run, for its buttons")
		equal(P2.panel.gather_changed, true, "which redraws the panel")
		REX_HUB_STATE_DIR = hub_state
		step("b")
		equal(#P2.panel.chat.messages .. " " .. tostring(P2.panel.chat.paused), "1 false", "the chat, delivery running")
		P2.panel.cache = nil
		local shown = table.concat(P2.current().lines, "\n"):gsub("\27%[[%d;?]*%a", "")
		equal(shown:find("work · ws-ab12", 1, true) ~= nil, true, "the workspace in the header")
		equal(shown:find("claude-1 → codex-1", 1, true) ~= nil, true, "the CHAT box")
		equal(shown:find("● codex-1 ∞", 1, true) ~= nil, true, "a partner's name and symbol")
		equal(P2.panel.chat.waiting.m1, true, "the task waits for codex-1's ack")
		equal(shown:find("waiting", 1, true) ~= nil, true, "and says so")
		step("b")
		equal(P2.panel.gather_changed, false, "an unchanged chat doesn't redraw")
		write(flow .. "/chat/ws-ab12.acks.json", real.json.encode({ ["codex-1"] = { joined = 0, acked = 1 } }))
		step("b")
		equal(P2.panel.chat.waiting.m1, nil, "not once acked")
		equal(P2.panel.gather_changed, true, "which redraws the panel")
		P2.panel.cache = nil
		shown = table.concat(P2.current().lines, "\n"):gsub("\27%[[%d;?]*%a", "")
		equal(shown:find("waiting", 1, true), nil, "and the row says nothing")
		P2.flow = nil
		step("b")
		P2.panel.cache = nil
		shown = table.concat(P2.current().lines, "\n"):gsub("\27%[[%d;?]*%a", "")
		equal(P2.panel.ws, nil, "no workspace without rex-flow")
		equal(shown:find("CHAT", 1, true), nil, "and no CHAT")
		equal(shown:find("claude-1", 1, true), nil, "nor chat names")
	end)
	rex, REX_HUB_STATE_DIR, REX_FLOW_STATE_DIR = real_rex, hub_dir, panel_base .. "no-flow"
	P2.agents.session, P2.read_new = session, read_new
	for _, path in pairs(paths) do
		os.remove(path)
	end
	if not ok then
		error(err, 0)
	end
end

local function plain(lines)
	return (table.concat(lines, "\n"):gsub("\27%[[%d;?]*%a", ""))
end

local function has(text, part, what)
	if not text:find(part, 1, true) then
		error(what .. ": no " .. part .. " in:\n" .. text, 2)
	end
end

local function hasnt(text, part, what)
	if text:find(part, 1, true) then
		error(what .. ": " .. part .. " in:\n" .. text, 2)
	end
end

-- The Session look: the header, MEMBERS above the shown agent's boxes, at 80
-- and 120 columns, with one and four members, with and without rex-flow.
do
	local now = 1000
	local four = {
		{ block_id = "a", agent = "claude", name = "Claude", model = "Opus 5.5", working = true, title = "Fix login", used = 40 },
		{ block_id = "b", agent = "codex", name = "Codex", model = "GPT-5", blocked = true, title = "\27]0;pwn\7Needs\27[31m approval\nnow", used = 92 },
		{ block_id = "c", agent = "claude", name = "Claude", title = string.rep("long title ", 20) },
		{ block_id = "hub", agent = "codex", name = "Codex", hub = true, float = true, title = "Hub task", used = 5 },
	}
	local hub_runs = { { run = { id = "r1", status = "running", agent = "codex", mode = "interactive", started = now - 10, task = "Hub task" } } }
	local function members_rows(lines)
		local rows, inside = {}, false
		for i, l in ipairs(lines) do
			local text = plain({ l })
			if text:find("╭ MEMBERS", 1, true) then
				inside = true
			elseif inside and text:find("╰", 1, true) then
				break
			elseif inside then
				rows[#rows + 1] = { line = i, text = text, raw = l }
			end
		end
		return rows
	end
	for _, cols in ipairs({ 80, 120 }) do
		local lines = P.info_lines(P.new_state(), cols, { now = now, members = four, selected = "c", tab_name = "work", hub_runs = hub_runs })
		local text = plain(lines)
		has(plain({ lines[1] }), "work", cols .. ": the tab's name in the header")
		has(plain({ lines[1] }), "1 needs you · 1 working · 2 idle", cols .. ": the counts")
		equal(P.width(lines[1]), cols, cols .. ": the counts flush right")
		local rows = members_rows(lines)
		equal(#rows, 4, cols .. ": a row per member")
		for i, r in ipairs(rows) do
			equal(P.width(r.raw), cols, cols .. ": row " .. i .. " fills the box")
			equal(lines.actions[r.line] and lines.actions[r.line].id, four[i].block_id, cols .. ": row " .. i .. " pins its member")
			equal(r.text:find("▸", 1, true) ~= nil, i == 3, cols .. ": ▸ on the selected only, row " .. i)
			equal(r.text:find("⇄", 1, true) ~= nil, i == 4, cols .. ": ⇄ on the Hub run only, row " .. i)
		end
		has(rows[1].text, "● Claude · Opus 5.5  working  Fix login", cols .. ": the first row")
		has(rows[1].text, "40% │", cols .. ": its context")
		has(rows[2].text, "needs you  Needs approval now", cols .. ": a cleaned title")
		hasnt(table.concat(lines, "\n"), "pwn", cols .. ": no terminal title sequence")
		has(rows[3].text, "idle  long title", cols .. ": a long title")
		hasnt(rows[3].text, string.rep("long title ", 20), cols .. ": clipped to the box")
		local members_at, main_at, hub_at = text:find("MEMBERS", 1, true), text:find("· main", 1, true), text:find("AGENTS", 1, true)
		equal(members_at < main_at and main_at < hub_at, true, cols .. ": MEMBERS first, then the agent's boxes")
		hasnt(text, "CHAT", cols .. ": no CHAT without a workspace")
		-- Without rex-flow there are no Hub runs, so no AGENTS box.
		hasnt(plain(P.info_lines(P.new_state(), cols, { now = now, members = four, selected = "c", tab_name = "work" })), "AGENTS", cols .. ": no AGENTS without rex-flow")
		local one = P.info_lines(P.new_state(), cols, { now = now, members = { four[1] }, selected = "a", tab_name = "work" })
		hasnt(plain(one), "MEMBERS", cols .. ": no MEMBERS for one member")
		has(plain({ one[1] }), "1 working", cols .. ": one member's count")
	end
	local alone = plain(P.info_lines(P.new_state(), 80, { now = now }))
	hasnt(alone, "MEMBERS", "no MEMBERS box with no members")
	has(alone, "·", "the date stands in for a tab name")
end

-- CHAT and the members' chat names: the latest messages that fit, replies
-- under their thread, `delivery paused`, and a click opens the Dashboard on
-- the workspace. ∞ marks a partner, ⇄ an interactive run, ⧉ a docked one.
do
	local now = os.time()
	local messages = {
		{ id = "m1", ts = now, from = "claude-1", to = { "codex-1" }, thread = "m1", kind = "task", text = "Review the auth change" },
		{ id = "m2", ts = now, from = "claude-1", to = "all", thread = "m2", kind = "discussion", text = "Which cache?" },
		{ id = "m3", ts = now, from = "codex-1", to = { "claude-1" }, thread = "m1", kind = "reply", text = "Done:\nall \27[31mgood TOKEN=abc123" },
		{ id = "m4", ts = now, from = "codex-2", kind = "note", text = string.rep("long note ", 30) },
	}
	local order = {}
	for _, r in ipairs(P.chat_rows(messages)) do
		order[#order + 1] = r.m.id .. (r.reply and "^" or "")
	end
	equal(table.concat(order, " "), "m2 m1 m3^ m4", "threads together, newest thread last, replies marked")
	local members = {
		{ block_id = "a", agent = "claude", name = "Claude", chat_name = "claude-1" },
		{ block_id = "p", agent = "codex", name = "Codex", chat_name = "codex-1", role = "partner", hub = true, float = true, partner_run = "p-1" },
		{ block_id = "i", agent = "codex", name = "Codex", chat_name = "codex-2", role = "hub", hub = true, float = true },
		{ block_id = "d", agent = "codex", name = "Codex", chat_name = "codex-3", role = "partner", hub = true, float = false, partner_run = "d-1" },
		{ block_id = "x", agent = "claude", name = "Claude" },
	}
	local function box_rows(lines, title)
		local rows, inside = {}, false
		for i, l in ipairs(lines) do
			local text = plain({ l })
			if text:find("╭ " .. title, 1, true) then
				inside = true
			elseif inside and text:find("╰", 1, true) then
				break
			elseif inside then
				rows[#rows + 1] = { line = i, text = text, raw = l }
			end
		end
		return rows
	end
	for _, cols in ipairs({ 80, 120 }) do
		local chat = { ws = "ws-ab12", messages = messages, paused = true }
		local lines = P.info_lines(P.new_state(), cols, { now = now, members = members, selected = "a", tab_name = "work", workspace = "ws-ab12", chat = chat })
		has(plain({ lines[1] }), "work · ws-ab12", cols .. ": the workspace in the header")
		local m = box_rows(lines, "MEMBERS")
		has(m[1].text, "● claude-1  idle", cols .. ": a chat name")
		has(m[2].text, "● codex-1 ∞  idle", cols .. ": a partner")
		has(m[3].text, "● codex-2 ⇄  idle", cols .. ": an interactive run")
		has(m[4].text, "● codex-3 ∞⧉  idle", cols .. ": a docked partner")
		has(m[5].text, "● Claude  idle", cols .. ": the agent's name before the chat names one")
		equal(#m, 5, cols .. ": no buttons while a partner isn't selected")
		for id, want in pairs({ p = "[Open]  [Stop]  [Dock] hub_open:p-1 hub_stop:p-1 hub_dock:p-1", d = "[Open]  [Stop]  [Float] hub_open:d-1 hub_stop:d-1 hub_float:d-1" }) do
			local picked = P.info_lines(P.new_state(), cols, { now = now, members = members, selected = id })
			local rows = box_rows(picked, "MEMBERS")
			equal(#rows, 6, cols .. ": the selected partner's buttons")
			local row = rows[id == "p" and 3 or 5]
			local got = row.text:match("%[Open%].*%[%a+%]")
			for _, r in ipairs(picked.actions[row.line].ranges) do
				got = got .. " " .. r.action.kind .. ":" .. r.action.id
			end
			equal(got, want, cols .. ": " .. id .. "'s buttons")
		end
		local text = plain(lines)
		equal(text:find("MEMBERS", 1, true) < text:find("CHAT", 1, true), true, cols .. ": CHAT under MEMBERS")
		has(text, "CHAT", cols .. ": the CHAT box")
		has(text, "delivery paused", cols .. ": delivery paused")
		local rows = box_rows(lines, "CHAT")
		equal(#rows, 4, cols .. ": a row per message")
		for i, r in ipairs(rows) do
			equal(P.width(r.raw), cols, cols .. ": chat row " .. i .. " fills the box")
			local a = lines.actions[r.line]
			equal(a and a.kind .. ":" .. a.ws, "dashboard:ws-ab12", cols .. ": chat row " .. i .. " opens the Dashboard")
		end
		has(rows[1].text, "● claude-1 → all  Which cache?", cols .. ": a discussion")
		has(rows[2].text, "● claude-1 → codex-1  Review the auth change", cols .. ": a task")
		has(rows[3].text, "  ↳ codex-1  Done: all good TOKEN=•••", cols .. ": its reply, indented, cleaned and masked")
		has(rows[4].text, "codex-2 → all  long note", cols .. ": a note")
		has(rows[4].text, os.date("%H:%M", now), cols .. ": the time")
		chat.paused = false
		hasnt(plain(P.info_lines(P.new_state(), cols, { now = now, chat = chat })), "paused", cols .. ": delivery running")
		-- Eight rows at most: the latest ones.
		local many = {}
		for i = 1, 12 do
			many[i] = { id = "m" .. i, from = "claude-1", to = "all", kind = "note", text = "note " .. i }
		end
		local tall = P.info_lines(P.new_state(), cols, { now = now, rows = 40, chat = { ws = "w", messages = many } })
		local tall_rows = box_rows(tall, "CHAT")
		equal(#tall_rows, 8, cols .. ": the rows that fit")
		has(tall_rows[8].text, "note 12", cols .. ": the latest last")
		has(plain(tall), "+4 earlier", cols .. ": how many are left out")
		-- A long thread keeps its first message on top.
		local thread = { { id = "m1", from = "claude-1", to = "all", thread = "m1", kind = "discussion", text = "Question" } }
		for i = 2, 11 do
			thread[i] = { id = "m" .. i, from = "codex-1", thread = "m1", kind = "reply", text = "answer " .. i }
		end
		local long = box_rows(P.info_lines(P.new_state(), cols, { now = now, chat = { ws = "w", messages = thread } }), "CHAT")
		equal(#long, 6, cols .. ": a long thread's rows")
		has(long[1].text, "● claude-1 → all  Question", cols .. ": its first message on top")
		has(long[2].text, "↳ codex-1  answer 7", cols .. ": then its latest replies")
		has(long[6].text, "answer 11", cols .. ": the newest last")
		table.remove(thread, 1)
		has(box_rows(P.info_lines(P.new_state(), cols, { now = now, chat = { ws = "w", messages = thread } }), "CHAT")[1].text, "↳ codex-1  answer 6",
			cols .. ": a thread whose first message is gone")
		-- A thread's last reply on top, with a newer thread under it, stays itself.
		local cut = { { id = "m1", from = "claude-1", to = "all", thread = "m1", kind = "discussion", text = "Old question" },
			{ id = "m2", from = "codex-1", thread = "m1", kind = "reply", text = "old answer" } }
		for i = 3, 7 do
			cut[i] = { id = "m" .. i, from = "claude-1", to = "all", kind = "note", text = "note " .. i }
		end
		local cut_rows = box_rows(P.info_lines(P.new_state(), cols, { now = now, chat = { ws = "w", messages = cut } }), "CHAT")
		equal(#cut_rows, 6, cols .. ": a cut thread's rows")
		has(cut_rows[1].text, "↳ codex-1  old answer", cols .. ": its last reply, not its first message")
		-- A task or discussion not yet pushed says `waiting` by its time.
		chat.waiting = { m1 = true, m2 = true }
		local waits = box_rows(P.info_lines(P.new_state(), cols, { now = now, chat = chat }), "CHAT")
		for i, r in ipairs(waits) do
			equal(P.width(r.raw), cols, cols .. ": waiting row " .. i .. " fills the box")
		end
		local narrow = P.info_lines(P.new_state(), 34, { now = now, chat = chat })
		has(plain(narrow), "waiting", "34: still waiting")
		for i, l in ipairs(narrow) do
			equal(P.width(l) <= 34, true, "34: row " .. i .. " fits")
		end
		has(waits[1].text, "waiting " .. os.date("%H:%M", now), cols .. ": a waiting discussion")
		has(waits[2].text, "waiting " .. os.date("%H:%M", now), cols .. ": a waiting task")
		hasnt(waits[3].text, "waiting", cols .. ": never a reply")
		hasnt(waits[4].text, "waiting", cols .. ": nor a note")
		chat.waiting = nil
		local empty = P.info_lines(P.new_state(), cols, { now = now, chat = { ws = "w", messages = {} } })
		hasnt(plain(empty), "CHAT", cols .. ": no CHAT for an empty chat")
		-- The chat sits under MEMBERS, apart from the log.
		local st = P.new_state()
		st.log[1] = { at = now, who = "claude", kind = "say", text = "ran the tests" }
		local both = { now = now, rows = 30, chat = { ws = "w", messages = { { id = "m1", from = "claude-1", to = "all", kind = "note", text = "hi" } } } }
		local apart = plain(P.info_lines(st, cols, both))
		equal(apart:find("╭ CHAT", 1, true) < apart:find("╭ LOG", 1, true), true, cols .. ": CHAT above LOG")
		-- While a long transcript is first read, the header, members and chat
		-- show, with how far the read got.
		local reading = plain(P.info_lines(st, cols, { now = now, rows = 30, reading = 0.42, agent_name = "Claude", members = members, chat = both.chat }))
		has(reading, "Reading Claude's session… 42%", cols .. ": the read's progress")
		has(reading, "MEMBERS", cols .. ": members while reading")
		has(reading, "╭ CHAT", cols .. ": the chat while reading")
		hasnt(reading, "ran the tests", cols .. ": not the log")
		local ends = { { id = "m1", from = "claude-1", to = "all", kind = "note", text = "Done ✓" } }
		has(box_rows(P.info_lines(P.new_state(), cols, { now = now, chat = { ws = "w", messages = ends } }), "CHAT")[1].text,
			"Done ✓", cols .. ": a short message keeps its last character")
	end
end

-- Waiting: a task or discussion the watcher hasn't pushed to every recipient
-- yet, by its acks. Replies and notes never wait, and a message to "all"
-- skips members that joined after it, or that the watcher hasn't seen.
do
	local messages = {
		{ id = "m1", from = "claude-1", to = { "codex-1" }, kind = "task" },
		{ id = "m2", from = "claude-1", to = "all", kind = "discussion" },
		{ id = "m3", from = "codex-1", to = { "claude-1" }, thread = "m1", kind = "reply" },
		{ id = "m4", from = "codex-1", to = "all", kind = "note" },
	}
	local members = { { name = "claude-1" }, { name = "codex-1" }, { name = "pi-1" } }
	local function ids(acks)
		local w, out = P.flow.push.waiting(messages, members, acks), {}
		for _, m in ipairs(messages) do
			if w[m.id] then
				out[#out + 1] = m.id
			end
		end
		return table.concat(out, " ")
	end
	local fresh = { joined = 0, acked = 0 }
	equal(ids({ ["claude-1"] = fresh, ["codex-1"] = fresh, ["pi-1"] = fresh }), "m1 m2", "tasks and discussions wait before their acks")
	equal(ids({ ["codex-1"] = { joined = 0, acked = 2 }, ["pi-1"] = fresh }), "m2", "until each recipient has it")
	equal(ids({ ["codex-1"] = { joined = 0, acked = 2 }, ["pi-1"] = { joined = 2, acked = 0 } }), "", "a member that joined after it doesn't wait")
	equal(ids({ ["codex-1"] = { joined = 5, acked = 0 } }), "m1", "one naming it still does")
end

-- The chat log is read on from where the last read stopped: a half-written
-- line waits, a bad one is skipped, and a log that shrank starts over.
do
	local tmp = real.exec({ "mktemp", "-d" }).stdout:gsub("%s+$", "")
	local path = tmp .. "/ws.jsonl"
	local function append(text, mode)
		local f = assert(io.open(path, mode or "a"))
		f:write(text)
		f:close()
	end
	local c = { offset = 0, messages = {} }
	P.read_chat(c, path)
	equal(#c.messages, 0, "no log, no messages")
	append('{"id":"m1","from":"a","text":"one"}\nnot json\n{"id":"m2","from":"a","te')
	P.read_chat(c, path)
	equal(#c.messages, 1, "a bad line is skipped and a half line waits")
	append('xt":"two"}\n')
	P.read_chat(c, path)
	equal(#c.messages .. " " .. c.messages[2].text, "2 two", "the rest of the line comes in")
	P.read_chat(c, path)
	equal(#c.messages, 2, "nothing new, nothing read twice")
	append('{"id":"m1","from":"b","text":"new"}\n', "w")
	P.read_chat(c, path)
	equal(#c.messages .. " " .. c.messages[1].text, "1 new", "a log that shrank is read again")
	-- A long log: only its tail, from a whole line, and the last 200 messages.
	local lines = {}
	for i = 1, 3000 do
		lines[i] = '{"id":"m' .. i .. '","from":"a","text":"' .. string.rep("x", 20) .. '"}'
	end
	append(table.concat(lines, "\n") .. "\n", "w")
	c = { offset = 0, messages = {} }
	P.read_chat(c, path)
	equal(#c.messages .. " " .. c.messages[200].id, "200 m3000", "the last messages of a long log")
	os.remove(path)
	P.read_chat(c, path)
	equal(#c.messages .. " " .. c.offset, "0 0", "a log that's gone")
	-- The heartbeat: missing, fresh or stale.
	local beat = tmp .. "/watcher.json"
	equal(P.flow.push.delivery_paused(tmp, 1000), true, "no watcher: paused")
	local f = assert(io.open(beat, "w"))
	f:write(real.json.encode({ pid = 1, at = 990, instance_id = "i" }))
	f:close()
	equal(P.flow.push.delivery_paused(tmp, 1000), false, "a fresh heartbeat")
	equal(P.flow.push.delivery_paused(tmp, 1006), true, "over 15 s old: paused")
	real.exec({ "rm", "-rf", tmp })
end

local function use(id, name, input)
	return { type = "assistant", message = { model = "claude-test", content = { { type = "tool_use", id = id, name = name, input = input } } } }
end

local function result(id, content, extra, is_error, decision)
	return {
		type = "user",
		toolUseResult = extra,
		permissionDecision = decision,
		message = { content = { { type = "tool_result", tool_use_id = id, content = content, is_error = is_error } } },
	}
end

local records = {
	{ type = "ai-title", aiTitle = "Panel tabs" },
	{ type = "user", gitBranch = "main", message = { content = "Add tabs to the panel" } },
	{ type = "user", isMeta = true, message = { content = "skill text" } },
	{ type = "user", message = { content = "<task-notification>done</task-notification>" } },
	{ type = "user", message = { content = "<command-name>/review</command-name><command-args>high</command-args>" } },
	{ type = "attachment", attachment = { type = "queued_command", prompt = "Also add a hint" } },
	{ type = "user", message = { content = { { type = "text", text = "Also add a hint" } } } },
	use("q1", "AskUserQuestion", { questions = { { question = "Which tabs?" } } }),
	result("q1", "answered", { answers = { ["Which tabs?"] = "Diff and Context" }, annotations = { ["Which tabs?"] = { notes = "keep Diff first" } } }),
	use("p1", "ExitPlanMode", { plan = "# Tabbed panel\nsteps" }),
	result("p1", "approved", {}),
	use("r1", "Bash", { command = "rm -rf build" }),
	result("r1", "The user doesn't want to proceed with this tool use. To tell you how to proceed, the user said:\nkeep build", nil, true,
		{ decision = "reject", source = "user_reject" }),
	use("t1", "TaskCreate", { subject = "Write the parser" }),
	result("t1", "Task #1 created successfully"),
	use("t2", "TaskCreate", { subject = "Draw the tabs" }),
	result("t2", "Task #2 created successfully"),
	use("u1", "TaskUpdate", { taskId = "1", status = "completed" }),
	use("w1", "TodoWrite", { todos = { { content = "Update the README", status = "in_progress" } } }),
	use("e1", "Edit", { file_path = "/src/app/panel.lua" }),
	result("e1", "ok"),
	use("e2", "Edit", { file_path = "/src/app/panel.lua" }),
	result("e2", "ok"),
	use("e3", "Write", { file_path = "/src/app/gone.lua" }),
	result("e3", "denied", nil, true),
	use("b1", "Bash", { command = "cd /src/app && rex do test.lua" }),
	result("b1", "Exit code 1\nboom: parser", nil, true),
	use("b2", "Bash", { command = "cat test.lua" }),
	result("b2", "ok"),
	{ type = "user", isSidechain = true, message = { content = "subagent prompt" } },
	{ type = "system", subtype = "compact_boundary" },
	{ type = "system", subtype = "turn_duration", durationMs = 125000 },
	{ type = "user", isCompactSummary = true, message = { content = "Summary:\n## Requests\n- old\n## Current state\n- parser done\n\nIf you need specific details from before compaction, read it." } },
	use("q2", "AskUserQuestion", { questions = { { question = "Ship it now?" } } }),
	{ type = "assistant", message = { content = { { type = "text", text = "Done.\n- **Should I also add a third tab?**" } }, usage = { input_tokens = 2, cache_read_input_tokens = 40000, cache_creation_input_tokens = 1000 } } },
}
local lines = {}
for _, r in ipairs(records) do
	lines[#lines + 1] = rex.json.encode(r)
end
-- API request records aren't decoded, so a broken one doesn't matter.
table.insert(lines, 2, '{"type":"api-request-blob","message":broken')
local text = table.concat(lines, "\n") .. "\n"

local ok2, err2 = pcall(function()
	-- A line split between reads is kept until its end arrives.
	local state = P.new_state()
	P.feed(state, text:sub(1, 200))
	P.feed(state, text:sub(201))
	equal(state.partial, "", "nothing left over")
	-- A pruned subagent that gets more work is read again from the start.
	do
		local st = P.new_state("codex")
		local path = os.tmpname()
		local f = assert(io.open(path, "w"))
		f:write("")
		f:close()
		st.agents = { x = { id = "x", finished = true, pruned = true } }
		local sess = { agent = { id = "codex", subagents = function()
			return { { id = "x", type = "worker", transcript = path } }
		end } }
		P.read_agents(st, sess, true)
		os.remove(path)
		equal(tostring(st.agents.x.pruned) .. " " .. tostring(st.agents.x.finished) .. " " .. st.agents.x.offset, "nil false 0", "a pruned subagent back at work")
	end
	-- A line longer than many reads is held in pieces and joined once.
	local many = P.new_state()
	for i = 1, #text, 7 do
		P.feed(many, text:sub(i, i + 6))
	end
	equal(many.title .. " " .. many.context .. " " .. tostring(many.pending), "Panel tabs 41002 nil", "the same state from tiny pieces")
	-- An answer cut at its limit doesn't end inside a character.
	local cut = P.trim_answer(string.rep("a", 511) .. "é tail" .. string.rep("b", 600))
	equal(cut, string.rep("a", 511), "the cut drops a split character")
	equal(state.title, "Panel tabs", "title")
	equal(state.branch, "main", "branch")
	equal(state.model, "claude-test", "model")
	equal(state.context, 41002, "context")
	equal(state.compactions, 1, "compactions")

	local info = plain(P.info_lines(state, 60))
	equal(#state.prompts, 3, "prompts, without meta, notices, a prompt recorded twice, or subagents")
	has(info, "? Ship it now?", "waiting question")
	has(info, "? Should I also add a third tab?", "question in the last reply")
	has(info, "○ Draw the tabs", "open task")
	hasnt(info, "Write the parser", "completed task")
	has(info, "▸ Update the README", "todo in progress")
	local this_turn = plain({ P.turn_patch(state, "/src/app/panel.lua", "panel.lua") })
	has(this_turn, "panel.lua", "edit in the turn")
	equal(state.turn.files["/src/app/gone.lua"], nil, "failed write")
	-- Completed tool inputs are released once tool_result arrives; only waiting questions stay.
	equal(state.tools.e1, nil, "completed Edit input freed from state.tools")
	equal(state.tools.q2 ~= nil, true, "unanswered AskUserQuestion kept in state.tools")

	-- A prompt after the reply answers its questions.
	P.feed(state, rex.json.encode({ type = "user", message = { content = "No third tab" } }) .. "\n")
	hasnt(plain(P.info_lines(state, 60)), "third tab?", "answered reply question")

	local activity = plain(P.info_lines(state, 60, { show = "tests" }))
	has(activity, "tests 1 ✓0 ✗1", "test totals in the receipt")
	has(activity, "✗ rex do test.lua", "failed test, listed")
	equal(#state.tests, 1, "a command that only names a test file")
	hasnt(activity:match("╭ turns.-╰[^\n]+") or "", "cat test.lua", "a command that only names a test file")
	has(plain(P.info_lines(state, 60, { show = "failed" })), "exit 1: boom: parser", "failure, listed")
	hasnt(plain(P.info_lines(state, 60)), "exit 1: boom", "lists closed by default")
	has(activity, "2m", "active time")
	has(activity, "ctx 41k", "context")
	has(activity, "Panel tabs", "session title")
	has(activity, "⎇ main", "branch on its own line")

	-- Git info parsing: normal repo vs linked worktree, and main_box rendering.
	local normal_git = P.parse_git_info("/src/app\n/src/app/.git\n/src/app/.git\nmain\n")
	equal(normal_git.root .. " " .. normal_git.branch, "/src/app main", "normal repo root and branch")
	equal(normal_git.git_dir, "/src/app/.git", "normal repo git_dir for zero-subprocess HEAD reads")
	equal(normal_git.worktree, nil, "normal repo has no linked worktree")
	local wt_git = P.parse_git_info("/src/worktrees/app/feat-ui\n/src/app/.git/worktrees/feat-ui\n/src/app/.git\nfeat/ui-refresh\n")
	equal(wt_git.worktree, "feat-ui", "linked worktree folder name")
	equal(wt_git.repo, "app", "linked worktree parent repo name")
	equal(wt_git.branch, "feat/ui-refresh", "linked worktree branch")
	local wt_view = plain(P.info_lines(state, 70, { branch = wt_git.branch, worktree = wt_git.worktree, repo = wt_git.repo }))
	has(wt_view, "⎇ feat/ui-refresh", "live git branch overrides transcript branch")
	has(wt_view, "⑂ app/feat-ui", "worktree shown beside branch")
	local same_wt = plain(P.info_lines(state, 70, { branch = "feat-ui", worktree = "feat-ui", repo = "app" }))
	has(same_wt, "⎇ feat-ui", "branch when worktree matches branch name")
	has(same_wt, "⑂ app wt", "compact worktree badge without repeating branch name")
	has(activity, "✗ 1 denied", "the rejected command, denied at the gate")
	has(activity, "f: file 0  s: shell 1  o: other 0", "gate families")

	-- Reading a file: only new bytes on the next read, and a reset when
	-- the file shrinks.
	local path = os.tmpname()
	local f = io.open(path, "wb")
	f:write(text)
	f:close()
	local read = P.new_state()
	P.read_new(read, path)
	equal(#read.prompts, 3, "prompts read from the file")
	equal(read.offset, #text, "offset")
	P.read_new(read, path)
	equal(#read.prompts, 3, "prompts after reading again")
	f = io.open(path, "wb")
	f:write("{}\n")
	f:close()
	equal(P.read_new(read, path), "reset", "shorter file")
	-- A rewrite of the same size or longer resets too; an append doesn't.
	read = P.new_state()
	P.read_new(read, path)
	f = io.open(path, "ab")
	f:write("{}\n")
	f:close()
	equal(P.read_new(read, path), nil, "an append is read on")
	equal(read.offset, 6, "offset after the append")
	f = io.open(path, "wb")
	f:write("[]\n{}\n")
	f:close()
	equal(P.read_new(read, path), "reset", "same size, other bytes")
	f = io.open(path, "wb")
	f:write("[]\n{}\n{}\n")
	f:close()
	equal(P.read_new(read, path), "reset", "longer, other bytes")
	os.remove(path)

	-- Tests are told from commands that only mention them.
	equal(P.test_command("cd /a && xcodebuild -scheme X test | tail"), "xcodebuild -scheme X test", "xcodebuild test")
	equal(P.test_command("FOO=1 npm test"), "FOO=1 npm test", "npm test")
	equal(P.test_command("grep test x"), nil, "grep")
	equal(P.test_command('rex do -e "TEST=true"'), nil, "a word with test that isn't a file")

	-- Text helpers.
	local quoted = P.new_state()
	P.feed(quoted, '{"type":"user","message":{"role":"user","content":"hi \\u001b[H\\u001b[31mthere"}}\n')
	equal(quoted.prompts[1].text, "hi there", "transcript text without terminal codes")
	-- A new file with a line of over a million characters, which a pattern
	-- can't match.
	local long = P.new_state()
	local huge = string.rep("x", 1200000)
	P.feed(long, rex.json.encode(use("n1", "Write", { file_path = "/src/app/data.txt" })) .. "\n"
		.. rex.json.encode(result("n1", "ok", { type = "create", content = "head\n" .. huge .. "\n" })) .. "\n")
	local created = long.turn.files["/src/app/data.txt"]
	equal(created.added, 2, "lines of a new file with a very long line")
	equal(created.hunks[1].lines[2], "+" .. huge, "the very long line")
	local wrapped = P.wrap("one two three four", 9, "> ", "  ")
	equal(wrapped[1], "> one two", "wrap line 1")
	equal(wrapped[2], "  three", "wrap line 2")
	equal(#P.wrap("a\nb\nc\nd", 20, "", "", 2), 2, "max lines")
	equal(P.wrap("abcdefghij", 6, "> ", "  ")[2], "  efgh", "long word cut")
	equal(P.project_dir("/Users/a.b/My App"), "-Users-a-b-My-App", "project folder")
	equal(P.claude_pid({ foreground = { argv0 = "git" }, ancestors = { { argv0 = "/bin/claude", pid = 7 } } }), 7, "pid")

	-- The status, from one porcelain call.
	local st = C.status("## main...origin/main [ahead 1]\0 M a.lua\0R  new.lua\0old.lua\0?? docs/x.md\0MM both.lua\0")
	equal(st.branch, "main", "branch name")
	equal(#st.files, 4, "changed files")
	equal(st.files[2].path, "new.lua", "rename's new path")
	equal(st.head, true, "branch with commits")
	local empty = C.status("## No commits yet on main\0")
	equal(empty.head, false, "branch without commits")
	equal(empty.branch, "main", "branch without commits' name")

	-- Uncommitted: a file changed both ways is in both groups, once in the tree.
	local data = C.uncommitted(st.files)
	equal(data.groups[1].title, "Staged", "first group")
	equal(#data.groups[1].rows, 2, "staged rows")
	equal(data.groups[2].title, "Unstaged", "second group")
	equal(#data.groups[2].rows, 3, "unstaged rows")
	equal(#data.merged, 4, "tree rows")
	equal(data.groups[2].rows[2].mark, "A", "untracked counts as added")
	equal(#C.uncommitted({}).groups, 0, "nothing changed")

	-- Each row's diff.
	local args = function(row, ...)
		return table.concat(C.diff_args(row, ...), " ")
	end
	equal(args({ path = "a", diff = "staged" }), "diff --cached -- a", "staged diff")
	equal(args({ path = "a", diff = "unstaged" }), "diff -- a", "unstaged diff")
	equal(args({ path = "a", diff = "head" }, nil, true), "diff HEAD -- a", "merged diff")
	equal(args({ path = "a", diff = "head" }, nil, false), "diff --cached -- a", "merged diff without commits")
	equal(args({ path = "a", diff = "base" }, "abc"), "diff abc -- a", "branch diff")
	equal(args({ path = "a", diff = "untracked" }), "diff --no-index -- /dev/null a", "untracked diff")

	-- Numbers and the Branch scope.
	local a2, r2 = C.numstat("3\t1\ta.lua\0-\t-\tpic.png\0" .. "2\t0\tb c.lua\0")
	equal(a2, 5, "added")
	equal(r2, 1, "removed")
	local moved_a, moved_r = C.numstat("1\t2\t\0old.lua\0new.lua\0")
	equal(moved_a, 1, "added in a rename")
	equal(moved_r, 2, "removed in a rename")
	local renamed = C.branch_rows("R100\0old.lua\0new.lua\0M\0z.lua\0", {})
	equal(#renamed, 2, "a rename is one row")
	equal(renamed[1].path, "new.lua", "a rename's new path")
	equal(renamed[1].mark, "R", "rename mark")
	local branch = C.branch_rows("M\0z.lua\0D\0b.lua\0", { { x = "?", y = "?", path = "c.lua" }, { x = " ", y = "M", path = "z.lua" } })
	equal(#branch, 3, "branch rows with untracked")
	equal(branch[1].path, "b.lua", "sorted")
	equal(branch[1].mark, "D", "branch mark")
	equal(branch[2].diff, "untracked", "untracked in the branch")

	-- Last Turn: edits since the last prompt, with Claude Code's hunks.
	local turn = P.new_state()
	local function edit(id, path, extra)
		P.record(turn, use(id, "Edit", { file_path = path }))
		P.record(turn, result(id, "ok", extra))
	end
	edit("x1", "/src/app/old.lua", { structuredPatch = { { oldStart = 1, oldLines = 1, newStart = 1, newLines = 1, lines = { "-a", "+b" } } } })
	P.record(turn, { type = "user", message = { content = "Next task" } })
	equal(#P.turn_data(turn, "/src/app").groups, 0, "a prompt starts a new turn")
	has(P.turn_data(turn, "/src/app").note, "No edits", "empty turn's note")
	edit("x2", "/src/app/a.lua", { structuredPatch = { { oldStart = 3, oldLines = 2, newStart = 3, newLines = 2, lines = { " k", "-a", "+b", "+c" } } } })
	edit("x3", "/src/app/a.lua", { structuredPatch = { { oldStart = 9, oldLines = 1, newStart = 9, newLines = 0, lines = { "-z" } } } })
	P.record(turn, use("x4", "Write", { file_path = "/src/app/new.lua" }))
	P.record(turn, result("x4", "ok", { type = "create", content = "one\ntwo\n", structuredPatch = {} }))
	local td = P.turn_data(turn, "/src/app")
	equal(#td.groups[1].rows, 2, "files this turn")
	equal(td.groups[1].rows[1].path, "a.lua", "relative path")
	equal(td.groups[1].rows[1].mark, "M", "edited file")
	equal(td.groups[1].rows[2].mark, "A", "new file")
	equal(td.added, 4, "turn's added lines")
	equal(td.removed, 2, "turn's removed lines")
	local patch = P.turn_patch(turn, "/src/app/a.lua", "a.lua")
	has(patch, "diff --git a/a.lua b/a.lua\n--- a/a.lua\n+++ b/a.lua\n", "patch names the file")
	has(patch, "@@ -3,2 +3,2 @@\n k\n-a\n+b\n+c\n", "first hunk")
	has(patch, "@@ -9,1 +9,0 @@\n-z\n", "second hunk")
	has(P.turn_patch(turn, "/src/app/new.lua", "new.lua"), "@@ -0,0 +1,2 @@\n+one\n+two\n", "new file's hunk")

	-- The Changes view: pinned header, grouped list and clickable rows.
	local v = { title = "feature/x", scope = "Uncommitted", scopes = C.scopes(true, "Branch"), data = data }
	data.added, data.removed = 7, 2
	local built = C.changes_view(v, 40)
	equal(#built.pinned, 4, "pinned lines")
	has(plain({ built.pinned[1] }), "feature/x", "branch")
	has(plain({ built.pinned[1] }), "+7 −2", "totals")
	equal(P.width(built.pinned[1]), 40, "header fills the width")
	has(plain({ built.pinned[1] }), "╭ feature/x", "the header is a box")
	has(plain({ built.pinned[2] }), "Last Turn", "scopes inside it")
	has(plain({ built.pinned[3] }), "╰", "its bottom line")
	has(plain(built.lines), "Staged 2", "staged box")
	has(plain(built.lines), "Unstaged 3", "unstaged box")
	equal(P.width(built.lines[1]), 40, "a box fills the width")
	has(plain(built.lines), "A x.md  docs", "row with its folder")
	equal(built.rows[1].row.diff, "staged", "first row")
	equal(built.actions[built.rows[1].line].kind, "open", "row is clickable")
	v.selected = built.rows[1].key
	has(plain(C.changes_view(v, 40).lines), "› ", "selected row")
	equal(table.concat(C.scopes(false), ","), "Last Turn", "scopes without git")
	equal(table.concat(C.scopes(true, "PR"), ","), "Last Turn,Uncommitted,PR", "a PR instead of Branch")
	equal(table.concat(C.scopes(true), ","), "Last Turn,Uncommitted", "no Branch on the default branch")
	equal(C.pick_scope(C.scopes(true, "PR"), "Branch"), "PR", "Branch moves to PR")
	equal(C.pick_scope(C.scopes(true, "Branch"), "PR"), "Branch", "PR moves to Branch")
	equal(C.pick_scope(C.scopes(true), "Branch"), "Last Turn", "Branch gone on the default branch")
	equal(C.pick_scope(C.scopes(true), "Uncommitted"), "Uncommitted", "a scope that stays")
	local pr = C.pr_info('{"number":12,"baseRefName":"develop","state":"OPEN"}')
	equal(pr and pr.number, 12, "PR number")
	equal(pr and pr.base, "develop", "PR base")
	equal(C.pr_info('{"number":12,"baseRefName":"develop","state":"MERGED"}'), nil, "merged PR")
	equal(C.pr_info('{"number":12,"baseRefName":"--output=x","state":"OPEN"}'), nil, "a base that reads as an option")
	equal(C.pr_info("no pull requests found"), nil, "no PR")
	equal(C.pr_info(nil), nil, "gh failed")

	-- The tree merges the groups and lists folders.
	v.tree, v.selected = true, nil
	local tree = C.changes_view(v, 40)
	has(plain(tree.lines), "Changed 4", "tree box")
	has(plain(tree.lines), "▾ docs", "folder")
	local function files_of(view)
		local files = {}
		for _, r in ipairs(view.rows) do
			if r.row then
				files[#files + 1] = r
			end
		end
		return files
	end
	equal(#files_of(tree), 4, "tree's files")
	local diffs = {}
	for _, r in ipairs(files_of(tree)) do
		diffs[r.row.diff] = true
	end
	equal(diffs.head, true, "tree rows' diffs")
	local deep = C.changes_view({ title = "m", scope = "Branch", scopes = C.scopes(true, "Branch"), tree = true, data = { groups = { { title = "Changed", rows = {
		{ path = "src/cart/a.ts", mark = "M" }, { path = "src/cart/b.ts", mark = "A" }, { path = "src/ui/c.ts", mark = "M" }, { path = "z.ts", mark = "D" },
	} } }, vs = "main" } }, 30)
	local shown_tree = plain(deep.lines)
	has(shown_tree, "vs main", "what the branch compares with")
	local _, cart_count = shown_tree:gsub("▾ cart", "")
	equal(cart_count, 1, "a folder is listed once")
	has(shown_tree, "▾ ui", "sibling folder")
	has(shown_tree, "z.ts", "top-level file")

	-- Folders come before files at each level, each by name.
	local ordered = C.changes_view({ title = "m", scope = "Branch", scopes = C.scopes(true, "Branch"), tree = true, data = { groups = { { title = "Changed", rows = {
		{ path = "z.ts", mark = "M" }, { path = "a.ts", mark = "M" }, { path = "lib/x.ts", mark = "M" }, { path = "lib/sub/y.ts", mark = "M" },
		{ path = "lib/a.ts", mark = "M" }, { path = "lib-b/k.ts", mark = "M" }, { path = "app/m.ts", mark = "M" },
	} } }, note = "" } }, 40)
	local names = {}
	for _, r in ipairs(ordered.rows) do
		names[#names + 1] = r.dir or r.row.path
	end
	equal(table.concat(names, " "), "app app/m.ts lib lib/sub lib/sub/y.ts lib/a.ts lib/x.ts lib-b lib-b/k.ts a.ts z.ts", "tree order")

	-- Folders fold, and take what's under them along, nested folders included.
	local fold_rows = { { path = "src/cart/a.ts", mark = "M" }, { path = "src/cart/b.ts", mark = "M" }, { path = "src/ui/c.ts", mark = "A" }, { path = "z.ts", mark = "M" } }
	local function fold_view(folded, selected)
		return C.changes_view({ title = "m", scope = "Branch", scopes = C.scopes(true, "Branch"), tree = true, folded = folded, selected = selected,
			data = { groups = { { title = "Changed", rows = fold_rows } }, note = "" } }, 40)
	end
	local all_open = fold_view({})
	equal(#all_open.rows, 7, "folders and files are all rows")
	equal(all_open.rows[1].dir, "src", "a folder's row")
	equal(all_open.rows[2].dir, "src/cart", "a nested folder's path")
	equal(all_open.actions[all_open.rows[2].line].kind, "dir", "clicking a folder folds it")
	equal(all_open.actions[all_open.rows[2].line].path, "src/cart", "the folder clicked")
	local one = fold_view({ ["src/cart"] = true })
	has(plain(one.lines), "▸ cart (2)", "a folded folder counts its files")
	hasnt(plain(one.lines), "a.ts", "a folded folder hides its files")
	has(plain(one.lines), "c.ts", "a sibling folder stays open")
	has(plain(one.lines), "z.ts", "a file after the folder stays")
	local outer = fold_view({ src = true })
	has(plain(outer.lines), "▸ src (3)", "a folder counts files at every depth")
	hasnt(plain(outer.lines), "cart", "a folded folder hides nested folders")
	hasnt(plain(outer.lines), "c.ts", "and their files")
	has(plain(outer.lines), "z.ts", "a top-level file stays")
	equal(#outer.rows, 2, "only what's shown can be selected")
	has(plain(fold_view({}, "\0dir\0src").lines), "› ▾ src", "a selected folder")

	local dirs = dir .. "fold-dirs-test/"
	real.exec({ "mkdir", "-p", dirs })
	local SD = dofile(dir .. "settings.lua")
	local ok_dirs, err_dirs = pcall(function()
		SD.set_folded_dir(dirs, "/repo/a", "src", true)
		SD.set_folded_dir(dirs, "/repo/b", "lib", true)
		equal(SD.folded_dirs(dirs, "/repo/a").src, true, "folder fold saved")
		equal(SD.folded_dirs(dirs, "/repo/a").lib, nil, "per repository")
		SD.set_folded_dir(dirs, "/repo/a", "src", false)
		equal(next(SD.folded_dirs(dirs, "/repo/a")), nil, "folder unfold saved")
		equal(SD.folded_dirs(dirs, "/repo/b").lib, true, "another repository's folds kept")
	end)
	real.exec({ "rm", "-rf", dirs })
	if not ok_dirs then
		error(err_dirs, 0)
	end

	-- Narrow panes get the short scope names; the columns follow.
	local narrow, narrow_ranges = C.scope_bar(C.scopes(true, "Branch"), "Branch", 26)
	has(plain({ narrow }), "Local", "short name")
	hasnt(plain({ narrow }), "Uncommitted", "long name")
	equal(narrow_ranges[3].action.scope, "Branch", "last scope")
	local _, wide_ranges = C.scope_bar(C.scopes(true, "Branch"), "Branch", 60)
	equal(wide_ranges[1].from, 1, "first scope's column")
	equal(wide_ranges[2].from, wide_ranges[1].to + 2, "columns leave a space")

	-- Clicks land on what's drawn.
	local _, tab_ranges = P.frame(P.tabs, "Changes", {}, 0, 40, 10, { badges = { Changes = "3" } })
	local layout = { tabs = tab_ranges, hits = built.hits, pinned = 4, actions = built.actions, scroll = 0 }
	equal(P.hit(layout, 2, 1).tab, "Session", "click a tab")
	local geared, gear_ranges = P.frame(P.tabs, "Changes", {}, 0, 40, 10, { gear = {} })
	has(plain({ (geared:match("^\27%[H(.-)\27%[K")) }), "⚙ ", "a gear at the right end of the tab bar")
	equal(P.width((geared:match("^\27%[H(.-)\27%[K"))), 39, "the bar still fits")
	equal(P.hit({ tabs = gear_ranges, hits = {}, pinned = 0, actions = {}, scroll = 0 }, 38, 1).kind, "tab_settings", "click the gear")
	P.act({ kind = "tab_settings" })
	equal(P.panel.arranging, 1, "the gear opens the tab settings")
	P.act({ kind = "tab_settings" })
	equal(P.panel.arranging, nil, "and closes them")
	equal(P.hit(layout, 11, 1).tab, "Changes", "click the other tab")
	equal(P.hit(layout, 2, 2), nil, "click the blank row")
	equal(P.hit(layout, 38, 3).kind, "tree", "click the tree toggle")
	equal(P.hit(layout, 1, 4), nil, "click the header's border")
	equal(P.hit(layout, 4, 4).scope, "Last Turn", "click a scope")
	equal(P.hit(layout, 2, 6), nil, "click the blank pinned row")
	equal(P.hit(layout, 2, 7), nil, "click a box's top")
	equal(P.hit(layout, 5, 8).row.diff, "staged", "click a row")
	layout.scroll = 1
	equal(P.hit(layout, 5, 7).row.diff, "staged", "click a row when scrolled")

	-- Usage: hidden without the saved input, and a passed reset counts as unused.
	-- The main box: limits and cost from the status line's saved input, and a
	-- passed reset counts as unused.
	hasnt(plain(P.info_lines(P.new_state(), 40)), "5h", "no usage saved")
	local limits = { five_hour = { used_percentage = 58, resets_at = 1300 }, seven_day = { used_percentage = 17, resets_at = 500 } }
	local usage_state = P.new_state()
	usage_state.model, usage_state.context, usage_state.effort, usage_state.mode, usage_state.requests, usage_state.compactions = "claude-opus-5-5", 250000, "high", "auto", 12, 2
	local usage = plain(P.info_lines(usage_state, 60, { now = 1000, status = {
		rate_limits = limits, cost = { total_cost_usd = 3.456 }, context_window = { context_window_size = 1000000 } } }))
	has(usage, "Opus 5.5 · main", "the model's name")
	has(usage, "○ idle", "idle")
	has(usage, "▮▮▮▯▯ high", "effort cells")
	has(usage, "auto", "permission mode")
	has(usage, "12 req", "requests")
	has(usage, "ctx ▰▰▱▱▱▱▱▱ 25%", "context gauge")
	has(usage, "250k/1.0M", "context against the window")
	has(usage, "⟲ 2", "compaction count separated from the icon")
	hasnt(usage, "$", "no money")
	has(usage, "5h ▰▰▰▱▱ 58% ↻5m", "5-hour window and its reset")
	has(usage, "7d ▱▱▱▱▱ 0%", "a window that has reset")
	equal(P.span(157), "2m37s", "a span")
	equal(P.clock(65), "1:05", "a clock")
	equal(P.tokens(1500), "2k", "tokens")
	equal(P.epoch("1970-01-01T00:01:05.123Z"), 65, "a timestamp")

	-- A float from an earlier diff is found by its label.
	local view = { windows = { { window_id = "w", layers = {
		{ layer_id = "t", kind = "tiled", blocks = { { block_id = "me", label = "Diff: tiled" } } },
		{ layer_id = "f", kind = "floating", blocks = { { block_id = "d", label = "Diff: a.lua" } } },
		{ layer_id = "o", kind = "floating", blocks = { { block_id = "o", label = "View: a.lua" } } },
		{ layer_id = "x", kind = "floating", blocks = { { block_id = "x", label = "scratch" } } },
	} } } }
	equal(P.window_of(view, "me").window_id, "w", "window of the pane")
	equal(table.concat(P.old_diffs(view.windows[1]), ","), "f,o", "earlier diff and Rex View floats, not others")

	-- After a float closes, focus comes back only if the tab is still in front.
	equal(P.float_closed(view, "d"), false, "float still open")
	equal(P.float_closed(view, "gone"), true, "float closed")
	view.active_window_id = "w"
	equal(P.is_active(view, "me"), true, "tab in front")
	view.active_window_id = "other"
	equal(P.is_active(view, "me"), false, "another tab in front")

	local tabs = P.tabs

	-- The frame fills the pane and no more, and says where it is when the
	-- lines don't fit.
	local frame = P.frame(tabs, "Changes", { "a", "b", "c", "d" }, 1, 60, 4)
	local _, count = frame:gsub("\r\n", "")
	equal(count, 3, "frame rows")
	has(frame, "\27[K\r\n\27[K\r\nb", "blank row under the tab bar")
	equal(P.width(P.frame(tabs, "Session", { string.rep("x", 60) }, 0, 40, 4):match("\r\n\27%[K\r\n(.-)\27%[K")), 39, "last column left free")
	has(frame, " Changes ", "tab bar")
	has(frame, "2–3 of 4", "position")
	hasnt(P.frame(tabs, "Session", { "a" }, 0, 40, 4), " of ", "position when everything fits")
	hasnt(frame, "\r\na\27", "scrolled past the first line")
	local with_pinned = P.frame(tabs, "Changes", { "a", "b" }, 0, 60, 4, { pinned = { "head" } })
	has(with_pinned, "head\27[K\r\na", "pinned line above the rows")
	has(with_pinned, "1–1 of 2", "pinned lines leave fewer rows")

	-- The reasoning level, the latest one, from Claude's own records only.
	local levels = P.new_state()
	P.record(levels, { type = "assistant", effort = "xhigh", message = { content = {} } })
	equal(levels.effort, "xhigh", "effort")
	P.record(levels, { type = "assistant", effort = "xhigh", perTurnEffort = "medium", message = { content = {} } })
	equal(levels.effort, "medium", "this turn's level wins")
	P.record(levels, { type = "assistant", isSidechain = true, perTurnEffort = "low", message = { content = {} } })
	equal(levels.effort, "medium", "a subagent's level is ignored")
	P.record(levels, { type = "assistant", message = { content = {} } })
	equal(levels.effort, "medium", "kept when a record has none")
	has(plain(P.info_lines(levels, 60)), "▮▮▯▯▯ medium", "the effort in the main box")
	hasnt(plain(P.info_lines(P.new_state(), 60)), "effort", "no level known")

	-- Responses: a turn's last text, whole.
	local dated = P.new_state()
	local function say(text)
		return { type = "assistant", message = { content = { { type = "text", text = text } } } }
	end
	P.record(dated, { type = "user", message = { content = "first go" } })
	P.record(dated, say("thinking"))
	P.record(dated, say("first reply"))
	P.record(dated, { type = "user", message = { content = "go" } })
	P.record(dated, say("second reply"))
	P.record(dated, { type = "user", message = { content = "go" } })
	P.record(dated, say("third reply"))
	P.record(dated, { type = "user", message = { content = "queued" } })
	P.record(dated, { type = "user", message = { content = "queued" } })
	P.record(dated, { type = "user", isCompactSummary = true, message = { content = "## Next step\nplan\n" } })
	equal(#dated.responses, 3, "one response a turn")
	equal(dated.responses[1].text, "first reply", "only a turn's last text")
	equal(#dated.prompts, 4, "the same words after a reply count, a record repeated at once doesn't")
	equal(#P.new_state().responses, 0, "no responses yet")
	P.record(dated, say(string.rep("é", 3000)))
	equal(P.width(dated.responses[#dated.responses].text), 3000, "long responses kept whole")

	-- Boxes fold on a click on their top line, and stay in place.
	local tested = P.new_state()
	tested.tests[1] = { command = "npm test", ok = true }
	tested.turn = P.new_turn(100, 1)
	tested.turn.ms, tested.turn.edits, tested.turn.errors, tested.turn.agents = 157000, 4, 1, 1
	local open = P.info_lines(tested, 60, { now = 400, show = "tests" })
	has(plain(open), "✓ last turn 2m37s", "the receipt's title")
	has(plain(open), "1 agent  4 edits  1 error", "what the turn did")
	has(plain(open), "npm test", "the tests, listed")
	hasnt(plain(open), "OPEN", "no box with nothing open")
	hasnt(plain(open), "GATE", "no gate before a check")
	equal(P.width(open[3]), 60, "a box fills the width, under the clock and a blank line")
	local closed = P.info_lines(tested, 60, { now = 400, folded = { Receipt = true }, show = "tests" })
	has(plain(closed), "╶ ▸ ✓ last turn 2m37s", "a folded box is one line")
	hasnt(plain(closed), "npm test", "and hides its body")
	local receipt_line
	for line, action in pairs(closed.actions) do
		if action.name == "Receipt" then
			receipt_line = line
		end
	end
	equal(closed.actions[receipt_line].kind, "fold", "the top line folds")
	local layout_fold = { tabs = {}, hits = {}, pinned = 0, actions = closed.actions, scroll = 0 }
	equal(P.hit(layout_fold, 1, receipt_line + 2).name, "Receipt", "a click lands on the top line")
	equal(#closed.sections, 2, "Session's boxes")
	has(P.info_lines(tested, 60, { now = 400, focus = "Receipt" })[receipt_line], "\27[7m", "highlighted title")
	local shows = P.info_lines(tested, 60, { now = 400 })
	local shows_line
	for line, action in pairs(shows.actions) do
		if action.ranges then
			shows_line = line
		end
	end
	local show_layout = { tabs = {}, hits = {}, pinned = 0, actions = shows.actions, scroll = 0 }
	equal(P.hit(show_layout, 3, shows_line + 2).what, "tests", "a click on the tests opens them")
	equal(P.hit(show_layout, 1, shows_line + 2), nil, "the border isn't")
	has(plain(P.info_lines(tested, 30, { now = 400 })), "▾ ✓ last turn", "narrow: a heading, no box")
	hasnt(plain(P.info_lines(tested, 30, { now = 400 })), "╭", "no frame when narrow")
	tested.turn.ms = nil
	local running_lines = P.info_lines(tested, 60, { now = 130, clock = 10.0 })
	local running = plain(running_lines)
	has(running, " turn 30s", "a running turn's clock")
	has(running, "● running", "running, in the main box")
	equal(running_lines.ticking, true, "the clock ticks")
	equal(running_lines.fast, true, "active turn enables 60 Hz header patching")
	equal(type(running_lines.turn_header), "table", "turn_header descriptor recorded for single-row patching")
	local box_a = P.turn_box_lines(running_lines.turn_header, 60, 112.4, 10.0, true)
	local box_b = P.turn_box_lines(running_lines.turn_header, 60, 112.5, 10.016, true)
	has(plain({ box_a[1] }), "turn 12.4s", "precise sub-second elapsed timer under 60s")
	equal(#box_a >= 3, true, "turn_box_lines renders top, body, and bottom border")
	equal(box_a[1] ~= box_b[1] and box_a[#box_a] ~= box_b[#box_b], true, "60 Hz gradient sweeps top and bottom borders in unison")

	-- The gate: a cell a check, the verdicts, the families and their checks.
	local gated = P.new_state()
	P.gate_check(gated.gate, { decision = "accept", source = "config", reasonType = "classifier" }, "Bash", { command = "npm test" })
	P.gate_check(gated.gate, { decision = "accept", source = "config" }, "Read", { file_path = "/r/a.lua" })
	P.gate_check(gated.gate, { decision = "accept", source = "user_temporary" }, "WebFetch", { url = "https://a.example" })
	P.gate_check(gated.gate, { decision = "reject", source = "user_reject" }, "Bash", { command = "curl -H 'Authorization: Bearer abc' x" })
	P.gate_check(gated.gate, { decision = "accept", source = "config" }, "Read", { file_path = "/r/b.lua" }, true)
	local gate = plain(P.info_lines(gated, 60, { gate = "shell" }))
	has(gate, "GATE · permissions", "the gate box")
	has(gate, "5 checks", "its total")
	has(gate, "⣿⣿⣿✗⣿", "a dotted cell a check, denied as ✗")
	has(gate, "■ 2 allowed  ■ 1 classifier  ■ 1 you  ✗ 1 denied", "verdicts")
	has(gate, "f: file 2  s: shell 2  o: other 1", "families")
	has(gate, "✗ Bash curl -H 'Authorization: Bearer ••• x", "a family's checks, credentials masked")
	hasnt(gate, "Read /r/a.lua", "only the family open")
	equal(P.mask("TOKEN=abc123 run --password hunter2 ok"), "TOKEN=••• run --password ••• ok", "masked values")
	equal(P.mask("git push origin main"), "git push origin main", "nothing to mask")

	-- Subagents: lanes on one time axis, a click opening one.
	local agent = P.new_agent("a1")
	local stamp = function(s) return string.format("2026-11-17T10:00:%02dZ", s) end
	P.agent_record(agent, { type = "assistant", timestamp = stamp(0), message = { usage = { input_tokens = 12000 }, content = {
		{ type = "tool_use", id = "x1", name = "Read", input = { file_path = "/r/a.lua" } } } } }, gated.gate)
	P.agent_record(agent, { type = "user", timestamp = stamp(5), permissionDecision = { decision = "accept", source = "config" },
		message = { content = { { type = "tool_result", tool_use_id = "x1", content = "ok" } } } }, gated.gate)
	P.agent_record(agent, { type = "assistant", timestamp = stamp(42), message = { content = { { type = "text", text = "All good." } } } }, gated.gate)
	agent.description, agent.type, agent.finished = "Review the parser", "Explore", true
	equal(agent.steps, 2, "an agent's steps")
	equal(next(agent.calls), nil, "subagent completed tool calls freed from memory")
	equal(gated.gate.checks[#gated.gate.checks].sub, true, "an agent's check, as a subagent's")
	local other = P.new_agent("a2")
	other.description, other.start, other.last = "Map the hooks", P.epoch(stamp(30)), P.epoch(stamp(40))
	local lanes = P.info_lines(P.new_state(), 60, { now = P.epoch(stamp(50)), agents = { agent, other }, open_agents = { a1 = true } })
	local shown = plain(lanes)
	has(shown, "AGENTS · 1 running", "running agents")
	has(shown, "2 total", "all agents")
	has(shown, "✓ 1: Review the", "a finished lane")
	equal(shown:find("2: Map the", 1, true) < shown:find("1: Review the", 1, true), true, "newest first")
	has(shown, "● 2: Map the", "a running lane's mark")
	has(shown, "0:42", "its time")
	has(shown, "0:20", "a running agent's clock")
	has(shown, "Explore", "an open lane's type")
	has(shown, "ctx 12k", "its context")
	has(shown, "› Read /r/a.lua", "its tool calls")
	has(shown, "All good.", "its answer")
	local team = P.new_agent("t1")
	team.description, team.start, team.last = "Translate listings", P.epoch(stamp(0)) - 900, P.epoch(stamp(0)) - 800
	local with_team = plain(P.info_lines(P.new_state(), 60, { now = P.epoch(stamp(50)), agents = { team, agent, other } }))
	has(with_team, "AGENTS · 1 running", "an agent quiet for 5 minutes isn't running")
	has(with_team, "○ 1: Translate", "it shows as idle")
	has(with_team, "1:40", "its clock stops at its last activity")
	local lane_actions = 0
	for _, a in pairs(lanes.actions) do
		if a.kind == "agent" then
			lane_actions = lane_actions + 1
		end
	end
	equal(lane_actions, 2, "a click a lane")

	-- Processes: Claude's shells, named by the call that started them.
	local ps = table.concat({
		"  100     1 01:00:00 /bin/zsh",
		"  200   100    10:00 /Applications/Claude",
		"  300   200    02:05 /bin/zsh",
		"  301   300    02:05 npm",
		"  310   200    00:30 /bin/zsh",
		"  311   310    00:30 tail",
		"  320   200    00:05 /bin/zsh",
		"  330   200    02:00 caffeinate",
		"  321   320    00:05 sleep",
		"  400     1    05:00 /bin/zsh",
	}, "\n")
	equal(P.etime("1-02:03:04"), 93784, "ps elapsed time")
	local monitors = { { description = "Watch the build", at = 1000 - 31, expires = 2000 }, { description = "Expired watch", at = 1000 - 125, expires = 900 } }
	local procs = P.processes(200, ps, monitors, 1000)
	equal(#procs, 3, "only Claude's shells")
	equal(procs[1].name, "waiting", "a shell that only sleeps")
	equal(procs[2].name .. " " .. procs[2].kind, "Watch the build monitor", "a monitor, by when it started")
	equal(procs[3].name .. " " .. procs[3].kind, "npm shell", "a program; an expired monitor doesn't name it")
	local watched = P.new_state()
	P.record(watched, { type = "assistant", timestamp = "1970-01-01T00:10:00Z", message = { content = { { type = "tool_use", id = "m1", name = "Monitor", input = { description = "Watch the build" } } } } })
	P.record(watched, { type = "user", timestamp = "1970-01-01T00:10:01Z", toolUseResult = { timeoutMs = 60000 }, message = { content = { { type = "tool_result", tool_use_id = "m1", content = "started" } } } })
	equal(#watched.monitors, 1, "a monitor from the transcript")
	equal(watched.monitors[1].description .. " " .. watched.monitors[1].at .. " " .. watched.monitors[1].expires, "Watch the build 601 661", "its description, start and timeout")
	-- Background tasks: started by Bash or Monitor, ended by a notification.
	local bg = P.new_state()
	local at = function(sec, r) r.timestamp = string.format("1970-01-01T00:%02d:00Z", sec); P.record(bg, r) end
	at(1, { type = "assistant", message = { content = { { type = "tool_use", id = "b1", name = "Bash", input = { command = "TOKEN=abc ./batch.sh all", run_in_background = true } } } } })
	at(1, { type = "user", toolUseResult = { backgroundTaskId = "bt1" }, message = { content = { { type = "tool_result", tool_use_id = "b1", content = "started" } } } })
	at(2, { type = "assistant", message = { content = { { type = "tool_use", id = "m2", name = "Monitor", input = { description = "Watch the batch" } } } } })
	at(2, { type = "user", toolUseResult = { taskId = "mt2", timeoutMs = 600000 }, message = { content = { { type = "tool_result", tool_use_id = "m2", content = "started" } } } })
	at(3, { type = "assistant", message = { content = { { type = "tool_use", id = "b3", name = "Bash", input = { command = "npm test", run_in_background = true } } } } })
	at(3, { type = "user", toolUseResult = { backgroundTaskId = "bt3" }, message = { content = { { type = "tool_result", tool_use_id = "b3", content = "started" } } } })
	at(4, { type = "user", message = { content = "<system-reminder>\n<task-notification>\n<task-id>bt3</task-id>\n<status>completed</status>\n</task-notification>" } })
	local running_bg = P.running_tasks(bg, 300)
	equal(#running_bg, 2, "an ended task isn't running")
	equal(running_bg[1].name, "Watch the batch", "a monitor by its description, newest first")
	equal(running_bg[2].name, "TOKEN=••• ./batch.sh all", "a shell by its command, masked")
	equal(#P.running_tasks(bg, 120 + 601), 1, "a monitor ends at its timeout")
	equal(#P.running_tasks(bg, 300, { { age = 300 - 120 } }), 1, "only tasks with a live shell")
	equal(P.running_tasks(bg, 300, { { age = 300 - 60 } })[1].name, "TOKEN=••• ./batch.sh all", "matched by start time")
	at(5, { type = "assistant", message = { content = { { type = "tool_use", id = "b5", name = "Bash", input = { command = "until ! rex do hub_status id=agy-1 | grep -q running; do sleep 20; done", run_in_background = true } } } } })
	at(5, { type = "user", toolUseResult = { backgroundTaskId = "bt5" }, message = { content = { { type = "tool_result", tool_use_id = "b5", content = "started" } } } })
	equal(bg.tasks_bg.bt5.hub, true, "a poll of a hub run is marked")
	equal(bg.tasks_bg.bt1.hub, false, "another shell isn't")
	local proc_view = P.info_lines(P.new_state(), 60, { now = 1000, processes = procs })
	has(plain(proc_view), "PROCESSES · 3 running", "the processes box")
	has(plain(proc_view), "● npm  shell", "a shell by its program")
	has(plain(proc_view), "● Watch the build  monitor", "a monitor by its description")
	local coloured = table.concat(proc_view, "\n")
	has(coloured, "\27[38;5;75m●", "a monitor's mark in blue")
	has(coloured, "\27[38;5;114mshell", "a shell's tag in green")
	has(plain(proc_view), "2:05", "how long it has run")
	equal(proc_view.ticking, true, "clocks tick while processes run")
	hasnt(plain(P.info_lines(P.new_state(), 60, { processes = {} })), "PROCESSES", "no box without processes")

	-- The log: events as they happen, as many as fit.
	local logged = P.new_state()
	local at = function(sec, r) r.timestamp = string.format("2026-11-17T10:00:%02dZ", sec); P.record(logged, r) end
	at(1, { type = "user", message = { content = "Fix the cart" } })
	at(2, { type = "assistant", message = { content = { { type = "tool_use", id = "g1", name = "Agent", input = { description = "Map the cart" } } } } })
	at(3, { type = "user", message = { content = { { type = "tool_result", tool_use_id = "g1", content = "done" } } } })
	at(4, { type = "assistant", message = { content = { { type = "tool_use", id = "w1", name = "Write", input = { file_path = "/w/a.lua" } } } } })
	at(5, { type = "user", permissionDecision = { decision = "reject", source = "user_reject" }, message = { content = { { type = "tool_result", tool_use_id = "w1", content = "no", is_error = true } } } })
	equal(#logged.log, 4, "prompt, agent start and end, denial")
	local log_view = plain(P.info_lines(logged, 60, { rows = 40 }))
	has(log_view, "LOG", "the log box")
	local hm0 = os.date("%H:%M", P.epoch("2026-11-17T10:00:01Z"))
	has(log_view, hm0 .. " › Fix the cart", "a prompt with its grouped HH:MM timestamp")
	has(log_view, "      ✦ started · Map the cart", "an agent's start, blanking repeated HH:MM")
	has(log_view, "      ✦ done · Map the cart", "and end")
	has(log_view, "      ✗ Write /w/a.lua", "a denial")
	local short = plain(P.info_lines(logged, 60, { rows = 1 }))
	hasnt(short, "Fix the cart", "only the latest when there's no room")
	has(short, "✗ Write", "at least 3 events")

	-- Compact log formatting: path shortening, ×N grouping, prompt preservation, categories.
	local compact = P.new_state()
	local t0 = P.epoch("2026-11-17T10:00:00Z")
	local t1 = P.epoch("2026-11-17T10:01:00Z")
	compact.log = {
		{ at = t0, who = "main", text = "› retry" },
		{ at = t0 + 1, who = "main", text = "› retry" },
		{ at = t0 + 2, who = "main", text = "edit → /very/deep/path/src/panel.lua" },
		{ at = t0 + 3, who = "main", text = "edit → /very/deep/path/src/panel.lua" },
		{ at = t0 + 4, who = "main", text = "edit → /very/deep/path/src/panel.lua" },
		{ at = t0 + 5, who = "main", text = "write → /tmp/out/new.lua" },
		{ at = t0 + 6, who = "main", text = "delete → /tmp/out/old.lua" },
		{ at = t0 + 7, who = "main", text = "workflow → build" },
		{ at = t1, who = "advisor", text = "consulted" },
		{ at = t1 + 1, who = "main", text = "Compacted context" },
	}
	local compact_raw = P.info_lines(compact, 60, { rows = 40 })
	local compact_plain = plain(compact_raw)
	local hm1 = os.date("%H:%M", t1)
	local _, retry_count = compact_plain:gsub("› retry", "")
	equal(retry_count, 2, "consecutive identical prompts are not collapsed")
	has(compact_plain, "✎ src/panel.lua ×3", "consecutive identical edits collapse with compact parent/file")
	hasnt(compact_plain, "/very/deep/path", "long directory prefixes dropped")
	has(compact_plain, "+ out/new.lua", "write icon and compact path")
	has(compact_plain, "- out/old.lua", "delete icon and compact path")
	has(compact_plain, "▷ build", "workflow icon")
	has(compact_plain, hm1 .. " ♦ consulted", "new minute prints its HH:MM and advisor icon")
	has(compact_plain, "      ⟲ Compacted context", "lifecycle icon in the same minute")
	local compact_ansi = table.concat(compact_raw, "\n")
	has(compact_ansi, "\27[38;2;212;178;106m✎", "edit category in muted sand")
	has(compact_ansi, "\27[38;2;134;189;134m+", "write category in soft sage-mint")
	has(compact_ansi, "\27[38;2;107;168;160m▷", "workflow category in soft teal")
	has(compact_ansi, "\27[38;2;169;142;212m♦", "advisor category in muted purple")

	-- Rich log categories across all agents + clickable exploration burst expansion.
	equal(P.short_url("https://developers.openai.com/codex/cli/"), "developers.openai.com/codex/cli", "short_url")
	equal(P.short_mcp("mcp__claude_ai_Atlassian_MCP__createJiraIssue"), "atlassian·createJiraIssue", "short_mcp strips noisy prefixes")
	equal(P.is_read_command("git -C /src status"), true, "git status is read-only exploration")
	equal(P.is_read_command("which codex"), false, "which is a regular command")
	equal(P.is_read_command("cd '/Users/me/My App' 2>/dev/null && ls; grep -rn 'a|b' . 2>/dev/null | head -5"), true, "compound read-only command is exploration")
	equal(P.is_read_command("uptime; echo; sysctl -n hw.ncpu; df -h / 2>/dev/null"), true, "compound system inspection is exploration")
	equal(P.is_read_command("ls /a | sed -E 's/.*\\.//' | sort | uniq -c"), true, "non-in-place sed pipe is read-only")
	equal(P.is_read_command("sed -i '' 's/a/b/' file.txt"), false, "in-place sed is mutating")
	equal(P.is_read_command("test -e /a/.mcp && echo yes || echo no"), true, "test existence check is read-only")
	equal(P.is_read_command("for f in ~/.mcp.json ~/a/.mcp.json; do [ -f \"$f\" ] && grep -l sentry \"$f\"; done"), true, "read-only for-loop is exploration")
	equal(P.is_read_command("git -C '/a/b' rev-parse --show-toplevel 2>&1"), true, "quoted git -C read command is exploration")
	equal(P.is_read_command("pgrep -lf gopls; kill 123"), false, "chained command with mutating step is not read-only")
	equal(P.is_read_command("cat a.txt > b.txt"), false, "output redirection is not read-only")
	equal(P.is_read_command("cat >> out.md <<'EOF'\nhi\nEOF"), false, "multiline/heredoc command is not read-only")
	equal(P.command("cd '/a/My App' && git diff"), "git diff", "quoted cd prefix stripped")
	equal(P.command("cd '/a'/sub && git show HEAD:x"), "git show HEAD:x", "mixed-quote cd prefix stripped")
	equal(P.display_command("d=~/out/2026; python3 run.py"), "python3 run.py", "leading var setup stripped for fallback display")
	equal(P.display_command("rm -rf '/src/app/.tmp'", "/src/app"), "rm -rf '.tmp'", "session root shortened inside raw commands")
	-- Claude Bash description + click-to-peek raw command + plumbing filtering.
	local sh = P.new_state("claude")
	P.record(sh, use("b_ren", "Bash", { command = 'rex session rename "$REX_SESSION" foo', description = "Name session" }))
	P.record(sh, result("b_ren", "ok"))
	P.record(sh, use("b_rd", "Read", { file_path = "/Users/u/.claude/projects/p/s/tool-results/abc123.txt" }))
	P.record(sh, result("b_rd", "ok"))
	P.record(sh, use("b_desc", "Bash", { command = "d=~/out; python3 summarize.py", description = "Summarise hot threads" }))
	P.record(sh, result("b_desc", "ok"))
	local sh_view = P.info_lines(sh, 64, { rows = 40 })
	local sh_plain = plain(sh_view)
	hasnt(sh_plain, "Name session", "rex session rename omitted from log")
	hasnt(sh_plain, "tool-results", "internal tool-results spill read omitted")
	has(sh_plain, "$ Summarise hot threads", "Bash description shown instead of raw command")
	hasnt(sh_plain, "python3 summarize.py", "raw command hidden until clicked")
	local sh_id
	for _, a in pairs(sh_view.actions) do
		if a.kind == "log_group" then sh_id = a.id end
	end
	equal(sh_id ~= nil, true, "described shell command has clickable peek action")
	local sh_open = plain(P.info_lines(sh, 64, { rows = 40, open_logs = { [sh_id] = true } }))
	has(sh_open, "$ d=~/out; python3 summarize.py", "clicking described shell command reveals raw command")
	-- Code mode (repl-mode) detection and main card header badge.
	P.record(sh, { type = "permission-mode", permissionMode = "auto" })
	P.record(sh, { type = "repl-mode", replMode = true })
	equal(sh.code_mode, true, "repl-mode true sets code_mode")
	has(plain(P.info_lines(sh, 64, { rows = 40 })), "code · ○ idle", "code mode badge shown before status indicator")
	P.record(sh, { type = "repl-mode", replMode = false })
	equal(sh.code_mode, false, "repl-mode false clears code_mode")
	hasnt(plain(P.info_lines(sh, 64, { rows = 40 })), "code · ○ idle", "code mode badge hidden when off")
	local rich = P.new_state("codex")
	rich.log = {
		{ at = t0, who = "main", text = "› check codex" },
		{ at = t0 + 1, who = "main", text = "read skills/SKILL.md", kind = "explore" },
		{ at = t0 + 2, who = "main", text = "read src/a.lua", kind = "explore" },
		{ at = t0 + 3, who = "main", text = "read src/b.lua", kind = "explore" },
		{ at = t0 + 4, who = "main", text = "which codex", kind = "cmd" },
		{ at = t0 + 5, who = "main", text = "developers.openai.com/codex/cli", kind = "web" },
		{ at = t0 + 6, who = "main", text = "atlassian·createJiraIssue", kind = "mcp" },
		{ at = t0 + 7, who = "main", text = "pytest -q", kind = "test_ok" },
	}
	local collapsed_view = P.info_lines(rich, 60, { rows = 40 })
	local collapsed_plain = plain(collapsed_view)
	has(collapsed_plain, "▸ read 3 files", "consecutive reads collapse into clickable summary")
	hasnt(collapsed_plain, "SKILL.md", "collapsed burst hides individual reads")
	has(collapsed_plain, "$ which codex", "command icon")
	has(collapsed_plain, "↗ developers.openai.com/codex/cli", "web open icon")
	has(collapsed_plain, "⬡ atlassian·createJiraIssue", "mcp tool icon")
	has(collapsed_plain, "✓ pytest -q", "passing test icon")
	local group_id
	for _, a in pairs(collapsed_view.actions) do
		if a.kind == "log_group" then
			group_id = a.id
		end
	end
	equal(group_id, 2, "collapsed exploration burst has clickable log_group action")
	local expanded_plain = plain(P.info_lines(rich, 60, { rows = 40, open_logs = { [group_id] = true } }))
	has(expanded_plain, "▾ read 3 files", "expanded exploration burst header")
	has(expanded_plain, "◦ read skills/SKILL.md", "expanded burst shows individual read items")
	has(expanded_plain, "◦ read src/b.lua", "expanded burst shows all items")
	-- Monotonic log IDs keep expanded burst IDs stable even when the 300-entry ring buffer trims.
	local ring = P.new_state()
	for k = 1, 298 do
		P.log(ring, "main", "cmd " .. k, "cmd")
	end
	P.log(ring, "main", "read a.lua", "explore")
	P.log(ring, "main", "read b.lua", "explore")
	local before_id
	for _, a in pairs(P.info_lines(ring, 60, { rows = 40 }).actions) do
		if a.kind == "log_group" then before_id = a.id end
	end
	P.log(ring, "main", "cmd 301", "cmd")
	local after_id
	for _, a in pairs(P.info_lines(ring, 60, { rows = 40 }).actions) do
		if a.kind == "log_group" then after_id = a.id end
	end
	equal(after_id, before_id, "log_group id stays stable after ring-buffer trim")
	-- Codex parsed_cmd read + web.search Extension + McpToolCall logging.
	local cx_log = P.new_state("codex")
	P.record(cx_log, { type = "event_msg", payload = { type = "item_completed", item = {
		type = "CommandExecution", command = { "/bin/zsh", "-lc", "cat /x/SKILL.md" },
		parsed_cmd = { { type = "read", name = "SKILL.md", path = "/x/SKILL.md" } },
		status = "completed", exit_code = 0,
	} } })
	P.record(cx_log, { type = "event_msg", payload = { type = "item_completed", item = {
		type = "CommandExecution", command = { "/bin/zsh", "-lc", "which codex" },
		status = "completed", exit_code = 0,
	} } })
	P.record(cx_log, { type = "event_msg", payload = { type = "item_completed", item = {
		type = "Extension", kind = "web.search", action = { type = "openPage", url = "https://developers.openai.com/codex/cli" },
	} } })
	local cx_log_plain = plain(P.info_lines(cx_log, 60, { rows = 40 }))
	has(cx_log_plain, "◦ read x/SKILL.md", "single codex read shows file directly without needing expand")
	has(cx_log_plain, "$ which codex", "codex shell command logged")
	has(cx_log_plain, "↗ developers.openai.com/codex/cli", "codex web.search openPage logged")
	-- Claude SendMessage: hide opaque hex agent IDs, prefer summary/message; keep readable names.
	local sm = P.new_state("claude")
	P.record(sm, use("sm1", "SendMessage", { to = "a788bf8a9b8107fe1", summary = "Follow-up config questions", message = "Long body" }))
	P.record(sm, result("sm1", "ok"))
	P.record(sm, use("sm2", "SendMessage", { to = "disco-search", message = "Keep dob only" }))
	P.record(sm, result("sm2", "ok"))
	local sm_plain = plain(P.info_lines(sm, 70, { rows = 40 }))
	has(sm_plain, "✦ msg · Follow-up config questions", "SendMessage uses summary instead of hex ID")
	hasnt(sm_plain, "a788bf8a9b8107fe1", "opaque hex agent ID hidden from log")
	has(sm_plain, "✦ msg · disco-search: Keep dob only", "named agent keeps name + message preview")

	-- The advisor's consults.
	local advised = P.new_state()
	advised.prompts[1] = { text = "start", seq = 1, at = "1970-01-01T00:00:00Z" }
	advised.consults = { { id = "s1", at = 100, done = 127 } }
	local advice = plain(P.info_lines(advised, 60, { now = 134 }))
	has(advice, "ADVISOR · on call", "the advisor box")
	has(advice, "consults 1", "consults")
	has(advice, "─╴♦╶─", "advisor diamond centered with tight half-cell breaks")
	has(advice, "last 7s ago · took 27s", "the last consult")
	hasnt(plain(P.info_lines(P.new_state(), 60)), "ADVISOR", "no box without consults")

	-- A subagent's or team member's own consults count too.
	local sub = P.new_agent("a-sub")
	local function sub_rec(t, content)
		P.agent_record(sub, { type = "assistant", timestamp = string.format("1970-01-01T00:00:%02dZ", t), message = { content = content } })
	end
	sub_rec(10, { { type = "server_tool_use", id = "srv1", name = "advisor", input = {} } })
	sub_rec(40, { { type = "advisor_tool_result", tool_use_id = "srv1", content = {} } })
	equal(#sub.consults, 1, "a subagent's consult")
	equal(sub.consults[1].done, 40, "and when its advice came")
	has(table.concat(sub.tools, " "), "advisor", "its tool list shows the consult")
	sub.finished = true
	local with_sub = plain(P.info_lines(advised, 60, { now = 134, agents = { sub } }))
	has(with_sub, "consults 2", "the agent's and the subagent's consults")
	has(with_sub, "◇", "a subagent's consult on the timeline")
	has(with_sub, "♦", "the agent's own")
	has(with_sub, "1 by subagents", "how many came from subagents")
	local only_sub = P.new_state()
	only_sub.prompts[1] = { text = "start", seq = 1, at = "1970-01-01T00:00:00Z" }
	has(plain(P.info_lines(only_sub, 60, { now = 134, agents = { sub } })), "ADVISOR · on call", "a box for subagents' consults alone")
	local stuck = P.new_agent("a-stuck")
	stuck.consults, stuck.finished, stuck.start, stuck.last = { { id = "x", at = 50 } }, true, 40, 60
	has(plain(P.info_lines(only_sub, 60, { now = 134, agents = { stuck } })), "ADVISOR · on call", "a finished subagent isn't consulting")

	local folds = dir .. "fold-test/"
	real.exec({ "mkdir", "-p", folds })
	local S = dofile(dir .. "settings.lua")
	local ok_fold, err_fold = pcall(function()
		equal(next(S.folded(folds)), nil, "nothing folded at first")
		S.set_auto_show(folds, false)
		S.set_folded(folds, "Tests", true)
		S.set_folded(folds, "Open", true)
		equal(S.folded(folds).Tests, true, "fold saved")
		S.set_folded(folds, "Tests", false)
		equal(S.folded(folds).Tests, nil, "unfold saved")
		equal(S.folded(folds).Open, true, "other folds kept")
		equal(S.auto_show(folds), false, "other settings kept")
	end)
	real.exec({ "rm", "-rf", folds })
	if not ok_fold then
		error(err_fold, 0)
	end
end)
if not ok2 then
	error(err2, 0)
end
do
	-- Background tasks: commands run without blocking, inside a task only.
	equal(P.run({ "/bin/echo", "hi" }).stdout, "hi\n", "a command outside a task blocks")
	local got, steps = nil, 0
	equal(P.spawn("echo", function() got = P.run({ "/bin/sh", "-c", "sleep 0.3; echo later" }) end), true, "a task starts")
	equal(P.spawn("echo", function() end), false, "one task a name")
	local start, longest = os.clock(), 0
	repeat
		local t = os.clock()
		local ended = P.step_tasks()
		longest = math.max(longest, os.clock() - t)
		steps = steps + 1
		rex.sleep(0.05)
	until ended
	equal(longest < 0.05, true, "a step doesn't wait for the command")
	equal(got and got.stdout, "later\n", "the command's result, once it ends")
	equal(steps > 2, true, "stepped while the command ran")
	local slow = "unset"
	P.spawn("slow", function() slow = P.run({ "/bin/sleep", "5" }, 0.2) end)
	start = os.clock()
	while not P.step_tasks() do rex.sleep(0.05) end
	equal(slow, nil, "a command that runs too long is stopped")
	equal(os.clock() - start < 1, true, "and doesn't hold the task")
	local work = 0
	P.spawn("work", function() for _ = 1, 3 do work = work + 1; coroutine.yield() end end)
	P.step_tasks()
	equal(work, 3, "a task that only works runs on within a step")
	local inner = {}
	P.spawn("outer", function()
		for i = 1, 20 do
			P.spawn("inner " .. i, function() inner[#inner + 1] = i end)
		end
		-- Rex cancels the inner tasks once this one ends.
		while #inner < 20 do
			coroutine.yield("wait")
		end
	end)
	P.spawn("failing", function() error("broken task") end)
	local all_ended = {}
	for _ = 1, 5 do
		local _, ended_names = P.step_tasks()
		for name in pairs(ended_names) do
			all_ended[name] = true
		end
	end
	equal(#inner == 20 and all_ended.outer and all_ended["inner 20"] and all_ended.failing, true, "a task spawned by a task runs, and a failed task ends")
	has(P.panel.notice or "", "broken task", "the failed task's error is the notice")
	equal(P.spawn("inner 1", function() end), true, "an ended task's name is free again")
	P.step_tasks()
	P.panel.notice = nil
end

do
	-- Codex: a rollout read through its parser into the same state.
	local at = "2026-11-18T04:19:39.000Z"
	local function ev(t, payload)
		payload.type = t
		return { timestamp = at, type = "event_msg", payload = payload }
	end
	local function item(it)
		return ev("item_completed", { item = it })
	end
	local function text(t)
		return { { type = "Text", text = t } }
	end
	local rollout = {
		{ timestamp = at, type = "session_meta", payload = { cwd = "/src/app", git = { branch = "feature" } } },
		{ timestamp = at, type = "turn_context", payload = { cwd = "/src/app", model = "gpt-test", effort = "high", approval_policy = "on-request", sandbox_policy = { type = "workspace-write" } } },
		ev("task_started", {}),
		item({ type = "UserMessage", content = { { type = "text", text = "Fix the parser" } } }),
		item({ type = "AgentMessage", content = text("Looking."), phase = "commentary" }),
		item({ type = "CommandExecution", command = { "/bin/zsh", "-lc", "cd /src/app && pytest -q tests" }, status = "failed", exit_code = 1, aggregated_output = "1 failed\nmore" }),
		item({ type = "CommandExecution", command = { "/bin/zsh", "-lc", "ls" }, status = "completed", exit_code = 0, aggregated_output = "" }),
		item({ type = "FileChange", status = "completed", changes = {
			["/src/app/a.lua"] = { type = "update", unified_diff = "@@ -1,2 +1,2 @@\n x\n-old\n+new\n\n@@ -10 +10,2 @@\n y\n+z\n" },
			["/src/app/b.lua"] = { type = "add", content = "one\ntwo\n" },
			["/src/app/c.lua"] = { type = "delete", content = "gone\n" },
		} }),
		item({ type = "SubAgentActivity", kind = "started", agent_path = "/root/review_parser", agent_thread_id = "t2" }),
		item({ type = "McpToolCall", server = "linear", tool = "get_issue", status = "failed" }),
		item({ type = "ContextCompaction" }),
		ev("token_count", {
			info = { last_token_usage = { input_tokens = 50000 }, model_context_window = 200000 },
			rate_limits = { primary = { used_percent = 40, window_minutes = 300, resets_at = 2000 }, secondary = { used_percent = 10, window_minutes = 10080 } },
		}),
		item({ type = "AgentMessage", content = text("Fixed it. See https://example.com/pr/1"), phase = "final_answer" }),
		ev("task_complete", { duration_ms = 65000 }),
	}
	local lines = {}
	for i, r in ipairs(rollout) do
		lines[i] = rex.json.encode(r)
	end
	-- Records Codex writes with these keys first: a usage record counts as a
	-- request, and raw model items and reasoning aren't read.
	lines[#lines + 1] = '{"timestamp":"' .. at .. '","ordinal":40,"type":"token_usage_record","payload":{}}'
	lines[#lines + 1] = '{"timestamp":"' .. at .. '","ordinal":41,"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"SHOULD NOT APPEAR"}]}}'
	lines[#lines + 1] = '{"timestamp":"' .. at .. '","ordinal":42,"type":"event_msg","payload":{"type":"item_completed","item":{"type":"Reasoning"}}}'
	local cx = P.new_state("codex")
	local all = table.concat(lines, "\n") .. "\n"
	P.feed(cx, all:sub(1, 300))
	P.feed(cx, all:sub(301))

	equal(cx.model, "gpt-test", "codex model")
	equal(cx.effort, "high", "codex effort")
	equal(cx.mode, "on-request · workspace-write", "codex approval and sandbox")
	equal(cx.branch, "feature", "codex branch")
	equal(cx.root, "/src/app", "codex directory")
	equal(#cx.prompts, 1, "codex prompts")
	equal(cx.prompts[1].text, "Fix the parser", "codex prompt")
	equal(#cx.responses, 1, "one response per turn")
	equal(cx.responses[1].text, "Fixed it. See https://example.com/pr/1", "the last message is the response")
	equal(cx.requests, 1, "usage records count requests")
	equal(cx.compactions, 1, "codex compactions")
	local written
	for _, e in ipairs(cx.log) do
		written = written or (e.text == "Write → b.lua")
	end
	equal(written, true, "a new codex file logs as a write")
	equal(cx.claude_ms, 65000, "codex working time")
	equal(P.running(cx), false, "idle after the turn completes")
	equal(cx.context, 50000, "codex context")
	equal(cx.status.window, 200000, "codex context window")
	equal(cx.status.limits[1].label, "5h", "primary limit")
	equal(cx.status.limits[1].used, 40, "primary limit used")
	equal(cx.status.limits[2].label, "7d", "secondary limit")
	equal(#cx.tests, 1, "codex test command")
	equal(cx.tests[1].ok, false, "failed test run")
	equal(cx.failures[1].error, "exit 1: 1 failed", "failure's first line")
	equal(cx.turn.edits, 3, "codex edits")
	equal(cx.turn.errors, 2, "codex errors: a command and an MCP call")
	equal(cx.turn.agents, 1, "codex subagents started")

	local turn = P.turn_data(cx, cx.root)
	local marks = {}
	for _, r in ipairs(turn.groups[1].rows) do
		marks[r.path] = r.mark
	end
	equal(marks["a.lua"], "M", "updated file")
	equal(marks["b.lua"], "A", "added file")
	equal(marks["c.lua"], "D", "deleted file")
	equal(turn.added, 4, "codex lines added")
	equal(turn.removed, 2, "codex lines removed")
	local patch = P.turn_patch(cx, "/src/app/a.lua", "a.lua")
	has(patch, "@@ -1,2 +1,2 @@\n x\n-old\n+new\n@@ -10,1 +10,2 @@\n y\n+z", "hunks without the blank line between them")

	local info = plain(P.info_lines(cx, 70, { now = 1000, agent_name = "Codex", session_name = "Parser fix" }))
	has(info, "gpt-test · main", "codex main box")
	has(info, "Parser fix", "session name without an AI title")
	has(info, "ctx", "codex context shown")
	has(info, "5h", "codex limits shown")
	has(info, "1m", "codex working time")
	hasnt(info, "SHOULD NOT APPEAR", "raw model items skipped")
	has(plain(P.info_lines(P.new_state("codex"), 60, { agent_name = "Codex" })), "Nothing from Codex yet.", "empty codex session")
	-- The session's limits win over the transcript's; its window comes from the transcript.
	local fresh = plain(P.info_lines(cx, 70, { now = 1000, agent_name = "Codex", status = { limits = { { label = "7d", used = 99, resets_at = 5000 } } } }))
	has(fresh, "99%", "account limits from the session")
	has(fresh, "25%", "context window from the transcript")

	local started = P.new_state("codex")
	P.feed(started, rex.json.encode(ev("task_started", {})) .. "\n")
	equal(P.running(started), true, "a turn without a prompt still runs")
	equal(cx.subagent_status.t2, "started", "a subagent's latest activity")
	P.record(started, item({ type = "SubAgentActivity", kind = "completed", agent_thread_id = "t2" }))
	equal(started.subagent_status.t2, "completed", "a finished subagent")

	local declined = P.new_state("codex")
	P.record(declined, item({ type = "CommandExecution", command = { "pytest" }, status = "declined" }))
	equal(#declined.tests, 0, "a command that didn't run isn't a test run")
	equal(declined.turn.errors, 0, "nor an error")
	P.record(declined, item({ type = "CommandExecution", command = { "false" }, status = "failed" }))
	equal(declined.failures[1].error, "status failed", "a failure without an exit code")

	local cp = P.parsers.codex
	equal(cp.command_text({ "/bin/zsh", "-lc", "echo hi" }), "echo hi", "a shell's script")
	equal(cp.command_text({ "git", "status" }), "git status", "plain arguments")

	local a = P.new_agent("t2", "codex")
	for _, r in ipairs({
		item({ type = "CommandExecution", command = { "/bin/zsh", "-lc", "rg parser" }, status = "completed", exit_code = 0 }),
		item({ type = "FileChange", status = "completed", changes = { ["/src/app/a.lua"] = { type = "update", unified_diff = "" } } }),
		ev("token_count", { info = { last_token_usage = { input_tokens = 1234 } } }),
		item({ type = "AgentMessage", content = text("Looks right.") }),
	}) do
		P.agent_record(a, r, cx.gate)
	end
	equal(a.steps, 2, "codex subagent steps")
	equal(a.context, 1234, "codex subagent context")
	equal(a.answer, "Looks right.", "codex subagent answer")
	has(plain(a.tools), "Shell", "codex subagent's tool calls")
	equal(cx.gate.total, 0, "codex logs no permission checks")
end
-- The date and time at the top of Session.
do
	local at = os.time({ year = 2026, month = 11, day = 22, hour = 18, min = 4 })
	local time, date = P.date_time(at)
	equal(time .. " " .. date, "18:04 Sun · 22 Nov 2026", "the time and the date")
	local top = plain({ P.info_lines(P.new_state(), 60, { now = at })[1] })
	equal(top, "◷ 18:04  Sun · 22 Nov 2026", "on the first line")
end
-- agy: an Antigravity CLI transcript read through its parser.
do
	local function step(t, fields)
		fields.type, fields.created_at, fields.status = t, fields.created_at or "2026-11-22T16:40:15Z", fields.status or "DONE"
		return fields
	end
	local lines = {
		step("USER_INPUT", { source = "USER_EXPLICIT", content = "<USER_REQUEST>\nFix the parser\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nnow\n</ADDITIONAL_METADATA>" }),
		step("PLANNER_RESPONSE", { source = "MODEL", model = "gemini-test", input_tokens = 900, cache_read_tokens = 100, tool_calls = {
			{ name = "run_command", args = { CommandLine = "pytest -q" } },
			{ name = "run_command", args = { CommandLine = "make lint" } },
			{ name = "write_to_file", args = { TargetFile = "/src/app/new.lua", CodeContent = "one\ntwo\n" } },
			{ name = "replace_file_content", args = { TargetFile = "/src/app/a.lua", ReplacementChunks = { { TargetContent = "old", ReplacementContent = "new" } } } },
		} }),
		step("GENERIC", { source = "MODEL", content = "Created At: x\nThe command exited with code 0.\nOutput: 3 passed" }),
		step("GENERIC", { source = "MODEL", content = "Created At: x\nThe command exited with code 2.\nOutput: lint failed" }),
		step("GENERIC", { source = "MODEL", content = "Created file" }),
		step("GENERIC", { source = "MODEL", content = "Edited file" }),
		step("PLANNER_RESPONSE", { source = "MODEL", model = "gemini-test", input_tokens = 1200, created_at = "2026-11-22T16:41:15Z",
			tool_calls = { { name = "ask_question", args = { questions = { { question = "Keep the old API?", options = { "yes", "no" } } } } } } }),
	}
	local ax = P.new_state("agy")
	ax.root = "/src/app"
	for _, r in ipairs(lines) do
		P.record(ax, r)
	end
	equal(ax.prompts[1].text, "Fix the parser", "the prompt without agy's markup")
	equal(ax.model, "gemini-test", "agy model")
	equal(ax.context, 1200, "agy context")
	equal(ax.requests, 2, "agy requests")
	equal(#ax.tests .. " " .. tostring(ax.tests[1].ok), "1 true", "a passing test run")
	equal(ax.failures[1].command, "make lint", "a failed command")
	equal(ax.turn.files["/src/app/new.lua"].created, true, "a written file")
	equal(ax.turn.files["/src/app/new.lua"].added, 2, "its lines")
	equal(ax.turn.files["/src/app/a.lua"].added .. " " .. ax.turn.files["/src/app/a.lua"].removed, "1 1", "a replacement")
	equal(ax.turn.edits, 2, "two edits")
	has(plain(P.info_lines(ax, 60, { now = os.time() })), "Keep the old API?", "the question waits in Open")
	equal(ax.turn.ms, 60000, "asking ends the turn")
	P.record(ax, step("USER_INPUT", { content = "<USER_REQUEST>yes</USER_REQUEST>" }))
	equal(next(ax.waiting), nil, "an answer ends the question")
	P.record(ax, step("PLANNER_RESPONSE", { model = "gemini-test", content = "Done. See https://example.com/pr/2" }))
	equal(ax.last_text.text, "Done. See https://example.com/pr/2", "the reply")
	-- CLI edit_file / write_file hunks, model effort, CHECKPOINT, subagents, workflows, and run_command without exit code.
	local ax2 = P.new_state("agy")
	ax2.root = "/src/app"
	P.record(ax2, step("USER_INPUT", { content = "<USER_REQUEST>Update files</USER_REQUEST>" }))
	P.record(ax2, step("CHECKPOINT", { content = "compacted" }))
	P.record(ax2, step("PLANNER_RESPONSE", { model = "gemini-4-neon-high", input_tokens = 200000, tool_calls = {
		{ name = "write_file", args = { Path = "/src/app/new.ts", Content = "a\nb\n" } },
		{ name = "edit_file", args = { Path = "/src/app/old.ts", Target = "old1\nold2", Replacement = "new1" } },
		{ name = "run_command", args = { CommandLine = "ls" } },
		{ name = "run_workflow", args = { Description = "Run vitest", Script = "bunx vitest run" } },
		{ name = "run_workflow", args = { Description = "Background build", Script = "vite build" } },
		{ name = "invoke_subagent", args = { Role = "Reviewer", TypeName = "self" } },
	} }))
	P.record(ax2, step("GENERIC", { status = "DONE", content = "Created file." }))
	P.record(ax2, step("GENERIC", { status = "DONE", content = "Edited file." }))
	P.record(ax2, step("GENERIC", { status = "ERROR", content = "no such directory" }))
	P.record(ax2, step("GENERIC", { status = "DONE", content = "3 passed" }))
	P.record(ax2, step("GENERIC", { status = "RUNNING", content = "Tool is running as a background task" }))
	P.record(ax2, step("GENERIC", { status = "DONE", content = '{"conversationId": "sub-1"}' }))
	equal(ax2.compactions, 1, "agy CHECKPOINT increments compactions")
	equal(ax2.effort, "high", "agy effort extracted from model ID")
	local td = P.turn_data(ax2, ax2.root)
	equal(td.added .. " " .. td.removed, "3 2", "agy edit_file and write_file hunks counted in Last Turn")
	equal(ax2.turn.agents, 1, "invoke_subagent increments turn.agents")
	equal(ax2.agy_roles["sub-1"], "Reviewer", "invoke_subagent role recorded by conversationId")
	equal(ax2.turn.errors, 1, "run_command ERROR without exit code counted; RUNNING workflow is not an error")
	equal(#ax2.tests .. " " .. tostring(ax2.tests[1].ok), "1 true", "run_workflow vitest recorded as passing test")
	local sub = P.new_agent("sub-1", "agy")
	P.agent_record(sub, step("PLANNER_RESPONSE", { input_tokens = 500, content = "Looks good", tool_calls = { { name = "read_file", args = { Path = "/src/app/a.ts" } } } }))
	equal(sub.steps .. " " .. sub.context .. " " .. sub.answer, "1 500 Looks good", "agy subagent transcript parsed")
	local cl_theme = P.new_state("claude")
	cl_theme.model = "claude-opus-5-5"
	local cl_info = table.concat(P.info_lines(cl_theme, 60, { now = os.time() }), "\n")
	has(cl_info, "38;2;201;100;66", "claude uses Anthropic Deep Clay truecolor gradient")
	has(cl_info, "38;2;106;155;204", "claude clock uses Anthropic Slate Blue")
	local agy_info = table.concat(P.info_lines(ax2, 60, { now = os.time(), model_label = "Gemini 4 Neon (High)", mode = "auto", status = { window = 1048576, limits = {} } }), "\n")
	has(agy_info, "38;2;66;133;244", "agy uses Google Blue truecolor gradient")
	has(agy_info, "38;2;52;168;83", "agy gradient reaches Google Green")
	has(plain({ agy_info }), "Gemini 4 Neon · main", "redundant effort suffix stripped from title")
	has(plain({ agy_info }), "auto", "statusline mode shown")
	local cx_theme = P.new_state("codex")
	cx_theme.model = "gpt-5-codex"
	local cx_info = table.concat(P.info_lines(cx_theme, 60, { now = os.time() }), "\n")
	has(cx_info, "38;2;59;130;246", "codex uses Cobalt Blue truecolor gradient")
end
-- Pi: a Pi session transcript read through its parser.
do
	local function msg(m, at)
		return { type = "message", timestamp = at or "2026-11-22T16:40:15Z", message = m }
	end
	local diff = "    ...\n  9 keep\n-10 old line\n+10 new line\n 11 after\n    ...\n 40 x\n+41 added\n    ..."
	local lines = {
		{ type = "session", cwd = "/src/pi", timestamp = "2026-11-22T16:40:00Z" },
		{ type = "thinking_level_change", thinkingLevel = "high" },
		msg({ role = "user", content = { { type = "text", text = "Tidy the code" } } }),
		msg({ role = "assistant", model = "claude-x", usage = { input = 10, cacheRead = 1000, cacheWrite = 90 }, stopReason = "toolUse", content = {
			{ type = "toolCall", id = "c1", name = "bash", arguments = { command = "npm test" } },
			{ type = "toolCall", id = "c2", name = "edit", arguments = { path = "a.ts", oldText = "old line", newText = "new line" } },
			{ type = "toolCall", id = "c3", name = "write", arguments = { path = "/src/pi/b.md", content = "one\ntwo\n" } },
			{ type = "toolCall", id = "c4", name = "bash", arguments = { command = "make lint" } },
		} }),
		msg({ role = "toolResult", toolCallId = "c1", toolName = "bash", isError = false, content = { { type = "text", text = "3 passed" } } }),
		msg({ role = "toolResult", toolCallId = "c2", toolName = "edit", isError = false, details = { diff = diff } }),
		msg({ role = "toolResult", toolCallId = "c3", toolName = "write", isError = false }),
		msg({ role = "toolResult", toolCallId = "c4", toolName = "bash", isError = true, content = { { type = "text", text = "lint failed" } } }),
		msg({ role = "assistant", model = "claude-x", stopReason = "toolUse", content = {
			{ type = "toolCall", id = "c5", name = "ask_user", arguments = { question = "Keep the old API?" } } } }, "2026-11-22T16:41:15Z"),
	}
	local px = P.new_state("pi")
	for _, r in ipairs(lines) do
		P.record(px, r)
	end
	equal(px.prompts[1].text, "Tidy the code", "pi prompt")
	equal(px.model .. " " .. px.effort .. " " .. px.context, "claude-x high 1100", "pi model, thinking level and context")
	equal(px.requests, 2, "pi requests")
	equal(px.failures[1].command, "make lint", "a failed pi command")
	local a = px.turn.files["/src/pi/a.ts"]
	equal(#a.hunks .. " " .. a.added .. " " .. a.removed, "2 2 1", "pi's diff as hunks")
	equal(a.hunks[1].oldStart .. " " .. a.hunks[1].newStart .. " " .. a.hunks[2].newStart, "9 9 40", "pi's line numbers")
	equal(px.turn.files["/src/pi/b.md"].created, true, "a written file")
	local pi_out = P.info_lines(px, 60, { now = os.time() })
	has(plain(pi_out), "Keep the old API?", "pi's question waits in Open")
	has(table.concat(pi_out, "\n"), P.themes.pi.accent, "pi uses its own palette")
	P.record(px, msg({ role = "user", content = { { type = "text", text = '<skill name="review" location="/x">body</skill>' } } }))
	equal(next(px.waiting), nil, "an answer ends the question")
	equal(px.prompts[#px.prompts].text, "/skill:review", "a skill by its name")
	P.record(px, msg({ role = "assistant", model = "claude-x", stopReason = "stop", content = { { type = "text", text = "Done." } } }))
	equal(px.last_text.text, "Done.", "pi reply")
end
-- OpenCode: the copy agents/opencode.lua writes, read through its parser.
do
	local patch = "--- a/a.go\n+++ b/a.go\n@@ -3,2 +3,2 @@\n keep\n-old\n+new\n"
	local lines = {
		{ type = "user", seq = 1, data = { text = "Fix it", time = { created = 1763829615000 } }, parts = {} },
		{ type = "assistant", seq = 2, data = { model = { id = "big", variant = "high" }, tokens = { input = 50, cache = { read = 950, write = 0 } },
			time = { created = 1763829616000, completed = 1763829620000 } }, parts = {
			{ type = "tool", id = "t1", name = "shell", state = { status = "completed", input = { command = "go test ./..." }, metadata = { exit = 0 } } },
			{ type = "tool", id = "t2", name = "shell", state = { status = "completed", input = { command = "go vet" }, metadata = { exit = 1 } } },
			{ type = "tool", id = "t3", name = "edit", state = { status = "completed", input = { path = "/src/oc/a.go" },
				metadata = { files = { { file = "/src/oc/a.go", patch = patch, status = "modified" } } } } },
			{ type = "tool", id = "t4", name = "write", state = { status = "completed", input = { path = "/src/oc/n.md", content = "x\ny\n" } } },
		} },
		{ type = "question", seq = 2, id = "q1", data = { id = "q1", name = "question", state = { status = "running", input = { questions = { { question = "Colour?" } } } } } },
	}
	local ox = P.new_state("opencode")
	for _, r in ipairs(lines) do
		P.record(ox, r)
	end
	equal(ox.prompts[1].text, "Fix it", "opencode prompt")
	equal(ox.model .. " " .. ox.effort .. " " .. ox.context, "big high 1000", "opencode model, variant and context")
	equal(ox.failures[1].command, "go vet", "a failed opencode command")
	local f = ox.turn.files["/src/oc/a.go"]
	equal(f.added .. " " .. f.removed, "1 1", "opencode's patch as hunks")
	equal(ox.turn.files["/src/oc/n.md"].created, true, "a written file")
	local oc_out = P.info_lines(ox, 60, { now = os.time() })
	has(plain(oc_out), "Colour?", "opencode's question waits in Open")
	has(table.concat(oc_out, "\n"), P.themes.opencode.accent, "opencode uses its own palette")
	P.record(ox, { type = "user", seq = 3, data = { text = "blue" }, parts = {} })
	equal(next(ox.waiting), nil, "an answer ends the question")
	P.record(ox, { type = "assistant", seq = 4, data = { model = { id = "big" }, time = { created = 1, completed = 2 } },
		parts = { { type = "text", text = "Blue it is." } } })
	equal(ox.last_text.text, "Blue it is.", "opencode reply")
end
-- Cursor: the copy agents/cursor.lua writes, one AI-SDK message per line.
do
	local function call(id, name, args)
		return { type = "tool-call", toolCallId = id, toolName = name, args = args }
	end
	local function result(id, name, text)
		return { type = "tool-result", toolCallId = id, toolName = name, result = text }
	end
	local lines = {
		{ role = "system", content = "You are a coding agent." },
		{ role = "user", content = "<user_info>\nOS Version: darwin 1\n\nWorkspace Path: /src/cur\n\nShell: zsh\n</user_info>" },
		{ role = "user", content = { { type = "text", text = "<timestamp>Monday</timestamp>\n<user_query>\nFix the build\n</user_query>" } } },
		{ role = "assistant", content = {
			{ type = "reasoning", text = "thinking" },
			{ type = "text", text = "Looking." },
			call("c1", "Shell", { command = "make test", description = "Run tests" }),
			call("c2", "Shell", { command = "go vet ./...", description = "Vet" }),
			call("c3", "Read", { path = "src/a.go" }),
			call("c4", "Grep", { pattern = "TODO" }),
		} },
		{ role = "tool", content = {
			result("c1", "Shell", "Exit code: 0\n\nCommand output:\n\n```\nok\n```\n\nCommand completed in 5 ms."),
			result("c2", "Shell", "Exit code: 1\n\nCommand output:\n\n```\nvet: bad thing\nmore\n```\n\nCommand completed in 9 ms."),
			result("c3", "Read", "     1|package a"),
			result("c4", "Grep", "a.go:1"),
		} },
		{ role = "assistant", content = {
			call("c5", "StrReplace", { path = "/src/cur/a.go", old_string = "old", new_string = "new" }),
			call("c6", "Write", { path = "b.md", contents = "x\ny\n" }),
		} },
		{ role = "tool", content = { result("c5", "StrReplace", "ok"), result("c6", "Write", "ok") } },
		{ role = "assistant", content = { { type = "text", text = "Fixed the build." } } },
	}
	local cx = P.new_state("cursor")
	for _, r in ipairs(lines) do
		P.record(cx, r)
	end
	equal(#cx.prompts, 1, "cursor's preamble and system message aren't prompts")
	equal(cx.prompts[1].text, "Fix the build", "cursor prompt without <user_query>")
	equal(cx.root, "/src/cur", "cursor's workspace from the preamble")
	equal(cx.last_text.text, "Fixed the build.", "cursor reply")
	equal(cx.tests[1].command .. " " .. tostring(cx.tests[1].ok), "make test true", "a cursor shell command with its result")
	equal(cx.failures[1].command .. " | " .. cx.failures[1].error, "go vet ./... | vet: bad thing", "a failed cursor command")
	local cf = cx.turn.files["/src/cur/a.go"]
	equal(cf.added .. " " .. cf.removed, "1 1", "cursor's edit as hunks")
	equal(cx.turn.files["/src/cur/b.md"].created, true, "a written file, against the workspace")
	equal(cx.turn.edits, 2, "cursor edits")
	equal(next(cx.tools), nil, "every cursor call has its result")
	local cursor_log = {}
	for _, e in ipairs(cx.log) do
		cursor_log[#cursor_log + 1] = e.text
	end
	has(table.concat(cursor_log, "\n"), "read src/a.go", "cursor's read in the log")
	has(table.concat(cursor_log, "\n"), "grep TODO", "cursor's grep in the log")
	has(table.concat(cursor_log, "\n"), "Edit → a.go", "cursor's edit in the log")
	local cur_out = P.info_lines(cx, 60, { now = os.time() })
	has(table.concat(cur_out, "\n"), "38;2;13;148;136m", "cursor uses its own palette")
	has(plain(cur_out), "failed commands 1", "the cursor panel renders without timestamps")
	P.record(cx, { role = "user", content = "[Previous conversation summary]: earlier work" })
	equal(#cx.prompts .. " " .. cx.compactions, "1 1", "a summary is a compaction, not a prompt")
end
-- Cursor's times: a prompt's <timestamp> starts the turn, and a final answer
-- with the copy's rexAt ends it; without one the turn has no length.
do
	local C = P.parsers.cursor
	local asked = "<timestamp>Sunday, Dec 6, 2026, 9:33 PM (UTC+1)</timestamp>\n<user_query>\nrefresh\n</user_query>"
	local t0 = P.epoch("2026-12-06T20:33:00")
	equal(C.prompt_at(asked), t0, "a prompt's time, in UTC")
	equal(C.prompt_at("<timestamp>Monday, Jan 5, 2026, 12:05 AM (UTC-5)</timestamp>"), P.epoch("2026-01-05T05:05:00"), "midnight, west of UTC")
	equal(C.prompt_at("<timestamp>Monday</timestamp>"), nil, "an odd timestamp")
	local cx = P.new_state("cursor")
	P.record(cx, { role = "user", content = { { type = "text", text = asked } } })
	equal(cx.turn.at .. " " .. tostring(P.running(cx)), t0 .. " true", "the prompt starts a running turn")
	equal(cx.log[#cx.log].at, t0, "the prompt's time in the log")
	P.record(cx, { rexAt = t0 + 30, role = "assistant", content = {
		{ type = "text", text = "Checking." },
		{ type = "tool-call", toolCallId = "s1", toolName = "Shell", args = { command = "git status" } },
	} })
	equal(P.running(cx), true, "text with a tool call doesn't end the turn")
	P.record(cx, { rexAt = t0 + 60, role = "tool", content = { { type = "tool-result", toolCallId = "s1", toolName = "Shell", result = "Exit code: 0" } } })
	P.record(cx, { rexAt = t0 + 90, role = "assistant", content = { { type = "reasoning", text = "done" }, { type = "text", text = "Clean." } } })
	equal(tostring(P.running(cx)) .. " " .. cx.turn.ms .. " " .. cx.runs[1].ms, "false 90000 90000", "the answer ends the turn")
	P.record(cx, { role = "user", content = { { type = "text", text = asked:gsub("refresh", "again") } } })
	P.record(cx, { role = "assistant", content = "Again." })
	equal(tostring(P.running(cx)) .. " " .. tostring(cx.turn.ms) .. " " .. tostring(cx.runs[2].ms), "false nil nil", "an answer with no time: no length")

	local a = P.new_agent("child", "cursor")
	for _, r in ipairs({
		{ role = "user", content = { { type = "text", text = "<system_reminder>sub</system_reminder>" }, { type = "text", text = asked } } },
		{ rexAt = t0 + 20, role = "assistant", content = {
			{ type = "tool-call", toolCallId = "g", toolName = "Glob", args = { glob_pattern = "README*" } },
			{ type = "tool-call", toolCallId = "r", toolName = "Read", args = { path = "/src/a.lua" } },
		} },
		{ rexAt = t0 + 40, role = "assistant", content = { { type = "text", text = "All good." } } },
	}) do
		P.agent_record(a, r)
	end
	equal(a.start .. " " .. a.last .. " " .. a.steps, t0 .. " " .. (t0 + 40) .. " 2", "a subagent's times and steps")
	equal(a.answer, "All good.", "a subagent's answer")
	has(table.concat(a.tools, "\n"), "README*", "a subagent's glob")
	has(table.concat(a.tools, "\n"), "/src/a.lua", "a subagent's read")
end
-- A subagent copy that was rewritten is read again from the start.
do
	local path = os.tmpname()
	local function write(lines)
		local f = assert(io.open(path, "wb"))
		f:write(table.concat(lines, "\n"), "\n")
		f:close()
	end
	local step = '{"rexAt":100,"role":"assistant","content":[{"type":"text","text":"one"}]}'
	write({ step, step })
	local a = P.new_agent("kid", "cursor")
	a.type = "generalPurpose"
	P.read_agent(a, path)
	equal(a.steps, 2, "both steps read")
	local long = step:gsub("one", string.rep("x", 200))
	write({ long })
	P.read_agent(a, path)
	equal(a.steps .. " " .. #a.answer .. " " .. a.type, "1 200 generalPurpose", "a rewritten copy read again, its type kept")
	write({ step })
	P.read_agent(a, path)
	equal(a.steps, 1, "a shorter copy read again")
	os.remove(path)
end
-- The Tasks tab, on made-up tasks, with its state file beside the throwaway
-- settings.json. No provider runs: the writes stay queued.
do
	local tab = P.plugins.Tasks.tab
	local lib, state = tab.lib, tab.state
	local state_file = panel_base .. "tasks_state.json"
	local spawn, run = P.spawn, P.run
	P.spawn, P.run = function() return true end, function() end
	local function strip(s)
		return (s:gsub("\27%[[%d;?]*%a", ""))
	end
	local function write_state(s)
		local f = assert(io.open(state_file, "wb"))
		f:write(rex.json.encode(s))
		f:close()
		tab.activate()
	end
	equal(P.panel.hidden_tabs.Tasks, true, "Tasks is hidden by default")
	equal(P.panel.hidden_tabs.Reminders, true, "Reminders is hidden by default")
	write_state({ provider = "google" })

	local today = "2026-11-21"
	state.clock = today

	-- Titles and typed values.
	local p = lib.parse_title("A. Write the report (1h30)")
	equal(p.rating, "A", "rating prefix")
	equal(p.name, "Write the report", "name without prefix and estimate")
	equal(p.estimate, 90, "estimate suffix")
	equal(lib.parse_title("Taxes (2025)").estimate, nil, "a year is not an estimate")
	equal(lib.parse_title("Taxes (2025)").name, "Taxes (2025)", "a year stays in the name")
	equal(lib.parse_title("C. Walk (30m)").estimate, 30, "minutes suffix")
	equal(lib.compose_title("B", "Walk", 120), "B. Walk (2h)", "title from parts")
	equal(lib.compose_title(nil, "Walk", nil), "Walk", "title without rating and estimate")
	equal(lib.normal_title("A. Swim (1h)"), "swim", "normal title")
	equal(lib.parse_title("Call \226\128\170123 4567\226\128\172").name, "Call 123 4567", "directional marks removed")
	equal(lib.parse_estimate("1h30"), 90, "1h30")
	equal(lib.parse_estimate("1.5h"), 90, "1.5h")
	equal(lib.parse_estimate("45"), 45, "bare minutes")
	equal(lib.parse_estimate("0m"), nil, "zero")
	equal(lib.parse_estimate("soon"), nil, "not an estimate")
	equal(lib.format_minutes(85), "1h25", "1h25")
	equal(lib.format_minutes(120), "2h", "2h")
	equal(lib.parse_date("mon", today), "2026-11-23", "next Monday")
	equal(lib.parse_date("saturday", today), "2026-11-28", "same weekday is next week")
	equal(lib.parse_date("tomorrow", today), "2026-11-22", "tomorrow")
	equal(lib.parse_date("+10", today), "2026-12-01", "plus days across a month")
	equal(lib.parse_date("2026-12-01", today), "2026-12-01", "ISO date")
	equal(lib.parse_date("2026-02-30", today), nil, "impossible date")
	equal(lib.parse_date("", today), "", "empty clears")
	equal(lib.parse_date("soon", today), nil, "not a date")
	local title, due = lib.parse_entry("A. Call the bank (20m) fri", today)
	equal(title, "A. Call the bank (20m)", "entry title")
	equal(due, "2026-11-27", "entry date")
	title, due = lib.parse_entry("Friday", today)
	equal(title, "Friday", "a one-word entry keeps its word")
	equal(due, nil, "a one-word entry has no date")
	equal(lib.due_label("2026-11-19", today), "2d past", "past due label")
	equal(lib.due_label("2026-11-23", today), "Mon 23", "weekday label")
	equal(lib.due_label("2026-12-10", today), "10 Dec", "far label")

	-- A made-up list: Swim was completed once and is open again, and Piano
	-- practice was completed twice.
	local function fixture()
		return { {
			id = "L", title = "To Do",
			tasks = {
				{ id = "swim", title = "A. Swim", due = "2026-11-23" },
				{ id = "piano", title = "A. Piano practice", due = "2026-11-21" },
				{ id = "reply", title = "A. Reply to the landlord", due = "2026-11-19" },
				{ id = "report", title = "A. Write the report", due = "2026-11-12" },
				{ id = "photos", title = "B. Sort the photos", due = "2026-12-10" },
				{ id = "course", title = "B. Sign up for a course", due = "" },
				{ id = "refund", title = "C. Ask for a refund", due = "2026-11-30" },
				{ id = "site", title = "A. Build the club website", due = "2026-11-10" },
				{ id = "move", title = "B. Plan the move", due = "2026-12-01" },
				{ id = "s0", title = "Swim", due = "2026-11-18", status = "completed", completed = "2026-11-18" },
				{ id = "j1", title = "A. Piano practice (10m)", due = "2026-11-20", status = "completed", completed = "2026-11-20" },
				{ id = "j2", title = "A. Piano practice", due = "2026-11-19", status = "completed", completed = "2026-11-19" },
				{ id = "dentist", title = "A. Go to the dentist", status = "completed", completed = "2026-11-21" },
				{ id = "old", title = "B. Old thing", notes = "Dropped in review", status = "completed", completed = "2026-11-21" },
			},
		} }
	end

	local m = lib.model(fixture(), today, {})
	equal(m.by.swim.recurring, true, "completed once and open again is recurring")
	equal(m.by.piano.recurring, true, "completed twice is recurring")
	equal(m.by.reply.recurring, false, "one-off task")
	equal(#m.done, 1, "done today leaves out dropped tasks")
	local today_items = lib.today_items(m)
	equal(#today_items, 4, "four tasks due by today")
	equal(lib.next_item(m).id, "piano", "Next: first A task due by today in the provider's order")
	equal(m.by.report.late, 9, "days past due")
	equal(lib.load(m, today_items, 5), 15 + 3 * 72, "today load: recurring 15m, one-off 72m each")
	equal(lib.load(m, lib.a_items(m), 3), 360, "A load leaves out recurring tasks")
	local items = lib.attention(m, true, {})
	equal(#items, 3, "review, and two slipping A tasks")
	equal(items[1].text, "Daily review due · press v", "review prompt first")
	equal(items[2].id, "report", "slipping task in A, then the provider's order")
	equal(#lib.attention(m, false, { review = today, ["slip report"] = today }), 1, "snoozed items left out")
	equal(#lib.late_items(m), 3, "review walks the late one-off tasks")
	equal(lib.late_items(m)[1].id, "reply", "late tasks in the provider's order within A")

	-- History without the Piano practice completions: Swim completed once under
	-- an older title and open again, Piano practice never completed.
	do
		local lists = fixture()
		local kept = {}
		for _, t in ipairs(lists[1].tasks) do
			if t.id ~= "j1" and t.id ~= "j2" then
				kept[#kept + 1] = t
			end
		end
		lists[1].tasks = kept
		local real = lib.model(lists, today, {})
		equal(real.by.swim.recurring, true, "Swim: completed once and open again")
		equal(real.by.piano.recurring, false, "Piano practice: no completions, not detected")
	end

	-- A provider that knows recurrence marks the task itself.
	do
		local lists = fixture()
		lists[1].tasks[5].recurring = true
		equal(lib.model(lists, today, {}).by.photos.recurring, true, "recurring from the provider")
	end

	-- Steps: Next shows the first open step; estimates come from the steps.
	local lists = fixture()
	table.insert(lists[1].tasks, 9, { id = "s1", title = "Run the build (40m)", parent = "site" })
	table.insert(lists[1].tasks, 10, { id = "s2", title = "Fix login crash (2h)", parent = "site" })
	lists[1].tasks[2].due = "2026-11-22"
	lists[1].tasks[3].due = "2026-11-22"
	lists[1].tasks[4].due = "2026-11-22"
	m = lib.model(lists, today, {})
	local step, parent = lib.next_item(m)
	equal(step.id, "s1", "Next is the first open step")
	equal(parent.id, "site", "with its task")
	equal(lib.remaining(m, m.by.site), 160, "remaining from step estimates")
	equal(lib.too_large(m, m.by.site), false, "a task with steps is not too large")

	-- Overload by estimates.
	lists = fixture()
	lists[1].tasks[3].title = "A. Reply to the landlord (5h)"
	lists[1].tasks[4].title = "A. Write the report (2h)"
	m = lib.model(lists, today, {})
	local keys = {}
	for _, it in ipairs(lib.attention(m, false, {})) do
		keys[#keys + 1] = it.key
	end
	equal(table.concat(keys, ","), "slip report,slip site,today load,A load,split reply", "overload and split by estimates")

	-- Size and the actions offered.
	do
		local lists = fixture()
		lists[1].tasks[3].title = "A. Reply to the landlord (2h30)"
		lists[1].tasks[4].title = "A. Write the report (2h)"
		local sized = lib.model(lists, today, {})
		equal(lib.too_large(sized, sized.by.reply), true, "more than 2h is too large")
		equal(lib.too_large(sized, sized.by.report), false, "2h is not too large")
		local function keys_of(it)
			local out = {}
			for _, a in ipairs(lib.actions(sized, it)) do
				out[#out + 1] = a[1]
			end
			return table.concat(out)
		end
		equal(keys_of(sized.by.reply), "sdx", "a large task: split, new date, done")
		equal(keys_of(sized.by.report), "tdx", "a late task: today, new date, done")
		equal(keys_of(sized.by.course), "ex", "a task without estimate: estimate, done")
		equal(keys_of(sized.by.piano), "x", "a recurring task due today: done")
	end

	-- Streak.
	equal(lib.finish_review({ last = "2026-11-20", streak = 4 }, today).streak, 5, "streak grows after yesterday")
	equal(lib.finish_review({ last = "2026-11-18", streak = 4 }, today).streak, 1, "streak restarts after a gap")
	equal(lib.streak({ last = "2026-11-19", streak = 4 }, today), 0, "streak shown as 0 after a missed day")

	-- Drawing: no line wider than the pane, at 34, 40, 48 and 80 columns.
	state.lists = fixture()
	state.key_day = today
	local function check_view(view, cols)
		state.view = view
		local v = tab.view(cols)
		for _, group in ipairs({ v.pinned or {}, v.lines }) do
			for i, l in ipairs(group) do
				if P.width(l) > cols then
					equal(P.width(l), cols, view .. " line " .. i .. " at " .. cols .. " columns: " .. strip(l))
				end
			end
		end
		return v
	end
	for _, cols in ipairs({ 34, 40, 48, 80 }) do
		for _, view in ipairs({ "now", "today", "all" }) do
			check_view(view, cols)
		end
	end
	local text = {}
	for _, l in ipairs(check_view("now", 47).lines) do
		text[#text + 1] = strip(l)
	end
	text = table.concat(text, "\n")
	equal(text:find("Piano practice ↻", 1, true) ~= nil, true, "recurring mark")
	equal(text:find("Daily review due · press v", 1, true) ~= nil, true, "review prompt shown after a key today")
	equal(text:find("1 of 5 done", 1, true) ~= nil, true, "progress counts done today")

	-- A long name is cut with an ellipsis, and shown whole while selected.
	state.lists = fixture()
	for _, t in ipairs(state.lists[1].tasks) do
		if t.id == "reply" then
			t.title = "A. Reply to the landlord about the broken boiler and the heating bill zebra"
		end
	end
	state.selected = "piano"
	local cut = check_view("all", 40)
	local cut_text = strip(table.concat(cut.lines, "\n"))
	hasnt(cut_text, "zebra", "an unselected long name is cut")
	has(cut_text, "…", "the cut name ends with an ellipsis")
	equal(cut.selected_last, cut.selected, "a selected short name takes one line")
	state.selected = "reply"
	local whole = check_view("all", 40)
	has(strip(table.concat(whole.lines, "\n")), "zebra", "the selected name is shown whole")
	equal(whole.selected_last > whole.selected, true, "the selected name takes several lines")
	equal(whole.actions[whole.selected_last].ranges[1].action.id, "reply", "a click on a wrapped line selects the task")

	-- A prompt to Claude today shows the review prompt without a key in the tab.
	state.lists, state.key_day = fixture(), nil
	P.panel.state = P.new_state()
	equal(tab.badge(), "4!", "badge alerts for the slipping tasks")
	equal(#lib.attention(lib.model(state.lists, today, {}), false, {}), 2, "no review prompt before activity")
	state.view = "now"
	local before = table.concat(tab.view(47).lines, "\n")
	equal(before:find("Daily review due", 1, true), nil, "no prompt without activity")
	P.feed(P.panel.state, rex.json.encode({ type = "user", timestamp = "2026-11-21T12:00:00.000Z", message = { content = "Check the build" } }) .. "\n")
	local after = table.concat(tab.view(47).lines, "\n")
	equal(after:find("Daily review due · press v", 1, true) ~= nil, true, "prompt after a prompt to Claude today")
	state.key_day = today

	-- The A stage: three one-off A tasks of 2h30 exceed a day; B moves one out.
	state.lists = fixture()
	for _, t in ipairs(state.lists[1].tasks) do
		if t.id == "reply" or t.id == "report" or t.id == "site" or t.id == "piano" then
			t.title = t.title .. " (2h30)"
		end
	end
	tab.key("v")
	tab.key("a")
	equal(state.input.advance, false, "adding a task does not decide the review's task")
	tab.key("escape")
	equal(state.review.index, 1, "escape from add keeps the review's task")
	tab.key("s")
	tab.key("\r")
	equal(state.review.index, 1, "an empty steps prompt keeps the review's task")
	tab.key("]")
	tab.key("]")
	tab.key("]")
	equal(state.review.stage, "limit", "A work over a day opens the A stage")
	for _, cols in ipairs({ 40, 80 }) do
		check_view("review", cols)
	end
	local first = state.selected
	tab.key("B")
	equal(lib.model(state.lists, today, {}).by[first].rating, "B", "B re-rates in the A stage")
	equal(state.review.stage, "limit", "re-rating stays in the A stage")
	tab.key("\r")
	equal(state.review.stage, "today", "Enter continues to today")
	tab.key("escape")
	equal(state.review, nil, "escape leaves the review")

	-- The Now view selects the Next task; Enter on Attention selects its task;
	-- ? shows all keys.
	state.lists, state.view, state.review, state.selected, state.attention = fixture(), "now", nil, nil, 1
	local shown = strip(table.concat(tab.view(80).lines, "\n"))
	equal(state.selected, "piano", "Now selects the Next task")
	equal(shown:find("Piano practice:  x done", 1, true) ~= nil, true, "footer shows the selected task's actions")
	equal(shown:find("A B C rate", 1, true), nil, "no list of every key in the Now view")
	tab.key("z")
	tab.key("\r")
	equal(state.selected, "report", "Enter selects the Attention item's task")
	has(shown, "z hide until tomorrow · ] next", "the review prompt's keys")
	has(shown, "? keys", "the footer names the key list")
	has(strip(table.concat(tab.view(80).lines, "\n")), "z hide until tomorrow · ] next · Enter go to task", "a warning's keys")
	tab.key("?")
	local keys_now = strip(table.concat(tab.view(80).lines, "\n"))
	for _, part in ipairs({ "Task", "x      mark the task done", "Warnings", "z      hide this warning until tomorrow",
		"Enter  go to the task it is about", "Views", "V      switch between Now, Today and All" }) do
		has(keys_now, part, "the key list in the Now view")
	end
	hasnt(keys_now, "skip to the next task", "no review keys outside the review")
	for _, cols in ipairs({ 34, 48 }) do
		check_view("now", cols)
	end
	state.view = "now"
	tab.key("escape")
	equal(state.help, false, "Esc closes the key list")
	state.view = "all"
	tab.key("?")
	hasnt(strip(table.concat(tab.view(80).lines, "\n")), "Warnings", "no warning keys where no warning shows")
	tab.key("?")

	-- A key that does nothing on the screen shown says so.
	equal(tab.key("z"), true, "z in the All view is answered")
	has(strip(table.concat(tab.view(80).pinned, "\n")), "z hides warnings; use d to move a task to a later date.", "z explains itself")
	tab.key("j")
	equal(state.key_notice, nil, "the next key clears the notice")
	tab.key("y")
	has(state.key_notice, "there is none here", "y without a report")
	state.view = "now"

	-- Review keys, without running the client: the writes stay queued.
	state.lists = fixture()
	state.view = "now"
	tab.key("v")
	equal(state.view, "review", "v starts the review")
	equal(state.review.stage, "late", "late tasks first")
	for _, cols in ipairs({ 34, 40, 48, 80 }) do
		check_view("review", cols)
	end
	tab.key("t")
	equal(state.review.index, 2, "t plans the task for today and moves on")
	equal(lib.model(state.lists, today, {}).by.reply.due, today, "planned for today at once")
	tab.key("-")
	equal(state.review.confirm, true, "drop asks first")
	tab.key("n")
	equal(state.review.confirm, false, "another key keeps the task")
	tab.key("d")
	for ch in ("+3"):gmatch(".") do
		tab.key(ch)
	end
	tab.key("\r")
	equal(lib.model(state.lists, today, {}).by.report.due, "2026-11-24", "new date from the input")
	equal(state.review.index, 3, "a new date moves on")
	tab.key("-")
	tab.key("y")
	equal(lib.model(state.lists, today, {}).by.site, nil, "dropped task leaves the list")
	local dropped
	for _, t in ipairs(state.lists[1].tasks) do
		if t.id == "site" then
			dropped = t
		end
	end
	equal(dropped.status .. " " .. dropped.notes, "completed Dropped in review", "dropped: completed with a note")
	equal(state.review.stage, "today", "A work within a day skips the A stage")
	check_view("review", 47)
	tab.key("\r")
	equal(state.review, nil, "Enter finishes the review")
	equal(lib.streak(tab.state.saved.review, today), 1, "review recorded with a streak")

	-- A provider that is not set up, or whose sign-in ended, says what to do next.
	do
		local lists, spawned = state.lists, {}
		local answers = {}
		P.run = function()
			return table.remove(answers, 1)
		end
		P.spawn = function(name, f)
			spawned[#spawned + 1] = name
			if name == "tasks login google" then
				f()
			end
			return true
		end
		local function fetch_with(r)
			answers[#answers + 1] = r
			state.fetched_at = nil
			tab.refresh()
		end
		local function shown(cols)
			local v = tab.view(cols)
			local text = {}
			for _, l in ipairs(v.pinned) do
				text[#text + 1] = strip(l)
			end
			for _, l in ipairs(v.lines) do
				local plain = strip(l)
				equal(P.width(plain) <= cols, true, "the hint fits " .. cols .. " columns: " .. plain)
				text[#text + 1] = plain
			end
			return table.concat(text, "\n")
		end
		fetch_with({ ok = false, code = 4, stdout = '{"error":"setup_required"}\n', stderr = "Google Tasks is not set up yet.\n" })
		equal(state.setup_needed, true, "exit code 4: not set up")
		for _, cols in ipairs({ 34, 47, 80 }) do
			local text = shown(cols)
			has(text, "Google Tasks is not set up", "the tab names the missing setup")
			has(text:gsub("\n", " "), "set up the sidecar Tasks tab", "the tab names what to ask Claude Code")
			has(text:gsub("\n", " "), "the Reminders tab needs no setup", "the tab points to Reminders")
		end
		equal(tab.badge(), nil, "no badge while not set up")
		local missing = { ok = false, code = 4, stdout = '{"error":"setup_required"}\n',
			stderr = "Google Tasks is not set up yet: no OAuth client is stored. Ask Claude Code to set it up.\n" }
		answers = { missing, missing }
		equal(tab.key("L"), true, "L tries the sign-in while not set up")
		equal(spawned[1], "tasks login google", "the sign-in runs in the background")
		equal(state.setup_needed, true, "still not set up without a client")
		has(shown(34):gsub("\n", " "), "no OAuth client is stored", "the failed sign-in's error shows below the hint")
		fetch_with({ ok = false, code = 1, stdout = "", stderr = "Google Tasks answered HTTP 403: the API is disabled\n" })
		equal(state.setup_needed, false, "another error replaces the setup notice")
		has(state.fetch_notice, "HTTP 403", "the other error is shown")
		fetch_with(missing)

		fetch_with({ ok = false, code = 3, stdout = '{"error":"auth_required","detail":"sign-in expired"}\n' })
		equal(state.setup_needed, false, "a sign-in answer clears the setup notice")
		equal(state.signed_out, true, "exit code 3: signed out")
		has(shown(47):gsub("\n", " "), "every 7 days", "an ended sign-in names the 7-day limit")
		answers = {
			{ ok = false, code = 1, stdout = "Browser opened for sign-in. Waiting up to 5 minutes.\n",
				stderr = "Sign-in failed: access denied. Add your Google account under Test users.\n" },
			{ ok = false, code = 3, stdout = '{"error":"auth_required","detail":"not signed in"}\n' },
		}
		equal(tab.key("L"), true, "L signs in")
		equal(state.fetch_notice, "Sign-in failed: access denied. Add your Google account under Test users.",
			"a failed sign-in shows the provider's error")
		has(shown(34):gsub("\n", " "), "Sign-in failed: access denied. Add your Google account", "the failure is shown whole, wrapped")
		equal(shown(80):find("7 days", 1, true), nil, "no 7-day note before the first sign-in")

		state.lists, state.signed_out, state.sign_in_detail, state.fetch_notice = lists, false, nil, nil
		P.spawn, P.run = function() return true end, function() end
	end

	-- The settings of the single Tasks tab of earlier versions move to the tab
	-- of the provider it used.
	do
		local base = (assert(real.exec({ "/usr/bin/mktemp", "-d" })).stdout:gsub("%s+$", "")) .. "/"
		local providers = dofile(dir .. "task-providers.lua")
		local settings = dofile(dir .. "settings.lua")
		local function put(file, value)
			local f = assert(io.open(base .. file, "wb"))
			f:write(rex.json.encode(value))
			f:close()
		end
		put("tasks_state.json", { provider = "apple", review = { last = "2026-11-20", streak = 4 } })
		put("settings.json", { tabs = { order = { "Changes", "Tasks", "Dashboard" }, hidden = {} } })
		providers.migrate(base, settings)
		equal(providers.read_state(base, "reminders_state.json").review.streak, 4, "Apple's state moves to the Reminders tab")
		equal(io.open(base .. "tasks_state.json", "rb"), nil, "and leaves Google's file free")
		local order, hidden = settings.tabs(base)
		equal(table.concat(order, " "), "Changes Reminders Dashboard", "Reminders takes the Tasks tab's place")
		equal(hidden.Reminders, nil, "and stays shown")
		providers.migrate(base, settings)
		equal(table.concat((settings.tabs(base)), " "), "Changes Reminders Dashboard", "a second run changes nothing")

		put("tasks_state.json", { provider = "google" })
		put("settings.json", { tabs = { order = { "Tasks" }, hidden = { Tasks = true } } })
		providers.migrate(base, settings)
		order, hidden = settings.tabs(base)
		equal(order[1], "Tasks", "Tasks stays in its place")
		equal(hidden.Tasks, true, "hidden as the Tasks tab was")
		equal(providers.read_state(base).provider, "google", "Google's state stays")

		put("settings.json", { tabs = { order = { "Changes", "Info" }, hidden = { Info = true } } })
		order, hidden = settings.tabs(base)
		equal(table.concat(order, " "), "Changes Session", "a saved Info tab is the Session tab")
		equal(hidden.Info, nil, "and Info is never hidden")
		real.exec({ "/bin/rm", "-rf", base })
	end

	-- Claude's report that a task is done waits in Attention for y or n.
	do
		local reported = lib.attention(lib.model(fixture(), today, {}), true, {}, { report = { note = "sent it" } })
		equal(reported[1].text, "Claude reports done: Write the report: sent it", "report first in Attention")
		equal(reported[1].proposal, true, "report is a proposal")
		local f = io.open(state_file, "rb")
		local saved_state = rex.json.decode(f:read("*a"))
		f:close()
		saved_state.proposals = { reply = { note = "replied" }, site = { note = "" } }
		f = io.open(state_file, "wb")
		f:write(rex.json.encode(saved_state))
		f:close()
		tab.activate()
		state.lists, state.view, state.review, state.attention = fixture(), "now", nil, 1
		local shown = strip(table.concat(tab.view(80).lines, "\n"))
		equal(shown:find("Claude reports done: Reply to the landlord: replied", 1, true) ~= nil, true, "report shown")
		equal(shown:find("y mark done", 1, true) ~= nil, true, "y and n offered")
		equal(tab.badge(), "4!", "badge alerts for a report")
		tab.key("y")
		equal(lib.model(state.lists, today, {}).by.reply.done, true, "y marks the task done")
		equal(tab.state.saved.proposals.reply, nil, "the report is settled")
		tab.key("n")
		equal(lib.model(state.lists, today, {}).by.site ~= nil, true, "n keeps the task open")
		equal(tab.state.saved.proposals.site, nil, "the rejected report is removed")
	end

	-- Done keeps the selection on the row that takes the task's place.
	state.lists, state.view, state.review = fixture(), "now", nil
	state.selected = "reply"
	tab.key("x")
	equal(state.selected, "report", "the next row is selected after x")

	-- Steps input adds subtasks under the task.
	state.lists = fixture()
	state.view = "all"
	state.selected = "course"
	tab.key("s")
	for ch in ("Find the course (20m)"):gmatch(".") do
		tab.key(ch)
	end
	tab.key("\r")
	for ch in ("Pay (10m)"):gmatch(".") do
		tab.key(ch)
	end
	tab.key("\r")
	tab.key("escape")
	m = lib.model(state.lists, today, {})
	equal(#(m.steps.course or {}), 2, "two steps added")
	equal(m.steps.course[1].name, "Find the course", "steps in the order typed")
	equal(lib.remaining(m, m.by.course), 30, "steps give the estimate")

	-- The task actions, with the provider's answers made up.
	local actions, calls, answers = {}, {}, {}
	rex = setmetatable({
		action = function(a)
			actions[a.name] = a
		end,
		exec = function(argv)
			calls[#calls + 1] = argv
			return table.remove(answers, 1)
		end,
	}, { __index = real })
	REX_SIDECAR_TEST_BASE = panel_base
	assert(loadfile(dir .. "task-actions.lua"))(dir)
	REX_SIDECAR_TEST_BASE = nil
	local function fails(name, args, part)
		local ok, err = pcall(actions[name].run, {}, args)
		equal(ok, false, name .. " fails")
		has(tostring(err), part, name .. " error")
	end
	-- Only a shown tab's provider is asked; the tab settings are made up here
	-- and put back after.
	local settings_file = panel_base .. "settings.json"
	local f = io.open(settings_file, "rb")
	local settings_before = f and f:read("*a")
	if f then
		f:close()
	end
	local function show_tabs(...)
		local order = { ... }
		local out = assert(io.open(settings_file, "wb"))
		out:write(rex.json.encode({ tabs = { order = #order > 0 and order or { "Changes" }, hidden = {} } }))
		out:close()
	end
	local apple_file = panel_base .. "reminders_state.json"
	local function apple_state()
		local af = io.open(apple_file, "rb")
		local value = af and rex.json.decode(af:read("*a")) or {}
		if af then
			af:close()
		end
		return value
	end
	local listed = rex.json.encode({ { id = "L", title = "To Do", tasks = { { id = "t1", title = "A. Water the plants", due = "" } } } })
	local apple_listed = rex.json.encode({
		{ id = "R1", title = "Home", tasks = { { id = "r1", title = "Fix the tap", priority = "B", due = "" } } },
		{ id = "R2", title = "Hidden", tasks = { { id = "r2", title = "Secret", due = "" } } },
	})
	write_state({})
	show_tabs()
	fails("tasks_list", {}, "No task tab is shown")
	show_tabs("Tasks")
	answers[1] = { ok = false, code = 3, stdout = "" }
	fails("tasks_list", {}, "Sign-in needed: press L in the Tasks tab")
	equal(calls[#calls][1], dir .. "providers/google-tasks", "the provider beside the extension")
	answers[1] = { ok = false, code = 4, stdout = '{"error":"setup_required"}\n', stderr = "Google Tasks is not set up yet: no OAuth client is stored.\n" }
	fails("tasks_list", {}, "Google Tasks is not set up: Google Tasks is not set up yet")
	fails("tasks_add", { title = "A. Water the plants" }, "due date is required")
	fails("tasks_add", { title = "Water the plants", due = "today" }, "must start with a rating")
	fails("tasks_add", { title = "A. Water the plants", due = "soon" }, "today, tomorrow or YYYY-MM-DD")
	fails("tasks_add", { title = "A. Water the plants", due = "today", provider = "outlook" }, "google or apple")
	answers[1] = { ok = true, code = 0, stdout = listed }
	answers[2] = { ok = true, code = 0, stdout = '{"id":"t2"}' }
	local added = actions.tasks_add.run({}, { title = "B. Mend the fence (2h)", due = "2026-12-01" })
	equal(added.id .. " " .. added.list .. " " .. added.provider, "t2 L google", "tasks_add returns the new task")
	equal(table.concat(calls[#calls], " ", 2), "add L --due 2026-12-01 B. Mend the fence (2h)", "tasks_add arguments")
	local saved = rex.json.decode(assert(io.open(state_file, "rb")):read("*a"))
	equal(type(saved.changed_at), "number", "tasks_add records the change for the tab")
	answers[1] = { ok = true, code = 0, stdout = listed }
	fails("tasks_report_done", { id = "t9" }, "No open task with ID t9")
	answers[1] = { ok = true, code = 0, stdout = listed }
	equal(actions.tasks_report_done.run({}, { id = "t1", note = "watered" }).title, "A. Water the plants", "the report names the task")
	saved = rex.json.decode(assert(io.open(state_file, "rb")):read("*a"))
	equal(saved.proposals.t1.note, "watered", "the report waits in the state file")

	-- Both tabs shown: both providers are listed, without a hidden Reminders
	-- list, and each task carries its rating.
	show_tabs("Tasks", "Reminders")
	local af = assert(io.open(apple_file, "wb"))
	af:write(rex.json.encode({ hidden_lists = { R2 = true }, default_list = "R1" }))
	af:close()
	answers[1] = { ok = true, code = 0, stdout = listed }
	answers[2] = { ok = true, code = 0, stdout = apple_listed }
	local all = actions.tasks_list.run({}, {})
	equal(#all, 2, "a list from each provider, the hidden one left out")
	equal(all[1].provider .. " " .. all[2].provider, "google apple", "each list names its provider")
	equal(all[1].tasks[1].rating .. all[2].tasks[1].rating, "AB", "the rating from the title or the priority")
	equal(calls[#calls][1], dir .. "providers/apple-reminders", "Reminders asked too")

	-- An ended Google sign-in doesn't hide the Reminders tasks.
	answers[1] = { ok = false, code = 3, stdout = "" }
	answers[2] = { ok = true, code = 0, stdout = apple_listed }
	all = actions.tasks_list.run({}, {})
	equal(#all .. " " .. all[1].provider, "1 apple", "Reminders listed while Google fails")
	answers[1] = { ok = false, code = 3, stdout = "" }
	answers[2] = { ok = false, code = 3, stdout = "" }
	fails("tasks_list", {}, "Sign-in needed: press L in the Tasks tab")

	-- With only Reminders shown, a task goes to its default list, its rating
	-- to the priority field.
	show_tabs("Reminders")
	answers[1] = { ok = true, code = 0, stdout = '{"id":"r3"}' }
	added = actions.tasks_add.run({}, { title = "A. Call the plumber (15m)", due = "2026-12-02" })
	equal(added.provider .. " " .. added.list, "apple R1", "the Reminders default list")
	equal(table.concat(calls[#calls], " ", 2), "add R1 --due 2026-12-02 --priority A Call the plumber (15m)", "the rating as a priority")
	fails("tasks_add", { title = "Step", due = "today", parent = "r1" }, "Reminders has no steps")
	answers[1] = { ok = true, code = 0, stdout = apple_listed }
	equal(actions.tasks_report_done.run({}, { id = "r1", note = "fixed" }).provider, "apple", "the report finds the Reminders task")
	equal(apple_state().proposals.r1.note, "fixed", "and waits in the Reminders state file")
	os.remove(apple_file)
	if settings_before then
		local out = assert(io.open(settings_file, "wb"))
		out:write(settings_before)
		out:close()
	else
		os.remove(settings_file)
	end
	rex = real
	P.spawn, P.run = spawn, run
end
-- The Reminders tab: the rating in the priority field, the lists shown, the
-- default list for new tasks, and moving a task. The background work runs
-- at once and the provider calls are recorded.
do
	local tab = P.plugins.Reminders.tab
	local lib, state = tab.lib, tab.state
	local state_file = panel_base .. "reminders_state.json"
	local spawn, run = P.spawn, P.run
	local calls = {}
	P.spawn = function(_, fn)
		fn()
		return true
	end
	P.run = function(argv)
		calls[#calls + 1] = table.concat(argv, " ", 2)
		if argv[2] == "move" then
			return { ok = true, code = 0, stdout = '{"id":"moved-1"}\n' }
		elseif argv[2] == "add" then
			return { ok = true, code = 0, stdout = '{"id":"new-1"}\n' }
		elseif argv[2] == "tasks" then
			return { ok = false, code = 1, stdout = "", stderr = "offline\n" }
		end
		return { ok = true, code = 0, stdout = "updated\n" }
	end
	local function saved_state()
		local f = assert(io.open(state_file, "rb"))
		local s = rex.json.decode(f:read("*a"))
		f:close()
		return s
	end
	local f = assert(io.open(state_file, "wb"))
	f:write(rex.json.encode({ proposals = { a1 = { note = "swam" } }, snoozed = { ["slip a1"] = "2026-11-21" } }))
	f:close()
	tab.activate()
	state.clock = "2026-11-21"
	state.lists = {
		{ id = "L1", title = "Personal", tasks = {
			{ id = "a1", title = "Swim", priority = "A", due = "2026-11-21" },
			{ id = "b1", title = "B. Old prefix", due = "2026-11-21" },
			{ id = "c1", title = "Plan the trip (1h)", priority = "C", due = "" },
			{ id = "d1", title = "Renew the passport (3h)", priority = "B", due = "2026-11-10" },
			{ id = "z1", title = "Water the plants", priority = "C", status = "completed", completed = "2026-11-21" },
		} },
		{ id = "L2", title = "Work", tasks = { { id = "w1", title = "Ship it", priority = "B", due = "2026-11-21" } } },
	}
	state.view = "all"

	local m = lib.model(state.lists, "2026-11-21", {})
	equal(m.by.a1.rating, "A", "the priority field is the rating")
	equal(m.by.b1.rating, "B", "a rating prefix from before still counts")
	equal(m.by.c1.estimate, 60, "the estimate stays in the title")
	has(plain(tab.view(60).lines), "C Plan the trip", "the rating shown as a letter")

	-- Rating sets the priority and takes an old prefix out of the title.
	state.selected = "b1"
	tab.key("A")
	equal(calls[1], "update L1 b1 --title Old prefix --priority A", "A sets High priority")
	equal(lib.model(state.lists, "2026-11-21", {}).by.b1.rating, "A", "shown at once")

	-- No steps: s does nothing, and no split warnings, even for a large task
	-- far past due, nor in the review.
	equal(tab.key("s"), false, "no steps")
	hasnt(plain(tab.view(60).lines), "split", "no split warning")
	tab.key("v")
	has(plain(tab.view(60).lines), "Renew the passport", "the review shows the late task")
	hasnt(plain(tab.view(60).lines), "steps", "and says nothing of steps")
	tab.key("escape")
	state.view, state.selected = "all", "b1"
	tab.key("?")
	hasnt(plain(tab.view(60).lines), "split it into steps", "no steps in the keys")
	has(plain(tab.view(60).lines), "move it to another list", "m in the keys")
	tab.key("?")

	-- l: hide a list, refuse to hide the last, and choose the default one.
	tab.key("l")
	equal(state.picker.kind, "lists", "l opens the lists")
	has(plain(tab.view(60).lines), "✓ Work", "every list shown at first")
	tab.key("j")
	tab.key(" ")
	equal(saved_state().hidden_lists.L2, true, "Work hidden")
	has(plain(tab.view(60).lines), "○ Work", "and marked hidden")
	tab.key("k")
	tab.key(" ")
	equal(saved_state().hidden_lists.L1, nil, "the last shown list stays shown")
	tab.key("j")
	tab.key("d")
	equal(saved_state().default_list, "L2", "Work is the default list")
	equal(saved_state().hidden_lists.L2, nil, "and shown again, so new tasks can be seen")
	has(plain(tab.view(60).lines), "Work ★", "the default marked")
	tab.key(" ")
	equal(saved_state().hidden_lists.L2, true, "Work hidden again")
	tab.key("escape")
	equal(state.picker, nil, "Esc closes the lists")
	equal(lib.model(state.lists, "2026-11-21", {}).by.w1 ~= nil, true, "the model itself keeps every list")
	hasnt(plain(tab.view(60).lines), "Ship it", "a hidden list's tasks aren't shown")

	-- A new task goes to the default list, its rating to the priority field.
	tab.key("a")
	for ch in ("B. Call the bank"):gmatch(".") do
		tab.key(ch)
	end
	tab.key("\r")
	equal(calls[#calls - 1], "add L1 --priority B Call the bank", "a hidden default isn't used: the selected task's list, undated in All")

	-- m moves a task: a copy with a new ID, which the state file follows.
	state.selected = "a1"
	tab.key("m")
	equal(state.picker.kind, "move", "m opens the lists")
	equal(state.picker.index, 1, "starting at the task's own list")
	has(plain(tab.view(60).lines), "Personal  now here", "its list marked")
	tab.key("j")
	tab.key("\r")
	equal(calls[#calls - 1], "move L1 a1 L2", "moved through the provider")
	equal(state.lists[2].tasks[#state.lists[2].tasks].id, "moved-1", "the task takes its new ID")
	equal(saved_state().proposals["moved-1"].note, "swam", "a report follows the task")
	equal(saved_state().snoozed["slip moved-1"], "2026-11-21", "and a hidden warning")
	equal(saved_state().proposals.a1, nil, "nothing left under the old ID")

	-- E edits a task: its title, rating and estimate, and a date when one is
	-- typed last.
	state.view, state.selected = "all", "c1"
	tab.key("E")
	equal(state.input.text, "C. Plan the trip (1h)", "the edit starts from the task")
	state.input.text = "A. Plan the summer trip (2h) +3"
	tab.key("\r")
	equal(calls[#calls - 1], "update L1 c1 --title Plan the summer trip (2h) --due 2026-11-24 --priority A", "the edit, saved")
	state.selected = "c1"
	tab.key("E")
	state.input.text = "A. Plan the summer trip"
	tab.key("\r")
	equal(calls[#calls - 1], "update L1 c1 --title Plan the summer trip --priority A", "no date typed: the date stays")

	-- x on a task done today marks it not done.
	state.view, state.selected = "now", "z1"
	has(plain(tab.view(60).lines), "x not done", "the footer offers it")
	tab.key("x")
	equal(calls[#calls - 1], "update L1 z1 --status needsAction", "not done, through the provider")
	equal(lib.model(state.lists, "2026-11-21", {}).by.z1.done, nil, "open again at once")

	-- An edit or a new task without a name is refused.
	state.view, state.selected = "all", "c1"
	local before = #calls
	tab.key("E")
	state.input.text = "A. (20m)"
	tab.key("\r")
	equal(state.input and state.input.error, "A task needs a name.", "an empty name on edit")
	equal(#calls, before, "nothing saved")
	tab.key("escape")
	tab.key("a")
	state.input.text = "B. (20m) fri"
	tab.key("\r")
	equal(state.input and state.input.error, "A task needs a name.", "an empty name on add")
	tab.key("escape")

	-- D deletes a task after y; another key keeps it.
	state.selected = "c1"
	tab.key("D")
	has(plain(tab.view(60).lines), "Delete Plan the summer trip? It can't be undone.", "D asks first")
	tab.key("n")
	equal(#calls, before, "n keeps the task")
	equal(lib.model(state.lists, "2026-11-21", {}).by.c1 ~= nil, true, "still there")
	tab.key("D")
	tab.key("y")
	equal(calls[#calls - 1], "delete L1 c1", "y deletes it through the provider")
	equal(lib.model(state.lists, "2026-11-21", {}).by.c1, nil, "gone at once")

	-- A blank line between the view switcher and the first box.
	local pinned = tab.view(60).pinned
	equal(pinned[#pinned], "", "space under the switcher")
	equal(plain(tab.view(60).lines):match("^[^\n]*") ~= "", true, "and only one blank line")

	P.spawn, P.run = spawn, run
	os.remove(state_file)
end
-- The Tasks and Reminders tabs run their background work under their own
-- names, so a write in one doesn't keep the other's waiting.
do
	local spawn, run = P.spawn, P.run
	local spawned, deleted = {}, {}
	P.spawn = function(name, fn)
		local started = spawn(name, fn)
		spawned[#spawned + 1] = name .. (started and " started" or " refused")
		return started
	end
	P.run = function(argv)
		if argv[2] == "delete" then
			deleted[#deleted + 1] = argv[1]:match("[^/]+$") .. " " .. argv[4]
			return { ok = true, code = 0, stdout = "" }
		end
		return { ok = false, code = 1, stdout = "", stderr = "offline\n" }
	end
	for _, case in ipairs({ { "Tasks", "g1" }, { "Reminders", "r1" } }) do
		local state = P.plugins[case[1]].tab.state
		state.lists = { { id = "L", title = "To Do", tasks = { { id = case[2], title = "B. Tidy up", due = "" } } } }
		state.view, state.selected, state.review, state.picker, state.input, state.deleting = "all", case[2], nil, nil, nil, nil
		P.plugins[case[1]].tab.key("D")
		P.plugins[case[1]].tab.key("y")
	end
	equal(table.concat(spawned, ", "), "tasks write google started, tasks write apple started", "each tab's write under its own name")
	for _ = 1, 20 do
		P.step_tasks()
		if #deleted == 2 then
			break
		end
	end
	table.sort(deleted)
	equal(table.concat(deleted, ", "), "apple-reminders r1, google-tasks g1", "both writes ran")
	for _, name in ipairs({ "Tasks", "Reminders" }) do
		local state = P.plugins[name].tab.state
		state.lists, state.fetch_notice, state.write_notice = nil, nil, nil
	end
	P.spawn, P.run = spawn, run
	os.remove(panel_base .. "reminders_state.json")
end
-- The Google Tasks provider, with the Keychain made up and no request sent.
do
	local stored = {}
	local requests = {}
	--- What the browser sends back to the sign-in's local port.
	local browser = { request = "" }
	--- Runs the provider with `...` as its arguments; returns its exit code,
	--- standard output and standard error.
	local function provider(...)
		local argv = {}
		for _, a in ipairs({ ... }) do
			argv[#argv + 1] = a .. "\31"
		end
		local out, err = {}, {}
		local exit, write, stderr = os.exit, io.write, io.stderr
		os.exit = function(code)
			error({ exit = code or 0 }, 0)
		end
		io.write = function(...)
			for _, s in ipairs({ ... }) do
				out[#out + 1] = s
			end
		end
		io.stderr = { write = function(_, ...)
			for _, s in ipairs({ ... }) do
				err[#err + 1] = s
			end
		end }
		rex = setmetatable({
			args = { argv = table.concat(argv) },
			exec = function(cmd)
				if cmd[1] == "/usr/bin/security" and cmd[2] == "find-generic-password" then
					local value = stored[cmd[6]]
					return { ok = value ~= nil, code = value and 0 or 44, stdout = value or "", stderr = "" }
				end
				requests[#requests + 1] = cmd
				if cmd[1] == "/bin/sh" and cmd[3]:find("nc -l", 1, true) then
					return { ok = true, code = 0, stdout = browser.request, stderr = "" }
				end
				return { ok = false, code = 1, stdout = "", stderr = "no requests in the test" }
			end,
		}, { __index = real })
		local _, result = pcall(dofile, dir .. "providers/google-tasks.lua")
		os.exit, io.write, io.stderr = exit, write, stderr
		rex = real
		return type(result) == "table" and result.exit or result, table.concat(out), table.concat(err)
	end
	local code, out, err = provider("tasks")
	equal(code, 4, "no client: not set up")
	has(out, "setup_required", "not set up, as JSON")
	has(err, 'Ask Claude Code "set up the sidecar Tasks tab"', "the error names the next step")
	stored.refresh_token = "made-up token"
	equal(provider("tasks"), 4, "a refresh token without a client is not set up")
	stored.refresh_token, stored.client = nil, '{"installed":{"client_id":"id","client_secret":"made-up"}}'
	code, out = provider("tasks")
	equal(code, 3, "a client without a refresh token needs sign-in")
	has(out, '"not signed in"', "sign-in needed, as JSON")
	equal(#requests, 0, "nothing is sent without a sign-in")
	local folder = real.exec({ "mktemp", "-d" }).stdout:gsub("%s+$", "") .. "/"
	local function client_file(text)
		local path = folder .. "client.json"
		local f = assert(io.open(path, "wb"))
		f:write(text)
		f:close()
		return path
	end
	code, _, err = provider("import-client", client_file('{"web":{"client_id":"id"}}'))
	equal(code, 1, "a Web application client is refused")
	has(err, "Create a client of type Desktop app", "the error names the client type")
	code, _, err = provider("import-client", client_file("not JSON"))
	equal(code, 1, "a file that isn't a client is refused")
	has(err, "https://console.cloud.google.com/auth/clients", "the error names where to download the client")
	equal(#requests, 0, "a refused file is not stored")
	os.remove(folder .. "client.json")
	os.remove(folder)
	code, _, err = provider("login")
	equal(code, 1, "no answer from the browser")
	has(err, "no answer from the browser within 5 minutes", "the error names the wait")
	has(err, "Test users at https://console.cloud.google.com/auth/audience", "the error names the likely fix")
	browser.request = "GET /?error=access_denied&state=x HTTP/1.1\r\n"
	code, _, err = provider("login")
	equal(code, 1, "access denied")
	has(err, "access denied. Add your Google account under Test users", "the error names the test user fix")
end
-- Tab plugins: loaded in file name order, each with its keys, clicks and
-- refresh, and with its errors kept to its tab.
do
	local plugin_dir = real.exec({ "mktemp", "-d" }).stdout:gsub("%s+$", "") .. "/"
	local function put(name, text)
		local f = assert(io.open(plugin_dir .. name, "wb"))
		f:write(text)
		f:close()
	end
	put("b-notes.lua", [[
local sidecar = ...
local seen = {}
return {
	name = "Notes",
	interval = 30,
	seen = seen,
	refresh = function()
		seen.refreshed = sidecar.run({ "/bin/echo", "fresh" }).stdout
	end,
	view = function(cols)
		local lines, actions = {}, {}
		sidecar.box(lines, actions, cols, sidecar.colours.teal, "Notes", "", function()
			lines[#lines + 1] = "first"
			actions[#lines] = { kind = "note", id = 1 }
		end)
		return { lines = lines, actions = actions, selected = 2 }
	end,
	key = function(k)
		seen[#seen + 1] = k
		return k == "j"
	end,
	act = function(action)
		seen.acted = action.id
	end,
}
]])
	put("a-broken.lua", "return {")
	put("c-faulty.lua", [[
return {
	name = "Faulty",
	view = function() error("no view") end,
	refresh = function() error("no data") end,
}
]])
	put("d-info.lua", "return { name = 'Session' }")
	put("notes.txt", "not a plugin")
	local tabs = {}
	for i, t in ipairs(P.tabs) do
		tabs[i] = t
	end
	P.load_plugins(plugin_dir)
	equal(table.concat(P.tabs, " ", #tabs + 1), "a-broken.lua Notes Faulty d-info.lua", "plugin tabs follow, by file name")

	local function select(name)
		for i, t in ipairs(P.tabs) do
			if t == name then
				P.key(tostring(i))
			end
		end
		equal(P.current().tab, name, "a digit selects a plugin tab")
	end
	select("Notes")
	local seen = P.plugins.Notes.tab.seen
	P.key("j")
	P.key("k")
	equal(table.concat(seen, " "), "j k", "the open plugin tab hears keys first")
	local view = P.current()
	has(plain(view.lines), "│ first", "the plugin's lines in its box")
	P.act(view.actions[2])
	equal(seen.acted, 1, "a click goes to the plugin")
	P.act({ kind = "tab", tab = "Session" })
	equal(P.current().tab, "Session", "a tab click is the pane's")
	P.key("j")
	equal(#seen, 2, "a plugin hears no keys while its tab is hidden")

	select("a-broken.lua")
	has(plain(P.current().lines), "a-broken.lua", "the load error on the file's tab")
	select("Faulty")
	has(plain(P.current().lines), "no view", "a failing view")
	select("d-info.lua")
	has(plain(P.current().lines), "tab name not yet in use", "a tab name in use")

	-- A refresh runs as a task, and its error becomes the pane's notice.
	P.refresh_plugins(os.clock())
	for _ = 1, 100 do
		P.step_tasks()
		if seen.refreshed then
			break
		end
		rex.sleep(0.02)
	end
	equal(seen.refreshed, "fresh\n", "the refresh ran its command")
	select("Notes")
	has(plain(P.current().pinned), "no data", "a failed refresh, as the notice")
	P.refresh_plugins(os.clock())
	equal(P.spawn("tab Notes", function() end), true, "no refresh before the interval")
	P.step_tasks()

	-- Tab settings: hiding, reordering with J/K, Shift+arrows, and clickable ↑↓, including Session.
	P.key("1")
	P.key(",")
	has(plain(P.current().lines), "✓ Session  always shown", "Session always shows")
	P.key(" ")
	equal(P.panel.hidden_tabs.Session, nil, "Session cannot be hidden")
	for _ = 1, 6 do
		P.key("j") -- Changes, Tasks, Reminders, a-broken.lua, Notes, Faulty
	end
	P.key(" ") -- hide Faulty
	has(plain(P.current().lines), "○ Faulty", "a hidden tab")
	for _ = 1, 4 do
		P.key("k") -- back to Tasks
	end
	P.key("J") -- move Tasks below Reminders
	equal(P.panel.tab_order[4], "Tasks", "J moves a tab down")
	P.key("K") -- and back above it
	-- Clickable ↑↓ buttons and Shift+arrows reorder tabs too (including Session).
	local tv = P.current()
	local tasks_row
	for line_no, a in pairs(tv.actions) do
		for _, r in ipairs(a.ranges or {}) do
			if r.action.kind == "show_tab" and r.action.name == "Tasks" then
				tasks_row = line_no
			end
		end
	end
	local up_action
	for _, r in ipairs(tv.actions[tasks_row].ranges) do
		if r.action.kind == "move_tab" and r.action.step == -1 then
			up_action = r.action
		end
	end
	equal(up_action ~= nil, true, "clickable ↑ action on movable tab")
	P.act(up_action) -- move Tasks above Changes (now Session, Tasks, Changes, Reminders, ...)
	P.key("shift_down") -- move Tasks back below Changes (now Session, Changes, Tasks, Reminders, ...)
	P.key("escape")
	equal(table.concat(P.tabs, " "), "Session Changes a-broken.lua Notes d-info.lua", "the tabs shown, in order")
	local f = assert(io.open(panel_base .. "settings.json", "rb"))
	local saved = rex.json.decode(f:read("*a"))
	f:close()
	equal(saved.tabs.hidden.Faulty, true, "the hidden tab, saved")
	equal(saved.tabs.order[3], "Tasks", "the order, saved")
	equal(saved.tabs.hidden.Tasks, true, "a tab hidden by default, saved hidden")
	P.key(",")
	P.key("j") -- Changes
	P.key("j") -- Tasks
	P.key(" ") -- show Tasks
	equal(P.tabs[3], "Tasks", "a tab hidden by default, shown")
	-- Session itself can also be moved down in the tab order.
	P.key("k") -- Changes
	P.key("k") -- Session
	P.key("J") -- move Session to position 2
	equal(P.tabs[1] .. " " .. P.tabs[2], "Changes Session", "Session can be reordered")
	P.key("K") -- move Session back to position 1
	P.key("j")
	P.key("j")
	P.key(" ") -- re-hide Tasks
	P.key("escape")
	P.key("1")
	for i = #P.tabs, 1, -1 do
		P.tabs[i] = tabs[i]
	end

	-- Nothing of the Artifacts tab or the Search Panel is left, and a saved tab
	-- list naming Artifacts loads without it.
	for _, gone in ipairs({ "tabs/artifacts.lua", "view-picker", "view-collect.lua" }) do
		equal(io.open(dir .. gone, "rb"), nil, gone .. " is removed")
	end
	equal(P.plugins.Artifacts, nil, "no Artifacts tab")
	local init_file = assert(io.open(dir .. "init.lua", "rb"))
	local init_text = init_file:read("*a")
	init_file:close()
	for _, word in ipairs({ "rex_sidecar_view", "shift+o", "Search Panel", "Artifacts", "view-picker" }) do
		equal(init_text:find(word, 1, true), nil, "init.lua has no " .. word)
	end
	for _, name in ipairs({ "editor", "set_editor", "link_patterns", "link_pattern_list", "add_link_pattern", "remove_link_pattern", "pattern_dir", "valid_basis" }) do
		equal(P.settings[name], nil, "no " .. name .. " setting")
	end
	P.settings.set_tabs(P.settings_dir, { "Session", "Changes", "Artifacts" }, { Artifacts = true })
	P.load_plugins(plugin_dir .. "none/")
	equal(table.concat(P.panel.tab_order, " "):find("Artifacts", 1, true), nil, "a saved Artifacts tab is left out")
	equal(table.concat(P.tabs, " ", 1, 2), "Session Changes", "and the rest load as saved")

	-- The Dashboard is rex-flow's float now: no tab, mode, action or key is
	-- left in the sidecar, and a saved tab list naming it loads without it.
	equal(io.open(dir .. "tabs/dashboard.lua", "rb"), nil, "tabs/dashboard.lua is removed")
	equal(P.plugins.Dashboard, nil, "no Dashboard tab")
	local panel_file = assert(io.open(dir .. "panel.lua", "rb"))
	local panel_text = panel_file:read("*a")
	panel_file:close()
	equal(panel_text:find("panel.only", 1, true), nil, "panel.lua has no single-tab mode")
	for _, word in ipairs({ "rex_sidecar_dashboard", "shift+d", "Dashboard", "only=" }) do
		equal(init_text:find(word, 1, true), nil, "init.lua has no " .. word)
	end
	local settings_file = assert(io.open(P.settings_dir .. "settings.json", "wb"))
	settings_file:write(rex.json.encode({ tabs = { order = { "Session", "Dashboard", "Changes" }, hidden = { Dashboard = true } } }))
	settings_file:close()
	has(table.concat((P.settings.tabs(P.settings_dir)), " "), "Dashboard", "the saved list names it")
	P.load_plugins(plugin_dir .. "none/")
	equal(table.concat(P.panel.tab_order, " "):find("Dashboard", 1, true), nil, "a saved Dashboard tab is left out")
	equal(table.concat(P.tabs, " ", 1, 2), "Session Changes", "and the rest keep their order")
	real.exec({ "rm", "-rf", plugin_dir, panel_base })
end
do
	-- diff-view gives leaf a patch file, removed once leaf exits; REX_LEAF stands
	-- in for leaf, printing its arguments and the patch.
	local tmp = real.exec({ "mktemp", "-d" }).stdout:gsub("%s+$", "")
	local fake = tmp .. "/leaf"
	local f = assert(io.open(fake, "w"))
	f:write('#!/bin/sh\necho "$1 $2"\ncat "$3"\necho "$3" >' .. tmp .. '/patch-path\n')
	f:close()
	real.exec({ "chmod", "+x", fake })
	local patch = tmp .. "/turn.patch"
	f = assert(io.open(patch, "w"))
	f:write("--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b\n")
	f:close()
	local r = real.exec({ "/usr/bin/env", "REX_LEAF=" .. fake, dir .. "diff-view", "patch", patch })
	has(r.stdout, "diff --patch", "leaf reads the diff from a patch file")
	has(r.stdout, "+b", "the whole patch")
	local given = io.open(tmp .. "/patch-path"):read("*l")
	equal(io.open(given, "r"), nil, "leaf's patch file is removed after it exits")
	real.exec({ "rm", "-rf", tmp })

	local L = dofile(dir .. "leaf.lua")
	local home = real.exec({ "mktemp", "-d" }).stdout:gsub("%s+$", "")
	real.exec({ "mkdir", "-p", home .. "/.cargo/bin" })
	real.exec({ "touch", home .. "/.cargo/bin/leaf" })
	local found = L.path(home)
	equal(found == home .. "/.cargo/bin/leaf" or found == "/opt/homebrew/bin/leaf" or found == "/usr/local/bin/leaf", true, "leaf from cargo is found")
	real.exec({ "rm", "-rf", home })

	local base = real.exec({ "mktemp", "-d" }).stdout:gsub("%s+$", "") .. "/"
	local SL = dofile(dir .. "settings.lua")
	equal(SL.leaf_ask(base), true, "leaf is offered by default")
	SL.set_leaf_ask(base, false)
	equal(SL.leaf_ask(base), false, "don't ask again is kept")
	local bad = assert(io.open(base .. "settings.json", "w"))
	bad:write("{not json")
	bad:close()
	equal(SL.leaf_ask(base), true, "a corrupt settings file reads as the defaults")
	equal(table.concat((SL.tabs(base)), " "), "Changes", "and the default tabs")
	SL.set_folded(base, "Changes", true)
	equal(SL.folded(base).Changes, true, "and is replaced on the next save")
	local TP = dofile(dir .. "task-providers.lua")
	TP.write_state(base, { review = { streak = 2 } })
	equal(TP.read_state(base).review.streak, 2, "a state file written")
	equal(real.exec({ "/bin/ls", base }).stdout, "settings.json\ntasks_state.json\n", "no temporary file left")
	real.exec({ "rm", "-rf", base })
end
-- The clock: os.clock() stops while the Mac sleeps, so the time is re-anchored.
do
	equal(math.abs(P.wall_now(os.clock()) - os.time()) <= 2, true, "now is the wall clock")
	equal(math.abs(P.wall_now(os.clock() - 30000) - os.time()) <= 2, true, "a clock behind after a sleep catches up")
end

-- Team members and background subagents end later than their Agent call.
do
	local s = P.new_state()
	local function rec(t, r)
		r.timestamp = "2026-11-24T10:" .. t .. ":00Z"
		P.record(s, r)
	end
	local function call(id, desc)
		return { type = "assistant", message = { content = { { type = "tool_use", id = id, name = "Agent", input = { description = desc, name = "rev-1" } } } } }
	end
	local function spawned(id, extra)
		return { type = "user", toolUseResult = extra, message = { content = { { type = "tool_result", tool_use_id = id, content = "Spawned" } } } }
	end
	rec("00", call("t1", "Review PR 1"))
	rec("00", spawned("t1", { status = "teammate_spawned", name = "rev-1" }))
	rec("01", call("t2", "Map the cart"))
	rec("01", spawned("t2", { status = "async_launched", agentId = "a77" }))
	local function logged(text)
		local n = 0
		for _, e in ipairs(s.log) do
			n = n + (e.text == text and 1 or 0)
		end
		return n
	end
	equal(logged("done · Review PR 1"), 0, "a spawned team member isn't done yet")
	equal(logged("done · Map the cart"), 0, "a background subagent isn't done yet")
	rec("05", { type = "user", message = { content = 'Another Claude session sent a message:\n<teammate-message teammate_id="rev-1" color="blue">\n{"type":"idle_notification","from":"rev-1","timestamp":"2026-11-24T10:05:30.000Z","idleReason":"available","result":"ok"}\n</teammate-message>' } })
	equal(logged("done · Review PR 1"), 1, "its idle notice ends the team member")
	equal(s.teammate_report["rev-1"], P.epoch("2026-11-24T10:05:30.000Z"), "and says when")
	rec("06", { type = "user", message = { content = "<task-notification><task-id>a77</task-id><status>completed</status></task-notification>" } })
	equal(logged("done · Map the cart"), 1, "its task notice ends the background subagent")
	rec("09", { type = "user", message = { content = '<teammate-message teammate_id="rev-1" color="blue" summary="Fixed">\nAll fixed\n</teammate-message>' } })
	equal(s.teammate_report["rev-1"], P.epoch("2026-11-24T10:09:00Z"), "a message from it counts as a report")
	equal(logged("done · Review PR 1"), 1, "but only an idle notice logs it done")
end

-- The viewer hands documents and pictures to leaf; REX_LEAF stands in for it.
do
	local viewer = dir .. "viewer"
	local function missing(leaf, ...)
		return real.exec({ "/usr/bin/env", "REX_LEAF=" .. leaf, viewer, "--leaf-missing", ... }).code == 0
	end
	equal(missing("", "/a/Notes.MD"), true, "Markdown without leaf: offer it")
	equal(missing("/bin/echo", "/a/notes.md"), false, "Markdown with leaf")
	equal(missing("", "/a/notes.md", "4"), false, "a line stays with bat, so leaf isn't missed")
	equal(missing("", "/a/main.lua"), false, "code stays with bat")
	equal(missing("", "/a/shot.png"), true, "a picture without leaf")
	local tmp = real.exec({ "mktemp", "-d" }).stdout:gsub("%s+$", "")
	local f = assert(io.open(tmp .. "/a.md", "w"))
	f:write("# a\n")
	f:close()
	local opened = real.exec({ "/usr/bin/env", "REX_LEAF=/bin/echo", viewer, tmp .. "/a.md" })
	equal(opened.stdout, "open " .. tmp .. "/a.md\n", "leaf opens the document")
	real.exec({ "rm", "-rf", tmp })
end
-- A command Claude Code runs itself starts no turn; an interrupt ends one.
do
	local s = P.new_state()
	local function at(sec)
		return string.format("2026-12-02T10:%02d:%02dZ", math.floor(sec / 60), sec % 60)
	end
	P.record(s, { type = "user", timestamp = at(0), message = { content = "Fix it" } })
	P.record(s, { type = "system", subtype = "turn_duration", durationMs = 5000, timestamp = at(5) })
	P.record(s, { type = "user", isMeta = true, timestamp = at(60), message = { content = "<local-command-caveat>Caveat</local-command-caveat>" } })
	P.record(s, { type = "user", timestamp = at(60), message = { content = "<command-name>/reload-plugins</command-name>" } })
	P.record(s, { type = "system", subtype = "local_command", timestamp = at(60), content = "<local-command-stdout>ok</local-command-stdout>" })
	equal(P.running(s), false, "a local command starts no turn")
	equal(s.turn.ms, 5000, "the last turn stays")
	equal(#s.runs, 1, "no run for it")
	P.record(s, { type = "user", timestamp = at(70), message = { content = "Go on" } })
	equal(P.running(s), true, "the next prompt starts one")
	P.record(s, { type = "user", timestamp = at(90), message = { content = { { type = "text", text = "[Request interrupted by user]" } } } })
	equal(P.running(s), false, "an interrupt ends the turn")
	equal(s.turn.ms, 20000, "at the interrupt")
	equal(s.runs[2].ms, nil, "its run counts as stopped")
	has(plain(P.info_lines(s, 60, { now = P.epoch(at(99)) })), "○ last turn", "and isn't marked done")
end

-- A turn ends with Claude's final message, with or without a turn_duration.
do
	local s = P.new_state()
	local function at(sec)
		return string.format("2026-12-02T21:18:%02dZ", sec)
	end
	local function say(sec, id, kind, reason)
		P.record(s, { type = "assistant", timestamp = at(sec), message = { id = id, stop_reason = reason, content = { { type = kind, text = "x", id = "t" .. sec, name = "Read", input = {} } } } })
	end
	P.record(s, { type = "user", timestamp = at(0), message = { content = "Improve my notes" } })
	say(4, "m1", "tool_use", "tool_use")
	equal(P.running(s), true, "a tool call keeps the turn running")
	say(8, "m2", "thinking", "end_turn")
	say(16, "m2", "text", "end_turn")
	P.record(s, { type = "system", subtype = "stop_hook_summary", timestamp = at(16) })
	equal(P.running(s), false, "the final message ends it")
	equal(s.turn.ms, 16000, "at its last record")
	equal(s.runs[1].ms, 16000, "and its run")
	say(50, "m3", "text", "end_turn")
	equal(s.turn.ms, 16000, "a later message, woken by a notice, leaves it")
	P.record(s, { type = "user", timestamp = at(51), message = { content = "Again" } })
	say(55, "m4", "text", "end_turn")
	P.record(s, { type = "system", subtype = "turn_duration", durationMs = 3500, timestamp = at(55) })
	equal(s.turn.ms, 3500, "a recorded length wins")
end

-- AGENTS: every live row, and past ones up to 5 rows in all, own and external together.
do
	local now = 10000
	local function boxes(past, live)
		local agents, runs = {}, {}
		for i = 1, past + live do
			local on = i > past
			agents[i] = P.new_agent("a" .. i)
			agents[i].description, agents[i].start, agents[i].last, agents[i].finished = "job", now - 100 + i, now - 50, not on
			runs[i] = { run = { id = "h" .. i, agent = "agy", task = "job", status = on and "running" or "done", started = now - 100 + i, finished = now - 50 } }
		end
		local n = { agent = 0, hub_row = 0 }
		for _, a in pairs(P.info_lines(P.new_state(), 60, { now = now, agents = agents, hub_runs = runs }).actions) do
			if n[a.kind] then
				n[a.kind] = n[a.kind] + 1
			end
		end
		return n.agent .. "," .. n.hub_row
	end
	equal(boxes(9, 0), "2,3", "5 past rows")
	equal(boxes(9, 2), "2,3", "4 live and 1 past row")
	equal(boxes(9, 7), "7,7", "more than 5 live: all of them, no past ones")
	equal(boxes(1, 1), "2,2", "a short list whole")
	now = now + 100000
	local function old(finished, age)
		local a = P.new_agent("a1")
		a.start, a.last, a.finished = now - age, now - age, finished
		local run = { id = "h1", agent = "agy", task = "job", status = finished and "done" or "running", started = now - age, finished = finished and now - age or nil }
		return plain(P.info_lines(P.new_state(), 60, { now = now, agents = { a }, hub_runs = { { run = run } } }))
	end
	hasnt(old(true, 86401), "AGENTS", "no AGENTS box with only agents older than 24 hours")
	has(old(true, 86400), "AGENTS", "a box within 24 hours")
	has(old(false, 90000), "AGENTS · 1 running", "a running run keeps the box")
end

-- The PLAN box: a run found in the transcript, with its tasks from the file.
do
	local tmp = real.exec({ "mktemp", "-d" }).stdout:gsub("%s+$", "")
	real.exec({ "mkdir", "-p", tmp .. "/docs/plans/completed" })
	local file = tmp .. "/docs/plans/20261202-tabs.md"
	local f = assert(io.open(file, "w"))
	f:write("# Tabs\n\n### Task 1: Parser\n- [x] a\n#### Notes\n- [x] b\n\n### Task 2: Draw\n- [ ] a\n\n### Task 3b: Docs\n- [ ] a\n\n## Post\n- [ ] manual\n")
	f:close()
	local start = P.epoch("2026-12-02T10:00:00Z")
	local function rec(sec, r)
		r.timestamp, r.cwd = string.format("2026-12-02T10:%02d:%02dZ", math.floor(sec / 60), sec % 60), tmp
		return r
	end
	local function state_with(args)
		local s = P.new_state()
		P.record(s, rec(0, { type = "user", message = { content = "Run it" } }))
		P.record(s, rec(1, use("k1", "Skill", { skill = "rex-flow:exec", args = args })))
		P.record(s, rec(2, use("k2", "Read", { file_path = file })))
		return s
	end
	local function view(s, now, agents)
		return P.plans.view(s.plan, { root = tmp, agents = agents, now = start + now, working = P.running(s), live = function(a)
			return not a.finished
		end })
	end
	local worker = { description = "Task 2: Draw", start = start + 10 }
	local s = state_with("docs/plans/20261202-tabs.md")
	local v = view(s, 20, { worker })
	equal(v.done .. "/" .. v.total, "2/4", "checkboxes, without those after the tasks")
	equal(v.tasks[1].state .. v.tasks[2].state .. v.tasks[3].state, "donerunningwaiting", "the tasks' states")
	local shown = plain(P.info_lines(s, 60, { now = start + 20, plan = v }))
	has(shown, "PLAN", "the Plan box")
	has(shown, "● 2 Draw", "its running task")
	equal(view(state_with(""), 20, {}).name, "20261202-tabs", "the path from a later call when the skill got none")
	P.record(s, rec(30, { type = "assistant", message = { content = { { type = "text", text = "--- Review phase 2: Smells ---" } } } }))
	equal(view(s, 40, {}).phase, "review 2: Smells", "the review phase")
	P.record(s, rec(60, { type = "system", subtype = "turn_duration", durationMs = 60000 }))
	equal(view(s, 70, {}).state, "paused", "nothing runs")
	equal(view(s, 700, {}), nil, "a quiet plan goes after 10 minutes")
	equal(view(s, 700, { worker }).state, "running", "unless a subagent runs")
	P.record(s, rec(90, use("k3", "Bash", { command = "git mv docs/plans/20261202-tabs.md docs/plans/completed/" })))
	P.record(s, rec(91, result("k3", "ok")))
	os.rename(file, tmp .. "/docs/plans/completed/20261202-tabs.md")
	equal(s.plan.done_at, start + 91, "the move ends the run")
	equal(view(s, 100, {}).state, "done", "a moved plan is done")
	equal(view(s, 800, { worker }), nil, "and goes after 10 minutes, whatever runs")
	local other = P.new_state()
	P.record(other, rec(0, use("k4", "Skill", { skill = "rex-flow:plan", args = "x.md" })))
	equal(other.plan, nil, "other skills run no plan")
	local long = {}
	for i = 1, 12 do
		long[i] = { id = tostring(i), title = "t", state = i <= 4 and "done" or i == 5 and "running" or "waiting" }
	end
	local rows, done, waiting = P.plans.shown(long)
	equal(#rows .. "," .. done .. "," .. waiting, "7,4,1", "a long plan's rows")
	real.exec({ "rm", "-rf", tmp })
end

-- External agents in AGENTS: Hub runs, newest first, marked ↗ with their agent.
do
	local now = 1000
	local runs = {
		{ run = { id = "codex-1", agent = "codex", mode = "oneshot", task = "Review auth", status = "done", started = 900, finished = 960, layer_state = "closed", result_file = "/x.md" },
			has_output = true, answer = "All good." },
		{ run = { id = "agy-2", agent = "agy", mode = "interactive", task = "Explain TOKEN=abc123", status = "running", started = 980, layer_state = "minimized" } },
	}
	local lines = P.info_lines(P.new_state(), 60, { now = now, hub_runs = runs, open_hub = { ["agy-2"] = true, ["codex-1"] = true } })
	local shown = plain(lines)
	has(shown, "AGENTS · 1 running", "the box's running count")
	has(shown, "0 own · ↗ 2 external", "and how many are own and external")
	equal(shown:find("agy", 1, true) < shown:find("codex", 1, true), true, "newest run first")
	has(shown, "✓ 1: ↗ codex Review auth", "a done oneshot run, numbered")
	has(shown, "1:00", "its time")
	has(shown, "● 2: ↗⇄ agy", "a running interactive run")
	hasnt(shown, "oneshot", "no mode names")
	hasnt(shown, "abc123", "a secret in a task is masked")
	has(shown, "running · float minimized", "an open run's state")
	has(shown, "[Open]  [Stop]", "an open run's float controls")
	has(shown, "[View output]", "a finished run's output")
	has(shown, "All good.", "the start of its answer")
	local mine = P.new_agent("a1")
	mine.description, mine.start, mine.last, mine.finished = "Audit docs", 970, 990, true
	local mixed = P.info_lines(P.new_state(), 60, { now = now, agents = { mine }, hub_runs = runs })
	local text = plain(mixed)
	has(text, "1 own · ↗ 2 external", "own and external agents counted apart")
	equal(text:find("3: ↗⇄ agy", 1, true) < text:find("2: Audit docs", 1, true) and text:find("2: Audit docs", 1, true) < text:find("1: ↗ codex", 1, true), true,
		"in one list by start, the own one without ↗")
	for i, l in ipairs(mixed) do
		equal(P.width(l) <= 60, true, "row " .. i .. " fits")
	end
	has(plain(P.info_lines(P.new_state(), 60, { now = now, agents = { mine } })), "1 total", "only own agents: just the total")
	local kinds = {}
	for _, a in pairs(lines.actions) do
		if a.kind then
			kinds[a.kind] = (kinds[a.kind] or 0) + 1
		end
		for _, r in ipairs(a.ranges or {}) do
			kinds[r.action.kind] = (kinds[r.action.kind] or 0) + 1
			equal(type(r.from), "number", "a button's start column")
		end
	end
	equal(kinds.hub_row, 2, "a click on a run opens it")
	equal(kinds.hub_open, 1, "Open")
	equal(kinds.hub_view, 1, "View output")
	equal(lines.other_ticking, true, "a running run ticks the clock")
	local function has_hub(l)
		for _, sec in ipairs(l.sections) do
			if sec.name == "Agents" then
				return true
			end
		end
		return false
	end
	equal(has_hub(lines), true, "an AGENTS box with runs")
	equal(has_hub(P.info_lines(P.new_state(), 60, { now = now })), false, "no AGENTS box without runs")
end

-- Interactive runs: their symbols, docked or in a float, and
-- Dock and Float, which call rex-flow's actions; Enter on CHAT and a click on
-- a chat row open the Dashboard on the workspace.
do
	local now = 1000
	local runs = {
		{ run = { id = "i-1", agent = "codex", mode = "interactive", task = "Explain", status = "running", started = 950, layer_state = "minimized" } },
		{ run = { id = "d-1", agent = "codex", mode = "interactive", task = "", status = "running", started = 990, layer_state = "docked" } },
	}
	local open = { ["i-1"] = true, ["d-1"] = true }
	local lines = P.info_lines(P.new_state(), 60, { now = now, hub_runs = runs, open_hub = open })
	local shown = plain(lines)
	has(shown, "1: ↗⇄ codex Explain", "an interactive run")
	has(shown, "2: ↗⇄⧉ codex", "a docked one")
	has(shown, "running · docked", "its state")
	hasnt(shown, "→", "no oneshot arrow")
	local buttons = {}
	for _, a in pairs(lines.actions) do
		for _, r in ipairs(a.ranges or {}) do
			buttons[#buttons + 1] = r.action.kind .. ":" .. r.action.id
		end
	end
	table.sort(buttons)
	equal(table.concat(buttons, " "), "hub_dock:i-1 hub_float:d-1 hub_open:d-1 hub_open:i-1 hub_stop:d-1 hub_stop:i-1",
		"Dock on a float, Float on a docked run")
	runs[1].run.status = "done"
	runs[1].run.mode = "oneshot"
	hasnt(plain(P.info_lines(P.new_state(), 60, { now = now, hub_runs = { runs[1] }, open_hub = open })), "[Dock]", "no Dock on a finished run")

	-- The actions run `rex do` in the background; the stub stands in for Rex.
	-- Other tabs' background commands still run.
	local start, ran = rex.exec.start, {}
	rex.exec.start = function(argv, opts)
		if argv[3] ~= "do" then
			return start(argv, opts)
		end
		ran[#ran + 1] = table.concat(argv, " ", 4)
		return { wait = function()
			return { ok = true, code = 0, stdout = "" }
		end }
	end
	local function drain()
		for _ = 1, 20 do
			P.step_tasks()
		end
	end
	local ok, err = pcall(function()
		P.act({ kind = "hub_dock", id = "p-1" })
		P.act({ kind = "hub_float", id = "d-1" })
		P.act({ kind = "dashboard", ws = "ws-ab12" })
		drain()
		table.sort(ran)
		equal(table.concat(ran, " | "), "hub_dock id=p-1 | hub_float id=d-1 | rex_sidecar_dashboard workspace=ws-ab12", "Dock, Float and the Dashboard")
		ran = {}
		local saved = { chat = P.panel.chat, gathered = P.panel.gathered, members = P.panel.members, tab = P.panel.tab, focus = P.panel.focus.Session }
		P.panel.chat, P.panel.gathered, P.panel.members, P.panel.tab = { ws = "ws-ab12", messages = { { id = "m1", from = "claude-1", kind = "note", text = "hi" } } }, true, { { block_id = "z", agent = "claude" } }, "Session"
		P.panel.focus.Session, P.panel.cache = "Chat", nil
		P.key("\r")
		drain()
		equal(table.concat(ran, " | "), "rex_sidecar_dashboard workspace=ws-ab12", "Enter on CHAT opens the Dashboard")
		P.panel.chat, P.panel.gathered, P.panel.members, P.panel.tab = saved.chat, saved.gathered, saved.members, saved.tab
		P.panel.focus.Session, P.panel.cache = saved.focus, nil
	end)
	rex.exec.start = start
	if not ok then
		error(err, 0)
	end
end

-- Hub runs: one comes in with its run file, and goes once the file is gone.
do
	local stub = rex
	rex = real
	local hub_dir = real.exec({ "mktemp", "-d" }).stdout:gsub("%s+$", "")
	REX_HUB_STATE_DIR = hub_dir
	local f = assert(io.open(hub_dir .. "/agy-1.json", "w"))
	f:write(real.json.encode({ id = "agy-1", agent = "agy", mode = "interactive", task = "Review", parent_block_id = "block:p",
		started = 100, status = "running", layer_state = "minimized" }))
	f:close()
	local was = P.panel.claude
	P.panel.claude = "block:p"
	local s = P.new_state()
	P.read_hub_runs(s)
	equal(#s.hub_list, 1, "a Hub run")
	equal(s.hub_list[1].run.status, "running", "it's running")
	equal(s.agents == nil or next(s.agents) == nil, true, "it isn't an agent")
	local entry = s.hub_list[1]
	P.read_hub_runs(s)
	equal(s.hub_list[1], entry, "an unchanged run keeps its entry")
	f = assert(io.open(hub_dir .. "/agy-1.json", "w"))
	f:write(real.json.encode({ id = "agy-1", agent = "agy", mode = "interactive", task = "Review", parent_block_id = "block:p",
		started = 100, status = "running", layer_state = "minimized", layer_id = "layer:gone" }))
	f:close()
	P.panel.layer_ids = { ["layer:other"] = true }
	P.read_hub_runs(s)
	equal(s.hub_list[1].run.status, "stopped", "a run whose float is gone shows as stopped")
	P.panel.layer_ids = { ["layer:gone"] = true }
	P.read_hub_runs(s)
	equal(s.hub_list[1].run.status, "running", "a run whose float is there keeps running")
	-- Docked in a split, its pane is tiled and its float is gone.
	f = assert(io.open(hub_dir .. "/agy-1.json", "w"))
	f:write(real.json.encode({ id = "agy-1", agent = "agy", mode = "interactive", task = "Review", parent_block_id = "block:p",
		started = 100, status = "running", layer_state = "minimized", layer_id = "layer:gone", child_block_id = "block:c", placement = "docked" }))
	f:close()
	P.panel.layer_ids, P.panel.tiled_ids = { ["layer:other"] = true }, { ["block:c"] = true }
	P.read_hub_runs(s)
	local r = s.hub_list[1].run
	equal(r.status .. " " .. r.layer_state, "running docked", "a docked run keeps running, docked")
	f = assert(io.open(hub_dir .. "/codex-1.json", "w"))
	f:write(real.json.encode({ id = "codex-1", agent = "codex", mode = "partner", task = "Review", parent_block_id = "block:p",
		started = 100, status = "running", layer_state = "minimized", child_block_id = "block:q" }))
	f:close()
	P.read_hub_runs(s)
	equal(#s.hub_list .. " " .. s.hub_list[1].run.id, "1 agy-1", "a partner isn't an agent call")
	real.exec({ "rm", "-f", hub_dir .. "/codex-1.json" })
	P.panel.layer_ids, P.panel.tiled_ids = nil, nil
	real.exec({ "rm", "-f", hub_dir .. "/agy-1.json" })
	P.read_hub_runs(s)
	equal(#s.hub_list, 0, "a run whose file is gone is dropped")
	P.panel.claude = was
	REX_HUB_STATE_DIR = nil
	real.exec({ "rm", "-rf", hub_dir })
	rex = stub
end

-- The panel keeps running when a Rex call returns an error.
do
	local saved = { call = rex.call, start = rex.exec.start, path = P.leaf.path, session = P.panel.session_id, block = P.panel.block_id }
	P.panel.session_id, P.panel.block_id = "session:p", "block:p"
	rex.call = function()
		return nil, "session gone"
	end
	equal(P.check_visible(), true, "a failed session.view counts as visible")
	equal(P.panel.layer_ids, nil, "and knows no floats")
	local patch = os.tmpname()
	assert(io.open(patch, "w")):close()
	equal(P.open_float("Diff: x", { P.dir .. "diff-view", "patch", patch }, "/"), "session gone", "a float that can't open says why")
	equal(io.open(patch, "r"), nil, "and its diff file is removed, as diff-view never reads it")
	local started = 0
	rex.exec.start = function(argv)
		if argv[4] == "rex_sidecar_leaf_install" then
			started = started + 1
		end
		return nil, "no such file"
	end
	P.leaf.path = function() end
	P.offer_leaf()
	P.offer_leaf()
	equal(started, 2, "a leaf offer that fails to start is tried again")
	equal(coroutine.wrap(function() return P.run({ "/nonexistent" }) end)(), nil, "a command that fails to start gives nothing")
	rex.call, rex.exec.start, P.leaf.path, P.panel.session_id, P.panel.block_id = saved.call, saved.start, saved.path, saved.session, saved.block
end

-- Memory bounds: history caps, trimmed tool inputs, subagent answer cap and large tool_result skip.
do
	local capped = P.new_state("claude")
	capped.at = "2026-01-01T00:00:00Z"
	for i = 1, 250 do
		capped.seq = i * 2 - 1
		if i > 1 then
			capped.at = string.format("2026-01-01T00:%02d:%02dZ", math.floor(i / 60), i % 60)
		end
		P.add_prompt(capped, "prompt " .. i)
		capped.seq = i * 2
		P.reply(capped, "reply " .. i)
		P.command_ran(capped, "go test ./pkg" .. i, true, "fail " .. i)
	end
	equal(#capped.prompts, 200, "prompts capped at 200")
	equal(capped.prompts[1].text, "prompt 51", "oldest kept prompt")
	equal(capped.first_prompt_at, P.epoch("2026-01-01T00:00:00Z"), "first prompt timestamp preserved after cap")
	equal(#capped.responses, 100, "responses capped at 100")
	equal(capped.responses[1].text, "reply 151", "oldest kept response")
	equal(#capped.tests, 200, "tests capped at 200")
	equal(#capped.failures, 200, "failures capped at 200")

	local trimmed = P.new_state("claude")
	P.record(trimmed, {
		type = "assistant",
		timestamp = "2026-01-01T00:00:01Z",
		message = {
			content = {
				{ type = "tool_use", id = "w1", name = "Write", input = { file_path = "/src/app/a.go", content = string.rep("x", 10000) } },
				{ type = "tool_use", id = "m1", name = "SendMessage", input = { to = "lead", content = "ready" } },
			},
		},
	})
	equal(trimmed.tools["w1"].input.file_path, "/src/app/a.go", "Write retains file_path")
	equal(trimmed.tools["w1"].input.content, nil, "Write drops large content payload")
	equal(trimmed.tools["m1"].input.content, "ready", "SendMessage retains content")

	local tmp = os.tmpname()
	local f = assert(io.open(tmp, "wb"))
	f:write(real.json.encode({
		type = "assistant",
		timestamp = "2026-01-01T00:00:01Z",
		message = {
			content = {
				{ type = "tool_use", id = "c1", name = "Write", input = { file_path = "/src/app/b.go", content = string.rep("y", 5000) } },
				{ type = "tool_use", id = "c2", name = "Bash", input = { command = "go test ./..." } },
				{ type = "text", text = string.rep("z", 1200) },
			},
		},
	}) .. "\n")
	f:write(real.json.encode({
		type = "user",
		timestamp = "2026-01-01T00:00:05Z",
		message = {
			content = {
				{ type = "tool_result", tool_use_id = "c1", content = string.rep("output ", 500) },
			},
		},
	}) .. "\n")
	f:write(real.json.encode({
		type = "user",
		timestamp = "2026-01-01T00:00:09Z",
		permissionDecision = { decision = "accept", source = "config", reasonType = "classifier" },
		message = {
			content = {
				{ type = "tool_result", tool_use_id = "c2", content = string.rep("pass ", 500) },
			},
		},
	}) .. "\n")
	f:close()

	local sub = P.new_agent("sub1", "claude")
	local gate = P.new_gate()
	P.read_agent(sub, tmp, gate)
	os.remove(tmp)
	equal(sub.calls["c1"], nil, "skipped large subagent tool_result still frees call entry")
	equal(sub.calls["c2"], nil, "permissionDecision tool_result decoded and freed")
	equal(gate.total, 1, "large tool_result with permissionDecision still counted in gate")
	equal(sub.last, P.epoch("2026-01-01T00:00:09Z"), "subagent last timestamp updated")
	equal(#sub.answer, 512, "oversized subagent answer truncated to 512 bytes")
end

return "rex-sidecar: all tests passed"
