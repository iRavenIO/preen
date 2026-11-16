#!/bin/bash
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
plant 'func n5() { NSWorkspace.shared.recycle([u]) { _, _ in }; _ = "recycle-failed" }'
plant 'func n6() { recycle([u]) }'
plant 'let n7 = "recycle-failed-now"'
plant 'let n8 = "recycle-failedX"'
plant 'let n9 = "x-recycle-failed"'
plant 'func o() { let c = NSFileCoordinator() }'
plant 'func o2() { try? NSFileVersion.removeOtherVersionsOfItem(at: u) }'
plant 'func p() { _ = fork() }'
plant 'func p2() { execl("/x", "x") }'
plant 'func q() { _ = try? NSUserUnixTask(url: u) }'
plant 'func r() { _ = dlsym(h, "unlink") }'
plant 'func r2() { _ = NSSelectorFromString("removeItemAtPath:error:") }'

plant 'func s1() { _ = remove(p) }'
plant 'func s2() { _ = removefile(p, nil, 0) }'
plant 'func s3() { _ = symlink(a, b) }'
plant 'func s4() { _ = link(a, b) }'
plant 'func s5() { _ = freopen(p, "w", stdout) }'
plant 'func s6() { _ = open(p, 0x601) }'
plant 'func s7() { try? FileManager.default.setUbiquitous(true, itemAt: u, destinationURL: v) }'
plant 'func s8() { try? FileManager.default.evictUbiquitousItem(at: u) }'
plant 'func s9() { _ = NSClassFromString("NS" + "Task") }'
plant 'func s10() { _ = sel_registerName("x") }'
plant 'func s11() { _ = Bundle(path: p)?.load() }'
plant 'func s12() { _ = NSAppleEventDescriptor() }'
plant 'func s13() { _ = Darwin.remove(p) }'

rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
sed -i '' 's/let p = Process()/let p = Placeholder()/' "$tmp/s/PreenKit/EngineClient.swift"
if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: a missing engine start was not noticed" >&2
	bad=1
fi

# A write split over two lines is refused.
rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
printf 'func t() {\n    try? data.write(\n        to: u)\n}\n' >> "$tmp/s/PreenUI/Theme.swift"
if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: a write split over lines was not refused" >&2
	bad=1
fi

# A file whose name has a space in it is still checked.
rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
echo 'func u() { try? FileManager.default.removeItem(at: u) }' > "$tmp/s/PreenUI/Odd Name.swift"
if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: a file with a space in its name was not checked" >&2
	bad=1
fi

# The System Settings call may open only the Full Disk Access page.
rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
sed -i '' 's#x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles#file:///tmp/run.command#' "$tmp/s/PreenUI/FirstLaunchView.swift"
if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: another URL for the settings call was not refused" >&2
	bad=1
fi

# The Login Items call is allowed in its own file, as the real sources have it.
# That file must hold it exactly once.
rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
if ! "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: the Login Items call in its own file was refused" >&2
	bad=1
fi
if [ ! -f "$tmp/s/PreenUI/LoginItemsSettings.swift" ]; then
	echo "check-sources-test: no PreenUI/LoginItemsSettings.swift to test" >&2
	bad=1
fi

# The same call is refused in any other file, and so is any other SMAppService
# use, and so is the framework's import.
plant 'func v1() { SMAppService.openSystemSettingsLoginItems() }'
plant 'func v2() { try? SMAppService.mainApp.register() }'
plant 'func v3() { _ = SMAppService.loginItem(identifier: "x") }'
plant 'func v4() { _ = SMAppService . agent ( plistName: "x" ) }'
plant 'import ServiceManagement'
plant 'import func ServiceManagement.SMJobBless'
plant '@_exported import ServiceManagement'
plant '@testable import ServiceManagement'
plant 'import ServiceManagement.Foo'
plant 'func v7() { _ = ServiceManagement.SMLoginItemSetEnabled }'
plant '@_exported import Foundation'
plant 'func v5() { _ = SMLoginItemSetEnabled("x" as CFString, true) }'
plant 'func v6() { _ = SMJobBless(kSMDomainSystemLaunchd, "x" as CFString, nil, nil) }'

plant_in_settings() {
	rm -rf "$tmp/s"
	cp -R "$src" "$tmp/s"
	printf '%s\n' "$1" >> "$tmp/s/PreenUI/LoginItemsSettings.swift"
	if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
		echo "check-sources-test: not refused in LoginItemsSettings.swift: $1" >&2
		bad=1
	fi
}
plant_in_settings '@_exported import ServiceManagement'
plant_in_settings 'import func ServiceManagement.SMJobBless'
plant_in_settings '@testable import ServiceManagement'
plant_in_settings 'import ServiceManagement'
plant_in_settings 'import ServiceManagement.Foo'
plant_in_settings 'func w0() { _ = ServiceManagement.SMLoginItemSetEnabled }'
plant_in_settings 'func w1() { try? SMAppService.mainApp.register() }'
plant_in_settings 'func w2() { try? SMAppService.mainApp.unregister() }'
plant_in_settings 'func w3() { _ = SMAppService.mainApp.status }'
plant_in_settings 'SMAppService.openSystemSettingsLoginItems()'
plant_in_settings 'func w4() { SMAppService.openSystemSettingsLoginItems(); SMAppService.mainApp.unregister { _ in } }'
plant_in_settings 'func w5() { let x = SMAppService.openSystemSettingsLoginItems() }'

