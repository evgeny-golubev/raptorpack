-- Reads agent transcripts into a state with the parsers in parsers/, and
-- draws the state's log. The sidecar panel and other panes load it to read
-- transcripts without the panel. Parsers get this module as `P`.

local M = {}

local home = os.getenv("HOME") or ""
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)") or "./"
local ui = dofile(dir .. "../ui/init.lua")
local agents = dofile(dir .. "../agents/init.lua")
local plans = dofile(dir .. "plan.lua")

local c = ui.colours
local reset, bold, dim, grey = c.reset, c.bold, c.dim, c.grey
local rgb, section, short_path = ui.rgb, ui.section, ui.short_path

--- Iterates over the lines of text, each ended by "\n". Patterns fail on a
--- line of about a million characters, so the ends are found by plain search.
local function each_line(text)
	local pos = 1
	return function()
		local nl = text:find("\n", pos, true)
		if nl then
			local line = text:sub(pos, nl - 1)
			pos = nl + 1
			return line
		end
	end
end

local function first_line(s)
	return (tostring(s or ""):match("^%s*([^\n]*)") or ""):gsub("%s+$", "")
end

--- A command's first line, without a leading `cd DIR &&` (quoted, mixed or unquoted).
function M.command(cmd)
	local s = first_line(cmd):gsub("%s+", " ")
	local rest = s:match("^cd%s+[^&;|]+&&%s*(.+)$")
	return rest or s
end

--- Cleans a shell command for fallback log display when no human description is
--- available: strips leading `cd ... &&` and `var=...;` setup, and shortens
--- the session root and $HOME paths so targets stay visible.
function M.display_command(cmd, root)
	local s = M.command(cmd)
	while s:match("^[%a_][%w_]*=[^;]+;%s*%S") do
		s = s:gsub("^[%a_][%w_]*=[^;]+;%s*", "")
	end
	if root and root ~= "" then
		local esc_root = (root:gsub("([%(%)%.%%%+%-%*%?%[%]%^%$])", "%%%1"))
		s = s:gsub(esc_root .. "/", "")
	end
	if home ~= "" then
		local esc_home = (home:gsub("([%(%)%.%%%+%-%*%?%[%]%^%$])", "%%%1"))
		s = s:gsub(esc_home .. "/", "~/")
		s = s:gsub(esc_home, "~")
	end
	return s
end

local secret_words = { "token", "secret", "password", "passwd", "pwd", "auth", "key", "credential", "cookie" }

local function secret_name(word)
	local lower = word:lower()
	for _, w in ipairs(secret_words) do
		if lower:find(w, 1, true) then
			return true
		end
	end
end

