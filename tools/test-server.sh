#!/bin/sh
# shellcheck disable=SC2329 # the checks run through check
# Runs lua/raptorpack/test_*.lua, assets/rex/test.lua and the smoke checks
# against a throwaway Rex Server with its own HOME, never the user's server.
# shellcheck source=tools/testlib.sh
. "$(dirname "$0")/testlib.sh"

require_rex_1_1
# A stub CLI in place of the real binary: the plugin's calls land in
# $N/cli.log, and no daemon starts; it fails while $N/cli.fail exists. The
# plugin finds it through snap/bin, as the daemon writes it, never on the
# login PATH, which may hold a real raptorpack.
printf '#!/bin/sh\necho "$*" >>"%s/cli.log"\n[ ! -e "%s/cli.fail" ]\n' "$N" "$N" >"$N/bin/raptorpack"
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

# The fed smoke: a sidecar drawing the snapshot files this script writes in
# place of the daemon. SIDE is the sidecar, FEED its window's file path
# without the extension, SEQ the last seq written.
SIDE='' FEED='' SEQ=''

# Writes testdata/snap/$4.json (one_agent by default) as the window's
# snapshot with seq $1, schema $2 and rex_link $3, and a fresh heartbeat, as
# the daemon does: temp file and rename, the .json before the .seq.
feed() {
	hb=$(now_ms)
	sed -e "s/\"seq\":[0-9]*/\"seq\":$1/" -e "s/\"heartbeat\":[0-9]*/\"heartbeat\":$hb/" \
		-e "s/\"schema\":1/\"schema\":$2/" -e "s/\"rex_link\":true/\"rex_link\":$3/" \
		"$ROOT/testdata/snap/${4:-one_agent}.json" >"$FEED.json.tmp" &&
		mv "$FEED.json.tmp" "$FEED.json" &&
		printf '%s %s\n' "$1" "$hb" >"$FEED.seq.tmp" &&
		mv "$FEED.seq.tmp" "$FEED.seq"
}

# Feeds the next seq with schema $1, rex_link $2 and fixture $3.
feed_next() {
	SEQ=$((SEQ + 1))
	feed "$SEQ" "$1" "$2" "${3:-}"
}

# Sets window to the sidecar's, if it knows it.
knows_window() {
	window=$(sidecar_state "$SIDE" window) && [ -n "$window" ]
}

# Opens the sidecar at 40 columns, tall enough for claude_session's screen,
# and waits until it knows its window.
smoke_fed_opens() {
	shell=$(focused_block "$S") || return 1
	SIDE=$(open_sidecar "$S" "$shell") || return 1
	rx block call -b "$SIDE" resize '{"columns":40,"rows":60}' >/dev/null || return 1
	within 100 knows_window || {
		echo "the sidecar found no window: $(rx block call -b "$SIDE" state '{}')" >&2
		return 1
	}
	FEED=$SNAP/$(printf '%s' "$window" | sed 's/[^A-Za-z0-9._-]/_/g')
	SEQ=$(now_ms)
}

# The sidecar's screen, without trailing blanks, as long as the golden.
screen_matches() {
	want=$(sed 's/[[:space:]]*$//' "$1")
	lines=$(printf '%s\n' "$want" | awk 'END { print NR }')
	[ "$(rx capture -b "$SIDE" | sed 's/[[:space:]]*$//' | head -n "$lines")" = "$want" ]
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
	for box in main gate plan agents open receipt log settings; do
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

# A new seq of big.json is drawn within 400 ms, the worst of 5 runs.
timing_fed_redraw() {
	worst=0
	for _ in 1 2 3 4 5; do
		t0=$(now_ms)
		feed_next 1 true big || return 1
		until [ "$(sidecar_state "$SIDE" drawn_seq)" = "$SEQ" ]; do
			if [ $(($(now_ms) - t0)) -ge 2000 ]; then
				echo "seq $SEQ not drawn: $(rx block call -b "$SIDE" state '{}')" >&2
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

check smoke_isolated
check smoke_plugin_loaded
check smoke_load_ensures
check runner_fails_on_lua_error
run_lua "$ROOT"/lua/raptorpack/test_*.lua "$ROOT/assets/rex/test.lua"
check smoke_fed_opens
check smoke_fed_draws_golden
check smoke_box_goldens
check smoke_fed_draws_boxes
check smoke_fed_folds_gate
check smoke_fed_browses
check smoke_fed_settings
check timing_fed_redraw
check smoke_fed_click_focuses
check smoke_fed_failure_toasts
check smoke_fed_unknown_schema
check smoke_fed_link_down
check smoke_fed_frozen
summary
