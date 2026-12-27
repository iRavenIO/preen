#!/bin/bash
# Makes the files people download: build/Preen-<version>.dmg and, when INSTALLER_ID
# is set, build/Preen-<version>.pkg, each with its checksum.
#
# Usage: SIGN_ID=<identity> [INSTALLER_ID=<identity>] [BUILD_NUMBER=<n>] [RELEASE_COMMIT=<hash>] \
#        NOTARY_KEY=<key file> NOTARY_KEY_ID=<id> NOTARY_ISSUER=<id> \
#        [APP_PROFILE=<file> MONITOR_PROFILE=<file> FILTER_PROFILE=<file>] \
#        app/Tools/release.sh <version>
#
# The tag <version> must point at HEAD and the tree must be clean. An export without .git needs
# RELEASE_COMMIT and BUILD_NUMBER. A shallow clone needs BUILD_NUMBER.
# SIGN_ID is a Developer ID Application identity (a name or a hash). The three NOTARY_ variables
# are the App Store Connect API key file, its key id and the issuer id. UNNOTARIZED=1 skips
# notarization and names the files Preen-<version>-unnotarized: other Macs block them.
#
# APP_PROFILE, MONITOR_PROFILE and FILTER_PROFILE are the Developer ID provisioning profiles of the
# app, the monitor and the network filter. APP_PROFILE with MONITOR_PROFILE puts real-time protection
# in, APP_PROFILE with FILTER_PROFILE the network filter; all three put in both. None leaves both out.
#
# INSTALLER_ID is a Developer ID Installer identity. Without it no installer package is made.
#
# Everything comes from the environment and the tree, so the script also runs on a build server.
# No file gets its name under build/ before every check of every file has passed.
# The script needs no sudo. It writes only under build/ and one temp folder that
# it removes. It never prints the identity, the key id or the issuer id.
set -euo pipefail

fail() { echo "release: $1" >&2; exit 1; }

