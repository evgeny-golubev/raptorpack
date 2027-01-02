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
AGENT_VARS="CLAUDE_CONFIG_DIR CODEX_HOME GROK_HOME PI_CODING_AGENT_DIR OPENCODE_DB XDG_DATA_HOME XDG_CONFIG_HOME XDG_STATE_HOME XDG_CACHE_HOME XDG_RUNTIME_DIR REX_SESSION REX_BLOCK"
# shellcheck disable=SC2086 # a list of names
unset $AGENT_VARS
# A shell would read files these name instead of the test HOME's.
unset BASH_ENV ENV
# The plugin would run another binary, or draw another time or step.
unset RAPTORPACK_BIN RAPTORPACK_TEST_CLOCK RAPTORPACK_TEST_TICK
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
AGENTS="claude codex pi opencode agy grok agent gemini"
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

# Exits with a message when rex is missing or older than 1.1: with 0, as the
# caller skips its tests, or with $1.
require_rex_1_1() {
	if [ -z "$REX_BIN" ]; then
		echo "$TEST_NAME: skipped, rex is not on PATH"
		exit "${1:-0}"
	fi
	v=$("$REX_BIN" --autostart=false version 2>/dev/null | sed -n '1s/^rex \([0-9]*\)\.\([0-9]*\).*/\1 \2/p')
	major=${v% *}
	minor=${v#* }
	if [ -z "$v" ] || [ "$major" -lt 1 ] || { [ "$major" -eq 1 ] && [ "$minor" -lt 1 ]; }; then
		echo "$TEST_NAME: skipped, needs Rex Server 1.1 (have: $("$REX_BIN" --autostart=false version 2>/dev/null | head -1))"
		exit "${1:-0}"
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
	# From a subshell, so that it's a child of launchd: an agent can be running this
	# script, and what the plugin runs would be that agent's.
	PID=$(nohup "$REX_BIN" server run --listen "$REX_SERVER" >>"$N/server.log" 2>&1 & echo $!)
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

# Presses key $3 in block $2 of session $1, as the app does; $5 has the
# modifiers. A key that no US keyboard has is `unidentified`, with its text in $4.
press() {
	case $3 in
	unidentified)
		rx "do" -s "$1" -e "
local _, err = rex.call('client.key', { session_id = '$1', block_id = '$2', key = {
	key = '$3', mods = '', consumed_mods = '', text = '$4', unshifted_codepoint = 0, composing = false, action = 'press' } })
if err then error(err) end" >/dev/null
		;;
	[[:upper:]]) rx send-key -s "$1" -b "$2" "shift+$3" ;;
	page_*) rx send-key -s "$1" -b "$2" "page${3#page_}" ;;
	*) rx send-key -s "$1" -b "$2" "${5:+$5+}${3#arrow_}" ;;
	esac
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

# Presses Ctrl and the letter $3 in block $2 of session $1, as an app sends it.
press_ctrl() {
	rx "do" -s "$1" -e "
local _, err = rex.call('client.key', { session_id = '$1', block_id = '$2', key = {
	key = 'key_$3', mods = 'ctrl', consumed_mods = '', text = '', unshifted_codepoint = ('$3'):byte(), composing = false, action = 'press' } })
if err then error(err) end" >/dev/null
}

# Pastes $3 into block $2 of session $1.
paste_text() {
	rx "do" -s "$1" -e "
local _, err = rex.call('block.event', { session_id = '$1', block_id = '$2', event = { type = 'paste', payload = { text = [==[$3]==] } } })
if err then error(err) end" >/dev/null
}

