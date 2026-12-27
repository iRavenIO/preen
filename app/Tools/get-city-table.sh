#!/bin/sh
# Puts the city table at data/built/geocity.pdat. It is too large for git, so it is the asset
# geocity.pdat of this repository's release data-<version>. data/geocity.sha256 holds the checksum
# and the version. Nothing gets its place before the checksum fits.
# Usage: get-city-table.sh
# A public repository needs curl. A private one needs gh, with GH_TOKEN or after gh auth login.
# PREEN_REPO names another repository (owner/name).
set -eu
fail() { echo "get-city-table: $1" >&2; exit 1; }
[ $# -eq 0 ] || fail "usage: get-city-table.sh"
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
pin=$root/data/geocity.sha256
dir=$root/data/built
dest=$dir/geocity.pdat

[ -f "$pin" ] || fail "data/geocity.sha256 is missing"
read -r sum version <"$pin" || fail "data/geocity.sha256 cannot be read"
case "$sum" in *[!0-9a-f]*) fail "data/geocity.sha256 holds no SHA-256" ;; esac
[ "${#sum}" -eq 64 ] || fail "data/geocity.sha256 holds no SHA-256"
case "$version" in ""|*[!0-9]*) fail "data/geocity.sha256 holds no version" ;; esac
repo=${PREEN_REPO:-iRavenIO/preen}
echo "$repo" | grep -Eqx '[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+' || fail "PREEN_REPO must be owner/name"

sum_of() { shasum -a 256 "$1" | awk '{print $1}'; }
if [ -f "$dest" ] && [ "$(sum_of "$dest")" = "$sum" ]; then
	echo "get-city-table: data/built/geocity.pdat is already version $version"
	exit 0
fi

mkdir -p "$dir"
# Beside the target, so the last step is a rename.
tmp=$(mktemp -d "$dir/.geocity.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
file=$tmp/geocity.pdat

via_gh() {
	rm -f "$file"
	gh release download "data-$version" --repo "$repo" --pattern geocity.pdat --output "$file"
}
via_curl() {
	curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
		--max-filesize 209715200 --output "$file" \
		"https://github.com/$repo/releases/download/data-$version/geocity.pdat"
}
has_gh() { command -v gh >/dev/null 2>&1; }

if [ -n "${GH_TOKEN:-}" ] && has_gh; then
	via_gh || fail "gh could not download geocity.pdat of release data-$version"
elif ! via_curl; then
	has_gh || fail "curl could not download geocity.pdat of release data-$version (a private repository needs gh)"
	via_gh || fail "neither curl nor gh could download geocity.pdat of release data-$version"
fi

[ -f "$file" ] || fail "the download made no file"
[ "$(sum_of "$file")" = "$sum" ] || fail "the checksum of the download does not fit data/geocity.sha256"
chmod 644 "$file"
mv -f "$file" "$dest"
echo "get-city-table: data/built/geocity.pdat is version $version"
