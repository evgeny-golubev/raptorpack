-- Who the crab pond shows and how: the tab's members as crabs (the selected
-- one the main crab) and the shown member's running subagents as small
-- crabs, from a window snapshot's data. Ported from v3's pond_scene.lua;
-- pond_draw.lua draws the result.
local f = require("extensions.raptorpack.format")
local theme = require("extensions.raptorpack.theme")
local running = require("extensions.raptorpack.box_agents_open").running

local M = {}

--- A span as 45s, 2m, 1h5m or 2d3h.
function M.duration(seconds)
	seconds = math.max(0, math.floor(seconds or 0))
	local d, h = math.floor(seconds / 86400), math.floor(seconds % 86400 / 3600)
	local m = math.floor(seconds % 3600 / 60)
	if d > 0 then
		return h > 0 and string.format("%dd%dh", d, h) or string.format("%dd", d)
	elseif h > 0 then
		return m > 0 and string.format("%dh%dm", h, m) or string.format("%dh", h)
	elseif m > 0 then
		return string.format("%dm", m)
	end
	return string.format("%ds", seconds)
end

--- A Claude session's outfit, from its model and effort.
function M.claude_outfit(model, effort)
	model, effort = (model or ""):lower(), (effort or ""):lower()
	if model:find("fable") then
		return "wizard"
	elseif model:find("opus") then
		if effort == "max" then
			return "scientist"
		elseif effort == "xhigh" then
			return "painter"
		elseif effort == "high" then
			return "royal"
		elseif effort == "low" then
			return "ninja"
		end
		return "cowboy"
	elseif model:find("sonnet") then
		return "musician"
	elseif model:find("haiku") then
		return "gardener"
	end
	return "plain"
end

--- Another agent's outfit, from its reasoning effort.
function M.other_outfit(effort)
	effort = (effort or ""):lower()
	if effort == "xhigh" or effort == "high" or effort == "max" then
		return "scientist"
	elseif effort == "low" or effort == "minimal" then
		return "ninja"
	end
	return "robot"
end

--- An agent's outfit, by its kind, model and effort.
function M.agent_outfit(kind, model, effort)
	if kind == "claude" then
		return M.claude_outfit(model, effort)
	end
	return M.other_outfit(effort)
end

--- Words that pick a subagent's outfit; a word in its type or task that
--- starts with one counts ("reviewing" for "review"), and the longest one
--- wins ("docker" is a server, not a doc). One of three letters or fewer
--- counts only whole, or with -s, -es or -ing.
local outfit_words = {
	explorer = { "explor", "search", "find", "locat", "investigat", "research", "scan", "survey", "look" },
	planner = { "plan", "architect", "outline", "spec", "strateg", "roadmap", "propos" },
	lookout = { "review", "audit", "verif", "check", "inspect", "monitor", "watch", "validat", "critiqu" },
	builder = { "build", "test", "compil", "fix", "implement", "install", "setup", "ci" },
	coder = { "code", "coding", "edit", "refactor", "renam", "port", "rewrit", "patch" },
	git = { "git", "commit", "branch", "merg", "rebas", "diff", "pr", "pull" },
	server = { "server", "docker", "database", "db", "api", "deploy", "infra", "sql", "backend" },
	diver = { "debug", "trac", "dig", "deep", "root", "profil", "crash", "bug", "ssh" },
	robot = { "agent", "automat", "workflow", "script", "bot", "orchestrat" },
	scientist = { "analy", "experiment", "benchmark", "measur", "data", "metric", "stat" },
	painter = { "design", "ui", "css", "style", "layout", "visual", "icon", "theme", "color", "sprite" },
	musician = { "doc", "readme", "writ", "summar", "explain", "translat", "note", "compos" },
	gardener = { "clean", "prun", "tidy", "remov", "delet", "upgrad", "depend", "migrat" },
	ninja = { "quick", "fast", "small", "simpl", "minor", "tiny" },
	royal = { "lead", "coordinat", "manag", "decid", "approv" },
	cowboy = { "wrangl", "hunt", "chase", "round" },
	wizard = { "generat", "transform", "magic", "convert", "prompt" },
}

