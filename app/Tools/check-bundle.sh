#!/bin/sh
# Checks the layout and signature of build/Preen.app.
set -eu
app=${1:-build/Preen.app}
fail() { echo "app-check: $1" >&2; exit 1; }

for f in Contents/MacOS/Preen Contents/Helpers/preen; do
	[ -x "$app/$f" ] || fail "missing or not executable: $f"
	archs=$(lipo -archs "$app/$f")
	case "$archs" in *arm64*) ;; *) fail "$f lacks arm64 ($archs)" ;; esac
	case "$archs" in *x86_64*) ;; *) fail "$f lacks x86_64 ($archs)" ;; esac
done
for f in Contents/Info.plist Contents/Resources/Preen.icns; do
	[ -f "$app/$f" ] || fail "missing: $f"
done
plutil -lint "$app/Contents/Info.plist" >/dev/null || fail "Info.plist is not valid"
id=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$app/Contents/Info.plist")
[ "$id" = "dev.koushamad.preen" ] || fail "bundle id is $id"
codesign --verify --deep --strict "$app" || fail "codesign verify failed"
echo "app-check: ok"