version=${1:-}
[ $# -eq 1 ] || fail "usage: release.sh <version>   (for example 0.1.0)"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "version must look like N.N.N, got: $version"

[ -n "${SIGN_ID:-}" ] || fail "SIGN_ID is not set: give a Developer ID Application identity"
[ "$SIGN_ID" != "-" ] || fail "SIGN_ID is '-' (ad hoc): a release needs a real identity"
[ -z "${SERVER_CHOICE:-}" ] || fail "SERVER_CHOICE is set: a release is the app for everybody"

unnotarized=no
suffix=""
if [ "${UNNOTARIZED:-}" = 1 ]; then
	unnotarized=yes
	suffix=-unnotarized
else
	for v in NOTARY_KEY NOTARY_KEY_ID NOTARY_ISSUER; do
		[ -n "${!v:-}" ] || fail "$v is not set: give all three NOTARY_ variables, or UNNOTARIZED=1"
	done
	[ -f "$NOTARY_KEY" ] || fail "NOTARY_KEY is not a file"
	[[ "$NOTARY_KEY" = /* ]] || NOTARY_KEY=$PWD/$NOTARY_KEY
fi

monitor_profile=${MONITOR_PROFILE:-}
filter_profile=${FILTER_PROFILE:-}
app_profile=${APP_PROFILE:-}
if [ -n "$monitor_profile$filter_profile$app_profile" ]; then
	[ -n "$monitor_profile$filter_profile" ] || fail "APP_PROFILE is set alone: set MONITOR_PROFILE or FILTER_PROFILE with it, or none"
	[ -n "$app_profile" ] || fail "MONITOR_PROFILE and FILTER_PROFILE need APP_PROFILE, which is not set"
	[ -z "$monitor_profile" ] || [ -f "$monitor_profile" ] || fail "MONITOR_PROFILE is not a file"
	[ -z "$filter_profile" ] || [ -f "$filter_profile" ] || fail "FILTER_PROFILE is not a file"
	[ -f "$app_profile" ] || fail "APP_PROFILE is not a file"
	# The script changes directory below.
	[ -z "$monitor_profile" ] || [[ "$monitor_profile" = /* ]] || monitor_profile=$PWD/$monitor_profile
	[ -z "$filter_profile" ] || [[ "$filter_profile" = /* ]] || filter_profile=$PWD/$filter_profile
	[[ "$app_profile" = /* ]] || app_profile=$PWD/$app_profile
fi

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
cd "$root"

# Files of an earlier run of this version must not pass for those of this one.
for f in "build/Preen-$version" "build/Preen-$version-unnotarized"; do
	rm -f "$f.dmg" "$f.dmg.sha256" "$f.pkg" "$f.pkg.sha256"
done

# The commit that is released, and its build number.
build_number=${BUILD_NUMBER:-}
if [ -e "$root/.git" ]; then
	changes=$(git -C "$root" status --porcelain --untracked-files=all) || fail "git status failed"
	[ -z "$changes" ] || fail "the tree is not clean: commit or remove every changed and untracked file"
	commit=$(git -C "$root" rev-parse HEAD) || fail "git rev-parse failed"
	tagged=$(git -C "$root" rev-parse -q --verify "refs/tags/$version^{commit}") || fail "there is no tag $version"
	[ "$tagged" = "$commit" ] || fail "the tag $version does not point at HEAD"
	if [ -z "$build_number" ]; then
		[ "$(git -C "$root" rev-parse --is-shallow-repository)" = false ] \
			|| fail "the clone is shallow: fetch the whole history or give BUILD_NUMBER"
		# As in the Makefile.
		build_number=$(printf '1%07d' "$(git -C "$root" rev-list --count HEAD)")
	fi
else
	commit=${RELEASE_COMMIT:-}
	[ -n "$commit" ] && [ -n "$build_number" ] || fail "there is no .git: give RELEASE_COMMIT and BUILD_NUMBER"
	[[ "$commit" =~ ^[0-9a-f]{7,40}$ ]] || fail "RELEASE_COMMIT is not a commit hash"
fi
[[ "$build_number" =~ ^[0-9]{8}$ ]] && [ "$build_number" != 00000000 ] \
	|| fail "BUILD_NUMBER must be 8 digits and not 00000000"

# make app builds without the city table. A release must hold it.
[ -f data/built/geocity.pdat ] || fail "data/built/geocity.pdat is missing: build it with make data and GEO_CITY_SRC"

# Words that must not appear in output, one per line.
secrets=$(printf '%s\n' "$SIGN_ID" "${NOTARY_KEY:-}" "${NOTARY_KEY_ID:-}" "${NOTARY_ISSUER:-}" "${INSTALLER_ID:-}" "$monitor_profile" "$app_profile" "$filter_profile")

# mask copies stdin to stdout with each secret replaced by <hidden>. A tool may also
# name the whole identity when it was given only a part or a hash of it.
mask() {
	SECRETS=$secrets awk '
	BEGIN { n = split(ENVIRON["SECRETS"], all, "\n") }
	{
		line = $0
		for (i = 1; i <= n; i++) {
			if (all[i] == "") continue
			out = ""
			while ((p = index(line, all[i])) > 0) {
				out = out substr(line, 1, p - 1) "<hidden>"
				line = substr(line, p + length(all[i]))
			}
			line = out line
		}
		gsub(/Developer ID (Application|Installer): .*/, "<hidden>", line)
		print line
	}'
}

tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-release.XXXXXX")
mnt=""
rwmounted=no
publishing=no
# RELEASE_VOLUMES is for release-test.sh only.
volname="Preen $version"
volpath="${RELEASE_VOLUMES:-/Volumes}/$volname"
published=()
cleanup() {
	if [ "$rwmounted" = yes ]; then hdiutil detach "$volpath" -force -quiet >/dev/null 2>&1 || true; fi
	if [ -n "$mnt" ]; then hdiutil detach "$mnt" -quiet >/dev/null 2>&1 || hdiutil detach "$mnt" -force -quiet >/dev/null 2>&1 || true; fi
	# A move that stopped half way leaves nothing behind.
	if [ "$publishing" = yes ]; then rm -f "${published[@]}"; fi
	rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# run LABEL CMD...: run a command, hide secrets in its output, fail with its status.
run() {
	local label=$1; shift
	local rc=0
	"$@" >"$tmp/out.log" 2>&1 || rc=$?
	mask <"$tmp/out.log" | tail -n "${TAIL:-15}"
	[ "$rc" -eq 0 ] || fail "$label failed (status $rc)"
}

app=build/Preen.app
name=Preen-$version$suffix
mkdir -p "$tmp/out"
dmg=$tmp/out/$name.dmg

echo "== Checking the notices"
run "swift package resolve" swift package resolve --package-path app
run "make-notices" "$here/make-notices.sh" "$tmp/notices"
cmp -s "$tmp/notices" THIRD-PARTY-NOTICES \
	|| fail "THIRD-PARTY-NOTICES is out of date: run app/Tools/make-notices.sh and commit it"

echo "== Building Preen $version"
args=(SIGN_ID="$SIGN_ID" VERSION="$version" BUILD_NUMBER="$build_number")
[ -z "$app_profile" ] || args+=(APP_PROFILE="$app_profile")
[ -z "$monitor_profile" ] || args+=(MONITOR_PROFILE="$monitor_profile")
[ -z "$filter_profile" ] || args+=(FILTER_PROFILE="$filter_profile")
TAIL=8 run "make app" make app "${args[@]}"
monitor="not in (no profiles)"
[ -z "$filter_profile" ] || monitor="not in (no MONITOR_PROFILE)"
if [ -n "$monitor_profile" ]; then
	[ -d "$app/Contents/Library/SystemExtensions/dev.koushamad.preen.monitor.systemextension" ] \
		|| fail "the profiles are set, but the app has no monitor"
	monitor=in
fi
echo "real-time protection: $monitor"
# The app holds the filter exactly when it was asked for.
filterdir=$app/Contents/Library/SystemExtensions/dev.koushamad.preen.network.systemextension
filter="not in (no profile)"
if [ -n "$filter_profile" ]; then
	[ -d "$filterdir" ] || fail "FILTER_PROFILE is set, but the app has no network filter"
	filter=in
else
	[ ! -e "$filterdir" ] || fail "FILTER_PROFILE is not set, but the app has the network filter"
fi
echo "network filter: $filter"

echo "== Checking the bundle"
run "check-bundle" "$here/check-bundle.sh" "$app"
run "check-requirements" "$here/check-requirements.sh" "$app"
# The checks above let an ad hoc or a development signature pass. Nothing here is printed.
signature=$(codesign -dvv "$app" 2>&1) || fail "cannot read the signature of the app"
grep -q '^Authority=Developer ID Application:' <<<"$signature" \
	|| fail "the app is not signed by a Developer ID Application identity"
team=$(sed -n 's/^TeamIdentifier=//p' <<<"$signature")
case "$team" in ""|"not set") fail "the app is signed without a team" ;; esac
[ "$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$app/Contents/Info.plist")" = "$version" ] \
	|| fail "the app's version is not $version"

echo "== Making the disk image"
stage=$tmp/stage
mkdir -p "$stage"
ditto "$app" "$stage/Preen.app"
ln -s /Applications "$stage/Applications"
# The image is built read-write first, so Finder can set its window. Then it is
# converted to the compressed read-only image.
run "installer art" swift "$here/make-installer-art.swift" "$tmp/art"
[ ! -e "$volpath" ] || fail "$volpath is already mounted: eject it first"
rm -f "$tmp/rw.dmg" "$tmp/image.dmg"
run "hdiutil create" hdiutil create -quiet -volname "$volname" -srcfolder "$stage" -format UDRW -fs HFS+ -ov "$tmp/rw.dmg"
run "hdiutil attach (read-write)" hdiutil attach -readwrite -noverify -noautoopen -quiet "$tmp/rw.dmg"
rwmounted=yes
[ -d "$volpath/Preen.app" ] || fail "the read-write image did not mount at $volpath"
layout_rc=0
"$here/dmg-layout.sh" "$volpath" "$tmp/art" || layout_rc=$?
case "$layout_rc" in
	0) echo "disk image window layout: set" ;;
	3) echo "the image has no window layout: Finder scripting was not allowed" ;;
	*) echo "the image has no window layout: the layout step failed (status $layout_rc)" ;;
esac
sync
n=0
until hdiutil detach "$volpath" -quiet >/dev/null 2>&1; do
	n=$((n + 1))
	[ "$n" -lt 5 ] || { hdiutil detach "$volpath" -force -quiet >/dev/null 2>&1 || fail "could not unmount the read-write image"; break; }
	sleep 2
done
rwmounted=no
run "hdiutil convert" hdiutil convert "$tmp/rw.dmg" -quiet -format UDZO -imagekey zlib-level=9 -o "$tmp/image.dmg"
rm -f "$tmp/rw.dmg"
run "codesign" codesign --force --timestamp -s "$SIGN_ID" "$tmp/image.dmg"
run "codesign verify" codesign --verify --strict "$tmp/image.dmg"
mv "$tmp/image.dmg" "$dmg"
run "hdiutil verify" hdiutil verify -quiet "$dmg"

