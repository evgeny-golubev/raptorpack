-- Run: rex do ~/.config/rex/extensions/ui/test.lua
-- The drawing helpers only build strings, so nothing here touches Rex.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local ui = dofile(dir .. "init.lua")
local agents = dofile(dir .. "../agents/init.lua")

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local function plain(s)
	return (s:gsub("\27%[[%d;?]*%a", ""))
end

-- Text.
equal(ui.width("\27[1mé ✓\27[0m"), 3, "width")
equal(ui.clip("\27[31mabcdef", 3), "\27[31mabc\27[0m", "clip")
equal(ui.clip("a\27[H\27[2Jb\27c\7d", 9), "abcd", "clip drops cursor moves and control characters")
local home = os.getenv("HOME") or ""
equal(ui.short_path("/src/app/lib/a.lua", "/src/app"), "lib/a.lua", "a path under the root")
if home ~= "" then
	equal(ui.short_path(home .. "/notes.md"), "~/notes.md", "a path under home")
end

-- Model names.
equal(ui.model_name("claude-haiku-5-5"), "Haiku 5.5", "a model's name")
equal(ui.model_name("gemini-4-neon-high"), "Gemini 4 Neon", "gemini model name prettified")
equal(ui.model_name("gpt-6"), "gpt-6", "other names as they are")

-- Native themes come from agents/<id>.lua through compile_theme.
for _, adapter in ipairs(agents.list) do
	equal(ui.themes[adapter.id] ~= nil, true, adapter.id .. " theme compiled from adapter")
end
local custom = ui.compile_theme({ accent = "#112233", gradient = { "#010203", "#040506" } })
equal(custom.accent, "\27[38;2;17;34;51m", "compile_theme converts hex accent")
equal(custom.agent, "\27[38;2;17;34;51m", "compile_theme falls back agent to accent")
equal(#custom.gradient, 2, "compile_theme converts hex gradient stops")

-- Gradients and gauges.
equal(plain(ui.paint_gradient("abc", custom.gradient, 1, 3)), "abc", "a gradient keeps the text")
equal(plain(ui.cells(0.5, 4, ui.colours.mint)), "▰▰▱▱", "a half-full gauge")
equal(ui.width(ui.cells(1, 5, ui.colours.mint, "▮", "▯", custom.gradient)), 5, "a gradient gauge keeps its width")
equal(ui.level_colour(95), ui.colours.red, "a high level is red")
equal(ui.level_colour(75), ui.colours.yellow, "a middle level is yellow")
equal(ui.level_colour(10), ui.colours.mint, "a low level is mint")
equal(ui.efforts.high, 3, "effort levels")

-- Boxes.
local out = {}
local head, bottom = ui.box(out, {}, 40, ui.colours.grey, "TITLE", "right", function(n)
	out[#out + 1] = string.rep("x", n + 10)
end)
equal(head, 1, "the top line")
equal(bottom, 3, "the bottom line")
for i, line in ipairs(out) do
	equal(ui.width(line), 40, "box line " .. i .. " fills the width")
end
equal(plain(out[2]), "│ " .. string.rep("x", 36) .. " │", "the body is clipped inside the frame")
local narrow = {}
ui.box(narrow, {}, ui.box_min - 1, ui.colours.grey, "TITLE", "", function()
	narrow[#narrow + 1] = "body"
end)
equal(plain(table.concat(narrow, "\n")), "TITLE\nbody", "a narrow box is a heading")
local lines = { folded = { Log = true }, actions = {}, sections = {} }
local top = ui.section(lines, 40, "Log", { title = "LOG" }, function() end)
equal(#lines, 1, "a folded section shows only its top line")
equal(lines.actions[top].kind, "fold", "and folds on a click")

-- The tab bar.
local bar, ranges = ui.tab_bar({ "Session", "Changes" }, "Session", 40, nil, nil, { on = false })
equal(ui.width(bar), 40, "the tab bar fills the width")
equal(ranges[1].action.tab, "Session", "a tab's click")
equal(ranges[#ranges].action.kind, "tab_settings", "the gear's click")

return "ui: all tests passed"
