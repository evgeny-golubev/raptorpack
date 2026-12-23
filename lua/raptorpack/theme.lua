-- Accent and clock colours per agent kind, from v3's agents/*.lua.
local M = {}

M.kinds = {
	claude = { accent = "#D97757", clock = "#6A9BCC" },
	codex = { accent = "#4B7BFF", clock = "#60A5FA" },
	pi = { accent = "#E06C9F", clock = "#F472B6" },
	opencode = { accent = "#C9D1D9", clock = "#94A3B8" },
	agy = { accent = "#4285F4", clock = "#4285F4" },
	cursor = { accent = "#2DD4BF", clock = "#14B8A6" },
}

--- The colours of agent kind `kind`, Claude's for an unknown one.
function M.of(kind)
	return M.kinds[kind] or M.kinds.claude
end

return M
