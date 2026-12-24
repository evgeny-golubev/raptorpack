-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local names = { "format", "theme", "box_agents_open" }
for _, name in ipairs(names) do
	package.loaded["extensions.raptorpack." .. name] = dofile(dir .. name .. ".lua")
end
local P = dofile(dir .. "pond_scene.lua")
local sprites = dofile(dir .. "pond_sprites.lua")
for _, name in ipairs(names) do
	package.loaded["extensions.raptorpack." .. name] = nil
end

-- The golden clock, 2026-12-23T09:30:00Z.
local now = 1798018200

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

-- The sprites: a crab's size, an outfit per name the scene picks, 256 glyphs.
equal(sprites.width, 14, "crab width")
equal(sprites.height, 12, "crab height")
equal(#sprites.glyphs, 256, "glyph count")
equal(sprites.glyphs[1], " ", "the empty cell")
equal(sprites.glyphs[256], "█", "the full cell")

local data = {
	selected = "block:2",
	agent = "claude",
	members = {
		{ block = "block:1", agent = "codex", model = "gpt-5", effort = "high", state = "idle", name = "codex-1" },
		{
			block = "block:2",
			agent = "claude",
			model = "Opus 4.7",
			effort = "xhigh",
			state = "working",
			name = "claude-1",
		},
		{ block = "block:3", agent = "pi", state = "blocked", name = "pi-1" },
	},
	agents = {
		{ id = "a1", type = "Explore", description = "Find the tab code", start = now - 90, last = now - 5 },
		{ id = "a2", type = "general-purpose", description = "Review the diff", start = now - 30, last = now - 2 },
		{ id = "a3", type = "Plan", description = "Old plan", start = now - 900, last = now - 800, finished = true },
		{ id = "a4", type = "Explore", description = "Gone quiet", start = now - 900, last = now - 400 },
	},
}

-- The selected member is the main crab; the others follow the subagents.
local view = P.view(data, now)
equal(view.main.name, "claude-1", "the selected member is the main crab")
equal(view.main.block, "block:2", "the main crab's block")
equal(view.main.state, "busy", "a working member is busy")
equal(view.main.color, "#D97757", "Claude's accent")
equal(view.main.outfit, "painter", "Opus at xhigh")
equal(view.main.detail, "Opus 4.7", "the model as detail")

-- Running subagents are crabs; finished and silent ones aren't.
equal(#view.crabs, 4, "two running subagents and two other members")
equal(view.crabs[1].name, "Find the tab code", "first subagent")
equal(view.crabs[1].outfit, "explorer", "subagent outfit")
equal(view.crabs[1].extra, "up 1m", "subagent uptime")
equal(view.crabs[1].color, "#E89A7F", "the shown agent's subagent colour")
equal(view.crabs[1].state, "busy", "subagents are busy")
equal(view.crabs[1].block, nil, "a subagent has no block")
equal(view.crabs[2].name, "Review the diff", "second subagent")
equal(view.crabs[2].outfit, "lookout", "review outfit")
equal(view.crabs[3].name, "codex-1", "the first other member")
equal(view.crabs[3].block, "block:1", "a member crab's block")
equal(view.crabs[3].state, "idle", "an idle member")
equal(view.crabs[3].outfit, "scientist", "Codex at high effort")
equal(view.crabs[3].color, "#4B7BFF", "Codex's accent")
equal(view.crabs[4].name, "pi-1", "the second other member")
equal(view.crabs[4].state, "idle", "a blocked member isn't busy")
equal(view.crabs[4].detail, "pi", "the kind without a model")
equal(view.crabs[4].outfit, "robot", "no effort")

-- Without a selection, the first member is the main crab.
local first = P.view({ members = data.members }, now)
equal(first.main.name, "codex-1", "the first member without a selection")
equal(#first.crabs, 2, "no subagents without agents")

-- Outfits by model and effort.
local outfits = {
	{ "claude", "Fable 1", nil, "wizard" },
	{ "claude", "Opus 4.7", "max", "scientist" },
	{ "claude", "Opus 4.7", "high", "royal" },
	{ "claude", "Opus 4.7", "medium", "cowboy" },
	{ "claude", "Opus 4.7", "low", "ninja" },
	{ "claude", "Sonnet 4.5", "high", "musician" },
	{ "claude", "Haiku 4.5", nil, "gardener" },
	{ "claude", nil, nil, "plain" },
	{ "codex", "gpt-5", "xhigh", "scientist" },
	{ "codex", "gpt-5", "minimal", "ninja" },
	{ "agy", nil, nil, "robot" },
}
for _, o in ipairs(outfits) do
	local what = o[1] .. " " .. tostring(o[2]) .. " " .. tostring(o[3])
	local outfit = P.agent_outfit(o[1], o[2], o[3])
	equal(outfit, o[4], what)
	equal(sprites.outfits[outfit] ~= nil, true, what .. ": a sprite")
end
equal(P.subagent_outfit("general-purpose", "Start the docker box"), "server", "the longest stem wins")
equal(P.subagent_outfit("Explore", "Fix the docker build"), "explorer", "the first word that names one")
equal(P.subagent_outfit("", "zzz"), P.subagent_outfit("", "zzz"), "a random outfit stays")
equal(sprites.outfits[P.subagent_outfit("", "zzz")] ~= nil, true, "a random outfit has a sprite")

-- Grouping: twins merge with a count and the longest uptime; sleeping
-- crabs go last; the rest keep their order.
local grouped = P.group({
	{ name = "sleepy", state = "sleep" },
	{ name = "Same", detail = "Explore", outfit = "explorer", state = "busy", age = 5 },
	{ name = "other", state = "idle" },
	{ name = "Same", detail = "Explore", outfit = "explorer", state = "busy", age = 3700 },
})
equal(#grouped, 3, "twins merged")
equal(grouped[1].name, "Same ×2", "group count")
equal(grouped[1].extra, "up 1h1m", "the longest uptime")
equal(grouped[2].name, "other", "order kept")
equal(grouped[3].name, "sleepy", "sleeping crabs last")

-- Escape sequences in agent text don't reach the terminal.
local escaped = P.view({
	members = { { block = "b1", agent = "claude", name = "claude\27]0;owned\7", model = "x\27[2J", state = "idle" } },
	agents = { { id = "e", type = "Explore\27[31m", description = "Find\27]52;c;aGk=\7 it", start = now } },
}, now)
equal(escaped.main.name, "claude", "member name cleaned")
equal(escaped.main.detail, "x", "model cleaned")
equal(escaped.crabs[1].name, "Find it", "subagent description cleaned")
equal(escaped.crabs[1].detail, "Explore", "subagent type cleaned")

-- No data or no members: no crabs.
for _, empty in ipairs({ {}, { members = {} } }) do
	local v = P.view(empty, now)
	equal(v.main, nil, "no main crab")
	equal(#v.crabs, 0, "no crabs")
end
equal(#P.view(nil, now).crabs, 0, "no data")

print("test_pond_scene: ok")
