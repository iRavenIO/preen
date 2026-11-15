import Foundation
@testable import PreenKit

/// Made-up apps for the pictures of the applications module, shaped like the
/// engine's recorded stream (core/serve/testdata/apps.out.jsonl): the same
/// fields, under a made-up home.
extension Recorded {
    static let appsModule = HelloModule(
        id: "applications", title: "Applications",
        summary: "Uninstall apps with the files they left behind, reset an app, and find the data of apps that are gone.",
        groups: [HelloModuleGroup(id: "installed-apps", title: "Installed apps"),
                 HelloModuleGroup(id: "leftovers", title: "Leftovers of removed apps")])

    static let appsHello: [HelloModule] = [
        HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove."),
        appsModule,
    ]

    private static func part(_ key: String, _ name: String, _ appID: String, _ kind: String, _ match: String,
                             _ path: String, mb: Double, days: Double = 3, risk: String = "review",
                             holds: String = "", def: Bool? = nil, partial: Bool = false, blocked: String = "",
                             by: String = "", keys: [String] = [], tag: String? = nil) -> ItemBody {
        let isDefault = def ?? ((match == "id" || match == "container") && risk == "review" && holds.isEmpty && !partial && keys.isEmpty)
        let size = Int64(mb * 1_000_000)
        return ItemBody(id: "\(key)-\(tag ?? kind)", path: path, rule: "apps.part", module: "applications",
                        group: "installed-apps", title: (path as NSString).lastPathComponent, risk: risk, remove: "trash",
                        sizeOnDisk: size, nominalSize: size, lastUsed: ago(days), partial: partial, blocked: blocked,
                        blockedBy: by, appKey: keys.isEmpty ? key : "", appKeys: keys, app: appID, appName: name,
                        part: kind, match: match, holds: holds, appDefault: isDefault)
    }

    private static func bundle(_ key: String, _ name: String, _ appID: String, mb: Double, opened: Double?,
                               risk: String = "review", blocked: String = "", by: String = "", partial: Bool = false) -> ItemBody {
        let size = Int64(mb * 1_000_000)
        return ItemBody(id: "\(key)-bundle", path: "/Applications/\(name).app", rule: "apps.bundle", module: "applications",
                        group: "installed-apps", title: "\(name).app", risk: risk, remove: "trash", sizeOnDisk: size,
                        nominalSize: size, lastUsed: opened.map(ago), partial: partial, blocked: blocked, blockedBy: by,
                        appKey: key, app: appID, appName: name, part: "bundle", match: "bundle",
                        appDefault: blocked.isEmpty && !partial && risk == "review",
                        unused: (opened ?? 0) > 183)
    }

    private static func leftover(_ id: String, _ appID: String, _ kind: String, _ dir: String, mb: Double, days: Double,
                                 risk: String = "review", holds: String = "") -> ItemBody {
        let size = Int64(mb * 1_000_000)
        return ItemBody(id: id, path: home + "/Library/" + dir + "/" + appID, rule: "apps.leftover", module: "applications",
                        group: "leftovers", title: appID, risk: risk, remove: "trash", sizeOnDisk: size, nominalSize: size,
                        lastUsed: ago(days), label: appID, app: appID, appName: appID, part: kind, holds: holds)
    }

    private static let sup = home + "/Library/Application Support/"
    private static let cch = home + "/Library/Caches/"

    static let appItems: [ItemBody] = [
        // A normal app: a bundle, default parts, and parts that are ticked one by one.
        bundle("k1", "Pixel Studio", "com.example.pixelstudio", mb: 1_240, opened: 10),
        part("k1", "Pixel Studio", "com.example.pixelstudio", "support", "id", sup + "com.example.pixelstudio", mb: 640),
        part("k1", "Pixel Studio", "com.example.pixelstudio", "caches", "id", cch + "com.example.pixelstudio", mb: 310),
        part("k1", "Pixel Studio", "com.example.pixelstudio", "preferences", "id",
             home + "/Library/Preferences/com.example.pixelstudio.plist", mb: 0.004),
        part("k1", "Pixel Studio", "com.example.pixelstudio", "container", "container",
             home + "/Library/Containers/com.example.pixelstudio", mb: 90, holds: "documents"),
        part("k1", "Pixel Studio", "com.example.pixelstudio", "support", "name", sup + "Pixel Studio", mb: 12, tag: "support-name"),
        // Not opened for more than a year.
        bundle("k2", "Old Notes", "com.example.oldnotes", mb: 82, opened: 430),
        part("k2", "Old Notes", "com.example.oldnotes", "support", "id", sup + "com.example.oldnotes", mb: 21),
        // Running right now.
        bundle("k3", "Mail Plus", "com.example.mailplus", mb: 310, opened: 1, blocked: "owner-running", by: "Mail Plus"),
        part("k3", "Mail Plus", "com.example.mailplus", "support", "id", sup + "com.example.mailplus", mb: 880,
             blocked: "owner-running", by: "Mail Plus"),
        // Owned by root: cannot be moved without the helper.
        bundle("k4", "Sync Tool", "com.example.synctool", mb: 140, opened: 55, blocked: "needs-admin"),
        part("k4", "Sync Tool", "com.example.synctool", "caches", "id", cch + "com.example.synctool", mb: 66),
        // A protected kind of app: its bundle needs its own yes.
        bundle("k5", "Vault Pass", "com.example.vaultpass", mb: 95, opened: 4, risk: "never-auto"),
        part("k5", "Vault Pass", "com.example.vaultpass", "support", "id", sup + "com.example.vaultpass", mb: 8),
        // No recorded opening date.
        bundle("k6", "Quiet Helper", "com.example.quiethelper", mb: 12, opened: nil),
        part("k6", "Quiet Helper", "com.example.quiethelper", "caches", "id", cch + "com.example.quiethelper", mb: 3),
        // A part that two apps share.
        part("k1", "Pixel Studio", "com.example.shared", "support", "id", sup + "com.example.shared", mb: 28,
             keys: ["k1", "k6"], tag: "shared"),
        // Leftovers of apps that are gone.
        leftover("l1", "com.gone.editor", "support", "Application Support", mb: 210, days: 120),
        leftover("l2", "com.gone.player", "scripts", "Application Scripts", mb: 0.012, days: 300),
        leftover("l3", "com.gone.virtualbox", "container", "Containers", mb: 1_400, days: 200, risk: "never-auto", holds: "large"),
    ]

