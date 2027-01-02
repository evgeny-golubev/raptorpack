-- The dev.raptorpack.question block: a float that asks what Claude asks, one question at a time.
-- The daemon opens it with options = { name, session_id, back }, where `name` is the
-- question's ID and `back` the pane that had the focus, see `raptorpack question ask`.
--
-- self.state outlives a config reload and a restart of Rex:
--   at               the place of the question that is asked
--   given            an answer for each question: the selected row, the ticks of a multiple
--                    choice, the typed text, and typing while that is the answer
--   why              what went wrong
-- self.cache.asked is what `raptorpack question show` gave, self.cache.field the text
-- field, and self.cache.top the first row that the user scrolled to.
local cli = require("extensions.raptorpack.cli")
local f = require("extensions.raptorpack.format")
local form = require("extensions.raptorpack.routine_form")
local c = f.colours

local M = {}

M.flavor = "dev.raptorpack.question"
-- Seconds between looks at the question, and until the float closes when that is over.
M.POLL, M.GONE = 1, 2
-- `question answer` waits up to 20 s for Claude to take the answers.
M.SEND = 22

local colour = c.yellow
local own_answer = "Type something else"
local item_prefix, key_prefix = "item:", "key:"
local ended = { over = "answered in the terminal", answered = "answered already" }

--- The question that is asked, and the user's answer to it.
local function current(self)
	local at = self.state.at
	return self.cache.asked[at], self.state.given[at]
end

local function takes_answers(self)
	local cache = self.cache
	return cache.asked and not (cache.busy or cache.over or cache.closed)
end

local function open_field(self)
	local _, mine = current(self)
	self.cache.field = mine.typing and rex.tui.field({ text = mine.text }) or nil
	self.cache.top = nil
end

local function go(self, at)
	self.state.at = at
	open_field(self)
end

local function type_own(self, typing)
	local _, mine = current(self)
	mine.typing = typing
	if typing then
		mine.ticks = {}
	end
	open_field(self)
end

--- Reads the question every second, as it can end in Claude's own pane. Runs in a task.
local function look(self)
	local st, cache = self.state, self.cache
	if cache.closed then
		return
	end
	if not cache.busy then
		local shown, err = cli.json({ "question", "show", self.options.name }, { timeout = cli.TALK_TIMEOUT })
		if cache.closed then
			return
		elseif shown and ended[shown.state] and not cache.busy then
			cache.over = ended[shown.state]
			self:after(M.GONE, function()
				form.leave(self)
			end)
			self:redraw()
			return
		elseif shown and not cache.asked then
			cache.asked = shown.questions
			if not st.given then
				st.given = {}
				for i in ipairs(cache.asked) do
					st.given[i] = { row = 1, ticks = {}, text = "", typing = false }
				end
			end
			go(self, st.at or 1)
			self:redraw()
		elseif not cache.asked then
			cache.failed = form.reason(err)
			self:redraw()
		end
	end
	self:after(M.POLL, function()
		look(self)
	end)
end

local function send(self)
	form.busy(self, function()
		local st, answers = self.state, {}
		for i, one in ipairs(self.cache.asked) do
			local mine = st.given[i]
			answers[i] = mine.typing and { text = mine.text }
				or { options = one.multiSelect and mine.ticks or { mine.row } }
		end
		local argv = { "question", "answer", self.options.name, "--answers", rex.json.encode(answers) }
		local ok, err = cli.run(argv, { timeout = M.SEND })
		if ok then
			form.leave(self)
		else
			st.why = form.reason(err)
		end
	end)
end

--- Takes the answer, and goes to the next question or sends them all.
local function forward(self)
	local st, one, mine = self.state, current(self)
	if mine.typing and not mine.text:find("%S") then
		st.why = "type an answer"
	elseif not mine.typing and mine.row > #one.options then
		type_own(self, true)
	elseif not mine.typing and one.multiSelect and #mine.ticks == 0 then
		st.why = "tick an option with Space"
	elseif st.at < #self.cache.asked then
		go(self, st.at + 1)
	else
		send(self)
	end
end

