-- Tests for tools/lua-concat-check.lua. Runs with
-- `rex do "$PWD/tools/lua-concat-check-test.lua"`. The broken and fine cases
-- below were each run through Rex 1.0.2-preview.1 to see which ones it garbles.

local dir = debug.getinfo(1, "S").source:match("^@?(.*/)") or "./"
LUA_CONCAT_CHECK_LIB = true
local check = dofile(dir .. "lua-concat-check.lua")
LUA_CONCAT_CHECK_LIB = nil

local function equal(got, want, msg)
	if got ~= want then
		error((msg or "mismatch") .. ": got " .. tostring(got) .. ", want " .. tostring(want), 2)
	end
end

local function lines(source)
	return table.concat(check.scan(source), ",")
end

local broken = {
	[["a" .. s .. (n or ("b" .. t))]],
	[[s .. (n or ("b" .. t))]],
	[["a" .. s .. (y and ("b" .. t))]],
	[["a" .. s .. (y and "b" .. t)]],
	[["a" .. s .. (y or ("b" .. t))]],
	[["a" .. s .. (not n and ("b" .. t))]],
	[["a" .. s .. ((n or ("b" .. t)))]],
	[["a" .. f(s .. (n or ("b" .. t)))]],
	[["a" .. s .. (y and "b" .. t .. "c")]],
	[["a" .. s .. (n and "b" or "c" .. t)]],
	[["a" .. s .. (y and ("b" .. t .. "c") or ("d" .. t))]],
	[["a" .. s .. (n or s:lower() .. t)]],
	[["a" .. s .. t .. s .. (n or ("b" .. t))]],
	[["a" .. s .. (n or ("b" .. t)) == x]],
	[[f("a" .. s .. (n or ("b" .. t)), 1)]],
	[[y and "a" .. s .. (n or ("b" .. t))]],
	[["a" .. s .. (n or ("b" .. t)) or "q"]],
	[["a" .. (y and (s .. " " .. t) or (s .. "-" .. t))]],
	[["a" .. s .. (n or (y and "b" .. t))]],
	[["a" .. s .. (n or (y and "c" or ("b" .. t)))]],
	[["a" .. s .. (n or ("x" or "b" .. t))]],
	[["a" .. s .. (not n and "b" .. t)]],
}
for _, code in ipairs(broken) do
	equal(lines("local x = " .. code), "1", "flags " .. code)
end

local fine = {
	[["a" .. s .. (n or ("b" .. t)) .. "z"]],
	[["a" .. s .. (n or ("b" .. t)) .. ""]],
	[["a" .. s .. (n or "b")]],
	[["a" .. s .. (n or f("b" .. t))]],
	[["a" .. s .. f(n or ("b" .. t))]],
	[[(n or ("b" .. t)) .. s]],
	[["a" .. (n or ("b" .. t)) .. s]],
	[["a" .. s .. (y and "b" .. t or "c")]],
	[["a" .. s .. ("b" .. t)]],
	[[(n or ("b" .. t))]],
	[["a" .. s .. tostring(n == nil and ("b" .. t))]],
	[["a" .. s .. ({n or ("b" .. t)})[1] ]],
	[["a" .. s .. (s .. t or "x")]],
	[["a" .. s .. (n == nil and "b" .. t or "c")]],
	[["a" .. s .. (n or ("b" .. t)):lower()]],
	[["a" .. s .. "x" or ("b" .. t)]],
	[["a" .. s .. (n or ({"b" .. t})[1])]],
	[["a" .. s .. (n or t)]],
	[["a" .. s .. (n or "b" .. t and "c")]],
	[["a" .. s .. (y and ("b" .. t) or "c")]],
	[["a" .. s .. (n or (("b" .. t) or "c"))]],
	[["a" .. s .. #(n or ("b" .. t))]],
	[["a" .. (n or (1 .. 2)) + 1]],
	[[local rest = data == "{}" and "}" or ("," .. data:sub(2))]],
}
for _, code in ipairs(fine) do
	equal(lines("local x = " .. code), "", "ignores " .. code)
end

-- A chain over several lines is reported at its bracketed operand.
equal(lines('local x = "a"\n\t.. s\n\t.. (n or ("b" .. t))\nprint(x)'), "3", "multi-line chain")
equal(lines('local x = "a" .. s .. (n\n\tor ("b" .. t))'), "1", "bracket spanning lines")
equal(lines('local a = s .. (n or ("b" .. t))\nlocal b = "ok"\nlocal c = s .. (y and "b" .. t)'), "1,3", "every chain listed")

-- Strings and comments are skipped, and keep the line count right.
equal(lines([[local x = 'a .. (n or ("b" .. t))']]), "", "inside a single-quoted string")
equal(lines([[local x = "a .. (n or (\"b\" .. t))"]]), "", "inside a string with escapes")
equal(lines('local x = [==[\na .. (n or ("b" .. t))\n]==]'), "", "inside a long string")
equal(lines('-- a .. (n or ("b" .. t))\nlocal x = 1'), "", "inside a comment")
equal(lines('--[[\na .. (n or ("b" .. t))\n]]\nlocal x = 1'), "", "inside a long comment")
equal(lines('--[==[\n]]\n]==]\nlocal x = s .. (n or ("b" .. t))'), "4", "lines counted past a long comment")
equal(lines('local x = [[\n\n]] .. s .. (n or ("b" .. t))'), "3", "lines counted past a long string")
equal(lines('local x = "a\\\nb" .. (n or ("b" .. t))'), "2", "lines counted past an escaped newline")
equal(lines('local x = f(...) .. (n or ("b" .. t))'), "1", "varargs are not a concat")
equal(lines('local x = 1.5 .. (n or ("b" .. t))'), "1", "numbers")

-- The scanner and its tests are clean themselves.
equal(#check.check(dir, { dir }), 0, "tools/ is clean")

print("lua-concat-check tests passed")