    private static func systemFile(_ id: String, _ key: String, _ name: String, _ appID: String, _ path: String,
                                   by: String, mb: Double, leftover: Bool) -> ItemBody {
        let size = Int64(mb * 1_000_000)
        return ItemBody(id: id, path: path, rule: leftover ? "apps.leftover" : "apps.part", module: "applications",
                        group: leftover ? "leftovers" : "installed-apps", title: (path as NSString).lastPathComponent,
                        risk: "never-auto", remove: "trash", sizeOnDisk: size, nominalSize: size, lastUsed: ago(40),
                        blocked: "needs-admin", blockedBy: by, appKey: leftover ? "" : key, app: appID, appName: name,
                        part: "system", match: leftover ? "" : "id")
    }

    /// The apps of `appItems` with files of apps under /Library: two under an
    /// installed app, and two of an app that is gone.
    static let appItemsWithSystem: [ItemBody] = appItems + [
        systemFile("sys1", "k1", "Pixel Studio", "com.example.pixelstudio",
                   "/Library/LaunchDaemons/com.example.pixelstudio.helper.plist", by: "a launch daemon", mb: 0.004, leftover: false),
        systemFile("sys2", "k1", "Pixel Studio", "com.example.pixelstudio",
                   "/Library/PrivilegedHelperTools/com.example.pixelstudio.helper", by: "a privileged helper tool", mb: 1.8, leftover: false),
        systemFile("sys3", "", "com.gone.render", "com.gone.render", "/Library/LaunchDaemons/com.gone.render.plist",
                   by: "a launch daemon", mb: 0.004, leftover: true),
        systemFile("sys4", "", "com.gone.render", "com.gone.render", "/Library/Application Support/com.gone.render",
                   by: "a support folder for all users", mb: 36, leftover: true),
    ]

    static let appNotes: [NoteBody] = [
        NoteBody(rule: "apps.bundle", path: "", reason: "bundle-refused", detail: "2 apps (1 owned by root, 1 on another volume)"),
        NoteBody(rule: "apps.leftover", path: home + "/Library/Application Support", reason: "no-evidence",
                 detail: "4 folders with an id for a name"),
        NoteBody(rule: "apps.leftover", path: "", reason: "no-id", detail: "1 installed app has no bundle id, so its data is held back by name"),
    ]

    static func appsGroups() -> [GroupBody] {
        let installed = appItems.filter { $0.group == "installed-apps" }
        let left = appItems.filter { $0.group == "leftovers" }
        return [
            GroupBody(id: "installed-apps", title: "Installed apps", rules: ["apps.bundle", "apps.part"],
                      items: installed.count, size: installed.reduce(0) { $0 + $1.sizeOnDisk }),
            GroupBody(id: "leftovers", title: "Leftovers of removed apps", rules: ["apps.leftover"],
                      items: left.count, size: left.reduce(0) { $0 + $1.sizeOnDisk }),
        ]
    }

    static func appsScan(items: [ItemBody] = appItems, groups: [GroupBody]? = nil,
                         notes: [NoteBody] = appNotes) -> [ScreenEngine.Step] {
        items.map { .event(.item(ItemEvent(requestID: "x", item: $0))) } + [
            .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", notes: notes, groups: groups ?? appsGroups(),
                                           free: FreeBody(raw: 48_200_000_000, withPurgeable: 61_000_000_000)))),
        ]
    }

    static func plan(_ accepted: [String], rejected: [(String, String, String)] = []) -> ScreenEngine.Step {
        .event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: accepted.map { AcceptedBody(item: $0, action: "trash") },
            rejected: rejected.map { RejectedBody(item: $0.0, reason: $0.1, detail: $0.2) })))
    }

    static func appResult(_ id: String, _ state: String, reason: String = "", dry: Bool = false) -> ScreenEngine.Step {
        let it = appItems.first { $0.id == id }
        return .event(.result(ResultEvent(requestID: "x", item: id, path: it?.path ?? "", state: state, reason: reason,
                                          bytes: state == "trashed" ? (it?.sizeOnDisk ?? 0) : 0, dryRun: dry,
                                          trashedTo: state == "trashed" ? home + "/.Trash/" + (it?.title ?? id) : "")))
    }
}
