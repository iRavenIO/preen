#!/bin/sh
# Runs a test command that cannot write into the real home folder.
# Usage: safe-test.sh <command> [argument...]
#
# The command runs under sandbox-exec. Every write below the real home folder is refused: create,
# change, rename, delete, chmod. The real home comes from the user database, not from HOME. Only
# the build folders of this repository and the caches of Go, SwiftPM and clang stay writable.
# HOME is a new empty folder that is removed afterwards. Writing a person's settings and sending
# Apple events are refused too: another program would do that work outside the sandbox.
# "swift test" and "swift build" get --disable-sandbox, because a sandbox cannot start in a sandbox.
#
# PREEN_SAFE_ALSO_FORBID names one more folder that may not be written. It is for the test of
# this script. It cannot take a folder off the list.
set -eu
fail() { echo "safe-test: $1" >&2; exit 2; }
[ $# -ge 1 ] || fail "usage: safe-test.sh <command> [argument...]"
here=$(cd "$(dirname "$0")" && pwd -P)
root=$(cd "$here/../.." && pwd -P)
sandbox=/usr/bin/sandbox-exec
[ -x "$sandbox" ] || fail "sandbox-exec is missing: the tests are not run without it"

real=$(/usr/bin/perl -e 'print((getpwuid($<))[7])') || fail "cannot read the home folder from the user database"
[ -n "$real" ] && [ -d "$real" ] || fail "the user database names no home folder"
real=$(cd "$real" && pwd -P)
[ "$real" != / ] || fail "the home folder is /"

# resolved PATH: the path with its links followed, also when its end is not there yet.
resolved() {
	p=$1
	rest=""
	while [ ! -d "$p" ] && [ "$p" != / ] && [ "$p" != . ]; do
		rest=/$(basename "$p")$rest
		p=$(dirname "$p")
	done
	printf '%s%s\n' "$(cd "$p" && pwd -P)" "$rest"
}
# cache PATH: a folder that stays writable. It may not hold the home folder or the repository.
cache() {
	c=$(resolved "$1")
	case "$real/" in "${c%/}"/*) fail "a cache folder holds the home folder: $1" ;; esac
	case "$root/" in "${c%/}"/*) fail "a cache folder holds the repository: $1" ;; esac
	printf '%s\n' "$c"
}

# The real places of Go, read while HOME still is the real one. Without Go there are none.
none=/nonexistent-preen
gocache=$none
gomod=$none
gosum=$none
if command -v go >/dev/null 2>&1; then
	GOENV=$(go env GOENV)
	GOPATH=$(go env GOPATH)
	GOCACHE=$(go env GOCACHE)
	GOMODCACHE=$(go env GOMODCACHE)
	export GOENV GOPATH GOCACHE GOMODCACHE
	gocache=$(cache "$GOCACHE")
	gomod=$(cache "$GOMODCACHE")
	gosum=$(cache "${GOPATH%%:*}/pkg/sumdb")
fi

also=$none
if [ -n "${PREEN_SAFE_ALSO_FORBID:-}" ]; then
	also=$(resolved "$PREEN_SAFE_ALSO_FORBID")
fi

# The temporary home must not be inside the real one.
base=$(resolved "${TMPDIR:-/tmp}")
case "$base/" in "$real"/*) base=/private/tmp; TMPDIR=$base; export TMPDIR ;; esac
tmp=$(mktemp -d "$base/preen-home.XXXXXX")
# shellcheck disable=SC2329 # run by the trap
cleanup() {
	chmod -R u+w "$tmp" 2>/dev/null || true
	rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if [ "$(basename "$1")" = swift ] && { [ "${2:-}" = test ] || [ "${2:-}" = build ]; }; then
	tool=$1
	verb=$2
	shift 2
	set -- "$tool" "$verb" --disable-sandbox "$@"
fi

# The set-user-id bit is not part of the default rule, and the tests of the
# root mover need it on files they make in the temporary folder.
# The last rule that fits wins, so the extra folder stays last.
profile='(version 1)
(allow default)
(allow file-write-setugid (subpath (param "TEMP")))
(deny appleevent-send)
(deny user-preference-write)
(deny file-write* (subpath (param "HOME_DIR")))
(allow file-write*
	(subpath (param "APP_BUILD"))
	(subpath (param "APP_SWIFTPM"))
	(literal (param "RESOLVED"))
	(subpath (param "BUILD"))
	(subpath (param "GOCACHE"))
	(subpath (param "GOMODCACHE"))
	(subpath (param "GOSUMDB"))
	(subpath (param "SWIFTPM_CACHE"))
	(subpath (param "SWIFTPM_STATE"))
	(subpath (param "CLANG_CACHE")))
(deny file-write* (subpath (param "ALSO")))'

status=0
HOME=$tmp "$sandbox" \
	-D HOME_DIR="$real" \
	-D APP_BUILD="$root/app/.build" \
	-D APP_SWIFTPM="$root/app/.swiftpm" \
	-D RESOLVED="$root/app/Package.resolved" \
	-D BUILD="$root/build" \
	-D GOCACHE="$gocache" \
	-D GOMODCACHE="$gomod" \
	-D GOSUMDB="$gosum" \
	-D SWIFTPM_CACHE="$real/Library/Caches/org.swift.swiftpm" \
	-D SWIFTPM_STATE="$real/Library/org.swift.swiftpm" \
	-D CLANG_CACHE="$real/Library/Caches/clang" \
	-D ALSO="$also" \
	-D TEMP="$base" \
	-p "$profile" "$@" || status=$?
exit "$status"
