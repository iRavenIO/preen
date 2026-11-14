#!/bin/sh
# Plants each banned call in a copy of the app's sources and checks that
# check-sources.sh refuses it, and that it accepts the sources as they are.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
src=${1:-app/Sources}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

"$here/check-sources.sh" "$src" >/dev/null || { echo "check-sources-test: the real sources were refused" >&2; exit 1; }

bad=0
plant() {
	rm -rf "$tmp/s"
	cp -R "$src" "$tmp/s"
	echo "$1" >> "$tmp/s/PreenUI/Theme.swift"
	if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
		echo "check-sources-test: not refused: $1" >&2
		bad=1
	fi
}
plant 'func a() { try? FileManager.default.removeItem(at: u) }'
plant 'func b() { try? FileManager.default.trashItem(at: u, resultingItemURL: nil) }'
plant 'func c() { try? FileManager.default.moveItem(at: u, to: v) }'
plant 'func d() { try? data.write(to: u) }'
plant 'func e() { _ = rename(a, b) }'
plant 'func f() { _ = unlink(p) }'
plant 'func g() { system("true") }'
plant 'let h = Process()'

rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
sed -i '' 's/let p = Process()/let p = Placeholder()/' "$tmp/s/PreenKit/EngineClient.swift"
if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: a missing engine start was not noticed" >&2
	bad=1
fi

[ "$bad" -eq 0 ] || exit 1
echo "check-sources-test: ok"
