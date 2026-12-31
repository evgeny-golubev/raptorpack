-- The ROUTINES box of the sidecar and the Dashboard, from a snapshot's
-- data.routines, and what its keys do.
--
-- routines = { { name, on, next, state, error, added_by } }, as Go's
-- session.Routine has them. routines_more is how many the snapshot left out.

local M = {}

local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local c, plain = f.colours, f.one_line

M.colour = { fg = 141 }
M.add = "add"

--- The snapshot's routines, in a list of its own.
function M.list(data)
	local out = {}
	for _, r in ipairs(type(data.routines) == "table" and data.routines or {}) do
		if type(r) == "table" and type(r.name) == "string" then
			out[#out + 1] = r
		end
	end
	return out
end

--- The names of the routines the box shows, none while it is folded.
function M.names(data, folded)
	local out = {}
	if not (folded and folded.routines) then
		for i, r in ipairs(M.list(data)) do
			out[i] = r.name
		end
	end
	return out
end

--- The routine called `name`, or nil.
function M.find(data, name)
	for _, r in ipairs(M.list(data)) do
		if r.name == name then
			return r
		end
	end
end

--- True when cell x (from 1) of a drawn row is on the title's add link.
function M.on_add(row, x)
	return f.id_at(row, x) == M.add
end

--- The row of routine `r` for n cells, and the texts that it left out. The
--- result shrinks to its mark before the name is cut; a box that isn't `wide`
--- has no next starts. What the agent reports shows only where all of it fits.
function M.row(r, n, picked, wide)
	local name = plain(r.name)
	local left = {
		r.on and { "● ", c.mint } or { "○ ", c.dim },
		{ name, picked and { reverse = true } or nil },
	}
	local start = r.on and plain(r.next) or "off"
	local look = theme.routines[r.state] or { mark = "", label = "" }
	local label = look.label
	if r.state == "new" and plain(r.added_by) ~= "" then
		label = "new, from " .. plain(r.added_by)
	end
	local results = { { { label, look.colour } }, { { look.mark, look.colour } } }
	local said, mark = f.report(r)
	local report = mark and { mark, { " " }, said } or said and { { said[1], look.colour } }
	if mark and r.state == "done" then
		results = { report, { mark } }
	elseif report and r.state == "running" then
		table.insert(results, 1, report)
	end
	local tries, shows = {}, {}
	local function try(first, result)
		local gap = first ~= "" and f.width(result) > 0 and "  " or ""
		tries[#tries + 1] = f.concat({ { first, c.dim }, { gap } }, result)
		shows[#tries] = result
	end
	for i, result in ipairs(results) do
		try(wide and start or "", result)
		if wide and not r.on and i < #results and f.width(result) > 0 then
			try("", result) -- the ○ says off too
		end
	end
	local at = #tries
	for i = #tries, 1, -1 do
		if f.width(left) + 2 + f.width(tries[i]) <= n then
			at = i
		end
	end
	local missing = {}
	local beside = f.width(tries[at])
	if f.width(left) + (beside > 0 and beside + 1 or 0) > n then
		missing[1] = name
	end
	if not wide then
		missing[#missing + 1] = start
	end
	if at == #tries and look.mark ~= label then
		missing[#missing + 1] = label
	end
	if said and shows[at] ~= report then
		missing[#missing + 1] = said[1]
	end
	return f.spread(left, tries[at], n, true), missing
end

--- The right end of a ROUTINES title: how many there are, how many `more` were
--- left out, and the add link.
function M.count(n, more)
	local said = (n > 0 and n .. " · " or "") .. (more and more .. " · " or "")
	return { { said, c.dim }, { "+ add", M.colour, id = M.add } }
end

--- What Space does with routine `r`, for a footer.
function M.space_hint(r)
	return r.on and "Space switch off" or "Space switch on"
end

--- What x does with routine `r`, for a footer.
function M.x_hint(r)
	return r.state == "missed" and "x skip" or "x delete"
end

--- The box, foldable as "routines", with a link to add one in its title.
--- Under routine `selected`, whose name is reversed, comes what its row left
--- out and why it failed. Every row of a routine has row.routine = its name.
--- With `height`, a longer box shows the part around the selected one. With no
--- routines, one row says so.
function M.box(data, cols, folded, focus, selected, height)
	local list = M.list(data)
	local left_out = tonumber(data.routines_more) or 0
	local more = left_out > 0 and "+" .. left_out .. " more" or nil
	local right = M.count(#list, more)
	-- A narrow box drops a title's right part that is wider.
	if more and f.width(right) > cols - 15 then
		right = { { more, c.dim } }
	end
	local out, names = {}, {}
	f.section(out, cols, M.colour, "ROUTINES", right, function(n)
		if #list == 0 then
			return { { { "No routines yet", c.dim } } }
		end
		local body, first, last = {}, 1, 1
		for _, r in ipairs(list) do
			local picked = r.name == selected
			local row, missing = M.row(r, n, picked, cols >= f.box_min)
			row.routine = r.name
			body[#body + 1] = row
			if picked then
				first = #body
				missing[#missing + 1] = plain(r.error)
				for _, text in ipairs(missing) do
					for _, line in ipairs(f.wrap(text, n, { { "  " } }, { { "  " } })) do
						line[#line][2] = c.dim
						line.routine = r.name
						body[#body + 1] = line
					end
				end
				last = #body
			end
		end
		if height then
			-- Without the blank row, the title and the frame.
			body = f.window(body, math.max(1, height - (cols < f.box_min and 2 or 3)), first, last)
		end
		for i, row in ipairs(body) do
			names[i] = row.routine
		end
		return body
	end, f.box_state("routines", folded, focus))
	-- A blank row and the title come before the body.
	for k, name in ipairs(names) do
		out[k + 2].routine = name
	end
	return out
end

--- Has a float ask for a new routine. `run` is sidecar.run_cli.
function M.ask_add(self, run)
	run(self, { { "routine", "ask", "add", "--block", self.id } })
end

--- Does what `key` means for the selected routine `r`, if anything.
function M.press(self, key, r, run)
	local name = r.name
	if r.state == "new" and (key == "space" or key == "r") then
		-- The user has to see what an agent wrote before it runs.
		run(self, { { "routine", "ask", key == "r" and "run" or "on", "--block", self.id, "--", name } })
	elseif key == "space" then
		run(self, { { "routine", r.on and "off" or "on", "--", name } })
	elseif key == "enter" then
		run(self, { { "routine", "open", "--block", self.id, "--", name } })
	elseif key == "x" and r.state == "missed" then
		run(self, { { "routine", "skip", "--", name } })
	elseif key == "e" or key == "x" then
		run(self, { { "routine", "ask", key == "e" and "edit" or "delete", "--block", self.id, "--", name } })
	elseif key == "r" then
		-- The daemon refuses a second start while the first one goes.
		run(self, { { "routine", "run", "--no-wait", "--", name } })
	end
end

return M
