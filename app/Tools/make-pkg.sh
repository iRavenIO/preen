#!/bin/bash
# Makes the installer package: <out folder>/Preen-<version>.pkg with its checksum.
#
# Usage: INSTALLER_ID=<identity> app/Tools/make-pkg.sh <version> <path to Preen.app> <out folder>
#
# INSTALLER_ID is a Developer ID Installer identity (a name or a hash).
# The app must pass check-bundle.sh and be signed with a team.
# The script needs no sudo. It writes only into the out folder and one temp folder that
# it removes. It never prints the identity.
set -euo pipefail

fail() { echo "make-pkg: $1" >&2; exit 1; }

[ $# -eq 3 ] || fail "usage: make-pkg.sh <version> <path to Preen.app> <out folder>"
version=$1
app=$2
outdir=$3
[[ "$outdir" = /* ]] || outdir=$PWD/$outdir
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "version must look like N.N.N, got: $version"
[ -n "${INSTALLER_ID:-}" ] || fail "INSTALLER_ID is not set: give a Developer ID Installer identity"
[ "$INSTALLER_ID" != "-" ] || fail "INSTALLER_ID is '-': a package needs a real identity"
[ -d "$app" ] || fail "no such app: $app"

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
src=$root/app/Bundle/pkg
cd "$root"

# mask copies stdin to stdout with the identity replaced by <hidden>. productbuild
# also prints the full name of the identity it found, so that line is hidden too.
mask() {
	sed -E -e 's/identity ".*" from keychain/identity "<hidden>" from keychain/' -e 's/Developer ID (Application|Installer): .*/<hidden>/' | SECRET0=$INSTALLER_ID awk '
	{
		line = $0; s = ENVIRON["SECRET0"]; out = ""
		while (s != "" && (p = index(line, s)) > 0) {
			out = out substr(line, 1, p - 1) "<hidden>"
			line = substr(line, p + length(s))
		}
		print out line
	}'
}

tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-pkg.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# run LABEL CMD...: run a command, hide the identity in its output, fail with its status.
run() {
	local label=$1; shift
	local rc=0
	"$@" >"$tmp/out.log" 2>&1 || rc=$?
	mask <"$tmp/out.log" | tail -n "${TAIL:-15}"
	[ "$rc" -eq 0 ] || fail "$label failed (status $rc)"
}

echo "== Checking the app"
run "check-bundle" "$here/check-bundle.sh" "$app"
run "codesign verify" codesign --verify --deep --strict "$app"
team=$(codesign -dv "$app" 2>&1 | sed -n 's/^TeamIdentifier=//p')
case "$team" in ""|"not set") fail "the app is not signed with a team (ad hoc)" ;; esac
[ "$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$app/Contents/Info.plist")" = "$version" ] \
	|| fail "the app's version is not $version"

echo "== Making the package"
# The component is Preen.app only. It is not relocatable, not version checked, and an
# older copy is replaced.
stage=$tmp/root
mkdir -p "$stage"
ditto "$app" "$stage/Preen.app"
cat >"$tmp/component.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<array>
	<dict>
		<key>RootRelativeBundlePath</key>
		<string>Preen.app</string>
		<key>BundleIsRelocatable</key>
		<false/>
		<key>BundleIsVersionChecked</key>
		<false/>
		<key>BundleHasStrictIdentifier</key>
		<true/>
		<key>BundleOverwriteAction</key>
		<string>upgrade</string>
	</dict>
</array>
</plist>
PLIST
mkdir -p "$tmp/pkgs" "$tmp/resources" "$tmp/scripts"
# pkgbuild takes every file of the folder, so only the two scripts are handed to it.
cp -p "$src/scripts/preinstall" "$src/scripts/postinstall" "$tmp/scripts/"
run "pkgbuild" pkgbuild --root "$stage" --component-plist "$tmp/component.plist" \
	--install-location /Applications --identifier dev.koushamad.preen.pkg --version "$version" \
	--scripts "$tmp/scripts" --ownership recommended "$tmp/pkgs/Preen.pkg"
cp "$src/welcome.html" "$src/conclusion.html" "$tmp/resources/"
# The pictures for the Installer window are drawn now, not kept in the repository.
run "installer art" swift "$here/make-installer-art.swift" "$tmp/art"
cp "$tmp/art/installer-background.png" "$tmp/art/installer-background-dark.png" "$tmp/resources/"

pkg=$outdir/Preen-$version.pkg
mkdir -p "$outdir"
rm -f "$pkg" "$pkg.sha256"
run "productbuild" productbuild --distribution "$src/distribution.xml" --resources "$tmp/resources" \
	--package-path "$tmp/pkgs" --version "$version" --sign "$INSTALLER_ID" --timestamp "$tmp/Preen-$version.pkg"
mv "$tmp/Preen-$version.pkg" "$pkg"

echo "== Checking the package"
pkgutil --check-signature "$pkg" >"$tmp/sig.txt" 2>&1 || fail "pkgutil --check-signature failed"
grep -q "Developer ID Installer" "$tmp/sig.txt" || fail "the package is not signed by a Developer ID Installer"
echo "signature: Developer ID Installer"

pkgutil --expand-full "$pkg" "$tmp/expanded" >/dev/null 2>&1 || fail "cannot expand the package"
payload=$(find "$tmp/expanded" -type d -name Payload -maxdepth 2 | head -n 1)
[ -n "$payload" ] || fail "the package has no payload"
[ "$(ls -A "$payload" | wc -l | tr -d ' ')" = 1 ] && [ -d "$payload/Preen.app" ] || fail "the payload is not exactly Preen.app"
codesign --verify --deep --strict "$payload/Preen.app" || fail "the packed app fails codesign verify"
run "check-bundle on the packed app" "$here/check-bundle.sh" "$payload/Preen.app"
scripts=$(dirname "$payload")/Scripts
for s in preinstall postinstall; do
	[ -f "$scripts/$s" ] && [ -x "$scripts/$s" ] || fail "script $s is missing or not executable"
done
[ ! -e "$scripts/README.md" ] || fail "the README of the scripts is in the package"
for r in installer-background.png installer-background-dark.png welcome.html conclusion.html; do
	[ -f "$tmp/expanded/Resources/$r" ] || [ -f "$tmp/expanded/Resources/en.lproj/$r" ] || fail "the package has no $r"
done
echo "payload: Preen.app only, signature intact, scripts present"

hash=$(shasum -a 256 "$pkg" | awk '{print $1}')
printf '%s  %s\n' "$hash" "$(basename "$pkg")" >"$pkg.sha256"
size=$(stat -f %z "$pkg")
echo
echo "package: $pkg"
echo "size:    $size bytes"
echo "sha256:  $hash"
