#!/bin/sh
# shellcheck disable=SC2329,SC2016 # the checks run through check; snap_get takes Perl
# End to end on a throwaway Rex Server: the plugin starts the real daemon,
# which opens a sidecar for a stub agent and feeds it. Never the user's
# server, HOME or agents.

# testlib.sh takes Go off the PATH and moves HOME, where Go's folders are.
GO_BIN=$(command -v go) || {
	echo "go is not on PATH" >&2
	exit 1
}
GO_ENV=$("$GO_BIN" env GOENV) GO_CACHE=$("$GO_BIN" env GOCACHE)
GO_MODCACHE=$("$GO_BIN" env GOMODCACHE) GO_PATH=$("$GO_BIN" env GOPATH)

# shellcheck source=tools/testlib.sh
. "$(dirname "$0")/testlib.sh"

require_rex_1_1
[ -x "$ROOT/bin/raptorpack" ] || {
	echo "no $ROOT/bin/raptorpack: run make build" >&2
	exit 1
}
cp "$ROOT/bin/raptorpack" "$N/bin/raptorpack" || exit 1
RP=$N/bin/raptorpack
SNAP=$RAPTORPACK_HOME/state/snap
# The plugin finds the binary through snap/bin, as the daemon writes it, from
# the first `daemon --ensure` on: the login PATH may hold a real raptorpack,
# whose daemon the guard would not see.
mkdir -p "$SNAP" && echo "$RP" >"$SNAP/bin" || exit 1

# Stub agents: each tells Rex it is idle, then runs under its own full path,
# so the guard can tell it from a real agent. Each first appends one line to
# $N/argv.<agent>: its $0, HOME, PATH and arguments, each through printf %q,
# so an argument with blank lines stays on the line.
#
# The codex stub logs each line typed into its pane to $N/typed.codex, and
# answers a doorbell's request, or holds it while $N/codex.hold exists. With
# RP_STUB_HOOKS=1 it first runs its session-start hook, under the exec -a so
# the hook finds a codex above it. `codex queue …` logs to $N/codex.queue,
# and `codex exec TASK` prints "stub codex exec", the task and $N/codex.result, if
# any. One started with "answer at once" in its task answers the newest request of its tab.
{
	printf '#!/bin/bash\nn='%s'\n' "$N"
	cat <<'EOF'
[ "${1:-}" = --version ] && exec echo "1.0.0 (stub)"
printf -v argv ' %q' "$0" "HOME=$HOME" "PATH=$PATH" "$@"
printf '%s\n' "${argv# }" >>"$n/argv.codex"
if [ "${1:-}" = queue ]; then
	printf '%s\n' "$*" >>"$n/codex.queue"
	exit 0
fi
if [ "${1:-}" = exec ]; then
	echo "stub codex exec"
	printf '%s\n' "${@: -1}"
	[ ! -f "$n/codex.result" ] || cat "$n/codex.result"
	exit 0
fi
printf '\033]7501;state=idle:app=codex\007'
echo "stub codex ready"
case "$*" in *"answer at once"*) export RP_STUB_ANSWER=1 ;; esac
exec -a "$n/bin/codex" /bin/bash -c '
n=$1
if [ -n "${RP_STUB_HOOKS:-}" ]; then
	printf "{\"session_id\":\"stub-session\"}" | "$n/bin/raptorpack" hook codex session-start >>"$n/codex.hook" 2>&1
	echo "exit $?" >>"$n/codex.hook"
fi
if [ -n "${RP_STUB_ANSWER:-}" ]; then
	for _ in {1..50}; do
		id=$("$n/bin/raptorpack" read | sed -n "s/^post .*(request \([0-9]*\), delivered)$/\1/p" | tail -1)
		[ -z "$id" ] || break
		sleep 0.2
	done
	"$n/bin/raptorpack" answer "$id" "stub codex did its task" >>"$n/codex.log" 2>&1
fi
while IFS= read -r line; do
	printf "%s\n" "$line" >>"$n/typed.codex"
	case $line in
	*"read --request "*)
		id=${line#*read --request }
		id=${id%%[!0-9]*}
		if [ -e "$n/codex.hold" ]; then
			"$n/bin/raptorpack" hold "$id" "needs the user"
		else
			"$n/bin/raptorpack" answer "$id" "stub codex got $id"
		fi >>"$n/codex.log" 2>&1
		;;
	esac
done' codex "$n"
EOF
} >"$N/bin/codex" && chmod +x "$N/bin/codex" || exit 1

stub_claude

trap 'stop_all; cleanup' EXIT

# The lines of $N/argv.$1: one per run of that stub.
argv_lines() {
	if [ -f "$N/argv.$1" ]; then
		wc -l <"$N/argv.$1" | tr -d ' '
	else
		echo 0
	fi
}

# Fails the run at once unless stub $1 ran exactly once since it had $2
# lines: a missing line means something else ran.
argv_grew() {
	ag=$(argv_lines "$1")
	[ "$ag" = $(($2 + 1)) ] || {
		echo "guard: $1 logged $((ag - $2)) runs, not 1" >&2
		exit 1
	}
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

# Prints Perl expression $2 of snapshot $1, decoded into $s; fails while the
# file is missing or not JSON.
snap_get() {
	perl -MJSON::PP -e 'open my $f, "<", $ARGV[0] or exit 1; local $/;
		my $s = eval { decode_json(<$f>) } or exit 1; print eval($ARGV[1]) // "", "\n"' "$1.json" "$2"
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

S='' SIDE='' AGENT='' CODEX='' FEED='' OLD=''

# The guard fails on an agent, gh or brew found on PATH, and on an agent
# running outside $N/bin; each try runs in a subshell, where its exit ends
# only the try.
guard_catches_real_agents() {
	for tool in codex gh brew; do
		mkdir -p "$N/real-$tool"
		printf '#!/bin/sh\n' >"$N/real-$tool/$tool"
		chmod +x "$N/real-$tool/$tool"
		why=$( (
			trap - EXIT
			PATH="$N/real-$tool:$PATH"
			no_real_agents
		) 2>&1)
		case $why in
		"guard: $tool is "*) ;;
		*)
			echo "the guard missed $tool on PATH: ${why:-no error}" >&2
			return 1
			;;
		esac
	done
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
	guard_catches_argv
}

# The guard fails on a stub's run in $N/argv.* outside $N/bin or with the real
# HOME, and takes an argument with blank lines that the stub logged on one line.
guard_catches_argv() {
	[ ! -e "$N/argv.claude" ] || {
		echo "the guard's test would overwrite the claude stub's runs" >&2
		return 1
	}
	argv_caught "outside \$N/bin" "$N/real/claude HOME=$HOME PATH=$PATH -p" || return 1
	argv_caught "with the real HOME" "$N/bin/claude HOME=${REAL_HOME:-/Users/x} PATH=$PATH -p" || return 1
	/bin/bash -c 'printf "%q " "$@"' _ "$N/bin/claude" "HOME=$HOME" "PATH=$PATH" -p "$(printf 'one\n\ntwo')" >"$N/argv.claude"
	echo >>"$N/argv.claude"
	(
		trap - EXIT
		no_real_agents
	)
	caught=$?
	rm -f "$N/argv.claude"
	[ "$caught" = 0 ] || {
		echo "the guard refused a multi-line argument on one line" >&2
		return 1
	}
}

# The guard fails on a line $2 in $N/argv.claude, a run $1.
argv_caught() {
	printf '%s\n' "$2" >"$N/argv.claude"
	why=$( (
		trap - EXIT
		no_real_agents
	) 2>&1)
	rm -f "$N/argv.claude"
	case $why in
	"guard: argv.claude has a run"*) ;;
	*)
		echo "the guard missed a claude run $1: ${why:-no error}" >&2
		return 1
		;;
	esac
}

# A daemon from a second path counts once $RP_BINS lists it, and not before.
daemon_pids_finds_second_path() {
	second=$N/second/raptorpack
	mkdir -p "$N/second"
	printf '#!/bin/sh\nwhile :; do sleep 0.2; done\n' >"$second"
	chmod +x "$second"
	"$second" daemon &
	fake=$!
	(
		trap - EXIT
		RP_BINS="$RP_BINS $second"
		within 50 daemon_listed "$fake"
	)
	found=$?
	daemon_listed "$fake"
	unlisted=$?
	kill "$fake"
	wait "$fake" 2>/dev/null
	[ "$found" = 0 ] || {
		echo "daemon_pids missed $second" >&2
		return 1
	}
	[ "$unlisted" != 0 ] || {
		echo "daemon_pids counts $second, which RP_BINS doesn't list" >&2
		return 1
	}
}

daemon_listed() {
	daemon_pids | grep -qx "$1"
}

