#!/bin/sh
# Runs run-wrapper.sh with a fake agent and a fake `rex` on PATH:
#   sh rex-flow/test-wrapper.sh
# Checks are eval-ed strings, so their variables expand when they run.
# shellcheck disable=SC2016,SC2034
set -u

HERE=$(cd "$(dirname "$0")" && pwd)
WRAPPER="$HERE/run-wrapper.sh"
TMP=$(mktemp -d "${TMPDIR:-/tmp}/rex-hub-wrapper.XXXXXX")
trap 'rm -rf "$TMP"' EXIT

mkdir -p "$TMP/bin" "$TMP/state"
cat > "$TMP/bin/rex" <<'EOF'
#!/bin/sh
printf '%s\n' "$*" >> "$REX_LOG"
case "$*" in
	*claude-stream.lua*)
		[ -z "${STREAM_FAIL:-}" ] || exit 1
		sed 's/^/shown: /'
		echo "streamed answer" > "${4#out=}"
		exit 0
		;;
esac
[ -z "${REX_HANG:-}" ] || sleep 30
EOF
cat > "$TMP/bin/agent" <<'EOF'
#!/bin/sh
printf '%s\n' "${OSC7577_TOKEN-unset}" > "$TOKEN_FILE"
echo "the answer"
echo "a warning" >&2
case "$1" in
	fail) exit 3 ;;
	hang) sleep 30 ;;
	nap) sleep 1 ;;
	claimed) printf 'timeout 124 0\n' > "$CLAIM_FILE" ;;
esac
exit 0
EOF
chmod +x "$TMP/bin/rex" "$TMP/bin/agent"

PATH="$TMP/bin:$PATH"
REX_LOG="$TMP/rex.log"
TOKEN_FILE="$TMP/token"
OSC7577_TOKEN=secret
export PATH REX_LOG TOKEN_FILE OSC7577_TOKEN

LABEL="Hub: claude · test"
LABEL_B64=$(printf '%s' "$LABEL" | base64 | tr -d '\n')
ESC=$(printf '\033')

failures=0
pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }
check() { if eval "$2"; then pass "$1"; else fail "$1"; fi; }

# The watchdog ends the wrapper's whole process group, so each run gets its own.
set -m
# MODE sets the run's mode (oneshot by default); STREAM=1 passes --claude-stream; WORK sets the work dir; BROKEN=1 runs with stdout a pipe nobody reads, as
# for a terminal that went away; HUP=1 hangs up the wrapper once the agent
# has started.
run() {
	run_id=$1
	timeout=$2
	shift 2
	rm -f "$REX_LOG" "$TOKEN_FILE"
	if [ "${BROKEN:-0}" = 1 ]; then
		rm -f "$TMP/fifo"
		mkfifo "$TMP/fifo"
		: <"$TMP/fifo" &
		"$WRAPPER" "$TMP/state" "$run_id" "${MODE:-oneshot}" "${WORK:-$TMP}" "$timeout" "$LABEL" ${STREAM:+--claude-stream} -- "$@" \
			</dev/null >"$TMP/fifo" 2>/dev/null &
	else
		# A runner that ignores SIGHUP passes that on, and a shell can't trap
		# a signal ignored on entry.
		perl -e '$SIG{HUP} = "DEFAULT"; exec @ARGV' "$WRAPPER" "$TMP/state" "$run_id" "${MODE:-oneshot}" "${WORK:-$TMP}" "$timeout" "$LABEL" ${STREAM:+--claude-stream} -- "$@" \
			</dev/null >"$TMP/$run_id.term" 2>/dev/null &
	fi
	pid=$!
	if [ "${HUP:-0}" = 1 ]; then
		n=0
		while [ ! -s "$TOKEN_FILE" ] && [ "$n" -lt 50 ]; do
			sleep 0.1
			n=$((n + 1))
		done
		kill -HUP "$pid"
	fi
	wait "$pid"
	code=$?
	# What the wrapper left behind (a hung-up agent) goes with its group.
	kill -KILL -- "-$pid" 2>/dev/null || true
}

working="${ESC}]7501;state=working:id=hub:app=rex-hub:msg=$LABEL_B64"

run ok 0 agent
check "success: exit code 0" '[ "$code" -eq 0 ]'
check "success: exit recorded as done" 'grep -q "^done 0 " "$TMP/state/ok.exit"'
check "success: token unset in the agent" '[ "$(cat "$TOKEN_FILE")" = unset ]'
check "success: working reported to the terminal" 'grep -qF "$working" "$TMP/ok.term"'
check "success: done reported to the terminal" 'grep -qF "${ESC}]7501;state=done:id=hub:app=rex-hub:msg=$LABEL_B64" "$TMP/ok.term"'
check "success: answer shows in the terminal" 'grep -q "the answer" "$TMP/ok.term"'
check "success: answer saved" '[ "$(cat "$TMP/state/ok.md")" = "the answer" ]'
check "success: no status in the saved answer" '! grep -q 7501 "$TMP/state/ok.md" "$TMP/state/ok.err"'
check "success: hub_status poked" '[ "$(cat "$REX_LOG")" = "--autostart=false do hub_status id=ok" ]'

run bad 0 agent fail
check "failure: exit code 3" '[ "$code" -eq 3 ]'
check "failure: exit recorded as failed" 'grep -q "^failed 3 " "$TMP/state/bad.exit"'
check "failure: error reported to the terminal" 'grep -qF "${ESC}]7501;state=error:id=hub:app=rex-hub:msg=$LABEL_B64" "$TMP/bad.term"'
check "failure: no status in the saved answer" '! grep -q 7501 "$TMP/state/bad.md"'
check "failure: stderr saved before the end is recorded" '[ "$(cat "$TMP/state/bad.err")" = "a warning" ] && [ ! -e "$TMP/state/bad.err.busy" ]'
check "failure: hub_status poked" '[ "$(cat "$REX_LOG")" = "--autostart=false do hub_status id=bad" ]'

