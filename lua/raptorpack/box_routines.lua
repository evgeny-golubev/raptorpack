-- The ROUTINES box of the sidecar and the Dashboard, from a snapshot's
-- data.routines, and what its keys do. No routines give no rows.
--
-- routines = { { name, on, next, state, error, added_by } }, as Go's
-- session.Routine has them.

local M = {}

local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local c = f.colours
local violet = { fg = 141 }

--- Seconds after the answer to a `run` in which another one for the same
--- routine does nothing. A block gets no keys while it waits, so those
--- pressed meanwhile come right after.
M.AGAIN = 2

M.add = "add"

--- Text from users and agents on one line, without terminal controls.
local function plain(s)
	return (f.plain(s):gsub("%s+", " "))
end

local function routines_of(data)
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
		for i, r in ipairs(routines_of(data)) do
			out[i] = r.name
		end
	end
	return out
end

--- The routine called `name`, or nil.
function M.find(data, name)
	for _, r in ipairs(routines_of(data)) do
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
--- has no next starts.
local function row_of(r, n, picked, wide)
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
	local function right(first, result)
		local gap = first ~= "" and result ~= "" and "  " or ""
		return { { first, c.dim }, { gap }, { result, look.colour } }
	end
	local tries = { right(wide and start or "", label), right(wide and start or "", look.mark) }
	if wide and not r.on and label ~= "" then
		table.insert(tries, 2, right("", label)) -- the ○ says off too
	end
	local at = #tries
	for i = #tries, 1, -1 do
		if f.width(left) + 2 + f.width(tries[i]) <= n then
			at = i
		end
	end
	local missing = {}
	if f.width(left) + 1 + f.width(tries[at]) > n then
		missing[1] = name
	end
	if not wide then
		missing[#missing + 1] = start
	end
	if at == #tries and look.mark ~= label then
		missing[#missing + 1] = label
	end
	return f.spread(left, tries[at], n, true), missing
end

--- The box, foldable as "routines", with a link to add one in its title.
--- Under routine `selected`, whose name is reversed, comes what its row left
--- out and why it failed. Every row of a routine has row.routine = its name.
function M.box(data, cols, folded, focus, selected)
	local list = routines_of(data)
	if #list == 0 then
		return {}
	end
	local out, names = {}, {}
	local right = { { #list .. " · ", c.dim }, { "+ add", violet, id = M.add } }
	f.section(out, cols, violet, "ROUTINES", right, function(n)
		local body = {}
		for _, r in ipairs(list) do
			local picked = r.name == selected
			local row, missing = row_of(r, n, picked, cols >= f.box_min)
			body[#body + 1] = row
			names[#body] = r.name
			if picked then
				missing[#missing + 1] = plain(r.error)
				for _, text in ipairs(missing) do
					for _, line in ipairs(f.wrap(text, n, { { "  " } }, { { "  " } })) do
						line[#line][2] = c.dim
						body[#body + 1] = line
						names[#body] = r.name
					end
				end
			end
		end
		return body
	end, f.box_state("routines", folded, focus))
	-- A blank row and the title come before the body.
	for k, name in pairs(names) do
		out[k + 2].routine = name
	end
	return out
end

--- Has the palette ask for a new routine. `run` is sidecar.run_cli.
function M.ask_add(self, run)
	run(self, { { "routine", "ask", "add", "--block", self.id } })
end

--- Does what `key` means for the selected routine `r`, if anything.
function M.press(self, key, r, run)
	local name = r.name
	if key == "space" then
		run(self, { { "routine", r.on and "off" or "on", "--", name } })
	elseif key == "enter" then
		run(self, { { "routine", "open", "--block", self.id, "--", name } })
	elseif key == "x" and r.state == "missed" then
		run(self, { { "routine", "skip", "--", name } })
	elseif key == "r" then
		local starting = self.cache.starting or {}
		self.cache.starting = starting
		if starting[name] then
			return
		end
		starting[name] = true
		run(self, { { "routine", "run", "--", name } }, function()
			self:after(M.AGAIN, function()
				starting[name] = nil
			end)
		end)
	end
end

return M
