#!/bin/bash
# Plants each banned call in a copy of the app's sources and checks that
# check-sources.sh refuses it, and that it accepts the sources as they are.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
src=${1:-app/Sources}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

"$here/check-sources.sh" "$src" >/dev/null || { echo "check-sources-test: the real sources were refused" >&2; exit 1; }

# The check judges each file by itself, and the whole tree has just passed. So a
# case needs only the files that the rules or a case name, not all of them: a
# tenth of the work. Two cases at the end run on the whole tree.
whole=$src
small=$tmp/small/Sources
mkdir "$tmp/small"
cp -R "$whole" "$small"
cat "$0" "$here/check-sources.sh" "$here/check-sources.pl" | tr -d '\\' > "$tmp/named"
find "$small" -type f -name '*.swift' | while IFS= read -r f; do
	grep -qF "/${f##*/}" "$tmp/named" || rm "$f"
done
"$here/check-sources.sh" "$small" >/dev/null || { echo "check-sources-test: the small tree was refused" >&2; exit 1; }
src=$small

# Each case runs in its own copy of the sources, several at a time. A case that
# fails writes $tmp/fail.N; one that runs to its end writes $tmp/done.N.
jobs_max=$(sysctl -n hw.ncpu 2>/dev/null || echo 4)
want_cases=496
n=0
bad=0
copytree() { cp -cR "$src" "$s" 2>/dev/null || { rm -rf "$s"; cp -R "$src" "$s"; }; }
# run refused|accepted "message if not so" change [arguments of the change]
run() {
	n=$((n + 1))
	while [ "$(jobs -rp | wc -l)" -ge "$jobs_max" ]; do sleep 0.02; done
	(
		expect=$1 msg=$2
		shift 2
		# The copy is named Sources, as the real tree is: the engine client's exception goes by that path.
		s=$tmp/c$n/Sources
		echo "$msg" > "$tmp/name.$n"
		mkdir "$tmp/c$n"
		copytree
		"$@"
		got=refused
		if "$here/check-sources.sh" "$s" >/dev/null 2>&1; then got=accepted; fi
		[ "$got" = "$expect" ] || echo "check-sources-test: $msg" > "$tmp/fail.$n"
		chmod -R u+rwX "$tmp/c$n"
		rm -rf "$tmp/c$n"
		: > "$tmp/done.$n"
	) &
}
# The changes a case can make to its copy.
unchanged() { :; }
append() { [ -f "$s/$1" ] && printf '%s\n' "$2" >> "$s/$1"; }        # file, line
append_format() { [ -f "$s/$1" ] && printf "$2" >> "$s/$1"; }        # file, printf format
write_file() { printf '%s\n' "$2" > "$s/$1"; }     # file, content
empty_file() { : > "$s/$1"; }                       # file
write_nested() { mkdir "$s/${1%/*}"; write_file "$1" "$2"; }
edit() { sed -i '' "$2" "$s/$1"; }                 # file, sed expression

plant() { run refused "not refused: $1" append PreenUI/Theme.swift "$1"; }
plant 'func a() { try? FileManager.default.removeItem(at: u) }'
plant 'func a2() { _ = Foundation.remove(p) }'
plant 'func a3() { _ = Foundation.link(a, b) }'
plant 'func a4() { Foundation.system("x") }'
plant 'let a5 = remove; _ = a5(p)'
plant 'let a6 = OutputStream(toFileAtPath: p, append: false)'
plant 'let a7 = OutputStream(url: u, append: false)'
plant 'func a8() { _ = fchmod(3, 0) }'
plant 'func a9() { _ = linkat(a, b, c, d, 0) }'
plant 'func a10() { _ = mkfifo(a, 0) }'
plant 'func a11() { _ = mkstemp(a) }'
plant 'func a12() { _ = fclonefileat(a, b, c, 0) }'
plant 'func a13() { _ = syscall(10, p) }'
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

run refused "a missing engine start was not noticed" \
	edit PreenKit/EngineClient.swift 's/let p = Process()/let p = Placeholder()/'

# A write split over two lines is refused.
run refused "a write split over lines was not refused" \
	append_format PreenUI/Theme.swift 'func t() {\n    try? data.write(\n        to: u)\n}\n'

# A file whose name has a space in it is still checked.
run refused "a file with a space in its name was not checked" \
	write_file "PreenUI/Odd Name.swift" 'func u() { try? FileManager.default.removeItem(at: u) }'

# The System Settings call may open only the Full Disk Access page.
run refused "another URL for the settings call was not refused" \
	edit PreenUI/FirstLaunchView.swift 's#x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles#file:///tmp/run.command#'

# The Login Items call is allowed in its own file, as the real sources have it.
# That file must hold it exactly once.
run accepted "the Login Items call in its own file was refused" \
	unchanged
if [ ! -f "$src/PreenUI/LoginItemsSettings.swift" ]; then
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

plant_in_settings() { run refused "not refused in LoginItemsSettings.swift: $1" append PreenUI/LoginItemsSettings.swift "$1"; }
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
run accepted "the icon call in its own file was refused" \
	unchanged
