#!/bin/sh
# shellcheck disable=SC2329,SC2016,SC2030,SC2031 # the checks run through check; subshells change RP
# The real `raptorpack setup`, `doctor`, `update` and `uninstall` as a normal
# install in a throwaway HOME, on a throwaway Rex Server, with releases from a
# server on 127.0.0.1. Never the user's server, HOME or agents, and never
# GitHub: `rp` is the only way to the binary, and it checks that each time.

# testlib.sh takes Go off the PATH and moves HOME, where Go's folders are.
GO_BIN=$(command -v go) || {
	echo "go is not on PATH" >&2
	exit 1
}
GOENV=$("$GO_BIN" env GOENV) GOCACHE=$("$GO_BIN" env GOCACHE)
GOMODCACHE=$("$GO_BIN" env GOMODCACHE) GOPATH=$("$GO_BIN" env GOPATH)
export GOENV GOCACHE GOMODCACHE GOPATH GOPROXY=off
# No https request leaves this Mac, so none reaches GitHub. Go never sends one
# to 127.0.0.1 through a proxy.
export HTTPS_PROXY=http://127.0.0.1:1
unset NO_PROXY no_proxy

# shellcheck source=tools/testlib.sh
. "$(dirname "$0")/testlib.sh"
HTTP_PID=
trap 'stop_all; [ -z "$HTTP_PID" ] || kill "$HTTP_PID"; cleanup' EXIT
require_rex_1_1

unset RAPTORPACK_HOME REX_CONFIG
RP=$HOME/opt/raptorpack
RP_BINS="$RP $HOME/.local/bin/raptorpack"
use_state "$HOME/.local/state/raptorpack"
REX=$HOME/.config/rex
INIT=$REX/init.lua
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
	case $RELEASES in
	http://127.0.0.1:[1-9]*) ;;
	*) stop "the releases are at $RELEASES, not on 127.0.0.1" ;;
	esac
	# After a "=" it is only the build's -ldflags, which Go keeps in the binary
	# also when they name no variable.
	LC_ALL=C grep -qaE "(^|[^=])$RELEASES" "$RP" || stop "the binary $RP doesn't take its releases from $RELEASES"
}

# Every call of the binary, which can't ask.
rp() {
	only_ours
	"$RP" "$@" </dev/null
}

# Serves $N/releases on a free port of 127.0.0.1, with each request in
# $N/http.log, and sets HTTP_PID and RELEASES.
RELEASES=
GITHUB_RELEASES=https://github.com/evgeny-golubev/raptorpack/releases
serve_releases() {
	mkdir "$N/releases" || return 1
	/usr/bin/python3 -u -m http.server 0 --bind 127.0.0.1 --directory "$N/releases" >>"$N/http.log" 2>&1 &
	HTTP_PID=$!
	within 100 grep -qs '^Serving HTTP on 127\.0\.0\.1 port ' "$N/http.log" || {
		echo "the server for the releases did not start:" >&2
		cat "$N/http.log" >&2
		return 1
	}
	RELEASES=http://127.0.0.1:$(sed -n 's/^Serving HTTP on 127\.0\.0\.1 port \([0-9]*\) .*/\1/p' "$N/http.log")
}

# The guard comes first: with one value changed, `rp` stops and runs nothing.
# A stub stands in for the binary, in case the guard is what's broken.
guard_stops_setup() {
	printf '#!/bin/sh\n# %s\ntouch %s\n' "$RELEASES" "'$N/ran'" >"$N/not-setup" && chmod +x "$N/not-setup" || return 1
	stops "HOME is" "HOME=${REAL_HOME:-/Users/x}" || return 1
	stops "REX_SERVER is" "REX_SERVER=unix://${REAL_HOME:-/Users/x}/rex.sock" || return 1
	stops "the state folder is" "RP_STATE=${REAL_HOME:-/Users/x}/.local/state/raptorpack" || return 1
	stops "RAPTORPACK_HOME is" "RAPTORPACK_HOME=$N/rp" || return 1
	stops "CLAUDE_CONFIG_DIR is" "CLAUDE_CONFIG_DIR=${REAL_HOME:-/Users/x}/.claude" || return 1
	stops "claude is" "PATH=/usr/bin:/bin" || return 1
	stops "the releases are" "RELEASES=$GITHUB_RELEASES" || return 1
	for address in "$GITHUB_RELEASES" "" "setup.release=$RELEASES"; do
		printf '#!/bin/sh\n# %s\ntouch %s\n' "$address" "'$N/ran'" >"$N/not-local" && chmod +x "$N/not-local" || return 1
		stops "the binary" "RP=$N/not-local" || return 1
	done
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
		rp update --yes
		echo "it went on"
	) 2>&1)
	case $why in
	*"it went on"*) ;;
	"guard: $1 "*) [ -e "$N/ran" ] || return 0 ;;
	esac
	echo "the guard missed $2: ${why:-no error}" >&2
	return 1
}