# A precondition of every Hub smoke: a pane opened as the Hub opens one
# (shell = "none", `$SHELL -l -c 'exec …'`, so through login(1) and
# /etc/zprofile) sees the test HOME, the fixed PATH and the stub agents. No
# HOME= in front, unlike a Hub run's: this proves the .zprofile alone.
smoke_e2e_hub_path() {
	printf '#!/bin/sh\n{ echo "HOME=$HOME"; echo "PATH=$PATH"; command -v claude; command -v codex; } >%s.tmp\nmv %s.tmp %s\n' \
		"$N/hub-path.out" "$N/hub-path.out" "$N/hub-path.out" >"$N/hub-path.sh" && chmod +x "$N/hub-path.sh" || return 1
	hp=$(new_session hubpath) || return 1
	rx "do" -s "$hp" -e "
local r = rex.call('session.view', { session_id = '$hp' })
local _, err = rex.call('session.new_layer', { session_id = '$hp', window_id = (r.view or r).windows[1].window_id,
	bounds = { 0.1, 0.08, 0.8, 0.78 }, focus = false, layout = { block = {
		flavor = 'com.superlogical.terminal.shell', label = 'Hub: path',
		options = { command = { '$SHELL', '-l', '-c', \"exec '$N/hub-path.sh'\" }, shell = 'none', cwd = '$N' } } } })
if err then error(err) end" >/dev/null || return 1
	within 100 test -f "$N/hub-path.out"
	got=$(cat "$N/hub-path.out" 2>/dev/null)
	rx kill "$hp" >/dev/null
	want=$(printf 'HOME=%s\nPATH=%s\n%s\n%s' "$HOME" "$PATH" "$N/bin/claude" "$N/bin/codex")
	[ "$got" = "$want" ] || {
		printf 'a Hub pane sees\n%s\nnot\n%s\n' "${got:-nothing}" "$want" >&2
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
	FEED=$(feed_of "$SIDE") || return 1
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
	# The sidecar starts a new daemon with the banner, which then shows for one poll
	# (0.2 s) only: keep the binary from starting until a capture has seen it. Never
	# move it away, as the plugin would then look for the user's own on the login PATH.
	chmod -x "$RP" || return 1
	within 60 banner_shows
	seen=$?
	chmod +x "$RP" || return 1
	[ "$seen" = 0 ] || {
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

B='' BSIDE='' BCLAUDE='' BCODEX='' BFEED=''

boxes_fed() {
	[ "$(snap_get "$BFEED" '$s->{data}{gate}{total} // 0')" -gt 0 ] 2>/dev/null &&
		[ "$(snap_get "$BFEED" '$s->{data}{plan}{name}')" = 20261202-tabs ]
}

screen_shows_boxes() {
	screen=$(rx capture -b "$BSIDE")
	for box in GATE PLAN LOG; do
		printf '%s\n' "$screen" | grep -q "╭ $box" || return 1
	done
	! printf '%s\n' "$screen" | grep -q MEMBERS
}

# The rows of the MEMBERS box.
members_rows() {
	rx capture -b "$BSIDE" | awk '/╭ MEMBERS/ { on = 1; next } on && /╰/ { exit } on { n++ } END { print n + 0 }'
}

has_members() {
	[ "$(members_rows)" = "$1" ]
}

selected_is() {
	[ "$(snap_get "$BFEED" '$s->{data}{selected}')" = "$1" ]
}

focused_in() {
	[ "$(focused_block "$1")" = "$2" ]
}

# Snapshot $BFEED has a seq above $2 and settings with sidecar.width $1.
width_fed() {
	[ "$(snap_get "$BFEED" '$s->{seq}')" -gt "$2" ] 2>/dev/null &&
		[ "$(snap_get "$BFEED" 'join ",", map { $_->{value} } grep { $_->{key} eq "sidecar.width" } @{ $s->{data}{settings} || [] }')" = "$1" ]
}

# A tab of its own with one stub claude, whose transcript fills the boxes,
# then a stub codex beside it.
smoke_e2e_boxes() {
	B=$(new_session e2e-boxes) || return 1
	shell=$(focused_block "$B") || return 1
	BCLAUDE=$(rx run -s "$B" -b "$shell" --split=below --focus=false --shell=none -- "$N/bin/claude") || return 1
	wait_blocks "$B" dev.raptorpack.sidecar 1 || return 1
	BSIDE=$(sidecar_block "$B") || return 1
	rx block call -b "$BSIDE" resize '{"columns":40,"rows":80}' >/dev/null || return 1
	BFEED=$(feed_of "$BSIDE") || return 1
	within 100 boxes_fed || {
		echo "$BFEED.json has no gate checks or no 20261202-tabs plan: $(cat "$BFEED.json" 2>/dev/null)" >&2
		return 1
	}
	within 100 screen_shows_boxes || {
		echo "the sidecar shows no GATE, PLAN and LOG, or a MEMBERS box:" >&2
		rx capture -b "$BSIDE" >&2
		return 1
	}
	BCODEX=$(rx run -s "$B" -b "$BCLAUDE" --split=below --focus=false --shell=none -- "$N/bin/codex") || return 1
	within 100 has_members 2 || {
		echo "the sidecar shows no MEMBERS box with two rows:" >&2
		rx capture -b "$BSIDE" >&2
		return 1
	}
}

smoke_e2e_select() {
	[ -n "$BCODEX" ] || {
		echo "skipped: smoke_e2e_boxes did not pass" >&2
		return 1
	}
	rx focus -s "$B" "$BCLAUDE" >/dev/null || return 1
	within 50 selected_is "$BCLAUDE" || {
		echo "selected is $(snap_get "$BFEED" '$s->{data}{selected}') with $BCLAUDE focused" >&2
		return 1
	}
	"$RP" select --sidecar "$BSIDE" --agent "$BCODEX" || return 1
	within 20 selected_is "$BCODEX" || {
		echo "selected is $(snap_get "$BFEED" '$s->{data}{selected}') 2 s after select of $BCODEX" >&2
		return 1
	}
	focused_in "$B" "$BCLAUDE" || {
		echo "select moved the focus to $(focused_block "$B")" >&2
		return 1
	}
	for block in "$BCODEX" "$BCLAUDE"; do
		rx focus -s "$B" "$block" >/dev/null || return 1
		within 50 selected_is "$block" || {
			echo "selected is $(snap_get "$BFEED" '$s->{data}{selected}') with $block focused" >&2
			return 1
		}
	done
}

smoke_e2e_settings() {
	[ -n "$BFEED" ] || {
		echo "skipped: smoke_e2e_boxes did not pass" >&2
		return 1
	}
	seq=$(snap_get "$BFEED" '$s->{seq}') || return 1
	"$RP" settings set sidecar.width 35 >/dev/null || return 1
	within 20 width_fed 35 "$seq" || {
		echo "no new seq with sidecar.width 35 within 2 s: $(snap_get "$BFEED" '$s->{seq} . " " . encode_json($s->{data}{settings} || [])')" >&2
		return 1
	}
	press "$B" "$BSIDE" "," "," || return 1
	within 50 shows "$BSIDE" "35%" || {
		echo "the settings page shows no 35%:" >&2
		rx capture -b "$BSIDE" >&2
		return 1
	}
	press "$B" "$BSIDE" escape
}

# A repository with one commit, then a changed app.go and an untracked
# new.txt. The plan the claude stub copies in is committed, so it shows no
# change.
make_repo() (
	export GIT_AUTHOR_NAME=e2e GIT_AUTHOR_EMAIL=e2e@example.invalid GIT_AUTHOR_DATE=2026-12-23T09:00:00Z
	export GIT_COMMITTER_NAME=e2e GIT_COMMITTER_EMAIL=e2e@example.invalid GIT_COMMITTER_DATE=2026-12-23T09:00:00Z
	export GIT_CONFIG_NOSYSTEM=1
	repo=$N/repo
	mkdir -p "$repo/docs/plans" &&
		cp "$ROOT/testdata/snap/src/claude/docs/plans/20261202-tabs.md" "$repo/docs/plans/" &&
		printf 'package main\n\nfunc main() {}\n' >"$repo/app.go" &&
		git -C "$repo" init -q -b main &&
		git -C "$repo" add -A &&
		git -C "$repo" commit -q -m initial &&
		printf '// changed by the e2e\n' >>"$repo/app.go" &&
		printf 'new\n' >"$repo/new.txt"
)

C='' CSIDE='' CCLAUDE='' CFEED='' DIFF=''

# Snapshot $CFEED's Uncommitted scope has app.go as M and new.txt as A.
uncommitted_fed() {
	files=$(snap_get "$CFEED" 'join " ", map { "$_->{path}:$_->{mark}" } map { @{ $_->{files} || [] } }
		grep { $_->{id} eq "uncommitted" } @{ $s->{data}{changes}{scopes} || [] }') || return 1
	case " $files " in
	*" app.go:M "*) ;;
	*) return 1 ;;
	esac
	case " $files " in
	*" new.txt:A "*) ;;
	*) return 1 ;;
	esac
}

# The "id label" of each block of session $1 labelled "Diff: …".
diff_blocks() {
	rx "do" -s "$1" -e "
local r = rex.call('session.view', { session_id = '$1' })
for _, w in ipairs((r.view or r).windows) do
	for _, l in ipairs(w.layers) do
		for _, b in ipairs(l.blocks) do
			if (b.label or ''):sub(1, 6) == 'Diff: ' then print(b.block_id .. ' ' .. b.label) end
		end
	end
end"
}

# Session $C has one diff block, labelled "Diff: $1"; DIFF is its id.
one_diff() {
	found=$(diff_blocks "$C") || return 1
	[ "$(printf '%s\n' "$found" | grep -c .)" = 1 ] &&
		[ "${found#* }" = "Diff: $1" ] &&
		DIFF=${found%% *}
}

wait_diff() {
	within 100 one_diff "$1" || {
		echo "no single Diff: $1 block: $(diff_blocks "$C")" >&2
		return 1
	}
}

no_patch_files() {
	[ -z "$(find "$RAPTORPACK_HOME/state/diff" -name '*.patch' 2>/dev/null)" ]
}

shows_files() {
	shows "$CSIDE" app.go && shows "$CSIDE" new.txt
}

# A stub claude in $N/repo, in a tab of its own: the Changes tab shows the
# repository's files, and diff opens one Diff: split that update leaves alone.
smoke_e2e_changes() {
	C=$(new_session e2e-changes) || return 1
	shell=$(focused_block "$C") || return 1
	CCLAUDE=$(rx run -s "$C" -b "$shell" --split=below --focus=false --shell=none --cwd "$N/repo" -- "$N/bin/claude") || return 1
	wait_blocks "$C" dev.raptorpack.sidecar 1 || return 1
	CSIDE=$(sidecar_block "$C") || return 1
	rx block call -b "$CSIDE" resize '{"columns":40,"rows":40}' >/dev/null || return 1
	CFEED=$(feed_of "$CSIDE") || return 1
	rx focus -s "$C" "$CCLAUDE" >/dev/null || return 1
	"$RP" settings set plugins.changes on >/dev/null || return 1
	within 70 uncommitted_fed || {
		echo "no Uncommitted with app.go M and new.txt A within 7 s: $(snap_get "$CFEED" 'encode_json($s->{data}{changes} // {})')" >&2
		return 1
	}
	within 100 shows "$CSIDE" Changes || {
		echo "no Changes tab:" >&2
		rx capture -b "$CSIDE" >&2
		return 1
	}
	col=$(rx capture -b "$CSIDE" | head -1 | awk '{ print index($0, "Changes") }')
	click "$C" "$CSIDE" "$col" 1 || return 1
	wait_capture "$CSIDE" "Last Turn" || return 1
	press "$C" "$CSIDE" arrow_right || return 1
	within 100 shows_files || {
		echo "the Changes tab shows no app.go and new.txt:" >&2
		rx capture -b "$CSIDE" >&2
		return 1
	}

	"$RP" diff --sidecar "$CSIDE" --scope uncommitted app.go || return 1
	wait_diff app.go || return 1
	first=$DIFF
	wait_capture "$DIFF" "+// changed by the e2e" || return 1
	no_patch_files || {
		echo "patch files left once the pager shows: $(ls "$RAPTORPACK_HOME/state/diff")" >&2
		return 1
	}
	sleep 3.5
	one_diff app.go && [ "$DIFF" = "$first" ] || {
		echo "the diff split did not outlive an update: $(diff_blocks "$C")" >&2
		return 1
	}

	"$RP" diff --sidecar "$CSIDE" --scope uncommitted new.txt || return 1
	within 100 one_diff new.txt || {
		echo "the new.txt diff did not replace app.go's: $(diff_blocks "$C")" >&2
		return 1
	}
	wait_capture "$DIFF" "+new" || return 1
	no_patch_files || {
		echo "patch files left once the pager shows: $(ls "$RAPTORPACK_HOME/state/diff")" >&2
		return 1
	}
}

# The fake provider's file, with two tasks due today.
seed_tasks() {
	today=$(date +%F)
	cat >"$RAPTORPACK_TASKS_FAKE" <<EOF
{"lists": [{"id": "L1", "title": "My Tasks", "tasks": [
	{"id": "t1", "title": "Water the plants", "due": "$today", "status": "needsAction"},
	{"id": "t2", "title": "Pay the rent", "due": "$today", "status": "needsAction"}]}]}
EOF
}

# Clicks the tab $1 on the bar of $CSIDE.
click_tab() {
	within 100 shows "$CSIDE" "$1" || return 1
	col=$(rx capture -b "$CSIDE" | head -1 | awk -v tab="$1" '{ print index($0, tab) }')
	[ "$col" -gt 0 ] || {
		echo "no $1 on the tab bar: $(rx capture -b "$CSIDE" | head -1)" >&2
		return 1
	}
	click "$C" "$CSIDE" "$col" 1
}

# Task $1 of the fake file is completed.
task_completed() {
	perl -MJSON::PP -e 'open my $f, "<", $ARGV[0] or exit 1; local $/; my $d = decode_json(<$f>);
		for my $l (@{ $d->{lists} }) { for (@{ $l->{tasks} }) { exit 0 if $_->{id} eq $ARGV[1] && $_->{status} eq "completed" } }
		exit 1' "$RAPTORPACK_TASKS_FAKE" "$1"
}

# Under the tab bar, $CSIDE shows the Reminders view with the fake tasks.
reminders_shown() {
	body=$(rx capture -b "$CSIDE" | sed 1d)
	printf '%s\n' "$body" | grep -q "Reminders" &&
		printf '%s\n' "$body" | grep -q "Pay the rent"
}

# The server, its plugin's process and the daemon, which start every real
# `raptorpack tasks`, carry the fake provider; else those would reach the
# Keychain, Reminders and Google. The plugin is the server's child that runs
# Rex Server's binary; its other children are panes, with an env of their own.
fake_everywhere() {
	plugin=$(ps -axww -o pid=,ppid=,command= | awk -v server="$PID" '$2 == server && /\/MacOS\/rex( |$)/ { print $1 }')
	[ -n "$plugin" ] || {
		echo "no plugin process under the server" >&2
		return 1
	}
	pids="$PID $plugin $(daemon_pids)"
	[ -n "$(daemon_pids)" ] || {
		echo "no daemon runs" >&2
		return 1
	}
	for pid in $pids; do
		# A short command the server or plugin ran may have ended meanwhile.
		env=$(ps eww -o command= -p "$pid") || continue
		printf '%s\n' "$env" | grep -q "RAPTORPACK_TASKS_FAKE=$N/" || {
			echo "process $pid lacks RAPTORPACK_TASKS_FAKE under $N: $(ps -o command= -p "$pid")" >&2
			return 1
		}
	done
}

prompt_gone() {
	"$RP" prompts list | grep -q "no prompts"
}

# The Prompts tab with the real program and SQLite: it shows what the CLI adds,
# + opens the float, and x twice deletes the prompt.
smoke_e2e_prompts() {
	[ -n "$CSIDE" ] || {
		echo "skipped: smoke_e2e_changes did not pass" >&2
		return 1
	}
	# Five labels are cut at 40 columns.
	"$RP" settings set plugins.tasks off >/dev/null || return 1
	"$RP" settings set plugins.reminders off >/dev/null || return 1
	"$RP" settings set plugins.prompts on >/dev/null || return 1
	click_tab Prompts || return 1
	wait_capture "$CSIDE" "No prompts yet" || return 1
	"$RP" prompts add "Review" "Look at the diff" || return 1
	wait_capture "$CSIDE" "Look at the diff" || return 1
	press "$C" "$CSIDE" x x || return 1
	wait_capture "$CSIDE" "x again deletes it" || return 1
	press "$C" "$CSIDE" x x || return 1
	within 100 prompt_gone || {
		echo "still there: $("$RP" prompts list)" >&2
		return 1
	}
	"$RP" settings set plugins.prompts off >/dev/null
}

# The Tasks and Reminders tabs on the fake provider only: they load, then draw
# its tasks after the background refresh, r shows one added by the CLI, and x
# completes one in the fake file.
smoke_e2e_tasks() {
	[ -n "$CSIDE" ] || {
		echo "skipped: smoke_e2e_changes did not pass" >&2
		return 1
	}
	case $RAPTORPACK_TASKS_FAKE in
	"$N/"*) ;;
	*)
		echo "RAPTORPACK_TASKS_FAKE is ${RAPTORPACK_TASKS_FAKE:-unset}, not under $N" >&2
		return 1
		;;
	esac
	fake_everywhere || {
		echo "stopping the run before the tasks smoke" >&2
		exit 1
	}
	seed_tasks || return 1
	"$RP" settings set plugins.tasks on >/dev/null || return 1
	click_tab Tasks || return 1
	# No view is saved yet: the tab loads, and fills in once the detached
	# refresh has saved one.
	wait_capture "$CSIDE" "Loading tasks" || return 1
	wait_capture "$CSIDE" "Water the plants" || return 1
	[ -f "$RAPTORPACK_HOME/state/plugins/tasks/view.json" ] || {
		echo "no saved view: $(ls -R "$RAPTORPACK_HOME" | head -40)" >&2
		return 1
	}
	wait_capture "$CSIDE" "Pay the rent" || return 1

	out=$("$RP" tasks add "Buy milk") || return 1
	printf '%s\n' "$out" | perl -MJSON::PP -e 'local $/; my $v = decode_json(<STDIN>);
		exit !grep { $_->{title} eq "Buy milk" } @{ $v->{today_items} }' || {
		echo "tasks add printed no Buy milk in today_items: $out" >&2
		return 1
	}
	press "$C" "$CSIDE" r r || return 1
	wait_capture "$CSIDE" "Buy milk" || return 1

	first=$("$RP" tasks list | perl -MJSON::PP -e 'local $/; my $v = decode_json(<STDIN>);
		my ($t) = grep { !$_->{done} } @{ $v->{today_items} }; print $t ? $t->{id} : ""') || return 1
	[ -n "$first" ] || return 1
	press "$C" "$CSIDE" x x || return 1
	within 100 task_completed "$first" || {
		echo "x did not complete $first: $(cat "$RAPTORPACK_TASKS_FAKE")" >&2
		return 1
	}

	"$RP" settings set plugins.reminders on >/dev/null || return 1
	click_tab Reminders || return 1
	within 100 reminders_shown || {
		echo "the Reminders tab shows no Reminders heading with the fake tasks:" >&2
		rx capture -b "$CSIDE" >&2
		return 1
	}
}

T='' TSIDE='' TCLAUDE='' TCODEX='' TFEED='' REQ=''

# Waits up to $1 ms for the command after it to pass. within counts tries, and
# a try that runs as_claude can take seconds.
within_ms() {
	wm_end=$(($(now_ms) + $1))
	shift
	until "$@"; do
		[ "$(now_ms)" -gt "$wm_end" ] && return 1
		sleep 0.1
	done
}

# Runs shell code $1 in the talk tab's claude stub, as its child, so the call
# is claude-1's: the test shell has no REX_BLOCK. Prints the output and
# returns the exit code.
as_claude() {
	if [ -e "$N/claude.dead" ]; then
		echo "the claude stub timed out before: $1" >&2
		return 1
	fi
	rm -f "$N/claude.out"
	printf '%s\n' "$1" >"$N/claude.run.tmp" && mv "$N/claude.run.tmp" "$N/claude.run" || return 1
	ac_end=$(($(now_ms) + 15000)) # not within_ms: its end is global
	until [ -f "$N/claude.out" ]; do
		if [ "$(now_ms)" -gt "$ac_end" ]; then
			# A late claude.out would pass for the next call's.
			rm -f "$N/claude.run"
			: >"$N/claude.dead"
			echo "the claude stub ran nothing within 15 s: $1" >&2
			return 1
		fi
		sleep 0.1
	done
	sed '$d' "$N/claude.out"
	return "$(sed -n '$s/^exit //p' "$N/claude.out")"
}

talk_members() {
	out=$(as_claude "$RP who --json") || return 1
	printf '%s\n' "$out" | perl -MJSON::PP -e 'local $/; my $v = decode_json(<STDIN>);
		my %m = map { $_->{name} => 1 } @{ $v->{members} };
		exit !($v->{you} eq "claude-1" && $m{"claude-1"} && $m{"codex-1"})'
}

# Prints field $1 of request $2, else $REQ, as read --request shows it to
# claude-1: its state, or the "author name text" of each answer.
request_field() {
	id=${2:-$REQ}
	out=$(as_claude "$RP read --request $id --json") || return 1
	printf '%s\n' "$out" | perl -MJSON::PP -e 'local $/; my $v = decode_json(<STDIN>); my ($id, $field) = @ARGV;
		for my $p (map { @{ $_->{posts} } } @{ $v->{threads} || [] }) {
			if ($field eq "state") { print "$_->{state}\n" for grep { $_->{id} == $id } @{ $p->{requests} || [] } }
			elsif ($p->{kind} eq "answer" && $p->{request} == $id) { print "$p->{from}{author} $p->{from}{name} $p->{text}\n" }
		}' "$id" "$1"
}

request_is() {
	[ "$(request_field state "${2:-}")" = "$1" ]
}

answered_by_codex() {
	[ "$(request_field answers)" = "agent codex-1 stub codex got $REQ" ]
}

typed_lines() {
	if [ -f "$N/typed.codex" ]; then grep -c . "$N/typed.codex"; else echo 0; fi
}

typed_once() {
	[ "$(typed_lines)" = 1 ]
}

# The tab's CHAT in snapshot $TFEED, one "from>to text" line each.
chat_lines() {
	snap_get "$TFEED" 'join "\n", map { ($_->{from} // "") . ">" . ($_->{to} // "") . " " . ($_->{text} // "") } @{ $s->{data}{talk}{chat} || [] }'
}

chat_has() {
	chat_lines | grep -qF "$1"
}

screen_shows_chat() {
	screen=$(rx capture -b "$TSIDE")
	printf '%s\n' "$screen" | grep -q "╭ CHAT" &&
		printf '%s\n' "$screen" | grep -q "claude-1 → codex-1"
}

# A tab of its own with a looping claude stub and a codex stub, which hear
# each other only through the daemon.
smoke_e2e_talk_tab() {
	T=$(new_session e2e-talk) || return 1
	shell=$(focused_block "$T") || return 1
	TCLAUDE=$(rx run -s "$T" -b "$shell" --split=below --focus=false --shell=none --env RP_STUB_LOOP=1 -- "$N/bin/claude") || return 1
	wait_blocks "$T" dev.raptorpack.sidecar 1 || return 1
	TSIDE=$(sidecar_block "$T") || return 1
	rx block call -b "$TSIDE" resize '{"columns":40,"rows":100}' >/dev/null || return 1
	TFEED=$(feed_of "$TSIDE") || return 1
	TCODEX=$(rx run -s "$T" -b "$TCLAUDE" --split=below --focus=false --shell=none -- "$N/bin/codex") || return 1
	within_ms 15000 talk_members || {
		echo "who --json from claude-1 lists no claude-1 and codex-1: $(as_claude "$RP who --json")" >&2
		return 1
	}
}

# The first line typed into codex-1's pane, so no cooldown runs yet: none
# while the pane has the focus, then the doorbell, which the stub answers.
smoke_e2e_doorbell() {
	[ -n "$TCODEX" ] || {
		echo "skipped: smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	rx focus -s "$T" "$TCODEX" >/dev/null || return 1
	within 50 focused_in "$T" "$TCODEX" || return 1
	text="Is the doorbell test green"
	out=$(as_claude "$RP ask codex-1 '$text' --json") || {
		echo "ask failed: $out" >&2
		return 1
	}
	REQ=$(printf '%s\n' "$out" | perl -MJSON::PP -e 'local $/; print decode_json(<STDIN>)->{requests}[0]{id}')
	[ -n "$REQ" ] || {
		echo "ask gave no request: $out" >&2
		return 1
	}
	sleep 3
	[ "$(typed_lines)" = 0 ] || {
		echo "a line was typed into the focused codex pane: $(cat "$N/typed.codex")" >&2
		return 1
	}
	request_is pending || {
		echo "request $REQ is $(request_field state), not pending, with codex focused" >&2
		return 1
	}
	rx focus -s "$T" "$TCLAUDE" >/dev/null || return 1
	within 50 typed_once || {
		echo "no single line typed into codex-1's pane within 5 s of the focus move: $(cat "$N/typed.codex" 2>/dev/null)" >&2
		return 1
	}
	line=$(cat "$N/typed.codex")
	case $line in
	*claude-1*"raptorpack read --request $REQ"*) ;;
	*)
		echo "the doorbell line lacks claude-1 or raptorpack read --request $REQ: $line" >&2
		return 1
		;;
	esac
	[ "${#line}" -le 300 ] || {
		echo "the doorbell line has ${#line} characters, more than 300: $line" >&2
		return 1
	}
	case $line in
	*"$text"*)
		echo "the doorbell line has the ask's text: $line" >&2
		return 1
		;;
	esac
	within_ms 5000 answered_by_codex || {
		echo "request $REQ has no answer from codex-1 within 5 s: $(request_field answers); codex log: $(cat "$N/codex.log" 2>/dev/null)" >&2
		return 1
	}
	for want in "claude-1>codex-1 $text" "codex-1> stub codex got $REQ"; do
		within 50 chat_has "$want" || {
			echo "the snapshot's CHAT has no $want: $(chat_lines)" >&2
			return 1
		}
	done
	within 50 screen_shows_chat || {
		echo "the sidecar shows no CHAT with claude-1 → codex-1:" >&2
		rx capture -b "$TSIDE" >&2
		return 1
	}
	[ ! -e "$N/codex.queue" ] || {
		echo "codex queue ran without a session ID: $(cat "$N/codex.queue")" >&2
		return 1
	}
}

# The other verbs, with nothing new typed into codex-1's pane.
smoke_e2e_talk_verbs() {
	[ -n "$REQ" ] || {
		echo "skipped: smoke_e2e_doorbell did not pass" >&2
		return 1
	}
	before=$(typed_lines)
	as_claude "$RP say 'Main stays green'" >/dev/null || return 1
	within 50 chat_has "claude-1> Main stays green" || {
		echo "the snapshot's CHAT has no claude-1 → all line: $(chat_lines)" >&2
		return 1
	}
	sleep 3
	[ "$(typed_lines)" = "$before" ] || {
		echo "say typed into codex-1's pane: $(cat "$N/typed.codex")" >&2
		return 1
	}
	out=$(as_claude "$RP wait $REQ --wait 5") || {
		echo "wait on the answered request $REQ failed: $out" >&2
		return 1
	}
	printf '%s\n' "$out" | grep -q "stub codex got $REQ" || {
		echo "wait printed no answer: $out" >&2
		return 1
	}
	if out=$(as_claude "$RP ask nobody-1 'Anyone there'"); then
		echo "an ask to nobody-1 passed: $out" >&2
		return 1
	fi
	printf '%s\n' "$out" | grep -q codex-1 || {
		echo "the refused ask lists no codex-1: $out" >&2
		return 1
	}
}

W2='' Q2='' HREQ=''

# Who claude-1 sees has a member named $1.
talk_has() {
	out=$(as_claude "$RP who --json") || return 1
	printf '%s\n' "$out" | perl -MJSON::PP -e 'local $/; my $v = decode_json(<STDIN>);
		exit !grep { $_->{name} eq $ARGV[0] } @{ $v->{members} }' "$1"
}

# claude-1 asks $1 the text $2; prints the request's number.
ask_of() {
	out=$(as_claude "$RP ask $1 '$2' --json") || {
		echo "ask $1 failed: $out" >&2
		return 1
	}
	printf '%s\n' "$out" | perl -MJSON::PP -e 'local $/; print decode_json(<STDIN>)->{requests}[0]{id} // ""'
}

woken() {
	grep -q "exit 2$" "$N/claude.wake" 2>/dev/null
}

# A second claude, unfocused, takes its request with the waiter hook: no
# line is typed into its pane.
smoke_e2e_claude_waiter() {
	[ -n "$TCODEX" ] || {
		echo "skipped: smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	W2=$(rx run -s "$T" -b "$TCODEX" --split=below --focus=false --shell=none \
		--env RP_STUB_LOOP=1 --env RP_STUB_WAITER=1 -- "$N/bin/claude") || return 1
	within_ms 10000 talk_has claude-2 || {
		echo "who --json from claude-1 lists no claude-2: $(as_claude "$RP who --json")" >&2
		return 1
	}
	text="Is the waiter test green"
	asked=$(now_ms)
	id=$(ask_of claude-2 "$text") && [ -n "$id" ] || return 1
	within 50 woken || {
		echo "the waiter did not wake claude-2 with exit 2 within 5 s: $(cat "$N/claude.wake" 2>/dev/null)" >&2
		return 1
	}
	if ! grep -qF "This is request $id." "$N/claude.wake" || ! grep -qF "$text" "$N/claude.wake"; then
		echo "the waiter printed no framed request $id: $(cat "$N/claude.wake")" >&2
		return 1
	fi
	within_ms 3000 request_is delivered "$id" || {
		echo "request $id is $(request_field state "$id"), not delivered" >&2
		return 1
	}
	rest=$((11000 - $(now_ms) + asked))
	[ "$rest" -le 0 ] || sleep "$((rest / 1000)).$(printf %03d $((rest % 1000)))"
	if rx capture -b "$W2" | grep -q "read --request"; then
		echo "a doorbell line was typed into claude-2's pane:" >&2
		rx capture -b "$W2" >&2
		return 1
	fi
}

hook_ran() {
	grep -q "^exit 0$" "$N/codex.hook" 2>/dev/null
}

# codex.queue has the doorbell's line for request $1, for the hook's session.
queued() {
	grep -q "^queue --thread stub-session --message RaptorPack: .*read --request $1\`" "$N/codex.queue" 2>/dev/null
}

# A codex whose session-start hook told its session gets `codex queue`, not
# a typed line.
smoke_e2e_codex_queue() {
	[ -n "$TCODEX" ] || {
		echo "skipped: smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	before=$(typed_lines)
	Q2=$(rx run -s "$T" -b "$TCODEX" --split=below --focus=false --shell=none --env RP_STUB_HOOKS=1 -- "$N/bin/codex") || return 1
	within 100 hook_ran || {
		echo "codex-2's session-start hook did not run: $(cat "$N/codex.hook" 2>/dev/null)" >&2
		return 1
	}
	within_ms 10000 talk_has codex-2 || {
		echo "who --json from claude-1 lists no codex-2: $(as_claude "$RP who --json")" >&2
		return 1
	}
	id=$(ask_of codex-2 "Is the queue test green") && [ -n "$id" ] || return 1
	within 50 queued "$id" || {
		echo "no codex queue with the doorbell of request $id within 5 s: $(cat "$N/codex.queue" 2>/dev/null)" >&2
		return 1
	}
	sleep 3
	if [ "$(typed_lines)" != "$before" ] || rx capture -b "$Q2" | grep -q "read --request"; then
		echo "a line was typed into a codex pane: $(cat "$N/typed.codex")" >&2
		rx capture -b "$Q2" >&2
		return 1
	fi
}

# Runs the command given without a terminal, in a session of its own, as the
# plugin runs the sidecar's calls: the daemon then checks the caller's parent.
no_tty() {
	perl -MPOSIX=setsid -e 'my $pid = fork // exit 127;
		if ($pid) { waitpid $pid, 0; exit($? >> 8) }
		setsid; exec @ARGV or exit 127' "$@"
}

# raptorpack with the arguments given, from the test shell, is refused as
# not the user's.
refused() {
	if out=$(no_tty "$RP" "$@" 2>&1); then
		echo "$1 passed from the test shell: $out" >&2
		return 1
	fi
	case $out in
	*"only a sidecar that RaptorPack opened can speak for you"*) ;;
	*)
		echo "$1 from the test shell failed for another reason: $out" >&2
		return 1
		;;
	esac
}

held_shown() {
	rx capture -b "$TSIDE" | grep -Eq "codex-1 holds request $HREQ( |$)"
}

held_gone() {
	[ -z "$(snap_get "$TFEED" 'join ",", grep { $_ == '"$HREQ"' } map { $_->{request} } @{ $s->{data}{talk}{held} || [] }')" ] &&
		! held_shown
}

# Why the sidecar's own call may not count as the user's: the plugin's
# processes and what server.status says of it.
held_diagnose() {
	rx capture -b "$TSIDE" >&2
	plugin=$(ps -axww -o pid=,ppid=,command= | awk -v server="$PID" '$2 == server && /\/MacOS\/rex( |$)/ { print $1 }')
	[ -z "$plugin" ] || ps -o pid,ppid,tty,command -p "$(tree_of "$plugin" | paste -sd, -)" >&2
	rx server status --json | grep -A3 '"plugins"' >&2
}

# codex-1 leaves a request to the user. A call from the test shell can't
# decide it; the sidecar's x cancels it.
smoke_e2e_held_user() {
	[ -n "$REQ" ] || {
		echo "skipped: smoke_e2e_doorbell did not pass" >&2
		return 1
	}
	# A pane rests 10 s after a line typed into it.
	last=$(stat -f %m "$N/typed.codex") || return 1
	rest=$((last + 11 - $(date +%s)))
	[ "$rest" -le 0 ] || sleep "$rest"
	touch "$N/codex.hold"
	HREQ=$(ask_of codex-1 "Can I drop the old table") && [ -n "$HREQ" ] && within_ms 15000 request_is held "$HREQ"
	ok=$?
	rm -f "$N/codex.hold"
	[ "$ok" = 0 ] || {
		echo "request ${HREQ:-?} is not held within 15 s: $([ -z "$HREQ" ] || request_field state "$HREQ"); codex log: $(cat "$N/codex.log" 2>/dev/null)" >&2
		return 1
	}
	"$RP" select --sidecar "$TSIDE" --agent "$TCODEX" || return 1
	within 50 held_shown || {
		echo "OPEN shows no codex-1 holds request $HREQ:" >&2
		rx capture -b "$TSIDE" >&2
		return 1
	}
	answers=$(request_field answers "$HREQ")
	refused cancel --sidecar "$TSIDE" -- "$HREQ" || return 1
	refused answer --sidecar "$TSIDE" -- "$HREQ" x || return 1
	request_is held "$HREQ" && [ "$(request_field answers "$HREQ")" = "$answers" ] || {
		echo "the refused calls changed request $HREQ: $(request_field state "$HREQ"), $(request_field answers "$HREQ")" >&2
		return 1
	}
	press "$T" "$TSIDE" arrow_down || return 1
	press "$T" "$TSIDE" x x || return 1
	start=$(now_ms)
	until held_gone; do
		if [ "$(($(now_ms) - start))" -gt 1000 ]; then
			echo "request $HREQ is still held or shown 1 s after the sidecar's x:" >&2
			held_diagnose
			return 1
		fi
		sleep 0.05
	done
	request_is cancelled "$HREQ" || {
		echo "request $HREQ is $(request_field state "$HREQ"), not cancelled, after the sidecar's x:" >&2
		held_diagnose
		return 1
	}
}

# Each talk call of the sidecar from the test shell goes through the whole
# user check (ui.json, the plugin's PID, ps) and is refused in under 500 ms.
timing_e2e_talk() {
	[ -n "$HREQ" ] || {
		echo "skipped: smoke_e2e_held_user did not pass" >&2
		return 1
	}
	worst=0
	for verb in answer cancel; do
		i=0
		while [ "$i" -lt 5 ]; do
			if [ "$verb" = answer ]; then
				set -- answer --sidecar "$TSIDE" -- "$HREQ" x
			else
				set -- cancel --sidecar "$TSIDE" -- "$HREQ"
			fi
			start=$(now_ms)
			refused "$@" || return 1
			ms=$(($(now_ms) - start))
			[ "$ms" -lt 500 ] || {
				echo "$verb --sidecar took $ms ms, 500 or more" >&2
				return 1
			}
			[ "$ms" -le "$worst" ] || worst=$ms
			i=$((i + 1))
		done
	done
	echo "     talk calls: at most $worst ms"
}

HUB1='' HUB2='' HUB3='' HUB3NAME=''

# claude-1 starts the Hub run given by the arguments; prints its ID, then its
# chat name, one a line.
hub_start() {
	out=$(as_claude "$RP hub run $* --json 2>/dev/null") || {
		echo "hub run $* failed: $out" >&2
		return 1
	}
	printf '%s\n' "$out" | perl -MJSON::PP -e 'local $/; my $v = decode_json(<STDIN>); print "$v->{id}\n", $v->{chat_name} // "", "\n"'
}

# Prints field $2 of run $1 as `hub status ID --json` gives it.
run_field() {
	"$RP" hub status "$1" --json 2>/dev/null | perl -MJSON::PP -e 'local $/; print decode_json(<STDIN>)->{$ARGV[0]} // ""' "$2"
}

run_is() {
	[ "$(run_field "$1" "$2")" = "$3" ]
}

# Prints "external state output" of run $1 in snapshot $TFEED.
fed_run() {
	snap_get "$TFEED" 'my ($r) = grep { $_->{id} eq "'"$1"'" } @{ $s->{data}{runs} || [] };
		$r ? join(" ", $r->{external} ? "external" : "-", $r->{state}, $r->{output} // "") : ""'
}

fed_run_is() {
	[ "$(fed_run "$1")" = "$2" ]
}

# A row of $TSIDE has both $1 and $2.
row_shows() {
	rx capture -b "$TSIDE" | grep -F -- "$1" | grep -qF -- "$2"
}

tfeed_selected() {
	tfeed_selects "$TCLAUDE"
}

tfeed_selects() {
	[ "$(snap_get "$TFEED" '$s->{data}{selected}')" = "$1" ]
}

# The sidecar draws that too. A click before it would land on a row that moves.
tfeed_drawn() {
	tfeed_selected && [ "$(sidecar_state "$TSIDE" drawn_seq)" = "$(snap_get "$TFEED" '$s->{seq}')" ]
}

# Session $1 has block $2.
has_block() {
	[ "$(rx "do" -s "$1" -e "
local r = rex.call('session.view', { session_id = '$1' })
for _, w in ipairs((r.view or r).windows) do
	for _, l in ipairs(w.layers) do
		for _, b in ipairs(l.blocks) do
			if b.block_id == '$2' then print('yes') return end
		end
	end
end")" = yes ]
}

block_gone() {
	[ -n "$2" ] && ! has_block "$1" "$2"
}

# The last line of $N/argv.$1 ends with $2.
argv_ends() {
	case $(tail -1 "$N/argv.$1") in
	*"$2") ;;
	*)
		echo "the last $1 run lacks $2 at its end: $(tail -1 "$N/argv.$1")" >&2
		return 1
		;;
	esac
}

# Shows the sidecar's screen, with its toast, and run $1's status, then fails.
hub_refused() {
	echo "$2; the sidecar shows:" >&2
	rx capture -b "$TSIDE" >&2
	echo "hub status $1 --json: $("$RP" hub status "$1" --json 2>&1)" >&2
	return 1
}

# The result of run $1 in snapshot $TFEED: its kind and text, or that it has none.
fed_result() {
	snap_get "$TFEED" 'my ($r) = grep { $_->{id} eq "'"$1"'" } @{ $s->{data}{runs} || [] };
		$r->{result} ? "$r->{result}{kind} $r->{result}{text}" : $r->{no_result} ? "none" : ""'
}

fed_result_is() {
	[ "$(fed_result "$1")" = "$2" ]
}

# AGENTS shows run $1 with result $2, as fed_result has it, as the text $4 with mark $3.
result_shown() {
	within 50 fed_result_is "$1" "$2" || hub_refused "$1" "the snapshot has the result '$(fed_result "$1")', not '$2'" || return 1
	within 30 row_shows "$4" "$3" || hub_refused "$1" "no row has $3 and $4"
}

# A oneshot of claude-1's shows its progress in AGENTS, then its answer, which has no
# RESULT line.
smoke_e2e_hub_oneshot() {
	[ -n "$TFEED" ] || {
		echo "skipped: smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	"$RP" select --sidecar "$TSIDE" --agent "$TCLAUDE" || return 1
	within 50 tfeed_selected || {
		echo "selected is $(snap_get "$TFEED" '$s->{data}{selected}'), not $TCLAUDE" >&2
		return 1
	}
	before=$(argv_lines claude)
	echo 4 >"$N/claude.slow"
	started=$(hub_start claude "'say hi'")
	ok=$?
	HUB1=$(printf '%s\n' "$started" | sed -n 1p)
	[ "$ok" = 0 ] && [ -n "$HUB1" ] && within 50 fed_run_is "$HUB1" "external running stub step"
	ok=$?
	rm -f "$N/claude.slow"
	[ "$ok" = 0 ] || {
		echo "$TFEED.json has no external running run ${HUB1:-?} with output stub step within 5 s: $(fed_run "$HUB1")" >&2
		return 1
	}
	within 20 shows "$TSIDE" "↗ claude" || {
		echo "AGENTS shows no ↗ claude:" >&2
		rx capture -b "$TSIDE" >&2
		return 1
	}
	within 100 run_is "$HUB1" status "done" || {
		echo "run $HUB1 is $(run_field "$HUB1" status), not done, within 10 s" >&2
		return 1
	}
	"$RP" hub read "$HUB1" | grep -q "stub answer" || {
		echo "hub read $HUB1 prints no stub answer: $("$RP" hub read "$HUB1" 2>&1)" >&2
		return 1
	}
	result_shown "$HUB1" none "■" "↗ claude ended without" || return 1
	argv_grew claude "$before"
	case " $(tail -1 "$N/argv.claude") " in
	*" -p "*) ;;
	*)
		echo "the oneshot's claude run has no -p: $(tail -1 "$N/argv.claude")" >&2
		return 1
		;;
	esac
}

