-- The dev.raptorpack.routine block: a float that asks the user about routines,
-- and adds or edits a prompt of the Prompts tab.
-- The daemon opens it with options = { action, name, session, session_id, back },
-- where `back` is the pane that had the focus, see `raptorpack routine ask`. It asks add and edit step by step
-- (routine_steps.lua, prompt_steps.lua), and the others with a list.
--
-- self.state outlives a config reload and a restart of Rex:
--   kind, action     "prompt" and "add" for the action "add-prompt"; else no kind
--   name             as in the options, or what the user picked; a prompt's ID
--   values, done     the answers by step id, and which of them are checked
--   before           an edited routine's answers as they were
--   at               the id of the step that is asked, or "save"
--   row              the selected item
--   why              what went wrong
--   leaving          true while Esc asks whether to drop the answers
-- self.cache.form is what `raptorpack routine form` gave, self.cache.field the
-- text field, and self.cache.above and below the lines of the prompt around it.
-- self.cache.queue has what the user typed while an answer was checked.
local cli = require("extensions.raptorpack.cli")
local f = require("extensions.raptorpack.format")
local steps = require("extensions.raptorpack.routine_steps")
local prompt_steps = require("extensions.raptorpack.prompt_steps")
local violet = require("extensions.raptorpack.box_routines").colour
local c = f.colours

local M = {}

M.flavor = "dev.raptorpack.routine"
-- Seconds between looks at what is missed, and until typed text is saved.
M.POLL, M.SAVE = 3, 1

local suggested = 6 -- folders
local label_width = 11
local step_prefix, item_prefix, key_prefix = "step:", "item:", "key:"

local function home()
	return os.getenv("HOME")
end

--- The steps of what the float is about.
local function plan(st)
	return st.kind == "prompt" and prompt_steps or steps
end

local function by_steps(st)
	return st.action == "add" or st.action == "edit" and st.name ~= ""
end

--- Runs `task` while the float takes no other answers.
function M.busy(self, task)
	local cache = self.cache
	if cache.busy then
		return
	end
	cache.busy = true
	self:after(0, function()
		task()
		cache.busy = false
		local queue = cache.queue or {}
		cache.queue = nil
		if not cache.closed then
			for _, typed in ipairs(queue) do
				typed()
			end
			self:redraw()
		end
	end)
end

local busy = M.busy

--- Does `typed` now, or once the answer that is checked is in. Only a step's
--- keys wait: in a list the item they were for can be gone.
local function in_turn(self, typed)
	local cache = self.cache
	if not cache.busy then
		typed()
	elseif by_steps(self.state) then
		cache.queue = f.concat(cache.queue or {}, { typed })
	end
end

--- The first line of what `raptorpack` said, without the command's name.
function M.reason(err)
	local line = tostring(err):match("[^\n]+") or "it failed"
	return line:match("^raptorpack %l+ %l+: (.+)$") or line
end

--- Runs `raptorpack argv...`; false and state.why when it failed.
local function call(self, argv)
	local ok, err = cli.run(argv, { timeout = argv[1] == "prompts" and cli.TIMEOUT or cli.TALK_TIMEOUT })
	if not ok then
		self.state.why = M.reason(err)
	end
	return ok
end

--- Closes the float. Rex would give its focus to any pane of the tab.
function M.leave(self)
	if self.cache.closed then
		return
	end
	self.cache.closed = true
	self:after(0, function()
		local at = { session_id = self.options.session_id }
		local answer = rex.call("session.view", at)
		for _, tab in ipairs(answer and (answer.view or answer).windows or {}) do
			if tab.focused_block_id == self.id then
				at.block_id = self.options.back
				rex.call("session.focus_block", at)
			end
		end
		self:close()
	end)
end

local leave = M.leave

-- Steps -------------------------------------------------------------------

local function step_of(self)
	return plan(self.state).find(self.state.at)
end