--- Outfits a subagent can get at random, in a fixed order.
local subagent_outfits = {}
for outfit in pairs(outfit_words) do
	subagent_outfits[#subagent_outfits + 1] = outfit
end
table.sort(subagent_outfits)

--- A subagent's outfit, from the first word of its type, then its task, that
--- names one; otherwise one picked by the text, so it keeps it every redraw.
function M.subagent_outfit(agent_type, task)
	local text = ((agent_type or "") .. " " .. (task or "")):lower()
	for word in text:gmatch("%a+") do
		local best, length = nil, 0
		for _, outfit in ipairs(subagent_outfits) do
			for _, stem in ipairs(outfit_words[outfit]) do
				local hit
				if #stem > 3 then
					hit = word:sub(1, #stem) == stem
				else
					hit = word == stem or word == stem .. "s" or word == stem .. "es" or word == stem .. "ing"
				end
				if hit and #stem > length then
					best, length = outfit, #stem
				end
			end
		end
		if best then
			return best
		end
	end
	local hash = 0
	for i = 1, #text do
		hash = (hash * 31 + text:byte(i)) % 2147483647
	end
	return subagent_outfits[hash % #subagent_outfits + 1]
end

--- Merges crabs with the same name, detail, outfit and state into one, which
--- counts them and keeps the longest uptime. Sleeping crabs go last; the
--- rest keep their order.
function M.group(crabs)
	local out, by_key = {}, {}
	for _, crab in ipairs(crabs) do
		local key = table.concat({ crab.name or "", crab.detail or "", crab.outfit or "", crab.state or "" }, "\0")
		local first = by_key[key]
		if first then
			first.count = first.count + 1
			if crab.age and (not first.age or crab.age > first.age) then
				first.age = crab.age
			end
		else
			crab.count = 1
			by_key[key] = crab
			out[#out + 1] = crab
		end
	end
	for _, crab in ipairs(out) do
		if crab.count > 1 then
			crab.name = (crab.name or "") .. " ×" .. crab.count
		end
		if crab.state == "busy" and crab.age and not crab.extra then
			crab.extra = "up " .. M.duration(crab.age)
		end
	end
	local awake, sleeping = {}, {}
	for _, crab in ipairs(out) do
		table.insert(crab.state == "sleep" and sleeping or awake, crab)
	end
	for _, crab in ipairs(sleeping) do
		awake[#awake + 1] = crab
	end
	return awake
end

local function clean(s)
	s = s and f.plain(s)
	return s ~= "" and s or nil
end

local function member_crab(m)
	local kind = m.agent or "agent"
	return {
		block = m.block,
		color = theme.of(m.agent).accent,
		outfit = M.agent_outfit(m.agent, m.model, m.effort),
		state = m.state == "working" and "busy" or "idle",
		name = clean(m.name) or kind,
		detail = clean(m.model) or kind,
	}
end

local function subagent_crab(a, kind, now)
	return {
		age = tonumber(a.start) and now - a.start,
		color = theme.of(kind).agent,
		outfit = M.subagent_outfit(a.type, a.description),
		state = "busy",
		name = clean(a.description) or clean(a.type) or "agent",
		detail = clean(a.type),
	}
end

--- The pond's view of a window snapshot's data: `main`, the selected
--- member's crab (else the first member's), and `crabs`, the shown member's
--- running subagents first, then the other members, grouped.
function M.view(data, now)
	local members = data and data.members or {}
	local main_index = 1
	for i, m in ipairs(members) do
		if m.block == data.selected then
			main_index = i
		end
	end
	local result, crabs = {}, {}
	local shown = members[main_index]
	local kind = data and data.agent or (shown and shown.agent)
	for _, a in ipairs(data and data.agents or {}) do
		if running(a, now) then
			crabs[#crabs + 1] = subagent_crab(a, kind, now)
		end
	end
	for i, m in ipairs(members) do
		if i == main_index then
			result.main = member_crab(m)
		else
			crabs[#crabs + 1] = member_crab(m)
		end
	end
	result.crabs = M.group(crabs)
	return result
end

return M
