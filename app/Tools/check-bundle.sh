#!/bin/sh
# Checks the layout, the root helper and the signature of build/Preen.app.
# With a system extension in the app, the monitor's or the network filter's, it checks that too.
# Usage: check-bundle.sh [app] [expected-build-number]
# The build number may also be given as PREEN_EXPECT_BUILD. It is compared with
# the app's CFBundleVersion and the helper's embedded Info.plist. No team id is
# ever printed.
set -eu
app=${1:-build/Preen.app}
expect=${2:-${PREEN_EXPECT_BUILD:-}}
fail() { echo "app-check: $1" >&2; exit 1; }
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-check.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

# The data in the app: exactly the kinds that BUILT_IN in the Makefile names.
kinds=$(sed -n 's/^BUILT_IN := //p' "$here/../../Makefile")
[ -n "$kinds" ] || fail "the Makefile has no BUILT_IN line"
for k in $kinds; do
	# A source tree without the city table builds an app without it.
	if [ "$k" = geocity ] && [ ! -f "$here/../../data/built/$k.pdat" ] && [ ! -f "$app/Contents/Resources/data/$k.pdat" ]; then
		echo "No city table: the map shows countries only."
		continue
	fi
	[ -f "$app/Contents/Resources/data/$k.pdat" ] || fail "missing: Contents/Resources/data/$k.pdat"
	# Once built in the source tree, the app must carry that file.
	built=$here/../../data/built/$k.pdat
	[ ! -f "$built" ] || cmp -s "$built" "$app/Contents/Resources/data/$k.pdat" \
		|| fail "not the built one: Contents/Resources/data/$k.pdat"
done
for f in $(ls -A "$app/Contents/Resources/data"); do
	case " $kinds " in
		*" ${f%.pdat} "*) [ "$f" != "${f%.pdat}" ] && continue ;;
	esac
	fail "not a built-in kind: Contents/Resources/data/$f"
done

helper=$app/Contents/MacOS/preen-helper
engine=$app/Contents/Helpers/preen
main=$app/Contents/MacOS/Preen
daemon=$app/Contents/Library/LaunchDaemons/dev.koushamad.preen.helper.plist

# No further program: what is missing is named below.
for f in $(ls -A "$app/Contents/MacOS" 2>/dev/null); do
	case "$f" in Preen|preen-helper) ;; *) fail "not a program of Preen: Contents/MacOS/$f" ;; esac
done
for f in $(ls -A "$app/Contents/Helpers" 2>/dev/null); do
	[ "$f" = preen ] || fail "not a program of Preen: Contents/Helpers/$f"
done

for f in Contents/MacOS/Preen Contents/MacOS/preen-helper Contents/Helpers/preen; do
	[ -x "$app/$f" ] || fail "missing or not executable: $f"
	archs=$(lipo -archs "$app/$f")
	case "$archs" in *arm64*) ;; *) fail "$f lacks arm64 ($archs)" ;; esac
	case "$archs" in *x86_64*) ;; *) fail "$f lacks x86_64 ($archs)" ;; esac
done
for f in Contents/Info.plist Contents/Resources/Preen.icns Contents/Library/LaunchDaemons/dev.koushamad.preen.helper.plist \
	Contents/Resources/LICENSE Contents/Resources/NOTICE Contents/Resources/THIRD-PARTY-NOTICES; do
	[ -f "$app/$f" ] || fail "missing: $f"
done
plutil -lint "$app/Contents/Info.plist" >/dev/null || fail "Info.plist is not valid"
id=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$app/Contents/Info.plist")
[ "$id" = "dev.koushamad.preen" ] || fail "bundle id is $id"
# The app that everybody downloads talks to Preen's server alone. A build for companies is checked with SERVER_CHOICE=1.
choice=$(/usr/libexec/PlistBuddy -c 'Print :PreenServerChoice' "$app/Contents/Info.plist" 2>/dev/null) || choice=no
case "${SERVER_CHOICE:-}:$choice" in 1:true|:no|0:no) ;; *) fail "the choice of the server is '$choice', and SERVER_CHOICE is '${SERVER_CHOICE:-}'" ;; esac
appbuild=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleVersion' "$app/Contents/Info.plist")
case "$appbuild" in
	[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]) ;;
	*) fail "the app's CFBundleVersion is not 8 digits: $appbuild" ;;
esac
if [ -n "$expect" ] && [ "$appbuild" != "$expect" ]; then
	fail "the app's CFBundleVersion is $appbuild, expected $expect"
fi

# The helper's embedded Info.plist, read from the thin arm64 slice.
lipo "$helper" -thin arm64 -output "$tmp/helper-arm64" || fail "cannot take the arm64 slice of the helper"
launchctl plist __TEXT,__info_plist "$tmp/helper-arm64" > "$tmp/helper-info.plist" 2>/dev/null \
	|| fail "the helper has no embedded Info.plist"