--- What the user has given in the step that is asked.
local function given(self)
	local step, cache, row = step_of(self), self.cache, self.state.row
	if step.items then
		return step.items[row] and step.items[row].id
	end
	local text = cache.field.text
	if step.kind == "folder" then
		return row > 0 and cache.folders[row] or steps.full_path(text, home())
	end
	return table.concat(f.concat(cache.above, { text }, cache.below), "\n")
end

--- The open folders that have the typed text, for the list under the field.
local function filter(self)
	local text, found = self.cache.field.text:lower(), {}
	for _, folder in ipairs(self.cache.form.folders or {}) do
		if #found < suggested and f.short_path(folder, home()):lower():find(text, 1, true) then
			found[#found + 1] = folder
		end
	end
	self.cache.folders = found
end

--- Gives the step of state.at its field.
local function open_step(self)
	local st, cache, step = self.state, self.cache, step_of(self)
	cache.field, cache.above, cache.below = nil, {}, {}
	if not step or step.items then
		return
	end
	local text = st.values[step.id] or step.id == "date" and steps.tomorrow() or ""
	if step.kind == "lines" then
		for line in (text .. "\n"):gmatch("([^\n]*)\n") do
			cache.above[#cache.above + 1] = line
		end
		text = table.remove(cache.above)
	elseif step.kind == "folder" then
		text = f.short_path(text, home())
	end
	cache.field = rex.tui.field({ text = text })
	if step.kind == "folder" then
		filter(self)
	end
end

local function enter_step(self, id)
	local st = self.state
	st.at, st.why, st.row = id, nil, 1
	local step = step_of(self)
	for i, item in ipairs(step and step.items or {}) do
		if item.id == st.values[id] then
			st.row = i
		end
	end
	if id == "folder" and (st.values.folder or ""):sub(1, 1) == "/" then
		st.row = 0 -- the text, not an open folder
	end
	open_step(self)
end

--- Keeps what was typed when the user goes to another step.
local function leave_step(self)
	local st, step = self.state, step_of(self)
	if not step or step.items then
		return
	end
	local value = given(self)
	if step.kind == "folder" and st.row > 0 then
		value = steps.full_path(self.cache.field.text, home())
	end
	if value ~= (st.values[step.id] or "") then
		st.values[step.id] = value
		-- The binary checks an edit only when it's saved.
		st.done[step.id] = st.action == "edit" and not (step.check and step.check(value)) or nil
	end
end

local function go(self, id)
	leave_step(self)
	enter_step(self, id)
end

local function index_of_step(list, id)
	for i, step in ipairs(list) do
		if step.id == id then
			return i
		end
	end
	return #list + 1
end

--- The step after the one that is asked: in a new routine the next one without an
--- answer.
local function next_step(self)
	local st = self.state
	local list = plan(st).list(st.action, st.values)
	local at = index_of_step(list, st.at)
	if st.action == "edit" then
		return list[at + 1] and list[at + 1].id or "save"
	end
	for k = 1, #list do
		local step = list[(at + k - 1) % #list + 1]
		if not st.done[step.id] then
			return step.id
		end
	end
	return "save"
end

--- Takes the answer of the step that is asked, and then runs `after`. Runs in a task.
local function take(self, after)
	local st, step = self.state, step_of(self)
	if step then
		local value = given(self)
		local why = value == nil and "pick one" or step.check and step.check(value)
		if why then
			st.why = why
			return
		end
		st.values[step.id], st.done[step.id], st.why = value, true, nil
		if
			st.action == "add"
			and not st.kind
			and not call(self, steps.add_argv(st.values, st.done, self.options.session, true))
		then
			st.done[step.id] = nil
			return
		end
	end
	after()
end

local function forward(self)
	busy(self, function()
		take(self, function()
			enter_step(self, next_step(self))
		end)
	end)
end

local function save(self)
	busy(self, function()
		take(self, function()
			local st = self.state
			for _, step in ipairs(plan(st).list(st.action, st.values)) do
				if not st.done[step.id] then
					enter_step(self, step.id)
					return
				end
			end
			enter_step(self, "save")
			local argv
			if st.action == "add" then
				argv = plan(st).add_argv(st.values, st.done, self.options.session)
			else
				argv = plan(st).edit_argv(st.name, st.before, st.values)
			end
			if not argv or call(self, argv) then
				leave(self)
			end
		end)
	end)
end

local function back(self)
	local list = plan(self.state).list(self.state.action, self.state.values)
	local before = list[index_of_step(list, self.state.at) - 1]
	if before then
		go(self, before.id)
	end
end

--- True when closing the float would lose something.
local function changed(self)
	local st = self.state
	if not by_steps(st) or not st.values then
		return false
	end
	leave_step(self)
	for id, value in pairs(st.values) do
		if value ~= (st.before and st.before[id] or "") then
			return true
		end
	end
	return false
end

-- Lists -------------------------------------------------------------------

--- What a list asks: its title, items, and what Enter does with one.
local function list_of(self)
	local st, form = self.state, self.cache.form
	local routines = form.routines or {}
	local list = { items = {}, facts = {}, enter = "choose" }
	if st.action == "missed" then
		list.title, list.enter = "MISSED ROUTINES", "run"
		for i, r in ipairs(routines) do
			list.items[i] = { id = r.name, title = r.name, about = "missed " .. form.missed[i] }
		end
	elseif st.name == "" then
		list.title = ({ edit = "EDIT", delete = "DELETE", run = "RUN" })[st.action] .. " WHICH ROUTINE?"
		for i, r in ipairs(routines) do
			local about = r.agent .. " in " .. f.short_path(r.folder, home()) .. (r.enabled and "" or ", off")
			list.items[i] = { id = r.name, title = r.name, about = about }
		end
		list.empty = "No routines yet"
	elseif st.action == "delete" then
		list.title = "DELETE " .. st.name .. "?"
		list.items = {
			{ id = "yes", title = "Delete", about = "with its runs and their answers" },
			{ id = "no", title = "Keep" },
		}
	else
		local r, run = routines[1] or {}, st.action == "run"
		list.title = (run and "RUN " or "SWITCH ON ") .. st.name .. "?"
		list.facts = form.facts or {}
		list.by = form.seen and r.added_by .. " added it, and it never ran. This is what it does:"
		local about = run and "starts it once, and its schedule stays as it is"
			or r.schedule == "" and "it has no schedule, so it still only starts by hand"
			or "it then starts by its schedule"
		list.items = {
			{ id = "yes", title = run and "Run now" or "Switch on", about = about },
			{ id = "no", title = "Leave it", about = "changes nothing" },
		}
	end
	return list
end

--- Reads what the float shows. Runs in a task.
local function load(self)
	local st = self.state
	local argv, timeout = { "routine", "form", st.action, "--block", self.id }, cli.TALK_TIMEOUT
	if st.kind then
		argv, timeout = { "prompts", "show", "--json" }, cli.TIMEOUT
	end
	if st.name ~= "" then
		argv[#argv + 1] = "--"
		argv[#argv + 1] = st.name
	end
	local form, err = {}, nil
	if not st.kind or st.action == "edit" then
		form, err = cli.json(argv, { timeout = timeout })
	end
	if not form then
		self.cache.failed = tostring(err):match("[^\n]+")
		return
	end
	self.cache.form, self.cache.failed = form, nil
	if by_steps(st) and not st.values then
		st.values, st.done = {}, {}
		if st.action == "edit" then
			local old = st.kind and form or form.routines[1]
			st.values, st.before = plan(st).values(old), plan(st).values(old)
			for id in pairs(st.values) do
				st.done[id] = true
			end
		end
		enter_step(self, plan(st).list(st.action, st.values)[1].id)
	elseif by_steps(st) then
		open_step(self)
	elseif st.action == "missed" then
		st.row = math.min(st.row, #(form.routines or {}))
		if st.row == 0 then
			leave(self)
		end
	end
end

--- Runs or skips the missed starts of `names`.
local function settle(self, names, verb)
	busy(self, function()
		self.state.why = nil
		for _, name in ipairs(names) do
			local argv = { "routine", verb, "--", name }
			if verb == "run" then
				table.insert(argv, 3, "--no-wait")
			end
			call(self, argv)
		end
		load(self)
	end)
end

local function names_of(items)
	local names = {}
	for i, item in ipairs(items) do
		names[i] = item.id
	end
	return names
end

local function run_argv(self)
	local st, seen = self.state, self.cache.form.seen
	if st.action == "delete" then
		return { "routine", "delete", "--", st.name }
	end
	local argv = { "routine", st.action }
	if st.action == "run" then
		argv[#argv + 1] = "--no-wait"
	end
	if seen then
		argv[#argv + 1] = "--seen"
		argv[#argv + 1] = seen
	end
	return f.concat(argv, { "--", st.name })
end

local function choose(self)
	local st = self.state
	local item = list_of(self).items[st.row]
	if not item then
		return
	elseif st.action == "missed" then
		settle(self, { item.id }, "run")
	elseif item.id == "no" and st.name ~= "" then
		leave(self)
	else
		busy(self, function()
			local picked = st.name == ""
			st.why = nil
			if picked then
				st.name, st.row = item.id, 1
				load(self)
			end
			-- A run of the user's own routine needs no second question.
			if picked and (st.action ~= "run" or self.cache.form.seen) then
				return
			end
			if call(self, run_argv(self)) then
				leave(self)
			else
				load(self) -- an agent may have changed it
			end
		end)
	end
end

-- Drawing -----------------------------------------------------------------

local function why_rows(out, st, n, indent)
	for _, row in ipairs(f.wrap(st.why or "", n, { { indent } }, { { indent } })) do
		row[#row][2] = c.red
		out[#out + 1] = row
	end
end

local function item_rows(out, items, st, n, indent)
	for i, item in ipairs(items) do
		local picked = i == st.row
		local row = {
			{ indent .. (picked and "▸ " or "  "), c.bold },
			{ f.one_line(item.title), picked and { reverse = true } or nil },
			{ item.about and "  " .. f.one_line(item.about) or "", c.dim },
		}
		out[#out + 1] = f.with_id(f.fit(row, n), item_prefix .. i)
	end
end

--- The rows of the steps, and the first and last one to keep in view.
local function step_rows(self, n)
	local st, cache, out = self.state, self.cache, {}
	local indent = string.rep(" ", label_width + 2)
	local first, last = 1, 1
	local list = plan(st).list(st.action, st.values)
	for _, step in ipairs(list) do
		local at = step.id == st.at
		local mark = at and { "▸ ", c.bold } or st.done[step.id] and { "✓ ", c.mint } or { "  " }
		local head = { mark, { step.label .. string.rep(" ", label_width - #step.label), at and c.bold or c.dim } }
		if not at then
			local value = steps.shown(step, st.values[step.id] or "", home())
			out[#out + 1] = f.with_id(f.fit(f.concat(head, { { value } }), n), step_prefix .. step.id)
		else
			first = #out + 1
			if step.items then
				out[#out + 1] = head
				item_rows(out, step.items, st, n, "  ")
			else
				for _, line in ipairs(cache.above) do
					out[#out + 1] = f.concat(head, { { f.one_line(line) } })
					head = { { indent } }
				end
				if #cache.above + #cache.below > 0 then
					first = #out + 1
				end
				local room = math.max(1, n - f.width(head))
				out[#out + 1] = f.concat(head, { { string.rep(" ", room), nil, id = "field" } })
				last = #out
				for _, line in ipairs(cache.below) do
					out[#out + 1] = { { indent }, { f.one_line(line) } }
				end
				if cache.field.text == "" and #cache.above + #cache.below == 0 then
					out[#out + 1] = { { indent }, { step.hint, c.dim } }
				end
				if step.kind == "folder" then
					local items = {}
					for i, folder in ipairs(cache.folders) do
						items[i] = { title = f.short_path(folder, home()) }
					end
					item_rows(out, items, st, n, string.rep(" ", label_width))
				end
			end
			why_rows(out, st, n, indent)
			if #cache.below == 0 then
				last = #out
			end
		end
	end
	local at = st.at == "save"
	local label = st.action == "add" and " Add " .. (st.kind or "routine") .. " " or " Save changes "
	out[#out + 1] = {}
	out[#out + 1] = {
		{ at and "▸ " or "  ", c.bold },
		{ label, at and { reverse = true, fg = violet.fg } or c.dim, id = step_prefix .. "save" },
	}
	if at then
		first = #out
		why_rows(out, st, n, "  ")
		last = #out
	end
	return out, first, last, index_of_step(list, st.at), #list
end

--- The keys under the box, each a link that presses it.
local function hints(self, list)
	local st = self.state
	if st.leaving then
		return { { "Drop your answers?", nil, c.yellow }, { "Esc drop", "esc" }, { "Enter keep", "enter" } }
	elseif not self.cache.form then
		return { { "Esc close", "esc" } }
	elseif st.action == "missed" then
		return {
			{ "Enter run", "enter" },
			{ "x skip", "x" },
			{ "R run all", "R" },
			{ "S skip all", "S" },
			{ "Esc later", "esc" },
		}
	elseif not by_steps(st) then
		return { { "Enter " .. list.enter, "enter" }, { "↑↓ select" }, { "Esc close", "esc" } }
	end
	local out = { { st.at == "save" and "Enter save" or "Enter next", "enter" }, { "Shift+Tab back", "shift+tab" } }
	if st.at ~= "save" and st.action == "edit" then
		out[#out + 1] = { "Ctrl+S save", "ctrl+s" }
	end
	out[#out + 1] = { "Esc close", "esc" }
	return out
end

--- The float's rows. One has a span with the id "field", where the text field goes.
function M.rows(self, cols, height)
	local st, cache = self.state, self.cache
	local title, right, list = "ROUTINE", {}, nil
	local body, first, last = {}, 1, 1
	local n = cols < f.box_min and cols or cols - 4
	local room = math.max(1, height - 4)
	if not cache.form then
		for _, row in ipairs(f.wrap(cache.failed or "Loading…", n)) do
			body[#body + 1] = row
		end
	elseif by_steps(st) then
		local name = st.kind and st.before and st.before.title or st.name
		title = st.action == "add" and "ADD " .. (st.kind or "routine"):upper() or "EDIT " .. f.one_line(name)
		local at, count
		body, first, last, at, count = step_rows(self, n)
		right = { { at > count and count .. " steps" or "step " .. at .. " of " .. count, c.dim } }
	else
		list = list_of(self)
		title, right = f.one_line(list.title), #list.items > 2 and { { tostring(#list.items), c.dim } } or {}
		item_rows(body, list.items, st, n, "")
		if list.empty and #list.items == 0 then
			body[1] = { { list.empty, c.dim } }
		end
		first, last = st.row, st.row
		why_rows(body, st, n, "  ")
		if #list.facts > 0 then
			local facts = f.wrap(list.by, n)
			for _, fact in ipairs(list.facts) do
				local gap = string.rep(" ", math.max(1, label_width - #fact[1]))
				local rows = f.wrap(fact[2], n, { { fact[1] .. gap, c.dim } }, { { string.rep(" ", label_width) } })
				facts = f.concat(facts, rows)
			end
			-- The choices stay in view.
			local left = math.max(1, room - #body - 1)
			cache.scroll = math.max(0, math.min(cache.scroll or 0, #facts - left))
			if #facts > left then
				right = { { "PgUp PgDn scroll", c.dim } }
			end
			body[#body + 1] = {}
			for i = cache.scroll + 1, math.min(#facts, cache.scroll + left) do
				body[#body + 1] = facts[i]
			end
			last = #body
		end
	end
	if #body > room then
		body = f.window(body, room, first, last)
	end
	local out = f.top_section(cols, violet, title, right, function()
		return body
	end, { focus = true })
	out[#out + 1] = {}
	local parts = {}
	for i, hint in ipairs(hints(self, list)) do
		parts[i] = { { hint[1], hint[3] or c.dim, id = hint[2] and key_prefix .. hint[2] } }
	end
	f.flow(out, parts, cols)
	return out
end

local function draw_field(frame, y, row, field)
	local x = 0
	for _, span in ipairs(row) do
		local width = rex.text.width(span[1])
		if span.id == "field" then
			-- Each cut gives both parts, the left or upper one first.
			local _, below = frame:cut_top(y - 1)
			local line = y > 1 and below or frame
			line = line:cut_top(1)
			local _, right = line:cut_left(x)
			local cell = x > 0 and right or line
			cell = cell:cut_left(width)
			cell:field(field)
			return
		end
		x = x + width
	end
end

--- Prints the rows, with the text field in its place, and keeps them for the clicks.
function M.print(self, frame, rows)
	self.cache.lines = rows
	for y, row in ipairs(rows) do
		f.print_row(frame, y, row)
		if self.cache.field and not self.state.leaving then
			draw_field(frame, y, row, self.cache.field)
		end
	end
end

-- Keys --------------------------------------------------------------------

local function select_row(self, step, count, least)
	self.state.row = math.max(least, math.min(count, self.state.row + step))
end

local function press_step(self, key, ev)
	local st, cache, step = self.state, self.cache, step_of(self)
	local count = step and (step.items and #step.items or step.kind == "folder" and #cache.folders) or 0
	local lines = step and step.kind == "lines"
	if key == "ctrl+s" then
		save(self)
	elseif lines and key == "up" and #cache.above > 0 then
		table.insert(cache.below, 1, cache.field.text)
		cache.field = rex.tui.field({ text = table.remove(cache.above) })
	elseif lines and key == "down" and #cache.below > 0 then
		cache.above[#cache.above + 1] = cache.field.text
		cache.field = rex.tui.field({ text = table.remove(cache.below, 1) })
	elseif key == "shift+tab" or key == "up" and st.row <= 1 or key == "left" and not cache.field then
		back(self)
	elseif key == "up" then
		select_row(self, -1, count, 1)
	elseif key == "down" and count > 0 then
		select_row(self, 1, count, 1)
	elseif key == "enter" or key == "tab" or key == "down" then
		if step then
			forward(self)
		elseif key == "enter" then
			save(self)
		end
	elseif cache.field then
		local before = cache.field.text
		if lines and (key == "shift+enter" or key == "alt+enter") then
			cache.above[#cache.above + 1] = before
			cache.field = rex.tui.field({ text = "" })
		elseif lines and key == "backspace" and before == "" and #cache.above > 0 then
			cache.field = rex.tui.field({ text = table.remove(cache.above) })
		else
			cache.field:key(ev)
		end
		M.typed(self, before)
	end
end

local function press_list(self, key)
	local st = self.state
	local items = list_of(self).items
	if key == "up" or key == "k" then
		select_row(self, -1, #items, 1)
	elseif key == "down" or key == "j" then
		select_row(self, 1, #items, 1)
	elseif key == "pagedown" or key == "pageup" then
		self.cache.scroll = math.max(0, (self.cache.scroll or 0) + (key == "pagedown" and 5 or -5))
	elseif key == "enter" then
		choose(self)
	elseif st.action == "missed" and (key == "x" and items[st.row]) then
		settle(self, { items[st.row].id }, "skip")
	elseif st.action == "missed" and (key == "R" or key == "S") then
		settle(self, names_of(items), key == "R" and "run" or "skip")
	end
end

--- After the text changed: the folders follow it, and it's saved soon.
function M.typed(self, before)
	local st, cache = self.state, self.cache
	st.why = nil
	if st.at == "folder" and cache.field.text ~= before then
		filter(self)
		st.row = cache.field.text:match("^%s*[/~]") and 0 or math.min(1, #cache.folders)
	end
	if not cache.saving then
		cache.saving = true
		self:after(M.SAVE, function()
			cache.saving = false
			if not cache.closed then
				leave_step(self)
			end
		end)
	end
end

local function press(self, key, ev)
	local st, cache = self.state, self.cache
	if key == "escape" then
		key = "esc"
	end
	if cache.closed then
		return
	elseif st.leaving then
		st.leaving = nil
		if key == "esc" then
			leave(self)
		end
	elseif key == "esc" then
		if changed(self) then
			st.leaving = true
		else
			leave(self)
		end
	elseif cache.form then
		in_turn(self, function()
			if by_steps(st) then
				press_step(self, key, ev or { key = key })
			else
				press_list(self, key)
			end
		end)
	end
end

local function paste(self, text)
	local cache = self.cache
	if not cache.field or self.state.leaving then
		return
	end
	local before = cache.field.text
	text = text:gsub("\r\n?", "\n")
	if step_of(self).kind == "lines" then
		for line in text:gmatch("([^\n]*)\n") do
			cache.field:insert(line)
			cache.above[#cache.above + 1] = cache.field.text
			cache.field = rex.tui.field({ text = "" })
		end
		text = text:match("[^\n]*$")
	end
	cache.field:insert((text:gsub("\n", " ")))
	M.typed(self, before)
end

local function click(self, id)
	local st = self.state
	local key = id:match("^" .. key_prefix .. "(.+)")
	local step, item = id:match("^" .. step_prefix .. "(.+)"), tonumber(id:match("^" .. item_prefix .. "(%d+)"))
	if key then
		press(self, key)
	elseif self.cache.busy or st.leaving then
		return
	elseif step == "save" then
		save(self)
	elseif step then
		go(self, step)
	elseif item and by_steps(st) then
		st.row = item
		forward(self)
	elseif item then
		-- A missed start runs with the second click.
		local again = st.row == item or st.action ~= "missed"
		st.row = item
		if again then
			choose(self)
		end
	end
end

local function start(self)
	local st, options = self.state, self.options or {}
	self.cache.started = true
	if not st.action then
		st.action, st.kind = tostring(options.action):match("^(%l+)%-?(%l*)$")
		st.kind = st.kind ~= "" and st.kind or nil
	end
	st.name, st.row = st.name or options.name or "", st.row or 1
	busy(self, function()
		load(self)
	end)
	if st.action == "missed" then
		self.cache.poller = rex.every(M.POLL, function()
			self:after(0, function()
				if not self.cache.busy and not self.cache.closed then
					load(self)
					self:redraw()
				end
			end)
		end)
	end
end

M.type = {
	name = M.flavor,
	title = "Routine",
	draw = function(self, frame)
		if not self.cache.started then
			start(self)
		end
		if frame.width < 1 or frame.height < 1 then
			return
		end
		M.print(self, frame, M.rows(self, frame.width, frame.height))
	end,
	close = function(self)
		self.cache.closed = true
		if self.cache.poller then
			self.cache.poller:stop()
		end
	end,
	key = function(self, ev)
		press(self, ev.key, ev)
		self:redraw()
		return true
	end,
	on = {
		paste = function(self, ev)
			in_turn(self, function()
				paste(self, ev.text)
			end)
			self:redraw()
		end,
		mouse = function(self, ev)
			if ev.kind == "press" and ev.button == "left" then
				local id = f.id_at((self.cache.lines or {})[ev.y] or {}, ev.x)
				if id then
					click(self, id)
					self:redraw()
				end
			end
		end,
	},
	methods = {
		state = function(self)
			local st = self.state
			return { action = st.action, name = st.name, at = st.at, row = st.row, why = st.why, busy = self.cache.busy }
		end,
	},
}

rex.block_type(M.type)

return M
