#!/bin/sh
# shellcheck disable=SC2329 # the checks run through check
# End to end on a throwaway Rex Server: the plugin starts the real daemon,
# which opens a sidecar for a stub agent and feeds it. Never the user's
# server, HOME or agents.
# shellcheck source=tools/testlib.sh
. "$(dirname "$0")/testlib.sh"

require_rex_1_1
[ -x "$ROOT/bin/raptorpack" ] || {
	echo "no $ROOT/bin/raptorpack: run make build" >&2
	exit 1
}
cp "$ROOT/bin/raptorpack" "$N/bin/raptorpack" || exit 1
RP=$N/bin/raptorpack
SOCK=$RAPTORPACK_HOME/state/daemon.sock
SNAP=$RAPTORPACK_HOME/state/snap
# The plugin finds the binary through snap/bin, as the daemon writes it, from
# the first `daemon --ensure` on: the login PATH may hold a real raptorpack,
# whose daemon the guard would not see.
mkdir -p "$SNAP" && echo "$RP" >"$SNAP/bin" || exit 1
REAL_HOME=$(dscl . -read "/Users/$(id -un)" NFSHomeDirectory 2>/dev/null | sed -n 's/^NFSHomeDirectory: //p')

# Stub agents: each tells Rex it is idle, then sleeps under its own full path,
# so the guard can tell it from a real agent.
for agent in claude codex; do
	cat >"$N/bin/$agent" <<EOF
#!/bin/bash
printf '\\033]7501;state=idle:app=$agent\\007'
echo "stub $agent ready"
exec -a "$N/bin/$agent" /bin/sleep 100000
EOF
	chmod +x "$N/bin/$agent"
done