if [ ! -f "$src/PreenUI/AppIcon.swift" ]; then
	echo "check-sources-test: no PreenUI/AppIcon.swift to test" >&2
	bad=1
fi
plant 'func ic1() { _ = NSWorkspace.shared.icon(forFile: path) }'
plant 'func ic2() { let image = NSWorkspace.shared.icon(forFile: path) }'
plant 'func ic3() { _ = NSWorkspace.shared.icon(for: .folder) }'

plant_in_icon() { run refused "not refused in AppIcon.swift: $1" append PreenUI/AppIcon.swift "$1"; }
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
if [ ! -f "$src/PreenUI/FinderReveal.swift" ]; then
	echo "check-sources-test: no PreenUI/FinderReveal.swift to test" >&2
	bad=1
fi
plant 'func fr1() { NSWorkspace.shared.activateFileViewerSelecting([u]) }'
plant_in_reveal() { run refused "not refused in FinderReveal.swift: $1" append PreenUI/FinderReveal.swift "$1"; }
plant_in_reveal 'func ra() { NSWorkspace.shared.open(fileURL) }'
plant_in_reveal 'func rb() { NSWorkspace.shared.recycle([u]) }'
plant_in_reveal 'func rc() { NSWorkspace.shared.activateFileViewerSelecting([url]) }'
plant_in_reveal 'func rd() { NSWorkspace.shared.activateFileViewerSelecting([other]) }'
plant_in_reveal 'func re() { let url = URL(string: path) }'
plant_in_reveal 'func rf() { _ = NSWorkspace.shared.icon(forFile: path) }'
plant_in_reveal 'func rg() { NSWorkspace.shared.selectFile(path, inFileViewerRootedAtPath: "") }'

# The sleep and wake observers are allowed in Preen/SystemStateWatcher.swift only, and only as they are.
plant_in_watcher() { run refused "not refused in SystemStateWatcher.swift: $1" append Preen/SystemStateWatcher.swift "$1"; }
plant_in_watcher 'func wa() { NSWorkspace.shared.open(url) }'
plant_in_watcher 'func wb() { _ = NSWorkspace.shared.runningApplications }'
plant_in_watcher 'func wc() { watch(NSWorkspace.shared.notificationCenter, NSWorkspace.willPowerOffNotification) { $0.sleeping = true } }'

# The end of an app is listened for in Preen/AppEndWatcher.swift only, and nothing else is done there.
plant_in_ends() { run refused "not refused in AppEndWatcher.swift: $1" append Preen/AppEndWatcher.swift "$1"; }
plant_in_ends 'func ea() { NSWorkspace.shared.open(url) }'
plant_in_ends 'func eb() { let name = NSWorkspace.didTerminateApplicationNotification }'
plant_in_ends 'func ec() { app.terminate() }'
plant_in_ends 'func ed() { app.forceTerminate() }'
plant_in_ends 'func ee() { _ = NSRunningApplication.runningApplications(withBundleIdentifier: id) }'
misplaced_ends() { mkdir -p "$s/PreenUI/Preen" && cp "$s/Preen/AppEndWatcher.swift" "$s/PreenUI/Preen/"; }
run refused "a listener for the end of apps at another path was allowed" misplaced_ends

# One page of the App Store is opened, and nothing else from that file.
plant_in_store() { run refused "not refused in AppStorePage.swift: $1" append PreenUI/AppStorePage.swift "$1"; }
plant_in_store 'func sa() { if let url = URL(string: page) { NSWorkspace.shared.open(url) } }'
plant_in_store 'func sb() { _ = URL(string: "https://example.com") }'
plant_in_store 'func sc() { _ = URL(fileURLWithPath: page) }'
run refused "another address of the App Store was allowed" \
	edit PreenUI/AppStorePage.swift 's/macappstore:..showUpdatesPage/https:\/\/example.com/'

# The same file at another path is not the watcher.
misplaced_watcher() { mkdir -p "$s/PreenUI/Preen" && cp "$s/Preen/SystemStateWatcher.swift" "$s/PreenUI/Preen/"; }
run refused "a watcher at another path was allowed" misplaced_watcher

# An AppIcon.swift that has lost its icon call is noticed.
run refused "an icon file without its call was not noticed" \
	edit PreenUI/AppIcon.swift 's/NSWorkspace.shared.icon(forFile: path)/NSImage()/'

# An import split over two lines is refused in another file.
run refused "a split ServiceManagement import was not refused" \
	append_format PreenUI/Theme.swift 'import\nServiceManagement\n'

# A Login Items file that has lost its call is noticed.
run refused "a Login Items file without its call was not noticed" \
	edit PreenUI/LoginItemsSettings.swift 's/SMAppService.openSystemSettingsLoginItems()/print("x")/'

