-- Shared Hub helpers for rex-flow: agent command building, run metadata storage,
-- label detection, and reading child outputs. Pure Lua so it can be loaded by
-- rex-flow/init.lua, rex-sidecar/panel.lua, and unit tests.

local M = {}

local home = os.getenv("HOME") or ""

M.label_prefix = "Hub: "
-- In the order the palette offers them.
M.agents = { "claude", "codex", "agy", "pi", "opencode", "cursor" }
M.supported_agents = {}
for _, agent in ipairs(M.agents) do
	M.supported_agents[agent] = true
end
local expected_agents = table.concat(M.agents, ", ", 1, #M.agents - 1) .. " or " .. M.agents[#M.agents]

--- Whether an action run this way can ask the person (rex.ui only answers there).
function M.can_prompt(origin)
	return origin == "key" or origin == "palette"
end

--- Palette rows for `runs` (oldest first, as list_runs gives them), newest first:
--- agent and task as the title, the run's status as the detail.
function M.run_pick_items(runs)
	local items = {}
	for i = #(runs or {}), 1, -1 do
		local run = runs[i]
		local title = M.hub_label(run.agent, run.task):sub(#M.label_prefix + 1)
		items[#items + 1] = { id = run.id, title = title, detail = run.status }
	end
	return items
end

function M.state_dir()
	return REX_HUB_STATE_DIR or (home .. "/.config/rex/state/hub")
end

function M.is_hub_label(label)
	return type(label) == "string" and label:sub(1, #M.label_prefix) == M.label_prefix
end

function M.hub_label(agent, task)
	local short = tostring(task or ""):gsub("%s+", " "):gsub("^%s+", ""):gsub("%s+$", "")
	local chars = {}
	for ch in short:gmatch("[%z\1-\127\194-\244][\128-\191]*") do
		chars[#chars + 1] = ch
	end
	if #chars > 36 then
		short = table.concat(chars, "", 1, 35) .. "…"
	end
	if short == "" then
		return M.label_prefix .. tostring(agent or "agent")
	end
	return M.label_prefix .. tostring(agent or "agent") .. " · " .. short
end

--- Strips ANSI escape sequences and carriage returns for clean agent consumption.
function M.strip_ansi(text)
	local s = tostring(text or "")
	s = s:gsub("\27%[[%d;?]*[A-Za-z]", "")
	s = s:gsub("\27%][^\7\27]*[\7]", "")
	s = s:gsub("\27%][^\27]*\27\\", "")
	s = s:gsub("\r\n", "\n"):gsub("\r", "\n")
	return s
end

--- The last `n` lines of `text` without trailing blank lines; `cut` drops the
--- first line, which is partial when the head of the text was skipped.
function M.last_lines(text, n, cut)
	local buf = {}
	for line in (tostring(text or ""):gsub("\r\n", "\n") .. "\n"):gmatch("([^\n]*)\n") do
		buf[#buf + 1] = line
	end
	while #buf > 0 and buf[#buf]:match("^%s*$") do
		buf[#buf] = nil
	end
	if cut and #buf > 1 then
		table.remove(buf, 1)
	end
	local first = (n and n > 0) and math.max(1, #buf - n + 1) or 1
	return table.concat(buf, "\n", first, #buf)
end

--- Follows a terminal `format` reply cut by `max_bytes` to its end, keeping the
--- newest `window` bytes. `read_at(offset)` returns a `blob_read` reply or nil.
--- Returns the text and whether its head was skipped, or nil when a read fails
--- or the end isn't reached within `max_reads`.
function M.read_tail(first, read_at, window, max_reads)
	local text = first.content or ""
	if not first.id then
		return text, false
	end
	local offset, cut = #text, false
	if first.total and first.total - window > offset then
		offset, text, cut = first.total - window, "", true
	end
	local done = false
	for _ = 1, max_reads or 64 do
		local r = read_at(offset)
		if not r then
			return nil
		end
		local data = r.data or ""
		text = text .. data
		offset = offset + #data
		if r.eof or data == "" then
			done = true
			break
		end
	end
	if not done then
		return nil
	end
	if #text > window then
		text, cut = text:sub(-window), true
	end
	if cut then
		text = text:gsub("^[\128-\191]+", "")
	end
	return text, cut
end

local known_states = { idle = true, working = true, done = true, blocked = true, error = true }
local known_kinds = { permission = true, question = true, auth = true }

--- What a pane's `program_status` records say: the root record (no `id`),
--- raised to `blocked` (first) or `error` when any record is. Returns
--- { state, kind, msg }, or nil when there is no root and nothing is raised.
function M.pick_status(records)
	local root, blocked, failed
	for _, r in ipairs(records or {}) do
		if r.id == nil then
			root = root or r
		elseif r.state == "blocked" then
			blocked = blocked or r
		elseif r.state == "error" then
			failed = failed or r
		end
	end
	local root_state = root and root.state
	local pick = root
	if root_state ~= "blocked" then
		if blocked then
			pick = blocked
		elseif root_state ~= "error" and failed then
			pick = failed
		end
	end
	if not pick then
		return nil
	end
	local state = known_states[pick.state] and pick.state or "idle"
	local kind = state == "blocked" and known_kinds[pick.kind] and pick.kind or nil
	return { state = state, kind = kind, msg = pick.msg }
end

--- Decides once per ended run what its end means for the parent agent, and
--- sets `run.finish_seen` for the caller to save. Returns nil while the run is
--- still running or once it was decided; else { unread, focus_back }: mark the
--- parent tab for a run that ended by itself (done, failed, timeout), and
--- return focus to the parent for a stopped one.
function M.on_finish(run)
	if not run or run.status == "running" or run.finish_seen then
		return nil
	end
	run.finish_seen = true
	local stopped = run.status == "stopped"
	return { unread = not stopped and run.parent_block_id ~= nil, focus_back = stopped }
end

--- Splits an `args` string on whitespace into a list of words. Quotes are not
--- interpreted, so a string containing one is rejected.
function M.split_args(s)
	s = tostring(s or "")
	if s:find("[\"']") then
		return nil, "args takes no quotes: split on spaces only"
	end
	local words = {}
	for word in s:gmatch("%S+") do
		words[#words + 1] = word
	end
	return words
end

--- Builds the CLI argv for launching `agent` in `oneshot`, `interactive` or
--- `partner` mode; a partner runs as an interactive agent.
--- `readonly` keeps a cursor oneshot from editing (`--mode ask`); the other
--- agents' oneshots are read-only by their own settings.
--- `args` is a string of extra options, put after the model and before the task.
--- The third result is true when the output is claude's event stream, which
--- run-wrapper.sh has to turn into text: `claude -p` prints nothing else until
--- it ends. An output format given in `args` is left alone.
function M.build_command(agent, mode, task, model, readonly, args)
	agent = tostring(agent or ""):lower()
	mode = mode or "oneshot"
	task = tostring(task or "")
	if not M.supported_agents[agent] then
		return nil, "unsupported agent: " .. agent .. " (expected " .. expected_agents .. ")"
	end
	if mode == "partner" then
		mode = "interactive"
	end
	if mode ~= "oneshot" and mode ~= "interactive" then
		return nil, "unsupported mode: " .. tostring(mode) .. " (expected oneshot, interactive or partner)"
	end
	if mode == "oneshot" and task == "" then
		return nil, "task is required for oneshot mode"
	end
	if agent == "opencode" and mode == "interactive" and model and model ~= "" then
		return nil, "opencode takes no model in interactive mode (only opencode run does)"
	end
	local words, werr = M.split_args(args)
	if not words then
		return nil, werr
	end
	-- A task starting with "-" would be read as an option, and with "@" as a
	-- file by pi; a leading space keeps it a plain prompt for every CLI.
	if task:match("^[%-@]") then
		task = " " .. task
	end

	local argv
	local stream = false
	local at -- the argv index the extra words go after
	if agent == "claude" then
		argv = { "claude" }
		if model and model ~= "" then
			argv[#argv + 1] = "--model"
			argv[#argv + 1] = model
		end
		at = #argv
		if mode == "oneshot" then
			stream = not (" " .. table.concat(words, " ")):find(" --output-format", 1, true)
			if stream then
				argv[#argv + 1] = "--output-format"
				argv[#argv + 1] = "stream-json"
				argv[#argv + 1] = "--verbose"
			end
			argv[#argv + 1] = "-p"
			argv[#argv + 1] = task
		elseif task ~= "" then
			-- An extra option that takes several values would take the task too.
			if #words > 0 then
				argv[#argv + 1] = "--"
			end
			argv[#argv + 1] = task
		end
	elseif agent == "codex" then
		if mode == "oneshot" then
			argv = { "codex", "exec" }
		else
			argv = { "codex" }
		end
		if model and model ~= "" then
			argv[#argv + 1] = "-m"
			argv[#argv + 1] = model
		end
		at = #argv
		if task ~= "" then
			if #words > 0 then
				argv[#argv + 1] = "--"
			end
			argv[#argv + 1] = task
		end
	elseif agent == "agy" then
		argv = { "agy" }
		if model and model ~= "" then
			argv[#argv + 1] = "--model"
			argv[#argv + 1] = model
		end
		at = #argv
		if mode == "oneshot" then
			argv[#argv + 1] = "-p"
			argv[#argv + 1] = task
		elseif task ~= "" then
			argv[#argv + 1] = "-i"
			argv[#argv + 1] = task
		end
	elseif agent == "pi" then
		argv = { "pi" }
		if model and model ~= "" then
			argv[#argv + 1] = "--model"
			argv[#argv + 1] = model
		end
		at = #argv
		if mode == "oneshot" then
			argv[#argv + 1] = "-p"
			argv[#argv + 1] = task
		elseif task ~= "" then
			argv[#argv + 1] = task
		end
	elseif agent == "opencode" then
		if mode == "oneshot" then
			argv = { "opencode", "run" }
			if model and model ~= "" then
				argv[#argv + 1] = "-m"
				argv[#argv + 1] = model
			end
			at = #argv
			argv[#argv + 1] = task
		else
			argv = { "opencode" }
			at = #argv
			if task ~= "" then
				argv[#argv + 1] = "--prompt"
				argv[#argv + 1] = task
			end
		end
	elseif agent == "cursor" then
		argv = { "cursor-agent" }
		if mode == "oneshot" then
			argv[#argv + 1] = "-p"
			argv[#argv + 1] = "--trust"
			if readonly then
				argv[#argv + 1] = "--mode"
				argv[#argv + 1] = "ask"
			end
		end
		if model and model ~= "" then
			argv[#argv + 1] = "--model"
			argv[#argv + 1] = model
		end
		at = #argv
		if task ~= "" then
			argv[#argv + 1] = task
		end
	end
	for i, word in ipairs(words) do
		table.insert(argv, at + i, word)
	end
	return argv, nil, stream
end

local chat_howto = "This Rex tab has an agent chat. Run its command by its full path, CHAT:"
	.. " `CHAT who` lists the members and your name when you're one, `CHAT read` shows your messages,"
	.. " `CHAT post --reply mID \"text\"` answers one, and `CHAT post --to NAME --task \"text\"` starts a task."
	.. " New tasks and discussions for you are typed in here as `[chat mID ...]` lines."

--- The chat how-to added to an interactive or partner run's first prompt.
function M.chat_howto(command)
	return (chat_howto:gsub("CHAT", function()
		return command
	end))
end

local function ensure_dir(path)
	if rex and rex.exec then
		rex.exec({ "/bin/mkdir", "-p", path }, { timeout = 5 })
	else
		os.execute("mkdir -p '" .. path:gsub("'", "'\\''") .. "'")
	end
end

--- Run IDs name files in the state folder, so nothing else is accepted.
function M.valid_id(id)
	return type(id) == "string" and id:match("^[%w_%-]+$") ~= nil
end

function M.run_path(dir, id)
	return dir .. "/" .. id .. ".json"
end

--- A oneshot run's answer, as Markdown.
function M.result_path(dir, id)
	return dir .. "/" .. id .. ".md"
end

--- A oneshot run's stderr.
function M.error_path(dir, id)
	return dir .. "/" .. id .. ".err"
end

--- Written once by run-wrapper.sh when the agent ends.
function M.exit_path(dir, id)
	return dir .. "/" .. id .. ".exit"
end

function M.new_id(agent, dir)
	dir = dir or M.state_dir()
	while true do
		local id = string.format("%s-%d-%d", tostring(agent or "run"), os.time(), math.random(100000, 999999))
		local f = io.open(M.run_path(dir, id), "r")
		if not f then
			return id
		end
		f:close()
	end
end

function M.save_run(dir, run)
	dir = dir or M.state_dir()
	if not M.valid_id(run.id) then
		return nil, "invalid run id"
	end
	ensure_dir(dir)
	local path = M.run_path(dir, run.id)
	local tmp = path .. ".tmp." .. tostring(math.random(10000, 99999))
	local f, err = io.open(tmp, "w")
	if not f then
		return nil, err
	end
	local wrote, werr = f:write(rex.json.encode(run))
	local closed, cerr = f:close()
	local renamed, rerr = true, nil
	if wrote and closed then
		renamed, rerr = os.rename(tmp, path)
	end
	if not (wrote and closed and renamed) then
		os.remove(tmp)
		return nil, werr or cerr or rerr
	end
	return path
end

local function read_file(path)
	local f = io.open(path, "r")
	if not f then
		return nil
	end
	local text = f:read("*a")
	f:close()
	return text
end

local function decode_run(text)
	if not text then
		return nil
	end
	local ok, data = pcall(rex.json.decode, text)
	if not ok or type(data) ~= "table" then
		return nil
	end
	return data
end

--- An exit record's { status, code, finished }, or nil.
local function parse_exit(text)
	local status, code, finished = (text or ""):match("^(%a+) (%d+) (%d+)")
	if status then
		return { status = status, code = tonumber(code), finished = tonumber(finished) }
	end
end

--- Merges the exit record into a run: it only fills in a run still marked
--- "running", so hub_run's "timeout" and hub_stop's "stopped" stay.
local function merge_exit(data, exit)
	if exit then
		if data.status == "running" then
			data.status = exit.status
			data.finished = exit.finished
		end
		if data.exit_code == nil then
			data.exit_code = exit.code
		end
		data.layer_state = "closed"
	end
	return data
end

--- Loads a run, merged with its exit record.
function M.load_run(dir, id)
	dir = dir or M.state_dir()
	if not M.valid_id(id) then
		return nil
	end
	local data = decode_run(read_file(M.run_path(dir, id)))
	if not data then
		return nil
	end
	return merge_exit(data, parse_exit(read_file(M.exit_path(dir, id))))
end

--- Deletes the files of runs that ended more than `days` days ago.
function M.prune(dir, days)
	dir = dir or M.state_dir()
	local cutoff = os.time() - days * 86400
	for _, run in ipairs(M.list_runs(dir)) do
		if run.status ~= "running" and (run.finished or run.started or 0) < cutoff then
			os.remove(M.run_path(dir, run.id))
			os.remove(M.result_path(dir, run.id))
			os.remove(M.error_path(dir, run.id))
			os.remove(M.exit_path(dir, run.id))
		end
	end
end

local function copy(value)
	if type(value) ~= "table" then
		return value
	end
	local out = {}
	for k, v in pairs(value) do
		out[k] = copy(v)
	end
	return out
end

-- Per folder: file name -> { key, value }, the decoded run or exit record.
-- save_run's rename gives a run file a new inode, so a rewrite within the
-- same mtime tick and at the same size still changes the key.
local cache = {}

--- The folder's <id>.json and <id>.exit files, reading only changed ones.
local function cached_files(dir)
	local r = rex.exec({
		"/bin/sh",
		"-c",
		'cd "$1" 2>/dev/null && exec /usr/bin/stat -f "%i %Fm %z %N" -- *.json *.exit 2>/dev/null',
		"sh",
		dir,
	}, { timeout = 3 })
	local old, new = cache[dir] or {}, {}
	for key, name in ((r and r.stdout) or ""):gmatch("(%d+ [%d.]+ %d+) ([^\n]+)") do
		local entry = old[name]
		if not entry or entry.key ~= key then
			local text = read_file(dir .. "/" .. name)
			local value
			if name:match("%.json$") then
				value = decode_run(text)
			else
				value = parse_exit(text)
			end
			entry = { key = key, value = value }
		end
		new[name] = entry
	end
	cache[dir] = new
	return new
end

--- Lists saved runs in `dir`, optionally filtered by `filter` ({ parent_block_id, session_id, status }).
--- Sorted oldest first by `started`.
function M.list_runs(dir, filter)
	dir = dir or M.state_dir()
	if not (rex and rex.exec) then
		return {}
	end
	local files = cached_files(dir)
	local runs = {}
	for name, entry in pairs(files) do
		local id = name:match("^(.+)%.json$")
		if id and M.valid_id(id) and entry.value then
			local exit = files[id .. ".exit"]
			local run = merge_exit(copy(entry.value), exit and exit.value)
			local keep = true
			if filter then
				if filter.parent_block_id and run.parent_block_id ~= filter.parent_block_id then
					keep = false
				end
				if filter.session_id and run.session_id ~= filter.session_id then
					keep = false
				end
				if filter.window_id and run.window_id ~= filter.window_id then
					keep = false
				end
				if filter.status and run.status ~= filter.status then
					keep = false
				end
			end
			if keep then
				runs[#runs + 1] = run
			end
		end
	end
	table.sort(runs, function(a, b)
		if (a.started or 0) ~= (b.started or 0) then
			return (a.started or 0) < (b.started or 0)
		end
		return tostring(a.id) < tostring(b.id)
	end)
	return runs
end

--- Reads the saved output file of a oneshot run (ANSI-stripped and trimmed).
function M.read_output_file(path, max_bytes)
	if not path then
		return nil
	end
	local f = io.open(path, "r")
	if not f then
		return nil
	end
	local text = f:read("*a")
	f:close()
	if not text then
		return nil
	end
	text = M.strip_ansi(text):gsub("^%s+", ""):gsub("%s+$", "")
	if max_bytes and #text > max_bytes then
		text = "…(truncated)…\n" .. text:sub(-max_bytes):gsub("^[\128-\191]+", "")
	end
	return text
end

-- Some TUIs (Cursor) drop an Enter that arrives in the same write as a paste,
-- so a message goes in two writes with a short pause between them.
M.enter_delay = 0.5

--- The terminal `input` writes that type `message` and then submit it.
function M.input_writes(message)
	return { { { paste = tostring(message or "") } }, { { key = "enter" } } }
end

return M
