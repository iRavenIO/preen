#!/bin/sh
# Checks the system extension of the monitor, and by its
# name the one of the network filter.
# Usage: check-monitor.sh <extension> <build number> [--unsigned]
# --unsigned is for the extension as `make monitor` leaves it. Without it the
# signature, the entitlements and the profile are checked too. No team id is printed.
set -eu
fail() { echo "monitor-check: $1" >&2; exit 1; }
[ $# -eq 2 ] || [ $# -eq 3 ] || fail "usage: check-monitor.sh <extension> <build number> [--unsigned]"
ext=${1%/}
build=$2
signed=yes
if [ $# -eq 3 ]; then
	[ "$3" = "--unsigned" ] || fail "unknown argument: $3"
	signed=no
fi
case "$build" in
	[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]) ;;
	*) fail "the build number is not 8 digits: $build" ;;
esac
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-monitor.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

case "${ext##*/}" in
	dev.koushamad.preen.network.systemextension)
		id=dev.koushamad.preen.network
		title="Preen Network Filter"
		framework=NetworkExtension ;;
	*)
		id=dev.koushamad.preen.monitor
		title="Preen Monitor"
		framework=libEndpointSecurity ;;
esac
bin=$ext/Contents/MacOS/$id
info=$ext/Contents/Info.plist
profile=$ext/Contents/embedded.provisionprofile

# The layout, exactly.
[ -d "$ext" ] && [ ! -L "$ext" ] || fail "not a directory: the extension"
[ -z "$(find "$ext" ! -type d ! -type f)" ] || fail "the extension holds a link or a special file"
{
	printf '%s\n' . ./Contents ./Contents/Info.plist ./Contents/MacOS "./Contents/MacOS/$id"
	if [ "$signed" = yes ]; then
		printf '%s\n' ./Contents/_CodeSignature ./Contents/_CodeSignature/CodeResources ./Contents/embedded.provisionprofile
	fi
} | LC_ALL=C sort > "$tmp/want-files"
(cd "$ext" && find . | LC_ALL=C sort) > "$tmp/files"
cmp -s "$tmp/want-files" "$tmp/files" || fail "the extension does not have exactly the expected files"
[ -f "$info" ] && [ -f "$bin" ] && [ -x "$bin" ] || fail "Info.plist or the program is missing or not executable"

archs=$(lipo -archs "$bin" 2>/dev/null | tr ' ' '\n' | LC_ALL=C sort | tr '\n' ' ')
[ "$archs" = "arm64 x86_64 " ] || fail "the program is not built for both architectures: $archs"

# The signature comes before the Info.plist: the filter's service name holds its team.
mark=@TEAM@
if [ "$signed" = yes ]; then
	# make filter leaves the mark there; a signed extension never holds it.
	if plutil -p "$info" 2>/dev/null | grep -q '@TEAM@'; then
		fail "Info.plist still holds @TEAM@"
	fi
	codesign --verify --strict "$ext" >/dev/null 2>&1 || fail "codesign verify failed"
	codesign -dv "$ext" > "$tmp/sig" 2>&1 || fail "no signature"
	[ "$(sed -n 's/^Identifier=//p' "$tmp/sig")" = "$id" ] || fail "wrong identifier"
	team=$(sed -n 's/^TeamIdentifier=//p' "$tmp/sig")
	case "$team" in ""|"not set") fail "signed ad hoc: no team" ;; esac
	case "$(sed -n 's/^CodeDirectory.*flags=\([^ ]*\).*/\1/p' "$tmp/sig")" in
		*runtime*) ;;
		*) fail "hardened runtime is off" ;;
	esac
	mark=$team
fi

# The Info.plist.
plutil -lint "$info" >/dev/null 2>&1 || fail "Info.plist is not valid"
pb() { /usr/libexec/PlistBuddy -c "Print :$1" "$info" 2>/dev/null; }
# With it macOS holds every program start at boot until the monitor is ready.
if pb NSEndpointSecurityEarlyBoot >/dev/null; then
	fail "Info.plist sets NSEndpointSecurityEarlyBoot"
fi
got=$(pb CFBundleVersion) || fail "Info.plist has no CFBundleVersion"
[ "$got" = "$build" ] || fail "CFBundleVersion is not $build"
version=$(pb CFBundleShortVersionString) || fail "Info.plist has no CFBundleShortVersionString"
case "$version" in ""|*[!A-Za-z0-9._+-]*) fail "CFBundleShortVersionString is not a version" ;; esac
cat > "$tmp/want.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>$id</string>
<key>CFBundleExecutable</key><string>$id</string>
<key>CFBundleName</key><string>$title</string>
<key>CFBundleDisplayName</key><string>$title</string>
<key>CFBundlePackageType</key><string>SYSX</string>
<key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
<key>CFBundleShortVersionString</key><string>$version</string>
<key>CFBundleVersion</key><string>$build</string>
<key>LSMinimumSystemVersion</key><string>14.0</string>
<key>NSHumanReadableCopyright</key><string>Copyright 2026 iRaven. Licensed under the Apache License 2.0.</string>
PLIST
if [ "$framework" = NetworkExtension ]; then
	# The name begins with the app group of the team, as macOS wants. @TEAM@ stays until it is signed.
	cat >> "$tmp/want.plist" <<PLIST
