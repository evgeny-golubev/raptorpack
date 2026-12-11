#!/bin/sh
# Tests for scripts/review-with.sh with fake rex and agent CLIs on PATH, and
# checks that the commands and actions the skills name exist.
# shellcheck disable=SC2016,SC2034
set -u

SCRIPT="$(cd "$(dirname "$0")" && pwd)/scripts/review-with.sh"
T=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$T"' EXIT
FAILED=0

mkdir -p "$T/bin" "$T/nobin"
printf 'Review the diff from git diff main...HEAD\n' >"$T/prompt"

# Fake rex: the run's saved answer is $FAKE_DIR/hub-out. FAKE_HUB=up|down, FAKE_RUN=ok|fail|noid|noblock, FAKE_FINAL=end
# status, FAKE_LOST=number of first hub_status calls that fail,
# FAKE_RUNNING=number of hub_status calls that still say running,
# FAKE_WAIT=ok|timeout|closed|down|hang (rex wait exits 0, 1, 3, 4 or blocks
# with its PID in $FAKE_DIR/wait.pid).
cat >"$T/bin/rex" <<'EOF'
#!/bin/sh
printf '%s\n' "$*" >>"$FAKE_DIR/rex.log"
if [ "$1" = wait ]; then
	case ${FAKE_WAIT:-ok} in
	timeout) exit 1 ;;
	closed) exit 3 ;;
	down) exit 4 ;;
	hang) echo $$ >"$FAKE_DIR/wait.pid"; exec sleep 30 ;;
	esac
	exit 0
fi
shift
action=$1
shift
case $action in
hub_status)
	[ "${FAKE_HUB:-up}" = up ] || { echo "hub_status is not registered" >&2; exit 1; }
	if [ $# -eq 0 ]; then echo '{"runs":[]}'; exit 0; fi
	n=$(cat "$FAKE_DIR/polls" 2>/dev/null || echo 0)
	echo $((n + 1)) >"$FAKE_DIR/polls"
	[ "$n" -ge "${FAKE_LOST:-0}" ] || exit 1
	if [ "$n" -lt "${FAKE_RUNNING:-0}" ]; then
		echo '{"id":"agy-1","status":"running"}'
	else
		printf '{"id":"agy-1","status":"%s","result_file":"%s"}\n' "${FAKE_FINAL:-done}" "$FAKE_DIR/hub-out"
	fi
	;;
hub_run)
	[ "${FAKE_RUN:-ok}" != fail ] || { echo "hub_run: could not open floating layer" >&2; exit 1; }
	[ "${FAKE_RUN:-ok}" != noid ] || { echo '{}'; exit 0; }
	for a in "$@"; do
		case $a in task=*) printf '%s' "${a#task=}" >"$FAKE_DIR/task" ;; esac
	done
	if [ "${FAKE_RUN:-ok}" = noblock ]; then
		echo '{"id":"agy-1","status":"running"}'
	else
		echo '{"id":"agy-1","status":"running","block_id":"block-9"}'
	fi
	;;
hub_read)
	/usr/bin/jq -n --arg o "$(tail -c 32000 "$FAKE_DIR/hub-out")" '{id:"agy-1",output:$o}'
	;;
hub_stop) echo '{"id":"agy-1","status":"stopped"}' ;;
esac
EOF

# Fake agent CLIs: log argv to $FAKE_DIR/<name>.log, print $FAKE_DIR/agy-out
# and $FAKE_DIR/agy-err; with FAKE_SLEEP, wait on a child sleep whose PID
# goes to $FAKE_DIR/child.pid; FAKE_DEAF ignores TERM, in the child too.
cat >"$T/bin/agy" <<'EOF'
#!/bin/sh
[ -n "${FAKE_DEAF:-}" ] && trap '' TERM
printf '%s\n' "$*" >>"$FAKE_DIR/${0##*/}.log"
[ -f "$FAKE_DIR/agy-err" ] && cat "$FAKE_DIR/agy-err" >&2
if [ "${FAKE_SLEEP:-0}" -gt 0 ]; then
	sleep "$FAKE_SLEEP" &
	echo $! >"$FAKE_DIR/child.pid"
	wait
fi
[ -f "$FAKE_DIR/agy-out" ] && cat "$FAKE_DIR/agy-out"
exit "${FAKE_RC:-0}"
EOF
chmod +x "$T/bin/rex" "$T/bin/agy"
for a in codex claude pi opencode cursor-agent; do ln -s agy "$T/bin/$a"; done