--- A command or path with what looks like a credential replaced by •••: the
--- value of a NAME=, --name or name: whose name says token, key, password and
--- the like, a bearer token, and long runs of key-like characters.
function M.mask(text)
	local out, hide = {}, false
	for space, word in tostring(text or ""):gmatch("(%s*)(%S+)") do
		local masked = word
		if hide then
			masked, hide = "•••", false
		else
			local name, sep = word:match("^([%w_%-%.]+)([=:])")
			if name and secret_name(name) and #word > #name + 1 then
				masked = name .. sep .. "•••"
			elseif word:match("^%-%-?[%w_%-]+$") and secret_name(word) or word == "Bearer" or word:lower() == "-u" then
				hide = true
			elseif word:match("[%w+/=_%-]" .. string.rep("[%w+/=_%-]", 31)) and not word:find("/", 1, true) then
				masked = "•••"
			end
		end
		out[#out + 1] = space .. masked
	end
	return table.concat(out)
end

--- Seconds since 1970 from a transcript timestamp, or nil.
function M.epoch(ts)
	return agents.util.timestamp(ts)
end

local runners = { pytest = true, jest = true, vitest = true, rspec = true, ctest = true, ["swift-test"] = true }
local tools_with_test = {
	npm = true, pnpm = true, yarn = true, bun = true, deno = true, go = true, cargo = true, swift = true,
	xcodebuild = true, make = true, mix = true, dotnet = true, gradle = true, ["./gradlew"] = true, mvn = true,
}
local script_runners = {
	rex = true, lua = true, node = true, python = true, python3 = true, ruby = true, sh = true, bash = true, zsh = true,
}

--- The part of a command that runs tests, or nil: a test runner, a build
--- tool's `test` command, or a script file whose name says test or spec.
function M.test_command(cmd)
	-- gopher-lua crashes on a call chained to a concatenation in a `for`
	-- header, so the line is a local first.
	local line = tostring(cmd or ""):match("^[^\n]*") .. ";"
	for segment in line:gmatch("([^;&|]+)") do
		local words = {}
		for w in segment:gmatch("%S+") do
			if #words > 0 or not w:match("^%w+=") then
				words[#words + 1] = w
			end
		end
		local tool = words[1] and words[1]:match("[^/]*$")
		local hit = tool and runners[tool]
		for i = 2, #words do
			local w = words[i]:lower()
			if tool and tools_with_test[tool] and w:match("^test") then
				hit = true
			elseif tool and script_runners[tool] and (w:match("test[^/]*%.%a+$") or w:match("spec[^/]*%.%a+$")) then
				hit = true
			end
		end
		if hit then
			return (segment:gsub("^%s+", ""):gsub("%s+$", ""))
		end
	end
end

-- Transcript ----------------------------------------------------------------

--- Adds an event to the session log, which keeps the latest 300. `who` is
--- main, agent, gate or advisor; optional `kind` classifies the event
--- semantically (write, edit, delete, cmd, test_ok, error, gate, web, search,
--- mcp, workflow, agent, advisor, explore, lifecycle); optional `detail` holds
--- the underlying command to reveal on click when `text` is a human description.
function M.log(state, who, text, kind, detail)
	local log = state.log
	state.log_seq = (state.log_seq or 0) + 1
	log[#log + 1] = {
		id = state.log_seq,
		at = M.epoch(state.at),
		who = who,
		text = first_line(text),
		kind = kind,
		detail = detail and first_line(detail) or nil,
	}
	if #log > 300 then
		table.remove(log, 1)
	end
end

--- Strips scheme and trailing slash from a URL for compact log display.
function M.short_url(url)
	return tostring(url or ""):gsub("^https?://", ""):gsub("/+$", "")
end

--- Shortens an MCP tool name (e.g. mcp__claude_ai_Atlassian_MCP__createJiraIssue
--- or server + tool) to a compact `server·tool` label.
function M.short_mcp(name, server)
	local srv, tool = server, name
	if not srv then
		local raw_srv, raw_tool = tostring(name or ""):match("^mcp__([^_].-)__(.+)$")
		if raw_srv then
			srv, tool = raw_srv, raw_tool
		end
	end
	if srv then
		srv = tostring(srv)
			:gsub("^claude_ai_", "")
			:gsub("^plugin_engineering_", "")
			:gsub("^plugin_", "")
			:gsub("_MCP$", "")
			:gsub("_mcp$", "")
			:lower()
		return srv .. "·" .. tostring(tool or "")
	end
	return tostring(name or "")
end

local read_bins = {
	ls = true, cat = true, head = true, tail = true, find = true, fd = true,
	rg = true, grep = true, ag = true, wc = true, stat = true, file = true,
	tree = true, pwd = true, ps = true, pgrep = true, lsof = true,
	sort = true, uniq = true, cut = true, tr = true, diff = true,
	uptime = true, sysctl = true, df = true, du = true, vm_stat = true,
	iostat = true, memory_pressure = true, pmset = true, top = true,
	uname = true, whoami = true, id = true, date = true, readlink = true,
	realpath = true, basename = true, dirname = true, jq = true,
	test = true, ["["] = true,
}
local read_noop = { cd = true, echo = true, printf = true, ["true"] = true, done = true, fi = true }
local read_git = {
	status = true, log = true, diff = true, show = true, branch = true,
	["rev-parse"] = true, ["ls-files"] = true, ["ls-tree"] = true,
}

--- Splits a single-line shell command on unquoted `;`, `&&`, `||`, or `|`.
local function split_shell_segments(s)
	local out, buf, quote, esc = {}, {}, nil, false
	local i, len = 1, #s
	local function flush()
		if #buf > 0 then
			local seg = table.concat(buf):gsub("^%s+", ""):gsub("%s+$", "")
			if seg ~= "" then
				out[#out + 1] = seg
			end
			buf = {}
		end
	end
	while i <= len do
		local ch = s:sub(i, i)
		if esc then
			buf[#buf + 1] = ch
			esc = false
			i = i + 1
		elseif ch == "\\" and quote ~= "'" then
			buf[#buf + 1] = ch
			esc = true
			i = i + 1
		elseif quote then
			buf[#buf + 1] = ch
			if ch == quote then
				quote = nil
			end
			i = i + 1
		elseif ch == "'" or ch == '"' then
			quote = ch
			buf[#buf + 1] = ch
			i = i + 1
		elseif ch == ";" or ch == "|" then
			flush()
			i = i + (s:sub(i, i + 1) == "||" and 2 or 1)
		elseif s:sub(i, i + 1) == "&&" then
			flush()
			i = i + 2
		else
			buf[#buf + 1] = ch
			i = i + 1
		end
	end
	flush()
	return out
end

--- Classifies one shell segment as `"read"`, `"skip"` (cd/echo/var), or false.
local function read_segment_kind(seg)
	seg = seg:gsub("^do%s+", ""):gsub("^then%s+", ""):gsub("%s+done$", ""):gsub("%s+fi$", "")
	if seg == "" then
		return "skip"
	end
	if seg:match("^for%s+[%a_][%w_]*%s+in%s+") then
		if seg:find("%$%(") or seg:find("`", 1, true) then
			return false
		end
		return "skip"
	end
	-- Strip env prefixes only when followed by a command token.
	while seg:match("^[%a_][%w_]*=%S+%s+%S") do
		seg = seg:gsub("^[%a_][%w_]*=%S+%s+", "")
	end
	if seg:match("^[%a_][%w_]*=") then
		local sub = seg:match("^[%a_][%w_]*=%$%((.+)%)$")
		if sub then
			return M.is_read_command(sub) and "read" or false
		end
		if seg:find("%$%(") or seg:find("`", 1, true) then
			return false
		end
		return "skip"
	end
	local bin, rest = seg:match("^(%S+)%s*(.*)$")
	if not bin then
		return false
	end
	bin = bin:match("[^/]+$") or bin
	if read_noop[bin] then
		return "skip"
	end
	if read_bins[bin] then
		return "read"
	end
	if bin == "sed" then
		-- Any non-in-place sed invocation is pure read/transform output.
		if rest:match("^%-i") or rest:match("%s%-i") or rest:find("--in-place", 1, true) then
			return false
		end
		return "read"
	end
	if bin == "git" then
		local sub = rest
		while true do
			local next_sub = sub:gsub("^%-C%s+'[^']+'%s+", "")
			if next_sub == sub then next_sub = sub:gsub('^%-C%s+"[^"]+"%s+', "") end
			if next_sub == sub then next_sub = sub:gsub("^%-C%s+%S+%s+", "") end
			if next_sub == sub then break end
			sub = next_sub
		end
		local verb = sub:match("^(%S+)")
		return (verb ~= nil and read_git[verb] == true) and "read" or false
	end
	return false
end

--- Whether a shell command is pure read-only inspection (routed into the
--- collapsible exploration bucket instead of cluttering `$` commands).
--- Allows compound `;` / `&&` / `|` commands only when every segment is read-only
--- and no file output redirection is present.
function M.is_read_command(command)
	local raw = tostring(command or ""):gsub("^%s+", ""):gsub("%s+$", "")
	if raw == "" or raw:find("\n", 1, true) then
		return false
	end
	-- Strip stderr-to-null/stdout redirects before checking for output redirection.
	local cleaned = raw:gsub("2>/dev/null", ""):gsub("2>&1", ""):gsub("2>&%-", "")
	if cleaned:find(">", 1, true) then
		return false
	end
	local segs = split_shell_segments(cleaned)
	local has_read = false
	for _, seg in ipairs(segs) do
		local kind = read_segment_kind(seg)
		if not kind then
			return false
		elseif kind == "read" then
			has_read = true
		end
	end
	return has_read
end

--- A background task Claude started: a shell named by its command, as Claude
--- Code's own list names it, credentials masked, or a monitor by its
--- description, which ends at its timeout unless it's persistent. One that
--- calls a Hub action, as a poll of a hub run, is marked `hub`: the HUB box
--- shows that run already.
function M.task_started(state, id, name, input, extra)
	local at = M.epoch(state.at)
	local monitor = name == "Monitor"
	local timeout = tonumber(extra.timeoutMs)
	state.tasks_bg[id] = {
		id = id,
		at = at,
		monitor = monitor,
		hub = tostring(input.command or ""):find("rex%s+do%s+[^\n|;&]-hub_%a") ~= nil,
		name = monitor and (input.description or "monitor") or M.mask(M.command(input.command or "")),
		expires = (monitor and at and timeout and not extra.persistent) and (at + timeout / 1000) or nil,
	}
end

--- The background tasks still running at `now`, newest first. With `live`,
--- the shells M.processes found, a task also needs one that started within 10
--- seconds of it: an end the transcript never got, as when Claude restarted,
--- leaves no shell behind.
function M.running_tasks(state, now, live)
	local out, used = {}, {}
	for _, t in pairs(state.tasks_bg) do
		local alive = not (t.expires and now > t.expires)
		if alive and live then
			alive = false
			for i, p in ipairs(live) do
				if not used[i] and t.at and math.abs(now - t.at - p.age) <= 10 then
					used[i], alive = true, true
					break
				end
			end
		end
		if alive then
			out[#out + 1] = t
		end
	end
	table.sort(out, function(a, b)
		return (a.at or 0) > (b.at or 0)
	end)
	return out
end

--- What one turn did, from the prompt on.
function M.new_turn(at, seq)
	return { order = {}, files = {}, at = at, seq = seq, edits = 0, errors = 0, agents = 0 }
end

--- Permission checks: the latest ones, and totals by verdict and by family.
function M.new_gate()
	return { checks = {}, total = 0, verdicts = { allowed = 0, classifier = 0, you = 0, denied = 0 }, families = { file = 0, shell = 0, other = 0 } }
end

local file_tools = { Read = true, Edit = true, Write = true, MultiEdit = true, NotebookEdit = true, Glob = true, Grep = true }
local shell_tools = { Bash = true, BashOutput = true, KillShell = true, Monitor = true }

--- A permission decision's verdict: denied, allowed by you, by the auto-mode
--- classifier, or by a rule or the mode.
function M.verdict(decision)
	if decision.decision == "reject" then
		return "denied"
	elseif tostring(decision.source or ""):match("^user") then
		return "you"
	elseif decision.reasonType == "classifier" then
		return "classifier"
	end
	return "allowed"
end

--- What a tool call was about, short, with credentials masked.
function M.tool_target(name, input)
	input = type(input) == "table" and input or {}
	local target = input.command and M.command(input.command)
		or input.file_path or input.notebook_path or input.path or input.pattern or input.url or input.description or ""
	return M.mask(tostring(target))
end

--- Adds a permission check to the gate. `sub` is true for a subagent's.
function M.gate_check(gate, decision, name, input, sub)
	local family = file_tools[name] and "file" or shell_tools[name] and "shell" or "other"
	local verdict = M.verdict(decision)
	gate.total = gate.total + 1
	gate.verdicts[verdict] = gate.verdicts[verdict] + 1
	gate.families[family] = gate.families[family] + 1
	gate.checks[#gate.checks + 1] = { verdict = verdict, family = family, tool = name, target = M.tool_target(name, input), sub = sub }
	if #gate.checks > 400 then
		table.remove(gate.checks, 1)
	end
end

--- A transcript's state; `parser` is the adapter ID of its agent, Claude's
--- by default.
function M.new_state(parser)
	return {
		parser = parser,
		offset = 0,
		partial = "",
		seq = 0,
		prompts = {},
		--- One run per prompt: when it started and, once its turn ends, how
		--- long it took (ms). The Dashboard's Activity box lists them.
		runs = {},
		last_prompt = 0,
		responses = {},
		tools = {},
		waiting = {},
		tasks = {},
		task_order = {},
		failures = {},
		tests = {},
		compactions = 0,
		claude_ms = 0,
		requests = 0,
		turn = M.new_turn(),
		gate = M.new_gate(),
		consults = {},
		teammate_report = {},
		teammate_desc = {},
		teammate_done = {},
		log = {},
		monitors = {},
		monitor_names = {},
		tasks_bg = {},
	}
end

--- Adds a prompt the person wrote, which starts a new turn. Parsers pass
--- only such text, without what the agent adds itself.
function M.add_prompt(state, text)
	text = tostring(text or ""):gsub("^%s+", ""):gsub("%s+$", "")
	if text == "" then
		return
	end
	state.turn = M.new_turn(M.epoch(state.at), state.seq)
	-- A queued prompt is recorded twice, with no reply between the two. The same
	-- words after a reply are a new request.
	local latest = state.prompts[#state.prompts]
	if latest and latest.text == text and not (state.last_text and state.last_text.seq > latest.seq) then
		return
	end
	if not state.first_prompt_at and state.at then
		state.first_prompt_at = M.epoch(state.at)
	end
	state.prompts[#state.prompts + 1] = { text = text, seq = state.seq, at = state.at }
	if #state.prompts > 200 then
		table.remove(state.prompts, 1)
	end
	state.runs[#state.runs + 1] = { at = M.epoch(state.at), text = text, seq = state.turn.seq }
	if #state.runs > 200 then
		table.remove(state.runs, 1)
	end
	M.log(state, "main", "› " .. text)
	state.last_prompt = state.seq
end

--- Adds an edit's hunks, in the shape of Claude Code's structuredPatch, to
--- the current turn, and returns the turn's record of the file.
function M.add_hunks(state, path, hunks, created)
	local turn = state.turn
	local f = turn.files[path]
	if not f then
		f = { hunks = {}, added = 0, removed = 0, created = created == true }
		turn.files[path] = f
		turn.order[#turn.order + 1] = path
	end
	for _, hunk in ipairs(hunks or {}) do
		f.hunks[#f.hunks + 1] = hunk
		for _, line in ipairs(type(hunk.lines) == "table" and hunk.lines or {}) do
			local sign = tostring(line):sub(1, 1)
			if sign == "+" then
				f.added = f.added + 1
			elseif sign == "-" then
				f.removed = f.removed + 1
			end
		end
	end
	return f
end

--- A shell command finished: a test run is recorded, and a failure with the
--- first line of its error. Set `skip_log` when the caller already logged it
--- (e.g. a Codex parsed read command); optional `description` replaces raw
--- shell noise in `LOG` while preserving the raw command on click.
function M.command_ran(state, command, failed, err, skip_log, description)
	local cmd = M.command(command)
	local test = M.test_command(command)
	local desc = type(description) == "string" and first_line(description) or nil
	if desc == "" then
		desc = nil
	end
	local shown = M.mask(M.display_command(command, state.root))
	local detail = desc and M.mask(cmd) or nil
	if test then
		state.tests[#state.tests + 1] = { command = test, ok = not failed }
		if #state.tests > 200 then
			table.remove(state.tests, 1)
		end
	end
	if failed then
		state.failures[#state.failures + 1] = { command = cmd, error = first_line(err) }
		if #state.failures > 200 then
			table.remove(state.failures, 1)
		end
		if not skip_log then
			M.log(state, "main", "✗ " .. (test and M.mask(test) or desc or shown), "error", test and nil or detail)
		end
	elseif not skip_log and cmd ~= "" then
		if test then
			M.log(state, "main", M.mask(test), "test_ok")
		elseif cmd:match("^sleep%s") or cmd == "true" or cmd:match("^rex%s+session%s+rename%s") then
			return
		elseif M.is_read_command(command) then
			M.log(state, "main", desc or shown, "explore", detail)
		else
			M.log(state, "main", desc or shown, "cmd", detail)
		end
	end
end

--- A plan's title: its first line, without Markdown heading marks.
function M.plan_title(plan)
	return (first_line(plan):gsub("^#+%s*", ""))
end

--- The agent's latest words in a turn are its response, so each text
--- replaces the one before it until the next prompt.
function M.reply(state, text)
	state.last_text = { text = text, seq = state.seq }
	local entry = { text = text, seq = state.seq }
	local latest = state.responses[#state.responses]
	if latest and latest.seq > state.last_prompt then
		state.responses[#state.responses] = entry
	else
		state.responses[#state.responses + 1] = entry
		if #state.responses > 100 then
			table.remove(state.responses, 1)
		end
	end
end

--- Ends the running turn, at the latest record, when its agent records no length.
function M.stop_turn(state)
	local at = M.epoch(state.at)
	if state.turn.at and not state.turn.ms and at then
		state.turn.ms = math.max(0, at - state.turn.at) * 1000
		state.turn.stopped = true
	end
end

--- Adds a tool call to a subagent's latest three.
function M.agent_tool(a, name, target)
	target = tostring(target or "")
	a.tools[#a.tools + 1] = tostring(name) .. (target ~= "" and (" " .. dim .. target .. reset) or "")
	if #a.tools > 3 then
		table.remove(a.tools, 1)
	end
end

M.agents = agents
M.plans = plans
M.first_line, M.short_path, M.each_line = first_line, short_path, each_line

--- A reader for each agent's transcripts, by adapter ID; see parsers/.
local parsers = {}
for _, id in ipairs({ "claude", "codex", "agy", "pi", "opencode", "cursor" }) do
	parsers[id] = dofile(dir .. "parsers/" .. id .. ".lua")(M)
end
M.parsers = parsers
M.task_notice = parsers.claude.task_notice

--- The parser of a state or subagent: its agent's, or Claude's.
local function parser_of(t)
	return parsers[t.parser] or parsers.claude
end

--- Adds one transcript record to the state.
--- The current run ends with its turn. Its length is by the clock, from the
--- prompt to the record that ended the turn: an agent's own turn length can
--- leave out time, such as waiting for tools.
local function end_run(state)
	local run = state.runs[#state.runs]
	if run and (not run.ms or state.turn.final) and state.turn.ms and not state.turn.stopped and state.turn.seq == run.seq then
		local ended = M.epoch(state.at)
		run.ms = (ended and run.at and ended >= run.at) and (ended - run.at) * 1000 or state.turn.ms
	end
end

function M.record(state, r)
	parser_of(state).record(state, r)
	end_run(state)
end

--- The text to scan for complete lines: the part line left over, joined with
--- the chunk; nil while no line ends yet, so a long line is joined only once.
local function take_lines(holder, chunk)
	if not chunk:find("\n", 1, true) then
		holder.pending = holder.pending or {}
		holder.pending[#holder.pending + 1] = chunk
		return nil
	end
	local text = holder.partial .. (holder.pending and table.concat(holder.pending) or "") .. chunk
	holder.pending = nil
	return text
end

--- Adds the complete lines of a chunk of transcript to the state. The parser
--- skips large records it doesn't need without decoding them.
function M.feed(state, chunk)
	local parser = parser_of(state)
	local text = take_lines(state, chunk)
	if not text then
		return
	end
	local pos = 1
	while true do
		local nl = text:find("\n", pos, true)
		if not nl then
			break
		end
		if not parser.skip(state, text:sub(pos, math.min(nl, pos + 400))) then
			local line = text:sub(pos, nl - 1)
			-- A pattern scans a long line slowly, so most lines skip it.
			if line:find("\\u001b", 1, true) then
				line = line:gsub("\\u001b%[[%d;?]*%a", "")
			end
			local ok, r = pcall(rex.json.decode, line)
			if ok and type(r) == "table" then
				parser.record(state, r)
				end_run(state)
			end
		end
		pos = nl + 1
	end
	state.partial = text:sub(pos)
end

--- Reads what was added to the transcript since the last call, or returns
--- "reset" when the file was cut or rewritten: the bytes just before the
--- offset are no longer the ones read last.
function M.read_new(state, path)
	local f = io.open(path, "rb")
	if not f then
		return
	end
	local size = f:seek("end")
	local tail = state.tail or ""
	if size < state.offset then
		f:close()
		return "reset"
	end
	if #tail > 0 then
		f:seek("set", state.offset - #tail)
		if f:read(#tail) ~= tail then
			f:close()
			return "reset"
		end
	end
	local read_bytes = 0
	f:seek("set", state.offset)
	while true do
		local chunk = f:read(32768)
		if not chunk then
			break
		end
		state.offset = state.offset + #chunk
		read_bytes = read_bytes + #chunk
		state.tail = (tail .. chunk):sub(-64)
		tail = state.tail
		M.feed(state, chunk)
		if coroutine.running() then
			coroutine.yield()
		end
	end
	f:close()
	if read_bytes >= 262144 and collectgarbage then
		collectgarbage("collect")
	end
end

-- Subagents ----------------------------------------------------------------

function M.new_agent(id, parser)
	return { id = id, parser = parser, offset = 0, partial = "", steps = 0, tools = {}, calls = {} }
end

--- Adds one record of a subagent's transcript to it; its permission checks go
--- to `gate`, as a subagent's.
function M.agent_record(a, r, gate)
	parser_of(a).agent_record(a, r, gate)
end

--- Truncates a subagent's stored answer because only two wrapped lines are displayed.
function M.trim_answer(text)
	if type(text) ~= "string" or #text <= 512 then
		return text
	end
	-- The cut may end inside a character.
	return (text:sub(1, 512):gsub("[\192-\255][\128-\191]*$", ""))
end

--- Reads what was added to a subagent's transcript since the last call. A
--- file that was cut or rewritten, as read_new checks, is read again from
--- the start.
function M.read_agent(a, path, gate)
	local f = io.open(path, "rb")
	if not f then
		return
	end
	local size = f:seek("end")
	local tail = a.tail or ""
	local moved = size < a.offset
	if not moved and #tail > 0 then
		f:seek("set", a.offset - #tail)
		moved = f:read(#tail) ~= tail
	end
	if moved then
		local fresh = M.new_agent(a.id, a.parser)
		for k in pairs(a) do
			if fresh[k] ~= nil then
				a[k] = fresh[k]
			elseif k ~= "type" and k ~= "description" and k ~= "teammate" and k ~= "finished" then
				a[k] = nil
			end
		end
		tail = ""
	end
	local parser = parser_of(a)
	local read_bytes = 0
	f:seek("set", a.offset)
	while true do
		local chunk = f:read(32768)
		if not chunk then
			break
		end
		a.offset = a.offset + #chunk
		read_bytes = read_bytes + #chunk
		a.tail = (tail .. chunk):sub(-64)
		tail = a.tail
		local text = take_lines(a, chunk)
		local pos = 1
		while text do
			local nl = text:find("\n", pos, true)
			if not nl then
				break
			end
			local line = text:sub(pos, nl - 1)
			if not (parser.agent_skip and parser.agent_skip(a, line)) then
				local ok, r = pcall(rex.json.decode, line)
				if ok and type(r) == "table" then
					M.agent_record(a, r, gate)
				end
			end
			pos = nl + 1
		end
		if text then
			a.partial = text:sub(pos)
		end
		if coroutine.running() then
			coroutine.yield()
		end
	end
	f:close()
	if read_bytes >= 262144 and collectgarbage then
		collectgarbage("collect")
	end
end

local function theme_of(state)
	local id = state and state.parser
	return (id and ui.themes[id]) or ui.themes.claude
end

--- A tab's lines, which also carry each foldable heading's click and position.
local function new_lines(folded, focus)
	return { folded = folded or {}, focus = focus, actions = {}, sections = {} }
end

local log_mint = rgb(134, 189, 134) -- soft sage-mint (+, ✓)
local log_sand = rgb(212, 178, 106) -- warm muted sand (✎)
local log_rose = rgb(217, 107, 107) -- soft coral-red (-, ✗)
local log_cyan = rgb(122, 168, 184) -- calm slate-cyan ($)
local log_teal = rgb(107, 168, 160) -- soft teal (▷)
local log_blue = rgb(122, 158, 194) -- soft slate-blue (↗, ◎)
local log_mcp = rgb(164, 152, 196) -- muted lavender (⬡)
local log_adv = rgb(169, 142, 212) -- muted purple (♦)

--- Formats a file path as a compact parent/filename with dimmed parent and
--- softly coloured basename so edits stay readable without bright clutter.
local function style_log_path(path, colour, budget)
	local parts = {}
	for part in path:gmatch("[^/]+") do
		parts[#parts + 1] = part
	end
	local base = parts[#parts] or path
	local parent = #parts >= 2 and parts[#parts - 1] or nil
	if parent and ui.width(parent) + 1 + ui.width(base) <= budget then
		return dim .. parent .. "/" .. reset .. colour .. base .. reset
	end
	return colour .. base .. reset
end

--- Styles a `server·tool` MCP label with dimmed server prefix and calm tool name.
local function style_log_mcp(text)
	local srv, tool = text:match("^([^·]+)·(.+)$")
	if srv then
		return dim .. srv .. "·" .. reset .. tool
	end
	return text
end

--- Styles a URL (`host/path`) with calm host and dimmed path.
local function style_log_url(text)
	local host, rest = text:match("^([^/]+)(/.*)$")
	if host then
		return host .. dim .. rest .. reset
	end
	return text
end

--- Turns a raw log entry into a 1-col category icon, calm body, and badge colour.
local function format_log_entry(e, theme, budget)
	local text = tostring(e.text or "")
	local who, kind = e.who, e.kind
	if who == "gate" or kind == "gate" then
		return log_rose .. "✗" .. reset, log_rose .. text:gsub("^✗%s*", "") .. reset, log_rose
	elseif who == "advisor" or kind == "advisor" then
		return log_adv .. "♦" .. reset, text, log_adv
	elseif who == "agent" or kind == "agent" then
		local phase, rest = text:match("^(%a+)%s*·%s*(.+)$")
		local body = phase and (dim .. phase .. " · " .. reset .. rest) or text
		return theme.agent .. "✦" .. reset, body, theme.agent
	elseif kind == "test_ok" then
		return log_mint .. "✓" .. reset, text, log_mint
	elseif kind == "cmd" then
		return log_cyan .. "$" .. reset, text, log_cyan
	elseif kind == "web" then
		return log_blue .. "↗" .. reset, style_log_url(text), log_blue
	elseif kind == "search" then
		return log_blue .. "◎" .. reset, text, log_blue
	elseif kind == "mcp" then
		return log_mcp .. "⬡" .. reset, style_log_mcp(text), log_mcp
	elseif kind == "workflow" then
		return log_teal .. "▷" .. reset, text, log_teal
	elseif kind == "error" then
		return log_rose .. "✗" .. reset, log_rose .. bold .. text:gsub("^✗%s*", "") .. reset, log_rose
	elseif kind == "lifecycle" then
		return grey .. "⟲" .. reset, dim .. text .. reset, grey
	elseif kind == "explore" then
		local rpath = text:match("^read%s+(.+)$")
		if rpath then
			return dim .. "◦" .. reset, dim .. "read " .. (rpath:match("[^/]+/[^/]+$") or rpath) .. reset, grey
		end
		return dim .. "◦" .. reset, dim .. text .. reset, grey
	end
	local prompt = text:match("^›%s*(.+)$")
	if prompt then
		return theme.accent .. bold .. "›" .. reset, bold .. prompt .. reset, theme.accent
	end
	local err = text:match("^✗%s*(.+)$")
	if err then
		return log_rose .. "✗" .. reset, log_rose .. bold .. err .. reset, log_rose
	end
	local verb, rest = text:match("^([%a]+)%s*→%s*(.+)$")
	if verb then
		local v = verb:lower()
		if v == "write" or v == "create" then
			return log_mint .. "+" .. reset, style_log_path(rest, log_mint, budget), log_mint
		elseif v == "delete" or v == "remove" then
			return log_rose .. "-" .. reset, style_log_path(rest, log_rose, budget), log_rose
		elseif v == "edit" or v == "replace" or v == "update" or v == "multiedit" then
			return log_sand .. "✎" .. reset, style_log_path(rest, log_sand, budget), log_sand
		elseif v == "workflow" then
			return log_teal .. "▷" .. reset, rest, log_teal
		elseif v == "agent" then
			return theme.agent .. "✦" .. reset, rest, theme.agent
		end
		return theme.accent .. "•" .. reset, style_log_path(rest, theme.accent, budget), theme.accent
	end
	if text == "Compacted context" or text == "interrupted" then
		return grey .. "⟲" .. reset, dim .. text .. reset, grey
	end
	return theme.accent .. "•" .. reset, text, theme.accent
end

--- Summary label for a collapsed exploration burst (e.g. "read 4 files" or "explored 5").
local function explore_summary(items)
	local all_reads = true
	for _, it in ipairs(items) do
		if not tostring(it.text or ""):match("^read%s+") then
			all_reads = false
			break
		end
	end
	if all_reads then
		return "read " .. #items .. " files"
	end
	return "explored " .. #items
end

--- The session log, newest at the bottom: groups HH:MM timestamps, collapses
--- consecutive exploration bursts (clickable to expand) and identical repeats
--- (×N), and uses a calm semantic icon palette.
local function log_box(out, state, cols, o, lead)
	local log = state.log
	if #log == 0 then
		return
	end
	local frame = (cols >= ui.box_min and 3 or 2) + (lead and 1 or 0)
	local rows = o.rows or 0
	local room = rows - #out - frame
	if room < 3 then
		room = math.max(3, rows - frame)
	end
	local grouped = {}
	for i = 1, #log do
		local e = log[i]
		local prev = grouped[#grouped]
		local is_prompt = tostring(e.text or ""):match("^›") ~= nil
		if e.kind == "explore" then
			if prev and prev.kind == "explore" then
				prev.items[#prev.items + 1] = e
				prev.at = e.at or prev.at
			else
				grouped[#grouped + 1] = { at = e.at, who = e.who, kind = "explore", group_id = e.id or i, items = { e }, count = 1 }
			end
		elseif not is_prompt and prev and prev.kind ~= "explore" and prev.who == e.who and prev.text == e.text and prev.kind == e.kind then
			prev.count = prev.count + 1
			prev.at = e.at or prev.at
			prev.detail = e.detail or prev.detail
		else
			grouped[#grouped + 1] = { id = e.id or i, at = e.at, who = e.who, text = e.text, kind = e.kind, detail = e.detail, count = 1 }
		end
	end
	local theme = theme_of(state)
	local open_logs = o.open_logs or {}
	section(out, cols, "Log", { colour = grey, title = "LOG", right = tostring(#log) }, function(n)
		if lead then
			lead(n)
		end
		local last_hm
		for i = math.max(1, #grouped - room + 1), #grouped do
			local e = grouped[i]
			local hm = e.at and os.date("%H:%M", e.at) or "--:--"
			local when = hm ~= last_hm and (dim .. hm .. reset) or "     "
			last_hm = hm
			if e.kind == "explore" then
				if #e.items == 1 then
					local item = e.items[1]
					local icon, body = format_log_entry(item, theme, math.max(8, n - 8))
					out[#out + 1] = when .. " " .. icon .. " " .. body
					if item.detail and item.detail ~= item.text then
						local id = item.id or e.group_id
						out.actions[#out] = { kind = "log_group", id = id }
						if open_logs[id] == true then
							out[#out + 1] = "        " .. dim .. "$ " .. item.detail .. reset
						end
					end
				else
					local is_open = open_logs[e.group_id] == true
					local arrow = is_open and "▾" or "▸"
					out[#out + 1] = when .. " " .. dim .. arrow .. " " .. explore_summary(e.items) .. reset
					out.actions[#out] = { kind = "log_group", id = e.group_id }
					if is_open then
						local start_j = math.max(1, #e.items - 11)
						if start_j > 1 then
							out[#out + 1] = "        " .. dim .. "… " .. (start_j - 1) .. " earlier" .. reset
						end
						for j = start_j, #e.items do
							local icon, body = format_log_entry(e.items[j], theme, math.max(8, n - 10))
							out[#out + 1] = "        " .. icon .. " " .. body
						end
					end
				end
			else
				local suffix = e.count > 1 and (" ×" .. e.count) or ""
				local budget = math.max(8, n - 8 - ui.width(suffix))
				local icon, body, badge_c = format_log_entry(e, theme, budget)
				if suffix ~= "" then
					body = ui.clip(body, budget) .. reset .. dim .. badge_c .. suffix .. reset
				end
				out[#out + 1] = when .. " " .. icon .. " " .. body
				if e.detail and e.detail ~= e.text then
					out.actions[#out] = { kind = "log_group", id = e.id }
					if open_logs[e.id] == true then
						out[#out + 1] = "        " .. dim .. "$ " .. e.detail .. reset
					end
				end
			end
		end
	end)
end

M.ui, M.theme_of, M.new_lines, M.log_box = ui, theme_of, new_lines, log_box

return M