# The table of System Settings pages (PreenUI/PrivacySettings.swift) may hold
# its one open call and addresses that start with the System Settings scheme.
# One passing case: a further page in the table is accepted.
run accepted "a System Settings address in the table was refused" \
	append_format PreenUI/PrivacySettings.swift 'let extraPage = "x-apple.systempreferences:com.apple.preference.security?Privacy_Reminders"\n'
# One failing case: an address of any other kind in that file is refused.
run refused "another kind of address in the table was not refused" \
	append_format PreenUI/PrivacySettings.swift 'let evil = "file:///tmp/run.command"\n'

# Other ways to make an address in the table are refused, one case each.
plant_in_table() { run refused "not refused in PrivacySettings.swift: $1" append PreenUI/PrivacySettings.swift "$1"; }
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
run refused "an address(for:) that is not a read of the table was not noticed" \
	edit PreenUI/PrivacySettings.swift 's/{ table\[key\] ?? fallback }/{ engineValue }/'

# The root helper's files. Each rule has a passing and a failing case.
refuse_append() { run refused "not refused in $1: $2" append "$1" "$2"; }
accept_append() { run accepted "refused in $1 though it is allowed: $2" append "$1" "$2"; }
refuse_sed() { run refused "not refused: $3" edit "$1" "$2"; }
refuse_file() { run refused "not refused: $3" write_file "$1" "$2"; }
accept_file() { run accepted "refused though allowed: $3" write_file "$1" "$2"; }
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
accept_append "$HC" 'func okCount(_ o: xpc_object_t) -> UInt64 { xpc_dictionary_get_uint64(o, "events") }'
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
resume_first() {
	python3 - "$s/$HC" <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
b = s.index("guard xpc_connection_set_peer_code_signing_requirement(")
line = "            xpc_connection_resume(made)\n"
assert s.count(line) == 1
s = s.replace(line, "", 1)
s = s[:b] + "xpc_connection_resume(made)\n            " + s[b:]
open(p, "w").write(s)
PY
}
run refused "a resume before the requirement was not refused" resume_first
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

