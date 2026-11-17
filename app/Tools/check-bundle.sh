#!/bin/sh
# Checks the layout, the root helper and the signature of build/Preen.app
# (root helper design 12.4).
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

helper=$app/Contents/MacOS/preen-helper
engine=$app/Contents/Helpers/preen
main=$app/Contents/MacOS/Preen
daemon=$app/Contents/Library/LaunchDaemons/dev.koushamad.preen.helper.plist

for f in Contents/MacOS/Preen Contents/MacOS/preen-helper Contents/Helpers/preen; do
	[ -x "$app/$f" ] || fail "missing or not executable: $f"
	archs=$(lipo -archs "$app/$f")
	case "$archs" in *arm64*) ;; *) fail "$f lacks arm64 ($archs)" ;; esac
	case "$archs" in *x86_64*) ;; *) fail "$f lacks x86_64 ($archs)" ;; esac
done
for f in Contents/Info.plist Contents/Resources/Preen.icns Contents/Library/LaunchDaemons/dev.koushamad.preen.helper.plist \
	Contents/Resources/LICENSE Contents/Resources/LICENSE-APP.md Contents/Resources/THIRD-PARTY-NOTICES; do
	[ -f "$app/$f" ] || fail "missing: $f"
done
plutil -lint "$app/Contents/Info.plist" >/dev/null || fail "Info.plist is not valid"
id=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$app/Contents/Info.plist")
[ "$id" = "dev.koushamad.preen" ] || fail "bundle id is $id"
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

# The launchd plist: valid, exactly the keys of design 12.1.
plutil -lint "$daemon" >/dev/null || fail "the launchd plist is not valid"
keys=$(plutil -p "$daemon" | sed -n 's/^  "\([^"]*\)" =>.*/\1/p' | sort | tr '\n' ' ')
[ "$keys" = "AssociatedBundleIdentifiers BundleProgram Label MachServices ProcessType " ] \
	|| fail "the launchd plist has the wrong keys: $keys"
pb() { /usr/libexec/PlistBuddy -c "$1" "$daemon" 2>/dev/null; }
[ "$(pb 'Print :Label')" = "dev.koushamad.preen.helper" ] || fail "launchd plist: wrong Label"
[ "$(pb 'Print :BundleProgram')" = "Contents/MacOS/preen-helper" ] || fail "launchd plist: wrong BundleProgram"
[ "$(pb 'Print :ProcessType')" = "Interactive" ] || fail "launchd plist: wrong ProcessType"
[ "$(pb 'Print :MachServices:dev.koushamad.preen.helper')" = "true" ] || fail "launchd plist: wrong MachServices"
[ "$(pb 'Print :AssociatedBundleIdentifiers:0')" = "dev.koushamad.preen" ] || fail "launchd plist: wrong AssociatedBundleIdentifiers"
pb 'Print :AssociatedBundleIdentifiers:1' >/dev/null && fail "launchd plist: too many AssociatedBundleIdentifiers"
[ "$(pb 'Print :MachServices' | grep -c ' = ')" = "1" ] || fail "launchd plist: MachServices has more than one name"

# The helper links no user interface framework.
if otool -L "$helper" | grep -Eq 'AppKit|SwiftUI'; then
	fail "the helper links AppKit or SwiftUI"
fi

# The three programs are three different programs. Found on 2026-11-16: the
# build wrote the window's binary over the engine (build/Preen and build/preen
# are one file on a Mac's usual file system), and the bundle still passed.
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
echo "app-check: ok (signed with a team)"
