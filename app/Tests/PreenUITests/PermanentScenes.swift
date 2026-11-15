import Foundation
@testable import PreenKit

/// Made-up items for the pictures of the choice to delete permanently: a cache
/// that is always deleted, regenerable downloads and an old installer that may
/// go for good, and two kinds that always go to the Trash.
extension Recorded {
    static func permItem(_ id: String, _ path: String, group: String, mb: Int64, days: Double, remove: String = "trash",
                         risk: String = "review", good: Bool = false, pre: Bool = true) -> ItemBody {
        let size = mb * 1_000_000
        return ItemBody(id: id, path: home + path, rule: "r-\(group)", module: "cleanup", group: group,
                        title: (path as NSString).lastPathComponent, risk: risk, remove: remove, preselected: pre,
                        sizeOnDisk: size, nominalSize: size, lastUsed: ago(days), canDeletePermanently: good)
    }

    static let permItems: [ItemBody] = [
        permItem("c1", "/Library/Caches/com.example.Browser", group: "caches", mb: 1_840, days: 2, remove: "delete", risk: "safe"),
        permItem("p1", "/Library/Caches/ms-playwright", group: "developer", mb: 620, days: 30, good: true),
        permItem("p2", "/Library/Caches/Homebrew/pnpm", group: "developer", mb: 310, days: 14, good: true),
        permItem("i1", "/Downloads/Editor-4.2.dmg", group: "installers", mb: 96, days: 60, good: true),
        permItem("m1", "/Library/Mail Downloads", group: "mail", mb: 220, days: 90),
        permItem("x1", "/Library/Developer/Xcode/Archives", group: "developer", mb: 1_200, days: 120),
    ]

    static let permGroups: [GroupBody] = [
        GroupBody(id: "caches", title: "App caches", items: 1, size: 1_840_000_000),
        GroupBody(id: "developer", title: "Developer files", items: 3, size: 2_130_000_000),
        GroupBody(id: "installers", title: "Old installers", items: 1, size: 96_000_000),
        GroupBody(id: "mail", title: "Mail downloads", items: 1, size: 220_000_000),
    ]

    static func permScanSteps() -> [ScreenEngine.Step] {
        permItems.map { .event(.item(ItemEvent(requestID: "x", item: $0))) } + [
            .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", groups: permGroups,
                                           free: FreeBody(raw: 48_200_000_000, withPurgeable: 61_000_000_000))))
        ]
    }

    /// The plan the engine makes for all of `permItems` ticked, as a permanent plan.
    static func permPlanStep() -> ScreenEngine.Step {
        let acts: [(String, String)] = [("c1", "delete"), ("p1", "delete-permanently"), ("p2", "delete-permanently"),
                                        ("i1", "delete-permanently"), ("m1", "trash"), ("x1", "trash")]
        return .event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: acts.map { AcceptedBody(item: $0.0, action: $0.1) },
            rejected: [RejectedBody(item: "x2", reason: "owner-running", detail: "quit Xcode (running)")],
            removal: "delete-permanently",
            totals: [PlanTotal(action: "delete-permanently", items: 3, bytes: 1_026_000_000),
                     PlanTotal(action: "trash", items: 2, bytes: 1_420_000_000),
                     PlanTotal(action: "delete", items: 1, bytes: 1_840_000_000)])))
    }

    static func permResult(_ id: String, _ state: String, mb: Int64 = 0, good: Bool = false, reason: String = "",
                           detail: String = "", dry: Bool = false) -> ScreenEngine.Step {
        let it = permItems.first { $0.id == id }
        return .event(.result(ResultEvent(requestID: "x", item: id, path: it?.path ?? "", state: state, reason: reason,
                                          bytes: mb * 1_000_000, dryRun: dry,
                                          trashedTo: state == "trashed" ? home + "/.Trash/" + (it?.title ?? id) : "",
                                          detail: detail, action: good ? "delete-permanently" : "")))
    }

    static let permHello = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0",
        modules: [HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove.")],
        capabilities: ["delete-permanently"])
}
