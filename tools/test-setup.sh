#!/bin/sh
# shellcheck disable=SC2329,SC2016,SC2030,SC2031 # the checks run through check; subshells change RP
# The real `raptorpack setup`, `doctor` and `uninstall` as a normal install in a
# throwaway HOME, on a throwaway Rex Server. Never the user's server, HOME or
# agents: `rp` is the only way to the binary, and it checks that each time.

# testlib.sh takes Go off the PATH and moves HOME, where Go's folders are.
GO_BIN=$(command -v go) || {
	echo "go is not on PATH" >&2
	exit 1
}
GOENV=$("$GO_BIN" env GOENV) GOCACHE=$("$GO_BIN" env GOCACHE)
GOMODCACHE=$("$GO_BIN" env GOMODCACHE) GOPATH=$("$GO_BIN" env GOPATH)
export GOENV GOCACHE GOMODCACHE GOPATH GOPROXY=off

# shellcheck source=tools/testlib.sh
. "$(dirname "$0")/testlib.sh"
trap 'stop_all; cleanup' EXIT
require_rex_1_1

unset RAPTORPACK_HOME REX_CONFIG
RP=$HOME/opt/raptorpack
RP_BINS="$RP $HOME/.local/bin/raptorpack"
use_state "$HOME/.local/state/raptorpack"
INIT=$HOME/.config/rex/init.lua
# What setup writes to, in the HOME.
FOLDERS=".config .local .claude .codex .gemini .pi .cursor"
rm "$HOME/.config/rex/extensions" "$INIT" || exit 1

# A login shell finds the link that setup makes.
export PATH="$N/bin:$HOME/.local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
printf 'export HOME=%s PATH=%s\n' "'$HOME'" "'$PATH'" >"$HOME/.zprofile"

# Exits unless all that the binary reads and writes is this run's.
only_ours() {
	stop() {
		echo "guard: $*" >&2
		exit 1
	}
	case $N in
	/tmp/r.????) ;;
	*) stop "the test's folder is $N" ;;
	esac
	[ "$HOME" = "$N/h" ] || stop "HOME is $HOME, not $N/h"
	[ "$REX_SERVER" = "unix://$N/rex.sock" ] || stop "REX_SERVER is $REX_SERVER, not the test server's"
	[ "$RP_STATE" = "$N/h/.local/state/raptorpack" ] || stop "the state folder is $RP_STATE, not the one in $N/h"
	for name in RAPTORPACK_HOME REX_CONFIG $AGENT_VARS; do
		eval "value=\${$name:-}"
		[ -z "$value" ] || stop "$name is set to $value"
	done
	outside=$(for folder in $FOLDERS; do
		[ ! -e "$HOME/$folder" ] || find "$HOME/$folder" -type l
	done | while IFS= read -r link; do
		case $(readlink -f "$link" || readlink "$link") in
		("/private$N/"* | "$N/"*) ;;
		(*) echo "$link" ;;
		esac
	done)
	[ -z "$outside" ] || stop "a link in the test HOME leads out of $N: $outside"
	[ "$(command -v claude)" = "$N/bin/claude" ] || stop "claude is $(command -v claude), not the stub"
}

# Every call of the binary, which can't ask.
rp() {
	only_ours
	"$RP" "$@" </dev/null
}

# The guard comes first: with one value changed, `rp` stops and runs nothing.
# A stub stands in for the binary, in case the guard is what's broken.
guard_stops_setup() {
	printf '#!/bin/sh\ntouch %s\n' "'$N/ran'" >"$N/not-setup" && chmod +x "$N/not-setup" || return 1
	stops "HOME is" "HOME=${REAL_HOME:-/Users/x}" || return 1
	stops "REX_SERVER is" "REX_SERVER=unix://${REAL_HOME:-/Users/x}/rex.sock" || return 1
	stops "the state folder is" "RP_STATE=${REAL_HOME:-/Users/x}/.local/state/raptorpack" || return 1
	stops "RAPTORPACK_HOME is" "RAPTORPACK_HOME=$N/rp" || return 1
	stops "CLAUDE_CONFIG_DIR is" "CLAUDE_CONFIG_DIR=${REAL_HOME:-/Users/x}/.claude" || return 1
	stops "claude is" "PATH=/usr/bin:/bin" || return 1
	ln -s /usr/share "$HOME/.config/raptorpack"
	stops "a link in the test HOME" "HOME=$HOME"
	caught=$?
	rm "$HOME/.config/raptorpack"
	[ "$caught" = 0 ] || return 1
	(RP=$N/not-setup && rp) && [ -e "$N/ran" ] || {
		echo "the guard stops a run that is all right" >&2
		return 1
	}
	rm "$N/ran"
}

