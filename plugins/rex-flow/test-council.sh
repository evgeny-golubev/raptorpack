#!/bin/sh
# Tests for scripts/council.sh with fake rex and agent CLIs on PATH.
# shellcheck disable=SC2016,SC2034
set -u

SCRIPT="$(cd "$(dirname "$0")" && pwd)/scripts/council.sh"
T=$(cd "$(mktemp -d)" && pwd -P)
FAILED=0

# Ends every run a case left behind, so no late fake agent writes into the
# next case: the wrappers through stop, then the fake agents and their
# sleeps, which append their PIDs to $T/pids.
stop_all() {
	[ -f "${D:-}/runs" ] && PATH="$T/bin:/usr/bin:/bin" sh "$SCRIPT" stop "$D" >/dev/null 2>&1
	[ -f "$T/pids" ] && while read -r p; do kill "$p" 2>/dev/null; done <"$T/pids"
	rm -f "$T/pids"
}
cleanup() {
	stop_all
	rm -rf "$T"
}
trap cleanup EXIT

mkdir -p "$T/bin" "$T/nobin" "$T/onlyagy"

# Fake rex: FAKE_HUB=up|down (down: every action fails), FAKE_RUN=ok|fail|fail:<agent>|noid,
# FAKE_JOIN=all|<agents> (those runs join the chat as <agent>-2),
# FAKE_SEND=ok|fail|fail:<run id>, FAKE_STATUS=<status of every run>|fail,
# FAKE_BLOCKED=<run id>[:<kind>] (that run's agent waits for the user, the
# others work). Logs every call to $FAKE_DIR/rex.log.
cat >"$T/bin/rex" <<'EOF'
#!/bin/sh
printf '%s\n' "$*" >>"$FAKE_DIR/rex.log"
shift
action=$1
shift
[ "${FAKE_HUB:-up}" = up ] || { echo "$action is not registered" >&2; exit 1; }
case $action in
hub_status)
	[ $# -eq 0 ] && { echo '{"runs":[]}'; exit 0; }
	[ "${FAKE_STATUS:-running}" != fail ] || { echo "hub_status: lost" >&2; exit 1; }
	agent=working kind=
	case ${FAKE_BLOCKED:-} in "${1#id=}" | "${1#id=}":*) agent=blocked kind=${FAKE_BLOCKED#"${1#id=}"} kind=${kind#:} ;; esac
	printf '{"status":"%s","agent_state":"%s","kind":"%s"}\n' "${FAKE_STATUS:-running}" "$agent" "$kind"
	;;
hub_run)
	case ${FAKE_RUN:-ok} in fail | "fail:${1#agent=}") echo "hub_run: could not open floating layer" >&2; exit 1 ;; esac
	[ "${FAKE_RUN:-ok}" != noid ] || { echo '{}'; exit 0; }
	case " ${FAKE_JOIN:-} " in
	" all " | *" ${1#agent=} "*) printf '{"id":"%s-1","status":"running","chat_name":"%s-2"}\n' "${1#agent=}" "${1#agent=}" ;;
	*) printf '{"id":"%s-1","status":"running"}\n' "${1#agent=}" ;;
	esac
	;;
hub_send)
	case ${FAKE_SEND:-ok} in fail | "fail:${1#id=}") echo "hub_send: agent layer is already closed" >&2; exit 1 ;; esac
	echo '{"ok":true}'
	;;
hub_stop)
	case ${FAKE_STOP:-ok} in "fail:${1#id=}") echo "hub_stop: layer busy" >&2; exit 1 ;; esac
	echo '{"status":"stopped"}'
	;;
esac
EOF

# Fake agent CLIs: log argv to $FAKE_DIR/<name>.log and the cwd to
# <name>.cwd, print "progress" on stderr; with FAKE_SLEEP, wait on a child
# sleep whose PID goes to <name>.child; FAKE_DEAF ignores TERM, in the child
# too; FAKE_ANSWER=print prints the answer,
# write writes it to the path at the end of the line it got, both prints it
# (or $FAKE_PRINTED) and writes $FAKE_WRITTEN to that path, none gives none.
cat >"$T/bin/agy" <<'EOF'
#!/bin/sh
name=${0##*/}
eval "last=\${$#}"
[ -n "${FAKE_DEAF:-}" ] && trap '' TERM
printf '%s\n' "$*" >>"$FAKE_DIR/$name.log"
pwd >"$FAKE_DIR/$name.cwd"
echo $$ >>"$FAKE_PIDS"
echo progress >&2
if [ "${FAKE_SLEEP:-0}" -gt 0 ]; then
	sleep "$FAKE_SLEEP" &
	echo $! >"$FAKE_DIR/$name.child"
	echo $! >>"$FAKE_PIDS"
	wait
fi
case ${FAKE_ANSWER:-print} in
print) printf 'printed answer\nSTATUS: DONE\n' ;;
write)
	echo 'stdout chatter'
	path=${last##* }
	printf 'written answer\n\nSTATUS: DONE\n\n' >"${path%.}"
	;;
both)
	printf '%b' "${FAKE_PRINTED:-printed answer\nSTATUS: DONE\n}"
	path=${last##* }
	printf '%b' "$FAKE_WRITTEN" >"${path%.}"
	;;
esac
EOF
# Fake chat command: logs its arguments to $FAKE_DIR/chat.log and each post's
# text to chat.posts; a post gets the next id m<n>; read prints chat-read.json;
# FAKE_CHAT=fail fails every call, FAKE_CHAT=post only posts.
cat >"$T/bin/fake-chat" <<'EOF'
#!/bin/sh
printf '%s\n' "$*" >>"$FAKE_DIR/chat.log"
case ${FAKE_CHAT:-ok}:$1 in ok:* | post:read) ;; *) echo "chat: the watcher is down" >&2; exit 1 ;; esac
case $1 in
post)
	n=$(($(cat "$FAKE_DIR/chat.n" 2>/dev/null || echo 0) + 1))
	echo "$n" >"$FAKE_DIR/chat.n"
	{ echo "--- m$n"; cat; } >>"$FAKE_DIR/chat.posts"
	printf '{"id":"m%s","thread":"m1","to":[],"nudged":true}\n' "$n"
	;;
read) cat "$FAKE_DIR/chat-read.json" 2>/dev/null || echo '{"cursor":"m1","messages":[]}' ;;
esac
EOF
chmod +x "$T/bin/rex" "$T/bin/agy" "$T/bin/fake-chat"
export REX_FLOW_CHAT="$T/bin/fake-chat"
for a in codex claude pi opencode cursor-agent; do ln -s agy "$T/bin/$a"; done
ln -s "$T/bin/agy" "$T/onlyagy/agy"
ln -s "$T/bin/rex" "$T/nobin/rex"
export FAKE_PIDS="$T/pids"

