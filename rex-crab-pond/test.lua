-- Run: rex do ~/.config/rex/extensions/rex-crab-pond/test.lua
-- Mocks the Rex API: it doesn't touch live sessions or panes.
local real = rex
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local function terminal(id, window, label)
	return {
		block_id = id,
		window_id = window,
		label = label or "shell",
		creator_name = "com.superlogical.terminal",
		placement = "placed",
	}
end

local clients, blocks, processes, splits, closed, handlers, timers, stopped, next_id, resized, calls, disown_err, logged

local function reset()
	clients, splits, closed, handlers, timers, stopped, next_id, resized = {}, {}, {}, {}, {}, false, 0, {}
	calls, disown_err, logged = {}, nil, {}
	blocks = {
		terminal("block:1", "window:1"),
		terminal("block:2", "window:1"),
		terminal("block:3", "window:2"),
		terminal("block:9", "window:1", "Crabs"),
	}
	processes = {
		["block:1"] = { foreground = { argv0 = "claude", cwd = "/src/app" } },
		["block:2"] = { foreground = { argv0 = "-zsh", cwd = "/src/app" } },
	}
end


-- settings.json in a throwaway folder, never the real one.
local test_base = real.exec({ "mktemp", "-d" }).stdout:gsub("%s+$", "") .. "/"
REX_CRAB_POND_TEST_BASE = test_base
local S = dofile(dir .. "settings.lua")

--- The window a new split's anchor is in.
local anchor_windows = { ["split:root"] = "window:1", ["block:3"] = "window:2" }

