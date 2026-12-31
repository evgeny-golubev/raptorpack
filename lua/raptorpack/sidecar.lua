-- The dev.raptorpack.sidecar block: draws the snapshot the daemon writes for
-- its window under <state>/snap/ (snap.lua). It never changes Rex itself:
-- clicks run the raptorpack CLI, and the daemon acts. Folded boxes are kept
-- by id in self.state.folded and the scroll offset in self.state.scroll; the
-- Settings page or the help shows while self.cache.page is set. self.cache.picked is the
-- member just picked, until a snapshot selects it or lacks it, its select
-- fails, or a snapshot is written after its select's answer, when the last one
-- written was self.cache.answered.
-- self.cache.tabs is the tab list of the last snapshot, self.state.tab the
-- active tab's id (nil for Session), and self.state.tabs each tab's state.
-- self.cache.runs holds each Tasks tab's call mark (tab_runner.lua), and the
-- Prompts tab's. self.cache.prompts is what that tab shows: too much for the
-- state, which Rex saves with each change.
-- self.cache.ask is the id of the question selected in OPEN, self.cache.held
-- the number of the held request selected there, self.cache.hub_run the id of
-- the Hub run selected in AGENTS, and self.cache.routine the name of the
-- routine selected in ROUTINES; one at most.
-- self.cache.post is the post whose whole text CHAT shows.
local snap = require("extensions.raptorpack.snap")
local block_keys = require("extensions.raptorpack.keys")
local cli = require("extensions.raptorpack.cli")
local view = require("extensions.raptorpack.view")
local tabs = require("extensions.raptorpack.tabs")
local settings_page = require("extensions.raptorpack.settings_page")
local help_page = require("extensions.raptorpack.help_page")
local format = require("extensions.raptorpack.format")
local agents_open = require("extensions.raptorpack.box_agents_open")
local box_chat = require("extensions.raptorpack.box_chat")
local box_routines = require("extensions.raptorpack.box_routines")
local runner = require("extensions.raptorpack.tab_runner")

local index_of = format.index_of

local M = {}

M.flavor = "dev.raptorpack.sidecar"
M.POLL = 1 / snap.POLLS_PER_SECOND
-- Seconds between window lookups while the window has no snapshot file.
M.LOCATE = 5
M.TOAST = snap.TOAST

--- The session and window holding block `id`; it calls Rex, so only in a task.
-- target.resolve, not session.view: a block task's stream is attached to no
-- session, and session.view and list_blocks refuse it with 409 conflict.
function M.locate(id)
	local r = rex.call("target.resolve", { kinds = { "block" }, queries = { id } })
	local hit = r and r.results and r.results[1]
	local t = hit and hit.status == "resolved" and hit.target
	if t then
		return t.session_id, t.window_id
	end
end

local function path(self)
	return snap.dir(os.getenv) .. "/" .. snap.file_name(self.cache.window)
end

local function find_window(self)
	self:after(0, function()
		if self.cache.closed then
			return
		end
		local _, window = M.locate(self.id)
		if window and window ~= self.cache.window then
			self.cache.window = window
			self:redraw()
		end
	end)
end

