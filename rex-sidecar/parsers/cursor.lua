-- Reads the copy of a Cursor CLI chat that agents/cursor.lua writes: one
-- AI-SDK message per line, in order, {role, content}. Content is a string or
-- a list of parts: text, reasoning and tool-call parts in an assistant
-- message, tool-result parts in a later "tool" message, matched by
-- toolCallId. The person's words are wrapped in <user_query>; the first user
-- message is a <user_info> preamble that names the workspace.
-- `P` is panel.lua's module; see parsers/claude.lua.
--
-- Messages carry no timestamps, so turns have no length, and Cursor logs no
-- permission decisions, so the Gate box stays empty for a Cursor pane.
return function(P)
	local R = { id = "cursor" }

	local function texts(content)
		if type(content) == "string" then
			return content
		end
		local out = {}
		for _, part in ipairs(type(content) == "table" and content or {}) do
			if type(part) == "table" and part.type == "text" and type(part.text) == "string" then
				out[#out + 1] = part.text
			end
		end
		return table.concat(out, "\n")
	end

	--- The prompt the person wrote, or nil for what Cursor adds itself.
	function R.prompt_text(text)
		text = tostring(text or "")
		local query = text:match("<user_query>(.-)</user_query>")
		if query then
			text = query
		elseif text:match("^%s*<") or text:match("^%s*%[Previous conversation summary%]") then
			return nil
		end
		text = text:gsub("^%s+", ""):gsub("%s+$", "")
		return text ~= "" and text or nil
	end

	local function created_hunks(content)
		local lines = {}
		local text = tostring(content or ""):gsub("\n$", "")
		if text ~= "" then
			for line in P.each_line(text .. "\n") do
				lines[#lines + 1] = "+" .. line
			end
		end
		return { { oldStart = 0, oldLines = 0, newStart = 1, newLines = #lines, lines = lines } }
	end

	--- The hunks of a replacement edit; Cursor logs no line numbers.
	local function replace_hunks(input)
		local edits = type(input.edits) == "table" and input.edits or { input }
		local chunks = {}
		for _, e in ipairs(edits) do
			if type(e) == "table" then
				chunks[#chunks + 1] = { Target = e.old_string or e.oldString, Replacement = e.new_string or e.newString }
			end
		end
		local hunks = P.parsers.agy.edit_hunks({ ReplacementChunks = chunks })
		return hunks
	end

	--- A path as an absolute one, against the chat's workspace.
	local function absolute(state, path)
		path = tostring(path)
		if path:sub(1, 1) == "/" or not state.root then
			return path
		end
		local rel = path:gsub("^%./", "")
		return state.root .. "/" .. rel
	end

	--- A Shell result's exit code and its output without Cursor's framing.
	function R.shell_result(result)
		result = tostring(result or "")
		local exit = tonumber(result:match("^%s*Exit code: (%-?%d+)"))
		local output = result:match("```\n(.-)\n?```") or result
		return exit, (output:gsub("^%s+", ""))
	end

	local edit_tools = { Edit = true, StrReplace = true, MultiEdit = true, search_replace = true }

	local function tool_result(state, part)
		local id = part.toolCallId
		local call = id and state.tools[id]
		if not call then
			return
		end
		state.tools[id] = nil
		state.waiting[id] = nil
		local name, input = call.name, call.input
		local result = type(part.result) == "string" and part.result or texts(part.result)
		local failed = part.isError == true
		local target = input.path or input.file_path or input.target_file
		if name == "Shell" then
			local exit, output = R.shell_result(result)
			failed = failed or (exit ~= nil and exit ~= 0)
			if failed then
				state.turn.errors = state.turn.errors + 1
			end
			P.command_ran(state, tostring(input.command or ""), failed, output, false, input.description)
			return
		end
		if failed then
			state.turn.errors = state.turn.errors + 1
			return
		end
		if name == "Write" and target then
			local path = absolute(state, target)
			P.add_hunks(state, path, created_hunks(input.contents or input.content or input.fileText), true)
			state.turn.edits = state.turn.edits + 1
			P.log(state, "main", "Write → " .. P.short_path(path, state.root))
		elseif edit_tools[name] and target then
			local path = absolute(state, target)
			P.add_hunks(state, path, replace_hunks(input), false)
			state.turn.edits = state.turn.edits + 1
			P.log(state, "main", "Edit → " .. P.short_path(path, state.root))
		elseif name == "Delete" and target then
			local path = absolute(state, target)
			local f = P.add_hunks(state, path, {}, false)
			f.deleted = true
			state.turn.edits = state.turn.edits + 1
			P.log(state, "main", "Delete → " .. P.short_path(path, state.root))
		elseif name == "Read" and target then
			P.log(state, "main", "read " .. P.short_path(absolute(state, target), state.root), "explore")
		elseif name == "Grep" or name == "Glob" then
			local pattern = input.pattern or input.glob_pattern
			if pattern then
				P.log(state, "main", name:lower() .. " " .. tostring(pattern), "explore")
			end
		elseif (name == "WebFetch" or name == "Fetch") and input.url then
			P.log(state, "main", P.short_url(input.url), "web")
		elseif name == "WebSearch" and (input.query or input.search_term) then
			P.log(state, "main", tostring(input.query or input.search_term), "search")
		end
	end

	local function assistant(state, content)
		state.requests = state.requests + 1
		if type(content) == "string" then
			if content:match("%S") then
				P.reply(state, content)
			end
			return
		end
		for _, part in ipairs(type(content) == "table" and content or {}) do
			part = type(part) == "table" and part or {}
			if part.type == "text" and type(part.text) == "string" and part.text:match("%S") then
				P.reply(state, part.text)
			elseif part.type == "tool-call" and part.toolCallId then
				local args = type(part.args) == "table" and part.args or (type(part.input) == "table" and part.input or {})
				state.tools[part.toolCallId] = { name = tostring(part.toolName or ""), input = args }
			end
		end
	end

	--- Adds one line of the copy to the state.
	function R.record(state, r)
		state.seq = state.seq + 1
		local role = r.role
		if role == "user" then
			state.waiting = {}
			state.tools = {}
			local text = texts(r.content)
			local root = text:match("^%s*<user_info>") and text:match("Workspace Path:[ \t]*([^\n]+)")
			root = root and root:gsub("%s+$", "")
			if root and root ~= "" then
				state.root = root
			elseif text:match("^%s*%[Previous conversation summary%]") then
				state.compactions = state.compactions + 1
				P.log(state, "main", "Compacted context", "lifecycle")
			end
			local prompt = R.prompt_text(text)
			if prompt then
				P.add_prompt(state, prompt)
			end
		elseif role == "assistant" then
			assistant(state, r.content)
		elseif role == "tool" then
			for _, part in ipairs(type(r.content) == "table" and r.content or {}) do
				if type(part) == "table" and part.type == "tool-result" then
					tool_result(state, part)
				end
			end
		end
	end

	function R.skip()
		return false
	end

	--- Cursor's CLI shows no subagents; this keeps the parser's interface.
	function R.agent_record(a, r)
		if r.role ~= "assistant" then
			return
		end
		a.steps = a.steps + 1
		for _, part in ipairs(type(r.content) == "table" and r.content or {}) do
			part = type(part) == "table" and part or {}
			if part.type == "tool-call" then
				P.agent_tool(a, part.toolName, P.tool_target(part.toolName, part.args))
			elseif part.type == "text" and type(part.text) == "string" and part.text:match("%S") then
				a.answer = part.text
			end
		end
	end

	--- The final reply in each of the last n turns, newest first.
	function R.turns(lines, n)
		local turns, current = {}, nil
		for i = #lines, 1, -1 do
			local ok, r = pcall(rex.json.decode, lines[i])
			r = ok and type(r) == "table" and r or {}
			if r.role == "assistant" and not current then
				local text = texts(r.content)
				if text:match("%S") then
					current = text
				end
			elseif r.role == "user" and R.prompt_text(texts(r.content)) then
				if current then
					turns[#turns + 1] = current
					current = nil
				end
				if #turns >= n then
					break
				end
			end
		end
		if current and #turns < n then
			turns[#turns + 1] = current
		end
		return turns
	end

	return R
end