# HelperConnection.swift, the monitor's one file of XPC. The passing case is
# the real sources, checked at the top.
MC=PreenMonitor/HelperConnection.swift
# The same file anywhere else is refused.
moved() { mkdir -p "$s/${1%/*}"; cp "$s/$MC" "$s/$1"; }
run refused "not refused: a copy of HelperConnection.swift in PreenKit" moved PreenKit/HelperConnection.swift
run refused "not refused: a copy in PreenUI/PreenMonitor" moved PreenUI/PreenMonitor/HelperConnection.swift
run refused "not refused: a copy under another name in PreenMonitor" moved PreenMonitor/OtherConnection.swift
refuse_append "$MC" 'func m1() { _ = xpc_connection_create_mach_service(Self.service, q, UInt64(XPC_CONNECTION_MACH_SERVICE_PRIVILEGED)) }'
refuse_sed "$MC" 's/xpc_connection_set_peer_code_signing_requirement(/xpc_connection_set_target_queue(/' 'a monitor connection without a requirement'
refuse_sed "$MC" 's/guard xpc_connection_set_peer_code_signing_requirement(made, requirement) == 0 else {/_ = xpc_connection_set_peer_code_signing_requirement(made, requirement); do {/' 'a refused requirement that does not stop'
refuse_sed "$MC" 's/ and anchor apple generic/ or anchor apple generic/' 'a weaker requirement'
refuse_sed "$MC" 's/leaf\[subject\.OU\] = /leaf[subject.O] = /' 'a requirement that does not hold the team'
refuse_sed "$MC" 's/let requirement = Self\.requirement(team: team)/let requirement = "anchor apple"/' 'another requirement text'
late_requirement() {
	/usr/bin/awk '
		$0 == "        xpc_connection_resume(made)" { next }
		/^        guard xpc_connection_set_peer_code_signing_requirement\(/ { print "        xpc_connection_resume(made)" }
		{ print }
	' "$s/$MC" > "$s/$MC.new" && mv "$s/$MC.new" "$s/$MC"
}
run refused "a resume before the monitor's requirement was not refused" late_requirement
refuse_sed "$MC" 's/preen\.helper\.monitor"$/preen.helper.other"/' 'another service name in HelperConnection.swift'
refuse_sed "$MC" 's/preen\.helper\.monitor"$/preen.helper"/' "the app's service name as the monitor's service"
refuse_sed "$MC" 's/Self\.service, queue/Self.identifier, queue/' "a connection to the app's service"
refuse_sed "$MC" 's/Self\.service, queue/"dev.koushamad.preen.helper.monitor", queue/' 'a monitor connection made with a literal name'
refuse_append "$MC" 'let m2 = "dev.koushamad.preen.helper"'
refuse_append "$MC" 'let m3 = "dev.koushamad.preen.helper.monitor"'
refuse_sed "$MC" 's/, UInt64(XPC_CONNECTION_MACH_SERVICE_PRIVILEGED))/, 0)/' 'a monitor connection that is not privileged'
refuse_append "$MC" 'let m4 = XPC_CONNECTION_MACH_SERVICE_LISTENER'
refuse_append "$MC" 'let m5 = NSXPCConnection(machServiceName: "x")'
refuse_append "$MC" 'let m6 = NSXPCListener(machServiceName: "x")'
refuse_append "$MC" 'func m7() { _ = XPCSession(machService: "other") }'
refuse_append "$MC" 'func m8(_ c: xpc_connection_t, _ m: xpc_object_t) { xpc_connection_send_message(c, m) }'
refuse_append "$MC" 'func m9(_ o: xpc_object_t) { _ = xpc_data_get_length(o) }'
refuse_append "$MC" 'func m10() { _ = SecCodeCheckValidity(code, [], nil) }'
refuse_append "$MC" 'func m11(_ o: NSObject) { o.setValue(1, forKey: "x") }'
refuse_sed "$MC" 's/^import XPC$/public import XPC/' 'a public import of XPC in HelperConnection.swift'
refuse_sed "$MC" 's/^import XPC$/import Foundation/' 'a monitor connection without the XPC import'
# No other file of the monitor uses them, and the app's client keeps to its own service.
for x in 'func n1() { xpc_connection_resume(c) }' 'import XPC' 'func n2() { _ = SecCodeCopySelf([], &code) }' \
	'let n3 = "dev.koushamad.preen.helper.monitor"'; do
	refuse_append PreenMonitor/ESClientA.swift "$x"
done
refuse_append PreenMonitorCore/HelperLink.swift 'let n4 = "dev.koushamad.preen.helper.monitor"'
refuse_sed "$HC" 's/static let service = "dev\.koushamad\.preen\.helper"$/static let service = "dev.koushamad.preen.helper.monitor"/' "the monitor's service name in HelperClient.swift"

# The network filter's extension and its decisions: what each file may import and do.
NL=PreenFilter/HelperLink.swift
CR=PreenFilter/CodeReader.swift
NP=PreenFilter/FilterProvider.swift
NC=PreenFilterCore/ExtensionParts.swift
refuse_append "$NC" 'import NetworkExtension'
refuse_append "$NC" 'import Security'
refuse_append "$NC" 'import Darwin'
refuse_append PreenUI/Theme.swift 'import NetworkExtension'
refuse_append "$NL" 'import NetworkExtension'
refuse_append "$CR" 'import NetworkExtension'
refuse_append "$CR" '@preconcurrency import Network'
refuse_append "$CR" 'import class NetworkExtension.NEFilterFlow'
refuse_append "$NP" 'import Security'
refuse_append "$NP" 'import XPC'
refuse_append PreenFilter/main.swift 'import Security'
run refused "not refused: a new file in PreenFilter" write_file PreenFilter/Other.swift 'import Foundation'
accept_append "$NC" '// The extension imports NetworkExtension.'
for f in "$NC" "$NP" "$CR" "$NL"; do
	refuse_append "$f" 'func w1() { try? data.write(to: u) }'
done
refuse_append "$NP" 'func w2() { _ = FileHandle.standardError }'
refuse_append "$NC" 'func w3() { _ = UserDefaults.standard }'
refuse_append "$CR" 'func w4() { _ = write(1, p, 1) }'
refuse_append "$NP" 'func s1() { _ = socket(2, 1, 0) }'
refuse_append "$NP" 'func s2() { _ = connect(fd, a, n) }'
refuse_append "$NP" 'func s3() { _ = NWConnection(to: e, using: .tcp) }'
refuse_append "$NC" 'func s4() { _ = URLSession.shared }'
refuse_append "$NP" 'func p1() { _ = Process() }'
refuse_append "$NP" 'func x1() { _ = xpc_connection_create_mach_service(n, q, 0) }'
refuse_append "$NP" 'func x2() { var c: SecCode? }'
refuse_append "$CR" 'func x3() { _ = SecCodeCopySelf([], &c) }'
refuse_append "$CR" 'let x4 = kSecGuestAttributePid'
refuse_append "$CR" 'func x5() { let fd = Foundation.open(plist, O_RDONLY) }'
refuse_sed "$CR" 's/ | O_NOFOLLOW//' 'the code reader follows a link'
refuse_sed "$CR" 's/meets(code, "anchor apple")/meets(code, "anchor apple generic")/' "every developer taken for Apple"
refuse_sed "$NL" 's/xpc_connection_set_peer_code_signing_requirement(/xpc_connection_set_target_queue(/' 'a filter link without a requirement'
refuse_sed "$NL" 's/guard xpc_connection_set_peer_code_signing_requirement(made, requirement) == 0 else {/_ = xpc_connection_set_peer_code_signing_requirement(made, requirement); do {/' 'a refused requirement that does not stop the filter link'
refuse_sed "$NL" 's/ and anchor apple generic/ or anchor apple generic/' 'a weaker requirement in the filter link'
refuse_sed "$NL" 's/preen\.helper\.network"$/preen.helper.monitor"/' "the monitor's service name in the filter link"
refuse_sed "$NL" 's/, UInt64(XPC_CONNECTION_MACH_SERVICE_PRIVILEGED))/, 0)/' 'a filter link that is not privileged'
refuse_append "$NL" 'func x6() { xpc_connection_send_message_with_reply(c, m, q) { _ in } }'
refuse_append "$MC" 'func x7() { xpc_connection_send_message(c, m) }'
refuse_sed "$CR" 's/(team\.flatMap(teamRequirement)\.map { meets(code, \$0) } ?? false)/(team != nil)/' 'a team taken on its own word'
linked() { mkdir -p "$s/PreenUI/PreenFilter"; cp "$s/$NL" "$s/PreenUI/PreenFilter/HelperLink.swift"; }
run refused "not refused: a copy of the filter link in PreenUI" linked

# The Endpoint Security monitor reads two fields of Apple's event whose names
# hold banned words. Those two expressions pass in that one file only.
ESA=PreenMonitor/ESClientA.swift
esu='message.pointee.event.unlink.target'
esr='message.pointee.event.rename'
accept_file "$ESA" "let a = identity($esu))
let b = $esr" 'the two event reads in ESClientA.swift'
accept_append "$ESA" "let c = $esu"
accept_append "$ESA" "let c = $esr"
for x in "$esu" "$esr"; do
	refuse_append PreenMonitor/ESClientB.swift "let x = $x"
	refuse_append PreenUI/Theme.swift "let x = $x"
	refuse_file PreenUI/ESClientA.swift "let x = $x" "$x in PreenUI/ESClientA.swift"
	run refused "not refused in PreenUI/PreenMonitor/ESClientA.swift: $x" \
		write_nested PreenUI/PreenMonitor/ESClientA.swift "let x = $x"
	refuse_append "$ESA" "let x = x$x"
	refuse_append "$ESA" "let x = _$x"
	refuse_append "$ESA" "let x = é$x"
	refuse_append "$ESA" "let x = other.$x"
	refuse_append "$ESA" "let x = ${x}X"
	refuse_append "$ESA" "let x = ${x}_"
	refuse_append "$ESA" "let x = ${x}2"
	refuse_append "$ESA" "let x = ${x}é"
	refuse_append "$ESA" "let x = $x(y)"
	refuse_append "$ESA" "let x = $x (y)"
	refuse_append "$ESA" "let x = $x
	(y)"
done
esx='message.pointee.event.exchangedata.file1'
accept_append PreenMonitor/ESFollow.swift "let c = $esx"
refuse_append PreenUI/Theme.swift "let x = $esx"
refuse_append PreenMonitor/ESFollow.swift 'let x = exchangedata(a, b, 0)'
refuse_append "$ESA" 'let x = unlink(path)'
refuse_append "$ESA" 'let x = rename(a, b)'
refuse_append "$ESA" 'let x = message.pointee.event.unlink'
refuse_append "$ESA" 'let x = message.pointee.event.renamed'
refuse_append "$ESA" "let x = $esu; unlink(path)"
refuse_append "$ESA" "let x = $esr; rename(a, b)"

# The monitor's follow client reads the same two fields.
ESF=PreenMonitor/ESFollow.swift
accept_append "$ESF" "let c = $esu"
accept_append "$ESF" "let c = $esr"
refuse_append "$ESF" 'let x = unlink(path)'
refuse_append "$ESF" 'let x = rename(a, b)'

# The wire word of a moved file is data in one file of the monitor's logic.
FMS=PreenMonitorCore/FollowMessages.swift
accept_append "$FMS" 'let w = "rename"'
refuse_append "$FMS" 'let w = rename(a, b)'
refuse_append "$FMS" 'let w = "rename now"'
refuse_append PreenUI/Theme.swift 'let w = "rename"'

# The arguments of a program are read in ESArguments.swift only, the environment nowhere.
ARG=PreenMonitor/ESArguments.swift
accept_append "$ARG" 'let n = es_exec_arg_count(exec)'
accept_append "$ARG" 'let t = es_exec_arg(exec, 0)'
for x in 'es_exec_arg_count(exec)' 'es_exec_arg(exec, 0)' 'es_exec_arg (exec, 0)'; do
	refuse_append PreenMonitor/ESFollow.swift "let a = $x"
	refuse_append PreenMonitor/ESFacts.swift "let a = $x"
	refuse_append PreenKit/RootRelay.swift "let a = $x"
done
refuse_append PreenMonitor/ESFacts.swift 'let read = es_exec_arg'
refuse_file PreenUI/ESArguments.swift 'let a = es_exec_arg(e, 0)' 'arguments read in PreenUI/ESArguments.swift'
for x in 'es_exec_env_count(exec)' 'es_exec_env(exec, 0)'; do
	refuse_append "$ARG" "let a = $x"
	refuse_append PreenMonitor/ESFollow.swift "let a = $x"
done

# What must never be skipped or read two ways: a file that cannot be read or
# decoded, a link, and text that only a byte or locale trick would hide.
lock() { chmod 000 "$s/$1"; }
lock_folder() { write_nested Locked/a.swift 'let a = 1'; chmod 000 "$s/Locked"; }
link_file() { echo 'let a = 1' > "$s/../o.swift"; ln -s "$s/../o.swift" "$s/PreenUI/Linked.swift"; }
link_folder() { mkdir "$s/../o"; ln -s "$s/../o" "$s/Linked"; }
crlf() { sed -i '' $'s/$/\r/' "$s/$1"; }
run refused "an unreadable file was skipped" lock PreenUI/Theme.swift
run refused "an unreadable folder was skipped" lock_folder
run refused "a link to a file was not noticed" link_file
run refused "a link to a folder was not noticed" link_folder
run refused "a NUL byte was not noticed" append_format PreenUI/Theme.swift 'let a = 1\0\n'
run refused "a NUL inside a banned word hid it" append_format PreenUI/Theme.swift 'remove\0Item(p)\n'
run refused "bytes that are not UTF-8 were not noticed" append_format PreenUI/Theme.swift '// \377\n'
run refused "a no-break space hid a write" append_format PreenUI/Theme.swift 'd.write\302\240(to: u)\n'
run refused "an ideographic space hid a write" append_format PreenUI/Theme.swift 'd.write\343\200\200(to: u)\n'
run refused "a banned word after a non-ASCII letter passed" append PreenUI/Theme.swift 'let éunlink = 1'
run refused "a non-ASCII letter before p.terminate() passed" append PreenKit/EngineClient.swift 'ép.terminate()'
run refused "a non-ASCII letter after .status passed" \
	append PreenKit/HelperService.swift 'let a = SMAppService.daemon(plistName: Self.plistName).statusé'
run refused "a banned word with no newline at the end passed" append_format PreenUI/Theme.swift 'unlink'
run refused "a banned call with CRLF passed" append_format PreenUI/Theme.swift 'x.removeItem(at: u)\r\n'
run refused "code behind a lone carriage return in a comment passed" append_format PreenUI/Theme.swift '// a\r_ = 1\n'
run accepted "a clean CRLF line was refused" append_format PreenUI/Theme.swift 'let a = 1\r\n'
run accepted "an empty file was refused" empty_file PreenUI/Empty.swift
run accepted "a CRLF AppIcon.swift was refused" crlf PreenUI/AppIcon.swift
run refused "a file with a newline in its name was not checked" write_file $'PreenUI/a\nb.swift' 'unlink(p)'

# A file that is not Swift is refused.
run refused "a C file was not noticed" \
	write_file "PreenKit/extra.c" 'int x;'

# README.md, spelled exactly so, is the one other file. The names that are not
# accepted go in a new folder: the file system may ignore case, and a folder
# that has a README.md already would keep that name.
readme_link() { mkdir "$s/Notes"; echo 'a' > "$s/../o.md"; ln -s "$s/../o.md" "$s/Notes/README.md"; }
readme_folder() { mkdir -p "$s/Notes/README.md"; write_file "Notes/README.md/$1" "$2"; }
run accepted "a README.md at the top was refused" write_file README.md 'calls such as removeItem are banned'
run accepted "a README.md in a folder was refused" write_nested Notes/README.md 'calls such as unlink(p) are banned'
run accepted "a clean README.md.swift was refused" write_file PreenUI/README.md.swift 'let a = 1'
run refused "a banned call in README.md.swift passed" write_file PreenUI/README.md.swift 'unlink(p)'
run refused "a readme.md was not noticed" write_nested Notes/readme.md 'a'
run refused "a README.txt was not noticed" write_nested Notes/README.txt 'a'
run refused "a link named README.md was not noticed" readme_link
run refused "a C file in a folder named README.md was not noticed" readme_folder extra.c 'int x;'
run refused "a banned call in a folder named README.md passed" readme_folder a.swift 'unlink(p)'

# The monitor's system extension.
MS=PreenKit/MonitorService.swift
MM=PreenKit/MonitorModel.swift
refuse_append PreenUI/Theme.swift 'import SystemExtensions'
refuse_append PreenUI/Theme.swift 'func m1() { _ = OSSystemExtensionManager.shared }'
refuse_append PreenKit/HelperService.swift 'func m2(_ r: OSSystemExtensionRequest) {}'
refuse_append "$MM" 'let m3 = OSSystemExtensionErrorDomain'
refuse_append PreenUI/Theme.swift 'typealias M4 = SystemExtensions.OSSystemExtensionRequest'
refuse_sed "$MS" 's/^import SystemExtensions$/@preconcurrency import SystemExtensions/' 'a changed import in MonitorService.swift'
refuse_append "$MS" 'import SystemExtensions'
refuse_append "$MS" 'func m5() { _ = OSSystemExtensionRequest.activationRequest(forExtensionWithIdentifier: Self.identifier, queue: .main) }'
refuse_append "$MS" 'func m6() { _ = OSSystemExtensionRequest.deactivationRequest(forExtensionWithIdentifier: Self.identifier, queue: .main) }'
refuse_append "$MS" 'func m7() { _ = OSSystemExtensionRequest.propertiesRequest(forExtensionWithIdentifier: Self.identifier, queue: .main) }'
refuse_sed "$MS" 's/activationRequest(forExtensionWithIdentifier: Self\.identifier,/activationRequest(forExtensionWithIdentifier: other,/' 'an activation for another identifier'
refuse_sed "$MS" 's/deactivationRequest(forExtensionWithIdentifier: Self\.identifier,/deactivationRequest(forExtensionWithIdentifier: "x",/' 'a deactivation for another identifier'
refuse_sed "$MS" 's/propertiesRequest(forExtensionWithIdentifier: Self\.identifier,/propertiesRequest(forExtensionWithIdentifier: other,/' 'a properties request for another identifier'
refuse_sed "$MS" 's/identifier = "dev\.koushamad\.preen\.monitor"/identifier = "dev.koushamad.preen.other"/' 'another identifier in MonitorService.swift'
refuse_append "$MS" 'private let identifier = "x"'
accept_append "$MS" '// OSSystemExtensionManager is used above.'
refuse_append PreenUI/Theme.swift 'func m8() { _ = SystemMonitorService() }'
refuse_append "$MM" 'func m9() { _ = SystemMonitorService() }'
accept_append PreenUI/Theme.swift '// SystemMonitorService is made by the model.'

# The network filter's configuration, in the window's one file for it.
FS=PreenKit/FilterService.swift
FM=PreenKit/FilterModel.swift
refuse_append PreenUI/Theme.swift 'import NetworkExtension'
refuse_append "$FM" 'import NetworkExtension'
refuse_append "$MS" 'import NetworkExtension'
refuse_append PreenUI/Theme.swift 'func n1() { _ = NEFilterManager.shared() }'
refuse_append "$FM" 'func n2(_ c: NEFilterProviderConfiguration) {}'
refuse_append "$MS" 'func n3() { _ = NEFilterManager.shared() }'
refuse_append "$FS" 'import SystemExtensions'
refuse_append "$FS" 'import NetworkExtension'
refuse_append "$FS" 'func n4() { _ = NEVPNManager.shared() }'
refuse_append "$FS" 'func n5(_ p: NEFilterProviderConfiguration) { p.filterPackets = true }'
refuse_append "$FS" 'func n6() { _ = OSSystemExtensionRequest.activationRequest(forExtensionWithIdentifier: Self.identifier, queue: .main) }'
refuse_sed "$FS" 's/filterPackets = false/filterPackets = true/' 'a packet filter'
refuse_sed "$FS" 's/filterSockets = true/filterSockets = false/' 'no socket filter'
refuse_sed "$FS" 's/filterDataProviderBundleIdentifier = Self\.identifier/filterDataProviderBundleIdentifier = other/' 'another data provider'
refuse_sed "$FS" 's/identifier = "dev\.koushamad\.preen\.network"/identifier = "dev.koushamad.preen.monitor"/' 'another identifier in FilterService.swift'
refuse_sed "$FS" 's/activationRequest(forExtensionWithIdentifier: Self\.identifier,/activationRequest(forExtensionWithIdentifier: other,/' 'a filter activation for another identifier'
refuse_sed "$FS" 's/deactivationRequest(forExtensionWithIdentifier: Self\.identifier,/deactivationRequest(forExtensionWithIdentifier: "x",/' 'a filter deactivation for another identifier'
accept_append "$FS" '// NEFilterManager is used above.'
refuse_append PreenUI/Theme.swift 'func n7() { _ = SystemFilterService() }'
refuse_append "$FM" 'func n8() { _ = SystemFilterService() }'
accept_append PreenUI/Theme.swift '// SystemFilterService is made by the model.'

# The on-device model has one file, and the model off this Mac has none.
AO=PreenKit/AppleOpinion.swift
refuse_append PreenKit/AgentsModel.swift 'import FoundationModels'
refuse_append PreenUI/Theme.swift '@preconcurrency import FoundationModels'
refuse_append PreenKit/AgentsOpinion.swift 'let o1 = FoundationModels.SystemLanguageModel.default'
refuse_append PreenKit/AgentsOpinion.swift 'func o2() { _ = LanguageModelSession() }'
refuse_append PreenUI/Theme.swift 'let o3 = SystemLanguageModel.default'
refuse_append "$AO" 'func o4() { _ = PrivateCloudComputeLanguageModel() }'
refuse_append "$AO" 'let o5 = privateCloudCompute'
refuse_append PreenUI/Theme.swift 'let o6 = PrivateCloudComputeLanguageModel.self'
accept_append "$AO" 'func o7() { _ = 0 }'

PR=PreenKit/PictureReader.swift
PP=PreenKit/PicturePrint.swift
refuse_append PreenUI/Theme.swift 'import Vision'
refuse_append PreenUI/Theme.swift 'import ImageIO'
refuse_append PreenKit/PictureCompare.swift 'func p1() { _ = VNImageRequestHandler.self }'
refuse_append PreenUI/Theme.swift 'func p2(_ d: CFData) { _ = CGImageSourceCreateWithData(d, nil) }'
refuse_append "$PR" 'func p3() { _ = CGImageDestinationFinalize }'
refuse_append "$PP" 'func p4() { _ = FileManager.default }'
refuse_append "$PR" 'func p5(_ h: FileHandle) {}'
refuse_append "$PR" 'func p6() { _ = Foundation.write(1, nil, 0) }'
refuse_append "$PR" 'func p7() { _ = Foundation.open("/x", O_RDONLY) }'
refuse_append PreenUI/Theme.swift 'func p8() { _ = Foundation.open("/x", O_RDONLY) }'
refuse_sed "$PR" 's/ | O_NOFOLLOW//' 'the reader follows a link'
accept_append "$PP" 'func p9() { _ = VNImageRequestHandler.self }'

# A picture is loaded by the reader only, and the two picture files neither write nor send.
refuse_append PreenUI/Theme.swift 'func l1() { _ = NSImage(contentsOf: u) }'
refuse_append PreenUI/Theme.swift 'func l2() { _ = NSImage(contentsOfFile: p) }'
refuse_append PreenUI/Theme.swift 'func l3() { _ = NSImage(byReferencing: u) }'
refuse_append PreenUI/Theme.swift 'func l4() { _ = NSImage(byReferencingFile: p) }'
refuse_append PreenUI/Theme.swift 'func l5() { _ = CIImage(contentsOf: u) }'
refuse_append PreenKit/FilesSimilar.swift 'func l6() { _ = CGDataProvider(url: u as CFURL) }'
refuse_append PreenKit/FilesSimilar.swift 'func l7() { _ = CGDataProvider(filename: p) }'
refuse_append PreenKit/FilesSimilar.swift 'func l8() { _ = NSImage.init(contentsOfFile: p) }'
refuse_append PreenUI/Theme.swift "$(printf 'func l9() { _ = NSImage(\n contentsOf: u) }')"
refuse_append PreenUI/Theme.swift 'func l10() { let i: NSImage? = .init(contentsOfFile: p); _ = i }'
refuse_append PreenUI/Theme.swift 'func l11() { _ = NSImageRep(contentsOfFile: p) }'
refuse_append PreenUI/Theme.swift 'func l12() { _ = NSBitmapImageRep.imageReps(withContentsOfFile: p) }'
refuse_append "$PR" 'func q0() { _ = URLSession.shared }'
refuse_append "$PR" 'func q1() { _ = writev(1, v, 1) }'
refuse_append "$PR" 'func q2() { _ = pwrite(1, b, 1, 0) }'
refuse_append "$PR" 'func q3() { _ = fsetxattr(1, n, v, 1, 0, 0) }'
refuse_append "$PR" 'func q4() { _ = setxattr(n, n, v, 1, 0, 0) }'
refuse_append "$PR" 'func q5() { _ = FileManager.default }'
refuse_append "$PP" 'func q0() { _ = URLSession.shared }'
refuse_append "$PP" 'func q1() { _ = writev(1, v, 1) }'
refuse_append "$PP" 'func q2() { _ = pwrite(1, b, 1, 0) }'
refuse_append "$PP" 'func q3() { _ = fsetxattr(1, n, v, 1, 0, 0) }'
refuse_append "$PP" 'func q4() { _ = setxattr(n, n, v, 1, 0, 0) }'
refuse_append "$PP" 'func q5() { _ = FileManager.default }'
# On the whole tree: a file that no rule names is checked too, also the last one.
src=$whole
last=$(cd "$whole" && find PreenUI -type f -name '*.swift' | LC_ALL=C sort | while IFS= read -r f; do
	[ -f "$small/$f" ] || echo "$f"
done | tail -1)
[ -n "$last" ] || { echo "check-sources-test: no file outside the small tree" >&2; bad=1; }
run accepted "the whole tree was refused" unchanged
refuse_append "$last" 'func z() { _ = unlink(p) }'

wait
# The entry without its second file must refuse, not pass with nothing checked.
mkdir "$tmp/alone"
cp "$here/check-sources.sh" "$tmp/alone/"
if "$tmp/alone/check-sources.sh" "$src" >/dev/null 2>&1; then
	echo "check-sources-test: not refused when the per-file check cannot run" >&2
	bad=1
fi
ran=0
i=0
while [ "$i" -lt "$n" ]; do
	i=$((i + 1))
	if [ -f "$tmp/done.$i" ]; then
		ran=$((ran + 1))
	else
		echo "check-sources-test: a case did not run to its end: $(cat "$tmp/name.$i" 2>/dev/null)" >&2
		bad=1
	fi
	[ ! -f "$tmp/fail.$i" ] || { cat "$tmp/fail.$i" >&2; bad=1; }
done
echo "check-sources-test: $ran cases ran"
[ "$ran" -ge "$want_cases" ] || { echo "check-sources-test: expected $want_cases cases" >&2; bad=1; }
[ "$bad" -eq 0 ] || exit 1
echo "check-sources-test: ok"
