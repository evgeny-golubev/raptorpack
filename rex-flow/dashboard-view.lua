-- Runs in the Agent Dashboard float: shows dashboard.lua full size and takes
-- its keys and clicks. With REX_FLOW_TEST set, this file returns its
-- functions instead of running.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)") or "./"
local D = dofile(dir .. "dashboard.lua")
local ui, agents = D.ui, D.agents
local c = ui.colours
local terminal = "com.superlogical.terminal"
local title = "Agent Dashboard"

local V = { D = D, cols = 80, rows = 24, scroll = 0 }
local block_id = os.getenv("REX_BLOCK")
block_id = block_id ~= "" and block_id or nil
D.dash.session_id = block_id and agents.session_of(block_id)
-- `workspace=<id>`, from the rex_sidecar_dashboard action, selects it.
D.dash.want = (rex.args or {}).workspace

local function exec(argv)
	local ok, r = pcall(rex.exec, argv, { timeout = 5 })
	return ok and r or nil
end

-- Background work -----------------------------------------------------------
-- Reading agents runs in tasks, coroutines the loop steps between key reads,
-- so the float keeps taking keys. A task must never yield inside pcall: this
-- runtime crashes on it.

local tasks = {}

--- Starts `fn` as a task, unless one named `name` is still running. Its
--- coroutine is made when it is first stepped: Rex cancels a coroutine once
--- the coroutine that made it ends.
local function spawn(name, fn)
	if tasks[name] then
		return false
	end
	tasks[name] = fn
	return true
end

--- Runs a command: in a task, polling it each time the task is stepped and
--- stopping it after 5 seconds; elsewhere, as exec does.
local function run(argv)
	if not coroutine.running() then
		return exec(argv)
	end
	local h = rex.exec.start(argv, {})
	if not h then
		return nil
	end
	local deadline = os.clock() + 5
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

--- Steps every task for up to `budget` seconds. True when any ended.
local function step_tasks(budget)
	local ended, start = false, os.clock()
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
					V.notice = tostring(why)
				end
			until coroutine.status(co) == "dead" or why == "wait" or os.clock() - start > budget
			if coroutine.status(co) == "dead" then
				tasks[name], ended = nil, true
			end
		end
	end
	return ended
end

-- The adapters' lookups (ps, sqlite3, ls) don't block key reads either.
agents.util.exec = run
V.spawn, V.step_tasks = spawn, step_tasks

-- Drawing -------------------------------------------------------------------

local function sync_size()
	local size = D.dash.session_id and block_id
		and rex.block.call(terminal, "size", { session_id = D.dash.session_id, block_id = block_id })
	if size and size.columns and (size.columns ~= V.cols or size.rows ~= V.rows) then
		V.cols, V.rows, V.clear = size.columns, size.rows, true
		return true
	end
	return false
end

