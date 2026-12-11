-- Finds `..` chains that Rex's Lua runtime (1.0.2-preview.1) miscompiles: the
-- last operand is a bracketed `and`/`or` expression whose last branch holds a
-- `..`, as in `"a" .. s .. (n or ("b" .. t))`, which gives "aSb". The value
-- comes out right once the bracket is not last in the chain, or sits in a local.
--
-- Run from anywhere: `rex do "$PWD/tools/lua-concat-check.lua"` scans agents,
-- ui, rex-flow, rex-hub, rex-sidecar, rex-crab-pond and rex-resume; `dirs="a b"`
-- scans other folders (relative to the repo root, or absolute). Prints
-- `file:line` per hit and fails when there is any.

local M = {}

local keywords = {}
for word in ([[and break do else elseif end false for function goto if in local nil not or repeat return then true until while]]):gmatch("%a+") do
	keywords[word] = true
end

local ops = { "...", "..", "==", "~=", "<=", ">=", "::" }

--- The tokens of Lua `source`, each `{ kind, value, line }` with kind one of
--- name, keyword, string, number and op. Comments are dropped.
function M.tokens(source)
	local out, i, line, n = {}, 1, 1, #source
	local function add(kind, value, at)
		out[#out + 1] = { kind = kind, value = value, line = at }
	end
	local function count_lines(text)
		local _, k = text:gsub("\n", "")
		line = line + k
	end
	-- A long bracket `[==[ ... ]==]` opening at `i`, or nil.
	local function long_bracket(at)
		local eq = source:match("^%[(=*)%[", at)
		if not eq then
			return nil
		end
		local close = "]" .. eq .. "]"
		local _, stop = source:find(close, at, true)
		return stop or n
	end
	while i <= n do
		local c = source:sub(i, i)
		local bracket_stop = c == "[" and long_bracket(i)
		if c == "\n" then
			line = line + 1
			i = i + 1
		elseif c:match("%s") then
			i = i + 1
		elseif source:sub(i, i + 1) == "--" then
			local stop = long_bracket(i + 2)
			if not stop then
				stop = (source:find("\n", i, true) or n + 1) - 1
			end
			count_lines(source:sub(i, stop))
			i = stop + 1
		elseif bracket_stop then
			add("string", source:sub(i, bracket_stop), line)
			count_lines(source:sub(i, bracket_stop))
			i = bracket_stop + 1
		elseif c == '"' or c == "'" then
			local j, start = i + 1, line
			while j <= n do
				local d = source:sub(j, j)
				if d == "\\" then
					if source:sub(j + 1, j + 1) == "\n" then
						line = line + 1
					end
					j = j + 2
				elseif d == c or d == "\n" then
					break
				else
					j = j + 1
				end
			end
			add("string", source:sub(i, j), start)
			i = j + 1
		elseif c:match("[%a_]") then
			local word = source:match("^[%w_]+", i)
			add(keywords[word] and "keyword" or "name", word, line)
			i = i + #word
		elseif c:match("%d") or (c == "." and source:sub(i + 1, i + 1):match("%d")) then
			local num = source:match("^0[xX][%x%.]+", i) or source:match("^[%d%.]+[eE][%+%-]?%d+", i)
				or source:match("^[%d%.]+", i)
			add("number", num, line)
			i = i + #num
		else
			local op = c
			for _, o in ipairs(ops) do
				if source:sub(i, i + #o - 1) == o then
					op = o
					break
				end
			end
			add("op", op, line)
			i = i + #op
		end
	end
	return out
end

local opens = { ["("] = true, ["["] = true, ["{"] = true }
local closes = { [")"] = true, ["]"] = true, ["}"] = true }

local function is_op(tok, value)
	return tok and tok.kind == "op" and tok.value == value
end

--- Index of the bracket closing the one at `i`, or nil.
local function match_close(toks, i)
	local depth = 0
	for j = i, #toks do
		local t = toks[j]
		if t.kind == "op" and opens[t.value] then
			depth = depth + 1
		elseif t.kind == "op" and closes[t.value] then
			depth = depth - 1
			if depth == 0 then
				return j
			end
		end
	end
end

--- Whether tokens `from`..`to` (the inside of a bracket) are the broken shape:
--- an `and`/`or` on the way down to the last branch, and a `..` in that branch.
local function broken(toks, from, to, seen)
	local depth, last = 0, from
	for j = from, to do
		local t = toks[j]
		if t.kind == "op" and opens[t.value] then
			depth = depth + 1
		elseif t.kind == "op" and closes[t.value] then
			depth = depth - 1
		elseif depth == 0 and t.kind == "keyword" and (t.value == "and" or t.value == "or") then
			seen, last = true, j + 1
		end
	end
	if is_op(toks[last], "(") and match_close(toks, last) == to then
		return broken(toks, last + 1, to - 1, seen)
	end
	if not seen then
		return false
	end
	depth = 0
	for j = last, to do
		local t = toks[j]
		if t.kind == "op" and opens[t.value] then
			depth = depth + 1
		elseif t.kind == "op" and closes[t.value] then
			depth = depth - 1
		elseif depth == 0 and is_op(t, "..") then
			return true
		end
	end
	return false
end

-- Tokens after a bracket that make it part of a bigger operand (a call, an
-- index, a method, arithmetic) or not the last one in the chain.
local continues = {
	[".."] = true, ["("] = true, ["["] = true, ["{"] = true, ["."] = true, [":"] = true,
	["+"] = true, ["-"] = true, ["*"] = true, ["/"] = true, ["%"] = true, ["^"] = true,
}

--- Lines of every broken chain in Lua `source`, one per chain, in order.
function M.scan(source)
	local toks, lines = M.tokens(source), {}
	for i = 1, #toks - 1 do
		if is_op(toks[i], "..") and is_op(toks[i + 1], "(") then
			local close = match_close(toks, i + 1)
			local after = close and toks[close + 1]
			local last = close and not (after and (after.kind == "string" or (after.kind == "op" and continues[after.value])))
			if last and broken(toks, i + 2, close - 1, false) then
				lines[#lines + 1] = toks[i + 1].line
			end
		end
	end
	return lines
end

local function read(path)
	local f = assert(io.open(path, "rb"))
	local text = f:read("*a")
	f:close()
	return text
end

--- Scans every `.lua` file under `dirs` (relative to `root` unless absolute)
--- and returns the hits as `path:line`, paths as given.
function M.check(root, dirs)
	local hits = {}
	for _, d in ipairs(dirs) do
		local path = d:sub(1, 1) == "/" and d or (root .. d)
		local r = rex.exec({ "/usr/bin/find", path, "-type", "f", "-name", "*.lua" })
		if not (r and r.ok) then
			error("cannot list " .. path .. ": " .. tostring(r and r.stderr), 0)
		end
		local files = {}
		for file in r.stdout:gmatch("[^\n]+") do
			files[#files + 1] = file
		end
		table.sort(files)
		for _, file in ipairs(files) do
			local shown = file:sub(1, #root) == root and file:sub(#root + 1) or file
			for _, line in ipairs(M.scan(read(file))) do
				hits[#hits + 1] = shown .. ":" .. line
			end
		end
	end
	return hits
end

if LUA_CONCAT_CHECK_LIB then
	return M
end

local root = (debug.getinfo(1, "S").source:match("^@?(.*/)") or "./") .. "../"
root = root:gsub("[^/]+/%.%./$", "")
local dirs = {}
for d in tostring((rex.args or {}).dirs or "agents ui rex-flow rex-hub rex-sidecar rex-crab-pond rex-resume"):gmatch("%S+") do
	dirs[#dirs + 1] = d
end
local hits = M.check(root, dirs)
for _, hit in ipairs(hits) do
	print(hit)
end
if #hits > 0 then
	error(#hits .. " concat chain(s) end in a bracketed and/or with a `..` inside; see tools/lua-concat-check.lua", 0)
end
