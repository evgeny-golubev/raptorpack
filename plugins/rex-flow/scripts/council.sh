#!/bin/sh
# Runs the external agents of a council; the files in <dir> are the channel:
#   council.sh start <dir> <use_hub> <agent>...
#   council.sh send <dir> <N> [agent...]
#   council.sh wait <dir> <N>
#   council.sh stop <dir> [agent...]
# agent: agy|codex|claude|pi|opencode; use_hub: auto|on|off. A use_hub still
# reading ${user_config.…} (option never set) means auto. Each started agent
# gets a line in <dir>/runs: "<agent> hub <run id>" or "<agent> cli <pid>".
# wait prints "<agent> done|died|timeout" per agent; COUNCIL_POLL (default 5)
# and COUNCIL_TIMEOUT (default 600) are in seconds.
# Exit: 0 ok (start: at least one agent started; wait: all done), 1 usage or
# unknown agent, 2 no agent started (start) or a send failed, 4 an agent died
# or timed out (wait), 130 wait stopped by INT or TERM. Reasons on stderr.
# shellcheck disable=SC1010,SC2016
set -u

# COUNCIL_JQ overrides the jq lookup, so tests can run without jq.
if [ "${COUNCIL_JQ+set}" = set ]; then
	JQ=$COUNCIL_JQ
else
	JQ=/usr/bin/jq
	[ -x "$JQ" ] || JQ=$(command -v jq) || JQ=
fi
USAGE='usage: council.sh start <dir> <use_hub> <agent>... | send <dir> <N> [agent...] | wait <dir> <N> | stop <dir> [agent...]'

fail() {
	printf 'council: %s\n' "$1" >&2
	exit "$2"
}

warn() {
	printf 'council: %s\n' "$1" >&2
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

# The parent goes first so a CLI round's wrapper can't move a killed run's
# partial output into its answer file.
kill_tree() {
	children=$(pgrep -P "$1" 2>/dev/null)
	kill "$1" 2>/dev/null
	for child in $children; do
		kill_tree "$child"
	done
}

known_agent() {
	case $1 in agy | codex | claude | pi | opencode) return 0 ;; esac
	return 1
}

round_line() {
	printf 'You are %s in a council. Read %s/round-%s.md and follow it. Write your answer to %s/%s-r%s.md.' \
		"$1" "$DIR" "$2" "$DIR" "$1" "$2"
}

# Starts round <N> of <agent> as a one-off CLI run in the background; sets PID.
# The wrapper keeps the agent's printed answer when it wrote no finished file.
cli_round() {
	line=$(round_line "$1" "$2")
	base="$DIR/$1-r$2"
	case $1 in
	agy) set -- agy -p "$line" ;;
	codex) set -- codex exec "$line" ;;
	claude) set -- claude -p "$line" ;;
	pi) set -- pi -p "$line" ;;
	opencode) set -- opencode run "$line" ;;
	esac
	sh -c '
		md=$1.md out=$1.out
		shift
		"$@" </dev/null >"$out" 2>"${md%.md}.err"
		last=$(sed "/^[[:space:]]*\$/d" "$md" 2>/dev/null | tail -n 1)
		case $last in "STATUS: DONE" | "STATUS: AGREE" | "STATUS: OPEN"*) ;; *) [ -s "$out" ] && mv "$out" "$md" ;; esac
	' council-round "$base" "$@" </dev/null >/dev/null 2>&1 &
	PID=$!
}

start_cli() {
	if ! command -v "$1" >/dev/null 2>&1; then
		warn "$1 is not installed"
		return 1
	fi
	cli_round "$1" 1
	printf '%s cli %s\n' "$1" "$PID" >>"$DIR/runs"
}

hub_available() {
	[ -n "${REX_BLOCK:-}" ] && [ -n "$JQ" ] && command -v rex >/dev/null 2>&1 &&
		rex do hub_status </dev/null >/dev/null 2>&1
}