# With the setting $2, `rp` exits with "guard: $1…" and runs nothing.
stops() {
	why=$( (
		trap - EXIT
		RP=$N/not-setup
		export "${2?}"
		rp setup
		echo "it went on"
	) 2>&1)
	case $why in
	*"it went on"*) ;;
	"guard: $1 "*) [ -e "$N/ran" ] || return 0 ;;
	esac
	echo "the guard missed $2: ${why:-no error}" >&2
	return 1
}

# Builds version $1 from $N/src to $2, with what git tracks as it is in the
# worktree.
build() {
	[ -d "$N/src" ] || {
		mkdir "$N/src" &&
			(cd "$ROOT" && git ls-files -z | perl -0lne 'print if -e' | tar -cf - --null -T -) | tar -xf - -C "$N/src" || return 1
	}
	(cd "$N/src" && "$GO_BIN" build -o "$2" \
		-ldflags "-X github.com/evgeny-golubev/raptorpack/internal/version.Version=$1" ./cmd/raptorpack)
}

# `claude plugin` and --version are the Go tests' stub, which logs to
# ~/claude.log. As $N/argv.claude has these calls too, no_real_agents sees one
# from elsewhere. Any other call is testlib's stub agent.
stub_claude
sed -n '/^const claudeStub = `/,/^`$/p' "$ROOT/internal/setup/claudeplugin_test.go" |
	sed -e '1s/.*`//' -e '$d' >"$N/claude-plugin"
grep -q 'marketplace add' "$N/claude-plugin" || {
	echo "no claudeStub in claudeplugin_test.go" >&2
	exit 1
}
{
	printf '#!/bin/bash\nn='%s'\n' "$N"
	cat <<'EOF'
case ${1:-} in
--version) exec /bin/sh "$n/claude-plugin" "$@" ;;
plugin)
	printf -v argv ' %q' "$0" "HOME=$HOME" "PATH=$PATH" "$@"
	printf '%s\n' "${argv# }" >>"$n/argv.claude"
	exec /bin/sh "$n/claude-plugin" "$@"
	;;
esac
EOF
	sed 1d "$N/bin/claude"
} >"$N/bin/claude.new" && mv "$N/bin/claude.new" "$N/bin/claude" && chmod +x "$N/bin/claude" || exit 1
# Setup only asks the others for their version.
for agent in codex agy pi opencode cursor-agent; do
	printf '#!/bin/sh\n[ "$*" = --version ] && echo "1.0.0 (stub)"\n' >"$N/bin/$agent" && chmod +x "$N/bin/$agent" || exit 1
done

# What the user had before RaptorPack. ~/.local/state is there already: other
# programs share it, and --purge leaves it, also when setup made it.
users_home() {
	mkdir -p "$HOME/.claude/plugins" "$HOME/.codex" "$HOME/.local/state" "$HOME/opt" "$N/app" || return 1
	echo '-- my own configuration' >"$INIT"
	printf '{\n  "model": "opus",\n  "hooks": {\n    "Stop": [{"hooks": [{"type": "command", "command": "true"}]}]\n  }\n}\n' \
		>"$HOME/.claude/settings.json"
	printf '{\n  "theirs": {}\n}\n' >"$HOME/.claude/plugins/known_marketplaces.json"
	printf '{"version": 2, "plugins": {\n  "theirs@theirs": [{"scope": "user", "version": "3.0.0"}]\n}}\n' \
		>"$HOME/.claude/plugins/installed_plugins.json"
	echo 'model = "stub"' >"$HOME/.codex/config.toml"
}

# Every folder, link and file, with its mode and sum, in the folders that setup
# writes to. Without Rex's own state and what the stub claude writes.
home_files() {
	(cd "$HOME" && for folder in $FOLDERS; do
		[ ! -e "$folder" ] || find "$folder" \( -path .local/state/rex -o -path .claude/projects -o -path .claude/sessions \) -prune -o -print
	done | sort | while IFS= read -r path; do
		if [ -L "$path" ]; then
			echo "$path -> $(readlink "$path")"
		elif [ -f "$path" ]; then
			echo "$path $(stat -f %Lp "$path") $(shasum -a 256 <"$path")"
		else
			echo "$path $(stat -f '%HT %Lp' "$path")"
		fi
	done)
}

# Runs `rp $@` with its output in $N/out, which it shows on a failure.
rp_works() {
	only_ours # here too, where its message is seen
	rp "$@" >"$N/out" 2>&1 || {
		echo "raptorpack $* exits $?:" >&2
		cat "$N/out" >&2
		return 1
	}
}

