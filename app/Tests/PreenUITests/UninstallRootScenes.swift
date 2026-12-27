import Foundation
@testable import PreenKit

/// Made-up apps for the pictures of the uninstall that the administrator's helper finishes, shaped like the engine's
/// recorded streams (core/serve/testdata/rootrelay/un-*): the same fields, under a made-up home. Nothing here names a
/// real product.
extension Recorded {
    static let rootCaps = uninstallCaps + [uninstallRootCapability]

    private static func rootBundle(_ key: String, _ name: String, _ appID: String, bytes: Int64, admin: AppAdminBody?,
                                   blocked: String = "", by: String = "") -> ItemBody {
        ItemBody(id: "\(key)-bundle", path: "/Applications/\(name).app", rule: "apps.bundle", module: "applications",
                 group: "installed-apps", title: "\(name).app", risk: "review", remove: "trash", sizeOnDisk: bytes,
                 nominalSize: bytes, lastUsed: ago(20), blocked: blocked, blockedBy: by, appKey: key, app: appID, appName: name,
                 part: "bundle", match: "bundle", appDefault: false, administrator: admin)
    }

    private static func personPart(_ key: String, _ name: String, _ appID: String, bytes: Int64) -> ItemBody {
        ItemBody(id: "\(key)-support", path: home + "/Library/Application Support/" + appID, rule: "apps.part", module: "applications",
                 group: "installed-apps", title: appID, risk: "review", remove: "trash", sizeOnDisk: bytes, nominalSize: bytes,
                 lastUsed: ago(3), appKey: key, app: appID, appName: name, part: "support", match: "id", appDefault: true)
    }

    private static func rootPart(_ id: String, _ key: String, _ name: String, _ appID: String, _ part: String, _ path: String,
                                 bytes: Int64) -> ItemBody {
        ItemBody(id: id, path: path, rule: "apps.part", module: "applications", group: "installed-apps",
                 title: "Apps of the whole Mac that need an administrator", risk: "review", remove: "trash", sizeOnDisk: bytes,
                 nominalSize: bytes, appKey: key, app: appID, appName: name, part: part, match: "id", by: administratorBy,
                 appPath: "/Applications/\(name).app")
    }

    static let relayAdmin = AppAdminBody(files: 2, bytes: 12_288, bundleBytes: 1_100_000_000, stops: ["com.example.relaymeet.daemon"],
                                         signature: "developer-id", signedBy: "Relay Meet Ltd",
                                         text: "The app and 2 files are removed as administrator.")
    static let tunnelAdmin = AppAdminBody(files: 1, bytes: 8_192, bundleBytes: 210_000_000, stops: [],
                                          signature: "developer-id", signedBy: "Tunnel Labs",
                                          text: "The app and 1 file are removed as administrator.")

    static let rootItems: [ItemBody] = [
        // An app the helper moves: its bundle is root-owned, and it has a daemon and a helper tool.
        rootBundle("kr", "Relay Meet", "com.example.relaymeet.app", bytes: 1_100_000_000, admin: relayAdmin),
        personPart("kr", "Relay Meet", "com.example.relaymeet.app", bytes: 210_000_000),
        rootPart("kr-daemon", "kr", "Relay Meet", "com.example.relaymeet.app", "system", "/Library/LaunchDaemons/com.example.relaymeet.daemon.plist", bytes: 4_096),
        rootPart("kr-helper", "kr", "Relay Meet", "com.example.relaymeet.app", "system", "/Library/PrivilegedHelperTools/com.example.relaymeet.daemon", bytes: 8_192),
        // A second one, for a confirmation of two apps.
        rootBundle("kq", "Tunnel Pro", "com.example.tunnelpro.pro", bytes: 210_000_000, admin: tunnelAdmin),
        personPart("kq", "Tunnel Pro", "com.example.tunnelpro.pro", bytes: 34_000_000),
        rootPart("kq-helper", "kq", "Tunnel Pro", "com.example.tunnelpro.pro", "helper", "/Library/PrivilegedHelperTools/com.example.tunnelpro.helper", bytes: 8_192),
        // An app macOS keeps, and an app that holds a system extension.
        rootBundle("km", "Preview Lite", "com.example.previewlite", bytes: 8_000_000, admin: nil, blocked: "macos"),
        rootBundle("ke", "Net Filter", "com.example.netfilter", bytes: 64_000_000, admin: nil, blocked: "system-extension"),
        // A normal app, owned by the person.
        ItemBody(id: "kp-bundle", path: "/Applications/Pixel Studio.app", rule: "apps.bundle", module: "applications",
                 group: "installed-apps", title: "Pixel Studio.app", risk: "review", remove: "trash", sizeOnDisk: 1_240_000_000,
                 nominalSize: 1_240_000_000, lastUsed: ago(10), appKey: "kp", app: "com.example.pixelstudio", appName: "Pixel Studio",
                 part: "bundle", match: "bundle", appDefault: true),
    ]

