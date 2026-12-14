-- Runs in a sidecar pane, with tabs such as what changed, by scope (Changes),
-- and how the agent in its tab stands (Session). The watcher passes the
-- tab's window ID and the agent's directory (the repository root, in one) as
-- `window=` and `cwd=`; `claude=<block>` instead fixes the agent pane. The
-- session is read from the agent's own files, so no agent setting is needed.
-- With REX_SIDECAR_TEST set, this file returns its functions instead of
-- running.

local M = {}

local terminal = "com.superlogical.terminal"
local home = os.getenv("HOME") or ""
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)") or "./"
local settings = dofile(dir .. "settings.lua")
local transcript = dofile(dir .. "transcript.lua")
local ui, agents, plans = transcript.ui, transcript.agents, transcript.plans
local leaf = dofile(dir .. "leaf.lua")
local hub_ok, hub_core = pcall(dofile, dir .. "../rex-flow/core.lua")
if not hub_ok then
	hub_core = nil
end
--- rex-flow's chat, workspaces and push acks, for CHAT and the members' chat
--- names; nil without rex-flow.
local chat_ok, flow_chat = pcall(dofile, dir .. "../rex-flow/chat.lua")
local ws_ok, flow_ws = pcall(dofile, dir .. "../rex-flow/workspaces.lua")
local push_ok, flow_push = pcall(dofile, dir .. "../rex-flow/push.lua")
M.flow = chat_ok and ws_ok and push_ok and { chat = flow_chat, ws = flow_ws, push = flow_push } or nil
--- The folder of settings.json: a throwaway one in the tests.
local settings_dir = REX_SIDECAR_TEST_BASE or dir
local rex_binary = home
	.. "/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex"

M.tabs = { "Session" }


for _, helpers in ipairs({ ui, transcript }) do
	for k, v in pairs(helpers) do
		M[k] = v
	end
end
local reset, bold, dim = ui.colours.reset, ui.colours.bold, ui.colours.dim
local red, green, yellow, cyan = ui.colours.red, ui.colours.green, ui.colours.yellow, ui.colours.cyan
local lavender, mint, purple = ui.colours.lavender, ui.colours.mint, ui.colours.purple
local gold, teal, blue, grey, aqua = ui.colours.gold, ui.colours.teal, ui.colours.blue, ui.colours.grey, ui.colours.aqua
local each_line, short_path = transcript.each_line, ui.short_path
local theme_of, new_lines, log_box = transcript.theme_of, transcript.new_lines, transcript.log_box
local fold_marks, paint_gradient, paint_rule, gradient_at = ui.fold_marks, ui.paint_gradient, ui.paint_rule, ui.gradient_at
local pad, box_top, section = ui.pad, ui.box_top, ui.section
local cells, level_colour, efforts = ui.cells, ui.level_colour, ui.efforts

-- Text ----------------------------------------------------------------------

--- Splits plain text after its first n characters.
local function cut(s, n)
	local i, count = 1, 0
	while i <= #s and count < n do
		i = i + #(s:match("^[\192-\255][\128-\191]*", i) or "x")
		count = count + 1
	end
	return s:sub(1, i - 1), s:sub(i)
end

