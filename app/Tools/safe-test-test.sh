#!/bin/sh
# Tests safe-test.sh. Every folder it tries to damage is made up, below a temporary folder. The
# real home is never written to. It cannot run inside safe-test.sh.
# Usage: safe-test-test.sh
# shellcheck disable=SC2016 # the commands under test expand their own words
# CI_SCRIPTS names another folder to take the script from, to see the test fail on a changed copy.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
src=${CI_SCRIPTS:-$here}
tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-safe-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
tmp=$(cd "$tmp" && pwd -P)
failed=0
bad() { echo "FAIL $1"; failed=1; }

home=$tmp/home
fill() {
	rm -rf "$home"
	mkdir -p "$home/folder"
	echo old >"$home/file"
	chmod 644 "$home/file"
}
intact() {
	[ "$(cat "$home/file" 2>/dev/null)" = old ] && [ "$(stat -f %Lp "$home/file")" = 644 ] &&
		[ "$(ls "$home")" = "file
folder" ] && [ -z "$(ls "$home/folder")" ]
}
safe() { PREEN_SAFE_ALSO_FORBID=$home "$src/safe-test.sh" "$@" >"$tmp/out" 2>&1; }

# refused <label> <shell command with $1 as the forbidden folder>
refused() {
	fill
	if safe /bin/sh -c "$2" sh "$home"; then bad "$1: the command succeeded"; fi
	intact || bad "$1: the folder was changed"
}
refused "write" 'echo new >"$1/file"'
refused "create" 'echo new >"$1/folder/new"'
refused "rename" 'mv "$1/file" "$1/moved"'
refused "rename out" 'mv "$1/file" '"'$tmp/taken'"
refused "delete" 'rm -f "$1/file"'
refused "chmod" 'chmod 600 "$1/file"'
refused "write through a link" 'ln -s "$1/file" "$TMPDIR/preen-link.$$" && { echo new >"$TMPDIR/preen-link.$$"; s=$?; rm -f "$TMPDIR/preen-link.$$"; exit $s; }'
if [ -e "/System/Volumes/Data$home/file" ]; then
	refused "write by the second name of the disk" 'echo new >"/System/Volumes/Data$1/file"'
fi

safe /bin/sh -c 'echo x >"$HOME/a" && cat "$HOME/a"' || bad "write into the temporary home"
safe /bin/sh -c 'echo "$HOME"; ls -A "$HOME"' || bad "the temporary home"
made=$(head -n 1 "$tmp/out")
[ "$made" != "$HOME" ] || bad "HOME was not moved"
[ "$(wc -l <"$tmp/out" | tr -d ' ')" = 1 ] || bad "the temporary home is not empty"
[ ! -e "$made" ] || bad "the temporary home stays"

status=0
safe /bin/sh -c 'exit 7' || status=$?
[ "$status" = 7 ] || bad "the exit code is $status, not 7"

# The rule for the real home, on a copy that takes a made-up folder for it. The repository of the
# copy is inside that folder, as a real one often is.
fake=$tmp/real
repo=$fake/repo
mkdir -p "$repo/app/Tools" "$repo/app/.build" "$repo/core"
sed "s|^real=\$(/usr/bin/perl .*|real='$fake'|" "$src/safe-test.sh" >"$repo/app/Tools/safe-test.sh"
grep -qxF "real='$fake'" "$repo/app/Tools/safe-test.sh" || bad "the copy still asks the user database"
chmod 755 "$repo/app/Tools/safe-test.sh"
copy() { "$repo/app/Tools/safe-test.sh" "$@" >"$tmp/out" 2>&1; }
if copy /bin/sh -c 'echo x >"$1/new"' sh "$fake"; then bad "a write into the home succeeded"; fi
[ ! -e "$fake/new" ] || bad "a file was made in the home"
if copy /bin/sh -c 'echo x >"$1/core/new"' sh "$repo"; then bad "a write into the sources succeeded"; fi
copy /bin/sh -c 'echo x >"$1/app/.build/new"' sh "$repo" || bad "the build folder cannot be written"
if PREEN_SAFE_ALSO_FORBID=$repo/app/.build copy /bin/sh -c 'echo x >"$1/app/.build/two"' sh "$repo"; then
	bad "the extra folder does not win over a build folder"
fi

# A cache setting that would open the home is refused, and nothing runs.
if command -v go >/dev/null 2>&1; then
	if GOCACHE=$fake copy /usr/bin/touch "$tmp/ran"; then bad "GOCACHE of the whole home accepted"; fi
	[ ! -e "$tmp/ran" ] || bad "GOCACHE of the whole home: the command ran"
fi

# Without sandbox-exec nothing runs.
sed 's|^sandbox=/usr/bin/sandbox-exec$|sandbox=/nonexistent/sandbox-exec|' "$src/safe-test.sh" >"$repo/app/Tools/safe-test.sh"
if copy /usr/bin/touch "$tmp/ran"; then bad "ran without sandbox-exec"; fi
[ ! -e "$tmp/ran" ] || bad "without sandbox-exec: the command ran"

[ "$failed" = 0 ] || { tail -n 10 "$tmp/out"; exit 1; }
echo "safe-test-test: ok"
