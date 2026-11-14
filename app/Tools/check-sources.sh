#!/bin/sh
# Fails when the app's sources could remove, move, rename or write a file, or
# start a program. All removal belongs to the engine. Spaces around
# punctuation are taken out before matching, so `write (to:` is caught like
# `write(to:`, and names are matched as whole words.
set -eu
src=${1:-app/Sources}
fail=0
say() { echo "check-sources: $1" >&2; fail=1; }

# Only Swift is allowed: C, Objective-C or assembly would escape this check.
other=$(find "$src" -type f ! -name '*.swift' ! -name '.DS_Store' | sort)
[ -z "$other" ] || say "files that are not Swift: $other"

# Calls that change files, run programs, or reach code by name.
banned='(^|[^[:alnum:]_])(removeItem|trashItem|moveItem|replaceItem|copyItem|linkItem|createFile|createDirectory|createSymbolicLink|setAttributes|changeFileAttributes|setResourceValue|write\(to:|write\(toFile:|FileHandle\(forWriting|FileHandle\(forUpdating|fopen|creat\(|truncate\(|ftruncate|mkdir|O_WRONLY|O_RDWR|O_CREAT|O_TRUNC|unlink|rmdir|rename|exchangedata|copyfile|clonefile|chmod|chown|chflags|setxattr|removexattr|utimes|futimes|NSFileCoordinator|NSFileVersion|duplicate\(|openApplication|recycle|NSTask|NSUserUnixTask|NSUserAppleScriptTask|NSUserScriptTask|posix_spawn|popen|(^|[^.[:alnum:]_])system\(|execl|execv|execve|fork\(|vfork|NSAppleScript|OSAScript|dlopen|dlsym|NSSelectorFromString|Selector\(\(|@_silgen_name|@_cdecl|/bin/|/usr/bin/|/usr/sbin/)'

# Closes up spaces next to punctuation, keeping the spaces between words.
tight() { sed -E 's/[[:space:]]*([][(){}:.,=<>?!&|])[[:space:]]*/\1/g' "$1"; }

for f in $(find "$src" -type f -name '*.swift' | sort); do
	stripped=$(tight "$f" | grep -nE "$banned" || true)
	[ -z "$stripped" ] || say "calls that belong to the engine only in $f:
$stripped"

	# The engine is the one program the app starts, from the engine client.
	procs=$(tight "$f" | grep -nE '(^|[^[:alnum:]_])Process([^[:alnum:]_]|$)' || true)
	case "$f" in
	*/PreenKit/EngineClient.swift)
		n=$(printf '%s\n' "$procs" | grep -c 'Process()' || true)
		other=$(printf '%s\n' "$procs" | grep -v 'Process()' | grep -v 'Process\.TerminationReason' | grep -v ':Process?$' | grep -v '^$' || true)
		[ "$n" -eq 1 ] || say "expected exactly one Process() in $f, found $n"
		[ -z "$other" ] || say "other uses of Process in $f:
$other" ;;
	*) [ -z "$procs" ] || say "Process used outside the engine client in $f:
$procs" ;;
	esac

	# NSWorkspace only for the two known calls: revealing the log, and
	# opening the Full Disk Access page of System Settings.
	ws=$(tight "$f" | grep -n 'NSWorkspace' || true)
	case "$f" in
	*/PreenUI/DoneView.swift) bad=$(printf '%s\n' "$ws" | grep -v 'NSWorkspace.shared.activateFileViewerSelecting(\[PreenKit.operationsLogURL' | grep -v '^$' || true) ;;
	*/PreenUI/FirstLaunchView.swift) bad=$(printf '%s\n' "$ws" | grep -v 'NSWorkspace.shared.open(url)' | grep -v '^$' || true) ;;
	*) bad=$ws ;;
	esac
	[ -z "$bad" ] || say "NSWorkspace used for something other than the two known calls in $f:
$bad"
done

if [ ! -f "$src/PreenKit/EngineClient.swift" ]; then
	say "no engine client at $src/PreenKit/EngineClient.swift"
fi

[ "$fail" -eq 0 ] || exit 1
echo "check-sources: ok"