MODULE=github.com/evgeny-golubev/raptorpack/internal

# Builds version $1 from $N/src to $2, with what git tracks as it is in the
# worktree. It looks for releases at $RELEASES only.
build() {
	[ -d "$N/src" ] || {
		mkdir "$N/src" &&
			(cd "$ROOT" && git ls-files -z | perl -0lne 'print if -e' | tar -cf - --null -T -) | tar -xf - -C "$N/src" || return 1
	}
	(cd "$N/src" && "$GO_BIN" build -o "$2" \
		-ldflags "-X $MODULE/version.Version=$1 -X $MODULE/setup.releases=$RELEASES" ./cmd/raptorpack)
}

# Builds 9.1.0, whose Lua plugin also logs $MARK and has another action, and lays
# it out as GitHub has a release.
MARK="raptorpack: this is the plugin of 9.1.0"
ARCHIVE=raptorpack_9.1.0_darwin_$("$GO_BIN" env GOARCH).tar.gz
SUMS=$N/releases/latest/download/checksums.txt
release_9_1_0() {
	entry=$N/src/lua/raptorpack/init.lua
	folder=$N/releases/download/v9.1.0
	mkdir -p "$folder" "${SUMS%/*}" "$N/9.1.0" && echo "rex.log(\"$MARK\")" >>"$entry" &&
		echo 'rex.action({ name = "of_9_1_0", title = "Of 9.1.0", run = function() return "9.1.0" end })' >>"${entry%/*}/actions.lua" &&
		build 9.1.0 "$N/9.1.0/raptorpack" && tar -czf "$folder/$ARCHIVE" -C "$N/9.1.0" raptorpack &&
		(cd "$folder" && shasum -a 256 "$ARCHIVE") >"$SUMS"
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
for agent in agy pi opencode cursor-agent; do
	printf '#!/bin/sh\n[ "$*" = --version ] && echo "1.0.0 (stub)"\n' >"$N/bin/$agent" && chmod +x "$N/bin/$agent" || exit 1
done

# codex also runs in the Hub: it logs its call as testlib's claude does, its PID
# to $N/codex.pid and each line typed into its pane to $N/typed.codex.
{
	printf '#!/bin/bash\nn='%s'\n' "$N"
	cat <<'EOF'
[ "${1:-}" = --version ] && exec echo "1.0.0 (stub)"
printf -v argv ' %q' "$0" "HOME=$HOME" "PATH=$PATH" "$@"
printf '%s\n' "${argv# }" >>"$n/argv.codex"
echo $$ >"$n/codex.pid"
printf '\033]7501;state=idle:app=codex\007'
echo "stub codex ready"
exec -a "$n/bin/codex" /bin/bash -c '
while IFS= read -r line; do
	printf "%s\n" "$line" >>"$1/typed.codex"
done' codex "$n"
EOF
} >"$N/bin/codex" && chmod +x "$N/bin/codex" || exit 1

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

S='' CLAUDE='' SIDE=''

# Sets SIDE to the one sidecar, which draws the tab's claude.
draw_sidecar() {
	SIDE=$(our_blocks | sed -n 's/^dev\.raptorpack\.sidecar //p')
	# With no client attached, nothing draws the block until it has a size.
	rx block call -b "$SIDE" resize '{"columns":40,"rows":60}' >/dev/null || return 1
	within 100 sidecar_drawn || {
		echo "the sidecar draws no claude: $(rx block call -b "$SIDE" state '{}')" >&2
		rx capture -b "$SIDE" >&2
		return 1
	}
}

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
	CLAUDE=$(rx run -s "$S" -b "$shell" --split=below --focus=false --shell=none -- "$N/bin/claude") || return 1
	wait_blocks "$S" dev.raptorpack.sidecar 1 || return 1
	took=$(($(now_ms) - start))
	[ "$took" -le 5000 ] || {
		echo "the sidecar came after $took ms" >&2
		return 1
	}
	draw_sidecar || return 1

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

# A normal install of 9.0.0 with its daemon.
setup_9_0_0() {
	only_ours
	cmp -s "$N/raptorpack-9.0.0" "$RP" || cp "$N/raptorpack-9.0.0" "$RP" || return 1
	rp_works setup --yes && within 60 daemon_answers && within 100 all_at 9.0.0 || {
		echo "9.0.0 isn't installed with all its parts: $(versions)" >&2
		return 1
	}
}

# The versions of the binary, the Lua files, the plugin that Rex runs and the
# daemon that answers.
versions() {
	echo "$(rp version)" "$(cat "$REX/extensions/raptorpack/version.lua")" "$(cat "$RP_STATE/plugin.loaded")" \
		"$(rp doctor --json | perl -MJSON::PP -e 'local $/; print decode_json(<STDIN>)->{daemon}{version} // "none"')"
}

all_at() {
	[ "$(versions 2>/dev/null)" = "raptorpack $1 return \"$1\" $1 $1" ]
}

# Wants exactly the requests for "$@" in $N/http.log, which it empties.
asked_for() {
	printf 'GET %s\n' "$@" >"$N/http.want"
	sed -n 's/.*"\([A-Z]* [^ ]*\) HTTP.*/\1/p' "$N/http.log" | diff "$N/http.want" - >&2 || {
		echo "update asked for other files than it should" >&2
		return 1
	}
	: >"$N/http.log"
}

smoke_update_bad_sum() {
	setup_9_0_0 || return 1
	: >"$N/http.log"
	cp "$SUMS" "$N/sums" && echo "$(printf another | shasum -a 256 | cut -d ' ' -f 1)  $ARCHIVE" >"$SUMS" || return 1
	home_files | grep '^\.config/' >"$N/config.before"
	pids=$(daemon_pids)
	only_ours
	rp update --yes >"$N/out" 2>&1
	code=$?
	cp "$N/sums" "$SUMS" || return 1
	[ "$code" = 1 ] && said "doesn't have the checksum in checksums.txt" || {
		echo "update exits $code, want 1:" >&2
		cat "$N/out" >&2
		return 1
	}
	home_files | grep '^\.config/' | diff "$N/config.before" - >&2 && cmp "$N/raptorpack-9.0.0" "$RP" >&2 &&
		[ "$(ls -A "${RP%/*}")" = raptorpack ] && [ "$(daemon_pids)" = "$pids" ] && all_at 9.0.0 || {
		echo "after a wrong sum it isn't 9.0.0 as before: $(versions), $(ls -A "${RP%/*}"), daemon $pids then $(daemon_pids)" >&2
		return 1
	}
	asked_for /latest/download/checksums.txt "/download/v9.1.0/$ARCHIVE"
}

typed() {
	grep -qxF "$1" "$N/typed.codex" 2>/dev/null
}

# The sidecar has a codex row with $1.
codex_row() {
	rx capture -b "$SIDE" | grep codex | grep -qF "$1"
}

smoke_update() {
	setup_9_0_0 || return 1
	: >"$N/http.log"
	# The tab's claude still runs since smoke_setup_fresh.
	wait_blocks "$S" dev.raptorpack.sidecar 1 && draw_sidecar || return 1
	blocks=$(our_blocks)
	started=$(rp hub run codex "wait for me" --mode interactive --session "$S" --parent "$CLAUDE" --json) &&
		run=$(printf '%s\n' "$started" | perl -MJSON::PP -e 'local $/; print decode_json(<STDIN>)->{id}') &&
		within 100 [ -s "$N/codex.pid" ] || {
		echo "no Hub run of codex: $started" >&2
		return 1
	}
	agent=$(cat "$N/codex.pid")
	within 100 codex_row codex || {
		echo "the sidecar draws no codex before the update:" >&2
		rx capture -b "$SIDE" >&2
		return 1
	}
	pids=$(daemon_pids)
	! grep -qF "$MARK" "$N/server.log" || return 1

	rp_works update --yes && said "Installed RaptorPack 9.1.0." && said "Replaced the daemon, and Hub agents keep running." || return 1
	asked_for /latest/download/checksums.txt "/download/v9.1.0/$ARCHIVE" || return 1
	within 100 all_at 9.1.0 || {
		echo "after the update not all is 9.1.0: $(versions)" >&2
		return 1
	}
	[ "$(daemon_pids | grep -c .)" = 1 ] && [ "$(daemon_pids)" != "$pids" ] || {
		echo "daemon $pids is now $(daemon_pids)" >&2
		return 1
	}
	within 50 grep -qF "$MARK" "$N/server.log" || {
		echo "Rex doesn't run the plugin of 9.1.0" >&2
		return 1
	}
	[ "$(rx "do" -s "$S" of_9_1_0 2>&1)" = '"9.1.0"' ] || {
		echo "Rex has no action of 9.1.0: $(rx "do" -s "$S" of_9_1_0 2>&1)" >&2
		return 1
	}

	[ "$(cat "$N/codex.pid")" = "$agent" ] && [ "$(ps -o comm= -p "$agent")" = "$N/bin/codex" ] && [ "$(grep -c . "$N/argv.codex")" = 1 ] || {
		echo "the Hub agent $agent didn't live on: $(cat "$N/argv.codex")" >&2
		return 1
	}
	rp_works hub send "$run" "hello after the update" && within 50 typed "hello after the update" || {
		echo "the Hub agent got no message: $(cat "$N/typed.codex")" >&2
		return 1
	}
	rp_works doctor && said "Nothing is broken." || return 1
	# The end of the run is only on screen when the new plugin draws the new
	# daemon's data in the old block.
	! codex_row "■" && rp_works hub stop "$run" && within 100 codex_row "■" && sidecar_drawn && [ "$(our_blocks)" = "$blocks" ] || {
		echo "the sidecar doesn't draw the end of the run, or the blocks are others: $blocks, now $(our_blocks)" >&2
		rx capture -b "$SIDE" >&2
		return 1
	}
}

smoke_update_latest() {
	all_at 9.1.0 || {
		echo "skipped: smoke_update did not pass" >&2
		return 1
	}
	: >"$N/http.log"
	pids=$(daemon_pids)
	rp_works update --yes && said "RaptorPack 9.1.0 is the latest version." && said "The installed items need no change." || return 1
	asked_for /latest/download/checksums.txt || return 1
	[ "$(daemon_pids)" = "$pids" ] && all_at 9.1.0
}

# 9.1.0 goes without a trace too, and 9.0.0 is there for the checks after it.
smoke_uninstall_updated() {
	rp_works uninstall --yes --purge && within 50 no_blocks_of_ours && [ -z "$(daemon_pids)" ] || {
		echo "left after uninstall: daemon $(daemon_pids), $(our_blocks)" >&2
		return 1
	}
	home_files | diff "$N/home.before" - >&2 || {
		echo "the HOME isn't as it was before setup" >&2
		return 1
	}
	cp "$N/raptorpack-9.0.0" "$RP"
}

# RaptorPack 3's checkout and an older one, as links in the HOME lead to them.
V3=$N/raptorpack3
OLDER=$N/raptorpack3-stage2
V3_LINE='require("extensions.raptorpack.config")'

# Lua that adds the line $1 to $N/loads each time Rex loads it.
logs() {
	printf 'local f = assert(io.open("%s", "a"))\nf:write("%s\\n")\nf:close()\n' "$N/loads" "$1"
}

# The checkouts stand in for the real ones: only their names are the same.
v3_checkouts() {
	for checkout in "$V3" "$OLDER"; do
		mkdir -p "$checkout/raptorpack" "$checkout/bin" "$checkout/agents" \
			"$checkout/.claude-plugin" "$checkout/plugins/raptorpack/.claude-plugin" || return 1
		{
			logs "v3 config"
			echo 'rex.plugin{ name = "raptorpack", module = "extensions.raptorpack" }'
		} >"$checkout/raptorpack/config.lua"
		{
			logs "v3 plugin"
			echo 'rex.block_type({ name = "dev.test.v3", title = "v3", draw = function() end })'
		} >"$checkout/raptorpack/init.lua"
		for name in resume sidecar flow hub crab-pond; do
			mkdir "$checkout/rex-$name" && logs "1.x $name" >"$checkout/rex-$name/init.lua" || return 1
		done
		printf '#!/bin/sh\nexit 1\n' >"$checkout/bin/raptorpack" && chmod +x "$checkout/bin/raptorpack" || return 1
		cp "$ROOT/agents/pi-rex-status.ts" "$checkout/agents/" || return 1
		echo '{"name": "raptorpack", "plugins": [{"name": "raptorpack", "source": "./plugins/raptorpack"}]}' \
			>"$checkout/.claude-plugin/marketplace.json"
		echo '{"name": "raptorpack", "version": "1.1.0"}' >"$checkout/plugins/raptorpack/.claude-plugin/plugin.json"
	done
}

# The HOME of a user who went from 1.x to 2.0 and then to RaptorPack 3, as
# newV3Home and addAgents in v3home_test.go have it.
v3_home() {
	only_ours
	[ -z "$(daemon_pids)" ] || {
		echo "a daemon of the test before still runs" >&2
		return 1
	}
	rm -rf "$REX" "$HOME/.config/raptorpack" "$HOME/.local/bin" "$RP_STATE" "$HOME/.claude/plugins" "$HOME/.claude/settings.json"* \
		"$HOME/.codex" "$HOME/.gemini" "$HOME/.pi" "$HOME/.cursor" "$HOME/claude.log"
	mkdir -p "$REX" && users_home && mkdir -p "$HOME/.local/bin" "$HOME/.config/raptorpack" "$RP_STATE/chat" "$RP_STATE/hub" "$HOME/.pi/agent/extensions" || return 1
	ln -s "$V3" "$REX/extensions"
	ln -s "$OLDER" "$REX/extensions.raptorpack-backup"
	ln -s "$V3/bin/raptorpack" "$HOME/.local/bin/raptorpack"
	ln -s "$OLDER/bin/raptorpack" "$HOME/.local/bin/raptorpack.raptorpack-backup"
	ln -s "$REX/extensions/agents/pi-rex-status.ts" "$HOME/.pi/agent/extensions/rex-status.ts"

	cat >"$INIT" <<EOF
-- Rex configuration

-- raptorpack:off require("extensions.rex-resume")
-- raptorpack:off require("extensions.rex-sidecar")
-- raptorpack:off require("extensions.rex-flow")
-- raptorpack:off require("extensions.rex-crab-pond")

-- Added by \`annorex rex install\`. Remove these lines to remove Annorex.
require("annorex").setup{}
-- raptorpack 3: -- raptorpack:begin
-- raptorpack 3: -- raptorpack3:off require("raptorpack").setup{ bin = "/opt/homebrew/bin/raptorpack", v1_actions = true }
-- raptorpack 3: -- raptorpack:end

-- RaptorPack 3 preview
-- raptorpack 3: $V3_LINE
-- >>> raptorpack 3 >>>
$V3_LINE
-- <<< raptorpack 3 <<<
EOF
	echo '-- before 2.0' >"$INIT.raptorpack-backup"
	printf 'return { setup = function()\n%s\nend }\n' "$(logs annorex)" >"$REX/annorex.lua"
	logs 2.0 >"$REX/raptorpack.lua"

	printf 'plugins = ["changes", "pond"]\n\n[pond]\nauto_show = false\n' >"$HOME/.config/raptorpack/config.toml"
	printf 'return {\n\ttabs = {\n\t\t"changes",\n\t},\n\twidth = 30,\n}\n' >"$HOME/.config/raptorpack/settings.lua"
	echo '{"key":"i1/w1","instance":"i1","session_id":"s1","session":"work","window_id":"w1","label":"api","position":1,"members":{}}' \
		>"$RP_STATE/chat/tabs.jsonl"
	echo '{"n":1,"thread":1,"tab":"i1/w1","kind":"say","from":{"author":"agent","tab":"i1/w1","name":"claude-1"},"text":"Hello","at":1734000001}' \
		>"$RP_STATE/chat/posts.jsonl"
	echo '{"id": "pi-9"}' >"$RP_STATE/hub/runs.jsonl"
	echo 'answer' >"$RP_STATE/hub/pi-9.md"
	echo 'done 0 1' >"$RP_STATE/hub/pi-9.exit"
	v3_records "$HOME" "$V3" "$RP_STATE" || return 1
	# Older than anything that a check makes, for kill_when.
	touch -t 202601010000 "$INIT"
	v3_files >"$N/v3.before"
}

# The parts for the agents, 2.0's installed.json and RaptorPack 3's setup.json,
# with its two checksums. RaptorPack 3 wrote its parts over those of 2.0.
v3_records() {
	/usr/bin/perl - "$@" <<'EOF'
use strict;
use warnings;
use Digest::SHA 'sha256_hex';
use File::Basename 'dirname';
use File::Path 'make_path';
use JSON::PP;

my ($home, $v3, $state) = @ARGV;
my $json = JSON::PP->new->canonical;
my $lines = JSON::PP->new->canonical->indent->indent_length(2)->space_after;
my $true = JSON::PP::true;
my $init = "$home/.config/rex/init.lua";

sub put {
	my ($path, $text) = @_;
	make_path(dirname($path));
	open(my $f, '>', $path) or die "$path: $!";
	print $f $text;
	close($f) or die "$path: $!";
}
sub get {
	open(my $f, '<', $_[0]) or die "$_[0]: $!";
	local $/;
	return scalar <$f>;
}
sub v3_sum {
	my ($x, $y) = (5381, 0);
	for (unpack 'C*', $_[0]) {
		$x = ($x * 33 + $_) % 4294967296;
		$y = ($y * 131 + $_) % 4294967291;
	}
	return sprintf '%08x%08x', $x, $y;
}

my @off = map { "-- raptorpack:off require(\"extensions.rex-$_\")" } qw(resume sidecar flow crab-pond);
my %installed = (
	Links => {}, Folders => [], Programs => ['claude-plugin'],
	Files => {
		$init => { Created => JSON::PP::false, Parents => undef, Backup => sha256_hex(get("$init.raptorpack-backup")), Items => {
			'plugin-pond' => { Off => [ $off[3] ] },
			'rex-plugin' => { Prefix => '--', Blocks => ['require("raptorpack").setup{ bin = "/opt/homebrew/bin/raptorpack", v1_actions = true }'] },
			'switch-from-1x' => { Off => [ @off[0 .. 2] ] },
		} },
		"$home/.config/rex/raptorpack.lua" => { Created => $true, Parents => undef,
			Items => { 'rex-plugin' => { Sums => [ sha256_hex(get("$home/.config/rex/raptorpack.lua")) ] } } },
	},
);
my %items = (
	'bin-link' => { "$home/.local/bin/raptorpack" => { backup => $true, link => "$v3/bin/raptorpack" } },
	'extensions-link' => { "$home/.config/rex/extensions" => { backup => $true, link => $v3 } },
	'claude-plugin' => { 'claude plugin raptorpack@raptorpack' => { plugin => 'raptorpack@raptorpack' } },
	'rex-plugin' => { $init => $true },
	'switch-from-2' => { $init => $true },
);
my %backups;

# Hooks: the item, its file, the user's own JSON, then each entry's path and
# arguments, with more fields for some.
my %wait = (timeout => 86400, asyncRewake => $true);
for (
	[ 'hooks-claude', "$home/.claude/settings.json", $json->decode(get("$home/.claude/settings.json")),
		[ 'SessionStart', 'claude wait', %wait ], [ 'Stop', 'claude wait', %wait ], [ 'PostToolUse', 'claude post-tool' ] ],
	[ 'hooks-codex', "$home/.codex/hooks.json", { mine => $true },
		[ 'SessionStart', 'codex session-start' ], [ 'PreToolUse', 'codex pre-tool' ], [ 'PostToolUse', 'codex post-tool' ], [ 'Stop', 'codex stop' ] ],
	[ 'hooks-agy', "$home/.gemini/config/hooks.json", {},
		[ 'PreInvocation', 'agy pre-invocation' ], [ 'Stop', 'agy stop' ] ],
) {
	my ($id, $file, $data, @hooks) = @$_;
	my $top = $id eq 'hooks-agy' ? 'raptorpack' : 'hooks';
	my (@entries, @sums, @commands, @parents);
	push @parents, { Path => undef, Created => $true, Gap => '' } if $id eq 'hooks-agy';
	push @parents, { Path => [$top], Created => $true, Gap => '' } unless $data->{$top};
	for (@hooks) {
		my ($event, $args, %more) = @$_;
		push @parents, { Path => [ $top, $event ], Created => $true, Gap => '' } unless $data->{$top}{$event};
		my ($was, $now) = map {
			my $hook = { type => 'command', command => "'$_/raptorpack' hook $args", %more };
			$id eq 'hooks-agy' ? $hook : { hooks => [$hook] };
		} '/opt/homebrew/bin', "$home/.local/bin";
		push @{ $data->{$top}{$event} }, $now;
		push @entries, { Path => [ $top, $event ], Item => $true, Value => $was, Mark => "/raptorpack' hook $args" };
		push @sums, v3_sum($json->encode($now));
		push @commands, { new => "'$home/.local/bin/raptorpack' hook $args", old => "'/opt/homebrew/bin/raptorpack' hook $args" };
	}
	put($file, $lines->encode($data));
	$installed{Files}{$file} = { Created => $id eq 'hooks-agy' ? $true : JSON::PP::false, Parents => \@parents, Items => { $id => { Entries => \@entries } } };
	if ($id eq 'hooks-codex') { $items{'switch-from-2'}{$file} = { commands => \@commands } }
	else { $items{$id}{$file} = { entries => \@sums, made => {} } }
}
my $status = "$home/.gemini/antigravity-cli/settings.json";
put($status, $lines->encode({ mine => $true, statusLine => { type => 'command', command => "'$home/.local/bin/raptorpack' statusline agy" } }));
$items{'statusline-agy'}{$status} = $true;

# Whole files, each with RaptorPack 3's backup of 2.0's.
my %files = ("$home/.pi/agent/extensions/raptorpack.ts" => [ 'hooks-pi', "// Installed by RaptorPack: gives Pi the texts that wait for it.\n" ]);
for my $agent ([ 'codex', '.codex' ], [ 'agy', '.gemini/config' ], [ 'cursor', '.cursor' ]) {
	for my $skill ('raptorpack-chat', 'raptorpack-hub') {
		my $folder = "$home/$agent->[1]/skills/$skill";
		$files{"$folder/SKILL.md"} = [ "skills-$agent->[0]", "---\nname: $skill\n---\n" ];
		push @{ $installed{Folders} }, $folder;
	}
}
for my $path (sort keys %files) {
	my ($id, $head) = @{ $files{$path} };
	put("$path.raptorpack-backup", "${head}2.0\n");
	put($path, "${head}RaptorPack 3\n");
	$installed{Files}{$path} = { Created => $true, Parents => undef, Items => { $id => { Sums => [ sha256_hex("${head}2.0\n") ] } } };
	my $sum = v3_sum("${head}RaptorPack 3\n");
	$items{$id}{$path} = $id eq 'hooks-pi' ? { sums => [$sum] } : { sum => $sum };
	$backups{$path} = v3_sum("${head}2.0\n");
}
put("$state/installed.json", $lines->encode(\%installed));
put("$state/setup.json", $json->encode({ version => 1, items => \%items, backups => \%backups }));

# Claude Code has RaptorPack 3's plugin from the checkout.
put("$home/.claude/plugins/known_marketplaces.json", <<"JSON");
{
"raptorpack": {"source": {"source": "directory", "path": "$v3"}},
"theirs": {}
}
JSON
put("$home/.claude/plugins/installed_plugins.json", <<'JSON');
{"version": 2, "plugins": {
"raptorpack@raptorpack": [{"scope": "user", "version": "1.1.0"}],
"theirs@theirs": [{"scope": "user", "version": "3.0.0"}]
}}
JSON
EOF
}

# RaptorPack 3's own files and the checkouts, with their sums: these never change.
v3_files() {
	(
		cd "$N" && find raptorpack3 raptorpack3-stage2 h/.config/raptorpack/settings.lua h/.local/state/raptorpack/setup.json \
			h/.local/state/raptorpack/chat h/.local/state/raptorpack/hub -type f -exec shasum -a 256 {} + | sort -k 2
	)
}

v3_untouched() {
	v3_files | diff "$N/v3.before" - >&2 || {
		echo "RaptorPack 3's files changed" >&2
		return 1
	}
}

# Has Rex read its configuration, which must work, and wants exactly the lines
# "$@" in $N/loads after it.
rex_loads() {
	: >"$N/loads"
	rx config reload >"$N/reload" 2>&1 || {
		echo "Rex can't load its configuration:" >&2
		cat "$N/reload" "$INIT" >&2
		return 1
	}
	printf '%s\n' "$@" | sort >"$N/loads.want"
	grep -vx "v3 plugin" "$N/loads" | sort -u | diff "$N/loads.want" - >&2 || {
		echo "Rex loaded other files than it should" >&2
		return 1
	}
}

# Rex restarts a plugin by itself only when its files changed.
rex_loads_v3() {
	rex_loads annorex "v3 config" || return 1
	rx "do" -e "assert(rex.call('server.plugin_restart', { name = 'raptorpack' }))" >/dev/null && within 50 v3_plugin_ran || {
		echo "Rex doesn't run RaptorPack 3's plugin" >&2
		return 1
	}
}

v3_plugin_ran() {
	grep -qx "v3 plugin" "$N/loads"
}

# setup, with the Claude Code plugin that this user has, and the daemon it starts.
setup_over_v3() {
	rp_works setup --yes "$@" && within 60 daemon_answers || {
		echo "setup over RaptorPack 3 failed, or no daemon came" >&2
		return 1
	}
}

# What uninstall gives back: all links, init.lua, the user's own parts of the
# shared files and Claude's marketplace. Of 2.0's plugin and the agents' parts,
# which setup took over from RaptorPack 3, nothing is left.
v3_is_back() {
	within 50 v3_plugin_ran || {
		echo "uninstall didn't have Rex load RaptorPack 3 again" >&2
		return 1
	}
	v3_untouched || return 1
	home_files | home_links >"$N/links.after"
	diff "$N/links.before" "$N/links.after" >&2 && cmp "$N/init.before" "$INIT" >&2 || {
		echo "the links or init.lua aren't as before setup" >&2
		diff "$N/init.before" "$INIT" >&2
		return 1
	}
	[ ! -e "$RP_STATE/installed.json" ] && [ ! -e "$REX/raptorpack.lua" ] || {
		echo "2.0's plugin or a list of what is installed is left" >&2
		return 1
	}
	for file in .claude/settings.json .codex/hooks.json .gemini/config/hooks.json .gemini/antigravity-cli/settings.json; do
		! grep -s "raptorpack' " "$HOME/$file" >&2 || {
			echo "$file still has a part of RaptorPack's" >&2
			return 1
		}
	done
	grep -q '"command": "true"' "$HOME/.claude/settings.json" && grep -q '"mine": true' "$HOME/.codex/hooks.json" &&
		grep -q '"mine": true' "$HOME/.gemini/antigravity-cli/settings.json" || {
		echo "the user's own settings of an agent are gone" >&2
		return 1
	}
	grep -qF "\"path\": \"$V3\"" "$HOME/.claude/plugins/known_marketplaces.json" || {
		echo "Claude's marketplace isn't the checkout's again" >&2
		return 1
	}
	grep -qF '"raptorpack@raptorpack": [{"scope": "user", "version": "1.1.0"}]' "$HOME/.claude/plugins/installed_plugins.json" || {
		echo "Claude doesn't have the checkout's plugin again" >&2
		return 1
	}
	[ -z "$(daemon_pids)" ] || {
		echo "a daemon still runs" >&2
		return 1
	}
	rex_loads_v3
}

# The links in the output of home_files.
home_links() {
	grep -e ' -> '
}

# A new HOME of that user, in which Rex runs the stand-in of RaptorPack 3.
new_v3_home() {
	v3_home && cp "$INIT" "$N/init.before" && home_files | home_links >"$N/links.before" && rex_loads_v3
}

smoke_setup_over_v3() {
	new_v3_home || return 1
	home_files >"$N/home.before"
	rp_works setup --yes --dry-run && said "Replace the link $REX/extensions -> $V3 with a folder" && said "Nothing was changed." || return 1
	home_files | diff "$N/home.before" - >&2 || {
		echo "a dry run changed the HOME" >&2
		return 1
	}

	setup_over_v3 --import && said "Copied from 1.x and RaptorPack 3:" && said 'chat thread of the tab "api"' || return 1
	grep -q '^ *width = 30$' "$HOME/.config/raptorpack/config.toml" || {
		echo "RaptorPack 3's width isn't in config.toml" >&2
		return 1
	}
	rp_works doctor && said "Nothing is broken." || return 1
	plugin_listed && rex_loads annorex && v3_untouched || return 1
	[ -z "$(find "$HOME/.pi" "$HOME/.local/bin/raptorpack" -type l ! -exec test -e {} \; -print)" ] || {
		echo "a link of the user's leads nowhere now" >&2
		return 1
	}
	[ "$(readlink "$HOME/.local/bin/raptorpack")" = "$RP" ] || {
		echo ".local/bin/raptorpack isn't a link to this version" >&2
		return 1
	}
	rp_works setup --yes && said "Nothing to change." || return 1

	rp_works uninstall --yes && said "stay off" && v3_is_back
}

smoke_uninstall_blocked() {
	new_v3_home && setup_over_v3 || return 1
	echo '-- mine' >"$REX/extensions/mine.lua"
	only_ours
	rp uninstall --yes >"$N/out" 2>&1
	code=$?
	[ "$code" = 1 ] || {
		echo "uninstall exits $code, want 1:" >&2
		cat "$N/out" >&2
		return 1
	}
	said "is a folder with mine.lua in it" && said "still installed: Switch from RaptorPack 3." || return 1
	rex_loads annorex || return 1
	! plugin_listed || {
		echo "a raptorpack plugin is still on" >&2
		return 1
	}
	mv "$REX/extensions/mine.lua" "$N/mine.lua"
	rp_works uninstall --yes && v3_is_back
}

# Runs `rp $2…` and kills it with -9 as soon as the test in $1 passes. It must
# still run then.
kill_when() {
	now=$1
	shift
	only_ours
	"$RP" "$@" </dev/null >"$N/out" 2>&1 &
	victim=$!
	# Only builtins, as a new process takes longer than several writes.
	until eval "$now" || ! kill -0 "$victim" 2>/dev/null; do :; done
	kill -9 "$victim" 2>/dev/null
	wait "$victim" 2>/dev/null
	code=$?
	[ "$code" = 137 ] || {
		echo "raptorpack $1 ended with $code before it could be killed at: $now" >&2
		cat "$N/out" >&2
		return 1
	}
}

# After a kill, Rex reads its configuration, and nothing of 1.x or 2.0 is on.
rex_loads_after_kill() {
	: >"$N/loads"
	rx config reload >"$N/reload" 2>&1 || {
		echo "after a kill at '$now' Rex can't load its configuration:" >&2
		cat "$N/reload" "$INIT" >&2
		return 1
	}
	! grep -e '^1\.x' -e '^2\.0' "$N/loads" >&2 && grep -qx annorex "$N/loads" && v3_untouched
}

smoke_setup_killed() {
	touch -t 202601020000 "$N/old"
	# Of setup: the old line is off; the first Lua files are in the new folder; all
	# of the Rex plugin is there, and nothing for the agents. Of uninstall: the
	# command link is back; the first Lua files are gone; the old link is back, and
	# its line is still off.
	for at in \
		'[ "$INIT" -nt "$N/old" ]|[ "$HOME/.local/bin/raptorpack" -ef "$V3/bin/raptorpack" ]' \
		'[ ! -L "$REX/extensions" ] && [ -e "$REX/extensions/raptorpack/cli.lua" ]|[ ! -e "$REX/extensions/raptorpack/cli.lua" ]' \
		'[ ! -e "$REX/raptorpack.lua" ]|[ -L "$REX/extensions" ]'; do
		new_v3_home || return 1
		kill_when "${at%|*}" setup --yes && rex_loads_after_kill || return 1
		setup_over_v3 && rp_works doctor && rex_loads annorex || return 1
		kill_when "${at#*|}" uninstall --yes && rex_loads_after_kill || return 1
		rp_works uninstall --yes && v3_is_back || return 1
	done
}

serve_releases && users_home && build 9.0.0 "$RP" && cp "$RP" "$N/raptorpack-9.0.0" && release_9_1_0 || exit 1
no_real_agents
guard_stops_setup || exit 1
echo "ok   guard_stops_setup"
start_server || exit 1
guarded smoke_setup_fresh
guarded smoke_uninstall_fresh
guarded smoke_update_bad_sum
guarded smoke_update
guarded smoke_update_latest
guarded smoke_uninstall_updated
v3_checkouts || exit 1
guarded smoke_setup_over_v3
guarded smoke_uninstall_blocked
guarded smoke_setup_killed
summary
