-- The Dashboard's Routines page: the routines by project folder, and the
-- selected one's prompt, settings and last runs, from a dashboard snapshot's
-- data.routines (Go's dashboard.Routine).
--
-- `cache`, which M.select keeps in range:
--   routine     the selected routine's name, which the ROUTINES box shares
--   routine_at  its place, for when it goes
--   run         the selected run's id while the keys are in RUNS, else nil
local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local box_routines = require("extensions.raptorpack.box_routines")
local cards = require("extensions.raptorpack.dashboard_cards")
local view = require("extensions.raptorpack.view")

local M = {}

M.routine_prefix = "routine:"
M.run_prefix = "run:"

local dim, violet = f.colours.dim, box_routines.colour
local label_width = 12
-- A run's answer goes under its row when fewer cells are left beside it.
local answer_min = 20
local kept_runs = 10 -- of each routine, as Go's keepRuns
local help_width = 80

local function plain(s)
	return (f.plain(s):gsub("%s+", " "))
end

--- The routines by folder, in a folder in Go's order.
local function sorted(data)
	local list, place = box_routines.list(data), {}
	for i, r in ipairs(list) do
		place[r] = i
	end
	table.sort(list, function(a, b)
		local x, y = a.folder or "", b.folder or ""
		if x ~= y then
			return x < y
		end
		return place[a] < place[b]
	end)
	return list
end

local function runs_of(r)
	return r and type(r.runs) == "table" and r.runs or {}
end

--- The look of a routine's or a run's state, or nil. There is room for a word
--- beside the mark of a done one.
local function look_of(state)
	local look = theme.routines[state]
	if state == "done" then
		return { label = look.label .. " " .. theme.looks.done.label, colour = look.colour }
	end
	return look
end

local function run_index(r, id)
	for i, run in ipairs(runs_of(r)) do
		if run.id == id then
			return i
		end
	end
end

--- The routines in the page's order, and the index of the selected one: the
--- first at first, and the one now in its place when it is gone.
function M.select(data, cache)
	local list, at = sorted(data or {}), nil
	for i, r in ipairs(list) do
		if r.name == cache.routine then
			at = i
		end
	end
	at = at or math.max(1, math.min(#list, cache.routine_at or 1))
	local r = list[at]
	cache.routine, cache.routine_at = r and r.name, at
	if not run_index(r, cache.run) then
		cache.run = nil
	end
	return list, at
end

local function with_id(row, id)
	local out = {}
	for i, s in ipairs(row) do
		out[i] = { s[1], s[2], id = id }
	end
	return out
end

local function list_box(list, at, w, height, focus, home)
	local out = {}
	f.section(out, w, violet, "ROUTINES", box_routines.count(#list), function(n)
		local lines, selected = {}, 1
		for i, r in ipairs(list) do
			if i == 1 or r.folder ~= list[i - 1].folder then
				lines[#lines + 1] = { { cards.short_path(plain(r.folder), home), dim } }
			end
			local row = box_routines.row(r, n, i == at, w >= f.box_min)
			lines[#lines + 1] = with_id(row, M.routine_prefix .. r.name)
			selected = i == at and #lines or selected
		end
		return f.window(lines, math.max(1, height - (w < f.box_min and 1 or 2)), selected, selected)
	end, { focus = focus })
	table.remove(out, 1) -- the section's blank first row
	return out
end

--- The prompt's own lines, wrapped to n cells; an indent stays.
local function prompt_rows(text, n)
	local out = {}
	for line in (tostring(text or "") .. "\n"):gmatch("([^\n]*)\n") do
		local indent = { { line:match("^ *"):sub(1, 8) } }
		local rows = f.wrap(line, n, indent, indent)
		out = f.concat(out, #rows > 0 and rows or { {} })
	end
	return out
end

local function field(out, n, label, value, style)
	local rows = f.wrap(value, n, { { label .. string.rep(" ", label_width - #label), dim } }, {
		{ string.rep(" ", label_width) },
	})
	for _, row in ipairs(rows) do
		row[#row][2] = style
		out[#out + 1] = row
	end
end

local function details_box(r, w, home)
	local out = {}
	local state = r.on and { "● on", f.colours.mint } or { "○ off", dim }
	local look = look_of(r.state)
	local right = look and { state, { " · ", dim }, { look.label, look.colour } } or { state }
	f.section(out, w, violet, plain(r.name), right, function(n)
		local rows = prompt_rows(r.prompt, n)
		rows[#rows + 1] = {}
		field(rows, n, "Folder", cards.short_path(plain(r.folder), home))
		field(rows, n, "Agent", plain(r.agent), { fg = theme.of(r.agent).agent })
		local schedule = plain(r.schedule)
		field(rows, n, "Schedule", schedule ~= "" and schedule or "none, starts by hand")
		if schedule ~= "" then
			local start = plain(r.next)
			field(rows, n, "Next start", not r.on and "none while it is off" or start ~= "" and start or "none")
		end
		local by = plain(r.added_by)
		field(rows, n, "Added by", by ~= "" and by or "you")
		if plain(r.missed) ~= "" then
			field(rows, n, "Missed", plain(r.missed), f.colours.yellow)
		end
		return rows
	end)
	table.remove(out, 1)
	return out
end

--- What a run says for itself: why it failed, or its answer.
local function outcome(run)
	if run.state == "skipped" then
		return "the run before it was still going", dim
	end
	local why = plain(run.error)
	return why ~= "" and why or plain(run.answer)
end

local function runs_box(r, w, cache, now)
	local runs, out = runs_of(r), {}
	local count = #runs >= kept_runs and "the last " .. kept_runs or tostring(#runs)
	f.section(out, w, violet, "RUNS", { { count, dim } }, function(n)
		if #runs == 0 then
			return f.wrap("No runs yet. r runs it now.", n)
		end
		local cells, widths, rows = {}, { 0, 0, 0 }, {}
		for i, run in ipairs(runs) do
			-- Only the routine knows that the agent of its run needs the user.
			local waits = run.state == "running" and r.state == "blocked"
			local look = look_of(waits and "blocked" or run.state) or { label = plain(run.state) }
			local took = run.state ~= "skipped" and cards.run_length((run.ended or now) - run.started) or ""
			cells[i] = {
				{ plain(run.when), run.id == cache.run and { reverse = true } or nil },
				{ look.label, look.colour },
				{ took, dim },
			}
			for k, cell in ipairs(cells[i]) do
				widths[k] = math.max(widths[k], rex.text.width(cell[1]))
			end
		end
		for i, run in ipairs(runs) do
			local row = {}
			for k, cell in ipairs(cells[i]) do
				row = f.concat(row, f.pad({ cell }, widths[k]), { { "  " } })
			end
			local id, text, style = M.run_prefix .. string.format("%d", run.id), outcome(run)
			local about = f.concat(run.by_hand and { { "by hand  ", dim } } or {}, { { text, style } })
			local room = n - f.width(row)
			if room >= answer_min then
				rows[#rows + 1] = with_id(f.concat(row, f.fit(about, room)), id)
			else
				rows[#rows + 1] = with_id(f.fit(row, n), id)
				if f.width(about) > 0 then
					rows[#rows + 1] = with_id(f.fit(f.concat({ { "  " } }, about), n), id)
				end
			end
		end
		return rows
	end, { focus = cache.run ~= nil })
	return out
end

--- How to add the first one.
local function no_routines(cols)
	local out = {}
	f.section(out, math.min(cols, help_width), violet, "ROUTINES", box_routines.count(0), function(n)
		local rows = {}
		for i, text in ipairs({
			"No routines yet. A routine is a saved prompt for a project folder. It starts on a schedule, or when you run it.",
			"Press + to add one. Rex then asks for its name, folder, prompt, agent and time.",
			'Or ask an agent in its pane, such as: "Every weekday at 9, review the commits of the last day." '
				.. "What an agent adds is off until you switch it on here with Space.",
		}) do
			rows = f.concat(rows, i > 1 and { {} } or {}, f.wrap(text, n))
		end
		return rows
	end, { focus = true })
	table.remove(out, 1)
	return out
end

--- The page's rows for `cols` cells, with the list at most `height` rows
--- high, and the click id of the row to keep in view.
function M.rows(data, cache, cols, height, home)
	local list, at = M.select(data, cache)
	local r = list[at]
	if not r then
		return no_routines(cols)
	end
	local w = math.max(f.box_min, math.min(48, math.floor(cols / 3)))
	local beside = cols - w - 1
	local side_by_side = beside >= cards.card_min
	local function details(n)
		return f.concat(details_box(r, n, home), runs_box(r, n, cache, view.clock()))
	end
	local rows
	if side_by_side then
		local left = list_box(list, at, w, height, not cache.run, home)
		rows = cards.side_by_side({ left, details(beside) }, { w, beside })
	else
		local left = list_box(list, at, cols, math.max(5, math.floor(height / 3)), not cache.run, home)
		rows = f.concat(left, { {} }, details(cols))
	end
	if cache.run then
		return rows, M.run_prefix .. string.format("%d", cache.run)
	end
	return rows, M.routine_prefix .. r.name
end

--- The keys that work now, for the footer, the most important first.
function M.footer(data, cache)
	local list, at = M.select(data, cache)
	local r = list[at]
	if not r then
		return { "+ add" }
	end
	local keys = { cache.run and "↑↓ run" or "↑↓ routine" }
	if #runs_of(r) > 0 then
		keys[#keys + 1] = "Enter open"
		keys[#keys + 1] = cache.run and "[ back" or "] runs"
	end
	return f.concat(keys, {
		box_routines.space_hint(r),
		"r run",
		"e edit",
		r.state == "missed" and "x skip" or "x delete",
		"+ add",
	})
end

local function step(by)
	return function(self, data)
		local cache = self.cache
		local list, at = M.select(data, cache)
		local runs = runs_of(list[at])
		if cache.run then
			cache.run = runs[math.max(1, math.min(#runs, run_index(list[at], cache.run) + by))].id
		elseif #list > 0 then
			cache.routine = list[math.max(1, math.min(#list, at + by))].name
		end
	end
end

local function into_runs(self, data)
	local list, at = M.select(data, self.cache)
	self.cache.run = self.cache.run or (runs_of(list[at])[1] or {}).id
end

local function out_of_runs(self)
	self.cache.run = nil
end

--- A key for the selected routine, or in RUNS for the selected run.
local function press(key)
	return function(self, data, run)
		local list, at = M.select(data, self.cache)
		local r = list[at]
		if not r then
			return
		end
		if key == "enter" and self.cache.run then
			local id = string.format("%d", self.cache.run)
			run(self, { { "routine", "open", "--run", id, "--block", self.id, "--", r.name } })
		elseif key == "e" or key == "x" and r.state ~= "missed" then
			run(self, { { "routine", "ask", key == "e" and "edit" or "delete", "--block", self.id, "--", r.name } })
		else
			box_routines.press(self, key, r, run)
		end
	end
end

local function nothing() end

--- What the page's keys do with (self, data, run), where `run` is
--- sidecar.run_cli. m and z are for agents and boxes that this page lacks.
M.keys = {
	up = step(-1),
	down = step(1),
	left = out_of_runs,
	right = into_runs,
	["["] = out_of_runs,
	["]"] = into_runs,
	enter = press("enter"),
	space = press("space"),
	r = press("r"),
	x = press("x"),
	e = press("e"),
	m = nothing,
	z = nothing,
}

return M
