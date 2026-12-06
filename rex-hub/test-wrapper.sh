#!/bin/sh
# Runs run-wrapper.sh with a fake agent and a fake `rex` on PATH:
#   sh rex-hub/test-wrapper.sh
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
EOF
cat > "$TMP/bin/agent" <<'EOF'
#!/bin/sh
printf '%s\n' "${OSC7577_TOKEN-unset}" > "$TOKEN_FILE"
echo "the answer"
echo "a warning" >&2
case "$1" in
	fail) exit 3 ;;
	hang) sleep 30 ;;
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
run() {
	run_id=$1
	timeout=$2
	shift 2
	rm -f "$REX_LOG" "$TOKEN_FILE"
	"$WRAPPER" "$TMP/state" "$run_id" oneshot "$TMP" "$timeout" "$LABEL" -- "$@" \
		</dev/null >"$TMP/$run_id.term" 2>/dev/null &
	wait $!
	code=$?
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
check "success: hub_status poked" '[ "$(cat "$REX_LOG")" = "do hub_status id=ok" ]'

run bad 0 agent fail
check "failure: exit code 3" '[ "$code" -eq 3 ]'
check "failure: exit recorded as failed" 'grep -q "^failed 3 " "$TMP/state/bad.exit"'
check "failure: error reported to the terminal" 'grep -qF "${ESC}]7501;state=error:id=hub:app=rex-hub:msg=$LABEL_B64" "$TMP/bad.term"'
check "failure: no status in the saved answer" '! grep -q 7501 "$TMP/state/bad.md"'
check "failure: hub_status poked" '[ "$(cat "$REX_LOG")" = "do hub_status id=bad" ]'

run slow 1 agent hang
check "timeout: exit recorded as timeout" 'grep -q "^timeout 124 " "$TMP/state/slow.exit"'
check "timeout: error reported to the terminal" 'grep -qF "${ESC}]7501;state=error:id=hub:app=rex-hub:msg=$LABEL_B64" "$TMP/slow.term"'
check "timeout: no status in the saved answer" '! grep -q 7501 "$TMP/state/slow.md"'
check "timeout: hub_status poked" 'grep -qx "do hub_status id=slow" "$REX_LOG"'
# The watchdog sends the last KILL two seconds after the timeout.
sleep 3

if [ "$failures" -gt 0 ]; then
	printf '%s check(s) failed\n' "$failures"
	exit 1
fi
echo "all wrapper checks passed"
