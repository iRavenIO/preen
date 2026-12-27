import Foundation
@testable import PreenKit

/// Recorded data for the screens: a made-up home, never the real one.
enum Recorded {
    static let home = "/Users/someone"
    /// The one reference time for every picture: nothing reads the real clock.
    static let now = Date(timeIntervalSince1970: 1_800_000_000)

    static func ago(_ days: Double) -> String {
        ISO8601DateFormatter().string(from: now.addingTimeInterval(-days * 86_400))
    }

    static func item(_ id: String, _ path: String, group: String, mb: Int64, days: Double? = nil,
                     risk: String = "safe", pre: Bool = true, partial: Bool = false,
                     blocked: String = "", by: String = "") -> ItemBody {
        let size = mb * 1_000_000
        return ItemBody(id: id, path: home + path, rule: "r-\(group)", module: "cleanup", group: group,
                        title: (path as NSString).lastPathComponent, risk: risk, remove: "delete",
                        preselected: pre, sizeOnDisk: size, nominalSize: size,
                        lastUsed: days.map(ago), partial: partial, blocked: blocked, blockedBy: by)
    }

    static let items: [ItemBody] = [
        item("a1", "/Library/Caches/com.example.Browser", group: "user-caches", mb: 1_840, days: 2),
        item("a2", "/Library/Caches/com.example.Editor", group: "user-caches", mb: 620, days: 9),
        item("a3", "/Library/Caches/com.example.Player", group: "user-caches", mb: 310, days: 40),
        item("a4", "/Library/Caches/com.example.Notes", group: "user-caches", mb: 96, days: 130),
        item("a5", "/Library/Caches/com.example.Mail", group: "user-caches", mb: 480, days: 1,
             pre: false, blocked: "owner-running", by: "Mail"),
        item("a6", "/Library/Caches/com.example.Photos", group: "user-caches", mb: 75, days: 5, pre: false, partial: true),
        item("l1", "/Library/Logs/DiagnosticReports", group: "user-logs", mb: 220, days: 21),
        item("l2", "/Library/Logs/com.example.Editor", group: "user-logs", mb: 48, days: 3),
        item("d1", "/Library/Developer/Xcode/DerivedData/App-abc123", group: "xcode", mb: 3_100, days: 12),
        item("d2", "/Library/Developer/CoreSimulator/Devices/9F2A", group: "simulators", mb: 5_400, days: 60,
             risk: "never-auto", pre: false),
        item("t1", "/.Trash/old-installer.dmg", group: "trash", mb: 1_200, days: 80, risk: "review", pre: false),
    ]

    static func groups(noAccess: Bool = false) -> [GroupBody] {
        [
            GroupBody(id: "user-caches", title: "App caches", items: 6, size: 3_421_000_000),
            GroupBody(id: "user-logs", title: "Logs", items: 2, size: 268_000_000),
            GroupBody(id: "xcode", title: "Xcode files", items: 1, size: 3_100_000_000),
            GroupBody(id: "simulators", title: "Device simulators", items: 1, size: 5_400_000_000),
            GroupBody(id: "trash", title: "Trash", items: noAccess ? 0 : 1, size: noAccess ? 0 : 1_200_000_000,
                      state: noAccess ? "no-access" : "ok"),
            GroupBody(id: "installers", title: "Old installers", items: 0, size: 0, state: "empty"),
        ]
    }

    static func scanSteps(noAccess: Bool = false) -> [ScreenEngine.Step] {
        let shown = noAccess ? items.filter { $0.group != "trash" } : items
        return shown.map { .event(.item(ItemEvent(requestID: "x", item: $0))) } + [
            .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", groups: groups(noAccess: noAccess),
                                           free: FreeBody(raw: 48_200_000_000, withPurgeable: 61_000_000_000))))
        ]
    }

    static func result(_ id: String, _ state: String, reason: String = "", mb: Int64 = 0, dry: Bool) -> ScreenEngine.Step {
        let it = items.first { $0.id == id }
        return .event(.result(ResultEvent(requestID: "x", item: id, path: it?.path ?? "", state: state, reason: reason,
                                          bytes: mb * 1_000_000, dryRun: dry,
                                          trashedTo: state == "trashed" ? home + "/.Trash/" + (it?.title ?? id) : "")))
    }
}
