#!/bin/sh
# Tests for hooks/match.sh with a fixture HOME, project and plugin cache.
set -u

SCRIPT="$(cd "$(dirname "$0")" && pwd)/hooks/match.sh"
T=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$T"' EXIT
FAILED=0

skill() { # <skills dir> <dir name> <name> <description> [body]
	mkdir -p "$1/$2"
	printf -- '---\nname: %s\ndescription: %s\n---\n\n%s\n' "$3" "$4" "${5:-}" >"$1/$2/SKILL.md"
}

export HOME="$T/home" CLAUDE_PROJECT_DIR="$T/project" CLAUDE_PLUGIN_DATA="$T/data"
unset CLAUDE_PLUGIN_OPTION_THRESHOLD
CACHE="$HOME/.claude/plugins/cache/market/tools"

skill "$HOME/.claude/skills" deploy deploy "Deploy the docker container to the staging cluster"
skill "$HOME/.claude/skills" build build "Build docker container images for staging"
skill "$HOME/.claude/skills" notes notes "Write meeting notes" "Kubernetes helm charts rollout"
skill "$CLAUDE_PROJECT_DIR/.claude/skills" db-migrate db-migrate "Run database migrations against the staging cluster"
skill "$CACHE/1.0.0/skills" old old-tool "Rotate secrets in the vault cluster"
skill "$CACHE/2.0.0/skills" lint lint "Lint shell scripts for the docker container"
skill "$T/elsewhere/tools/skills" other other-project "Docker container staging cluster"
skill "$T/projtools/skills" scan scan "Scan terraform modules for drift"
skill "$HOME/.claude/skills" stops stops "would should could about after before"
mkdir -p "$HOME/.claude/skills/folded" "$HOME/.claude/skills/unnamed" "$HOME/.claude/skills/plain"
printf -- '---\nname: "folded-skill"\ndescription: >\n  Summarize quarterly\n  invoice ledgers\n---\n' >"$HOME/.claude/skills/folded/SKILL.md"
printf -- '---\ndescription: Compress archive tarballs\n---\n' >"$HOME/.claude/skills/unnamed/SKILL.md"
printf -- '# Plain\n\nTranslate subtitle captions\n' >"$HOME/.claude/skills/plain/SKILL.md"
cat >"$HOME/.claude/plugins/installed_plugins.json" <<EOF
{"version": 2, "plugins": {
  "tools@market": [{"scope": "user", "installPath": "$CACHE/2.0.0", "version": "2.0.0"}],
  "other@market": [{"scope": "project", "projectPath": "$T/elsewhere", "installPath": "$T/elsewhere/tools"}],
  "proj@market": [{"scope": "project", "projectPath": "$T/project", "installPath": "$T/projtools"}]
}}
EOF

run() { # <session> <prompt>
	/usr/bin/jq -cn --arg s "$1" --arg p "$2" --arg c "$T/project" \
		'{prompt: $p, session_id: $s, cwd: $c, hook_event_name: "UserPromptSubmit"}' | sh "$SCRIPT" ||
		echo "exit=$?"
}

check() { # <name> <expected output> <actual output>
	if [ "$3" = "$2" ]; then
		echo "ok - $1"
	else
		echo "FAIL - $1"
		echo "    expected: $2"
		echo "    actual:   $3"
		FAILED=1
	fi
}

ctx() { # expected output for the given skill list
	printf '{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"Skills that match this prompt: %s."}}' "$1"
}

check "match" "$(ctx deploy)" "$(run s1 'Please deploy to the docker host')"
check "no match prints nothing" "" "$(run s1 'Rename this variable please')"
check "single shared word is below the default threshold" "" "$(run s1 'Deploy it now')"
check "threshold 1" "$(ctx deploy)" "$(CLAUDE_PLUGIN_OPTION_THRESHOLD=1 run s1 'Deploy it now')"
check "threshold 3" "" "$(CLAUDE_PLUGIN_OPTION_THRESHOLD=3 run s1 'deploy the docker image')"
check "top 3 by score, ties by name" "$(ctx 'deploy, tools:lint, build')" \
	"$(run s1 'deploy the docker container to the staging cluster, then lint scripts and run migrations')"
check "plugin skills use plugin:name" "$(ctx tools:lint)" "$(run s1 'lint my shell scripts')"
check "only the installed plugin version is indexed" "" "$(run s1 'rotate secrets in vault')"
check "plugins of other projects are skipped" "" "$(run s1 'Docker container staging cluster' | grep other)"
check "body words do not match" "" "$(run s1 'kubernetes helm rollout charts')"
check "project skills are indexed" "$(ctx db-migrate)" "$(run s1 'run database migrations')"
check "plugins of this project use plugin:name" "$(ctx proj:scan)" "$(run s1 'scan terraform drift')"
check "folded description and quoted name" "$(ctx folded-skill)" "$(run s1 'summarize the invoice ledgers')"
check "missing name falls back to the dir name" "$(ctx unnamed)" "$(run s1 'compress tarballs')"
check "a file without frontmatter matches no body words" "" "$(run s1 'translate subtitle captions')"
check "stop words never match" "" "$(CLAUDE_PLUGIN_OPTION_THRESHOLD=1 run s1 'zebra would should could about after')"

skill "$HOME/.claude/skills" fresh fresh "Bake sourdough bread loaves"
check "index is reused within a session" "" "$(run s1 'bake sourdough bread')"
check "a new session rebuilds the index" "$(ctx fresh)" "$(run s2 'bake sourdough bread')"

touch -t 202001010000 "$CLAUDE_PLUGIN_DATA/index-s1.tsv"
touch "$CLAUDE_PLUGIN_DATA/index-s2.tsv"
run s3 'anything at all' >/dev/null
check "old index files are removed" "s2 s3" \
	"$(for f in "$CLAUDE_PLUGIN_DATA"/index-*.tsv; do f=${f##*/index-}; printf '%s ' "${f%.tsv}"; done | sed 's/ $//')"

check "bad input prints nothing" "" "$(printf 'not json' | sh "$SCRIPT"; echo "exit=$?" | grep -v 'exit=0')"
check "bad session id prints nothing" "" "$(run '../x' 'deploy the docker host')"
check "missing data dir setting prints nothing" "" "$(CLAUDE_PLUGIN_DATA='' run s4 'deploy the docker host')"

for th in 0 abc; do
	check "threshold $th falls back to 2" "" "$(CLAUDE_PLUGIN_OPTION_THRESHOLD=$th run s1 'Deploy it now')"
	check "threshold $th still matches two words" "$(ctx deploy)" \
		"$(CLAUDE_PLUGIN_OPTION_THRESHOLD=$th run s1 'Please deploy to the docker host')"
done

check "without CLAUDE_PROJECT_DIR the prompt's cwd is the project" "$(ctx db-migrate)" \
	"$(unset CLAUDE_PROJECT_DIR; run s5 'run database migrations')"

mv "$HOME/.claude/plugins/installed_plugins.json" "$T/plugins.json"
check "without installed_plugins.json user skills still match" "$(ctx deploy)" "$(run s6 'Please deploy to the docker host')"
check "without installed_plugins.json no plugin skill matches" "" "$(run s6 'lint my shell scripts')"
mv "$T/plugins.json" "$HOME/.claude/plugins/installed_plugins.json"

exit $FAILED