# Types $3 in block $2 of session $1, one key each.
type_text() {
	rx "do" -s "$1" -e "
for ch in ([==[$3]==]):gmatch('[^\\128-\\191][\\128-\\191]*') do
	local _, err = rex.call('block.event', { session_id = '$1', block_id = '$2', event = { type = 'key', payload = {
		key = ch == ' ' and 'space' or ch, mods = '', consumed_mods = '', text = ch, unshifted_codepoint = 0, composing = false, action = 'press' } } })
	if err then error(err) end
end" >/dev/null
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

# Prints window $1's snapshot file in $SNAP, without .json.
snap_file() {
	printf '%s\n' "$SNAP/$(printf '%s' "$1" | sed 's/[^A-Za-z0-9._-]/_/g')"
}

# Prints the snapshot file of sidecar $1, without .json, once the sidecar has
# found its window.
feed_of() {
	i=0
	until window=$(sidecar_state "$1" window) && [ -n "$window" ]; do
		i=$((i + 1))
		if [ "$i" -gt 50 ]; then
			echo "the sidecar found no window: $(rx block call -b "$1" state '{}')" >&2
			return 1
		fi
		sleep 0.2
	done
	snap_file "$window"
}

# The Unix time of the goldens' header clock, 2026-12-23 09:30 on the server's UTC, as
# test_view.lua has it.
golden_clock() {
	TZ=UTC perl -MPOSIX=mktime -e 'print mktime(0, 30, 9, 23, 11, 126, 0, 0, -1), "\n"'
}

# The guards' settings, for a script to change after sourcing this file:
# the binaries (space-separated) whose daemons are this run's, more process
# roots to look under, and with use_state the state folder of those daemons.
RP_BINS=$N/bin/raptorpack
EXTRA_ROOTS=
use_state() {
	RP_STATE=$1
	SOCK=$RP_STATE/daemon.sock
}
use_state "$RAPTORPACK_HOME/state"
REAL_HOME=$(dscl . -read "/Users/$(id -un)" NFSHomeDirectory 2>/dev/null | sed -n 's/^NFSHomeDirectory: //p')

# Writes the stub claude to $N/bin/claude.
stub_claude() {
	# The claude stub sleeps, or with RP_STUB_LOOP=1 runs the shell code in
	# $N/claude.run once it appears, as its own child so the call is this
	# claude's, and writes the output and "exit CODE" to $N/claude.out. With
	# RP_STUB_WAITER=1 as well, it runs Claude's waiter hook instead, again and
	# again, and appends what the waiter prints and "exit CODE" to $N/claude.wake.
	# The loop has no word -p alone: the waiter would take it for claude -p.
	#
	# With RP_STUB_LOOP=1 that code can also ask the user as Claude does: `asks` with a
	# call's ID and its questions, then `ran_question` and `gave_result` after an answer,
	# or `esc_question`. They write what Claude writes to its transcript, the call only once
	# the question is over, and the output of the question's hook to $N/claude.answer. The
	# hook's PID is in $N/claude.asking.
	cat >"$N/claude.lib" <<'EOF' || exit 1
transcript() {
	printf '{"type":"%s","timestamp":"%s",%s}\n' "$1" "$(date -u +%Y-%m-%dT%H:%M:%S.000Z)" "$2" \
		>>"$(echo "$HOME"/.claude/projects/*/"e2e-$$.jsonl")"
}
asks() {
	input="{\"questions\":$2}"
	printf '{"session_id":"e2e-%s","cwd":"%s","permission_mode":"default","hook_event_name":"PermissionRequest","tool_name":"AskUserQuestion","tool_input":%s}' \
		$$ "$PWD" "$input" >"$n/claude.payload"
	"$n/bin/raptorpack" hook claude question <"$n/claude.payload" >"$n/claude.answer" 2>&1 &
	echo $! >"$n/claude.asking"
}
ran_question() {
	printf '{"session_id":"e2e-%s","hook_event_name":"PostToolUse","tool_name":"AskUserQuestion","tool_use_id":"%s","tool_input":%s}' \
		$$ "$1" "$input" | "$n/bin/raptorpack" hook claude post-tool
}
called() {
	transcript assistant "\"message\":{\"role\":\"assistant\",\"model\":\"claude-test\",\"stop_reason\":\"tool_use\",\"content\":[{\"type\":\"tool_use\",\"id\":\"$1\",\"name\":\"AskUserQuestion\",\"input\":$input}]}"
}
gave_result() {
	called "$1"
	transcript user "\"toolUseResult\":{\"answers\":{}},\"message\":{\"role\":\"user\",\"content\":[{\"type\":\"tool_result\",\"tool_use_id\":\"$1\",\"content\":\"answered\"}]}"
	sleep 1.1 # Claude never asks the same again within a second
}
esc_question() {
	called "$1"
	transcript user "\"toolUseResult\":\"User rejected tool use\",\"message\":{\"role\":\"user\",\"content\":[{\"type\":\"tool_result\",\"tool_use_id\":\"$1\",\"is_error\":true,\"content\":\"The user doesn't want to proceed with this tool use.\"}]}"
	transcript user "\"message\":{\"role\":\"user\",\"content\":[{\"type\":\"text\",\"text\":\"[Request interrupted by user for tool use]\"}]}"
	sleep 1.1
}
EOF
	{
		printf '#!/bin/bash\nn='%s'\n' "$N"
		cat <<'EOF'
printf '\033]7501;state=idle:app=claude\007'
echo "stub claude ready"
[ -n "${RP_STUB_LOOP:-}" ] || exec -a "$n/bin/claude" /bin/sleep 100000
exec -a "$n/bin/claude" /bin/bash -c '
n=$1
while [ -n "${RP_STUB_WAITER:-}" ]; do
	printf "{\"session_id\":\"stub-claude\",\"hook_event_name\":\"Stop\"}" |
		"$n/bin/raptorpack" hook claude wait 2>>"$n/claude.wake"
	echo "exit $?" >>"$n/claude.wake"
	sleep 1
done
. "$n/claude.lib"
while :; do
	if [ -e "$n/claude.run" ]; then
		code=$(cat "$n/claude.run")
		rm -f "$n/claude.run"
		eval "$code" >"$n/claude.out.tmp" 2>&1 </dev/null
		echo "exit $?" >>"$n/claude.out.tmp"
		mv "$n/claude.out.tmp" "$n/claude.out"
	fi
	sleep 0.1
done' claude "$n"
EOF
	} >"$N/bin/claude" && chmod +x "$N/bin/claude" || exit 1

	# The claude stub first writes its session file and the sample transcript
	# (with its subagent and plan) under the test HOME and $N/app, or $N/repo or
	# $N/rwork when started there. The sample's times move to a minute ago and its /src/app to
	# that folder: the daemon shows a plan only for 10 minutes after its last step.
	# Before that, `claude -p` prints Claude's stream-json (a Read, "stub step",
	# then after $N/claude.slow's seconds, if any, and once $N/claude.hold is gone, "stub answer") and exits.
	{
		printf '#!/bin/bash\nn='%s' src='%s' home='%s' cwd='%s' repo='%s'\n' "$N" "$ROOT/testdata/snap/src/claude" "$HOME" "$N/app" "$N/repo"
		cat <<'EOF'
[ "${1:-}" = --version ] && exec echo "1.0.0 (stub)"
printf -v argv ' %q' "$0" "HOME=$HOME" "PATH=$PATH" "$@"
printf '%s\n' "${argv# }" >>"$n/argv.claude"
for arg; do
	[ "$arg" = -p ] || continue
	echo '{"type":"system","subtype":"init","model":"stub-model","cwd":"'"$PWD"'"}'
	echo '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"README.md"}}]}}'
	echo '{"type":"assistant","message":{"content":[{"type":"text","text":"stub step"}]}}'
	[ -f "$n/claude.slow" ] && sleep "$(cat "$n/claude.slow")"
	while [ -f "$n/claude.hold" ]; do sleep 0.1; done
	echo '{"type":"result","subtype":"success","result":"stub answer","is_error":false}'
	exit 0
done
for dir in "$repo" "$n/rwork"; do
	[ "$(pwd -P)" = "$(cd "$dir" 2>/dev/null && pwd -P)" ] && cwd=$dir
done
id=e2e-$$
project=$home/.claude/projects/$(printf %s "$cwd" | sed 's/[^A-Za-z0-9]/-/g')
at=$(/usr/bin/perl -MPOSIX=strftime -e 'print strftime("%Y-%m-%dT%H:%M:", gmtime(time - 60))')
moved() { sed -e "s|2026-12-02T10:00:|$at|g" -e "s|/src/app|$cwd|g" "$1"; }
mkdir -p "$home/.claude/sessions" "$project/$id/subagents" "$cwd/docs/plans"
cp "$src/docs/plans/20261202-tabs.md" "$cwd/docs/plans/"
cp "$src/session/subagents/agent-a77.meta.json" "$project/$id/subagents/"
moved "$src/session/subagents/agent-a77.jsonl" >"$project/$id/subagents/agent-a77.jsonl"
moved "$src/session.jsonl" >"$project/$id.jsonl"
printf '{"sessionId":"%s","cwd":"%s","status":"idle"}\n' "$id" "$cwd" >"$home/.claude/sessions/$$.tmp"
mv "$home/.claude/sessions/$$.tmp" "$home/.claude/sessions/$$.json"
EOF
		sed 1d "$N/bin/claude"
	} >"$N/bin/claude.new" && mv "$N/bin/claude.new" "$N/bin/claude" && chmod +x "$N/bin/claude" || exit 1
}

# The PIDs of every daemon running from a binary in $RP_BINS: os.Executable
# may give /private/tmp for /tmp.
daemon_pids() {
	# As arguments the paths would have ps show this awk as a daemon too.
	ps -axww -o pid=,command= | BINS=$RP_BINS awk '
		BEGIN {
			n = split(ENVIRON["BINS"], bins, " ")
			for (i = 1; i <= n; i++) { sub(/^(\/private)?\/tmp/, "", bins[i]); bins[i] = bins[i] " daemon" }
		}
		{ pid = $1; $1 = ""; sub(/^ /, "") }
		{
			for (i = 1; i <= n; i++)
				if (substr($0, length($0) - length(bins[i]) + 1) == bins[i]) { print pid; next }
		}'
}

# Stops the server first, so its sidecar can't start a new daemon, then
# every daemon of this run, by PID.
stop_all() {
	stop_server
	for pid in $(daemon_pids); do
		kill "$pid" 2>/dev/null
	done
	i=0
	while [ -n "$(daemon_pids)" ] && [ "$i" -lt 50 ]; do
		sleep 0.1
		i=$((i + 1))
	done
	for pid in $(daemon_pids); do
		kill -9 "$pid" 2>/dev/null
	done
}

# The PIDs under the roots given, them included.
tree_of() {
	ps -axo pid=,ppid= | awk -v roots="$*" '
		{ parent[$1] = $2 }
		END {
			n = split(roots, r, " ")
			for (i = 1; i <= n; i++) keep[r[i]] = 1
			do {
				grew = 0
				for (p in parent) if (!(p in keep) && (parent[p] in keep)) { keep[p] = 1; grew = 1 }
			} while (grew)
			for (p in keep) print p
		}'
}

# Fails the run at once on any sign of a real agent or of a daemon outside
# the test HOME.
no_real_agents() {
	for agent in $AGENTS; do
		where=$(command -v "$agent") || continue
		case $where in
		"$N/bin/"*) ;;
		*)
			echo "guard: $agent is $where, not a stub" >&2
			exit 1
			;;
		esac
	done
	for tool in gh brew; do
		if where=$(command -v "$tool"); then
			echo "guard: $tool is $where on the test PATH" >&2
			exit 1
		fi
	done
	daemons=$(daemon_pids)
	# shellcheck disable=SC2086 # lists of PIDs
	for pid in $(tree_of "$PID" $daemons $EXTRA_ROOTS); do
		comm=$(ps -o comm= -p "$pid" 2>/dev/null) || continue
		name=${comm##*/}
		case $name in
		osascript | security)
			echo "guard: process $pid runs $comm: a real tasks provider" >&2
			exit 1
			;;
		esac
		for agent in $AGENTS; do
			if [ "$name" = "$agent" ]; then
				case $comm in
				"$N/bin/"*) ;;
				*)
					echo "guard: process $pid runs $comm, not a stub" >&2
					exit 1
					;;
				esac
			fi
		done
	done
	hub_path_fixed
	for pid in $daemons; do
		env=$(ps -E -ww -o command= -p "$pid") || continue
		case " $env " in
		*" HOME=$HOME "*) ;;
		*" HOME="*)
			echo "guard: daemon $pid has another HOME than $HOME" >&2
			exit 1
			;;
		*)
			# A daemon opens its files before its socket.
			if [ -S "$SOCK" ]; then
				daemon_files_are_ours "$pid"
			fi
			;;
		esac
	done
}