<key>NSSystemExtensionUsageDescription</key><string>Preen Network Filter lets you block an app from the network. It sees which app connects and where to, never what is sent.</string>
<key>NetworkExtension</key><dict>
<key>NEMachServiceName</key><string>$mark.$id</string>
<key>NEProviderClasses</key><dict>
<key>com.apple.networkextension.filter-data</key><string>PreenFilterProvider</string>
</dict></dict>
</dict></plist>
PLIST
else
	cat >> "$tmp/want.plist" <<PLIST
<key>NSSystemExtensionUsageDescription</key><string>Preen Monitor checks programs before they start and files when they change, and stops known harmful software.</string>
<key>NSEndpointSecurityMachServiceName</key><string>$id.xpc</string>
</dict></plist>
PLIST
fi
plutil -p "$tmp/want.plist" > "$tmp/want-info"
plutil -p "$info" > "$tmp/info"
cmp -s "$tmp/want-info" "$tmp/info" || fail "Info.plist does not have exactly the expected keys and values"

# Not one of Preen's other programs: in the build folder, or in the app around the extension.
sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
dir=$(dirname "$ext")
mine=$(sum "$bin")
for other in "$dir/window-app" "$dir/preen" "$dir/preen-helper" \
	"$dir/../../MacOS/Preen" "$dir/../../MacOS/preen-helper" "$dir/../../Helpers/preen"; do
	[ -f "$other" ] || continue
	[ "$(sum "$other")" != "$mine" ] || fail "the program is the same file as another program of Preen"
done
for a in arm64 x86_64; do
	otool -arch "$a" -L "$bin" > "$tmp/links"
	grep -q "/$framework\." "$tmp/links" || fail "the program does not link ${framework#lib} ($a)"
	if [ "$framework" = NetworkExtension ]; then
		# The name in Info.plist must be one the Objective-C runtime of the program knows.
		nm -arch "$a" "$bin" > "$tmp/symbols" 2>/dev/null || fail "cannot read the symbols ($a)"
		grep -q ' _OBJC_CLASS_\$_PreenFilterProvider$' "$tmp/symbols" || fail "the program has no class PreenFilterProvider ($a)"
	fi
	if grep -Eq 'AppKit|SwiftUI' "$tmp/links"; then
		fail "the program links AppKit or SwiftUI ($a)"
	fi
done

if [ "$signed" = no ]; then
	echo "monitor-check: ok (unsigned)"
	exit 0
fi

if [ "$framework" = NetworkExtension ]; then
	grant="<key>com.apple.developer.networking.networkextension</key><array><string>content-filter-provider-systemextension</string></array>
<key>com.apple.security.application-groups</key><array><string>$team.dev.koushamad.preen</string></array>"
	whose="of the network filter"
	count=four
else
	grant="<key>com.apple.developer.endpoint-security.client</key><true/>"
	whose="of the monitor"
	count=three
fi
cat > "$tmp/want.entitlements" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>com.apple.application-identifier</key><string>$team.$id</string>
<key>com.apple.developer.team-identifier</key><string>$team</string>
$grant
</dict></plist>
PLIST
codesign -d --entitlements - --xml "$ext" > "$tmp/entitlements" 2>/dev/null || fail "cannot read the entitlements"
plutil -p "$tmp/want.entitlements" > "$tmp/want-ent"
plutil -p "$tmp/entitlements" > "$tmp/ent" 2>/dev/null || fail "no entitlements"
cmp -s "$tmp/want-ent" "$tmp/ent" || fail "the entitlements are not exactly the $count $whose"
# check <entitlement key> [<value>]: the embedded profile grants it, and is of the signature's team.
check() {
	pteam=$("$here/check-profile.sh" --team "$profile" "$id" "$@") || fail "the embedded profile was refused"
	[ "$pteam" = "$team" ] || fail "the profile and the signature are of different teams"
}
if [ "$framework" = NetworkExtension ]; then
	check com.apple.developer.networking.networkextension content-filter-provider-systemextension
	check com.apple.security.application-groups '@TEAM@.dev.koushamad.preen'
else
	check com.apple.developer.endpoint-security.client
fi
echo "monitor-check: ok (signed)"