# The icon call of an app bundle is allowed in AppIcon.swift only, once, with
# that exact form. Everywhere else it is refused, and every other NSWorkspace
# call is still refused in AppIcon.swift too.
rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
if ! "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: the icon call in its own file was refused" >&2
	bad=1
fi
if [ ! -f "$tmp/s/PreenUI/AppIcon.swift" ]; then
	echo "check-sources-test: no PreenUI/AppIcon.swift to test" >&2
	bad=1
fi
plant 'func ic1() { _ = NSWorkspace.shared.icon(forFile: path) }'
plant 'func ic2() { let image = NSWorkspace.shared.icon(forFile: path) }'
plant 'func ic3() { _ = NSWorkspace.shared.icon(for: .folder) }'

plant_in_icon() {
	rm -rf "$tmp/s"
	cp -R "$src" "$tmp/s"
	printf '%s\n' "$1" >> "$tmp/s/PreenUI/AppIcon.swift"
	if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
		echo "check-sources-test: not refused in AppIcon.swift: $1" >&2
		bad=1
	fi
}
plant_in_icon 'func ia() { NSWorkspace.shared.open(fileURL) }'
plant_in_icon 'func ib() { NSWorkspace.shared.recycle([u]) }'
plant_in_icon 'func ic() { NSWorkspace.shared.openApplication(at: u, configuration: c) }'
plant_in_icon 'func id() { NSWorkspace.shared.activateFileViewerSelecting([u]) }'
plant_in_icon 'func ie() { _ = NSWorkspace.shared.icon(for: .folder) }'
plant_in_icon 'func i2() { let image = NSWorkspace.shared.icon(forFile: other) }'
plant_in_icon 'func i3() { let image = NSWorkspace.shared.icon(forFile: path) }'
plant_in_icon 'func i4() { _ = NSWorkspace.shared.icon(forFile: path) }'
plant_in_icon 'func i5() { _ = NSWorkspace.shared.selectFile(path, inFileViewerRootedAtPath: "") }'

# An AppIcon.swift that has lost its icon call is noticed.
rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
sed -i '' 's/NSWorkspace.shared.icon(forFile: path)/NSImage()/' "$tmp/s/PreenUI/AppIcon.swift"
if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: an icon file without its call was not noticed" >&2
	bad=1
fi

# An import split over two lines is refused in another file.
rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
printf 'import\nServiceManagement\n' >> "$tmp/s/PreenUI/Theme.swift"
if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: a split ServiceManagement import was not refused" >&2
	bad=1
fi

# A Login Items file that has lost its call is noticed.
rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
sed -i '' 's/SMAppService.openSystemSettingsLoginItems()/print("x")/' "$tmp/s/PreenUI/LoginItemsSettings.swift"
if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: a Login Items file without its call was not noticed" >&2
	bad=1
fi

# The table of System Settings pages (PreenUI/PrivacySettings.swift) may hold
# its one open call and addresses that start with the System Settings scheme.
# One passing case: a further page in the table is accepted.
rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
printf 'let extraPage = "x-apple.systempreferences:com.apple.preference.security?Privacy_Reminders"\n' >> "$tmp/s/PreenUI/PrivacySettings.swift"
if ! "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: a System Settings address in the table was refused" >&2
	bad=1
fi
# One failing case: an address of any other kind in that file is refused.
rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
printf 'let evil = "file:///tmp/run.command"\n' >> "$tmp/s/PreenUI/PrivacySettings.swift"
if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: another kind of address in the table was not refused" >&2
	bad=1
fi

# Other ways to make an address in the table are refused, one case each.
plant_in_table() {
	rm -rf "$tmp/s"
	cp -R "$src" "$tmp/s"
	printf '%s\n' "$1" >> "$tmp/s/PreenUI/PrivacySettings.swift"
	if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
		echo "check-sources-test: not refused in PrivacySettings.swift: $1" >&2
		bad=1
	fi
}
plant_in_table 'let c1 = "x-apple.systempreferences:" + engineValue'
plant_in_table 'let c2 = engineValue + "x-apple.systempreferences:com.apple.preference.security"'
plant_in_table 'let c3 = prefix + engineValue'
plant_in_table 'func c4() { var a = "x-apple.systempreferences:"; a += engineValue }'
plant_in_table 'func u1() -> URL? { URL(fileURLWithPath: engineValue) }'
plant_in_table 'func u2() -> URL? { URL(filePath: engineValue) }'
plant_in_table 'func u3() -> URL? { URL.init(string: engineValue) }'
plant_in_table 'func u4() -> NSURL? { NSURL(string: engineValue) }'
plant_in_table 'func u5() -> URLComponents { URLComponents() }'
plant_in_table 'func u6() -> URL? { let x: URL? = .init(string: engineValue); return x }'
plant_in_table 'let m1 = """
x-apple.systempreferences:com.apple.preference.security
"""'
rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
sed -i '' 's/{ table\[key\] ?? fallback }/{ engineValue }/' "$tmp/s/PreenUI/PrivacySettings.swift"
if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: an address(for:) that is not a read of the table was not noticed" >&2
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