local function tick(mine)
	local at = f.index_of(mine.ticks, mine.row)
	if at then
		table.remove(mine.ticks, at)
	else
		mine.ticks[#mine.ticks + 1] = mine.row
	end
end

-- Drawing -----------------------------------------------------------------

--- The rows of the question, and the first and last one of the selected item.
local function question_rows(self, n)
	local one, mine = current(self)
	local out, first, last = f.wrap(one.question, n), 1, 1
	for _, row in ipairs(out) do
		row[1][2] = c.bold
	end
	out[#out + 1] = {}
	for i = 1, #one.options + 1 do
		local option, picked = one.options[i], i == mine.row
		local mark, rows = picked and "▸ " or "  ", nil
		if option then
			local box = one.multiSelect and (f.index_of(mine.ticks, i) and "[x] " or "[ ] ") or ""
			local indent = { { string.rep(" ", 2 + #box) } }
			rows = f.wrap(option.label, n, { { mark, c.bold }, { box } }, indent)
			for _, row in ipairs(rows) do
				row[#row][2] = picked and { reverse = true } or nil
			end
			for _, row in ipairs(f.wrap(option.description, n, indent, indent)) do
				row[#row][2] = c.dim
				rows[#rows + 1] = row
			end
		elseif mine.typing then
			rows = { { { mark, c.bold }, { string.rep(" ", math.max(1, n - 2)), nil, id = "field" } } }
		else
			local typed = mine.text ~= "" and "  " .. f.one_line(mine.text) or ""
			rows = {
				f.fit({ { mark, c.bold }, { own_answer, picked and { reverse = true } or nil }, { typed, c.dim } }, n),
			}
		end
		if picked then
			for _, row in ipairs(f.wrap(self.state.why, n, { { "  " } }, { { "  " } })) do
				row[#row][2] = c.red
				rows[#rows + 1] = row
			end
			first, last = #out + 1, #out + #rows
		end
		for _, row in ipairs(rows) do
			out[#out + 1] = f.with_id(row, item_prefix .. i)
		end
	end
	return out, first, last
end

--- The keys under the box, each a link that presses it.
local function hints(self)
	local cache, close = self.cache, { "Esc close", "esc" }
	if cache.busy then
		return { { "Sending…" }, close }
	elseif cache.over or not cache.asked then
		return { close }
	end
	local one, mine = current(self)
	local out = { { self.state.at < #cache.asked and "Enter next" or "Enter send", "enter" } }
	if not mine.typing then
		out[#out + 1] = { "↑↓ select" }
		if one.multiSelect then
			out[#out + 1] = { "Space tick", "space" }
		end
		if self.state.at > 1 then
			out[#out + 1] = { "Backspace back", "backspace" }
		end
	end
	out[#out + 1] = close
	return out
end

function M.rows(self, cols, height)
	local st, cache = self.state, self.cache
	local n = cols < f.box_min and cols or cols - 4
	local room = math.max(1, height - 4)
	local title, right, body = "QUESTION", {}, nil
	if cache.over or not cache.asked then
		body = f.wrap(cache.over or cache.failed or "Loading…", n)
	else
		local header, first, last = f.one_line(current(self).header), nil, nil
		title = header ~= "" and header or title
		body, first, last = question_rows(self, n)
		local place = #cache.asked > 1 and st.at .. " of " .. #cache.asked or ""
		cache.first, cache.page = first, room
		if #body > room then
			place = "PgUp PgDn scroll" .. (place ~= "" and "  " or "") .. place
			if cache.top then
				cache.top = math.max(1, math.min(cache.top, #body - room + 1))
				first, last = cache.top, cache.top + room - 1
			end
			body = f.window(body, room, first, last)
		end
		right = place ~= "" and { { place, c.dim } } or {}
	end
	local out = f.top_section(cols, colour, title, right, function()
		return body
	end, { focus = true })
	out[#out + 1] = {}
	local parts = {}
	for i, hint in ipairs(hints(self)) do
		parts[i] = { { hint[1], c.dim, id = hint[2] and key_prefix .. hint[2] } }
	end
	f.flow(out, parts, cols)
	return out
end

-- Keys --------------------------------------------------------------------

local function press(self, key, ev)
	local st, cache = self.state, self.cache
	if key == "esc" or key == "escape" then
		form.leave(self)
		return
	elseif not takes_answers(self) then
		return
	end
	local one, mine = current(self)
	if key == "pageup" or key == "pagedown" then
		if cache.page then -- nil before the first draw of the question
			cache.top = (cache.top or cache.first) + (key == "pagedown" and cache.page or -cache.page)
		end
		return
	end
	st.why, cache.top = nil, nil
	if key == "enter" then
		forward(self)
	elseif key == "up" or key == "down" and not mine.typing then
		if mine.typing then
			type_own(self, false)
		end
		mine.row = math.max(1, math.min(#one.options + 1, mine.row + (key == "up" and -1 or 1)))
	elseif mine.typing and key == "backspace" and mine.text == "" then
		type_own(self, false)
	elseif mine.typing then
		cache.field:key(ev)
		mine.text = cache.field.text
	elseif key == "backspace" and st.at > 1 then
		go(self, st.at - 1)
	elseif (key == "space" or key == " ") and one.multiSelect and mine.row <= #one.options then
		tick(mine)
	end
end

local function click(self, id)
	local key, item = id:match("^" .. key_prefix .. "(.+)"), tonumber(id:match("^" .. item_prefix .. "(%d+)"))
	if key then
		press(self, key, { key = key })
	elseif item and takes_answers(self) then
		local one, mine = current(self)
		self.state.why = nil
		if mine.typing and item > #one.options then
			return
		elseif mine.typing then
			type_own(self, false)
		end
		mine.row = item
		if one.multiSelect and item <= #one.options then
			tick(mine)
		else
			forward(self)
		end
	end
end

M.type = {
	name = M.flavor,
	title = "Question",
	draw = function(self, frame)
		if not self.cache.started then
			self.cache.started = true
			self:after(0, function()
				look(self)
			end)
		end
		if frame.width >= 1 and frame.height >= 1 then
			form.print(self, frame, M.rows(self, frame.width, frame.height))
		end
	end,
	close = function(self)
		self.cache.closed = true
	end,
	key = function(self, ev)
		press(self, ev.key, ev)
		self:redraw()
		return true
	end,
	on = {
		paste = function(self, ev)
			local cache = self.cache
			if cache.field and takes_answers(self) then
				cache.field:insert((ev.text:gsub("[\r\n]+", " ")))
				local _, mine = current(self)
				mine.text, self.state.why = cache.field.text, nil
				self:redraw()
			end
		end,
		mouse = function(self, ev)
			if ev.kind == "press" and ev.button == "left" then
				local id = f.id_at((self.cache.lines or {})[ev.y], ev.x)
				if id then
					click(self, id)
					self:redraw()
				end
			end
		end,
	},
}

rex.block_type(M.type)

return M
