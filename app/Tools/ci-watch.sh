#!/bin/sh
# Runs a command and ends it when it prints nothing for too long, so that a test that hangs does not hold a Mac of GitHub
# until the time limit of the job. Before that it prints what each of its programs is doing (sample).
# Usage: ci-watch.sh SECONDS COMMAND [ARGUMENT...]
# The result is that of the command, or 1 when it was ended here or when a run of Swift tests stopped before its end.
set -eu
fail() { echo "ci-watch: $1" >&2; exit 2; }
[ $# -ge 2 ] || fail "usage: ci-watch.sh SECONDS COMMAND [ARGUMENT...]"
quiet=$1
shift
case "$quiet" in '' | *[!0-9]* | 0*) fail "not a number of seconds: $quiet" ;; esac
tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-ci-watch.XXXXXX")
out=$tmp/out
: >"$out"

# below PID: the process and everything it started, one number a line.
below() { ps -axo pid=,ppid= | awk -v top="$1" '{ up[$1] = $2 }
	END { for (p in up) { q = p; while (q != top && q in up && q > 1) q = up[q]; if (q == top) print p } }'; }
# The list is read before the first one ends: afterwards a child has another parent.
finish() {
	all=$(below "$pid")
	for p in $all; do kill -TERM "$p" 2>/dev/null || :; done
	sleep 2
	for p in $all; do kill -KILL "$p" 2>/dev/null || :; done
}

# script gives the command a terminal. Without one, "swift test" keeps its lines back and prints them many at a time, so
# the last line would not name the test that hangs.
script -q /dev/null "$@" </dev/null >"$out" 2>&1 &
pid=$!
tail -n +1 -f "$out" &
shown=$!
trap 'kill "$shown" 2>/dev/null || :; rm -rf "$tmp"' EXIT
trap 'finish; exit 130' INT TERM

size=0
still=0
while kill -0 "$pid" 2>/dev/null; do
	sleep 1
	now=$(wc -c <"$out")
	if [ "$now" != "$size" ]; then
		size=$now
		still=0
		continue
	fi
	still=$((still + 1))
	[ "$still" -ge "$quiet" ] || continue
	kill "$shown" 2>/dev/null || :
	echo "ci-watch: nothing printed for $quiet seconds"
	ps -axo pid=,ppid=,%cpu=,state=,etime=,comm= | awk -v want=" $(below "$pid" | tr '\n' ' ')" 'index(want, " " $1 " ")'
	for p in $(below "$pid"); do
		echo "ci-watch: what $p is doing ($(ps -o comm= -p "$p" || echo ended))"
		sample "$p" 2 -mayDie -file "$tmp/sample" >/dev/null 2>"$tmp/why" || cat "$tmp/why"
		[ ! -s "$tmp/sample" ] || sed -n '/^Call graph/,/^Binary Images/p' "$tmp/sample" | head -n 1500
		rm -f "$tmp/sample"
	done
	finish
	wait "$pid" 2>/dev/null || :
	echo "ci-watch: ended, because nothing was printed for $quiet seconds" >&2
	exit 1
done
status=0
wait "$pid" || status=$?
sleep 1
# A test process that ends itself in the middle of a test can do so with code 0.
began=$(grep -ac 'Test run started' "$out" || :)
ended=$(grep -ac 'Test run with' "$out" || :)
if [ "$status" = 0 ] && [ "$began" -gt "$ended" ]; then
	echo "ci-watch: $began test runs began and $ended came to their end" >&2
	exit 1
fi
exit "$status"
