#!/bin/sh
# shellcheck disable=SC2329 # the checks run through check
# Runs lua/raptorpack/test_*.lua and the smoke checks against a
# throwaway Rex Server with its own HOME, never the user's server.

# shellcheck source=tools/testlib.sh
. "$(dirname "$0")/testlib.sh"

require_rex_1_1
# A stub CLI in place of the real binary: the plugin's calls land in
# $N/cli.log, and no daemon starts; it fails with the text of $N/cli.fail
# while that exists, prints $N/tasks.json for `tasks` verbs, $N/prompts.json for `prompts` ones and $N/form.json for `routine form`
# and `question show`, runs $N/hub.sh
# for `hub` verbs. The plugin finds it through snap/bin, as the daemon writes
# it, never on the login PATH, which may hold a real raptorpack.
cat >"$N/bin/raptorpack" <<EOF
#!/bin/sh
echo "\$*" >>"$N/cli.log"
[ ! -e "$N/cli.fail" ] || { cat "$N/cli.fail" >&2; exit 1; }
[ "\$1" != tasks ] || cat "$N/tasks.json"
[ "\$1" != prompts ] || cat "$N/prompts.json"
[ "\$1 \$2" != "routine form" ] || cat "$N/form.json"
[ "\$1 \$2" != "question show" ] || cat "$N/form.json"
[ "\$1" != hub ] || [ ! -e "$N/hub.sh" ] || . "$N/hub.sh"
EOF
chmod +x "$N/bin/raptorpack"
SNAP=$RAPTORPACK_HOME/state/snap
mkdir -p "$SNAP"
echo "$N/bin/raptorpack" >"$SNAP/bin"
# The sidecar's header clock then matches the goldens'.
RAPTORPACK_TEST_CLOCK=$(golden_clock) || exit 1
export RAPTORPACK_TEST_CLOCK
start_server || exit 1
S=$(new_session tests) || exit 1

