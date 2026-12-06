#!/bin/sh
# Runs the external agents of a council; the files in <dir> are the channel:
#   council.sh start <dir> <use_hub> <agent>...
#   council.sh send <dir> <N> [agent...]
#   council.sh wait <dir> <N>
#   council.sh stop <dir> [agent...]
# agent: agy|codex|claude|pi|opencode|cursor; use_hub: auto|on|off. A use_hub still
# reading ${user_config.…} (option never set) means auto. Each started agent
# gets a line in <dir>/runs: "<agent> hub <run id>" or "<agent> cli <pid>".
# A Hub agent whose hub_stop failed becomes "<agent> hub-stopping <run id>":
# send and wait skip it (and fail when no other agent is left, or send names
# it), and a later stop tries it again.
# wait prints "<agent> done|died|timeout" per agent; COUNCIL_POLL (default 5)
# and COUNCIL_TIMEOUT (default 600) are in seconds. As soon as a Hub agent
# waits for the user (OSC 7501 blocked), wait ends early and prints
# "<agent> blocked [<kind>]" for it and "done|died|waiting" for the others;
# a later wait of the round reports that agent again only after it unblocked.
# Exit: 0 ok (start: at least one agent started; wait: all done), 1 usage,
# unknown agent or only agents being stopped (send, wait), 2 no agent started or <dir> not writable (start), a send
# failed (send), a hub_stop failed and that agent stays listed (stop), or runs
# could not be updated (send, stop), 4 an agent died or timed
# out (wait), 5 an agent is blocked (wait), 130 wait stopped by INT, TERM or
# HUP. Reasons on stderr.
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

warn() {
	printf 'council: %s\n' "$1" >&2
}

fail() {
	warn "$1"
	exit "$2"
}

# Trailing spaces and CRs don't count, so a CRLF answer still ends with its status.
last_line() {
	[ -f "$1" ] && sed 's/[[:space:]]*$//; /^$/d' "$1" | tail -n 1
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

# kill_round <agent> <pid>: kills the pid's tree only while it is still this
# council's wrapper for the agent, so a reused pid is left alone.
kill_round() {
	ps -ww -o command= -p "$2" 2>/dev/null | grep -qF "council-round $DIR/$1-r" &&
		kill_tree "$2"
}

known_agent() {
	case $1 in agy | codex | claude | pi | opencode | cursor) return 0 ;; esac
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
	round=$2
	# A nudged run may still be flushing into the old files as it dies.
	rm -f "$base.out" "$base.err"
	case $1 in
	agy) set -- agy -p "$line" ;;
	codex) set -- codex exec "$line" ;;
	claude) set -- claude -p "$line" ;;
	pi) set -- pi -p "$line" ;;
	opencode) set -- opencode run "$line" ;;
	cursor) set -- cursor-agent -p --trust --mode ask "$line" ;;
	esac
	# An unfinished written answer only gives way to a finished printed one,
	# not to a short "written to" note.
	sh -c '
		md=$1.md out=$1.out err=$1.err n=$2 self=$3
		shift 3
		"$@" </dev/null >"$out" 2>"$err"
		ended() { sh "$self" finished "$1" "$n"; }
		ended "$md" || [ ! -s "$out" ] || { [ -s "$md" ] && ! ended "$out"; } ||
			mv "$out" "$md"
	' council-round "$base" "$round" "$0" "$@" </dev/null >/dev/null 2>&1 &
	PID=$!
}

start_cli() {
	bin=$1
	[ "$1" = cursor ] && bin=cursor-agent
	if ! command -v "$bin" >/dev/null 2>&1; then
		warn "$bin is not installed"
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
	DIR=$(cd "$1" 2>/dev/null && pwd) || fail "no such folder: $1" 1
}

# Agents named on the command line must be in runs.
check_named() {
	for a in "$@"; do
		awk -v a="$a" '$1 == a { found = 1 } END { exit !found }' "$DIR/runs" ||
			fail "unknown agent '$a': not in $DIR/runs" 1
	done
}

