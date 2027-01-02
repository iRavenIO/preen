#!/bin/sh
# shellcheck disable=SC2016 # the inner shells expand these
# Tests ci-watch.sh with small commands.
# Usage: ci-watch-test.sh
set -eu
here=$(cd "$(dirname "$0")" && pwd)
watch=$here/ci-watch.sh
tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-ci-watch-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
bad() { echo "ci-watch-test: $1" >&2; cat "$tmp/out" >&2; exit 1; }
# The terminal ends a line with a carriage return and shows the end of the input as ^D.
run() {
	got=0
	"$watch" "$@" >"$tmp/raw" 2>&1 || got=$?
	tr -d '\r\b' <"$tmp/raw" | sed 's/^\^D//' >"$tmp/out"
}

run 5 sh -c 'echo one; echo two >&2; exit 0'
[ "$got" = 0 ] || bad "a command that works gave $got"
[ "$(cat "$tmp/out")" = "$(printf 'one\ntwo')" ] || bad "the output is not that of the command"

run 5 sh -c 'echo one; exit 7'
[ "$got" = 7 ] || bad "the result 7 became $got"

run 5 echo 'Test run started.'
[ "$got" = 1 ] || bad "a test run without an end gave $got"
run 5 printf '%s\n' 'Test run started.' 'Test run with 3 tests in 1 suite passed'
[ "$got" = 0 ] || bad "a test run with its end gave $got"

# A program that keeps its lines back when it writes to a file does not do so here.
run 5 perl -e 'print "a line\n"; sleep 60'
[ "$got" = 1 ] || bad "a program that sleeps gave $got"
grep -q '^a line$' "$tmp/out" || bad "the last line before the silence is missing"

# Longer than the limit in all, never quiet for as long.
run 3 sh -c 'for i in 1 2 3 4 5; do echo $i; sleep 1; done'
[ "$got" = 0 ] || bad "a command that goes on printing was ended"
[ "$(wc -l <"$tmp/out")" -eq 5 ] || bad "lines are missing"

# The child hangs, not the command itself, and it does not listen to TERM.
cat >"$tmp/hang.sh" <<'S'
trap '' TERM
echo $$ >"$1"
while :; do sleep 1; done
S
run 3 sh -c 'echo first; sh "$1" "$2"; echo never' x "$tmp/hang.sh" "$tmp/pid"
[ "$got" = 1 ] || bad "a command that hangs gave $got"
grep -q '^first$' "$tmp/out" || bad "what it printed before is gone"
grep -q 'Call graph' "$tmp/out" || bad "it does not say what the program was doing"
grep -q 'nothing was printed for 3 seconds' "$tmp/out" || bad "it does not say why it ended"
if grep -q '^never$' "$tmp/out"; then bad "the command went on"; fi
if kill -0 "$(cat "$tmp/pid")" 2>/dev/null; then bad "the child still runs"; fi

for n in '' 0 5s -1; do
	run "$n" true
	[ "$got" = 2 ] || bad "\"$n\" seconds gave $got"
done
run 5
[ "$got" = 2 ] || bad "no command gave $got"
echo "ci-watch-test: ok"
