-- The extension's settings.json, and how a sidecar pane sits beside its agent.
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

function M.trim(text)
	return (text:match("^%s*(.-)%s*$"))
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
	local order = type(tabs.order) == "table" and tabs.order or { "Changes", "Artifacts" }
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

--- Directory -> { Lua pattern -> link basis }, for the Artifacts tab and the
--- Search Panel.
function M.link_patterns(base)
	local settings = read_json(base .. "settings.json") or {}
	return type(settings.link_patterns) == "table" and settings.link_patterns or {}
end

--- The command Rex View edits files with, or nil for $VISUAL, $EDITOR or vim.
function M.editor(base)
	local settings = read_json(base .. "settings.json") or {}
	return type(settings.editor) == "string" and settings.editor ~= "" and settings.editor or nil
end

--- Blank or nil resets it to the default.
function M.set_editor(base, command)
	local settings = read_json(base .. "settings.json") or {}
	command = command and M.trim(command)
	settings.editor = command ~= "" and command or nil
	write_json(base .. "settings.json", settings)
end

--- Directory -> { pattern -> basis }. A pattern saved without a directory
--- counts as one for "/", every project.
local function pattern_groups(settings)
	local groups = {}
	for key, value in pairs(type(settings.link_patterns) == "table" and settings.link_patterns or {}) do
		if type(value) == "table" then
			groups[key] = groups[key] or {}
			for pattern, basis in pairs(value) do
				groups[key][pattern] = basis
			end
		elseif type(value) == "string" then
			groups["/"] = groups["/"] or {}
			groups["/"][key] = value
		end
	end
	return groups
end

local function save_groups(base, settings, groups)
	for dir, patterns in pairs(groups) do
		if next(patterns) == nil then
			groups[dir] = nil
		end
	end
	settings.link_patterns = next(groups) and groups or nil
	write_json(base .. "settings.json", settings)
end

--- Every link pattern as { dir, pattern, basis }, sorted by directory, then
--- pattern.
function M.link_pattern_list(base)
	local list = {}
	for dir, patterns in pairs(pattern_groups(read_json(base .. "settings.json") or {})) do
		for pattern, basis in pairs(patterns) do
			if type(basis) == "string" then
				list[#list + 1] = { dir = dir, pattern = pattern, basis = basis }
			end
		end
	end
	table.sort(list, function(a, b)
		if a.dir ~= b.dir then
			return a.dir < b.dir
		end
		return a.pattern < b.pattern
	end)
	return list
end

--- Adds a pattern, or replaces `old` ({ dir, pattern }) with it in the same
--- write, so a failed save never loses the old one.
function M.add_link_pattern(base, dir, pattern, basis, old)
	local settings = read_json(base .. "settings.json") or {}
	local groups = pattern_groups(settings)
	if old and groups[old.dir] then
		groups[old.dir][old.pattern] = nil
	end
	groups[dir] = groups[dir] or {}
	groups[dir][pattern] = basis
	save_groups(base, settings, groups)
end

function M.remove_link_pattern(base, dir, pattern)
	local settings = read_json(base .. "settings.json") or {}
	local groups = pattern_groups(settings)
	if groups[dir] then
		groups[dir][pattern] = nil
	end
	save_groups(base, settings, groups)
end

--- A directory typed for a link pattern, absolute and without trailing
--- slashes, or nil and why not. `~` stands for `home`.
function M.pattern_dir(text, home)
	local dir = M.trim(text or "")
	if dir == "~" then
		dir = home
	elseif dir:sub(1, 2) == "~/" then
		dir = home .. dir:sub(2)
	end
	if dir:sub(1, 1) ~= "/" then
		return nil, "The directory must start with / or ~/."
	end
	dir = dir:gsub("/+$", "")
	return dir == "" and "/" or dir
end

--- Whether `basis` can start a link.
function M.valid_basis(basis)
	return type(basis) == "string" and basis:match("^https?://") ~= nil
end

--- Every sidecar pane's label starts with this; rex-resume skips them.
M.label_prefix = "Sidecar: "

function M.is_sidecar(label)
	return label ~= nil and label:sub(1, #M.label_prefix) == M.label_prefix
end

--- The share of the split the agent pane keeps.
M.ratio = 0.7

--- The `session.new_split` arguments that open a sidecar pane running
--- `panel` to the right of the agent pane `agent`, in `root`.
function M.split(session_id, agent, root, rex_binary, panel, terminal)
	return {
		session_id = session_id,
		anchor_id = agent,
		direction = "horizontal",
		side = "after",
		ratio = M.ratio,
		focus = false,
		layout = {
			block = {
				flavor = terminal .. ".shell",
				label = M.label_prefix .. (root:match("[^/]+$") or root),
				options = {
					command = { rex_binary, "--autostart=false", "do", panel, "claude=" .. agent, "cwd=" .. root },
					shell = "none",
					cwd = root,
				},
			},
		},
	}
end

--- The agent pane a sidecar pane was opened for, from the `claude=` argument
--- on its command line (see `split`), or nil.
function M.owner(args)
	return args and args:match("%sclaude=(%S+)")
end

local function first_leaf(node)
	if node and node.split then
		return first_leaf(node.split.before)
	end
	return node and node.block_id
end

--- The sidecar pane of `agent` in a layout, or nil: the first pane after
--- the nearest split that has the agent before it, when `is_sidecar` says
--- it is one. Either pane may have been split again since it opened. When
--- `is_agent` finds another agent before `agent` on that side, the sidecar
--- is that agent's.
function M.sidecar_of(node, agent, is_sidecar, is_agent)
	local found
	local function first_agent(n)
		if not n then
			return nil
		end
		if not n.split then
			return is_agent(n.block_id) and n.block_id or nil
		end
		return first_agent(n.split.before) or first_agent(n.split.after)
	end
	local function walk(n)
		if not n then
			return false
		end
		if not n.split then
			return n.block_id == agent
		end
		if walk(n.split.before) then
			local first = found == nil and first_agent(n.split.before) == agent and first_leaf(n.split.after)
			if first and is_sidecar(first) then
				found = first
			end
			return true
		end
		return walk(n.split.after)
	end
	walk(node)
	return found
end

--- The sidecar pane of `agent` among `sidecars`: the one opened for it, by
--- `owner_of`, or else one `sidecar_of` finds among those whose owner can't
--- be read.
function M.sidecar_for(node, agent, sidecars, owner_of, is_agent)
	local unread = {}
	for _, id in ipairs(sidecars) do
		local owner = owner_of(id)
		if owner == agent then
			return id
		end
		unread[id] = owner == nil
	end
	return M.sidecar_of(node, agent, function(id)
		return unread[id] == true
	end, is_agent)
end

--- The block in the same split as `block_id`, when `block_id` is that split's
--- `side` ("before" or "after") and the other side is a single block.
--- `node` is a layer's layout from `session.view`.
function M.beside(node, block_id, side)
	local split = node and node.split
	if not split then
		return nil
	end
	local other = side == "before" and split.after or split.before
	if split[side] and split[side].block_id == block_id then
		return other and other.block_id
	end
	return M.beside(split.before, block_id, side) or M.beside(split.after, block_id, side)
end

return M