# The server sees the test HOME and PATH and none of the user's agent
# variables.
smoke_isolated() {
	got=$(rx "do" -s "$S" -e "
local out = { os.getenv('HOME'), os.getenv('PATH') }
for name in ('$AGENT_VARS'):gmatch('%S+') do
	if os.getenv(name) then
		out[#out + 1] = name
	end
end
print(table.concat(out, ' '))") || return 1
	[ "$got" = "$HOME $PATH" ] || {
		echo "server env: $got, want only HOME=$HOME and PATH=$PATH" >&2
		return 1
	}
}

# Runs each Lua file given in the test session.
run_lua() {
	for f; do
		[ -f "$f" ] && check rx "do" -s "$S" "$f"
	done
}

# A failing Lua test makes the runner fail: it runs in a subshell with its
# own counts, so this run's counts and exit stay as they are.
runner_fails_on_lua_error() {
	mkdir -p "$N/selfcheck"
	echo 'error("deliberate failure")' >"$N/selfcheck/test_fail.lua"
	if (
		trap - EXIT
		# shellcheck disable=SC2034 # read by summary
		passed=0 failed=0
		run_lua "$N/selfcheck/test_fail.lua"
		summary
	) >"$N/selfcheck.log" 2>&1; then
		echo "the runner passed a failing Lua test:" >&2
		cat "$N/selfcheck.log" >&2
		return 1
	fi
}

# Waits until the server log shows the plugin loaded.
smoke_plugin_loaded() {
	within 50 grep -q "raptorpack: loaded" "$N/server.log" || {
		echo "no 'raptorpack: loaded' in the server log" >&2
		return 1
	}
}

# The plugin's load runs `raptorpack daemon --ensure` once, with no sidecar
# open yet.
smoke_load_ensures() {
	[ "$(blocks_of "$S" dev.raptorpack.sidecar)" = 0 ] || {
		echo "a sidecar exists before the daemon runs" >&2
		return 1
	}
	within 50 [ -s "$N/cli.log" ] || {
		echo "the plugin did not run raptorpack" >&2
		return 1
	}
	# A second run would come right after the first.
	sleep 0.5
	got=$(cat "$N/cli.log")
	[ "$got" = "daemon --ensure" ] || {
		echo "cli.log: $got, want one 'daemon --ensure'" >&2
		return 1
	}
}

# The stub answers `hub` verbs with the JSON $1 and exit code $2.
hub_says() {
	printf "echo '%s'\nexit %s\n" "$1" "$2" >"$N/hub.sh"
}

# Runs action $3 with the arguments after it: the stub gets the argv $1, alone,
# and rex prints $2.
action_runs() {
	want=$1 answer=$2
	shift 2
	: >"$N/cli.log"
	out=$(rx "do" -s "$S" "$@" 2>&1) || {
		echo "$1 failed: $out" >&2
		return 1
	}
	[ "$(cat "$N/cli.log")" = "$want" ] || {
		echo "$1 ran '$(cat "$N/cli.log")', want '$want'" >&2
		return 1
	}
	[ "$out" = "$answer" ] || {
		echo "$1 printed '$out', want '$answer'" >&2
		return 1
	}
}

actions_steps() {
	pane=$(focused_block "$S") || return 1
	hub_says '{"id":"pi-1","sent":true,"status":"running","mode":"partner"}' 0
	action_runs "hub send --json -- pi-1 go on" '{"id":"pi-1","sent":true,"status":"running"}' \
		hub_send id=pi-1 "message=go on" || return 1
	hub_says '{"id":"pi-1","sent":false,"status":"failed"}' 3
	action_runs "hub send --json -- pi-1 go on" '{"id":"pi-1","sent":false,"status":"failed"}' \
		hub_send id=pi-1 "message=go on" || return 1
	hub_says '{"runs":[{"id":"pi-1","block_id":"b7","dock_side":"left","stopped_by":"hub"}]}' 0
	action_runs "hub status --json --session $S" \
		'{"runs":[{"block_id":"b7","child_block_id":"b7","dock_side":"left","explicit_stop":true,"id":"pi-1","placement":"docked","stopped_by":"hub","user_closed":true}]}' \
		hub_status || return 1
	action_runs "sidecar toggle --session $S --block $pane" '""' raptorpack_sidecar_toggle || return 1
	action_runs "pond toggle --session $S --block $pane" '""' raptorpack_pond_toggle || return 1
	action_runs "dashboard --for $pane" "" raptorpack_dashboard || return 1

	echo "raptorpack: no daemon" >"$N/cli.fail"
	out=$(rx "do" -s "$S" raptorpack_sidecar_toggle 2>&1)
	code=$?
	[ "$code $out" = "1 Error: raptorpack: no daemon" ] || {
		echo "a failing CLI gave: exit $code, $out" >&2
		return 1
	}
}

# The palette actions run the CLI with these arguments through `rex do`. A Hub
# answer with exit code 3 is no error; a failing CLI's stderr is the action's.
# cli.fail and hub.sh go on every path.
smoke_actions() {
	actions_steps
	ok=$?
	rm -f "$N/cli.fail" "$N/hub.sh"
	return "$ok"
}

# Rex names a second action with the same name here, not in its server log.
smoke_actions_defined_once() {
	out=$(rx config check 2>&1) || {
		echo "rex config check failed: $out" >&2
		return 1
	}
	case $out in
	*"is already defined"*)
		printf '%s\n' "$out" | grep "is already defined" >&2
		return 1
		;;
	esac
}

# The fed smoke: a sidecar drawing the snapshot files this script writes in
# place of the daemon. SIDE is the sidecar, FEED its window's file path
# without the extension, SEQ the last seq written, PANE the shell beside SIDE.
SIDE='' FEED='' SEQ='' PANE=''

# The snapshot file of fixture $1: a path as it is, else a name in
# testdata/snap.
fixture() {
	case $1 in
	/*) echo "$1" ;;
	*) echo "$ROOT/testdata/snap/$1.json" ;;
	esac
}

# Writes fixture $4 (one_agent by default) as the window's
# snapshot, or as $5's, with seq $1, schema $2 and rex_link $3, and a fresh
# heartbeat, as the daemon does: temp file and rename, the .json before the
# .seq.
feed() {
	file=${5:-$FEED}
	hb=$(now_ms)
	sed -e "s/\"seq\":[0-9]*/\"seq\":$1/" -e "s/\"heartbeat\":[0-9]*/\"heartbeat\":$hb/" \
		-e "s/\"schema\":1/\"schema\":$2/" -e "s/\"rex_link\":true/\"rex_link\":$3/" \
		"$(fixture "${4:-one_agent}")" >"$file.json.tmp" &&
		mv "$file.json.tmp" "$file.json" &&
		printf '%s %s\n' "$1" "$hb" >"$file.seq.tmp" &&
		mv "$file.seq.tmp" "$file.seq"
}

# Feeds the next seq with schema $1, rex_link $2 and fixture $3, to file $4
# (the sidecar's by default).
feed_next() {
	SEQ=$((SEQ + 1))
	feed "$SEQ" "$1" "$2" "${3:-}" "${4:-}"
}

# Sets window to the sidecar's, if it knows it.
knows_window() {
	window=$(sidecar_state "$SIDE" window) && [ -n "$window" ]
}

# Opens the sidecar at 40 columns, tall enough for claude_session's screen,
# and waits until it knows its window.
smoke_fed_opens() {
	shell=$(focused_block "$S") || return 1
	PANE=$shell
	SIDE=$(open_sidecar "$S" "$shell") || return 1
	rx block call -b "$SIDE" resize '{"columns":40,"rows":60}' >/dev/null || return 1
	within 100 knows_window || {
		echo "the sidecar found no window: $(rx block call -b "$SIDE" state '{}')" >&2
		return 1
	}
	FEED=$(snap_file "$window")
	SEQ=$(now_ms)
}

# The screen of block $2 (the sidecar by default), without trailing blanks, as
# long as golden $1.
screen_matches() {
	want=$(sed 's/[[:space:]]*$//' "$1")
	lines=$(printf '%s\n' "$want" | awk 'END { print NR }')
	[ "$(rx capture -b "${2:-$SIDE}" | sed 's/[[:space:]]*$//' | head -n "$lines")" = "$want" ]
}

# Feeds fixture $1 and waits until the screen shows its 40-column golden.
draws_golden() {
	feed_next 1 true "$1" || return 1
	within 100 screen_matches "$ROOT/testdata/snap/$1.w40.txt" || {
		echo "the sidecar shows:" >&2
		rx capture -b "$SIDE" >&2
		echo "want:" >&2
		cat "$ROOT/testdata/snap/$1.w40.txt" >&2
		return 1
	}
}

smoke_fed_draws_golden() {
	draws_golden one_agent
}

# Every box has goldens, and each one at both widths.
smoke_box_goldens() {
	dir=$ROOT/testdata/snap/boxes
	for box in main gate plan agents open routines chat receipt log settings; do
		ls "$dir/${box}_"*.w40.txt >/dev/null 2>&1 || {
			echo "no $dir/${box}_*.w40.txt" >&2
			return 1
		}
	done
	for f in "$dir"/*.w40.txt "$dir"/*.w24.txt; do
		base=${f%.w??.txt}
		[ -f "$base.w40.txt" ] && [ -f "$base.w24.txt" ] || {
			echo "$base has no golden at one of 40 and 24 columns" >&2
			return 1
		}
	done
}

smoke_fed_draws_boxes() {
	draws_golden claude_session
}

no_gate_body() {
	! shows "$SIDE" "⣿⣿"
}

# A click on the GATE heading folds it; a second one opens it again.
smoke_fed_folds_gate() {
	row=$(rx capture -b "$SIDE" | grep -n "GATE · permissions" | head -1 | cut -d: -f1)
	[ -n "$row" ] || {
		echo "no GATE heading on screen" >&2
		return 1
	}
	click "$S" "$SIDE" 5 "$row" || return 1
	within 100 no_gate_body || {
		echo "GATE did not fold" >&2
		return 1
	}
	click "$S" "$SIDE" 5 "$row" || return 1
	wait_capture "$SIDE" "⣿⣿"
}

# Down picks the next member without moving the focus; Enter then focuses it.
smoke_fed_browses() {
	: >"$N/cli.log"
	press "$S" "$SIDE" arrow_down || return 1
	wait_cli_log "select --sidecar $SIDE --agent block:2" || return 1
	: >"$N/cli.log"
	press "$S" "$SIDE" enter || return 1
	wait_cli_log "select --sidecar $SIDE --agent block:2" || return 1
	wait_cli_log "focus --agent block:2"
}

fed_settings_steps() {
	press "$S" "$SIDE" "," "," || return 1
	wait_capture "$SIDE" "SETTINGS" || return 1
	: >"$N/cli.log"
	press "$S" "$SIDE" space " " || return 1
	wait_cli_log "settings set sidecar.auto_show false" || return 1
	touch "$N/cli.fail"
	press "$S" "$SIDE" space " " || return 1
	wait_capture "$SIDE" "exit 1"
}

# On the page, space flips the first item; a failing set shows the toast. The
# page closes and cli.fail goes on every path, so later smokes start clean.
smoke_fed_settings() {
	fed_settings_steps
	ok=$?
	rm -f "$N/cli.fail"
	press "$S" "$SIDE" escape || return 1
	wait_capture "$SIDE" "MEMBERS" || return 1
	return "$ok"
}

# A key that init.lua binds to the sidecar's `press` acts as the sidecar's own,
# from Rex Server 1.1.0-preview.4 on.
smoke_rebound_key() {
	rx block types --json | grep -q '"action": *"sidecar_press"' || {
		echo "skipped: this Rex Server has no keys for block methods"
		return 0
	}
	init=$HOME/.config/rex/init.lua
	cp "$init" "$N/init.lua.before" || return 1
	echo 'rex.bind("n", "dev.raptorpack.sidecar_press", { key = "," })' >>"$init"
	rx config reload >/dev/null &&
		rx "do" -s "$S" -e "
local _, err = rex.call('client.key', { session_id = '$S', block_id = '$SIDE', key = {
	key = 'key_n', mods = '', consumed_mods = '', text = 'n', unshifted_codepoint = 0, composing = false, action = 'press' } })
if err then error(err) end" >/dev/null &&
		wait_capture "$SIDE" "SETTINGS"
	ok=$?
	cp "$N/init.lua.before" "$init" && rx config reload >/dev/null || return 1
	press "$S" "$SIDE" escape || return 1
	return "$ok"
}

# A new seq of fixture $1 is drawn by the sidecar within 400 ms, the worst of 5
# runs; with two arguments, by block $1 from the snapshot and fixture $2.
timing_fed_redraw() {
	block=$SIDE target=$FEED
	if [ $# -gt 1 ]; then
		block=$1 target=$SNAP/$2
		shift
	fi
	worst=0
	for _ in 1 2 3 4 5; do
		t0=$(now_ms)
		feed_next 1 true "$1" "$target" || return 1
		until [ "$(sidecar_state "$block" drawn_seq)" = "$SEQ" ]; do
			if [ $(($(now_ms) - t0)) -ge 2000 ]; then
				echo "seq $SEQ not drawn: $(rx block call -b "$block" state '{}')" >&2
				return 1
			fi
		done
		took=$(($(now_ms) - t0))
		[ "$took" -gt "$worst" ] && worst=$took
	done
	echo "timing: worst redraw ${worst} ms"
	[ "$worst" -lt 400 ] || {
		echo "a new seq took ${worst} ms to draw, want under 400" >&2
		return 1
	}
}

no_chat_rows() {
	! shows "$SIDE" "you → all"
}

# chat_talk draws its golden; a click on the CHAT title folds it, a second
# one opens it again. A click on a message opens its text, and one there closes it.
smoke_fed_chat() {
	draws_golden chat_talk || return 1
	row=$(rx capture -b "$SIDE" | grep -n "╭ CHAT" | head -1 | cut -d: -f1)
	[ -n "$row" ] || {
		echo "no CHAT heading on screen" >&2
		return 1
	}
	click "$S" "$SIDE" 5 "$row" || return 1
	within 100 no_chat_rows || {
		echo "CHAT did not fold" >&2
		return 1
	}
	click "$S" "$SIDE" 5 "$row" || return 1
	wait_capture "$SIDE" "you → all" || return 1
	sleep 0.6 # past a double click
	click_text "you → all" || return 1
	wait_capture "$SIDE" "    Starting the login fix" || return 1
	sleep 0.6
	click_text "    Starting the login fix" || return 1
	draws_golden chat_talk
}

no_held_row() {
	! shows "$SIDE" "holds request 5"
}

fed_held_steps() {
	feed_next 1 true chat_talk || return 1
	wait_capture "$SIDE" "holds request 5" || return 1
	: >"$N/cli.log"
	press "$S" "$SIDE" arrow_down || return 1
	sleep 0.5
	[ ! -s "$N/cli.log" ] || {
		echo "down into the held row ran: $(cat "$N/cli.log")" >&2
		return 1
	}
	press "$S" "$SIDE" x x || return 1
	wait_cli_log "cancel --sidecar $SIDE -- 5" || return 1
	touch "$N/cli.fail"
	press "$S" "$SIDE" x x || return 1
	wait_capture "$SIDE" "exit 1" || return 1
	rm -f "$N/cli.fail"
	sed 's/"held":\[[^]]*\]/"held":[]/' "$ROOT/testdata/snap/chat_talk.json" >"$N/no_held.json" || return 1
	feed_next 1 true "$N/no_held.json" || return 1
	within 100 no_held_row || {
		echo "the held row stayed after its request went" >&2
		return 1
	}
	: >"$N/cli.log"
	press "$S" "$SIDE" x x || return 1
	sleep 0.5
	[ ! -s "$N/cli.log" ] || {
		echo "x with no held row ran: $(cat "$N/cli.log")" >&2
		return 1
	}
}

# Down walks into codex-1's held request with no CLI call, x cancels it, a
# failing cancel toasts, and a snapshot without the request drops the row and
# the selection. Captures have no styles, so cli.log stands in for the
# reversed row. cli.fail goes on every path.
smoke_fed_held() {
	fed_held_steps
	ok=$?
	rm -f "$N/cli.fail"
	return "$ok"
}

no_running_codex_row() {
	! shows "$SIDE" "↗ codex Run"
}

fed_hub_steps() {
	draws_golden hub_runs || return 1
	: >"$N/cli.log"
	press "$S" "$SIDE" arrow_down || return 1
	sleep 0.5
	[ ! -s "$N/cli.log" ] || {
		echo "down into the run row ran: $(cat "$N/cli.log")" >&2
		return 1
	}
	press "$S" "$SIDE" enter || return 1
	wait_capture "$SIDE" "The run has no float" || return 1
	row=$(rx capture -b "$SIDE" | grep -n "↗ codex Run" | head -1 | cut -d: -f1)
	[ -n "$row" ] || {
		echo "no running codex row on screen" >&2
		return 1
	}
	click "$S" "$SIDE" 5 "$row" || return 1
	press "$S" "$SIDE" x x || return 1
	wait_cli_log "hub stop --sidecar $SIDE -- codex-running01" || return 1
	touch "$N/cli.fail"
	press "$S" "$SIDE" x x || return 1
	wait_capture "$SIDE" "exit 1" || return 1
	rm -f "$N/cli.fail"
	sed 's/{"id":"codex-running01"[^}]*},//' "$ROOT/testdata/snap/hub_runs.json" >"$N/no_run.json" || return 1
	feed_next 1 true "$N/no_run.json" || return 1
	within 100 no_running_codex_row || {
		echo "the run row stayed after its run went" >&2
		return 1
	}
	: >"$N/cli.log"
	press "$S" "$SIDE" x x || return 1
	sleep 0.5
	[ ! -s "$N/cli.log" ] || {
		echo "x with no run row ran: $(cat "$N/cli.log")" >&2
		return 1
	}
	sed 's/"selected":"block:1"/"selected":"block:3"/' "$ROOT/testdata/snap/hub_runs.json" >"$N/docked.json" || return 1
	feed_next 1 true "$N/docked.json" || return 1
	wait_capture "$SIDE" "▸ ● codex-2" || return 1
	press "$S" "$SIDE" enter || return 1
	wait_cli_log "hub toggle --sidecar $SIDE -- codex-docked001"
}

# hub_runs draws its golden; down walks into the running codex's row with no
# CLI call and Enter says that it has no float; a click on the row and x stop
# it, a failing stop toasts, and a snapshot without the run drops the row and
# the selection. Enter on the docked codex in MEMBERS toggles it. cli.fail goes on every path.
smoke_fed_hub() {
	fed_hub_steps
	ok=$?
	rm -f "$N/cli.fail"
	return "$ok"
}

# Clicks the row of the sidecar with the text $1.
click_text() {
	row=$(rx capture -b "$SIDE" | grep -n "$1" | head -1 | cut -d: -f1)
	[ -n "$row" ] || {
		echo "no $1 on screen" >&2
		return 1
	}
	click "$S" "$SIDE" 5 "$row"
}

fed_routines_steps() {
	draws_golden routines || return 1
	: >"$N/cli.log"
	press "$S" "$SIDE" arrow_down || return 1
	press "$S" "$SIDE" enter || return 1
	wait_cli_log "routine open --block $SIDE -- API docs" || return 1
	click_text "Flaky tests" || return 1
	wait_capture "$SIDE" "codex: can't sign in" || return 1
	press "$S" "$SIDE" space " " || return 1
	wait_cli_log "routine off -- Flaky tests" || return 1
	click_text "Triage" || return 1
	wait_capture "$SIDE" "tomorrow 09:00  ! missed" || return 1
	press "$S" "$SIDE" x x || return 1
	wait_cli_log "routine skip -- Triage" || return 1
	touch "$N/cli.fail"
	# As an app sends the + of a US keyboard, which the plugin's key must match.
	rx "do" -s "$S" -e "
local _, err = rex.call('client.key', { session_id = '$S', block_id = '$SIDE', key = {
	key = 'equal', mods = 'shift', consumed_mods = 'shift', text = '+', unshifted_codepoint = 61, composing = false, action = 'press' } })
if err then error(err) end" >/dev/null || return 1
	wait_cli_log "routine ask add --block $SIDE" || return 1
	wait_capture "$SIDE" "exit 1" || return 1
	rm -f "$N/cli.fail"
	press "$S" "$SIDE" r r || return 1
	wait_cli_log "routine run --no-wait -- Triage" || return 1
	press "$S" "$SIDE" e e || return 1
	wait_cli_log "routine ask edit --block $SIDE -- Triage"
}

# The help opens with the ? of a US keyboard and closes with Escape; the footer
# stays at the bottom.
smoke_fed_help() {
	draws_golden one_agent || return 1
	wait_capture "$SIDE" "? help · ↑↓ select" || return 1
	rx "do" -s "$S" -e "
local _, err = rex.call('client.key', { session_id = '$S', block_id = '$SIDE', key = {
	key = 'slash', mods = 'shift', consumed_mods = 'shift', text = '?', unshifted_codepoint = 47, composing = false, action = 'press' } })
if err then error(err) end" >/dev/null || return 1
	wait_capture "$SIDE" "Fold or unfold the box" || return 1
	press "$S" "$SIDE" escape || return 1
	draws_golden one_agent
}

# routines draws its golden; the keys and clicks run the CLI for the selected
# routine, and + asks for a new one. cli.fail goes on every path.
smoke_fed_routines() {
	fed_routines_steps
	ok=$?
	rm -f "$N/cli.fail"
	return "$ok"
}

# Opens the float's block for action $1 on routine $2 as FORM, answered with the JSON $3.
# $4 is another block type than that of the routines.
open_form() {
	printf '%s' "$3" >"$N/form.json"
	FORM=$(rx "do" -s "$S" -e "
local v = rex.call('session.view', { session_id = '$S' })
local r, err = rex.call('session.new_layer', { session_id = '$S', window_id = (v.view or v).active_window_id,
	focus = false, bounds = { x = 0.1, y = 0.1, w = 0.8, h = 0.8 },
	layout = { block = { flavor = '${4:-dev.raptorpack.routine}', options = { action = '$1', name = '$2', session = 'work', session_id = '$S', back = '$PANE' } } } })
print(r and r.block_ids[1] or error(err))") || return 1
	rx block call -b "$FORM" resize '{"columns":70,"rows":24}' >/dev/null
}

form_gone() {
	[ "$(blocks_of "$S" dev.raptorpack.routine)" = 0 ] && [ "$(blocks_of "$S" dev.raptorpack.question)" = 0 ]
}

form_closes() {
	within 50 form_gone || {
		echo "the float is still open:" >&2
		rx capture -b "$FORM" >&2
		return 1
	}
}

# Answers the step $1 with the text $2.
answers() {
	wait_capture "$FORM" "▸ $1" || return 1
	type_text "$S" "$FORM" "$2" || return 1
	press "$S" "$FORM" enter
}

form_steps() {
	: >"$N/cli.log"
	open_form add "" '{"folders":["/src/app","/src/shop"]}' || return 1
	answers Name "Nightly review" || return 1
	answers Folder shop || return 1
	wait_capture "$FORM" "▸ Prompt" || return 1
	type_text "$S" "$FORM" "fix it" || return 1
	press "$S" "$FORM" enter "" shift || return 1
	paste_text "$S" "$FORM" "then test
and é" || return 1
	wait_capture "$FORM" "^│  *and é" || return 1
	press "$S" "$FORM" enter || return 1
	wait_capture "$FORM" "▸ Agent" || return 1
	press "$S" "$FORM" arrow_down || return 1
	press "$S" "$FORM" enter || return 1
	wait_capture "$FORM" "▸ Mode" || return 1
	press "$S" "$FORM" tab "" shift || return 1
	wait_capture "$FORM" "▸ Agent" || return 1
	press "$S" "$FORM" enter || return 1
	wait_capture "$FORM" "▸ Mode" || return 1
	press "$S" "$FORM" enter || return 1
	wait_capture "$FORM" "▸ Schedule" || return 1
	press "$S" "$FORM" arrow_down || return 1
	press "$S" "$FORM" enter || return 1
	answers Time 9 || return 1
	wait_capture "$FORM" "isn't a time such as 09:00" || return 1
	rx config reload >/dev/null || return 1
	wait_capture "$FORM" "▸ Time       9 " || return 1
	press "$S" "$FORM" escape || return 1
	wait_capture "$FORM" "Drop your answers?" || return 1
	press "$S" "$FORM" enter || return 1
	answers Time ":30" || return 1
	wait_capture "$FORM" "▸  Add routine" || return 1
	press "$S" "$FORM" enter || return 1
	form_closes || return 1
	got=$(tail -3 "$N/cli.log")
	[ "$got" = "routine add --on --session work --folder /src/shop --agent codex --mode oneshot --schedule 30 9 * * * -- Nightly review fix it
then test
and é" ] || {
		echo "the float ran: $got" >&2
		return 1
	}
	open_form missed "" '{"folders":[],"routines":[{"name":"Triage"},{"name":"-old"}],"missed":["1 since today 09:00","2 since Fri 09:00"]}' || return 1
	wait_capture "$FORM" "Triage  missed 1 since today 09:00" || return 1
	press "$S" "$FORM" arrow_down || return 1
	press "$S" "$FORM" x x || return 1
	wait_cli_log "routine skip -- -old" || return 1
	press "$S" "$FORM" R R || return 1
	wait_cli_log "routine run --no-wait -- Triage" || return 1
	printf '{"folders":[]}' >"$N/form.json"
	form_closes || return 1
	facts=$(perl -e 'print join ",", map { qq(["Prompt","line $_"]) } 1 .. 40')
	open_form on Triage '{"folders":[],"routines":[{"name":"Triage","added_by":"pi-1","schedule":""}],"seen":"a1","facts":['"$facts"']}' || return 1
	wait_capture "$FORM" "line 3 " || return 1
	press "$S" "$FORM" page_down || return 1
	wait_capture "$FORM" "line 19 " || return 1
	shows "$FORM" "▸ Switch on" || return 1
	press "$S" "$FORM" enter || return 1
	form_closes || return 1
	wait_cli_log "routine on --seen a1 -- Triage" || return 1
	open_form delete Triage '{"folders":[],"routines":[{"name":"Triage"}]}' || return 1
	wait_capture "$FORM" "DELETE Triage?" || return 1
	touch "$N/cli.fail"
	press "$S" "$FORM" enter || return 1
	wait_capture "$FORM" "exit 1" || return 1
	rm -f "$N/cli.fail"
	press "$S" "$FORM" escape || return 1
	form_closes
}

# The float adds a routine step by step, keeps the answers over a reload, runs and
# skips what is missed, and says why a delete failed. cli.fail goes on every path.
smoke_routine_form() {
	form_steps
	ok=$?
	rm -f "$N/cli.fail"
	[ "$ok" = 0 ] || rx capture -b "$FORM" >&2
	return "$ok"
}

question_steps() {
	: >"$N/cli.log"
	shown='"questions":[{"question":"Which fruits?","header":"Fruit","multiSelect":true,"options":[{"label":"Apple","description":"red"},{"label":"Plum","description":"blue"}]},{"question":"Which day?","header":"Day","multiSelect":false,"options":[{"label":"Monday","description":""},{"label":"Friday","description":""}]}]'
	open_form "" q1 '{"id":"q1","state":"open",'"$shown}" dev.raptorpack.question || return 1
	wait_capture "$FORM" "▸ \[ \] Apple" || return 1
	press "$S" "$FORM" space " " || return 1
	wait_capture "$FORM" "▸ \[x\] Apple" || return 1
	row=$(rx capture -b "$FORM" | grep -n "Plum" | cut -d: -f1)
	click "$S" "$FORM" 10 "$row" || return 1
	wait_capture "$FORM" "▸ \[x\] Plum" || return 1
	press "$S" "$FORM" enter || return 1
	wait_capture "$FORM" "▸ Monday" || return 1
	press "$S" "$FORM" arrow_down || return 1
	press "$S" "$FORM" arrow_down || return 1
	press "$S" "$FORM" enter || return 1
	type_text "$S" "$FORM" "not today" || return 1
	wait_capture "$FORM" "▸ not today" || return 1
	rx config reload >/dev/null || return 1
	wait_capture "$FORM" "▸ not today" || return 1
	touch "$N/cli.fail"
	press "$S" "$FORM" enter || return 1
	wait_capture "$FORM" "exit 1" || return 1
	rm -f "$N/cli.fail"
	press "$S" "$FORM" enter || return 1
	form_closes || return 1
	want='question answer q1 --answers [{"options":[1,2]},{"text":"not today"}]'
	[ "$(grep -cxF -- "$want" "$N/cli.log")" = 2 ] || {
		echo "the float ran: $(cat "$N/cli.log")" >&2
		return 1
	}
	open_form "" q2 '{"id":"q2","state":"open",'"$shown}" dev.raptorpack.question || return 1
	wait_capture "$FORM" "Which fruits?" || return 1
	printf '{"id":"q2","state":"over"}' >"$N/form.json"
	wait_capture "$FORM" "answered in the terminal" || return 1
	form_closes
}

# The question's float takes ticks, clicks and a typed answer, keeps them over a reload
# and a failed send, and closes when the question is over.
smoke_question_form() {
	question_steps
	ok=$?
	rm -f "$N/cli.fail"
	[ "$ok" = 0 ] || rx capture -b "$FORM" >&2
	return "$ok"
}

# Waits until $N/cli.log has the line $1.
wait_cli_log() {
	within 100 grep -sqx -- "$1" "$N/cli.log" || {
		echo "no '$1' in cli.log: $(cat "$N/cli.log" 2>/dev/null)" >&2
		return 1
	}
}

# Clicks claude-1's MEMBERS row of two_agents.
click_agent() {
	wait_capture "$SIDE" "claude-1" || return 1
	row=$(rx capture -b "$SIDE" | grep -n "claude-1" | head -1 | cut -d: -f1)
	[ -n "$row" ] || {
		echo "no agent row on screen" >&2
		return 1
	}
	click "$S" "$SIDE" 5 "$row"
}

smoke_fed_click_focuses() {
	feed_next 1 true two_agents || return 1
	: >"$N/cli.log"
	click_agent || return 1
	wait_cli_log "focus --agent block:1"
}

# A failing CLI shows its error as a toast row.
smoke_fed_failure_toasts() {
	feed_next 1 true two_agents || return 1
	touch "$N/cli.fail"
	click_agent || return 1
	wait_capture "$SIDE" "exit 1"
	ok=$?
	rm -f "$N/cli.fail"
	return "$ok"
}

smoke_fed_unknown_schema() {
	feed_next 2 true || return 1
	wait_capture "$SIDE" "RaptorPack updated: restart the plugin"
}

smoke_fed_link_down() {
	feed_next 1 false || return 1
	wait_capture "$SIDE" "Rex link down: run raptorpack doctor"
}

# A heartbeat that stops shows "reconnecting…" and runs daemon --ensure.
smoke_fed_frozen() {
	feed_next 1 true || return 1
	: >"$N/cli.log"
	wait_capture "$SIDE" "reconnecting" || return 1
	wait_cli_log "daemon --ensure"
}

# Every tab golden has both widths, and each tab with a fed smoke has one.
smoke_tab_goldens() {
	dir=$ROOT/testdata/snap/tabs
	for fixture in changes_changes_repo tasks_today tasks_sign_in prompts_list; do
		[ -f "$dir/$fixture.w40.txt" ] && [ -f "$dir/$fixture.w24.txt" ] || {
			echo "no $dir/$fixture golden at one of 40 and 24 columns" >&2
			return 1
		}
	done
	for f in "$dir"/*.w40.txt "$dir"/*.w24.txt; do
		base=${f%.w??.txt}
		[ -f "$base.w40.txt" ] && [ -f "$base.w24.txt" ] || {
			echo "$base has no golden at one of 40 and 24 columns" >&2
			return 1
		}
	done
}

# Row 1 of the sidecar has the tab bar, row 2 is blank, and the rows from 3
# on equal testdata/snap/tabs/$1, as long as it.
tab_rows_match() {
	want=$(sed 's/[[:space:]]*$//' "$ROOT/testdata/snap/tabs/$1")
	lines=$(printf '%s\n' "$want" | awk 'END { print NR }')
	got=$(rx capture -b "$SIDE" | sed 's/[[:space:]]*$//')
	printf '%s\n' "$got" | sed -n 1p | grep -q " Session " &&
		[ -z "$(printf '%s\n' "$got" | sed -n 2p)" ] &&
		[ "$(printf '%s\n' "$got" | sed -n "3,$((lines + 2))p")" = "$want" ]
}

tab_matches() {
	within 100 tab_rows_match "$1" || {
		echo "the sidecar shows:" >&2
		rx capture -b "$SIDE" >&2
		echo "want the tab bar, a blank row, then:" >&2
		cat "$ROOT/testdata/snap/tabs/$1" >&2
		return 1
	}
}

fed_changes_steps() {
	feed_next 1 true changes_repo || return 1
	within 100 shows_bar_row Changes || {
		echo "no Changes on the tab bar: $(rx capture -b "$SIDE" | head -1)" >&2
		return 1
	}
	col=$(rx capture -b "$SIDE" | head -1 | awk '{ print index($0, "Changes") }')
	click "$S" "$SIDE" "$col" 1 || return 1
	tab_matches changes_changes_repo.w40.txt || return 1
	: >"$N/cli.log"
	press "$S" "$SIDE" arrow_down || return 1
	press "$S" "$SIDE" enter || return 1
	wait_cli_log "diff --sidecar $SIDE --scope turn -- internal/auth/login.go" || return 1
	: >"$N/cli.log"
	press "$S" "$SIDE" arrow_right || return 1
	press "$S" "$SIDE" arrow_down || return 1
	press "$S" "$SIDE" enter || return 1
	wait_cli_log "diff --sidecar $SIDE --scope uncommitted -- docs/guide/login.md" || return 1
	touch "$N/cli.fail"
	press "$S" "$SIDE" enter || return 1
	wait_capture "$SIDE" "exit 1"
}

# Row 1 of the sidecar shows $1.
shows_bar_row() {
	rx capture -b "$SIDE" | head -1 | grep -q "$1"
}

# The Changes tab draws its golden under the bar; Enter on a file runs diff
# with the scope's id, and a failing one toasts. cli.fail goes on every path.
smoke_fed_changes_tab() {
	fed_changes_steps
	ok=$?
	rm -f "$N/cli.fail"
	return "$ok"
}

# The Tasks tab draws the stub's tasks JSON: `tab` runs `tasks list --cached`,
# whose loading view fills in at the next 5 s poll, `x` finishes the selected
# task, `r` with a sign-in answer shows its heading, and `L` starts the sign-in
# detached.
smoke_fed_tasks_tab() {
	sed 's/"plugins.tasks","label":"Tasks tab","kind":"bool","value":false/"plugins.tasks","label":"Tasks tab","kind":"bool","value":true/' \
		"$ROOT/testdata/snap/claude_session.json" >"$N/tasks_session.json" || return 1
	printf '%s\n' '{"provider":"google","name":"Google Tasks","problem":"","loading":true}' >"$N/tasks.json" || return 1
	feed_next 1 true "$N/tasks_session.json" || return 1
	within 100 shows_bar_row Tasks || {
		echo "no Tasks on the tab bar: $(rx capture -b "$SIDE" | head -1)" >&2
		return 1
	}
	: >"$N/cli.log"
	press "$S" "$SIDE" tab || return 1
	wait_cli_log "tasks list --cached" || return 1
	wait_capture "$SIDE" "Loading tasks" || return 1
	cp "$ROOT/testdata/tasks/today.json" "$N/tasks.json" || return 1
	tab_matches tasks_today.w40.txt || return 1
	press "$S" "$SIDE" x x || return 1
	wait_cli_log "tasks done --list L1 -- t1" || return 1
	cp "$ROOT/testdata/tasks/sign_in.json" "$N/tasks.json" || return 1
	press "$S" "$SIDE" r r || return 1
	wait_cli_log "tasks list --cached --refresh" || return 1
	wait_capture "$SIDE" "Sign-in needed" || return 1
	press "$S" "$SIDE" L L || return 1
	wait_cli_log "tasks login --detach"
}

# The Prompts tab: a search takes letters of any script, Enter inserts the
# prompt into the agent's input, and x twice deletes it.
smoke_fed_prompts_tab() {
	sed 's/"plugins.prompts","label":"Prompts tab","kind":"bool","value":false/"plugins.prompts","label":"Prompts tab","kind":"bool","value":true/' \
		"$ROOT/testdata/snap/claude_session.json" >"$N/prompts_session.json" || return 1
	cp "$ROOT/testdata/prompts/list.json" "$N/prompts.json" || return 1
	feed_next 1 true "$N/prompts_session.json" || return 1
	within 100 shows_bar_row Prompts || {
		echo "no Prompts on the tab bar: $(rx capture -b "$SIDE" | head -1)" >&2
		return 1
	}
	: >"$N/cli.log"
	press "$S" "$SIDE" tab || return 1
	wait_cli_log "prompts list --json --cached" || return 1
	tab_matches prompts_list.w40.txt || return 1
	press "$S" "$SIDE" / / || return 1
	press "$S" "$SIDE" unidentified О || return 1
	press "$S" "$SIDE" unidentified б || return 1
	wait_capture "$SIDE" "^/ Об" || return 1
	press "$S" "$SIDE" enter || return 1
	press "$S" "$SIDE" enter || return 1
	wait_cli_log "message --insert --sidecar $SIDE --agent block:1 -- Объясни этот код простыми словами." || return 1
	press "$S" "$SIDE" x x || return 1
	wait_capture "$SIDE" "x again deletes it" || return 1
	press "$S" "$SIDE" x x || return 1
	wait_cli_log "prompts delete --json -- 3" || return 1
	press "$S" "$SIDE" escape
}

# With every tab off there is no tab bar, and the gear ends the clock row.
smoke_fed_tabs_off() {
	feed_next 1 true claude_session || return 1
	within 100 screen_matches "$ROOT/testdata/snap/claude_session.w40.txt" || {
		echo "the sidecar shows:" >&2
		rx capture -b "$SIDE" >&2
		return 1
	}
	row=$(rx capture -b "$SIDE" | head -1)
	case $row in
	*Session*)
		echo "a tab bar with every tab off: $row" >&2
		return 1
		;;
	"◷ "*⚙*) ;;
	*)
		echo "no gear on the clock row: $row" >&2
		return 1
		;;
	esac
}

DASH='' POND=''

fed_dashboard_steps() {
	shell=$(focused_block "$S") || return 1
	DASH=$(open_block "$S" "$shell" dev.raptorpack.dashboard) || return 1
	rx block call -b "$DASH" resize '{"columns":120,"rows":45}' >/dev/null || return 1
	# The golden's home is /src.
	sed "s|\"folder\":\"/src/|\"folder\":\"$HOME/|g" "$ROOT/testdata/snap/dashboard.json" >"$N/dashboard_home.json" || return 1
	# A stale sidecar would log its own `daemon --ensure` below.
	feed_next 1 true || return 1
	feed_next 1 true "$N/dashboard_home.json" "$SNAP/dashboard" || return 1
	within 100 screen_matches "$ROOT/testdata/snap/dashboard/page.w120.txt" "$DASH" || {
		echo "the Dashboard shows:" >&2
		rx capture -b "$DASH" >&2
		echo "want:" >&2
		cat "$ROOT/testdata/snap/dashboard/page.w120.txt" >&2
		return 1
	}
	: >"$N/cli.log"
	press "$S" "$DASH" arrow_down || return 1
	wait_capture "$DASH" "▸ ✕ docs" || return 1
	press "$S" "$DASH" arrow_up || return 1
	wait_capture "$DASH" "▸ ● api" || return 1
	press "$S" "$DASH" "]" "]" || return 1
	wait_capture "$DASH" "↑↓ routine · Enter go" || return 1
	press "$S" "$DASH" "]" "]" || return 1
	wait_capture "$DASH" "↑↓ message · Enter go" || return 1
	press "$S" "$DASH" arrow_up || return 1
	wait_capture "$DASH" "↑↓ message · Enter open" || return 1
	press "$S" "$DASH" enter || return 1
	press "$S" "$DASH" z z || return 1
	wait_capture "$DASH" "╶ ▸ CHAT" || return 1
	press "$S" "$DASH" z z || return 1
	wait_capture "$DASH" "╭ CHAT" || return 1
	press "$S" "$DASH" "[" "[" || return 1
	press "$S" "$DASH" "[" "[" || return 1
	wait_capture "$DASH" "↑↓ tab" || return 1
	row=$(rx capture -b "$DASH" | grep -n "╭ TABS" | cut -d: -f1)
	click "$S" "$DASH" 5 "$row" || return 1
	wait_capture "$DASH" "╶ ▸ TABS" || return 1
	click "$S" "$DASH" 5 "$row" || return 1
	wait_capture "$DASH" "╭ TABS" || return 1
	sleep 0.5
	[ ! -s "$N/cli.log" ] || {
		echo "the Dashboard's keys ran: $(cat "$N/cli.log")" >&2
		return 1
	}
	press "$S" "$DASH" "," "," || return 1
	wait_capture "$DASH" "SETTINGS" || return 1
	press "$S" "$DASH" space " " || return 1
	wait_cli_log "settings set sidecar.auto_show false" || return 1
	press "$S" "$DASH" escape || return 1
	wait_capture "$DASH" "╭ CHAT" || return 1
	press "$S" "$DASH" enter || return 1
	wait_cli_log "focus --agent block:1 --dashboard $DASH" || return 1
	press "$S" "$DASH" "]" "]" || return 1
	press "$S" "$DASH" arrow_down || return 1
	press "$S" "$DASH" space " " || return 1
	wait_cli_log "routine off -- API docs" || return 1
	press "$S" "$DASH" tab || return 1
	wait_capture "$DASH" "Bring the API docs up to date" || return 1
	press "$S" "$DASH" "]" "]" || return 1
	wait_capture "$DASH" "↑↓ run · Enter open" || return 1
	press "$S" "$DASH" enter || return 1
	wait_cli_log "routine open --run 5 --block $DASH -- API docs" || return 1
	press "$S" "$DASH" x x || return 1
	wait_cli_log "routine ask delete --block $DASH -- API docs" || return 1
	press "$S" "$DASH" tab || return 1
	wait_capture "$DASH" "╭ CHAT" || return 1
	press "$S" "$DASH" "[" "[" || return 1
	touch "$N/cli.fail"
	press "$S" "$DASH" enter || return 1
	wait_capture "$DASH" "! exit 1" || return 1
	rm -f "$N/cli.fail"
	wait_capture "$DASH" "reconnecting…"
}

# The Dashboard draws its golden, walks its tabs, opens a message
# and folds boxes with no CLI call, changes a setting, Enter goes to the
# selected agent, and the box and the page of routines run the CLI; a failing one toasts, and a heartbeat that stops
# shows "reconnecting…". cli.fail goes on every path.
smoke_fed_dashboard() {
	fed_dashboard_steps
	ok=$?
	rm -f "$N/cli.fail"
	return "$ok"
}

pond_shows_names() {
	screen=$(rx capture -b "$POND") || return 1
	for text in claude-1 codex-1 pi-1 "Fix the token" "██"; do
		case $screen in
		*"$text"*) ;;
		*) return 1 ;;
		esac
	done
}

# The pond has the names and another picture than $1.
pond_moved() {
	pond_shows_names && [ "$screen" != "$1" ]
}

# The pond draws the members and the running subagents as crabs, moves them,
# and a click on the main crab goes to its agent.
smoke_fed_pond() {
	shell=$(focused_block "$S") || return 1
	POND=$(open_block "$S" "$shell" dev.raptorpack.pond) || return 1
	rx block call -b "$POND" resize '{"columns":160,"rows":4}' >/dev/null || return 1
	feed_next 1 true pond_members || return 1
	within 100 pond_shows_names || {
		echo "the pond lacks a crab or a name:" >&2
		echo "$screen" >&2
		return 1
	}
	before=$screen
	within 10 pond_moved "$before" || {
		echo "the crabs did not move within 1 s:" >&2
		echo "$screen" >&2
		return 1
	}
	: >"$N/cli.log"
	click "$S" "$POND" 3 2 || return 1
	wait_cli_log "focus --agent block:1"
}

# Types into $PANE until its shell has said what it is, in $N/restored.
restored_shell_says() {
	[ -s "$N/restored" ] && return
	# shellcheck disable=SC2016 # the restored shell expands them
	rx send -b "$PANE" --submit 'echo "$HOME $ZDOTDIR ${ZSH_VERSION:+zsh} $PATH" >'"'$N/restored'"
	sleep 0.5
	[ -s "$N/restored" ]
}

probe_runs() {
	grep -c . "$N/argv.resume-probe" 2>/dev/null
}

plugin_loads() {
	grep -c "raptorpack: loaded" "$N/server.log"
}

loaded_more_than() {
	[ "$(plugin_loads)" -gt "$1" ]
}

resume_refused() {
	echo "$1; the probe's runs:" >&2
	cat "$N/argv.resume-probe" >&2
	grep "raptorpack: resume" "$N/server.log" >&2
	rx capture -b "$PANE" >&2
	return 1
}

# A pane of an earlier Rex instance gets its command typed once, in its
# folder, while the sidecar keeps drawing, and not after what the user has
# typed at its prompt, here in zsh's vi mode. The first restart only checks that
# a restored shell is the test's zsh, before anything is typed for real. The
# last smoke: the restarts end what ran in the panes.
smoke_fed_resume() {
	restart_server || return 1
	within 20 restored_shell_says
	got=$(cat "$N/restored" 2>/dev/null)
	[ "$got" = "$HOME $HOME zsh $PATH" ] || {
		echo "the restored shell says '$got', want '$HOME $HOME zsh $PATH'" >&2
		return 1
	}

	mkdir -p "$N/work" || return 1
	# shellcheck disable=SC2016 # the probe expands them
	printf '#!/bin/sh\necho "$* $(pwd)" >>%s\n' "'$N/argv.resume-probe'" >"$N/bin/resume-probe" &&
		chmod +x "$N/bin/resume-probe" || return 1
	printf '{"version":1,"instance":"instance-earlier","saved_at":1,"panes":[{"session_id":"%s","block_id":"%s","window_id":"%s","label":"","cwd":"%s","kind":"program","command":"%s"}]}\n' \
		"$S" "$PANE" "$window" "$N/work" "$N/bin/resume-probe one" >"$RAPTORPACK_HOME/state/resume.json" || return 1
	echo "bindkey -v" >>"$HOME/.zshrc"
	restart_server || return 1
	rx send -b "$PANE" "'$N/bin/resume-probe' half" >/dev/null || return 1
	deadline=$(($(now_ms) + 15000))
	rx block call -b "$SIDE" resize '{"columns":40,"rows":60}' >/dev/null || return 1
	within 50 knows_window || {
		echo "the restored sidecar found no window" >&2
		return 1
	}
	until [ -s "$N/argv.resume-probe" ]; do
		[ "$(now_ms)" -lt "$deadline" ] || resume_refused "nothing typed within 15 s" || return 1
		timing_fed_redraw one_agent >/dev/null || return 1
	done
	[ "$(cat "$N/argv.resume-probe")" = "one $N/work" ] || resume_refused "want one run 'one $N/work'" || return 1
	instance=$(rx server status --json | sed -n 's/.*"instance_id": *"\([^"]*\)".*/\1/p')
	done_by=$(cat "$RAPTORPACK_HOME/state/resume.done")
	[ -n "$instance" ] && [ "$done_by" = "$instance" ] || {
		echo "resume.done has '$done_by', want '$instance'" >&2
		return 1
	}

	loads=$(plugin_loads)
	rx config reload >/dev/null || return 1
	# A reload leaves the running plugin alone, so end it too: Rex starts it
	# again.
	plugin=$(pgrep -P "$PID" -f lua-plugin) && kill -9 "$plugin" || return 1
	within 50 loaded_more_than "$loads" || {
		echo "Rex did not start the plugin again" >&2
		return 1
	}
	# A second typing would come about 7 s after the load.
	sleep 10
	[ "$(probe_runs)" = 1 ] || resume_refused "the plugin typed again after a reload and a restart"
}

# In shell $1, set up with $2, half-types a line, moves the cursor with each of
# the keys after them (Lua strings) and types a command after resume's keys. Only
# those commands may run.
clears_prompt() {
	typed_in=$1 setup=$2
	shift 2
	rm -f "$N/keys.out"
	k=$(rx new keys --shell=none -- "$typed_in" -i) && b=$(focused_block "$k") || return 1
	for move; do
		rx "do" -s "$k" -e "
$(grep '^M.CLEAR = ' "$ROOT/lua/raptorpack/resume.lua" | sed 's/^M.CLEAR/local clear/')
rex.call('session.attach', { session_id = '$k' })
for _, data in ipairs({ '$setup\r', 'echo foo bar baz; echo half >>$N/keys.out', $move, clear .. 'echo typed >>$N/keys.out\r' }) do
	rex.sleep(0.5)
	local _, err = rex.block.call('com.superlogical.terminal', 'write', { session_id = '$k', block_id = '$b', data = data })
	if err then error(err) end
end
rex.sleep(0.5)" >/dev/null || return 1
	done
	rx kill "$k" >/dev/null
	[ "$(sort "$N/keys.out" | uniq -c | tr -s ' ')" = " $# typed" ] || {
		echo "$typed_in with '$setup' ran, for $# commands:" >&2
		cat "$N/keys.out" >&2
		return 1
	}
}

# The cursor at the end, the start and in the middle, and in vi mode the last two
# in both insert and command mode.
smoke_resume_clears_prompt() {
	for each_shell in /bin/zsh /bin/bash; do
		clears_prompt $each_shell "set -o emacs" "''" "'\1'" "'\1\6\6\6\6\6\6\6\6'" || return 1
		clears_prompt $each_shell "set -o vi" "''" "'\x1b0'" "'\x1b0ww'" "'\x1b0i'" "'\x1b0wwi'" || return 1
	done
}

check smoke_isolated
check smoke_plugin_loaded
check smoke_load_ensures
check runner_fails_on_lua_error
run_lua "$ROOT"/lua/raptorpack/test_*.lua
check smoke_actions
check smoke_actions_defined_once
check smoke_fed_opens
check smoke_fed_draws_golden
check smoke_box_goldens
check smoke_fed_draws_boxes
check smoke_fed_folds_gate
check smoke_fed_browses
check smoke_fed_settings
check smoke_rebound_key
check timing_fed_redraw big
check smoke_fed_chat
check smoke_fed_held
check timing_fed_redraw chat_talk
check smoke_fed_hub
check timing_fed_redraw hub_runs
check smoke_fed_routines
check smoke_fed_help
check smoke_routine_form
check smoke_question_form
check smoke_fed_click_focuses
check smoke_fed_failure_toasts
check smoke_fed_unknown_schema
check smoke_fed_link_down
check smoke_fed_frozen
check smoke_tab_goldens
check smoke_fed_changes_tab
check smoke_fed_tasks_tab
check smoke_fed_prompts_tab
check smoke_fed_tabs_off
check smoke_fed_dashboard
check timing_fed_redraw "$DASH" dashboard
check smoke_fed_pond
check smoke_resume_clears_prompt
check smoke_fed_resume
summary