# Sets REASON when the Hub run does not start.
start_hub() {
	REASON=
	if ! command -v rex >/dev/null 2>&1; then
		REASON="rex is not installed"
		return 1
	fi
	if [ -z "$JQ" ]; then
		REASON="jq is not installed"
		return 1
	fi
	if ! rex do hub_run agent="$1" mode=interactive cwd="$PWD" task="$(round_line "$1" 1)" \
		</dev/null >"$DIR/.hub-run" 2>"$DIR/.hub-run.err"; then
		REASON=$(with_last "hub_run of $1 failed" "$DIR/.hub-run.err")
		rm -f "$DIR/.hub-run" "$DIR/.hub-run.err"
		return 1
	fi
	id=$("$JQ" -r '.id // empty' "$DIR/.hub-run" 2>/dev/null)
	rm -f "$DIR/.hub-run" "$DIR/.hub-run.err"
	if [ -z "$id" ]; then
		REASON="hub_run of $1 returned no run id"
		return 1
	fi
	printf '%s hub %s\n' "$1" "$id" >>"$DIR/runs"
}

set_dir() {
	[ -d "$1" ] || fail "no such folder: $1" 1
	DIR=$(cd "$1" && pwd)
}

# Agents named on the command line must be in runs.
check_named() {
	for a in "$@"; do
		awk -v a="$a" '$1 == a { found = 1 } END { exit !found }' "$DIR/runs" ||
			fail "unknown agent '$a': not in $DIR/runs" 1
	done
}

