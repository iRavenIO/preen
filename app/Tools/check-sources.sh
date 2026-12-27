#!/bin/bash
# Fails when the app's sources could remove, move, rename or write a file, or
# start a program. All removal belongs to the engine. Spaces around
# punctuation are taken out before matching, so `write (to:` is caught like
# `write(to:`, names are matched where they start a word, and each file is
# also checked with its lines joined, so a call split over lines is caught.
# A comment that happens to contain a banned word fails too: that errs on the
# safe side, reword the comment.
# The rules for one file are in check-sources.pl beside this script.
set -eu
# The same reading of bytes whatever locale the caller has.
export LC_ALL=C
here=$(cd "$(dirname "$0")" && pwd)
src=${1:-app/Sources}
fail=0
say() { echo "check-sources: $1" >&2; fail=1; }

[ -d "$src" ] || { echo "check-sources: no folder $src" >&2; exit 1; }

# Only Swift is allowed: C, Objective-C or assembly would escape this check.
# The one other name is README.md, a plain file, spelled exactly so.
other=$(set -o pipefail; find "$src" -type f ! -name '*.swift' ! -name '.DS_Store' ! -name 'README.md' | sort) || say "could not list all of $src"
[ -z "$other" ] || say "files that are not Swift: $other"
# A link is not followed, so what it points to would not be checked.
links=$(find "$src" -mindepth 1 ! -type f ! -type d) || say "could not list all of $src"
[ -z "$links" ] || say "links or special files in the sources: $links"

# -T makes perl ignore PERL5LIB and PERL5OPT. Status 3 is findings, already
# printed. Any status but 0 and 3 means the files were not all checked.
st=0
(set -o pipefail; find "$src" -type f -name '*.swift' -print0 | sort -z | /usr/bin/perl -T "$here/check-sources.pl" "$src") || st=$?
case $st in
0) ;;
3) fail=1 ;;
*) say "the check of the files did not run to its end (status $st)" ;;
esac

[ -f "$src/PreenKit/EngineClient.swift" ] || say "no engine client at $src/PreenKit/EngineClient.swift"
if [ -f "$src/PreenUI/FirstLaunchView.swift" ]; then
	grep -qE 'settingsURL[[:space:]]*=[[:space:]]*"x-apple\.systempreferences:com\.apple\.preference\.security\?Privacy_AllFiles"' "$src/PreenUI/FirstLaunchView.swift" ||
		say "settingsURL in FirstLaunchView.swift is not the Full Disk Access page"
fi

if [ -f "$src/PreenUI/AppIcon.swift" ]; then
	n=$(grep -cE '^[[:space:]]*let image = NSWorkspace\.shared\.icon\(forFile: path\)[[:space:]]*$' "$src/PreenUI/AppIcon.swift" || true)
	[ "$n" -eq 1 ] || say "AppIcon.swift does not hold the icon call exactly once"
fi

if [ -f "$src/PreenUI/LoginItemsSettings.swift" ]; then
	n=$(grep -cE '^[[:space:]]*SMAppService\.openSystemSettingsLoginItems\(\)[[:space:]]*$' "$src/PreenUI/LoginItemsSettings.swift" || true)
	[ "$n" -eq 1 ] || say "LoginItemsSettings.swift does not hold the Login Items call exactly once"
fi

[ "$fail" -eq 0 ] || exit 1
echo "check-sources: ok"