# Each case gets fresh state: $D is the council folder, $W the working dir.
reset() {
	stop_all
	rm -rf "$T/state"
	mkdir -p "$T/state/work"
	D=$(mktemp -d "$T/state/rex-flow-council-test.XXXXXX")
	W=$T/state/work
	unset FAKE_HUB FAKE_RUN FAKE_JOIN FAKE_CHAT FAKE_SEND FAKE_STOP FAKE_STATUS FAKE_BLOCKED FAKE_SLEEP FAKE_DEAF FAKE_ANSWER FAKE_WRITTEN FAKE_PRINTED REX_BLOCK COUNCIL_JQ
	export COUNCIL_POLL=0.1 COUNCIL_TIMEOUT=30
	export FAKE_DIR="$T/state"
	BINDIR=$T/bin
}

run() {
	(cd "$W" && PATH="$BINDIR:/usr/bin:/bin" sh "$SCRIPT" "$@" \
		>"$T/state/stdout" 2>"$T/state/stderr")
	RC=$?
}

check() {
	if eval "$2"; then
		echo "ok - $1"
	else
		echo "FAIL - $1 (rc=$RC)"
		sed 's/^/    stdout: /' "$T/state/stdout"
		sed 's/^/    stderr: /' "$T/state/stderr"
		[ -f "$D/runs" ] && sed 's/^/    runs: /' "$D/runs"
		FAILED=1
	fi
}

err_has() { grep -q "$1" "$T/state/stderr"; }
out_is() { [ "$(cat "$T/state/stdout")" = "$1" ]; }
answer() { printf '%s\n' "$2" >"$D/$1.md"; }
log_has() { grep -qF -- "$1" "$T/state/$2.log" 2>/dev/null; }
log_empty() { [ ! -s "$T/state/$1.log" ]; }
runs_is() { [ "$(cat "$D/runs" 2>/dev/null)" = "$1" ]; }
line() { printf 'You are %s in a council. Read %s/round-%s.md and follow it. Write your answer to %s/%s-r%s.md.' "$1" "$D" "$2" "$D" "$1" "$2"; }
alive() { kill -0 "$1" 2>/dev/null; }
pid_of() { awk -v a="$1" '$1 == a { print $3 }' "$D/runs"; }
no_leftovers() { [ ! -e "$D/.lock" ] && [ -z "$(find "$D" -name 'runs.*')" ]; }

# wait_until <condition>: polls for up to 5 s.
wait_until() {
	i=0
	until eval "$1" || [ $i -ge 50 ]; do
		sleep 0.1
		i=$((i + 1))
	done
}

reset
export REX_BLOCK=block:1
run start "$D" auto codex agy
check "auto with Hub up starts one interactive run per agent" \
	'[ $RC -eq 0 ] && log_has "do hub_run agent=codex mode=interactive cwd=$W task=$(line codex 1)" rex && log_has "do hub_run agent=agy mode=interactive cwd=$W task=$(line agy 1)" rex'
check "Hub runs go to runs" 'runs_is "codex hub codex-1
agy hub agy-1"'
check "Hub start runs no CLI" 'log_empty codex && log_empty agy'

reset
touch "$D/runs"
run start "$D" off codex
check "a folder with runs is refused" '[ $RC -eq 1 ] && err_has "already used" && log_empty codex'

reset
touch "$D/chair-r1.md"
run start "$D" off codex
check "a folder with answers is refused" '[ $RC -eq 1 ] && err_has "already used" && [ ! -f "$D/runs" ]'

reset
export REX_BLOCK=block:1 COUNCIL_JQ=
run start "$D" auto codex
check "auto without jq uses the CLI" \
	'[ $RC -eq 0 ] && ! log_has hub_run rex && grep -q "^codex cli [0-9]" "$D/runs"'

reset
run start "$D" auto codex
check "auto without REX_BLOCK uses the CLI" \
	'[ $RC -eq 0 ] && log_empty rex && grep -q "^codex cli [0-9]" "$D/runs"'

reset
export REX_BLOCK=block:1 FAKE_HUB=down
run start "$D" auto codex
check "auto with Hub down uses the CLI" \
	'[ $RC -eq 0 ] && ! log_has hub_run rex && grep -q "^codex cli [0-9]" "$D/runs"'

reset
export REX_BLOCK=block:1
run start "$D" off codex
check "use_hub=off uses the CLI even with Hub up" \
	'[ $RC -eq 0 ] && log_empty rex && grep -q "^codex cli [0-9]" "$D/runs"'

reset
export FAKE_HUB=down
run start "$D" on codex
check "use_hub=on with Hub down exits 2 without a CLI run" \
	'[ $RC -eq 2 ] && err_has "hub_run of codex failed: hub_run is not registered" && err_has "no agent started" && log_empty codex && [ ! -s "$D/runs" ]'

reset
export REX_BLOCK=block:1 FAKE_RUN=fail
run start "$D" auto codex
check "auto with hub_run failing falls back to the CLI" \
	'[ $RC -eq 0 ] && err_has "running the codex CLI instead" && grep -q "^codex cli [0-9]" "$D/runs"'

reset
export REX_BLOCK=block:1 FAKE_RUN=noid
run start "$D" on codex
check "use_hub=on with no run id exits 2" '[ $RC -eq 2 ] && err_has "no run id"'

reset
export REX_BLOCK=block:1
run start "$D" '${user_config.use_hub}' codex
check "an unfilled use_hub means auto" '[ $RC -eq 0 ] && runs_is "codex hub codex-1"'

reset
export FAKE_SLEEP=1
run start "$D" off codex
pid=$(pid_of codex)
check "a CLI round runs in the background" '[ $RC -eq 0 ] && alive "$pid"'
wait_until '[ -f "$D/codex-r1.md" ]'
check "the CLI gets its exec line, runs in the working dir, stdio in the folder" \
	'log_has "exec $(line codex 1)" codex && [ "$(cat "$T/state/codex.cwd")" = "$W" ] && grep -q progress "$D/codex-r1.err" && [ -z "$(ls -A "$W")" ]'
check "a CLI that only prints gets its .md" \
	'grep -q "printed answer" "$D/codex-r1.md" && [ ! -f "$D/codex-r1.out" ]'

