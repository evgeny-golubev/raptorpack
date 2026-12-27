-- Run: rex do ~/.config/rex/extensions/agents/test.lua
-- Fakes sqlite3 and ps, and uses a throwaway folder for Claude Code's files:
-- it doesn't read the real ~/.claude or ~/.codex.
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local A = dofile(dir .. "init.lua")
local U, claude, codex, agy = A.util, A.claude, A.codex, A.agy

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local real_exec = U.exec
local real_home = U.home
local queries, rows_for, args_of, etime_of, lsof_of = {}, nil, {}, {}, {}
local tmp

--- sqlite3 answers with the rows `rows_for(query)` gives; ps with the
--- command lines and ages set for a pid; anything else runs.
U.exec = function(argv)
	if argv[1] == "/usr/bin/sqlite3" and tostring(argv[4]):sub(1, #tmp + 9) == tmp .. "/.cursor/" then
		return real_exec(argv)
	elseif argv[1] == "/usr/bin/sqlite3" then
		queries[#queries + 1] = argv[5]
		local rows = rows_for and rows_for(argv[5]) or {}
		return { ok = true, stdout = #rows > 0 and rex.json.encode(rows) or "" }
	elseif argv[1] == "/usr/sbin/lsof" then
		local out = lsof_of[tonumber(argv[3])]
		return { ok = out ~= nil, stdout = out or "" }
	elseif argv[1] == "/bin/ps" then
		local pid = tonumber(argv[#argv])
		if argv[4] == "args=" then
			return { ok = args_of[pid] ~= nil, stdout = (args_of[pid] or "") .. "\n" }
		end
		return { ok = etime_of[pid] ~= nil, stdout = (etime_of[pid] or "") .. "\n" }
	end
	return real_exec(argv)
end

tmp = real_exec({ "mktemp", "-d" }).stdout:gsub("%s+$", "")

local ok, err = pcall(function()
	-- A Hub pane's agent is a job of run-wrapper.sh, the pane's foreground.
	do
		local wrapper = { pid = 10, argv0 = "bash", cwd = "/src" }
		local ran = {}
		local function exec(argv)
			ran[#ran + 1] = argv[1]
			if argv[1] == "/usr/bin/pgrep" then
				equal(argv[3], "10", "children of the wrapper")
				return { ok = true, stdout = "11\n12\n" }
			end
			equal(argv[#argv], "11,12", "both children read")
			return { ok = true, stdout = "   11 tee /tmp/out\n   12 /opt/bin/codex --full-auto\n" }
		end
		local p = A.hub_process({ foreground = wrapper }, exec)
		equal(A.in_process(p), codex, "the job is codex")
		equal(p.foreground.pid, 12, "its pid")
		equal(p.foreground.cwd, "/src", "the wrapper's folder")
		local direct = { foreground = { pid = 5, argv0 = "claude" } }
		ran = {}
		equal(A.hub_process(direct, exec), direct, "an agent in front is kept")
		equal(#ran, 0, "no command for it")
		local none = { foreground = wrapper }
		equal(A.hub_process(none, function()
			return { ok = true, stdout = "" }
		end), none, "no agent job keeps the process")
		equal(A.is_hub("Hub: codex · fix"), true, "a Hub label")
		equal(A.is_hub("shell"), false, "another label")
	end
	-- Which agent a pane runs.
	equal(A.of({ argv0 = "/opt/homebrew/bin/codex" }), codex, "codex by path")
	equal(A.of({ argv0 = "claude" }), claude, "claude by name")
	equal(A.of({ argv0 = "codex-helper" }), nil, "only the program itself")
	equal(A.of(nil), nil, "no process")
	local adapter, p = A.find({ argv0 = "git" }, { { argv0 = "/bin/codex", pid = 9 }, { argv0 = "-zsh" } })
	equal(adapter, codex, "an agent a command runs under")
	equal(p.pid, 9, "its process")
	local _, _, pid = A.in_process({ foreground = { argv0 = "claude", pid = 7 } })
	equal(pid, 7, "the agent's pid")
	equal(A.in_process(nil), nil, "no process call")
	equal(A.find({ argv0 = "nvim" }, {}), nil, "no agent")

	-- Codex titles.
	equal(codex.title_name("Check Hydra domain skill | precog"), "Check Hydra domain skill", "name before the folder")
	equal(codex.title_name("⠴ TAL-185: compare | TAL-185"), "TAL-185: compare", "without a spinner")
	equal(codex.title_name("Name | with | bars | folder"), "Name | with | bars", "only the last bar is the folder's")
	equal(codex.title_name("⠋⠙ Two frames | x"), "Two frames", "a spinner of several frames")
	equal(codex.title_name("é first | x"), "é first", "other leading letters kept")
	equal(codex.title_name("🚀 Launch | x"), "🚀 Launch", "a leading emoji kept")
	local name, cut = codex.title_name("I want to do some hill climbing on [Image #1]... | precog")
	equal(name, "I want to do some hill climbing on [Image #1]", "a cut name's start")
	equal(cut, true, "a cut name")
	equal(select(2, codex.title_name("Whole | x")), false, "a whole name")
	equal(codex.title_name("codex | precog"), nil, "no name yet")
	equal(codex.title_name(nil), nil, "no title")
	equal(codex.resume_id("/x/codex resume 01a1e306-06f5-79d2-8798-94017387b6ca"), "01a1e306-06f5-79d2-8798-94017387b6ca", "resumed thread")
	equal(codex.resume_id("/x/codex"), nil, "a new thread")
	equal(codex.pick_db("state_4.sqlite\nstate_12.sqlite\nstate_5.sqlite-wal\nlogs_2.sqlite\n"), "state_12.sqlite", "newest state database")
	equal(codex.pick_db(""), nil, "no state database")
	equal(codex.window_label(300), "5h", "hours")
	equal(codex.window_label(10080), "7d", "days")
	equal(codex.window_label(90), "90m", "minutes")
	local limits = codex.limits({ primary = { used_percent = 12.5, window_minutes = 300, resets_at = 99 }, secondary = { window_minutes = 10080 } })
	equal(#limits, 1, "limits with a percentage")
	equal(limits[1].label, "5h", "limit label")
	equal(limits[1].used, 12.5, "limit used")
	equal(limits[1].resets_at, 99, "limit reset")

	-- A pane's thread: by title, then resume, then directory and start.
	local row = { id = "t1", rollout_path = "/r/t1.jsonl", cwd = "/src/app", name = "Fix parser", model = "gpt-test", reasoning_effort = "high", created_at = 100 }
	queries = {}
	rows_for = function(q)
		return q:find("name = 'Fix parser' and cwd = '/src/app'", 1, true) and { row } or {}
	end
	equal(codex.find_thread("/db", { pid = 1, cwd = "/src/app", title = "Fix parser | app" }).id, "t1", "by title")
	equal(#queries, 1, "one query for a title")
	equal(queries[1]:find("source not like '{%'", 1, true) ~= nil, true, "top-level threads only")
	equal(queries[1]:find("source <> 'exec'", 1, true) ~= nil, true, "no codex exec runs")
	equal(queries[1]:find("<> 'codex_exec'", 1, true) ~= nil, true, "no codex exec originator")

	queries = {}
	rows_for = function(q)
		return q:find("name = 'Fix parser'", 1, true) and not q:find("cwd =", 1, true) and { row } or {}
	end
	equal(codex.find_thread("/db", { pid = 1, cwd = "/moved", title = "Fix parser | app" }).id, "t1", "a whole name anywhere")

	queries = {}
	rows_for = function(q)
		local here = q:find("cwd = '/elsewhere'", 1, true)
		return (q:find("instr(name, 'Fix par') = 1", 1, true) and not here) and { row } or {}
	end
	equal(codex.find_thread("/db", { pid = 1, cwd = "/elsewhere", title = "Fix par... | app", args = "/x/codex", started = 0 }), nil,
		"the start of a name only in the pane's directory")
	queries = {}
	rows_for = function(q)
		return q:find("instr(name, 'Fix par') = 1 and cwd = '/src/app'", 1, true) and { row } or {}
	end
	equal(codex.find_thread("/db", { pid = 1, cwd = "/src/app", title = "Fix par... | app" }).id, "t1", "by a cut title in its directory")

	queries = {}
	args_of[2] = "/x/codex resume a1b2-aaaa-bbbb-cccc-dddd"
	rows_for = function(q)
		return q:find("id = 'a1b2-aaaa-bbbb-cccc-dddd'", 1, true) and { row } or {}
	end
	equal(codex.find_thread("/db", { pid = 2, cwd = "/src/app", title = "codex | app" }).id, "t1", "by resume")

	queries = {}
	args_of[3] = "/x/codex"
	rows_for = function(q)
		return q:find("cwd = '/src/app' and created_at >= 995", 1, true) and { row } or {}
	end
	equal(codex.find_thread("/db", { pid = 3, cwd = "/src/app", started = 1000 }).id, "t1", "by directory and start")
	rows_for = function(q)
		return q:find("created_at >= 995", 1, true) and { row, row } or {}
	end
	equal(codex.find_thread("/db", { pid = 3, cwd = "/src/app", started = 1000 }), nil, "no guess between two new threads")
	equal(codex.find_thread("/db", { pid = 3 }), nil, "nothing to go on")

	rows_for = function(q)
		return q:find("'it''s'", 1, true) and { row } or {}
	end
	equal(codex.find_thread("/db", { pid = 4, title = "it's | x" }).id, "t1", "quotes in a name")

	-- A session, reused for a few seconds.
	local db = codex.db
	codex.db = function()
		return "/db"
	end
	etime_of[5] = "01:00"
	queries = {}
	rows_for = function(q)
		if q:find("from threads where archived", 1, true) then
			return { row }
		end
		return {}
	end
	local sess = codex.session({ pid = 5, cwd = "/src/app", title = "Fix parser | app" })
	equal(sess.id, "t1", "session id")
	equal(sess.transcript, "/r/t1.jsonl", "session rollout")
	equal(sess.name, "Fix parser", "session name")
	equal(sess.model, "gpt-test", "session model")
	equal(sess.effort, "high", "session effort")
	equal(math.abs(sess.started - (os.time() - 60)) <= 2, true, "uptime from the process")
	local asked = #queries
	codex.session({ pid = 5, cwd = "/src/app", title = "Fix parser | app" })
	equal(#queries, asked, "reused within the cache time")
	codex.session({ pid = 5, cwd = "/src/app", title = "⠴ Fix parser | app" })
	equal(#queries, asked, "reused while the spinner turns")

	-- Subagents run while their thread moves.
	rows_for = function(q)
		if q:find("thread_spawn_edges", 1, true) then
			return {
				{ id = "s1", rollout_path = "/r/s1.jsonl", agent_path = "/root/review_parser", agent_nickname = "Hume", created_at = 10, updated_at = 1000 },
				{ id = "s2", rollout_path = "/r/s2.jsonl", agent_nickname = "Kant", created_at = 20, updated_at = 100 },
			}
		end
		return {}
	end
	local subs = codex.subagents({ id = "t1" }, 1100)
	equal(#subs, 2, "codex subagents")
	equal(subs[1].description, "review parser", "named by its path")
	equal(subs[1].type, "Hume", "its nickname")
	equal(subs[1].running, true, "moved recently")
	equal(subs[2].description, "Kant", "named by its nickname without a path")
	equal(subs[2].running, false, "quiet for long")
	codex.db = db

	-- The account's latest limits, from the end of a rollout.
	local rollout = tmp .. "/rollout.jsonl"
	local f = assert(io.open(rollout, "w"))
	f:write('{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":5,"window_minutes":300}}}}\n')
	f:write('{"type":"event_msg","payload":{"type":"agent_message"}}\n')
	f:write('{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":77,"window_minutes":10080}}}}\n')
	f:write('{"type":"event_msg","payload":{"type":"task_complete"}}\n')
	f:close()
	equal(codex.last_rate_limits(rollout).primary.used_percent, 77, "the last limits")
	equal(codex.last_rate_limits(tmp .. "/none.jsonl"), nil, "no rollout")

	-- Claude: the session file, the transcript, the status line and subagents.
	U.home = tmp
	local config = tmp .. "/.claude"
	real_exec({ "mkdir", "-p", config .. "/sessions", config .. "/projects/-src-app/sid/subagents", config .. "/state/statusline" })
	local function write(path, text)
		local out = assert(io.open(path, "w"))
		out:write(text)
		out:close()
	end
	write(config .. "/sessions/42.json", rex.json.encode({ sessionId = "sid", cwd = "/src/app", startedAt = 5000, status = "busy", name = "fallback" }))
	write(config .. "/projects/-src-app/sid.jsonl", "")
	write(config .. "/state/statusline/sid.json", rex.json.encode({
		session_name = "Panel work",
		model = { id = "claude-test-1-0", display_name = "Test 1.0" },
		effort = { level = "high" },
		context_window = { context_window_size = 200000 },
		rate_limits = { five_hour = { used_percentage = 30, resets_at = 9 }, seven_day = { used_percentage = 60 } },
	}))
	write(config .. "/projects/-src-app/sid/subagents/agent-a1.jsonl", "")
	write(config .. "/projects/-src-app/sid/subagents/agent-a1.meta.json", rex.json.encode({ agentType = "Explore", description = "find it" }))
	write(config .. "/projects/-src-app/sid/subagents/agent-a2.jsonl", "")
	write(config .. "/projects/-src-app/sid/subagents/agent-a2.meta.json", rex.json.encode({ agentType = "Plan", finished = true }))
	if os.getenv("CLAUDE_CONFIG_DIR") and os.getenv("CLAUDE_CONFIG_DIR") ~= "" then
		print("CLAUDE_CONFIG_DIR is set; it's read before the test folder")
	end
	local cs = claude.session({ pid = 42 })
	equal(cs.id, "sid", "claude session")
	equal(cs.transcript, config .. "/projects/-src-app/sid.jsonl", "claude transcript")
	equal(cs.name, "Panel work", "claude session name")
	equal(cs.working, true, "claude working")
	equal(cs.started, 5, "claude start in seconds")
	equal(cs.model, "claude-test-1-0", "claude model")
	equal(cs.model_label, "Test 1.0", "claude model label")
	equal(cs.effort, "high", "claude effort")
	equal(cs.status.window, 200000, "claude context window")
	equal(cs.status.limits[1].label, "5h", "claude 5h limit")
	equal(cs.status.limits[2].used, 60, "claude 7d limit")
	equal(claude.session({ pid = 43 }), nil, "no session file")
	local path, cwd = claude.transcript(42)
	equal(path, cs.transcript, "transcript by pid")
	equal(cwd, "/src/app", "directory by pid")
	local list = claude.subagents(cs)
	table.sort(list, function(x, y)
		return x.id < y.id
	end)
	equal(#list, 2, "claude subagents")
	equal(list[1].type, "Explore", "subagent type")
	equal(list[1].running, true, "unfinished and recent")
	equal(list[2].finished, true, "finished subagent")
	equal(list[2].running, false, "finished isn't running")
	equal(#claude.subagents({}), 0, "no transcript, no subagents")
	local known = claude.subagents(cs, nil, { a1 = true })
	table.sort(known, function(x, y)
		return x.id < y.id
	end)
	equal(known[1].finished, true, "a subagent the caller knows finished")
	equal(known[1].type, nil, "its files not read again")
	equal(known[2].type, "Plan", "the others read")

	-- agy: the conversation whose presence lock the process holds, else the
	-- folder's last one; the model from the end of its transcript.
	equal(A.of({ argv0 = "/Users/me/.local/bin/agy" }), agy, "agy by path")
	equal(A.of({ argv0 = "AGY" }), agy, "agy in any case")
	equal(A.of({ argv0 = "/opt/homebrew/Caskroom/antigravity-cli/1.5.30/antigravity" }), agy, "agy homebrew binary")
	U.home = tmp
	local base = tmp .. "/.gemini/antigravity-cli/"
	local function put(path, text)
		real_exec({ "mkdir", "-p", (path:match("^(.*)/")) })
		local f = assert(io.open(path, "w"))
		f:write(text)
		f:close()
	end
	local logs = "/.system_generated/logs/transcript_full.jsonl"
	put(base .. "brain/conv-1" .. logs, '{"type":"USER_INPUT"}\n{"type":"PLANNER_RESPONSE","model":"gemini-a"}\n{"type":"PLANNER_RESPONSE","model":"gemini-b"}\n')
	put(base .. "brain/conv-2" .. logs, '{"type":"USER_INPUT"}\n')
	put(base .. "cache/last_conversations.json", rex.json.encode({ ["/src/app"] = "conv-2" }))
	equal(agy.locked_id("p51\nn/x/antigravity-cli/conversations\nn/x/antigravity-cli/presence/conv-1.lock\n"), "conv-1", "the lock's conversation")
	lsof_of[51] = "p51\nn" .. base .. "presence/conv-1.lock\n"
	local as = agy.session({ pid = 51, cwd = "/src/app" })
	equal(as.id, "conv-1", "the locked conversation first")
	equal(as.transcript, base .. "brain/conv-1" .. logs, "its transcript")
	equal(as.model, "gemini-b", "the latest model")
	etime_of[52] = "00:10"
	as = agy.session({ pid = 52, cwd = "/src/app" })
	equal(as.id, "conv-2", "else the folder's last conversation")
	equal(agy.session({ pid = 53, cwd = "/elsewhere" }), nil, "none found")
	-- A new agy has no conversation yet: the folder's last one is older.
	real_exec({ "touch", "-t", "202601010000", base .. "brain/conv-2" .. logs })
	etime_of[55] = "00:10"
	equal(agy.session({ pid = 55, cwd = "/src/app" }), nil, "an older conversation of the folder")
	equal(#agy.subagents(as), 0, "no subagents")

	-- agy's quota, from its saved status line input.
	local quota = {
		["gemini-5h"] = { remaining_fraction = 0.75, reset_time = "2026-11-22T21:40:15Z" },
		["gemini-weekly"] = { remaining_fraction = 0.9, reset_time = "2026-11-29T16:40:15Z" },
		["3p-5h"] = { remaining_fraction = 0.5, reset_time = "2026-11-22T21:57:44Z" },
	}
	local st = agy.status({ model = { id = "gemini-4-neon-medium" }, context_window = { context_window_size = 1048576 }, quota = quota })
	equal(st.window, 1048576, "agy context window")
	equal(#st.limits, 2, "5h and weekly")
	equal(st.limits[1].label .. " " .. st.limits[1].used, "5h 25", "the Gemini 5h quota used")
	equal(st.limits[2].label .. " " .. math.floor(st.limits[2].used + 0.5), "7d 10", "the Gemini weekly quota used")
	equal(st.limits[2].resets_at - st.limits[1].resets_at, 7 * 86400 - 5 * 3600, "reset times apart as written")
	local other = agy.status({ model = { id = "claude-x" }, quota = quota })
	equal(#other.limits .. " " .. other.limits[1].used, "1 50", "other models draw on the 3p quota")
	equal(#agy.status({}).limits, 0, "no status line input, no limits")
	put(base .. "state/statusline/conv-1.json", rex.json.encode({ model = { id = "gemini-4-neon-high", display_name = "Gemini 4 Neon (High)", effort = "high" },
		context_window = { context_window_size = 1048576 }, quota = quota }))
	lsof_of[54] = "p54\nn" .. base .. "presence/conv-1.lock\n"
	as = agy.session({ pid = 54, cwd = "/src/app" })
	equal(as.model_label .. " · " .. as.effort, "Gemini 4 Neon (High) · high", "the model and effort from the status line")
	equal(as.status.window .. " " .. #as.status.limits, "1048576 2", "and the window and quota")
	U.home = real_home

	-- Pi: the --session file, else the folder's newest transcript since pi
	-- started; subagents are the run transcripts beside it.
	local pi, opencode = A.pi, A.opencode
	equal(A.of({ argv0 = "/usr/local/bin/pi" }), pi, "pi by path")
	equal(A.of({ argv0 = "pip" }), nil, "only pi itself")
	equal(pi.session_dir("/Users/me/my.app"), pi.home() .. "/sessions/--Users-me-my.app--", "a folder's session directory")
	U.home = tmp
	local sessions = pi.home() .. "/sessions/--src-pi--"
	put(sessions .. "/2026-01-01T00-00-00-000Z_old.jsonl", '{"type":"session","id":"old","cwd":"/src/pi"}\n')
	local main = sessions .. "/2026-01-02T00-00-00-000Z_new.jsonl"
	put(main, '{"type":"session","id":"new","cwd":"/src/pi"}\n{"type":"model_change","modelId":"m-1"}\n{"type":"thinking_level_change","thinkingLevel":"high"}\n'
		.. '{"type":"message","message":{"role":"assistant","model":"m-2","content":[],"stopReason":"stop"}}\n')
	real_exec({ "touch", "-t", "202601010000", sessions .. "/2026-01-01T00-00-00-000Z_old.jsonl" })
	local ps = pi.session({ pid = 61, cwd = "/src/pi" })
	equal(ps.id, "new", "the newest transcript")
	equal(ps.model .. " " .. ps.effort, "m-2 high", "its model and thinking level")
	real_exec({ "touch", "-t", "202601020000", main })
	etime_of[62] = "00:05"
	equal(pi.session({ pid = 62, cwd = "/src/pi" }), nil, "none saved since this pi started")
	put(pi.home() .. "/state/rex/63.json", rex.json.encode({ sessionFile = sessions .. "/2026-01-01T00-00-00-000Z_old.jsonl",
		model = { id = "m-9", name = "Model Nine", contextWindow = 200000 }, thinkingLevel = "low", working = true }))
	local recorded = pi.session({ pid = 63, cwd = "/src/pi" })
	equal(recorded.id, "old", "the session the extension recorded wins")
	equal(recorded.model_label .. " " .. recorded.effort .. " " .. recorded.status.window .. " " .. tostring(recorded.working),
		"Model Nine low 200000 true", "with its model, thinking level, window and work")
	local runs = main:gsub("%.jsonl$", "") .. "/ab12/"
	put(runs .. "run-0/t_a.jsonl", '{"type":"message","message":{"role":"user","content":[{"type":"text","text":"Task: [Read from: /x]\\n\\nMap the code"}]}}\n'
		.. '{"type":"message","message":{"role":"assistant","content":[],"stopReason":"stop"}}\n')
	put(runs .. "run-1/t_b.jsonl", '{"type":"message","message":{"role":"assistant","content":[],"stopReason":"toolUse"}}\n')
	local subs = pi.subagents(ps, os.time())
	equal(#subs, 2, "both runs")
	local by = {}
	for _, sub in ipairs(subs) do
		by[sub.id] = sub
	end
	equal(by["ab12-0"].finished, true, "a run that answered has finished")
	equal(by["ab12-0"].description, "Map the code", "described by its task")
	equal(by["ab12-1"].running, true, "a run still calling tools runs")

	-- OpenCode: the folder's newest session, copied to a JSONL file.
	equal(A.of({ argv0 = "/x/node_modules/.bin/.opencode" }), opencode, "opencode's npm binary")
	equal(opencode.session_arg("opencode -s ses_abc12"), "ses_abc12", "the -s session")
	equal(opencode.session_arg("opencode --session=ses_x9"), "ses_x9", "the --session session")
	local messages = {
		{ id = "msg_1", type = "user", seq = 1, data = '{"text":"hi","time":{"created":1}}' },
		{ id = "msg_2", type = "assistant", seq = 2, data = '{"model":{"id":"big","providerID":"zen"},"time":{"created":2,"completed":3}}' },
		{ id = "msg_3", type = "assistant", seq = 3, data = '{"model":{"id":"big","providerID":"zen"},"time":{"created":4}}' },
	}
	rows_for = function(q)
		if q:find("FROM kv", 1, true) then
			return q:find('"zen".models."big"', 1, true) and { { context = 200000 } } or {}
		elseif q:find("FROM session_v2 WHERE directory", 1, true) then
			return { { id = "ses_1", directory = "/src/oc", title = "Hello", model = '{"id":"big","providerID":"zen","variant":"high"}', time_updated = os.time() * 1000, time_busy = 5, time_idle = 9 } }
		elseif q:find("FROM session_message", 1, true) then
			local seq = tonumber(q:match("seq > (%d+)"))
			local out = {}
			for _, m in ipairs(messages) do
				if m.seq > seq then
					out[#out + 1] = m
				end
			end
			return out
		elseif q:find("FROM session_part", 1, true) then
			return { { message_id = "msg_2", type = "text", data = '{"text":"hello there"}' },
				{ message_id = "msg_3", type = "tool", data = '{"id":"q1","name":"question","state":{"status":"running","input":{"questions":[{"question":"Colour?"}]}}}' } }
		elseif q:find("parent_id = ", 1, true) then
			return { { id = "ses_c", title = "Explore", agent = "explore", time_created = 1000, time_busy = 2, time_idle = 1 } }
		end
		return {}
	end
	local os_ = opencode.session({ pid = 71, cwd = "/src/oc" })
	equal(os_.id, "ses_1", "the folder's session")
	equal(os_.model .. " " .. os_.effort .. " " .. os_.status.window, "big high 200000", "model, variant and context window")
	equal(os_.working, false, "idle after its last busy spell")
	local copy = io.open(os_.transcript):read("*a")
	local lines = {}
	for line in copy:gmatch("[^\n]+") do
		lines[#lines + 1] = rex.json.decode(line)
	end
	equal(#lines, 4, "the folder, two final messages and the waiting question")
	equal(lines[1].type .. " " .. lines[1].data.directory, "session /src/oc", "the session's folder first")
	equal(lines[3].parts[1].type .. " " .. lines[3].parts[1].text, "text hello there", "a part with its type")
	equal(lines[4].type .. " " .. lines[4].id, "question q1", "the question it waits on")
	opencode.sync("ses_1", "/src/oc")
	equal(select(2, io.open(os_.transcript):read("*a"):gsub("\n", "")), 4, "nothing copied twice")
	messages[3].data = '{"model":{"id":"big"},"time":{"created":4,"completed":6}}'
	opencode.sync("ses_1", "/src/oc")
	equal(select(2, io.open(os_.transcript):read("*a"):gsub("\n", "")), 5, "the message once final")
	local kids = opencode.subagents(os_)
	equal(#kids .. " " .. kids[1].type .. " " .. tostring(kids[1].running), "1 explore true", "a child session still busy")
	rows_for = nil
	U.home = real_home

	-- Cursor: the --resume chat, else the folder's newest chat since the
	-- process started that no other live pane holds; copied in root order.
	local cursor = A.cursor
	equal(A.of({ argv0 = "/Users/me/.local/bin/cursor-agent" }), cursor, "cursor-agent by path")
	equal(A.of({ argv0 = "agent" }), cursor, "cursor's agent name")
	equal(A.of({ argv0 = "cursor" }), nil, "not the editor")
	equal(cursor.resume_arg("cursor-agent --resume=ab-12"), "ab-12", "the --resume= chat")
	equal(cursor.resume_arg("agent --resume ab-12 fix it"), "ab-12", "the --resume chat")
	equal(cursor.resume_arg("agent --resume --model x"), nil, "a bare --resume")
	equal(cursor.root_ids("0A20" .. string.rep("AB", 31)), nil, "a cut id")
	U.home = tmp
	cursor.cache_ttl = 0
	local function hex(s)
		return (s:gsub(".", function(ch)
			return string.format("%02x", ch:byte())
		end))
	end
	local blob_n = 0
	local function blob_id()
		blob_n = blob_n + 1
		return string.format("%064x", blob_n)
	end
	--- A chat in `cwd`'s folder with these messages; returns its folder,
	--- the database and a function that adds a message.
	local function chat(cwd, id, created, messages, root_hex, extra)
		local cdir = cursor.folder(cwd) .. "/" .. id
		real_exec({ "mkdir", "-p", cdir })
		local db = cdir .. "/store.db"
		local ids, sql = {}, { "CREATE TABLE blobs (id TEXT PRIMARY KEY, data BLOB); CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT);" }
		for i = #messages, 1, -1 do
			ids[i] = blob_id()
			sql[#sql + 1] = "INSERT INTO blobs VALUES ('" .. ids[i] .. "', X'" .. hex(messages[i]) .. "');"
		end
		local root
		local function set_root()
			root = blob_id()
			local body = root_hex or ("0a20" .. table.concat(ids, "0a20") .. "4a036162635001")
			local m = { agentId = id, latestRootBlobId = root, name = "Chat " .. id, createdAt = created * 1000, lastUsedModel = "gpt-test" }
			for k, v in pairs(extra or {}) do
				m[k] = v
			end
			local meta = rex.json.encode(m)
			return "INSERT OR REPLACE INTO blobs VALUES ('" .. root .. "', X'" .. body .. "'); INSERT OR REPLACE INTO meta VALUES ('0', '" .. hex(meta) .. "');"
		end
		sql[#sql + 1] = set_root()
		real_exec({ "/usr/bin/sqlite3", db, table.concat(sql, " ") })
		return function(message)
			ids[#ids + 1] = blob_id()
			real_exec({ "/usr/bin/sqlite3", db, "INSERT INTO blobs VALUES ('" .. ids[#ids] .. "', X'" .. hex(message) .. "'); " .. set_root() })
		end
	end
	local now = os.time()
	local msgs = {
		'{"role":"system","content":"You are\\nhelpful"}',
		'{"role":"user","content":"<user_info>\\nOS</user_info>"}',
		'{"role":"user","content":[{"type":"text","text":"<user_query>\\nCafé ─ fix</user_query>"}]}',
		'{\n"role":"assistant","content":[{"type":"text","text":"Done"}]}',
	}
	chat("/src/cu", "old-chat", now - 3600, { '{"role":"user","content":"old"}' })
	local add = chat("/src/cu", "new-chat", now - 30, msgs)
	etime_of[81] = "01:00"
	local cs1 = cursor.session({ pid = 81, cwd = "/src/cu" })
	equal(cs1 and cs1.id, "new-chat", "the chat started since cursor-agent")
	equal(cs1.name .. " " .. cs1.model, "Chat new-chat gpt-test", "its name and model")
	equal(cs1.transcript, tmp .. "/.config/rex/state/cursor/new-chat.jsonl", "its copy")
	local function roles(path)
		local out = {}
		for line in io.open(path):read("*a"):gmatch("[^\n]+") do
			out[#out + 1] = rex.json.decode(line)
		end
		return out
	end
	local got = roles(cs1.transcript)
	equal(#got, 4, "every message")
	equal(got[1].role .. " " .. got[2].role .. " " .. got[3].role .. " " .. got[4].role, "system user user assistant", "in root order")
	equal(got[3].content[1].text, "<user_query>\nCafé ─ fix</user_query>", "text kept whole")
	equal(type(got[1].rexId) == "string" and got[4].rexAt, nil, "the first copy's messages have ids but no time")
	add('{"role":"user","content":"more"}')
	got = roles(cursor.session({ pid = 81, cwd = "/src/cu" }).transcript)
	equal(#got .. " " .. got[5].content, "5 more", "copied again once the chat changed")
	equal(math.abs(got[5].rexAt - os.time()) <= 5 and got[4].rexAt, nil, "a later message has the time it was first seen")
	-- A root listing a message not in the store yet keeps the last copy, and
	-- is copied again once the message is there.
	local cu_db = cursor.folder("/src/cu") .. "/new-chat/store.db"
	local function cu_sql(sql)
		return (real_exec({ "/usr/bin/sqlite3", cu_db, sql }).stdout:gsub("%s+$", ""))
	end
	local late_id, late_root = blob_id(), blob_id()
	local late_meta = cursor.meta(cu_db)
	local old_hex = cu_sql("SELECT hex(data) FROM blobs WHERE id = '" .. late_meta.latestRootBlobId .. "'")
	late_meta.latestRootBlobId = late_root
	cu_sql("INSERT INTO blobs VALUES ('" .. late_root .. "', X'0a20" .. late_id .. old_hex .. "'); UPDATE meta SET value = '" .. hex(rex.json.encode(late_meta)) .. "' WHERE key = '0';")
	got = roles(cursor.session({ pid = 81, cwd = "/src/cu" }).transcript)
	equal(#got, 5, "the last copy kept while a message is missing")
	cu_sql("INSERT INTO blobs VALUES ('" .. late_id .. "', X'" .. hex('{"role":"user","content":"late"}') .. "');")
	got = roles(cursor.session({ pid = 81, cwd = "/src/cu" }).transcript)
	equal(#got .. " " .. got[1].content, "6 late", "copied again once the message is there")
	args_of[82] = "cursor-agent --resume old-chat"
	etime_of[82] = "00:05"
	equal(cursor.session({ pid = 82, cwd = "/src/cu" }).id, "old-chat", "a resumed older chat")
	etime_of[83] = "00:05"
	chat("/src/cu-old", "stale", now - 3600, { '{"role":"user","content":"x"}' })
	equal(cursor.session({ pid = 83, cwd = "/src/cu-old" }), nil, "older chats skipped")
	equal(cursor.session({ pid = 83, cwd = "/nowhere" }), nil, "no chat folder")
	chat("/src/cu-bad", "broken", now, { '{"role":"user","content":"x"}' }, "ff00")
	args_of[84], etime_of[84] = "cursor-agent --resume broken", "00:05"
	equal(cursor.session({ pid = 84, cwd = "/src/cu-bad" }), nil, "a broken root blob")
	real_exec({ "mkdir", "-p", cursor.folder("/src/cu-junk") .. "/junk" })
	local junk = assert(io.open(cursor.folder("/src/cu-junk") .. "/junk/store.db", "w"))
	junk:write("not sqlite")
	junk:close()
	args_of[85], etime_of[85] = "cursor-agent --resume junk", "00:05"
	equal(cursor.session({ pid = 85, cwd = "/src/cu-junk" }), nil, "an unreadable database")

	-- Two panes in one folder, asked in either order, hold different chats.
	for _, order in ipairs({ { 91, 92 }, { 93, 94 } }) do
		local early, late = order[1], order[2]
		local cwd = "/src/two-" .. early
		etime_of[early], etime_of[late] = "01:00", "00:20"
		chat(cwd, "first-" .. early, now - 50, { '{"role":"user","content":"a"}' })
		chat(cwd, "second-" .. early, now - 10, { '{"role":"user","content":"b"}' })
		local pids = early == 91 and { late, early } or { early, late, early }
		for _, pid in ipairs(pids) do
			cursor.session({ pid = pid, cwd = cwd })
		end
		equal(cursor.session({ pid = early, cwd = cwd }).id, "first-" .. early, "the earlier pane's chat")
		equal(cursor.session({ pid = late, cwd = cwd }).id, "second-" .. early, "the later pane's chat")
	end
	-- A later pane doesn't take the only new chat from the earlier one.
	etime_of[95], etime_of[96] = "01:00", "00:20"
	chat("/src/one", "only", now - 10, { '{"role":"user","content":"a"}' })
	equal(cursor.session({ pid = 95, cwd = "/src/one" }).id, "only", "the earlier pane's only chat")
	equal(cursor.session({ pid = 96, cwd = "/src/one" }), nil, "not taken by the later pane")
	equal(cursor.session({ pid = 95, cwd = "/src/one" }).id, "only", "still the earlier pane's")
	-- A chat folder whose name could break the typed restore command is skipped.
	etime_of[97] = "00:20"
	chat("/src/odd", "x;touch y", now - 10, { '{"role":"user","content":"a"}' })
	equal(cursor.session({ pid = 97, cwd = "/src/odd" }), nil, "an odd chat folder name")
	equal(#cursor.subagents(), 0, "no session, no subagents")
	equal(cursor.model_label("auto-smart") .. " " .. cursor.model_label("gpt-5"), "Auto gpt-5", "model labels")

	-- A subagent's chat is newer than its parent's but isn't a pane's chat; it
	-- is listed as the parent's subagent, finished once the parent has the result.
	etime_of[98] = "01:00"
	local task = '{"role":"assistant","content":[{"type":"tool-call","toolCallId":"t1","toolName":"Task","args":{"description":"Check hub","prompt":"p"}}]}'
	local add_parent = chat("/src/sub", "parent", now - 30, { '{"role":"user","content":"<user_query>go</user_query>"}', task })
	chat("/src/sub", "child", now - 10, { '{"role":"user","content":"<user_query>check</user_query>"}' }, nil,
		{ subagentInfo = { parentAgentId = "parent", toolCallId = "t1", typeName = "generalPurpose" } })
	chat("/src/sub", "other", now - 10, { '{"role":"user","content":"x"}' }, nil, { subagentInfo = { parentAgentId = "someone" } })
	local ps = cursor.session({ pid = 98, cwd = "/src/sub" })
	equal(ps and ps.id, "parent", "a subagent's chat isn't a pane's")
	local subs = cursor.subagents(ps, now, {})
	equal(#subs, 1, "only its own subagents")
	equal(subs[1].id .. " " .. subs[1].type .. " " .. subs[1].description, "child generalPurpose Check hub", "the subagent")
	equal(tostring(subs[1].running) .. " " .. tostring(roles(subs[1].transcript)[1].role), "true user", "running, with its copy")
	add_parent('{"role":"tool","content":[{"type":"tool-result","toolCallId":"t1","toolName":"Task","result":"ok"}]}')
	ps = cursor.session({ pid = 98, cwd = "/src/sub" })
	equal(cursor.subagents(ps, now, {})[1].finished, true, "finished once the parent has the result")
	local add_kid = chat("/src/sub2", "kid", now - 10, { '{"role":"user","content":"<user_query>check</user_query>"}' }, nil,
		{ subagentInfo = { parentAgentId = "parent2", toolCallId = "t2" } })
	chat("/src/sub2", "parent2", now - 30, { '{"role":"user","content":"<user_query>go</user_query>"}' })
	etime_of[99] = "01:00"
	args_of[99] = "cursor-agent --resume parent2"
	local ps2 = cursor.session({ pid = 99, cwd = "/src/sub2" })
	add_kid('{"role":"assistant","content":[{"type":"text","text":"Looking"},{"type":"tool-call","toolCallId":"x","toolName":"Read","args":{}}]}')
	equal(cursor.subagents(ps2, now, {})[1].finished, false, "a subagent still calling tools")
	add_kid('{"role":"assistant","content":[{"type":"text","text":"All good."}]}')
	equal(cursor.subagents(ps2, now, {})[1].finished, true, "finished once its own chat ends with an answer")
	cursor.cache_ttl = 3
	U.home = real_home

	-- Idle: true once the last turn ended, false while one runs, nil when
	-- unknown; and the command that resumes a session.
	U.home = tmp
	local function idle(adapter, sess)
		return tostring(adapter.idle(sess))
	end
	local function argv(adapter, sess)
		local a = adapter.resume_argv(sess)
		return a and table.concat(a, " ") or "nil"
	end
	write(config .. "/sessions/44.json", rex.json.encode({ sessionId = "sid", cwd = "/src/app", status = "idle" }))
	equal(idle(claude, claude.session({ pid = 42 })), "false", "claude busy")
	equal(idle(claude, claude.session({ pid = 44 })), "true", "claude idle")
	equal(idle(claude, { id = "sid" }), "nil", "claude with no status")
	equal(argv(claude, cs), "claude --resume sid", "claude resume")

	local function rollout_of(name, events)
		local path = tmp .. "/" .. name .. ".jsonl"
		local lines = {}
		for _, t in ipairs(events) do
			lines[#lines + 1] = '{"type":"event_msg","payload":{"type":"' .. t .. '"}}'
		end
		put(path, table.concat(lines, "\n") .. "\n")
		return { id = "t1", transcript = path }
	end
	equal(idle(codex, { transcript = rollout }), "true", "codex after task_complete")
	equal(idle(codex, rollout_of("started", { "task_complete", "task_started", "agent_message" })), "false", "codex in a turn")
	equal(idle(codex, rollout_of("aborted", { "task_started", "turn_aborted" })), "true", "codex after an interrupt")
	equal(idle(codex, rollout_of("none", { "agent_message" })), "nil", "codex with no task event")
	equal(idle(codex, { transcript = tmp .. "/none.jsonl" }), "nil", "codex with no rollout")
	equal(argv(codex, { id = "t1" }), "codex resume t1", "codex resume")

	local function steps(name, text)
		put(tmp .. "/agy-" .. name .. ".jsonl", text)
		return { id = "conv-1", transcript = tmp .. "/agy-" .. name .. ".jsonl" }
	end
	equal(idle(agy, steps("answered", '{"type":"USER_INPUT"}\n{"type":"PLANNER_RESPONSE","content":"Done"}\n{"type":"CHECKPOINT"}\n')), "true",
		"agy after a reply without tools")
	equal(idle(agy, steps("tool", '{"type":"USER_INPUT"}\n{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"view_file"}]}\n')), "false",
		"agy calling a tool")
	equal(idle(agy, steps("result", '{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"x"}]}\n{"type":"GENERIC"}\n')), "false", "agy after a tool result")
	equal(idle(agy, steps("asked", '{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"ask_question"}]}\n')), "false", "agy asking the user")
	equal(idle(agy, steps("prompt", '{"type":"USER_INPUT"}\n')), "false", "agy after a prompt")
	equal(idle(agy, steps("empty", "")), "nil", "agy with no step")
	equal(argv(agy, { id = "conv-1" }), "agy --conversation conv-1", "agy resume")

	local function messages_of(name, records)
		put(tmp .. "/pi-" .. name .. ".jsonl", '{"type":"session","id":"p"}\n' .. table.concat(records, "\n") .. "\n")
		return { id = "p", transcript = tmp .. "/pi-" .. name .. ".jsonl" }
	end
	local answer = '{"type":"message","message":{"role":"assistant","content":[],"stopReason":"stop"}}'
	equal(idle(pi, { working = true, transcript = main }), "false", "pi working by the extension")
	equal(idle(pi, { working = false }), "true", "pi idle by the extension")
	equal(idle(pi, messages_of("answered", { answer, '{"type":"model_change","modelId":"m-3"}' })), "true", "pi after an answer")
	equal(idle(pi, messages_of("prompt", { answer, '{"type":"message","message":{"role":"user","content":[]}}' })), "false", "pi after a prompt")
	put(pi.home() .. "/state/rex/64.json", rex.json.encode({ sessionFile = tmp .. "/pi-prompt.jsonl", working = false }))
	equal(idle(pi, pi.session({ pid = 64, cwd = "/src/pi" })), "true", "pi idle as the extension recorded")
	equal(idle(pi, messages_of("tool", { '{"type":"message","message":{"role":"assistant","content":[],"stopReason":"toolUse"}}' })), "false",
		"pi calling a tool")
	equal(idle(pi, messages_of("empty", {})), "nil", "pi with no message")
	equal(argv(pi, { id = "p", transcript = "/s/a b.jsonl" }), "pi --session /s/a b.jsonl", "pi resumes its transcript")
	equal(argv(pi, { id = "p" }), "nil", "pi without a transcript")

	equal(idle(opencode, os_), "true", "opencode idle after its busy spell")
	equal(idle(opencode, { busy_at = 9, idle_at = 5 }), "false", "opencode busy")
	equal(idle(opencode, { busy_at = 0, idle_at = 0 }), "nil", "opencode never busy or idle")
	equal(argv(opencode, { id = "ses_1" }), "opencode --session ses_1", "opencode resume")

	local function copy(name, lines)
		put(tmp .. "/cu-" .. name .. ".jsonl", table.concat(lines, "\n") .. "\n")
		return { id = "c1", transcript = tmp .. "/cu-" .. name .. ".jsonl" }
	end
	equal(idle(cursor, copy("answered", { '{"role":"user","content":"go"}', '{"role":"assistant","content":[{"type":"text","text":"Done"}]}' })),
		"true", "cursor after an answer")
	equal(idle(cursor, copy("tool", { '{"role":"assistant","content":[{"type":"tool-call","toolCallId":"x"}]}' })), "false", "cursor calling a tool")
	equal(idle(cursor, copy("result", { '{"role":"tool","content":[]}' })), "false", "cursor after a tool result")
	equal(idle(cursor, copy("prompt", { '{"role":"user","content":"go"}' })), "false", "cursor after a prompt")
	equal(idle(cursor, { transcript = tmp .. "/cu-none.jsonl" }), "nil", "cursor with no copy")
	equal(argv(cursor, { id = "c1" }), "cursor-agent --resume c1", "cursor resume")
	equal(argv(cursor, {}), "nil", "no id, no resume")
	U.home = real_home

	-- Cached lookups past their time are dropped, not kept for good.
	local cached = { old = { at = 90 }, edge = { at = 95 }, fresh = { at = 99 } }
	U.expire(cached, 100, 5)
	equal(cached.old, nil, "an old lookup goes")
	equal(cached.edge, nil, "one exactly ttl old goes, as it isn't used again")
	equal(cached.fresh and cached.fresh.at, 99, "a fresh lookup stays")

	-- Themes: every adapter declares one hex palette for sidecar and pond.
	local c = U.rgb("#D97757")
	equal(c[1] .. "," .. c[2] .. "," .. c[3], "217,119,87", "hex to rgb")
	for _, adapter in ipairs(A.list) do
		local t = adapter.theme
		equal(type(t), "table", adapter.id .. " has a theme")
		equal(t.accent:match("^#%x%x%x%x%x%x$") ~= nil, true, adapter.id .. " accent hex")
		equal(t.agent:match("^#%x%x%x%x%x%x$") ~= nil, true, adapter.id .. " agent hex")
		equal(t.clock:match("^#%x%x%x%x%x%x$") ~= nil, true, adapter.id .. " clock hex")
		equal(type(t.gradient) == "table" and #t.gradient >= 2, true, adapter.id .. " gradient stops")
		for _, stop in ipairs(t.gradient) do
			equal(stop:match("^#%x%x%x%x%x%x$") ~= nil, true, adapter.id .. " gradient stop hex")
		end
		equal(A.theme(adapter), t, adapter.id .. " theme by adapter")
		equal(A.theme(adapter.id), t, adapter.id .. " theme by id")
	end
	equal(A.theme("unknown"), claude.theme, "unknown id falls back to claude theme")

	-- Program status: the root record, and the record that raises the card.
	local root_rec = { state = "working", updated_at = "t" }
	local child = { id = "build", state = "working", updated_at = "t" }
	local asks = { id = "build/test", state = "blocked", kind = "question", updated_at = "t" }
	local fails = { id = "lint", state = "error", updated_at = "t" }
	local root, raised = U.root_status({ root_rec, child })
	equal(root, root_rec, "the record without an id is the root")
	equal(raised, nil, "nothing raised while all work")
	root, raised = U.root_status({ child, fails, asks })
	equal(root, nil, "no root record")
	equal(raised, asks, "blocked wins over error")
	root, raised = U.root_status({ root_rec, fails })
	equal(root, root_rec, "root with a failed child")
	equal(raised, fails, "an error raises")
	root, raised = U.root_status(nil)
	equal(root == nil and raised == nil, true, "no records")

	-- UTC times, counted from the date, whatever daylight saving applies now.
	equal(U.epoch_utc(1970, 1, 1, 0, 0, 0), 0, "the epoch")
	equal(U.epoch_utc(2026, 7, 6, 12, 0, 0), 1783339200, "a summer date")
	equal(U.epoch_utc(2026, 12, 6, 12, 0, 0), 1796558400, "a winter date")
	equal(U.epoch_utc(2024, 2, 29, 0, 0, 0), 1709164800, "a leap day")
	equal(U.epoch_utc(2024, 3, 1, 0, 0, 0) - U.epoch_utc(2024, 2, 28, 0, 0, 0), 2 * 86400, "February in a leap year")
	equal(U.epoch_utc(2100, 3, 1, 0, 0, 0) - U.epoch_utc(2100, 2, 28, 0, 0, 0), 86400, "no leap day in 2100")
	equal(U.rfc3339("2026-07-06T12:00:00Z"), 1783339200, "RFC 3339 in summer")
	equal(U.rfc3339("2026-12-06T12:00:00z"), 1796558400, "RFC 3339 in winter")
	equal(U.rfc3339("2026-07-06T14:00:00.250+02:00"), 1783339200, "an offset east")
	equal(U.rfc3339("2026-07-06 07:00:00-0500"), 1783339200, "an offset west, without a colon")
	equal(U.rfc3339("2026-07-06T12:00:00"), nil, "RFC 3339 needs a zone")
	equal(U.rfc3339("2026-07-06T12:00:00 soon"), nil, "not a zone")
	equal(U.rfc3339("yesterday"), nil, "not a time")
	equal(U.rfc3339(nil), nil, "no time")
	equal(U.timestamp("2026-07-06T12:00:00.123Z"), 1783339200, "a transcript time")
	equal(U.timestamp("2026-07-06T12:00:00"), 1783339200, "no zone is UTC")
	equal(U.timestamp("2026-07-06T13:00:00+01:00"), 1783339200, "an offset counts")
	equal(U.timestamp("2026-07-06T12:00:00 and more"), 1783339200, "anything else after it is UTC")
	equal(U.timestamp("2026-07-06 12:00:00Z"), nil, "a T between date and time")
	equal(U.timestamp(nil), nil, "no timestamp")
	local quota = agy.status({ model = { id = "gemini" }, quota = { ["gemini-5h"] = { remaining_fraction = 1, reset_time = "2026-07-06T12:00:00Z" } } })
	equal(quota.limits[1].resets_at, 1783339200, "agy's reset time in summer")
	local cursor = dofile(dir .. "../rex-sidecar/parsers/cursor.lua")({ agents = A })
	equal(cursor.prompt_at("<timestamp>Monday, Jul 6, 2026, 2:00 PM (UTC+2)</timestamp>"), 1783339200, "a Cursor prompt in summer")
	equal(cursor.prompt_at("<timestamp>Sunday, Dec 6, 2026, 7:00 AM (UTC-5)</timestamp>"), 1796558400, "a Cursor prompt in winter, west of UTC")
	equal(cursor.prompt_at("<timestamp>Monday, Jul 6, 2026, 12:00 PM (UTC)</timestamp>"), 1783339200, "a Cursor prompt in UTC")
end)
U.exec, U.home = real_exec, real_home
real_exec({ "rm", "-rf", tmp })
if not ok then
	error(err, 0)
end
return "agents: all tests passed"
