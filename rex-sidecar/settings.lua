-- The extension's settings.json, and how a sidecar pane sits in its tab.
local M = {}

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

function M.tree(base)
	local settings = read_json(base .. "settings.json") or {}
	return settings.tree == true
end

function M.set_tree(base, on)
	local settings = read_json(base .. "settings.json") or {}
	settings.tree = on
	write_json(base .. "settings.json", settings)
end

--- Section name -> true, for the sections folded in the panel.
function M.folded(base)
	local settings = read_json(base .. "settings.json") or {}
	return type(settings.folded) == "table" and settings.folded or {}
end

--- Read again first: other panes change the same list.
function M.set_folded(base, name, on)
	local settings = read_json(base .. "settings.json") or {}
	settings.folded = type(settings.folded) == "table" and settings.folded or {}
	settings.folded[name] = on or nil
	write_json(base .. "settings.json", settings)
end

--- Folder path -> true, for the folders folded in a repository's tree.
function M.folded_dirs(base, root)
	local settings = read_json(base .. "settings.json") or {}
	local roots = type(settings.folded_dirs) == "table" and settings.folded_dirs or {}
	return type(roots[root]) == "table" and roots[root] or {}
end

function M.set_folded_dir(base, root, path, on)
	local settings = read_json(base .. "settings.json") or {}
	settings.folded_dirs = type(settings.folded_dirs) == "table" and settings.folded_dirs or {}
	local dirs = type(settings.folded_dirs[root]) == "table" and settings.folded_dirs[root] or {}
	dirs[path] = on or nil
	settings.folded_dirs[root] = next(dirs) and dirs or nil
	write_json(base .. "settings.json", settings)
end

--- Whether to offer installing leaf when it's missing; "Don't ask again"
--- turns it off.
function M.leaf_ask(base)
	local settings = read_json(base .. "settings.json") or {}
	return settings.leaf_ask ~= false
end

function M.set_leaf_ask(base, on)
	local settings = read_json(base .. "settings.json") or {}
	settings.leaf_ask = on
	write_json(base .. "settings.json", settings)
end

--- The tabs after Session, in the order shown, and the hidden ones: tab name ->
--- true.
function M.tabs(base)
	local settings = read_json(base .. "settings.json") or {}
	local tabs = type(settings.tabs) == "table" and settings.tabs or {}
	local order = type(tabs.order) == "table" and tabs.order or { "Changes" }
	local hidden = type(tabs.hidden) == "table" and tabs.hidden or {}
	-- Session was called Info before 1.7.
	for i, name in ipairs(order) do
		if name == "Info" then
			order[i] = "Session"
		end
	end
	hidden.Info = nil
	return order, hidden
end

function M.set_tabs(base, order, hidden)
	local settings = read_json(base .. "settings.json") or {}
	settings.tabs = { order = order, hidden = hidden }
	write_json(base .. "settings.json", settings)
end

--- Every sidecar pane's label starts with this; rex-resume skips them.
M.label_prefix = "Sidecar: "

function M.is_sidecar(label)
	return label ~= nil and label:sub(1, #M.label_prefix) == M.label_prefix
end

--- The share of the tab the agent panes keep.
M.ratio = 0.7

--- The window in a `session.view` result.
function M.window(view, window_id)
	for _, w in ipairs(view and view.windows or {}) do
		if w.window_id == window_id then
			return w
		end
	end
end

--- The window whose tiled layout holds `block_id`, or nil for a float (a Hub
--- run, which shares its tab's sidecar) or an unknown block.
function M.tab_of(view, block_id)
	for _, w in ipairs(view and view.windows or {}) do
		for _, l in ipairs(w.layers or {}) do
			if l.kind == "tiled" then
				for _, b in ipairs(l.blocks or {}) do
					if b.block_id == block_id then
						return w
					end
				end
			end
		end
	end
end

--- The split or block at the top of a tab's tiled layout, so the sidecar
--- pane spans the whole tab.
function M.tab_root(window)
	for _, l in ipairs(window and window.layers or {}) do
		if l.kind == "tiled" and l.layout then
			return l.layout.split and l.layout.split.split_id or l.layout.block_id
		end
	end
end

--- The tab's name for the sidecar's label: the name it was given, or else the
--- folder's name. An unnamed tab is labelled "Window <hex>".
function M.tab_name(window, root)
	local label = window and window.label
	if label and label ~= "" and not label:match("^Window %x+$") then
		return label
	end
	return root:match("[^/]+$") or root
end

--- The tab's sidecar pane, or nil.
function M.sidecar_in(window)
	for _, l in ipairs(window and window.layers or {}) do
		for _, b in ipairs(l.blocks or {}) do
			if M.is_sidecar(b.label) then
				return b.block_id
			end
		end
	end
end

--- The `session.new_split` arguments that open a sidecar pane running
--- `panel` for the tab `window_id`, right of `anchor` (the tab's root), in
--- `root`.
function M.split(session_id, anchor, window_id, name, root, rex_binary, panel, terminal)
	return {
		session_id = session_id,
		anchor_id = anchor,
		direction = "horizontal",
		side = "after",
		ratio = M.ratio,
		focus = false,
		layout = {
			block = {
				flavor = terminal .. ".shell",
				label = M.label_prefix .. name,
				options = {
					command = { rex_binary, "--autostart=false", "do", panel, "window=" .. window_id, "cwd=" .. root },
					shell = "none",
					cwd = root,
				},
			},
		},
	}
end

--- The tab a sidecar pane was opened for, from the `window=` argument on its
--- command line (see `split`), or nil.
function M.owner(args)
	return args and args:match("%swindow=(%S+)")
end

return M