reset
export FAKE_ANSWER=write
run start "$D" off agy
wait_until '! alive "$(pid_of agy)"'
check "a CLI that writes its answer keeps it" \
	'grep -q "written answer" "$D/agy-r1.md" && grep -q "stdout chatter" "$D/agy-r1.out"'

reset
export FAKE_ANSWER=both FAKE_WRITTEN='written answer\nSTATUS: DONE \r\n'
run start "$D" off agy
wait_until '! alive "$(pid_of agy)"'
check "a written answer ending with spaces and CRLF is kept" 'grep -q "written answer" "$D/agy-r1.md"'

for written in 'half an answer\n|no status' 'written answer\nSTATUS: AGREE\n|a later round'"'"'s status'; do
	reset
	export FAKE_ANSWER=both FAKE_WRITTEN="${written%|*}"
	run start "$D" off agy
	wait_until '! alive "$(pid_of agy)"'
	check "a written file with ${written##*|} gives way to the printed answer" \
		'grep -q "printed answer" "$D/agy-r1.md" && [ ! -f "$D/agy-r1.out" ]'
done

reset
export FAKE_ANSWER=both FAKE_WRITTEN='written answer\nSTATUS: AGREE\n'
run start "$D" off agy
wait_until '! alive "$(pid_of agy)"'
run send "$D" 2
wait_until '! alive "$(pid_of agy)"'
check "a round 2 written answer ending with AGREE is kept" \
	'grep -q "written answer" "$D/agy-r2.md" && grep -q "printed answer" "$D/agy-r2.out"'

reset
export FAKE_ANSWER=both FAKE_WRITTEN='written answer\n**STATUS: DONE**\n' FAKE_PRINTED='Answer written.\n'
run start "$D" off agy
wait_until '! alive "$(pid_of agy)"'
check "an unfinished written answer is kept over an unfinished printed note" \
	'grep -q "written answer" "$D/agy-r1.md" && grep -q "Answer written" "$D/agy-r1.out"'

for case in 'agy:-p' 'claude:-p' 'pi:-p' 'opencode:run'; do
	reset
	a=${case%%:*}
	run start "$D" off "$a"
	wait_until '[ -f "$D/$a-r1.md" ]'
	check "$a CLI gets its print-mode arguments" 'log_has "${case#*:} $(line "$a" 1)" "$a"'
done

reset
run start "$D" off cursor
wait_until '[ -f "$D/cursor-r1.md" ]'
check "cursor runs cursor-agent read-only and its printed answer becomes cursor-r1.md" \
	'[ $RC -eq 0 ] && grep -q "^cursor cli [0-9]" "$D/runs" && log_has "-p --trust --mode ask $(line cursor 1)" cursor-agent && grep -q "printed answer" "$D/cursor-r1.md"'

reset
export REX_BLOCK=block:1
run start "$D" auto cursor
check "cursor starts in Hub under its agent id" \
	'[ $RC -eq 0 ] && log_has "do hub_run agent=cursor mode=interactive cwd=$W task=$(line cursor 1)" rex && runs_is "cursor hub cursor-1" && log_empty cursor-agent'

reset
BINDIR=$T/onlyagy
run start "$D" off cursor agy
check "a missing cursor names cursor-agent" \
	'[ $RC -eq 0 ] && err_has "cursor-agent is not installed" && ! grep -q "^cursor" "$D/runs"'

reset
BINDIR=$T/onlyagy
run start "$D" off codex agy
check "a missing CLI is reported and the others start" \
	'[ $RC -eq 0 ] && err_has "codex is not installed" && grep -q "^agy cli" "$D/runs" && ! grep -q "^codex" "$D/runs"'

reset
BINDIR=$T/nobin
run start "$D" off codex
check "no CLI started exits 2" '[ $RC -eq 2 ] && err_has "codex is not installed"'

reset
export REX_BLOCK=block:1
run start "$D" auto codex agy
run send "$D" 2
check "send gives every Hub agent the round line" \
	'[ $RC -eq 0 ] && log_has "do hub_send id=codex-1 message=$(line codex 2)" rex && log_has "do hub_send id=agy-1 message=$(line agy 2)" rex'
: >"$T/state/rex.log"
run send "$D" 2 agy
check "send to one named agent" \
	'[ $RC -eq 0 ] && log_has "id=agy-1 message=$(line agy 2)" rex && ! log_has "id=codex-1" rex'
run send "$D" 1 codex
check "a round 1 nudge sends the round 1 line" '[ $RC -eq 0 ] && log_has "id=codex-1 message=$(line codex 1)" rex'
FAKE_SEND=fail run send "$D" 2
check "a failed hub_send exits 2 with the reason" \
	'[ $RC -eq 2 ] && err_has "hub_send to codex failed: hub_send: agent layer is already closed" && runs_is "codex hub codex-1
agy hub agy-1"'
: >"$T/state/rex.log"
FAKE_SEND=fail:codex-1 run send "$D" 2
check "a failed hub_send still sends to the others" \
	'[ $RC -eq 2 ] && err_has "hub_send to codex failed" && log_has "id=agy-1 message=$(line agy 2)" rex && runs_is "codex hub codex-1
agy hub agy-1"'

reset
run start "$D" off codex agy
wait_until '[ -f "$D/codex-r1.md" ] && [ -f "$D/agy-r1.md" ]'
codex_r1=$(pid_of codex)
agy_r1=$(pid_of agy)
export FAKE_ANSWER=both FAKE_WRITTEN='written answer\nSTATUS: AGREE\n'
run send "$D" 2
wait_until '[ -f "$D/codex-r2.md" ] && [ -f "$D/agy-r2.md" ]'
check "send to CLI agents starts round 2 for each" \
	'[ $RC -eq 0 ] && log_has "exec $(line codex 2)" codex && log_has "-p $(line agy 2)" agy && [ -f "$D/codex-r2.md" ] && [ -f "$D/agy-r2.md" ] && [ "$(pid_of codex)" != "$codex_r1" ] && [ "$(pid_of agy)" != "$agy_r1" ]'
run wait "$D" 2
check "wait takes both CLI round 2 answers" '[ $RC -eq 0 ] && out_is "codex done
agy done"'

reset
run start "$D" off codex
wait_until '[ -f "$D/codex-r1.md" ]'
before=$(cat "$D/runs")
chmod a-w "$D"
run send "$D" 2
chmod u+w "$D"
check "send fails before starting a round when runs can't be written" \
	'[ $RC -eq 2 ] && err_has "can.t write" && [ "$(cat "$D/runs")" = "$before" ] && ! log_has "$(line codex 2)" codex'

