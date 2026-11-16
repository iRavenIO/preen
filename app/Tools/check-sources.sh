#!/bin/bash
# Fails when the app's sources could remove, move, rename or write a file, or
# start a program. All removal belongs to the engine. Spaces around
# punctuation are taken out before matching, so `write (to:` is caught like
# `write(to:`, names are matched where they start a word, and each file is
# also checked with its lines joined, so a call split over lines is caught.
# A comment that happens to contain a banned word fails too: that errs on the
# safe side, reword the comment.
set -eu
src=${1:-app/Sources}
fail=0
say() { echo "check-sources: $1" >&2; fail=1; }

[ -d "$src" ] || { echo "check-sources: no folder $src" >&2; exit 1; }

# Only Swift is allowed: C, Objective-C or assembly would escape this check.
other=$(find "$src" -type f ! -name '*.swift' ! -name '.DS_Store' | sort)
[ -z "$other" ] || say "files that are not Swift: $other"

# Calls that change files, run programs, or reach code by name. The C module
# may not be named outright (`Darwin.remove`).
banned='(^|[^[:alnum:]_])(removeItem|trashItem|moveItem|replaceItem|copyItem|linkItem|createFile|createDirectory|createSymbolicLink|setAttributes|changeFileAttributes|setResourceValue|setUbiquitous|evictUbiquitous|write\(to:|write\(toFile:|FileHandle\(forWriting|FileHandle\(forUpdating|fopen|freopen|fdopen|creat\(|truncate\(|ftruncate|mkdir|O_WRONLY|O_RDWR|O_CREAT|O_TRUNC|unlink|rmdir|rename|exchangedata|removefile|copyfile|clonefile|symlink|chmod|chown|chflags|setxattr|removexattr|utimes|futimes|openat|NSFileCoordinator|NSFileVersion|duplicate\(|openApplication|recycle|NSTask|NSUserUnixTask|NSUserAppleScriptTask|NSUserScriptTask|posix_spawn|popen|execl|execv|execve|fork\(|vfork|NSAppleScript|OSAScript|NSAppleEventDescriptor|AESend|LSOpen|dlopen|dlsym|NSClassFromString|NSSelectorFromString|Selector\(\(|@_exported|SMJobBless|SMJobSubmit|SMJobRemove|SMLoginItemSetEnabled|SMCopyAllJobDictionaries|sel_registerName|sel_getUid|objc_|\.load\(\)|@_silgen_name|@_cdecl|/bin/|/usr/bin/|/usr/sbin/|Darwin\.|Glibc\.)|(^|[^.[:alnum:]_])system\('

# C calls that share a name with common Swift methods. Written without a dot
# they are the C call, unless the file declares its own method of that name,
# which Swift then calls instead.
cnames='remove link open'


# Closes up spaces next to punctuation, keeping the spaces between words.
tight() { sed -E 's/[[:space:]]*([][(){}:.,=<>?!&|])[[:space:]]*/\1/g'; }

# The one name the engine reports when the system did not move an app, as the
# exact string "recycle-failed", is data the window has words for. It is taken
# out before matching, and nothing else of the word is: a call named recycle, or
# any longer string that starts with the word, is still refused.
reason() { sed 's/"recycle-failed"//g'; }

count=0
while IFS= read -r -d '' f; do
	count=$((count + 1))
	lines=$(tight < "$f" | reason) || { say "could not read $f"; continue; }
	joined=$(tr '\n' ' ' < "$f" | tight | reason) || { say "could not read $f"; continue; }

	hits=$(printf '%s\n' "$lines" | grep -nE "$banned" || true)
	if [ -n "$hits" ]; then
		say "calls that belong to the engine only in $f:
$hits"
	elif printf '%s' "$joined" | grep -qE "$banned"; then
		say "a call that belongs to the engine only, split over lines, in $f"
	fi
	for name in $cnames; do
		printf '%s\n' "$lines" | grep -qE "func $name\(" && continue
		c=$(printf '%s\n' "$lines" | grep -nE "(^|[^.[:alnum:]_])$name\(" || true)
		[ -z "$c" ] || say "a C call $name() in $f:
$c"
	done

	# The engine is the one program the app starts, from the engine client.
	procs=$(printf '%s\n' "$lines" | grep -nE '(^|[^[:alnum:]_])Process([^[:alnum:]_]|$)' || true)
	case "$f" in
	*/PreenKit/EngineClient.swift)
		n=$(printf '%s\n' "$procs" | grep -c 'Process()' || true)
		rest=$(printf '%s\n' "$procs" | grep -v 'Process()' | grep -v 'Process\.TerminationReason' | grep -v ':Process?$' | grep -v '^$' || true)
		[ "$n" -eq 1 ] || say "expected exactly one Process() in $f, found $n"
		[ -z "$rest" ] || say "other uses of Process in $f:
$rest" ;;
	*) [ -z "$procs" ] || say "Process used outside the engine client in $f:
