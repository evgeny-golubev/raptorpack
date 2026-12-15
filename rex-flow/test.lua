-- Unit tests for rex-flow/core.lua. Runs with `rex do rex-flow/test.lua` and
-- does not touch live Rex sessions or ~/.config/rex/state/hub.

local dir = debug.getinfo(1, "S").source:match("^@?(.*/)") or "./"
local tmp = "/tmp/rex-flow-test-" .. tostring(os.time()) .. "-" .. tostring(math.random(1000, 9999))
REX_HUB_STATE_DIR = tmp

local core = dofile(dir .. "core.lua")

local function equal(got, want, msg)
	if got ~= want then
		error((msg or "mismatch") .. ": got " .. tostring(got) .. ", want " .. tostring(want), 2)
	end
end

local function list_equal(got, want, msg)
	equal(rex.json.encode(got), rex.json.encode(want), msg)
end

-- Labels
equal(core.is_hub_label("Hub: codex · Review auth"), true, "hub label detected")
equal(core.is_hub_label("Sidecar: rex"), false, "sidecar label not hub")
equal(core.is_hub_label(nil), false, "nil label not hub")
equal(core.hub_label("codex", "Review auth.lua"), "Hub: codex · Review auth.lua", "short hub label")
equal(#core.hub_label("claude", string.rep("a", 80)) < 60, true, "long hub label clipped")

-- ANSI stripping
equal(core.strip_ansi("\27[32mhello\27[0m\r\nworld"), "hello\nworld", "strip ansi")

-- Sending input: paste and Enter go in separate writes
list_equal(
	core.input_writes("a\nb\nc"),
	{ { { paste = "a\nb\nc" } }, { { key = "enter" } } },
	"a multi-line message is one paste, then one Enter"
)
list_equal(core.input_writes(nil), { { { paste = "" } }, { { key = "enter" } } }, "nil message pastes nothing")
equal(core.enter_delay > 0 and core.enter_delay < 5, true, "the Enter pause is short")

-- Last lines of a pane
local long = string.rep("x", 300)
equal(core.last_lines("a\n" .. long .. "\nb", 2), long .. "\nb", "an unwrapped long line counts as one line")
equal(core.last_lines("a\nb\nc\n\n\n  \n", 2), "b\nc", "trailing blank lines don't eat the count")
equal(core.last_lines("a\r\nb", 5), "a\nb", "fewer lines than asked returns them all")
equal(core.last_lines("tial\nb\nc", 5, true), "b\nc", "a cut head drops its partial first line")
equal(core.last_lines("one long line", 5, true), "one long line", "a cut tail of one line is kept")
equal(core.last_lines("one long line\n\n", 5, true), "one long line", "even with trailing newlines")

-- Following a cut format reply to its end
local function reader(blob, sizes)
	local reads, n = {}, 0
	return function(offset)
		n = n + 1
		reads[#reads + 1] = offset
		local size = sizes[n] or 4
		local data = blob:sub(offset + 1, offset + size)
		return { data = data, eof = offset + #data >= #blob }
	end, reads
end
local blob = "l1\nl2\nl3\nl4\nl5\nl6\n"
local read, reads = reader(blob, { 4, 2, 4 })
local text, cut = core.read_tail({ content = blob:sub(1, 6), id = 1, total = #blob }, read, 100)
equal(text, blob, "chunks are followed to the end")
equal(cut, false, "nothing skipped")
list_equal(reads, { 6, 10, 12, 16 }, "each read starts where the last ended, short reads included")
equal(core.last_lines(text, 2, cut), "l5\nl6", "newest lines kept")

read, reads = reader(blob, { 4, 4 })
text, cut = core.read_tail({ content = blob:sub(1, 3), id = 1, total = #blob }, read, 7)
equal(reads[1], #blob - 7, "the head beyond the window is skipped")
equal(cut, true, "and reported")
equal(core.last_lines(text, 5, cut), "l5\nl6", "the partial first line is dropped")

read = reader("я\nend", { 10 })
text, cut = core.read_tail({ content = "x", id = 1, total = 6 }, read, 5)
equal(text, "\nend", "a skipped head starts on a character")

equal(core.read_tail({ content = "all" }, function() error("no read expected") end, 10), "all", "an uncut reply needs no reads")
equal(core.read_tail({ content = "a", id = 1, total = 9 }, function() return nil end, 10), nil, "a failed read gives nil")
equal(core.read_tail({ content = "a", id = 1 }, function() return { data = "b", eof = false } end, 10, 3), nil, "no end in max_reads gives nil")
equal(core.read_tail({ content = "a", id = 1 }, function() return { data = "", eof = false } end, 10), "a", "an empty read ends the loop")

-- Program status: the root record, raised by a blocked or failed child
local function status_of(records)
	local s = core.pick_status(records)
	if not s then
		return "nil"
	end
	return tostring(s.state) .. "|" .. tostring(s.kind) .. "|" .. tostring(s.msg)
end
equal(status_of({ { state = "working", msg = "Thinking" } }), "working|nil|Thinking", "root only")
equal(
	status_of({ { state = "working" }, { id = "hub", state = "working" }, { id = "tool", state = "blocked", kind = "permission", msg = "Run rm?" } }),
	"blocked|permission|Run rm?",
	"a blocked child raises the root"
)
equal(status_of({ { state = "working" }, { id = "a", state = "error", msg = "x" }, { id = "b", state = "blocked" } }), "blocked|nil|nil", "blocked beats error")
equal(status_of({ { state = "blocked", kind = "question", msg = "Which?" }, { id = "a", state = "blocked", kind = "auth" } }), "blocked|question|Which?", "a blocked root keeps its own kind")
equal(status_of({ { id = "hub", state = "working" } }), "nil", "no root and nothing raised gives nil")
equal(status_of({ { id = "hub", state = "error", msg = "failed" } }), "error|nil|failed", "no root, a failed child")
equal(status_of({ { state = "sleeping", kind = "coffee" } }), "idle|nil|nil", "unknown state and kind")
equal(status_of({ { state = "working", kind = "auth" } }), "working|nil|nil", "kind only with blocked")
equal(status_of(nil), "nil", "no records")

-- Command building: oneshot vs interactive for all 6 agents
list_equal(core.build_command("claude", "oneshot", "Fix bug", "opus"), { "claude", "--model", "opus", "--output-format", "stream-json", "--verbose", "-p", "Fix bug" }, "claude oneshot")
list_equal(core.build_command("claude", "interactive", "Fix bug"), { "claude", "Fix bug" }, "claude interactive")
list_equal(core.build_command("codex", "oneshot", "Review", "gpt-5"), { "codex", "exec", "-m", "gpt-5", "Review" }, "codex oneshot")
list_equal(core.build_command("codex", "interactive", "Review"), { "codex", "Review" }, "codex interactive")
list_equal(core.build_command("agy", "oneshot", "Check"), { "agy", "-p", "Check" }, "agy oneshot")
list_equal(core.build_command("agy", "interactive", "Check"), { "agy", "-i", "Check" }, "agy interactive")
list_equal(core.build_command("pi", "oneshot", "Test"), { "pi", "-p", "Test" }, "pi oneshot")
list_equal(core.build_command("pi", "interactive", "Test"), { "pi", "Test" }, "pi interactive")
list_equal(core.build_command("opencode", "oneshot", "Audit", "m1"), { "opencode", "run", "-m", "m1", "Audit" }, "opencode oneshot")
list_equal(core.build_command("opencode", "interactive", "Audit"), { "opencode", "--prompt", "Audit" }, "opencode interactive")
list_equal(core.build_command("cursor", "oneshot", "Fix", "gpt-5"), { "cursor-agent", "-p", "--trust", "--model", "gpt-5", "Fix" }, "cursor oneshot with a model")
list_equal(core.build_command("cursor", "oneshot", "Fix"), { "cursor-agent", "-p", "--trust", "Fix" }, "cursor oneshot")
list_equal(core.build_command("cursor", "oneshot", "Fix", nil, true), { "cursor-agent", "-p", "--trust", "--mode", "ask", "Fix" }, "cursor read-only oneshot")
list_equal(core.build_command("cursor", "interactive", "Fix", nil, true), { "cursor-agent", "Fix" }, "read-only leaves interactive alone")
list_equal(core.build_command("cursor", "interactive", "Fix", "gpt-5"), { "cursor-agent", "--model", "gpt-5", "Fix" }, "cursor interactive with a model")
list_equal(core.build_command("cursor", "interactive", ""), { "cursor-agent" }, "cursor interactive without a task")

-- Only a claude oneshot streams events, unless its args pick a format
equal(select(3, core.build_command("claude", "oneshot", "x")), true, "claude oneshot streams")
equal(select(3, core.build_command("claude", "interactive", "x")), false, "claude interactive doesn't stream")
equal(select(3, core.build_command("codex", "oneshot", "x")), false, "codex doesn't stream")
for _, given in ipairs({ "--output-format json", "--output-format=json" }) do
	local argv, _, stream = core.build_command("claude", "oneshot", "x", nil, nil, given)
	equal(stream, false, "a given format isn't filtered: " .. given)
	equal(rex.json.encode(argv):find("stream-json", 1, true), nil, "a given format is kept: " .. given)
end

-- claude's event stream as float text and a saved answer
do
	local stream = dofile(dir .. "claude-stream.lua")
	local function feed(events)
		local i, shown, saved = 0, "", ""
		stream.run(function()
			i = i + 1
			local e = events[i]
			return type(e) == "table" and rex.json.encode(e) or e
		end, function(text)
			shown = shown .. text
		end, function(text, replace)
			saved = (replace and "" or saved) .. text
		end)
		return shown, saved
	end
	local function says(text, parent)
		return { type = "assistant", parent_tool_use_id = parent, message = { content = { { type = "text", text = text } } } }
	end
	local function uses(name, input, parent)
		return { type = "assistant", parent_tool_use_id = parent, message = { content = { { type = "tool_use", name = name, input = input } } } }
	end
	local init = { type = "system", subtype = "init", model = "claude-x", cwd = "/w" }

	local shown, saved = feed({
		{ type = "system", subtype = "hook_started" },
		init,
		says("Looking."),
		uses("Read", { file_path = "/w/a/b.lua" }),
		uses("Bash", { command = "ls\n\27[31m-l", description = "List" }),
		uses("Grep", { pattern = "x" }, "t1"),
		says("inner", "t1"),
		{ type = "user", message = { content = "tool result" } },
		says("Done."),
		{ type = "result", subtype = "success", is_error = false, result = "Done." },
	})
	equal(shown, "claude-x\n\nLooking.\n\n● Read a/b.lua\n● Bash ls [31m-l\n  ● Grep x\nDone.\n\n", "progress in the float")
	equal(saved, "Done.\n", "only the result is saved")

	shown, saved = feed({ init, says("So far."), "not json", "" })
	equal(saved, "So far.\n\nnot json\n", "a run ended early keeps its text")
	equal(shown, "claude-x\n\nSo far.\n\nnot json\n", "a line that isn't JSON shows as it is")

	shown, saved = feed({ init, says("So far."), { type = "result", subtype = "error_max_turns", is_error = true, errors = { "Too many turns" } } })
	equal(saved, "So far.\n\nError: Too many turns\n", "an error without a result is added to the text")

	shown, saved = feed({ init, { type = "result", is_error = true, result = "API Error" } })
	equal(shown, "claude-x\n\nAPI Error\n", "a result not shown yet is shown")
	equal(saved, "API Error\n", "and saved")

	shown = feed({ init, uses("Bash", { command = string.rep("é", 200) }) })
	equal(shown, "claude-x\n\n● Bash " .. string.rep("é", 45) .. "…\n", "a long tool line is cut between characters")
end

-- Run as a script it saves the answer and returns nothing: `rex do` would fail
-- on the module's table.
do
	local out = "/tmp/rex-flow-test-stream-" .. tostring(os.time()) .. ".md"
	local real_args, real_stdin, real_stdout = rex.args, io.stdin, io.stdout
	local lines = {
		rex.json.encode({ type = "assistant", message = { content = { { type = "text", text = "So far." } } } }),
		rex.json.encode({ type = "result", is_error = false, result = "Answer" }),
	}
	local i = 0
	rex.args = { out = out }
	io.stdin = { lines = function()
		return function()
			i = i + 1
			return lines[i]
		end
	end }
	io.stdout = { write = function() end, flush = function() end }
	local ok, result = pcall(dofile, dir .. "claude-stream.lua")
	rex.args, io.stdin, io.stdout = real_args, real_stdin, real_stdout
	equal(ok, true, "the filter runs as a script: " .. tostring(result))
	equal(result, nil, "and returns nothing")
	equal(core.read_output_file(out), "Answer", "with only the answer saved")
	os.remove(out)
end

local bad, berr = core.build_command("unknown", "oneshot", "hi")
equal(bad, nil, "unknown agent rejected")
equal(berr, "unsupported agent: unknown (expected claude, codex, agy, pi, opencode or cursor)", "unknown agent error names every agent")

local empty, eerr = core.build_command("codex", "oneshot", "")
equal(empty, nil, "empty oneshot task rejected")
equal(eerr:find("task is required", 1, true) ~= nil, true, "empty task error")

-- Extra arguments
do
	list_equal(core.split_args("--effort medium"), { "--effort", "medium" }, "split args")
	list_equal(core.split_args("  --effort   low "), { "--effort", "low" }, "split args trims and collapses spaces")
	list_equal(core.split_args(nil), {}, "nil args")
	list_equal(core.split_args("   "), {}, "blank args")
	local quoted, qerr = core.split_args("--agents '{}'")
	equal(quoted, nil, "quoted args rejected")
	equal(qerr, "args takes no quotes: split on spaces only", "quoted args error")

	list_equal(core.build_command("claude", "oneshot", "Fix bug", "opus", nil, "--effort medium"), { "claude", "--model", "opus", "--effort", "medium", "--output-format", "stream-json", "--verbose", "-p", "Fix bug" }, "claude oneshot with args")
	list_equal(core.build_command("claude", "interactive", "Fix bug", nil, nil, "--agent docs"), { "claude", "--agent", "docs", "--", "Fix bug" }, "claude interactive with args: -- keeps the task from the options")
	list_equal(core.build_command("claude", "partner", "Fix bug", nil, nil, "--add-dir /a /b"), { "claude", "--add-dir", "/a", "/b", "--", "Fix bug" }, "a variadic option doesn't take the task")
	list_equal(core.build_command("codex", "oneshot", "Review", "gpt-5", nil, "--add-dir /tmp"), { "codex", "exec", "-m", "gpt-5", "--add-dir", "/tmp", "--", "Review" }, "codex oneshot with args")
	list_equal(core.build_command("codex", "partner", "Review", nil, nil, "--search"), { "codex", "--search", "--", "Review" }, "codex partner with args")
	list_equal(core.build_command("agy", "interactive", "Check", nil, nil, "--x"), { "agy", "--x", "-i", "Check" }, "agy interactive with args")
	list_equal(core.build_command("pi", "oneshot", "Test", nil, nil, "--x"), { "pi", "--x", "-p", "Test" }, "pi oneshot with args")
	list_equal(core.build_command("opencode", "oneshot", "Audit", "m1", nil, "--agent build --auto"), { "opencode", "run", "-m", "m1", "--agent", "build", "--auto", "Audit" }, "opencode oneshot with args")
	list_equal(core.build_command("opencode", "interactive", "Audit", nil, nil, "--x"), { "opencode", "--x", "--prompt", "Audit" }, "opencode interactive with args")
	list_equal(core.build_command("cursor", "oneshot", "Fix", "gpt-5", true, "--force"), { "cursor-agent", "-p", "--trust", "--mode", "ask", "--model", "gpt-5", "--force", "Fix" }, "cursor oneshot with args")
	list_equal(core.build_command("cursor", "partner", "", nil, nil, "--force"), { "cursor-agent", "--force" }, "cursor partner without a task, with args")
	list_equal(core.build_command("claude", "oneshot", "Fix bug", "opus", nil, "  "), { "claude", "--model", "opus", "--output-format", "stream-json", "--verbose", "-p", "Fix bug" }, "blank args change nothing")
	list_equal(core.build_command("claude", "oneshot", "-v", nil, nil, "--effort low"), { "claude", "--effort", "low", "--output-format", "stream-json", "--verbose", "-p", " -v" }, "dash task still guarded with args")
	local badq, badqerr = core.build_command("claude", "oneshot", "hi", nil, nil, "--x \"y\"")
	equal(badq, nil, "quoted args rejected by build_command")
	equal(badqerr, "args takes no quotes: split on spaces only", "quoted args error from build_command")
end

-- Palette prompts
local listed = {}
for _, a in ipairs(core.agents) do
	listed[a] = true
	equal(core.supported_agents[a], true, "a listed agent is supported: " .. a)
	equal(core.build_command(a, "interactive", "x") ~= nil, true, "a listed agent builds: " .. a)
end
for a in pairs(core.supported_agents) do
	equal(listed[a], true, "a supported agent is listed: " .. a)
end
equal(core.agents[1], "claude", "claude comes first")
equal(core.agents[#core.agents], "cursor", "cursor comes last")
equal(core.can_prompt("key"), true, "a key can prompt")
equal(core.can_prompt("palette"), true, "the palette can prompt")
equal(core.can_prompt("api"), false, "the CLI can't prompt")
equal(core.can_prompt(nil), false, "an unknown origin can't prompt")
list_equal(
	core.run_pick_items({
		{ id = "codex-1", agent = "codex", task = "  Review\n auth ", status = "done" },
		{ id = "pi-2", agent = "pi", task = "", status = "running" },
	}),
	{ { id = "pi-2", title = "pi", detail = "running" }, { id = "codex-1", title = "codex · Review auth", detail = "done" } },
	"run items: newest first, task on one line, status as detail"
)
list_equal(core.run_pick_items({}), {}, "no runs, no items")

-- Persistence and filtering
local r1 = { id = "codex-1", agent = "codex", mode = "oneshot", task = "t1", parent_block_id = "b1", session_id = "s1", started = 100, status = "done" }
local r2 = { id = "agy-2", agent = "agy", mode = "interactive", task = "t2", parent_block_id = "b1", session_id = "s1", started = 200, status = "running" }
local r3 = { id = "pi-3", agent = "pi", mode = "oneshot", task = "t3", parent_block_id = "b2", session_id = "s2", started = 150, status = "running" }
core.save_run(tmp, r1)
-- A save that can't land reports it and leaves no temp file behind.
rex.exec({ "/bin/mkdir", "-p", core.run_path(tmp, "stuck-1") .. "/x" })
local stuck, stuck_err = core.save_run(tmp, { id = "stuck-1", status = "done" })
equal(stuck == nil and stuck_err ~= nil, true, "a failed save is reported")
equal(rex.exec({ "/bin/ls", tmp }).stdout:find("stuck-1.json.tmp", 1, true), nil, "no temp file left")
rex.exec({ "/bin/rm", "-rf", core.run_path(tmp, "stuck-1") })
core.save_run(tmp, r2)
core.save_run(tmp, r3)

equal(core.load_run(tmp, "codex-1").task, "t1", "load saved run")
local b1_runs = core.list_runs(tmp, { parent_block_id = "b1" })
equal(#b1_runs, 2, "filtered by parent_block_id")
equal(b1_runs[1].id, "codex-1", "sorted oldest first")
equal(b1_runs[2].id, "agy-2", "sorted oldest first (2)")

-- Output reading
local out_path = core.result_path(tmp, "codex-1")
local f = assert(io.open(out_path, "w"))
f:write("\27[36mAll tests pass\27[0m\n")
f:close()
equal(core.read_output_file(out_path), "All tests pass", "read_output_file strips ansi")

-- Labels and output tails keep whole UTF-8 characters.
local ru = core.hub_label("claude", string.rep("я", 50))
equal(ru, "Hub: claude · " .. string.rep("я", 35) .. "…", "a Cyrillic label is cut on a character")
local tail_path = core.result_path(tmp, "pi-3")
f = assert(io.open(tail_path, "w"))
f:write(string.rep("я", 10))
f:close()
equal(core.read_output_file(tail_path, 5), "…(truncated)…\n" .. "яя", "an output tail starts on a character")

-- Command safety
list_equal(core.build_command("claude", "oneshot", "-x then @y"), { "claude", "--output-format", "stream-json", "--verbose", "-p", " -x then @y" }, "a task starting with - stays a prompt")
list_equal(core.build_command("pi", "oneshot", "@file"), { "pi", "-p", " @file" }, "a task starting with @ stays a prompt")
equal(core.build_command("codex", "interative", "x"), nil, "a misspelt mode is rejected")
equal(core.build_command("opencode", "interactive", "x", "m1"), nil, "opencode's TUI takes no model")

-- Run IDs
equal(core.valid_id("codex-1-2"), true, "a run id")
equal(core.valid_id("../x"), false, "a path is no run id")
equal(core.load_run(tmp, "../codex-1"), nil, "a path isn't loaded")
equal(core.new_id("codex", tmp) ~= core.new_id("codex", tmp), true, "new ids differ")

-- The wrapper's exit record fills in a running run, and leaves an ended one.
f = assert(io.open(core.exit_path(tmp, "agy-2"), "w"))
f:write("failed 127 300\n")
f:close()
local merged = core.load_run(tmp, "agy-2")
equal(merged.status, "failed", "the exit record ends a running run")
equal(merged.exit_code, 127, "with its exit code")
equal(merged.layer_state, "closed", "and its float closed")
f = assert(io.open(core.exit_path(tmp, "codex-1"), "w"))
f:write("stopped 129 300\n")
f:close()
equal(core.load_run(tmp, "codex-1").status, "done", "an ended run keeps its status")
equal(core.load_run(tmp, "codex-1").exit_code, 129, "and gets the exit code it lacked")

-- A run's end marks the parent tab once, never for a stopped run.
local function finish_of(run)
	local f = core.on_finish(run)
	if not f then
		return "nil"
	end
	return tostring(f.unread) .. "|" .. tostring(f.focus_back)
end
local live = { id = "claude-9", status = "running", parent_block_id = "b1" }
equal(finish_of(live), "nil", "a running run isn't decided")
equal(live.finish_seen, nil, "nor flagged, so its end still marks")
live.status = "done"
equal(finish_of(live), "true|false", "a done run marks the parent tab")
equal(finish_of(live), "nil", "but only once")
core.save_run(tmp, live)
equal(finish_of(core.load_run(tmp, "claude-9")), "nil", "the flag is kept in the run file")
equal(finish_of({ status = "failed", parent_block_id = "b1" }), "true|false", "a failed run marks")
equal(finish_of({ status = "timeout", parent_block_id = "b1" }), "true|false", "a timed-out run marks")
equal(finish_of({ status = "done" }), "false|false", "no parent, nothing to mark")
local stopped = { status = "stopped", parent_block_id = "b1" }
equal(finish_of(stopped), "false|true", "a stopped run doesn't mark, and returns focus")
equal(finish_of(stopped), "nil", "a stopped run is decided once too")
f = assert(io.open(core.exit_path(tmp, "pi-3"), "w"))
f:write("done 0 300\n")
f:close()
equal(finish_of(core.load_run(tmp, "pi-3")), "true|false", "a run ended by its exit record marks")

-- list_runs reads a run's files again only when they change.
local function listed(id)
	for _, run in ipairs(core.list_runs(tmp)) do
		if run.id == id then
			return run
		end
	end
end
core.save_run(tmp, { id = "cache-1", task = "t1", started = 400, status = "running" })
equal(listed("cache-1").task, "t1", "a new run is listed")
local real_open, opened = io.open, 0
io.open = function(...)
	opened = opened + 1
	return real_open(...)
end
core.list_runs(tmp)
local unchanged_opens = opened
core.save_run(tmp, { id = "cache-1", task = "t1", started = 400, status = "running" })
opened = 0
core.list_runs(tmp)
io.open = real_open
equal(unchanged_opens, 0, "unchanged files aren't read again")
equal(opened > 0, true, "a saved run is read again")
listed("cache-1").task = "changed by a caller"
equal(listed("cache-1").task, "t1", "a caller's change doesn't reach the cache")
core.save_run(tmp, { id = "cache-1", task = "t2", started = 400, status = "running" })
equal(listed("cache-1").task, "t2", "a rewrite of the same size in the same second is read again")
equal(listed("cache-1").status, "running", "no exit record yet")
f = assert(io.open(core.exit_path(tmp, "cache-1"), "w"))
f:write("done 0 500\n")
f:close()
equal(listed("cache-1").status, "done", "a new exit record is read")
equal(listed("cache-1").exit_code, 0, "with its exit code")
equal(listed("agy-2").status, "failed", "a listed run is merged with its exit record")
os.remove(core.run_path(tmp, "cache-1"))
equal(listed("cache-1"), nil, "a removed run disappears")
os.remove(core.exit_path(tmp, "cache-1"))

-- Pruning
core.save_run(tmp, { id = "old-1", started = 1, finished = 2, status = "done" })
core.save_run(tmp, { id = "old-2", started = 1, status = "running" })
core.prune(tmp, 7)
equal(core.load_run(tmp, "old-1"), nil, "an old ended run is pruned")
equal(core.load_run(tmp, "old-2") ~= nil, true, "a running one is kept")

-- The chat log: ids, cursors, filters, reply routing, the lock and bad lines.
local C = dofile(dir .. "chat.lua")
local chat_sleep = C.sleep
local clog = C.path(tmp .. "/chat-unit", "ws-c1")
local function post(msg)
	return assert(C.append(clog, msg))
end
local function ids(messages)
	local out = {}
	for _, m in ipairs(messages) do
		out[#out + 1] = m.id
	end
	return table.concat(out, " ")
end
local m1 = post({ from = "claude-1", to = { "codex-2", "pi-1" }, kind = "discussion", text = "Plan?", round = 1 })
equal(m1.id .. " " .. m1.thread, "m1 m1", "the first message is m1 and starts its thread")
post({ from = "codex-2", to = { "claude-1" }, thread = "m1", kind = "reply", text = "A", round = 1 })
local m3 = post({ from = "pi-1", to = "all", kind = "task", text = "Other" })
equal(m3.id .. " " .. m3.thread, "m3 m3", "the next id follows the last line")
list_equal(C.participants(C.load(clog), "m1", "pi-1"), { "claude-1", "codex-2" }, "a reply goes to the thread's other participants")
equal(C.participants(C.load(clog), "m3", "pi-1"), "all", "with no one else, to all")
equal(C.participants({ m3, { id = "m4", from = "codex-2", to = { "pi-1" }, thread = "m3" } }, "m3", "claude-1"), "all",
	"a reply in a thread sent to all goes to all")

local got, cursor = C.read(clog, {})
equal(ids(got) .. " | " .. cursor, "m1 m2 m3 | m3", "a read without a cursor gives everything and the last id")
got, cursor = C.read(clog, { since = "m3" })
equal(ids(got) .. " | " .. cursor, " | m3", "nothing after the cursor keeps it")
equal(ids(C.read(clog, { thread = "m1" })), "m1 m2", "by thread")
equal(ids(C.read(clog, { round = 1, since = "m1" })), "m2", "by round, after the cursor")
equal(ids(C.read(clog, { thread = "m1", not_from = "claude-1" })), "m2", "leaving out a sender")
equal(ids(C.read(clog, { from = "pi-1" })), "m3", "by sender")
for _ = 4, 10 do
	post({ from = "pi-1", to = "all", kind = "note", text = "n" })
end
equal(ids(C.read(clog, { since = "m9" })), "m10", "ids compare as numbers")

local chat_logs, real_log = {}, rex.log
rex.log = function(_, msg)
	chat_logs[#chat_logs + 1] = msg
end
local f = assert(io.open(clog, "ab"))
f:write('not json\n{"id":"m99","text":"half')
f:close()
equal(#C.load(clog), 10, "a bad line and a half-written one are skipped")
equal(#chat_logs, 1, "the bad line is logged")
C.load(clog)
equal(#chat_logs, 1, "once")
equal(post({ from = "pi-1", to = "all", kind = "note", text = "after" }).id, "m11", "the next id skips bad lines")
equal(C.load(clog)[11].text, "after", "and a half-written line doesn't swallow the next one")
rex.log = real_log

-- Lock contention: wait, then fail; a lock released meanwhile is taken; a
-- stale one is taken over.
local slept = 0
C.lock_tries = 3
C.sleep = function()
	slept = slept + 1
end
rex.exec({ "/bin/mkdir", clog .. ".lock" }, { timeout = 5 })
local none, lerr = C.append(clog, { from = "x", to = "all", kind = "note", text = "t" })
equal(none, nil, "a held lock fails the post")
equal(lerr:match("^the chat log is busy") ~= nil, true, "saying so")
equal(slept, 2, "after waiting between tries")
equal(#C.load(clog), 11, "and writes nothing")
slept = 0
C.sleep = function()
	slept = slept + 1
	rex.exec({ "/bin/rmdir", clog .. ".lock" }, { timeout = 5 })
end
rex.exec({ "/bin/mkdir", clog .. ".lock" }, { timeout = 5 })
equal(post({ from = "x", to = "all", kind = "note", text = "t" }).id, "m12", "a lock released while waiting is taken")
equal(slept, 1, "after one wait")
equal(io.open(clog .. ".lock/", "r"), nil, "and released")
C.sleep = function() end
rex.exec({ "/bin/mkdir", clog .. ".lock" }, { timeout = 5 })
rex.exec({ "/usr/bin/touch", "-t", "202001010000", clog .. ".lock" }, { timeout = 5 })
equal(post({ from = "x", to = "all", kind = "note", text = "t" }).id, "m13", "a stale lock is taken over")
rex.exec({ "/bin/mkdir", clog .. ".lock", clog .. ".lock.takeover" }, { timeout = 5 })
rex.exec({ "/usr/bin/touch", "-t", "202001010000", clog .. ".lock" }, { timeout = 5 })
none = C.append(clog, { from = "x", to = "all", kind = "note", text = "t" })
equal(none, nil, "a stale lock another poster is taking over isn't taken")
equal(io.open(clog .. ".lock/", "r") ~= nil, true, "and is left to it")
-- A takeover killed midway: clearing it would let two waiters both take
-- over, so the post fails and names what to remove.
rex.exec({ "/usr/bin/touch", "-t", "202001010000", clog .. ".lock.takeover" }, { timeout = 5 })
none, lerr = C.append(clog, { from = "x", to = "all", kind = "note", text = "t" })
equal(none, nil, "a takeover left behind long ago isn't cleared")
equal(lerr, "the chat log is locked by a killed post: remove " .. clog .. ".lock and " .. clog .. ".lock.takeover", "the error names what to remove")
equal(io.open(clog .. ".lock.takeover/", "r") ~= nil and io.open(clog .. ".lock/", "r") ~= nil, true, "both are left")
equal(C.load(clog)[#C.load(clog)].id, "m13", "nothing is appended")
rex.exec({ "/bin/rmdir", clog .. ".lock", clog .. ".lock.takeover" }, { timeout = 5 })
equal(post({ from = "x", to = "all", kind = "note", text = "t" }).id, "m14", "once removed, posts go on")
C.lock_tries, C.sleep = 50, chat_sleep

-- A log over 64 KB whose tail holds no whole message: a big last message,
-- then a big half-written line.
local big = C.path(tmp .. "/chat-unit", "ws-big")
f = assert(io.open(big, "wb"))
f:write(rex.json.encode({ id = "m1", from = "x", to = "all", thread = "m1", kind = "note", text = "a" }) .. "\n")
f:write(rex.json.encode({ id = "m2", from = "x", to = "all", thread = "m2", kind = "note", text = string.rep("b", 70000) }) .. "\n")
f:close()
equal(assert(C.append(big, { from = "x", to = "all", kind = "note", text = "c" })).id, "m3", "a big last message gives the next id")
f = assert(io.open(big, "ab"))
f:write('{"id":"m9","text":"' .. string.rep("d", 70000))
f:close()
rex.log = function() end
equal(assert(C.append(big, { from = "x", to = "all", kind = "note", text = "e" })).id, "m4", "so does a big half-written line")
equal(C.load(big)[4].text, "e", "which doesn't swallow the next one")
rex.log = real_log
C.remove(tmp .. "/chat-unit", "ws-big")

C.remove(tmp .. "/chat-unit", "ws-c1")
equal(io.open(clog, "r"), nil, "remove deletes a workspace's log")

-- init.lua's actions against a fake Rex: no session, layer or block is touched.
local real_rex, real_dofile, real_getenv, real_save = rex, dofile, os.getenv, core.save_run
local env, calls, actions, binds, starts = {}, {}, {}, {}, {}
local watcher_client, perform_result, move_error
local layer = { layer_id = "L1", state = "minimized", blocks = { { block_id = "c1" } } }
local tiled = { layer_id = "T1", kind = "tiled", blocks = { { block_id = "p1" } } }
local view = { active_window_id = "w1", windows = { { window_id = "w1", layers = { tiled, layer } } } }
local screen = "l1\nl2\nl3\nl4\n"
local function called(method)
	local found
	for _, c in ipairs(calls) do
		if c.method == method then
			found = c.params
		end
	end
	return found
end
rex = setmetatable({
	action = function(spec)
		actions[spec.name] = spec.run
	end,
	bind = function(key, name)
		binds[key] = name
	end,
	call = function(method, params)
		calls[#calls + 1] = { method = method, params = params }
		if method == "session.view" then
			return { view = view }
		elseif method == "session.new_layer" then
			return { layer_id = "L9", block_ids = { "c9" } }
		elseif method == "session.set_layer_state" or method == "session.close_layer" then
			return {}
		elseif method == "session.focus_block" or method == "block.close" then
			return {}
		elseif method == "session.move_block" then
			if move_error then
				return nil, move_error
			end
			return {}
		elseif method == "session.float_block" then
			return { layer_id = "L7" }
		elseif method == "server.status" then
			return { instance_id = "i1" }
		elseif method == "target.resolve" then
			return { results = watcher_client and { { target = { client_id = watcher_client } } } or {} }
		elseif method == "client.perform" then
			return { performed_by = params.client_id, result = perform_result and perform_result(params) }
		end
		error("unexpected rex.call " .. tostring(method))
	end,
	block = {
		call = function(_, method, params)
			calls[#calls + 1] = { method = "block." .. method, params = params }
			if method == "format" then
				return { content = screen }
			end
		end,
	},
	client = {},
	ui = {},
	exec = setmetatable({
		start = function(argv, opts)
			starts[#starts + 1] = { argv = argv, opts = opts }
		end,
	}, {
		__call = function(_, ...)
			return real_rex.exec(...)
		end,
	}),
}, { __index = real_rex })
os.getenv = function(name)
	if name == "REX_SESSION" or name == "REX_BLOCK" then
		return env[name]
	end
	return real_getenv(name)
end
dofile = function(path)
	if path:match("/core%.lua$") then
		return core
	elseif path:match("/chat%.lua$") then
		return C
	end
	return real_dofile(dir .. path:match("[^/]+$"))
end
real_dofile(dir .. "init.lua")
dofile = real_dofile
REX_HUB_STATE_DIR = tmp .. "/init"

-- Loading init.lua starts the watcher once, in the background, logging to rex-flow.log.
equal(#starts, 1, "init.lua starts the watcher once")
local start = starts[1]
equal(start.argv[#start.argv]:match("/rex%-flow/watcher%.lua$") ~= nil, true, "it runs rex-flow's watcher.lua")
equal(start.argv[#start.argv - 1], "--all", "listening to every session")
equal(start.argv[3]:match("state/rex%-flow%.log$") ~= nil, true, "its errors go to rex-flow.log")
equal(start.opts.detach, true, "detached")
local idir = core.state_dir()
local now = os.time()

core.save_run(idir, { id = "st-1", session_id = "sA", started = now, status = "done", layer_state = "closed" })
core.save_run(idir, { id = "st-2", session_id = "sB", started = now, status = "done", layer_state = "closed" })
env.REX_SESSION = "sB"
local status = actions.hub_status({}, {})
equal(#status.runs == 1 and status.runs[1].id, "st-2", "hub_status lists REX_SESSION's runs")
status = actions.hub_status({ session_id = "sA" }, {})
equal(#status.runs == 1 and status.runs[1].id, "st-1", "the action's session beats REX_SESSION")

core.save_run(idir, {
	id = "tg-1",
	session_id = "sB",
	window_id = "w1",
	layer_id = "L1",
	child_block_id = "c1",
	mode = "interactive",
	started = now + 1,
	status = "running",
	layer_state = "minimized",
})
core.save_run(idir, {
	id = "tg-2",
	session_id = "sA",
	window_id = "w1",
	layer_id = "L1",
	child_block_id = "c1",
	mode = "interactive",
	started = now + 2,
	status = "running",
	layer_state = "minimized",
})
local toggled = actions.hub_toggle({}, {})
equal(toggled.id .. " " .. toggled.layer_state, "tg-1 normal", "hub_toggle opens REX_SESSION's newest open run")
local set = called("session.set_layer_state")
equal(set.session_id .. " " .. set.layer_id .. " " .. set.state, "sB L1 normal", "on its layer")
equal(core.load_run(idir, "tg-1").layer_state, "normal", "and saves the new state")
env.REX_SESSION = nil
local ok, err = pcall(actions.hub_toggle, { session_id = "sC" }, {})
equal(not ok and err, "hub_toggle: no active delegated agent found", "hub_toggle without an open run in the session")

local read = actions.hub_read({}, { id = "tg-1", lines = 2 })
equal(read.output, "l3\nl4", "hub_read keeps the newest `lines` lines")
equal(called("block.format").block_id, "c1", "of the run's block")
equal(actions.hub_read({}, { id = "tg-1" }).output, "l1\nl2\nl3\nl4", "and up to 120 by default")
ok, err = pcall(actions.hub_read, {}, { id = "nope-1" })
equal(not ok and err, "hub_read: unknown run id: nope-1", "hub_read of an unknown run")

local run_args = { agent = "codex", mode = "interactive", task = "hi", cwd = tmp, session = "sB", wait = false }
core.save_run = function()
	return nil, "disk full"
end
calls = {}
ok, err = pcall(actions.hub_run, {}, run_args)
equal(not ok and err:match("^hub_run: could not save run .*: disk full$") ~= nil, true, "hub_run reports a failed first save")
equal(called("session.new_layer"), nil, "and opens no float")
core.save_run = function(d, run)
	if run.layer_id then
		return nil, "disk full"
	end
	return real_save(d, run)
end
calls = {}
ok, err = pcall(actions.hub_run, {}, run_args)
equal(not ok and err:match("^hub_run: could not save run .*: disk full$") ~= nil, true, "hub_run reports a save that fails once the float is open")
equal(called("session.close_layer").layer_id, "L9", "and closes that float, which nothing could find again")
core.save_run = real_save
calls = {}
local started = actions.hub_run({}, run_args)
equal(started.status .. " " .. started.layer_id .. " " .. started.block_id, "running L9 c9", "hub_run opens a float")
equal(core.load_run(idir, started.id).layer_state, "minimized", "and saves it minimized")
equal(called("session.new_layer").session_id, "sB", "in the session asked for")
equal(
	called("session.new_layer").layout.block.options.command[1],
	real_getenv("HOME") .. "/.config/rex/extensions/rex-flow/run-wrapper.sh",
	"the float runs rex-flow's wrapper"
)
equal(core.load_run(idir, started.id).instance_id, "i1", "and records the server's instance")
do
	calls = {}
	actions.hub_run({}, { agent = "claude", mode = "oneshot", task = "Sum", cwd = tmp, session = "sB", wait = false })
	local scmd = called("session.new_layer").layout.block.options.command
	equal(scmd[8] .. " " .. scmd[9] .. " " .. scmd[10], "--claude-stream -- claude", "a claude oneshot's events go through the filter")
end
do
	calls = {}
	local with_args = actions.hub_run({}, { agent = "codex", mode = "oneshot", task = "Sum", args = "--search -c x=1", cwd = tmp, session = "sB", wait = false })
	local acmd = called("session.new_layer").layout.block.options.command
	equal(table.concat(acmd, " ", 9), "codex exec --search -c x=1 -- Sum", "hub_run passes args to the agent")
	equal(core.load_run(idir, with_args.id).args, "--search -c x=1", "and records them")
	calls = {}
	ok, err = pcall(actions.hub_run, {}, { agent = "codex", task = "Sum", args = "-c 'x=1'", cwd = tmp, session = "sB", wait = false })
	equal(not ok and err, "hub_run: args takes no quotes: split on spaces only", "hub_run rejects quoted args")
	equal(called("session.new_layer"), nil, "before opening a float")
end

-- Runs are tracked by their pane: one docked in a split stays running.
local function hub_run_record(id, child, extra)
	local run = {
		id = id,
		session_id = "sB",
		window_id = "w1",
		layer_id = "F1",
		child_block_id = child,
		mode = "interactive",
		started = now,
		status = "running",
		layer_state = "minimized",
		instance_id = "i1",
	}
	for k, v in pairs(extra or {}) do
		run[k] = v
	end
	core.save_run(idir, run)
end
hub_run_record("dk-1", "c5")
tiled.blocks[2] = { block_id = "c5" }
local docked = actions.hub_status({}, { id = "dk-1" })
equal(docked.status .. " " .. docked.layer_state, "running docked", "a run docked in a split stays running")
calls = {}
toggled = actions.hub_toggle({}, { id = "dk-1" })
equal(toggled.layer_state, "docked", "hub_toggle on a docked run")
equal(called("session.focus_block").block_id, "c5", "focuses its pane")
equal(called("session.set_layer_state"), nil, "and changes no layer")
calls = {}
local stopped = actions.hub_stop({}, { id = "dk-1" })
equal(stopped.status, "stopped", "hub_stop on a docked run")
equal(called("block.close").block_id, "c5", "closes its pane")
equal(called("session.close_layer"), nil, "and no layer")
equal(core.load_run(idir, "dk-1").user_closed, true, "and marks it user_closed")
equal(core.load_run(idir, "dk-1").explicit_stop, true, "and stopped on purpose, so a restart never opens it again")
equal(core.load_run(idir, "dk-1").layer_id, "F1", "and never saves a tiled layer as its layer")
tiled.blocks[2] = nil

-- hub_dock and hub_float move a run between its float and a split, and save
-- the placement.
do
	local function index_of(method)
		for i, c in ipairs(calls) do
			if c.method == method then
				return i
			end
		end
	end
	tiled.blocks = { { block_id = "p1" }, { block_id = "p2" } }
	hub_run_record("dd-1", "c1", { layer_id = "L1", parent_block_id = "p2" })
	calls = {}
	local d = actions.hub_dock({}, { id = "dd-1" })
	equal(d.layer_state .. " " .. d.anchor_block_id, "docked p2", "hub_dock docks beside the opener")
	local set = called("session.set_layer_state")
	equal(set.layer_id .. " " .. set.state, "L1 normal", "after showing its float")
	local mv = called("session.move_block")
	equal(table.concat({ mv.session_id, mv.block_id, mv.anchor_block_id, mv.direction, mv.side, mv.ratio }, " "),
		"sB c1 p2 horizontal after 0.6", "on the right, 40% wide by default")
	equal(index_of("session.set_layer_state") < index_of("session.move_block"), true, "the float is shown first")
	local rec = core.load_run(idir, "dd-1")
	equal(table.concat({ rec.placement, rec.dock_side, rec.dock_ratio, rec.layer_state }, " "), "docked right 40 docked",
		"the placement is saved, and the run is docked without waiting for a view")

	-- The fake Rex doesn't move panes, so the view is moved by hand.
	layer.blocks = {}
	tiled.blocks[3] = { block_id = "c1" }
	local st = actions.hub_status({}, { id = "dd-1" })
	equal(st.status .. " " .. st.layer_state, "running docked", "a docked run stays running")
	local ok, err = pcall(actions.hub_dock, {}, { id = "dd-1" })
	equal(not ok and err, "hub_dock: agent is already docked", "docking twice")
	calls = {}
	local f = actions.hub_float({}, { id = "dd-1" })
	equal(f.layer_state .. " " .. f.layer_id, "minimized L7", "hub_float floats it back, minimized")
	local fl = called("session.float_block")
	equal(fl.session_id .. " " .. fl.block_id, "sB c1", "with float_block")
	set = called("session.set_layer_state")
	equal(set.layer_id .. " " .. set.state, "L7 minimized", "then minimizes the new float")
	rec = core.load_run(idir, "dd-1")
	equal(table.concat({ rec.layer_id, rec.layer_state, tostring(rec.placement), tostring(rec.dock_side), tostring(rec.dock_ratio) }, " "),
		"L7 minimized nil nil nil", "and saves the float, clearing the placement")
	tiled.blocks[3] = nil
	layer.blocks = { { block_id = "c1" } }
	ok, err = pcall(actions.hub_float, {}, { id = "dd-1" })
	equal(not ok and err, "hub_float: agent is not docked", "floating a float")

	-- The opener's pane is gone: beside the tab's first pane instead.
	hub_run_record("dd-2", "c1", { layer_id = "L1", parent_block_id = "gone" })
	calls = {}
	d = actions.hub_dock({}, { id = "dd-2", side = "left", ratio = 30 })
	mv = called("session.move_block")
	equal(table.concat({ mv.anchor_block_id, mv.direction, mv.side, mv.ratio }, " "), "p1 horizontal before 0.3",
		"with the opener gone it docks beside the tab's first pane")

	ok, err = pcall(actions.hub_dock, {}, { id = "dd-2", side = "middle" })
	equal(not ok and err, "hub_dock: side must be right, left, top or bottom", "a bad side")

	-- A failed move puts the float back the way it was.
	move_error = "conflict"
	calls = {}
	ok, err = pcall(actions.hub_dock, {}, { id = "dd-2" })
	equal(not ok and err, "hub_dock: conflict", "a failed move")
	set = called("session.set_layer_state")
	equal(set.layer_id .. " " .. set.state, "L1 minimized", "minimizes the float again")
	equal(core.load_run(idir, "dd-2").dock_side, "left", "and keeps the saved placement")
	move_error = nil

	tiled.blocks = {}
	calls = {}
	ok, err = pcall(actions.hub_dock, {}, { id = "dd-2" })
	equal(not ok and err, "hub_dock: no pane in the tab to dock beside", "an error with no pane in the tab")
	equal(called("session.set_layer_state") or called("session.move_block"), nil, "and nothing moves")
	tiled.blocks = { { block_id = "p1" } }
end

hub_run_record("fl-1", "c1", { layer_id = "L1" })
calls = {}
actions.hub_stop({}, { id = "fl-1" })
equal(called("session.close_layer").layer_id, "L1", "hub_stop closes a float's layer")
equal(core.load_run(idir, "fl-1").user_closed, true, "and marks it user_closed")

-- A pane gone while the same server runs was closed by the person; one gone
-- after a restart wasn't.
hub_run_record("uc-1", "c6")
local gone = actions.hub_status({}, { id = "uc-1" })
equal(gone.status .. " " .. gone.layer_state, "stopped closed", "a run whose pane is gone is stopped")
equal(core.load_run(idir, "uc-1").user_closed, true, "and user_closed on the server that opened it")
hub_run_record("rs-1", "c7", { instance_id = "i0" })
actions.hub_status({}, { id = "rs-1" })
equal(core.load_run(idir, "rs-1").user_closed, false, "but not after a server restart")
-- The usual way: the wrapper records `stopped` on the hang-up, then pokes hub_status.
hub_run_record("ex-1", "c8")
local exit_file = io.open(core.exit_path(idir, "ex-1"), "w")
exit_file:write("stopped 129 " .. now .. "\n")
exit_file:close()
tiled.blocks[2] = { block_id = "c8" }
actions.hub_status({}, { id = "ex-1" })
equal(core.load_run(idir, "ex-1").user_closed, nil, "a pane still closing isn't decided yet")
tiled.blocks[2] = nil
actions.hub_status({}, { id = "ex-1" })
equal(core.load_run(idir, "ex-1").user_closed, true, "and is user_closed once it's gone")
hub_run_record("ex-2", "c9", { status = "done" })
exit_file = io.open(core.exit_path(idir, "ex-2"), "w")
exit_file:write("done 0 " .. now .. "\n")
exit_file:close()
actions.hub_status({}, { id = "ex-2" })
equal(core.load_run(idir, "ex-2").user_closed, nil, "a run that ended by itself isn't user_closed")

-- The Agent Dashboard action opens the float in the current tab, passes a
-- workspace on, and closes the float when the tab shows it.
equal(binds["cmd+ctrl+alt+shift+d"], "rex_sidecar_dashboard", "Hyper+D opens the Dashboard")
calls = {}
equal(actions.rex_sidecar_dashboard({ session_id = "sB" }, {}), "opened", "the Dashboard action opens a float")
local opened = called("session.new_layer")
local command = opened.layout.block.options.command
equal(opened.session_id .. " " .. opened.window_id, "sB w1", "in the current tab")
equal(opened.layout.block.label, "Agent Dashboard", "labelled for the Dashboard")
equal(command[#command], real_getenv("HOME") .. "/.config/rex/extensions/rex-flow/dashboard-view.lua", "running the float script")
calls = {}
actions.rex_sidecar_dashboard({ session_id = "sB" }, { workspace = "ws-ab12" })
command = called("session.new_layer").layout.block.options.command
equal(command[#command], "workspace=ws-ab12", "a workspace is passed to the float")
layer.blocks = { { block_id = "c1" }, { block_id = "d1", label = "Agent Dashboard" } }
calls = {}
equal(actions.rex_sidecar_dashboard({ session_id = "sB" }, {}), "closed", "a second run closes it")
equal(called("session.close_layer").layer_id, "L1", "its layer")
equal(called("session.new_layer"), nil, "and opens none")
calls = {}
equal(actions.rex_sidecar_dashboard({ session_id = "sB" }, { workspace = "ws-cd34" }), "opened", "a run with a workspace reopens it")
equal(called("session.close_layer").layer_id, "L1", "closing the open one")
command = called("session.new_layer").layout.block.options.command
equal(command[#command], "workspace=ws-cd34", "on that workspace")
layer.blocks = { { block_id = "c1" } }

-- The chat actions, for the member in block=.
REX_FLOW_STATE_DIR = tmp .. "/chat-flow"
rex.exec({ "/bin/mkdir", "-p", REX_FLOW_STATE_DIR }, { timeout = 5 })
dofile(dir .. "workspaces.lua").save(REX_FLOW_STATE_DIR .. "/workspaces.json", { workspaces = { ["ws-a1"] = {
	window_id = "w1",
	members = { b1 = { name = "claude-1", agent = "claude" }, b2 = { name = "codex-2", agent = "codex" } },
} } })
local alog = C.path(REX_FLOW_STATE_DIR, "ws-a1")
watcher_client = "c-flow"
calls = {}
local p = actions.chat_post({}, { block = "b1", kind = "discussion", to = "codex-2", text = "Plan?", round = 1 })
equal(p.id .. " " .. p.thread .. " " .. p.from .. " " .. p.ws, "m1 m1 claude-1 ws-a1", "chat_post appends to the workspace's log")
list_equal(p.to, { "codex-2" }, "to the names given")
equal(p.nudged, true, "and nudges the watcher")
local nudge = called("client.perform")
equal(nudge.client_id .. " " .. nudge.action .. " " .. nudge.args.ws, "c-flow chat.nudge ws-a1", "with chat.nudge for the workspace")
equal(called("target.resolve").queries[1], "rex-flow", "found by its label")
p = actions.chat_post({}, { block = "b2", kind = "reply", reply = "m1", text = "Yes", round = 1 })
equal(p.thread .. " " .. p.from, "m1 codex-2", "a reply joins its message's thread")
list_equal(p.to, { "claude-1" }, "and goes to the thread's other participants")
watcher_client = nil
local note_file = tmp .. "/note.md"
f = assert(io.open(note_file, "w"))
f:write("a long\nanswer\n\n")
f:close()
p = actions.chat_post({}, { block = "b1", kind = "note", as = "codex-cli", thread = "m2", file = note_file })
equal(p.from .. " " .. p.thread .. " " .. tostring(p.nudged), "codex-cli m1 false", "a note posts as another name; no watcher doesn't fail it")
list_equal(p.to, { "claude-1", "codex-2" }, "to the thread's participants")
equal(C.load(alog)[3].text, "a long\nanswer", "the text comes from the file, without trailing blank lines")
p = actions.chat_post({}, { block = "b1", kind = "note", text = "fyi" })
equal(p.to, "all", "a note outside a thread goes to all")
local function post_error(args)
	local ok, err = pcall(actions.chat_post, {}, args)
	equal(ok, false, "chat_post fails: " .. rex.json.encode(args))
	return err
end
equal(post_error({ block = "b1", kind = "task", to = "codex-2,bob", text = "x" }),
	"chat_post: unknown recipient bob (members: claude-1, codex-2)", "an unknown recipient")
equal(post_error({ block = "b1", kind = "task", as = "x", to = "codex-2", text = "x" }), "chat_post: as is only allowed with a note", "as without a note")
equal(post_error({ block = "b1", kind = "note", as = "codex-2", text = "x" }), "chat_post: as must be an agent's NAME-cli", "as can't take a member's name")
equal(post_error({ block = "b1", kind = "task", to = "codex-2", text = " \n" }), "chat_post: the message is empty", "empty text")
equal(post_error({ block = "b1", kind = "task", text = "x" }), "chat_post: to is required for a new task", "a task without to")
equal(post_error({ block = "b1", kind = "reply", reply = "m77", text = "x" }), "chat_post: no message m77", "a reply to nothing")
equal(post_error({ block = "b9", kind = "note", text = "x" }):match("isn't a chat member") ~= nil, true, "a pane that isn't a member")
equal(post_error({ kind = "note", text = "x" }):match("^chat_post: block is required") ~= nil, true, "no pane")
equal(#C.load(alog), 4, "failed posts write nothing")

local r = actions.chat_read({}, { block = "b2", thread = "m2" })
equal(ids(r.messages) .. " | " .. r.cursor, "m1 m2 m3 | m4", "chat_read reads a message's whole thread, the cursor past the log's end")
equal(r.text:match("^%[m1%] claude%-1 → codex%-2 %(discussion, round 1%) %d%d:%d%d\n  Plan%?\n") ~= nil, true, "and gives it as text: " .. r.text)
local raw = { id = "m9", from = "x\27]0;pwned\7y", to = { "a\rb" }, kind = "note", ts = 0,
	text = "\27[2J\27[31mred\27[0m\r\n\tcode\8 \194\155\27Pend" }
equal((C.format({ raw }):gsub("%d%d:%d%d", "T")), "[m9] xy → ab (note) T\n  red\n  \tcode end\n",
	"text output carries no escapes or control characters; tabs and lines stay")
equal(raw.text:sub(1, 4), "\27[2J", "and the message itself is unchanged")
r = actions.chat_read({}, { block = "b2", since = "m4" })
equal(#r.messages .. " " .. r.cursor, "0 m4", "nothing after the cursor")

local wt = actions.chat_wait({}, { block = "b2", thread = "m1", timeout = 0 })
equal(ids(wt.messages), "m3", "chat_wait starts after the caller's last message in the thread")
wt = actions.chat_wait({}, { block = "b1", thread = "m1", timeout = 0 })
equal(ids(wt.messages), "m2 m3", "or after its first, leaving out the caller's own")
wt = actions.chat_wait({}, { block = "b1", thread = "m1", since = "m4", timeout = 0 })
equal(#wt.messages .. " " .. wt.cursor, "0 m4", "nothing new hands back the cursor")
slept = 0
C.sleep = function()
	slept = slept + 1
	C.append(alog, { from = "claude-1", to = "all", thread = "m1", kind = "note", text = "mine" })
	if slept == 2 then
		C.append(alog, { from = "codex-2", to = { "claude-1" }, thread = "m1", kind = "reply", text = "Done", round = 2 })
	end
end
wt = actions.chat_wait({}, { block = "b1", thread = "m1", since = "m4", round = 2, timeout = 20 })
equal(ids(wt.messages) .. " | " .. wt.cursor .. " | " .. slept, "m7 | m7 | 2", "chat_wait polls until a match comes")
local real_time, clock = os.time, 1000
os.time = function()
	return clock
end
C.sleep = function(s)
	clock = clock + s
end
wt = actions.chat_wait({}, { block = "b1", thread = "m1", since = "m7", from = "nobody", timeout = 60 })
equal(#wt.messages .. " " .. wt.cursor .. " " .. clock, "0 m7 1025", "one chat_wait call waits at most 25 s")
clock = 1000
actions.chat_wait({}, { block = "b1", thread = "m1", since = "m7", from = "nobody" })
equal(clock, 1025, "and 25 s by default")
os.time = real_time
C.sleep = chat_sleep
local ok_wait, wait_err = pcall(actions.chat_wait, {}, { block = "b1" })
equal(not ok_wait and wait_err, "chat_wait: thread is required", "chat_wait needs a thread")

local who = actions.chat_who({}, { block = "b2" })
equal(who.me .. " " .. #who.members, "codex-2 2", "chat_who lists the members")
equal(who.text, "claude-1     claude\ncodex-2      codex (you)", "and marks the caller")
p = actions.chat_post({}, { block = "b2", kind = "reply", reply = "m1", text = "Also" })
equal(C.find(C.load(alog), p.id).round, 1, "a reply without a round takes its message's round")

-- hub_run: interactive and partner runs join the chat through the watcher;
-- oneshot runs never do.
local function performed(action)
	local found
	for _, c in ipairs(calls) do
		if c.method == "client.perform" and c.params.action == action then
			found = c.params
		end
	end
	return found
end
local howto = core.chat_howto(real_getenv("HOME") .. "/.config/rex/extensions/rex-flow/chat")
watcher_client = "c-flow"
perform_result = function(params)
	if params.action == "hub.join" then
		return { name = "codex-3", ws = "ws-a1", task = "m9" }
	end
end
calls = {}
local partner = actions.hub_run({ block_id = "b1" }, { agent = "codex", mode = "partner", task = "Review it", model = "gpt-5", cwd = tmp, session = "sB" })
equal(partner.status .. " " .. partner.mode .. " " .. tostring(partner.chat_name), "running partner codex-3", "a partner opens and returns its chat name")
equal(partner.output, nil, "without waiting")
local prec = core.load_run(idir, partner.id)
equal(table.concat({ prec.agent, prec.model, prec.cwd, prec.chat_name, prec.ws_id, prec.instance_id, prec.layer_state }, " "),
	"codex gpt-5 " .. tmp .. " codex-3 ws-a1 i1 minimized", "its record keeps the agent, model, folder, chat name, workspace and instance")
local pcmd = called("session.new_layer").layout.block.options.command
equal(pcmd[4] .. " " .. pcmd[6], "partner 0", "the wrapper runs it as a partner with no time limit")
equal(pcmd[#pcmd], "Review it\n\n" .. howto, "its first prompt is the task and the chat how-to")
equal(howto:find(real_getenv("HOME") .. "/.config/rex/extensions/rex-flow/chat who", 1, true) ~= nil, true, "which names the command by its absolute path")
equal(called("session.new_layer").layout.block.label, "Hub: codex · Review it", "the label has only the task")
local join = performed("hub.join")
equal(join.client_id .. " " .. join.timeout_ms, "c-flow 10000", "the watcher is asked, with time for a sync first")
equal(table.concat({ join.args.session, join.args.window, join.args.block, join.args.agent, join.args.role, join.args.cwd, join.args.opener, join.args.task }, " "),
	"sB w1 c9 codex partner " .. tmp .. " b1 Review it", "to register the pane as a partner and post the task from the opener")

env.REX_BLOCK = "b2"
calls = {}
local inter = actions.hub_run({}, { agent = "claude", mode = "interactive", task = "Answer", session = "sB", cwd = tmp, announce = false })
equal(inter.chat_name, "codex-3", "an interactive run joins too")
join = performed("hub.join")
equal(join.args.role .. " " .. join.args.opener .. " " .. tostring(join.args.task), "hub b2 nil", "as hub, opened from REX_BLOCK, with no task post when announce=false")
env.REX_BLOCK = nil
calls = {}
actions.hub_run({}, { agent = "claude", mode = "interactive", session = "sB", cwd = tmp })
local icmd = called("session.new_layer").layout.block.options.command
equal(icmd[#icmd], howto, "with no task the first prompt is the chat how-to alone")

calls = {}
local one = actions.hub_run({}, { agent = "codex", mode = "oneshot", task = "Sum", session = "sB", cwd = tmp, wait = false })
equal(performed("hub.join"), nil, "a oneshot run never joins")
equal(one.chat_name, nil, "and has no chat name")
local ocmd = called("session.new_layer").layout.block.options.command
equal(ocmd[#ocmd], "Sum", "or chat how-to")
equal(core.load_run(idir, one.id).chat_name, nil, "nor a recorded one")

watcher_client, perform_result = nil, nil
calls = {}
local alone = actions.hub_run({}, { agent = "codex", mode = "partner", task = "x", session = "sB", cwd = tmp })
equal(alone.status .. " " .. tostring(alone.chat_name), "running nil", "with the watcher down a partner still runs, outside the chat")
REX_FLOW_STATE_DIR = nil

-- With no REX_HUB_STATE_DIR, init.lua loads rex-flow's core and keeps runs in state/hub.
local fake_home = tmp .. "/home"
os.getenv = function(name)
	if name == "HOME" then
		return fake_home
	end
	return real_getenv(name)
end
REX_HUB_STATE_DIR = nil
local loaded = {}
dofile = function(path)
	loaded[#loaded + 1] = path
	return real_dofile(dir .. path:match("[^/]+$"))
end
real_dofile(dir .. "init.lua")
dofile = real_dofile
equal(loaded[1], fake_home .. "/.config/rex/extensions/rex-flow/core.lua", "init.lua loads rex-flow's core")
rex.exec({ "/bin/mkdir", "-p", fake_home .. "/.config/rex/state/hub" }, { timeout = 5 })
local home_core = real_dofile(dir .. "core.lua")
equal(home_core.state_dir(), fake_home .. "/.config/rex/state/hub", "runs stay in state/hub")
home_core.save_run(home_core.state_dir(), { id = "sh-1", session_id = "sH", started = now, status = "done" })
status = actions.hub_status({ session_id = "sH" }, {})
equal(#status.runs == 1 and status.runs[1].id, "sh-1", "hub_status lists runs from state/hub")

rex, os.getenv, REX_HUB_STATE_DIR = real_rex, real_getenv, tmp

-- The rex-hub shim loads rex-flow once and warns once.
local flow_loads, warnings = 0, {}
local real_log = rex.log
rex.log = function(level, msg)
	warnings[#warnings + 1] = level .. " " .. msg
end
package.preload["extensions.rex-flow"] = function()
	flow_loads = flow_loads + 1
	return "flow"
end
package.preload["extensions.rex-hub"] = function()
	return real_dofile(dir .. "../rex-hub/init.lua")
end
equal(require("extensions.rex-hub"), "flow", "the shim returns rex-flow")
equal(require("extensions.rex-hub"), "flow", "and again from the cache")
equal(flow_loads, 1, "the shim loads rex-flow once")
equal(#warnings, 1, "the shim warns once")
equal(warnings[1]:match("^warn .*extensions%.rex%-flow") ~= nil, true, "pointing at extensions.rex-flow")
rex.log = real_log
package.preload["extensions.rex-flow"], package.preload["extensions.rex-hub"] = nil, nil
package.loaded["extensions.rex-flow"], package.loaded["extensions.rex-hub"] = nil, nil

-- The Agent Dashboard and its float, against a fake Rex: rex.stop only
-- records, so q, Enter and a second click never end the suite.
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

local stopped
rex = setmetatable({
	call = function() return nil, "no rex" end,
	block = { call = function() return nil, "no rex" end },
	stop = function(code) stopped = code end,
	sleep = function() end,
	args = { workspace = "ws-from-arg" },
}, { __index = real_rex })
-- No workspaces.json there yet: agents group by tab.
REX_FLOW_STATE_DIR = tmp .. "/dash-flow"
os.getenv = function(name)
	if name == "REX_SESSION" or name == "REX_BLOCK" then
		return nil
	end
	return real_getenv(name)
end
REX_FLOW_TEST = true
local V = dofile(dir .. "dashboard-view.lua")
REX_FLOW_TEST = nil
local D = V.D
equal(D.dash.want, "ws-from-arg", "the float selects the workspace it was given")
D.dash.want = nil

-- The Agent Dashboard: states, order, and the boxes, side by side when wide.
do
	equal(D.rfc3339("2026-11-30T19:17:20.2+01:00"), D.rfc3339("2026-11-30T18:17:20Z"), "a time with an offset")
	equal(D.rfc3339("yesterday"), nil, "not a time")
	equal(D.rfc3339("1970-01-01T00:00:00Z"), 0, "the epoch")
	equal(D.rfc3339("2026-03-29T01:30:00Z"), 1774747800, "across a change to summer time")
	equal(D.plain("a\27]8;;http://x\7b\27[1;31mc\194\155d\nе"), "abcd е", "escapes and controls dropped, text kept")
	local claude, agy = D.agents.claude, D.agents.agy
	local where = { session_id = "session:1", session_label = "work", window_id = "window:1", window_label = "api", block_id = "block:1" }
	local rows = D.sort({
		D.row(claude, { name = "idle one", status = {} }, nil, where),
		D.row(agy, { working = true, model = "gemini-4-neon-high", status = { used = 72 }, cwd = "/src/app" }, nil, where),
		D.row(claude, { name = "asks", status = { used = 14 } }, { state = "blocked", kind = "permission", msg = "Run\27[2J rm?\nyes", updated_at = "2026-11-30T18:17:20Z" }, where),
		D.row(claude, {}, { state = "nonsense" }, where),
	})
	equal(rows[1].state, "blocked", "the agent that needs you first")
	equal(rows[2].state, "working", "a working session without a status record")
	equal(rows[3].title, "idle one", "idle ones last, in their order")
	equal(rows[4].state, "idle", "an unknown state is idle")
	hasnt(rows[1].msg, "\27", "no escapes from the agent")
	D.dash.rows = rows
	has(plain({ (D.counts(rows)) }), "1 needs you · 1 working · 2 idle", "the counts")
	local now = D.rfc3339("2026-11-30T18:22:20Z")
	local narrow = D.lines(rows, 60, { scope = "all", selected = 2, now = now })
	local text = plain(narrow)
	has(text, "╭ Claude · asks", "a box titled with the agent and its session")
	has(text, "● needs you · 5m ╮", "the state and the age of the report")
	has(text, "Run rm? yes", "what it waits for")
	has(text, "ctx ▰▱▱▱▱▱▱▱ 14%", "the context in use")
	has(text, "⌂ /src/app", "the folder")
	has(text, "work › api", "where it is, with all sessions")
	has(narrow[narrow.first_line[2]], "\27[7m", "the selected agent's title stands out")
	equal(narrow.actions[narrow.first_line[2] + 1].ranges[1].action.index, 2, "a box's lines go to its agent")
	hasnt(plain(D.lines(rows, 60, { scope = "session" })), "work ›", "no session name for this session")
	local wide = D.lines(rows, 160, { scope = "all", now = now })
	equal(wide.first_line[2], wide.first_line[1], "boxes side by side when wide")
	equal(wide.actions[wide.first_line[1]].ranges[2].action.index, 2, "a click on the second box")
	for _, line in ipairs(wide) do
		equal(D.ui.width(line) <= 160, true, "a row of boxes fits")
	end
	has(text, "NEEDS YOU · 1", "a heading for each state")
	has(text, "IDLE · 2", "with how many agents are in it")

	-- A click selects an agent; a second click on it goes to it.
	local jumped
	local jump = D.jump
	D.jump = function(r) jumped = r end
	D.dash.selected = 1
	D.act({ kind = "jump", index = 3 })
	equal(D.dash.selected, 3, "the first click selects")
	equal(jumped, nil, "and stays")
	D.act({ kind = "jump", index = 3 })
	equal(jumped, rows[3], "a click on the selected agent goes to it")
	D.jump = jump

	local view = D.view(80)
	has(plain({ view.footer }), "↑↓ workspace · ←→ agent · Tab chat", "the keys, at the bottom")
	equal(view.pinned[2], "", "a blank line where they were")

	-- The full view adds the workspace's chat and the Activity box.
	local details = plain(D.details({ id = "s/w", chat = false }, 120, 20, now + 5))
	has(details, "No chat: the rex-flow watcher doesn't know this tab yet.", "a tab with no chat")
	has(details, "LAST ACTIVITY (1 HOUR)", "the Activity box")
	has(details, "Loading runs…", "before any transcript is read")

	-- Every run of every agent, by when it started: a finished one with its
	-- length, an interrupted one, and the current one still counting.
	local t0 = D.rfc3339("2026-11-30T10:00:00Z")
	local runs_st = D.transcript.new_state("pi")
	runs_st.runs = { { at = t0 - 7200, text = "Too old", ms = 60000 }, { at = t0, text = "Write the guide", ms = 720000 }, { at = t0 + 800, text = "Fix\nthe links" }, { at = t0 + 840, text = "Add v1 docs" } }
	local other = D.transcript.new_state("codex")
	other.runs = { { at = t0 + 60, text = "Add a guard", ms = 30000 } }
	D.sessions["/t/pi"], D.sessions["/t/cx"] = runs_st, other
	local run_rows = {
		{ agent = "pi", agent_name = "Pi", title = "guide", session_label = "docs", state = "working", sess = { transcript = "/t/pi" } },
		{ agent = "codex", agent_name = "Codex", session_label = "", state = "idle", sess = { transcript = "/t/cx" } },
	}
	local run_lines, total = D.activity_lines(run_rows, 70, t0 + 900)
	local steps = plain(run_lines)
	equal(total, 4, "each run of the last hour, not just the last")
	hasnt(steps, "Too old", "nothing older than an hour")
	local long = D.transcript.new_state("pi")
	long.runs = { { at = t0 - 9000, text = "Long job" } }
	D.sessions["/t/long"] = long
	has(plain((D.activity_lines({ { agent = "pi", agent_name = "Pi", session_label = "docs", state = "working", sess = { transcript = "/t/long" } } }, 70, t0 + 900))),
		"Long job", "but a run still going, whenever it began")
	-- An agent still working when its last turn has ended, as when a
	-- background job's report woke it, is running.
	long.runs = { { at = t0, text = "Woken", ms = 60000 } }
	has(plain((D.activity_lines({ { agent = "pi", agent_name = "Pi", session_label = "docs", state = "working", sess = { transcript = "/t/long" } } }, 70, t0 + 900))),
		"running 15m", "the agent's state wins for its last run")
	D.sessions["/t/long"] = nil
	has(steps, "✓ docs · guide › Write the guide", "a finished run, with the agent's session and the prompt")
	has(steps, "12m", "and how long it took")
	has(steps, "○ docs · guide › Fix the links", "a run stopped by the next prompt")
	has(steps, "running 1m", "the current run, still counting")
	equal(D.duration(55) .. " " .. D.duration(720) .. " " .. D.duration(3900), "55s 12m 1h05m", "run lengths")
	has(steps, "✓ Codex · Codex › Add a guard", "the agent's type when its session has no name")
	equal(steps:find("Add a guard", 1, true) < steps:find("Write the guide", 1, true), true, "newest first")
	equal(steps:find("Fix the links", 1, true) < steps:find("Add a guard", 1, true), true, "across agents")
	D.sessions["/t/pi"], D.sessions["/t/cx"] = nil, nil

	-- A transcript's runs: one per prompt, ended by its turn.
	local rs = D.transcript.new_state()
	D.transcript.record(rs, { type = "user", timestamp = "2026-11-30T10:00:00Z", message = { content = "First" } })
	D.transcript.record(rs, { type = "system", subtype = "turn_duration", durationMs = 20000, timestamp = "2026-11-30T10:01:30Z" })
	D.transcript.record(rs, { type = "user", timestamp = "2026-11-30T10:05:00Z", message = { content = "Second" } })
	equal(#rs.runs, 2, "a run for each prompt")
	equal(rs.runs[1].ms, 90000, "the first ended with its turn, by the clock")
	equal(rs.runs[2].ms, nil, "the second is still going")

	-- Working before done before idle; in a state, the latest report first.
	local function at(state, updated, name)
		return { state = state, updated = updated, title = name, block_id = name }
	end
	local order = D.sort({ at("idle", 5, "i"), at("done", 1, "d-old"), at("working", 2, "w"), at("done", 9, "d-new"), at("blocked", 3, "b") })
	local names = {}
	for i, r in ipairs(order) do
		names[i] = r.title
	end
	equal(table.concat(names, " "), "b w d-new d-old i", "states, then the latest first")
	equal(D.newest(order), 3, "the agent that reported last")

	-- In the full view, a new selection shows at once.
	D.dash.rows, D.dash.selected = rows, 1
	D.act({ kind = "jump", index = 2 })
	equal(D.dash.selected, 2, "selected at once")
	D.key("right")
	equal(D.dash.selected, 3, "→ moves to the next agent in the workspace")

	-- The full view fills the screen without scrolling.
	D.dash.height = 40
	D.dash.rows, D.dash.selected = rows, 1
	local full = D.view(160)
	equal(#full.lines, 40 - 5, "the lines fill the page exactly")
	has(plain(full.lines), "CHAT", "the workspace's chat")
	hasnt(plain(full.lines), "LOG", "and no agent's log")
	hasnt(plain(full.lines), "GATE", "nor other Session box")
	D.dash.rows, D.dash.height = nil, 24

	-- A refresh: helper panes skipped, other sessions attached.
	local saved = { call = rex.call, block_call = rex.block.call, session = D.agents.session }
	local attached, asked = {}, {}
	rex.call = function(method, args)
		if method == "session.list" then
			return { sessions = { { session_id = "session:a", label = "work" } } }
		elseif method == "session.attach" then
			attached[args.session_id] = true
			return {}
		elseif method == "session.view" then
			return { windows = { { window_id = "window:a", label = "api", layers = { { blocks = {
				{ block_id = "block:agent", creator_name = "com.superlogical.terminal" },
				{ block_id = "block:side", creator_name = "com.superlogical.terminal", label = "Sidecar: app" },
			} } } } } }
		end
	end
	rex.block.call = function(_, method, where)
		asked[where.block_id] = true
		if method == "program_status" then
			return { records = { { state = "working", msg = "Reading" } } }
		end
		return { foreground = { argv0 = "claude", pid = 7 } }
	end
	D.agents.session = function() return claude, { name = "full", model = "claude-opus-5-5", status = { used = 40 } } end
	D.refresh()
	equal(#D.dash.rows, 1, "one agent")
	equal(asked["block:side"], nil, "a sidecar pane isn't asked")
	equal(attached["session:a"], true, "another session is attached")
	equal(D.dash.rows[1].used, 40, "a refresh reads the session")
	equal(D.dash.rows[1].msg, "Reading", "and the status")

	-- The root record is the card's status; a blocked child raises it.
	rex.block.call = function(_, method)
		if method == "program_status" then
			return { records = { { id = "a", state = "working", msg = "Child" } } }
		end
		return { foreground = { argv0 = "claude", pid = 7 } }
	end
	D.refresh()
	equal(D.dash.rows[1].msg, nil, "a child record alone isn't the card's status")
	rex.block.call = function(_, method)
		if method == "program_status" then
			return { records = {
				{ state = "working", msg = "Root" },
				{ id = "a", state = "blocked", kind = "permission", msg = "Allow?" },
			} }
		end
		return { foreground = { argv0 = "claude", pid = 7 } }
	end
	D.refresh()
	equal(D.dash.rows[1].state, "blocked", "a blocked child raises the card")
	equal(D.dash.rows[1].msg, "Allow?", "with what it waits for")

	-- Rex calls return their errors: a pane Rex can't read is skipped.
	D.agents.session = saved.session
	rex.block.call = function(_, method)
		if method == "process" then
			return nil, "block gone"
		end
		return { records = {} }
	end
	D.refresh()
	equal(#D.dash.rows, 0, "a pane whose process call fails is skipped")
	rex.call = function(method)
		if method == "session.view" then
			return nil, "session gone"
		end
		return { sessions = { { session_id = "session:a" } } }
	end
	D.refresh()
	equal(#D.dash.rows, 0, "a session Rex can't show has no agents")
	rex.call, rex.block.call, D.agents.session = saved.call, saved.block_call, saved.session
	D.dash.rows = nil
end

-- Workspaces: agents grouped by tab, by session, the ones that need you
-- first; a tab the watcher doesn't know groups on its own.
do
	local claude, codex = D.agents.claude, D.agents.codex
	local function agent(adapter, state, s, label, w, tab, b)
		return D.row(adapter, { status = {} }, { state = state }, { session_id = s, session_label = label, window_id = w, window_label = tab, block_id = b })
	end
	local function fresh()
		return D.sort({
			agent(claude, "idle", "s1", "work", "w1", "api", "b1"),
			agent(codex, "working", "s1", "work", "w1", "api", "b2"),
			agent(claude, "done", "s1", "work", "w2", "docs", "b3"),
			agent(claude, "blocked", "s2", "home", "w3", "site", "b4"),
			agent(claude, "idle", "s1", "work", "w4", "old", "b5"),
		})
	end
	local state = { workspaces = {
		["ws-a"] = { window_id = "w1", label = "api", members = { b1 = { name = "claude-1" }, b2 = { name = "codex-1" } } },
		["ws-g"] = { window_id = "w4", label = "old", gone_at = 1, members = { b5 = { name = "claude-9" } } },
	} }
	local rows = fresh()
	local spaces = D.workspaces(rows, state)
	local function ids()
		local out = {}
		for k, s in ipairs(spaces) do
			out[k] = s.id .. ":" .. #s.items
		end
		return table.concat(out, " ")
	end
	equal(ids(), "s2/w3:1 ws-a:2 s1/w2:1 s1/w4:1", "by session and workspace, needs-you first, then Rex's order")
	equal(rows[spaces[2].items[1]].state, "working", "a workspace's most urgent agent first")
	equal(rows[spaces[2].items[1]].name, "codex-1", "members carry their chat names")
	equal(rows[spaces[3].items[1]].name, nil, "an unknown tab's agent has none")
	equal(spaces[4].label, "old", "a gone workspace's tab groups by itself")
	local list = D.space_lines(spaces, 24, 2)
	local text = plain(list)
	has(text, "WORKSPACES · 4", "the list's heading counts the workspaces")
	equal(text:find("home", 1, true) < text:find("work", 1, true), true, "the session that needs you first")
	has(text, "› ● api", "the selected workspace")
	has(text, "✓ docs", "a workspace's most urgent state")
	for i, line in ipairs(list) do
		equal(D.ui.width(line) <= 24, true, "list line " .. i .. " fits")
		if plain({ line }):find("docs", 1, true) then
			equal(list.acts[i].index, 3, "a click on a workspace selects it")
		end
	end
	local short = D.space_lines(spaces, 24, 4, 4)
	equal(#short, 4, "a list taller than the page is cut to it")
	equal(plain({ short[1] }):find("WORKSPACES", 1, true) ~= nil, true, "keeping its heading")
	has(plain(short), "› ", "and the selected workspace")
	for i = 1, #short do
		if plain({ short[i] }):find("› ", 1, true) then
			equal(short.acts[i].index, 4, "whose click still selects it")
		end
	end
	local raw = table.concat(D.lines(rows, 120, { items = spaces[2].items, selected = 0 }), "\n")
	local boxes = plain({ raw })
	has(boxes, "codex-1", "a member's box is labelled with its chat name")
	hasnt(boxes, "site", "and shows only that workspace")
	hasnt(raw, "\27[7m", "no box stands out with nothing selected")

	-- Keys: ↑↓ a workspace, ←→ an agent in it, Tab members or chat, Enter goes.
	local jumped
	local jump = D.jump
	D.jump = function(r) jumped = r end
	D.dash.rows, D.dash.workspaces, D.dash.focus = rows, state, "members"
	D.dash.selected = spaces[2].items[1]
	D.key("down")
	equal(rows[D.dash.selected].ws, "s1/w2", "↓ the next workspace")
	D.key("up")
	D.key("up")
	equal(rows[D.dash.selected].ws, "s2/w3", "↑ the one before")
	D.key("up")
	equal(rows[D.dash.selected].ws, "s2/w3", "nothing above the first")
	D.act({ kind = "space", index = 2 })
	equal(D.dash.selected, spaces[2].items[1], "a click on a workspace selects its most urgent agent")
	D.key("right")
	equal(D.dash.selected, spaces[2].items[2], "→ the next agent in it")
	D.key("right")
	equal(D.dash.selected, spaces[2].items[2], "only in it")
	D.key("\t")
	equal(D.dash.focus, "chat", "Tab moves to the chat")
	has(plain({ D.view(120).footer }), "Tab members", "and says how to go back")
	D.key("left")
	equal(D.dash.selected, spaces[2].items[2], "←→ don't move in the chat")
	D.key("\r")
	equal(jumped, rows[spaces[2].items[2]], "Enter goes to the selected agent")
	D.key("\t")
	equal(D.dash.focus, "members", "Tab again, the members")
	-- Agents in the same state are each reachable.
	local twins = D.sort({
		agent(claude, "idle", "s1", "work", "w1", "api", "t1"),
		agent(codex, "idle", "s1", "work", "w1", "api", "t2"),
		agent(claude, "idle", "s1", "work", "w1", "api", "t3"),
	})
	D.dash.rows, D.dash.selected = twins, 1
	D.key("right")
	D.key("right")
	equal(D.dash.selected, 3, "→ walks agents in the same state")
	D.key("left")
	D.key("\r")
	equal(jumped, twins[2], "and Enter goes to the one picked")
	D.dash.rows, D.dash.selected = rows, spaces[2].items[2]
	D.jump = jump

	-- a flips the scope and keeps the workspace for the next read; before
	-- the first read, the one the float was given.
	D.dash.rows, D.dash.want = nil, "ws-given"
	D.key("a")
	equal(D.dash.want, "ws-given", "a before the first read keeps the given workspace")
	D.dash.rows, D.dash.scope, D.dash.want = rows, "all", nil
	D.key("a")
	equal(D.dash.scope, "session", "a: this session")
	equal(D.dash.want, "ws-a", "keeping the workspace")
	equal(D.dash.rows, nil, "read again")

	-- A refresh reads workspaces.json and selects the wanted workspace; in
	-- this session's scope only this session is read.
	rex.exec({ "/bin/mkdir", "-p", REX_FLOW_STATE_DIR }, { timeout = 5 })
	assert(dofile(dir .. "workspaces.lua").save(REX_FLOW_STATE_DIR .. "/workspaces.json", state))
	local saved = { call = rex.call, block_call = rex.block.call, session = D.agents.session }
	local viewed = {}
	rex.call = function(method, args)
		if method == "session.list" then
			return { sessions = { { session_id = "s1", label = "work" }, { session_id = "s2", label = "home" } } }
		elseif method == "session.view" then
			viewed[#viewed + 1] = args.session_id
			return { windows = {
				{ window_id = "w1", label = "api", layers = { { blocks = { { block_id = "b1" }, { block_id = "b2" } } } } },
				{ window_id = "w2", label = "docs", layers = { { blocks = { { block_id = "b3" } } } } },
			} }
		end
		return {}
	end
	rex.block.call = function(_, method)
		if method == "program_status" then
			return { records = {} }
		end
		return { foreground = { argv0 = "claude", pid = 7 } }
	end
	D.agents.session = function() return claude, { status = {} } end
	D.dash.session_id = "s1"
	D.refresh()
	equal(table.concat(viewed, " "), "s1", "this session's scope reads only it")
	equal(D.dash.rows[D.dash.selected].ws, "ws-a", "the wanted workspace is selected")
	equal(D.dash.rows[D.dash.selected].name, "claude-1", "named from workspaces.json")
	equal(D.dash.want, nil, "once")
	D.dash.want, D.dash.rows = "s1/w2", nil
	D.refresh()
	equal(D.dash.rows[D.dash.selected].ws, "s1/w2", "an unknown tab selected by its ID")
	D.key("a")
	viewed = {}
	D.refresh()
	equal(table.concat(viewed, " "), "s1 s2", "all sessions")
	equal(D.dash.rows[D.dash.selected].ws, "s1/w2", "still on the same workspace")

	-- Going to an agent: its layer shown, its pane focused, its tab selected
	-- in the Rex app, and the float closed.
	local calls = {}
	rex.call = function(method, args)
		calls[#calls + 1] = { method = method, args = args }
		if method == "client.list" then
			return { clients = { { client_id = "app1", info = { kind = "app" } }, { client_id = "cli", info = { kind = "cli" } } } }
		end
		return nil, "none"
	end
	local target = D.row(claude, {}, nil, { session_id = "s9", window_id = "w9", block_id = "b9", minimized = "L9" })
	D.jump(target)
	local seen = {}
	for _, call in ipairs(calls) do
		seen[call.method] = call.args
	end
	equal(seen["session.set_layer_state"].layer_id, "L9", "a minimized float comes back")
	equal(seen["session.focus_block"].block_id, "b9", "the pane is focused")
	equal(seen["client.perform"].client_id .. " " .. seen["client.perform"].args.window_id, "app1 w9", "its tab shown in the app")
	equal(stopped, 0, "and the Dashboard closes")
	stopped = nil
	rex.call, rex.block.call, D.agents.session = saved.call, saved.block_call, saved.session
	D.dash.rows, D.dash.workspaces, D.dash.session_id, D.dash.scope = nil, nil, nil, "all"
	os.remove(REX_FLOW_STATE_DIR .. "/workspaces.json")
end

-- The float draws the Dashboard full size: a title bar, the counts, the
-- boxes, the chat and Activity, and the keys on the last row.
do
	local claude = D.agents.claude
	local saved = { call = rex.call, block_call = rex.block.call, session = D.agents.session, write = io.write }
	rex.call = function(method)
		if method == "session.list" then
			return { sessions = { { session_id = "session:a", label = "work" } } }
		elseif method == "session.view" then
			return { windows = { { window_id = "window:a", label = "api", layers = { { blocks = {
				{ block_id = "block:agent", creator_name = "com.superlogical.terminal" },
			} } } } } }
		end
		return {}
	end
	rex.block.call = function(_, method)
		if method == "program_status" then
			return { records = { { state = "blocked", msg = "Allow edit?", updated_at = "2026-11-30T18:17:20Z" } } }
		end
		return { foreground = { argv0 = "claude", pid = 7 } }
	end
	D.agents.session = function() return claude, { name = "float", model = "claude-opus-5-5", status = { used = 40 } } end
	equal(V.spawn("refresh", D.refresh), true, "the refresh runs as a task")
	for _ = 1, 50 do
		if not V.step_tasks(0.1) then
			V.step_tasks(0.1)
		end
		if D.dash.rows then
			break
		end
	end
	equal(D.dash.rows and #D.dash.rows, 1, "the task read one agent")
	local function draw(cols, height)
		local out = {}
		io.write = function(s) out[#out + 1] = s end
		V.cols, V.rows, V.scroll = cols, height, 0
		V.draw()
		io.write = saved.write
		local screen = table.concat(out):gsub("^\27%[%?2026h", ""):gsub("\27%[%?2026l$", ""):gsub("^\27%[H", "")
		local rows = {}
		for row in (screen .. "\27[K\r\n"):gmatch("(.-)\27%[K\r\n") do
			rows[#rows + 1] = row:gsub("\27%[J$", "")
		end
		equal(#rows, height, "the frame fills the float's " .. height .. " rows")
		for i, row in ipairs(rows) do
			equal(D.ui.width(row) <= cols - 1, true, "row " .. i .. " of " .. cols .. " stops short of the edge")
		end
		return rows
	end
	local small = plain(draw(100, 30))
	has(small, "WORKSPACES · 1", "the workspaces at 100 columns")
	has(small, "Claude · float", "and the agent's box")
	local rows = draw(160, 40)
	local text = plain(rows)
	has(plain({ rows[1] }), "Agent Dashboard", "the title bar")
	has(plain({ rows[3] }), "1 needs you", "the counts, pinned")
	has(text, "Claude · float", "the agent's box")
	has(text, "Allow edit?", "what it waits for")
	has(text, "CHAT", "the workspace's chat")
	has(text, "LAST ACTIVITY (1 HOUR)", "the Activity box")
	has(plain({ rows[40] }), "q close", "the keys on the last row")

	-- A click on the box selects it; a click on the scope line flips it.
	local box_row
	for i, row in ipairs(rows) do
		if plain({ row }):find("Claude · float", 1, true) then
			box_row = i
		end
	end
	local box_x = D.list_width(159) + 3
	equal(V.hit(box_x, box_row).index, 1, "a click on the box goes to its agent")
	equal(V.hit(3, 3).kind, "scope", "a click on the counts flips the scope")
	equal(V.hit(3, 1), nil, "the title bar does nothing")

	equal(V.hit(3, 4), nil, "nor does the blank row under the counts")
	local below = 40 - 2 - V.layout.pinned + V.layout.scroll
	V.layout.actions[below] = V.layout.actions[below] or { kind = "space" }
	equal(V.hit(3, 40), nil, "nor the footer, over the first line scrolled off below")

	-- Keys come in as the terminal sends them: escape sequences for Shift+↑
	-- and clicks, read byte by byte.
	local real_read, jumped = io.read, nil
	local function typed(seq)
		local bytes = {}
		for ch in seq:gmatch(".") do
			bytes[#bytes + 1] = ch
		end
		io.read = function() return table.remove(bytes, 1) end
		V.key(table.remove(bytes, 1))
		io.read = real_read
	end
	typed("\27[1;2A")
	equal(stopped, nil, "Shift+↑ doesn't close the float")
	local jump = D.jump
	D.jump = function(r) jumped = r end
	D.dash.selected = 2
	typed("\27[<0;" .. box_x .. ";" .. box_row .. "M")
	equal(D.dash.selected, 1, "a click selects the box")
	equal(jumped, nil, "and stays")
	typed("\27[<0;" .. box_x .. ";" .. box_row .. "M")
	equal(jumped, D.dash.rows[1], "a second click goes to its agent")
	D.jump = jump
	V.scroll = 0
	typed("\27[<65;3;10M")
	equal(V.scroll, 3, "the wheel scrolls")
	V.key("q")
	equal(stopped, 0, "q closes the float")
	stopped = nil

	-- Two sessions, long names, and named members, at both sizes; a click on
	-- the list selects a workspace.
	local long = string.rep("a long tab name ", 4)
	local function agent(state, s, label, w, tab, b)
		return D.row(claude, { status = { used = 20 }, cwd = "/src/" .. long }, { state = state, msg = long }, { session_id = s, session_label = label, window_id = w, window_label = tab, block_id = b })
	end
	D.dash.rows = D.sort({
		agent("idle", "s1", "work " .. long, "w1", long, "b1"),
		agent("working", "s1", "work " .. long, "w1", long, "b2"),
		agent("blocked", "s2", "home", "w2", "site", "b3"),
		agent("done", "s2", "home", "w3", "docs", "b4"),
	})
	D.dash.workspaces = { workspaces = { ["ws-a"] = { window_id = "w1", members = { b1 = { name = "claude-1" }, b2 = { name = "claude-2" } } } } }
	for i, r in ipairs(D.dash.rows) do
		if r.block_id == "b1" then
			D.dash.selected = i
		end
	end
	draw(100, 30)
	rows = draw(160, 40)
	local text2 = plain(rows)
	has(text2, "WORKSPACES · 3", "three workspaces")
	has(text2, "claude-1", "members named")
	local docs_row
	for i, row in ipairs(rows) do
		if plain({ row }):sub(1, 30):find("docs", 1, true) then
			docs_row = i
		end
	end
	equal(V.hit(3, docs_row).kind, "space", "a click on the list picks a workspace")
	V.key({ button = 0, x = 3, y = docs_row, press = true })
	equal(D.dash.rows[D.dash.selected].block_id, "b4", "and selects its agent")

	-- The chat: threads with their replies under them, the newest message at
	-- the bottom, read on as the log grows.
	local width = D.ui.width
	local t = os.time() - 120
	local hm = os.date("%H:%M", t)
	local function line(left, id, n)
		return left .. string.rep(" ", n - width(left) - #id) .. id
	end
	equal(table.concat(D.wrap("one two three", 7), "|"), "one two|three", "text wraps at spaces")
	equal(table.concat(D.wrap("a\n\nб в\n", 5), "|"), "a||б в", "keeping its lines, by characters")
	equal(table.concat(D.wrap(string.rep("x", 12), 5), "|"), "xxxxx|xxxxx|xx", "a long word is cut")
	equal(#D.wrap("", 5), 0, "no text, no lines")
	equal(#D.wrap("abc", 0), 3, "a width under one still ends")
	local chat_rows = D.chat_lines({
		{ id = "m1", ts = t, from = "claude-1", to = { "codex-1" }, thread = "m1", kind = "task", text = "Fix the login" },
		{ id = "m2", ts = t, from = "codex-1", to = "all", thread = "m2", kind = "note", text = "On\27[2J it" },
		{ id = "m3", ts = t, from = "codex-1", to = { "claude-1" }, thread = "m1", kind = "reply", round = 2, text = "Done" },
	}, 50, { ["claude-1"] = "claude" })
	equal(plain(chat_rows), table.concat({
		line(hm .. " codex-1 → all note", "m2", 50),
		"  On it",
		"",
		line(hm .. " claude-1 → codex-1 task", "m1", 50),
		"  Fix the login",
		line("  ↳ " .. hm .. " codex-1 → claude-1 reply r2", "m3", 50),
		"    Done",
	}, "\n"), "threads by their newest message, replies indented under the first")
	has(chat_rows[4], D.ui.themes.claude.accent .. D.ui.colours.bold .. "claude-1", "a sender in its agent's colour")
	has(chat_rows[1], D.ui.themes.codex.accent .. D.ui.colours.bold .. "codex-1", "or its name's")

	-- Waiting: a task or discussion the watcher hasn't pushed to every
	-- recipient yet, by its acks. Replies and notes never wait, and a message
	-- to "all" skips members that joined after it.
	local wmsgs = {
		{ id = "m1", ts = t, from = "claude-1", to = { "codex-1" }, thread = "m1", kind = "task", text = "Port it" },
		{ id = "m2", ts = t, from = "claude-1", to = "all", thread = "m2", kind = "discussion", text = "Which cache?" },
		{ id = "m3", ts = t, from = "codex-1", to = { "claude-1" }, thread = "m1", kind = "reply", text = "Done" },
		{ id = "m4", ts = t, from = "codex-1", to = "all", thread = "m4", kind = "note", text = "Noted" },
	}
	local wmembers = { { name = "claude-1" }, { name = "codex-1" }, { name = "pi-1" } }
	local push = dofile(dir .. "push.lua")
	local function waiting_ids(acks)
		local w, ids = push.waiting(wmsgs, wmembers, acks), {}
		for _, m in ipairs(wmsgs) do
			if w[m.id] then
				ids[#ids + 1] = m.id
			end
		end
		return table.concat(ids, " ")
	end
	local fresh = { joined = 0, acked = 0 }
	equal(waiting_ids({ ["claude-1"] = fresh, ["codex-1"] = fresh, ["pi-1"] = fresh }), "m1 m2", "tasks and discussions wait before their acks")
	equal(waiting_ids({ ["codex-1"] = { joined = 0, acked = 2 }, ["pi-1"] = fresh }), "m2", "until each recipient has it")
	equal(waiting_ids({ ["codex-1"] = { joined = 0, acked = 2 }, ["pi-1"] = { joined = 2, acked = 0 } }), "", "a member that joined after a message to all doesn't wait for it")
	equal(waiting_ids({ ["codex-1"] = { joined = 5, acked = 0 } }), "m1", "one naming it still does; one the watcher hasn't seen gets none to all")
	local wlines = D.chat_lines(wmsgs, 50, {}, { m1 = true, m2 = true })
	has(plain({ wlines[1] }), "discussion", "the discussion first")
	has(plain({ wlines[1] }), "waiting · m2", "says it's waiting")
	has(plain(wlines), "waiting · m1", "so does the task")
	hasnt(plain(wlines), "waiting · m3", "never a reply")
	for _, l in ipairs(wlines) do
		equal(width(plain({ l })) <= 50, true, "a waiting row fits: " .. plain({ l }))
	end

	-- The heartbeat: missing, fresh, stale or unreadable.
	local beat = REX_FLOW_STATE_DIR .. "/watcher.json"
	local function write(path, text)
		local f = assert(io.open(path, "w"))
		f:write(text)
		f:close()
	end
	rex.exec({ "/bin/mkdir", "-p", REX_FLOW_STATE_DIR .. "/chat" }, { timeout = 5 })
	os.remove(beat)
	local now = os.time()
	equal(push.delivery_paused(REX_FLOW_STATE_DIR, now), true, "no heartbeat: delivery paused")
	write(beat, rex.json.encode({ pid = 1, at = now - 15, instance_id = "i" }))
	equal(push.delivery_paused(REX_FLOW_STATE_DIR, now), false, "a heartbeat 15 s old is fine")
	write(beat, rex.json.encode({ pid = 1, at = now - 16, instance_id = "i" }))
	equal(push.delivery_paused(REX_FLOW_STATE_DIR, now), true, "older is paused")
	write(beat, "{")
	equal(push.delivery_paused(REX_FLOW_STATE_DIR, now), true, "so is an unreadable one")

	-- Reading on: a new reply to an older thread lands at the bottom; a
	-- half-written line waits; a log that shrank, or another workspace, is
	-- read from the start.
	local clog = C.path(REX_FLOW_STATE_DIR, "ws-c")
	local other_log = C.path(REX_FLOW_STATE_DIR, "ws-d")
	local function say(path, from, to, kind, text, extra)
		local m = { ts = t, from = from, to = to, kind = kind, text = text }
		for k, v in pairs(extra or {}) do
			m[k] = v
		end
		return assert(C.append(path, m))
	end
	say(clog, "claude-1", { "codex-1" }, "task", "Fix the login")
	say(clog, "codex-1", "all", "note", "Looking")
	equal(#D.read_chat("ws-c"), 2, "the log read")
	say(clog, "codex-1", { "claude-1" }, "reply", "Done", { thread = "m1" })
	local msgs = D.read_chat("ws-c")
	equal(#msgs, 3, "a new message read on a refresh")
	local after = D.chat_lines(msgs, 50, {})
	equal(plain({ after[#after] }), "    Done", "the newest at the bottom, under its thread")
	local f = assert(io.open(clog, "ab"))
	f:write('{"id":"m4","ts":' .. t .. ',"from":"codex-1"')
	f:close()
	equal(#D.read_chat("ws-c"), 3, "a half-written line waits")
	f = assert(io.open(clog, "ab"))
	f:write(',"to":"all","thread":"m4","kind":"note","text":"Half"}\n')
	f:close()
	equal(D.read_chat("ws-c")[4].text, "Half", "and is read once whole")
	say(other_log, "claude-1", "all", "note", "Elsewhere")
	D.dash.chat_scroll = 5
	equal(D.read_chat("ws-d")[1].text, "Elsewhere", "another workspace, from the start")
	equal(D.dash.chat_scroll, 0, "at its newest")
	write(other_log, rex.json.encode({ id = "m1", ts = t, from = "pi-1", to = "all", thread = "m1", kind = "note", text = "New" }) .. "\n")
	msgs = D.read_chat("ws-d")
	equal(#msgs .. " " .. msgs[1].text, "1 New", "a log that shrank is read again")

	-- The float with a chat, at both sizes: the chat box ends just over the
	-- Activity box, which ends over the keys.
	for i = 1, 30 do
		say(clog, i % 2 == 0 and "claude-1" or "codex-1", "all", "note", "Note " .. i .. " ü " .. string.rep("w", i == 30 and 200 or 1))
	end
	say(clog, "codex-1", { "claude-1" }, "reply", "Last word", { thread = "m1", round = 2 })
	write(beat, rex.json.encode({ pid = 1, at = os.time(), instance_id = "i" }))
	D.dash.rows = D.sort({
		agent("idle", "s1", "work", "w1", "api", "b1"),
		agent("working", "s1", "work", "w1", "api", "b2"),
		agent("done", "s1", "work", "w2", "docs", "b3"),
	})
	D.dash.workspaces = { workspaces = { ["ws-c"] = { window_id = "w1", members = { b1 = { name = "claude-1", agent = "claude" }, b2 = { name = "codex-1", agent = "codex" } } } } }
	D.dash.selected, D.dash.focus, D.dash.chat_scroll = 1, "members", 0
	local function right_of(row, cols)
		local chars = {}
		for ch in plain({ row }):gmatch("[%z\1-\127\192-\255][\128-\191]*") do
			chars[#chars + 1] = ch
		end
		return table.concat(chars, "", D.list_width(cols - 1) + 2)
	end
	local function find(rows, cols, part, from)
		for i = from or 1, #rows do
			if right_of(rows[i], cols):find(part, 1, true) then
				return i
			end
		end
	end
	for _, size in ipairs({ { 160, 40 }, { 100, 30 } }) do
		local cols, height = size[1], size[2]
		local rw = cols - 1 - D.list_width(cols - 1) - 1
		rows = draw(cols, height)
		local top = find(rows, cols, "╭ CHAT")
		local act = find(rows, cols, "╭ LAST ACTIVITY")
		equal(right_of(rows[act - 1], cols), "", "a blank row between them at " .. cols)
		equal(top ~= nil and act ~= nil, true, "the chat and Activity at " .. cols)
		equal(right_of(rows[top], cols), "╭ CHAT " .. string.rep("─", rw - 21) .. " 35 messages ╮", "the chat's title at " .. cols)
		equal(right_of(rows[act - 3], cols), "│ " .. line("    Last word", "", rw - 4) .. " │", "the newest message is the chat's last line at " .. cols)
		equal(right_of(rows[act - 2], cols), "╰" .. string.rep("─", rw - 2) .. "╯", "the chat box ends there")
		has(right_of(rows[act - 4], cols), "↳ " .. hm .. " codex-1 → claude-1 reply r2", "under its thread, with its round")
		equal(right_of(rows[height - 1], cols):sub(1, 3), "╰", "the Activity box ends over the keys at " .. cols)
		hasnt(plain(rows), "delivery paused", "no pause with a fresh heartbeat at " .. cols)
		if cols == 160 then
			has(plain(rows), "│   " .. string.rep("w", rw - 6) .. " │", "a long word cut to fit")
		end
	end

	-- A refresh after a new message shows it at the bottom.
	say(clog, "claude-1", { "codex-1" }, "reply", "Thanks", { thread = "m1" })
	rows = draw(160, 40)
	local act = find(rows, 160, "╭ LAST ACTIVITY")
	has(right_of(rows[find(rows, 160, "╭ CHAT")], 160), "36 messages", "a refresh reads the new message")
	has(right_of(rows[act - 3], 160), "    Thanks", "at the chat's bottom")

	-- Scrolling: in the chat, ↑↓, PgUp PgDn and the wheel move it, and it
	-- stops at both ends; in the members, ↑↓ still pick a workspace.
	D.key("pageup")
	equal(D.dash.chat_scroll, 0, "PgUp doesn't scroll the chat from the members")
	D.key("\t")
	has(plain({ D.view(120).footer }), "↑↓ scroll · PgUp PgDn page · Tab members", "the chat's keys")
	D.key("down")
	equal(D.dash.chat_scroll, 0, "nothing below the newest")
	D.key("up")
	equal(D.dash.chat_scroll, 1, "↑ one line back")
	rows = draw(100, 30)
	has(plain(rows), "↓ 1 more", "the chat says there is more below")
	hasnt(plain(rows), "Thanks", "the newest line scrolled out")
	local page = D.dash.chat_page
	D.key("pageup")
	equal(D.dash.chat_scroll, page, "PgUp a page back")
	D.key("pagedown")
	equal(D.dash.chat_scroll, 1, "PgDn a page on")
	-- The cut long word, scrolled into view at 100 columns.
	local rw100 = 100 - 1 - D.list_width(99) - 1
	local wrapped = D.chat_lines(D.read_chat("ws-c"), rw100 - 4, {})
	for i, l in ipairs(wrapped) do
		if plain({ l }) == "  " .. string.rep("w", rw100 - 6) then
			D.dash.chat_scroll = #wrapped - i
		end
	end
	has(plain(draw(100, 30)), "│   " .. string.rep("w", rw100 - 6) .. " │", "a long word cut to fit at 100")
	D.dash.chat_scroll = 1
	local screen = V.scroll
	V.key({ button = 64, x = 60, y = 20, press = true })
	equal(D.dash.chat_scroll, 4, "the wheel scrolls the chat")
	V.key({ button = 65, x = 60, y = 20, press = true })
	equal(D.dash.chat_scroll, 1, "both ways")
	equal(V.scroll, screen, "and not the screen")
	for _ = 1, 50 do
		D.key("pageup")
	end
	rows = draw(160, 40)
	local all_lines = D.chat_lines(D.read_chat("ws-c"), 160 - 1 - D.list_width(159) - 1 - 4, {})
	equal(D.dash.chat_scroll, #all_lines - D.dash.chat_page, "the top stops at the oldest line")
	has(right_of(rows[find(rows, 160, "CHAT") + 1], 160), hm .. " codex-1 → all note", "the thread with the oldest last message")
	has(right_of(rows[find(rows, 160, "CHAT")], 160), "╭  CHAT  ─", "the chat's title stands out in its focus")
	D.key("\t")
	V.key({ button = 65, x = 60, y = 20, press = true })
	equal(V.scroll, 3, "the wheel scrolls the screen from the members")
	V.scroll = 0
	D.dash.chat_scroll = 0

	-- The drawn chat: a task waits until the watcher acks it; a note never
	-- does.
	local wlog = C.path(REX_FLOW_STATE_DIR, "ws-w")
	say(wlog, "claude-1", { "codex-1" }, "task", "Port it")
	say(wlog, "codex-1", "all", "note", "Noted")
	local saved_spaces = D.dash.workspaces
	D.dash.workspaces = { workspaces = { ["ws-w"] = { window_id = "w9", members = { b1 = { name = "claude-1", agent = "claude" }, b2 = { name = "codex-1", agent = "codex" } } } } }
	local function shown()
		local lines = D.details({ id = "ws-w", chat = true }, 80, 20, os.time())
		for _, l in ipairs(lines) do
			equal(width(plain({ l })) <= 80, true, "a details row fits: " .. plain({ l }))
		end
		return plain(lines)
	end
	has(shown(), "waiting · m1", "a task waits before its ack")
	hasnt(shown(), "waiting · m2", "a note never waits")
	local wacks = REX_FLOW_STATE_DIR .. "/chat/ws-w.acks.json"
	write(wacks, rex.json.encode({ ["codex-1"] = { joined = 0, acked = 1 } }))
	hasnt(shown(), "waiting", "and not after it")
	D.dash.workspaces = saved_spaces
	os.remove(wacks)
	os.remove(wlog)

	-- No key posts: every printable key and the named ones, in both
	-- focuses, make no Rex call and leave the log as it was.
	write(beat, rex.json.encode({ pid = 1, at = os.time() - 20, instance_id = "i" }))
	has(plain(draw(160, 40)), "delivery paused", "a stale heartbeat pauses delivery")
	local size_of = function(path)
		local h = assert(io.open(path, "rb"))
		local n = h:seek("end")
		h:close()
		return n
	end
	local before_size = size_of(clog)
	local real = { call = rex.call, exec = rex.exec, block_call = rex.block.call, jump = D.jump }
	local made = {}
	rex.call = function(method) made[#made + 1] = method end
	rex.exec = function(argv) made[#made + 1] = argv[1] return { ok = true, stdout = "" } end
	rex.block.call = function(_, method) made[#made + 1] = method end
	D.jump = function() end
	local keys = { "\t", "\r", "\n", "up", "down", "left", "right", "pageup", "pagedown", "shift_up", "shift_down" }
	for b = 32, 126 do
		keys[#keys + 1] = string.char(b)
	end
	local kept = D.dash.rows
	for _, focus in ipairs({ "members", "chat" }) do
		for _, k in ipairs(keys) do
			D.dash.rows, D.dash.focus = kept, focus
			V.key(k)
		end
	end
	rex.call, rex.exec, rex.block.call, D.jump = real.call, real.exec, real.block_call, real.jump
	equal(#made, 0, "no key calls Rex")
	equal(size_of(clog), before_size, "nor writes the chat")
	stopped, V.scroll, D.dash.focus, D.dash.chat_scroll, D.dash.scope, D.dash.want = nil, 0, "members", 0, "all", nil
	D.dash.rows = kept
	os.remove(beat)
	D.dash.workspaces = nil
	rex.call, rex.block.call, D.agents.session = saved.call, saved.block_call, saved.session
	D.dash.rows = nil
end

-- The script's own loop: it reads the agents, draws, and stops on q.
do
	local saved = { read = io.read, write = io.write, exec = rex.exec }
	local keys, out = { false, "q" }, {}
	rex.exec = function() return { ok = true, stdout = "" } end
	io.write = function(s) out[#out + 1] = s end
	io.read = function()
		local k = table.remove(keys, 1)
		if k == nil then
			error("STOP")
		end
		return k or nil
	end
	local ok, err = pcall(dofile, dir .. "dashboard-view.lua")
	io.read, io.write, rex.exec = saved.read, saved.write, saved.exec
	equal(ok, false, "the loop ran until the keys ran out")
	has(tostring(err), "STOP", "and only then")
	equal(stopped, 0, "q stops it")
	local text = plain({ table.concat(out) })
	has(text, "Agent Dashboard", "it drew its frame")
	has(text, "No coding agents are running in Rex.", "with the agents it read")
	stopped = nil
end
rex, os.getenv = real_rex, real_getenv
REX_FLOW_STATE_DIR = nil

-- The watcher against a fake Rex: it labels its client, writes a heartbeat
-- every 5 s, and wakes once per chat.nudge.
local function load_watcher(clients, world)
	world = world or { sessions = {}, views = {}, procs = {} }
	local w = { calls = {}, handlers = {}, timers = {}, logs = {}, replies = {}, world = world }
	rex = setmetatable({
		call = function(method, params)
			w.calls[#w.calls + 1] = { method = method, params = params }
			if method == "client.list" then
				return { clients = clients or {} }
			elseif method == "session.list" then
				return { sessions = world.sessions }
			elseif method == "session.attach" then
				return {}
			elseif method == "session.view" then
				local err = world.view_error and world.view_error(params.session_id)
				if err then
					return nil, err
				end
				return world.views[params.session_id]
			elseif method == "client.set_label" then
				w.label = params.label
				return {}
			elseif method == "server.status" then
				return { instance_id = "inst-1" }
			elseif method == "client.reply" then
				w.replies[#w.replies + 1] = params
				return {}
			elseif method == "session.new_layer" then
				if params.layout.block.label == world.fail_label then
					return nil, "no room"
				end
				if world.on_new_layer then
					world.on_new_layer(params)
				end
				w.layers = (w.layers or 0) + 1
				return { layer_id = "L" .. w.layers, block_ids = { "new" .. w.layers } }
			elseif method == "session.close_layer" and world.close_error then
				local err = world.close_error
				world.close_error = nil
				return nil, err
			elseif method == "session.move_block" or method == "session.set_layer_state"
				or method == "session.close_layer" or method == "block.close" then
				return {}
			end
			error("unexpected rex.call " .. tostring(method))
		end,
		exec = function(argv, opts)
			if argv[3] == "echo $PPID" then
				return { ok = true, stdout = "4242\n" }
			end
			return real_rex.exec(argv, opts)
		end,
		after = function(seconds, fn)
			w.timers[#w.timers + 1] = { seconds = seconds, fn = fn }
		end,
		on = function(event, fn)
			w.handlers[event] = fn
		end,
		log = function(level, msg)
			w.logs[#w.logs + 1] = level .. " " .. msg
		end,
		stop = function()
			error("STOP", 0)
		end,
		sleep = function()
			if world.on_sleep then
				world.on_sleep()
			end
		end,
		block = { call = function(_, method, where)
			if method == "process" then
				return world.procs[where.block_id]
			elseif method == "program_status" then
				local state = (world.status or {})[where.block_id]
				return { records = state and { { state = state } } or {} }
			elseif method == "input" then
				w.inputs[#w.inputs + 1] = { block_id = where.block_id, parts = where.parts }
				return world.on_input and world.on_input(where) or {}
			end
		end },
	}, { __index = real_rex })
	w.rex = rex
	w.inputs = {}
	dofile = function(path)
		if world.agents and path:match("/agents/init%.lua$") then
			return world.agents
		elseif world.push and path:match("/push%.lua$") then
			return world.push
		end
		return real_dofile(path)
	end
	local hub_dir = REX_HUB_STATE_DIR
	REX_HUB_STATE_DIR = world.hub_dir or (tmp .. "/watcher-hub")
	local ok, err = pcall(assert(loadfile(dir .. "watcher.lua")))
	REX_HUB_STATE_DIR = hub_dir
	dofile = real_dofile
	rex = real_rex
	w.ok, w.err = ok, err
	return w
end
local function wakes(w)
	local n = 0
	for _, line in ipairs(w.logs) do
		if line:match("^debug rex%-flow: wake") then
			n = n + 1
		end
	end
	return n
end
local function read_json(path)
	local f = io.open(path, "r")
	if not f then
		return nil
	end
	local text = f:read("*a")
	f:close()
	return rex.json.decode(text)
end

REX_FLOW_STATE_DIR = tmp .. "/flow"
local heartbeat_file = REX_FLOW_STATE_DIR .. "/watcher.json"
local w = load_watcher()
equal(w.ok, true, "the watcher loads: " .. tostring(w.err))
equal(w.label, "rex-flow", "it labels its client rex-flow")
local beat = read_json(heartbeat_file)
equal(beat and beat.pid, 4242, "the heartbeat has the watcher's pid")
equal(beat.instance_id, "inst-1", "and the server's instance id")
equal(math.abs(beat.at - os.time()) <= 2, true, "and the time")
equal(#w.timers, 2, "the next heartbeat and delivery pass are scheduled")
equal(w.timers[1].seconds, 5, "the heartbeat in 5 s")
equal(w.timers[2].seconds, 2, "delivery in 2 s")
os.remove(heartbeat_file)
rex = setmetatable({ after = function(s, fn) w.timers[#w.timers + 1] = { seconds = s, fn = fn } end }, { __index = real_rex })
w.timers[1].fn()
rex = real_rex
equal(read_json(heartbeat_file) ~= nil, true, "the timer writes the heartbeat again")
equal(#w.timers, 3, "and schedules the next one")
equal(wakes(w), 0, "heartbeats don't wake it")
os.remove(heartbeat_file)
rex.exec({ "/bin/mkdir", "-p", heartbeat_file .. "/x" }, { timeout = 5 })
rex = setmetatable({ after = function(s, fn) w.timers[#w.timers + 1] = { seconds = s, fn = fn } end,
	log = function(level, msg) w.logs[#w.logs + 1] = level .. " " .. msg end }, { __index = real_rex })
w.timers[1].fn()
rex = real_rex
equal(w.logs[#w.logs]:match("^warn rex%-flow: writing the heartbeat: ") ~= nil, true, "a failed rename is logged: " .. tostring(w.logs[#w.logs]))
equal(rex.exec({ "/bin/ls", REX_FLOW_STATE_DIR }, { timeout = 5 }).stdout:find(".tmp.", 1, true), nil, "and its temp file removed")
rex.exec({ "/bin/rm", "-rf", heartbeat_file }, { timeout = 5 })

rex = setmetatable({ call = function(method, params)
	if method == "client.reply" then
		w.replies[#w.replies + 1] = params
		return {}
	end
	error("unexpected rex.call " .. tostring(method))
end, log = function(level, msg) w.logs[#w.logs + 1] = level .. " " .. msg end,
after = function(s, fn) w.timers[#w.timers + 1] = { seconds = s, fn = fn } end }, { __index = real_rex })
local perform = w.handlers.client_perform_requested
perform({}, { action = "chat.nudge", call_id = "1", args = { ws = "ws-a" } })
equal(wakes(w), 1, "one nudge, one wake-up")
equal(w.replies[1].call_id, "1", "answered with its call id")
equal(w.replies[1].result.ok, true, "as done")
perform({}, { action = "chat.nudge", call_id = "2" })
equal(wakes(w), 2, "a second change, a second wake-up")
equal(#w.replies, 2, "each nudge is answered")
perform({}, { action = "other", call_id = "3" })
equal(wakes(w), 2, "another action doesn't wake it")
equal(w.replies[3].error.code, "not_supported", "and is declined")
rex = real_rex

-- A second copy quits before it labels itself or writes a heartbeat.
os.remove(heartbeat_file)
w = load_watcher({ { info = { label = "rex-flow" } } })
equal(w.err, "STOP", "a second watcher stops")
equal(w.label, nil, "without labelling itself")
equal(read_json(heartbeat_file), nil, "or writing a heartbeat")

-- Workspaces: a fixed ws-xxxx per tab and member names per pane.
local WS = dofile(dir .. "workspaces.lua")
local function pane(id, label)
	return { block_id = id, label = label, creator_name = "com.superlogical.terminal" }
end
local function tab(id, label, blocks)
	return { window_id = id, label = label, layers = { { kind = "tiled", blocks = blocks } } }
end
local function names(state, ws_id)
	local out = {}
	for _, m in ipairs(WS.members(state, ws_id)) do
		out[#out + 1] = m.block_id .. "=" .. m.name .. (m.role and (":" .. m.role) or "")
	end
	return table.concat(out, " ")
end
local work = { session_id = "s1", label = "work" }
local st = WS.empty()
local now = 1000000
local panes = {
	b1 = { cwd = "/a", agent = "claude" },
	b2 = { cwd = "/a" },
	b3 = { cwd = "/a", agent = "claude" },
	hub = { cwd = "/a", agent = "codex" },
}
WS.sync(st, work, { windows = { tab("w1", "api", {
	pane("b1"), pane("b2"), pane("b3", "Sidecar: api"), pane("hub", "Hub: codex"),
}) } }, panes, "inst-1", now)
local api = WS.workspace_of(st, "w1")
equal(api ~= nil and api:match("^ws%-%x%x%x%x$") ~= nil, true, "a tab gets a ws-xxxx id")
equal(names(st, api), "b1=claude-1", "only the agent pane joins; sidecar, shell and Hub panes don't")
equal(WS.member_of(st, "b1").name, "claude-1", "member_of finds the pane's member")
equal(select(2, WS.member_of(st, "b1")), api, "and its workspace")

-- Numbering after a close: names are never given out again.
panes.b2.agent = "claude"
local view1 = { windows = { tab("w1", "api", { pane("b1"), pane("b2"), pane("hub", "Hub: codex") }) } }
WS.sync(st, work, view1, panes, "inst-1", now)
equal(names(st, api), "b1=claude-1 b2=claude-2", "a second agent is numbered next")
equal(WS.unregister(st, "b1"), true, "a closed pane leaves")
panes.b1.agent = nil
panes.b2.agent = nil
WS.sync(st, work, view1, panes, "inst-1", now)
equal(names(st, api), "", "a pane whose agent exits leaves")
panes.b2.agent = "claude"
WS.sync(st, work, view1, panes, "inst-1", now)
equal(names(st, api), "b2=claude-3", "a new agent never takes an old number")

-- Hub runs join through register, with their role, and stay while their pane does.
WS.register(st, api, "hub", "codex", "partner", "/a")
WS.sync(st, work, view1, panes, "inst-1", now)
equal(names(st, api), "b2=claude-3 hub=codex-1:partner", "a partner keeps its role through a sync")
equal(WS.register(st, api, "hub", "codex", "hub").name, "codex-1", "registering again keeps the name")
WS.sync(st, work, { windows = { tab("w1", "api", { pane("b2") }) } }, panes, "inst-1", now)
equal(names(st, api), "b2=claude-3", "a member whose pane is gone leaves")

-- Two tabs with the same label, and an unnamed one, after a restart with new ids.
st = WS.empty()
local procs1 = { a1 = { cwd = "/x", agent = "claude" }, a2 = { cwd = "/y", agent = "claude" }, a3 = { cwd = "/z", agent = "codex" } }
WS.sync(st, work, { windows = {
	tab("w1", "api", { pane("a1") }), tab("w2", "api", { pane("a2") }), tab("w3", "Window 1a2b", { pane("a3") }),
} }, procs1, "inst-1", now)
local x, y, z = WS.workspace_of(st, "w1"), WS.workspace_of(st, "w2"), WS.workspace_of(st, "w3")
equal(x ~= y and y ~= z, true, "each tab has its own workspace")
WS.end_sessions(st, {}, now)
equal(WS.workspace_of(st, "w1"), nil, "a session that isn't open leaves its tabs gone")
local procs2 = { n1 = { cwd = "/z" }, n2 = { cwd = "/y" }, n3 = { cwd = "/x" } }
work = { session_id = "s2", label = "work" }
WS.sync(st, work, { windows = {
	tab("v1", "Window 9f9f", { pane("n1") }), tab("v2", "api", { pane("n2") }), tab("v3", "api", { pane("n3") }),
} }, procs2, "inst-2", now)
equal(WS.workspace_of(st, "v3"), x, "a tab is matched by label and its members' folders")
equal(WS.workspace_of(st, "v2"), y, "and its twin with the same label too")
equal(WS.workspace_of(st, "v1"), z, "an unnamed tab by its members' folders")
equal(st.workspaces[x].gone_at, nil, "a matched tab is no longer gone")
equal(names(st, x), "", "old panes leave on a match")
procs2.n3.agent = "claude"
WS.sync(st, work, { windows = {
	tab("v1", "Window 9f9f", { pane("n1") }), tab("v2", "api", { pane("n2") }), tab("v3", "api", { pane("n3") }),
} }, procs2, "inst-2", now)
equal(names(st, x), "n3=claude-1", "an agent back after a restart gets its name again")

-- Same label and folders: the place decides.
st = WS.empty()
work = { session_id = "s1", label = "work" }
local same = { a1 = { cwd = "/x" }, a2 = { cwd = "/x" } }
WS.sync(st, work, { windows = { tab("w1", "api", { pane("a1") }), tab("w2", "api", { pane("a2") }) } }, same, "inst-1", now)
x, y = WS.workspace_of(st, "w1"), WS.workspace_of(st, "w2")
work = { session_id = "s2", label = "work" }
WS.sync(st, work, { windows = { tab("v1", "api", { pane("a1") }), tab("v2", "api", { pane("a2") }) } }, same, "inst-2", now)
equal(WS.workspace_of(st, "v1"), x, "the first twin stays first")
equal(WS.workspace_of(st, "v2"), y, "and the second second")
-- Another session's tab with the same label isn't taken.
WS.sync(st, { session_id = "s3", label = "play" }, { windows = { tab("p1", "api", {}) } }, {}, "inst-2", now)
local p1 = WS.workspace_of(st, "p1")
equal(p1 ~= x and p1 ~= y, true, "a tab in another session gets its own workspace")

-- A gone tab: marked gone, never taken by a new tab of the same server, dropped after 7 days.
WS.sync(st, work, { windows = { tab("v1", "api", { pane("a1") }) } }, same, "inst-2", now)
equal(WS.workspace_of(st, "v2"), nil, "a closed tab's workspace is gone")
equal(st.workspaces[y].gone_at, now, "with the time it went")
WS.sync(st, work, { windows = { tab("v1", "api", { pane("a1") }), tab("v4", "api", { pane("a2") }) } }, same, "inst-2", now)
equal(WS.workspace_of(st, "v4") ~= y, true, "a new tab with its label gets a new workspace")
equal(#WS.prune(st, now + 7 * 24 * 3600 - 1), 0, "a workspace gone for less than 7 days stays")
local dropped = WS.prune(st, now + 7 * 24 * 3600)
equal(dropped[1], y, "a workspace gone for 7 days is dropped and returned")
equal(st.workspaces[y], nil, "and is no longer in the file")
equal(st.workspaces[x] ~= nil, true, "a live one stays")

-- A tab with no folder yet doesn't take a twin's workspace that a later tab fits better.
st = WS.empty()
work = { session_id = "s1", label = "work" }
local moved = { a1 = { cwd = "/y", agent = "claude" }, a2 = { cwd = "/x", agent = "claude" } }
WS.sync(st, work, { windows = { tab("w1", "api", { pane("a1") }), tab("w2", "api", { pane("a2") }) } }, moved, "inst-1", now)
local wy, wx = WS.workspace_of(st, "w1"), WS.workspace_of(st, "w2")
work = { session_id = "s2", label = "work" }
WS.sync(st, work, { windows = { tab("v1", "api", {}), tab("v2", "api", { pane("a1") }) } }, moved, "inst-2", now)
equal(WS.workspace_of(st, "v2"), wy, "the tab with the folder gets its workspace")
equal(WS.workspace_of(st, "v1"), wx, "and the tab without one the other")

-- A tab closed before a restart isn't taken by a tab after it.
st = WS.empty()
work = { session_id = "s1", label = "work" }
WS.sync(st, work, { windows = { tab("w1", "api", { pane("a1") }), tab("w2", "api", { pane("a2") }) } }, same, "inst-1", now)
x, y = WS.workspace_of(st, "w1"), WS.workspace_of(st, "w2")
WS.sync(st, work, { windows = { tab("w2", "api", { pane("a2") }) } }, same, "inst-1", now)
work = { session_id = "s2", label = "work" }
WS.sync(st, work, { windows = { tab("v1", "api", { pane("a2") }) } }, same, "inst-2", now)
equal(WS.workspace_of(st, "v1"), y, "the open tab is matched")
WS.sync(st, work, { windows = { tab("v1", "api", { pane("a2") }), tab("v2", "api", { pane("a1") }) } }, same, "inst-2", now)
equal(WS.workspace_of(st, "v2") ~= x, true, "a new tab doesn't take the closed one's workspace")
-- New window ids that repeat old ones still go through matching.
work = { session_id = "s3", label = "work" }
WS.sync(st, work, { windows = { tab("v2", "api", { pane("a2") }), tab("v1", "api", { pane("a1") }) } }, same, "inst-3", now)
equal(WS.workspace_of(st, "v2"), y, "a repeated id binds by place, not by the old id")

-- A pane Rex can't tell about keeps its member; a detached partner's name
-- isn't taken by a plain pane.
st = WS.empty()
work = { session_id = "s1", label = "work" }
local pp = { a1 = { cwd = "/x", agent = "claude" }, h = { cwd = "/x", agent = "claude" } }
WS.sync(st, work, { windows = { tab("w1", "api", { pane("a1"), pane("h", "Hub: claude") }) } }, pp, "inst-1", now)
x = WS.workspace_of(st, "w1")
WS.register(st, x, "h", "claude", "partner", "/x")
WS.sync(st, work, { windows = { tab("w1", "api", { pane("a1"), pane("h", "Hub: claude") }) } }, { h = pp.h }, "inst-1", now)
equal(names(st, x), "a1=claude-1 h=claude-2:partner", "a failed process call doesn't drop a member")
WS.register(st, x, "g", "claude", "hub", "/x", "helper")
work = { session_id = "s2", label = "work" }
WS.sync(st, work, { windows = { tab("v1", "api", { pane("n1") }) } }, { n1 = { cwd = "/x", agent = "claude" } }, "inst-2", now)
equal(names(st, x), "n1=claude-1", "a plain pane takes back a plain member's name")
equal(WS.register(st, x, "n3", "claude", "partner", "/x").name, "claude-3", "a new partner run never takes a left partner's name")
equal(WS.register(st, x, "n2", "claude", "partner", "/x", "claude-2").name, "claude-2", "a partner is restored by its name")
equal(#st.workspaces[x].left, 0, "and nothing is left to take: a Hub run's member isn't kept")

-- The file: saved through a temp name, read back, and a corrupt one reads as empty.
local wsdir = tmp .. "/ws"
rex.exec({ "/bin/mkdir", "-p", wsdir }, { timeout = 5 })
local wsfile = wsdir .. "/workspaces.json"
equal(WS.save(wsfile, st), true, "the state is saved")
equal(WS.load(wsfile).workspaces[x].window_id, "v1", "and read back")
local ls = rex.exec({ "/bin/ls", wsdir }, { timeout = 5 })
equal(ls.stdout, "workspaces.json\n", "no temp file is left")
local f = io.open(wsfile, "w")
f:write("{not json")
f:close()
equal(next(WS.load(wsfile).workspaces), nil, "a corrupt file reads as empty")
equal(next(WS.load(wsdir .. "/missing.json").workspaces), nil, "a missing file reads as empty")

--- Runs `fn` with every file opened for writing failing to write, as on a full disk.
local function disk_full(fn)
	local open = io.open
	io.open = function(path, mode)
		local file, err = open(path, mode)
		if not file or mode ~= "w" then
			return file, err
		end
		return {
			write = function()
				return nil, "No space left on device"
			end,
			close = function()
				return file:close()
			end,
		}
	end
	local ok, err = pcall(fn)
	io.open = open
	if not ok then
		error(err, 0)
	end
end
equal(WS.save(wsfile, st), true, "saved again")
disk_full(function()
	local ok, err = WS.save(wsfile, WS.empty())
	equal(ok, nil, "a failed write isn't saved")
	equal(err, "No space left on device", "and says why")
end)
equal(WS.load(wsfile).workspaces[x].window_id, "v1", "the good file is kept")
equal(rex.exec({ "/bin/ls", wsdir }, { timeout = 5 }).stdout, "workspaces.json\n", "and the temp file removed")

-- The watcher registers tabs and agent panes at start and on pane events.
REX_FLOW_STATE_DIR = tmp .. "/flow-ws"
local claude_proc = { foreground = { argv0 = "claude", pid = 7, cwd = "/a" } }
local shell_proc = { foreground = { argv0 = "zsh", pid = 8, cwd = "/a" } }
local world = {
	sessions = { { session_id = "s1", label = "work" } },
	views = { s1 = { windows = { tab("w1", "api", { pane("b1"), pane("b2") }) } } },
	procs = { b1 = claude_proc, b2 = shell_proc },
}
w = load_watcher(nil, world)
equal(w.ok, true, "the watcher loads with a session: " .. tostring(w.err))
local saved = WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json")
api = WS.workspace_of(saved, "w1")
equal(names(saved, api), "b1=claude-1", "it registers agent panes at start")
equal(#w.timers, 2, "with nothing but the heartbeat and delivery scheduled")
rex = w.rex
world.procs.b2 = claude_proc
w.handlers["terminal.process_changed"]({ session_id = "s1", block_id = "b2" }, {})
w.handlers["block_created"]({ session_id = "s1" }, { block_id = "b3" })
equal(#w.timers, 3, "a burst of events looks once, a second later")
equal(w.timers[3].seconds, 1, "in 1 s")
w.timers[3].fn()
equal(#w.timers, 4, "then delivers")
saved = WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json")
equal(names(saved, api), "b1=claude-1 b2=claude-2", "an agent started in a pane joins")
world.views.s1 = { windows = { tab("w1", "api", { pane("b2") }) } }
w.handlers["block_closed"]({}, { block_id = "b1" })
saved = WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json")
equal(names(saved, api), "b2=claude-2", "a closed pane leaves at once")
equal(#w.timers, 5, "and its session is looked at again")
w.handlers["session_created"]({}, { session_id = "s2" })
equal(w.timers[6] ~= nil, true, "a new session is looked at")

-- hub.join: a Hub pane joins with its role, its task is posted from the
-- opener and acked for it (the first prompt carried it), and syncs keep it.
world.views.s1 = { windows = { tab("w1", "api", { pane("b2"), pane("h1", "Hub: codex · Fix"), pane("h2", "Hub: pi") }) } }
local function hub_join(call_id, args)
	w.handlers.client_perform_requested({}, { action = "hub.join", call_id = call_id, args = args })
	return w.replies[#w.replies]
end
local jr = hub_join("j1", { session = "s1", window = "w1", block = "h1", agent = "codex", role = "partner", cwd = "/a", opener = "b2", task = "Fix it" })
equal(jr.call_id .. " " .. jr.result.name .. " " .. jr.result.ws, "j1 codex-1 " .. api, "hub.join answers with the member's name and workspace")
saved = WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json")
equal(names(saved, api), "b2=claude-2 h1=codex-1:partner", "the pane joins with its role")
local jlog = C.load(C.path(REX_FLOW_STATE_DIR, api))
local jt = jlog[#jlog]
equal(table.concat({ jt.id, jt.from, jt.to[1], jt.kind, jt.text }, " "), jr.result.task .. " claude-2 codex-1 task Fix it", "the task is posted from the opener to it")
local jacks = read_json(REX_FLOW_STATE_DIR .. "/chat/" .. api .. ".acks.json")
equal(jacks["codex-1"].acked, C.num(jt.id), "and acked for it, so it's never pushed")
jr = hub_join("j2", { session = "s1", window = "w1", block = "h2", agent = "pi", role = "hub", cwd = "/a", opener = "b2" })
equal(jr.result.name .. " " .. tostring(jr.result.task), "pi-1 nil", "with no task nothing is posted")
equal(#C.load(C.path(REX_FLOW_STATE_DIR, api)), #jlog, "and the log is unchanged")
jr = hub_join("j3", { session = "s1", window = "w1", block = "h3", agent = "pi", role = "hub", cwd = "/a", opener = "b9", task = "x" })
equal(jr.result.name .. " " .. tostring(jr.result.task), "pi-2 nil", "an opener that isn't a member posts nothing")
world.views.s1.windows[1].layers[1].blocks[4] = pane("h3", "Hub: pi")
w.handlers["terminal.process_changed"]({ session_id = "s1" }, {})
w.timers[#w.timers].fn()
saved = WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json")
equal(names(saved, api), "b2=claude-2 h1=codex-1:partner h2=pi-1:hub h3=pi-2:hub", "a sync keeps Hub members while their panes are there")
world.views.s1.windows[1].layers[1].blocks[2] = nil
world.views.s1.windows[1].layers[1].blocks[2] = pane("h2", "Hub: pi")
world.views.s1.windows[1].layers[1].blocks[3] = pane("h3", "Hub: pi")
world.views.s1.windows[1].layers[1].blocks[4] = nil
world.views.s1.windows[2] = tab("w2", "web", { pane("h1", "Hub: codex · Fix") })
local function sync_s1()
	w.handlers["session_view_changed"]({}, { session_id = "s1" })
	for i = #w.timers, 1, -1 do
		if w.timers[i].seconds == 1 then
			table.remove(w.timers, i).fn()
		end
	end
end
sync_s1()
saved = WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json")
equal(names(saved, api), "b2=claude-2 h2=pi-1:hub h3=pi-2:hub", "a Hub pane moved to another tab leaves the old one")
equal(names(saved, WS.workspace_of(saved, "w2")), "h1=codex-1:partner", "and joins the new one with its role")
world.views.s1.windows[2] = nil
world.views.s1.windows[1].layers[1].blocks = { pane("b2"), pane("h1", "Hub: codex · Fix"), pane("h2", "Hub: pi"), pane("h3", "Hub: pi") }
sync_s1()
saved = WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json")
equal(names(saved, api), "b2=claude-2 h1=codex-2:partner h2=pi-1:hub h3=pi-2:hub", "and back again, under a new name")
jr = hub_join("j4", { session = "s1", window = "w9", block = "h4", agent = "pi", role = "hub" })
equal(jr.result.name, nil, "a tab without a workspace gets no name")
w.handlers.client_perform_requested({}, { action = "hub.join", call_id = "j5", args = 5 })
jr = w.replies[#w.replies]
equal(jr.call_id .. " " .. jr.error.code, "j5 internal", "a hub.join that fails is answered with an internal error")
equal(w.logs[#w.logs]:match("^warn rex%-flow: hub.join: ") ~= nil, true, "and logged: " .. tostring(w.logs[#w.logs]))

-- A session missing from the list ends its workspaces; a failed list ends none.
for i = 1, #w.timers do
	if w.timers[i].seconds == 1 then
		w.timers[i].fn()
	end
end
local all_sessions = world.sessions
world.sessions = nil
w.handlers["block_closed"]({}, { session_id = "s1", block_id = "zz" })
w.timers[#w.timers].fn()
equal(WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json").workspaces[api].gone_at, nil, "a failed session list ends nothing")
world.sessions = {}
w.handlers["block_closed"]({}, { session_id = "s1", block_id = "zz" })
w.timers[#w.timers].fn()
equal(WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json").workspaces[api].gone_at ~= nil, true, "a closed session ends its workspace")
world.sessions = all_sessions
rex = real_rex

-- Workspaces gone for 7 days are dropped with their chat logs.
REX_FLOW_STATE_DIR = tmp .. "/flow-prune"
rex.exec({ "/bin/mkdir", "-p", REX_FLOW_STATE_DIR .. "/chat" }, { timeout = 5 })
WS.save(REX_FLOW_STATE_DIR .. "/workspaces.json", { workspaces = {
	["ws-old"] = { session_id = "gone", gone_at = os.time() - 8 * 24 * 3600, members = {} },
	["ws-new"] = { session_id = "gone", gone_at = os.time() - 24 * 3600, members = {} },
} })
for _, id in ipairs({ "ws-old", "ws-new" }) do
	assert(C.append(C.path(REX_FLOW_STATE_DIR, id), { from = "a", to = "all", kind = "note", text = "x" }))
end
w = load_watcher()
equal(w.ok, true, "the watcher loads: " .. tostring(w.err))
saved = WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json")
equal(saved.workspaces["ws-old"], nil, "a workspace gone for 8 days is dropped")
equal(io.open(C.path(REX_FLOW_STATE_DIR, "ws-old"), "r"), nil, "with its chat log")
equal(saved.workspaces["ws-new"] ~= nil, true, "one gone for a day stays")
equal(#C.load(C.path(REX_FLOW_STATE_DIR, "ws-new")), 1, "with its log")
REX_FLOW_STATE_DIR = nil

-- Push: the next message per member, when a pane can take it, and the line.
local P = dofile(dir .. "push.lua")
local function decide(pane)
	pane.agent = pane.agent ~= false
	return P.decide(pane, 100)
end
equal(decide({ state = "idle" }), "push", "idle by Rex's status pushes")
equal(decide({ state = "done" }), "push", "so does done")
equal(decide({ idle = true }), "push", "idle by the transcript pushes")
equal(decide({ state = "working", idle = true }), "push", "the transcript's idle counts while Rex says working")
equal(decide({ state = "working", idle = false }), "wait", "a busy pane waits")
equal(decide({}), "wait", "an unknown one waits")
equal(decide({ state = "blocked", idle = true }), "never", "a blocked pane never gets one")
equal(decide({ state = "error", idle = true }), "never", "nor a failed one")
equal(decide({ state = "idle", focused = true }), "never", "nor the focused pane")
equal(decide({ state = "idle", agent = false }), "wait", "a pane without its agent waits")
equal(decide({ state = "idle", pushed_at = 95 }), "wait", "a pane just pushed to waits")
equal(decide({ state = "idle", pushed_at = 100 - P.cooldown }), "push", "until the cooldown is over")

local function msg(id, from, to, kind, extra)
	local m = { id = id, from = from, to = to, kind = kind, thread = id, text = "t" }
	for k, v in pairs(extra or {}) do
		m[k] = v
	end
	return m
end
local log = {
	msg("m1", "a", { "b" }, "reply"),
	msg("m2", "a", { "b" }, "note"),
	msg("m3", "a", "all", "discussion"),
	msg("m4", "b", "all", "task"),
	msg("m5", "a", { "c", "b" }, "task"),
}
local function next_id(name, ack)
	local m = P.next(log, name, ack)
	return m and m.id
end
equal(next_id("b", { joined = 0, acked = 0 }), "m3", "replies and notes are skipped; the oldest task or discussion first")
equal(next_id("b", { joined = 0, acked = 3 }), "m5", "acked ones are done; the sender's own all isn't its")
equal(next_id("b", { joined = 0, acked = 5 }), nil, "nothing after the last")
equal(next_id("c", { joined = 4, acked = 0 }), "m5", "a member that joined later skips older alls, not ones naming it")
equal(next_id("a", { joined = 0, acked = 0 }), "m4", "all is everyone but the sender")
local acks = { b = { joined = 0, acked = 3 } }
equal(P.join(acks, { { name = "b" }, { name = "c" } }, 5), true, "a new member joins")
list_equal({ acks.b.acked, acks.c.joined, acks.c.acked }, { 3, 5, 0 }, "at the last id, others kept")
equal(P.join(acks, { { name = "c" } }, 9), false, "once")

equal(P.notice(msg("m42", "claude-1", { "codex-2" }, "task", { text = "Fix the login\nmore detail" }), "codex-2"),
	"[chat m42 · from claude-1 · you are codex-2] Fix the login (task). Read: " .. P.command .. " read --thread m42 · reply: " .. P.command .. " post --reply m42",
	"the notice line")
equal(P.notice(msg("m7", "a", "all", "discussion", { thread = "m3", text = "\n  hi\27[31m\tthere" }), "b"),
	"[chat m7 · from a · you are b] hi there (discussion). Read: " .. P.command .. " read --thread m3 · reply: " .. P.command .. " post --reply m7",
	"reads the message's thread; escapes and tabs are dropped")
local long = P.subject(string.rep("é", 100))
equal(long, string.rep("é", 79) .. "…", "the subject is clipped to 80 characters")

-- The watcher pushes against a fake Rex: one notice per pane at a time, in
-- order, acked after it's typed, and only unacked ones after a restart.
REX_FLOW_STATE_DIR = tmp .. "/flow-push"
local real_agents = real_dofile(dir .. "../agents/init.lua")
local fake_adapter = { id = "claude", idle = function(sess) return sess.idle end }
world = {
	sessions = { { session_id = "s1", label = "work" } },
	views = { s1 = { active_window_id = "w1", windows = { tab("w1", "api", { pane("b1"), pane("b2") }) } } },
	procs = { b1 = claude_proc, b2 = claude_proc },
	status = {},
	idle = {},
	push = P,
}
world.agents = setmetatable({ session = function(_, _, block_id)
	return fake_adapter, { idle = world.idle[block_id] }
end }, { __index = real_agents })
w = load_watcher(nil, world)
equal(w.ok, true, "the watcher loads to push: " .. tostring(w.err))
saved = WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json")
local ws_push = WS.workspace_of(saved, "w1")
equal(names(saved, ws_push), "b1=claude-1 b2=claude-2", "two members")
local acks_file = C.acks_path(REX_FLOW_STATE_DIR, ws_push)
local push_log = C.path(REX_FLOW_STATE_DIR, ws_push)
local function say(from, to, kind, text, extra)
	local m = { from = from, to = to, kind = kind, text = text }
	for k, v in pairs(extra or {}) do
		m[k] = v
	end
	return assert(C.append(push_log, m))
end
local function pass()
	rex = w.rex
	for i = #w.timers, 1, -1 do
		if w.timers[i].seconds == 2 then
			table.remove(w.timers, i).fn()
			break
		end
	end
	rex = real_rex
end
local function typed()
	local out = {}
	for _, input in ipairs(w.inputs) do
		local part = input.parts[1]
		out[#out + 1] = input.block_id .. ":" .. (part.paste and part.paste:match("^%[chat (m%d+)") or part.key)
	end
	return table.concat(out, " ")
end
local function acked(name)
	local a = read_json(acks_file)
	return a and a[name] and a[name].acked
end
equal(read_json(acks_file)["claude-2"].joined, 0, "members get an ack entry at once")

say("claude-1", { "claude-2" }, "task", "First task")
say("claude-1", { "claude-2" }, "reply", "a reply")
say("claude-1", { "claude-2" }, "note", "a note")
say("claude-1", "all", "discussion", "Talk about it")
world.status.b2, world.idle.b2 = "working", false
pass()
equal(typed(), "", "a busy pane gets nothing")
world.status.b2, world.idle.b2 = nil, nil
pass()
equal(typed(), "", "nor one whose state is unknown")
world.status.b2, world.idle.b2 = "blocked", true
pass()
equal(typed(), "", "nor a blocked one")
world.status.b2 = "error"
pass()
equal(typed(), "", "nor a failed one")
world.status.b2 = "idle"
world.views.s1.windows[1].focused_block_id = "b2"
pass()
equal(typed(), "", "nor the focused pane")
world.views.s1.active_window_id = "w9"
local acked_at_enter
world.on_input = function(where)
	if where.parts[1].key then
		acked_at_enter = acked("claude-2")
	end
end
pass()
equal(typed(), "b2:m1 b2:enter", "an idle pane in another tab gets the oldest task: pasted, then Enter")
equal(w.inputs[1].parts[1].paste,
	"[chat m1 · from claude-1 · you are claude-2] First task (task). Read: " .. P.command .. " read --thread m1 · reply: " .. P.command .. " post --reply m1",
	"as the notice line")
equal(acked_at_enter, 0, "it isn't acked while typing")
equal(acked("claude-2"), 1, "and is acked after")
pass()
equal(typed(), "b2:m1 b2:enter", "one at a time: the pane is left alone right after a push")
P.cooldown = 0
world.status.b2, world.idle.b2 = nil, true
pass()
equal(typed(), "b2:m1 b2:enter b2:m4 b2:enter", "then the next, idle by its transcript; replies and notes are skipped")
equal(acked("claude-2"), 4, "acked")
equal(acked("claude-1"), 0, "the sender doesn't get its own all")
pass()
equal(#w.inputs, 4, "nothing more to push")

-- A corrupt acks file reads as none: the members join again at the last id,
-- so the tasks naming them come again, and older alls don't.
f = assert(io.open(acks_file, "w"))
f:write("{oops")
f:close()
w = load_watcher(nil, world)
equal(typed(), "b2:m1 b2:enter", "a corrupt acks file pushes again only what names the member")
equal(read_json(acks_file)["claude-2"].joined, 4, "which joins again at the last id")

-- A crash between typing and the ack: after a restart the unacked one comes again, and only it.
local a = read_json(acks_file)
a["claude-2"] = { joined = 0, acked = 1 }
P.save_acks(acks_file, a)
disk_full(function()
	equal(P.save_acks(acks_file, {}), nil, "a failed acks write isn't saved")
end)
equal(read_json(acks_file)["claude-2"].acked, 1, "the good acks file is kept")
w = load_watcher(nil, world)
equal(typed(), "b2:m4 b2:enter", "after a restart only the unacked message is pushed")
equal(acked("claude-2"), 4, "and acked")

-- A nudge is answered before anything is typed; a new member skips older alls.
world.views.s1.windows[1].layers[1].blocks[3] = pane("b3")
world.procs.b3 = claude_proc
world.status.b1, world.status.b3 = "idle", "idle"
rex = w.rex
w.handlers["block_created"]({ session_id = "s1" }, { block_id = "b3" })
rex = real_rex
for i = #w.timers, 1, -1 do
	if w.timers[i].seconds == 1 then
		rex = w.rex
		table.remove(w.timers, i).fn()
		rex = real_rex
		break
	end
end
saved = WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json")
equal(names(saved, ws_push), "b1=claude-1 b2=claude-2 b3=claude-3", "a third member joins")
say("claude-2", "all", "task", "Everyone, please")
rex = w.rex
w.handlers.client_perform_requested({}, { action = "chat.nudge", call_id = "n1", args = { ws = ws_push } })
rex = real_rex
equal(w.replies[#w.replies].call_id, "n1", "the nudge is answered")
equal(typed(), "b2:m4 b2:enter", "before anything is typed")
local soon = w.timers[#w.timers]
equal(soon.seconds < 1, true, "delivery comes right after")
rex = w.rex
table.remove(w.timers).fn()
rex = real_rex
equal(typed(), "b2:m4 b2:enter b1:m5 b1:enter b3:m5 b3:enter", "all goes to everyone but the sender; the newcomer skips the older all")
equal(read_json(acks_file)["claude-3"].joined, 4, "it joined after m4")

-- Pane events deliver soon after; a pass asked for while typing runs after
-- it, and the pane just pushed to isn't typed into twice.
for _, event in ipairs({ "terminal.program_status_changed", "active_window_changed", "session_view_changed" }) do
	local n = #w.timers
	rex = w.rex
	w.handlers[event]({ session_id = "s1" }, {})
	rex = real_rex
	local synced = event == "session_view_changed"
	equal(#w.timers == n + (synced and 2 or 1) and w.timers[#w.timers].seconds < 1, true, event .. " delivers soon after")
	rex = w.rex
	table.remove(w.timers).fn()
	if synced then
		equal(w.timers[#w.timers].seconds, 1, "and a view change looks at the session a second later")
		table.remove(w.timers).fn()
		table.remove(w.timers).fn()
	end
	rex = real_rex
end
say("claude-1", { "claude-2" }, "task", "One more")
world.on_sleep = function()
	world.on_sleep = nil
	-- rex is still the fake here: run the next 2 s pass as the timer would.
	for i = #w.timers, 1, -1 do
		if w.timers[i].seconds == 2 then
			table.remove(w.timers, i).fn()
			break
		end
	end
end
pass()
equal(typed(), "b2:m4 b2:enter b1:m5 b1:enter b3:m5 b3:enter b2:m6 b2:enter", "one paste and Enter, even with a pass during the pause")
equal(acked("claude-2"), 6, "acked")

-- A failed session.view types nothing, as the pane may be the one in use.
say("claude-1", { "claude-2" }, "task", "Not while unsure")
world.views.s1.active_window_id = "w1"
world.view_error = function()
	return "busy"
end
pass()
equal(typed(), "b2:m4 b2:enter b1:m5 b1:enter b3:m5 b3:enter b2:m6 b2:enter", "a pane whose view failed isn't typed into")
world.view_error = nil
pass()
equal(#w.inputs, 8, "nor when the view says it's focused")
world.views.s1.active_window_id = "w9"
pass()
equal(typed(), "b2:m4 b2:enter b1:m5 b1:enter b3:m5 b3:enter b2:m6 b2:enter b2:m7 b2:enter", "it's pushed once the view says it may be")

-- While the acks file can't be written, what was typed isn't typed again.
say("claude-1", { "claude-2" }, "task", "On a full disk")
disk_full(function()
	pass()
	pass()
end)
equal(typed(), "b2:m4 b2:enter b1:m5 b1:enter b3:m5 b3:enter b2:m6 b2:enter b2:m7 b2:enter b2:m8 b2:enter",
	"a notice whose ack wasn't saved is typed once")
equal(acked("claude-2"), 7, "though it isn't acked on disk")
pass()
equal(acked("claude-2"), 8, "its ack is saved once the disk has room")
equal(#w.inputs, 12, "without typing it again")

-- Ids count per workspace: a pane moved to another tab gets that tab's messages.
world.views.s1.windows[1].layers[1].blocks = { pane("b1"), pane("b3") }
world.views.s1.windows[2] = tab("w2", "web", { pane("b2") })
rex = w.rex
w.handlers["block_created"]({ session_id = "s1" }, { block_id = "b2" })
rex = real_rex
for i = #w.timers, 1, -1 do
	if w.timers[i].seconds == 1 then
		rex = w.rex
		table.remove(w.timers, i).fn()
		rex = real_rex
		break
	end
end
saved = WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json")
local ws_moved = WS.workspace_of(saved, "w2")
local moved_name = saved.workspaces[ws_moved].members.b2.name
assert(C.append(C.path(REX_FLOW_STATE_DIR, ws_moved), { from = "user", to = { moved_name }, kind = "task", text = "In the new tab" }))
pass()
equal(typed(), "b2:m4 b2:enter b1:m5 b1:enter b3:m5 b3:enter b2:m6 b2:enter b2:m7 b2:enter b2:m8 b2:enter b2:m1 b2:enter",
	"a moved pane gets its new tab's m1")

-- A pane focused during the pause before Enter gets no Enter, and the
-- notice isn't acked, so it gets its Enter once the pane is free.
assert(C.append(C.path(REX_FLOW_STATE_DIR, ws_moved), { from = "user", to = { moved_name }, kind = "task", text = "Mind the focus" }))
local moved_acks = C.acks_path(REX_FLOW_STATE_DIR, ws_moved)
world.views.s1.windows[2].focused_block_id = "b2"
world.on_sleep = function()
	world.views.s1.active_window_id = "w2"
end
local before = #w.inputs
pass()
equal(#w.inputs - before, 1, "only the paste goes in")
equal(w.inputs[#w.inputs].parts[1].paste:match("^%[chat (m%d+)"), "m2", "of the new task")
equal(read_json(moved_acks)[moved_name].acked, 1, "and it isn't acked")
world.on_sleep = nil
world.views.s1.active_window_id = "w9"
pass()
equal(#w.inputs - before, 2, "once the pane is free the paste isn't repeated")
equal(w.inputs[#w.inputs].parts[1].key, "enter", "it only gets its Enter")
equal(read_json(moved_acks)[moved_name].acked, 2, "and is acked")

-- A pane moved to another tab gets nothing before the sync moves its membership.
assert(C.append(C.path(REX_FLOW_STATE_DIR, ws_moved), { from = "user", to = { moved_name }, kind = "task", text = "Private" }))
world.views.s1.windows[2].layers[1].blocks = {}
table.insert(world.views.s1.windows[1].layers[1].blocks, pane("b2"))
before = #w.inputs
pass()
equal(#w.inputs, before, "a pane in another tab isn't typed into")
table.remove(world.views.s1.windows[1].layers[1].blocks)
world.views.s1.windows[2].layers[1].blocks = { pane("b2") }
pass()
equal(#w.inputs - before, 2, "back in its tab, it gets the task")
P.cooldown = 10
REX_FLOW_STATE_DIR = nil

-- Partners after a restart: the watcher keeps how each one resumes, and a
-- new server's watcher opens them again as the same run and member.
(function()
	local restore_hub = tmp .. "/restore-hub"
	REX_FLOW_STATE_DIR = tmp .. "/flow-restore"
	rex.exec({ "/bin/mkdir", "-p", restore_hub, REX_FLOW_STATE_DIR }, { timeout = 5 })
	local now = os.time()
	local idle_proc = { foreground = { argv0 = "-zsh", name = "zsh", pid = 9, cwd = "/a" } }
	WS.save(REX_FLOW_STATE_DIR .. "/workspaces.json", { workspaces = { ["ws-r1"] = {
		session_id = "old-s", session_label = "work", window_id = "old-w", label = "api", position = 1,
		instance_id = "inst-0", counters = { claude = 1, codex = 2, pi = 1 },
		members = {
			["old-b1"] = { name = "claude-1", agent = "claude", cwd = "/a" },
			["old-h1"] = { name = "codex-1", agent = "codex", role = "partner", cwd = "/a" },
			["old-h2"] = { name = "codex-2", agent = "codex", role = "partner", cwd = "/a" },
			["old-h3"] = { name = "pi-1", agent = "pi", role = "partner", cwd = "/a" },
		},
	}, ["ws-r2"] = {
		session_id = "old-s2", session_label = "late", window_id = "old-w2", label = "web", position = 1,
		instance_id = "inst-0", counters = { codex = 1 },
		members = { ["old-h9"] = { name = "codex-1", agent = "codex", role = "partner", cwd = "/b" } },
	} } })
	local function partner(id, extra)
		local run = { id = id, mode = "partner", agent = "codex", task = "Fix " .. id, cwd = "/a", instance_id = "inst-0",
			session_id = "old-s", window_id = "old-w", parent_block_id = "old-b1", ws_id = "ws-r1", started = now - 100,
			status = "running", layer_state = "minimized", layer_id = "old-L", child_block_id = "old-" .. id }
		for k, v in pairs(extra or {}) do
			run[k] = v
		end
		assert(core.save_run(restore_hub, run))
		return run
	end
	local function write(path, text)
		local f = assert(io.open(path, "w"))
		f:write(text)
		f:close()
	end
	-- Stopped by the wrapper's hang-up as Rex quit, with how it resumes.
	partner("p1", { chat_name = "codex-1", resume_argv = { "codex", "resume", "t1" }, args = "--full-auto" })
	write(core.exit_path(restore_hub, "p1"), "stopped 129 " .. (now - 2) .. "\n")
	-- Docked beside its opener, and never seen with a conversation.
	partner("p2", { chat_name = "codex-2", placement = "docked", dock_side = "left", dock_ratio = 30, opener_name = "claude-1", args = "--x y" })
	-- Closed by the person long before the quit.
	partner("p3", { chat_name = "pi-1", agent = "pi", status = "stopped", user_closed = true, finished = now - 600 })
	-- Marked closed by the poke as Rex quit, after the last heartbeat.
	partner("p4", { status = "stopped", user_closed = true, finished = now - 1 })
	-- Stopped with hub_stop just before Rex quit.
	partner("pb", { status = "stopped", user_closed = true, explicit_stop = true, finished = now - 1 })
	-- Can't be opened again.
	partner("p5", { agent = "pi", task = "Broken" })
	-- Its tab is gone.
	partner("p6", { ws_id = "ws-gone" })
	-- Not a partner, already of this server, or ended by itself.
	partner("p7", { mode = "interactive" })
	partner("p8", { instance_id = "inst-1" })
	partner("p9", { status = "done" })
	-- In a session Rex brings back after the watcher started.
	partner("pa", { ws_id = "ws-r2", chat_name = "codex-1", cwd = "/b" })
	-- Stopped with hub_stop while its pane opens.
	partner("pc")
	-- The same, but its float won't close.
	partner("pd")
	write(REX_FLOW_STATE_DIR .. "/watcher.json", rex.json.encode({ pid = 1, at = now - 3, instance_id = "inst-0" }))

	world = {
		sessions = { { session_id = "s1", label = "work" } },
		views = { s1 = { windows = { tab("w1", "api", { pane("b0"), pane("b1"), pane("old-p1", "Hub: codex · Fix p1"),
			pane("old-p2", "Hub: codex · Fix p2"), pane("old-p4", "Hub: codex · Fix p4"), pane("old-p5", "Hub: pi · Broken") }) } } },
		-- Rex brings the old panes back with a shell: idle, still starting, or in use.
		procs = { b0 = shell_proc, b1 = claude_proc, ["old-p1"] = idle_proc, ["old-p4"] = { foreground = { argv0 = "vim", name = "vim", pid = 10 } },
			["old-p5"] = idle_proc },
		hub_dir = restore_hub,
		fail_label = core.hub_label("pi", "Broken"),
		on_new_layer = function(params)
			local id = params.layout.block.options.command[3]
			if id == "pc" or id == "pd" then
				local stopped = core.load_run(restore_hub, id)
				stopped.status, stopped.user_closed, stopped.explicit_stop = "stopped", true, true
				assert(core.save_run(restore_hub, stopped))
			end
			if id == "pd" then
				world.close_error = "busy"
			end
		end,
	}
	w = load_watcher(nil, world)
	equal(w.ok, true, "the watcher loads to restore: " .. tostring(w.err))
	local function calls_of(method)
		local out = {}
		for _, c in ipairs(w.calls) do
			if c.method == method then
				out[#out + 1] = c.params
			end
		end
		return out
	end
	local opened = {}
	for _, c in ipairs(calls_of("session.new_layer")) do
		local cmd = c.layout.block.options.command
		opened[cmd[3]] = c
	end
	local function restored(id)
		return core.load_run(restore_hub, id)
	end
	local r1 = restored("p1")
	equal(opened.p1 ~= nil, true, "a partner stopped by the shutdown is opened again")
	local c1 = opened.p1.layout.block.options.command
	equal(table.concat(c1, " ", 2), restore_hub .. " p1 partner /a 0 " .. core.hub_label("codex", "Fix p1") .. " -- codex resume t1 --full-auto",
		"in the wrapper, with no time limit, resuming its conversation with its extra args")
	equal(c1[1], dir .. "run-wrapper.sh", "by the wrapper's path")
	equal(opened.p1.session_id .. " " .. opened.p1.window_id, "s1 w1", "in its tab's new ids")
	equal(table.concat({ r1.status, r1.layer_state, r1.instance_id, r1.child_block_id, r1.chat_name, tostring(r1.user_closed) }, " "),
		"running minimized inst-1 new1 codex-1 nil",
		"running, minimized, under the new server, with the same run id and name")
	equal(io.open(core.exit_path(restore_hub, "p1"), "r"), nil, "the old stopped marker is gone")
	saved = WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json")
	equal(names(saved, "ws-r1"), "b1=claude-1 " .. r1.child_block_id .. "=codex-1:partner " .. restored("p2").child_block_id
		.. "=codex-2:partner " .. restored("p4").child_block_id .. "=codex-3:partner", "they join the chat again under their names")

	local r2 = restored("p2")
	local c2 = opened.p2.layout.block.options.command
	equal(c2[#c2], "Fix p2\n\n" .. core.chat_howto(dir .. "chat"), "with no conversation it starts fresh with its task")
	equal(table.concat(c2, " ", #c2 - 4, #c2 - 1), "codex --x y --", "and its extra args")
	local move = calls_of("session.move_block")[1]
	equal(table.concat({ move.block_id, move.anchor_block_id, move.direction, move.side, move.ratio }, " "),
		r2.child_block_id .. " b1 horizontal before 0.3", "a docked one is docked again beside its opener, as before")
	equal(r2.layer_state .. " " .. r2.parent_block_id .. " " .. r2.placement, "docked b1 docked", "and is docked")

	local function closed_panes()
		local ids = {}
		for _, c in ipairs(calls_of("block.close")) do
			ids[#ids + 1] = c.block_id
		end
		return table.concat(ids, " ")
	end
	equal(closed_panes(), "old-p1", "the old pane Rex brought back with an idle shell is closed; one in use or of a failed run stays")
	local function look_again()
		for i, t in ipairs(w.timers) do
			if t.seconds == 1 then
				table.remove(w.timers, i)
				rex = w.rex
				t.fn()
				rex = real_rex
				return
			end
		end
		error("a pane whose shell is starting isn't looked at again", 0)
	end
	world.procs["old-p2"] = { foreground = { name = "login", pid = 11 } }
	look_again()
	equal(closed_panes(), "old-p1", "login isn't the shell yet")
	world.procs["old-p2"] = idle_proc
	local timers_left = #w.timers - 1
	look_again()
	equal(closed_panes() .. " " .. #w.timers, "old-p1 old-p2 " .. timers_left, "and closed once its shell is up")

	equal(opened.p3, nil, "a partner the person closed isn't opened")
	equal(restored("p3").status .. " " .. tostring(restored("p3").user_closed), "stopped true", "and is left as it was")
	equal(opened.p4 ~= nil and restored("p4").status, "running", "a close marked as Rex quit is taken as the shutdown's")
	equal(opened.pb, nil, "a partner stopped with hub_stop isn't opened, however late")
	local rc = restored("pc")
	equal(opened.pc ~= nil and rc.status .. " " .. rc.layer_state, "stopped closed", "one stopped while its pane opens stays stopped")
	local rd = restored("pd")
	local shut = calls_of("session.close_layer")
	equal(#shut == 2 and shut[1].layer_id .. " " .. shut[2].layer_id, rc.layer_id .. " " .. rd.layer_id, "and its new float is closed")
	equal(WS.member_of(WS.load(REX_FLOW_STATE_DIR .. "/workspaces.json"), rc.child_block_id), nil, "without joining the chat")
	equal(rd.status .. " " .. rd.layer_state, "stopped minimized", "a float that won't close is left for hub_stop to close again")

	local r5 = restored("p5")
	equal(r5.status .. " " .. r5.error, "failed could not open its float: no room", "a failed open marks the run failed, with the reason")
	local logged = io.open(tmp .. "/rex-flow.log", "r")
	local log_text = logged and logged:read("*a") or ""
	if logged then
		logged:close()
	end
	equal(log_text:find("restoring partner p5: could not open its float: no room", 1, true) ~= nil, true, "and logs it to rex-flow.log")
	equal(log_text:find("closing partner pd, stopped as it opened: busy", 1, true) ~= nil, true, "a failed close is logged too")
	equal(restored("p6").status .. " " .. restored("p6").error, "failed its tab is gone", "a partner whose tab is gone fails")
	for _, id in ipairs({ "p7", "p8", "p9" }) do
		equal(opened[id], nil, id .. " isn't a partner to open again")
	end

	equal(opened.pa, nil, "a partner whose session isn't back yet waits")
	equal(restored("pa").instance_id, "inst-0", "untouched")
	world.sessions[2] = { session_id = "s2", label = "late" }
	world.views.s2 = { windows = { tab("w2", "web", { pane("c1") }) } }
	world.procs.c1 = shell_proc
	-- The sync's view works, the one for placing the partner fails.
	local s2_views, layers_before = 0, #calls_of("session.new_layer")
	world.view_error = function(session_id)
		if session_id == "s2" then
			s2_views = s2_views + 1
			return s2_views == 2 and "busy" or nil
		end
	end
	rex = w.rex
	w.handlers.session_created({}, { session_id = "s2" })
	table.remove(w.timers).fn()
	rex = real_rex
	equal(s2_views, 2, "the partner's tab view is asked for")
	equal(#calls_of("session.new_layer"), layers_before, "a partner whose tab view failed isn't opened")
	equal(restored("pa").instance_id .. " " .. restored("pa").status, "inst-0 running", "and waits, untouched")
	world.view_error = nil
	rex = w.rex
	w.handlers.session_created({}, { session_id = "s2" })
	table.remove(w.timers).fn()
	rex = real_rex
	local ra = restored("pa")
	equal(table.concat({ ra.status, ra.instance_id, ra.session_id, ra.window_id, ra.chat_name }, " "), "running inst-1 s2 w2 codex-1",
		"and is opened once its session's sync matches the tab")

	-- While a partner runs, its conversation and its opener's name are kept.
	world.agents = setmetatable({ session = function(_, _, block_id)
		if block_id == r2.child_block_id then
			return { id = "codex", resume_argv = function(sess) return { "codex", "resume", sess.id } end }, { id = "t2", transcript = "/t/2.jsonl" }
		end
	end }, { __index = real_agents })
	w = load_watcher(nil, world)
	equal(#calls_of("session.new_layer"), 0, "a second start opens nothing again")
	rex = w.rex
	w.timers[1].fn()
	rex = real_rex
	r2 = restored("p2")
	equal(table.concat(r2.resume_argv, " ") .. " " .. r2.conversation_id .. " " .. r2.transcript .. " " .. r2.opener_name,
		"codex resume t2 t2 /t/2.jsonl claude-1", "the heartbeat saves how a running partner resumes")
	equal(table.concat(restored("p1").resume_argv, " "), "codex resume t1", "one whose session isn't known keeps what it had, without the args")
	local moved = restored("p2")
	moved.parent_block_id = "gone-b"
	assert(core.save_run(restore_hub, moved))
	rex = w.rex
	w.timers[1].fn()
	rex = real_rex
	equal(restored("p2").parent_block_id, "b1", "an opener back in a new pane is found again by its name")
	-- A partner moved to another tab: its run follows its member there.
	local child2 = restored("p2").child_block_id
	world.views.s1.windows[2] = tab("w3", "docs", { pane(child2, core.hub_label("codex", "Fix p2")) })
	rex = w.rex
	w.handlers.client_perform_requested({}, { action = "hub.join", call_id = "mv", args = {
		session = "s1", window = "w3", block = child2, agent = "codex", role = "partner", cwd = "/a" } })
	local mv = w.replies[#w.replies].result
	w.timers[1].fn()
	rex = real_rex
	equal(restored("p2").ws_id .. " " .. restored("p2").chat_name, mv.ws .. " " .. mv.name, "a moved partner's run follows it to the new tab")
	equal(mv.ws ~= "ws-r1", true, "which has its own workspace")
	world.views.s1.windows[2] = nil

	-- A partner's pane closed by the person while this server runs.
	write(core.exit_path(restore_hub, "p1"), "stopped 129 " .. now .. "\n")
	rex = w.rex
	w.handlers.block_closed({}, { session_id = "s1", block_id = restored("p1").child_block_id })
	w.handlers.block_closed({}, { session_id = "s2", block_id = restored("pa").child_block_id })
	write(core.exit_path(restore_hub, "p2"), "done 0 " .. now .. "\n")
	w.handlers.block_closed({}, { session_id = "s1", block_id = restored("p2").child_block_id })
	rex = real_rex
	equal(restored("p2").status .. " " .. tostring(restored("p2").user_closed), "done nil", "nor one that ended by itself")
	equal(tostring(restored("p1").user_closed) .. " " .. restored("p1").layer_state, "true closed",
		"a stopped partner whose pane closes is user_closed, as its poke may have come too early")
	equal(tostring(restored("pa").user_closed) .. " " .. restored("pa").status, "nil running", "a running one is left to hub_status")
end)()
REX_FLOW_STATE_DIR = nil

-- Cleanup
rex.exec({ "/bin/rm", "-rf", tmp }, { timeout = 5 })
return "rex-flow: all tests passed"
