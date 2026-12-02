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

# Showing a bundle in the Finder is allowed in FinderReveal.swift only, once, on a URL made from the path alone.
# Everywhere else activateFileViewerSelecting is refused (the plants above in Theme.swift), and every other
# NSWorkspace call is still refused in FinderReveal.swift.
rm -rf "$tmp/s"
cp -R "$src" "$tmp/s"
if [ ! -f "$tmp/s/PreenUI/FinderReveal.swift" ]; then
	echo "check-sources-test: no PreenUI/FinderReveal.swift to test" >&2
	bad=1
fi
plant 'func fr1() { NSWorkspace.shared.activateFileViewerSelecting([u]) }'
plant_in_reveal() {
	rm -rf "$tmp/s"
	cp -R "$src" "$tmp/s"
	printf '%s\n' "$1" >> "$tmp/s/PreenUI/FinderReveal.swift"
	if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
		echo "check-sources-test: not refused in FinderReveal.swift: $1" >&2
		bad=1
	fi
}
plant_in_reveal 'func ra() { NSWorkspace.shared.open(fileURL) }'
plant_in_reveal 'func rb() { NSWorkspace.shared.recycle([u]) }'
plant_in_reveal 'func rc() { NSWorkspace.shared.activateFileViewerSelecting([url]) }'
plant_in_reveal 'func rd() { NSWorkspace.shared.activateFileViewerSelecting([other]) }'
plant_in_reveal 'func re() { let url = URL(string: path) }'
plant_in_reveal 'func rf() { _ = NSWorkspace.shared.icon(forFile: path) }'
plant_in_reveal 'func rg() { NSWorkspace.shared.selectFile(path, inFileViewerRootedAtPath: "") }'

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

# The root helper's files (design 12.5). Each rule has a passing and a failing case.
refuse_append() { # file, line
	rm -rf "$tmp/s"; cp -R "$src" "$tmp/s"
	printf '%s\n' "$2" >> "$tmp/s/$1"
	if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
		echo "check-sources-test: not refused in $1: $2" >&2; bad=1
	fi
}
accept_append() { # file, line
	rm -rf "$tmp/s"; cp -R "$src" "$tmp/s"
	printf '%s\n' "$2" >> "$tmp/s/$1"
	if ! "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
		echo "check-sources-test: refused in $1 though it is allowed: $2" >&2; bad=1
	fi
}
refuse_sed() { # file, sed expression, what
	rm -rf "$tmp/s"; cp -R "$src" "$tmp/s"
	sed -i '' "$2" "$tmp/s/$1"
	if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
		echo "check-sources-test: not refused: $3" >&2; bad=1
	fi
}
refuse_file() { # file, content, what
	rm -rf "$tmp/s"; cp -R "$src" "$tmp/s"
	printf '%s\n' "$2" > "$tmp/s/$1"
	if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
		echo "check-sources-test: not refused: $3" >&2; bad=1
	fi
}
accept_file() { # file, content, what
	rm -rf "$tmp/s"; cp -R "$src" "$tmp/s"
	printf '%s\n' "$2" > "$tmp/s/$1"
	if ! "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
		echo "check-sources-test: refused though allowed: $3" >&2; bad=1
	fi
}
HS=PreenKit/HelperService.swift
HC=PreenKit/HelperClient.swift

# Banned everywhere. The passing case is the real sources, checked at the top.
refuse_append "$HC" 'let b1 = NSXPCConnection(machServiceName: "x")'
refuse_append "$HC" 'let b2 = NSXPCListener(machServiceName: "x")'
refuse_append "$HC" 'let b3 = XPC_CONNECTION_MACH_SERVICE_LISTENER'
refuse_append "$HC" 'let b4 = xpc_connection_create(nil, nil)'
refuse_append "$HC" 'let b5 = xpc_connection_create_from_endpoint(e)'
refuse_append "$HS" 'let b6 = SMAppService.agent(plistName: "x")'
refuse_append "$HS" 'let b7 = SMAppService.loginItem(identifier: "x")'
refuse_append PreenUI/Theme.swift 'func b8() { _ = AuthorizationCreate(nil, nil, [], &ref) }'
refuse_append PreenUI/Theme.swift 'func b9() { _ = AuthorizationExecuteWithPrivileges(ref, "x", [], nil, nil) }'
refuse_append PreenUI/Theme.swift 'let b10 = kSMRightBlessPrivilegedHelper'
refuse_append PreenUI/Theme.swift 'let b11 = NSXPCConnection(machServiceName: "x")'

