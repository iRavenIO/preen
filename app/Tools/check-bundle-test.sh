#!/bin/sh
# Tests the data check of check-bundle.sh on a made-up bundle that holds no
# program: a right set of data gets past it, a wrong one does not.
# Usage: check-bundle-test.sh
set -eu
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-check-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
data=$tmp/Preen.app/Contents/Resources/data
# The check runs from a made-up source tree, so that the built files are made up too.
tree=$tmp/tree
mkdir -p "$tree/app/Tools" "$tree/data/built"
cp "$here/check-bundle.sh" "$tree/app/Tools/"
grep '^BUILT_IN := ' "$here/../../Makefile" >"$tree/Makefile"
kinds=$(sed -n 's/^BUILT_IN := //p' "$tree/Makefile")
for k in $kinds; do : >"$tree/data/built/$k.pdat"; done

fresh() {
	rm -rf "$tmp/Preen.app"
	mkdir -p "$data"
	for k in $kinds; do : >"$data/$k.pdat"; done
}
# expect <name> <text the check must print>
expect() {
	out=$("$tree/app/Tools/check-bundle.sh" "$tmp/Preen.app" 2>&1) && { echo "FAIL $1: the check passed" >&2; exit 1; }
	case "$out" in
		*"$2"*) echo "ok $1" ;;
		*) echo "FAIL $1: $out" >&2; exit 1 ;;
	esac
}

fresh
expect "the right set gets past" "missing or not executable"
fresh; : >"$data/blocklist-trackers.pdat"
expect "a list of the server" "not a built-in kind: Contents/Resources/data/blocklist-trackers.pdat"
fresh; : >"$data/.hidden"
expect "a hidden file" "not a built-in kind"
fresh; : >"$data/malware"
expect "a name without .pdat" "not a built-in kind"
fresh; rm "$data/geocity.pdat"
expect "a missing kind" "missing: Contents/Resources/data/geocity.pdat"
fresh; rm "$data/geocity.pdat" "$tree/data/built/geocity.pdat"
expect "no city table in the tree or the app" "missing or not executable"
: >"$tree/data/built/geocity.pdat"
fresh; rm "$data/geomap.pdat"
expect "a missing map" "missing: Contents/Resources/data/geomap.pdat"
for one in $kinds; do
	fresh; echo other >"$data/$one.pdat"
	expect "$one is not the built file" "not the built one: Contents/Resources/data/$one.pdat"
done
fresh; mkdir -p "$tmp/Preen.app/Contents/MacOS"; : >"$tmp/Preen.app/Contents/MacOS/other"
expect "a further program in MacOS" "not a program of Preen: Contents/MacOS/other"
fresh; mkdir -p "$tmp/Preen.app/Contents/Helpers"; : >"$tmp/Preen.app/Contents/Helpers/.other"
expect "a further program in Helpers" "not a program of Preen: Contents/Helpers/.other"