local function members(self)
	local out = {}
	local list = view.data(self.cache.env).members
	for _, m in ipairs(type(list) == "table" and list or {}) do
		if type(m) == "table" and m.block then
			out[#out + 1] = m
		end
	end
	return out
end

local function listed(self, block)
	for _, m in ipairs(members(self)) do
		if m.block == block then
			return true
		end
	end
	return false
end

--- The member whose boxes the view draws: the selected one, else the first.
local function shown(self)
	local list = members(self)
	local at = list[1]
	for _, m in ipairs(list) do
		if m.block == view.data(self.cache.env).selected then
			at = m
		end
	end
	return at
end

--- The member whose OPEN shows, nil while OPEN is folded or another member is
--- picked.
local function open_member(self)
	local m = shown(self)
	if m and not (self.state.folded or {}).open and (self.cache.picked or m.block) == m.block then
		return m
	end
end

--- The id of the question OPEN shows, or nil.
local function ask_id(self)
	local ask = open_member(self) and agents_open.ask_of(view.data(self.cache.env))
	return ask and ask.id or nil
end

--- The numbers of the held requests OPEN shows.
local function held_ids(self)
	local m, out = open_member(self), {}
	if not m then
		return out
	end
	for _, h in ipairs(view.held_of(view.data(self.cache.env), m.name)) do
		out[#out + 1] = h.request
	end
	return out
end

--- The ids of the Hub runs AGENTS shows, none while another member is picked.
local function run_ids(self)
	local m = shown(self)
	if not m or (self.cache.picked and self.cache.picked ~= m.block) then
		return {}
	end
	return agents_open.run_ids(view.data(self.cache.env), view.clock(), self.state.folded or {})
end

--- The run with id `id` in the snapshot, or nil.
local function run_of(self, id)
	local list = view.data(self.cache.env).runs
	for _, r in ipairs(type(list) == "table" and list or {}) do
		if type(r) == "table" and r.id == id then
			return r
		end
	end
end

--- The names of the routines ROUTINES shows, whichever member is picked.
local function routine_names(self)
	return box_routines.names(view.data(self.cache.env), self.state.folded)
end

--- Selects the row whose self.cache[field] is `id`, or none without a field.
local function select_row(self, field, id)
	self.cache.ask, self.cache.held, self.cache.hub_run, self.cache.routine = nil, nil, nil, nil
	if field then
		self.cache[field] = id
	end
end

--- Clears the selected question, held request, run or routine once its box no
--- longer shows it.
local function drop_hidden(self)
	if self.cache.ask ~= ask_id(self) then
		self.cache.ask = nil
	end
	if self.cache.held and not index_of(held_ids(self), self.cache.held) then
		self.cache.held = nil
	end
	if self.cache.hub_run and not index_of(run_ids(self), self.cache.hub_run) then
		self.cache.hub_run = nil
	end
	if self.cache.routine and not index_of(routine_names(self), self.cache.routine) then
		self.cache.routine = nil
	end
end

--- Builds the tab list from the snapshot's settings, keeping each loaded
--- module. A tab turned off loses its state; showing it falls back to Session.
local function refresh_tabs(self)
	local loaded = {}
	for _, t in ipairs(self.cache.tabs or {}) do
		loaded[t.id] = t.mod
	end
	local list, on = tabs.list(view.data(self.cache.env).settings), {}
	for _, t in ipairs(list) do
		t.mod, on[t.id] = loaded[t.id], true
	end
	for id in pairs(self.state.tabs or {}) do
		if not on[id] then
			self.state.tabs[id] = nil
		end
	end
	if not on[self.state.tab] then
		self.state.tab = nil
	end
	self.cache.tabs = list
end

--- The active tab other than Session: its entry, module and state.
local function active(self)
	local list = self.cache.tabs or {}
	local t = list[tabs.index(list, self.state.tab)]
	local mod = t and t.id ~= "session" and tabs.load(t)
	if not mod then
		return nil
	end
	self.state.tabs = self.state.tabs or {}
	self.state.tabs[t.id] = self.state.tabs[t.id] or {}
	return t, mod, self.state.tabs[t.id]
end

--- The member whose details show, once its select is through.
local function target(self)
	local at = self.cache.picked or view.data(self.cache.env).selected
	local list = members(self)
	for _, m in ipairs(list) do
		if m.block == at then
			return m
		end
	end
	return list[1]
end

--- What tab `t`'s module draws from: the snapshot's data, for Tasks and
--- Reminders the view its calls keep in its state, or the prompts.
local function tab_data(self, t, ts)
	if t.module == "tab_tasks" then
		return ts.view
	elseif t.module == "tab_prompts" then
		local data, m = self.cache.prompts, target(self)
		if data then
			data.target = m and m.name
		end
		return data
	end
	return view.data(self.cache.env)
end

local function run_mark(self, id)
	self.cache.runs = self.cache.runs or {}
	self.cache.runs[id] = self.cache.runs[id] or {}
	return self.cache.runs[id]
end

--- The argv that lists tab `t`'s own data, nil for a tab without.
local function list_argv(t, mod)
	if t.module == "tab_tasks" then
		return mod.argv("list", "--cached")
	elseif t.module == "tab_prompts" then
		return mod.list_argv()
	end
end

--- Runs tasks or prompts argv for tab `t` through tab_runner, unless a call of that tab
--- runs (a toast says so, but not for a list); the view it prints goes into
--- the tab's state `ts`, an error into ts.notice and the toast.
local function tasks_call(self, t, ts, argv)
	local function after(delay, fn)
		return self:after(delay, fn)
	end
	local started = runner.start(run_mark(self, t.id), after, argv, function(data, err)
		if self.cache.closed then
			return
		end
		if data then
			ts.notice = nil
			if t.module == "tab_prompts" then
				self.cache.prompts = data
			else
				ts.view = data
			end
			self:redraw()
		else
			ts.notice = err
			snap.toast(self, err)
		end
	end)
	if not started and runner.verb(argv) ~= "list" then
		snap.toast(self, "A " .. argv[1] .. " call runs · try again when it ends")
	end
end

--- Asks for a text in a task and gives it to `done`, unless it's blank. Where
--- there is no text field, `hint` shows as the toast. self:input stays outside
--- pcall, as Rex calls fail inside it.
function M.ask_text(self, title, hint, done)
	if type(self.input) ~= "function" then
		snap.toast(self, hint)
		return
	end
	self:after(0, function()
		local text, err = self:input({ title = title, text = "" })
		if self.cache.closed then
			return
		end
		if err then
			snap.toast(self, hint)
		elseif type(text) == "string" and text:find("%S") then
			done(text)
		end
	end)
end

--- Asks for a new task's text, then runs argv with it.
local function ask_add(self, t, ts, argv)
	local hint = "Run raptorpack " .. table.concat(argv, " ") .. " TEXT"
	M.ask_text(self, "New task", hint, function(text)
		argv[#argv + 1] = text
		tasks_call(self, t, ts, argv)
	end)
end

--- Runs the shown tab's `list --cached` when it is due; nothing while the tab
--- or the Settings page hides it.
local function poll_tasks(self)
	if self.cache.page then
		return
	end
	local t, mod, ts = active(self)
	local argv = t and list_argv(t, mod)
	if argv and runner.due(run_mark(self, t.id)) then
		tasks_call(self, t, ts, argv)
	end
end

local function poll(self)
	local redraw = snap.poll(self, "sidecar", self.cache.window and path(self), function()
		refresh_tabs(self)
		local picked = self.cache.picked
		local selected = view.data(self.cache.env).selected
		local later = self.cache.answered and self.cache.env.seq > self.cache.answered
		if picked == selected or later or not listed(self, picked) then
			self.cache.picked = nil
		end
		drop_hidden(self)
	end)
	poll_tasks(self)
	-- The header's clock shows minutes.
	if redraw or os.date("%H:%M", view.clock()) ~= self.cache.minute then
		self:redraw()
	end
end

local function start(self)
	self.cache.started = true
	self.cache.monitor = snap.monitor.new()
	find_window(self)
	-- Not self:every, after which Rex draws the block again each time.
	self.cache.locator = rex.every(M.LOCATE, function()
		if not self.cache.window or not snap.read_seq(path(self) .. ".seq") then
			find_window(self)
		end
	end)
	self.cache.poller = rex.every(M.POLL, function()
		poll(self)
	end)
end

local function banner(self)
	return snap.banner(self.cache.env, self.cache.stale)
end

local function stop_ticker(self)
	if self.cache.ticker then
		self.cache.ticker:stop()
		self.cache.ticker = nil
	end
end

--- Opens page `kind`, "settings" or "help", or closes it when it shows;
--- closes any page without `kind`.
local function toggle_page(self, kind)
	local page = self.cache.page
	self.cache.page = kind and not (page and page.kind == kind) and { kind = kind, row = 1 } or nil
	self:redraw()
end

local function fold(self, id)
	local folded = self.state.folded or {}
	folded[id] = not folded[id] or nil
	self.state.folded = folded
	drop_hidden(self)
	self:redraw()
end

-- By the CLI's command, else cli.TIMEOUT.
local timeouts = {
	diff = cli.DIFF_TIMEOUT,
	answer = cli.TALK_TIMEOUT,
	cancel = cli.TALK_TIMEOUT,
	hub = cli.TALK_TIMEOUT,
	dashboard = cli.TALK_TIMEOUT,
	routine = cli.TALK_TIMEOUT,
	question = cli.TALK_TIMEOUT,
}

--- Runs each argv in turn in a task, stopping at the first failure, which
--- shows as the toast, then calls done(ok, err) if given. Calls run one after
--- another in the order made, so the last select wins.
function M.run_cli(self, list, done)
	local queue = self.cache.queue or {}
	self.cache.queue = queue
	queue[#queue + 1] = { list = list, done = done }
	if #queue > 1 then
		return
	end
	self:after(0, function()
		while queue[1] and not self.cache.closed do
			local item, ok, err = queue[1], true, nil
			for _, argv in ipairs(item.list) do
				ok, err = cli.run(argv, { timeout = timeouts[argv[1]] })
				if not ok then
					break
				end
			end
			-- cli.run stays outside pcall: Rex API calls fail inside it. A throw
			-- here must still drop the item, or it blocks every later call.
			local fine, thrown = pcall(function()
				if not self.cache.closed then
					if not ok then
						snap.toast(self, err)
					end
					if item.done then
						item.done(ok, err)
					end
				end
			end)
			table.remove(queue, 1)
			if not fine and not self.cache.closed then
				pcall(snap.toast, self, thrown)
			end
		end
	end)
end

local run_cli = M.run_cli

--- Switches Autopilot of agent pane `block`, if any; the mark changes with the
--- next snapshot.
function M.switch_autopilot(self, block)
	if not block then
		return
	end
	run_cli(self, { { "question", "autopilot", "toggle", "--agent", block } }, function(ok, err)
		if not ok then
			-- The command's name would leave no room for the reason.
			snap.toast(self, (err:gsub("^raptorpack question autopilot: ", "")))
		end
	end)
end

local function select_argv(self, agent)
	return { "select", "--sidecar", self.id, "--agent", agent }
end

--- Marks `agent` as picked and runs `list`, which starts with its select.
local function pick(self, agent, list)
	self.cache.picked = agent ~= view.data(self.cache.env).selected and agent or nil
	self.cache.answered = nil
	select_row(self)
	self:redraw()
	run_cli(self, list, function(ok)
		if self.cache.picked ~= agent then
			return
		end
		if ok then
			-- Not the last one read: a poll can be behind the file.
			self.cache.answered = snap.read_seq(path(self) .. ".seq") or 0
		else
			self.cache.picked = nil
			self:redraw()
		end
	end)
end

--- Shows member `agent`'s details and focuses its pane: select first, so the
--- details follow even when that pane already has the focus.
local function focus(self, agent)
	pick(self, agent, { select_argv(self, agent), { "focus", "--agent", agent } })
end

--- Opens the Dashboard at the shown member's tab, if there is one.
local function open_dashboard(self)
	local argv = { "dashboard", "--sidecar", self.id }
	local m = shown(self)
	if m then
		argv[#argv + 1] = "--for"
		argv[#argv + 1] = m.block
	end
	run_cli(self, { argv })
end

local function current(self)
	return self.cache.picked or view.data(self.cache.env).selected
end

--- Moves the selection `step` rows: from the shown member into its Hub runs,
--- its question, its held requests and then the routines, one at a time, and
--- past the last one to the next member, wrapping at the ends; the daemon shows
--- a member's details.
local function move(self, step)
	local rows, list = {}, members(self)
	for _, id in ipairs(run_ids(self)) do
		rows[#rows + 1] = { "hub_run", id }
	end
	if ask_id(self) then
		rows[#rows + 1] = { "ask", ask_id(self) }
	end
	for _, n in ipairs(held_ids(self)) do
		rows[#rows + 1] = { "held", n }
	end
	for _, name in ipairs(routine_names(self)) do
		rows[#rows + 1] = { "routine", name }
	end
	local at
	for i, r in ipairs(rows) do
		if self.cache[r[1]] == r[2] then
			at = i
		end
	end
	local to = at and at + step or step > 0 and 1
	if to and to <= #rows then
		-- Up from the first one leaves rows[0], nil: back to the member.
		local r = rows[to] or {}
		select_row(self, r[1], r[2])
		self.cache.reveal = r[1] == "routine" and "routine" or nil
		self:redraw()
		return
	end
	if #list < 2 then
		return
	end
	local at = current(self)
	local i = step > 0 and 0 or 1
	for k, m in ipairs(list) do
		if m.block == at then
			i = k
		end
	end
	local to = list[(i - 1 + step) % #list + 1].block
	pick(self, to, { select_argv(self, to) })
end

-- Rows a wheel notch scrolls.
local wheel_rows = 3

--- What keeps the scroll offset of the page or tab that shows.
local function scroller(self)
	local _, _, ts = active(self)
	return self.cache.page or ts or self.state
end

--- Scrolls what shows to row offset `to`, kept within the rows the last draw
--- had.
local function scroll_to(self, to)
	scroller(self).scroll = math.max(0, math.min(self.cache.bottom or 0, to))
	self:redraw()
end

local function scrolled(self)
	return scroller(self).scroll or 0
end

local function page_rows(self)
	return math.max(1, (self.cache.height or 2) - 1)
end

--- Opens the float in which the user answers question `id`.
local function answer_ask(self, id)
	run_cli(self, { { "question", "ask", id, "--block", self.id } })
end

--- Asks for the answer to held request `n`, then has the CLI post it as the
--- user's.
local function answer_held(self, n)
	local hint = "Answer with raptorpack answer " .. n .. " TEXT"
	M.ask_text(self, "Answer request " .. n, hint, function(text)
		run_cli(self, { { "answer", "--sidecar", self.id, "--", tostring(n), text } })
	end)
end

--- Shows or minimizes run `id`'s float; an ended run has none.
local function toggle_run(self, id)
	local r = run_of(self, id)
	if not r then
		return
	end
	if r.open then
		run_cli(self, { { "hub", "toggle", "--sidecar", self.id, "--", id } })
	elseif r.state == "running" then
		snap.toast(self, "The run has no float: raptorpack hub read " .. id)
	else
		snap.toast(self, "The run has ended: raptorpack hub read " .. id)
	end
end

--- The interactive Hub run in the picked member's pane, which AGENTS leaves
--- to MEMBERS, or nil.
local function member_run(self)
	local list, at = view.data(self.cache.env).runs, current(self)
	for _, r in ipairs(type(list) == "table" and list or {}) do
		if
			type(r) == "table"
			and at
			and r.block == at
			and r.kind == "interactive"
			and r.state == "running"
			and r.open
		then
			return r
		end
	end
end

local function stop_run(self, r)
	run_cli(self, { { "hub", "stop", "--sidecar", self.id, "--", r.id } })
end

--- Stops a member's run at the second x, as a member is always selected.
local function stop_member(self, r)
	local ask = "Press x again to stop " .. (r.name or r.id)
	if self.cache.toast and self.cache.toast.text == ask then
		self.cache.toast = nil
		self:redraw()
		stop_run(self, r)
	else
		snap.toast(self, ask)
	end
end

local function focus_index(self)
	return index_of(self.cache.boxes or {}, self.cache.focus)
end

--- Moves the focus `step` boxes on (first or last with none) and has the
--- next draw scroll its title into view.
local function focus_step(self, step)
	local list = self.cache.boxes or {}
	if #list == 0 then
		return
	end
	local i = focus_index(self)
	i = i and math.max(1, math.min(#list, i + step)) or step > 0 and 1 or #list
	self.cache.focus, self.cache.reveal = list[i], true
	self:redraw()
end

local function settings_items(self)
	local list = view.data(self.cache.env).settings
	return type(list) == "table" and list or nil
end

--- Has the CLI save the change `argv`, if any; the value on screen changes
--- with the next snapshot.
local function set(self, argv)
	if argv then
		run_cli(self, { argv })
	end
	self:redraw()
end

local function show_tab(self, i)
	local t = (self.cache.tabs or {})[i]
	self.state.tab = t and t.id ~= "session" and t.id or nil
	self.cache.page = nil
	local at, mod, ts = active(self)
	local argv = at and list_argv(at, mod)
	if argv then
		tasks_call(self, at, ts, argv)
	end
	self:redraw()
end

local function switch(self, step)
	local list = self.cache.tabs or {}
	if #list > 1 then
		local i = tabs.index(list, self.state.tab) + step
		show_tab(self, (i - 1) % #list + 1)
	end
end

--- Types prompt `p` into the shown agent's input and goes there, or with
--- `send` sends it and stays.
local function apply_prompt(self, p, send)
	local m = target(self)
	if not m then
		snap.toast(self, "No agent in this tab to give it to")
		return
	end
	local list = { { "message", "--sidecar", self.id, "--agent", m.block, "--", p.text } }
	if not send then
		table.insert(list[1], 2, "--insert")
		-- Its unsent text would else go out with the next line typed there.
		list[2] = { "focus", "--agent", m.block }
	end
	run_cli(self, list, function(ok)
		if ok and send then
			snap.toast(self, "Sent to " .. m.name)
		end
	end)
end

--- Runs what tab `t`'s key or click gave: "redraw", a { "diff", scope,
--- path } action, a tasks or prompts argv, or an action of tab_prompts.lua.
local function tab_result(self, result, t, ts)
	if result == "redraw" then
		self.cache.reveal = true
		self:redraw()
	elseif type(result) == "table" and result[1] == "diff" then
		self:redraw()
		run_cli(self, { { "diff", "--sidecar", self.id, "--scope", result[2], "--", result[3] } })
	elseif type(result) == "table" and result[1] == "apply" then
		apply_prompt(self, result[2], result[3])
	elseif type(result) == "table" and result[1] == "copy" then
		run_cli(self, { { "prompts", "copy", "--", result[2].id } }, function(ok)
			if ok then
				snap.toast(self, "Copied " .. result[2].title)
			end
		end)
	elseif type(result) == "table" and result[1] == "ask" then
		local argv = result[2]
		table.insert(argv, 4, "--block")
		table.insert(argv, 5, self.id)
		run_cli(self, { argv })
	elseif type(result) == "table" and result[1] == "prompts" then
		tasks_call(self, t, ts, result)
		self:redraw()
	elseif type(result) == "table" and result[1] == "tasks" then
		if runner.verb(result) == "add" then
			ask_add(self, t, ts, result)
		else
			tasks_call(self, t, ts, result)
		end
	end
end

--- Has key `name` act on the selected routine. False without one.
local function press_routine(self, name)
	local r = self.cache.routine and box_routines.find(view.data(self.cache.env), self.cache.routine)
	if r then
		box_routines.press(self, name, r, run_cli)
	end
	return r ~= nil
end

local session_keys = {
	up = function(self)
		move(self, -1)
	end,
	down = function(self)
		move(self, 1)
	end,
	pageup = function(self)
		scroll_to(self, scrolled(self) - page_rows(self))
	end,
	pagedown = function(self)
		scroll_to(self, scrolled(self) + page_rows(self))
	end,
	home = function(self)
		scroll_to(self, 0)
	end,
	["end"] = function(self)
		scroll_to(self, self.cache.bottom or 0)
	end,
	["["] = function(self)
		focus_step(self, -1)
	end,
	["]"] = function(self)
		focus_step(self, 1)
	end,
	z = function(self)
		if not focus_index(self) then
			focus_step(self, 1)
		end
		if focus_index(self) then
			fold(self, self.cache.focus)
		end
	end,
	enter = function(self)
		local agent = current(self)
		if press_routine(self, "enter") then
			return
		elseif self.cache.hub_run then
			toggle_run(self, self.cache.hub_run)
		elseif self.cache.ask then
			answer_ask(self, self.cache.ask)
		elseif self.cache.held then
			answer_held(self, self.cache.held)
		elseif member_run(self) then
			toggle_run(self, member_run(self).id)
		elseif agent then
			focus(self, agent)
		end
	end,
	x = function(self)
		local r = self.cache.hub_run and run_of(self, self.cache.hub_run)
		if r and r.state == "running" then
			stop_run(self, r)
		elseif self.cache.held then
			run_cli(self, { { "cancel", "--sidecar", self.id, "--", tostring(self.cache.held) } })
		elseif not press_routine(self, "x") and not r and not self.cache.ask and member_run(self) then
			stop_member(self, member_run(self))
		end
	end,
	space = function(self)
		press_routine(self, "space")
	end,
	r = function(self)
		press_routine(self, "r")
	end,
	e = function(self)
		press_routine(self, "e")
	end,
	A = function(self)
		M.switch_autopilot(self, (target(self) or {}).block)
	end,
}

-- Keys the sidecar keeps on every tab, as they scroll it.
local scroll_keys = { pageup = true, pagedown = true, home = true, ["end"] = true }

local function press_help(self, name)
	if name == "up" or name == "down" then
		scroll_to(self, scrolled(self) + (name == "up" and -1 or 1))
	elseif scroll_keys[name] then
		session_keys[name](self)
	end
end

--- The keys that work now, for the Session tab's footer.
local function footer_keys(self)
	local data = view.data(self.cache.env)
	local routine = self.cache.routine and box_routines.find(data, self.cache.routine)
	local run = self.cache.hub_run and run_of(self, self.cache.hub_run)
	if routine then
		return { "Enter open", "e edit", box_routines.x_hint(routine), "r run", box_routines.space_hint(routine) }
	elseif run then
		local keys = run.open and { "Enter show or hide" } or {}
		keys[#keys + 1] = run.state == "running" and "x stop" or nil
		return keys
	elseif self.cache.ask then
		return { "Enter answer", "A auto" }
	elseif self.cache.held then
		return { "Enter answer", "x cancel" }
	end
	local keys = { "[ ] box", "z fold" }
	local m = target(self)
	if m and m.agent == "claude" then
		table.insert(keys, 1, "A auto")
	end
	if member_run(self) then
		return format.concat({ "↑↓ select", "Enter show or hide", "x stop" }, keys)
	end
	return members(self)[1] and format.concat({ "↑↓ select", "Enter go" }, keys) or keys
end

local function press(self, name)
	local at, tab, state = active(self)
	local prompts = at and at.module == "tab_prompts" and not self.cache.page
	if prompts and state.typing then
		local result = tab.type(state, tab_data(self, at, state), name)
		if result then
			tab_result(self, result, at, state)
			return
		end
	end
	if name == "tab" then
		switch(self, 1)
	elseif name == "shift+tab" then
		switch(self, -1)
	elseif name == "," then
		toggle_page(self, "settings")
	elseif name == "?" and not active(self) then
		toggle_page(self, "help")
	elseif name == "escape" and not prompts then
		toggle_page(self)
	elseif name == "+" and not prompts then
		box_routines.ask_add(self, run_cli)
	elseif self.cache.page and self.cache.page.kind == "help" then
		press_help(self, name)
	elseif self.cache.page then
		local key = settings_page.keys[name]
		if key then
			set(self, key(self.cache.page, settings_items(self)))
		end
	else
		local t, mod, ts = active(self)
		if not t then
			if session_keys[name] then
				session_keys[name](self)
			end
		elseif scroll_keys[name] then
			session_keys[name](self)
		elseif mod.key then
			tab_result(self, mod.key(ts, tab_data(self, t, ts), name), t, ts)
		end
	end
end

-- No catch-all key exists, so every key a tab may use is declared.
local key_names = {
	"tab",
	"shift+tab",
	"enter",
	"escape",
	"space",
	"backspace",
	"delete",
	"up",
	"down",
	"left",
	"right",
	"pageup",
	"pagedown",
	"home",
	"end",
}
for ch in
	("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789[]?/-+=,.;:'\"`~!@#$%^&*(){}|<>_\\"):gmatch(".")
do
	key_names[#key_names + 1] = ch
end
local keys = {}
for _, name in ipairs(key_names) do
	keys[name] = function(self)
		self.cache.click = nil
		press(self, name)
	end
end

-- What a key does depends on the tab: these name its main use.
local bindable = {
	{ "tab", "Next Tab" },
	{ "shift+tab", "Previous Tab" },
	{ ",", "Settings" },
	{ "?", "Help" },
	{ "escape", "Close Settings or Help" },
	{ "up", "Select Previous" },
	{ "down", "Select Next" },
	{ "enter", "Open, Go to or Insert Selected" },
	{ "x", "Stop, Cancel, Skip, Delete or Complete Selected" },
	{ "space", "Switch Selected On or Off" },
	{ "r", "Run Routine or Refresh Tasks" },
	{ "e", "Edit Routine or Prompt" },
	{ "A", "Switch Autopilot" },
	{ "+", "Add Routine or Prompt" },
	{ "[", "Previous Box" },
	{ "]", "Next Box" },
	{ "z", "Fold Box" },
	{ "left", "Previous Scope or Value" },
	{ "right", "Next Scope or Value" },
	{ "t", "List or Tree of Changes" },
	{ "a", "Add Task or Prompt" },
	{ "/", "Search Prompts" },
	{ "s", "Send Prompt" },
	{ "c", "Copy Prompt" },
	{ "pageup", "Page Up" },
	{ "pagedown", "Page Down" },
	{ "home", "Scroll to Top" },
	{ "end", "Scroll to Bottom" },
}

--- True while the shown turn (`turn.at` without `ms`), one of its
--- subagents, a Hub run it opened (`external`) or Autopilot's clock runs.
function M.running(data, now)
	local turn = type(data.turn) == "table" and data.turn or {}
	local ask = agents_open.ask_of(data)
	if tonumber(turn.at) and turn.ms == nil or ask and ask.ends then
		return true
	end
	for _, a in ipairs(type(data.agents) == "table" and data.agents or {}) do
		if type(a) == "table" and agents_open.running(a, now) then
			return true
		end
	end
	for _, r in ipairs(type(data.runs) == "table" and data.runs or {}) do
		if type(r) == "table" and r.external and r.state == "running" then
			return true
		end
	end
	return false
end

--- Redraws every second, for the running clocks, until nothing runs.
local function start_ticker(self)
	self.cache.ticker = rex.every(1, function()
		if self.cache.closed or not M.running(view.data(self.cache.env), view.clock()) then
			stop_ticker(self)
		else
			self:redraw()
		end
	end)
end

--- The Session rows and the gear's index in them, if it isn't on the tab bar.
--- LOG fits in `height` rows.
local function session_rows(self, cols, no_gear, height)
	local t = self.cache.toast
	return view.rows(self.cache.env, cols, {
		folded = self.state.folded,
		banner = banner(self),
		toast = t and t.text,
		focus = self.cache.focus,
		picked = self.cache.picked,
		no_gear = no_gear,
		ask = self.cache.ask,
		held = self.cache.held,
		run = self.cache.hub_run,
		routine = self.cache.routine,
		post = self.cache.post,
		height = height,
	})
end

M.type = {
	name = M.flavor,
	title = "RaptorPack",
	draw = function(self, frame)
		if not self.cache.started then
			start(self)
		end
		local drawn = {}
		local cols = frame.width
		self.cache.width, self.cache.drawn, self.cache.gear_row, self.cache.bar = cols, drawn, nil, nil
		self.cache.minute = os.date("%H:%M", view.clock())
		-- In the cache, as Rex saves each change of the state to disk.
		self.cache.drawn_seq = self.cache.env and self.cache.env.seq
		local list = self.cache.tabs or tabs.list()
		-- The settings button ends the tab bar, else the clock row. An empty
		-- row parts the bar from the page.
		local top = 0
		if #list > 1 and cols >= 1 then
			drawn[1], self.cache.bar = tabs.bar(list, tabs.index(list, self.state.tab), cols, { view.gear_span })
			format.print_row(frame, 1, drawn[1])
			top = 2
		end
		local height = math.max(0, frame.height - top)
		local function show(rows, from)
			for y = 1, math.min(height, #rows - from) do
				drawn[y + top] = rows[y + from]
				format.print_row(frame, y + top, rows[y + from])
			end
		end
		-- Keeps the last row for `row`, which stays while the rest scrolls.
		local function put_footer(row)
			if height > 1 then
				drawn[top + height] = row
				format.print_row(frame, top + height, row)
				height = height - 1
			end
		end
		if self.cache.page then
			if cols < 1 then
				return
			end
			local page, rows = self.cache.page, nil
			if page.kind == "help" then
				rows = help_page.rows(cols, #list > 1)
				put_footer(help_page.footer(cols, { "↑↓ scroll" }, "Esc close"))
			else
				rows = settings_page.rows(page, settings_items(self), cols)
			end
			local t = self.cache.toast
			local header = view.sidecar_header(view.data(self.cache.env), cols, top > 0)
			rows = format.concat({ header }, view.notices(cols, nil, t and t.text), rows)
			self.cache.bottom, self.cache.height = math.max(0, #rows - height), height
			local scroll = math.min(page.scroll or 0, self.cache.bottom)
			page.scroll = scroll
			self.cache.gear_row = top == 0 and scroll == 0 and 1 or nil
			show(rows, scroll)
			return
		end
		local t, mod, ts = active(self)
		if t then
			local rows, pinned, targets = mod.rows(ts, tab_data(self, t, ts), cols)
			local toast = self.cache.toast
			local notices = view.notices(cols, nil, toast and toast.text)
			-- index maps a drawn row back to the module's, for its clicks.
			local index = {}
			for i = 1, #rows do
				index[#notices + i] = i
			end
			rows = format.concat(notices, rows)
			pinned = math.min((pinned or 0) + #notices, height)
			local body = height - pinned
			local bottom = math.max(0, #rows - pinned - body)
			local scroll = ts.scroll or 0
			local sel = targets and targets.selected
			if self.cache.reveal and sel then
				sel = sel + #notices - pinned
				scroll = math.max(math.min(scroll, sel - 1), sel - body)
			end
			self.cache.reveal = nil
			scroll = math.max(0, math.min(bottom, scroll))
			ts.scroll, self.cache.bottom, self.cache.height = scroll, bottom, body
			local shown, at = {}, {}
			for i = 1, pinned do
				shown[i], at[i + top] = rows[i], index[i]
			end
			for i = pinned + 1 + scroll, math.min(#rows, scroll + height) do
				shown[#shown + 1] = rows[i]
				at[#shown + top] = index[i]
			end
			self.cache.tab_rows = at
			show(shown, 0)
			return
		end
		put_footer(help_page.footer(cols, footer_keys(self)))
		local rows, gear = session_rows(self, cols, top > 0, height)
		local boxes = {}
		-- The rows to keep in view: the selected routine's, the opened post's or
		-- the focused title.
		local routine, post, from, to = self.cache.reveal == "routine", self.cache.reveal == "post", nil, nil
		for i, row in ipairs(rows) do
			if row.box then
				boxes[#boxes + 1] = row.box
				if row.box == self.cache.focus and not routine and not post then
					from, to = i, i
				end
			end
			if
				routine and row.routine and row.routine == self.cache.routine
				or post and self.cache.post and box_chat.post_at(row, 3) == self.cache.post
			then
				from, to = from or i, i
			end
		end
		self.cache.boxes = boxes
		local bottom = math.max(0, #rows - height)
		local scroll = self.state.scroll or 0
		if self.cache.reveal and from then
			scroll = math.min(math.max(scroll, to - height), from - 1)
		end
		self.cache.reveal = nil
		scroll = math.max(0, math.min(bottom, scroll))
		self.state.scroll, self.cache.bottom, self.cache.height = scroll, bottom, height
		if gear and gear > scroll and gear <= scroll + height then
			self.cache.gear_row = gear - scroll
		end
		show(rows, scroll)
		local data = view.data(self.cache.env)
		if not self.cache.ticker and not self.cache.closed and M.running(data, view.clock()) then
			start_ticker(self)
		end
	end,
	close = function(self)
		self.cache.closed = true
		stop_ticker(self)
		for _, key in ipairs({ "poller", "locator" }) do
			if self.cache[key] then
				self.cache[key]:stop()
				self.cache[key] = nil
			end
		end
	end,
	keys = keys,
	-- Only for a search in other scripts, as `keys` has all others.
	key = function(self, ev)
		local t, _, ts = active(self)
		if t and t.module == "tab_prompts" and ts.typing and #ev.key > 1 and not keys[ev.key] then
			press(self, ev.key)
		end
	end,
	on = {
		mouse = function(self, ev)
			if not ev then
				return
			end
			if ev.kind == "wheel" and ev.dy and not (self.cache.page and self.cache.page.kind == "settings") then
				self.cache.click = nil
				scroll_to(self, scrolled(self) + ev.dy * wheel_rows)
				return
			end
			if ev.kind ~= "press" or ev.button ~= "left" then
				return
			end
			-- The gear is the header's last cell; the one before it counts too,
			-- so it is easier to hit.
			if ev.y == self.cache.gear_row and ev.x >= (self.cache.width or 0) - 1 then
				toggle_page(self, "settings")
				return
			end
			if ev.y == 1 and self.cache.bar then
				self.cache.click = nil
				local hit = tabs.hit(self.cache.bar, ev.x)
				if hit == view.gear_span.id then
					toggle_page(self, "settings")
				elseif hit then
					show_tab(self, hit)
				end
				return
			end
			local drawn = (self.cache.drawn or {})[ev.y]
			if drawn and drawn.help then
				self.cache.click = nil
				toggle_page(self, "help")
				return
			end
			local t, mod, ts = active(self)
			if self.cache.page then
				if self.cache.page.kind == "help" then
					return
				end
				set(self, settings_page.click(self.cache.page, settings_items(self), drawn))
				return
			elseif t then
				local i = (self.cache.tab_rows or {})[ev.y]
				if i and mod.click then
					tab_result(self, mod.click(ts, tab_data(self, t, ts), i, ev.x), t, ts)
				end
				return
			end
			local row = block_keys.clicked_row(self, self.cache.drawn, ev.x, ev.y)
			if row and box_chat.on_dashboard(row, ev.x) then
				open_dashboard(self)
			elseif row and box_routines.on_add(row, ev.x) then
				box_routines.ask_add(self, run_cli)
			elseif row and box_chat.post_at(row, ev.x) then
				local post = box_chat.post_at(row, ev.x)
				self.cache.post = post ~= self.cache.post and post or nil
				self.cache.reveal = "post"
				self:redraw()
			elseif row and row.box then
				fold(self, row.box)
			elseif row and row.agent then
				focus(self, row.agent)
			elseif row and row.run then
				select_row(self, "hub_run", row.run)
				self:redraw()
				toggle_run(self, row.run)
			elseif row and row.ask then
				select_row(self, "ask", row.ask)
				self:redraw()
				answer_ask(self, row.ask)
			elseif row and row.held then
				select_row(self, "held", row.held)
				self:redraw()
				answer_held(self, row.held)
			elseif row and row.routine then
				local again = row.routine == self.cache.routine
				select_row(self, "routine", row.routine)
				self:redraw()
				if again then
					press_routine(self, "enter")
				end
			end
		end,
	},
	methods = {
		sidecar_press = block_keys.method("Press a Sidecar Key", bindable, keys),
		state = function(self)
			return {
				window = self.cache.window,
				seq = self.cache.monitor and self.cache.monitor.seq,
				banner = banner(self),
				drawn_seq = self.cache.drawn_seq,
			}
		end,
	},
}

rex.block_type(M.type)

return M