said() {
	grep -qF "$1" "$N/out" || {
		echo "it doesn't say '$1':" >&2
		cat "$N/out" >&2
		return 1
	}
}

daemon_answers() {
	[ -S "$SOCK" ] && [ -n "$(daemon_pids)" ]
}

plugin_listed() {
	rx server status --json | grep -q '"name": *"raptorpack"'
}

# The sidecars, ponds and Dashboards of every session: "flavor id".
our_blocks() {
	rx "do" -s "$S" -e "
for _, s in ipairs(rex.call('session.list').sessions) do
	local r = rex.call('session.view', { session_id = s.session_id })
	for _, w in ipairs((r.view or r).windows) do
		for _, l in ipairs(w.layers) do
			for _, b in ipairs(l.blocks) do
				if b.flavor:find('dev.raptorpack.', 1, true) == 1 then print(b.flavor .. ' ' .. b.block_id) end
			end
		end
	end
end
print('end')"
}

no_blocks_of_ours() {
	[ "$(our_blocks)" = end ]
}

sidecar_drawn() {
	[ "$(sidecar_state "$SIDE" drawn_seq)" -gt 0 ] 2>/dev/null && shows "$SIDE" claude
}

S='' SIDE=''

smoke_setup_fresh() {
	S=$(new_session setup) || return 1
	home_files >"$N/home.before"
	rp_works setup --yes && said "Rex has read its configuration again." || return 1
	within 60 daemon_answers || {
		echo "no daemon at $SOCK within 6 s of setup" >&2
		return 1
	}
	plugin_listed || {
		echo "server.status doesn't list the plugin" >&2
		return 1
	}

	shell=$(focused_block "$S") || return 1
	start=$(now_ms)
	rx run -s "$S" -b "$shell" --split=below --focus=false --shell=none -- "$N/bin/claude" >/dev/null || return 1
	wait_blocks "$S" dev.raptorpack.sidecar 1 || return 1
	took=$(($(now_ms) - start))
	[ "$took" -le 5000 ] || {
		echo "the sidecar came after $took ms" >&2
		return 1
	}
	SIDE=$(our_blocks | sed -n 's/^dev\.raptorpack\.sidecar //p')
	# With no client attached, nothing draws the block until it has a size.
	rx block call -b "$SIDE" resize '{"columns":40,"rows":20}' >/dev/null || return 1
	within 100 sidecar_drawn || {
		echo "the sidecar draws no claude: $(rx block call -b "$SIDE" state '{}')" >&2
		rx capture -b "$SIDE" >&2
		return 1
	}

	for hook in "claude wait" "claude post-tool"; do
		grep -qF "'$RP' hook $hook" "$HOME/.claude/settings.json" || {
			echo "no hook '$hook' in settings.json:" >&2
			cat "$HOME/.claude/settings.json" >&2
			return 1
		}
	done
	rp_works setup --yes --only claude-plugin || return 1
	for call in "plugin marketplace add $RP_STATE/claude-plugins" "plugin install raptorpack@raptorpack"; do
		grep -qF "$call" "$HOME/claude.log" || {
			echo "setup didn't run claude $call:" >&2
			cat "$HOME/claude.log" >&2
			return 1
		}
	done
	rp_works doctor || return 1
	rp_works setup --yes && said "Nothing to change."
}

smoke_uninstall_fresh() {
	pids=$(daemon_pids)
	[ "$(printf '%s\n' "$pids" | grep -c .)" = 1 ] || {
		echo "not exactly one daemon runs: ${pids:-none}" >&2
		return 1
	}
	rp_works uninstall --yes --purge && said "Deleted RaptorPack's settings and state." || return 1
	within 50 no_blocks_of_ours || {
		echo "left after uninstall: $(our_blocks)" >&2
		return 1
	}
	# A block left open would start a daemon after 5 s without a heartbeat.
	sleep 8
	[ -z "$(daemon_pids)" ] || {
		echo "a daemon runs again after uninstall" >&2
		return 1
	}
	status=$(rx server status --json) || return 1
	case $status in
	*'"raptorpack"'*)
		echo "server.status still lists the plugin: $status" >&2
		return 1
		;;
	esac
	home_files >"$N/home.after"
	diff "$N/home.before" "$N/home.after" >&2 || {
		echo "the HOME isn't as it was before setup" >&2
		return 1
	}
}

users_home && build 9.0.0 "$RP" || exit 1
no_real_agents
guard_stops_setup || exit 1
echo "ok   guard_stops_setup"
start_server || exit 1
guarded smoke_setup_fresh
guarded smoke_uninstall_fresh
summary