# launchctl prints the plist in the old text form, which plutil cannot read.
plkey() { sed -n "s/^[[:space:]]*\"$1\" = \"\(.*\)\";\$/\1/p" "$2"; }
hid=$(plkey CFBundleIdentifier "$tmp/helper-info.plist")
[ "$hid" = "dev.koushamad.preen.helper" ] || fail "the helper's embedded identifier is $hid"
hbuild=$(plkey CFBundleVersion "$tmp/helper-info.plist")
[ "$hbuild" = "$appbuild" ] || fail "the helper's build is $hbuild, the app's is $appbuild"
# The other slice must carry the same plist.
lipo "$helper" -thin x86_64 -output "$tmp/helper-x86_64" || fail "cannot take the x86_64 slice of the helper"
launchctl plist __TEXT,__info_plist "$tmp/helper-x86_64" > "$tmp/helper-info-x86.plist" 2>/dev/null \
	|| fail "the x86_64 slice of the helper has no embedded Info.plist"
cmp -s "$tmp/helper-info.plist" "$tmp/helper-info-x86.plist" || fail "the two slices of the helper embed different Info.plists"
# The build number the helper reports (-X main.build) is in the binary too.
strings -a "$tmp/helper-arm64" | grep -qx "$appbuild" || fail "the build number $appbuild is not linked into the helper"

# The launchd plist: valid, with exactly these keys.
plutil -lint "$daemon" >/dev/null || fail "the launchd plist is not valid"
keys=$(plutil -p "$daemon" | sed -n 's/^  "\([^"]*\)" =>.*/\1/p' | sort | tr '\n' ' ')
[ "$keys" = "AssociatedBundleIdentifiers BundleProgram Label MachServices ProcessType RunAtLoad " ] \
	|| fail "the launchd plist has the wrong keys: $keys"
pb() { /usr/libexec/PlistBuddy -c "$1" "$daemon" 2>/dev/null; }
[ "$(pb 'Print :Label')" = "dev.koushamad.preen.helper" ] || fail "launchd plist: wrong Label"
[ "$(pb 'Print :BundleProgram')" = "Contents/MacOS/preen-helper" ] || fail "launchd plist: wrong BundleProgram"
[ "$(pb 'Print :ProcessType')" = "Interactive" ] || fail "launchd plist: wrong ProcessType"
[ "$(pb 'Print :RunAtLoad')" = "true" ] || fail "the launchd plist does not set RunAtLoad"
[ "$(pb 'Print :MachServices:dev.koushamad.preen.helper')" = "true" ] || fail "launchd plist: wrong MachServices"
[ "$(pb 'Print :MachServices:dev.koushamad.preen.helper.monitor')" = "true" ] || fail "launchd plist: no monitor MachServices name"
[ "$(pb 'Print :MachServices:dev.koushamad.preen.helper.network')" = "true" ] || fail "launchd plist: no network filter MachServices name"
[ "$(pb 'Print :AssociatedBundleIdentifiers:0')" = "dev.koushamad.preen" ] || fail "launchd plist: wrong AssociatedBundleIdentifiers"
pb 'Print :AssociatedBundleIdentifiers:1' >/dev/null && fail "launchd plist: too many AssociatedBundleIdentifiers"
[ "$(pb 'Print :MachServices' | grep -c ' = ')" = "3" ] || fail "launchd plist: MachServices does not have exactly three names"

# The helper links no user interface framework.
if otool -L "$helper" | grep -Eq 'AppKit|SwiftUI'; then
	fail "the helper links AppKit or SwiftUI"
fi

# The three programs are three different programs. build/Preen and build/preen are one file on a Mac's
# usual file system, so one build step can overwrite the other.
if otool -L "$engine" | grep -q 'SwiftUI'; then
	fail "Contents/Helpers/preen is not the engine: it links SwiftUI"
fi
otool -L "$main" | grep -q 'SwiftUI' || fail "Contents/MacOS/Preen is not the window app: it does not link SwiftUI"
sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
[ "$(sum "$main")" != "$(sum "$engine")" ] || fail "the window app and the engine are the same file"
[ "$(sum "$helper")" != "$(sum "$engine")" ] || fail "the helper and the engine are the same file"
# The engine answers its version and exits; ten seconds is far more than it needs.
ver=$(perl -e 'alarm 10; exec @ARGV' "$engine" --version </dev/null 2>/dev/null | head -n 1 || true)
case "$ver" in
	"preen "*) ;;
	*) fail "the engine does not answer --version (got: ${ver:-nothing})" ;;
esac

# What the helper is built from (needs the source tree next to this script).
core=$here/../../core
if [ -d "$core" ]; then
	deps=$(cd "$core" && go list -deps ./cmd/preen-helper) || fail "go list failed"
	for bad in core/serve core/cmd/preen core/trash/recycle core/memory/appkit; do
		if printf '%s\n' "$deps" | grep -Eq "/$bad(/|\$)"; then
			fail "the helper depends on $bad"
		fi
	done
else
	echo "app-check: no core/ next to this script: skipped the dependency check"
fi

team_of() { codesign -dv "$1" 2>&1 | sed -n 's/^TeamIdentifier=//p'; }
flags_of() { codesign -dv "$1" 2>&1 | sed -n 's/^CodeDirectory.*flags=\([^ ]*\).*/\1/p'; }

