-- The Agent Dashboard: every coding agent in Rex, grouped by workspace (its
-- tab), the ones that need you first. Each card has the agent's state and what
-- it's doing, from the program status it reports to Rex, and its model,
-- context and folder, from its session. Under them, the selected workspace's
-- chat, read-only. dashboard-view.lua shows it in a float.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)") or "./"
local transcript = dofile(dir .. "../rex-sidecar/transcript.lua")
local W = dofile(dir .. "workspaces.lua")
local C = dofile(dir .. "chat.lua")
local P = dofile(dir .. "push.lua")
local ui, agents = transcript.ui, transcript.agents
local width, clip = ui.width, ui.clip
local c = ui.colours
local terminal = "com.superlogical.terminal"

local D = { interval = 3, transcript = transcript, ui = ui, agents = agents }

--- The states of Rex's program status protocol, in the order the Dashboard
--- shows them: the ones waiting on you, then working, done and idle.
D.states = {
	{ id = "blocked", label = "needs you", colour = c.red, dot = "●" },
	{ id = "error", label = "failed", colour = c.orange, dot = "✕" },
	{ id = "working", label = "working", colour = c.blue, dot = "●" },
	{ id = "done", label = "done", colour = c.green, dot = "✓" },
	{ id = "idle", label = "idle", colour = c.grey, dot = "○" },
}
local by_state = {}
for i, s in ipairs(D.states) do
	s.rank = i
	by_state[s.id] = s
end

--- `height` is the screen's rows, `session_id` this pane's session, and
--- `due` 0 when the agents should be read again at once. `workspaces` is the
--- watcher's workspaces.json, `want` a workspace ID to select at the next
--- refresh, and `focus` "members" or "chat", which Tab switches.
--- `chat_scroll` is how many chat lines are hidden below, 0 to follow the
--- newest, and `chat_page` the chat's height.
local dash = { scope = "all", rows = nil, selected = 1, height = 24, session_id = nil, due = 0, focus = "members", chat_scroll = 0, chat_page = 10 }
D.dash = dash

--- Seconds since 1970 of an RFC 3339 time, such as 2026-11-30T19:17:20.2+01:00.
function D.rfc3339(text)
	return agents.util.rfc3339(text)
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
D.plain = plain

--- A dashboard row from a pane's agent, session and program status record.
--- `where` has session_id, session_label, window_id, window_label and
--- block_id.
function D.row(adapter, sess, record, where)
	sess = sess or {}
	local state = record and by_state[record.state] and record.state or (sess.working and "working" or "idle")
	local status = sess.status or {}
	return {
		session_id = where.session_id,
		session_label = plain(where.session_label),
		window_id = where.window_id,
		window_label = plain(where.window_label),
		block_id = where.block_id,
		minimized = where.minimized,
		agent = adapter.id,
		agent_name = adapter.name,
		title = sess.name and plain(sess.name) or nil,
		state = state,
		kind = record and record.kind or nil,
		msg = record and record.msg and plain(record.msg) or nil,
		updated = record and D.rfc3339(record.updated_at) or nil,
		model = sess.model and plain(ui.model_name(sess.model_label or sess.model) or sess.model) or nil,
		effort = sess.effort and plain(sess.effort) or nil,
		used = tonumber(status.used),
		cwd = sess.cwd and plain(sess.cwd) or nil,
		sess = sess.transcript and sess or nil,
	}
end

--- By state, in the order of D.states; in a state, the latest report first,
--- then in the order of sessions and tabs.
function D.sort(rows)
	for i, r in ipairs(rows) do
		r.order = r.order or i
	end
	table.sort(rows, function(a, b)
		local ra, rb = by_state[a.state].rank, by_state[b.state].rank
		if ra ~= rb then
			return ra < rb
		end
		local ua, ub = a.updated or -1, b.updated or -1
		if ua ~= ub then
			return ua > ub
		end
		return a.order < b.order
	end)
	return rows
end

--- The agent that reported last, or the first one.
function D.newest(rows)
	local best, at = 1, nil
	for i, r in ipairs(rows) do
		if r.updated and (not at or r.updated > at) then
			best, at = i, r.updated
		end
	end
	return best
end

