-- Run: sh tools/test-server.sh (a throwaway Rex Server).
local dir = debug.getinfo(1, "S").source:match("^@?(.*/)")
local f = dofile(dir .. "format.lua")
package.loaded["extensions.raptorpack.format"] = f
local theme = dofile(dir .. "theme.lua")
package.loaded["extensions.raptorpack.format"] = nil

local function equal(actual, expected, what)
	if actual ~= expected then
		error(what .. ": " .. tostring(actual) .. " ~= " .. tostring(expected), 2)
	end
end

local function text(row)
	local parts = {}
	for _, s in ipairs(row) do
		parts[#parts + 1] = s[1]
	end
	return table.concat(parts)
end

local function texts(rows)
	local out = {}
	for i, row in ipairs(rows) do
		out[i] = text(row)
	end
	return table.concat(out, "\n")
end

local function fits(rows, cols)
	for i, row in ipairs(rows) do
		local w = f.width(row)
		if w > cols then
			error("row " .. i .. " is " .. w .. " cells, more than " .. cols .. ": " .. text(row), 2)
		end
	end
end

local prose =
	"The agent reads 漢字のファイル and runs make test in a worktree, then writes a supercalifragilisticexpialidocious summary"

local tests = {}

function tests.width_counts_cells()
	equal(f.width({ { "ab" }, { "漢字", f.colours.bold } }), 6, "width")
	equal(f.width({}), 0, "empty")
end

function tests.fit_keeps_what_fits()
	local spans = { { "ab" }, { "cd" } }
	equal(f.fit(spans, 4), spans, "unchanged")
end

function tests.fit_cuts_with_ellipsis_and_keeps_styles()
	local row = f.fit({ { "ab", f.colours.red }, { "cdef", f.colours.dim } }, 4)
	equal(text(row), "abc…", "cut")
	equal(row[1][2], f.colours.red, "first style")
	equal(row[2][2], f.colours.dim, "second style")
end

function tests.fit_cuts_wide_characters()
	for n = 1, 8 do
		local row = f.fit({ { "漢字漢字漢字" } }, n)
		equal(f.width(row) <= n, true, n .. " cells: " .. text(row))
		equal(text(row):sub(-3), "…", n .. " cells ellipsis")
	end
	equal(text(f.fit({ { "漢字漢字" } }, 5)), "漢字…", "five cells")
	equal(text(f.fit({ { "漢字漢字" } }, 4)), "漢…", "four cells")
end

function tests.clip_cuts_without_a_mark()
	local row = f.clip({ { "ab", f.colours.red }, { "漢字" } }, 3)
	equal(text(row), "ab", "a wide character that doesn't fit is left out")
	equal(row[1][2], f.colours.red, "style kept")
	equal(text(f.clip({ { "ab" } }, 5)), "ab", "unchanged")
	equal(f.clip({ { "abc", id = "x" } }, 2)[1].id, "x", "the cut span's id kept")
	equal(text(f.clip({ { "abc" } }, -1)), "", "no room")
end

function tests.flow_wraps_parts()
	local rows = {}
	f.flow(rows, { { { "aaaa" } }, nil, { { "bb" } }, {}, { { "cccc" } } }, 9)
	equal(texts(rows), "aaaa  bb\ncccc", "two spaces apart, nil and empty parts skipped")
end

function tests.concat_joins_in_order()
	equal(text(f.concat({ { "a" } }, {}, { { "b" }, { "c" } })), "abc", "concat")
end

function tests.spread_pads_drops_or_keeps_right()
	equal(text(f.spread({ { "left" } }, { { "right" } }, 12)), "left   right", "padded")
	equal(text(f.spread({ { "left side" } }, { { "right" } }, 12)), "left side", "right dropped")
	equal(text(f.spread({ { "left side" } }, { { "right" } }, 12, true)), "left … right", "left cut")
	equal(text(f.spread({ { "漢字漢字" } }, { { "42%" } }, 10, true)), "漢字…  42%", "wide left cut")
	equal(text(f.spread({ { "left" } }, {}, 2)), "l…", "no right")
end

function tests.plain_strips_escapes_and_controls()
	equal(f.plain("  a\27[31mb\27[0m\7c\nd\27]0;title\7e  "), "ab c de", "plain")
	equal(f.plain(nil), "", "nil")
	equal(f.plain(42), "42", "number")
	equal(f.plain("a\194\194\155\155[31mb"), "a\239\191\189 \239\191\189[31mb", "C1 removal can't join a new CSI")
	equal(f.plain("a\155b\255c"), "a\239\191\189b\239\191\189c", "stray bytes")
	equal(f.plain("é漢😀"), "é漢😀", "valid UTF-8 kept")
	local bad = "\239\191\189"
	equal(f.plain("a\224\128\175b"), "a" .. bad:rep(3) .. "b", "overlong")
	equal(f.plain("a\237\160\128b"), "a" .. bad:rep(3) .. "b", "surrogate")
	equal(f.plain("a\244\144\128\128b"), "a" .. bad:rep(4) .. "b", "above U+10FFFF")
	equal(
		f.plain("\224\160\128\237\159\191\240\144\128\128\244\143\191\191"),
		"\224\160\128\237\159\191\240\144\128\128\244\143\191\191",
		"the edges kept"
	)
end

function tests.section_box_and_heading()
	local out = {}
	f.section(out, 40, f.colours.aqua, "TITLE", { { "3" } }, function(n)
		return { { { string.rep("x", n + 5) } }, { { "漢字" } } }
	end)
	equal(#out, 5, "rows")
	equal(#out[1], 0, "blank row first")
	equal(text(out[2]):find("╭ TITLE ─", 1, true), 1, "top")
	equal(text(out[2]):match(" 3 ╮$") ~= nil, true, "right")
	equal(text(out[3]):match("x… │$") ~= nil, true, "cut body")
	equal(text(out[4]):find("│ 漢字 ", 1, true), 1, "wide body")
	for i = 2, #out do
		equal(f.width(out[i]), 40, "row " .. i .. " width")
	end
	out = {}
	f.section(out, 24, f.colours.aqua, "TITLE", { { "3" } }, function(n)
		return { { { string.rep("y", n + 1) } } }
	end)
	equal(text(out[2]):match("^TITLE +3$") ~= nil, true, "heading")
	equal(f.width(out[3]), 24, "narrow body cut")
	fits(out, 24)
end

-- v2's internal/session/testdata/*_folded.{40,80}.txt.
local folded_golden = {
	{ "GATE · permissions", "100 checks", 40, "╶ ▸ GATE · permissions ──── 100 checks ╴" },
	{
		"GATE · permissions",
		"100 checks",
		80,
		"╶ ▸ GATE · permissions ──────────────────────────────────────────── 100 checks ╴",
	},
	{
		"MEMBERS",
		"4",
		40,
		"╶ ▸ MEMBERS ──────────────────────── 4 ╴",
	},
	{
		"MEMBERS",
		"4",
		80,
		"╶ ▸ MEMBERS ──────────────────────────────────────────────────────────────── 4 ╴",
	},
	{
		"✓ last turn 2m37s",
		nil,
		40,
		"╶ ▸ ✓ last turn 2m37s ─────────────────╴",
	},
	{
		"✓ last turn 2m37s",
		nil,
		80,
		"╶ ▸ ✓ last turn 2m37s ─────────────────────────────────────────────────────────╴",
	},
}

local function never()
	error("body called for a folded box", 2)
end

function tests.section_folded_matches_v2()
	for _, g in ipairs(folded_golden) do
		local out = {}
		f.section(out, g[3], f.colours.aqua, g[1], g[2] and { { g[2] } } or {}, never, { id = "x", folded = true })
		equal(#out, 2, g[1] .. " " .. g[3] .. " rows")
		equal(#out[1], 0, "blank row first")
		equal(text(out[2]), g[4], g[1] .. " " .. g[3])
		equal(out[2].box, "x", "title row box")
	end
end

function tests.section_open_box_unchanged_when_wide()
	local function body()
		return { { { "line" } } }
	end
	for _, cols in ipairs({ 36, 40, 80 }) do
		local plain, boxed = {}, {}
		f.section(plain, cols, f.colours.aqua, "GATE", { { "3" } }, body)
		f.section(boxed, cols, f.colours.aqua, "GATE", { { "3" } }, body, { id = "gate" })
		equal(texts(boxed), texts(plain), cols .. " same text")
		equal(boxed[2].box, "gate", cols .. " title row box")
		equal(plain[2].box, nil, cols .. " no box without one")
		equal(boxed[3].box, nil, cols .. " body rows have none")
		equal(boxed[2][2][2].bold, true, cols .. " bold title")
	end
end

function tests.section_narrow_marks()
	local out = {}
	f.section(out, 24, f.colours.aqua, "GATE", { { "3" } }, function()
		return { { { "line" } } }
	end, { id = "gate" })
	equal(texts(out), "\n▾ GATE                 3\nline", "open")
	equal(out[2].box, "gate", "open box")
	out = {}
	f.section(out, 24, f.colours.aqua, "GATE", { { "3" } }, never, { id = "gate", folded = true })
	equal(texts(out), "\n▸ GATE                 3", "folded")
	equal(out[2].box, "gate", "folded box")
	fits(out, 24)
	out = {}
	f.section(
		out,
		24,
		f.colours.aqua,
		"GATE · permissions",
		{ { "100 checks" } },
		never,
		{ id = "gate", folded = true }
	)
	equal(texts(out), "\n▸ GATE · per… 100 checks", "folded, long title: cut, summary kept")
	fits(out, 24)
	out = {}
	f.section(out, 24, f.colours.aqua, "GATE", { { "3" } }, function()
		return {}
	end)
	equal(text(out[2]):sub(1, 4), "GATE", "no mark without a box")
end

function tests.section_focus_reverses_the_title()
	for _, cols in ipairs({ 24, 40 }) do
		for _, folded in ipairs({ false, true }) do
			local out = {}
			f.section(out, cols, f.colours.aqua, "GATE", {}, function()
				return {}
			end, { id = "gate", focus = true, folded = folded })
			local title
			for _, s in ipairs(out[2]) do
				if s[1]:find("GATE", 1, true) then
					title = s
				end
			end
			equal(title[2].reverse, true, cols .. " reversed")
			equal(title[2].fg, f.colours.aqua.fg, cols .. " colour kept")
		end
	end
end

function tests.fit_and_clip_keep_box()
	local row = { { "abcdef" }, { "ghij" }, box = "gate" }
	equal(f.fit(row, 5).box, "gate", "fit cut")
	equal(f.fit(row, 20).box, "gate", "fit whole")
	equal(f.clip(row, 5).box, "gate", "clip cut")
	equal(f.clip(row, 20).box, "gate", "clip whole")
	equal(f.clip({ { "ab" } }, 1).box, nil, "no box")
end

function tests.tokens_duration_time_left()
	equal(f.tokens(812), "812", "small")
	equal(f.tokens(412000), "412k", "thousands")
	equal(f.tokens(1499), "1k", "rounded")
	equal(f.tokens(999500), "1.0M", "a million")
	equal(f.tokens(1000000), "1.0M", "window")
	equal(f.duration(23 * 60000 + 59000), "23m", "minutes")
	equal(f.duration(72 * 60000), "1h 12m", "hours")
	equal(f.duration(0), "0m", "none")
	equal(f.time_left(130 * 60), "2h10m", "hours")
	equal(f.time_left(75 * 3600), "3d3h", "days")
	equal(f.time_left(61), "2m", "rounded up")
	equal(f.time_left(0), "1m", "at least a minute")
end

function tests.pad_level_percent_efforts()
	equal(text(f.pad({ { "ab" } }, 5)), "ab   ", "padded")
	equal(text(f.pad({ { "abcdef" } }, 4)), "abcd", "clipped")
	equal(text(f.pad({ { "abcdef" } }, 4, true)), "abc…", "marked")
	equal(#f.pad({ { "ab" } }, 0), 0, "no room")
	equal(f.level(95), f.colours.red, "red")
	equal(f.level(90), f.colours.red, "red from 90")
	equal(f.level(70), f.colours.yellow, "yellow from 70")
	equal(f.level(69), f.colours.mint, "mint")
	equal(f.percent(41.5), "42%", "rounded")
	equal(f.percent(0), "0%", "none")
	equal(f.efforts.low, 1, "low")
	equal(f.efforts.xhigh, 4, "xhigh")
	equal(f.efforts.max, 5, "max")
	equal(f.colours.grey.fg, 245, "grey")
	equal(f.colours.mint.fg, 114, "mint")
end

function tests.id_at_finds_the_span()
	local row = { { "ab", id = "x" }, { "漢" }, { "c", id = "y" } }
	equal(f.id_at(row, 1), "x", "first cell")
	equal(f.id_at(row, 2), "x", "second cell")
	equal(f.id_at(row, 3), nil, "no id")
	equal(f.id_at(row, 4), nil, "wide character")
	equal(f.id_at(row, 5), "y", "last")
	equal(f.id_at(row, 6), nil, "past the end")
	equal(f.id_at(nil, 1), nil, "no row")
end

function tests.box_state()
	local s = f.box_state("gate", { gate = true }, "gate")
	equal(s.id, "gate", "id")
	equal(s.folded, true, "folded")
	equal(s.focus, true, "focus")
	s = f.box_state("plan", nil)
	equal(s.folded, nil, "not folded")
	equal(s.focus, false, "no focus")
end

function tests.theme_agent_colours()
	for kind, t in pairs(theme.kinds) do
		for _, key in ipairs({ "accent", "agent", "clock" }) do
			equal(type(t[key]) == "string" and t[key]:match("^#%x%x%x%x%x%x$") ~= nil, true, kind .. " " .. key)
		end
	end
	equal(theme.of("codex").agent, "#93A8FF", "codex")
	equal(theme.of("nope"), theme.kinds.claude, "unknown kind")
end

function tests.wrap_fits_and_keeps_words()
	for _, cols in ipairs({ 24, 40, 80 }) do
		local rows = f.wrap(prose, cols, { { "• " } }, { { "  " } })
		fits(rows, cols)
		equal(text(rows[1]):sub(1, 4), "• ", cols .. " first prefix")
		local words = {}
		for i, row in ipairs(rows) do
			if i > 1 then
				equal(text(row):sub(1, 2), "  ", cols .. " rest prefix")
			end
			words[#words + 1] = row[#row][1]
		end
		local joined = table.concat(words, " ")
		if cols >= 40 then
			equal(joined, prose, cols .. " words")
		else
			equal(
				(joined:gsub("supercalifragilisticex pialidocious", "supercalifragilisticexpialidocious")),
				prose,
				cols .. " words"
			)
		end
	end
end

function tests.wrap_at_24_cuts_long_words()
	local rows = f.wrap(prose, 24, { { "• " } }, { { "  " } })
	equal(
		texts(rows),
		table.concat({
			"• The agent reads",
			"  漢字のファイル and",
			"  runs make test in a",
			"  worktree, then writes",
			"  a",
			"  supercalifragilisticex",
			"  pialidocious summary",
		}, "\n"),
		"rows"
	)
end

function tests.wrap_splits_wide_words_by_cells()
	local rows = f.wrap(string.rep("漢", 9), 5)
	equal(texts(rows), "漢漢\n漢漢\n漢漢\n漢漢\n漢", "rows")
	rows = f.wrap("漢字", 1)
	equal(texts(rows), "漢\n字", "a wide character still moves on in one cell")
end

function tests.wrap_paragraphs()
	equal(texts(f.wrap("one\n\ntwo three", 80)), "one\ntwo three", "paragraphs")
	equal(#f.wrap("", 40), 0, "empty")
	equal(texts(f.wrap("a\27[31mb\tc", 40)), "ab c", "plain words")
end

function tests.report_of_each_kind()
	local c = f.colours
	for kind, want in pairs({ good = { "✓", c.mint }, bad = { "✗", c.red }, neutral = { "■", c.grey } }) do
		local said, mark =
			f.report({ result = { kind = kind, text = "a\27[31mb\nc" }, stage = { kind = "waiting", text = "x" } })
		equal(said[1], '"ab c"', "its words, plain and in quotes")
		equal(said[2], nil, "in no colour")
		equal(mark[1], want[1], kind)
		equal(mark[2], want[2], kind .. "'s colour")
	end
	local said, mark = f.report({ no_result = true })
	equal(said[1], "ended without a result", "none")
	equal(said[2], c.yellow, "in yellow")
	equal(mark[1], "■", "its mark")
	equal(mark[2], c.yellow, "the mark in yellow")
	said, mark = f.report({ stage = { kind = "implementing", text = "an index\nreplaces it" } })
	equal(said[1], "implementing · an index replaces it", "a stage")
	equal(mark, nil, "a stage has no mark")
	equal(f.report({}), nil, "no report")
	equal(f.report({ result = { kind = "great", text = "x" } }), nil, "an unknown kind")
end

function tests.span_clock()
	equal(f.span(7.9), "7s", "seconds")
	equal(f.span(157), "2m37s", "minutes")
	equal(f.span(3900), "1h05m", "hours")
	equal(f.span(-3), "0s", "negative")
	equal(f.clock(42), "0:42", "clock")
	equal(f.clock(3723), "1:02:03", "hour clock")
end

local names = {}
for name in pairs(tests) do
	names[#names + 1] = name
end
table.sort(names)
local failed = 0
for _, name in ipairs(names) do
	local ok, err = pcall(tests[name])
	if ok then
		print("ok   " .. name)
	else
		failed = failed + 1
		print("FAIL " .. name .. ": " .. tostring(err))
	end
end
print(string.format("test_format: %d passed, %d failed", #names - failed, failed))
if failed > 0 then
	error("test_format failed", 0)
end
