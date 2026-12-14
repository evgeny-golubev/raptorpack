#!/bin/sh
# Runs the chat command with a fake `rex` on PATH:
#   sh rex-flow/test-chat.sh
# Checks are eval-ed strings, so their variables expand when they run.
# shellcheck disable=SC2016,SC2034
set -u

HERE=$(cd "$(dirname "$0")" && pwd)
CHAT="$HERE/chat"
TMP=$(mktemp -d "${TMPDIR:-/tmp}/rex-flow-chat.XXXXXX")
trap 'rm -rf "$TMP"' EXIT

# The fake logs each call on one line, keeps a copy of the posted text and
# its file's path, and answers like the chat_* actions.
mkdir -p "$TMP/bin"
cat >"$TMP/bin/rex" <<'EOF'
#!/bin/sh
printf '%s\n' "$*" >>"$REX_LOG"
action=$2
if [ -n "${RELOADS:-}" ] && [ ! -e "$FAKE/reloaded" ]; then
	: >"$FAKE/reloaded"
	echo "Error: action \"$action\": the configuration file was reloaded while the action ran: action \"$action\": context canceled" >&2
	exit 1
fi
shift 2
for a in "$@"; do
	case $a in
	to=bob) echo "Error: chat_post: unknown recipient bob (members: claude-1, codex-2)" >&2; exit 1 ;;
	file=*) printf '%s\n' "${a#file=}" >"$FAKE/file"; cat "${a#file=}" >"$FAKE/posted" ;;
	esac
done
case $action in
chat_post) echo '{"id":"m4","thread":"m1","to":["codex-2"],"nudged":true}' ;;
chat_read) echo '{"cursor":"m3","messages":{},"text":""}' ;;
chat_who) echo '{"me":"claude-1","members":[{"name":"claude-1"}],"text":"claude-1     claude (you)"}' ;;
chat_wait)
	[ -z "${BADWAIT:-}" ] || { echo oops; exit 0; }
	n=$(($(cat "$FAKE/waits" 2>/dev/null || echo 0) + 1))
	echo "$n" >"$FAKE/waits"
	if [ "$n" -lt "${ARRIVES:-2}" ]; then
		echo "{\"cursor\":\"m$((n + 6))\",\"messages\":{},\"text\":\"\"}"
	else
		printf '%s\n' '{"cursor":"m9","messages":[{"id":"m9"}],"text":"[m9] codex-2 → claude-1 (reply in m1) 12:00\n  done"}'
	fi
	;;
esac
EOF
chmod +x "$TMP/bin/rex"

PATH="$TMP/bin:$PATH"
REX_LOG="$TMP/rex.log"
FAKE=$TMP
REX_BLOCK=b1
export PATH REX_LOG FAKE REX_BLOCK

