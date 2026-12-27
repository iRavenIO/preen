#!/bin/sh
# Tests release.sh and make-pkg.sh, and the refusals of make-notices.sh, in made-up git trees. Every tool
# that builds, signs, mounts or talks to Apple is a stand-in in a PATH of its own: no real one runs.
# Usage: release-test.sh
set -eu
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-release-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
tmp=$(cd "$tmp" && pwd -P)
repo=$tmp/repo
bin=$tmp/bin
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
mkdir -p "$bin"

stub() { # stub <name>, the body on stdin
	{ echo '#!/bin/sh'; echo 'echo "'"$1"' $*" >>"$STATE/calls"'; cat; } >"$bin/$1"
	chmod 755 "$bin/$1"
}
stub make <<'S'
echo "make $*"
[ -z "${STUB_SIGNAL:-}" ] || { kill -TERM "$PPID"; exit 0; }
for a in "$@"; do case "$a" in VERSION=*) v=${a#VERSION=} ;; esac; done
mkdir -p build/Preen.app/Contents
printf '<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleShortVersionString</key><string>%s</string></dict></plist>\n' "$v" >build/Preen.app/Contents/Info.plist
S
stub swift <<'S'
case "$*" in *make-installer-art*)
	for out in "$@"; do :; done
	mkdir -p "$out"; : >"$out/installer-background.png"; : >"$out/installer-background-dark.png" ;;
esac
S
stub codesign <<'S'
case "$1" in
	-dv|-dvv)
		echo "Authority=${STUB_AUTHORITY:-Developer ID Application: Made Up Name (TEAM000000)}" >&2
		echo "TeamIdentifier=${STUB_TEAM-TEAM000000}" >&2 ;;
	--force) echo "Developer ID Application: Made Up Name (TEAM000000): ambiguous, given $*" ;;
esac
S
stub xcrun <<'S'
case "$1 $2" in
	"notarytool submit")
		echo "submitting with $*" >&2
		status=${STUB_STATUS:-Accepted}
		case "$3" in *.pkg) status=${STUB_PKG_STATUS:-$status} ;; esac
		printf '<?xml version="1.0"?><plist version="1.0"><dict><key>id</key><string>sub-1</string><key>status</key><string>%s</string></dict></plist>\n' "$status" ;;
	"notarytool log") echo "log of $*" ;;
	"stapler staple") echo stapled >>"$3" ;;
esac
S
stub hdiutil <<'S'
verb=$1
for last in "$@"; do :; done
src="" point=""
while [ $# -gt 0 ]; do
	case "$1" in
		-srcfolder) src=$2 ;;
		-mountpoint) point=$2 ;;
		-volname) echo "$2" >"$STATE/volname" ;;
		-o) last=$2 ;;
	esac
	shift
done
case "$verb" in
	create) rm -rf "$STATE/image"; cp -R "$src" "$STATE/image"; echo image >"$last" ;;
	convert) echo image >"$last" ;;
	attach)
		[ -n "$point" ] || point="$RELEASE_VOLUMES/$(cat "$STATE/volname")"
		mkdir -p "$point"; cp -R "$STATE/image/" "$point/" ;;
	detach) ;;
esac
S
stub spctl </dev/null
stub pkgbuild <<'S'
for last in "$@"; do :; done
: >"$last"
S
stub productbuild <<'S'
for last in "$@"; do :; done
echo package >"$last"
S
stub pkgutil <<'S'
case "$1" in
	--check-signature) echo "Developer ID Installer" ;;
	--expand-full)
		mkdir -p "$3/c/Payload/Preen.app" "$3/c/Scripts" "$3/Resources"
		for s in preinstall postinstall; do : >"$3/c/Scripts/$s"; chmod 755 "$3/c/Scripts/$s"; done
		for r in installer-background.png installer-background-dark.png welcome.html conclusion.html; do : >"$3/Resources/$r"; done ;;
esac
S

git_() { git -C "$repo" -c user.name=t -c user.email=t@example.com -c commit.gpgsign=false -c tag.gpgsign=false -c core.hooksPath=/dev/null "$@"; }

# A new tree with one commit and the tag 1.2.3.
fresh() {
	rm -rf "$repo" "$tmp/state" "$tmp/t" "$tmp/vols"
	mkdir -p "$repo/app/Tools" "$repo/app/Bundle/pkg/scripts" "$tmp/state" "$tmp/t" "$tmp/vols"
	cp "$here/release.sh" "$here/make-pkg.sh" "$repo/app/Tools/"
	for s in check-bundle.sh check-requirements.sh dmg-layout.sh; do
		printf '#!/bin/sh\nexit 0\n' >"$repo/app/Tools/$s"
	done
	printf '#!/bin/sh\necho notices >"$1"\n' >"$repo/app/Tools/make-notices.sh"
	chmod 755 "$repo/app/Tools/"*.sh
	for f in welcome.html conclusion.html distribution.xml scripts/preinstall scripts/postinstall; do
		: >"$repo/app/Bundle/pkg/$f"
	done
	echo notices >"$repo/THIRD-PARTY-NOTICES"
	printf 'build/\ndata/built/geocity.pdat\n' >"$repo/.gitignore"
	mkdir -p "$repo/data/built"
	: >"$repo/data/built/geocity.pdat"
	git_ init -q
	git_ add -A
	git_ commit -q -m one
	git_ tag 1.2.3
}