# HelperService.swift
accept_append "$HS" 'func okStatus() -> Bool { SMAppService.daemon(plistName: Self.plistName).status == .enabled }'
refuse_append "$HS" 'func h1() { _ = SMAppService.mainApp.status }'
refuse_append "$HS" 'func h2() { _ = SMAppService.daemon(plistName: "other.plist").status }'
refuse_append "$HS" 'func h3() { _ = SMAppService.daemon(plistName: Self.plistName).statusForLegacyPlist }'
refuse_append "$HS" 'func h4() { SMAppService.openSystemSettingsLoginItems() }'
refuse_append "$HS" 'func h5() { _ = SMAppService.statusForLegacyPlist(at: u) }'
refuse_append "$HS" 'let h6 = "dev.koushamad.preen.other.plist"'
refuse_sed "$HS" 's/dev\.koushamad\.preen\.helper\.plist/dev.koushamad.preen.other.plist/' 'another plist name in HelperService.swift'
refuse_append "$HS" 'static let plistName = "dev.koushamad.preen.helper.plist"'
refuse_append "$HS" 'let plistName = 2'
refuse_append "$HS" 'import ServiceManagement'
refuse_sed "$HS" 's/^import ServiceManagement$/import ServiceManagement.SMAppService/' 'a changed import in HelperService.swift'
refuse_append PreenUI/Theme.swift 'func h8() { _ = SMAppService.daemon(plistName: "dev.koushamad.preen.helper.plist").status }'
refuse_append PreenKit/HelperModel.swift 'func h9() { try? SMAppService.daemon(plistName: "dev.koushamad.preen.helper.plist").register() }'

# LoginLaunch.swift: the row applies only when the file exists. SMAppService.mainApp only.
accept_file PreenKit/LoginLaunch.swift 'import ServiceManagement
enum LoginLaunch { static var on: Bool { SMAppService.mainApp.status == .enabled } }' 'a LoginLaunch.swift with mainApp'
refuse_file PreenKit/LoginLaunch.swift 'import ServiceManagement
enum LoginLaunch { static var on: Bool { SMAppService.daemon(plistName: "x.plist").status == .enabled } }' 'a LoginLaunch.swift with another call'
refuse_file PreenKit/LoginLaunch.swift 'import ServiceManagement
enum LoginLaunch { static func go() { SMAppService.openSystemSettingsLoginItems() } }' 'a LoginLaunch.swift that opens Login Items'
accept_file PreenKit/LoginLaunch.swift 'import ServiceManagement
enum LoginLaunch { static func on() throws { try SMAppService.mainApp.register() }; static func off() throws { try SMAppService.mainApp.unregister() } }' 'a LoginLaunch.swift that registers mainApp'
refuse_file PreenKit/LoginLaunch.swift 'import ServiceManagement
enum LoginLaunch { static func on() throws { try SMAppService.daemon(plistName: "x.plist").register() } }' 'a LoginLaunch.swift that registers a daemon'
refuse_append PreenKit/LoginLaunchModel.swift 'func r1() throws { try SMAppService.mainApp.register() }'