--- The whole screen: a title bar, a blank row, the pinned lines, the
--- Dashboard's lines from the scroll on, and the footer on the last row.
--- Lines stop a column short of the edge, where erasing the rest of a full
--- line would also erase its last character.
function V.frame()
	local cols = V.cols - 1
	D.dash.height = V.rows
	local v = D.view(cols)
	local lines, pinned = v.lines or {}, v.pinned or {}
	local page = math.max(1, V.rows - 3 - #pinned)
	local s = V.scroll
	if V.reveal and v.selected then
		s = math.max(v.selected - page, math.min(s, v.selected - 1))
	end
	V.reveal = false
	s = math.max(0, math.min(s, #lines - page))
	V.scroll = s
	local last = math.min(#lines, s + page)
	local position = #lines > page and string.format("%d–%d of %d", s + 1, last, #lines) or nil
	local out = { (ui.tab_bar({ title }, title, cols, position)), "" }
	for _, line in ipairs(pinned) do
		out[#out + 1] = ui.clip(line, cols)
	end
	for i = s + 1, last do
		out[#out + 1] = ui.clip(lines[i], cols)
	end
	while #out < V.rows - 1 do
		out[#out + 1] = ""
	end
	local footer = V.notice and (c.red .. V.notice .. c.reset) or v.footer or ""
	out[#out + 1] = ui.clip(footer, cols)
	V.layout = { hits = v.hits or {}, pinned = #pinned, actions = v.actions or {}, scroll = s }
	return "\27[H" .. table.concat(out, "\27[K\r\n") .. "\27[K\27[J"
end

function V.draw()
	local clear = V.clear and "\27[2J" or ""
	V.clear = nil
	io.write("\27[?2026h" .. clear .. V.frame() .. "\27[?2026l")
	if io.stdout.flush then
		io.stdout:flush()
	end
end

-- Keys ----------------------------------------------------------------------

--- What a click at a 1-based column and row does, or nil.
function V.hit(x, y)
	local layout = V.layout
	if not layout or y <= 2 or y >= V.rows then
		return nil
	end
	local action
	if y <= 2 + layout.pinned then
		action = layout.hits[y - 2] and { ranges = layout.hits[y - 2] }
	else
		action = layout.actions[y - 2 - layout.pinned + layout.scroll]
	end
	for _, r in ipairs(action and action.ranges or {}) do
		if x >= r.from and x <= r.to then
			return r.action
		end
	end
	return action and not action.ranges and action or nil
end

local function read_esc_byte()
	for _ = 1, 5 do
		local b = io.read(1)
		if b then
			return b
		end
		rex.sleep(0.002)
	end
	return nil
end

--- Reads the rest of an escape sequence that started with ESC, as a key name
--- or, for the mouse, a table.
local function escape()
	local intro = read_esc_byte()
	if intro ~= "[" and intro ~= "O" then
		return nil
	end
	local body = ""
	while #body < 32 do
		local b = read_esc_byte()
		if not b then
			return nil
		end
		body = body .. b
		if b:match("[@-~]") then
			break
		end
	end
	local button, x, y, kind = body:match("^<(%d+);(%d+);(%d+)([Mm])$")
	if button then
		return { button = tonumber(button), x = tonumber(x), y = tonumber(y), press = kind == "M" }
	end
	return ({ A = "up", B = "down", C = "right", D = "left", ["1;2A"] = "shift_up", ["1;2B"] = "shift_down", ["5~"] = "pageup", ["6~"] = "pagedown" })[body]
end

--- A key, or ESC to read the rest of its sequence. SGR mouse reports: bit 64
--- marks the wheel, and the low two bits the button.
function V.key(k)
	if k == "\27" then
		k = escape() or "escape"
	end
	if type(k) == "table" then
		local button = k.button % 4
		if k.button >= 64 and k.button < 128 and D.dash.focus == "chat" then
			D.scroll_chat(button == 0 and 3 or -3)
		elseif k.button >= 64 and k.button < 128 then
			V.scroll = math.max(0, V.scroll + (button == 0 and -3 or 3))
		elseif k.press and k.button < 32 and button == 0 then
			local action = V.hit(k.x, k.y)
			if action then
				D.act(action)
				V.reveal = true
			end
		end
		return
	end
	local page = math.max(1, V.rows - 6)
	if D.key(k) then
		V.reveal = true
	elseif k == "pagedown" or k == " " then
		V.scroll = V.scroll + page
	elseif k == "pageup" or k == "b" then
		V.scroll = math.max(0, V.scroll - page)
	end
end

if REX_FLOW_TEST then
	return V
end

-- Keys are read non-blocking (min 0 time 0). Modes 1000 and 1006 report
-- clicks and the wheel.
exec({ "/bin/sh", "-c", "stty -icanon -echo min 0 time 0 </dev/tty" })
io.write("\27[?1049h\27[?1000h\27[?1006h\27[?25l\27[2J")
sync_size()
local sized, typed, drawn, dirty = os.clock(), -1, 0, true
while true do
	local now = os.clock()
	if now - sized >= 1 then
		sized = now
		local ok, resized = pcall(sync_size)
		dirty = dirty or (ok and resized)
	end
	if now >= D.dash.due and now - typed >= 1 and spawn("refresh", D.refresh) then
		D.dash.due = now + D.interval
	end
	if step_tasks(0.02) then
		dirty = true
	end
	local k = io.read(1)
	if k then
		local ok, err = pcall(V.key, k)
		V.notice = not ok and tostring(err) or nil
		dirty, typed = true, os.clock()
	end
	if dirty and (not k or os.clock() - drawn >= 0.05) then
		dirty, drawn = false, os.clock()
		local ok, err = pcall(V.draw)
		if not ok then
			io.write("\27[H\27[2J" .. tostring(err))
		end
	end
	if not k then
		rex.sleep(0.05)
	end
end