smoke_e2e_hub_codex() {
	[ -n "$TFEED" ] || {
		echo "skipped: smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	before=$(argv_lines codex)
	HUB2=$(hub_start codex check --report=false | sed -n 1p) && [ -n "$HUB2" ] || return 1
	within 100 run_is "$HUB2" status "done" || {
		echo "run $HUB2 is $(run_field "$HUB2" status), not done, within 10 s" >&2
		return 1
	}
	# Rex keeps the pane of a command that ends at once: the daemon closes it.
	block=$(run_field "$HUB2" block_id)
	within 50 block_gone "$T" "$block" || {
		echo "the float ${block:-?} of the ended oneshot is still there 5 s after its end" >&2
		return 1
	}
	"$RP" hub read "$HUB2" | grep -q "stub codex exec" || {
		echo "hub read $HUB2 prints no stub codex exec: $("$RP" hub read "$HUB2" 2>&1)" >&2
		return 1
	}
	argv_grew codex "$before"
	# A one-word task gets a space in front, so codex takes no subcommand.
	argv_ends codex ' exec -- \ check'
}

# A oneshot's RESULT line shows with its mark.
smoke_e2e_hub_result() {
	[ -n "$TFEED" ] || {
		echo "skipped: smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	for one in "good ✓" "bad ✗"; do
		kind=${one% *}
		echo "RESULT $kind: The stub ran" >"$N/codex.result"
		id=$(hub_start codex check | sed -n 1p)
		[ -n "$id" ] && within 100 run_is "$id" status "done"
		ok=$?
		rm -f "$N/codex.result"
		[ "$ok" = 0 ] || hub_refused "$id" "the run is not done within 10 s" || return 1
		result_shown "$id" "$kind The stub ran" "${one#* }" '"The stub ran"' || return 1
	done
}

# An interactive run is in MEMBERS, not in AGENTS. Its float shows and minimizes
# from there, x twice stops it, and then AGENTS has it.
smoke_e2e_hub_toggle_stop() {
	[ -n "$TFEED" ] || {
		echo "skipped: smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	before=$(argv_lines claude)
	started=$(hub_start claude stay --mode interactive) || return 1
	HUB3=$(printf '%s\n' "$started" | sed -n 1p)
	HUB3NAME=$(printf '%s\n' "$started" | sed -n 2p)
	[ -n "$HUB3" ] || return 1
	label="↗⇄ ${HUB3NAME:-claude}"
	within 100 shows "$TSIDE" "${HUB3NAME:-claude} ↗" || {
		echo "MEMBERS shows no ${HUB3NAME:-claude} ↗:" >&2
		rx capture -b "$TSIDE" >&2
		return 1
	}
	within 50 run_is "$HUB3" layer_state minimized || hub_refused "$HUB3" "the float is not minimized" || return 1
	block=$(run_field "$HUB3" block_id)
	# The pane's label is known before the run is.
	within 50 fed_run_is "$HUB3" "- running " || {
		echo "run $HUB3 is $(fed_run "$HUB3"), so AGENTS has it too" >&2
		return 1
	}
	# Up from the first member goes to the last one.
	press "$T" "$TSIDE" arrow_up || return 1
	within 50 tfeed_selects "$block" || {
		echo "up selected $(snap_get "$TFEED" '$s->{data}{selected}'), not the run in $block" >&2
		return 1
	}
	press "$T" "$TSIDE" enter || return 1
	within_ms 1000 run_is "$HUB3" layer_state normal || hub_refused "$HUB3" "Enter did not show the float within 1 s" || return 1
	# Past a poll of the daemon, which sees the float's focus.
	sleep 2.5
	tfeed_selects "$block" || {
		echo "with the float shown, selected is $(snap_get "$TFEED" '$s->{data}{selected}') and run $HUB3 is $(fed_run "$HUB3")" >&2
		return 1
	}
	press "$T" "$TSIDE" enter || return 1
	within_ms 1000 run_is "$HUB3" layer_state minimized || hub_refused "$HUB3" "a second Enter did not minimize the float within 1 s" || return 1
	press "$T" "$TSIDE" x x || return 1
	within 20 shows "$TSIDE" "Press x again to stop" || return 1
	run_is "$HUB3" status running || hub_refused "$HUB3" "one x stopped the run" || return 1
	press "$T" "$TSIDE" x x || return 1
	within_ms 1000 run_is "$HUB3" status stopped || hub_refused "$HUB3" "x did not stop the run within 1 s" || return 1
	run_is "$HUB3" stopped_by hub || hub_refused "$HUB3" "the run was not stopped by hub" || return 1
	within 10 block_gone "$T" "$block" || {
		echo "the float ${block:-?} is still there 1 s after the stop" >&2
		return 1
	}
	within 30 row_shows "$label" "■" || {
		echo "the $label row shows no ■:" >&2
		rx capture -b "$TSIDE" >&2
		return 1
	}
	argv_grew claude "$before"
}

HUB4=''

# Runs a Rex action as claude-1's pane.
do_action() {
	rx "do" -s "$T" -b "$TCLAUDE" "$@"
}

# Prints Perl expression $1 of the JSON on standard input, decoded into $v.
json_get() {
	perl -MJSON::PP -e 'local $/; my $v = eval { decode_json(<STDIN>) } or exit 1; print eval($ARGV[0]) // "", "\n"' "$1"
}

action_reads() {
	do_action hub_read id="$HUB4" | json_get '$v->{output}' | grep -q "$1"
}

rex_do_hub_steps() {
	out=$(do_action hub_run agent=codex mode=interactive task="look around" cwd="$N" parent="$TCLAUDE" wait=false announce=false) || return 1
	HUB4=$(printf '%s\n' "$out" | json_get '$v->{id}') && [ -n "$HUB4" ] || {
		echo "hub_run gave no id: $out" >&2
		return 1
	}
	within 50 run_is "$HUB4" layer_state minimized || hub_refused "$HUB4" "the float is not minimized" || return 1
	block=$(run_field "$HUB4" block_id)
	out=$(do_action hub_status) || return 1
	got=$(printf '%s\n' "$out" | json_get 'join " ", map { "$_->{agent} $_->{status} $_->{child_block_id}" } grep { $_->{id} eq "'"$HUB4"'" } @{ $v->{runs} }')
	[ -n "$block" ] && [ "$got" = "codex running $block" ] || {
		echo "hub_status has '$got' for $HUB4, not 'codex running $block': $out" >&2
		return 1
	}
	within 50 action_reads "stub codex ready" || {
		echo "hub_read has no stub codex ready: $(do_action hub_read id="$HUB4" 2>&1)" >&2
		return 1
	}
	do_action hub_toggle id="$HUB4" >/dev/null || return 1
	within 20 run_is "$HUB4" layer_state normal || hub_refused "$HUB4" "hub_toggle did not show the float" || return 1
	do_action hub_stop id="$HUB4" >/dev/null || return 1
	within 20 run_is "$HUB4" status stopped || hub_refused "$HUB4" "hub_stop did not stop the run" || return 1
	within 20 block_gone "$T" "$block" || {
		echo "the float $block is still there 2 s after hub_stop" >&2
		return 1
	}
	got=$(do_action hub_status id="$HUB4" | json_get '"$v->{user_closed} $v->{explicit_stop}"')
	[ "$got" = "1 1" ] || {
		echo "hub_status of the stopped run has user_closed and explicit_stop '$got', not '1 1'" >&2
		return 1
	}
}

# `rex do` with 1.x's names and arguments drives one Hub run from start to
# stop, and the sidecar's action hides and shows the first tab's sidecar.
smoke_e2e_rex_do_hub() {
	[ -n "$TFEED" ] && [ -n "$AGENT" ] || {
		echo "skipped: smoke_e2e_sidecar or smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	before=$(argv_lines codex)
	rex_do_hub_steps || return 1
	argv_grew codex "$before"
	tail -1 "$N/argv.codex" | grep -q "look around" || {
		echo "the codex run lacks its task: $(tail -1 "$N/argv.codex")" >&2
		return 1
	}
	for want in 0 1; do
		rx "do" -s "$S" -b "$AGENT" raptorpack_sidecar_toggle >/dev/null || return 1
		wait_blocks "$S" dev.raptorpack.sidecar "$want" || return 1
	done
}

# The sidecar's Hub calls on the stopped run: toggle refused, stop a no-op,
# each under 500 ms.
timing_e2e_hub() {
	[ -n "$HUB3" ] || {
		echo "skipped: smoke_e2e_hub_toggle_stop did not pass" >&2
		return 1
	}
	worst=0
	for verb in toggle stop; do
		i=0
		while [ "$i" -lt 5 ]; do
			start=$(now_ms)
			out=$("$RP" hub "$verb" --sidecar "$TSIDE" -- "$HUB3" 2>&1)
			code=$?
			ms=$(($(now_ms) - start))
			if [ "$verb" = toggle ]; then
				if [ "$code" != 1 ] || ! printf '%s\n' "$out" | grep -q closed; then
					echo "hub toggle --sidecar on the stopped run gave exit $code: $out" >&2
					return 1
				fi
			else
				[ "$code" = 0 ] || {
					echo "hub stop --sidecar on the stopped run gave exit $code: $out" >&2
					return 1
				}
			fi
			[ "$ms" -lt 500 ] || {
				echo "hub $verb --sidecar took $ms ms, 500 or more" >&2
				return 1
			}
			[ "$ms" -le "$worst" ] || worst=$ms
			i=$((i + 1))
		done
	done
	echo "     hub calls: at most $worst ms"
}

DASH=''

# The "block window layer-kind label" of each block of flavor $2 in session $1.
flavored() {
	rx "do" -s "$1" -e "
local r = rex.call('session.view', { session_id = '$1' })
for _, w in ipairs((r.view or r).windows) do
	for _, l in ipairs(w.layers) do
		for _, b in ipairs(l.blocks) do
			if b.flavor == '$2' then
				print(b.block_id .. ' ' .. w.window_id .. ' ' .. tostring(l.kind) .. ' ' .. (b.label or ''))
			end
		end
	end
end"
}

# Session $T has one Dashboard, in a layer of kind $1; DASH is its id.
one_dashboard() {
	found=$(flavored "$T" dev.raptorpack.dashboard) || return 1
	case $found in
	*" $1 Agent Dashboard") ;;
	*) return 1 ;;
	esac
	[ "$(printf '%s\n' "$found" | grep -c .)" = 1 ] && DASH=${found%% *}
}

no_dashboard() {
	has_blocks "$T" dev.raptorpack.dashboard 0
}

# Snapshot dashboard.json starts on $T's tab and has claude-1 and codex-1 of it.
dashboard_fed() {
	[ "$(snap_get "$SNAP/dashboard" 'my %n = map { $_->{block_id} => $_->{name} } @{ $s->{data}{agents} || [] };
		join " ", $n{"'"$TCLAUDE"'"} // "-", $n{"'"$TCODEX"'"} // "-", $s->{data}{start_tab} // "-"')" = \
		"claude-1 codex-1 $(sidecar_state "$TSIDE" window)" ]
}

# The Dashboard has a card of agent $1; the selected one has a ▸.
shows_card() {
	shows "$DASH" "╭ $1 " || shows "$DASH" "╭ ▸ $1 "
}

dashboard_shown() {
	shows_card claude-1 && shows_card codex-1
}

dashboard_unfed() {
	within_ms 4000 test ! -e "$SNAP/dashboard.json" || {
		echo "dashboard.json is still there 4 s after the last Dashboard closed" >&2
		return 1
	}
}

# Shows what the Dashboard has, then fails.
dashboard_refused() {
	echo "$1; Dashboards of $T: $(flavored "$T" dev.raptorpack.dashboard)" >&2
	[ -z "$DASH" ] || rx capture -b "$DASH" >&2
	cat "$SNAP/dashboard.json" >&2
	return 1
}

# Clicks the first text $2 on block $1 of session $T.
click_text() {
	at=$(rx capture -b "$1" | perl -CSA -e 'my $want = shift;
		while (<STDIN>) { my $x = index $_, $want; if ($x >= 0) { print $x + 1, " $."; exit } }' "$2")
	[ -n "$at" ] || {
		echo "no $2 to click in $1" >&2
		return 1
	}
	click "$T" "$1" "${at% *}" "${at#* }"
}

# The Dashboard as a float: it opens for claude-1's tab, stays the only one,
# and Enter on codex-1's card goes there and closes it. Then the CHAT link
# opens it again, and as a tab it has no sidecar.
dashboard_steps() {
	"$RP" dashboard --for "$TCLAUDE" || return 1
	within 50 one_dashboard floating || dashboard_refused "no single floating Agent Dashboard" || return 1
	rx block call -b "$DASH" resize '{"columns":120,"rows":100}' >/dev/null || return 1
	within_ms 4000 dashboard_fed || dashboard_refused "no claude-1 and codex-1 of the tab in dashboard.json within 4 s" || return 1
	within_ms 4000 dashboard_shown || dashboard_refused "no claude-1 and codex-1 cards" || return 1

	first=$DASH
	for place in "" --tab; do
		# shellcheck disable=SC2086 # no place is no argument
		"$RP" dashboard $place --for "$TCLAUDE" || return 1
		one_dashboard floating && [ "$DASH" = "$first" ] || dashboard_refused "dashboard $place moved or doubled $first" || return 1
	done

	# A click on the selected card would go there already.
	shows "$DASH" "╭ ▸ codex-1 " || click_text "$DASH" "╭ codex-1 " || return 1
	wait_capture "$DASH" "╭ ▸ codex-1 " || return 1
	press "$T" "$DASH" enter || return 1
	within_ms 4000 focused_in "$T" "$TCODEX" || dashboard_refused "Enter focused $(focused_block "$T"), not $TCODEX" || return 1
	within_ms 4000 no_dashboard || dashboard_refused "the float stayed after Enter" || return 1
	dashboard_unfed || return 1

	"$RP" select --sidecar "$TSIDE" --agent "$TCLAUDE" || return 1
	within 50 tfeed_drawn || dashboard_refused "the sidecar doesn't draw $TCLAUDE as selected" || return 1
	click_text "$TSIDE" "Dashboard ↗" || return 1
	within_ms 4000 one_dashboard floating || dashboard_refused "the CHAT link opened no Dashboard" || return 1
	within_ms 4000 dashboard_fed || dashboard_refused "the CHAT link's Dashboard is not for $T's tab" || return 1
	"$RP" dashboard close --block "$DASH" || return 1
	no_dashboard || dashboard_refused "dashboard close left it open" || return 1

	"$RP" dashboard --tab --for "$TCLAUDE" || return 1
	within 50 one_dashboard tiled || dashboard_refused "no single Agent Dashboard in a tab" || return 1
	window=$(flavored "$T" dev.raptorpack.dashboard | cut -d' ' -f2)
	[ "$window" != "$(sidecar_state "$TSIDE" window)" ] || dashboard_refused "dashboard --tab opened no new tab" || return 1
	# An agent beside it, or the tab would have no sidecar anyway.
	beside=$(rx run -s "$T" -b "$DASH" --split=below --focus=false --shell=none -- "$N/bin/codex") || return 1
	sleep 5
	grep -qF "$beside" "$SNAP/dashboard.json" || dashboard_refused "the daemon sees no agent $beside in the Dashboard's tab" || return 1
	has_blocks "$T" dev.raptorpack.sidecar 1 || {
		echo "the Dashboard's tab got a sidecar: $(flavored "$T" dev.raptorpack.sidecar)" >&2
		return 1
	}
	rx "do" -s "$T" -e "
local _, err = rex.call('block.close', { session_id = '$T', block_id = '$beside' })
if err then error(err) end" >/dev/null || return 1
	rx block call -b "$DASH" resize '{"columns":120,"rows":45}' >/dev/null || return 1
	within 100 shows_card claude-1 || dashboard_refused "no claude-1 card at 120 columns" || return 1
	press "$T" "$DASH" q q || return 1
	within_ms 4000 no_dashboard || dashboard_refused "q did not close the Dashboard" || return 1
	dashboard_unfed
}

close_dashboards() {
	for block in $(flavored "$T" dev.raptorpack.dashboard | cut -d' ' -f1); do
		"$RP" dashboard close --block "$block"
	done
}

smoke_e2e_dashboard() {
	[ -n "$TCODEX" ] || {
		echo "skipped: smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	dashboard_steps
	ok=$?
	close_dashboards
	return "$ok"
}

# m asks for a message to codex-1, and the daemon types it there. A script
# that names the Dashboard types nothing.
message_steps() {
	"$RP" dashboard --for "$TCLAUDE" || return 1
	within 50 one_dashboard floating || dashboard_refused "no single floating Agent Dashboard" || return 1
	rx block call -b "$DASH" resize '{"columns":120,"rows":100}' >/dev/null || return 1
	within_ms 4000 dashboard_shown || dashboard_refused "no claude-1 and codex-1 cards" || return 1
	shows "$DASH" "╭ ▸ codex-1 " || click_text "$DASH" "╭ codex-1 " || return 1
	wait_capture "$DASH" "╭ ▸ codex-1 " || return 1
	before=$(typed_lines)
	if out=$("$RP" message --dashboard "$DASH" --agent "$TCODEX" -- "not the user" 2>&1); then
		echo "a script may send as the user: $out" >&2
		return 1
	fi
	case $out in
	*"only a Dashboard or a sidecar that RaptorPack opened"*) ;;
	*)
		echo "a script's message failed for another reason: $out" >&2
		return 1
		;;
	esac
	press "$T" "$DASH" m m || return 1
	wait_capture "$DASH" "Message to codex-1" || return 1
	for key in h i; do
		press "$T" "$DASH" "$key" "$key" || return 1
	done
	press "$T" "$DASH" enter || return 1
	wait_capture "$DASH" "Sent to codex-1" || dashboard_refused "no toast after the message" || return 1
	within 50 typed_grew "$before" && [ "$(tail -1 "$N/typed.codex")" = hi ] || {
		echo "codex-1 did not get hi once: $(cat "$N/typed.codex")" >&2
		return 1
	}
}

typed_grew() {
	[ "$(typed_lines)" = $(($1 + 1)) ]
}

smoke_e2e_dashboard_message() {
	[ -n "$TCODEX" ] || {
		echo "skipped: smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	message_steps
	ok=$?
	close_dashboards
	return "$ok"
}

# From the test shell, a focus of the open Dashboard and a jump that closes
# it, each under 500 ms.
dashboard_calls() {
	worst=0
	for _ in 1 2 3 4 5; do
		"$RP" dashboard --float --for "$TCLAUDE" || return 1
		one_dashboard floating || dashboard_refused "no single floating Agent Dashboard" || return 1
		for call in "dashboard --for $TCLAUDE" "focus --agent $TCODEX --dashboard $DASH"; do
			start=$(now_ms)
			# shellcheck disable=SC2086 # a list of arguments
			"$RP" $call || return 1
			ms=$(($(now_ms) - start))
			[ "$ms" -lt 500 ] || {
				echo "$call took $ms ms, 500 or more" >&2
				return 1
			}
			[ "$ms" -le "$worst" ] || worst=$ms
		done
		no_dashboard || dashboard_refused "focus --dashboard left the float open" || return 1
	done
	echo "     dashboard calls: at most $worst ms"
}

timing_e2e_dashboard() {
	[ -n "$TCODEX" ] || {
		echo "skipped: smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	dashboard_calls
	ok=$?
	close_dashboards
	return "$ok"
}

QID=''
FRUIT='[{"question":"Which fruit?","header":"Fruit","multiSelect":false,"options":[{"label":"Apple","description":"red"},{"label":"Plum","description":"blue"}]}]'
MEAL='[{"question":"Which meal?","header":"Meal","multiSelect":false,"options":[{"label":"Lunch","description":"at noon"},{"label":"Dinner","description":"at night"}]},{"question":"Which sides?","header":"Sides","multiSelect":true,"options":[{"label":"Rice","description":"white"},{"label":"Beans","description":"black"},{"label":"Corn","description":"yellow"}]}]'

# claude-1 asks the questions $2 in its call $1; $3 is what the panels then show of them.
# Sets QID, and FORM to the float that a click on the question in the sidecar opens.
claude_asks() {
	# The float gives the focus back at its end, and the sidecar follows it.
	rx focus -s "$T" "$TCLAUDE" >/dev/null && "$RP" select --sidecar "$TSIDE" --agent "$TCLAUDE" || return 1
	as_claude "asks $1 '$2'" || return 1
	within 100 ask_fed "$3" || question_refused "the sidecar's snapshot has no question '$3'" || return 1
	wait_capture "$TSIDE" "? ${3%% +*}" || question_refused "the sidecar doesn't show it" || return 1
	within 100 tfeed_drawn || question_refused "the sidecar draws an old snapshot" || return 1
	click_text "$TSIDE" "? ${3%% +*}" || return 1
	within 100 question_open || question_refused "a click on it opens no float" || return 1
	rx block call -b "$FORM" resize '{"columns":80,"rows":30}' >/dev/null || return 1
	wait_capture "$FORM" "${3%% +*}" || question_refused "the float doesn't show it"
}

# Snapshot $TFEED has the question $1, with " +N" for N more in the call.
ask_fed() {
	QID=$(snap_get "$TFEED" '$s->{data}{ask}{id}') && [ -n "$QID" ] &&
		[ "$(snap_get "$TFEED" 'my $a = $s->{data}{ask}; $a->{text} . ($a->{count} > 1 ? " +" . ($a->{count} - 1) : "")')" = "$1" ]
}

question_open() {
	FORM=$(flavored "$T" dev.raptorpack.question | cut -d' ' -f1) && [ -n "$FORM" ]
}

question_refused() {
	echo "$1; its hook printed: $(cat "$N/claude.answer"); the snapshot has: $(snap_get "$TFEED" 'encode_json($s->{data}{ask} || {})')" >&2
	rx capture -b "$TSIDE" >&2
	! question_open || rx capture -b "$FORM" >&2
	return 1
}

hook_waits() {
	kill -0 "$(cat "$N/claude.asking")" 2>/dev/null
}

hook_ended() {
	! hook_waits
}

no_ask() {
	[ -z "$(snap_get "$TFEED" '$s->{data}{ask}{id}')" ]
}

# After $1 the float and the question's hook are gone, and so is the question.
question_ends() {
	within 100 has_blocks "$T" dev.raptorpack.question 0 || question_refused "the float stayed after $1" || return 1
	within 100 hook_ended || question_refused "the hook still waits after $1" || return 1
	within 100 no_ask || question_refused "the sidecar's snapshot still has the question after $1"
}

# After $1 the hook gave Claude nothing.
no_answer() {
	question_ends "$1" || return 1
	[ ! -s "$N/claude.answer" ] || question_refused "the hook printed something after $1"
}

# The hook allows the call with its questions $1 as they came and the answers $2.
hook_answered() {
	perl -MJSON::PP -e 'my $j = JSON::PP->new->canonical; local $/;
		my $got = eval { $j->decode(<STDIN>) } or die "no JSON from the hook: $@";
		my %input = (questions => $j->decode($ARGV[0]), answers => $j->decode($ARGV[1]));
		my $want = { hookSpecificOutput => { hookEventName => "PermissionRequest",
			decision => { behavior => "allow", updatedInput => \%input } } };
		$_ = $j->encode($_) for $got, $want;
		$got eq $want or die "the hook printed\n$got\nnot\n$want\n"' "$1" "$2" <"$N/claude.answer"
}

dashboard_asks() {
	[ "$(snap_get "$SNAP/dashboard" 'join ",", map { "$_->{name} $_->{ask}{id} $_->{ask}{text}" } grep { $_->{ask} } @{ $s->{data}{agents} || [] }')" = "claude-1 $QID $1" ]
}

# Both panels have the question, and the answers from the float reach Claude.
smoke_e2e_question_answer() {
	[ -n "$TCODEX" ] || {
		echo "skipped: smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	claude_asks ask1 "$MEAL" "Which meal? +1" || return 1

	"$RP" dashboard --tab --for "$TCLAUDE" || return 1
	within 50 one_dashboard tiled || dashboard_refused "no Agent Dashboard in a tab" || return 1
	rx block call -b "$DASH" resize '{"columns":120,"rows":100}' >/dev/null || return 1
	within 100 dashboard_asks "Which meal?" || dashboard_refused "the Dashboard's snapshot has no question of claude-1" || return 1
	wait_capture "$DASH" "? Which meal?" || dashboard_refused "the Dashboard doesn't show the question" || return 1
	close_dashboards

	press "$T" "$FORM" arrow_down || return 1
	press "$T" "$FORM" enter || return 1
	wait_capture "$FORM" "Which sides?" || question_refused "Enter doesn't go to the second question" || return 1
	press "$T" "$FORM" space ' ' || return 1
	for _ in 1 2; do press "$T" "$FORM" arrow_down || return 1; done
	press "$T" "$FORM" space ' ' || return 1
	press "$T" "$FORM" enter || return 1
	question_ends "the answer" || return 1
	hook_answered "$MEAL" '{"Which meal?":"Dinner","Which sides?":"Rice, Corn"}' || return 1
	as_claude "ran_question ask1; gave_result ask1"
}

# An answer in the terminal, of which PostToolUse tells, and Esc, of which only the
# transcript tells.
smoke_e2e_question_terminal() {
	[ -n "$QID" ] || {
		echo "skipped: smoke_e2e_question_answer did not pass" >&2
		return 1
	}
	claude_asks ask2 "$FRUIT" "Which fruit?" || return 1
	hook_waits || question_refused "the hook doesn't wait" || return 1
	as_claude "ran_question ask2" || return 1
	no_answer "an answer in the terminal" || return 1
	as_claude "gave_result ask2" || return 1

	claude_asks ask3 "$FRUIT" "Which fruit?" || return 1
	hook_waits || question_refused "the hook doesn't wait" || return 1
	as_claude "esc_question ask3" || return 1
	no_answer "Esc"
}

# A new daemon has the same question, and takes the answer from the same float.
smoke_e2e_question_restart() {
	[ -n "$QID" ] || {
		echo "skipped: smoke_e2e_question_answer did not pass" >&2
		return 1
	}
	claude_asks ask4 "$FRUIT" "Which fruit?" || return 1
	asked=$QID float=$FORM
	OLD=$(daemon_pids)
	"$RP" daemon stop || return 1
	within 100 new_daemon || {
		echo "no new daemon within 10 s" >&2
		return 1
	}
	within 100 question_known "$asked" || question_refused "the new daemon doesn't know question $asked" || return 1
	within 100 ask_fed "Which fruit?" && [ "$QID" = "$asked" ] || question_refused "the snapshot has question $QID, not $asked" || return 1
	question_open && [ "$FORM" = "$float" ] || question_refused "the float is ${FORM:-gone}, not $float" || return 1
	press "$T" "$FORM" arrow_down || return 1
	press "$T" "$FORM" enter || return 1
	question_ends "the answer" || return 1
	hook_answered "$FRUIT" '{"Which fruit?":"Plum"}' || return 1
	as_claude "ran_question ask4; gave_result ask4"
}

question_known() {
	"$RP" question show "$1" 2>/dev/null | json_get '$v->{state}' | grep -qx open
}

PICK='[{"question":"Which tree?","header":"Tree","multiSelect":false,"options":[{"label":"Oak","description":"slow"},{"label":"Birch (Recommended)","description":"fast"}]}]'

# The user switches Autopilot on for claude-1, with a wait of 3 seconds.
autopilot_on() {
	rx focus -s "$T" "$TCLAUDE" >/dev/null && "$RP" select --sidecar "$TSIDE" --agent "$TCLAUDE" || return 1
	out=$(as_user settings set autopilot.seconds 3 && as_user question autopilot on --agent "$TCLAUDE") || {
		echo "the user can't switch Autopilot on: $out" >&2
		return 1
	}
	within 50 autopilot_is 1 || question_refused "Autopilot isn't on in the sidecar's snapshot"
}

# Autopilot is on for claude-1 with 1 and off with 0, as snapshot $TFEED has it.
autopilot_is() {
	[ "$(snap_get "$TFEED" '$s->{data}{autopilot} ? 1 : 0')" = "$1" ]
}

# Without the user, Claude gets what it recommends after 3 seconds, and LOG tells.
smoke_e2e_autopilot_answers() {
	[ -n "$QID" ] || {
		echo "skipped: smoke_e2e_question_answer did not pass" >&2
		return 1
	}
	autopilot_on || return 1
	asked=$(now_ms)
	as_claude "asks ask5 '$PICK'" || return 1
	within 100 ask_fed "Which tree?" || question_refused "the sidecar's snapshot has no question" || return 1
	within 20 autopilot_says Birch || question_refused "it doesn't say what Autopilot will answer" || return 1
	wait_capture "$TSIDE" "autopilot · Birch in" || question_refused "the sidecar shows no countdown" || return 1
	question_ends "Autopilot's answer" || return 1
	took=$(($(now_ms) - asked))
	[ "$took" -ge 3000 ] || question_refused "Autopilot answered after $took ms, not 3 s" || return 1
	hook_answered "$PICK" '{"Which tree?":"Birch (Recommended)"}' || return 1
	within 50 autopilot_logged || question_refused "LOG has no answer of Autopilot: $(snap_get "$TFEED" 'encode_json($s->{data}{log} || [])')" || return 1
	as_claude "ran_question ask5; gave_result ask5"
}

# The clock runs, and at its end Claude gets the answer $1.
autopilot_says() {
	[ "$(snap_get "$TFEED" '$s->{data}{ask}{answer}')" = "$1" ]
}

autopilot_logged() {
	[ "$(snap_get "$TFEED" 'scalar grep { $_->{text} eq "autopilot answered: Which tree? \x{2192} Birch" } @{ $s->{data}{log} || [] }')" = 1 ]
}

# The float stops the clock and switches Autopilot off for this agent. The question
# stays the user's.
smoke_e2e_autopilot_float() {
	[ -n "$QID" ] || {
		echo "skipped: smoke_e2e_question_answer did not pass" >&2
		return 1
	}
	autopilot_on || return 1
	claude_asks ask6 "$PICK" "Which tree?" || return 1
	sleep 4
	hook_waits && [ ! -s "$N/claude.answer" ] && question_open || question_refused "Autopilot answered beside the open float" || return 1
	[ -z "$(snap_get "$TFEED" '$s->{data}{ask}{ends}')" ] || question_refused "the clock still runs" || return 1
	autopilot_is 0 || question_refused "Autopilot is still on" || return 1
	press "$T" "$FORM" enter || return 1
	question_ends "the answer" || return 1
	hook_answered "$PICK" '{"Which tree?":"Oak"}' || return 1
	as_claude "ran_question ask6; gave_result ask6"
}

RS='' RPANE='' RFRONT='' RRUN=''

# Runs raptorpack with the arguments given as the user does in pane $RPANE: a
# child of launchd, since an agent can be running this script. Prints the
# output and returns the exit code.
as_user() {
	rm -f "$N/user.code"
	REX_BLOCK=$RPANE perl -e 'my $done = shift;
		exit if fork // die "fork: $!\n";
		select undef, undef, undef, 0.01 until getppid == 1;
		my $code = system(@ARGV) >> 8;
		open my $f, ">", "$done.tmp" or die; print $f "$code\n"; close $f; rename "$done.tmp", $done' \
		"$N/user.code" "$RP" "$@" >"$N/user.out" 2>&1 </dev/null || return 1
	au_end=$(($(now_ms) + 15000)) # not within_ms: its end is global
	until [ -f "$N/user.code" ]; do
		[ "$(now_ms)" -le "$au_end" ] || {
			echo "the user's command did not end within 15 s: $*"
			return 1
		}
		sleep 0.05
	done
	cat "$N/user.out"
	return "$(cat "$N/user.code")"
}

# The active tab, and the pane with the focus there, of the sessions that the
# routines run in.
in_front() {
	for id in "$T" "$RS"; do
		rx "do" -s "$id" -e "
local r = rex.call('session.view', { session_id = '$id' })
r = r.view or r
for _, w in ipairs(r.windows) do
	if w.window_id == r.active_window_id then
		print(r.label .. ' ' .. w.window_id .. ' ' .. tostring(w.focused_block_id))
	end
end"
	done
}

# The tabs and the focus are as they were when RFRONT was set.
same_front() {
	now=$(in_front)
	[ "$(printf '%s\n' "$now" | wc -l)" -eq 2 ] && [ "$now" = "$RFRONT" ] || {
		printf '%s changed the active tab or the focus from\n%s\nto\n%s\n' "$1" "$RFRONT" "$now" >&2
		return 1
	}
}

# Prints Perl expression $2 of routine $1, decoded into $v; its newest run is
# $v->{runs}[0].
routine_get() {
	"$RP" routine show "$1" --json | json_get "$2"
}

# The newest run of routine $1 is in state $2.
routine_is() {
	[ "$(routine_get "$1" '$v->{runs}[0]{state}')" = "$2" ]
}

# Shows routine $1 and the agents' logs, then fails.
routine_refused() {
	echo "$2; routine show $1:" >&2
	"$RP" routine show "$1" --json >&2
	for file in codex.log typed.codex argv.claude argv.codex; do
		echo "--- the end of $file" >&2
		tail -2 "$N/$file" >&2
	done
	grep raptorpack "$N/server.log" | tail -5 >&2
	return 1
}

# The newest run of routine $1 reaches state $2 within 15 s, with $3 in its
# answer or error and nothing changed in front. RRUN is its number.
routine_ends() {
	within_ms 15000 routine_is "$1" "$2" || routine_refused "$1" "its newest run is not $2 within 15 s" || return 1
	RRUN=$(routine_get "$1" '$v->{runs}[0]{id}')
	out=$("$RP" routine show "$1" --run "$RRUN") || return 1
	printf '%s\n' "$out" | grep -qF -- "$3" || routine_refused "$1" "run $RRUN has no '$3': $out" || return 1
	same_front "the run of $1"
}

# The user starts routine $1 by hand, with nothing changed in front.
routine_starts() {
	RFRONT=$(in_front)
	out=$(as_user routine run "$1") || routine_refused "$1" "routine run failed: $out" || return 1
	same_front "the start of $1"
}

# What claude-1 runs is refused as only the user's.
only_user() {
	if out=$(as_claude "$RP routine $*"); then
		echo "claude-1 may run routine $*: $out" >&2
		return 1
	fi
	case $out in
	*"only the user may "*"sk the user to run"*) ;;
	*)
		echo "routine $* of claude-1 failed for another reason: $out" >&2
		return 1
		;;
	esac
}

# An agent may add a routine, which is off, and nothing that starts one.
smoke_e2e_routine_agent() {
	[ -n "$TFEED" ] && [ -n "$TCODEX" ] || {
		echo "skipped: smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	RS=$(new_session e2e-routines) || return 1
	RPANE=$(focused_block "$RS") || return 1
	add="add greeting --agent claude --folder $N --schedule '0 7 * * *'"
	only_user "$add --on -- 'say hi'" || return 1
	[ "$("$RP" routine list --json | json_get 'scalar @{ $v->{routines} }')" = 0 ] || {
		echo "the refused add left a routine: $("$RP" routine list)" >&2
		return 1
	}
	out=$(as_claude "$RP routine $add -- 'say hi'") || {
		echo "claude-1 can't add a routine: $out" >&2
		return 1
	}
	for action in on run skip delete open "edit --model x"; do
		# shellcheck disable=SC2086 # edit has an option
		only_user $action greeting || return 1
	done
	got=$(routine_get greeting 'join " ", $v->{added_by}, $v->{enabled} ? "on" : "off", $v->{next}, $v->{session}, scalar @{ $v->{runs} }')
	[ "$got" = "claude-1 off 0 e2e-talk 0" ] || routine_refused greeting "claude-1's routine is '$got'"
}

# A oneshot in the tab that has an agent in its folder: its answer comes to
# the tab's CHAT.
smoke_e2e_routine_oneshot() {
	[ -n "$RPANE" ] || {
		echo "skipped: smoke_e2e_routine_agent did not pass" >&2
		return 1
	}
	before=$(argv_lines claude)
	routine_starts greeting || return 1
	routine_ends greeting "done" "stub answer" || return 1
	argv_grew claude "$before"
	within 50 chat_has "greeting: stub answer" || {
		echo "the snapshot's CHAT has no greeting: stub answer: $(chat_lines)" >&2
		return 1
	}
}

# ANSWER is the only float with the answer of routine $1 in session $T.
one_answer() {
	found=$(flavored "$T" com.superlogical.terminal.shell | grep " floating .*$1\$") || return 1
	[ "$(printf '%s\n' "$found" | grep -c .)" = 1 ] && ANSWER=${found%% *}
}

# The answer of greeting opens over the tab of pane $1, in less, and q closes it.
answer_opens() {
	out=$(as_user routine open greeting --run "$RRUN" --block "$1") || {
		echo "routine open failed: $out" >&2
		return 1
	}
	within 50 one_answer greeting || {
		echo "no single float with the answer: $(flavored "$T" com.superlogical.terminal.shell)" >&2
		return 1
	}
	if ! wait_capture "$ANSWER" "stub answer" || ! wait_capture "$ANSWER" "(END)"; then
		rx capture -b "$ANSWER" >&2
		return 1
	fi
	focused_in "$T" "$ANSWER" || {
		echo "the answer $ANSWER has no focus, but $(focused_block "$T")" >&2
		return 1
	}
	no_patch_files || {
		echo "the answer's file is left: $(ls "$RAPTORPACK_HOME/state/diff")" >&2
		return 1
	}
	sleep 1 # Rex keeps the pane of a command that ends at once.
	rx send -b "$ANSWER" q >/dev/null || return 1
	within 50 block_gone "$T" "$ANSWER" || {
		echo "q did not close the answer $ANSWER:" >&2
		rx capture -b "$ANSWER" >&2
		return 1
	}
}

smoke_e2e_routine_open() {
	[ -n "$RRUN" ] || {
		echo "skipped: smoke_e2e_routine_oneshot did not pass" >&2
		return 1
	}
	answer_opens "$TCLAUDE" || return 1
	"$RP" dashboard --for "$TCLAUDE" || return 1
	within 50 one_dashboard floating || dashboard_refused "no single floating Agent Dashboard" || return 1
	answer_opens "$DASH"
	ok=$?
	[ "$ok" != 0 ] || one_dashboard floating || dashboard_refused "the answer closed the Dashboard"
	ok=$((ok + $?))
	close_dashboards
	return "$ok"
}

# The Routines page: greeting goes off and on, runs, and opens its answer.
routine_page_steps() {
	"$RP" dashboard --for "$TCLAUDE" || return 1
	within 50 one_dashboard floating || dashboard_refused "no single floating Agent Dashboard" || return 1
	rx block call -b "$DASH" resize '{"columns":120,"rows":45}' >/dev/null || return 1
	press "$T" "$DASH" tab || return 1
	wait_capture "$DASH" "Added by    claude-1" || dashboard_refused "no greeting on the Routines page" || return 1
	press "$T" "$DASH" space " " || return 1
	wait_capture "$DASH" "● on" || dashboard_refused "Space did not switch it on" || return 1
	[ "$(routine_get greeting '$v->{next} ? "next" : "none"')" = next ] || routine_refused greeting "it has no next start" || return 1
	press "$T" "$DASH" space " " || return 1
	wait_capture "$DASH" "○ off" || dashboard_refused "Space did not switch it off" || return 1

	RFRONT=$(in_front)
	press "$T" "$DASH" r r || return 1
	within 50 routine_newer "$RRUN" || routine_refused greeting "r did not start it" || return 1
	routine_ends greeting "done" "stub answer" || return 1
	wait_capture "$DASH" "RUNS .* 2 ╮" || dashboard_refused "the page has no second run" || return 1
	press "$T" "$DASH" "]" "]" || return 1
	press "$T" "$DASH" enter || return 1
	within 50 one_answer greeting || dashboard_refused "Enter opened no answer" || return 1
	wait_capture "$ANSWER" "stub answer" || return 1
	sleep 1 # Rex keeps the pane of a command that ends at once.
	rx send -b "$ANSWER" q >/dev/null || return 1
	within 50 block_gone "$T" "$ANSWER"
}

routine_newer() {
	[ "$(routine_get greeting '$v->{runs}[0]{id}')" -gt "$1" ]
}

smoke_e2e_routine_page() {
	[ -n "$RRUN" ] || {
		echo "skipped: smoke_e2e_routine_oneshot did not pass" >&2
		return 1
	}
	routine_page_steps
	ok=$?
	close_dashboards
	return "$ok"
}

# The request goes to codex-1, who is there, and starts no agent.
smoke_e2e_routine_existing() {
	[ -n "$RPANE" ] || {
		echo "skipped: smoke_e2e_routine_agent did not pass" >&2
		return 1
	}
	# No line is typed into a pane with the focus.
	rx focus -s "$T" "$TCLAUDE" >/dev/null || return 1
	out=$(as_user routine add asking --agent codex --mode interactive --existing --folder "$N" --session e2e-talk -- "look around") || {
		echo "routine add failed: $out" >&2
		return 1
	}
	runs=$(argv_lines codex)
	typed=$(typed_lines)
	routine_starts asking || return 1
	routine_ends asking "done" "stub codex got" || return 1
	[ "$(argv_lines codex)" = "$runs" ] && [ "$(typed_lines)" = $((typed + 1)) ] ||
		routine_refused asking "codex-1 was not asked once in its pane"
}

# The tab of session $RS with label $1.
routine_tab() {
	rx "do" -s "$RS" -e "
local r = rex.call('session.view', { session_id = '$RS' })
for _, w in ipairs((r.view or r).windows) do
	if w.label == '$1' then print(w.window_id) end
end"
}

# A new agent in a background tab. Its run fails when the user closes the tab,
# and the next one opens a new tab, where the agent stays after its answer, also
# once a later start has added another one.
smoke_e2e_routine_new() {
	[ -n "$RPANE" ] || {
		echo "skipped: smoke_e2e_routine_agent did not pass" >&2
		return 1
	}
	mkdir -p "$N/nightly" || return 1
	out=$(as_user routine add review --agent codex --mode interactive --folder "$N/nightly" -- "take your time") || {
		echo "routine add failed: $out" >&2
		return 1
	}
	before=$(argv_lines codex)
	routine_starts review || return 1
	argv_one_more codex "$before" || return 1
	routine_is review running || routine_refused review "its run ended without an answer" || return 1
	tab=$(routine_tab nightly)
	[ -n "$tab" ] || routine_refused review "session e2e-routines has no tab nightly" || return 1
	rx "do" -s "$RS" -e "
local _, err = rex.call('session.close_window', { session_id = '$RS', window_id = '$tab' })
if err then error(err) end" >/dev/null || return 1
	routine_ends review failed "won't come back" || return 1

	out=$(as_user routine edit review -- "answer at once") || {
		echo "routine edit failed: $out" >&2
		return 1
	}
	before=$(argv_lines codex)
	routine_starts review || return 1
	routine_ends review "done" "stub codex did its task" || return 1
	argv_grew codex "$before"
	new=$(routine_tab nightly)
	[ -n "$new" ] && [ "$new" != "$tab" ] || routine_refused review "the next run opened no new tab, but '$new' after '$tab'" || return 1
	first=$(hub_blocks "$RS")
	[ -n "$first" ] || routine_refused review "the agent is gone after its answer" || return 1

	before=$(argv_lines codex)
	routine_starts review || return 1
	routine_ends review "done" "stub codex did its task" || return 1
	argv_grew codex "$before"
	both=$(hub_blocks "$RS")
	[ "$(printf '%s\n' "$both" | grep -c .)" = 2 ] && printf '%s\n' "$both" | grep -qxF "$first" ||
		routine_refused review "after the next start there are the agents '$both', not '$first' and a new one" || return 1
	for block in $both; do
		within 50 agent_runs "$block" || routine_refused review "no agent runs in $block any more" || return 1
	done
}

agent_runs() {
	[ "$("$RP" status --json | json_get 'scalar grep { $_->{block_id} eq "'"$1"'" } @{ $v->{agents} }')" = 1 ]
}

# A routine whose folder is gone says so, and starts nothing.
smoke_e2e_routine_failed() {
	[ -n "$RPANE" ] || {
		echo "skipped: smoke_e2e_routine_agent did not pass" >&2
		return 1
	}
	mkdir -p "$N/gone" || return 1
	out=$(as_user routine add broken --agent claude --folder "$N/gone" -- "say hi") || {
		echo "routine add failed: $out" >&2
		return 1
	}
	rmdir "$N/gone" || return 1
	RFRONT=$(in_front)
	before=$(argv_lines claude)
	if out=$(as_user routine run broken); then
		routine_refused broken "routine run passed without its folder: $out"
		return 1
	fi
	routine_ends broken failed "$N/gone" || return 1
	[ "$(argv_lines claude)" = "$before" ] || routine_refused broken "an agent ran without the folder"
}

# Waits for the float of the plugin that asks about routines, in session $1, and gives
# it a size: FORM.
wait_form() {
	FORM=''
	within 100 form_in "$1" || {
		echo "no float asks in $1" >&2
		return 1
	}
	rx block call -b "$FORM" resize '{"columns":100,"rows":40}' >/dev/null
}

form_in() {
	FORM=$(rx "do" -s "$1" -e "
local r = rex.call('session.view', { session_id = '$1' })
for _, w in ipairs((r.view or r).windows) do
	for _, l in ipairs(w.layers) do
		for _, b in ipairs(l.blocks) do
			if b.flavor == 'dev.raptorpack.routine' then print(b.block_id) return end
		end
	end
end")
	[ -n "$FORM" ]
}

form_closes() {
	wait_blocks "$1" dev.raptorpack.routine 0 || {
		rx capture -b "$FORM" >&2
		return 1
	}
}

form_refused() {
	echo "$1; the float has:" >&2
	rx capture -b "$FORM" >&2
	return 1
}

# Answers step $1 of the float in session $RS with the text $2.
answers() {
	wait_capture "$FORM" "▸ $1" || form_refused "it doesn't ask for $1" || return 1
	[ -z "$2" ] || type_text "$RS" "$FORM" "$2" || return 1
	press "$RS" "$FORM" enter
}

# Takes item $2 of step $1, counted from 0.
picks() {
	wait_capture "$FORM" "▸ $1" || form_refused "it doesn't ask for $1" || return 1
	n=$2
	while [ "$n" -gt 0 ]; do
		press "$RS" "$FORM" arrow_down || return 1
		n=$((n - 1))
	done
	press "$RS" "$FORM" enter
}

model_is() {
	[ "$(routine_get "$1" '$v->{model}')" = "$2" ]
}

has_routine() {
	"$RP" routine show "$1" >/dev/null 2>&1
}

no_routine() {
	! has_routine "$1"
}

# A panel's call opens the float, which adds, changes and deletes the routine.
smoke_e2e_routine_ask() {
	[ -n "$RPANE" ] || {
		echo "skipped: smoke_e2e_routine_agent did not pass" >&2
		return 1
	}
	only_user ask add --block "$TCLAUDE" || return 1
	as_user routine ask add --block "$RPANE" || return 1
	wait_form "$RS" || return 1
	answers Name "" || return 1
	wait_capture "$FORM" "name" || return 1
	answers Name greeting || return 1
	wait_capture "$FORM" 'there is a routine "greeting" already' || form_refused "the name isn't refused" || return 1
	first=$FORM
	as_user routine ask add --block "$RPANE" || return 1
	wait_blocks "$RS" dev.raptorpack.routine 1 && wait_form "$RS" || return 1
	[ "$FORM" = "$first" ] || form_refused "a second ask opened another float" || return 1
	answers Name 2 || return 1
	answers Folder "~/nope" || return 1
	wait_capture "$FORM" "no such file" || form_refused "the folder isn't refused" || return 1
	press "$RS" "$FORM" backspace || return 1
	for _ in 1 2 3 4; do press "$RS" "$FORM" backspace || return 1; done
	press "$RS" "$FORM" enter || return 1
	answers Prompt "tidy \"up\" \$HOME" || return 1
	picks Agent 1 || return 1
	picks Mode 1 || return 1
	picks Asks 0 || return 1
	picks Schedule 3 || return 1
	picks Day 4 || return 1
	answers Time 18:05 || return 1
	wait_capture "$FORM" "▸  Add routine" || form_refused "it isn't at its end" || return 1
	press "$RS" "$FORM" enter || return 1
	form_closes "$RS" || return 1
	within 50 has_routine greeting2 || {
		echo "greeting2 isn't there: $("$RP" routine list)" >&2
		return 1
	}
	got=$(routine_get greeting2 'join "|", (map { $v->{$_} } qw(folder session prompt agent mode schedule added_by)), $v->{existing} ? "existing" : "new", $v->{next} ? "on" : "off"')
	[ "$got" = "$HOME|e2e-routines|tidy \"up\" \$HOME|codex|interactive|5 18 * * 5||existing|on" ] ||
		routine_refused greeting2 "it is '$got'" || return 1

	as_user routine ask edit greeting2 --block "$RPANE" || return 1
	wait_form "$RS" || return 1
	wait_capture "$FORM" "EDIT greeting2" || return 1
	row=$(rx capture -b "$FORM" | grep -n "Model" | head -1 | cut -d: -f1)
	click "$RS" "$FORM" 6 "$row" || return 1
	answers Model big || return 1
	wait_capture "$FORM" "▸ Session" || return 1
	press_ctrl "$RS" "$FORM" s || return 1
	form_closes "$RS" || return 1
	within 50 model_is greeting2 big || routine_refused greeting2 "its model isn't big" || return 1

	as_user routine ask delete greeting2 --block "$RPANE" || return 1
	wait_form "$RS" || return 1
	wait_capture "$FORM" "DELETE greeting2?" || return 1
	press "$RS" "$FORM" escape || return 1
	form_closes "$RS" || return 1
	has_routine greeting2 || {
		echo "greeting2 is gone after Esc" >&2
		return 1
	}
	as_user routine ask delete greeting2 --block "$RPANE" || return 1
	wait_form "$RS" || return 1
	wait_capture "$FORM" "DELETE greeting2?" || return 1
	press "$RS" "$FORM" enter || return 1
	within 50 no_routine greeting2 || routine_refused greeting2 "it's still there"
}

chore_is() {
	[ "$(routine_get a-chore '($v->{enabled} ? "on" : "off") . " " . scalar @{ $v->{runs} }')" = "$1" ]
}

# On the Routines page, Space on an agent's new routine asks the user first.
routine_new_steps() {
	"$RP" dashboard --for "$TCLAUDE" || return 1
	within 50 one_dashboard floating || dashboard_refused "no single floating Agent Dashboard" || return 1
	rx block call -b "$DASH" resize '{"columns":120,"rows":45}' >/dev/null || return 1
	press "$T" "$DASH" tab || return 1
	wait_capture "$DASH" "sweep the floor" || dashboard_refused "a-chore is not the first on the Routines page" || return 1

	press "$T" "$DASH" space " " || return 1
	wait_form "$T" || return 1
	wait_capture "$FORM" "claude-1 added it" && wait_capture "$FORM" "sweep the floor" || form_refused "it doesn't show the routine" || return 1
	press "$T" "$FORM" arrow_down || return 1
	press "$T" "$FORM" enter || return 1
	form_closes "$T" || return 1
	press "$T" "$DASH" r r || return 1
	wait_form "$T" || return 1
	wait_capture "$FORM" "RUN a-chore?" || form_refused "it doesn't ask about a run" || return 1
	press "$T" "$FORM" escape || return 1
	form_closes "$T" || return 1
	chore_is "off 0" || routine_refused a-chore "it is not off after a no and Esc" || return 1

	press "$T" "$DASH" space " " || return 1
	wait_form "$T" || return 1
	wait_capture "$FORM" "SWITCH ON a-chore?" || return 1
	press "$T" "$FORM" enter || return 1
	within 50 chore_is "on 0" || routine_refused a-chore "a yes did not switch it on" || return 1
	wait_capture "$DASH" "● on" || dashboard_refused "the page does not show it on"
}

smoke_e2e_routine_new_asks() {
	[ -n "$RPANE" ] || {
		echo "skipped: smoke_e2e_routine_ask did not pass" >&2
		return 1
	}
	out=$(as_claude "$RP routine add a-chore --agent claude --folder $N --schedule '0 7 * * *' -- 'sweep the floor'") || {
		echo "claude-1 can't add a routine: $out" >&2
		return 1
	}
	routine_new_steps
	ok=$?
	close_dashboards
	out=$(as_user routine delete a-chore) || {
		echo "routine delete failed: $out" >&2
		return 1
	}
	return "$ok"
}

# Has the next starts of the routines first and second be 2 days ago, as if
# the Mac had slept since then.
miss_starts() {
	sqlite3 -cmd '.timeout 5000' "$RAPTORPACK_HOME/state/raptorpack.db" \
		"UPDATE routines SET next_at = next_at - 172800 WHERE name IN ('first', 'second')" || return 1
	within 100 missed_is first 2 || routine_refused first "it has not 2 missed starts"
}

missed_is() {
	[ "$(routine_get "$1" '$v->{missed_count}')" = "$2" ]
}

# The daemon asks about missed starts by itself once a Rex app has the session open,
# without taking the focus, and the palette's action asks again after Esc.
smoke_e2e_routine_missed() {
	[ -n "$RPANE" ] || {
		echo "skipped: smoke_e2e_routine_agent did not pass" >&2
		return 1
	}
	(cd "$ROOT" && GOENV=$GO_ENV GOCACHE=$GO_CACHE GOMODCACHE=$GO_MODCACHE GOPATH=$GO_PATH \
		"$GO_BIN" test -c -o "$N/daemon.test" ./internal/daemon) || return 1
	rm -f "$N/standin.ready"
	RAPTORPACK_STANDIN_SERVER=$REX_SERVER RAPTORPACK_STANDIN_SESSION=$T RAPTORPACK_STANDIN_READY=$N/standin.ready \
		"$N/daemon.test" -test.run '^TestStandInApp$' >"$N/standin.out" 2>&1 &
	standin=$!
	routine_missed_steps
	ok=$?
	kill "$standin" 2>/dev/null
	wait "$standin" 2>/dev/null
	return "$ok"
}

routine_missed_steps() {
	within 100 [ -e "$N/standin.ready" ] || {
		cat "$N/standin.out" >&2
		return 1
	}
	if out=$(do_action raptorpack_routines_missed 2>&1); then
		echo "the action passed with nothing missed: $out" >&2
		return 1
	fi
	case $out in
	*"no routine has a missed start"*) ;;
	*)
		echo "with nothing missed the action says: $out" >&2
		return 1
		;;
	esac
	far=$(date -v+12H +%H) # from now, so that none is due meanwhile
	for name in first second; do
		out=$(as_user routine add "$name" --on --agent claude --folder "$N" --session e2e-talk --schedule "0 $far * * *" -- "say hi") || {
			echo "routine add failed: $out" >&2
			return 1
		}
	done
	before=$(argv_lines claude)
	RFRONT=$(in_front)
	focused=$(focused_block "$T")
	miss_starts || return 1
	wait_form "$T" || return 1
	[ "$(focused_block "$T")" = "$focused" ] || form_refused "the float took the focus" || return 1
	wait_capture "$FORM" "first  missed 2 since" && wait_capture "$FORM" "second  missed 2 since" ||
		form_refused "it doesn't show both" || return 1
	press "$T" "$FORM" escape || return 1
	form_closes "$T" || return 1
	sleep 1
	has_blocks "$T" dev.raptorpack.routine 0 && missed_is first 2 && missed_is second 2 && [ "$(argv_lines claude)" = "$before" ] ||
		routine_refused first "Esc changed something, or it asked again" || return 1

	do_action raptorpack_routines_missed || return 1
	wait_form "$T" || return 1
	wait_capture "$FORM" "▸ first" || return 1
	press "$T" "$FORM" enter || return 1
	wait_capture "$FORM" "▸ second" || form_refused "first is still there" || return 1
	press "$T" "$FORM" x x || return 1
	form_closes "$T" || return 1
	routine_ends first "done" "stub answer" || return 1
	within 50 missed_is second 0 || routine_refused second "it was not skipped" || return 1
	argv_grew claude "$before"
	got="$(routine_get first 'join " ", scalar @{ $v->{runs} }, $v->{missed_count}') $(routine_get second 'scalar @{ $v->{runs} }')"
	[ "$got" = "1 0 0" ] || routine_refused second "the runs and missed starts are '$got'" || return 1
	for name in first second; do
		out=$(as_user routine delete "$name") || {
			echo "routine delete failed: $out" >&2
			return 1
		}
	done
}

# Routine greeting starts at $1 with claude's log at $2 lines, and the daemon stops.
due_and_stopped() {
	within_ms $((($1 - $(date +%s) + 15) * 1000)) argv_reached claude $(($2 + 1)) ||
		routine_refused greeting "it did not start within 15 s of its time" || return 1
	routine_is greeting running || routine_refused greeting "its run is not running" || return 1
	"$RP" daemon stop
}

# Due in the next minute: it starts once, with the daemon stopped as soon as
# the agent runs, and the new daemon brings the answer.
smoke_e2e_routine_due() {
	[ -n "$RPANE" ] || {
		echo "skipped: smoke_e2e_routine_agent did not pass" >&2
		return 1
	}
	at=$(($(date +%s) / 60 * 60 + 60))
	[ $((at - $(date +%s))) -gt 15 ] || at=$((at + 60))
	out=$(as_user routine edit greeting --on --schedule "$(date -r "$at" '+%M %H') * * *") || {
		echo "routine edit failed: $out" >&2
		return 1
	}
	[ "$(routine_get greeting '$v->{next}')" = "$at" ] || routine_refused greeting "its next start is not $at" || return 1
	before=$(argv_lines claude)
	runs=$(routine_get greeting 'scalar @{ $v->{runs} }')
	RFRONT=$(in_front)
	OLD=$(daemon_pids)
	# The answer comes once the daemon is stopped.
	: >"$N/claude.hold"
	due_and_stopped "$at" "$before"
	ok=$?
	rm -f "$N/claude.hold"
	[ "$ok" = 0 ] || return 1
	within 100 new_daemon || {
		echo "no new daemon within 10 s" >&2
		return 1
	}
	routine_ends greeting "done" "stub answer" || return 1
	# The daemon looks for starts every 5 s.
	sleep 6
	argv_grew claude "$before"
	got=$(routine_get greeting 'join " ", scalar @{ $v->{runs} }, $v->{runs}[0]{by_hand} ? "by hand" : "by itself", $v->{next}, $v->{missed_count}')
	[ "$got" = "$((runs + 1)) by itself $((at + 86400)) 0" ] || routine_refused greeting "after its start it has '$got'" || return 1
	same_front "the start of greeting" || return 1

	out=$(as_user routine delete greeting)
	! "$RP" routine show greeting >/dev/null 2>&1 || {
		echo "routine delete left greeting: $out" >&2
		return 1
	}
	rx kill "$RS" >/dev/null
}

P1='' P2='' POND=''

# Session $1 has one tiled Crabs strip; POND is its id and PFEED its
# window's snapshot file, without .json.
one_pond() {
	found=$(flavored "$1" dev.raptorpack.pond) || return 1
	case $found in
	*" tiled Crabs") ;;
	*) return 1 ;;
	esac
	[ "$(printf '%s\n' "$found" | grep -c .)" = 1 ] || return 1
	POND=${found%% *}
	window=${found#* }
	PFEED=$(snap_file "${window%% *}")
}

pond_fed() {
	snap_get "$PFEED" 'join "\n", map { $_->{block} } @{ $s->{data}{members} || [] }' | grep -qxF "$1"
}

# Session $1's strip has a snapshot with agent $2, and draws it.
pond_works() {
	within_ms 5000 pond_fed "$2" || {
		echo "$PFEED.json has no member $2 within 5 s: $(cat "$PFEED.json" 2>/dev/null)" >&2
		return 1
	}
	rx block call -b "$POND" resize '{"columns":80,"rows":4}' >/dev/null || return 1
	wait_capture "$POND" "claude" || {
		rx capture -b "$POND" >&2
		return 1
	}
}

pond_toggles() {
	got=$("$RP" pond toggle --block "$1") && [ "$got" = "$2" ] || {
		echo "pond toggle --block $1 printed ${got:-nothing}, not $2" >&2
		return 1
	}
}

pond_steps() {
	"$RP" settings set pond.auto_show true >/dev/null || return 1
	P1=$(new_session e2e-pond) || return 1
	shell=$(focused_block "$P1") || return 1
	agent=$(rx run -s "$P1" -b "$shell" --split=below --focus=false --shell=none -- "$N/bin/claude") || return 1
	within_ms 5000 one_pond "$P1" || {
		echo "no single Crabs strip within 5 s: $(flavored "$P1" dev.raptorpack.pond)" >&2
		return 1
	}
	pond_works "$P1" "$agent" || return 1
	pond_toggles "$agent" hidden || return 1
	within 50 has_blocks "$P1" dev.raptorpack.pond 0 || {
		echo "pond toggle left the strip: $(flavored "$P1" dev.raptorpack.pond)" >&2
		return 1
	}

	"$RP" settings set pond.auto_show false >/dev/null || return 1
	"$RP" settings set sidecar.auto_show false >/dev/null || return 1
	P2=$(new_session e2e-pond-only) || return 1
	shell=$(focused_block "$P2") || return 1
	agent=$(rx run -s "$P2" -b "$shell" --split=below --focus=false --shell=none -- "$N/bin/claude") || return 1
	pond_toggles "$agent" shown || return 1
	one_pond "$P2" || {
		echo "the toggle opened no single Crabs strip: $(flavored "$P2" dev.raptorpack.pond)" >&2
		return 1
	}
	pond_works "$P2" "$agent" || return 1
	has_blocks "$P2" dev.raptorpack.sidecar 0 || {
		echo "a sidecar opened with sidecar.auto_show false" >&2
		return 1
	}
}

# A new tab's strip opens by itself and closes by the toggle, and a toggled
# one is fed without a sidecar. Both settings go back on every path.
smoke_e2e_pond() {
	auto=$("$RP" settings get sidecar.auto_show | sed -n 's/.*"value":\([a-z]*\)}$/\1/p')
	[ -n "$auto" ] || return 1
	pond_steps
	ok=$?
	"$RP" settings set pond.auto_show false >/dev/null || ok=1
	"$RP" settings set sidecar.auto_show "$auto" >/dev/null || ok=1
	for id in $P1 $P2; do
		rx kill "$id" >/dev/null || ok=1
	done
	return "$ok"
}

# The ids of session $1's blocks labelled "Hub: …", one a line, each with
# its label after a tab when $2 is set.
hub_blocks() {
	rx "do" -s "$1" -e "
local r = rex.call('session.view', { session_id = '$1' })
for _, w in ipairs((r.view or r).windows) do
	for _, l in ipairs(w.layers) do
		for _, b in ipairs(l.blocks) do
			if (b.label or ''):sub(1, 5) == 'Hub: ' then print(b.block_id .. ('${2:-}' ~= '' and '\t' .. b.label or '')) end
		end
	end
end"
}

# Session $T has exactly the Hub blocks given, in any order.
hub_blocks_are() {
	[ "$(hub_blocks "$T" | sort | tr '\n' ' ')" = "$(printf '%s\n' "$@" | sort | tr '\n' ' ')" ]
}

no_hub_blocks() {
	[ -z "$(hub_blocks "$T")" ]
}

# Stub $1 has logged at least $2 runs.
argv_reached() {
	[ "$(argv_lines "$1")" -ge "$2" ]
}

# Waits until stub $1 logs a run, then requires exactly one since it had $2.
argv_one_more() {
	within 200 argv_reached "$1" $(($2 + 1)) || {
		echo "$1 logged no run within 20 s" >&2
		return 1
	}
	argv_grew "$1" "$2"
}

# Run $1 runs again in a pane other than $2, with chat name $3, in layer
# state $4.
run_back() {
	run_is "$1" status running && run_is "$1" chat_name "$3" && run_is "$1" layer_state "$4" &&
		block=$(run_field "$1" block_id) && [ -n "$block" ] && [ "$block" != "$2" ]
}

# Partner $1 is docked on the right at 40.
docked_right() {
	run_is "$1" layer_state docked && run_is "$1" dock_side right && run_is "$1" dock_ratio 40
}

# Shows each partner's status and the tab's Hub blocks, then fails.
restore_refused() {
	echo "$1" >&2
	for id in $RP1 $RP2; do
		echo "hub status $id --json: $("$RP" hub status "$id" --json 2>&1)" >&2
	done
	echo "Hub blocks of $T:" >&2
	hub_blocks "$T" labels >&2
	return 1
}

RP1='' RP2=''

# Partners come back after a restart of Rex Server, minimized or docked, and
# Rex's restored shells of their old floats close. Only smoke_e2e_resume comes
# after it: a restart ends the stub agents in the tab's panes.
smoke_e2e_hub_restore() {
	[ -n "$TFEED" ] || {
		echo "skipped: smoke_e2e_talk_tab did not pass" >&2
		return 1
	}
	within 50 no_hub_blocks || restore_refused "the tab still has Hub blocks of ended runs" || return 1
	claudes=$(argv_lines claude)
	started=$(hub_start claude "'partner one'" --mode partner) || return 1
	RP1=$(printf '%s\n' "$started" | sed -n 1p)
	name1=$(printf '%s\n' "$started" | sed -n 2p)
	[ -n "$RP1" ] && [ -n "$name1" ] || restore_refused "hub run gave no id and chat name: $started" || return 1
	argv_one_more claude "$claudes" || return 1
	within 100 run_is "$RP1" layer_state minimized || restore_refused "partner one is not minimized" || return 1
	codexes=$(argv_lines codex)
	started=$(hub_start codex "'partner two'" --mode partner) || return 1
	RP2=$(printf '%s\n' "$started" | sed -n 1p)
	name2=$(printf '%s\n' "$started" | sed -n 2p)
	[ -n "$RP2" ] && [ -n "$name2" ] || restore_refused "hub run gave no id and chat name: $started" || return 1
	argv_one_more codex "$codexes" || return 1
	within 100 run_is "$RP2" status running || restore_refused "partner two is not running" || return 1
	"$RP" hub dock "$RP2" --side right >/dev/null || restore_refused "hub dock failed" || return 1
	within 50 docked_right "$RP2" || restore_refused "partner two is not docked on the right at 40" || return 1
	old1=$(run_field "$RP1" block_id)
	old2=$(run_field "$RP2" block_id)
	has_block "$T" "$old1" && has_block "$T" "$old2" || restore_refused "before the restart, the tab lacks a partner's block" || return 1

	claudes=$(argv_lines claude)
	codexes=$(argv_lines codex)
	restart_server || return 1
	within 200 run_back "$RP1" "$old1" "$name1" minimized || restore_refused "partner one is not back minimized within 20 s" || return 1
	within 200 run_back "$RP2" "$old2" "$name2" docked || restore_refused "partner two is not back docked within 20 s" || return 1
	docked_right "$RP2" || restore_refused "partner two is not docked on the right at 40" || return 1
	argv_one_more claude "$claudes" || return 1
	argv_one_more codex "$codexes" || return 1
	case " $(tail -1 "$N/argv.codex") " in
	*" --no-daemon "*) ;;
	*)
		echo "the reopened codex has no --no-daemon: $(tail -1 "$N/argv.codex")" >&2
		return 1
		;;
	esac
	new1=$(run_field "$RP1" block_id)
	new2=$(run_field "$RP2" block_id)
	within 250 hub_blocks_are "$new1" "$new2" || restore_refused "the tab's Hub blocks are not the two new ones within 25 s" || return 1

	"$RP" hub stop "$RP1" >/dev/null || restore_refused "hub stop failed" || return 1
	within 50 run_is "$RP1" status stopped || restore_refused "partner one did not stop" || return 1
	within 50 hub_blocks_are "$new2" || restore_refused "partner one's float did not close" || return 1
	claudes=$(argv_lines claude)
	codexes=$(argv_lines codex)
	restart_server || return 1
	within 200 run_back "$RP2" "$new2" "$name2" docked || restore_refused "partner two is not back docked within 20 s after the second restart" || return 1
	argv_one_more codex "$codexes" || return 1
	last2=$(run_field "$RP2" block_id)
	within 250 hub_blocks_are "$last2" || restore_refused "the tab has not only partner two's new Hub block within 25 s" || return 1
	run_is "$RP1" status stopped || restore_refused "partner one came back" || return 1
	[ "$(argv_lines claude)" = "$claudes" ] || {
		echo "claude ran again after the second restart: $(tail -1 "$N/argv.claude")" >&2
		return 1
	}
}