failures=0
pass() { printf 'ok   %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; failures=$((failures + 1)); }
check() { if eval "$2"; then pass "$1"; else fail "$1"; fi; }

# chat ARGS... < stdin: sets code, out and err, so it can't run in a pipe.
chat() {
	rm -f "$REX_LOG" "$FAKE/waits" "$FAKE/file" "$FAKE/posted"
	"$CHAT" "$@" >"$TMP/out" 2>"$TMP/err"
	code=$?
	out=$(cat "$TMP/out")
	err=$(cat "$TMP/err")
}

printf 'line one\nline "two" & $HOME\n' >"$TMP/in"
chat post --to codex-2 --task <"$TMP/in"
check "post from stdin: exit 0" '[ "$code" -eq 0 ]'
check "post from stdin: says what it posted" '[ "$out" = "posted m4 to codex-2" ]'
check "post from stdin: the text arrives as is" '[ "$(cat "$FAKE/posted")" = "$(printf "line one\nline \"two\" & \$HOME")" ]'
check "post from stdin: through a temp file that is removed" '[ -s "$FAKE/file" ] && [ ! -e "$(cat "$FAKE/file")" ]'
check "post from stdin: as a task from this pane" 'grep -q "^do chat_post kind=task file=.* to=codex-2 block=b1$" "$REX_LOG"'

chat post --reply m1 --round 2 looks good </dev/null
check "post a reply from arguments" '[ "$code" -eq 0 ] && [ "$(cat "$FAKE/posted")" = "looks good" ]'
check "the reply names its message and round" 'grep -q " reply=m1 round=2 " "$REX_LOG"'

chat post --note --as codex-cli --thread m1 --json a mirrored answer </dev/null
check "a note may post as another name" '[ "$code" -eq 0 ] && grep -q " thread=m1 as=codex-cli " "$REX_LOG"'
check "--json prints the result" '[ "$out" = "{\"id\":\"m4\",\"thread\":\"m1\",\"to\":[\"codex-2\"],\"nudged\":true}" ]'

chat post --to codex-2 --task --as other hi </dev/null
check "--as is refused without --note" '[ "$code" -ne 0 ] && [ "$err" = "chat: --as is only allowed with --note" ]'
check "and nothing is posted" '[ ! -e "$REX_LOG" ]'

chat post --to bob --task hi </dev/null
check "an unknown recipient fails" '[ "$code" -ne 0 ]'
check "with a chat: line" '[ "$err" = "chat: unknown recipient bob (members: claude-1, codex-2)" ]'

chat post --to codex-2 --task </dev/null
check "empty text is refused" '[ "$code" -ne 0 ] && [ "$err" = "chat: the message is empty" ] && [ ! -e "$REX_LOG" ]'
printf '  \n\n' >"$TMP/in"
chat post --to codex-2 --task <"$TMP/in"
check "blank text is refused" '[ "$code" -ne 0 ] && [ "$err" = "chat: the message is empty" ]'

chat post --to codex-2 hi </dev/null
check "post needs a kind" '[ "$code" -ne 0 ] && [ "${err#chat: post needs}" != "$err" ]'

(unset REX_BLOCK; chat who; echo "$code|$err" >"$TMP/noblock")
check "a missing REX_BLOCK fails" '[ "$(cat "$TMP/noblock")" = "1|chat: REX_BLOCK is not set; run chat from an agent'"'"'s pane in Rex" ]'

chat who
check "who prints the members" '[ "$code" -eq 0 ] && [ "$out" = "claude-1     claude (you)" ]'
chat who --json
check "who --json keeps the list and drops the text" '[ "$out" = "{\"me\":\"claude-1\",\"members\":[{\"name\":\"claude-1\"}]}" ]'

chat read --thread m1 --since m2 --round 1 --json
check "read passes its filters" 'grep -q "^do chat_read thread=m1 since=m2 round=1 block=b1$" "$REX_LOG"'
check "read --json gives an empty list as []" '[ "$out" = "{\"cursor\":\"m3\",\"messages\":[]}" ]'
chat read
check "read with nothing new prints nothing" '[ "$code" -eq 0 ] && [ -z "$out" ]'

chat wait --thread m1 --from codex-2 --timeout 40
check "wait across slices: the message" '[ "$code" -eq 0 ] && [ "$out" = "$(printf "[m9] codex-2 → claude-1 (reply in m1) 12:00\n  done")" ]'
check "wait: two slices" '[ "$(wc -l <"$REX_LOG" | tr -d " ")" = 2 ]'
check "wait: the first slice is 25 s, without a cursor" '[ "$(sed -n 1p "$REX_LOG")" = "do chat_wait thread=m1 timeout=25 from=codex-2 block=b1" ]'
check "wait: the second has the rest and the first cursor" '[ "$(sed -n 2p "$REX_LOG")" = "do chat_wait thread=m1 timeout=15 from=codex-2 since=m7 block=b1" ]'

ARRIVES=9 chat wait --thread m1 --timeout 50
check "wait times out with exit 2" '[ "$code" -eq 2 ] && [ "$err" = "chat: nothing new in m1 after 50s" ]'
check "after slices of 25 and 25 s" '[ "$(grep -c "" "$REX_LOG")" = 2 ] && [ "$(sed -n 2p "$REX_LOG")" = "do chat_wait thread=m1 timeout=25 since=m7 block=b1" ]'

chat wait --round 1
check "wait needs a thread" '[ "$code" -ne 0 ] && [ "$err" = "chat: wait needs --thread mID" ]'
chat shout
check "an unknown command fails" '[ "$code" -ne 0 ] && [ "$err" = "chat: unknown command: shout (use post, read, wait or who)" ]'

# Argument errors: exit 1, one chat: line, and no rex call.
bad() {
	chat "$@" </dev/null
	check "$want" '[ "$code" -eq 1 ] && [ "$err" = "chat: $want" ] && [ ! -e "$REX_LOG" ]'
}
want="--thread needs a value" bad read --thread
want="use only one of --task, --discuss, --reply and --note" bad post --task --note hi
want="unknown option: --loud" bad post --task --loud hi
want="--round needs a number" bad read --round one
want="--timeout needs whole seconds" bad wait --thread m1 --timeout 1.5
want="--timeout needs whole seconds" bad wait --thread m1 --timeout 08
want="read takes no text: hi" bad read hi
want="who takes no text: hi" bad who hi
rm -f "$FAKE/reloaded"
RELOADS=1 ARRIVES=1 chat wait --thread m1 --timeout 5
check "a wait cut by a config reload runs again" '[ "$code" -eq 0 ] && [ "$(grep -c chat_wait "$REX_LOG")" -eq 2 ]'
rm -f "$FAKE/reloaded"
RELOADS=1 chat post --note hi
check "a post cut by a reload isn't sent twice" '[ "$code" -ne 0 ] && [ "$(grep -c chat_post "$REX_LOG")" -eq 1 ]'
BADWAIT=1 chat wait --thread m1 --timeout 5
check "bad chat_wait output fails" '[ "$code" -eq 1 ] && [ "$err" = "chat: chat_wait gave no messages: oops" ]'

if [ "$failures" -gt 0 ]; then
	printf '%s check(s) failed\n' "$failures"
	exit 1
fi
echo "all chat checks passed"
