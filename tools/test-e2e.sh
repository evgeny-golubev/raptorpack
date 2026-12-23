#!/bin/sh
# shellcheck disable=SC2329,SC2016 # the checks run through check; snap_get takes Perl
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

# The claude stub first writes its session file and the sample transcript
# (with its subagent and plan) under the test HOME and $N/app, or $N/repo when
# started there. The sample's times move to a minute ago and its /src/app to
# that folder: the daemon shows a plan only for 10 minutes after its last step.
{
	printf '#!/bin/bash\nsrc='%s' home='%s' cwd='%s' repo='%s'\n' "$ROOT/testdata/snap/src/claude" "$HOME" "$N/app" "$N/repo"
	cat <<'EOF'
[ "$(pwd -P)" = "$(cd "$repo" 2>/dev/null && pwd -P)" ] && cwd=$repo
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
	if where=$(command -v gh); then
		echo "guard: gh is $where on the test PATH" >&2
		exit 1
	fi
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
	printf '%s\n' "$SNAP/$(printf '%s' "$window" | sed 's/[^A-Za-z0-9._-]/_/g')"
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
	{"id": "t2", "title": "Pay the rent", "due": "$today", "status": "needsAction"}]}],
 "default": "L1"}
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

no_real_agents
make_repo || exit 1
start_server || exit 1
check guard_catches_real_agents
guarded smoke_e2e_sidecar
guarded smoke_e2e_reconnect
guarded smoke_e2e_boxes
guarded smoke_e2e_select
guarded smoke_e2e_settings
guarded smoke_e2e_changes
guarded smoke_e2e_tasks
summary