codesign --verify --deep --strict "$app" || fail "codesign verify failed"
appteam=$(team_of "$app")

# Each system extension is in the app with its profile and the app's entitlements for it, or not at all.
extdir=$app/Contents/Library/SystemExtensions
monitor=dev.koushamad.preen.monitor.systemextension
filter=dev.koushamad.preen.network.systemextension
profile=$app/Contents/embedded.provisionprofile
codesign -d --entitlements - --xml "$app" > "$tmp/entitlements" 2>/dev/null || fail "cannot read the app's entitlements"
has() { [ -e "$extdir/$1" ] || [ -L "$extdir/$1" ]; }
held=""
names=""
if has $monitor; then held=$monitor names="the monitor"; fi
if has $filter; then held="$held $filter" names="${names:+$names and }the network filter"; fi
if [ -n "$held" ]; then
	case "$appteam" in ""|"not set") fail "the app is signed ad hoc and holds $names" ;; esac
	# The names sort in the order they are held.
	[ ! -L "$extdir" ] && [ "$(ls -A "$extdir" | LC_ALL=C sort | tr '\n' ' ')" = "$(echo $held) " ] \
		|| fail "SystemExtensions holds more than $names"
	short() { /usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$1/Contents/Info.plist"; }
	for name in $held; do
		case "$name" in "$monitor") what="the monitor" ;; *) what="the network filter" ;; esac
		ext=$extdir/$name
		"$here/check-monitor.sh" "$ext" "$appbuild" || fail "$what was refused"
		[ "$(short "$ext")" = "$(short "$app")" ] || fail "${what}'s version is not the app's"
		[ "$(team_of "$ext")" = "$appteam" ] || fail "the team differs on $what"
	done
	[ -f "$profile" ] && [ ! -L "$profile" ] || fail "the app has no profile"
	# allows <entitlement key> [<value>]
	allows() {
		pteam=$("$here/check-profile.sh" --team "$profile" dev.koushamad.preen "$@") || fail "the app's profile was refused"
		[ "$pteam" = "$appteam" ] || fail "the app's profile is of another team"
	}
	allows com.apple.developer.system-extension.install
	# Without a keychain group of its own the app cannot keep a sign-in.
	allows keychain-access-groups '@TEAM@.dev.koushamad.preen'
	more="" count=four
	if has $filter; then
		allows com.apple.developer.networking.networkextension content-filter-provider-systemextension
		allows com.apple.security.application-groups '@TEAM@.dev.koushamad.preen'
		more="<key>com.apple.developer.networking.networkextension</key><array><string>content-filter-provider-systemextension</string></array>
<key>com.apple.security.application-groups</key><array><string>$appteam.dev.koushamad.preen</string></array>"
		count=six
	fi
	cat > "$tmp/want.entitlements" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>com.apple.application-identifier</key><string>$appteam.dev.koushamad.preen</string>
<key>com.apple.developer.team-identifier</key><string>$appteam</string>
<key>com.apple.developer.system-extension.install</key><true/>
<key>keychain-access-groups</key><array><string>$appteam.dev.koushamad.preen</string></array>
$more
</dict></plist>
PLIST
	plutil -p "$tmp/want.entitlements" > "$tmp/want-ent"
	plutil -p "$tmp/entitlements" > "$tmp/ent" 2>/dev/null || fail "the app has no entitlements"
	cmp -s "$tmp/want-ent" "$tmp/ent" || fail "the app's entitlements are not exactly the $count"
else
	[ ! -e "$extdir" ] && [ ! -L "$extdir" ] || fail "a SystemExtensions folder without an extension of Preen"
	[ ! -e "$profile" ] && [ ! -L "$profile" ] || fail "a profile in an app without an extension"
	[ ! -s "$tmp/entitlements" ] || fail "entitlements on an app without an extension"
fi

case "$appteam" in
	""|"not set") echo "app-check: ok (ad hoc: no team checks)"; exit 0 ;;
esac
for f in "$main" "$helper" "$engine" "$app"; do
	case "$(flags_of "$f")" in *runtime*) ;; *) fail "hardened runtime is off on ${f#$app/}" ;; esac
	[ "$(team_of "$f")" = "$appteam" ] || fail "the team differs on ${f#$app/}"
done
[ "$(codesign -dv "$engine" 2>&1 | sed -n 's/^Identifier=//p')" = "dev.koushamad.preen.engine" ] || fail "wrong identifier on the engine"
[ "$(codesign -dv "$helper" 2>&1 | sed -n 's/^Identifier=//p')" = "dev.koushamad.preen.helper" ] || fail "wrong identifier on the helper"
[ "$(codesign -dv "$app" 2>&1 | sed -n 's/^Identifier=//p')" = "dev.koushamad.preen" ] || fail "wrong identifier on the app"
# What people get must not name the folders of the Mac that built it.
named=$(LC_ALL=C grep -rlaF "/Users/${USER:-$(id -un)}/" "$app" || true)
[ -z "$named" ] || fail "a path of this Mac stands in: $named"
echo "app-check: ok (signed with a team)"