# notarize <file> <label>: send the file to Apple, wait, staple and validate.
notarize() {
	local file=$1 label=$2 rc=0 status sub
	echo "== Notarizing the $label (this waits for Apple)"
	xcrun notarytool submit "$file" --key "$NOTARY_KEY" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER" \
		--wait --output-format plist >"$tmp/notary.plist" 2>"$tmp/notary.err" || rc=$?
	mask <"$tmp/notary.err" | tail -n 5 >&2
	status=$(plutil -extract status raw -o - "$tmp/notary.plist" 2>/dev/null || true)
	sub=$(plutil -extract id raw -o - "$tmp/notary.plist" 2>/dev/null || true)
	if [ "$rc" -ne 0 ] || [ "$status" != "Accepted" ]; then
		echo "release: $label notarization status: ${status:-unknown}" >&2
		if [ -n "$sub" ]; then
			xcrun notarytool log "$sub" --key "$NOTARY_KEY" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER" 2>&1 | mask >&2 || true
		fi
		fail "$label notarization was not accepted"
	fi
	echo "notarization: Accepted"
	run "stapler staple ($label)" xcrun stapler staple "$file"
	run "stapler validate ($label)" xcrun stapler validate "$file"
}

notarized=no
if [ "$unnotarized" = no ]; then
	notarize "$dmg" image
	run "spctl (image)" spctl --assess --type open --context context:primary-signature "$dmg"
	notarized=yes
else
	echo "== Not notarized (UNNOTARIZED=1): this image will be blocked on other Macs."
fi

echo "== Checking the image"
mnt=$tmp/mnt
mkdir -p "$mnt"
run "hdiutil attach" hdiutil attach -readonly -nobrowse -noautoopen -quiet -mountpoint "$mnt" "$dmg"
[ -d "$mnt/Preen.app" ] || fail "the image has no Preen.app"
[ -d "$mnt/.background" ] || echo "note: the image has no .background folder"
[ -L "$mnt/Applications" ] && [ "$(readlink "$mnt/Applications")" = /Applications ] || fail "the image has no link to /Applications"
run "check-bundle on the image" "$here/check-bundle.sh" "$mnt/Preen.app"
if [ "$notarized" = yes ]; then
	run "spctl" spctl --assess --type execute --verbose=2 "$mnt/Preen.app"
fi
hdiutil detach "$mnt" -quiet >/dev/null 2>&1 || hdiutil detach "$mnt" -force -quiet >/dev/null 2>&1 || fail "could not unmount the image"
mnt=""

pkgfile=""
if [ -n "${INSTALLER_ID:-}" ]; then
	echo "== Making the installer package"
	TAIL=12 run "make-pkg" "$here/make-pkg.sh" "$version" "$app" "$tmp/pkg"
	pkgfile=$tmp/out/$name.pkg
	mv "$tmp/pkg/Preen-$version.pkg" "$pkgfile"
	if [ "$notarized" = yes ]; then
		notarize "$pkgfile" package
		run "spctl (package)" spctl --assess --type install "$pkgfile"
	else
		echo "== The package is not notarized: macOS will warn on other Macs."
	fi
fi

# Stapling changes a file, so the checksums are taken now.
for f in "$dmg" ${pkgfile:+"$pkgfile"}; do
	sum=$(shasum -a 256 "$f" | awk '{print $1}')
	printf '%s  %s\n' "$sum" "$(basename "$f")" >"$f.sha256"
done

# Every check has passed: only now do the files get their names.
for f in "$tmp/out/"*; do published+=("build/$(basename "$f")"); done
mkdir -p build
publishing=yes
for f in "$tmp/out/"*; do mv -f "$f" build/; done
publishing=no
dmg=build/$name.dmg
[ -z "$pkgfile" ] || pkgfile=build/$name.pkg
hash=$(awk '{print $1}' "$dmg.sha256")
size=$(stat -f %z "$dmg")

echo
echo "version:   $version"
echo "commit:    $commit"
echo "build:     $build_number"
[ ! -f data/built/geocity.pdat ] || echo "geocity:   $(shasum -a 256 data/built/geocity.pdat | awk '{print $1}')"
echo "monitor:   $monitor"
echo "filter:    $filter"
echo "image:     $root/$dmg"
echo "size:      $size bytes"
echo "sha256:    $hash"
echo "notarized: $notarized"
if [ -n "$pkgfile" ]; then
	echo
	echo "package:   $root/$pkgfile"
	echo "size:      $(stat -f %z "$pkgfile") bytes"
	echo "sha256:    $(awk '{print $1}' "$pkgfile.sha256")"
	echo "notarized: $notarized"
else
	echo
	echo "no installer package made"
fi
