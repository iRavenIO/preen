#!/bin/sh
# Proves the code-signing requirements of root helper design 13 against a built
# app, without installing anything (design 13.3). It changes nothing outside a
# temp folder, which it removes. The team id is read from the app's signature
# and used, never printed.
# Usage: check-requirements.sh [app] [build-number]
# The build number defaults to the app's CFBundleVersion.
set -eu
app=${1:-build/Preen.app}
fail() { echo "app-requirements: $1" >&2; exit 1; }
here=$(cd "$(dirname "$0")" && pwd)

team=$(codesign -dv "$app" 2>&1 | sed -n 's/^TeamIdentifier=//p')
case "$team" in
	""|"not set") echo "app-requirements: not signed with a team: skipped"; exit 0 ;;
esac

golden=$here/../../core/helper/testdata/requirement_floor.golden
[ -f "$golden" ] || fail "the golden requirement is missing: core/helper/testdata/requirement_floor.golden"

appbuild=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleVersion' "$app/Contents/Info.plist")
build=${2:-$appbuild}
case "$build" in
	[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]) ;;
	*) fail "the build number is not 8 digits" ;;
esac
above=$(printf '%08d' $((10#$build + 1)))

tmp=$(mktemp -d "${TMPDIR:-/tmp}/preen-req.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

template=$(head -n 1 "$golden")
case "$template" in
	*AAAAAAAAAA*00001234*) ;;
	*) fail "the golden requirement has changed shape" ;;
esac
make_req() { # identifier team floor
	printf '%s' "$template" | sed -e "s/AAAAAAAAAA/$2/" -e "s/00001234/$3/" \
		-e "s/^identifier \"dev.koushamad.preen\"/identifier \"$1\"/"
}
app_req=$(make_req dev.koushamad.preen "$team" "$build")
high_req=$(make_req dev.koushamad.preen "$team" "$above")
helper_req=$(make_req dev.koushamad.preen.helper "$team" "$build")

ok() { codesign --verify -R="$2" "$3" >/dev/null 2>&1 || fail "$1"; }
refused() { if codesign --verify -R="$2" "$3" >/dev/null 2>&1; then fail "$1"; fi; }

ok "the signed app is not accepted" "$app_req" "$app"
refused "the signed engine is accepted as the app" "$app_req" "$app/Contents/Helpers/preen"
refused "the app is accepted with the floor one above its build" "$high_req" "$app"
ok "the helper does not pass its requirement" "$helper_req" "$app/Contents/MacOS/preen-helper"
refused "the app is accepted as the helper" "$helper_req" "$app"

# An ad hoc copy of the app: same identifier and build, no team.
ditto "$app" "$tmp/Preen.app"
codesign --force --deep -s - "$tmp/Preen.app" >/dev/null 2>&1 || fail "cannot sign the ad hoc copy"
refused "an ad hoc copy of the app is accepted" "$app_req" "$tmp/Preen.app"

echo "app-requirements: ok"