reset
run start "$D" off codex
wait_until '[ -f "$D/codex-r1.md" ]'
before=$(pid_of codex)
mkdir "$D/.lock"
(sleep 1 && rmdir "$D/.lock") &
run send "$D" 2
check "send waits for a held lock, then records its round and leaves no lock or staging file" \
	'[ $RC -eq 0 ] && [ "$(pid_of codex)" != "$before" ] && log_has "$(line codex 2)" codex && no_leftovers'

reset
chmod a-w "$D"
run start "$D" off codex
chmod u+w "$D"
check "start into a folder it can't write starts nothing" \
	'[ $RC -eq 2 ] && err_has "can.t write" && log_empty codex'

reset
export FAKE_SLEEP=30
run start "$D" off codex agy
wait_until '[ -f "$T/state/codex.child" ]'
old=$(pid_of codex)
child=$(cat "$T/state/codex.child")
agy_pid=$(pid_of agy)
rm "$T/state/codex.child"
run send "$D" 1 codex
new=$(pid_of codex)
wait_until '! alive "$old" && ! alive "$child"'
check "a CLI nudge kills the old process tree" '[ $RC -eq 0 ] && ! alive "$old" && ! alive "$child"'
check "a CLI nudge replaces its pid in runs" \
	'[ -n "$new" ] && [ "$new" != "$old" ] && alive "$new" && [ "$(pid_of agy)" = "$agy_pid" ] && alive "$agy_pid"'
wait_until '[ -f "$T/state/codex.child" ]'
check "the nudge starts a new round" '[ "$(grep -c "^exec" "$T/state/codex.log")" -eq 2 ] && [ ! -f "$D/codex-r1.md" ]'
codex_child=$(cat "$T/state/codex.child")
agy_child=$(cat "$T/state/agy.child")
run stop "$D" codex
wait_until '! alive "$new" && ! alive "$codex_child"'
check "stop one CLI agent kills it and keeps the rest" \
	'[ $RC -eq 0 ] && ! alive "$new" && ! alive "$codex_child" && alive "$agy_pid" && runs_is "agy cli $agy_pid"'
run stop "$D"
wait_until '! alive "$agy_pid" && ! alive "$agy_child"'
check "stop kills the remaining CLI agents" \
	'[ $RC -eq 0 ] && ! alive "$agy_pid" && ! alive "$agy_child" && [ ! -s "$D/runs" ]'

reset
other=$(sleep 30 >/dev/null 2>&1 & echo $!)
echo "$other" >>"$T/pids"
printf 'codex cli %s\n' "$other" >"$D/runs"
run send "$D" 2
check "send leaves a pid that is not its wrapper alone" '[ $RC -eq 0 ] && alive "$other"'
printf 'codex cli %s\n' "$other" >"$D/runs"
run stop "$D"
check "stop leaves a pid that is not its wrapper alone" '[ $RC -eq 0 ] && alive "$other" && [ ! -s "$D/runs" ]'

reset
run stop "$D"
check "stop before start does nothing" '[ $RC -eq 0 ] && [ ! -f "$D/runs" ]'

reset
export REX_BLOCK=block:1
run start "$D" auto codex agy
run stop "$D" agy
check "stop one Hub agent" \
	'[ $RC -eq 0 ] && log_has "hub_stop id=agy-1" rex && ! log_has "hub_stop id=codex-1" rex && runs_is "codex hub codex-1"'
run stop "$D"
check "stop all Hub agents" '[ $RC -eq 0 ] && log_has "hub_stop id=codex-1" rex && [ ! -s "$D/runs" ]'

reset
export REX_BLOCK=block:1
run start "$D" auto codex
export FAKE_HUB=down
run stop "$D"
check "a failed hub_stop is reported and the run kept" \
	'[ $RC -eq 2 ] && err_has "hub_stop of codex failed; it stays listed: hub_stop is not registered" && runs_is "codex hub-stopping codex-1"'
unset FAKE_HUB

reset
export REX_BLOCK=block:1
run start "$D" auto codex agy
export FAKE_STOP=fail:codex-1
run stop "$D" codex
unset FAKE_STOP
check "a Hub agent whose hub_stop failed is marked as stopping" \
	'[ $RC -eq 2 ] && runs_is "codex hub-stopping codex-1
agy hub agy-1"'
: >"$T/state/rex.log"
run send "$D" 2
check "send skips an agent being stopped" \
	'[ $RC -eq 0 ] && log_has "hub_send id=agy-1" rex && ! log_has "hub_send id=codex-1" rex'
answer agy-r2 "STATUS: AGREE"
: >"$T/state/rex.log"
run wait "$D" 2
check "wait skips an agent being stopped" \
	'[ $RC -eq 0 ] && out_is "agy done" && ! log_has "codex-1" rex'
run send "$D" 2 codex
check "send refuses to name an agent being stopped" \
	'[ $RC -eq 1 ] && err_has "codex is being stopped" && ! log_has "hub_send" rex'
run stop "$D"
check "a later stop tries the stopping agent again" \
	'[ $RC -eq 0 ] && log_has "hub_stop id=codex-1" rex && [ ! -s "$D/runs" ]'

reset
export REX_BLOCK=block:1
run start "$D" auto codex
export FAKE_STOP=fail:codex-1
run stop "$D"
unset FAKE_STOP
: >"$T/state/rex.log"
run send "$D" 2
check "send fails when every agent is being stopped" \
	'[ $RC -eq 1 ] && err_has "every agent" && ! log_has "hub_send" rex'
run wait "$D" 2
check "wait fails when every agent is being stopped" '[ $RC -eq 1 ] && err_has "every agent"'

reset
export FAKE_SLEEP=30
run start "$D" off codex agy
wait_until '[ -f "$T/state/codex.child" ] && [ -f "$T/state/agy.child" ]'
before=$(cat "$D/runs")
codex_pid=$(pid_of codex) agy_pid=$(pid_of agy)
chmod a-w "$D"
run stop "$D"
chmod u+w "$D"
wait_until '! alive "$codex_pid" && ! alive "$agy_pid"'
check "stop still stops every CLI agent when runs can't be written" \
	'[ $RC -eq 2 ] && ! alive "$codex_pid" && ! alive "$agy_pid" && err_has "can.t update" && [ "$(cat "$D/runs")" = "$before" ]'

reset
export REX_BLOCK=block:1
run start "$D" auto codex agy
mkdir "$D/.lock"
run stop "$D"
check "stop still stops every agent when another council.sh holds the lock, and leaves its lock" \
	'[ $RC -eq 2 ] && log_has "hub_stop id=codex-1" rex && log_has "hub_stop id=agy-1" rex && err_has "can.t update" && runs_is "codex hub codex-1
