#!/bin/sh
# Builds the release and its Homebrew cask from the last commit, in a clone
# under /tmp, and checks them. Publishes nothing.
set -u

for tool in goreleaser ruby; do
	command -v "$tool" >/dev/null || {
		echo "skipped: $tool isn't installed"
		exit 0
	}
done

ROOT=$(cd "$(dirname "$0")/.." && pwd)
N=$(mktemp -d /tmp/raptorpack-release.XXXXXX) || exit 1
trap 'rm -rf "$N"' EXIT
trap 'exit 130' INT TERM

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

unset GITHUB_TOKEN GH_TOKEN
# git would follow these to the caller's repository.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY
unset RAPTORPACK_HOME

GOPATH=$(go env GOPATH) || fail "go doesn't run"
GOCACHE=$(go env GOCACHE)
GOMODCACHE=$(go env GOMODCACHE)
export GOPATH GOCACHE GOMODCACHE
# Only what the build needs: brew and gh, in the same folder, stay out of reach.
mkdir "$N/bin" "$N/home" "$N/out" || exit 1
for tool in goreleaser go git ruby; do
	ln -s "$(command -v "$tool")" "$N/bin/$tool" || exit 1
done
export PATH="$N/bin:/usr/bin:/bin" HOME="$N/home"
for tool in brew gh; do
	! command -v "$tool" >/dev/null || fail "$tool is on the test's PATH"
done

git clone -q --local "$ROOT" "$N/src" || fail "git clone"
cd "$N/src" || exit 1
echo "checking commit $(git rev-parse --short HEAD); uncommitted changes aren't in it"
goreleaser release --snapshot --clean >"$N/log" 2>&1 || {
	cat "$N/log" >&2
	fail "goreleaser"
}

DIST=$N/src/dist
CASK=$DIST/homebrew/Casks/raptorpack.rb
VERSION=$(ruby -rjson -e 'puts JSON.parse(File.read(ARGV[0])).fetch("version")' "$DIST/metadata.json") ||
	fail "no version in metadata.json"

# cask_value <cask> <on_arm|on_intel> <sha256|url>
cask_value() {
	sed -n "/^ *$2 do/,/^ *end/s/^ *$3 \"\(.*\)\".*/\1/p" "$1"
}

check_cask() {
	ruby -c "$1" >/dev/null || {
		echo "the cask isn't valid Ruby"
		return 1
	}
	grep -qF "version \"$VERSION\"" "$1" || {
		echo "the cask's version isn't $VERSION"
		return 1
	}
	for pair in on_arm:arm64 on_intel:amd64; do
		archive=raptorpack_${VERSION}_darwin_${pair#*:}.tar.gz
		url=$(cask_value "$1" "${pair%:*}" url | sed "s/#{version}/$VERSION/g")
		[ "${url##*/}" = "$archive" ] && [ -f "$DIST/$archive" ] || {
			echo "${pair%:*}: the URL '$url' doesn't end in a built $archive"
			return 1
		}
		sum=$(cask_value "$1" "${pair%:*}" sha256)
		[ "$sum" = "$(shasum -a 256 "$DIST/$archive" | cut -d' ' -f1)" ] || {
			echo "${pair%:*}: the sha256 isn't the one of $archive"
			return 1
		}
		grep -qxF "$sum  $archive" "$DIST/checksums.txt" || {
			echo "${pair%:*}: the sha256 isn't the one in checksums.txt"
			return 1
		}
	done
	grep -qF 'run "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "{{staged_path}}/raptorpack"]' "$1" || {
		echo "the step that removes the quarantine mark is missing"
		return 1
	}
}

# The check itself first: it must see one changed digit in either sum.
for on in on_arm on_intel; do
	sum=$(cask_value "$CASK" "$on" sha256)
	case $sum in
	0*) changed=1${sum#?} ;;
	?*) changed=0${sum#?} ;;
	*) fail "no sha256 for $on in the cask" ;;
	esac
	sed "s/$sum/$changed/" "$CASK" >"$N/changed.rb"
	if said=$(check_cask "$N/changed.rb"); then
		fail "a cask with a wrong sha256 for $on passes the check"
	fi
	[ "${said#"$on: the sha256"}" != "$said" ] || fail "a wrong sha256 for $on gives: $said"
done
echo "ok   a cask with a changed sum is refused"

said=$(check_cask "$CASK") || fail "$said"
echo "ok   the cask"

case $(uname -m) in
arm64) arch=arm64 ;;
*) arch=amd64 ;;
esac
tar -xzf "$DIST/raptorpack_${VERSION}_darwin_$arch.tar.gz" -C "$N/out" || fail "can't unpack the $arch archive"
said=$("$N/out/raptorpack" version) || fail "raptorpack version"
[ "$said" = "raptorpack $VERSION" ] || fail "raptorpack version prints '$said', not 'raptorpack $VERSION'"
echo "ok   the $arch archive runs as $VERSION"