R='' RSHELL='' RCLAUDE='' RLESS=''

# Types into pane $1 until its shell has written what it is to
# $N/resume-path.out.
restored_shell_says() {
	[ -f "$N/resume-path.out" ] && return
	rx send -b "$1" --submit '{ echo "$0"; echo "HOME=$HOME"; echo "PATH=$PATH"; command -v claude; }'" >'$N/resume-path.tmp'; mv '$N/resume-path.tmp' '$N/resume-path.out'" >/dev/null
	sleep 0.5
	[ -f "$N/resume-path.out" ]
}

# The precondition of all typing: a shell Rex restores is a login shell with
# the test HOME and the fixed PATH, where claude is the stub. Fails the run at
# once if not, as the resumed command would run the user's claude. $1 is its pane.
restored_shell_is_safe() {
	rm -f "$N/resume-path.out"
	within_ms 15000 restored_shell_says "$1"
	got=$(cat "$N/resume-path.out" 2>/dev/null)
	want=$(printf '%s\nHOME=%s\nPATH=%s\n%s' -zsh "$HOME" "$PATH" "$N/bin/claude")
	[ "$got" = "$want" ] || {
		printf 'guard: a restored shell sees\n%s\nnot\n%s\n' "${got:-nothing}" "$want" >&2
		exit 1
	}
}