# The PIDs of every daemon running from this run's binary: os.Executable may
# give /private/tmp for /tmp.
daemon_pids() {
	ps -axww -o pid=,command= | awk -v suffix="${N#/tmp}/bin/raptorpack daemon" '
		{ pid = $1; $1 = ""; sub(/^ /, "") }
		substr($0, length($0) - length(suffix) + 1) == suffix { print pid }'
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
trap 'stop_all; cleanup' EXIT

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
	daemons=$(daemon_pids)
	# shellcheck disable=SC2086 # lists of PIDs
	for pid in $(tree_of "$PID" $daemons $EXTRA_ROOTS); do
		comm=$(ps -o comm= -p "$pid" 2>/dev/null) || continue
		name=${comm##*/}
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

# macOS may hide another process's environment from ps -E: then daemon $1's
# open files tell where it works. lsof shows /tmp as /private/tmp.
daemon_files_are_ours() {
	files=$(/usr/sbin/lsof -a -p "$1" -Fn 2>/dev/null | sed -n 's/^n//p' | sed 's|^/private/tmp/|/tmp/|')
	if ! printf '%s\n' "$files" | grep -q "^$RAPTORPACK_HOME/"; then
		echo "guard: daemon $1 has no file open under $RAPTORPACK_HOME" >&2
		exit 1
	fi
	if [ -n "$REAL_HOME" ] && printf '%s\n' "$files" | grep -q "^$REAL_HOME/"; then
		echo "guard: daemon $1 has files open under $REAL_HOME:" >&2
		printf '%s\n' "$files" | grep "^$REAL_HOME/" >&2
		exit 1
	fi
}

# Runs check $1 between two guards.
guarded() {
	no_real_agents
	check "$@"
	no_real_agents
}

daemon_answers() {
	[ -S "$SOCK" ] && [ -n "$(daemon_pids)" ]
}

# The id of session $1's only sidecar.
sidecar_block() {
	rx "do" -s "$1" -e "
local r = rex.call('session.view', { session_id = '$1' })
for _, w in ipairs((r.view or r).windows) do
	for _, l in ipairs(w.layers) do
		for _, b in ipairs(l.blocks) do
			if b.flavor == 'dev.raptorpack.sidecar' then print(b.block_id) return end
		end
	end
end"
}

snapshot_shows() {
	[ -f "$FEED.json" ] && grep -q '"rex_link":true' "$FEED.json" &&
		grep -q "\"selected\":\"$AGENT\"" "$FEED.json"
}

screen_shows_agent() {
	screen=$(rx capture -b "$SIDE")
	printf '%s\n' "$screen" | grep -q claude &&
		printf '%s\n' "$screen" | grep -Eq 'needs you|working|idle'
}

# A MEMBERS row for the codex stub: the tab has two agents.
screen_shows_codex_row() {
	rx capture -b "$SIDE" | grep -q "● codex"
}

is_focused() {
	[ "$(focused_block "$S")" = "$1" ]
}

no_banner() {
	! rx capture -b "$SIDE" | grep -q reconnecting
}

banner_shows() {
	rx capture -b "$SIDE" | grep -q reconnecting
}

new_daemon() {
	daemon_answers && [ "$(daemon_pids)" != "$OLD" ]
}

S='' SIDE='' AGENT='' CODEX='' FEED='' OLD='' EXTRA_ROOTS=''

# The guard fails on an agent found on PATH or running outside $N/bin; each
# try runs in a subshell, where its exit ends only the try.
guard_catches_real_agents() {
	mkdir -p "$N/real"
	printf '#!/bin/sh\n' >"$N/real/codex"
	chmod +x "$N/real/codex"
	if (
		trap - EXIT
		PATH="$N/real:$PATH"
		no_real_agents
	) 2>/dev/null; then
		echo "the guard missed $N/real/codex on PATH" >&2
		return 1
	fi
	/bin/bash -c 'exec -a "$0" /bin/sleep 30' "$N/real/codex" &
	fake=$!
	sleep 0.2
	(
		trap - EXIT
		EXTRA_ROOTS=$fake
		no_real_agents
	) 2>/dev/null
	caught=$?
	kill "$fake"
	wait "$fake" 2>/dev/null
	[ "$caught" != 0 ] || {
		echo "the guard missed a running $N/real/codex" >&2
		return 1
	}
}

smoke_e2e_sidecar() {
	within 60 daemon_answers || {
		echo "no daemon socket at $SOCK within 6 s of the server's start" >&2
		return 1
	}
	S=$(new_session e2e) || return 1
	shell=$(focused_block "$S") || return 1
	AGENT=$(rx run -s "$S" -b "$shell" --split=below --focus=false --shell=none -- "$N/bin/claude") || return 1
	wait_blocks "$S" dev.raptorpack.sidecar 1 || return 1
	SIDE=$(sidecar_block "$S") || return 1
	# With no client attached, nothing draws the block until it has a size.
	rx block call -b "$SIDE" resize '{"columns":40,"rows":20}' >/dev/null || return 1
	i=0
	until window=$(sidecar_state "$SIDE" window) && [ -n "$window" ]; do
		i=$((i + 1))
		if [ "$i" -gt 50 ]; then
			echo "the sidecar found no window: $(rx block call -b "$SIDE" state '{}')" >&2
			return 1
		fi
		sleep 0.2
	done
	FEED=$SNAP/$(printf '%s' "$window" | sed 's/[^A-Za-z0-9._-]/_/g')
	within 100 snapshot_shows || {
		echo "$FEED.json has no rex_link:true with $AGENT selected: $(cat "$FEED.json" 2>/dev/null)" >&2
		return 1
	}
	within 100 screen_shows_agent || {
		echo "the sidecar shows no claude with a state:" >&2
		rx capture -b "$SIDE" >&2
		return 1
	}
	CODEX=$(rx run -s "$S" -b "$AGENT" --split=below --focus=false --shell=none -- "$N/bin/codex") || return 1
	within 100 screen_shows_codex_row || {
		echo "the sidecar shows no MEMBERS row for codex:" >&2
		rx capture -b "$SIDE" >&2
		return 1
	}
	rx focus -s "$S" "$SIDE" >/dev/null || return 1
	within 50 is_focused "$SIDE" || {
		echo "the sidecar did not take the focus: $(focused_block "$S")" >&2
		return 1
	}
	row=$(rx capture -b "$SIDE" | grep -n "● codex" | head -1 | cut -d: -f1)
	[ -n "$row" ] || {
		echo "no codex row on screen" >&2
		return 1
	}
	click "$S" "$SIDE" 5 "$row" || return 1
	within 100 is_focused "$CODEX" || {
		echo "the click focused $(focused_block "$S"), not $CODEX" >&2
		return 1
	}
}

smoke_e2e_reconnect() {
	[ -n "$SIDE" ] || {
		echo "skipped: smoke_e2e_sidecar did not pass" >&2
		return 1
	}
	OLD=$(daemon_pids)
	"$RP" daemon stop || return 1
	within 60 banner_shows || {
		echo "no reconnecting banner within 6 s of the daemon's stop:" >&2
		rx capture -b "$SIDE" >&2
		return 1
	}
	within 100 new_daemon || {
		echo "no new daemon within 10 s" >&2
		return 1
	}
	within 100 no_banner || {
		echo "the banner stayed with the new daemon:" >&2
		rx capture -b "$SIDE" >&2
		return 1
	}
}

no_real_agents
start_server || exit 1
check guard_catches_real_agents
guarded smoke_e2e_sidecar
guarded smoke_e2e_reconnect
summary
