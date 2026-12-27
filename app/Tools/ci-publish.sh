#!/bin/sh
# Makes the GitHub release of a tag from the four files of release.sh and SHA256SUMS, the checksums of
# the .pkg and the .dmg. A SHA256SUMS in the folder must say the same. The release is a draft until
# every file is up and was downloaded again with the same content.
# Usage: ci-publish.sh <version> <folder with the files>
# GH_REPO is the repository (owner/name), GH_TOKEN a token that may write releases.
# A release that exists, draft or not, is never touched.
set -eu
fail() { echo "ci-publish: $1" >&2; exit 1; }
[ $# -eq 2 ] || fail "usage: ci-publish.sh <version> <folder>"
version=$1
dir=$2
here=$(cd "$(dirname "$0")" && pwd)
[ -n "${GH_REPO:-}" ] || fail "GH_REPO is not set"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-publish.XXXXXX")
made=no
cleanup() {
	# Only the draft that this run made.
	if [ "$made" = yes ]; then
		gh release delete "$version" --yes >/dev/null 2>&1 || echo "ci-publish: a draft of $version is left: delete it by hand" >&2
	fi
	rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

"$here/ci-notes.sh" "$version" >"$tmp/notes.md" || fail "no release text"
names="Preen-$version.pkg Preen-$version.pkg.sha256 Preen-$version.dmg Preen-$version.dmg.sha256"
for f in $names; do
	[ -f "$dir/$f" ] || fail "$f is missing"
done
for f in "Preen-$version.pkg" "Preen-$version.dmg"; do
	(cd "$dir" && shasum -a 256 -c "$f.sha256" >/dev/null 2>&1) || fail "the checksum of $f does not fit"
done

# One file with both checksums, for the website.
(cd "$dir" && shasum -a 256 "Preen-$version.pkg" "Preen-$version.dmg") >"$tmp/SHA256SUMS" || fail "cannot make SHA256SUMS"
if [ -f "$dir/SHA256SUMS" ]; then
	cmp -s "$dir/SHA256SUMS" "$tmp/SHA256SUMS" || fail "SHA256SUMS in the folder does not fit the files"
fi

# The list holds drafts too. When it cannot be read, nothing is made.
gh api --paginate "repos/$GH_REPO/releases" --jq '.[].tag_name' >"$tmp/releases" || fail "cannot list the releases"
! grep -qxF -- "$version" "$tmp/releases" || fail "there is already a release $version: it is not overwritten"

set -- "$tmp/SHA256SUMS"
for f in $names; do set -- "$@" "$dir/$f"; done
gh release create "$version" --draft --verify-tag --title "Preen $version" --notes-file "$tmp/notes.md" >/dev/null \
	|| fail "cannot make the draft"
made=yes
gh release upload "$version" "$@" >/dev/null || fail "cannot upload the files"
gh release download "$version" --dir "$tmp/down" >/dev/null || fail "cannot download the files again"
[ "$(find "$tmp/down" -mindepth 1 | wc -l | tr -d ' ')" = 5 ] || fail "the draft does not hold exactly five files"
for f in $names; do
	cmp -s "$dir/$f" "$tmp/down/$f" || fail "$f is not the same after the download"
done
cmp -s "$tmp/SHA256SUMS" "$tmp/down/SHA256SUMS" || fail "SHA256SUMS is not the same after the download"
gh release edit "$version" --draft=false >/dev/null || fail "cannot publish the draft"
made=no
echo "ci-publish: release $version is public"
