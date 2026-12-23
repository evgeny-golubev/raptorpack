-- Accent, agent and clock colours per agent kind, from v3's agents/*.lua.
local M = {}

M.kinds = {
	claude = { accent = "#D97757", agent = "#E89A7F", clock = "#6A9BCC" },
	codex = { accent = "#4B7BFF", agent = "#93A8FF", clock = "#60A5FA" },
	pi = { accent = "#E06C9F", agent = "#EE9BC0", clock = "#F472B6" },
	opencode = { accent = "#C9D1D9", agent = "#E4E8EC", clock = "#94A3B8" },
	agy = { accent = "#4285F4", agent = "#8AB4F8", clock = "#4285F4" },
	cursor = { accent = "#2DD4BF", agent = "#99F6E4", clock = "#14B8A6" },
}

--- The colours of agent kind `kind`, Claude's for an unknown one.
function M.of(kind)
	return M.kinds[kind] or M.kinds.claude
end

return M
