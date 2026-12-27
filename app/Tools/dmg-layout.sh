#!/bin/sh
# Gives a mounted Preen disk image its window: size, icon view, background, icon places.
# Usage: dmg-layout.sh <mounted volume> <background folder>
# The background folder holds dmg-background.png and dmg-background@2x.png.
# The icon places are those of the two plates in design/iraven/installer/preen-dmg.svg.
# It also sets the volume icon from Preen.app when the app has one.
# Exit 0: the layout was set. Exit 3: Finder scripting was not allowed or did not answer in
# 20 seconds. Exit 2: wrong use. Nothing here ever fails a release; the caller decides.
set -u
[ $# -eq 2 ] || { echo "usage: dmg-layout.sh <mounted volume> <background folder>" >&2; exit 2; }
vol=$1
art=$2
[ -d "$vol/Preen.app" ] || { echo "dmg-layout: no Preen.app in $vol" >&2; exit 2; }
[ -f "$art/dmg-background.png" ] || { echo "dmg-layout: no dmg-background.png in $art" >&2; exit 2; }
name=$(/usr/bin/basename "$vol")

# The picture lives in a hidden folder on the image.
/bin/mkdir -p "$vol/.background"
/bin/cp "$art/dmg-background.png" "$vol/.background/background.png"
if [ -f "$art/dmg-background@2x.png" ]; then
	/bin/cp "$art/dmg-background@2x.png" "$vol/.background/background@2x.png"
fi

# Ask Finder for the window. Run it in the background so a refusal that waits for
# an answer cannot hold the release for more than 20 seconds.
log=$(/usr/bin/mktemp "${TMPDIR:-/tmp}/preen-layout.XXXXXX")
trap '/bin/rm -f "$log"' EXIT
/usr/bin/osascript >"$log" 2>&1 <<OSA &
tell application "Finder"
	tell disk "$name"
		open
		set current view of container window to icon view
		set toolbar visible of container window to false
		set statusbar visible of container window to false
		set the bounds of container window to {200, 120, 860, 520}
		set opts to the icon view options of container window
		set arrangement of opts to not arranged
		set icon size of opts to 128
		set background picture of opts to file ".background:background.png"
		set position of item "Preen.app" of container window to {180, 200}
		set position of item "Applications" of container window to {480, 200}
		close
		open
		update without registering applications
		delay 1
		close
	end tell
end tell
OSA
pid=$!
n=0
while [ "$n" -lt 20 ]; do
	/bin/kill -0 "$pid" 2>/dev/null || break
	/bin/sleep 1
	n=$((n + 1))
done
if /bin/kill -0 "$pid" 2>/dev/null; then
	/bin/kill "$pid" 2>/dev/null
	echo "the image has no window layout: Finder scripting was not allowed" >&2
	exit 3
fi
wait "$pid" || { echo "the image has no window layout: Finder scripting was not allowed" >&2; exit 3; }

# The volume icon, from the app's own icon, when it exists. It is set after Finder
# has finished, because Finder drops it when it is set before.
icns=$vol/Preen.app/Contents/Resources/Preen.icns
if [ -f "$icns" ] && [ -x /usr/bin/SetFile ]; then
	/bin/cp "$icns" "$vol/.VolumeIcon.icns"
	/usr/bin/SetFile -a C "$vol" || true
fi

# Finder writes the layout to .DS_Store on the volume. Give it a moment to land.
/bin/sleep 1
/bin/sync
[ -f "$vol/.DS_Store" ] || { echo "the image has no window layout: Finder scripting was not allowed" >&2; exit 3; }
echo "window layout set"