agy hub agy-1" && [ -d "$D/.lock" ]'
rmdir "$D/.lock"

reset
export FAKE_SLEEP=30 FAKE_DEAF=1
run start "$D" off codex
wait_until '[ -f "$T/state/codex.child" ]'
pid=$(pid_of codex)
child=$(cat "$T/state/codex.child")
run stop "$D"
wait_until '! alive "$pid" && ! alive "$child"'
check "stop kills an agent that ignores TERM" '[ $RC -eq 0 ] && ! alive "$pid" && ! alive "$child" && [ ! -s "$D/runs" ] && no_leftovers'

reset
export REX_BLOCK=block:1
run start "$D" auto codex agy
answer codex-r1 'my answer

STATUS: DONE

'
answer agy-r1 'STATUS: DONE'
run wait "$D" 1
check "wait ends with every agent done" '[ $RC -eq 0 ] && out_is "codex done
agy done"'

reset
export REX_BLOCK=block:1
run start "$D" auto codex
printf 'my answer\r\nSTATUS: DONE  \r\n' >"$D/codex-r1.md"
run wait "$D" 1
check "an answer with CRLF and trailing spaces is done" '[ $RC -eq 0 ] && out_is "codex done"'
COUNCIL_TIMEOUT=10m run wait "$D" 1
check "a bad COUNCIL_TIMEOUT exits 1" '[ $RC -eq 1 ] && err_has "COUNCIL_TIMEOUT must be"'
COUNCIL_TIMEOUT=08 run wait "$D" 1
check "a COUNCIL_TIMEOUT with a leading zero exits 1" '[ $RC -eq 1 ] && err_has "COUNCIL_TIMEOUT must be"'
for poll in abc . 1.2.3; do
	COUNCIL_TIMEOUT=30 COUNCIL_POLL=$poll run wait "$D" 1
	check "COUNCIL_POLL=$poll exits 1" '[ $RC -eq 1 ] && err_has "COUNCIL_POLL must be"'
done
run stop "$D"
run wait "$D" 1
check "wait with no runs left exits 1" '[ $RC -eq 1 ] && err_has "run start first"'

reset
export REX_BLOCK=block:1 COUNCIL_TIMEOUT=1
run start "$D" auto codex agy
answer codex-r1 'STATUS: DONE
one more thought'
answer agy-r1 'STATUS: DONE'
run wait "$D" 1
check "an answer not ending with its status line is a timeout" '[ $RC -eq 4 ] && out_is "codex timeout
agy done"'

reset
export REX_BLOCK=block:1 COUNCIL_TIMEOUT=1
run start "$D" auto codex agy claude
answer codex-r1 'STATUS: AGREE'
answer codex-r2 'STATUS: AGREE'
answer agy-r2 'STATUS: OPEN — the cache size'
answer claude-r2 'STATUS: DONE'
run wait "$D" 2
check "round 2 takes AGREE and OPEN, not DONE" '[ $RC -eq 4 ] && out_is "codex done
agy done
claude timeout"'
for good in 'STATUS: OPEN – the cache size' 'STATUS: OPEN - the cache size' 'STATUS: OPEN -- the cache size'; do
	answer claude-r2 "$good"
	run wait "$D" 2
	check "round 2 takes '$good'" '[ $RC -eq 0 ]'
done
for bad in 'STATUS: OPENED' 'STATUS: OPEN' 'STATUS: OPEN —' 'STATUS: OPEN -' 'STATUS: OPEN --'; do
	answer claude-r2 "$bad"
	run wait "$D" 2
	check "round 2 does not take '$bad'" '[ $RC -eq 4 ] && out_is "codex done
agy done
claude timeout"'
done
run wait "$D" 1
check "round 1 takes only DONE" '[ $RC -eq 4 ] && out_is "codex timeout
agy timeout
claude timeout"'

reset
export REX_BLOCK=block:1 FAKE_STATUS=fail COUNCIL_TIMEOUT=1
run start "$D" auto codex
run wait "$D" 1
check "a failing hub_status is no death" '[ $RC -eq 4 ] && out_is "codex timeout"'

reset
export REX_BLOCK=block:1 FAKE_STATUS=failed
run start "$D" auto codex agy
answer agy-r1 'STATUS: DONE'
started=$(date +%s)
run wait "$D" 1
check "a Hub run no longer running without an answer died, ending the wait early" \
	'[ $RC -eq 4 ] && out_is "codex died
agy done" && [ $(($(date +%s) - started)) -lt 10 ]'

reset
export REX_BLOCK=block:1 FAKE_BLOCKED=codex-1:permission
run start "$D" auto codex agy
started=$(date +%s)
run wait "$D" 1
check "a blocked Hub agent ends the wait at once, with the others' state" \
	'[ $RC -eq 5 ] && out_is "codex blocked permission
agy waiting" && [ $(($(date +%s) - started)) -lt 10 ]'
answer agy-r1 'STATUS: DONE'
export COUNCIL_TIMEOUT=1
run wait "$D" 1
check "a block already reported doesn't end the next wait, and times out" \
	'[ $RC -eq 4 ] && out_is "codex timeout
agy done"'
export FAKE_BLOCKED=''
run wait "$D" 1
export FAKE_BLOCKED=codex-1 COUNCIL_TIMEOUT=30
run wait "$D" 1
check "a new block after the agent went on is reported again, without a kind" \
	'[ $RC -eq 5 ] && out_is "codex blocked
agy done"'
answer codex-r1 'STATUS: DONE'
run wait "$D" 1
check "a blocked agent whose answer is finished is done" '[ $RC -eq 0 ] && out_is "codex done
agy done"'

reset
export FAKE_ANSWER=none
run start "$D" off codex
started=$(date +%s)
run wait "$D" 1
check "a CLI pid gone without an answer died, ending the wait early" \
	'[ $RC -eq 4 ] && out_is "codex died" && [ $(($(date +%s) - started)) -lt 10 ]'

reset
export FAKE_SLEEP=1
run start "$D" off codex
run wait "$D" 1
check "a CLI that prints its answer is done" '[ $RC -eq 0 ] && out_is "codex done"'

reset
export FAKE_SLEEP=30
run start "$D" off agy
printf 'codex hub codex-1\n' >>"$D/runs"
wait_until '[ -f "$T/state/agy.child" ]'
agy_pid=$(pid_of agy)
agy_child=$(cat "$T/state/agy.child")
(cd "$W" && PATH="$BINDIR:/usr/bin:/bin" exec sh "$SCRIPT" wait "$D" 1 \
	>"$T/state/stdout" 2>"$T/state/stderr") &
