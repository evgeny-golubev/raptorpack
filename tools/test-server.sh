#!/bin/sh
# shellcheck disable=SC2329 # the checks run through check
# Runs lua/raptorpack/test_*.lua, assets/rex/test.lua and the smoke checks
# against a throwaway Rex Server with its own HOME, never the user's server.
# shellcheck source=tools/testlib.sh
. "$(dirname "$0")/testlib.sh"

require_rex_1_1
# A stub CLI in place of the real binary: the plugin's calls land in
# $N/cli.log, and no daemon starts. The plugin finds it through snap/bin, as
# the daemon writes it; smoke_load_ensures removes it, since test_cli.lua
# wants none.
printf '#!/bin/sh\necho "$*" >>"%s/cli.log"\n' "$N" >"$N/bin/raptorpack"
chmod +x "$N/bin/raptorpack"
mkdir -p "$RAPTORPACK_HOME/state/snap"
echo "$N/bin/raptorpack" >"$RAPTORPACK_HOME/state/snap/bin"
start_server || exit 1
S=$(new_session tests) || exit 1

# The server sees the test HOME and none of the user's agent variables.
smoke_isolated() {
	got=$(rx "do" -s "$S" -e "
local out = { os.getenv('HOME') }
for name in ('$AGENT_VARS'):gmatch('%S+') do
	if os.getenv(name) then
		out[#out + 1] = name
	end
end
print(table.concat(out, ' '))") || return 1
	[ "$got" = "$HOME" ] || {
		echo "server env: $got, want only HOME=$HOME" >&2
		return 1
	}
}

# Runs each Lua file given in the test session.
run_lua() {
	for f; do
		[ -f "$f" ] && check rx "do" -s "$S" "$f"
	done
}

# A failing Lua test makes the runner fail: it runs in a subshell with its
# own counts, so this run's counts and exit stay as they are.
runner_fails_on_lua_error() {
	mkdir -p "$N/selfcheck"
	echo 'error("deliberate failure")' >"$N/selfcheck/test_fail.lua"
	if (
		trap - EXIT
		# shellcheck disable=SC2034 # read by summary
		passed=0 failed=0
		run_lua "$N/selfcheck/test_fail.lua"
		summary
	) >"$N/selfcheck.log" 2>&1; then
		echo "the runner passed a failing Lua test:" >&2
		cat "$N/selfcheck.log" >&2
		return 1
	fi
}

# Waits until the server log shows the plugin loaded.
smoke_plugin_loaded() {
	i=0
	until grep -q "raptorpack: loaded" "$N/server.log"; do
		i=$((i + 1))
		if [ "$i" -gt 50 ]; then
			echo "no 'raptorpack: loaded' in the server log" >&2
			return 1
		fi
		sleep 0.1
	done
}

# The plugin's load runs `raptorpack daemon --ensure` once, with no sidecar
# open yet.
smoke_load_ensures() {
	[ "$(blocks_of "$S" dev.raptorpack.sidecar)" = 0 ] || {
		echo "a sidecar exists before the daemon runs" >&2
		return 1
	}
	i=0
	until [ -s "$N/cli.log" ]; do
		i=$((i + 1))
		if [ "$i" -gt 50 ]; then
			echo "the plugin did not run raptorpack" >&2
			return 1
		fi
		sleep 0.1
	done
	rm -f "$RAPTORPACK_HOME/state/snap/bin"
	# A second run would come right after the first.
	sleep 0.5
	got=$(cat "$N/cli.log")
	[ "$got" = "daemon --ensure" ] || {
		echo "cli.log: $got, want one 'daemon --ensure'" >&2
		return 1
	}
}

check smoke_isolated
check smoke_plugin_loaded
check smoke_load_ensures
check runner_fails_on_lua_error
run_lua "$ROOT"/lua/raptorpack/test_*.lua "$ROOT/assets/rex/test.lua"
summary
