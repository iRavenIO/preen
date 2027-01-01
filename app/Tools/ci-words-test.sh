#!/bin/sh
# Runs the tests of PreenUITests that draw nothing: words, states and colours. They give the same answer on every Mac,
# so a pull request must pass them. The other tests of PreenUITests need a window and run in a job that only reports.
# Usage: ci-words-test.sh [list]     The list is app/Tests/PreenUITests/no-drawing.txt, one "Suite/test" a line.
# It fails when a test of the list did not run, for example because it has another name now.
set -eu
fail() { echo "ci-words-test: $1" >&2; exit 1; }
here=$(cd "$(dirname "$0")" && pwd)
list=${1:-$here/../Tests/PreenUITests/no-drawing.txt}
[ -s "$list" ] || fail "there is no list"
if grep -Evqx '([A-Za-z0-9_]+/)?[A-Za-z0-9_]+' "$list"; then fail "a line is not the name of a test"; fi
[ -z "$(sort "$list" | uniq -d)" ] || fail "a name stands there twice"
want=$(grep -c . "$list")
out=$(mktemp "${TMPDIR:-/tmp}/preen-ci-words.XXXXXX")
trap 'rm -f "$out"' EXIT
status=0
"$here/safe-test.sh" swift test --package-path "$here/.." --no-parallel \
	--filter "^PreenUITests\\.($(paste -sd '|' - <"$list"))\\(" >"$out" 2>&1 || status=$?
cat "$out"
[ "$status" = 0 ] || exit "$status"
ran=$(sed -n 's/.*Test run with \([0-9]*\) tests\{0,1\} .*passed.*/\1/p' "$out" | awk '{ n += $1 } END { print n + 0 }')
[ "$ran" = "$want" ] || fail "$ran tests ran, the list names $want"
