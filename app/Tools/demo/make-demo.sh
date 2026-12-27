#!/bin/sh
# Puts a debug build of the app together with the stand-in engine, to be looked at. Never shipped, never installed.
# Usage: make-demo.sh <build folder> <out folder>
#   <build folder>  holds the debug program `Preen`, for example app/.build/debug
#   <out folder>    gets `Preen Look.app`
# PREEN_REPO names the repository when this script is not inside it. PREEN_ICON names a ready Preen.icns.
set -eu
[ $# -eq 2 ] || { echo "usage: make-demo.sh <build folder> <out folder>" >&2; exit 2; }
here=$(cd "$(dirname "$0")" && pwd)
repo=${PREEN_REPO:-$(cd "$here/../../.." && pwd)}
build=$1
[ -x "$build/Preen" ] || { echo "no program at $build/Preen" >&2; exit 1; }

refuse() {
    case $(printf '%s/' "$1" | tr '[:upper:]' '[:lower:]') in
        /applications/*|/system/*|*/applications/*) echo "will not write inside an Applications folder: $1" >&2; exit 1 ;;
    esac
}
case $2 in /*) out=$2 ;; *) out=$PWD/$2 ;; esac
case $out/ in */../*) echo "the out folder must not hold '..'" >&2; exit 1 ;; esac
refuse "$out"
mkdir -p "$out"
out=$(cd "$out" && pwd -P)
refuse "$out"

app="$out/Preen Look.app"
mark="$app/Contents/Resources/made-by-make-demo"
if [ -e "$app" ] || [ -L "$app" ]; then
    [ ! -L "$app" ] && [ -f "$mark" ] || { echo "$app is there and this script did not make it" >&2; exit 1; }
    rm -rf "$app"
fi
c="$app/Contents"
mkdir -p "$c/MacOS" "$c/Helpers" "$c/Resources/fonts" "$c/Resources/data"
: > "$mark"
cp "$build/Preen" "$c/MacOS/Preen"
cp "$here/engine.py" "$c/Helpers/preen"
chmod 755 "$c/Helpers/preen"
echo full > "$c/Helpers/state"
cp "$repo"/app/Bundle/fonts/* "$c/Resources/fonts/"
# Only what the app ships with, as BUILT_IN in the Makefile says.
kinds=$(sed -n 's/^BUILT_IN := //p' "$repo/Makefile")
[ -n "$kinds" ] || { echo "the Makefile has no BUILT_IN line" >&2; exit 1; }
for k in $kinds; do
    if [ -f "$repo/data/built/$k.pdat" ]; then cp "$repo/data/built/$k.pdat" "$c/Resources/data/"; fi
done
cp "$here/world.json" "$c/Resources/world.json"
if [ -n "${PREEN_ICON:-}" ]; then
    cp "$PREEN_ICON" "$c/Resources/Preen.icns"
else
    swift "$repo/app/Tools/make-icon.swift" "$c/Resources/Preen.icns"
fi
cat > "$c/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>dev.koushamad.preen.look</string>
<key>CFBundleName</key><string>Preen Look</string>
<key>CFBundleDisplayName</key><string>Preen Look</string>
<key>CFBundleExecutable</key><string>Preen</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleIconFile</key><string>Preen</string>
<key>CFBundleShortVersionString</key><string>0.0.0</string>
<key>CFBundleVersion</key><string>1</string>
<key>LSMinimumSystemVersion</key><string>14.0</string>
<key>NSHighResolutionCapable</key><true/>
</dict></plist>
PLIST
codesign --force -s - "$c/Helpers/state"
codesign --force -s - "$c/Helpers/preen"
codesign --force -s - "$app"
codesign -v "$app"
echo "$app"
