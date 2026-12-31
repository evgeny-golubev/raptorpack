#!/bin/sh
# Tests for scripts/review-with.sh with fake raptorpack, rex and agent CLIs on
# PATH, and checks that the commands and options the skills name exist in
# raptorpack's help.
# shellcheck disable=SC2016,SC2034
set -u

SCRIPT="$(cd "$(dirname "$0")" && pwd)/scripts/review-with.sh"
PLUGIN=$(dirname "$(dirname "$SCRIPT")")
ROOT=$(cd "$PLUGIN/../.." && pwd)
T=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$T"' EXIT
FAILED=0

# Built before HOME moves, as go finds its caches through HOME. Only its help
# runs; review-with.sh gets the fake below.
(cd "$ROOT" && go build -o "$T/raptorpack" ./cmd/raptorpack) || exit 1
# Nothing here may reach the real home folder, daemon or Rex.
export HOME="$T/home" RAPTORPACK_HOME="$T/home/raptorpack" REX_SERVER="unix://$T/rex.sock"
unset REX_BLOCK

mkdir -p "$T/bin" "$T/nobin" "$HOME"
printf 'Review the diff from git diff main...HEAD\n' >"$T/prompt"

# Fake raptorpack: the run's saved answer is $FAKE_DIR/hub-out.
# FAKE_HUB=up|down, FAKE_RUN=ok|fail|noid|failed|hang, FAKE_FINAL=the run's end status,
# FAKE_READ=ok|timeup|user|down|hang: hub read --wait gives the end, finds the
# run still going when the time is up or as it waits for the user, fails, or
# blocks with its PID in $FAKE_DIR/read.pid. FAKE_RUN=hang blocks hub run so, in
# $FAKE_DIR/run.pid, once it gave the run's ID.
cat >"$T/bin/raptorpack" <<'EOF'
#!/bin/sh
printf '%s\n' "$*" >>"$FAKE_DIR/raptorpack.log"
[ "$1" = hub ] || exit 2
case $2 in
status)
	[ "${FAKE_HUB:-up}" = up ] || { echo "raptorpack: the daemon didn't start" >&2; exit 1; }
	echo "No Hub runs."
	;;
run)
	[ "${FAKE_RUN:-ok}" != fail ] || { echo "raptorpack hub run: the float wasn't opened" >&2; exit 1; }
	[ "${FAKE_RUN:-ok}" != noid ] || { echo '{}'; exit 0; }
	cat >"$FAKE_DIR/task"
	[ "${FAKE_RUN:-ok}" != failed ] || { echo '{"id":"agy-1","mode":"oneshot","status":"failed"}'; exit 3; }
	echo '{"id":"agy-1","mode":"oneshot","status":"running"}'
	[ "${FAKE_RUN:-ok}" != hang ] || { echo $$ >"$FAKE_DIR/run.pid"; exec sleep 30; }
	;;
read)
	case ${FAKE_READ:-ok} in
	timeup) echo '{"id":"agy-1","status":"running"}'; exit 4 ;;
	user) echo '{"id":"agy-1","status":"running","agent_state":"blocked"}'; exit 3 ;;
	down) echo "raptorpack hub read: the daemon isn't running" >&2; exit 1 ;;
	hang) echo $$ >"$FAKE_DIR/read.pid"; exec sleep 30 ;;
	esac
	final=${FAKE_FINAL:-done}
	out=$(tail -c 32000 "$FAKE_DIR/hub-out")
	[ "$(wc -c <"$FAKE_DIR/hub-out")" -le 32000 ] || out="…(truncated)…
$out"
	/usr/bin/jq -n --arg s "$final" --arg f "$FAKE_DIR/hub-out" --arg o "$out" \
		'{id:"agy-1",mode:"oneshot",status:$s,result_file:$f,output:$o}'
	[ "$final" = done ] || exit 3
	;;
stop) echo '{"id":"agy-1","status":"stopped"}' ;;
esac
EOF

# Fake rex, which review-with.sh must never call.
cat >"$T/bin/rex" <<'EOF'
#!/bin/sh
printf '%s\n' "$*" >>"$FAKE_DIR/rex.log"
exit 1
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
chmod +x "$T/bin/raptorpack" "$T/bin/rex" "$T/bin/agy"
for a in codex claude pi opencode grok; do ln -s agy "$T/bin/$a"; done

