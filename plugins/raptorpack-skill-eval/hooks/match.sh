#!/bin/sh
# UserPromptSubmit hook: names skills whose name and description share words
# with the prompt. Any failure exits 0 with no output so the prompt is never blocked.
# shellcheck disable=SC2016
set -u

JQ=/usr/bin/jq
[ -x "$JQ" ] || JQ=$(command -v jq) || exit 0
DATA=${CLAUDE_PLUGIN_DATA:-}
[ -n "$DATA" ] || exit 0

STOP="the and for with this that when from into your what have use using are was were will would should could can not but all any each also only just than then them they their there here these those about after before over under some more most such very been being does done make made want need like onto out our you how why who which where while its please help"

# words(s): distinct words of length >= 4 in s, minus stop words, space separated.
WORDS_FN='
function words(s,   w, m, i, seen, out) {
	if (!stopped) { m = split(stop, w, " "); for (i = 1; i <= m; i++) skip[w[i]] = 1; stopped = 1 }
	s = tolower(s)
	gsub(/[^a-z0-9]+/, " ", s)
	m = split(s, w, " ")
	out = ""
	for (i = 1; i <= m; i++)
		if (length(w[i]) >= 4 && !(w[i] in skip) && !(w[i] in seen)) { seen[w[i]] = 1; out = out " " w[i] }
	return substr(out, 2)
}'

# Reads SKILL.md files and prints "prefix+name<TAB>words of name and description".
# Only the frontmatter is read, so body text never matches.
INDEX_AWK=$WORDS_FN'
function flush() {
	if (dir == "") return
	gsub(/^["'\'' ]+|["'\'' ]+$/, "", name)
	if (name == "") name = dir
	print prefix name "\t" words(name " " desc)
	dir = ""
}
FNR == 1 {
	flush()
	dir = FILENAME; sub(/\/SKILL\.md$/, "", dir); sub(/.*\//, "", dir)
	name = ""; desc = ""; key = ""
	state = ($0 ~ /^---[ \t\r]*$/) ? 1 : 2
	next
}
state != 1 { next }
/^---[ \t\r]*$/ { state = 2; next }
/^[A-Za-z_-]+:/ {
	key = $0; sub(/:.*/, "", key)
	val = $0; sub(/^[^:]*:[ \t]*/, "", val)
	if (key == "name") name = val
	if (key == "description") desc = val
	next
}
/^[ \t]/ && key == "description" { desc = desc " " $0 }
END { flush() }'

index_dir() { # <skills dir> <name prefix>
	src=$1 prefix=$2
	set --
	for f in "$src"/*/SKILL.md; do
		[ -f "$f" ] && set -- "$@" "$f"
	done
	[ $# -eq 0 ] || awk -v prefix="$prefix" -v stop="$STOP" "$INDEX_AWK" "$@"
}

build_index() {
	index_dir "$HOME/.claude/skills" ""
	[ -z "$PROJECT" ] || index_dir "$PROJECT/.claude/skills" ""
	plugins="$HOME/.claude/plugins/installed_plugins.json"
	[ -f "$plugins" ] || return 0
	"$JQ" -r --arg p "$PROJECT" '
		.plugins // {} | to_entries[] | (.key | split("@")[0]) as $name
		| .value[]? | select(.scope == "user" or ($p != "" and .projectPath == $p))
		| "\($name)\t\(.installPath)"' "$plugins" |
		while IFS='	' read -r name path; do
			index_dir "$path/skills" "$name:"
		done
}

input=$(cat) || exit 0
sid=$(printf '%s' "$input" | "$JQ" -r '.session_id // empty' 2>/dev/null) || exit 0
case $sid in '' | *[!A-Za-z0-9_-]*) exit 0 ;; esac
PROJECT=${CLAUDE_PROJECT_DIR:-$(printf '%s' "$input" | "$JQ" -r '.cwd // empty' 2>/dev/null)}

INDEX="$DATA/index-$sid.tsv"
if [ ! -f "$INDEX" ]; then
	mkdir -p "$DATA" 2>/dev/null || exit 0
	find "$DATA" -name 'index-*.tsv' -type f -mmin +4320 -exec rm -f {} + 2>/dev/null
	tmp="$INDEX.$$"
	if build_index >"$tmp" 2>/dev/null; then
		mv -f "$tmp" "$INDEX" 2>/dev/null || { rm -f "$tmp"; exit 0; }
	else
		rm -f "$tmp"
		exit 0
	fi
fi

matches=$(printf '%s' "$input" | "$JQ" -r '.prompt // empty' 2>/dev/null | awk -F '	' \
	-v stop="$STOP" -v th="${CLAUDE_PLUGIN_OPTION_THRESHOLD:-2}" -v index_file="$INDEX" "$WORDS_FN"'
{ text = text " " $0 }
END {
	th += 0; if (th < 1) th = 2
	n = split(words(text), p, " ")
	if (n == 0) exit
	while ((getline line < index_file) > 0) {
		t = index(line, "\t"); if (t < 2) continue
		name = substr(line, 1, t - 1)
		if (name in done) continue
		done[name] = 1
		split("", have); m = split(substr(line, t + 1), w, " ")
		for (i = 1; i <= m; i++) have[w[i]] = 1
		score = 0
		for (i = 1; i <= n; i++) if (p[i] in have) score++
		if (score >= th) print score "\t" name
	}
}' 2>/dev/null | sort -t '	' -k1,1nr -k2,2 | head -n 3 | cut -f 2) || exit 0
[ -n "$matches" ] || exit 0

"$JQ" -cn --arg m "$matches" '{hookSpecificOutput: {hookEventName: "UserPromptSubmit",
	additionalContext: "Skills that match this prompt: \($m | split("\n") | join(", "))."}}' 2>/dev/null
exit 0