# release [NAME=value...]: run release.sh 1.2.3 with made-up secrets; sets rc and $tmp/out.
: >"$tmp/secretkey.p8"
release() {
	rc=0
	env -i PATH="$bin:/usr/bin:/bin" HOME="$tmp" TMPDIR="$tmp/t" STATE="$tmp/state" RELEASE_VOLUMES="$tmp/vols" \
		GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 \
		SIGN_ID=hidesignid INSTALLER_ID=hideinstaller NOTARY_KEY="$tmp/secretkey.p8" NOTARY_KEY_ID=hidekeyid NOTARY_ISSUER=hideissuer \
		"$@" "$repo/app/Tools/release.sh" 1.2.3 >"$tmp/out" 2>&1 || rc=$?
}

cases=0
failed=0
bad() { echo "FAIL: $1 (status $rc): $(tail -n 8 "$tmp/out")" >&2; failed=$((failed + 1)); }
public() { ls "$repo/build" 2>/dev/null | grep -E '\.(dmg|pkg|sha256)$' | tr '\n' ' ' || true; }
# refused <label> <text> [NAME=value...]: fails with the text and leaves no file under a public name.
refused() {
	label=$1 text=$2
	shift 2
	cases=$((cases + 1))
	release "$@"
	if [ "$rc" -eq 0 ] || ! grep -qF -- "$text" "$tmp/out" || [ -n "$(public)" ]; then bad "$label"; fi
}
no_secrets() {
	cases=$((cases + 1))
	if grep -qE 'hidesignid|hideinstaller|hidekeyid|hideissuer|secretkey|Made Up Name' "$tmp/out"; then bad "$1: a secret is shown"; fi
}
sums_fit() { (cd "$repo/build" && shasum -a 256 -c "$@" >/dev/null 2>&1); }

fresh
cases=$((cases + 1))
release
if [ "$rc" -ne 0 ] || [ "$(public)" != "Preen-1.2.3.dmg Preen-1.2.3.dmg.sha256 Preen-1.2.3.pkg Preen-1.2.3.pkg.sha256 " ] \
	|| ! sums_fit Preen-1.2.3.dmg.sha256 Preen-1.2.3.pkg.sha256 || ! grep -q "commit:    $(git_ rev-parse HEAD)" "$tmp/out" \
	|| ! grep -q 'BUILD_NUMBER=10000001' "$tmp/state/calls" || [ -n "$(ls "$tmp/t")" ]; then bad "success"; fi
cases=$((cases + 1))
for want in 'spctl --assess --type open --context context:primary-signature' 'spctl --assess --type install'; do
	grep -qF -- "$want" "$tmp/state/calls" || bad "Gatekeeper is not asked: $want"
done
no_secrets "success"

fresh; echo change >>"$repo/THIRD-PARTY-NOTICES"
refused "a changed file" "the tree is not clean"
fresh; : >"$repo/new"
refused "an untracked file" "the tree is not clean"
fresh; git_ tag -d 1.2.3 >/dev/null
refused "no tag" "there is no tag 1.2.3"
fresh; git_ tag -d 1.2.3 >/dev/null; git_ tag v1.2.3
refused "a tag with a v" "there is no tag 1.2.3"
fresh; git_ commit -q --allow-empty -m two
refused "a tag on another commit" "does not point at HEAD"
for v in NOTARY_KEY NOTARY_KEY_ID NOTARY_ISSUER; do
	fresh
	refused "no $v" "$v is not set" "$v="
done
fresh
cases=$((cases + 1))
release UNNOTARIZED=1 NOTARY_KEY_ID=
if [ "$rc" -ne 0 ] || [ "$(public)" != "Preen-1.2.3-unnotarized.dmg Preen-1.2.3-unnotarized.dmg.sha256 Preen-1.2.3-unnotarized.pkg Preen-1.2.3-unnotarized.pkg.sha256 " ] \
	|| ! sums_fit Preen-1.2.3-unnotarized.dmg.sha256 Preen-1.2.3-unnotarized.pkg.sha256 || grep -q notarytool "$tmp/state/calls"; then bad "UNNOTARIZED=1"; fi
