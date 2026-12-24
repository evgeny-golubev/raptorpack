# Sourced by the tools/test-*.sh scripts. Sets up a throwaway Rex Server with
# its own HOME, state and PATH, never the user's server, HOME or agents.
# shellcheck shell=sh disable=SC2034
set -u

ROOT=$(cd "$(dirname "$0")/.." && pwd)
TEST_NAME=$(basename "$0" .sh)
N=$(mktemp -d /tmp/r.XXXX) || exit 1
PID=

stop_server() {
	if [ -n "$PID" ]; then
		kill "$PID" 2>/dev/null
		i=0
		while kill -0 "$PID" 2>/dev/null && [ $i -lt 50 ]; do
			sleep 0.1
			i=$((i + 1))
		done
		kill -9 "$PID" 2>/dev/null
		PID=
	fi
}

cleanup() {
	stop_server
	rm -rf "$N"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

export HOME="$N/h"
# The agent adapters read these before HOME: the tests must never see the
# user's agent data.
AGENT_VARS="CLAUDE_CONFIG_DIR CODEX_HOME PI_CODING_AGENT_DIR OPENCODE_DB XDG_DATA_HOME XDG_CONFIG_HOME XDG_STATE_HOME XDG_CACHE_HOME XDG_RUNTIME_DIR REX_SESSION REX_BLOCK"
# shellcheck disable=SC2086 # a list of names
unset $AGENT_VARS
# A shell would read files these name instead of the test HOME's.
unset BASH_ENV ENV
# The plugin would run another binary, or draw another time.
unset RAPTORPACK_BIN RAPTORPACK_TEST_CLOCK
# os.date in the goldens: the server and `rex do` (which runs a file with the
# caller's TZ) both draw UTC.
export TZ=UTC
# Rex's default shell, as in a float Rex restores after a restart, goes
# through login(1), which sets the user's real HOME but keeps ZDOTDIR: zsh
# then reads the test HOME's startup files, not the user's. Other shells
# have no such variable.
export ZDOTDIR="$HOME"
account_shell=$(dscl . -read "/Users/$(id -un)" UserShell 2>/dev/null | sed -n 's/^UserShell: //p')
[ -n "$account_shell" ] || account_shell=$(getent passwd "$(id -un)" 2>/dev/null | cut -d: -f7)
case $account_shell in
*/zsh) ;;
*)
	echo "the account's shell is ${account_shell:-unknown}, not zsh: its startup files would run here" >&2
	exit 1
	;;
esac
# git would follow these past -C into the caller's repository.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY GIT_CONFIG GIT_CONFIG_GLOBAL
export RAPTORPACK_HOME="$N/rp" RAPTORPACK_FIXED_PATH=1
export REX_SERVER="unix://$N/rex.sock"

mkdir -p "$HOME/.config/rex" "$N/bin" "$RAPTORPACK_HOME"
ln -s "$ROOT/lua" "$HOME/.config/rex/extensions"
if [ -f "$ROOT/lua/raptorpack/config.lua" ]; then
	echo 'require("extensions.raptorpack.config")' >"$HOME/.config/rex/init.lua"
else
	echo '-- no lua/raptorpack/config.lua yet' >"$HOME/.config/rex/init.lua"
fi
# Without it zsh may start zsh-newuser-install, which eats typed commands.
touch "$HOME/.zshrc"

