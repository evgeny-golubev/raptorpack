#!/bin/sh
# Runs one external review and prints the agent's findings:
#   review-with.sh <agent> <use_hub> <prompt-file>
# agent: agy|codex|claude|pi|opencode|grok; use_hub: auto|on|off. An argument
# still reading ${user_config.…} (option never set) means agy or auto, and
# cursor, from the settings of an older version, means grok.
# Exit: 0 review printed, 1 usage, 2 agent missing or unknown, 3 Hub failed
# (use_hub=on), 4 timeout, 5 agent failed, or empty or invalid output.
# Reason on stderr. REVIEW_TIMEOUT covers the Hub run and the CLI run each,
# so auto with a late Hub failure can take up to twice as long. Hub is
# RaptorPack's, and auto uses it only inside Rex.
# shellcheck disable=SC1010,SC2016,SC2329
set -u

AGENT=${1:-}
USE_HUB=${2:-}
PROMPT_FILE=${3:-}
case $AGENT in '${user_config.'*) AGENT=agy ;; cursor) AGENT=grok ;; esac
case $USE_HUB in '${user_config.'*) USE_HUB=auto ;; esac
TIMEOUT=${REVIEW_TIMEOUT:-900}
JQ=/usr/bin/jq
[ -x "$JQ" ] || JQ=$(command -v jq) || JQ=

WORK=$(mktemp -d) || exit 1
HUB_ID=
HUB_STARTING=
CLI_PID=
WAIT_PID=
REASON=

fail() {
	printf 'review-with: %s\n' "$1" >&2
	exit "$2"
}

last_line() {
	[ -f "$1" ] && sed '/^[[:space:]]*$/d' "$1" | tail -n 1
}

with_last() {
	line=$(last_line "$2")
	if [ -n "$line" ]; then
		printf '%s: %s' "$1" "$line"
	else
		printf '%s' "$1"
	fi
}

hub_stop() {
	# An interrupt during hub run is handled once it returns, before its ID is read.
	[ -z "$HUB_ID" ] && [ -n "$HUB_STARTING" ] && HUB_ID=$("$JQ" -r '.id // empty' "$WORK/run" 2>/dev/null)
	[ -n "$HUB_ID" ] && raptorpack hub stop "$HUB_ID" >/dev/null 2>&1
	HUB_ID=
}

tree_pids() {
	for child in $(pgrep -P "$1" 2>/dev/null); do
		tree_pids "$child"
	done
	echo "$1"
}

# A zombie counts as gone: it can't be killed and goes once reaped.
pid_alive() {
	case $(ps -o stat= -p "$1" 2>/dev/null) in '' | *Z*) return 1 ;; esac
}

# TERM the tree, children first, then KILL what still lives after about 2 s.
kill_tree() {
	pids=$(tree_pids "$1")
	for p in $pids; do kill "$p" 2>/dev/null; done
	polls=0
	while [ "$polls" -lt 20 ]; do
		left=
		for p in $pids; do pid_alive "$p" && left="$left $p"; done
		[ -n "$left" ] || return 0
		pids=$left
		sleep 0.1
		polls=$((polls + 1))
	done
	for p in $pids; do kill -KILL "$p" 2>/dev/null; done
}

cleanup() {
	[ -n "$WAIT_PID" ] && kill "$WAIT_PID" 2>/dev/null
	[ -n "$CLI_PID" ] && kill_tree "$CLI_PID"
	rm -rf "$WORK"
}

trap cleanup EXIT
trap 'hub_stop; cleanup; trap - EXIT; exit 130' INT TERM HUP

[ $# -eq 3 ] || fail "usage: review-with.sh <agent> <use_hub> <prompt-file>" 1
[ -r "$PROMPT_FILE" ] || fail "cannot read prompt file $PROMPT_FILE" 1
case $USE_HUB in auto | on | off) ;; *) fail "use_hub must be auto, on or off, got '$USE_HUB'" 1 ;; esac
case $AGENT in agy | codex | claude | pi | opencode | grok) ;; *) fail "unknown agent '$AGENT'" 2 ;; esac
case $TIMEOUT in '' | *[!0-9]* | 0*) fail "REVIEW_TIMEOUT must be whole seconds, got '$TIMEOUT'" 1 ;; esac

valid_review() {
	[ -s "$1" ] && grep -Eq 'CRITICAL|MAJOR|MINOR|NO ISSUES FOUND' "$1"
}

print_review() {
	if valid_review "$1"; then
		cat "$1"
		exit 0
	fi
	if [ -s "$1" ]; then
		fail "$(with_last "$AGENT gave no findings and no NO ISSUES FOUND" "$2")" 5
	fi
	fail "$(with_last "$AGENT gave empty output" "$2")" 5
}