    static func rootGroups() -> [GroupBody] {
        [GroupBody(id: "installed-apps", title: "Installed apps", rules: ["apps.bundle", "apps.part"], items: rootItems.count,
                   size: rootItems.reduce(0) { $0 + $1.sizeOnDisk })]
    }

    static func rootScan(notes: [NoteBody] = []) -> [ScreenEngine.Step] {
        appsScan(items: rootItems, groups: rootGroups(), notes: notes)
    }

    static let bigRestore = RestoreFacts(available: false, entries: 4200, bytes: 1_100_000_000, why: "")
    static let smallRestore = RestoreFacts(available: true, entries: 3, bytes: 8_192)

    /// The plan for Relay Meet alone, or with Tunnel Pro as well.
    static func rootPlan(two: Bool = false) -> ScreenEngine.Step {
        var accepted = [AcceptedBody(item: "kr-support", action: "trash"),
                        AcceptedBody(item: "kr-bundle", action: "trash", by: administratorBy, restore: bigRestore),
                        AcceptedBody(item: "kr-daemon", action: "trash", by: administratorBy, restore: smallRestore),
                        AcceptedBody(item: "kr-helper", action: "trash", by: administratorBy, restore: smallRestore)]
        var dry = [
            RootDryLine(item: "kr-bundle", path: "/Applications/Relay Meet.app", state: "trashed", bytes: 1_100_000_000,
                        trashedTo: "/Users/person/.Trash/Relay Meet.app", restore: bigRestore),
            RootDryLine(item: "kr-daemon", path: "/Library/LaunchDaemons/com.example.relaymeet.daemon.plist", state: "trashed", bytes: 4_096,
                        trashedTo: "/Users/person/.Trash/com.example.relaymeet.daemon.plist", restore: smallRestore),
            RootDryLine(item: "kr-helper", path: "/Library/PrivilegedHelperTools/com.example.relaymeet.daemon", state: "trashed", bytes: 8_192,
                        trashedTo: "/Users/person/.Trash/com.example.relaymeet.daemon", restore: smallRestore),
        ]
        var apps = [RootPlanAppBody(appKey: "kr", name: "Relay Meet", bundleID: "com.example.relaymeet.app", item: "kr-bundle")]
        var stops = [RootStopBody(appKey: "kr", name: "Relay Meet", labels: ["com.example.relaymeet.daemon"])]
        var items = 3, bytes: Int64 = 1_100_012_288
        if two {
            accepted += [AcceptedBody(item: "kq-support", action: "trash"),
                         AcceptedBody(item: "kq-bundle", action: "trash", by: administratorBy, restore: bigRestore),
                         AcceptedBody(item: "kq-helper", action: "trash", by: administratorBy, restore: smallRestore)]
            dry += [RootDryLine(item: "kq-bundle", path: "/Applications/Tunnel Pro.app", state: "trashed", bytes: 210_000_000,
                                trashedTo: "/Users/person/.Trash/Tunnel Pro.app", restore: bigRestore),
                    RootDryLine(item: "kq-helper", path: "/Library/PrivilegedHelperTools/com.example.tunnelpro.helper", state: "trashed",
                                bytes: 8_192, trashedTo: "/Users/person/.Trash/com.example.tunnelpro.helper", restore: smallRestore)]
            apps.append(RootPlanAppBody(appKey: "kq", name: "Tunnel Pro", bundleID: "com.example.tunnelpro.pro", item: "kq-bundle"))
            items += 2; bytes += 210_008_192
        }
        let settings = [SettingsPlanBody(
            appKey: "kr", name: "Relay Meet", bundleID: "com.example.relaymeet.app",
            reset: [SettingsResetBody(key: "kTCCServiceCamera", service: "Camera", plain: "Camera"),
                    SettingsResetBody(key: "kTCCServiceMicrophone", service: "Microphone", plain: "Microphone"),
                    SettingsResetBody(key: "kTCCServiceScreenCapture", service: "ScreenCapture", plain: "Screen recording")],
            stop: [], left: [SettingsLeftBody(plain: "Notifications", pane: "notifications")])]
        return .event(.planReady(PlanReadyEvent(
            requestID: "x", plan: "p1", accepted: accepted, settings: settings,
            administrator: RootPlanPart(items: items, bytes: bytes, dry: dry, apps: apps, stops: stops),
            person: PersonPlanPart(items: two ? 2 : 1, bytes: two ? 244_000_000 : 210_000_000))))
    }

    static func rootResult(_ id: String, path: String, bytes: Int64, state: String = "trashed", reason: String = "", detail: String = "",
                           restore: RestoreFacts?, record: String) -> ScreenEngine.Step {
        .event(.result(ResultEvent(requestID: "x", item: id, path: path, state: state, reason: reason, bytes: bytes, dryRun: false,
                                   trashedTo: state == "trashed" ? "/Users/person/.Trash/" + (path as NSString).lastPathComponent : "",
                                   detail: detail, by: administratorBy, restore: restore, record: record)))
    }
}