REX_BIN=$(command -v rex) || REX_BIN=
# A fixed PATH: the stubs in $N/bin, rex and the system's tools. Only rex is
# linked: its folder (say ~/.local/bin) may hold the user's real agents.
[ -z "$REX_BIN" ] || ln -s "$REX_BIN" "$N/bin/rex" || exit 1
export PATH="$N/bin:/usr/bin:/bin:/usr/sbin:/sbin"
# A Hub float runs `$SHELL -l -c …` under login(1), which sets the user's real
# HOME, and /etc/zprofile's path_helper puts the system's folders before
# $N/bin. Only zsh reads ZDOTDIR (bash and fish would read the real HOME's
# files), and this .zprofile, run after /etc/zprofile, puts both back.
export SHELL=/bin/zsh
printf 'export HOME=%s PATH=%s\n' "'$HOME'" "'$PATH'" >"$HOME/.zprofile"
AGENTS="claude codex pi opencode agy cursor-agent agent gemini"
for agent in $AGENTS; do
	where=$(command -v "$agent") || continue
	case $where in
	"$N/bin/"*) ;;
	*)
		echo "$agent is $where on the test PATH: a real agent" >&2
		exit 1
		;;
	esac
done
cd "$N" || exit 1

# Exits 0 with a message when rex is missing or older than 1.1: the caller
# skips its tests.
require_rex_1_1() {
	if [ -z "$REX_BIN" ]; then
		echo "$TEST_NAME: skipped, rex is not on PATH"
		exit 0
	fi
	v=$("$REX_BIN" --autostart=false version 2>/dev/null | sed -n '1s/^rex \([0-9]*\)\.\([0-9]*\).*/\1 \2/p')
	major=${v% *}
	minor=${v#* }
	if [ -z "$v" ] || [ "$major" -lt 1 ] || { [ "$major" -eq 1 ] && [ "$minor" -lt 1 ]; }; then
		echo "$TEST_NAME: skipped, needs Rex Server 1.1 (have: $("$REX_BIN" --autostart=false version 2>/dev/null | head -1))"
		exit 0
	fi
}

# Every rex call goes to the test server only.
rx() {
	[ "$REX_SERVER" = "unix://$N/rex.sock" ] || {
		echo "REX_SERVER is $REX_SERVER, not the test server's" >&2
		return 1
	}
	"$REX_BIN" --autostart=false "$@"
}

# Starts the throwaway server on $N/rex.sock, sets PID, and refuses to go on
# unless server.status and the config are the test copies. The server and
# all it starts get the fake tasks provider, so no test reaches Google, the
# Keychain or Reminders.
start_server() {
	export RAPTORPACK_TASKS_FAKE="$N/tasks-fake.json"
	nohup "$REX_BIN" server run --listen "$REX_SERVER" >>"$N/server.log" 2>&1 &
	PID=$!
	i=0
	while [ ! -S "$N/rex.sock" ]; do
		i=$((i + 1))
		if [ $i -gt 100 ] || ! kill -0 "$PID" 2>/dev/null; then
			echo "the test server did not start:" >&2
			cat "$N/server.log" >&2
			return 1
		fi
		sleep 0.1
	done
	status=$(rx server status --json) || return 1
	server_pid=$(printf '%s\n' "$status" | grep -o '"pid": *[0-9]*' | head -1 | grep -o '[0-9]*$')
	if [ "$server_pid" != "$PID" ] || ! printf '%s\n' "$status" | grep -q "\"endpoint\": \"$REX_SERVER\""; then
		echo "server.status is not the test server's" >&2
		return 1
	fi
	config=$(rx config check | sed -n 's/^path: //p')
	if [ "$config" != "$HOME/.config/rex/init.lua" ]; then
		echo "the config is $config, not the test one" >&2
		return 1
	fi
}

# Stops and starts the test server again; the daemon goes on.
restart_server() {
	stop_server
	start_server
}

# A session whose shell has the test HOME and PATH and reads no startup
# files: Rex's default shell goes through login(1), which sets the user's
# real HOME, so their dotfiles would find the real agents.
new_session() {
	rx new "$1" --shell=none -- /bin/zsh -f -i
}

# Prints the number of blocks of flavor $2 in session $1.
blocks_of() {
	rx "do" -s "$1" -e "
local n, r = 0, rex.call('session.view', { session_id = '$1' })
for _, w in ipairs((r.view or r).windows) do
	for _, l in ipairs(w.layers) do
		for _, b in ipairs(l.blocks) do
			n = n + (b.flavor == '$2' and 1 or 0)
		end
	end
end
print(n)"
}

# Waits up to $1 tenths of a second for the command after it to pass.
within() {
	limit=$1
	shift
	i=0
	until "$@"; do
		i=$((i + 1))
		[ "$i" -gt "$limit" ] && return 1
		sleep 0.1
	done
}

has_blocks() {
	[ "$(blocks_of "$1" "$2")" = "$3" ]
}

# Waits until session $1 has $3 blocks of flavor $2.
wait_blocks() {
	within 150 has_blocks "$@" || {
		echo "$2 blocks in $1: $(blocks_of "$1" "$2"), want $3" >&2
		return 1
	}
}

shows() {
	rx capture -b "$1" | grep -q "$2"
}

# Waits until block $1's screen shows the text $2: it redraws asynchronously.
wait_capture() {
	within 100 shows "$1" "$2" || {
		echo "no $2 in $1" >&2
		return 1
	}
}

# Left-clicks block $2 of session $1 at column $3, row $4, counted from 1 as
# in a capture. block.event counts cells from 0.
click() {
	rx "do" -s "$1" -e "
local _, err = rex.call('block.event', { session_id = '$1', block_id = '$2', event = { type = 'mouse', payload = {
	kind = 'press', button = 'left', x = $(($3 - 1)), y = $(($4 - 1)), mods = '' } } })
if err then error(err) end" >/dev/null
}

# Presses key $3 in block $2 of session $1; a character key needs its text
# in $4.
press() {
	rx "do" -s "$1" -e "
local _, err = rex.call('block.event', { session_id = '$1', block_id = '$2', event = { type = 'key', payload = {
	key = '$3', mods = '', consumed_mods = '', text = '${4:-}', unshifted_codepoint = 0, composing = false, action = 'press' } } })
if err then error(err) end" >/dev/null
}

now_ms() {
	perl -MTime::HiRes=time -e 'printf "%d\n", time * 1000'
}

# The block that has the focus in session $1's first window.
focused_block() {
	rx "do" -s "$1" -e "
local r = rex.call('session.view', { session_id = '$1' })
print((r.view or r).windows[1].focused_block_id)"
}

# Opens a split of flavor $3 beside block $2 of session $1 and prints its id.
open_block() {
	rx "do" -s "$1" -e "
local r, err = rex.call('session.new_split', { session_id = '$1', anchor_id = '$2',
	direction = 'horizontal', side = 'after', layout = { block = { flavor = '$3' } } })
print(r and r.block_ids[1] or error(err))"
}

open_sidecar() {
	open_block "$1" "$2" dev.raptorpack.sidecar
}

# Prints field $2 of sidecar $1's methods.state; strings lose their quotes.
sidecar_state() {
	rx block call -b "$1" state '{}' | sed -n "s/.*\"$2\": *\"*\([^\",}]*\).*/\1/p"
}

# The Unix time of the goldens' header clock, 2026-12-23 09:30 on the server's UTC, as
# test_view.lua has it.
golden_clock() {
	TZ=UTC perl -MPOSIX=mktime -e 'print mktime(0, 30, 9, 23, 11, 126, 0, 0, -1), "\n"'
}

passed=0
failed=0
check() {
	if "$@"; then
		passed=$((passed + 1))
		echo "ok   $*"
	else
		failed=$((failed + 1))
		echo "FAIL $*"
	fi
}

# Prints the counts and exits 1 on any failure, with the server log's tail.
summary() {
	echo "$TEST_NAME: $passed passed, $failed failed"
	if [ "$failed" -gt 0 ]; then
		if [ -f "$N/server.log" ]; then
			echo "--- server log: $N/server.log (removed on exit)"
			grep -v "control \|request complete" "$N/server.log" | tail -40
		fi
		exit 1
	fi
	exit 0
}