local function forget(block_id)
	local kept = {}
	for _, b in ipairs(blocks) do
		if b.block_id ~= block_id then
			kept[#kept + 1] = b
		end
	end
	blocks = kept
end

local function run()
	local ok, err = pcall(assert(loadfile(dir .. "watcher.lua")))
	if not ok and err ~= "STOP" then
		error(err, 0)
	end
end

local function foreground(block_id, argv0, ancestors)
	handlers["terminal.process_changed"](
		{ session_id = "session:1", block_id = block_id },
		{ foreground = { argv0 = argv0, cwd = "/src/app" }, ancestors = ancestors }
	)
end

local function user_closes(block_id)
	forget(block_id)
	handlers["block_closed"]({ session_id = "session:1" }, { block_id = block_id })
end

local function fire()
	local due = timers
	timers = {}
	for _, fn in ipairs(due) do
		fn()
	end
end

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
			return {
				windows = {
					{ window_id = "window:1", layers = { { kind = "tiled", layout = { split = { split_id = "split:root" } } } } },
					{ window_id = "window:2", layers = { { kind = "tiled", layout = { block_id = "block:3" } } } },
				},
			}
		elseif method == "session.new_split" then
			next_id = next_id + 1
			table.insert(splits, params)
			local id = "block:crabs" .. next_id
			table.insert(blocks, terminal(id, anchor_windows[params.anchor_id], params.layout.block.label))
			return { block_ids = { id } }
		elseif method == "block.close" then
			table.insert(closed, params.block_id)
			forget(params.block_id)
			return {}
		elseif method == "session.disown_block" then
			if disown_err then
				return nil, disown_err
			end
			return { blocks = {} }
		elseif method == "session.resize_pane" then
			table.insert(resized, params)
			return {}
		end
		error("unexpected call " .. method)
	end,
	block = {
		call = function(_, _, params)
			return processes[params.block_id]
		end,
	},
	on = function(event, fn)
		handlers[event] = fn
	end,
	after = function(_, fn)
		table.insert(timers, fn)
	end,
	log = function(level, msg)
		logged[#logged + 1] = level .. ": " .. msg
	end,
	json = real.json,
	stop = function()
		stopped = true
		error("STOP", 0)
	end,
}

local ok, err = pcall(function()
	-- At start, closes stale crab panes and opens one along the bottom of a
	-- tab running Claude.
	reset()
	run()
	equal(closed[1], "block:9", "stale pane closed")
	equal(#splits, 1, "panes opened at start")
	local split = splits[1]
	equal(split.anchor_id, "split:root", "anchor spans the tab")
	equal(split.direction, "vertical", "direction")
	equal(split.side, "after", "side")
	equal(split.ratio, 0.912, "ratio")
	equal(split.focus, false, "focus")
	equal(split.layout.block.label, "Crabs", "label")
	equal(split.layout.block.options.command[4], dir .. "pond.lua", "viewer")
	equal(split.layout.block.options.shell, "none", "no shell")
	local disown
	for i, c in ipairs(calls) do
		if c.method == "session.new_split" then
			disown = calls[i + 1]
		end
	end
	equal(disown and disown.method, "session.disown_block", "the new pane is handed to the app right away")
	equal(disown.params.session_id, "session:1", "in its session")
	equal(#disown.params.block_ids, 1, "only the new pane")
	equal(disown.params.block_ids[1], "block:crabs1", "the new pane")
	fire()
	equal(resized[1].before_block_id, "block:1", "resized above")
	equal(resized[1].after_block_id, "block:crabs1", "resized below")
	equal(resized[1].direction, "vertical", "resized direction")
	equal(resized[1].ratio, 0.912, "resized ratio")

	-- Another pane opening or closing in the session puts the crab pane
	-- back to its share, which the app's re-balancing undoes.
	handlers["block_created"]({ session_id = "session:1" }, { block_id = "block:changes" })
	fire()
	equal(#resized, 2, "resized after a pane opened")
	equal(resized[2].after_block_id, "block:crabs1", "crab pane resized after a pane opened")
	equal(resized[2].ratio, 0.912, "ratio after a pane opened")
	user_closes("block:changes")
	fire()
	equal(#resized, 3, "resized after a pane closed")
	handlers["block_created"]({ session_id = "session:2" }, { block_id = "block:other" })
	fire()
	equal(#resized, 3, "resized for another session")

	-- A second Claude in the tab shares the pane, which closes with the last.
	foreground("block:2", "claude")
	equal(#splits, 1, "panes for a second Claude")
	foreground("block:1", "-zsh")
	equal(#closed, 1, "closed while a Claude runs")
	foreground("block:2", "git", { { argv0 = "claude" } })
	equal(#closed, 1, "closed while Claude runs a command")
	foreground("block:2", "-zsh")
	equal(closed[2], "block:crabs1", "closed with the last Claude")

	-- A tab with one pane is anchored on that pane.
	foreground("block:3", "claude")
	equal(splits[2].anchor_id, "block:3", "anchor of a one-pane tab")

	-- A pane the user closes stays closed until the tab has no Claude.
	user_closes("block:crabs2")
	foreground("block:3", "-zsh")
	equal(#closed, 2, "closed a pane that is already gone")
	foreground("block:3", "claude")
	equal(#splits, 3, "pane for the tab's next Claude")
	foreground("block:1", "claude")
	equal(#splits, 4, "pane for window 1")
	user_closes("block:crabs4")
	foreground("block:1", "-zsh")
	foreground("block:1", "claude")
	equal(#splits, 5, "pane in window 1 again")

	-- Closing the Claude pane counts as Claude exiting.
	user_closes("block:1")
	equal(closed[3], "block:crabs5", "closed with the Claude pane")

	-- A pane whose login shell execs Claude is found by the recheck.
	fire()
	processes["block:2"] = { foreground = { argv0 = "claude", cwd = "/src/app" } }
	foreground("block:2", "/bin/zsh")
	equal(#splits, 5, "pane before the recheck")
	fire()
	equal(#splits, 6, "pane after the recheck")

	-- A second copy quits.
	reset()
	clients = { { info = { label = "rex-crab-pond" } } }
	run()
	equal(stopped, true, "second copy stopped")
	equal(#splits, 0, "second copy's panes")

	-- Codex counts as an agent too: it keeps the pane open with Claude gone.
	reset()
	run()
	equal(#splits, 1, "pane for the tab's Claude")
	local stale = #closed
	foreground("block:2", "/opt/homebrew/bin/codex")
	foreground("block:1", "-zsh")
	equal(#closed, stale, "kept open while Codex runs")
	foreground("block:2", "-zsh")
	equal(closed[stale + 1], "block:crabs1", "closed with the last agent, a Codex")

	-- Cursor counts as an agent under either of its program names.
	reset()
	run()
	stale = #closed
	foreground("block:2", "/Users/me/.local/bin/cursor-agent")
	foreground("block:1", "-zsh")
	equal(#closed, stale, "kept open while cursor-agent runs")
	foreground("block:2", "agent")
	equal(#closed, stale, "kept open while Cursor runs as agent")
	foreground("block:2", "git", { { argv0 = "agent" } })
	equal(#closed, stale, "kept open while Cursor runs a command")
	foreground("block:2", "-zsh")
	equal(closed[stale + 1], "block:crabs1", "closed with the last agent, a Cursor")

	-- A failed hand-over is logged, and the pane stays.
	reset()
	disown_err = "bad_request"
	run()
	equal(#splits, 1, "pane opened although the hand-over failed")
	equal(logged[1], "warn: handing a crab pane to the app: bad_request", "failed hand-over logged")
	foreground("block:1", "-zsh")
	equal(closed[#closed], "block:crabs1", "that pane still closes with its agent")

	-- Settings: on until turned off.
	equal(S.auto_show(test_base), true, "on with no settings file")
	S.set_auto_show(test_base, false)
	equal(S.auto_show(test_base), false, "saved off")
	local bad = assert(io.open(test_base .. "settings.json", "w"))
	bad:write("{not json")
	bad:close()
	equal(S.auto_show(test_base), true, "a corrupt settings file reads as the defaults")
	S.set_auto_show(test_base, false)
	equal(S.auto_show(test_base), false, "and is replaced on the next save")
	equal(real.exec({ "/bin/ls", test_base }).stdout, "settings.json\n", "no temporary file left")

	-- The palette actions, from init.lua.
	local actions, started, picks, pick_answer = {}, 0, {}, nil
	rex.action = function(spec)
		actions[spec.name] = spec
	end
	rex.exec = {
		start = function()
			started = started + 1
		end,
	}
	rex.ui = {
		pick = function(spec)
			picks[#picks + 1] = spec
			return pick_answer
		end,
	}
	REX_CRAB_POND_TEST_DIR = dir
	dofile(dir .. "init.lua")
	REX_CRAB_POND_TEST_DIR = nil
	equal(started, 1, "watcher started")
	local toggle_action = actions.rex_crab_pond_toggle
	local auto_show = actions.rex_crab_pond_auto_show
	equal(auto_show.title, "Crabs Pane Auto-Show", "fixed title")
	equal(auto_show.args.on, "boolean?", "on argument")

	--- Runs the toggle from a pane, then delivers the events it causes.
	local function toggle(block_id)
		local before_splits, before_closed = #splits, #closed
		local result = toggle_action.run({ session_id = "session:1", block_id = block_id, origin = "palette" }, {})
		if #splits > before_splits then
			handlers["block_created"]({ session_id = "session:1" }, { block_id = "block:crabs" .. next_id })
		end
		for i = before_closed + 1, #closed do
			handlers["block_closed"]({ session_id = "session:1" }, { block_id = closed[i] })
		end
		return result
	end

	-- Auto-show off: no pane until asked for one.
	reset()
	run()
	equal(#splits, 0, "no pane with auto-show off")
	equal(toggle("block:1").shown, true, "shown in the Claude tab")
	equal(#splits, 1, "one pane")
	equal(splits[1].anchor_id, "split:root", "the action's pane spans the tab")
	equal(splits[1].layout.block.label, "Crabs", "the action's pane label")
	equal(splits[1].layout.block.options.command[4], dir .. "pond.lua", "the action's viewer")
	fire()
	equal(resized[#resized].before_block_id, "block:1", "the action's pane resized below Claude")
	equal(resized[#resized].after_block_id, "block:crabs1", "the action's pane keeps its share")
	equal(toggle("block:2").shown, false, "toggled off from another pane in the tab")
	equal(closed[#closed], "block:crabs1", "toggled off: closed")
	toggle("block:2")
	equal(#splits, 2, "toggled on again")
	toggle("block:crabs2")
	equal(closed[#closed], "block:crabs2", "toggled off from the crab pane itself")
	toggle("block:1")
	foreground("block:1", "-zsh")
	equal(closed[#closed], "block:crabs3", "an adopted pane closes with the last Claude")

	-- A pane the user closes is forgotten: the next one is adopted too.
	reset()
	run()
	toggle("block:1")
	user_closes("block:crabs1")
	toggle("block:1")
	equal(#splits, 2, "shown again after being closed")
	local closes = #closed
	foreground("block:1", "-zsh")
	equal(#closed, closes + 1, "only the adopted pane closed")
	equal(closed[#closed], "block:crabs2", "the new pane, not the one already gone")

	-- No duplicates: a second crab pane in a tab that has one is closed.
	reset()
	run()
	toggle("block:1")
	table.insert(blocks, terminal("block:extra", "window:1", "Crabs"))
	handlers["block_created"]({ session_id = "session:1" }, { block_id = "block:extra" })
	equal(closed[#closed], "block:extra", "second pane closed")
	handlers["block_closed"]({ session_id = "session:1" }, { block_id = "block:extra" })
	foreground("block:1", "-zsh")
	equal(closed[#closed], "block:crabs1", "the first one still closes with Claude")

	-- The watcher's own panes aren't taken for duplicates.
	S.set_auto_show(test_base, true)
	reset()
	run()
	handlers["block_created"]({ session_id = "session:1" }, { block_id = "block:crabs1" })
	equal(#closed, 1, "only the stale pane closed")
	S.set_auto_show(test_base, false)

	-- A tab without Claude can have one; it isn't closed when an agent leaves
	-- and is forgotten when it's closed.
	reset()
	run()
	toggle("block:3")
	equal(#splits, 1, "shown in a tab without Claude")
	equal(splits[1].anchor_id, "block:3", "anchored on the tab's one pane")
	fire()
	equal(resized[#resized].before_block_id, "block:3", "resized below the tab's pane")
	equal(resized[#resized].after_block_id, "block:crabs1", "a pane in a tab without Claude keeps its share")
	foreground("block:3", "claude")
	equal(#splits, 1, "a Claude starting there uses it")
	foreground("block:3", "-zsh")
	equal(closed[#closed], "block:crabs1", "and closes it when it exits")
	toggle("block:3")
	equal(#splits, 2, "shown again after being closed")
	toggle("block:3")
	equal(closed[#closed], "block:crabs2", "and hidden again")

	-- A Hub pane gets none.
	reset()
	run()
	table.insert(blocks, terminal("block:hub", "window:2", "Hub: task"))
	equal(toggle("block:hub").shown, false, "nothing from a Hub pane")
	equal(#splits, 0, "no pane for a Hub pane")

	-- Auto-show: the argument sets it, the palette picks, the CLI doesn't prompt.
	equal(auto_show.run({ origin = "api" }, { on = true }).auto_show, true, "on=true")
	equal(S.auto_show(test_base), true, "saved on")
	equal(auto_show.run({ origin = "api" }, { on = false }).auto_show, false, "on=false")
	equal(S.auto_show(test_base), false, "saved off again")
	equal(auto_show.run({ origin = "api" }, {}).auto_show, false, "no argument from the CLI: unchanged")
	equal(#picks, 0, "no prompt from the CLI")
	pick_answer = "on"
	equal(auto_show.run({ origin = "palette" }, {}).auto_show, true, "picked on")
	equal(picks[1].items[2].detail, "current", "the current value is marked")
	equal(picks[1].items[1].detail, nil, "only the current value")
	pick_answer = nil
	equal(auto_show.run({ origin = "key" }, {}).auto_show, true, "cancelled: unchanged")
	equal(picks[2].items[1].detail, "current", "marked after the change")
	S.set_auto_show(test_base, true)
end)
rex = real
real.exec({ "rm", "-rf", test_base })
REX_CRAB_POND_TEST_BASE = nil
if not ok then
	error(err, 0)
end

REX_CRAB_POND_TEST = true
local P = dofile(dir .. "pond.lua")
REX_CRAB_POND_TEST = nil

ok, err = pcall(function()
	-- Programs get crabs by what they do.
	equal(P.program_kind("/opt/homebrew/bin/nvim"), "editor", "editor")
	equal(P.program_kind("-zsh"), "shell", "login shell")
	equal(P.program_kind("go"), "build", "build")
	equal(P.program_kind("/Applications/ChatGPT.app/Contents/Resources/codex"), "agent", "agent")
	equal(P.program_kind("weird"), "other", "other")
	equal(P.program_kind("(zsh)"), "shell", "exiting shell")
	equal(P.program_accent(select(2, P.program_kind("/usr/local/go/bin/go"))), "#00ADD8", "go's hat is gopher blue")
	equal(P.program_accent("make"), nil, "make has no brand colour")
	local go = P.pane_crab({ foreground = { argv0 = "go", cwd = "/src/app" } })
	equal(go.color, P.colors.build, "go's body stays build yellow")
	equal(go.accent, "#00ADD8", "go's crab carries its accent")

	-- Claude dresses by model and effort.
	equal(P.claude_outfit("claude-fable-5-1", "high"), "wizard", "fable")
	equal(P.claude_outfit("claude-opus-5-5", "max"), "scientist", "opus max")
	equal(P.claude_outfit("claude-opus-5-5", "medium"), "cowboy", "opus medium")
	equal(P.claude_outfit("claude-opus-5-5", nil), "cowboy", "opus default")
	equal(P.claude_outfit("claude-sonnet-5-5"), "musician", "sonnet")
	equal(P.claude_outfit(nil), "plain", "unknown")
	equal(P.codex_outfit("gpt-test", "medium"), "robot", "codex medium")
	equal(P.codex_outfit("gpt-test", "xhigh"), "scientist", "codex xhigh")
	equal(P.codex_outfit("gpt-test", "low"), "ninja", "codex low")
	equal(P.agent_outfit("codex", "gpt-test", nil), "robot", "codex by adapter")
	equal(P.agent_outfit("agy", "gemini-test", nil), "robot", "agy by adapter")
	local A = dofile(dir .. "../agents/init.lua")
	for _, adapter in ipairs(A.list) do
		equal(P.colors[adapter.id], adapter.theme.accent, adapter.id .. " pond colour matches adapter theme")
		equal(P.colors[adapter.id .. "_subagent"], adapter.theme.agent, adapter.id .. " subagent colour matches adapter theme")
		equal(table.concat(P.gradients[adapter.id], ","), table.concat(adapter.theme.gradient, ","), adapter.id .. " gradient matches adapter theme")
	end
	equal(P.colors.codex, "#4B7BFF", "codex blue matches sidecar")
	equal(P.colors.codex_subagent, "#93A8FF", "codex subagent periwinkle matches sidecar")
	equal(P.colors.agy, "#4285F4", "agy's colour")
	equal(#P.gradients.claude, 3, "claude Anthropic terracotta-clay gradient")
	equal(#P.gradients.agy, 4, "agy Google 4-colour gradient")
	equal(#P.gradients.codex, 2, "codex cobalt-indigo gradient")
	equal(#P.gradients.pi, 3, "pi gradient")
	equal(#P.gradients.opencode, 3, "opencode gradient")
	equal(P.agent_outfit("pi", "claude-x", "high"), "scientist", "pi dressed by its thinking level")
	equal(P.agent_outfit("opencode", "big", "low"), "ninja", "opencode dressed by its variant")
	equal(P.colors.pi ~= nil and P.colors.opencode ~= nil, true, "pi and opencode colours")

	-- Cursor: found by the adapter under both names, in its teal theme,
	-- dressed like the other non-Claude agents (it reports a model, no effort).
	equal(P.agent_pid({ foreground = { argv0 = "/Users/me/.local/bin/cursor-agent", pid = 40 } }), 40, "cursor-agent in front")
	equal(P.agent_pid({ foreground = { argv0 = "agent", pid = 41 } }), 41, "cursor as agent in front")
	equal(P.agent_pid({ foreground = { argv0 = "git", pid = 42 }, ancestors = { { argv0 = "cursor-agent", pid = 40 } } }), 40, "cursor behind")
	equal(P.agent_pid({ foreground = { argv0 = "cursor", pid = 43 } }), nil, "the editor's cursor command isn't the agent")
	equal(P.program_kind("cursor-agent"), "agent", "cursor-agent's generic kind")
	equal(P.colors.cursor, "#2DD4BF", "cursor teal")
	equal(P.colors.cursor_subagent, "#99F6E4", "cursor seafoam subagent")
	equal(#P.gradients.cursor, 3, "cursor teal gradient")
	equal(P.agent_outfit("cursor", "gpt-5", nil), "robot", "cursor dressed by its model")
	equal(P.agent_outfit("cursor", "claude-4.5-opus", nil), "robot", "a Claude model in Cursor isn't dressed as Claude Code")
	equal(P.agent_outfit("cursor", "gpt-5", "high"), "scientist", "cursor with an effort")
	equal(P.program_kind("/Users/me/.local/bin/agy"), "agent", "agy as a program")
	equal(P.agent_outfit("claude", "claude-sonnet-5-5"), "musician", "claude by adapter")
	equal(P.subagent_outfit("Explore"), "explorer", "explore subagent")
	equal(P.subagent_outfit("Plan"), "planner", "plan subagent")
	equal(P.subagent_outfit("general-purpose", "Review the crab pond diff"), "lookout", "first word that names an outfit")
	equal(P.subagent_outfit("general-purpose", "Debugging the watcher"), "diver", "word that starts with one")
	equal(P.subagent_outfit("general-purpose", "Docker setup"), "server", "longest word wins")
	equal(P.subagent_outfit("general-purpose", "Write docs"), "musician", "short word with -s")
	equal(P.subagent_outfit(nil, "digest"), P.subagent_outfit(nil, "digest"), "same outfit every time")
	local outfit = P.subagent_outfit("general-purpose", "Zebra quokka")
	equal(outfit ~= "plain" and outfit ~= "fire" and outfit ~= "sleeper", true, "random outfit, not a state's")

	-- Claude is found in the foreground or under its command.
	equal(P.claude_pid({ foreground = { argv0 = "claude", pid = 7 } }), 7, "claude in front")
	equal(P.claude_pid({ foreground = { argv0 = "git", pid = 8 }, ancestors = { { argv0 = "claude", pid = 7 } } }), 7, "claude behind")
	equal(P.claude_pid({ foreground = { argv0 = "/usr/local/bin/CLAUDE", pid = 7 } }), 7, "claude in capitals")
	equal(P.claude_pid({ foreground = { argv0 = "zsh", pid = 8 } }), nil, "no claude")
	equal(P.agent_pid({ foreground = { argv0 = "/bin/codex", pid = 9 } }), 9, "codex in front")

	-- A shell sleeps, or burns after a failed command.
	local shell = P.pane_crab({ foreground = { argv0 = "-zsh", cwd = "/src/app" } })
	equal(shell.state, "sleep", "idle shell")
	equal(shell.name, "app", "shell name")
	local failed = P.pane_crab({ foreground = { argv0 = "-zsh", cwd = "/src/app" }, last_exit = 2 })
	equal(failed.outfit, "fire", "failed shell")
	equal(failed.detail, "exit 2!", "failed detail")
	local editor = P.pane_crab({ foreground = { argv0 = "nvim", cwd = "/src/app" } })
	equal(editor.outfit, "coder", "editor outfit")
	equal(editor.state, "busy", "editor state")

	-- A crab fits 3 rows whole, and a shorter pane squeezes its body and legs
	-- before its hat.
	local S = dofile(dir .. "sprites.lua")
	local map, kept = P.row_map(12)
	equal(kept, 12, "rows in a 3-row pane")
	equal(P.crab_cols, 7, "crab width in cells")
	map, kept = P.row_map(8)
	equal(map[9], nil, "lower body dropped")
	equal(map[0], nil, "hat tip dropped")
	equal(map[1], 0, "hat kept")
	equal(map[10], 7, "legs kept")

	-- Every outfit draws, busy and asleep.
	for name in pairs(S.outfits) do
		local c = P.canvas(20, 6)
		P.draw_crab(c, 0, 0, { outfit = name, state = "busy" }, 1)
		P.draw_crab(c, 8, 12, { outfit = name, state = "sleep" }, 2)
	end

	-- A cell draws its 2 x 4 pixels in its two most common colours.
	local c = P.canvas(1, 1)
	c.px[1], c.px[2], c.px[3] = "1;1;1", "1;1;1", "2;2;2"
	local out = P.render(c)
	equal(out:find("38;2;1;1;1m", 1, true) ~= nil, true, "main colour")
	equal(out:find("48;2", 1, true), nil, "empty pixels keep the background")
	equal(out:find("\240\159\174\130", 1, true) ~= nil, true, "top quarter glyph")
	for i = 1, 8 do
		c.px[i] = i <= 5 and "1;1;1" or "2;2;2"
	end
	out = P.render(c)
	equal(out:find("38;2;1;1;1;48;2;2;2;2m", 1, true) ~= nil, true, "two colours")

	-- A builder's hard hat wears its program's brand colour, or yellow.
	local function has(canvas, rgb)
		for _, px in pairs(canvas.px) do
			if px == rgb then
				return true
			end
		end
		return false
	end
	local hat = P.canvas(P.crab_cols, 3)
	P.draw_crab(hat, 0, 0, { outfit = "builder", state = "busy", color = P.colors.build, accent = "#00ADD8" }, 0)
	equal(has(hat, "0;173;216"), true, "gopher blue hat")
	hat = P.canvas(P.crab_cols, 3)
	P.draw_crab(hat, 0, 0, { outfit = "builder", state = "busy", color = P.colors.build }, 0)
	equal(has(hat, "242;209;58"), true, "default yellow hat")

	-- Gradient crabs paint their body and label across the agent's palette stops.
	local rainbow = P.canvas(P.crab_cols, 3)
	P.draw_crab(rainbow, 0, 0, { outfit = "robot", state = "busy", color = P.colors.agy, gradient = P.gradients.agy }, 0)
	equal(has(rainbow, "66;133;244"), true, "agy crab starts in Google Blue")
	equal(has(rainbow, "52;168;83"), true, "agy crab ends in Google Green")
	local rainbow_scene = P.render(P.scene(60, 4, {
		main = { outfit = "robot", state = "busy", color = P.colors.agy, gradient = P.gradients.agy, name = "Antigravity" },
		crabs = {},
	}, 0, 0))
	equal(rainbow_scene:find("38;2;66;133;244m", 1, true) ~= nil, true, "gradient label starts blue")
	equal(rainbow_scene:find("38;2;52;168;83m", 1, true) ~= nil, true, "gradient label ends green")
	local cursor_crab = {
		outfit = P.agent_outfit("cursor", "gpt-5", nil),
		state = "busy",
		color = P.colors.cursor,
		gradient = P.gradients.cursor,
		name = "Cursor",
	}
	local teal = P.canvas(P.crab_cols, 3)
	P.draw_crab(teal, 0, 0, cursor_crab, 0)
	equal(has(teal, "13;148;136"), true, "cursor crab starts in deep teal")
	equal(has(teal, "153;246;228"), true, "cursor crab ends in seafoam")
	local cursor_scene = P.render(P.scene(60, 4, { main = cursor_crab, crabs = {} }, 0, 0))
	equal(cursor_scene:find("38;2;13;148;136m", 1, true) ~= nil, true, "cursor label starts deep teal")
	equal(cursor_scene:find("38;2;153;246;228m", 1, true) ~= nil, true, "cursor label ends seafoam")

	-- Claude's background shells become crabs named by their programs.
	local ps = {
		{ pid = 10, ppid = 1, comm = "claude" },
		{ pid = 11, ppid = 10, comm = "/bin/zsh" },
		{ pid = 12, ppid = 11, comm = "/bin/bash" },
		{ pid = 13, ppid = 12, comm = "/Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild" },
		{ pid = 14, ppid = 10, comm = "/bin/zsh" },
		{ pid = 15, ppid = 14, comm = "tail" },
		{ pid = 16, ppid = 14, comm = "ugrep" },
		{ pid = 17, ppid = 10, comm = "/bin/zsh" },
		{ pid = 18, ppid = 17, comm = "sleep" },
		{ pid = 19, ppid = 10, comm = "node" },
		{ pid = 20, ppid = 10, comm = "caffeinate" },
	}
	local tasks = P.task_crabs(10, ps)
	equal(#tasks, 3, "tasks, without MCP servers or helpers")
	equal(tasks[1].detail, "Claude's shell", "named for Claude by default")
	equal(P.task_crabs(10, ps, nil, nil, "Codex")[1].detail, "Codex's shell", "named for its agent")
	equal(tasks[1].name, "xcodebuild", "build task")
	equal(tasks[1].outfit, "builder", "build outfit")
	equal(tasks[2].name, "monitor", "monitor")
	equal(tasks[2].outfit, "lookout", "monitor outfit")
	equal(tasks[3].state, "sleep", "waiting shell")

	-- The extensions' own panes get no crab.
	equal(P.helper_pane("Crabs"), true, "the pond's pane")
	equal(P.helper_pane("Sidecar: rex"), true, "a sidecar pane")
	equal(P.helper_pane("Diff: panel.lua"), true, "a sidecar's diff float")
	equal(P.helper_pane("View: Claude's replies"), true, "a Rex View float")
	equal(P.helper_pane("shell"), false, "a shell pane")
	equal(P.helper_pane(""), false, "a pane with no label")

	-- Ports and monitors of panes that are gone are dropped.
	local kept = { a = 1, b = 2, c = 3 }
	P.prune(kept, { a = true, c = true })
	equal(kept.a, 1, "a live pane's entry stays")
	equal(kept.b, nil, "a closed pane's entry goes")
	equal(kept.c, 3, "every live entry stays")

	-- A shell started as a monitor was recorded is that monitor, named by Claude.
	local function monitored(age, at, list)
		local shell = { { pid = 30, ppid = 10, comm = "/bin/zsh", age = age }, { pid = 31, ppid = 30, comm = "sleep" } }
		return P.task_crabs(10, shell, list, 1000)[1]
	end
	local watch = { { description = "errors in deploy.log", at = 900, expires = 2000 } }
	local watched = monitored(100, 900, watch)
	equal(watched.name, "errors in deploy.log", "monitor's description")
	equal(watched.kind, "monitor", "monitor kind")
	equal(watched.outfit, "lookout", "monitor's outfit")
	equal(watched.state, "busy", "a monitor is at work, not waiting")
	equal(watched.detail, "Claude's monitor", "monitor's detail")
	equal(monitored(100, 900, { { description = "x", at = 900, expires = 950 } }).name, "waiting", "an expired monitor")
	equal(monitored(150, 900, watch).name, "waiting", "a shell started at another time")
	equal(monitored(nil, 900, watch).name, "waiting", "a shell with no known age")
	equal(monitored(100, 900, nil).name, "waiting", "no transcript")
	local two = P.task_crabs(10, {
		{ pid = 30, ppid = 10, comm = "/bin/zsh", age = 100 }, { pid = 32, ppid = 10, comm = "/bin/zsh", age = 99 },
	}, { { description = "first", at = 900, expires = 2000 }, { description = "second", at = 901, expires = 2000 } }, 1000)
	equal(two[1].name, "first", "the monitor closest in time")
	equal(two[2].name, "second", "each monitor matches one shell")

	-- Monitors come from the transcript, split across reads, with their local time.
	local T = real.json
	local function line(r)
		return T.encode(r) .. "\n"
	end
	local stream = line({ type = "api-request", tools = { { name = "Monitor" } }, timeoutMs = 1 })
		.. line({ type = "assistant", message = { content = { { type = "tool_use", id = "m1", name = "Monitor", input = { description = "CI checks", command = "secret" } } } } })
		.. line({ type = "assistant", message = { content = { { type = "tool_use", id = "b1", name = "Bash", input = { command = "ls", timeout = 5 } } } } })
		.. line({ type = "user", message = { content = { { type = "tool_result", tool_use_id = "b1" } } }, timestamp = "2026-11-03T10:00:00Z", toolUseResult = { timeoutMs = 9 } })
		.. line({ type = "user", message = { content = { { type = "tool_result", tool_use_id = "m1" } } }, timestamp = "2026-11-03T10:00:00.5Z", toolUseResult = { taskId = "t", timeoutMs = 60000 } })
	local found = P.new_monitors()
	P.feed_monitors(found, stream:sub(1, 90))
	P.feed_monitors(found, stream:sub(91))
	equal(found.partial, "", "nothing left over")
	equal(#found.list, 1, "only monitors")
	equal(found.list[1].description, "CI checks", "description from the tool call")
	equal(found.list[1].at, P.iso_time("2026-11-03T10:00:00Z"), "start")
	equal(found.list[1].expires, found.list[1].at + 60, "expiry")
	equal(found.list[1].command, nil, "the command isn't kept")

	-- Same crabs group, keeping the longest uptime; busy ones show it.
	ps[4].age, ps[2].age = 30, 90
	ps[#ps + 1] = { pid = 21, ppid = 10, comm = "/bin/zsh", age = 300 }
	ps[#ps + 1] = { pid = 22, ppid = 21, comm = "xcodebuild" }
	ps[#ps + 1] = { pid = 23, ppid = 10, comm = "/bin/zsh" }
	ps[#ps + 1] = { pid = 24, ppid = 23, comm = "sleep" }
	table.insert(ps, 1, { pid = 25, ppid = 10, comm = "/bin/zsh" })
	table.insert(ps, 2, { pid = 26, ppid = 25, comm = "sleep" })
	local grouped = P.group(P.task_crabs(10, ps))
	equal(#grouped, 3, "groups")
	equal(grouped[1].name, "xcodebuild ×2", "build group")
	equal(grouped[1].extra, "up 5m", "longest uptime")
	equal(grouped[2].name, "monitor", "busy crabs before waiting ones")
	equal(grouped[3].name, "waiting ×3", "waiting group last")
	equal(grouped[3].extra, nil, "no uptime while waiting")
	equal(P.etime("01-06:35:19"), 110119, "days in etime")
	equal(P.etime("02:17"), 137, "minutes in etime")
	equal(P.iso_time("1970-01-01T00:01:00.000Z"), 60, "ISO time")

	-- Text helpers.
	equal(P.width("crab🦀é"), 6, "width")
	equal(P.clip("crab-pond", 5), "crab…", "clip")
	equal(P.duration(8040), "2h14m", "duration")

	-- The scene: the big crab with its name, model and
	-- uptime, then pages of small crabs.
	local view = {
		main = { outfit = "cowboy", state = "busy", color = P.colors.claude, name = "demo session", detail = "Opus 5.5", extra = "up 3h51m" },
		crabs = {},
	}
	for i = 1, 12 do
		view.crabs[i] = { name = "crab" .. i, outfit = "plain", state = i % 2 == 0 and "busy" or "sleep", color = P.colors.shell }
	end
	local text = P.render(P.scene(160, 4, view, 3, 0))
	equal(text:gsub("\27%[[%d;]*[mHK]", ""):match("[^\n]*$"):find("%S"), nil, "a spare row stays blank at the bottom")
	equal(text:find("\240\156\180", 1, true) ~= nil, true, "octants drawn")
	local plain = text:gsub("\27%[[%d;]*[mHK]", "")
	equal(plain:find("demo session", 1, true) ~= nil, true, "name shown")
	local line_of = function(pos)
		local _, n = plain:sub(1, pos):gsub("\r\n", "")
		return n
	end
	equal(plain:find("Opus 5.5", 1, true) ~= nil and plain:find("up 3h51m", 1, true) ~= nil, true, "model and uptime")
	equal(plain:find("1/", 1, true), nil, "no page mark")
	local plus = plain:match("%+(%d+)")
	equal(plus ~= nil, true, "+N crab")
	local shown_crabs = select(2, plain:gsub("crab%d+", ""))
	equal(shown_crabs + tonumber(plus), 12, "+N counts the hidden crabs")
	P.render(P.scene(30, 2, { crabs = view.crabs }, 0, 0))

	-- A taller pane wraps the crabs onto more rows instead of paging.
	local tall = P.scene(160, 12, view, 3, 0)
	text = P.render(tall)
	plain = text:gsub("\27%[[%d;]*[mHK]", "")
	equal(plain:find("+", 1, true), nil, "no +N when rows fit")
	equal(plain:find("crab12", 1, true) ~= nil, true, "last crab shown")
	equal(line_of(plain:find("crab12", 1, true)) > line_of(plain:find("crab1", 1, true)), true, "crabs on a lower row")
	equal(line_of(plain:find("demo session", 1, true)), 0, "rows fill the pane, leaving the bottom row blank")

	-- A crab whose label doesn't fit after the main crab starts the next row.
	local two = { main = view.main, crabs = { { name = "second", outfit = "plain", state = "busy", color = P.colors.shell } } }
	plain = P.render(P.scene(36, 8, two, 0, 0)):gsub("\27%[[%d;]*[mHK]", "")
	equal(line_of(plain:find("second", 1, true)), line_of(plain:find("demo session", 1, true)) + 4, "wrapped to the next row")
	local one_line = P.render(P.scene(36, 4, two, 0, 0)):gsub("\27%[[%d;]*[mHK]", "")
	equal(one_line:find("second", 1, true), nil, "no room in a one-row pane")
	equal(one_line:find("+", 1, true), nil, "no +N without room")
	equal(P.render(P.scene(12, 8, { crabs = two.crabs }, 0, 0)):find("sec", 1, true) ~= nil, true, "narrow pane still shows a crab")

	-- The root status record speaks for a pane, even when a child is first.
	local status = { records = { { id = "hub", state = "blocked" }, { state = "working" } } }
	equal(P.status_record(status).state, "working", "root record")
	equal(P.status_record({ records = { { id = "hub", state = "working" } } }), nil, "no root record")
	equal(P.status_record(nil), nil, "no status")

	-- A pane listening on a port is a server with the port in its detail.
	local ports = { status = "ok", ports = { { port = 5173, address = "::1", protocol = "tcp" }, { port = 5174, address = "::1", protocol = "tcp" } } }
	local served = P.pane_crab({ foreground = { argv0 = "node", cwd = "/src/app" } }, nil, ports)
	equal(served.kind, "server", "a port makes a server")
	equal(served.outfit, "server", "server outfit")
	equal(served.color, P.colors.server, "server colour")
	equal(served.detail, ":5173", "first port in the detail")
	equal(served.name, "node", "named by its program")
	local shell_port = P.pane_crab({ foreground = { argv0 = "-zsh", cwd = "/src/app" } }, nil, ports)
	equal(shell_port.kind, "server", "a shell holding a port is a server")
	equal(shell_port.detail, ":5173", "shell's port")
	equal(P.listening_port({ status = "ok", ports = { { port = 9, protocol = "quic" } } }), nil, "unknown protocol skipped")
	equal(P.listening_port({ status = "ok", ports = {} }), nil, "no ports")
	equal(P.listening_port(false), nil, "no reply")
	local named = P.pane_crab({ foreground = { argv0 = "postgres", cwd = "/src/app" } }, nil, { status = "ok", ports = {} })
	equal(named.kind, "server", "the name list without ports")
	equal(named.detail, "app", "no port, folder detail")
	equal(P.pane_crab({ foreground = { argv0 = "node", cwd = "/src/app" } }, nil, false).kind, "build", "no ports keeps its kind")

	-- Events mark the pond dirty and gather once after a burst.
	local due, gathers = {}, 0
	local poke = P.debounce(function(delay, fn)
		equal(delay > 0, true, "debounce delay")
		due[#due + 1] = fn
	end, 0.2, function()
		gathers = gathers + 1
	end)
	local state, on = { block_id = "block:9", ports = {}, dirty = false }, {}
	P.follow(state, function(event, fn)
		on[event] = fn
	end, poke)
	for _, event in ipairs({ "terminal.size_changed", "terminal.process_changed", "terminal.program_status_changed", "active_window_changed", "session_view_changed", "terminal.ports_changed" }) do
		equal(type(on[event]), "function", event .. " handled")
	end
	on["terminal.process_changed"]({ session_id = "session:1", block_id = "block:9" }, {})
	equal(#due, 0, "the pond's own process changes ignored")
	on["terminal.process_changed"]({ session_id = "session:1", block_id = "block:2" }, {})
	equal(state.dirty, true, "dirty after an event")
	on["session_view_changed"]({ session_id = "session:1" }, { revision = 3 })
	on["terminal.size_changed"]({ session_id = "session:1", block_id = "block:9" }, { columns = 80, rows = 6 })
	equal(#due, 1, "one gather for a burst")
	due[1]()
	equal(gathers, 1, "gathered once")
	on["active_window_changed"]({ session_id = "session:1" }, { window_id = "window:2" })
	equal(#due, 2, "a later event gathers again")
	due[2]()
	equal(gathers, 2, "gathered again")
	state.dirty = false
	on["terminal.ports_changed"]({ session_id = "session:1", block_id = "block:2" }, ports)
	equal(state.ports["block:2"], ports, "ports kept per pane")
	equal(state.dirty, true, "dirty after ports change")
	equal(#due, 3, "gather after ports change")
	-- A hidden pond ignores other tabs' panes and wakes at once on a tab change.
	local woke = 0
	local hidden, hon = { block_id = "block:9", ports = {}, dirty = false, visible = false }, {}
	P.follow(hidden, function(event, fn)
		hon[event] = fn
	end, function()
		error("a hidden pond doesn't wait for the debounce")
	end, function()
		woke = woke + 1
	end)
	hon["terminal.process_changed"]({ session_id = "session:1", block_id = "block:2" }, {})
	hon["terminal.ports_changed"]({ session_id = "session:1", block_id = "block:2" }, ports)
	equal(woke, 0, "other panes don't wake a hidden pond")
	equal(hidden.ports["block:2"], ports, "but their ports are kept")
	hon["active_window_changed"]({ session_id = "session:1" }, { window_id = "window:1" })
	equal(woke, 1, "a tab change wakes it at once")
end)
if not ok then
	error(err, 0)
end
return "rex-crab-pond: all tests passed"
