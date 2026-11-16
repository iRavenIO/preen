import Foundation
@testable import PreenKit

/// Made-up data for the pictures of system items: files the administrator helper finds
/// and moves. The paths are examples, never the real Mac's.
extension Recorded {
    static func sysItem(_ id: String, _ path: String, group: String, mb: Int64, days: Double) -> ItemBody {
        let size = mb * 1_000_000
        return ItemBody(id: id, path: path, rule: "cleanup.\(group)", module: "cleanup", group: group,
                        title: (path as NSString).lastPathComponent, risk: "review", remove: "trash", preselected: false,
                        sizeOnDisk: size, nominalSize: size, lastUsed: ago(days), by: "administrator")
    }

    static let rootOwn: [ItemBody] = [
        item("a1", "/Library/Caches/com.example.Browser", group: "user-caches", mb: 1_840, days: 2),
        item("a2", "/Library/Caches/com.example.Editor", group: "user-caches", mb: 620, days: 9),
        item("l1", "/Library/Logs/DiagnosticReports", group: "user-logs", mb: 220, days: 21),
    ]

    static let rootSys: [ItemBody] = [
        sysItem("r1", "/Library/Caches/com.example.Updater", group: "system-caches", mb: 410, days: 12),
        sysItem("r2", "/Library/Caches/com.example.Indexer", group: "system-caches", mb: 135, days: 30),
        sysItem("r3", "/Library/Logs/com.example.Daemon", group: "system-logs", mb: 64, days: 4),
        sysItem("r4", "/Library/Logs/DiagnosticReports/Daemon_2026-11-10.crash", group: "system-crash-reports", mb: 12, days: 7),
    ]

    static func rootGroups(helperReady: Bool) -> [GroupBody] {
        let own = [
            GroupBody(id: "user-caches", title: "App caches", items: 2, size: 2_460_000_000),
            GroupBody(id: "user-logs", title: "Logs", items: 1, size: 220_000_000),
        ]
        if !helperReady {
            return own + ["system-caches": "System caches", "system-logs": "System logs", "system-crash-reports": "System crash reports"]
                .sorted { $0.key < $1.key }
                .map { GroupBody(id: $0.key, title: $0.value, items: 0, size: 0, state: "needs-helper") }
        }
        return own + [
            GroupBody(id: "system-caches", title: "System caches", items: 2, size: 545_000_000),
            GroupBody(id: "system-logs", title: "System logs", items: 1, size: 64_000_000),
            GroupBody(id: "system-crash-reports", title: "System crash reports", items: 1, size: 12_000_000),
        ]
    }

    static func rootScanSteps(helperReady: Bool) -> [ScreenEngine.Step] {
        (rootOwn + (helperReady ? rootSys : [])).map { .event(.item(ItemEvent(requestID: "x", item: $0))) } + [
            .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", groups: rootGroups(helperReady: helperReady),
                                           free: FreeBody(raw: 48_200_000_000, withPurgeable: 61_000_000_000))))
        ]
    }

    static let rootRestore = RestoreFacts(available: true, entries: 3, bytes: 410_000_000, attributes: false)

    /// The plan for `a1` and the four system items ticked.
    static func rootPlanStep() -> ScreenEngine.Step {
        let dry = rootSys.map { it in
            RootDryLine(item: it.id, path: it.path, state: "trashed", bytes: it.sizeOnDisk,
                        trashedTo: home + "/.Trash/" + it.title, restore: rootRestore)
        }
        return .event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: [AcceptedBody(item: "a1", action: "delete")]
                + rootSys.map { AcceptedBody(item: $0.id, action: "trash", by: "administrator", restore: rootRestore) },
            expiresInSeconds: 600,
            administrator: RootPlanPart(items: 4, bytes: 621_000_000, dry: dry),
            person: PersonPlanPart(items: 1, bytes: 1_840_000_000))))
    }

    static func rootResult(_ id: String, _ state: String, reason: String = "", detail: String = "") -> ScreenEngine.Step {
        let it = rootSys.first { $0.id == id }
        return .event(.result(ResultEvent(requestID: "x", item: id, path: it?.path ?? "", state: state, reason: reason,
                                          bytes: state == "trashed" ? it?.sizeOnDisk ?? 0 : 0, dryRun: false,
                                          trashedTo: state == "trashed" ? home + "/.Trash/" + (it?.title ?? id) : "", detail: detail,
                                          by: "administrator", restore: state == "trashed" ? rootRestore : nil,
                                          record: state == "trashed" ? "m-\(id)" : "")))
    }

    // MARK: The Overview

    /// The Overview's whole scan with the helper's system items: four items in three system groups, worth a look.
    static func rootOverviewScanSteps() -> [ScreenEngine.Step] {
        var steps = ovScanSteps()
        guard let last = steps.indices.last, case .event(.scanDone(var d)) = steps[last] else { return steps }
        d.overview?.system = OverviewSystem(items: 4, size: 621_000_000)
        d.groups += rootGroups(helperReady: true).filter { $0.id.hasPrefix("system-") }
        steps[last] = .event(.scanDone(d))
        steps.insert(contentsOf: rootSys.map { .event(.item(ItemEvent(requestID: "x", item: $0))) }, at: last)
        return steps
    }

    /// The Overview's usual plan with the four system items accepted, and the helper's block for them.
    static func rootOverviewPlanSteps() -> [ScreenEngine.Step] {
        guard case .event(.planReady(var p))? = ovPlanSteps().first else { return [] }
        p.accepted += rootSys.map { AcceptedBody(item: $0.id, action: "trash", by: "administrator", restore: rootRestore) }
        p.administrator = RootPlanPart(items: 4, bytes: 621_000_000, dry: rootSys.map { it in
            RootDryLine(item: it.id, path: it.path, state: "trashed", bytes: it.sizeOnDisk,
                        trashedTo: home + "/.Trash/" + it.title, restore: rootRestore) })
        p.person = PersonPlanPart(items: p.accepted.count - 4, bytes: 14_000_000_000)
        return [.event(.planReady(p))]
    }
}
