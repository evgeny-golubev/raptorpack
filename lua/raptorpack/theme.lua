-- Accent, agent and clock colours per agent kind, from v3's agents/*.lua, and
-- the look of each agent state, for the sidecar and the Dashboard.
local f = require("extensions.raptorpack.format")
local c = f.colours

local M = {}

M.kinds = {
	claude = { accent = "#D97757", agent = "#E89A7F", clock = "#6A9BCC" },
	codex = { accent = "#4B7BFF", agent = "#93A8FF", clock = "#60A5FA" },
	pi = { accent = "#E06C9F", agent = "#EE9BC0", clock = "#F472B6" },
	opencode = { accent = "#C9D1D9", agent = "#E4E8EC", clock = "#94A3B8" },
	agy = { accent = "#4285F4", agent = "#8AB4F8", clock = "#4285F4" },
	grok = { accent = "#2DD4BF", agent = "#99F6E4", clock = "#14B8A6" },
}

--- The colours of agent kind `kind`, Claude's for an unknown one.
function M.of(kind)
	return M.kinds[kind] or M.kinds.claude
end

--- An agent's states, the most urgent first.
M.states = { "blocked", "error", "working", "done", "idle" }

M.looks = {
	blocked = { label = "needs you", colour = c.red, dot = "●" },
	error = { label = "failed", colour = { fg = 209 }, dot = "✕" },
	working = { label = "working", colour = c.blue, dot = "●" },
	done = { label = "done", colour = c.mint, dot = "✓" },
	idle = { label = "idle", colour = c.grey, dot = "○" },
}

--- The state both panels show for an agent with the `state` that it reports and
--- `asked` open requests to it, one of M.states: blocked while it has some, and
--- idle when unknown.
function M.state(agent)
	if (tonumber(agent.asked) or 0) > 0 then
		return "blocked"
	end
	return M.looks[agent.state] and agent.state or "idle"
end

--- The mark of an agent on Autopilot.
M.auto = { "AUTO", { fg = 207 } }

--- A routine's last result in the ROUTINES box; `mark` stands for `label` in a
--- narrow row, and a blocked run's is that of AGENTS.
M.routines = {
	blocked = { mark = "?", label = M.looks.blocked.label, colour = M.looks.blocked.colour },
	failed = { mark = "✕", label = "✕ failed", colour = M.looks.error.colour },
	missed = { mark = "!", label = "! missed", colour = c.yellow },
	running = { mark = "●", label = "running", colour = M.looks.working.colour },
	done = { mark = "✓", label = "✓", colour = M.looks.done.colour },
	skipped = { mark = "–", label = "skipped", colour = c.grey },
	new = { mark = "new", label = "new", colour = c.yellow },
}

--- The mark and label of `state` as a span; working is in the accent of agent
--- kind `kind`. With `asks`, a done or idle agent asks the user something.
function M.badge(state, kind, asks)
	if asks and (state == "done" or state == "idle") then
		return { "? asks you", c.yellow }
	end
	local look = M.looks[state]
	return { look.dot .. " " .. look.label, state == "working" and { fg = M.of(kind).accent } or look.colour }
end

--- The badge of agent `r` in `state`, as spans. The mark of a result takes that
--- of done or idle, unless the agent asks the user something.
function M.result_badge(state, r)
	local _, mark = f.report(r)
	if mark and not r.asks and (state == "done" or state == "idle") then
		local look = M.looks[state]
		return { mark, { " " .. look.label, look.colour } }
	end
	return { M.badge(state, r.agent, r.asks) }
end

return M