waiter=$!
wait_until 'log_has "hub_status id=codex-1" rex'
kill -TERM "$waiter"
wait "$waiter"
RC=$?
wait_until '! alive "$agy_pid" && ! alive "$agy_child"'
check "a TERM during wait stops all runs" \
	'[ $RC -eq 130 ] && log_has "hub_stop id=codex-1" rex && ! alive "$agy_pid" && ! alive "$agy_child" && [ ! -s "$D/runs" ] && no_leftovers'

reset
run wait "$D" 1
check "wait before start exits 1" '[ $RC -eq 1 ] && err_has "run start first"'
run wait "$D" one
check "wait with a bad round exits 1" '[ $RC -eq 1 ] && err_has "round must be a number"'
run wait "$D"
check "wait without a round exits 1 with usage" '[ $RC -eq 1 ] && err_has "usage"'

reset
run
check "no subcommand exits 1 with usage" '[ $RC -eq 1 ] && err_has "usage"'
run start "$D" off
check "start without agents exits 1 with usage" '[ $RC -eq 1 ] && err_has "usage"'
run start "$D" maybe codex
check "bad use_hub exits 1" '[ $RC -eq 1 ] && err_has "use_hub must be"'
run start "$D" off codex gemini
check "an unknown agent exits 1 before anything starts" \
	'[ $RC -eq 1 ] && err_has "unknown agent .gemini." && [ ! -f "$D/runs" ] && log_empty codex'
run start "$D" off codex codex
check "an agent named twice exits 1 before anything starts" \
	'[ $RC -eq 1 ] && err_has "agent .codex. is named twice" && [ ! -f "$D/runs" ] && log_empty codex'
run start "$T/state/missing" off codex
check "a missing folder exits 1" '[ $RC -eq 1 ] && err_has "no such folder"'
run send "$D" 2
check "send before start exits 1" '[ $RC -eq 1 ] && err_has "run start first"'

reset
export REX_BLOCK=block:1
run start "$D" auto codex
run send "$D" two
check "send with a bad round exits 1" '[ $RC -eq 1 ] && err_has "round must be a number"'
run send "$D" 2 agy
check "send to an agent not in the council exits 1" \
	'[ $RC -eq 1 ] && err_has "unknown agent .agy." && ! log_has hub_send rex'
run stop "$D" agy
check "stop of an agent not in the council exits 1" \
	'[ $RC -eq 1 ] && err_has "unknown agent .agy." && ! log_has hub_stop rex && runs_is "codex hub codex-1"'
run bogus "$D" 1
check "an unknown subcommand exits 1 with usage" '[ $RC -eq 1 ] && err_has "usage"'

# Council over the chat.
chat_has() { grep -qF -- "$1" "$T/state/chat.log" 2>/dev/null; }
chat_count() { grep -cF -- "$1" "$T/state/chat.log" 2>/dev/null; }
posts_have() { grep -qF -- "$1" "$T/state/chat.posts" 2>/dev/null; }
no_chat() { [ ! -e "$T/state/chat.log" ]; }
# reply <name> <round> <text>: the fake chat's read gives this reply too.
reply() {
	[ -f "$T/state/chat-read.json" ] || echo '{"cursor":"m1","messages":[]}' >"$T/state/chat-read.json"
	jq --arg f "$1" --argjson r "$2" --arg t "$3" \
		'.messages += [{id: "m9", from: $f, kind: "reply", thread: "m1", round: $r, text: $t}]' \
		"$T/state/chat-read.json" >"$T/state/chat-read.new" && mv "$T/state/chat-read.new" "$T/state/chat-read.json"
}

reset
export REX_BLOCK=block:1 FAKE_JOIN=all
echo 'Which cache?' >"$D/question.md"
run start "$D" auto codex agy
check "Hub members start with announce=false under the chair's pane" \
	'[ $RC -eq 0 ] && log_has "task=$(line codex 1) announce=false parent=block:1" rex && log_has "task=$(line agy 1) announce=false parent=block:1" rex'