run slow 1 agent hang
check "timeout: exit recorded as timeout" 'grep -q "^timeout 124 " "$TMP/state/slow.exit"'
check "timeout: error reported to the terminal" 'grep -qF "${ESC}]7501;state=error:id=hub:app=rex-hub:msg=$LABEL_B64" "$TMP/slow.term"'
check "timeout: no status in the saved answer" '! grep -q 7501 "$TMP/state/slow.md"'
check "timeout: hub_status poked" 'grep -qx -- "--autostart=false do hub_status id=slow" "$REX_LOG"'
# The watchdog sends the last KILL two seconds after the timeout.
sleep 3

WORK="$TMP/missing"
run nowork 0 agent
unset WORK
check "no work dir: exit code 1" '[ "$code" -eq 1 ]'
check "no work dir: exit recorded as failed" 'grep -q "^failed 1 " "$TMP/state/nowork.exit"'
check "no work dir: error reported to the terminal" 'grep -qF "${ESC}]7501;state=error:id=hub:app=rex-hub:msg=$LABEL_B64" "$TMP/nowork.term"'
check "no work dir: hub_status poked" '[ "$(cat "$REX_LOG")" = "--autostart=false do hub_status id=nowork" ]'

HUP=1
run hup 0 agent hang
unset HUP
check "hang-up: exit code 129" '[ "$code" -eq 129 ]'
check "hang-up: exit recorded as stopped" 'grep -q "^stopped 129 " "$TMP/state/hup.exit"'
check "hang-up: hub_status poked" 'grep -qx -- "--autostart=false do hub_status id=hup" "$REX_LOG"'

MODE=interactive
run chat 0 agent
unset MODE
check "interactive: exit recorded as done" 'grep -q "^done 0 " "$TMP/state/chat.exit"'
check "interactive: no working reported, the agent reports its own state" '! grep -qF "state=working" "$TMP/chat.term"'
check "interactive: done reported to the terminal" 'grep -qF "${ESC}]7501;state=done:id=hub:app=rex-hub:msg=$LABEL_B64" "$TMP/chat.term"'
check "interactive: no answer file" '[ ! -e "$TMP/state/chat.md" ]'
check "interactive: hub_status poked" '[ "$(cat "$REX_LOG")" = "--autostart=false do hub_status id=chat" ]'

REX_HANG=1
export REX_HANG
started=$(date +%s)
run stuck 0 agent
unset REX_HANG
check "stuck server: exit code 0" '[ "$code" -eq 0 ]'
check "stuck server: the poke gives up within seconds" '[ $(($(date +%s) - started)) -lt 10 ]'

# The agent ends before its deadline, which passes while the poke hangs.
REX_HANG=1
export REX_HANG
run late 2 agent nap
unset REX_HANG
check "done near the deadline: exit code 0" '[ "$code" -eq 0 ]'
check "done near the deadline: exit recorded as done" 'grep -q "^done 0 " "$TMP/state/late.exit"'
check "done near the deadline: no error reported" '! grep -qF "state=error" "$TMP/late.term"'

# The watchdog records the timeout just as the agent ends on its own.
CLAIM_FILE="$TMP/state/claimed.exit"
export CLAIM_FILE
run claimed 0 agent claimed
check "timeout claimed first: exit record kept" 'grep -q "^timeout 124 " "$TMP/state/claimed.exit"'
check "timeout claimed first: no done reported" '! grep -qF "state=done" "$TMP/claimed.term"'

# A folder in the answer's place: tee can't save it.
mkdir -p "$TMP/state/nosave.md"
run nosave 0 agent
check "answer not saved: exit code not 0" '[ "$code" -ne 0 ]'
check "answer not saved: exit recorded as failed" 'grep -q "^failed [1-9][0-9]* " "$TMP/state/nosave.exit"'
check "answer not saved: error reported to the terminal" 'grep -qF "${ESC}]7501;state=error:id=hub:app=rex-hub:msg=$LABEL_B64" "$TMP/nosave.term"'

STREAM=1
run stream 0 agent
check "stream: exit recorded as done" 'grep -q "^done 0 " "$TMP/state/stream.exit"'
check "stream: the filter's text shows in the terminal" 'grep -q "shown: the answer" "$TMP/stream.term"'
check "stream: the filter's answer is the saved one" '[ "$(cat "$TMP/state/stream.md")" = "streamed answer" ]'
check "stream: stderr still saved" '[ "$(cat "$TMP/state/stream.err")" = "a warning" ]'
run streambad 0 agent fail
check "stream: the agent's exit code is kept" 'grep -q "^failed 3 " "$TMP/state/streambad.exit"'
STREAM_FAIL=1
export STREAM_FAIL
run streamlost 0 agent
unset STREAM STREAM_FAIL
check "stream: a failed filter fails the run" 'grep -q "^failed [1-9][0-9]* " "$TMP/state/streamlost.exit"'

BROKEN=1
run closed 0 agent
unset BROKEN
check "closed terminal: exit code 0" '[ "$code" -eq 0 ]'
check "closed terminal: exit recorded as done" 'grep -q "^done 0 " "$TMP/state/closed.exit"'
check "closed terminal: answer saved" '[ "$(cat "$TMP/state/closed.md")" = "the answer" ]'

if [ "$failures" -gt 0 ]; then
	printf '%s check(s) failed\n' "$failures"
	exit 1
fi
echo "all wrapper checks passed"