# HelperClient.swift
accept_append "$HC" 'func okData(_ o: xpc_object_t) { var n = 0; _ = xpc_dictionary_get_data(o, "json", &n) }'
refuse_append "$HC" 'func c1(_ c: xpc_connection_t, _ m: xpc_object_t) { xpc_connection_send_message(c, m) }'
refuse_append "$HC" 'func c2(_ c: xpc_connection_t) { xpc_connection_activate(c) }'
refuse_append "$HC" 'func c3() { _ = xpc_connection_create_mach_service("dev.koushamad.preen.helper", nil, 0) }'
refuse_append "$HC" 'func c4() { _ = SecCodeCheckValidity(code, [], nil) }'
refuse_append "$HC" 'func c5() { _ = SecCodeCopyGuestWithAttributes(nil, nil, [], &code) }'
refuse_append "$HC" 'let c6 = kSecCodeInfoEntitlements'
refuse_append "$HC" 'func c7(_ c: xpc_connection_t) { xpc_connection_resume(c) }'
refuse_sed "$HC" 's/dev\.koushamad\.preen\.helper"$/dev.koushamad.preen.other"/' 'another service name in HelperClient.swift'
refuse_sed "$HC" 's/, UInt64(XPC_CONNECTION_MACH_SERVICE_PRIVILEGED))/, 0)/' 'a connection that is not privileged'
refuse_sed "$HC" 's/xpc_connection_set_peer_code_signing_requirement(/xpc_connection_set_target_queue(/' 'a connection without a requirement'
refuse_sed "$HC" 's/^import XPC$/import Foundation/' 'a client without the XPC import'
refuse_sed "$HC" 's/Self\.service, queue/"dev.koushamad.preen.helper", queue/' 'a connection made with a literal name'
# The requirement must be set before the connection is resumed.
rm -rf "$tmp/s"; cp -R "$src" "$tmp/s"
python3 - "$tmp/s/$HC" <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
b = s.index("guard xpc_connection_set_peer_code_signing_requirement(")
s = s.replace("            xpc_connection_resume(connection)\n", "", 1)
s = s[:b] + "xpc_connection_resume(connection)\n            " + s[b:]
open(p, "w").write(s)
PY
if "$here/check-sources.sh" "$tmp/s" >/dev/null 2>&1; then
	echo "check-sources-test: a resume before the requirement was not refused" >&2; bad=1
fi
# Other files may not use XPC or the code-signing calls.
refuse_append PreenUI/Theme.swift 'func x1() { xpc_connection_resume(c) }'
refuse_append PreenUI/Theme.swift 'func x2() { _ = SecCodeCopySelf([], &code) }'
refuse_append PreenKit/HelperModel.swift 'func x3(_ o: xpc_object_t) {}'
refuse_append PreenKit/HelperModel.swift 'let x4 = XPC_TYPE_ERROR'
refuse_append PreenUI/Theme.swift 'import XPC'