fresh; rm "$repo/data/built/geocity.pdat"
refused "no city table" "data/built/geocity.pdat is missing"
fresh
refused "SERVER_CHOICE" "SERVER_CHOICE is set" SERVER_CHOICE=1
fresh
refused "a development signature" "not signed by a Developer ID Application" "STUB_AUTHORITY=Apple Development: Made Up Name"
no_secrets "a development signature"
fresh
refused "no team" "signed without a team" "STUB_TEAM=not set"

fresh; mkdir -p "$repo/build"; : >"$repo/build/Preen-1.2.3.dmg"; : >"$repo/build/Preen-1.2.3.pkg.sha256"
refused "a refused notarisation, with old files" "image notarization was not accepted" STUB_STATUS=Invalid
no_secrets "a refused notarisation"
fresh
refused "a refused notarisation of the package" "package notarization was not accepted" STUB_PKG_STATUS=Invalid
no_secrets "a refused package"

fresh; echo old >"$repo/THIRD-PARTY-NOTICES"; git_ commit -qam old; git_ tag -f 1.2.3 >/dev/null
refused "notices out of date" "THIRD-PARTY-NOTICES is out of date"

fresh
cases=$((cases + 1))
release STUB_SIGNAL=1
if [ "$rc" -ne 143 ] || grep -qE '^(hdiutil|xcrun|codesign)' "$tmp/state/calls" || [ -n "$(ls "$tmp/t")" ]; then bad "a signal ends the script"; fi

fresh
refused "a build number of zeros" "BUILD_NUMBER must be 8 digits" BUILD_NUMBER=00000000
fresh
refused "a short build number" "BUILD_NUMBER must be 8 digits" BUILD_NUMBER=12
fresh; git_ commit -q --allow-empty -m two; git_ tag -f 1.2.3 >/dev/null
git clone -q --depth 1 --branch 1.2.3 "file://$repo" "$tmp/shallow" 2>/dev/null
rm -rf "$repo"; mv "$tmp/shallow" "$repo"
refused "a shallow clone" "the clone is shallow"
fresh; rm -rf "$repo/.git"
refused "an export without a commit" "give RELEASE_COMMIT and BUILD_NUMBER" BUILD_NUMBER=00000007
fresh; rm -rf "$repo/.git"
refused "an export without a build number" "give RELEASE_COMMIT and BUILD_NUMBER" RELEASE_COMMIT=abcdef1
cases=$((cases + 1))
release RELEASE_COMMIT=abcdef1 BUILD_NUMBER=00000007
if [ "$rc" -ne 0 ] || ! grep -q 'commit:    abcdef1' "$tmp/out"; then bad "an export"; fi

# make-notices.sh, in a tree of its own.
notes=$tmp/notes
notices() { # notices <label> <text> <data kinds> [NAME=value...]
	label=$1 text=$2 kinds=$3
	shift 3
	cases=$((cases + 1))
	rm -rf "$notes"; mkdir -p "$notes/core" "$notes/app/.build/checkouts/odin-swift" "$tmp/state"
	: >"$notes/core/go.mod"
	echo "BUILT_IN := $kinds" >"$notes/Makefile"
	: >"$notes/LICENSE"
	echo 'x(url: "https://example.com/odin-swift.git", revision: "abc123")' >"$notes/app/Package.swift"
	rc=0
	(cd "$notes" && env -i PATH="$bin:/usr/bin:/bin" STATE="$tmp/state" TMPDIR="$tmp/t" NOTES="$notes" "$@" \
		"$here/make-notices.sh" "$notes/out") >"$tmp/out" 2>&1 || rc=$?
	if [ "$rc" -eq 0 ] || ! grep -qF -- "$text" "$tmp/out" || [ -e "$notes/out" ]; then bad "$label"; fi
}
stub go <<'S'
case "$*" in
	"env GOROOT") echo "$NOTES/.." ;;
	"env GOVERSION") echo go0 ;;
	"mod edit -json") [ -z "${STUB_GO_FAILS:-}" ] || exit 1; echo '  "Path": "example.com/core",' ;;
	"list -m") echo example.com/core ;;
esac
S
stub git <<'S'
echo def456
S
grep -q 'Apache License' "$tmp/LICENSE" 2>/dev/null || echo 'Apache License' >"$tmp/LICENSE"
notices "a data kind without an entry" "no entry for the data kind newkind" "malware newkind"
notices "go mod edit fails" "go mod edit failed" "malware" STUB_GO_FAILS=1
notices "another checkout of odin-swift" "the checkout of odin-swift is not abc123" "malware"
rm "$bin/git"

want_cases=32
[ "$cases" -eq "$want_cases" ] || { echo "release-test: ran $cases cases, expected $want_cases" >&2; failed=$((failed + 1)); }
[ "$failed" -eq 0 ] || { echo "release-test: $failed failed" >&2; exit 1; }
echo "release-test: ok ($cases cases)"