# Each case gets fresh state; run_case <use_hub> [agent] runs the script.
reset() {
	rm -rf "$T/state"
	mkdir -p "$T/state"
	unset FAKE_HUB FAKE_RUN FAKE_FINAL FAKE_READ FAKE_SLEEP FAKE_DEAF FAKE_RC REX_BLOCK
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
check "hub run gets the working dir and the timeout, asks for no report, and doesn't wait" \
	'log_has "^hub run --json --report=false --cwd $T/state --timeout 30 agy -$" raptorpack'
check "hub read waits 10 s longer than the run's timeout" \
	'log_has "^hub read agy-1 --wait 40 --json$" raptorpack && ! log_has "hub stop" raptorpack'
check "review-with.sh never calls rex" '! log_has . rex'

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
check "a long Hub review is printed whole, from its saved answer" \
	'[ $RC -eq 0 ] && cmp -s "$T/state/stdout" "$T/state/hub-out"'

reset
export REX_BLOCK=block:1
echo 'MAJOR a.go:3 — hub finding — fix' >"$T/state/hub-out"
run_case auto grok
check "a Grok review through Hub is read-only" \
	'[ $RC -eq 0 ] && out_has "hub finding" && log_has "^hub run .* --readonly grok -$" raptorpack'

reset
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case auto
check "auto without REX_BLOCK uses the CLI" \
	'[ $RC -eq 0 ] && out_has "cli finding" && ! log_has . raptorpack && log_has "^-p Review the diff" agy'

reset
export REX_BLOCK=block:1 FAKE_HUB=down
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case auto
check "auto with Hub not answering uses the CLI" \
	'[ $RC -eq 0 ] && out_has "cli finding" && ! log_has "hub run" raptorpack'

reset
export REX_BLOCK=block:1
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case off
check "use_hub=off uses the CLI even with Hub up" \
	'[ $RC -eq 0 ] && out_has "cli finding" && ! log_has . raptorpack'

reset
export FAKE_RUN=fail
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case on
check "use_hub=on with hub run failing exits 3" \
	'[ $RC -eq 3 ] && err_has "hub run failed: raptorpack hub run: the float wasn.t opened" && ! log_has . agy'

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
export FAKE_RUN=failed FAKE_FINAL=failed
echo "agy isn't installed" >"$T/state/hub-out"
run_case on
check "a run that failed at its start is read for the reason, exit 3" \
	'[ $RC -eq 3 ] && err_has "agy-1 failed: agy isn.t installed" && log_has "^hub read agy-1" raptorpack'

reset
export FAKE_READ=down
run_case on
check "a failed hub read stops the run and exits 3" \
	'[ $RC -eq 3 ] && err_has "hub read failed: raptorpack hub read: the daemon isn.t running" && log_has "^hub stop agy-1$" raptorpack'

reset
export REX_BLOCK=block:1 FAKE_READ=down
echo 'MINOR a.go:1 — cli finding — fix' >"$T/state/agy-out"
run_case auto
check "auto with a failed hub read falls back to the CLI" \
	'[ $RC -eq 0 ] && out_has "cli finding" && err_has "hub read failed: .*; running the agy CLI instead"'

reset
export FAKE_READ=user
run_case on
check "a Hub run that waits for the user is stopped, exit 3" \
	'[ $RC -eq 3 ] && err_has "waits for the user, stopped it" && log_has "^hub stop agy-1$" raptorpack'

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
check "use_hub=on without RaptorPack exits 3" '[ $RC -eq 3 ] && err_has "RaptorPack is not installed"'

reset
export REX_BLOCK=block:1 FAKE_FINAL=failed
echo 'Error: permission denied for command(git)' >"$T/state/hub-out"
echo 'NO ISSUES FOUND' >"$T/state/agy-out"
run_case auto
check "Hub failing late in auto falls back to the CLI once" \
	'[ $RC -eq 0 ] && out_has "NO ISSUES FOUND" && [ "$(wc -l <"$T/state/agy.log")" -eq 1 ] && err_has "agy-1 failed: Error: permission denied"'
check "Hub's output is never printed as the review" '! out_has "permission denied"'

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
export FAKE_READ=timeup REVIEW_TIMEOUT=1
run_case on
check "Hub run still going when the time is up is stopped, exit 4" \
	'[ $RC -eq 4 ] && log_has "^hub read agy-1 --wait 11 --json$" raptorpack && log_has "^hub stop agy-1$" raptorpack && err_has "still running"'

reset
export FAKE_READ=hang
(cd "$T/state" && PATH="$BINDIR:/usr/bin:/bin" exec sh "$SCRIPT" agy on "$T/prompt" \
	>"$T/state/stdout" 2>"$T/state/stderr") &
pid=$!
i=0
until [ -s "$T/state/read.pid" ] || [ $i -ge 50 ]; do
	sleep 0.1
	i=$((i + 1))
done
kill -TERM "$pid"
wait "$pid"
RC=$?
reader=$(cat "$T/state/read.pid" 2>/dev/null)
i=0
while [ -n "$reader" ] && kill -0 "$reader" 2>/dev/null && [ $i -lt 20 ]; do
	sleep 0.1
	i=$((i + 1))
done
check "an interrupt during the wait stops the Hub run" '[ $RC -eq 130 ] && log_has "^hub stop agy-1$" raptorpack'
check "an interrupt during the wait ends hub read" '[ -n "$reader" ] && ! kill -0 "$reader" 2>/dev/null'
[ -n "$reader" ] && kill "$reader" 2>/dev/null

# The shell runs its trap only once hub run has returned.
reset
export FAKE_RUN=hang
(cd "$T/state" && PATH="$BINDIR:/usr/bin:/bin" exec sh "$SCRIPT" agy on "$T/prompt" \
	>"$T/state/stdout" 2>"$T/state/stderr") &
pid=$!
i=0
until [ -s "$T/state/run.pid" ] || [ $i -ge 50 ]; do
	sleep 0.1
	i=$((i + 1))
done
runner=$(cat "$T/state/run.pid" 2>/dev/null)
kill -TERM "$pid"
sleep 0.2
[ -n "$runner" ] && kill "$runner" 2>/dev/null
wait "$pid"
RC=$?
check "an interrupt during hub run stops the run that it started" '[ $RC -eq 130 ] && log_has "^hub stop agy-1$" raptorpack'

for bad in 0 10m 08; do
	reset
	export REX_BLOCK=block:1 REVIEW_TIMEOUT=$bad
	run_case on
	check "REVIEW_TIMEOUT=$bad exits 1 before any run" '[ $RC -eq 1 ] && err_has "REVIEW_TIMEOUT must be" && ! log_has "hub run" raptorpack'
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
echo 'MINOR c.go:4 — grok finding — fix' >"$T/state/agy-out"
run_case off grok
check "grok runs grok read-only in print mode and prints its review" \
	'[ $RC -eq 0 ] && out_has "grok finding" && log_has "^--sandbox read-only -p Review the diff" grok'
run_case off cursor
check "cursor, from older settings, runs grok" '[ $RC -eq 0 ] && out_has "grok finding"'
reset
BINDIR=$T/nobin
run_case off codex
check "missing agent exits 2" '[ $RC -eq 2 ] && err_has "codex is not installed"'

reset
BINDIR=$T/nobin
run_case off grok
check "a missing grok is named" '[ $RC -eq 2 ] && err_has "grok is not installed"'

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

reset
RC=0
: >"$T/state/stdout"
: >"$T/state/stderr"
check "the raptorpack-hub skill ships in raptorpack" '[ -f "$PLUGIN/skills/raptorpack-hub/SKILL.md" ]'
check "nothing refers to the old plugin folders" \
	'! grep -rn --exclude=test.sh "plugins/rex-" "$ROOT/.claude-plugin" "$ROOT/plugins" "$ROOT/README.md"'
check "no skill names rex do hub_, rex-flow/chat or council.sh" \
	'! grep -rnE "rex do hub_|rex-flow/chat|council\.sh" "$PLUGIN/skills"'

# The commands and options the skills name must be in raptorpack's help. A use
# is a line or a code span that begins with "raptorpack ", up to a comment.
help_of() { PATH=$T/nobin "$T/raptorpack" "$@" 2>&1; }
cat "$PLUGIN"/skills/*/SKILL.md "$PLUGIN"/skills/*/prompts/*.md |
	grep -oE '(^|`)raptorpack [^`#]*' | sed 's/^`//' >"$T/uses"
commands=$(help_of help | sed -n 's/^  \([a-z]*\) .*/\1/p')
hub_commands=$(help_of hub --help | sed -n 's/^  \([a-z]*\) .*/\1/p')
routine_commands=$(help_of routine --help | sed -n 's/^  \([a-z]*\) .*/\1/p')
: >"$T/used"
: >"$T/flags"
bad=
while IFS= read -r use; do
	cmd=$(printf '%s\n' "$use" | awk '{ print (($2 == "hub" || $2 == "routine") && $3 != "") ? $2 " " $3 : $2 }')
	echo "$cmd" >>"$T/used"
	case $cmd in
	"hub "*) printf '%s\n' "$hub_commands" | grep -qx "${cmd#hub }" || bad="$bad $cmd," ;;
	"routine "*) printf '%s\n' "$routine_commands" | grep -qx "${cmd#routine }" || bad="$bad $cmd," ;;
	*) printf '%s\n' "$commands" | grep -qx "$cmd" || bad="$bad $cmd," ;;
	esac
	# shellcheck disable=SC2086 # "hub run" is two words
	help=$(help_of $cmd --help)
	for f in $(printf '%s\n' "$use" | grep -oE -- '--[a-z][a-z-]*'); do
		echo "$f" >>"$T/flags"
		printf '%s\n' "$help" | grep -qE -- "$f([^a-z-]|\$)" || bad="$bad $cmd $f,"
	done
done <"$T/uses"
uses_all() { for c in "$@"; do grep -qx "$c" "$T/used" || return 1; done; }
check "the skills name ask, hub run, hub dock, hub float and routine add" 'uses_all ask "hub run" "hub dock" "hub float" "routine add"'
check "the skills name options, such as --wait and --readonly" \
	'grep -qx -- --wait "$T/flags" && grep -qx -- --readonly "$T/flags"'
check "every command and option the skills name is in raptorpack's help" \
	'[ -n "$commands" ] && [ -n "$hub_commands" ] && [ -n "$routine_commands" ] && [ -z "$bad" ] || { echo "unknown:$bad"; false; }'

[ "$FAILED" -eq 0 ] || { echo "some tests failed"; exit 1; }
echo "all tests passed"
