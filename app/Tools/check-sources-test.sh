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
plant 'func d2() { try? data.write( to: u) }'
plant 'func d3() { try? data.write (to: u) }'
plant 'func e() { _ = rename(a, b) }'
plant 'func e2() { _ = renamex_np(a, b, 0) }'
plant 'func f() { _ = unlink(p) }'
plant 'func g() { system("true") }'
plant 'let h = Process()'
plant 'let h2 = Process.init()'
plant 'let h3: Process = .init()'
plant 'func i() { _ = try? FileHandle(forWritingTo: u) }'
plant 'func i2() { _ = try? FileHandle(forUpdating: u) }'
plant 'func j() { _ = fopen(p, "w") }'
plant 'func k() { _ = open(p, O_WRONLY | O_CREAT) }'
plant 'func k2() { _ = creat(p, 0o644) }'
plant 'func k3() { _ = truncate(p, 0) }'
plant 'func k4() { _ = mkdir(p, 0o755) }'
plant 'func l() { _ = copyfile(a, b, nil, 0) }'
plant 'func l2() { _ = clonefile(a, b, 0) }'
plant 'func l3() { _ = chmod(p, 0o777) }'
plant 'func l4() { _ = setxattr(p, n, v, 0, 0, 0) }'
plant 'func m() { try? u.setResourceValues(v) }'
plant 'func m2() { try? FileManager.default.changeFileAttributes(a, atPath: p) }'
plant 'func n() { NSWorkspace.shared.duplicate([u]) { _, _ in } }'
plant 'func n2() { NSWorkspace.shared.open(fileURL) }'
plant 'func n3() { NSWorkspace.shared.openApplication(at: u, configuration: c) }'
plant 'func n4() { NSWorkspace.shared.recycle([u]) }'
plant 'func o() { let c = NSFileCoordinator() }'
plant 'func o2() { try? NSFileVersion.removeOtherVersionsOfItem(at: u) }'
plant 'func p() { _ = fork() }'
plant 'func p2() { execl("/x", "x") }'
plant 'func q() { _ = try? NSUserUnixTask(url: u) }'
plant 'func r() { _ = dlsym(h, "unlink") }'
plant 'func r2() { _ = NSSelectorFromString("removeItemAtPath:error:") }'

rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
sed -i '' 's/let p = Process()/let p = Placeholder()/' "$tmp/s/PreenKit/EngineClient.swift"
if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: a missing engine start was not noticed" >&2
	bad=1
fi

# A file that is not Swift is refused.
rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
echo 'int x;' > "$tmp/s/PreenKit/extra.c"
if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: a C file was not noticed" >&2
	bad=1
fi

[ "$bad" -eq 0 ] || exit 1
echo "check-sources-test: ok"
