-- The extension's settings.json, and the crab pane's shape, shared by the
-- watcher and the toggle action.
local M = {}

--- The crab pane's label; rex-resume skips panes with it.
M.label = "Crabs"

--- The share of the tab the panes above the crab pane keep.
M.above_ratio = 0.912

local function read_json(path)
	local f = io.open(path, "r")
	if not f then
		return nil
	end
	local text = f:read("*a")
	f:close()
	local ok, value = pcall(rex.json.decode, text)
	return ok and type(value) == "table" and value or nil
end

--- Written whole and renamed into place, so a reader never sees half a file.
--- The temporary name is unique: several panes write the same file.
local function write_json(path, value)
	local text = assert(rex.json.encode(value, { indent = true }))
	local tmp = string.format("%s.%d.tmp", path, math.random(1, 1000000000))
	local f, err = io.open(tmp, "w")
	if not f then
		error(err, 0)
	end
	local wrote, write_err = f:write(text, "\n")
	local closed, close_err = f:close()
	local renamed, rename_err = false, nil
	if wrote and closed then
		renamed, rename_err = os.rename(tmp, path)
	end
	if not renamed then
		os.remove(tmp)
		error(write_err or close_err or rename_err or "settings not saved", 0)
	end
end

function M.auto_show(base)
	local settings = read_json(base .. "settings.json") or {}
	return settings.auto_show ~= false
end

function M.set_auto_show(base, on)
	local settings = read_json(base .. "settings.json") or {}
	settings.auto_show = on
	write_json(base .. "settings.json", settings)
end

--- The split or block at the top of a tab's tiled layout in a
--- `session.view` result, so the crab pane spans the whole tab.
function M.tab_root(view, window_id)
	for _, w in ipairs(view and view.windows or {}) do
		if w.window_id == window_id then
			for _, layer in ipairs(w.layers or {}) do
				if layer.kind == "tiled" and layer.layout then
					local layout = layer.layout
					return layout.split and layout.split.split_id or layout.block_id
				end
			end
		end
	end
end

--- `session.new_split` arguments for a crab pane below `anchor`, running
--- pond.lua from `dir`.
function M.split(session_id, anchor, rex_binary, dir)
	return {
		session_id = session_id,
		anchor_id = anchor,
		direction = "vertical",
		side = "after",
		ratio = M.above_ratio,
		focus = false,
		layout = {
			block = {
				flavor = "com.superlogical.terminal.shell",
				label = M.label,
				options = {
					command = { rex_binary, "--autostart=false", "do", dir .. "pond.lua" },
					shell = "none",
					cwd = os.getenv("HOME") or "",
				},
			},
		},
	}
end

return M
