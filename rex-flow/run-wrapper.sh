#!/usr/bin/env bash
# Runs a delegated agent inside a Rex Hub floating layer:
#   run-wrapper.sh STATE_DIR RUN_ID MODE WORK_DIR TIMEOUT LABEL [--claude-stream] -- AGENT ARGS...
# A oneshot run's answer (its stdout) is saved as <id>.md and its stderr as
# <id>.err; both still show in the float. With --claude-stream the agent's
# stdout is claude's event stream: claude-stream.lua shows it as text and saves
# only the answer. A oneshot run still going after TIMEOUT seconds (0 for none)
# is ended as "timeout". When the agent ends, "<status> <exit code> <finished
# epoch>" is recorded once in <id>.exit. The run's <id>.json belongs to init.lua
# and the watcher; core.load_run merges the two, so neither side can overwrite
# the other's update. While a oneshot agent runs, an OSC 7501 child record
# (id=hub) labelled LABEL shows the run's status; any run reports how it ended
# there. On the way out `rex do hub_status` tells the Hub the run has ended.
set -uo pipefail

STATE_DIR="$1"
RUN_ID="$2"
MODE="$3"
WORK_DIR="$4"
TIMEOUT="$5"
LABEL="$6"
shift 6
STREAM=
if [ "${1:-}" = "--claude-stream" ]; then
	STREAM=1
	shift
fi
if [ "${1:-}" = "--" ]; then
	shift
fi

EXIT_FILE="$STATE_DIR/$RUN_ID.exit"
OUT_FILE="$STATE_DIR/$RUN_ID.md"
ERR_FILE="$STATE_DIR/$RUN_ID.err"

mkdir -p "$STATE_DIR"

# Rex must never resume a Hub agent outside the Hub.
unset OSC7577_TOKEN

HERE=$(cd "$(dirname "$0")" && pwd)

# Shows the agent's output and saves the answer.
save_output() {
	if [ -n "$STREAM" ]; then
		rex --autostart=false "do" "$HERE/claude-stream.lua" "out=$OUT_FILE"
	else
		tee "$OUT_FILE"
	fi
}

LABEL_B64=$(printf '%s' "$LABEL" | base64 | tr -d '\n')

# The first record wins: noclobber makes creating the file the one atomic step.
record() {
	(set -C; printf '%s %s %s\n' "$1" "$2" "$(date +%s)" > "$EXIT_FILE") 2>/dev/null
}

# Reports the run's status to the terminal, never into the saved output. The
# subshell keeps a failed write (even SIGPIPE) from touching the run.
status() {
	(printf '\033]7501;state=%s:id=hub:app=rex-hub:msg=%s\007' "$1" "$LABEL_B64") 2>/dev/null
}

# Tells the Hub the run has ended, so nobody has to poll for it. It runs as
# the float closes or Rex quits, so it must not start a server again or hang
# on one that's going away: no autostart, and at most 5 seconds.
poke_hub() {
	rex --autostart=false "do" hub_status "id=$RUN_ID" </dev/null >/dev/null 2>&1 &
	local poke=$! timer
	{ sleep 5; kill "$poke"; } </dev/null >/dev/null 2>&1 &
	timer=$!
	wait "$poke"
	kill "$timer" 2>/dev/null
}

finish() {
	stop_watchdog
	WATCHDOG=
	# A watchdog past its TERM guard may have claimed the run as timed out.
	if record "$2" "$3"; then
		status "$1"
	fi
	poke_hub
	exit "$3"
}

WATCHDOG=
# shellcheck disable=SC2329 # run by the EXIT trap
stop_watchdog() {
	[ -n "$WATCHDOG" ] && kill "$WATCHDOG" 2>/dev/null
}
trap stop_watchdog EXIT

# Closing the float hangs up the terminal, and Ctrl-C interrupts a oneshot
# run: record the run as stopped, once.
# shellcheck disable=SC2329 # run by the signal traps
on_signal() {
	trap - HUP TERM INT
	record stopped "$1"
	poke_hub
	exit "$1"
}
trap 'on_signal 129' HUP
trap 'on_signal 143' TERM
trap 'on_signal 130' INT

if ! cd "$WORK_DIR"; then
	finish error failed 1
fi

# Ends the whole run (agent, tee and this script) once TIMEOUT has passed. It
# shares the process group it ends, so it ignores TERM while doing so.
watchdog() {
	local group="$1" sleeper=
	trap 'kill "${sleeper:-}" 2>/dev/null; exit 0' TERM HUP INT
	trap - EXIT
	sleep "$TIMEOUT" >/dev/null &
	sleeper=$!
	wait "$sleeper" || exit 0
	trap '' TERM
	# A run that has already ended keeps its own record and its process group.
	record timeout 124 || exit 0
	status error
	kill -TERM -- "-$group" 2>/dev/null
	sleep 2
	kill -KILL -- "-$group" 2>/dev/null
}

if [ "$MODE" = "oneshot" ]; then
	if [ "$TIMEOUT" -gt 0 ] 2>/dev/null; then
		group=$(ps -o pgid= -p $$ | tr -d ' ')
		watchdog "$group" </dev/null 2>/dev/null &
		WATCHDOG=$!
	fi
fi
# The agent runs as a job this script waits for: Rex sends a closed float's
# terminal SIGHUP and SIGKILL a second later, and bash runs the HUP trap only
# once a foreground command returns, which an agent may take longer than that
# to do; `wait` returns at once. Without job control the job keeps the
# terminal: it stays in the foreground group, and <&0 keeps the terminal as
# its input instead of /dev/null.
if [ "$MODE" = "oneshot" ]; then
	# An interactive agent reports its own state; a "working" here would
	# outlast every turn.
	status working
	(
		# bash 3.2 can't wait for a process substitution, so its tee removes
		# a marker when it ends, and the run isn't recorded before that.
		: >"$ERR_FILE.busy"
		"$@" 2> >(tee "$ERR_FILE" >&2; rm -f "$ERR_FILE.busy") | save_output
		codes=("${PIPESTATUS[@]}")
		for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
			[ -e "$ERR_FILE.busy" ] || break
			sleep 0.1
		done
		rm -f "$ERR_FILE.busy"
		# A save_output that couldn't save the answer fails the run; one killed
		# by SIGPIPE (141) only lost the terminal, as a closed float does.
		if [ "${codes[0]}" -eq 0 ] && [ "${codes[1]}" -ne 0 ] && [ "${codes[1]}" -ne 141 ]; then
			exit "${codes[1]}"
		fi
		exit "${codes[0]}"
	) <&0 &
else
	"$@" <&0 &
fi
wait $!
code=$?

if [ "$code" -eq 0 ]; then
	finish "done" "done" 0
fi
finish error failed "$code"