# Fails the run at once unless every stub ran from $N/bin with the test HOME
# and the fixed PATH, as its line in $N/argv.* tells. Rex puts the login
# shell's PATH, the fixed one too, after a pane's own: an entry seen before
# counts once.
hub_path_fixed() {
	for log in "$N"/argv.*; do
		[ -f "$log" ] || continue
		while IFS= read -r line; do
			case ${line%% *} in
			"$N/bin/"*) ;;
			*)
				echo "guard: ${log##*/} has a run outside $N/bin: $line" >&2
				exit 1
				;;
			esac
			rest=${line#* }
			home=${rest%% *}
			rest=${rest#* }
			path=${rest%% *}
			path=$(printf '%s' "${path#PATH=}" | awk -v RS=: '!seen[$0]++ { printf "%s%s", sep, $0; sep = ":" }')
			[ "$home" = "HOME=$HOME" ] && [ "${rest#PATH=}" != "$rest" ] && [ "$path" = "$PATH" ] || {
				echo "guard: ${log##*/} has a run without HOME=$HOME and the fixed PATH: $line" >&2
				exit 1
			}
		done <"$log"
	done
}

# macOS may hide another process's environment from ps -E: then daemon $1's
# open files tell where it works. lsof shows /tmp as /private/tmp.
daemon_files_are_ours() {
	files=$(/usr/sbin/lsof -a -p "$1" -Fn 2>/dev/null | sed -n 's/^n//p' | sed 's|^/private/tmp/|/tmp/|')
	if ! printf '%s\n' "$files" | grep -q "^$RP_STATE/"; then
		echo "guard: daemon $1 has no file open under $RP_STATE" >&2
		exit 1
	fi
	if [ -n "$REAL_HOME" ] && printf '%s\n' "$files" | grep -q "^$REAL_HOME/"; then
		echo "guard: daemon $1 has files open under $REAL_HOME:" >&2
		printf '%s\n' "$files" | grep "^$REAL_HOME/" >&2
		exit 1
	fi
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

# Runs check $1 between two guards.
guarded() {
	no_real_agents
	check "$@"
	no_real_agents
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