check "start posts the question once as a round 1 discussion and saves the thread" \
	'[ "$(chat_count "post")" -eq 1 ] && chat_has "post --discuss --to codex-2,agy-2 --round 1 --json" &&
	posts_have "read $D/round-1.md" && posts_have "- agy-2: $D/agy-r1.md" && posts_have "Which cache?" &&
	[ "$(cat "$D/chat")" = "codex codex-2
agy agy-2
thread m1" ] && runs_is "codex hub codex-1
agy hub agy-1"'
reply codex-2 1 'codex answer
STATUS: DONE'
COUNCIL_TIMEOUT=1 run wait "$D" 1
check "a wait reads the round from the thread and copies the replies" \
	'[ $RC -eq 4 ] && out_is "codex done
agy timeout" && chat_has "read --thread m1 --round 1 --json" && grep -q "codex answer" "$D/codex-r1.md"'
reply agy-2 1 'agy answer
STATUS: DONE'
run wait "$D" 1
check "STATUS comes from the copied files" '[ $RC -eq 0 ] && out_is "codex done
agy done" && grep -q "agy answer" "$D/agy-r1.md"'
: >"$T/state/rex.log"
: >"$T/state/chat.log"
run send "$D" 2
check "send posts round 2 to the chat members as one discussion, without hub_send" \
	'[ $RC -eq 0 ] && chat_has "post --discuss --thread m1 --to codex-2,agy-2 --round 2 --json" && posts_have "read $D/round-2.md" &&
	[ "$(chat_count "post")" -eq 1 ] && ! log_has hub_send rex'
run send "$D" 2 agy
check "a nudge posts to that member only" '[ $RC -eq 0 ] && chat_has "--thread m1 --to agy-2 --round 2"'
run conclude "$D"
check "conclude without conclusion.md exits 1" '[ $RC -eq 1 ] && err_has "conclusion.md"'
run stop "$D"
printf 'The verdict\n' >"$D/conclusion.md"
: >"$T/state/chat.log"
run conclude "$D"
check "conclude after stop posts the conclusion as the thread's note" \
	'[ $RC -eq 0 ] && chat_has "post --note --thread m1" && posts_have "The verdict" && ! chat_has "--as"'
run conclude "$D"
check "the conclusion is posted once" '[ $RC -eq 0 ] && [ "$(chat_count "post")" -eq 1 ]'
mkdir "$D/.lock"
: >"$T/state/chat.log"
grep -vx conclusion "$D/.mirrored" >"$T/mirrored" && mv "$T/mirrored" "$D/.mirrored"
run conclude "$D"
check "conclude waits for the lock and posts nothing without it" '[ $RC -eq 2 ] && err_has "can'"'"'t lock" && [ "$(chat_count "post")" -eq 0 ]'
rmdir "$D/.lock"

reset
export REX_BLOCK=block:1 FAKE_JOIN=all
run start "$D" auto codex
answer codex-r1 'STATUS: DONE'
reply codex-2 1 'see my file'
run wait "$D" 1
check "an unfinished reply doesn't replace a finished file" '[ $RC -eq 0 ] && out_is "codex done" && [ "$(cat "$D/codex-r1.md")" = "STATUS: DONE" ]'
answer codex-r2 'draft'
reply codex-2 2 'final
STATUS: AGREE'
run wait "$D" 2
check "a finished reply replaces an unfinished file" '[ $RC -eq 0 ] && grep -q final "$D/codex-r2.md"'
answer codex-r2 'draft'
printf '#!/bin/sh\n[ "$2" = --arg ] && { printf half; exit 2; }\nexec %s "$@"\n' "$(command -v jq)" >"$T/jq-full"
chmod +x "$T/jq-full"
COUNCIL_JQ="$T/jq-full" COUNCIL_TIMEOUT=1 run wait "$D" 2
check "a failed reply copy, as on a full disk, keeps the answer file" '[ "$(cat "$D/codex-r2.md")" = draft ]'

reset
export REX_BLOCK=block:1 FAKE_JOIN=all
run start "$D" auto codex
reply codex-2 1 'codex answer
STATUS: DONE'
reply codex-2 1 'one more thought'
run wait "$D" 1
check "a later unfinished reply doesn't hide a finished one" '[ $RC -eq 0 ] && out_is "codex done" && grep -q "codex answer" "$D/codex-r1.md"'

reset
export REX_BLOCK=block:1 FAKE_JOIN=all
run start "$D" auto codex
answer codex-r1 'codex file
STATUS: DONE'
reply codex-2 1 'working on it'
answer codex-r3 'codex round 3
STATUS: AGREE'
printf 'The verdict\n' >"$D/conclusion.md"
: >"$T/state/chat.log"
run conclude "$D"
check "conclude posts a finished file behind an unfinished reply, and the answers after a round with none" \
	'[ $RC -eq 0 ] && [ "$(chat_count "--round 1 --as codex-cli")" -eq 1 ] && [ "$(chat_count "--round 3 --as codex-cli")" -eq 1 ] &&
	[ "$(tail -n 1 "$T/state/chat.log")" = "post --note --thread m1" ]'

reset
export REX_BLOCK=block:1 FAKE_JOIN=all
run start "$D" auto codex
printf 'The verdict\n' >"$D/conclusion.md"
mkdir "$D/.mirrored"
: >"$T/state/chat.log"
run conclude "$D"
check "a conclusion that can't be recorded exits 2" \
	'[ $RC -eq 2 ] && err_has "can.t record the posted conclusion" && [ "$(chat_count "post")" -eq 1 ]'
rmdir "$D/.mirrored"

reset
export REX_BLOCK=block:1 FAKE_JOIN=all COUNCIL_TIMEOUT=2
run start "$D" auto codex agy
started=$(date +%s)
run wait "$D" 1
check "chat members share the round's deadline" \
	'[ $RC -eq 4 ] && out_is "codex timeout
agy timeout" && [ $(($(date +%s) - started)) -lt 5 ]'

reset
export REX_BLOCK=block:1 FAKE_JOIN=all FAKE_BLOCKED=agy-1:question
run start "$D" auto codex agy
started=$(date +%s)
run wait "$D" 1
check "a chat member blocked during a wait ends it at once" \
	'[ $RC -eq 5 ] && out_is "codex waiting
agy blocked question" && [ $(($(date +%s) - started)) -lt 10 ]'

reset
export REX_BLOCK=block:1 FAKE_JOIN=codex FAKE_RUN=fail:agy
run start "$D" auto codex agy
check "a mixed council posts round 1 to its chat member only" \
	'[ $RC -eq 0 ] && grep -q "^agy cli [0-9]" "$D/runs" && chat_has "post --discuss --to codex-2 --round 1"'
wait_until '[ -f "$D/agy-r1.md" ] && ! alive "$(pid_of agy)"'
reply codex-2 1 'STATUS: DONE'
export FAKE_ANSWER=both FAKE_WRITTEN='agy round 2\nSTATUS: AGREE\n'
run send "$D" 2
wait_until '[ -f "$D/agy-r2.md" ] && ! alive "$(pid_of agy)"'
check "send posts the CLI answer as a note, then round 2, and starts the CLI round" \
	'[ $RC -eq 0 ] && chat_has "post --note --thread m1 --round 1 --as agy-cli" && posts_have "printed answer" &&
	chat_has "post --discuss --thread m1 --to codex-2 --round 2" && log_has "-p $(line agy 2)" agy && ! chat_has "--as codex-cli"'
run send "$D" 2
wait_until '! alive "$(pid_of agy)"'
check "a CLI answer is posted once" '[ "$(chat_count "--round 1 --as agy-cli")" -eq 1 ]'
run stop "$D"
printf 'The verdict\n' >"$D/conclusion.md"
grep -vx agy-r2 "$D/.mirrored" >"$T/mirrored" && mv "$T/mirrored" "$D/.mirrored"
FAKE_CHAT=post run conclude "$D"
check "a failed answer post holds back the conclusion, exits 2 and leaves no error file" \
	'[ $RC -eq 2 ] && err_has "posting agy'"'"'s round 2 answer to the chat failed: chat: the watcher is down" &&
	err_has "the conclusion waits" && ! grep -qx agy-r2 "$D/.mirrored" && [ "$(tail -n 1 "$T/state/chat.log")" != "post --note --thread m1" ] &&
	[ ! -e "$D/.chat.err" ]'
unset FAKE_CHAT
: >"$T/state/chat.log"
run conclude "$D"
check "conclude posts the final CLI answer, then the conclusion last" \
	'[ $RC -eq 0 ] && [ "$(chat_count "--round 2 --as agy-cli")" -eq 1 ] && [ "$(tail -n 1 "$T/state/chat.log")" = "post --note --thread m1" ]'

reset
export REX_BLOCK=block:1 FAKE_JOIN=all
run start "$D" auto codex agy
answer codex-r1 'codex file
STATUS: DONE'
reply agy-2 1 'agy answer
STATUS: DONE'
run wait "$D" 1
printf 'The verdict\n' >"$D/conclusion.md"
: >"$T/state/chat.log"
FAKE_CHAT=fail run conclude "$D"
check "a failed thread read holds back the conclusion" \
	'[ $RC -eq 2 ] && err_has "reading round 1 of the chat failed: chat: the watcher is down" && ! chat_has post && [ ! -e "$D/.chat.read" ]'
unset FAKE_CHAT
mkdir "$D/.mirrored"
: >"$T/state/chat.log"
run conclude "$D"
check "a chat member's finished answer missing from the thread is posted, and an unsaved marker holds back the conclusion" \
	'[ $RC -eq 2 ] && [ "$(chat_count "--round 1 --as codex-cli")" -eq 1 ] && ! chat_has "--as agy-cli" &&
	err_has "can.t record codex.s round 1 answer" && [ "$(tail -n 1 "$T/state/chat.log")" != "post --note --thread m1" ]'
rmdir "$D/.mirrored"
jq '.messages += [{id: "m5", from: "codex-cli", kind: "note", thread: "m1", round: 1, text: "codex file"}]' \
	"$T/state/chat-read.json" >"$T/state/chat-read.new" && mv "$T/state/chat-read.new" "$T/state/chat-read.json"
run conclude "$D"
check "the next conclude finds that answer in the thread and posts only the conclusion" \
	'[ $RC -eq 0 ] && [ "$(chat_count "--as codex-cli")" -eq 1 ] && [ "$(tail -n 1 "$T/state/chat.log")" = "post --note --thread m1" ] &&
	[ "$(cat "$D/.mirrored")" = "agy-r1
codex-r1
conclusion" ]'

reset
export REX_BLOCK=block:1 FAKE_JOIN=codex
run start "$D" auto codex agy
: >"$T/state/rex.log"
run send "$D" 2
check "a Hub member outside the chat keeps hub_send" \
	'[ $RC -eq 0 ] && log_has "hub_send id=agy-1 message=$(line agy 2)" rex && ! log_has "id=codex-1" rex && chat_has "--to codex-2 --round 2"'

reset
export FAKE_ANSWER=print
run start "$D" off codex
wait_until '[ -f "$D/codex-r1.md" ] && ! alive "$(pid_of codex)"'
run send "$D" 2
run wait "$D" 2
printf 'The verdict\n' >"$D/conclusion.md"
run conclude "$D"
check "a CLI-only council never calls the chat" '[ $RC -eq 0 ] && no_chat && [ ! -e "$D/chat" ]'

reset
export REX_BLOCK=block:1 FAKE_JOIN=all FAKE_CHAT=fail
run start "$D" auto codex
check "a failed round 1 post leaves the Hub members on their files" \
	'[ $RC -eq 0 ] && err_has "posting round 1 to the chat failed; the Hub agents use their answer files: chat: the watcher is down" && [ ! -e "$D/chat" ]'
run send "$D" 2
check "and send uses hub_send for them" '[ $RC -eq 0 ] && log_has "hub_send id=codex-1" rex'

reset
export REX_BLOCK=block:1 FAKE_JOIN=all
run start "$D" auto codex agy
FAKE_CHAT=fail run send "$D" 2
check "a failed round post exits 2 naming each member" \
	'[ $RC -eq 2 ] && err_has "chat post to codex failed: chat: the watcher is down" && err_has "chat post to agy failed"'
answer codex-r1 'STATUS: DONE'
answer agy-r1 'STATUS: DONE'
cp "$D/codex-r1.md" "$T/codex-r1.before"
: >"$T/state/chat.log"
FAKE_CHAT=fail run wait "$D" 1
check "a failed chat read is skipped" \
	'[ $RC -eq 0 ] && chat_has "read --thread m1 --round 1 --json" && cmp -s "$D/codex-r1.md" "$T/codex-r1.before" &&
	[ -z "$(ls -A "$D" | grep "^\.chat\.")" ]'

reset
export FAKE_HUB=up
run start "$D" on codex
check "no REX_BLOCK passes no parent" '[ $RC -eq 0 ] && log_has "announce=false" rex && ! log_has "parent=" rex'

# The skill text: Claude Code fills each option placeholder, and a bare
# placeholder start without its closing brace swallows the ones after it.
reset
RC=0
SKILL_DIR="$(dirname "$SCRIPT")/../skills/council"
SKILL="$SKILL_DIR/SKILL.md"
count() { grep -oE "$1" "$2" | wc -l | tr -d ' '; }
for opt in reviewer third_opinion use_hub; do
	check "the skill names \${user_config.$opt} once" \
		'[ "$(count "\\\$\\{user_config\\.$opt\\}" "$SKILL")" -eq 1 ]'
done
check "the skill has no bare placeholder start" \
	'[ "$(count "\\\$\\{user_config\\." "$SKILL")" -eq 3 ] && [ "$(count "\\\$\\{user_config\\.[a-z_]+\\}" "$SKILL")" -eq 3 ]'

subs=$(grep -oE 'council\.sh" [a-z]+' "$SKILL" | sed 's/.* //' | sort -u | tr '\n' ' ')
check "the skill uses start, send, wait, stop and conclude" '[ "$subs" = "conclude send start stop wait " ]'
bad=
for s in $subs; do
	grep -qE "^$s\) cmd_" "$SCRIPT" || bad="$bad $s"
done
check "every council.sh subcommand the skill uses exists" '[ -z "$bad" ]'

missing=
for p in question round-1 round; do
	grep -qF "skills/council/prompts/$p.md" "$SKILL" && [ -f "$SKILL_DIR/prompts/$p.md" ] || missing="$missing $p"
done
check "the skill reads every template and each one exists" '[ -z "$missing" ]'
tokens() { grep -ohE '\{\{[A-Z_]+\}\}' "$@" | sort -u; }
check "the templates' placeholders are the ones the skill fills" \
	'[ "$(tokens "$SKILL_DIR"/prompts/*.md)" = "$(tokens "$SKILL")" ]'
check "round 1 ends with STATUS: DONE, later rounds with AGREE or OPEN" \
	'grep -q "^STATUS: DONE$" "$SKILL_DIR/prompts/round-1.md" &&
	grep -q "^STATUS: AGREE$" "$SKILL_DIR/prompts/round.md" && grep -q "^STATUS: OPEN — " "$SKILL_DIR/prompts/round.md"'
check "the templates name no agent's answer file" \
	'! grep -qE "(agy|codex|claude|pi|opencode|cursor|chair)-r[0-9N]" "$SKILL_DIR"/prompts/*.md'

[ "$FAILED" -eq 0 ] || { echo "some tests failed"; exit 1; }
echo "all tests passed"
