#!/bin/sh
# Prints the section of one version from CHANGELOG.md, without its heading.
# Usage: ci-notes.sh <version> [changelog]
# It refuses a version that is not N.N.N, or that has no section with text.
set -eu
fail() { echo "ci-notes: $1" >&2; exit 1; }
[ $# -ge 1 ] && [ $# -le 2 ] || fail "usage: ci-notes.sh <version> [changelog]"
version=$1
# The whole value, not one line of it.
case "$version" in *[!0-9.]*) fail "the tag is not N.N.N" ;; esac
echo "$version" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+' || fail "the tag is not N.N.N"
file=${2:-$(cd "$(dirname "$0")/../.." && pwd)/CHANGELOG.md}
[ -f "$file" ] || fail "there is no CHANGELOG.md"
text=$(awk -v v="$version" '
	/^## / { on = ($2 == v); next }
	on { print }
' "$file")
echo "$text" | grep -q '[^[:space:]]' || fail "CHANGELOG.md has no section for $version"
printf '%s\n' "$text"