$procs" ;;
	esac

	# NSWorkspace only for the three known calls: revealing the operations
	# log, opening the Full Disk Access page of System Settings, and reading
	# the icon of an app bundle (AppIcon.swift, once, which only reads).
	ws=$(printf '%s\n' "$lines" | grep -n 'NSWorkspace' || true)
	case "$f" in
	*/PreenUI/AppIcon.swift)
		bad=$(printf '%s\n' "$ws" | grep -vE '^[0-9]+:[[:space:]]*let image=NSWorkspace\.shared\.icon\(forFile:path\)$' | grep -v '^$' || true)
		wsn=$(printf '%s' "$joined" | grep -o 'NSWorkspace' | wc -l | tr -d ' ')
		[ "$wsn" -le 1 ] || say "NSWorkspace appears $wsn times in $f, expected once" ;;
	*/PreenUI/DoneView.swift)
		bad=$(printf '%s\n' "$ws" | grep -vE '^[0-9]+:[[:space:]]*NSWorkspace\.shared\.activateFileViewerSelecting\(\[PreenKit\.operationsLogURL\(' | grep -v '^$' || true) ;;
	*/PreenUI/FirstLaunchView.swift)
		bad=$(printf '%s\n' "$ws" | grep -vE '^[0-9]+:[[:space:]]*if let url=URL\(string:settingsURL\)\{NSWorkspace\.shared\.open\(url\)\}$' | grep -v '^$' || true) ;;
	*/PreenUI/PrivacySettings.swift)
		# The table of pane keys: one open call, on a value made from the table.
		bad=$(printf '%s\n' "$ws" | grep -vE '^[0-9]+:[[:space:]]*NSWorkspace\.shared\.open\(url\)$' | grep -v '^$' || true)
		wsn=$(printf '%s' "$joined" | grep -o 'NSWorkspace' | wc -l | tr -d ' ')
		[ "$wsn" -le 1 ] || say "NSWorkspace appears $wsn times in $f, expected once"
		# Every address in the file is a System Settings address, and none is built by interpolation.
		lits=$(grep -oiE '"[a-z][a-z0-9+.-]*:[^"]*"' "$f" | grep -viE '^"x-apple\.systempreferences:' || true)
		[ -z "$lits" ] || say "an address that is not a System Settings page in $f:
$lits"
		built=$(grep -nE 'x-apple\.systempreferences:[^"]*\\\(' "$f" || true)
		[ -z "$built" ] || say "an address built from a value in $f:
$built"
		urls=$(printf '%s\n' "$lines" | grep -n 'URL(string:' | grep -vE '^[0-9]+:[[:space:]]*guard let url=URL\(string:address\(for:key\)\)else' | grep -v '^$' || true)
		[ -z "$urls" ] || say "a URL made from something other than the table in $f:
$urls"
		# No other way to make an address: any URL, NSURL or URLComponents
		# token outside that one line is refused, so is a string put together
		# with +, and so is a multi-line literal.
		anyurl=$(printf '%s\n' "$lines" | grep -nE '(^|[^[:alnum:]_])(NS)?URL(Components)?([^[:alnum:]_]|$)' | grep -vE '^[0-9]+:[[:space:]]*guard let url=URL\(string:address\(for:key\)\)else' | grep -v '^$' || true)
		[ -z "$anyurl" ] || say "a URL type used other than on the one line that reads the table in $f:
$anyurl"
		cat=$(grep -nE '\+' "$f" | grep -vE '^[0-9]+:[[:space:]]*//' || true)
		[ -z "$cat" ] || say "a + in code in $f, so a string may be joined from parts:
$cat"
		addr=$(grep -cE '^[[:space:]]*static func address\(for key: String\) -> String \{ table\[key\] \?\? fallback \}[[:space:]]*$' "$f" || true)
		[ "$addr" -eq 1 ] || say "address(for:) in $f is not exactly a read of the table"
		multi=$(grep -n '"""' "$f" || true)
		[ -z "$multi" ] || say "a multi-line string literal in $f:
$multi" ;;
	*) bad=$ws ;;
	esac
	[ -z "$bad" ] || say "NSWorkspace used for something other than the known calls in $f:
$bad"

	# Service management: only the one call that opens the Login Items page of
	# System Settings, alone on its line, once, in one named file. It never
	# registers or removes anything. The framework is imported nowhere else.
	sm=$(printf '%s\n' "$lines" | grep -n 'SMAppService' || true)
	case "$f" in
	*/PreenUI/LoginItemsSettings.swift)
		bad=$(printf '%s\n' "$sm" | grep -vE '^[0-9]+:[[:space:]]*SMAppService\.openSystemSettingsLoginItems\(\)[[:space:]]*$' | grep -v '^$' || true)
		n=$(printf '%s\n' "$sm" | grep -cE '^[0-9]+:[[:space:]]*SMAppService\.openSystemSettingsLoginItems\(\)[[:space:]]*$' || true)
		[ -z "$bad" ] || say "SMAppService used for something other than the one known call in $f:
$bad"
		[ "$n" -le 1 ] || say "the Login Items call appears $n times in $f, expected once"
		smcount=$(printf '%s' "$joined" | grep -o 'SMAppService' | wc -l | tr -d ' ')
		[ "$smcount" -le 1 ] || say "SMAppService appears $smcount times in $f, expected once"
		# The framework is named once, by the plain import and nothing else.
		sman=$(printf '%s\n' "$lines" | grep -n 'ServiceManagement' | grep -vE '^[0-9]+:import ServiceManagement$' || true)
		[ -z "$sman" ] || say "ServiceManagement named in a way other than the plain import in $f:
$sman"
		smn=$(printf '%s' "$joined" | grep -o 'ServiceManagement' | wc -l | tr -d ' ')
		[ "$smn" -le 1 ] || say "ServiceManagement appears $smn times in $f, expected once" ;;
	*)
		[ -z "$sm" ] || say "SMAppService used outside LoginItemsSettings.swift in $f:
$sm"
		if printf '%s' "$joined" | grep -q 'ServiceManagement'; then
			say "ServiceManagement named outside LoginItemsSettings.swift in $f"
		fi ;;
	esac
done < <(find "$src" -type f -name '*.swift' -print0 | sort -z)

[ "$count" -gt 0 ] || say "no Swift files under $src"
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
