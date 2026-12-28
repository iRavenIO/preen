#!/bin/sh
# Runs one part of the engine's tests, so that a build server can run the parts side by side.
# Usage: ci-go-test.sh plain|tagged|race rest|executor|scanner
#        ci-go-test.sh speed all
# plain and tagged (tag preentest) run every package of the part. race runs, with the tag preentest
# in all three parts, the packages of the part that start goroutines or use sync: elsewhere there is
# nothing to race. tagged and race fail when no test ran in the whole part. plain executor has no
# tests and only shows that the package builds without the tag. In these three a time
# over its limit is only logged (PREEN_SPEED=report), because a shared build Mac is often slow.
# speed runs the tests that measure a time, one package after the other, and there it fails: its job
# reports and blocks nothing. The tests run under
# safe-test.sh, so none can write into the real home.
set -eu
fail() { echo "ci-go-test: $1" >&2; exit 1; }
[ $# -eq 2 ] || fail "usage: ci-go-test.sh plain|tagged|race rest|executor|scanner, or speed all"
mode=$1
part=$2
if [ "$mode $part" = "speed all" ]; then
	here=$(cd "$(dirname "$0")" && pwd)
	cd "$here/../../core"
	files=$(grep -rl --include='*_test.go' 'speedtest\.Slow(' . | sort)
	[ -n "$files" ] || fail "no test measures a time"
	# shellcheck disable=SC2086 # one word for each file; no name here holds a blank
	names=$(awk '/^func (Test|Fuzz)/ { n = $2; sub(/\(.*/, "", n) } /speedtest\.Slow\(/ { print n }' $files | sort -u | paste -sd '|' -)
	# shellcheck disable=SC2086
	pkgs=$(for f in $files; do dirname "$f"; done | sort -u)
	unset PREEN_SPEED
	# shellcheck disable=SC2086
	exec "$here/safe-test.sh" go test -v -count=1 -p 1 -timeout 30m -tags preentest -run "^($names)\$" $pkgs
fi
PREEN_SPEED=report
export PREEN_SPEED
case "$mode" in plain|tagged|race) ;; *) fail "no such mode: $mode" ;; esac
case "$part" in rest|executor|scanner) ;; *) fail "no such part: $part" ;; esac
here=$(cd "$(dirname "$0")" && pwd)
cd "$here/../../core"

tags=""
[ "$mode" = plain ] || tags=preentest
list=$(go list -tags "$tags" -f '{{.ImportPath}}|{{.Dir}}|{{join .Imports " "}}' ./...) || fail "go list failed"
module=$(go list -m) || fail "go list -m failed"

pkgs=""
while IFS='|' read -r path dir imports; do
	case "$path" in
		"$module/executor"|"$module/scanner") name=${path##*/} ;;
		*) name=rest ;;
	esac
	[ "$name" = "$part" ] || continue
	if [ "$mode" = race ]; then
		case " $imports " in
			*" sync "*|*" sync/atomic "*) ;;
			*) grep -Eq '^[[:space:]]*go (func|[A-Za-z_][A-Za-z0-9_.]*\()' "$dir"/*.go || continue ;;
		esac
	fi
	pkgs="$pkgs $path"
done <<LIST
$list
LIST
[ -n "$pkgs" ] || fail "no package in this part"

set -- -count=1 -timeout 45m -tags "$tags"
[ "$mode" != race ] || set -- "$@" -race
# shellcheck disable=SC2086 # one word for each package
[ "$mode" != plain ] || exec "$here/safe-test.sh" go test "$@" $pkgs

tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-ci-go-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
# The log shows the output as it comes; the status of go test goes past the pipe in a file.
# shellcheck disable=SC2086
{ status=0; "$here/safe-test.sh" go test "$@" $pkgs 2>&1 || status=$?; echo "$status" >"$tmp/status"; } | tee "$tmp/out"
status=$(cat "$tmp/status")
[ "$status" = 0 ] || exit "$status"
# A package in which a test ran ends with a line "ok <package> <time>" without "[no tests to run]".
# One without test files starts with "?" instead.
awk -v pkgs="$pkgs" '
	BEGIN { n = split(pkgs, a, " "); for (i = 1; i <= n; i++) want[a[i]] = 1 }
	$1 == "ok" && ($2 in want) && !/\[no tests to run\]/ { ran = 1 }
	END { exit !ran }
' "$tmp/out" || fail "no test ran in: $mode $part"
