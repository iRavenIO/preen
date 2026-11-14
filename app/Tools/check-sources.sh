#!/bin/sh
# Fails when the app's sources could remove, move, rename or write a file, or
# start a process other than the engine. All removal belongs to the engine.
set -eu
src=${1:-app/Sources}
fail=0

# Calls that change files, and ways to run other programs.
banned='removeItem|trashItem|moveItem|replaceItem|copyItem|createFile|createDirectory|linkItem|createSymbolicLink|setAttributes|\.write\(to:|\.write\(toFile:|unlink|rmdir|rename\(|renameat|recycle|NSTask|posix_spawn|popen\(|(^|[^.[:alnum:]_])system\(|execv|NSAppleScript|OSAScript|/bin/sh|/bin/zsh|/bin/bash|/usr/bin/env'
hits=$(grep -rnE "$banned" "$src" --include='*.swift' || true)
if [ -n "$hits" ]; then
	echo "check-sources: calls that belong to the engine only:" >&2
	echo "$hits" >&2
	fail=1
fi

# The one process the app may start is the engine, in the engine client.
procs=$(grep -rn 'Process()' "$src" --include='*.swift' || true)
allowed=$(printf '%s\n' "$procs" | grep -c '/PreenKit/EngineClient.swift:' || true)
total=$(printf '%s' "$procs" | grep -c . || true)
if [ "$total" -ne 1 ] || [ "$allowed" -ne 1 ]; then
	echo "check-sources: expected exactly one Process() in PreenKit/EngineClient.swift, found:" >&2
	echo "${procs:-none}" >&2
	fail=1
fi

[ "$fail" -eq 0 ] || exit 1
echo "check-sources: ok"