run_cli() {
	command -v "$AGENT" >/dev/null 2>&1 || fail "$AGENT is not installed" 2
	prompt=$(cat "$PROMPT_FILE")
	case $AGENT in
	agy) set -- agy -p "$prompt" ;;
	codex) set -- codex exec "$prompt" ;;
	claude) set -- claude -p "$prompt" ;;
	pi) set -- pi -p "$prompt" ;;
	opencode) set -- opencode run "$prompt" ;;
	grok) set -- grok --sandbox read-only -p "$prompt" ;;
	esac
	"$@" </dev/null >"$WORK/out" 2>"$WORK/err" &
	CLI_PID=$!
	elapsed=0
	while kill -0 "$CLI_PID" 2>/dev/null; do
		if [ "$elapsed" -ge "$TIMEOUT" ]; then
			kill_tree "$CLI_PID"
			CLI_PID=
			fail "$(with_last "$AGENT timed out after ${TIMEOUT}s" "$WORK/err")" 4
		fi
		sleep 1
		elapsed=$((elapsed + 1))
	done
	wait "$CLI_PID"
	rc=$?
	CLI_PID=
	if [ "$rc" -ne 0 ] && ! valid_review "$WORK/out"; then
		fail "$(with_last "$AGENT exited with $rc" "$WORK/err")" 5
	fi
	print_review "$WORK/out" "$WORK/err"
}

hub_available() {
	[ -n "${REX_BLOCK:-}" ] && command -v raptorpack >/dev/null 2>&1 &&
		raptorpack hub status >/dev/null 2>&1
}

# Exits on a review or a timeout; otherwise sets REASON for the failure.
run_hub() {
	if [ -z "$JQ" ]; then
		REASON="jq is not installed"
		return
	fi
	# Only Grok needs --readonly; other agents' oneshots are read-only already.
	set --
	[ "$AGENT" = grok ] && set -- --readonly
	# Started without --wait, so that an interrupt can stop it by its ID.
	HUB_STARTING=1
	raptorpack hub run --json --report=false --cwd "$PWD" --timeout "$TIMEOUT" "$@" "$AGENT" - \
		<"$PROMPT_FILE" >"$WORK/run" 2>"$WORK/run.err"
	run_rc=$?
	HUB_ID=$("$JQ" -r '.id // empty' "$WORK/run" 2>/dev/null)
	HUB_STARTING=
	if [ -z "$HUB_ID" ]; then
		if [ "$run_rc" -ne 0 ]; then
			REASON=$(with_last "hub run failed" "$WORK/run.err")
		else
			REASON="hub run returned no run id"
		fi
		return
	fi
	# hub read exits 0 when done, 3 when the run ended early or waits for the
	# user, 4 when the time is up and 1 when it failed. The 10 s margin lets Hub
	# end a late run as timeout first.
	raptorpack hub read "$HUB_ID" --wait "$((TIMEOUT + 10))" --json \
		>"$WORK/read" 2>"$WORK/read.err" &
	WAIT_PID=$!
	wait "$WAIT_PID"
	wait_rc=$?
	WAIT_PID=
	status=$("$JQ" -r '.status // empty' "$WORK/read" 2>/dev/null)
	case $status in
	done | failed | stopped | timeout) ;;
	running)
		hub_stop
		[ "$wait_rc" -eq 4 ] || { REASON="Hub run of $AGENT waits for the user, stopped it"; return; }
		fail "Hub run of $AGENT still running after ${TIMEOUT}s, stopped it" 4
		;;
	*)
		REASON=$(with_last "hub read failed" "$WORK/read.err")
		hub_stop
		return
		;;
	esac
	id=$HUB_ID
	HUB_ID=
	case $status in
	# hub read gives only the answer's end, so the whole saved answer is read.
	done) print_review "$("$JQ" -r '.result_file // empty' "$WORK/read" 2>/dev/null)" /dev/null ;;
	timeout) fail "Hub run $id of $AGENT timed out after ${TIMEOUT}s" 4 ;;
	esac
	"$JQ" -r '.output // empty' "$WORK/read" >"$WORK/hub-out" 2>/dev/null
	REASON=$(with_last "Hub run $id $status" "$WORK/hub-out")
}

if [ "$USE_HUB" = on ]; then
	command -v raptorpack >/dev/null 2>&1 || fail "use_hub=on but RaptorPack is not installed" 3
	run_hub
	fail "$REASON" 3
fi

if [ "$USE_HUB" = auto ] && hub_available; then
	run_hub
	printf 'review-with: %s; running the %s CLI instead\n' "$REASON" "$AGENT" >&2
fi

run_cli
