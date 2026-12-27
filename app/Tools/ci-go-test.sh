#!/bin/sh
# Runs one part of the engine's tests, so that a build server can run the parts side by side.
# Usage: ci-go-test.sh plain|tagged|race rest|executor|scanner
# plain and tagged (tag preentest) run every package of the part. race runs the packages of the
# part that start goroutines or use sync: elsewhere there is nothing to race. The tests run under
# safe-test.sh, so none can write into the real home.
set -eu
fail() { echo "ci-go-test: $1" >&2; exit 1; }
[ $# -eq 2 ] || fail "usage: ci-go-test.sh plain|tagged|race rest|executor|scanner"
mode=$1
part=$2
case "$mode" in plain|tagged|race) ;; *) fail "no such mode: $mode" ;; esac
case "$part" in rest|executor|scanner) ;; *) fail "no such part: $part" ;; esac
here=$(cd "$(dirname "$0")" && pwd)
cd "$here/../../core"

tags=""
[ "$mode" != tagged ] || tags=preentest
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
exec "$here/safe-test.sh" go test "$@" $pkgs
