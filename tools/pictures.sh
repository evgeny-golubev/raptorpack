#!/bin/sh
# Draws the README's pictures from testdata/pictures: Rex blocks on a
# throwaway Rex Server, never the user's, captured as HTML and photographed
# with headless Chromium. See docs/raptorpack/developing.md, Pictures.
#
# Usage: pictures.sh FOLDER
[ -n "${1:-}" ] || {
	echo "usage: make pictures OUT=<folder>" >&2
	exit 1
}
mkdir -p "$1" && OUT=$(cd "$1" && pwd) || exit 1

# Found before testlib.sh changes HOME and PATH.
if [ -z "${CHROMIUM:-}" ]; then
	for CHROMIUM in "$HOME"/Library/Caches/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-*/chrome-headless-shell; do :; done
fi
PILLOW=$(/usr/bin/python3 -c 'import os, PIL; print(os.path.dirname(os.path.dirname(PIL.__file__)))' 2>/dev/null)
missing=
[ -x "$CHROMIUM" ] || missing="Chromium (npx playwright install chromium-headless-shell, or set CHROMIUM)"
[ -n "$PILLOW" ] || missing="${missing:+$missing and }Pillow (/usr/bin/python3 -m pip install --user pillow)"
[ -z "$missing" ] || {
	echo "pictures: missing $missing" >&2
	exit 1
}

# shellcheck source=tools/testlib.sh
. "$(dirname "$0")/testlib.sh"
require_rex_1_1

DATA=$ROOT/testdata/pictures
# A stub in place of the real binary: `tasks` verbs print the made-up
# Reminders, and nothing asks Apple or Google.
cat >"$N/bin/raptorpack" <<STUB
#!/bin/sh
[ "\$1" != tasks ] || cat "$DATA/reminders.json"
STUB
chmod +x "$N/bin/raptorpack"
SNAP=$RAPTORPACK_HOME/state/snap
mkdir -p "$SNAP"
echo "$N/bin/raptorpack" >"$SNAP/bin"
# 2026-12-23 14:32 UTC, the "now" of testdata/pictures.
CLOCK=1798036320
export RAPTORPACK_TEST_CLOCK=$CLOCK
# The pond's animation step in its picture: every crab shows its outfit then.
TICK=12

fail() {
	echo "pictures: $*" >&2
	exit 1
}

# Writes fixture $1 as snapshot file $2, as the daemon does. The Dashboard
# shortens folders under the server's HOME.
feed() {
	now=$(now_ms)
	sed -e "s/\"seq\":0,\"heartbeat\":0/\"seq\":$now,\"heartbeat\":$now/" -e "s|\"folder\": \"/src/|\"folder\": \"$HOME/src/|" \
		"$DATA/$1.json" >"$2.json.tmp" &&
		mv "$2.json.tmp" "$2.json" &&
		printf '%s %s\n' "$now" "$now" >"$2.seq.tmp" &&
		mv "$2.seq.tmp" "$2.seq"
}

# Feeds fixture $1 to file $2 and captures block $3 as $N/$5.html, if it
# shows the text $4.
shows_fed() {
	feed "$1" "$2" || return 1
	sleep 0.3
	screen=$(rx capture -b "$3")
	case $screen in
	*reconnecting*) return 1 ;;
	*"$4"*) ;;
	*) return 1 ;;
	esac
	rx capture -b "$3" --format=html >"$N/$5.html"
}

# Captures block $3, drawn from fixture $1 in file $2, as shows_fed does,
# waiting for the text.
capture() {
	within 50 shows_fed "$@" || {
		rx capture -b "$3" >&2
		fail "no '$4' in the picture $5"
	}
}

resize() {
	rx block call -b "$1" resize "{\"columns\":$2,\"rows\":$3}" >/dev/null || exit 1
}

# Photographs the captures after $1 side by side as $OUT/$1.png, at 2x.
photograph() {
	name=$1
	shift
	pages=
	for page; do pages="$pages $N/$page.html"; done
	# shellcheck disable=SC2086 # a list of paths without spaces
	python3 "$ROOT/tools/pictures.py" page $pages >"$N/page.html" || fail "pictures.py failed for $name"
	"$CHROMIUM" --headless --hide-scrollbars --force-device-scale-factor=2 --window-size=1800,1600 \
		--user-data-dir="$N/chromium" --use-mock-keychain --disable-background-networking --disable-breakpad \
		--host-resolver-rules="MAP * ~NOTFOUND" --screenshot="$N/$name.png" "file://$N/page.html" 2>"$N/chromium.log" || {
		cat "$N/chromium.log" >&2
		fail "Chromium did not draw $name"
	}
	PYTHONPATH=$PILLOW python3 -B "$ROOT/tools/crop.py" "$N/$name.png" "$OUT/$name.png" || fail "crop.py failed for $name"
	echo "$OUT/$name.png"
}

no_real_agents
start_server || exit 1
S=$(new_session pictures) || exit 1
shell=$(focused_block "$S") || exit 1

SIDE=$(open_sidecar "$S" "$shell") || exit 1
resize "$SIDE" 54 90
knows_window() {
	window=$(sidecar_state "$SIDE" window) && [ -n "$window" ]
}
within 100 knows_window || fail "the sidecar found no window"
FEED=$SNAP/$(printf '%s' "$window" | sed 's/[^A-Za-z0-9._-]/_/g')

capture sidecar "$FEED" "$SIDE" "LOG" session
press "$S" "$SIDE" tab
press "$S" "$SIDE" arrow_right
press "$S" "$SIDE" arrow_right
for _ in 1 2 3 4; do press "$S" "$SIDE" arrow_down; done
capture sidecar "$FEED" "$SIDE" "#128" changes
photograph sidecar session changes

press "$S" "$SIDE" tab
capture sidecar "$FEED" "$SIDE" "Coming up" reminders
photograph reminders reminders

DASH=$(open_block "$S" "$shell" dev.raptorpack.dashboard) || exit 1
resize "$DASH" 140 43
capture dashboard "$SNAP/dashboard" "$DASH" "LAST ACTIVITY" dashboard
photograph dashboard dashboard

# The pond at step TICK, as pond_draw.lua draws it.
# There Rex finds its modules.
cat >"$HOME/.config/rex/tick.lua" <<LUA
local f = assert(io.open("$DATA/pond.json"))
local data = rex.json.decode(f:read("*a")).data
f:close()
local draw = require("extensions.raptorpack.pond_draw").draw
local out = {}
for y, row in ipairs((draw(data, 150, 4, $TICK, $CLOCK))) do
	local cells = {}
	for _, s in ipairs(row) do
		local style = s[2] or {}
		for ch in s[1]:gmatch("[%z\1-\127\194-\244][\128-\191]*") do
			cells[#cells + 1] = ch == " " and ch or table.concat({ ch, (style.fg or "-"):lower(), (style.bg or "-"):lower() }, " ")
		end
	end
	out[y] = table.concat(cells, "\t")
end
print(table.concat(out, "\n"))
LUA
rx "do" -s "$S" "$HOME/.config/rex/tick.lua" >"$N/tick.cells" || fail "pond_draw.lua drew no step"
POND=$(open_block "$S" "$shell" dev.raptorpack.pond) || exit 1
resize "$POND" 150 4

at_tick() {
	feed pond "$FEED" || return 1
	rx capture -b "$POND" --format=html >"$N/pond.html" &&
		python3 "$ROOT/tools/pictures.py" same "$N/pond.html" "$N/tick.cells"
}
# The steps repeat within a minute.
within 400 at_tick || fail "the pond never showed step $TICK"
photograph pond pond
no_real_agents
