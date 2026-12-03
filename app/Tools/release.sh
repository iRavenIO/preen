#!/bin/bash
# Makes the files people download: build/Preen-<version>.dmg and, when INSTALLER_ID
# is set, build/Preen-<version>.pkg.
#
# Usage: SIGN_ID=<identity> [INSTALLER_ID=<identity>] [BUILD_NUMBER=<n>] \
#        [NOTARY_KEY=<key file> NOTARY_KEY_ID=<id> NOTARY_ISSUER=<id>] \
#        app/Tools/release.sh <version>
#
# Run it from a clean checkout or export of the commit to release.
# SIGN_ID is a Developer ID Application identity (a name or a hash). The three
# NOTARY_ variables are the App Store Connect API key file, its key id and the
# issuer id. Without all three the image is not notarized and other Macs block it.
#
# INSTALLER_ID is a Developer ID Installer identity. Without it no installer package is made.
#
# The script needs no sudo. It writes only under build/ and one temp folder that
# it removes. It never prints the identity, the key id or the issuer id.
set -euo pipefail

fail() { echo "release: $1" >&2; exit 1; }

version=${1:-}
[ $# -eq 1 ] || fail "usage: release.sh <version>   (for example 0.1.0)"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "version must look like N.N.N, got: $version"

[ -n "${SIGN_ID:-}" ] || fail "SIGN_ID is not set: give a Developer ID Application identity"
[ "$SIGN_ID" != "-" ] || fail "SIGN_ID is '-' (ad hoc): a release needs a real identity"

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
cd "$root"

# Words that must not appear in output.
secrets=("$SIGN_ID" "${NOTARY_KEY_ID:-}" "${NOTARY_ISSUER:-}" "${INSTALLER_ID:-}")

# mask copies stdin to stdout with each secret replaced by <hidden>.
mask() {
	SECRET0=${secrets[0]} SECRET1=${secrets[1]} SECRET2=${secrets[2]} SECRET3=${secrets[3]} awk '
	BEGIN { n = 0; for (i = 0; i < 4; i++) { s = ENVIRON["SECRET" i]; if (s != "") w[n++] = s } }
	{
		line = $0
		for (i = 0; i < n; i++) {
			out = ""
			while ((p = index(line, w[i])) > 0) {
				out = out substr(line, 1, p - 1) "<hidden>"
				line = substr(line, p + length(w[i]))
			}
			line = out line
		}
		print line
	}'
}

tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-release.XXXXXX")
mnt=""
rwmounted=no
cleanup() {
	if [ "$rwmounted" = yes ]; then hdiutil detach "/Volumes/Preen $version" -force -quiet >/dev/null 2>&1 || true; fi
	if [ -n "$mnt" ]; then hdiutil detach "$mnt" -quiet >/dev/null 2>&1 || hdiutil detach "$mnt" -force -quiet >/dev/null 2>&1 || true; fi
	rm -rf "$tmp"
}
trap cleanup EXIT INT TERM

# run LABEL CMD...: run a command, hide secrets in its output, fail with its status.
run() {
	local label=$1; shift
	local rc=0
	"$@" >"$tmp/out.log" 2>&1 || rc=$?
	mask <"$tmp/out.log" | tail -n "${TAIL:-15}"
	[ "$rc" -eq 0 ] || fail "$label failed (status $rc)"
}

app=build/Preen.app
dmg=build/Preen-$version.dmg

echo "== Building Preen $version"
args=(SIGN_ID="$SIGN_ID" VERSION="$version")
[ -z "${BUILD_NUMBER:-}" ] || args+=(BUILD_NUMBER="$BUILD_NUMBER")
TAIL=8 run "make app" make app "${args[@]}"

echo "== Checking the bundle"
run "check-bundle" "$here/check-bundle.sh" "$app"
run "check-requirements" "$here/check-requirements.sh" "$app"
[ "$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$app/Contents/Info.plist")" = "$version" ] \
	|| fail "the app's version is not $version"

echo "== Making the disk image"
stage=$tmp/stage
mkdir -p "$stage"
ditto "$app" "$stage/Preen.app"
ln -s /Applications "$stage/Applications"
# The image is built read-write first, so Finder can set its window. Then it is
# converted to the compressed read-only image.
run "raven" swift "$here/make-icon.swift" --raven "$tmp/raven.png" 1024
run "installer art" swift "$here/make-installer-art.swift" "$tmp/art" "$tmp/raven.png"
volname="Preen $version"
volpath="/Volumes/$volname"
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
mkdir -p build
rm -f "$dmg" "$dmg.sha256"
mv "$tmp/image.dmg" "$dmg"
run "hdiutil verify" hdiutil verify -quiet "$dmg"

notarized=no
if [ -n "${NOTARY_KEY:-}" ] && [ -n "${NOTARY_KEY_ID:-}" ] && [ -n "${NOTARY_ISSUER:-}" ]; then
	[ -f "$NOTARY_KEY" ] || fail "NOTARY_KEY is not a file"
	echo "== Notarizing (this waits for Apple)"
	rc=0
	xcrun notarytool submit "$dmg" --key "$NOTARY_KEY" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER" \
		--wait --output-format plist >"$tmp/notary.plist" 2>"$tmp/notary.err" || rc=$?
	mask <"$tmp/notary.err" | tail -n 5 >&2
	status=$(plutil -extract status raw -o - "$tmp/notary.plist" 2>/dev/null || true)
	sub=$(plutil -extract id raw -o - "$tmp/notary.plist" 2>/dev/null || true)
	if [ "$rc" -ne 0 ] || [ "$status" != "Accepted" ]; then
		echo "release: notarization status: ${status:-unknown}" >&2
		if [ -n "$sub" ]; then
			xcrun notarytool log "$sub" --key "$NOTARY_KEY" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER" 2>&1 | mask >&2 || true
		fi
		fail "notarization was not accepted"
	fi
	echo "notarization: Accepted"
	run "stapler staple" xcrun stapler staple "$dmg"
	run "stapler validate" xcrun stapler validate "$dmg"
	notarized=yes
else
	echo "== Not notarized: this image will be blocked on other Macs."
	echo "   Set NOTARY_KEY, NOTARY_KEY_ID and NOTARY_ISSUER to notarize."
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

pkgnote="no installer package made"
pkgfile=""
pkgnotarized=no
if [ -n "${INSTALLER_ID:-}" ]; then
	echo "== Making the installer package"
	TAIL=12 run "make-pkg" "$here/make-pkg.sh" "$version" "$app"
	pkgfile=build/Preen-$version.pkg
	if [ "$notarized" = yes ]; then
		echo "== Notarizing the package (this waits for Apple)"
		rc=0
		xcrun notarytool submit "$pkgfile" --key "$NOTARY_KEY" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER" \
			--wait --output-format plist >"$tmp/notary-pkg.plist" 2>"$tmp/notary-pkg.err" || rc=$?
		mask <"$tmp/notary-pkg.err" | tail -n 5 >&2
		status=$(plutil -extract status raw -o - "$tmp/notary-pkg.plist" 2>/dev/null || true)
		sub=$(plutil -extract id raw -o - "$tmp/notary-pkg.plist" 2>/dev/null || true)
		if [ "$rc" -ne 0 ] || [ "$status" != "Accepted" ]; then
			echo "release: package notarization status: ${status:-unknown}" >&2
			if [ -n "$sub" ]; then
				xcrun notarytool log "$sub" --key "$NOTARY_KEY" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER" 2>&1 | mask >&2 || true
			fi
			fail "package notarization was not accepted"
		fi
		echo "notarization: Accepted"
		run "stapler staple (pkg)" xcrun stapler staple "$pkgfile"
		run "stapler validate (pkg)" xcrun stapler validate "$pkgfile"
		pkgnotarized=yes
		# Stapling changes the file, so write the checksum again.
		printf '%s  %s\n' "$(shasum -a 256 "$pkgfile" | awk '{print $1}')" "$(basename "$pkgfile")" >"$pkgfile.sha256"
	else
		echo "== The package is not notarized: macOS will warn on other Macs."
	fi
	pkgnote=""
fi

hash=$(shasum -a 256 "$dmg" | awk '{print $1}')
printf '%s  %s\n' "$hash" "$(basename "$dmg")" >"$dmg.sha256"
size=$(stat -f %z "$dmg")

echo
echo "image:     $root/$dmg"
echo "size:      $size bytes"
echo "sha256:    $hash"
echo "notarized: $notarized"
if [ -n "$pkgfile" ]; then
	echo
	echo "package:   $root/$pkgfile"
	echo "size:      $(stat -f %z "$pkgfile") bytes"
	echo "sha256:    $(awk '{print $1}' "$pkgfile.sha256")"
	echo "notarized: $pkgnotarized"
else
	echo
	echo "$pkgnote"
fi