# Each case gets fresh state; run_case <use_hub> [agent] runs the script.
reset() {
	rm -rf "$T/state"
	mkdir -p "$T/state"
	unset FAKE_HUB FAKE_RUN FAKE_FINAL FAKE_LOST FAKE_RUNNING FAKE_WAIT FAKE_SLEEP FAKE_DEAF FAKE_RC REX_BLOCK
	export FAKE_DIR="$T/state" REVIEW_TIMEOUT=30
	BINDIR=$T/bin
}

run_case() {
	(cd "$T/state" && PATH="$BINDIR:/usr/bin:/bin" sh "$SCRIPT" "${2:-agy}" "$1" "$T/prompt" \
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
		FAILED=1
	fi
}

out_has() { grep -q "$1" "$T/state/stdout"; }
err_has() { grep -q "$1" "$T/state/stderr"; }
log_has() { grep -q "$1" "$T/state/$2.log" 2>/dev/null; }

reset
export REX_BLOCK=block:1
echo 'MAJOR a.go:3 — hub finding — fix' >"$T/state/hub-out"
run_case auto
check "auto with Hub up uses Hub and prints its review" \
	'[ $RC -eq 0 ] && out_has "hub finding" && ! log_has . agy && grep -q "git diff main...HEAD" "$T/state/task"'
check "Hub waits on the run's block, then checks its status once" \
	'log_has "^wait --for 40s block-9$" rex && [ "$(grep -c "hub_status id=agy-1" "$T/state/rex.log")" -eq 1 ]'
check "hub_run gets the working dir, wait=false and the timeout" \
	'log_has "cwd=$T/state wait=false timeout=30$" rex'
check "a done Hub review is read from its saved answer, not hub_read" '! log_has hub_read rex'

reset
export REX_BLOCK=block:1
{
	echo 'MAJOR a.go:3 — first finding — fix'
	i=0
	while [ $i -lt 700 ]; do
		echo "MINOR b.go:$i — filler finding that makes the review long — fix"
		i=$((i + 1))
	done
	echo 'MINOR z.go:9 — last finding — fix'
} >"$T/state/hub-out"
run_case auto
check "a long Hub review is printed whole" \
	'[ $RC -eq 0 ] && cmp -s "$T/state/stdout" "$T/state/hub-out"'

reset
export REX_BLOCK=block:1
echo 'MAJOR a.go:3 — hub finding — fix' >"$T/state/hub-out"
run_case auto cursor
check "a Cursor review through Hub is read-only" \
	'[ $RC -eq 0 ] && out_has "hub finding" && log_has "agent=cursor .* timeout=30 readonly=true$" rex'

reset
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case auto
check "auto without REX_BLOCK uses the CLI" \
	'[ $RC -eq 0 ] && out_has "cli finding" && ! log_has . rex && log_has "^-p Review the diff" agy'

reset
export REX_BLOCK=block:1 FAKE_HUB=down
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case auto
check "auto with Hub not registered uses the CLI" \
	'[ $RC -eq 0 ] && out_has "cli finding" && ! log_has hub_run rex'

reset
export REX_BLOCK=block:1
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case off
check "use_hub=off uses the CLI even with Hub up" \
	'[ $RC -eq 0 ] && out_has "cli finding" && ! log_has . rex'

reset
export FAKE_RUN=fail
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case on
check "use_hub=on with hub_run failing exits 3" \
	'[ $RC -eq 3 ] && err_has "hub_run failed: hub_run: could not open floating layer" && ! log_has . agy'

reset
export FAKE_RUN=noid
run_case on
check "use_hub=on with no run id exits 3" '[ $RC -eq 3 ] && err_has "no run id" && ! log_has . agy'

reset
export REX_BLOCK=block:1 FAKE_RUN=noid
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case auto
check "auto with no run id falls back to the CLI" \
	'[ $RC -eq 0 ] && out_has "cli finding" && err_has "no run id; running the agy CLI instead"'

reset
export REX_BLOCK=block:1 FAKE_RUN=noblock
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case auto
check "auto with no block id stops the run and falls back to the CLI" \
	'[ $RC -eq 0 ] && out_has "cli finding" && err_has "no block id" && log_has "hub_stop id=agy-1" rex && ! log_has "^wait" rex'

reset
export FAKE_WAIT=closed
echo 'MAJOR a.go:3 — hub finding — fix' >"$T/state/hub-out"
run_case on
check "a block already closed (wait exit 3) is read from hub_status" \
	'[ $RC -eq 0 ] && out_has "hub finding" && ! log_has hub_stop rex'

reset
export FAKE_WAIT=down FAKE_LOST=1
run_case on
check "wait exit 4 with no status names the unreachable server" \
	'[ $RC -eq 3 ] && err_has "Rex server unreachable" && log_has "hub_stop id=agy-1" rex'

reset
export FAKE_WAIT=down FAKE_RUNNING=1000
run_case on
check "wait exit 4 with the run still going stops it and names the server" \
	'[ $RC -eq 3 ] && err_has "Rex server unreachable" && log_has "hub_stop id=agy-1" rex'

reset
export REX_BLOCK=block:1 FAKE_WAIT=down FAKE_RUNNING=1000
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case auto
check "auto with an unreachable server falls back to the CLI" \
	'[ $RC -eq 0 ] && out_has "cli finding" && err_has "Rex server unreachable; running the agy CLI instead"'

reset
export REX_BLOCK=block:1 FAKE_WAIT=down
echo 'MAJOR a.go:3 — hub finding — fix' >"$T/state/hub-out"
run_case auto
check "wait exit 4 from the agent itself still reads a done run" \
	'[ $RC -eq 0 ] && out_has "hub finding" && ! log_has . agy'

reset
export FAKE_LOST=1
run_case on
check "a failed status after the wait stops the run and exits 3" \
	'[ $RC -eq 3 ] && err_has "hub_status failed" && log_has "hub_stop id=agy-1" rex'

reset
export REX_BLOCK=block:1
echo 'looks fine' >"$T/state/hub-out"
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case auto
check "Hub done without findings exits 5 without a CLI run" \
	'[ $RC -eq 5 ] && err_has "no findings" && ! out_has . && ! log_has . agy'

reset
BINDIR=$T/nobin
run_case on
check "use_hub=on without rex exits 3" '[ $RC -eq 3 ] && err_has "rex is not installed"'

reset
export REX_BLOCK=block:1 FAKE_FINAL=failed
echo 'Error: permission denied for command(git)' >"$T/state/hub-out"
echo 'NO ISSUES FOUND' >"$T/state/agy-out"
run_case auto
check "Hub failed in auto falls back to the CLI once" \
	'[ $RC -eq 0 ] && out_has "NO ISSUES FOUND" && [ "$(wc -l <"$T/state/agy.log")" -eq 1 ] && err_has "agy-1 failed: Error: permission denied"'
check "Hub stderr is never printed as the review" '! out_has "permission denied"'

reset
export FAKE_FINAL=failed
echo 'CRITICAL x.go:1 — looks like a finding — fix' >"$T/state/hub-out"
run_case on
check "Hub failed with use_hub=on exits 3 without printing its output" \
	'[ $RC -eq 3 ] && ! out_has . && err_has "agy-1 failed" && ! log_has . agy'

reset
export FAKE_FINAL=stopped
: >"$T/state/hub-out"
run_case on
check "Hub stopped with use_hub=on exits 3" '[ $RC -eq 3 ] && err_has "agy-1 stopped"'

reset
export REX_BLOCK=block:1 FAKE_FINAL=timeout
: >"$T/state/hub-out"
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case auto
check "Hub's own timeout exits 4 without a CLI run" '[ $RC -eq 4 ] && err_has "timed out" && ! log_has . agy'

reset
export FAKE_WAIT=timeout FAKE_RUNNING=1000 REVIEW_TIMEOUT=1
run_case on
check "Hub run still going after the wait is stopped, exit 4" \
	'[ $RC -eq 4 ] && log_has "^wait --for 11s block-9$" rex && log_has "hub_stop id=agy-1" rex && err_has "still running"'

reset
export FAKE_WAIT=hang
(cd "$T/state" && PATH="$BINDIR:/usr/bin:/bin" exec sh "$SCRIPT" agy on "$T/prompt" \
	>"$T/state/stdout" 2>"$T/state/stderr") &
pid=$!
i=0
until [ -s "$T/state/wait.pid" ] || [ $i -ge 50 ]; do
	sleep 0.1
	i=$((i + 1))
done
kill -TERM "$pid"
wait "$pid"
RC=$?
waiter=$(cat "$T/state/wait.pid" 2>/dev/null)
i=0
while [ -n "$waiter" ] && kill -0 "$waiter" 2>/dev/null && [ $i -lt 20 ]; do
	sleep 0.1
	i=$((i + 1))
done
check "an interrupt during the wait stops the Hub run" '[ $RC -eq 130 ] && log_has "hub_stop id=agy-1" rex'
check "an interrupt during the wait kills the waiter" '[ -n "$waiter" ] && ! kill -0 "$waiter" 2>/dev/null'
[ -n "$waiter" ] && kill "$waiter" 2>/dev/null

for bad in 10m 08; do
	reset
	export REX_BLOCK=block:1 REVIEW_TIMEOUT=$bad
	run_case on
	check "REVIEW_TIMEOUT=$bad exits 1 before any run" '[ $RC -eq 1 ] && err_has "REVIEW_TIMEOUT must be" && ! log_has hub_run rex'
done

reset
export REVIEW_TIMEOUT=1 FAKE_SLEEP=5
echo 'still thinking' >"$T/state/agy-err"
run_case off
check "CLI timeout exits 4 with the last stderr line" '[ $RC -eq 4 ] && err_has "timed out after 1s: still thinking"'
i=0
while kill -0 "$(cat "$T/state/child.pid")" 2>/dev/null && [ $i -lt 20 ]; do
	sleep 0.1
	i=$((i + 1))
done
check "CLI timeout kills the agent's child processes" '! kill -0 "$(cat "$T/state/child.pid")" 2>/dev/null'

reset
export REVIEW_TIMEOUT=1 FAKE_SLEEP=30 FAKE_DEAF=1
run_case off
i=0
while kill -0 "$(cat "$T/state/child.pid")" 2>/dev/null && [ $i -lt 20 ]; do
	sleep 0.1
	i=$((i + 1))
done
check "CLI timeout kills an agent that ignores TERM" '[ $RC -eq 4 ] && ! kill -0 "$(cat "$T/state/child.pid")" 2>/dev/null'

reset
printf 'Loading\nError: command(git diff) is not allowed in print mode\n' >"$T/state/agy-err"
run_case off
check "empty output exits 5 with the last stderr line" \
	'[ $RC -eq 5 ] && err_has "empty output: Error: command(git diff) is not allowed"'

reset
echo 'The code looks fine to me.' >"$T/state/agy-out"
run_case off
check "output without findings or marker exits 5" '[ $RC -eq 5 ] && err_has "no findings" && ! out_has .'

reset
export FAKE_RC=1
echo 'boom' >"$T/state/agy-err"
run_case off
check "agent failing with no review exits 5" '[ $RC -eq 5 ] && err_has "exited with 1: boom"'

reset
export FAKE_RC=1
echo 'MAJOR a.go:1 — x — y' >"$T/state/agy-out"
run_case off
check "agent failing with a valid review prints it" '[ $RC -eq 0 ] && out_has MAJOR'

for case in 'codex:^exec Review the diff' 'claude:^-p Review the diff' 'pi:^-p Review the diff' 'opencode:^run Review the diff'; do
	reset
	echo 'NO ISSUES FOUND' >"$T/state/agy-out"
	run_case off "${case%%:*}"
	check "${case%%:*} CLI gets its print-mode arguments" \
		'[ $RC -eq 0 ] && out_has "NO ISSUES FOUND" && log_has "${case#*:}" "${case%%:*}"'
done

reset
echo 'MINOR c.go:4 — cursor finding — fix' >"$T/state/agy-out"
run_case off cursor
check "cursor runs cursor-agent read-only in print mode and prints its review" \
	'[ $RC -eq 0 ] && out_has "cursor finding" && log_has "^-p --trust --mode ask Review the diff" cursor-agent'
reset
BINDIR=$T/nobin
run_case off codex
check "missing agent exits 2" '[ $RC -eq 2 ] && err_has "codex is not installed"'

reset
BINDIR=$T/nobin
run_case off cursor
check "missing cursor names cursor-agent" '[ $RC -eq 2 ] && err_has "cursor-agent is not installed"'

reset
run_case off gemini
check "unknown agent exits 2" '[ $RC -eq 2 ] && err_has "unknown agent"'

reset
run_case maybe
check "bad use_hub exits 1" '[ $RC -eq 1 ]'

reset
printf 'NO ISSUES FOUND\n' >"$T/state/agy-out"
run_case '${user_config.use_hub}' '${user_config.reviewer}'
check "unset options fall back to agy and auto" '[ $RC -eq 0 ] && log_has "Review the diff" agy'

reset
(cd "$T/state" && PATH="$BINDIR:/usr/bin:/bin" sh "$SCRIPT" agy off "$T/missing" >"$T/state/stdout" 2>"$T/state/stderr")
RC=$?
check "missing prompt file exits 1" '[ $RC -eq 1 ] && err_has "cannot read prompt file"'

reset
(cd "$T/state" && PATH="$BINDIR:/usr/bin:/bin" sh "$SCRIPT" agy off >"$T/state/stdout" 2>"$T/state/stderr")
RC=$?
check "two arguments exit 1 with usage" '[ $RC -eq 1 ] && err_has "usage"'

reset
printf '## Review\n\n- **CRITICAL** file:1 — broken — fix it\n' >"$T/state/agy-out"
run_case off
check "markdown-decorated findings are accepted" '[ $RC -eq 0 ] && out_has "\*\*CRITICAL\*\*"'

reset
export REX_BLOCK=block:1
printf '1. `MAJOR` b.go:2 — slow — cache it\n' >"$T/state/hub-out"
run_case auto
check "markdown-decorated Hub findings are accepted" '[ $RC -eq 0 ] && out_has "MAJOR"'

PLUGIN=$(dirname "$(dirname "$SCRIPT")")
ROOT=$(cd "$PLUGIN/../.." && pwd)
reset
RC=0
: >"$T/state/stdout"
: >"$T/state/stderr"
check "the rex-hub skill ships in rex-flow" '[ -f "$PLUGIN/skills/rex-hub/SKILL.md" ]'
check "nothing refers to the old rex-hub plugin" \
	'! grep -rn --exclude=test.sh "plugins/rex-hub" "$ROOT/.claude-plugin" "$ROOT/plugins" "$ROOT/README.md"'

# The commands and actions the skills name must exist.
CHAT=$ROOT/rex-flow/chat
COUNCIL=$PLUGIN/scripts/council.sh
INIT=$ROOT/rex-flow/init.lua
skill_text() { cat "$PLUGIN"/skills/*/SKILL.md "$PLUGIN"/skills/*/prompts/*.md; }
words() { tr ' ' '\n' | grep . | sort -u; }
# missing <used> <known>: prints the used words that aren't known; false when none.
missing() {
	printf '%s\n' "$2" >"$T/known"
	printf '%s\n' "$1" | grep -vxF -f "$T/known" | grep .
}

chat_used=$(skill_text | grep -oE 'rex-flow/chat [a-z]+' | sed 's/.* //' | words)
chat_known=$(grep -m 1 -E '^[a-z]+( \| [a-z]+)*\) ;;$' "$CHAT" | sed 's/).*//; s/|//g' | words)
check "the skills name every chat subcommand" \
	'[ "$(printf "%s\n" "$chat_used" | tr "\n" " ")" = "post read wait who " ]'
check "every chat subcommand the skills name exists" '[ -n "$chat_known" ] && ! missing "$chat_used" "$chat_known"'

chat_flags=$(skill_text | grep 'rex-flow/chat ' | grep -oE -- '--[a-z]+' | words)
check "the skills name chat options" 'printf "%s\n" "$chat_flags" | grep -qx -- --reply'
bad_flags=$(for f in $chat_flags; do grep -qE -- "[[:space:]]$f( \||\))" "$CHAT" || echo "$f"; done)
check "every chat option the skills name exists" '[ -z "$bad_flags" ] || { echo "unknown: $bad_flags"; false; }'

council_used=$(skill_text | grep -oE 'council\.sh"? [a-z]+' | sed 's/.* //' | words)
council_known=$(grep -oE '^[a-z]+\) cmd_[a-z]+' "$COUNCIL" | sed 's/).*//' | words)
check "the skills name council.sh conclude" 'printf "%s\n" "$council_used" | grep -qx conclude'
check "every council.sh subcommand the skills name exists" \
	'[ -n "$council_known" ] && ! missing "$council_used" "$council_known"'

hub_used=$(skill_text | grep -oE '(^|[^a-z_])hub_[a-z_]+' | sed -E 's/^[^h]//' | words)
hub_known=$(grep -oE 'name = "hub_[a-z_]+"' "$INIT" | sed 's/.*"\(hub_[a-z_]*\)"/\1/' | words)
check "the skills name hub_dock and hub_float" \
	'printf "%s\n" "$hub_used" | grep -qx hub_dock && printf "%s\n" "$hub_used" | grep -qx hub_float'
check "every hub action the skills name exists" '[ -n "$hub_known" ] && ! missing "$hub_used" "$hub_known"'

[ "$FAILED" -eq 0 ] || { echo "some tests failed"; exit 1; }
echo "all tests passed"