--- Word-wraps text to cols columns. The first line starts with `first`, the
--- rest with `rest`, and each paragraph of the text starts a new line. With
--- max_lines, a longer text is cut short with "…".
function M.wrap(text, cols, first, rest, max_lines)
	local lines, line, used = {}, first, 0
	local room = math.max(1, cols - M.width(first))
	local function next_line()
		lines[#lines + 1] = line
		line, used, room = rest, 0, math.max(1, cols - M.width(rest))
	end
	for paragraph in each_line(text .. "\n") do
		for word in paragraph:gmatch("%S+") do
			local w = M.width(word)
			if used > 0 and used + 1 + w > room then
				next_line()
			end
			while w > room do
				local head, tail = cut(word, room)
				line = line .. head
				used = room
				next_line()
				word, w = tail, M.width(tail)
			end
			if w > 0 then
				line = line .. (used > 0 and " " or "") .. word
				used = used + (used > 0 and 1 or 0) + w
			end
		end
		if used > 0 then
			next_line()
		end
	end
	if max_lines and #lines > max_lines then
		for i = #lines, max_lines + 1, -1 do
			lines[i] = nil
		end
		lines[max_lines] = lines[max_lines] .. " …"
	end
	return lines
end

-- Processes ---------------------------------------------------------------

local carriers = { zsh = true, bash = true, sh = true, sleep = true, env = true, timeout = true, caffeinate = true, tail = true }
-- Claude also starts caffeinate itself, which isn't one of its commands.
local shells = { zsh = true, bash = true, sh = true, fish = true }

--- Seconds from ps's etime: [[dd-]hh:]mm:ss.
function M.etime(text)
	local d, rest = tostring(text or ""):match("^(%d+)%-(.+)$")
	rest = rest or tostring(text or "")
	local seconds = 0
	for n in rest:gmatch("%d+") do
		seconds = seconds * 60 + tonumber(n)
	end
	return seconds + (tonumber(d) or 0) * 86400
end

--- The shells Claude runs right now, from `ps -axo pid=,ppid=,etime=,comm=`,
--- newest first, as rex-crab-pond finds them. A process has only its program's
--- name, never its arguments, which can hold secrets. A shell is a monitor
--- Claude started when one was recorded within 10 seconds of its start and
--- hasn't timed out; otherwise it's named by its program, "monitor" when it
--- runs tail, "waiting" when it only sleeps, or "shell".
function M.processes(claude_pid, ps, monitors, now)
	local children = {}
	local n = 0
	for line in tostring(ps or ""):gmatch("[^\n]+") do
		n = n + 1
		if n % 128 == 0 and coroutine.running() then
			coroutine.yield()
		end
		local pid, ppid, etime, comm = line:match("^%s*(%d+)%s+(%d+)%s+(%S+)%s+(.+)$")
		if pid then
			local p = { pid = tonumber(pid), age = M.etime(etime), name = (comm:match("[^/]+$") or comm):gsub("^%-", "") }
			children[tonumber(ppid)] = children[tonumber(ppid)] or {}
			table.insert(children[tonumber(ppid)], p)
		end
	end
	local out, used = {}, {}
	for _, shell in ipairs(children[claude_pid] or {}) do
		if shells[shell.name] then
			local program, tails, sleeps, queue = nil, false, false, { shell.pid }
			while #queue > 0 do
				for _, child in ipairs(children[table.remove(queue, 1)] or {}) do
					if child.name == "tail" then
						tails = true
					elseif child.name == "sleep" then
						sleeps = true
					elseif not program and not carriers[child.name] then
						program = child.name
					end
					queue[#queue + 1] = child.pid
				end
			end
			local best, closest
			for _, m in ipairs(monitors or {}) do
				if not used[m] and now <= m.expires then
					local apart = math.abs(now - m.at - shell.age)
					if apart <= 10 and (not closest or apart < closest) then
						best, closest = m, apart
					end
				end
			end
			local p = { pid = shell.pid, age = shell.age }
			if best then
				used[best] = true
				p.name, p.kind = best.description, "monitor"
			elseif tails then
				p.name, p.kind = "monitor", "watching output"
			elseif program then
				p.name, p.kind = program, "shell"
			elseif sleeps then
				p.name, p.kind = "waiting", "shell"
			else
				p.name, p.kind = "shell", "shell"
			end
			out[#out + 1] = p
		end
	end
	table.sort(out, function(a, b)
		return a.age < b.age
	end)
	return out
end

-- Tabs ----------------------------------------------------------------------

local function add(out, lines)
	for _, l in ipairs(lines) do
		out[#out + 1] = l
	end
end

--- Places `left` on the left and `right` flush-right when both fit with at
--- least two spaces between them; otherwise puts them on separate lines.
local function spread(out, left, right, n)
	if left and right then
		local gap = n - M.width(left) - M.width(right)
		if gap >= 2 then
			out[#out + 1] = left .. string.rep(" ", gap) .. right
		else
			out[#out + 1] = left
			out[#out + 1] = right
		end
	elseif left or right then
		out[#out + 1] = left or right
	end
end

--- Joins parts with two spaces into as few lines of n columns as they fit.
local function flow(out, parts, n)
	local line = ""
	for i = 1, table.maxn(parts) do
		local p = parts[i]
		if p and p ~= "" then
			if line ~= "" and M.width(line) + 2 + M.width(p) > n then
				out[#out + 1] = line
				line = p
			else
				line = line == "" and p or (line .. "  " .. p)
			end
		end
	end
	if line ~= "" then
		out[#out + 1] = line
	end
end

function M.tokens(n)
	if n >= 999500 then
		return string.format("%.1fM", n / 1000000)
	elseif n >= 1000 then
		return math.floor(n / 1000 + 0.5) .. "k"
	end
	return tostring(math.floor(n))
end

--- A span as 7s, 2m37s or 1h05m.
function M.span(seconds)
	local s = math.max(0, math.floor(seconds))
	if s < 60 then
		return s .. "s"
	elseif s < 3600 then
		return string.format("%dm%02ds", math.floor(s / 60), s % 60)
	end
	return string.format("%dh%02dm", math.floor(s / 3600), math.floor(s % 3600 / 60))
end

--- A running clock: 0:42, or 1:02:03.
function M.clock(seconds)
	local s = math.max(0, math.floor(seconds))
	if s >= 3600 then
		return string.format("%d:%02d:%02d", math.floor(s / 3600), math.floor(s % 3600 / 60), s % 60)
	end
	return string.format("%d:%02d", math.floor(s / 60), s % 60)
end

local spinner = { "⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏" }

local function spin(clock)
	return spinner[math.floor(clock * 12) % #spinner + 1]
end

--- Renders the active turn box's top header line with an animated gradient wave.
function M.turn_header_line(th, cols, now, clock, precise)
	local elapsed = math.max(0, (now or 0) - th.at)
	local span = (precise and elapsed < 60) and string.format("%.1fs", elapsed) or M.span(elapsed)
	local raw = spin(clock) .. " turn " .. span
	if th.folded or cols < M.box_min then
		raw = fold_marks[th.folded] .. raw
	end
	local phase = clock * 0.45
	local title
	if th.gradient and not th.focus then
		title = paint_gradient(raw, th.gradient, 3, cols, bold, phase)
	else
		title = (th.focus and "\27[7m" or bold) .. th.colour .. raw .. reset
	end
	if cols < M.box_min then
		return title .. reset
	end
	return box_top(th.colour, title, "", cols, th.folded, th.gradient, phase)
end

--- Renders every line of the active turn box (top, framed body rows, bottom)
--- with the same animated gradient phase so the whole box sweeps in unison.
function M.turn_box_lines(th, cols, now, clock, precise)
	local lines = { M.turn_header_line(th, cols, now, clock, precise) }
	if th.folded or cols < M.box_min then
		return lines
	end
	local phase = clock * 0.45
	local left_t = 1 - math.abs((0 - phase) % 2 - 1)
	local right_t = 1 - math.abs((1 - phase) % 2 - 1)
	local left_c = th.gradient and gradient_at(th.gradient, left_t) or th.colour
	local right_c = th.gradient and gradient_at(th.gradient, right_t) or th.colour
	for _, inner in ipairs(th.body or {}) do
		lines[#lines + 1] = left_c .. "│ " .. reset .. inner .. right_c .. " │" .. reset
	end
	if th.gradient then
		lines[#lines + 1] = left_c .. "╰" .. paint_rule("─", cols - 2, th.gradient, 2, cols, phase) .. right_c .. "╯" .. reset
	else
		lines[#lines + 1] = th.colour .. "╰" .. string.rep("─", cols - 2) .. "╯" .. reset
	end
	return lines
end

local function time_left(seconds)
	local m = math.max(1, math.ceil(seconds / 60))
	if m >= 1440 then
		return string.format("%dd%dh", math.floor(m / 1440), math.floor(m % 1440 / 60))
	elseif m >= 60 then
		return string.format("%dh%dm", math.floor(m / 60), m % 60)
	end
	return m .. "m"
end

local function duration(ms)
	local m = math.floor(ms / 60000)
	if m >= 60 then
		return string.format("%dh %02dm", math.floor(m / 60), m % 60)
	end
	return m .. "m"
end

--- The questions at the end of Claude's last reply, while the user hasn't
--- answered it.
function M.reply_questions(state)
	local last = state.last_text
	if not last or last.seq < state.last_prompt then
		return {}
	end
	local out = {}
	for line in each_line(last.text .. "\n") do
		local q = line:gsub("^%s*[-*>%d.)]*%s*", ""):gsub("%*%*", ""):gsub("`", "")
		if q:match("%?%s*$") then
			out[#out + 1] = q
		end
	end
	return out
end

local status_marks = { completed = green .. "✓" .. reset, in_progress = yellow .. "▸" .. reset }

--- Whether Claude is working on a prompt.
function M.running(state)
	return state.turn.at ~= nil and state.turn.ms == nil
end

--- The main box: model, effort, mode and requests; context; limits.
--- `status` is the session's, as agents/init.lua describes, or Claude Code's
--- saved status line input; without one, what the transcript recorded. A
--- limit window that has reset since it was saved counts as unused.
local function main_box(out, state, cols, o)
	local status = type(o.status) == "table" and o.status or nil
	if status and status.limits == nil then
		status = agents.claude.status(status)
	end
	-- The session's own status first; the transcript fills what it lacks.
	local recorded = state.status or {}
	status = status or recorded
	local limits = (status.limits and #status.limits > 0) and status.limits or recorded.limits or {}
	local who = o.agent_name or "Claude"
	local now = o.now
	local theme = theme_of(state)
	local running = M.running(state)
	local right = running and (theme.accent .. "● running" .. reset) or (dim .. "○ idle" .. reset)
	if state.code_mode then
		right = theme.clock .. "code" .. reset .. dim .. " · " .. reset .. right
	end
	local effort = state.effort or o.effort
	local label = o.model_label or M.model_name(state.model) or who
	if effort and type(label) == "string" then
		label = label:gsub("%s*%([%a]+%)%s*$", "")
	end
	section(out, cols, "Main", { colour = theme.accent, gradient = theme.gradient, title = label .. " · main", status = right }, function(n)
		local first_line = #out
		local title = state.title or o.session_name
		if title then
			out[#out + 1] = title
		end
		local branch = o.branch or (state.branch ~= "HEAD" and state.branch or nil)
		local worktree = o.worktree
		if branch or worktree then
			local left_git = branch and (theme.clock .. "⎇ " .. reset .. branch) or nil
			local right_git
			if worktree then
				local wt_label = worktree == branch
					and (o.repo and (o.repo .. " wt") or "worktree")
					or ((o.repo and (dim .. o.repo .. "/" .. reset) or "") .. worktree)
				right_git = gold .. "⑂ " .. reset .. wt_label
			end
			spread(out, left_git, right_git, n)
		end

		local meter_lines = {}
		local mode = state.mode or o.mode
		local e = efforts[tostring(effort or "")]
		local status_left = {}
		if e then
			status_left[#status_left + 1] = cells(e / 5, 5, theme.accent, "▮", "▯", theme.gradient) .. " " .. bold .. effort .. reset
		end
		if mode then
			status_left[#status_left + 1] = dim .. mode .. reset
		end
		local status_right = {}
		if state.requests > 0 then
			status_right[#status_right + 1] = dim .. state.requests .. " req" .. reset
		end
		if state.claude_ms > 0 then
			status_right[#status_right + 1] = dim .. duration(state.claude_ms) .. reset
		end
		spread(
			meter_lines,
			#status_left > 0 and table.concat(status_left, dim .. " · " .. reset) or nil,
			#status_right > 0 and table.concat(status_right, dim .. " · " .. reset) or nil,
			n
		)

		local window = tonumber(status.window) or tonumber(recorded.window)
		local ctx = state.context
		local ctx_left, ctx_right
		if ctx and window and window > 0 then
			local percent = ctx / window * 100
			ctx_left = dim .. "ctx " .. reset .. cells(percent / 100, 8, level_colour(percent)) .. " " .. bold .. math.floor(percent + 0.5) .. "%" .. reset
			ctx_right = dim .. M.tokens(ctx) .. "/" .. M.tokens(window) .. reset
		elseif ctx then
			ctx_left = dim .. "ctx " .. reset .. M.tokens(ctx)
		end
		if state.compactions > 0 then
			local comp = dim .. "⟲ " .. state.compactions .. reset
			ctx_right = ctx_right and (ctx_right .. "  " .. comp) or comp
		end
		spread(meter_lines, ctx_left, ctx_right, n)

		local limit_strs = {}
		for _, limit in ipairs(limits) do
			if tonumber(limit.used) then
				local left = limit.resets_at and limit.resets_at - now or nil
				local used = (left and left <= 0) and 0 or limit.used
				limit_strs[#limit_strs + 1] = dim .. limit.label .. " " .. reset .. cells(used / 100, 5, level_colour(used))
					.. " " .. math.floor(used + 0.5) .. "%"
					.. ((left and left > 0) and (dim .. " ↻" .. time_left(left) .. reset) or "")
			end
		end
		if #limit_strs == 2 then
			spread(meter_lines, limit_strs[1], limit_strs[2], n)
		elseif #limit_strs > 0 then
			flow(meter_lines, limit_strs, n)
		end

		if #out > first_line and #meter_lines > 0 then
			out[#out + 1] = ""
		end
		add(out, meter_lines)
		if #out == first_line then
			out[#out + 1] = dim .. "Nothing from " .. who .. " yet." .. reset
		end
	end)
end

--- The advisor's consults on a timeline from the first prompt to now: the
--- agent's own (♦) and its subagents' and team members' (◇).
local function advisor_box(out, state, cols, o)
	local consults, by_subs = {}, 0
	for _, c in ipairs(state.consults) do
		consults[#consults + 1] = c
	end
	for _, a in ipairs(o.agents or {}) do
		-- A subagent that stopped mid-consult isn't consulting any more.
		local live = M.agent_running(a, o.now)
		for _, c in ipairs(a.consults or {}) do
			consults[#consults + 1] = { at = c.at, done = c.done or (not live and (a.last or c.at)) or nil, sub = true }
			by_subs = by_subs + 1
		end
	end
	if #consults == 0 then
		return
	end
	table.sort(consults, function(x, y)
		return (x.at or 0) < (y.at or 0)
	end)
	local last = consults[#consults]
	local open = false
	for _, c in ipairs(consults) do
		open = open or c.done == nil
	end
	section(out, cols, "Advisor", { colour = purple, title = "ADVISOR · " .. (open and "consulting" or "on call"), right = "consults " .. #consults }, function(n)
		local from = state.first_prompt_at or (state.prompts[1] and M.epoch(state.prompts[1].at)) or consults[1].at or o.now
		local span = math.max(1, o.now - from)
		local marks = {}
		for _, c in ipairs(consults) do
			if c.at then
				local i = math.max(1, math.min(n, math.floor((c.at - from) / span * (n - 1)) + 1))
				-- The agent's own consult wins a shared cell.
				marks[i] = marks[i] == "own" and "own" or (c.sub and "sub" or "own")
			end
		end
		local line = {}
		for i = 1, n do
			if marks[i] then
				line[i] = marks[i] == "own" and (purple .. "♦" .. reset) or (dim .. purple .. "◇" .. reset)
			elseif marks[i - 1] and marks[i + 1] then
				line[i] = " "
			elseif marks[i + 1] then
				line[i] = dim .. purple .. "╴" .. reset
			elseif marks[i - 1] then
				line[i] = dim .. purple .. "╶" .. reset
			else
				line[i] = dim .. purple .. "─" .. reset
			end
		end
		out[#out + 1] = table.concat(line)
		local facts = {}
		if last.at then
			facts[#facts + 1] = open and ("consulting " .. M.span(o.now - last.at)) or ("last " .. M.span(o.now - (last.done or last.at)) .. " ago")
		end
		if last.done and last.at then
			facts[#facts + 1] = "took " .. M.span(last.done - last.at)
		end
		if by_subs > 0 then
			facts[#facts + 1] = by_subs .. " by subagents"
		end
		out[#out + 1] = table.concat(facts, dim .. " · " .. reset)
	end)
end

local verdict_colours = { allowed = mint, classifier = aqua, you = blue, denied = red }
local verdict_marks = { allowed = "✓", classifier = "✓", you = "✓", denied = "✗" }

--- The gate: a cell for each latest permission check, the totals, and the
--- families, each opening its last 5 checks. `o.gate` is the family open.
local function gate_box(out, state, cols, o)
	local gate = state.gate
	if gate.total == 0 then
		return
	end
	section(out, cols, "Gate", { colour = mint, title = "GATE · permissions", right = gate.total .. " checks" }, function(n)
		local from = math.max(1, #gate.checks - n * 2 + 1)
		local row = {}
		for i = from, #gate.checks do
			local c = gate.checks[i]
			local cell = c.verdict == "denied" and "✗" or "⣿"
			row[#row + 1] = (c.sub and dim or "") .. verdict_colours[c.verdict] .. cell .. reset
			if #row == n then
				out[#out + 1] = table.concat(row)
				row = {}
			end
		end
		if #row > 0 then
			out[#out + 1] = table.concat(row)
		end
		local v = gate.verdicts
		flow(out, {
			mint .. "■" .. reset .. " " .. v.allowed .. " allowed",
			aqua .. "■" .. reset .. " " .. v.classifier .. " classifier",
			v.you > 0 and (blue .. "■" .. reset .. " " .. v.you .. " you") or nil,
			(v.denied > 0 and red or dim) .. "✗" .. reset .. " " .. v.denied .. " denied",
		}, n)
		local parts, ranges, column = {}, {}, 1
		for _, f in ipairs({ { "f", "file" }, { "s", "shell" }, { "o", "other" } }) do
			local text = f[1] .. ": " .. f[2] .. " " .. gate.families[f[2]]
			local shown = o.gate == f[2] and ("\27[7m" .. text .. reset) or text
			parts[#parts + 1] = shown
			ranges[#ranges + 1] = { from = column, to = column + M.width(text) - 1, action = { kind = "gate", family = f[2] } }
			column = column + M.width(text) + 2
		end
		out[#out + 1] = table.concat(parts, "  ")
		out.actions[#out] = { ranges = ranges }
		if o.gate then
			local shown = 0
			for i = #gate.checks, 1, -1 do
				local c = gate.checks[i]
				if c.family == o.gate then
					out[#out + 1] = verdict_colours[c.verdict] .. verdict_marks[c.verdict] .. reset .. " " .. c.tool
						.. (c.target ~= "" and (" " .. dim .. c.target .. reset) or "")
					shown = shown + 1
					if shown == 5 then
						break
					end
				end
			end
		end
	end)
end

--- Whether a subagent runs: it isn't finished, and, as one of a team never
--- gets the finished mark, its transcript changed in the last 5 minutes.
function M.agent_running(a, now)
	return not a.finished and not (a.last and now - a.last > 300)
end

--- The rows of a list, oldest first, that its box shows: every live one, and
--- the latest past ones up to 5 rows in all. Returns their indexes.
local function latest_rows(list, live)
	local room = 5
	for _, x in ipairs(list) do
		room = room - (live(x) and 1 or 0)
	end
	local out = {}
	for i = #list, 1, -1 do
		if live(list[i]) then
			out[#out + 1] = i
		elseif room > 0 then
			room = room - 1
			out[#out + 1] = i
		end
	end
	return out
end

--- Whether a list has something to show: a live row, or one from the last 24
--- hours. `at` gives a row's latest time.
local function fresh(list, live, at, now)
	for _, x in ipairs(list) do
		if live(x) or now - (at(x) or 0) <= 86400 then
			return true
		end
	end
	return false
end

local plan_marks = { done = mint .. "✓", waiting = grey .. "○" }

--- The plan the session runs or just finished (from plan.lua's view): its
--- progress, review phase and tasks. No box without one.
local function plan_box(out, state, cols, o)
	local view = o.plan
	if not view then
		return
	end
	local theme = theme_of(state)
	local status = view.state == "done" and (mint .. "✓ done" .. reset)
		or view.state == "running" and (theme.accent .. "● running" .. reset)
		or (dim .. "paused" .. reset)
	section(out, cols, "Plan", { colour = theme.accent, gradient = theme.gradient, title = "PLAN", status = status }, function(n)
		out[#out + 1] = M.clip(bold .. view.name .. reset, n)
		if view.total > 0 then
			local count = bold .. view.done .. "/" .. view.total .. reset
			local w = math.max(3, math.min(20, n - M.width(count) - 1))
			flow(out, { cells(view.done / view.total, w, theme.accent, nil, nil, theme.gradient) .. " " .. count, view.phase and (dim .. view.phase .. reset) }, n)
		end
		local rows, done, waiting = plans.shown(view.tasks)
		for _, t in ipairs(rows) do
			local mark = t.state == "running" and (theme.accent .. "●") or plan_marks[t.state]
			local text = t.id .. " " .. t.title
			out[#out + 1] = M.clip(mark .. reset .. " " .. (t.state == "done" and (dim .. text .. reset) or text), n)
		end
		local rest = {}
		if waiting > 0 then
			rest[#rest + 1] = "+" .. waiting .. " waiting"
		end
		if done > 0 then
			rest[#rest + 1] = "+" .. done .. " done"
		end
		if #rest > 0 then
			out[#out + 1] = dim .. table.concat(rest, " · ") .. reset
		end
	end)
end

--- The subagents as swimlanes on one time axis, the running ones and the
--- latest past ones up to 5, newest first.
--- A running one has a pulsing ● and its lane in lavender. A click on a lane
--- opens its type, context, steps, last tool calls and answer.
local function agents_box(out, state, cols, o)
	local agents = o.agents or {}
	local function is_live(a)
		return M.agent_running(a, o.now)
	end
	if not fresh(agents, is_live, function(a)
		return a.last or a.start or o.now
	end, o.now) then
		return
	end
	local running = 0
	local from, to = math.huge, 0
	local rows = latest_rows(agents, is_live)
	for _, i in ipairs(rows) do
		local a = agents[i]
		if a.start then
			from = math.min(from, a.start)
			to = math.max(to, M.agent_running(a, o.now) and o.now or (a.last or a.start))
		end
	end
	for _, a in ipairs(agents) do
		if M.agent_running(a, o.now) then
			running = running + 1
		end
	end
	local agent_c = theme_of(state).agent
	section(out, cols, "Agents", { colour = agent_c, title = "AGENTS · " .. running .. " running", right = #agents .. " total" }, function(n)
		local label_w = math.max(8, math.floor(n * 0.4))
		local time_w = 7
		local bar_w = n - label_w - time_w - 2
		for _, i in ipairs(rows) do
			local a = agents[i]
			local pulse = math.floor(o.now) % 2 == 0 and (bold .. agent_c .. "●") or (agent_c .. "●")
			local live = M.agent_running(a, o.now)
			local mark = a.finished and (mint .. "✓" .. reset) or live and (pulse .. reset) or (dim .. "○" .. reset)
			local lane = live and agent_c or a.finished and dim .. mint or dim
			local label = pad(mark .. " " .. i .. ": " .. (a.description or a.type or "agent"), label_w)
			local stop = live and o.now or (a.last or a.start)
			local took = a.start and M.clock(stop - a.start) or ""
			local bar = ""
			if bar_w >= 4 then
				local cells_on = {}
				local span = math.max(1, to - from)
				local s = a.start and math.floor((a.start - from) / span * (bar_w - 1)) + 1 or 1
				local e = a.start and math.max(s, math.floor((stop - from) / span * (bar_w - 1)) + 1) or 0
				for c = 1, bar_w do
					cells_on[c] = (c >= s and c <= e) and (lane .. (live and "━" or "─") .. reset) or (dim .. "·" .. reset)
				end
				bar = " " .. table.concat(cells_on)
			end
			out[#out + 1] = label .. bar .. " " .. string.rep(" ", time_w - M.width(took)) .. took
			out.actions[#out] = { kind = "agent", id = a.id }
			if o.open_agents and o.open_agents[a.id] then
				flow(out, {
					dim .. (a.type or "agent") .. reset,
					a.context and (dim .. "ctx " .. M.tokens(a.context) .. reset),
					dim .. (a.steps or 0) .. " steps" .. reset,
				}, n)
				for t = math.max(1, #(a.tools or {}) - 2), #(a.tools or {}) do
					out[#out + 1] = "  " .. agent_c .. "›" .. reset .. " " .. a.tools[t]
				end
				if a.answer then
					add(out, M.wrap(a.answer, n, "  " .. dim, "  " .. dim, 2))
				end
			end
		end
	end)
end

--- Delegated Hub runs of this pane, newest first: the running ones and the
--- latest past ones up to 5, each with its agent, task, mode and time; a click
--- opens its status, controls and the start of its answer. → is a oneshot run,
--- ⇄ an interactive one. No box with none.
local function hub_box(out, state, cols, o)
	local runs = o.hub_runs or {}
	local function is_live(h)
		return h.run.status == "running"
	end
	if not fresh(runs, is_live, function(h)
		return h.run.finished or h.run.started or o.now
	end, o.now) then
		return
	end
	local running = 0
	for _, h in ipairs(runs) do
		if h.run.status == "running" then
			running = running + 1
		end
	end
	section(out, cols, "Hub", { colour = lavender, title = "HUB · " .. running .. " running", right = #runs .. " total" }, function(n)
		for _, i in ipairs(latest_rows(runs, is_live)) do
			local h = runs[i]
			local r = h.run
			local agent_c = (M.themes[r.agent] and M.themes[r.agent].accent) or lavender
			local live = r.status == "running"
			local mark = r.status == "done" and (mint .. "✓")
				or (r.status == "failed" or r.status == "timeout") and (red .. "✗")
				or r.status == "stopped" and (dim .. "■")
				or ((math.floor(o.now) % 2 == 0 and bold or "") .. agent_c .. "●")
			local took = r.started and M.clock((live and o.now or (r.finished or r.started)) - r.started) or ""
			local mode = r.mode == "partner" and "∞" or r.mode == "interactive" and "⇄" or "→"
			if r.layer_state == "docked" then
				mode = mode .. "⧉"
			end
			local head = mark .. reset .. " " .. i .. ": " .. dim .. mode .. reset .. " " .. agent_c .. "[" .. r.agent .. "]" .. reset .. " "
			local room = n - M.width(head) - M.width(took) - 1
			local task = (r.task or "") ~= "" and M.mask(r.task):gsub("%s+", " ") or (r.mode == "partner" and "partner" or "interactive")
			out[#out + 1] = pad(head .. M.clip(task, math.max(1, room)), n - M.width(took) - 1) .. " " .. took
			out.actions[#out] = { kind = "hub_row", id = r.id }
			if o.open_hub and o.open_hub[r.id] then
				local float = r.layer_state == "closed" and "float closed"
					or r.layer_state == "docked" and "docked"
					or r.layer_state == "normal" and "float open"
					or "float minimized"
				out[#out + 1] = "  " .. dim .. (r.status or "running") .. " · " .. float .. reset
				local btns, ranges, col = {}, {}, 3
				local function add_btn(text, colour, action)
					if #btns > 0 then
						col = col + 2
					end
					local w = M.width(text)
					btns[#btns + 1] = colour .. text .. reset
					ranges[#ranges + 1] = { from = col, to = col + w - 1, action = action }
					col = col + w
				end
				if r.layer_state ~= "closed" then
					add_btn("[Open]", agent_c, { kind = "hub_open", id = r.id })
					add_btn("[Stop]", red, { kind = "hub_stop", id = r.id })
					if live and (r.mode == "partner" or r.mode == "interactive") then
						if r.layer_state == "docked" then
							add_btn("[Float]", teal, { kind = "hub_float", id = r.id })
						else
							add_btn("[Dock]", teal, { kind = "hub_dock", id = r.id })
						end
					end
				end
				if h.has_output then
					add_btn("[View output]", teal, { kind = "hub_view", id = r.id, path = r.result_file })
				end
				if #btns > 0 then
					out[#out + 1] = "  " .. table.concat(btns, "  ")
					out.actions[#out] = { ranges = ranges }
				end
				if h.answer then
					add(out, M.wrap(h.answer, n, "  " .. dim, "  " .. dim, 2))
				end
			end
		end
	end)
end

--- Claude's background tasks that run right now, newest first, as Claude
--- Code's own list shows them; no box with none. Shells are green and monitors blue.
local function processes_box(out, state, cols, o)
	local procs = o.processes or {}
	if #procs == 0 then
		return
	end
	section(out, cols, "Processes", { colour = teal, title = "PROCESSES · " .. #procs .. " running" }, function(n)
		for _, p in ipairs(procs) do
			local took = M.clock(p.age)
			local colour = p.kind == "monitor" and blue or mint
			local mark = (math.floor(o.now) % 2 == 0 and bold or "") .. colour .. "●" .. reset .. " "
			local tag = "  " .. colour .. p.kind .. reset
			local room = n - M.width(took) - 1 - M.width(tag) - 2
			out[#out + 1] = pad(mark .. M.clip(p.name, math.max(1, room)) .. tag, n - M.width(took) - 1) .. " " .. took
		end
	end)
end

--- Questions waiting for an answer, then open tasks; no box with none.
local function open_box(out, state, cols)
	local items = {}
	for id in pairs(state.waiting) do
		local tool = state.tools[id]
		if tool.name == "AskUserQuestion" then
			for _, q in ipairs(tool.input.questions or {}) do
				items[#items + 1] = { "?", q.question }
			end
		else
			items[#items + 1] = { "?", "Plan awaiting approval: " .. M.plan_title(tool.input.plan) }
		end
	end
	for _, q in ipairs(M.reply_questions(state)) do
		items[#items + 1] = { "?", q }
	end
	local tasks = {}
	for _, id in ipairs(state.task_order) do
		tasks[#tasks + 1] = state.tasks[id]
	end
	for _, t in ipairs(state.todos or {}) do
		tasks[#tasks + 1] = { text = t.content or t.subject or "", status = t.status }
	end
	for _, t in ipairs(tasks) do
		if t.status ~= "completed" and t.status ~= "deleted" then
			items[#items + 1] = { status_marks[t.status] or "○", t.text }
		end
	end
	if #items == 0 then
		return
	end
	section(out, cols, "Open", { colour = gold, title = "OPEN", right = tostring(#items) }, function(n)
		for _, item in ipairs(items) do
			local mark = item[1] == "?" and (yellow .. "? " .. reset) or (item[1] .. " ")
			add(out, M.wrap(item[2], n, mark, "  "))
		end
	end)
end

--- The running turn, or the last one: how long, the agents it started, edits,
--- and errors; then tests and failed commands, each opening
--- its list.
local function receipt_box(out, state, cols, o)
	local turn = state.turn
	if not turn.at and #state.tests == 0 and #state.failures == 0 then
		return
	end
	local theme = theme_of(state)
	local running = M.running(state)
	local title
	if running then
		title = theme.accent .. spin(o.clock or o.now) .. " turn " .. M.span(o.now - turn.at) .. reset
	elseif turn.ms then
		title = (turn.stopped and (dim .. "○") or (mint .. "✓")) .. reset .. bold .. " last turn " .. M.span(turn.ms / 1000)
	else
		title = "turns"
	end
	local body_padded = {}
	local head, bottom = section(out, cols, "Receipt", { colour = theme.accent, gradient = theme.gradient, title = title, right = "" }, function(n)
		local first = #out + 1
		if turn.at then
			local function count(k, one)
				return k .. " " .. one .. (k == 1 and "" or "s")
			end
			flow(out, {
				count(turn.agents, "agent"),
				count(turn.edits, "edit"),
				(turn.errors > 0 and red or "") .. count(turn.errors, "error") .. reset,
			}, n)
		end
		local passed, failed = 0, 0
		for _, t in ipairs(state.tests) do
			if t.ok then
				passed = passed + 1
			else
				failed = failed + 1
			end
		end
		local tests = "tests " .. #state.tests .. (#state.tests > 0 and (" " .. green .. "✓" .. passed .. reset .. " " .. (failed > 0 and red or dim) .. "✗" .. failed .. reset) or "")
		local fails = "failed commands " .. #state.failures
		local tw = M.width(tests)
		out[#out + 1] = (o.show == "tests" and ("\27[7m" .. tests .. reset) or tests) .. "  " .. (o.show == "failed" and ("\27[7m" .. fails .. reset) or fails)
		out.actions[#out] = { ranges = {
			{ from = 1, to = tw, action = { kind = "show", what = "tests" } },
			{ from = tw + 3, to = tw + 2 + M.width(fails), action = { kind = "show", what = "failed" } },
		} }
		if o.show == "tests" then
			for i = #state.tests, math.max(1, #state.tests - 7), -1 do
				local t = state.tests[i]
				out[#out + 1] = (t.ok and (green .. "✓ ") or (red .. "✗ ")) .. reset .. M.mask(t.command)
			end
		elseif o.show == "failed" then
			for i = #state.failures, math.max(1, #state.failures - 7), -1 do
				local f = state.failures[i]
				out[#out + 1] = red .. "✗ " .. reset .. M.mask(f.command)
				out[#out + 1] = "  " .. dim .. M.mask(f.error) .. reset
			end
		end
		if running and cols >= M.box_min then
			for i = first, #out do
				body_padded[#body_padded + 1] = pad(out[i], n)
			end
		end
	end)
	if running then
		local th = {
			line = head,
			bottom = bottom,
			at = turn.at,
			colour = theme.accent,
			gradient = theme.gradient,
			folded = out.folded.Receipt == true,
			focus = out.focus == "Receipt",
			body = body_padded,
		}
		local animated = M.turn_box_lines(th, cols, o.now, o.clock or o.now, o.precise)
		for i, l in ipairs(animated) do
			out[head + i - 1] = l
		end
		out.turn_header = th
	end
end

--- Everything on the Session tab. opts: status (the status line's saved input),
--- now, folded, focus, agents, gate (the family open), open_agents, show
--- ("tests" or "failed"), rows (the tab's height, which the log fills),
--- processes (from M.processes), plan (from plan.lua's view), members (from
--- M.members), selected (the shown member's block), tab_name, workspace (its
--- rex-flow id) and chat (from M.read_chat, with ws and paused).
--- `ticking` is true while a clock runs.
local week_days = { "Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat" }
local month_names = { "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec" }

--- The time, "18:04", and the date, "Sun · 22 Nov 2026", written out here,
--- as this runtime's os.date gives day names in lower case.
function M.date_time(now)
	local t = os.date("*t", now)
	return string.format("%02d:%02d", t.hour, t.min), string.format("%s · %d %s %d", week_days[t.wday], t.day, month_names[t.month], t.year)
end

--- One line of text an agent sent, without escape sequences or control
--- characters, so it can't restyle the screen or move the cursor.
local function plain(s)
	s = tostring(s or "")
		:gsub("\27%][^\7\27]*\7", "")
		:gsub("\27%][^\27]*\27\\", "")
		:gsub("\27%[[%d:;<=>?]*[ -/]*[@-~]", "")
		:gsub("\27[@-_]", "")
		:gsub("\194[\128-\159]", "")
		:gsub("[%z\1-\31\127]+", " ")
	return (s:gsub("^%s+", ""):gsub("%s+$", ""))
end

--- A member's state, as MEMBERS and the header's counts show it.
local function member_state(m)
	return m.blocked and "needs you" or m.working and "working" or "idle"
end

--- How many members are in each state, as "1 needs you · 2 working".
local function member_counts(members)
	local n = {}
	for _, m in ipairs(members or {}) do
		local s = member_state(m)
		n[s] = (n[s] or 0) + 1
	end
	local parts = {}
	for _, s in ipairs({ { "needs you", red }, { "working", blue }, { "idle", grey } }) do
		if n[s[1]] then
			parts[#parts + 1] = s[2] .. n[s[1]] .. " " .. s[1] .. reset
		end
	end
	return table.concat(parts, dim .. " · " .. reset)
end

--- A member's role symbols: ∞ for a Hub partner, ⇄ for another Hub run, and
--- ⧉ for a Hub run docked in the tab's split.
local function role_marks(m)
	local mark = m.role == "partner" and "∞" or (m.hub or m.role == "hub") and "⇄" or nil
	if m.hub and not m.float then
		mark = (mark or "") .. "⧉"
	end
	return mark
end

--- The tab's agents, one row each: a dot in the agent's colour, its chat
--- name (else its agent's), model, role symbols, state, title and context;
--- ▸ marks the one shown. A click on a row pins that member.
local function members_box(out, cols, o)
	local members = o.members or {}
	if #members <= 1 then
		return
	end
	section(out, cols, "Members", { colour = aqua, title = "MEMBERS", right = tostring(#members) }, function(n)
		for _, m in ipairs(members) do
			local theme = M.themes[m.agent] or M.themes.claude
			local mark = m.block_id == o.selected and (bold .. "▸ ") or "  "
			local state = member_state(m)
			local state_c = m.blocked and red or m.working and theme.accent or dim
			local marks = role_marks(m)
			local hub = marks and (lavender .. " " .. marks .. reset) or ""
			local model = m.model and (dim .. " · " .. plain(m.model) .. reset) or ""
			local head = mark .. reset .. theme.accent .. "● " .. reset .. bold .. plain(m.chat_name or m.name or m.label or m.agent) .. reset
				.. model .. hub .. "  " .. state_c .. state .. reset
			local used = tonumber(m.used)
			local right = used and (level_colour(used) .. math.floor(used + 0.5) .. "%" .. reset) or ""
			local room = n - M.width(right) - 1
			local title = m.title and plain(m.title) or ""
			local line = head
			if title ~= "" and room - M.width(head) > 4 then
				line = head .. "  " .. M.clip(title, room - M.width(head) - 2)
			end
			out[#out + 1] = pad(line, room) .. " " .. right
			out.actions[#out] = { kind = "member", id = m.block_id }
		end
	end)
end

--- The chat's messages in thread order: a thread's messages together, the
--- thread with the newest message last. Rows are { m, reply, root }: a reply
--- is a message in a thread another message started, and root that message
--- when it's in `messages`.
function M.chat_rows(messages)
	local groups, order = {}, {}
	for i, m in ipairs(messages) do
		local key = m.thread or m.id
		local g = groups[key]
		if not g then
			g = {}
			groups[key] = g
			order[#order + 1] = key
		end
		g[#g + 1] = m
		g.last = i
	end
	table.sort(order, function(a, b)
		return groups[a].last < groups[b].last
	end)
	local rows = {}
	for _, key in ipairs(order) do
		local g = groups[key]
		local root = g[1].id == key and g[1] or nil
		for _, m in ipairs(g) do
			rows[#rows + 1] = { m = m, reply = m.id ~= key, root = root }
		end
	end
	return rows
end

local kind_colours = { task = gold, discussion = lavender, reply = teal, note = grey }

local function recipients(to)
	if type(to) ~= "table" then
		return plain(to or "all")
	end
	local names = {}
	for _, n in ipairs(to) do
		names[#names + 1] = plain(n)
	end
	return table.concat(names, ", ")
end

--- The workspace's chat (o.chat: ws, messages, paused, waiting): the latest
--- rows that fit, replies under their thread (whose first message stays on
--- top), `waiting` by a message not yet pushed to all its recipients, and
--- `delivery paused` while the rex-flow watcher is down. A click on a row
--- opens the Dashboard on this workspace. `lead` draws the Log/Chat switch.
local function chat_box(out, cols, o, lead)
	local chat = o.chat
	local rows = M.chat_rows(chat.messages or {})
	local frame = cols >= M.box_min and 4 or 3
	local fit = math.max(3, (o.rows or 24) - #out - frame)
	local open = { kind = "dashboard", ws = chat.ws }
	local opts = { colour = teal, title = "CHAT", right = #rows > fit and ("+" .. (#rows - fit) .. " earlier") or nil }
	if chat.paused then
		opts.status = yellow .. "delivery paused" .. reset
	end
	section(out, cols, "Chat", opts, function(n)
		lead(n)
		local function row(m, reply)
			local head
			if reply then
				head = dim .. "  ↳ " .. reset .. bold .. plain(m.from) .. reset
			else
				head = (kind_colours[m.kind] or grey) .. "● " .. reset .. bold .. plain(m.from) .. reset
					.. dim .. " → " .. recipients(m.to) .. reset
			end
			local time = tonumber(m.ts) and os.date("%H:%M", tonumber(m.ts)) or ""
			if chat.waiting and chat.waiting[m.id] then
				time = "waiting " .. time
			end
			local room = n - M.width(time) - 1
			-- Only the start of a long message can show.
			local text = tostring(m.text or "")
			if #text > 1000 then
				-- The cut may end inside a character.
				text = text:sub(1, 1000):gsub("[\192-\255][\128-\191]*$", "")
			end
			text = M.mask(plain(text))
			local line = head
			if text ~= "" and room - M.width(head) > 4 then
				line = head .. "  " .. M.clip(text, room - M.width(head) - 2)
			end
			out[#out + 1] = pad(line, room) .. " " .. dim .. time .. reset
			out.actions[#out] = open
		end
		local from = math.max(1, #rows - fit + 1)
		-- Only when the thread goes on below: its last reply alone stays itself.
		if rows[from].reply and rows[from].root and rows[from + 1] and rows[from + 1].root == rows[from].root then
			row(rows[from].root, false)
			from = from + 1
		end
		for i = from, #rows do
			row(rows[i].m, rows[i].reply)
		end
	end)
end

--- The top of the Session tab: the clock, the tab's name, its workspace and
--- its members' counts, then MEMBERS and CHAT. Without a tab name the date
--- stands in.
local function session_head(out, state, cols, o)
	local time, date = M.date_time(o.now)
	local theme = theme_of(state)
	local name = o.tab_name and (bold .. plain(o.tab_name) .. reset) or (grey .. date .. reset)
	if o.workspace then
		name = name .. dim .. " · " .. plain(o.workspace) .. reset
	end
	local left = theme.clock .. "◷ " .. reset .. bold .. time .. reset .. "  " .. name
	local counts = member_counts(o.members)
	spread(out, left, counts ~= "" and counts or nil, cols)
	members_box(out, cols, o)
end

--- The log, or the chat when it has messages, in one box with a switch
--- between them: a click on a name or `c` switches.
local function feed_box(out, state, cols, o)
	local chat = o.chat
	if not (chat and #(chat.messages or {}) > 0) then
		return log_box(out, state, cols, o)
	end
	local show_chat = o.feed == "chat" or #state.log == 0
	local function lead()
		local parts, ranges, col = {}, {}, 1
		for _, f in ipairs({ { "log", "Log " .. #state.log }, { "chat", "Chat " .. #chat.messages } }) do
			local on = (f[1] == "chat") == show_chat
			parts[#parts + 1] = (on and (bold .. "\27[4m") or dim) .. f[2] .. reset
			ranges[#ranges + 1] = { from = col, to = col + M.width(f[2]) - 1, action = { kind = "feed", feed = f[1] } }
			col = col + M.width(f[2]) + 3
		end
		out[#out + 1] = table.concat(parts, dim .. " · " .. reset) .. dim .. "   c switches" .. reset
		out.actions[#out] = { ranges = ranges }
	end
	if show_chat then
		chat_box(out, cols, o, lead)
	else
		log_box(out, state, cols, o, lead)
	end
end

function M.info_lines(state, cols, opts)
	local o = opts or {}
	o.now = o.now or os.time()
	local out = new_lines(o.folded, o.focus)
	session_head(out, state, cols, o)
	-- While a long transcript is first read, what doesn't come from it shows.
	if o.reading then
		out[#out + 1] = ""
		out[#out + 1] = dim .. "Reading " .. (o.agent_name or "the agent") .. "'s session… " .. math.floor(o.reading * 100) .. "%" .. reset
		feed_box(out, { log = {} }, cols, o)
		return out
	end
	main_box(out, state, cols, o)
	advisor_box(out, state, cols, o)
	gate_box(out, state, cols, o)
	plan_box(out, state, cols, o)
	agents_box(out, state, cols, o)
	hub_box(out, state, cols, o)
	processes_box(out, state, cols, o)
	open_box(out, state, cols)
	receipt_box(out, state, cols, o)
	feed_box(out, state, cols, o)
	local running = M.running(state)
	local other = #(o.processes or {}) > 0
	for _, a in ipairs(o.agents or {}) do
		other = other or M.agent_running(a, o.now)
	end
	for _, h in ipairs(o.hub_runs or {}) do
		other = other or h.run.status == "running"
	end
	out.fast = running
	out.other_ticking = other
	out.ticking = running or other
	return out
end

-- Last Turn ------------------------------------------------------------------

--- The Last Turn scope, from the hunks in the transcript.
function M.turn_data(state, root)
	local rows, added, removed = {}, 0, 0
	for _, path in ipairs(state.turn.order) do
		local f = state.turn.files[path]
		rows[#rows + 1] = { path = short_path(path, root), mark = f.created and "A" or f.deleted and "D" or "M", diff = "patch", absolute = path }
		added, removed = added + f.added, removed + f.removed
	end
	return {
		groups = #rows > 0 and { { title = "Changed", rows = rows } } or {},
		added = added,
		removed = removed,
		note = "No edits since your last prompt.",
	}
end

--- A file's hunks from this turn, as the text of a patch that names it `shown`.
function M.turn_patch(state, path, shown)
	-- Without the first line, delta takes a/ and b/ for two names, as a rename.
	local out = { "diff --git a/" .. shown .. " b/" .. shown, "--- a/" .. shown, "+++ b/" .. shown }
	for _, hunk in ipairs(state.turn.files[path].hunks) do
		out[#out + 1] = string.format("@@ -%d,%d +%d,%d @@", hunk.oldStart or 0, hunk.oldLines or 0, hunk.newStart or 0, hunk.newLines or 0)
		for _, line in ipairs(type(hunk.lines) == "table" and hunk.lines or {}) do
			out[#out + 1] = tostring(line)
		end
	end
	return table.concat(out, "\n") .. "\n"
end

--- The rows left for a tab's lines, under the tab bar, its blank row and any
--- pinned lines.
function M.page(rows, pinned)
	return math.max(1, rows - 2 - (pinned or 0))
end

--- The whole screen: the tab bar, a blank row, any pinned lines, then the tab's
--- lines from `scroll` on. Also returns the tab bar's columns.
--- Lines stop a column short of the edge, where erasing the rest of a full
--- line would also erase its last character.
function M.frame(tabs, active, lines, scroll, cols, rows, opts)
	opts = opts or {}
	cols = cols - 1
	local pinned = opts.pinned or {}
	local page = M.page(rows, #pinned + (opts.footer and 1 or 0))
	local last = math.min(#lines, scroll + page)
	local position = #lines > page and string.format("%d–%d of %d", scroll + 1, last, #lines) or nil
	local bar, ranges = M.tab_bar(tabs, active, cols, position, opts.badges, opts.gear)
	local out = { bar, "" }
	for _, line in ipairs(pinned) do
		out[#out + 1] = M.clip(line, cols)
	end
	for i = scroll + 1, last do
		out[#out + 1] = M.clip(lines[i], cols)
	end
	if opts.footer then
		while #out < rows - 1 do
			out[#out + 1] = ""
		end
		out[#out + 1] = M.clip(opts.footer, cols)
	end
	return "\27[H" .. table.concat(out, "\27[K\r\n") .. "\27[K\27[J", ranges
end

--- What a click at a 1-based column and row does, or nil. `layout` has the tab
--- bar's columns (`tabs`), and from the tab's view `hits`, `pinned` (a count),
--- `actions` and `scroll`.
function M.hit(layout, x, y)
	local function in_ranges(ranges)
		for _, r in ipairs(ranges or {}) do
			if x >= r.from and x <= r.to then
				return r.action
			end
		end
	end
	if y == 1 then
		return in_ranges(layout.tabs)
	elseif y == 2 then
		return nil
	elseif y <= 2 + layout.pinned then
		return in_ranges(layout.hits[y - 2])
	end
	local action = layout.actions[y - 2 - layout.pinned + layout.scroll]
	if action and action.ranges then
		return in_ranges(action.ranges)
	end
	return action
end

--- The window that holds a block, from a session view.
function M.window_of(view, block_id)
	for _, w in ipairs(view.windows or {}) do
		for _, l in ipairs(w.layers or {}) do
			for _, b in ipairs(l.blocks or {}) do
				if b.block_id == block_id then
					return w
				end
			end
		end
	end
end

function M.float_closed(view, block_id)
	return M.window_of(view, block_id) == nil
end

--- Whether a block's tab is the one in front.
function M.is_active(view, block_id)
	local window = M.window_of(view, block_id)
	return window ~= nil and window.window_id == view.active_window_id
end

local diff_label, view_label = "Diff: ", "View: "

--- The floats an earlier diff or Rex View left in a window; one replaces the
--- other.
function M.old_diffs(window)
	local found = {}
	for _, l in ipairs(window.layers or {}) do
		if l.kind ~= "tiled" then
			for _, b in ipairs(l.blocks or {}) do
				local label = b.label or ""
				if label:sub(1, #diff_label) == diff_label or label:sub(1, #view_label) == view_label then
					found[#found + 1] = l.layer_id
					break
				end
			end
		end
	end
	return found
end

-- Gathering -----------------------------------------------------------------

local function exec(argv)
	local ok, r = pcall(rex.exec, argv, { timeout = 5 })
	return ok and r or nil
end

--- The process ID of the agent in a pane's `process` call, whichever agent it is.
function M.agent_pid(process)
	local _, _, pid = agents.in_process(process)
	return pid
end
M.claude_pid = M.agent_pid
M.project_dir = agents.claude.project_dir
M.transcript = agents.claude.transcript

local panel = {
	session_id = agents.session_of(os.getenv("REX_BLOCK")),
	block_id = os.getenv("REX_BLOCK"),
	claude = rex.args and rex.args.claude,
	window = rex.args and rex.args.window,
	--- The tab's agents (M.members), and the one clicked to stay shown.
	members = {},
	pinned = nil,
	root = rex.args and rex.args.cwd or os.getenv("PWD"),
	tab = "Session",
	--- Tab name -> the first line shown.
	scroll = {},
	cols = 80,
	rows = 24,
	--- Section name -> true when folded, shared by all panes through settings.
	folded = settings.folded(settings_dir),
	--- Tab name -> the highlighted section's name.
	focus = {},
	--- The gate family whose last checks Session shows, if any.
	gate_open = nil,
	--- Subagent ID -> true when its lane is open on Session.
	open_agents = {},
	open_hub = {},
	--- Log exploration burst ID -> true when expanded on Session.
	open_logs = {},
	--- Whether this sidecar's tab is the session's active window.
	visible = true,
	--- "tests" or "failed" when the receipt shows that list.
	show = nil,
	--- The tab's last built view; cleared by anything that changes it.
	cache = nil,
	state = M.new_state(),
	--- Transcript path -> parsed state of each member read so far, so going
	--- back to an agent doesn't read its whole transcript again.
	states = {},
}

--- The name of the agent beside the panel.
local function agent_name()
	return panel.agent and panel.agent.name or "Claude"
end

-- Background work -----------------------------------------------------------
-- git and gh run as tasks, coroutines the main loop steps between key reads,
-- so the pane keeps taking keys while they run. A task must never yield inside
-- pcall: this runtime crashes on it.

local tasks = {}

--- Starts `fn` as a task, unless one named `name` is still running. Its
--- coroutine is made when it is first stepped: Rex cancels a coroutine once
--- the coroutine that made it ends, and a task can spawn another.
local function spawn(name, fn)
	if tasks[name] then
		return false
	end
	tasks[name] = fn
	return true
end

--- Runs a command: in a task, without blocking, polling it each time the task
--- is stepped and stopping it after `limit` seconds, 5 by default; elsewhere,
--- as exec does.
local function run(argv, limit)
	if not coroutine.running() then
		return exec(argv)
	end
	local h = rex.exec.start(argv, {})
	if not h then
		return nil
	end
	local deadline = os.clock() + (limit or 5)
	while true do
		local r = h:wait(0)
		if r then
			return r
		end
		if os.clock() > deadline then
			pcall(h.kill, h)
			return nil
		end
		coroutine.yield("wait")
	end
end

--- Steps every task: one waiting on a command once, and one working for up to
--- `budget` seconds (4 ms while animating at 60 Hz, 20 ms otherwise). Returns
--- true and a table of ended task names when any finished.
local function step_tasks(budget)
	local ended, names = false, {}
	local limit = budget or 0.02
	local start = os.clock()
	-- A task can spawn another, and pairs() must not meet keys added under it.
	local running = {}
	for name, co in pairs(tasks) do
		running[#running + 1] = { name = name, co = co }
	end
	for _, task in ipairs(running) do
		local name, co = task.name, task.co
		if tasks[name] == co then
			if type(co) == "function" then
				co = coroutine.create(co)
				tasks[name] = co
			end
			repeat
				local ok, why = coroutine.resume(co)
				if not ok then
					panel.notice = tostring(why)
				end
			until coroutine.status(co) == "dead" or why == "wait" or os.clock() - start > limit
			if coroutine.status(co) == "dead" then
				tasks[name] = nil
				ended = true
				names[name] = true
			end
		end
	end
	return ended, names
end

M.spawn, M.run, M.step_tasks = spawn, run, step_tasks

-- The adapters' lookups (ps, sqlite3, ls) don't block key reads either.
agents.util.exec = function(argv)
	return run(argv)
end

--- Parses `git rev-parse --path-format=absolute --show-toplevel --git-dir --git-common-dir --abbrev-ref HEAD`.
function M.parse_git_info(text)
	local lines = {}
	for line in each_line(tostring(text or "") .. "\n") do
		lines[#lines + 1] = line:gsub("%s+$", "")
	end
	local root, git_dir, common_dir, branch = lines[1], lines[2], lines[3], lines[4]
	if not (root and root ~= "") then
		return nil
	end
	local worktree, repo
	if git_dir and common_dir and git_dir ~= "" and common_dir ~= "" and git_dir ~= common_dir then
		worktree = root:match("[^/]+$") or root
		repo = (common_dir:gsub("/%.git/?$", "")):match("[^/]+$")
	end
	return {
		root = root,
		git_dir = (git_dir and git_dir ~= "") and git_dir or nil,
		branch = (branch and branch ~= "") and branch or nil,
		worktree = worktree,
		repo = repo,
	}
end

--- Reads the current branch directly from `<git_dir>/HEAD` without spawning git.
--- Returns the branch name on a symbolic ref, or nil when detached/unreadable.
local function read_head_branch(git_dir)
	local f = git_dir and io.open(git_dir .. "/HEAD", "rb")
	if not f then
		return nil
	end
	local line = f:read("*l")
	f:close()
	return line and line:match("^ref:%s*refs/heads/(.+)$") or nil
end

--- Keeps the pane pointed at the agent's repository, branch and worktree.
local function follow(cwd)
	local target = cwd or panel.root
	if not target then
		return
	end
	local now = os.clock()
	if target == panel.cwd then
		if panel.git_dir then
			local branch = read_head_branch(panel.git_dir)
			if branch then
				panel.branch = branch
				return
			end
		elseif panel.git_checked and now - panel.git_checked < 30 then
			return
		end
	end
	panel.cwd = target
	panel.git_checked = now
	local r = run({ "git", "-C", target, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir", "--abbrev-ref", "HEAD" })
	local info = r and r.ok and M.parse_git_info(r.stdout) or nil
	local root = info and info.root or target
	panel.git_dir = info and info.git_dir or nil
	panel.branch = info and info.branch or nil
	panel.worktree = info and info.worktree or nil
	panel.repo = info and info.repo or nil
	panel.root = root
end

--- The session's subagents, as its agent lists them, oldest first. A
--- finished one is read no more.
--- This pane's delegated Hub runs, oldest first, in `state.hub_list`.
--- Each keeps what was read of its output in `state.hub`, by run id.
local function read_hub_runs(state)
	if not (hub_core and panel.claude) then
		return
	end
	local cache, list = state.hub or {}, {}
	local kept = {}
	for _, r in ipairs(hub_core.list_runs(nil, { parent_block_id = panel.claude })) do
		local h = cache[r.id] or {}
		kept[r.id] = h
		-- A run docked in a split has left its float; rex-flow works that out
		-- live and doesn't save it.
		-- A float closed without the wrapper recording it (the agent was killed
		-- with it) shows as stopped; the run's file is rex-flow's to change.
		if r.status == "running" and r.child_block_id and panel.tiled_ids and panel.tiled_ids[r.child_block_id] then
			r.layer_state = "docked"
		elseif r.status == "running" and r.layer_id and panel.layer_ids and not panel.layer_ids[r.layer_id]
			and os.time() - (r.started or 0) > 5 then
			r.status, r.layer_state = "stopped", "closed"
		end
		h.run = r
		if r.status ~= "running" and r.result_file and h.has_output == nil then
			-- The start of the answer, for the preview.
			local f = io.open(r.result_file, "r")
			h.has_output = f ~= nil
			if f then
				local raw = f:read(600) or ""
				-- Only a cut read can end inside a character.
				if #raw == 600 then
					raw = raw:gsub("[\192-\255][\128-\191]*$", "")
				end
				local text = hub_core.strip_ansi(raw):gsub("^%s+", "")
				f:close()
				h.answer = text ~= "" and M.mask(text) or nil
			end
		end
		list[#list + 1] = h
	end
	state.hub, state.hub_list = kept, list
end
M.read_hub_runs = read_hub_runs

--- The plan on show, in `state.plan_view`.
local function read_plan(state)
	local plan = state.plan
	if not plan then
		state.plan_view = nil
		return
	end
	local now = os.time()
	state.plan_view = plans.view(plan, {
		root = panel.root,
		agents = state.agent_list,
		live = function(a)
			return M.agent_running(a, now)
		end,
		-- A task notice wakes Claude without a new turn.
		working = (M.running(state) and (plan.last or 0) >= state.turn.at)
			or (panel.sess and panel.sess.working and now - (plan.last or 0) <= plans.recent),
		now = now,
	})
end
M.read_plan = read_plan

local function read_agents(state, sess, moved)
	state.agents = state.agents or {}
	local now = os.time()
	local done, active = {}, false
	for id, a in pairs(state.agents) do
		if a.finished then
			-- A team member can get more work, so it's read again.
			done[id] = not a.teammate or nil
		else
			active = true
		end
	end
	if state.agent_list and not moved and not active and not M.running(state) and not (sess and sess.working)
		and state.agents_checked and now - state.agents_checked < 10 then
		return
	end
	state.agents_checked = now
	local status = state.subagent_status or {}
	for _, sub in ipairs(sess.agent.subagents(sess, now, done)) do
		local a = state.agents[sub.id]
		if not a then
			a = M.new_agent(sub.id, sess.agent.id)
			state.agents[sub.id] = a
		end
		a.teammate = sub.teammate
		-- Claude marks a finished subagent; a Codex parent's rollout says when
		-- its subagent finished, or got more work.
		local finished = sub.finished == true or status[sub.id] == "completed" or status[sub.id] == "interrupted"
		-- A pruned one that got more work is read again from the start.
		if a.pruned and not finished then
			a = M.new_agent(sub.id, sess.agent.id)
			a.teammate = sub.teammate
			state.agents[sub.id] = a
		end
		if sub.teammate then
			-- Done once it has reported to the lead and nothing came after, or it has
			-- been quiet for 5 minutes since.
			if sub.transcript then
				M.read_agent(a, sub.transcript, state.gate)
			end
			local reported = state.teammate_report and state.teammate_report[sub.teammate]
			local last = a.last or 0
			finished = reported ~= nil and (reported >= last - 1 or now - last > 300)
			a.finished = false
		end
		if a.finished and not finished then
			a.finished = false
		end
		if not a.finished then
			a.type = sub.type
			a.description = sub.description or (state.agy_roles and state.agy_roles[sub.id]) or nil
			if sub.transcript then
				M.read_agent(a, sub.transcript, state.gate)
			end
			a.finished = finished
			if finished then
				a.calls = {}
			end
		end
	end
	local list, finished_list = {}, {}
	for _, a in pairs(state.agents) do
		if not a.pruned then
			list[#list + 1] = a
			if a.finished and not a.teammate then
				finished_list[#finished_list + 1] = a
			end
		end
	end
	if #finished_list > 20 then
		table.sort(finished_list, function(x, y)
			return (x.last or x.start or 0) > (y.last or y.start or 0)
		end)
		local prune_set = {}
		for i = 21, #finished_list do
			local old = finished_list[i]
			prune_set[old.id] = true
			state.agents[old.id] = { id = old.id, finished = true, pruned = true }
		end
		local kept = {}
		for _, a in ipairs(list) do
			if not prune_set[a.id] then
				kept[#kept + 1] = a
			end
		end
		list = kept
	end
	table.sort(list, function(x, y)
		return (x.start or 0) < (y.start or 0)
	end)
	state.agent_list = list
end
M.read_agents = read_agents

--- Compact fingerprint of everything gather() changes on Session, so an unchanged
--- background poll skips rebuilding and redrawing the screen.
local function gather_sig()
	local st = panel.state
	local folded = {}
	for k in pairs(panel.folded or {}) do
		folded[#folded + 1] = k
	end
	table.sort(folded)
	local agent_sig = {}
	for _, a in ipairs(st.agent_list or {}) do
		agent_sig[#agent_sig + 1] = a.id .. ":" .. (a.steps or 0) .. ":" .. tostring(a.finished)
	end
	for _, h in ipairs(st.hub_list or {}) do
		agent_sig[#agent_sig + 1] = h.run.id .. ":" .. tostring(h.run.status) .. ":" .. tostring(h.run.layer_state)
	end
	local member_sig = {}
	for _, m in ipairs(panel.members or {}) do
		member_sig[#member_sig + 1] = table.concat({ tostring(m.block_id), tostring(m.model), tostring(m.working), tostring(m.blocked), tostring(m.title), tostring(m.used),
			tostring(m.float), tostring(m.chat_name), tostring(m.role) }, ":")
	end
	local waiting_sig = {}
	for _, m in ipairs(panel.chat and panel.chat.messages or {}) do
		if panel.chat.waiting and panel.chat.waiting[m.id] then
			waiting_sig[#waiting_sig + 1] = m.id
		end
	end
	local lim_sig = {}
	for _, l in ipairs((panel.status and panel.status.limits) or {}) do
		lim_sig[#lim_sig + 1] = tostring(l.label) .. "=" .. tostring(l.used) .. ":" .. tostring(l.resets_at)
	end
	return table.concat({
		tostring(st.path),
		tostring(st.offset),
		tostring(st.seq),
		tostring(panel.branch),
		tostring(panel.worktree),
		tostring(panel.repo),
		tostring(panel.sess and panel.sess.name),
		tostring(panel.sess and panel.sess.model_label),
		tostring(panel.sess and panel.sess.effort),
		tostring(panel.sess and panel.sess.mode),
		tostring(st.code_mode),
		plans.signature(st.plan_view),
		tostring(panel.sess and panel.sess.working),
		tostring(panel.status and panel.status.window),
		tostring(#(panel.processes or {})),
		table.concat(folded, ","),
		table.concat(agent_sig, ","),
		table.concat(member_sig, ","),
		tostring(panel.claude),
		tostring(panel.pinned),
		tostring(panel.tab_name),
		tostring(panel.ws),
		tostring(panel.chat and panel.chat.offset),
		tostring(panel.chat and panel.chat.paused),
		table.concat(waiting_sig, ","),
		table.concat(lim_sig, ","),
		tostring(panel.cols) .. "x" .. tostring(panel.rows),
	}, "\0")
end

--- Checks whether this pane lives in the session's active tab (`session.view`).
local function check_visible()
	if not (panel.session_id and panel.block_id) then
		return true
	end
	local view, err = rex.call("session.view", { session_id = panel.session_id })
	if err ~= nil or type(view) ~= "table" or not view.active_window_id then
		panel.layer_ids, panel.tiled_ids = nil, nil
		return true
	end
	panel.view = view
	-- The session's floats, for Hub runs whose float is gone, and its tiled
	-- panes, for docked ones.
	panel.layer_ids, panel.tiled_ids = {}, {}
	for _, w in ipairs(view.windows or {}) do
		for _, layer in ipairs(w.layers or {}) do
			panel.layer_ids[layer.layer_id or ""] = true
			for _, b in ipairs(layer.kind == "tiled" and layer.blocks or {}) do
				panel.tiled_ids[b.block_id or ""] = true
			end
		end
	end
	for _, w in ipairs(view.windows or {}) do
		for _, layer in ipairs(w.layers or {}) do
			for _, b in ipairs(layer.blocks or {}) do
				if b.block_id == panel.block_id then
					return w.window_id == view.active_window_id
				end
			end
		end
	end
	return true
end

--- Panes a sidecar never counts as agents, whatever runs in them.
local function helper_pane(label)
	label = label or ""
	return label == "Crabs" or label == "Agent Dashboard" or settings.is_sidecar(label)
		or label:sub(1, #diff_label) == diff_label or label:sub(1, #view_label) == view_label
end

--- The tab's agents: every pane in tab `window_id` of `view` that runs one,
--- the tiled ones first and then the floats (Hub runs among them), other than
--- the sidecar `self`. Each has the adapter's light state: agent, model,
--- working or idle, title and context; `session_of` is agents.session.
function M.members(view, window_id, self, process_of, session_of)
	local window = settings.window(view, window_id)
	local tiled, floats = {}, {}
	for _, l in ipairs(window and window.layers or {}) do
		local list = l.kind == "tiled" and tiled or floats
		for _, b in ipairs(l.blocks or {}) do
			if b.block_id ~= self and (b.creator_name == nil or b.creator_name == terminal) and not helper_pane(b.label) then
				local process = process_of(b.block_id, b.label)
				if agents.in_process(process) then
					local adapter, sess = session_of(process, b.block_id)
					local status = sess and sess.status or {}
					list[#list + 1] = {
						block_id = b.block_id,
						label = b.label,
						float = l.kind ~= "tiled",
						hub = (b.label or ""):sub(1, 5) == "Hub: ",
						process = process,
						adapter = adapter,
						sess = sess,
						agent = adapter.id,
						name = adapter.name,
						model = sess and sess.model and (ui.model_name(sess.model_label or sess.model) or sess.model) or nil,
						working = sess and sess.working or false,
						title = sess and sess.name or nil,
						used = tonumber(status.used),
						cwd = sess and sess.cwd or nil,
					}
				end
			end
		end
	end
	for _, m in ipairs(floats) do
		tiled[#tiled + 1] = m
	end
	return tiled
end

--- The member the panel shows: the pinned one, else the focused one, else the
--- last one shown, else the first; each only while it's still a member.
function M.select(members, focused, last, pinned)
	local by = {}
	for _, m in ipairs(members) do
		by[m.block_id] = m
	end
	return by[pinned] or by[focused] or by[last] or members[1]
end

--- The most of a long chat log the first read takes, and the messages kept.
local chat_tail, chat_keep = 65536, 200

--- Reads the chat log at `path` on from `c.offset` into `c.messages`. A line
--- still being written waits for the next read, a bad one is skipped, and a
--- log that shrank or is gone starts over.
function M.read_chat(c, path)
	local f = io.open(path, "rb")
	if not f then
		c.offset, c.messages = 0, {}
		return
	end
	local size = f:seek("end")
	if size < c.offset then
		c.offset, c.messages = 0, {}
	end
	local from = c.offset
	if from == 0 and size > chat_tail then
		from = size - chat_tail
	end
	f:seek("set", from)
	local text = f:read(size - from) or ""
	f:close()
	local stop = text:match(".*\n()")
	if not stop then
		return
	end
	text = text:sub(1, stop - 1)
	if from > c.offset then
		-- The tail read can start mid-line.
		text = text:gsub("^[^\n]*\n", "")
	end
	c.offset = from + stop - 1
	for line in text:gmatch("([^\n]*)\n") do
		local ok, m = pcall(rex.json.decode, line)
		if ok and type(m) == "table" and tostring(m.id):match("^m%d+$") then
			c.messages[#c.messages + 1] = m
		end
	end
	if #c.messages > chat_keep then
		local kept = {}
		for i = #c.messages - chat_keep + 1, #c.messages do
			kept[#kept + 1] = c.messages[i]
		end
		c.messages = kept
	end
end

--- The tab's workspace, its members' chat names and roles, and its chat, from
--- rex-flow's state: none without rex-flow or before its watcher saw the tab.
local function read_flow()
	local flow = M.flow
	if not flow then
		panel.ws, panel.chat = nil, nil
		return
	end
	local fdir = flow.ws.state_dir()
	local state = flow.ws.load(fdir .. "/workspaces.json")
	local id, ws = flow.ws.workspace_of(state, panel.window)
	for _, m in ipairs(panel.members) do
		local c = ws and ws.members and ws.members[m.block_id]
		m.chat_name, m.role = c and c.name, c and c.role
	end
	panel.ws = id
	if not id then
		panel.chat = nil
		return
	end
	if not (panel.chat and panel.chat.ws == id) then
		panel.chat = { ws = id, offset = 0, messages = {} }
	end
	M.read_chat(panel.chat, flow.chat.path(fdir, id))
	panel.chat.paused = flow.push.delivery_paused(fdir, os.time())
	local acks = flow.push.load_acks(flow.chat.acks_path(fdir, id))
	panel.chat.waiting = flow.push.waiting(panel.chat.messages, flow.ws.members(state, id), acks)
end

--- The parsed transcripts worth keeping: the shown one and those of agents
--- still in the tab.
function M.keep_states(states, members, path, state)
	local kept = {}
	for _, m in ipairs(members or {}) do
		local p = m.sess and m.sess.transcript
		if p then
			kept[p] = states[p]
		end
	end
	kept[path] = state
	return kept
end

local function gather()
	local was_visible = panel.visible
	panel.visible = check_visible()
	if not panel.visible and panel.gathered then
		if was_visible then
			panel.cache = nil
			panel.states = {}
			if collectgarbage then
				collectgarbage("collect")
			end
		end
		panel.gather_changed = false
		return
	end
	local before = gather_sig()
	local size = rex.block.call(terminal, "size", { session_id = panel.session_id, block_id = panel.block_id })
	if size and size.columns and (size.columns ~= panel.cols or size.rows ~= panel.rows) then
		panel.cols, panel.rows = size.columns, size.rows
		panel.clear_screen = true
	end

	local function process_of(id)
		return rex.block.call(terminal, "process", { session_id = panel.session_id, block_id = id })
	end
	local shown = panel.claude
	local process, adapter, sess
	if panel.window then
		panel.members = M.members(panel.view, panel.window, panel.block_id, function(id, label)
			local p = process_of(id)
			return agents.is_hub(label) and agents.hub_process(p, run) or p
		end, function(p, id)
			return agents.session(p, panel.session_id, id)
		end)
		local window = settings.window(panel.view, panel.window)
		panel.tab_name = window and settings.tab_name(window, panel.root)
		for _, m in ipairs(panel.members) do
			local status = rex.block.call(terminal, "program_status", { session_id = panel.session_id, block_id = m.block_id })
			local root, raised = agents.util.root_status(status and status.records)
			local record = raised or root
			m.blocked = record ~= nil and record.state == "blocked"
			if record and record.state then
				m.working = record.state == "working"
			end
		end
		read_flow()
		local chosen = M.select(panel.members, window and window.focused_block_id, panel.claude, panel.pinned)
		-- With no agent found, for one poll or while it restarts, the last
		-- one stays on show.
		if chosen then
			if chosen.block_id ~= panel.pinned then
				panel.pinned = nil
			end
			panel.claude = chosen.block_id
			process, adapter, sess = chosen.process, chosen.adapter, chosen.sess
		end
	else
		process = panel.claude and process_of(panel.claude)
		adapter, sess = agents.session(process, panel.session_id, panel.claude)
	end
	if panel.claude ~= shown and not (sess and sess.transcript) then
		panel.state, panel.status, panel.processes = M.new_state(adapter and adapter.id), nil, {}
	end
	panel.agent = adapter or panel.agent
	panel.sess = sess
	local pid = sess and sess.pid or M.agent_pid(process)
	local path, cwd = sess and sess.transcript, sess and sess.cwd
	panel.claude_pid = pid
	follow(cwd)

	panel.folded = settings.folded(settings_dir)

	if path then
		-- A transcript is read into a state of its own, shown once it's read.
		local state = panel.state
		if path ~= state.path then
			state = panel.states[path]
			if not state then
				state = M.new_state(adapter.id)
				state.path = path
			end
			panel.open_logs = {}
		end
		local prev_offset = state.offset
		if state.offset == 0 then
			local f = io.open(path, "rb")
			local size = f and f:seek("end") or 0
			if f then
				f:close()
			end
			if size > 1048576 then
				panel.reading = { state = state, size = size }
			end
		end
		if M.read_new(state, path) == "reset" then
			state = M.new_state(adapter.id)
			state.path = path
			M.read_new(state, path)
		end
		panel.reading = nil
		panel.state = state
		panel.status = sess.status
		panel.states = M.keep_states(panel.states, panel.members, path, state)
		read_agents(state, sess, state.offset ~= prev_offset)
		-- Read on every poll: run files change without the transcript.
		read_hub_runs(state)
		read_plan(state)
		-- `ps` runs while the screen keeps drawing, so the list is swapped in
		-- whole: a draw in between would otherwise find it empty.
		if not (pid and next(state.tasks_bg) ~= nil) then
			panel.processes = {}
		else
			local ps = run({ "/bin/ps", "-axo", "pid=,ppid=,etime=,comm=" })
			-- The tasks come from the transcript, as Claude Code lists them, each
			-- with a live shell of Claude's.
			if ps and ps.ok then
				local now = os.time()
				local live = M.processes(pid, ps.stdout, state.monitors, now)
				local kept, procs = {}, {}
				for _, t in ipairs(M.running_tasks(state, now, live)) do
					kept[t.id] = true
					if not t.hub then
						procs[#procs + 1] = { name = t.name, kind = t.monitor and "monitor" or "shell", age = t.at and (now - t.at) or 0 }
					end
				end
				panel.processes = procs
				-- Prune stale background tasks whose shell already exited (e.g. after restart)
				-- so we don't keep spawning `/bin/ps` every 2 seconds forever.
				for id, t in pairs(state.tasks_bg) do
					if not kept[id] and ((t.expires and now > t.expires) or (t.at and now - t.at > 15)) then
						state.tasks_bg[id] = nil
					end
				end
			end
		end
	end

	local first = not panel.gathered
	panel.gathered = true
	panel.gather_changed = first or (not was_visible and panel.visible) or gather_sig() ~= before
end

--- Whether the tab's focus moved to another agent than the one on show.
--- Gather runs every 2 seconds, too slow to follow focus by itself.
local function focus_moved()
	if not (panel.window and panel.session_id) or panel.pinned or #(panel.members or {}) < 2 then
		return false
	end
	local view = rex.call("session.view", { session_id = panel.session_id })
	local window = type(view) == "table" and settings.window(view, panel.window)
	local id = window and window.focused_block_id
	if id == nil or id == panel.claude then
		return false
	end
	for _, m in ipairs(panel.members or {}) do
		if m.block_id == id then
			return true
		end
	end
	return false
end
M.focus_moved = focus_moved

--- Shows member `id` whichever pane has focus; nil goes back to following
--- the focus.
local function pin(id)
	panel.pinned = id
	panel.cache = nil
	spawn("gather", gather)
end
M.gather, M.pin = gather, pin

-- Tab plugins ---------------------------------------------------------------
-- Each Lua file in tabs/ and in ~/.config/rex/sidecar-tabs adds a tab; see the
-- README.

--- Tab name -> { tab = the table its file returned, due = when its next
--- refresh starts }.
local plugins = {}
M.plugins = plugins

--- Every tab after Session, in the order added.
M.tab_names = {}

local function has_tab(name)
	for _, tab in ipairs(M.tab_names) do
		if tab == name then
			return true
		end
	end
	return name == "Session"
end

--- Puts the tabs to show in M.tabs in the saved order, followed by any new
--- tabs in the order added. Session is placed first when the saved order doesn't
--- name it, and is always shown. A tab with `hidden` set is hidden until the
--- saved order names it. A hidden open tab gives way to Session.
local function arrange()
	local saved, hidden = settings.tabs(settings_dir)
	hidden.Session = nil
	local has_saved_session = false
	for _, name in ipairs(saved) do
		if name == "Session" then
			has_saved_session = true
			break
		end
	end
	local initial = has_saved_session and saved or { "Session" }
	local sources = has_saved_session and { saved, M.tab_names } or { initial, saved, M.tab_names }
	local order, listed = {}, {}
	for i, list in ipairs(sources) do
		for _, name in ipairs(list) do
			if not listed[name] and has_tab(name) then
				listed[name] = true
				order[#order + 1] = name
				if i == #sources and name ~= "Session" and plugins[name].tab.hidden then
					hidden[name] = true
				end
			end
		end
	end
	local tabs = {}
	for _, name in ipairs(order) do
		if not hidden[name] then
			tabs[#tabs + 1] = name
		end
	end
	local changed = not panel.tab_order or table.concat(order, "\0") ~= table.concat(panel.tab_order, "\0")
		or table.concat(tabs, "\0") ~= table.concat(M.tabs, "\0")
	panel.tab_order, panel.hidden_tabs, M.tabs = order, hidden, tabs
	if hidden[panel.tab] then
		panel.tab = "Session"
		changed = true
	end
	if changed then
		panel.cache = nil
	end
end

--- Loads each Lua file in `path` as a tab, added after the others in file
--- name order. A file gets this module as its argument. A file that fails to
--- load gets a tab, named after the file, that shows the error.
function M.load_plugins(path)
	local r = exec({ "/bin/ls", path })
	local files = {}
	for file in (r and r.ok and r.stdout or ""):gmatch("[^\n]+") do
		if file:match("%.lua$") then
			files[#files + 1] = file
		end
	end
	table.sort(files)
	for _, file in ipairs(files) do
		local ok, tab = pcall(function()
			return assert(loadfile(path .. file))(M)
		end)
		if ok and not (type(tab) == "table" and type(tab.name) == "string" and not has_tab(tab.name)) then
			ok, tab = false, file .. " must return a table with a tab name not yet in use."
		end
		if not ok then
			local message = tostring(tab)
			tab = {
				name = file,
				view = function(cols)
					return { lines = M.wrap(message, cols, red, red) }
				end,
			}
		end
		plugins[tab.name] = { tab = tab, due = 0 }
		M.tab_names[#M.tab_names + 1] = tab.name
	end
	arrange()
end

--- Starts the refresh of each shown plugin tab that is due, as a task. Non-active
--- tabs refresh at most every 60 seconds so background git and IPC polls stay light.
local function refresh_plugins(now)
	for name, p in pairs(plugins) do
		if p.tab.refresh and not panel.hidden_tabs[name] and now >= p.due and spawn("tab " .. name, p.tab.refresh) then
			local interval = p.tab.interval or 60
			if name ~= panel.tab and interval < 60 then
				interval = 60
			end
			p.due = now + interval
		end
	end
end

--- A plugin tab's view. An error in the plugin's view shows in its place. A
--- view without pinned lines gets the pane's notice, such as an error in one
--- of the plugin's tasks.
local function plugin_view(tab)
	local cols = panel.cols - 1
	local ok, v = pcall(tab.view, cols)
	if not ok or type(v) ~= "table" then
		v = { lines = M.wrap(tostring(v), cols, red, red) }
	end
	local pinned = v.pinned or { panel.notice and (red .. panel.notice .. reset) }
	return { lines = v.lines or {}, pinned = pinned, footer = v.footer, hits = v.hits or {}, actions = v.actions or {}, sections = v.sections or {}, selected = v.selected, selected_last = v.selected_last }
end

--- The tab settings, in place of the open tab's view: every tab in its order,
--- shown or hidden, with clickable ↑ ↓ move buttons. `at` is the selected row.
local function tabs_view(cols, at)
	local lines, actions = {}, {}
	local order = panel.tab_order
	M.box(lines, actions, cols, grey, bold .. "Tabs" .. reset, "", function(n)
		for i, name in ipairs(order) do
			local is_session = name == "Session"
			local mark = panel.hidden_tabs[name] and (dim .. "○" .. reset) or (green .. "✓" .. reset)
			local left = (i == at and (cyan .. "› " .. reset) or "  ") .. mark .. " " .. name
				.. (is_session and (dim .. "  always shown" .. reset) or "")
			local up = i > 1 and (cyan .. "↑" .. reset) or " "
			local dn = i < #order and (cyan .. "↓" .. reset) or " "
			local left_w = math.max(4, n - 4)
			lines[#lines + 1] = pad(left, left_w) .. " " .. up .. " " .. dn
			local ranges = {
				{ from = 1, to = left_w, action = { kind = "show_tab", name = name, at = i } },
			}
			if i > 1 then
				ranges[#ranges + 1] = { from = left_w + 1, to = left_w + 2, action = { kind = "move_tab", at = i, step = -1 } }
			end
			if i < #order then
				ranges[#ranges + 1] = { from = left_w + 3, to = left_w + 4, action = { kind = "move_tab", at = i, step = 1 } }
			end
			actions[#lines] = { ranges = ranges }
		end
	end)
	lines[#lines + 1] = ""
	lines[#lines + 1] = dim .. "Space toggle · J/K · Shift+↑↓ · click ↑↓ move · Esc close" .. reset
	return { lines = lines, pinned = {}, hits = {}, actions = actions, sections = {}, selected = at + 1 }
end

--- Shows or hides a tab, and saves the choice. Session is always shown.
local function toggle_tab(name, at)
	if at then
		panel.arranging = at
	end
	if name and name ~= "Session" then
		panel.hidden_tabs[name] = not panel.hidden_tabs[name] or nil
		pcall(settings.set_tabs, settings_dir, panel.tab_order, panel.hidden_tabs)
		arrange()
	else
		panel.cache = nil
	end
end

--- Moves the tab at place `at` in the order one place, by `step`, and saves
--- the order.
local function move_tab(at, step)
	local order = panel.tab_order
	if order[at] and order[at + step] then
		order[at], order[at + step] = order[at + step], order[at]
		panel.arranging = at + step
		pcall(settings.set_tabs, settings_dir, order, panel.hidden_tabs)
		arrange()
	end
end

--- A key while the tab settings are open; true when it took the key.
local function tabs_key(k)
	local at = panel.arranging
	if k == "j" or k == "down" or k == "k" or k == "up" then
		local step = (k == "j" or k == "down") and 1 or -1
		panel.arranging = math.max(1, math.min(#panel.tab_order, at + step))
	elseif k == " " or k == "\r" or k == "\n" then
		toggle_tab(panel.tab_order[at])
	elseif k == "J" or k == "K" or k == "shift_down" or k == "shift_up" then
		move_tab(at, (k == "J" or k == "shift_down") and 1 or -1)
	elseif k == "escape" or k == "," then
		panel.arranging = nil
	else
		return false
	end
	return true
end

local epoch_base = os.time() - os.clock()

-- os.clock() is monotonic and stops while the Mac sleeps, so the epoch it
-- gives drifts behind the wall clock; re-anchor it when it does.
local function wall_now(clock)
	local now = epoch_base + clock
	if math.abs(now - os.time()) > 1.5 then
		epoch_base = os.time() - clock
		now = epoch_base + clock
	end
	return now
end
M.wall_now = wall_now

local function build(tab)
	if panel.arranging then
		return tabs_view(panel.cols - 1, panel.arranging)
	end
	if plugins[tab] then
		return plugin_view(plugins[tab].tab)
	end
	if not panel.gathered and not panel.reading then
		local lines = { dim .. "Reading the session…" .. reset }
		return { lines = lines, pinned = {}, hits = {}, actions = {}, sections = {} }
	end
	local lines
	if not panel.state.path and #panel.members == 0 and not panel.reading then
		lines = { dim .. "No " .. agent_name() .. " session found for this pane." .. reset }
	else
		local now_clock = os.clock()
		lines = M.info_lines(panel.reading and panel.reading.state or panel.state, panel.cols - 1, {
			status = panel.status,
			agent_name = agent_name(),
			session_name = panel.sess and panel.sess.name,
			model_label = panel.sess and panel.sess.model_label,
			effort = panel.sess and panel.sess.effort,
			mode = panel.sess and panel.sess.mode,
			branch = panel.branch,
			worktree = panel.worktree,
			repo = panel.repo,
			folded = panel.folded,
			focus = panel.focus.Session,
			agents = panel.state.agent_list,
			hub_runs = panel.state.hub_list,
			plan = panel.state.plan_view,
			open_hub = panel.open_hub,
			gate = panel.gate_open,
			open_agents = panel.open_agents,
			open_logs = panel.open_logs,
			show = panel.show,
			rows = M.page(panel.rows, 0),
			processes = panel.processes,
			members = panel.members,
			selected = panel.claude,
			tab_name = panel.tab_name,
			workspace = panel.ws,
			chat = panel.chat,
			feed = panel.feed,
			reading = panel.reading and math.min(1, panel.reading.state.offset / panel.reading.size),
			now = wall_now(now_clock),
			clock = now_clock,
			precise = true,
		})
	end
	return {
		lines = lines,
		pinned = {},
		hits = {},
		actions = lines.actions or {},
		sections = lines.sections or {},
		ticking = lines.ticking,
		other_ticking = lines.other_ticking,
		fast = lines.fast,
		turn_header = lines.turn_header,
	}
end

--- The tab's view, built again only after something cleared it.
local function current()
	local c = panel.cache
	if not (c and c.tab == panel.tab and c.cols == panel.cols and c.rows == panel.rows) then
		c = build(panel.tab)
		c.tab, c.cols, c.rows = panel.tab, panel.cols, panel.rows
		panel.cache = c
	end
	return c
end

local function sync_size()
	local size = panel.session_id and panel.block_id
		and rex.block.call(terminal, "size", { session_id = panel.session_id, block_id = panel.block_id })
	if size and size.columns and (size.columns ~= panel.cols or size.rows ~= panel.rows) then
		panel.cols, panel.rows = size.columns, size.rows
		panel.cache = nil
		panel.clear_screen = true
		return true
	end
	return false
end

local function draw()
	local c = current()
	local page = M.page(panel.rows, #c.pinned + (c.footer and 1 or 0))
	local s = panel.scroll[panel.tab] or 0
	if panel.reveal then
		panel.reveal = false
		if c.selected then
			s = math.max((c.selected_last or c.selected) - page, math.min(s, c.selected - 1))
		end
	end
	s = math.max(0, math.min(s, #c.lines - page))
	panel.scroll[panel.tab] = s
	local badges = {}
	for name, p in pairs(plugins) do
		if p.tab.badge then
			local ok, badge = pcall(p.tab.badge)
			badges[name] = ok and badge and tostring(badge) or nil
		end
	end
	local frame, ranges = M.frame(M.tabs, panel.tab, c.lines, s, panel.cols, panel.rows, {
		pinned = c.pinned,
		footer = c.footer,
		badges = badges,
		gear = { on = panel.arranging ~= nil },
	})
	panel.layout = { tabs = ranges, hits = c.hits, pinned = #c.pinned, actions = c.actions, scroll = s }
	local clear = panel.clear_screen and "\27[2J" or ""
	panel.clear_screen = nil
	io.write("\27[?2026h" .. clear .. frame .. "\27[?2026l")
	if io.stdout.flush then
		io.stdout:flush()
	end
end

local function badge_sig()
	local parts = {}
	for _, name in ipairs(M.tabs) do
		local p = plugins[name]
		if p and p.tab.badge then
			local ok, b = pcall(p.tab.badge)
			if ok and b then
				parts[#parts + 1] = name .. "=" .. tostring(b)
			end
		end
	end
	return table.concat(parts, "\0")
end

--- Patches the visible rows of the active turn box in place (~60 Hz) without
--- invalidating panel.cache or redrawing the rest of the screen.
local function patch_turn_header(now_clock)
	local c = panel.cache
	local th = c and c.turn_header
	if not th or panel.tab ~= "Session" or panel.arranging then
		return
	end
	local s = panel.scroll[panel.tab] or 0
	local pinned = #(c.pinned or {})
	local cols = panel.cols - 1
	local lines = M.turn_box_lines(th, cols, wall_now(now_clock), now_clock, true)
	local chunks = {}
	for i, line in ipairs(lines) do
		local idx = th.line + i - 1
		local row = 2 + pinned + (idx - s)
		if row >= 3 + pinned and row <= panel.rows and line ~= c.lines[idx] then
			c.lines[idx] = line
			chunks[#chunks + 1] = "\27[" .. row .. ";1H" .. line .. "\27[K"
		end
	end
	if #chunks == 0 then
		return
	end
	io.write("\27[?2026h" .. table.concat(chunks) .. "\27[?2026l")
	if io.stdout.flush then
		io.stdout:flush()
	end
end

local function scroll_by(n)
	panel.scroll[panel.tab] = math.max(0, (panel.scroll[panel.tab] or 0) + n)
end

local function set_tab(tab)
	panel.tab = tab
	panel.arranging = nil
	panel.cache = nil
	sync_size()
	if plugins[tab] and plugins[tab].tab.activate then
		plugins[tab].tab.activate()
	end
end

local function switch(step)
	for i, name in ipairs(M.tabs) do
		if name == panel.tab then
			set_tab(M.tabs[(i - 1 + step) % #M.tabs + 1])
			return
		end
	end
end

local function toggle_fold(name)
	local on = not panel.folded[name]
	panel.folded[name] = on or nil
	panel.cache = nil
	pcall(settings.set_folded, settings_dir, name, on)
end

--- Highlights the next or previous section heading and scrolls it into view.
local function next_section(step)
	local sections = current().sections or {}
	local at = 0
	for i, s in ipairs(sections) do
		if s.name == panel.focus[panel.tab] then
			at = i
		end
	end
	local target = sections[math.max(1, math.min(#sections, at + step))]
	if not target then
		return
	end
	panel.focus[panel.tab] = target.name
	local top = panel.scroll[panel.tab] or 0
	if target.line <= top or target.line > top + M.page(panel.rows) then
		panel.scroll[panel.tab] = target.line - 1
	end
	panel.cache = nil
end

local function fold_focused()
	for _, s in ipairs(current().sections or {}) do
		if s.name == panel.focus[panel.tab] then
			-- Enter on CHAT opens the Dashboard; a click on its title folds it.
			if s.name == "Chat" and panel.chat and not panel.folded.Chat then
				M.act({ kind = "dashboard", ws = panel.chat.ws })
				return
			end
			toggle_fold(s.name)
			return
		end
	end
	next_section(1)
end

--- Whether this pane has offered to install leaf.
local leaf_offered = false

--- Offers once per sidecar, unless declined for good, to install leaf, which
--- the float would use. The offer is a palette prompt, which only an action can
--- show, so it runs in the background through `rex do`.
local function offer_leaf()
	if leaf_offered or leaf.path(home) or not settings.leaf_ask(settings_dir) then
		return
	end
	leaf_offered = true
	local _, err = rex.exec.start({ rex_binary, "--autostart=false", "do", "rex_sidecar_leaf_install",
		"session_id=" .. panel.session_id, "block_id=" .. panel.block_id }, { detach = true, stdout = false, stderr = false })
	if err ~= nil then
		leaf_offered = false
	end
end

--- Opens a float over this pane's tab, replacing an earlier diff or Rex View.
--- Returns a message when it can't.
local function float_in(label, command, cwd)
	local attached, err = rex.call("session.attach", { session_id = panel.session_id })
	if err ~= nil then
		return tostring(err)
	end
	local window = M.window_of(attached.view, panel.block_id)
	if not window then
		return "This pane's tab wasn't found."
	end
	for _, id in ipairs(M.old_diffs(window)) do
		rex.call("session.close_layer", { session_id = panel.session_id, layer_id = id })
	end
	local created, opened = rex.call("session.new_layer", {
		session_id = panel.session_id,
		window_id = window.window_id,
		bounds = { 0.1, 0.075, 0.8, 0.85 },
		focus = true,
		layout = {
			block = {
				flavor = terminal .. ".shell",
				label = label,
				options = { command = command, cwd = cwd },
			},
		},
	})
	if opened ~= nil then
		return tostring(opened)
	end
	panel.float = created and created.block_ids and created.block_ids[1]
	-- This script's client owns the new block, and has no window to size it, so it
	-- stays 80x24 until the mouse moves over it. Rex.app takes over once released.
	-- With no IDs, this call would release every block in the session.
	if panel.float then
		rex.call("session.disown_block", { session_id = panel.session_id, block_ids = { panel.float } })
	end
	offer_leaf()
end

local function open_float(label, command, cwd)
	local failed = float_in(label, command, cwd)
	-- diff-view removes its patch file once read, so with no float it's left behind.
	if failed and command[1] == dir .. "diff-view" and command[2] == "patch" then
		os.remove(command[3])
	end
	return failed
end

--- Rex focuses whichever pane it picks when a float closes, so the pane takes
--- focus back. It doesn't if the user has moved to another tab, as focusing
--- would bring this one back to the front.
local function watch_float()
	local result = rex.call("session.view", { session_id = panel.session_id })
	local view = result and (result.view or result)
	if view and M.float_closed(view, panel.float) then
		panel.float = nil
		if M.is_active(view, panel.block_id) then
			rex.call("session.focus_block", { session_id = panel.session_id, block_id = panel.block_id })
		end
	end
end

--- Runs a Rex action, such as rex-flow's, in the background.
local function rex_do(name, ...)
	local argv = { rex_binary, "--autostart=false", "do", name, ... }
	spawn(name, function()
		run(argv, 5)
	end)
end

local function act(action)
	local plugin = plugins[panel.tab]
	if action.kind == "tab_settings" then
		panel.arranging, panel.cache = not panel.arranging and 1 or nil, nil
	elseif action.kind == "show_tab" then
		toggle_tab(action.name, action.at)
	elseif action.kind == "move_tab" then
		move_tab(action.at, action.step)
	elseif plugin and not panel.arranging and action.kind ~= "tab" and action.kind ~= "fold" then
		if plugin.tab.act then
			plugin.tab.act(action)
		end
		panel.cache = nil
	elseif action.kind == "tab" then
		set_tab(action.tab)
	elseif action.kind == "fold" then
		toggle_fold(action.name)
	elseif action.kind == "gate" then
		panel.gate_open = panel.gate_open ~= action.family and action.family or nil
		panel.cache = nil
	elseif action.kind == "agent" then
		panel.open_agents[action.id] = not panel.open_agents[action.id] or nil
		panel.cache = nil
	elseif action.kind == "member" then
		pin(action.id)
	elseif action.kind == "feed" then
		panel.feed, panel.cache = action.feed, nil
	elseif action.kind == "hub_row" then
		panel.open_hub[action.id] = not panel.open_hub[action.id] or nil
		panel.cache = nil
	elseif action.kind == "hub_open" then
		rex_do("hub_toggle", "id=" .. action.id, "open=true")
	elseif action.kind == "hub_stop" or action.kind == "hub_dock" or action.kind == "hub_float" then
		rex_do(action.kind, "id=" .. action.id)
	elseif action.kind == "dashboard" and action.ws then
		rex_do("rex_sidecar_dashboard", "workspace=" .. action.ws)
	elseif action.kind == "hub_view" and action.path then
		spawn("hub_view", function()
			-- The viewer shows the Markdown through leaf.
			open_float(view_label .. (action.path:match("[^/]+$") or action.path), { dir .. "viewer", action.path }, action.path:match("^(.*)/[^/]*$"))
		end)
	elseif action.kind == "log_group" then
		panel.open_logs[action.id] = not panel.open_logs[action.id] or nil
		panel.cache = nil
	elseif action.kind == "show" then
		panel.show = panel.show ~= action.what and action.what or nil
		panel.cache = nil
	end
end

local function read_esc_byte()
	for _ = 1, 5 do
		local c = io.read(1)
		if c then
			return c
		end
		rex.sleep(0.002)
	end
	return nil
end

--- Reads the rest of an escape sequence that started with ESC, as a key name
--- (arrows and page keys) or, for the mouse, a table.
local function escape()
	local intro = read_esc_byte()
	if intro ~= "[" and intro ~= "O" then
		return nil
	end
	local body = ""
	while #body < 32 do
		local c = read_esc_byte()
		if not c then
			return nil
		end
		body = body .. c
		if c:match("[@-~]") then
			break
		end
	end
	local button, x, y, kind = body:match("^<(%d+);(%d+);(%d+)([Mm])$")
	if button then
		return { button = tonumber(button), x = tonumber(x), y = tonumber(y), press = kind == "M" }
	end
	return ({ A = "up", B = "down", C = "right", D = "left", ["1;2A"] = "shift_up", ["1;2B"] = "shift_down", ["5~"] = "pageup", ["6~"] = "pagedown" })[body]
end

--- SGR mouse report: bit 64 marks the wheel, and the low two bits the button.
local function mouse(m)
	local button = m.button % 4
	if m.button >= 64 and m.button < 128 then
		scroll_by(button == 0 and -3 or 3)
	elseif m.press and m.button < 32 and button == 0 and panel.layout then
		local action = M.hit(panel.layout, m.x, m.y)
		if action then
			act(action)
		end
	end
end

local function key(k)
	if k == "\27" then
		k = escape() or "escape"
	end
	if type(k) == "table" then
		mouse(k)
		return
	end
	-- The tab settings take their keys first, and then a plugin tab.
	local plugin, taken = plugins[panel.tab], false
	if panel.arranging then
		taken = tabs_key(k)
	elseif plugin and plugin.tab.key then
		taken = plugin.tab.key(k)
	end
	if taken then
		panel.cache, panel.reveal = nil, true
		return
	end
	local page = M.page(panel.rows, #current().pinned + (current().footer and 1 or 0)) - 1
	local n = tonumber(k)
	if n and M.tabs[n] then
		set_tab(M.tabs[n])
	elseif k == "\t" or k == "right" then
		switch(1)
	elseif k == "left" then
		switch(-1)
	elseif k == "j" or k == "down" then
		scroll_by(1)
	elseif k == "k" or k == "up" then
		scroll_by(-1)
	elseif k == " " or k == "pagedown" then
		scroll_by(page)
	elseif k == "b" or k == "pageup" then
		scroll_by(-page)
	elseif k == "g" then
		panel.scroll[panel.tab] = 0
	elseif k == "," then
		panel.arranging, panel.cache = 1, nil
	elseif panel.tab == "Session" and (k == "f" or k == "s" or k == "o") then
		act({ kind = "gate", family = ({ f = "file", s = "shell", o = "other" })[k] })
	elseif panel.tab == "Session" and k == "c" then
		panel.feed, panel.cache = panel.feed ~= "chat" and "chat" or "log", nil
	elseif k == "n" then
		next_section(1)
	elseif k == "p" then
		next_section(-1)
	elseif k == "\n" or k == "\r" then
		fold_focused()
	elseif k == "escape" and panel.pinned then
		pin(nil)
	end
end

M.key, M.act, M.current, M.refresh_plugins = key, act, current, refresh_plugins
-- What the tab plugins in this folder use besides the drawing helpers.
M.panel, M.dir, M.settings, M.settings_dir, M.rex_binary = panel, dir, settings, settings_dir, rex_binary
M.agent_name = agent_name
M.open_float, M.diff_label, M.view_label = open_float, diff_label, view_label
M.check_visible, M.offer_leaf, M.leaf = check_visible, offer_leaf, leaf
arrange()

if REX_SIDECAR_TEST then
	return M
end

M.load_plugins(dir .. "tabs/")
M.load_plugins(home .. "/.config/rex/sidecar-tabs/")

-- Keys are read non-blocking (min 0 time 0) so an active turn box can
-- animate at ~60 Hz via an in-place box patch while idle panes sleep
-- 50 ms per tick. Modes 1000 and 1006 report clicks and the wheel.
exec({ "/bin/sh", "-c", "stty -icanon -echo min 0 time 0 </dev/tty" })
io.write("\27[?1049h\27[?1000h\27[?1006h\27[?25l\27[2J")
local gathered, drawn, animated, dirty, typed, watched, sized, min_checked, last_minute, last_badges = 0, 0, 0, false, 0, 0, 0, 0, "", ""
local focus_checked = 0
while true do
	local now = os.clock()
	local visible = panel.visible
	local fast = visible and panel.cache and panel.cache.fast
	if panel.float and now - watched >= 0.25 then
		watched = now
		pcall(watch_float)
	end
	if visible and now - sized >= 1.0 then
		sized = now
		local ok, resized = pcall(sync_size)
		if ok and resized then
			dirty = true
		end
	end
	if visible and now - focus_checked >= 0.2 then
		focus_checked = now
		local ok, moved = pcall(focus_moved)
		if ok and moved then
			gathered = -math.huge
		end
	end
	local gather_every = visible and 2 or 5
	if now - gathered >= gather_every and now - typed >= 1 and spawn("gather", gather) then
		gathered = now
		if visible then
			-- Other panes change the tab settings too.
			arrange()
		end
	end
	if visible and now - typed >= 1 then
		refresh_plugins(now)
	end
	if visible and panel.reading and now - drawn >= 0.25 then
		panel.cache, dirty = nil, true
	end
	local ended, ended_names = step_tasks(fast and 0.004 or (panel.reading and 0.04 or 0.02))
	if ended then
		local need_draw = panel.visible and panel.tab ~= "Session"
		if not need_draw and ended_names.gather and panel.gather_changed then
			need_draw = true
		end
		local plugin_ended = false
		for name in pairs(ended_names) do
			if name ~= "gather" then
				plugin_ended = true
				break
			end
		end
		if panel.visible and plugin_ended then
			local bsig = badge_sig()
			if bsig ~= last_badges then
				last_badges = bsig
				need_draw = true
			end
		end
		if need_draw then
			panel.cache = nil
			dirty = true
		end
	end
	-- Full screen refreshes at 1 Hz only for subagent/process clocks or minute ticks;
	-- active turn box patches in place at ~60 Hz without touching panel.cache.
	if visible then
		if now - min_checked >= 1 then
			min_checked = now
			local minute = os.date("%H:%M")
			if minute ~= last_minute then
				last_minute = minute
				panel.cache = nil
				dirty = true
			end
		end
		if not dirty and panel.cache and panel.cache.other_ticking and now - drawn >= 1 then
			panel.cache = nil
			dirty = true
		elseif not dirty and fast and now - animated >= 0.016 then
			animated = now
			pcall(patch_turn_header, now)
		end
	end
	local k = io.read(1)
	if k then
		panel.visible = true
		local ok, err = pcall(key, k)
		if not ok then
			panel.notice = tostring(err)
			panel.cache = nil
		end
		dirty, typed = true, os.clock()
	end
	if dirty and (not k or os.clock() - drawn >= 0.05) then
		dirty, drawn = false, os.clock()
		last_badges = badge_sig()
		local ok, err = pcall(draw)
		if not ok then
			io.write("\27[H\27[2J" .. tostring(err))
		end
	end
	if not k then
		rex.sleep(fast and 0.016 or panel.reading and 0.005 or (panel.visible and 0.05 or 0.5))
	end
end
