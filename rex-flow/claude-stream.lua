-- Turns `claude -p --output-format stream-json` events on stdin into readable
-- progress on stdout and saves the plain answer:
--   claude ... | rex do claude-stream.lua out=ANSWER_FILE
-- Until the result arrives, the file holds the text so far, so a run ended
-- early still leaves something to read.

local M = {}

local detail_keys = { "file_path", "notebook_path", "path", "pattern", "command", "url", "query", "skill", "description" }

local function str(v)
	return type(v) == "string" and v or ""
end

local function one_line(s)
	s = s:gsub("%c+", " ")
	if #s > 100 then
		s = s:sub(1, 100):gsub("[\192-\255]?[\128-\191]*$", "") .. "…"
	end
	return s
end

local function tool_line(block, cwd)
	local input = type(block.input) == "table" and block.input or {}
	local detail = ""
	for _, key in ipairs(detail_keys) do
		detail = str(input[key])
		if detail ~= "" then
			break
		end
	end
	if cwd ~= "" and detail:sub(1, #cwd + 1) == cwd .. "/" then
		detail = detail:sub(#cwd + 2)
	end
	return one_line("● " .. str(block.name) .. (detail ~= "" and " " .. detail or ""))
end

--- Reads event lines from the iterator `lines`. `show(text)` prints progress;
--- `save(text, replace)` adds to the saved answer, or replaces it.
function M.run(lines, show, save)
	local cwd, last = "", ""
	for line in lines do
		local ok, event = pcall(rex.json.decode, line)
		if not ok or type(event) ~= "table" then
			if line:match("%S") then
				save(line .. "\n")
				show(line .. "\n")
			end
		elseif event.type == "system" and event.subtype == "init" then
			cwd = str(event.cwd)
			show(str(event.model) .. "\n\n")
		elseif event.type == "assistant" then
			-- A subagent's text isn't part of the answer; its tool calls still show.
			local sub = str(event.parent_tool_use_id) ~= ""
			local content = type(event.message) == "table" and event.message.content
			for _, block in ipairs(type(content) == "table" and content or {}) do
				if block.type == "text" and not sub and str(block.text) ~= "" then
					last = block.text
					save(last .. "\n\n")
					show(last .. "\n\n")
				elseif block.type == "tool_use" then
					show((sub and "  " or "") .. tool_line(block, cwd) .. "\n")
				end
			end
		elseif event.type == "result" then
			if type(event.result) == "string" then
				save(event.result .. "\n", true)
				if event.result ~= last then
					show(event.result .. "\n")
				end
			elseif event.is_error == true then
				local first = type(event.errors) == "table" and str(event.errors[1]) or ""
				local message = "Error: " .. (first ~= "" and first or str(event.subtype)) .. "\n"
				save(message)
				show(message)
			end
		end
	end
end

local out = rex.args and rex.args.out
if out then
	local file = assert(io.open(tostring(out), "w"))
	M.run(io.stdin:lines(), function(text)
		io.stdout:write(text)
		io.stdout:flush()
	end, function(text, replace)
		if replace then
			file:close()
			file = assert(io.open(tostring(out), "w"))
		end
		assert(file:write(text))
		assert(file:flush())
	end)
	assert(file:close())
	return -- `rex do` fails on a returned table of functions
end

return M
