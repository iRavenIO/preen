import Foundation
@testable import PreenKit

/// Made-up data for the Overview's pictures and clicks: a made-up home, group
/// ids of the real catalogue, sizes in the GB range. Nothing here names a real
/// file, app or startup item of the Mac that runs the tests.
extension Recorded {
    static let overviewModules: [HelloModule] = fourModules + [
        HelloModule(id: "applications", title: "Applications", summary: "Apps, their leftovers and their data.",
                    groups: [HelloModuleGroup(id: "installed-apps", title: "Installed apps"),
                             HelloModuleGroup(id: "leftovers", title: "Leftovers of removed apps")]),
    ]

    static let overviewHello = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: overviewModules,
                                          capabilities: ["overview", "memory", "startup"])

    /// The Overview with Protection: the window also scans for threats.
    static let overviewThreatsHello = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: overviewModules,
                                                 capabilities: ["overview", "memory", "startup", "protect"])

    static let ovThreats: [ProtectFinding] = [
        ProtectFinding(id: "t1", path: home + "/Library/LaunchAgents/com.updater.helper/updater", size: 3_400_000,
                       sha256: "aa", group: .malware, family: "Shlayer"),
        ProtectFinding(id: "t2", path: home + "/Library/Application Support/SearchPal/searchpal", size: 820_000,
                       group: .adware, family: "Pirrit"),
        ProtectFinding(id: "t3", path: home + "/Downloads/tool/run.sh", size: 4_000, group: .suspicious),
    ]

    static func ovThreatScanSteps() -> [ScreenEngine.Step] {
        [.event(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p1", verdict: "found", findings: ovThreats)))]
    }

    static func ovThreatPlanSteps() -> [ScreenEngine.Step] {
        let items = ovThreats.filter { $0.group != .suspicious }.map {
            ProtectPlanItem(findingID: $0.id, path: $0.path, group: $0.group, family: $0.family, choice: .quarantine,
                            size: $0.size)
        }
        return [.event(.protectPlanDone(ProtectPlanDoneEvent(requestID: "x", plan: "tp1", expiresIn: 600,
                                                             deletePermanently: false, deleteCount: 0, deleteSize: 0,
                                                             items: items)))]
    }

    static func ovThreatRunSteps() -> [ScreenEngine.Step] {
        let picked = ovThreats.filter { $0.group != .suspicious }
        return picked.map {
            .event(.protectResult(ProtectResultEvent(requestID: "x", findingID: $0.id, path: $0.path, state: "done",
                                                     line: "Moved to Preen's quarantine")))
        } + [.event(.protectExecuteDone(ProtectExecuteDoneEvent(requestID: "x", dryRun: false, done: picked.count,
                                                                bytes: picked.reduce(0) { $0 + $1.size })))]
    }

    /// The ids of the steps, in the order they run.
    static let ovStepIDs = ["cleanup", "developer", "virtual-machines", "ai-models", "applications", "memory", "startup"]

    private static func ovItem(_ id: String, _ module: String, _ group: String, _ path: String, mb: Int64, days: Double,
                               risk: String = "safe", remove: String = "delete", pre: Bool = true, label: String = "") -> ItemBody {
        let size = mb * 1_000_000
        return ItemBody(id: id, path: home + path, rule: "r-\(group)", module: module, group: group,
                        title: (path as NSString).lastPathComponent, risk: risk, remove: remove, preselected: pre,
                        sizeOnDisk: size, nominalSize: size, lastUsed: ago(days), label: label)
    }

    /// Nine ready items (19.1 GB) and four that are only worth a look.
    static let ovItems: [ItemBody] = [
        ovItem("c1", "cleanup", "user-caches", "/Library/Caches/com.example.Browser", mb: 2_100, days: 2),
        ovItem("c2", "cleanup", "user-caches", "/Library/Caches/com.example.Editor", mb: 1_240, days: 9),
        ovItem("c3", "cleanup", "user-caches", "/Library/Caches/com.example.Player", mb: 640, days: 40),
        ovItem("c4", "cleanup", "user-logs", "/Library/Logs/DiagnosticReports", mb: 180, days: 21),
        ovItem("c5", "cleanup", "browser-caches", "/Library/Caches/com.example.Browser/Files", mb: 960, days: 3),
        ovItem("c6", "cleanup", "trash", "/.Trash/old-projects", mb: 1_800, days: 80),
        ovItem("c7", "cleanup", "installers", "/Downloads/Setup-3.2.dmg", mb: 1_450, days: 120, risk: "review", remove: "trash", pre: false),
        ovItem("d1", "developer", "xcode", "/Library/Developer/Xcode/DerivedData", mb: 6_800, days: 12),
        ovItem("d2", "developer", "xcode", "/Library/Developer/Xcode/iOS DeviceSupport", mb: 3_100, days: 60),
        ovItem("d3", "developer", "package-caches", "/.npm/_cacache", mb: 2_300, days: 4),
        ovItem("d4", "developer", "simulators", "/Library/Developer/CoreSimulator/Devices", mb: 4_900, days: 30,
               risk: "review", pre: false),
        ovItem("v1", "virtual-machines", "docker", "/Library/Containers/com.docker/Data/vms/0", mb: 12_500, days: 6,
               risk: "never-auto", pre: false, label: "Docker disk image"),
        ovItem("a1", "ai-models", "ollama", "/.ollama/models/blobs/llama-8b", mb: 18_000, days: 14,
               risk: "never-auto", pre: false, label: "llama-8b"),
    ]

    static func ovGroups() -> [GroupBody] {
        func g(_ id: String, _ title: String, _ module: String) -> GroupBody {
            let mine = ovItems.filter { $0.group == id }
            return GroupBody(id: id, title: title, items: mine.count, size: mine.reduce(0) { $0 + $1.sizeOnDisk })
        }
        return [g("user-caches", "App caches", "cleanup"), g("user-logs", "Logs", "cleanup"),
                g("browser-caches", "Browser caches", "cleanup"), g("trash", "Trash", "cleanup"),
                g("installers", "Installers", "cleanup"), g("xcode", "Xcode", "developer"),
                g("package-caches", "Package caches", "developer"), g("simulators", "Simulators", "developer"),
                g("docker", "Docker", "virtual-machines"), g("ollama", "Ollama", "ai-models"),
                GroupBody(id: "mail-downloads", title: "Mail downloads", state: "no-access"),
                GroupBody(id: "ios-backups", title: "iOS backups", state: "no-access")]
    }

    private static func count(_ f: (ItemBody) -> Bool) -> OverviewCount {
        let m = ovItems.filter(f)
        return OverviewCount(items: m.count, size: m.reduce(0) { $0 + $1.sizeOnDisk })
    }

    // MARK: Startup

    /// Two broken agents that the person can remove alone, and one daemon that needs an administrator.
    static let ovBrokenRows: [OverviewBrokenRow] = [
        OverviewBrokenRow(row: "r8", label: "com.example.sync.agent", kind: "agent", scope: "user", goneApp: "Example Sync",
                          program: "/Applications/Example Sync.app/Contents/MacOS/sync", brokenWhy: "its app is gone",
                          change: "you", outcome: "removable", snapshot: "snap1", ticked: true),
        OverviewBrokenRow(row: "r9", label: "com.example.oldtool", kind: "agent", scope: "user",
                          program: "/opt/old/bin/oldtool", brokenWhy: "its program is missing",
                          change: "you", outcome: "removable", snapshot: "snap1", ticked: true),
        OverviewBrokenRow(row: "r10", label: "com.example.updater.daemon", kind: "daemon", scope: "system",
                          program: "/Library/PrivilegedHelperTools/com.example.updater", brokenWhy: "its program is missing",
                          change: "administrator", outcome: "needs-admin",
                          command: "sudo launchctl bootout system/com.example.updater.daemon"),
    ]

    /// The list rows the Startup screen shows for the same items, plus two that work.
    static let ovStartupRows: [StartupRowBody] = [
        StartupRowBody(id: "r8", kind: "agent", scope: "user", label: "com.example.sync.agent",
                       plist: home + "/Library/LaunchAgents/com.example.sync.agent.plist", goneApp: "Example Sync",
                       program: "/Applications/Example Sync.app/Contents/MacOS/sync", programState: "missing",
                       starts: ["at load"], enabled: "on", loaded: "no", broken: true, brokenWhy: "its app is gone", change: "you"),
        StartupRowBody(id: "r9", kind: "agent", scope: "user", label: "com.example.oldtool",
                       plist: home + "/Library/LaunchAgents/com.example.oldtool.plist", program: "/opt/old/bin/oldtool",
                       programState: "missing", starts: ["at load"], enabled: "on", loaded: "no", broken: true,
                       brokenWhy: "its program is missing", change: "you"),
        StartupRowBody(id: "r10", kind: "daemon", scope: "system", label: "com.example.updater.daemon",
                       program: "/Library/PrivilegedHelperTools/com.example.updater", programState: "missing",
                       starts: ["at load"], enabled: "on", loaded: "no", broken: true,
                       brokenWhy: "its program is missing", change: "administrator"),
        StartupRowBody(id: "r1", kind: "agent", scope: "user", label: "com.example.fine", program: "/usr/local/bin/fine",
                       starts: ["at load"], enabled: "on", loaded: "yes", running: "yes", change: "you"),
    ]

    // MARK: The summary

    static func ovSummary(noAccess: Bool = false) -> OverviewSummary {
        let ready = count { $0.preselected }
        let readyModules = ["cleanup", "developer"].map { m in
            let mine = ovItems.filter { $0.module == m && $0.preselected }
            return OverviewModuleCount(module: m, items: mine.count, size: mine.reduce(0) { $0 + $1.sizeOnDisk })
        }
        func look(_ group: String, _ module: String, risk: String, remove: String, toTrash: Bool) -> OverviewLookGroup {
            let c = count { $0.group == group && !$0.preselected }
            return OverviewLookGroup(group: group, module: module, risk: risk, remove: remove, toTrash: toTrash, items: c.items, size: c.size)
        }
        let lookGroups = [look("ollama", "ai-models", risk: "never-auto", remove: "command", toTrash: false),
                          look("docker", "virtual-machines", risk: "never-auto", remove: "command", toTrash: false),
                          look("simulators", "developer", risk: "review", remove: "trash", toTrash: true),
                          look("installers", "cleanup", risk: "review", remove: "trash", toTrash: true)]
        let lookTotal = count { !$0.preselected }
        let storage = OverviewStorage(
            ready: OverviewReady(items: ready.items, size: ready.size, about: false, modules: readyModules),
            look: OverviewLook(items: lookTotal.items, size: lookTotal.size, about: false, groups: lookGroups),
            blocked: OverviewBlocked(items: 1, size: 480_000_000, by: [OverviewBlockedBy(name: "Mail", items: 1, size: 480_000_000)]),
            noAccess: noAccess ? ["mail-downloads", "ios-backups"] : [],
            modules: ["cleanup", "developer", "virtual-machines", "ai-models"].map { OverviewModuleState(module: $0, state: "done") })
        let apps = OverviewApps(
            state: "done", installed: 84,
            unused: [OverviewUnusedApp(appKey: "k1", name: "Old Photo Tool", size: 640_000_000, lastOpened: ago(300)),
                     OverviewUnusedApp(appKey: "k2", name: "Retired Player", size: 310_000_000, lastOpened: ago(420)),
                     OverviewUnusedApp(appKey: "k3", name: "Draft Studio", size: 1_900_000_000, lastOpened: ago(210))],
            unusedCount: 3, unusedSize: 2_850_000_000, leftovers: OverviewCount(items: 6, size: 820_000_000))
        let memory = OverviewMemory(
            state: "done", snapshot: "m1", pressure: "normal", installed: 17_179_869_184, used: 11_800_000_000,
            cached: 3_100_000_000, swapUsed: 1_400_000_000, fine: false,
            apps: [OverviewMemoryApp(row: "p1", name: "Design Studio", footprint: 3_400_000_000, share: 0.21, heavy: true),
                   OverviewMemoryApp(row: "p2", name: "Browser", footprint: 2_100_000_000, share: 0.13)],
            over: 2, estimate: 5_500_000_000)
        let startup = OverviewStartup(state: "done", snapshot: "snap1", rows: 41, on: 32, broken: ovBrokenRows, brokenCount: 3,
                                      brokenActionable: 3, removableCount: 2, needsAdminCount: 1, cannotCount: 0)
        return OverviewSummary(at: ISO8601DateFormatter().string(from: now), steps: [], storage: storage, apps: apps,
                               memory: memory, startup: startup)
    }

    static func ovFigures(_ id: String, noAccess: Bool = false) -> OverviewStepFigures {
        switch id {
        case "applications":
            return OverviewStepFigures(apps: OverviewAppsFigures(installed: 84, unused: OverviewCount(items: 3, size: 2_850_000_000),
                                                                 leftovers: OverviewCount(items: 6, size: 820_000_000)))
        case "memory":
            return OverviewStepFigures(memory: OverviewMemoryFigures(pressure: "normal", estimate: 5_500_000_000, apps: 2))
        case "startup":
            return OverviewStepFigures(startup: OverviewStartupFigures(rows: 41, on: 32, broken: 3, actionable: 3, removable: 2))
        default:
            let mine = ovItems.filter { $0.module == id }
            let ready = OverviewCount(items: mine.filter(\.preselected).count, size: mine.filter(\.preselected).reduce(0) { $0 + $1.sizeOnDisk })
            let look = OverviewCount(items: mine.filter { !$0.preselected }.count, size: mine.filter { !$0.preselected }.reduce(0) { $0 + $1.sizeOnDisk })
            return OverviewStepFigures(storage: OverviewStorageFigures(ready: ready, look: look, noAccessGroups: id == "cleanup" && noAccess ? 2 : 0))
        }
    }

    // MARK: Streams

    private static func stepEvent(_ id: String, _ index: Int, _ state: String, figures: OverviewStepFigures? = nil) -> ScreenEngine.Step {
        .event(.step(StepEvent(requestID: "x", body: StepBody(step: id, title: id, index: index, count: ovStepIDs.count,
                                                              state: state, figures: figures))))
    }

    private static func itemEvents(_ module: String) -> [ScreenEngine.Step] {
        ovItems.filter { $0.module == module }.map { .event(.item(ItemEvent(requestID: "x", item: $0))) }
    }

    /// A scan that has ended the first two steps and is in the third. It stays open.
    static func ovScanningSteps() -> [ScreenEngine.Step] {
        var s: [ScreenEngine.Step] = []
        for (i, id) in ["cleanup", "developer"].enumerated() {
            s.append(stepEvent(id, i + 1, "running"))
            s += itemEvents(id)
            s.append(stepEvent(id, i + 1, "done", figures: ovFigures(id)))
        }
        s.append(stepEvent("virtual-machines", 3, "running"))
        s.append(.event(.item(ItemEvent(requestID: "x", item: ovItems.first { $0.id == "v1" }!))))
        s.append(.event(.progress(ProgressEvent(requestID: "x", items: 12, bytes: 21_900_000_000, step: "virtual-machines",
                                                stepItems: 1, stepBytes: 12_500_000_000))))
        s.append(.hold)
        return s
    }

    /// A whole scan, ending in the summary.
    static func ovScanSteps(noAccess: Bool = false) -> [ScreenEngine.Step] {
        var s: [ScreenEngine.Step] = []
        var done: [StepBody] = []
        for (i, id) in ovStepIDs.enumerated() {
            s.append(stepEvent(id, i + 1, "running"))
            s += itemEvents(id)
            let f = ovFigures(id, noAccess: noAccess)
            s.append(stepEvent(id, i + 1, "done", figures: f))
            done.append(StepBody(step: id, title: id, index: i + 1, count: ovStepIDs.count, state: "done", figures: f))
        }
        let body = OverviewDoneBody(steps: done, summary: ovSummary(noAccess: noAccess),
                                    startup: OverviewStartupList(snapshot: "snap1", taken: ago(0), rows: ovStartupRows))
        s.append(.event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", groups: ovGroups(),
                                               free: FreeBody(raw: 48_200_000_000, withPurgeable: 61_000_000_000), overview: body))))
        return s
    }

    /// The plan the engine answers for the ticked items: all of them but one whose app is running, and the two removable rows.
    static func ovPlanSteps(withRejection: Bool = true) -> [ScreenEngine.Step] {
        let ready = ovItems.filter { $0.preselected }
        let accepted = ready.filter { !(withRejection && $0.id == "c3") }
        let rows = ovBrokenRows.filter { $0.rowOutcome == .removable }
        let startup = PlanStartupBody(
            accepted: rows.map { PlanStartupRow(snapshot: "snap1", row: $0.row, label: $0.label, name: $0.name, program: $0.program) })
        return [.event(.planReady(PlanReadyEvent(
            requestID: "x", plan: "p1", accepted: accepted.map { AcceptedBody(item: $0.id, action: $0.remove) },
            rejected: withRejection ? [RejectedBody(item: "c3", reason: "owner-running")] : [], startup: startup,
            expiresInSeconds: 900)))]
    }

    /// The plan of a clean with items that ask first, answered as the engine answers a request with
    /// nothing confirmed: the ones in `asking` are refused as needing a yes of their own. With
    /// `confirmed`, the same plan for a request that confirmed them: they are accepted.
    static func ovPlanSteps(asking: [String], confirmed: [String] = []) -> [ScreenEngine.Step] {
        let ready = ovItems.filter { $0.preselected && $0.id != "c3" }
        let rows = ovBrokenRows.filter { $0.rowOutcome == .removable }
        let startup = PlanStartupBody(
            accepted: rows.map { PlanStartupRow(snapshot: "snap1", row: $0.row, label: $0.label, name: $0.name, program: $0.program) })
        return [.event(.planReady(PlanReadyEvent(
            requestID: "x", plan: "p1",
            accepted: ready.map { AcceptedBody(item: $0.id, action: $0.remove) } + confirmed.map { AcceptedBody(item: $0, action: "trash") },
            rejected: asking.map { RejectedBody(item: $0, reason: "needs-confirmation", detail: "this item needs to be confirmed on its own") },
            startup: startup, expiresInSeconds: 900)))]
    }

    /// The results of a run of that plan: six deleted, one left alone, two startup items moved to the Trash. It stays open after the third result.
    static func ovRunSteps(finish: Bool) -> [ScreenEngine.Step] {
        let ready = ovItems.filter { $0.preselected && $0.id != "c3" }
        var s: [ScreenEngine.Step] = []
        for (i, it) in ready.enumerated() {
            if finish && i == 2 {
                s.append(.event(.result(ResultEvent(requestID: "x", item: it.id, path: it.path, state: "skipped", reason: "changed",
                                                    bytes: 0, dryRun: false))))
            } else {
                s.append(.event(.result(ResultEvent(requestID: "x", item: it.id, path: it.path, state: "deleted",
                                                    bytes: it.sizeOnDisk, dryRun: false))))
            }
            if !finish && i == 3 { s.append(.hold); return s }
        }
        for r in ovBrokenRows.filter({ $0.rowOutcome == .removable }) {
            s.append(.event(.startupResult(StartupResultEvent(requestID: "x", snapshot: "snap1", row: r.row, label: r.label,
                                                              state: "done", dryRun: false,
                                                              trashedTo: home + "/.Trash/\(r.label).plist"))))
        }
        let freed = ready.enumerated().filter { $0.offset != 2 }.reduce(Int64(0)) { $0 + $1.element.sizeOnDisk }
        s.append(.event(.runDone(RunDoneEvent(
            requestID: "x", summary: SummaryBody(deleted: ready.count - 1, trashed: 0, skipped: 1, failed: 0, freedBytes: freed, dryRun: false),
            freeBefore: FreeBody(raw: 48_200_000_000), freeAfter: FreeBody(raw: 48_200_000_000 + freed),
            startup: StartupTotals(removed: 2)))))
        return s
    }

    /// A dry run of the same plan: items come back as deleted with the dry-run flag, startup rows as would.
    static func ovDryRunSteps() -> [ScreenEngine.Step] {
        let ready = ovItems.filter { $0.preselected && $0.id != "c3" }
        var s: [ScreenEngine.Step] = ready.map {
            .event(.result(ResultEvent(requestID: "x", item: $0.id, path: $0.path, state: "deleted", bytes: $0.sizeOnDisk, dryRun: true)))
        }
        for r in ovBrokenRows.filter({ $0.rowOutcome == .removable }) {
            s.append(.event(.startupResult(StartupResultEvent(requestID: "x", snapshot: "snap1", row: r.row, label: r.label,
                                                              state: "would", dryRun: true))))
        }
        let freed = ready.reduce(Int64(0)) { $0 + $1.sizeOnDisk }
        s.append(.event(.runDone(RunDoneEvent(requestID: "x",
            summary: SummaryBody(deleted: ready.count, freedBytes: freed, dryRun: true), startup: StartupTotals(wouldRemove: 2)))))
        return s
    }
}