# Review r10, should-fix 9: the ways past the XPC rules, each refused.
HM=PreenKit/HelperModel.swift
# (a) The Swift XPC API is banned everywhere.
refuse_append "$HC" 'func a1() { _ = XPCSession(machService: "other", options: .privileged) }'
refuse_append "$HC" 'func a2() { _ = try? XPCListener(service: "other") { _ in } }'
refuse_append "$HC" 'func a3() { _ = XPCPeerRequirement.isFromSameTeam() }'
refuse_append "$HC" 'func a4(_ m: XPCReceivedMessage) {}'
refuse_append "$HC" 'func a5(_ m: XPCDictionary) {}'
refuse_append PreenUI/Theme.swift 'func a6() { _ = XPCSession(machService: "other") }'
# (b) An import that names XPC or ServiceManagement must be the plain line.
refuse_append PreenUI/Theme.swift '@preconcurrency import XPC'
refuse_append PreenUI/Theme.swift 'public import XPC'
refuse_append PreenUI/Theme.swift 'import XPC.session'
refuse_append PreenUI/Theme.swift '@_exported import XPC'
refuse_append PreenUI/Theme.swift 'import struct XPC.XPCSession'
refuse_append PreenUI/Theme.swift '@_exported import ServiceManagement'
refuse_append PreenUI/Theme.swift 'import struct ServiceManagement.SMAppService'
refuse_append PreenUI/Theme.swift 'import
XPC'
refuse_sed "$HC" 's/^import XPC$/@preconcurrency import XPC/' 'a preconcurrency import of XPC in HelperClient.swift'
refuse_sed "$HC" 's/^import XPC$/public import XPC/' 'a public import of XPC in HelperClient.swift'
refuse_sed "$HC" 's/^import XPC$/import XPC.session/' 'a submodule import of XPC in HelperClient.swift'
refuse_sed "$HS" 's/^import ServiceManagement$/@preconcurrency import ServiceManagement/' 'a preconcurrency import of ServiceManagement in HelperService.swift'
refuse_sed "$HS" 's/^import ServiceManagement$/import struct ServiceManagement.SMAppService/' 'a struct import of ServiceManagement in HelperService.swift'
# (c) No backtick outside a comment. The service and plist names are declared once.
refuse_append "$HC" 'enum Nested { static let `service` = "other" }'
refuse_append PreenUI/Theme.swift 'let `x` = 1'
accept_append PreenUI/Theme.swift '// a `note` in a comment'
refuse_append "$HC" 'let c9 = "dev.koushamad.preen.helper"'
refuse_append "$HC" 'let c10 = "dev.koushamad.preen.helper.other"'
refuse_append "$HC" 'enum Nested { static let service = "dev.koushamad.preen.helper" }'
refuse_append "$HC" 'enum Nested { public static let identifier = "dev.koushamad.preen.helper" }'
refuse_append "$HS" 'let c11 = "dev.koushamad.preen.helper"'
refuse_append "$HM" 'let c12 = "dev.koushamad.preen.helper"'
refuse_append PreenUI/Theme.swift 'let c13 = "dev.koushamad.preen.helper"'
# (d) Class and method lookup by name.
refuse_append PreenUI/Theme.swift 'func d1() { _ = Bundle.main.classNamed("NSXPCConnection") }'
refuse_append PreenUI/Theme.swift 'func d2() { _ = Selector("resume") }'
refuse_append PreenUI/Theme.swift 'func d3() { _ = NSClassFromString("NSXPCConnection") }'
refuse_append PreenUI/Theme.swift 'func d4() { _ = NSSelectorFromString("resume") }'
refuse_append "$HC" 'func d5() { _ = Bundle.main.classNamed("NSXPCConnection") }'
refuse_append "$HC" 'func d6(_ o: NSObject) { o.perform(Selector("resume")) }'
refuse_append "$HC" 'func d7(_ o: NSObject) { o.setValue(1, forKey: "x") }'
refuse_append "$HS" 'func d8(_ o: NSObject) { o.perform(sel) }'
refuse_append "$HS" 'func d9(_ o: NSObject) { o.setValue(1, forKey: "x") }'
refuse_append "$HC" 'func d10(_ o: NSObject) { o.perform
(sel) }'
accept_append PreenUI/Theme.swift 'func okPerform(_ q: Queue) { q.perform(work) }'
# (e) Only the helper model registers the helper, and only one line makes the service.
refuse_append PreenUI/Theme.swift 'func e1(_ s: HelperService) { try? s.register() }'
refuse_append PreenUI/Theme.swift 'func e2(_ s: HelperService) async { try? await s.unregister() }'
refuse_append "$HC" 'func e3(_ s: HelperService) { try? s.register() }'
refuse_append "$HC" 'func e4(_ s: HelperService) { s.unregister(completionHandler: { _ in }) }'
accept_append "$HM" 'func okRegister(_ s: HelperService) { try? s.register() }'
refuse_append PreenUI/Theme.swift 'let e5 = SystemHelperService()'
refuse_append "$HC" 'let e6 = SystemHelperService()'
refuse_append "$HM" 'let e7 = SystemHelperService()'
refuse_append "$HM" 'func e8() -> HelperService { SystemHelperService() }'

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