# Prints "cwd command" of pane $2 in record $1, a path without .json.
recorded() {
	snap_get "$1" 'my ($p) = grep { $_->{block_id} eq "'"$2"'" } @{ $s->{panes} || [] }; $p ? "$p->{cwd} $p->{command}" : ""'
}

# The current record has the stub claude with a session, in $N/rwork, and less.
resume_recorded() {
	case $(recorded "$RESUME" "$RCLAUDE") in
	"$N/rwork claude --resume e2e-"*) ;;
	*) return 1 ;;
	esac
	case $(recorded "$RESUME" "$RLESS") in
	*" less $N/resume.txt") ;;
	*) return 1 ;;
	esac
}

# The claude stub's runs that resume session $1.
resumes_of() {
	grep -c -- " --resume $1\$" "$N/argv.claude"
}

resumed() {
	[ "$(resumes_of "$1")" -gt 0 ]
}

rex_instance() {
	rx server status --json | sed -n 's/.*"instance_id": *"\([^"]*\)".*/\1/p'
}

no_records() {
	[ ! -e "$RESUME.json" ] && [ ! -e "$RESUME.prev.json" ]
}

# Shows the records, the typing's log and both panes, then fails.
resume_refused() {
	echo "$1" >&2
	for file in "$RESUME.json" "$RESUME.prev.json" "$RAPTORPACK_HOME/state/resume.done" "$N/argv.claude"; do
		echo "--- $file" >&2
		cat "$file" >&2
	done
	grep "raptorpack: resume" "$N/server.log" >&2
	for block in $RCLAUDE $RLESS; do
		echo "--- $block" >&2
		rx capture -b "$block" >&2
	done
	return 1
}