--- How many agents are in each state, as "1 needs you · 2 working".
function D.counts(rows)
	local n = {}
	for _, r in ipairs(rows) do
		n[r.state] = (n[r.state] or 0) + 1
	end
	local parts = {}
	for _, s in ipairs(D.states) do
		if n[s.id] then
			parts[#parts + 1] = s.colour .. n[s.id] .. " " .. s.label .. c.reset
		end
	end
	return table.concat(parts, c.dim .. " · " .. c.reset), n
end

local function ago(seconds)
	if not seconds or seconds < 0 then
		return ""
	elseif seconds < 60 then
		return "now"
	elseif seconds < 3600 then
		return math.floor(seconds / 60) .. "m"
	elseif seconds < 86400 then
		return math.floor(seconds / 3600) .. "h"
	end
	return math.floor(seconds / 86400) .. "d"
end

--- Text padded or cut to n columns.
local function fit(s, n)
	s = clip(s, n)
	return s .. c.reset .. string.rep(" ", math.max(0, n - width(s)))
end

--- Left and right parts on one line of n columns, as the Session tab spreads
--- them; the left one gives way.
local function spread(left, right, n)
	local room = n - width(right)
	if right == "" or room < 8 then
		return clip(left, n)
	end
	return fit(left, room - 2) .. "  " .. right
end

local function place(r, all)
	local tab = r.window_label ~= "" and r.window_label or nil
	if all then
		return r.session_label .. (tab and (" › " .. tab) or "")
	end
	return tab or ""
end

--- The agent's state as its box shows it, in its colours: working in the
--- agent's own accent, as the Session tab shows a running turn.
local function badge(r, theme, now)
	local s = by_state[r.state]
	local colour = r.state == "working" and theme.accent or s.colour
	local text = colour .. s.dot .. " " .. s.label .. c.reset
	local age = ago(r.updated and now - r.updated)
	return age ~= "" and (text .. c.dim .. " · " .. age .. c.reset) or text
end

--- An agent's box, `w` columns wide, as a list of lines: the Session tab's
--- main box in the agent's colours. Title: the agent and its session's name;
--- then what it's doing, the model and effort, the context, and where it is.
function D.card(r, w, opts)
	local theme = ui.themes[r.agent] or ui.themes.claude
	local all, now = opts.scope == "all", opts.now or os.time()
	local out = { actions = {} }
	local title = (r.name or r.agent_name) .. (r.title and (" · " .. r.title) or "")
	if opts.selected then
		title = "\27[7m" .. c.bold .. theme.accent .. " " .. title .. " " .. c.reset
	else
		title = ui.paint_gradient(title, theme.gradient, 3, w, c.bold)
	end
	ui.box(out, out.actions, w, theme.accent, title, badge(r, theme, now), function(n)
		local s = by_state[r.state]
		local msg = r.msg and r.msg ~= "" and r.msg or nil
		if r.state == "blocked" or r.state == "error" then
			out[#out + 1] = s.colour .. (msg or s.label) .. c.reset
		else
			out[#out + 1] = msg or (c.dim .. (r.state == "working" and "Working" or "Waiting for a prompt") .. c.reset)
		end
		local left = theme.agent .. (r.model or r.agent_name) .. c.reset
		local e = ui.efforts[tostring(r.effort or "")]
		if e then
			left = left .. "  " .. ui.cells(e / 5, 5, theme.accent, "▮", "▯", theme.gradient) .. " " .. c.bold .. r.effort .. c.reset
		end
		-- Kept out of the concat chain: Rex's Lua garbles a trailing
		-- `(a and b .. c or d)` in one.
		local used = r.used
			and (ui.cells(r.used / 100, 8, ui.level_colour(r.used)) .. " " .. c.bold .. math.floor(r.used + 0.5) .. "%" .. c.reset)
			or (c.dim .. "-" .. c.reset)
		local right = c.dim .. "ctx " .. c.reset .. used
		out[#out + 1] = spread(left, right, n)
		local folder = r.cwd and (theme.clock .. "⌂ " .. c.reset .. ui.short_path(r.cwd)) or ""
		out[#out + 1] = spread(folder, c.dim .. place(r, all) .. c.reset, n)
	end, false, theme.gradient)
	return out
end

--- Narrowest box in the grid.
D.card_min = 52

--- How many columns the Dashboard has in `cols`: one for each state shown,
--- at least three, and no more than fit.
function D.columns(cols, states)
	local fit = math.max(1, math.floor((cols + 1) / (D.card_min + 1)))
	return math.min(fit, math.max(3, states or 1))
end

--- Lines placed side by side: `columns` are { lines, acts } of `w` columns
--- each, one space apart, added to `out` from line `top`. A line's act is the
--- action a click on it does, in its own column.
local function zip(out, columns, w, top)
	local height = 0
	for _, col in ipairs(columns) do
		height = math.max(height, #col.lines)
	end
	for j = 1, height do
		local at = top + j - 1
		local line, ranges = "", {}
		for k, col in ipairs(columns) do
			local from = (k - 1) * (w + 1) + 1
			line = line .. (k > 1 and " " or "") .. (k < #columns and fit(col.lines[j] or "", w) or clip(col.lines[j] or "", w))
			local act = col.acts[j]
			if act then
				ranges[#ranges + 1] = { from = from, to = from + w - 1, action = act }
			end
		end
		out[at] = line
		out.actions[at] = #ranges > 0 and { ranges = ranges } or nil
	end
	return top + height
end

--- The agents' boxes under a heading for each state, most urgent first, the
--- states side by side as far as they fit in `cols`. Every line of a box
--- selects its agent when clicked. `first_line` maps an agent to its box's
--- top line. `opts.items` limits the boxes to those rows, by index.
function D.lines(rows, cols, opts)
	opts = opts or {}
	local groups = {}
	for _, i in ipairs(opts.items or D.indices(rows)) do
		local r = rows[i]
		local g = groups[#groups]
		if not g or g.state ~= r.state then
			g = { state = r.state, items = {} }
			groups[#groups + 1] = g
		end
		g.items[#g.items + 1] = i
	end
	local fit = D.columns(cols, #groups)
	local per = math.max(1, math.min(#groups, fit))
	local w = fit == 1 and cols or math.floor((cols - (fit - 1)) / fit)
	local out = { actions = {}, first_line = {} }
	for g0 = 1, #groups, per do
		local columns, tops = {}, {}
		for gi = g0, math.min(#groups, g0 + per - 1) do
			local g = groups[gi]
			local st = by_state[g.state]
			local col = { lines = { st.colour .. c.bold .. st.label:upper() .. c.reset .. c.dim .. " · " .. #g.items .. c.reset }, acts = {} }
			for _, i in ipairs(g.items) do
				local card = D.card(rows[i], w, { scope = opts.scope, now = opts.now, selected = i == (opts.selected or 1) })
				tops[i] = #col.lines + 1
				for _, line in ipairs(card) do
					col.lines[#col.lines + 1] = line
					col.acts[#col.lines] = { kind = "jump", index = i }
				end
			end
			columns[#columns + 1] = col
		end
		if #out > 0 then
			out[#out + 1] = ""
		end
		local top = #out + 1
		for i, t in pairs(tops) do
			out.first_line[i] = top + t - 1
		end
		zip(out, columns, w, top)
	end
	return out
end

--- 1 to #rows.
function D.indices(rows)
	local out = {}
	for i = 1, #rows do
		out[i] = i
	end
	return out
end

--- The watcher's state folder; REX_FLOW_STATE_DIR in tests.
function D.state_dir()
	return REX_FLOW_STATE_DIR or os.getenv("REX_FLOW_STATE_DIR") or ((os.getenv("HOME") or "") .. "/.config/rex/state/rex-flow")
end

--- Groups the agents by workspace, from the watcher's workspaces.json
--- `state`: a tab it doesn't know, as when it isn't running, is a workspace of
--- its own. Sets each row's `ws`, `name` (its chat name) and `space` (its
--- group's index); a group the watcher knows has a `chat`. By session, the one with the most urgent agent first, and
--- the same in a session; ties keep Rex's order. `items` are the members'
--- rows, most urgent first.
function D.workspaces(rows, state)
	local spaces, by_id = {}, {}
	for i, r in ipairs(rows) do
		local id, ws = W.workspace_of(state, r.window_id)
		local member = ws and ws.members and ws.members[r.block_id]
		r.ws = id or (tostring(r.session_id) .. "/" .. tostring(r.window_id))
		r.name = member and member.name and plain(member.name) or nil
		local s = by_id[r.ws]
		if not s then
			local label = r.window_label ~= "" and r.window_label or plain(ws and ws.label or "")
			s = { id = r.ws, chat = id ~= nil, session = tostring(r.session_id), session_label = r.session_label, label = label, items = {}, rank = #D.states, order = math.huge }
			by_id[r.ws] = s
			spaces[#spaces + 1] = s
		end
		s.items[#s.items + 1] = i
		s.rank = math.min(s.rank, by_state[r.state].rank)
		s.order = math.min(s.order, r.order or i)
	end
	local sessions = {}
	for _, s in ipairs(spaces) do
		local t = sessions[s.session] or { rank = #D.states, order = math.huge }
		t.rank, t.order = math.min(t.rank, s.rank), math.min(t.order, s.order)
		sessions[s.session] = t
	end
	local function before(x, y)
		if x.rank ~= y.rank then
			return x.rank < y.rank
		end
		return x.order < y.order
	end
	table.sort(spaces, function(a, b)
		local sa, sb = sessions[a.session], sessions[b.session]
		if sa ~= sb then
			return before(sa, sb)
		end
		return before(a, b)
	end)
	for k, s in ipairs(spaces) do
		for _, i in ipairs(s.items) do
			rows[i].space = k
		end
	end
	return spaces
end

--- The WORKSPACES list, `w` columns wide: each session's name, then its
--- workspaces with the dot of their most urgent agent and how many agents
--- they have. A click on one selects it. Taller than `height` lines, it
--- keeps its heading and shows the part around the selected workspace.
function D.space_lines(spaces, w, selected, height)
	local out = { c.bold .. "WORKSPACES" .. c.reset .. c.dim .. " · " .. #spaces .. c.reset, acts = {} }
	local at = 1
	for k, s in ipairs(spaces) do
		if k == 1 or s.session ~= spaces[k - 1].session then
			out[#out + 1] = ""
			if s.session_label ~= "" then
				out[#out + 1] = c.dim .. s.session_label .. c.reset
			end
		end
		local st = D.states[s.rank]
		local mark = k == selected and (c.bold .. "› ") or "  "
		local label = s.label ~= "" and s.label or "tab"
		local left = mark .. c.reset .. st.colour .. st.dot .. c.reset .. " " .. (k == selected and c.bold or "") .. label .. c.reset
		out[#out + 1] = spread(left, c.dim .. #s.items .. c.reset, w)
		out.acts[#out] = { kind = "space", index = k }
		if k == selected then
			at = #out
		end
	end
	if not height or #out <= height then
		return out
	end
	local body = math.max(1, height - 1)
	local from = math.max(2, math.min(at - math.floor(body / 2), #out - body + 1))
	local cut = { out[1], acts = {} }
	for j = from, from + body - 1 do
		cut[#cut + 1] = out[j]
		cut.acts[#cut] = out.acts[j]
	end
	return cut
end

--- Each agent's transcript, read into a state of its own: the Activity box
--- lists their runs. Kept per transcript and read on from where it stopped.
local states = {}
D.sessions = states

--- How long a run took: 55s, 12m, 1h05m.
function D.duration(seconds)
	seconds = math.max(0, math.floor(seconds or 0))
	if seconds < 60 then
		return seconds .. "s"
	elseif seconds < 3600 then
		return math.floor(seconds / 60) .. "m"
	end
	return string.format("%dh%02dm", math.floor(seconds / 3600), math.floor(seconds % 3600 / 60))
end

--- How far back the Activity box looks, in seconds.
D.activity_window = 3600

--- Each run of the agents in `rows` from the last hour, and a current one
--- that began before it, newest first, one line each: when it started, how it ended, the agent's Rex session in
--- its colour, its title and the prompt that started it, and on the right how
--- long it took, or how long the current one has run.
function D.activity_lines(rows, n, now)
	local runs = {}
	for _, r in ipairs(rows or {}) do
		local st = r.sess and states[r.sess.transcript]
		local list = st and st.runs or {}
		for i, run in ipairs(list) do
			local last = i == #list
			local current = last and (r.state == "working" or r.state == "blocked")
			if run.at and (run.at >= now - D.activity_window or current) then
				runs[#runs + 1] = { run = run, row = r, last = last }
			end
		end
	end
	table.sort(runs, function(a, b) return a.run.at > b.run.at end)
	local out, last_hm = {}, nil
	for _, x in ipairs(runs) do
		local run, r = x.run, x.row
		local theme = ui.themes[r.agent] or ui.themes.claude
		local mark, right
		-- The agent's own state wins for its last run: work can go on after the
		-- turn ended, as when a background job's report wakes the agent.
		if x.last and r.state == "working" then
			mark, right = theme.accent .. "●", theme.accent .. "running " .. D.duration(now - run.at) .. c.reset
		elseif x.last and r.state == "blocked" then
			mark, right = c.red .. "●", c.red .. "needs you" .. c.reset
		elseif x.last and r.state == "error" then
			mark, right = c.orange .. "✕", c.orange .. "failed" .. c.reset
		elseif run.ms then
			mark, right = c.green .. "✓", c.dim .. D.duration(run.ms / 1000) .. c.reset
		elseif x.last and r.state == "done" then
			mark, right = c.green .. "✓", ""
		else
			mark, right = c.grey .. "○", c.dim .. "stopped" .. c.reset
		end
		local hm = os.date("%H:%M", run.at)
		local when = hm ~= last_hm and (c.dim .. hm .. c.reset) or "     "
		last_hm = hm
		local where = r.session_label ~= "" and r.session_label or r.agent_name
		local left = when .. " " .. mark .. c.reset .. " " .. theme.accent .. where .. c.reset .. c.dim .. " · " .. c.reset
			.. theme.agent .. (r.title or r.agent_name) .. c.reset .. c.dim .. " › " .. plain(run.text) .. c.reset
		out[#out + 1] = spread(left, right, n)
	end
	return out, #runs
end

local function activity_box(n_cols, height, now)
	local out = { actions = {} }
	local running = 0
	for _, r in ipairs(dash.rows or {}) do
		running = running + (r.state == "working" and 1 or 0)
	end
	local lines, total = D.activity_lines(dash.rows, n_cols - 4, now)
	local right = c.dim .. (running > 0 and (running .. " running · ") or "") .. total .. " runs" .. c.reset
	ui.box(out, out.actions, n_cols, c.grey, c.bold .. "LAST ACTIVITY (1 HOUR)" .. c.reset, right, function(n)
		if #lines == 0 then
			out[#out + 1] = c.dim .. (dash.runs_read and "No runs in the last hour." or "Loading runs…") .. c.reset
		end
		-- The newest at the top; the oldest give way.
		for i = 1, math.min(#lines, height - 2) do
			out[#out + 1] = lines[i]
		end
		for _ = #out, height - 2 do
			out[#out + 1] = ""
		end
	end)
	return out
end

local function read_details(r)
	local sess = r and r.sess
	if not (sess and sess.transcript and sess.agent) then
		return nil
	end
	local path = sess.transcript
	local st = states[path]
	if not st then
		st = transcript.new_state(sess.agent.id)
		st.path = path
		states[path] = st
	end
	if transcript.read_new(st, path) == "reset" then
		st = transcript.new_state(sess.agent.id)
		st.path = path
		states[path] = st
		transcript.read_new(st, path)
	end
	return st
end

--- The selected workspace's chat: its messages, read on from `cursor` while
--- the log grows.
local chat = { ws = nil, size = 0, cursor = nil, messages = {} }

local function file_size(path)
	local f = io.open(path, "rb")
	if not f then
		return 0
	end
	local size = f:seek("end")
	f:close()
	return size or 0
end

--- The messages of workspace `ws` (nil for none), oldest first. Another
--- workspace, or a log that shrank, is read from the start.
function D.read_chat(ws)
	if ws ~= chat.ws then
		chat.ws, chat.size, chat.cursor, chat.messages, chat.key = ws, 0, nil, {}, nil
		dash.chat_scroll = 0
	end
	if not ws then
		return chat.messages
	end
	local path = C.path(D.state_dir(), ws)
	local size = file_size(path)
	if size < chat.size then
		chat.size, chat.cursor, chat.messages, chat.key = 0, nil, {}, nil
	end
	if size ~= chat.size then
		local new, cursor = C.read(path, { since = chat.cursor })
		for _, m in ipairs(new) do
			chat.messages[#chat.messages + 1] = m
		end
		chat.size, chat.cursor = size, cursor
	end
	return chat.messages
end

--- Whether the watcher still has to push `m` to member `name` with ack
--- entry `ack`, as push.lua decides: a member it hasn't seen yet joins after
--- every message so far, so it gets only the ones naming it.
local function unpushed(m, name, ack)
	local n = C.num(m.id)
	if m.from == name or n <= (ack and ack.acked or 0) then
		return false
	end
	if m.to == "all" then
		return ack ~= nil and n > (ack.joined or 0)
	end
	for _, to in ipairs(type(m.to) == "table" and m.to or {}) do
		if to == name then
			return true
		end
	end
	return false
end

--- The ids of the tasks and discussions some of `members` still wait for,
--- by the watcher's `acks`.
function D.waiting(messages, members, acks)
	local out = {}
	for _, m in ipairs(messages) do
		if m.kind == "task" or m.kind == "discussion" then
			for _, member in ipairs(members) do
				if unpushed(m, member.name, acks[member.name]) then
					out[m.id] = true
					break
				end
			end
		end
	end
	return out
end

--- Seconds after the watcher's last heartbeat that delivery counts as paused.
D.heartbeat_stale = 15

--- Whether the rex-flow watcher, which pushes tasks and discussions, has
--- stopped: its heartbeat is missing, unreadable or stale.
function D.delivery_paused(now)
	local f = io.open(D.state_dir() .. "/watcher.json", "r")
	if not f then
		return true
	end
	local text = f:read("*a")
	f:close()
	local ok, beat = pcall(rex.json.decode, text)
	local at = ok and type(beat) == "table" and tonumber(beat.at)
	return not at or now - at > D.heartbeat_stale
end

--- Text in lines of at most `n` columns, broken at spaces; a longer word is
--- cut. Each line of the text starts a new one.
function D.wrap(text, n)
	n = math.max(1, n)
	local out = {}
	text = tostring(text or ""):gsub("%s+$", "")
	if text == "" then
		return out
	end
	for para in (text .. "\n"):gmatch("([^\n]*)\n") do
		local line, w = "", 0
		local function flush()
			out[#out + 1] = line
			line, w = "", 0
		end
		for word in plain(para):gmatch("%S+") do
			local ww = width(word)
			if w > 0 and w + 1 + ww > n then
				flush()
			end
			if w > 0 then
				line, w = line .. " ", w + 1
			end
			if ww <= n then
				line, w = line .. word, w + ww
			else
				for ch in word:gmatch("[%z\1-\127\192-\255][\128-\191]*") do
					if w >= n then
						flush()
					end
					line, w = line .. ch, w + 1
				end
			end
		end
		if w > 0 or not para:find("%S") then
			flush()
		end
	end
	return out
end

local kind_colours = { task = c.gold, discussion = c.purple, reply = c.teal, note = c.grey }

--- A sender's colour: its agent's, from the workspace's members or the start
--- of its name (claude-1, codex-cli).
local function sender_colour(name, agent_of)
	local theme = ui.themes[agent_of[name] or name:match("^(%a+)") or ""]
	return theme and theme.accent or c.bold
end

local function names(to)
	if type(to) ~= "table" then
		return plain(to)
	end
	local out = {}
	for _, n in ipairs(to) do
		out[#out + 1] = plain(n)
	end
	return table.concat(out, ", ")
end

--- A message as lines `n` wide: the time, sender, recipients and kind with its
--- id on the right, then the text. A reply is indented under its thread, and
--- a message not yet pushed to all its recipients says it's `waiting`.
function D.message_lines(m, n, reply, agent_of, waiting)
	local from = plain(m.from)
	from = from ~= "" and from or "?"
	local kind = plain(m.kind)
	local tag = (kind_colours[kind] or c.dim) .. kind
	if m.round then
		tag = tag .. " r" .. plain(m.round)
	end
	local ts = tonumber(m.ts)
	local hm = ts and os.date("%H:%M", ts) or "--:--"
	local lead = reply and ("  " .. c.dim .. "↳ " .. c.reset) or ""
	local left = lead .. c.dim .. hm .. c.reset .. " " .. sender_colour(from, agent_of) .. c.bold .. from .. c.reset
		.. c.dim .. " → " .. names(m.to) .. c.reset .. " " .. tag .. c.reset
	local id = plain(m.id)
	if waiting then
		id = "waiting · " .. id
	end
	local out = { spread(left, c.dim .. id .. c.reset, n) }
	local indent = reply and "    " or "  "
	for _, line in ipairs(D.wrap(m.text, n - #indent)) do
		out[#out + 1] = indent .. line
	end
	return out
end

--- The chat as lines `n` wide: each thread's first message with its replies
--- under it, the threads ordered by their newest message, so the newest
--- message is always at the bottom. `agent_of` maps member names to agents,
--- and `waiting` has the ids of messages not yet pushed.
function D.chat_lines(messages, n, agent_of, waiting)
	local threads, by = {}, {}
	for i, m in ipairs(messages) do
		local key = plain(m.thread or m.id)
		local t = by[key]
		if not t then
			t = { items = {} }
			by[key] = t
			threads[#threads + 1] = t
		end
		t.items[#t.items + 1] = m
		t.last = i
	end
	table.sort(threads, function(a, b) return a.last < b.last end)
	local out = {}
	for k, t in ipairs(threads) do
		if k > 1 then
			out[#out + 1] = ""
		end
		for j, m in ipairs(t.items) do
			for _, line in ipairs(D.message_lines(m, n, j > 1, agent_of or {}, waiting and waiting[m.id])) do
				out[#out + 1] = line
			end
		end
	end
	return out
end

--- Scrolls the chat `d` lines back (up) or forward; the view keeps it in range.
function D.scroll_chat(d)
	dash.chat_scroll = math.max(0, dash.chat_scroll + d)
end

--- The CHAT box of workspace `space`, `height` lines in all, showing the
--- lines that end `dash.chat_scroll` lines above the newest.
local function chat_box(space, cols, height, now)
	local out = { actions = {} }
	local messages = D.read_chat(space.chat and space.id or nil)
	local agent_of, waiting = {}, {}
	if space.chat then
		local members = W.members(dash.workspaces or W.empty(), space.id)
		for _, m in ipairs(members) do
			agent_of[m.name] = m.agent
		end
		waiting = D.waiting(messages, members, P.load_acks(P.acks_path(D.state_dir(), space.id)))
	end
	local framed = cols >= ui.box_min
	local n = framed and cols - 4 or cols
	local body = math.max(1, height - (framed and 2 or 1))
	dash.chat_page = body
	-- Wrapped once per width and message count, not on every scroll step.
	local ids = {}
	for _, m in ipairs(messages) do
		if waiting[m.id] then
			ids[#ids + 1] = m.id
		end
	end
	local key = n .. " " .. #messages .. " " .. table.concat(ids, ",")
	if chat.key ~= key then
		chat.key, chat.lines = key, D.chat_lines(messages, n, agent_of, waiting)
	end
	local lines = chat.lines
	if #lines == 0 then
		lines = { c.dim .. (space.chat and "No messages yet." or "No chat: the rex-flow watcher doesn't know this tab yet.") .. c.reset }
	end
	dash.chat_scroll = math.max(0, math.min(dash.chat_scroll, #lines - body))
	local last = #lines - dash.chat_scroll
	local right = { c.dim .. #messages .. " messages" .. c.reset }
	if dash.chat_scroll > 0 then
		right[1] = c.dim .. "↓ " .. dash.chat_scroll .. " more" .. c.reset
	end
	if D.delivery_paused(now) then
		right[#right + 1] = c.orange .. "delivery paused" .. c.reset
	end
	local title = c.bold .. "CHAT" .. c.reset
	if dash.focus == "chat" then
		title = "\27[7m" .. c.bold .. " CHAT " .. c.reset
	end
	ui.box(out, out.actions, cols, c.grey, title, table.concat(right, c.dim .. " · " .. c.reset), function()
		for i = math.max(1, last - body + 1), last do
			out[#out + 1] = lines[i]
		end
		while #out < body + 1 do
			out[#out + 1] = ""
		end
	end)
	return out
end

--- The selected workspace's chat over the small Activity box, `height` lines
--- in all.
function D.details(space, cols, height, now)
	local ah = math.max(3, math.min(7, math.floor(height / 3)))
	local out = chat_box(space, cols, height - ah - 1, now)
	out[#out + 1] = ""
	for _, line in ipairs(activity_box(cols, ah, now)) do
		out[#out + 1] = line
	end
	return out
end

local function call(method, args)
	local r, err = rex.call(method, args)
	if err ~= nil then
		return nil
	end
	return r
end

local function block_call(method, where)
	local r, err = rex.block.call(terminal, method, where)
	if err ~= nil then
		return nil
	end
	return r
end

--- Sessions this pane's connection is attached to: block calls only reach
--- those.
local attached = {}

local function attach(session_id)
	if session_id and not attached[session_id] and session_id ~= dash.session_id then
		attached[session_id] = call("session.attach", { session_id = session_id }) ~= nil
	end
end

--- Every agent pane in the sessions in scope, from Rex.
local function collect(scope)
	local sessions
	if scope == "all" then
		local list = call("session.list", {})
		sessions = list and list.sessions or {}
	else
		sessions = { { session_id = dash.session_id, label = "" } }
	end
	local rows = {}
	for _, s in ipairs(sessions) do
		attach(s.session_id)
		local view = call("session.view", { session_id = s.session_id }) or {}
		view = view.view or view
		for _, w in ipairs(view.windows or {}) do
			for _, l in ipairs(w.layers or {}) do
				for _, b in ipairs(l.blocks or {}) do
					if (b.creator_name == nil or b.creator_name == terminal) and not W.helper(b.label) then
						local where = { session_id = s.session_id, block_id = b.block_id }
						local process = block_call("process", where)
						local adapter, sess = agents.session(process, s.session_id, b.block_id)
						if adapter then
							local status = block_call("program_status", where)
							where.session_label = s.label or ""
							where.window_id, where.window_label = w.window_id, w.label or ""
							where.minimized = l.state == "minimized" and l.layer_id or nil
							local root, raised = agents.util.root_status(status and status.records)
							rows[#rows + 1] = D.row(adapter, sess, raised or root, where)
						end
						if coroutine.running() then
							coroutine.yield()
						end
					end
				end
			end
		end
	end
	return D.sort(rows)
end

local function spaces()
	return D.workspaces(dash.rows or {}, dash.workspaces or W.empty())
end

function D.refresh()
	local rows = collect(dash.scope)
	local state = W.load(D.state_dir() .. "/workspaces.json")
	local was = dash.rows and dash.rows[dash.selected]
	local first = dash.rows == nil
	dash.rows, dash.workspaces = rows, state
	for i, r in ipairs(rows) do
		if was and r.block_id == was.block_id then
			dash.selected = i
		end
	end
	if first then
		dash.selected = D.newest(rows)
	end
	if dash.want then
		for _, s in ipairs(spaces()) do
			if s.id == dash.want then
				dash.selected = s.items[1]
			end
		end
		dash.want = nil
	end
	dash.selected = math.max(1, math.min(dash.selected, #dash.rows))
	-- For their runs: the agents that reported in the last hour or haven't
	-- reported at all.
	local since = os.time() - D.activity_window
	for _, r in ipairs(dash.rows) do
		if not r.updated or r.updated >= since or r.state == "working" or r.state == "blocked" then
			read_details(r)
		end
	end
	dash.runs_read = true
end

--- The Rex apps to show the agent's session in: those showing this pane's
--- session, or every app when none is.
local function apps()
	local function of(r)
		local out = {}
		for _, client in ipairs(r and r.clients or {}) do
			if client.info and client.info.kind == "app" then
				out[#out + 1] = client.client_id
			end
		end
		return out
	end
	local out = dash.session_id and of(call("session.list_clients", { session_id = dash.session_id })) or {}
	return #out > 0 and out or of(call("client.list", {}))
end

--- Shows the agent's pane: its tab in its session, in the Rex app.
function D.jump(r)
	if not r then
		return
	end
	attach(r.session_id)
	if r.minimized then
		call("session.set_layer_state", { session_id = r.session_id, layer_id = r.minimized, state = "normal", focus = true })
	end
	call("session.focus_block", { session_id = r.session_id, block_id = r.block_id })
	for _, client_id in ipairs(apps()) do
		call("client.perform", { client_id = client_id, action = "session.select", args = { session_id = r.session_id, window_id = r.window_id }, timeout_ms = 2000 })
	end
	rex.stop(0)
end

--- Two columns side by side: `left` (`acts` per line) `lw` wide and `right`
--- (`actions` per line) `rw` wide, as many lines as the longer one. The
--- right one's clicks move over by the left one's width.
local function beside(left, lw, right, rw)
	local out = { actions = {} }
	for j = 1, math.max(#left, #right) do
		out[j] = fit(left[j] or "", lw) .. " " .. clip(right[j] or "", rw)
		local ranges = {}
		if left.acts[j] then
			ranges[1] = { from = 1, to = lw, action = left.acts[j] }
		end
		for _, r in ipairs(right.actions[j] and right.actions[j].ranges or {}) do
			ranges[#ranges + 1] = { from = r.from + lw + 1, to = r.to + lw + 1, action = r.action }
		end
		out.actions[j] = #ranges > 0 and { ranges = ranges } or nil
	end
	return out
end

--- The WORKSPACES list's width in `cols`.
function D.list_width(cols)
	return math.min(30, math.max(20, math.floor(cols / 5)))
end

function D.view(cols)
	local scope = dash.scope == "all" and "All sessions" or "This session"
	local keys = "↑↓ workspace · ←→ agent · Tab chat · Enter go · a scope · q close"
	local short = "↑↓ · ←→ · Tab chat · Enter go · a scope"
	if dash.focus == "chat" then
		keys = "↑↓ scroll · PgUp PgDn page · Tab members · Enter go · a scope · q close"
		short = "↑↓ PgUp PgDn · Tab members · Enter go · a scope"
	end
	if width(keys) > cols then
		keys = short
	end
	local footer = c.dim .. keys .. c.reset
	if not dash.rows then
		return { lines = { c.dim .. "Looking for agents…" .. c.reset }, footer = footer }
	end
	local summary = D.counts(dash.rows)
	summary = summary ~= "" and summary or (c.dim .. "No agents" .. c.reset)
	-- The counts come first; the scope only shows when both fit.
	local right = c.dim .. scope .. " · a" .. c.reset
	local pinned = { width(summary) + 2 + width(right) <= cols and spread(summary, right, cols) or summary, "" }
	local hits = { { { from = 1, to = cols, action = { kind = "scope" } } } }
	if #dash.rows == 0 then
		local none = "No coding agents are running in " .. (dash.scope == "all" and "Rex." or "this session. Press a for all sessions.")
		return { lines = { c.dim .. none .. c.reset }, pinned = pinned, footer = footer, actions = {}, hits = hits }
	end
	local all = spaces()
	local r = dash.rows[dash.selected]
	local space = all[r.space]
	local lw = D.list_width(cols)
	local rw = cols - lw - 1
	local now = os.time()
	local selected = dash.focus == "members" and dash.selected or 0
	local boxes = D.lines(dash.rows, rw, { scope = dash.scope, selected = selected, now = now, items = space.items })
	-- The title bar, a blank row, two pinned rows, the blank row before the
	-- details and the footer take six rows.
	local height = math.max(8, dash.height - 6 - #boxes)
	local details = D.details(space, rw, height, now)
	boxes[#boxes + 1] = ""
	local top = #boxes
	for i, line in ipairs(details) do
		boxes[top + i] = line
	end
	-- In the chat, the view keeps the chat box's bottom on screen.
	local reveal = boxes.first_line[dash.selected]
	if dash.focus == "chat" then
		reveal = top + dash.chat_page + 2
	end
	-- The title bar, a blank row, two pinned rows and the footer leave the rest
	-- for the list.
	local lines = beside(D.space_lines(all, lw, r.space, dash.height - 5), lw, boxes, rw)
	return { lines = lines, pinned = pinned, footer = footer, actions = lines.actions, hits = hits, selected = reveal }
end

--- A click on an agent selects it; a click on the selected one goes to it.
function D.select(i)
	if i == dash.selected then
		D.jump(dash.rows and dash.rows[i])
		return
	end
	dash.selected = i
end

--- Selects the workspace at `k` in the list, and its most urgent agent.
local function select_space(k)
	local s = spaces()[k]
	if s and dash.rows[dash.selected].space ~= k then
		dash.selected = s.items[1]
	end
end

function D.act(action)
	if action.kind == "jump" then
		D.select(action.index)
	elseif action.kind == "space" then
		select_space(action.index)
	elseif action.kind == "scope" then
		D.key("a")
	end
end

function D.key(k)
	local rows = dash.rows or {}
	local all = spaces()
	local here = rows[dash.selected] and rows[dash.selected].space
	local before = dash.selected
	local older = k == "k" or k == "up" or k == "pageup"
	if dash.focus == "chat" and (older or k == "j" or k == "down" or k == "pagedown") then
		local step = (k == "pageup" or k == "pagedown") and math.max(1, dash.chat_page - 1) or 1
		D.scroll_chat(older and step or -step)
	elseif k == "j" or k == "down" or k == "k" or k == "up" then
		if here then
			select_space(here + ((k == "j" or k == "down") and 1 or -1))
		end
	elseif k == "left" or k == "right" or k == "h" or k == "l" then
		if here and dash.focus == "members" then
			local items = all[here].items
			for at, i in ipairs(items) do
				if i == before then
					dash.selected = items[math.max(1, math.min(#items, at + ((k == "right" or k == "l") and 1 or -1)))]
				end
			end
		end
	elseif k == "\t" then
		dash.focus = dash.focus == "chat" and "members" or "chat"
	elseif k == "\r" or k == "\n" then
		D.jump(rows[dash.selected])
	elseif k == "a" then
		dash.scope = dash.scope == "all" and "session" or "all"
		if here then
			dash.want = all[here].id
		end
		dash.rows, dash.due = nil, 0
	elseif (k == "q" or k == "escape") then
		rex.stop(0)
	else
		return false
	end
	return true
end

return D
