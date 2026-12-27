#!/bin/sh
# Tests get-city-table.sh in a made-up tree. curl and gh are stand-ins: nothing is downloaded.
# Usage: get-city-table-test.sh
# CI_SCRIPTS names another folder to take the script from, to see the test fail on a changed copy.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
src=${CI_SCRIPTS:-$here}
tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-city-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
repo=$tmp/repo
bin=$tmp/bin
mkdir -p "$repo/app/Tools" "$repo/data/built" "$bin"
cp "$src/get-city-table.sh" "$repo/app/Tools/"
sum=$(echo table | shasum -a 256 | awk '{print $1}')

cat >"$bin/curl" <<'S'
#!/bin/sh
echo "curl $*" >>"$STATE/calls"
[ -z "${CURL_FAILS:-}" ] || exit 22
while [ $# -gt 0 ]; do [ "$1" = --output ] && out=$2; shift; done
echo "${BODY:-table}" >"$out"
S
cat >"$bin/gh" <<'S'
#!/bin/sh
echo "gh $*" >>"$STATE/calls"
[ -z "${GH_FAILS:-}" ] || { echo part >"$STATE/part"; exit 1; }
while [ $# -gt 0 ]; do [ "$1" = --output ] && out=$2; shift; done
echo "${BODY:-table}" >"$out"
S
chmod 755 "$bin/curl" "$bin/gh"

failed=0
bad() { echo "FAIL $1"; failed=1; }
fresh() {
	rm -rf "$repo/data/built" "$tmp/calls"
	mkdir -p "$repo/data/built"
	echo "$sum  202601010000" >"$repo/data/geocity.sha256"
	: >"$tmp/calls"
}
# run <VAR=value...>: the script with only the stand-ins and the system tools.
run() { env -i PATH="$bin:/usr/bin:/bin" STATE="$tmp" TMPDIR="$tmp" "$@" /bin/sh "$repo/app/Tools/get-city-table.sh" >"$tmp/out" 2>&1; }
dest=$repo/data/built/geocity.pdat
left() { [ -z "$(find "$repo/data/built" -mindepth 1 ! -name geocity.pdat)" ] || bad "$1: something is left behind"; }

fresh; run || bad "public download"
[ -f "$dest" ] || bad "public download: no file"
grep -q -- "--proto =https --proto-redir =https" "$tmp/calls" || bad "public download: not https only"
grep -q "https://github.com/iRavenIO/preen/releases/download/data-202601010000/geocity.pdat" "$tmp/calls" || bad "public download: address"
left "public download"

: >"$tmp/calls"; run || bad "second run"
[ ! -s "$tmp/calls" ] || bad "second run: downloaded again"

fresh; if run BODY=other; then bad "wrong checksum accepted"; fi
[ ! -e "$dest" ] || bad "wrong checksum: the file was put in place"
left "wrong checksum"

fresh; echo old >"$dest"; if run BODY=other; then bad "wrong checksum over an old file accepted"; fi
[ "$(cat "$dest")" = old ] || bad "wrong checksum: the old file was replaced"

fresh; run GH_TOKEN=x || bad "with a token"
grep -q "^gh release download data-202601010000 --repo iRavenIO/preen " "$tmp/calls" || bad "with a token: gh not used"

fresh; run CURL_FAILS=1 || bad "private repository without a token"

fresh; if run CURL_FAILS=1 GH_FAILS=1; then bad "both downloads failed but it passed"; fi
left "failed downloads"

fresh; echo "nothex  202601010000" >"$repo/data/geocity.sha256"; if run; then bad "a bad checksum line accepted"; fi
fresh; echo "$sum  ../x" >"$repo/data/geocity.sha256"; if run; then bad "a bad version accepted"; fi
[ ! -s "$tmp/calls" ] || bad "a bad version: something was downloaded"
fresh; if run PREEN_REPO='a/b/c'; then bad "a bad repository accepted"; fi

[ "$failed" = 0 ] || exit 1
echo "get-city-table-test: ok"