resume_steps() {
	mkdir -p "$N/rwork" && echo "before the restart" >"$N/resume.txt" || return 1
	"$RP" settings set resume.enabled true >/dev/null || return 1
	RCLAUDE=$(rx run -s "$R" -b "$RSHELL" --split=below --focus=false --cwd "$N/rwork" -- "$N/bin/claude") || return 1
	RLESS=$(rx run -s "$R" -b "$RSHELL" --split=below --focus=false -- less "$N/resume.txt") || return 1
	within_ms 15000 resume_recorded || resume_refused "no claude --resume and less in resume.json within 15 s" || return 1
	claude=$(recorded "$RESUME" "$RCLAUDE")
	less=$(recorded "$RESUME" "$RLESS")
	id=${claude##* }
	old=$(rex_instance)

	# Rex may bring back the pane's old text: only a new less shows this.
	echo "after the restart" >"$N/resume.new" && mv "$N/resume.new" "$N/resume.txt" || return 1
	restart_server || return 1
	within_ms 25000 resumed "$id" || resume_refused "no claude --resume $id within 25 s" || return 1
	hub_path_fixed
	within 50 shows "$RLESS" "after the restart" || resume_refused "less is not back" || return 1
	# The stub's session has its folder: $N/app unless it ran in $N/rwork.
	within_ms 10000 resume_recorded || resume_refused "the new record lacks claude in $N/rwork or less" || return 1
	[ "$(resumes_of "$id")" = 1 ] || resume_refused "claude --resume $id ran $(resumes_of "$id") times" || return 1
	[ "$(snap_get "$RESUME.prev" '$s->{instance}')" = "$old" ] &&
		[ "$(recorded "$RESUME.prev" "$RCLAUDE")" = "$claude" ] &&
		[ "$(recorded "$RESUME.prev" "$RLESS")" = "$less" ] || resume_refused "resume.prev.json is not the old record" || return 1
	new=$(rex_instance)
	[ -n "$new" ] && [ "$new" != "$old" ] && [ "$(cat "$RAPTORPACK_HOME/state/resume.done")" = "$new" ] ||
		resume_refused "resume.done does not name the new instance $new" || return 1

	"$RP" settings set resume.enabled false >/dev/null || return 1
	within 50 no_records || resume_refused "a record is still there with resume off" || return 1
	claudes=$(argv_lines claude)
	restart_server || return 1
	sleep 20
	[ "$(argv_lines claude)" = "$claudes" ] || resume_refused "claude ran after a restart with resume off" || return 1
	no_records || resume_refused "a record came back with resume off"
}

# A claude and a less come back after a restart of Rex Server, and don't with
# resume off. The first restart, still with resume off, is for the
# precondition. Rex restores a pane made with --shell=none as a plain shell,
# not a login one, so none is used here. Resume goes back off on every path.
smoke_e2e_resume() {
	RESUME=$RAPTORPACK_HOME/state/resume
	R=$(rx new e2e-resume) || return 1
	RSHELL=$(focused_block "$R") || return 1
	# Made as resume_steps makes the pane that claude is typed into.
	ran=$(rx run -s "$R" -b "$RSHELL" --split=below --focus=false --cwd "$N" -- /bin/sleep 1000) || return 1
	restart_server || return 1
	restored_shell_is_safe "$RSHELL"
	restored_shell_is_safe "$ran"
	resume_steps
	ok=$?
	"$RP" settings set resume.enabled false >/dev/null || ok=1
	rx kill "$R" >/dev/null || ok=1
	return "$ok"
}

U=''

# Prints the sidecars, ponds and Dashboards of every session.
our_blocks() {
	ids=$(rx "do" -s "$U" -e "for _, s in ipairs(rex.call('session.list').sessions) do print(s.session_id) end") && [ -n "$ids" ] || {
		echo "no session list"
		return
	}
	for id in $ids; do
		for flavor in sidecar pond dashboard; do
			flavored "$id" "dev.raptorpack.$flavor"
		done
	done
}

no_blocks_of_ours() {
	[ -z "$(our_blocks)" ]
}

# `uninstall` closes our blocks before it stops the daemon, so none of them
# starts a new one. The last smoke, as no daemon is left.
smoke_e2e_uninstall() {
	"$RP" settings set pond.auto_show true >/dev/null || return 1
	U=$(new_session e2e-uninstall) || return 1
	shell=$(focused_block "$U") || return 1
	agent=$(rx run -s "$U" -b "$shell" --split=below --focus=false --shell=none -- "$N/bin/claude") || return 1
	wait_blocks "$U" dev.raptorpack.pond 1 || return 1
	"$RP" dashboard --for "$agent" || return 1
	for flavor in sidecar dashboard; do
		wait_blocks "$U" "dev.raptorpack.$flavor" 1 || return 1
	done
	"$RP" uninstall --yes </dev/null >"$N/uninstall.out" 2>&1 || {
		cat "$N/uninstall.out" >&2
		return 1
	}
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
}

no_real_agents
make_repo || exit 1
# No pond splits in the stage 2 to 4 layouts, and no typing on
# smoke_e2e_hub_restore's restart; the pond and resume smokes turn them on.
"$RP" settings set pond.auto_show false >/dev/null || exit 1
"$RP" settings set resume.enabled false >/dev/null || exit 1
for key in pond.auto_show resume.enabled; do
	[ "$("$RP" settings get "$key")" = "{\"key\":\"$key\",\"value\":false}" ] || {
		echo "$key is not off in the test config: $("$RP" settings get "$key")" >&2
		exit 1
	}
done
start_server || exit 1
check guard_catches_real_agents
check daemon_pids_finds_second_path
no_real_agents
smoke_e2e_hub_path || exit 1
echo "ok   smoke_e2e_hub_path"
guarded smoke_e2e_sidecar
guarded smoke_e2e_reconnect
guarded smoke_e2e_boxes
guarded smoke_e2e_select
guarded smoke_e2e_settings
guarded smoke_e2e_changes
guarded smoke_e2e_tasks
guarded smoke_e2e_prompts
guarded smoke_e2e_talk_tab
guarded smoke_e2e_doorbell
guarded smoke_e2e_talk_verbs
guarded smoke_e2e_claude_waiter
guarded smoke_e2e_codex_queue
guarded smoke_e2e_held_user
guarded timing_e2e_talk
guarded smoke_e2e_hub_oneshot
guarded smoke_e2e_hub_codex
guarded smoke_e2e_hub_result
guarded smoke_e2e_hub_toggle_stop
guarded smoke_e2e_rex_do_hub
guarded timing_e2e_hub
guarded smoke_e2e_dashboard
guarded smoke_e2e_dashboard_message
guarded timing_e2e_dashboard
guarded smoke_e2e_question_answer
guarded smoke_e2e_question_terminal
guarded smoke_e2e_question_restart
guarded smoke_e2e_autopilot_answers
guarded smoke_e2e_autopilot_float
guarded smoke_e2e_routine_agent
guarded smoke_e2e_routine_oneshot
guarded smoke_e2e_routine_open
guarded smoke_e2e_routine_page
guarded smoke_e2e_routine_existing
guarded smoke_e2e_routine_new
guarded smoke_e2e_routine_failed
guarded smoke_e2e_routine_ask
guarded smoke_e2e_routine_new_asks
guarded smoke_e2e_routine_missed
guarded smoke_e2e_routine_due
guarded smoke_e2e_pond
guarded smoke_e2e_hub_restore
guarded smoke_e2e_resume
guarded smoke_e2e_uninstall
summary