# Fails when runs lists no agent that send and wait can use.
check_live() {
	awk '$2 != "hub-stopping" { found = 1 } END { exit !found }' "$DIR/runs" ||
		fail "every agent in $DIR/runs is being stopped; run stop again" 1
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
	seen=" "
	for a in "$@"; do
		known_agent "$a" || fail "unknown agent '$a'" 1
		case $seen in *" $a "*) fail "agent '$a' is named twice" 1 ;; esac
		seen="$seen$a "
	done
	if [ -e "$DIR/runs" ] || ls "$DIR"/*-r*.md >/dev/null 2>&1; then
		fail "$DIR was already used by a council; make a fresh folder" 1
	fi
	hub=false
	case $use_hub in
	on) hub=true ;;
	auto) hub_available && hub=true ;;
	esac
	[ -w "$DIR" ] || fail "can't write to $DIR" 2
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
	[ -s "$DIR/runs" ] || fail "no runs in $DIR; run start first" 1
	check_named "$@"
	check_live
	for a in "$@"; do
		awk -v a="$a" '$1 == a && $2 == "hub-stopping" { found = 1 } END { exit !found }' "$DIR/runs" &&
			fail "$a is being stopped; run stop again" 1
	done
	rc=0
	printf '' >"$DIR/runs.new" || fail "can't write $DIR/runs.new" 2
	kept=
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
				kill_round "$a" "$id"
				cli_round "$a" "$n"
				id=$PID
				;;
			esac
		fi
		kept="$kept$a $kind $id
"
	done <"$DIR/runs"
	if ! printf '%s' "$kept" >"$DIR/runs.new" || ! mv "$DIR/runs.new" "$DIR/runs"; then
		fail "can't update $DIR/runs; the new rounds are not recorded" 2
	fi
	exit "$rc"
}

# finished <file> <N>: the file ends with the status line of round N.
finished() {
	line=$(last_line "$1")
	if [ "$2" -eq 1 ]; then
		[ "$line" = "STATUS: DONE" ]
	else
		case $line in
		"STATUS: AGREE" | "STATUS: OPEN — "?* | "STATUS: OPEN – "?* | "STATUS: OPEN - "?* | "STATUS: OPEN -- "?*) return 0 ;;
		esac
		return 1
	fi
}

# A failed or unreadable hub_status counts as running: a lost poll is not a death.
# Sets BLOCKED to "blocked [<kind>]" when a live Hub agent waits for the user.
run_alive() {
	BLOCKED=
	case $2 in
	hub)
		info=$(rex do hub_status id="$3" </dev/null 2>/dev/null |
			"$JQ" -r '[.status // "", .agent_state // "", .kind // ""] | join(" ")' 2>/dev/null)
		case $info in done\ * | failed\ * | stopped\ * | timeout\ *) return 1 ;; esac
		case $info in
		*" blocked "*)
			why=${info##* blocked }
			BLOCKED="blocked${why:+ $why}"
			;;
		esac
		return 0
		;;
	cli) kill -0 "$3" 2>/dev/null ;;
	esac
}

# Sets STATE to done, died, waiting or blocked [<kind>]. The answer is checked
# again after a death, since a CLI round's wrapper moves its .out into place as
# it ends.
agent_state() {
	md="$DIR/$1-r$N.md"
	if finished "$md" "$N"; then
		STATE=done
	elif run_alive "$@"; then
		STATE=${BLOCKED:-waiting}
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
	[ -s "$DIR/runs" ] || fail "no runs in $DIR; run start first" 1
	check_live
	timeout=${COUNCIL_TIMEOUT:-600} poll=${COUNCIL_POLL:-5}
	case $timeout in '' | *[!0-9]* | 0?*) fail "COUNCIL_TIMEOUT must be whole seconds, got '$timeout'" 1 ;; esac
	case $poll in '' | . | *[!0-9.]* | *.*.*) fail "COUNCIL_POLL must be seconds, got '$poll'" 1 ;; esac
	SLEEP_PID=
	trap 'trap "" INT TERM HUP; [ -n "$SLEEP_PID" ] && kill "$SLEEP_PID" 2>/dev/null; cmd_stop "$DIR"; exit 130' INT TERM HUP
	deadline=$(($(date +%s) + timeout))
	# Agents whose block was already reported, so the next wait doesn't end at once.
	mark="$DIR/.blocked-r$N"
	while :; do
		report=
		pending=false
		early=false
		blocked=
		while read -r a kind id; do
			[ "$kind" = hub-stopping ] && continue
			agent_state "$a" "$kind" "$id"
			case $STATE in
			waiting) pending=true ;;
			blocked*)
				pending=true
				blocked="$blocked$a
"
				grep -qxF "$a" "$mark" 2>/dev/null || early=true
				;;
			esac
			report="$report$a $STATE
"
		done <"$DIR/runs"
		printf '%s' "$blocked" >"$mark" 2>/dev/null
		[ "$early" = true ] && break
		[ "$pending" = false ] && break
		[ "$(date +%s)" -ge "$deadline" ] && break
		# A background sleep lets the INT/TERM trap run without waiting it out.
		sleep "$poll" &
		SLEEP_PID=$!
		wait "$SLEEP_PID"
		SLEEP_PID=
	done
	trap - INT TERM HUP
	if [ "$early" = true ]; then
		printf '%s' "$report"
		exit 5
	fi
	printf '%s' "$report" | sed 's/ waiting$/ timeout/; s/ blocked.*$/ timeout/'
	case $report in *" died
"* | *" waiting
"* | *" blocked"*) exit 4 ;; esac
	exit 0
}

cmd_stop() {
	[ $# -ge 1 ] || fail "$USAGE" 1
	set_dir "$1"
	shift
	[ -f "$DIR/runs" ] || return 0
	check_named "$@"
	kept=
	stop_rc=0
	while read -r a kind id; do
		if selected "$a" "$@"; then
			case $kind in
			hub | hub-stopping)
				if ! rex do hub_stop id="$id" </dev/null >/dev/null 2>"$DIR/.hub-stop.err"; then
					warn "$(with_last "hub_stop of $a failed; it stays listed" "$DIR/.hub-stop.err")"
					kept="$kept$a hub-stopping $id
"
					stop_rc=2
				fi
				rm -f "$DIR/.hub-stop.err"
				;;
			cli) kill_round "$a" "$id" ;;
			esac
		else
			kept="$kept$a $kind $id
"
		fi
	done <"$DIR/runs"
	if ! printf '%s' "$kept" >"$DIR/runs.new" || ! mv "$DIR/runs.new" "$DIR/runs"; then
		warn "can't update $DIR/runs; the stopped agents are still listed"
		return 2
	fi
	return "$stop_rc"
}

cmd=${1:-}
[ $# -gt 0 ] && shift
case $cmd in
start) cmd_start "$@" ;;
send) cmd_send "$@" ;;
wait) cmd_wait "$@" ;;
stop) cmd_stop "$@" ;;
finished) finished "$@" ;; # used by a CLI round's wrapper
*) fail "$USAGE" 1 ;;
esac