selected() {
	[ $# -eq 1 ] && return 0
	a=$1
	shift
	for name in "$@"; do
		[ "$name" = "$a" ] && return 0
	done
	return 1
}

cmd_start() {
	[ $# -ge 3 ] || fail "$USAGE" 1
	set_dir "$1"
	use_hub=$2
	shift 2
	case $use_hub in '${user_config.'*) use_hub=auto ;; esac
	case $use_hub in auto | on | off) ;; *) fail "use_hub must be auto, on or off, got '$use_hub'" 1 ;; esac
	for a in "$@"; do
		known_agent "$a" || fail "unknown agent '$a'" 1
	done
	if [ -e "$DIR/runs" ] || ls "$DIR"/*-r*.md >/dev/null 2>&1; then
		fail "$DIR was already used by a council; make a fresh folder" 1
	fi
	hub=false
	case $use_hub in
	on) hub=true ;;
	auto) hub_available && hub=true ;;
	esac
	started=0
	for a in "$@"; do
		if [ "$hub" = true ]; then
			if start_hub "$a"; then
				started=$((started + 1))
				continue
			fi
			if [ "$use_hub" = on ]; then
				warn "$REASON"
				continue
			fi
			warn "$REASON; running the $a CLI instead"
		fi
		start_cli "$a" && started=$((started + 1))
	done
	[ "$started" -gt 0 ] || fail "no agent started" 2
}

cmd_send() {
	[ $# -ge 2 ] || fail "$USAGE" 1
	set_dir "$1"
	n=$2
	shift 2
	case $n in '' | *[!0-9]*) fail "round must be a number, got '$n'" 1 ;; esac
	[ -f "$DIR/runs" ] || fail "no runs in $DIR; run start first" 1
	check_named "$@"
	rc=0
	: >"$DIR/runs.new"
	while read -r a kind id; do
		if selected "$a" "$@"; then
			case $kind in
			hub)
				if ! rex do hub_send id="$id" message="$(round_line "$a" "$n")" \
					</dev/null >/dev/null 2>"$DIR/.hub-send.err"; then
					warn "$(with_last "hub_send to $a failed" "$DIR/.hub-send.err")"
					rc=2
				fi
				rm -f "$DIR/.hub-send.err"
				;;
			cli)
				kill_tree "$id"
				cli_round "$a" "$n"
				id=$PID
				;;
			esac
		fi
		printf '%s %s %s\n' "$a" "$kind" "$id" >>"$DIR/runs.new"
	done <"$DIR/runs"
	mv "$DIR/runs.new" "$DIR/runs"
	exit "$rc"
}

# finished <file> <N>: the file ends with the status line of round N.
finished() {
	line=$(last_line "$1")
	if [ "$2" -eq 1 ]; then
		[ "$line" = "STATUS: DONE" ]
	else
		case $line in "STATUS: AGREE" | "STATUS: OPEN"*) return 0 ;; esac
		return 1
	fi
}

# A failed or unreadable hub_status counts as running: a lost poll is not a death.
run_alive() {
	case $2 in
	hub)
		[ -n "$JQ" ] || return 0
		status=$(rex do hub_status id="$3" </dev/null 2>/dev/null | "$JQ" -r '.status // empty' 2>/dev/null)
		case $status in done | failed | stopped | timeout) return 1 ;; esac
		return 0
		;;
	cli) kill -0 "$3" 2>/dev/null ;;
	esac
}

# Sets STATE to done, died or waiting. The answer is checked again after a
# death, since a CLI round's wrapper moves its .out into place as it ends.
agent_state() {
	md="$DIR/$1-r$N.md"
	if finished "$md" "$N"; then
		STATE=done
	elif run_alive "$@"; then
		STATE=waiting
	elif finished "$md" "$N"; then
		STATE=done
	else
		STATE=died
	fi
}

cmd_wait() {
	[ $# -eq 2 ] || fail "$USAGE" 1
	set_dir "$1"
	N=$2
	case $N in '' | *[!0-9]*) fail "round must be a number, got '$N'" 1 ;; esac
	[ -f "$DIR/runs" ] || fail "no runs in $DIR; run start first" 1
	SLEEP_PID=
	trap '[ -n "$SLEEP_PID" ] && kill "$SLEEP_PID" 2>/dev/null; cmd_stop "$DIR"; exit 130' INT TERM
	deadline=$(($(date +%s) + ${COUNCIL_TIMEOUT:-600}))
	while :; do
		report=
		pending=false
		while read -r a kind id; do
			agent_state "$a" "$kind" "$id"
			[ "$STATE" = waiting ] && pending=true
			report="$report$a $STATE
"
		done <"$DIR/runs"
		[ "$pending" = false ] && break
		[ "$(date +%s)" -ge "$deadline" ] && break
		# A background sleep lets the INT/TERM trap run without waiting it out.
		sleep "${COUNCIL_POLL:-5}" &
		SLEEP_PID=$!
		wait "$SLEEP_PID"
		SLEEP_PID=
	done
	trap - INT TERM
	printf '%s' "$report" | sed 's/ waiting$/ timeout/'
	case $report in *" died
"* | *" waiting
"*) exit 4 ;; esac
	exit 0
}

cmd_stop() {
	[ $# -ge 1 ] || fail "$USAGE" 1
	set_dir "$1"
	shift
	[ -f "$DIR/runs" ] || exit 0
	check_named "$@"
	: >"$DIR/runs.new"
	while read -r a kind id; do
		if selected "$a" "$@"; then
			case $kind in
			hub) rex do hub_stop id="$id" </dev/null >/dev/null 2>&1 ;;
			cli) kill_tree "$id" ;;
			esac
		else
			printf '%s %s %s\n' "$a" "$kind" "$id" >>"$DIR/runs.new"
		fi
	done <"$DIR/runs"
	mv "$DIR/runs.new" "$DIR/runs"
}

cmd=${1:-}
[ $# -gt 0 ] && shift
case $cmd in
start) cmd_start "$@" ;;
send) cmd_send "$@" ;;
wait) cmd_wait "$@" ;;
stop) cmd_stop "$@" ;;
*) fail "$USAGE" 1 ;;
esac
