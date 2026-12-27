import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Pictures of the applications module. They are written to the folder named
/// by PREEN_SCREENS_DIR, as the other screen tests do.
@Suite(.serialized) @MainActor
struct AppsScreenTests {
    private func appsWindow(_ e: ScreenEngine, clock: TestClock = TestClock()) async -> (AppModel, ModuleModel) {
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello)
        let app = AppModel(client: e, now: { clock.date }, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = "applications"
        return (app, app.selectedModule!)
    }

    private func scannedApps(clock: TestClock = TestClock(), steps: [ScreenEngine.Step] = Recorded.appsScan())
        async -> (ScreenEngine, AppModel, ModuleModel) {
        let e = ScreenEngine()
        e.script("scan", steps)
        let (app, m) = await appsWindow(e, clock: clock)
        await m.scan()
        return (e, app, m)
    }

    private func row(_ m: ModuleModel, _ key: String) throws -> AppRow {
        try #require(m.appRows.first { $0.id == key })
    }

    @Test func theModuleIsOfferedOnlyWhenTheEngineListsIt() async {
        let e = ScreenEngine()
        let app = AppModel(client: e, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        #expect(app.modules.map(\.id) == ["cleanup"])
        let (_, withApps, _) = await scannedApps()
        #expect(withApps.modules.map(\.id) == ["cleanup", "applications"])
        #expect(withApps.selectedModule?.isApplications == true)
    }

    @Test func theResultsScreenHasNoTickForTheInstalledApps() async throws {
        let (_, app, m) = await scannedApps()
        // The list opens at once; Back leads to the tiles.
        #expect(m.state == .review(group: "installed-apps"))
        m.closeReview()
        #expect(m.state == .results)
        #expect(m.selectedCount == 0)
        #expect(m.groupRows.first { $0.id == "installed-apps" }?.tickable == false)
        try await snapshot("40-apps-results", window(app))
    }

    @Test func appList() async throws {
        let (_, app, m) = await scannedApps()
        m.openReview(group: "installed-apps")
        #expect(m.appFilter == .all)
        try await snapshot("41-apps-list", window(app))
    }

    @Test func theMainButtonSaysWhatItDoes() async throws {
        let (_, _, m) = await scannedApps()
        m.openReview(group: "installed-apps")
        m.setDryRun(false)
        #expect(m.appActionLabel == "Uninstall" && m.appSelectionLine == "Nothing selected")
        m.toggleUninstall(try row(m, "k1"))
        #expect(m.appActionLabel == "Uninstall 1 App")
        #expect(m.appSelectionLine == "1 app selected, \(SizeText.format(m.selectedSize))" && m.selectedCount > 1)
        // A file of a deleted app with it: neither word alone is true.
        let left = try #require(m.items.first { $0.group == "leftovers" && m.canSelect($0) })
        m.toggle(left)
        #expect(m.appActionLabel.hasPrefix("Clean "))
        #expect(m.appSelectionLine.hasPrefix("1 app and 1 item selected, "))
        m.toggleUninstall(try row(m, "k1"))
        #expect(m.appActionLabel == "Remove 1 Item" && m.appSelectionLine.hasPrefix("1 item selected, "))
        m.toggle(left)
        m.toggleReset(try row(m, "k1"))
        #expect(m.appActionLabel.hasPrefix("Clean "))
        #expect(m.selectedCount > 0 && m.appSelectionLine.hasPrefix("1 reset selected, "))
    }

    @Test func appListWithOneAppOpen() async throws {
        let (_, app, m) = await scannedApps()
        m.openReview(group: "installed-apps")
        m.toggleUninstall(try row(m, "k1"))
        m.expandedApps = ["k1"]
        #expect(m.selected.count == 4)   // bundle, support, caches, preferences
        try await snapshot("42-apps-list-expanded", window(app), tall: true)
    }

    @Test func systemFilesUnderAnAppAndAmongTheLeftovers() async throws {
        let items = Recorded.appItemsWithSystem
        let (_, app, m) = await scannedApps(steps: Recorded.appsScan(items: items, groups: [
            GroupBody(id: "installed-apps", title: "Installed apps", rules: ["apps.bundle", "apps.part"],
                      items: items.filter { $0.group == "installed-apps" }.count,
                      size: items.filter { $0.group == "installed-apps" }.reduce(0) { $0 + $1.sizeOnDisk }),
            GroupBody(id: "leftovers", title: "Leftovers of removed apps", rules: ["apps.leftover"],
                      items: items.filter { $0.group == "leftovers" }.count,
                      size: items.filter { $0.group == "leftovers" }.reduce(0) { $0 + $1.sizeOnDisk }),
        ]))
        m.openReview(group: "installed-apps")
        m.expandedApps = ["k1"]
        let sys = try #require(items.first { $0.id == "sys1" })
        #expect(!m.canSelect(sys))
        m.toggle(sys)
        #expect(m.selected.isEmpty)
        try await snapshot("53-apps-system-files", window(app), tall: true)
    }

    @Test func blockedApps() async throws {
        let (_, app, m) = await scannedApps()
        m.openReview(group: "installed-apps")
        m.appSort = .name
        m.expandedApps = ["k3", "k4", "k5"]
        let running = try row(m, "k3"), admin = try row(m, "k4")
        m.toggleReset(admin)
        #expect(m.isReset(admin))
        #expect(!m.uninstallTick(running).enabled)
        #expect(!m.uninstallTick(admin).enabled)
        try await snapshot("43-apps-blocked", window(app), tall: true)
    }

    @Test func unusedFilter() async throws {
        let (_, app, m) = await scannedApps()
        m.openReview(group: "installed-apps")
        m.appFilter = .unused
        #expect(m.appEntries.count == 1)
        try await snapshot("44-apps-unused", window(app))
    }

    @Test func leftoversFilter() async throws {
        let (_, app, m) = await scannedApps()
        m.openReview(group: "leftovers")
        #expect(m.appFilter == .leftovers)
        m.toggleGroup("leftovers")
        #expect(m.selected == ["l1", "l2"])   // the never-auto one is ticked on its own
        try await snapshot("45-apps-leftovers", window(app))
    }

    @Test func scanningStage() async throws {
        let e = ScreenEngine()
        e.script("scan", [.event(.progress(ProgressEvent(requestID: "x", items: 0, bytes: 0, stage: .appIndex))), .hold])
        let (app, m) = await appsWindow(e)
        let task = Task { await m.scan() }
        try await waitUntil("the stage") { m.scanStage == "app-index" }
        try await snapshot("46-apps-scanning-stage", window(app))
        e.finishHeld(); await task.value
    }

    // MARK: Confirmation

    private func selectedForPlan(_ m: ModuleModel) throws {
        m.openReview(group: "installed-apps")
        m.toggleUninstall(try row(m, "k1"))
        m.toggleUninstall(try row(m, "k2"))
        m.toggleGroup("leftovers")
    }

    @Test func confirmationOfAnUninstallWithThingsThatStayBehind() async throws {
        let clock = TestClock()
        let (e, app, m) = await scannedApps(clock: clock)
        try selectedForPlan(m)
        let refused = "k1-caches"
        let accepted = m.selected.subtracting([refused]).sorted()
        e.script("plan", [Recorded.plan(accepted, rejected: [(refused, "changed", "changed since the scan")])])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.canRun)
        let k1 = try #require(p.apps.first { $0.id == "k1" })
        #expect(k1.headline == "Uninstall Pixel Studio: 3 items, 1.88 GB")
        #expect(k1.refused.map(\.reason) == ["changed"] && k1.notSelectedCount == 3)
        #expect(p.apps.map(\.name) == ["Old Notes", "Pixel Studio"] && p.leftoverCount == 2)
        clock.advance(1)
        #expect(m.canConfirmPlan)
        try await snapshot("47-apps-confirm-uninstall", window(app))
    }

    @Test func confirmationWhereTheBundleIsRefused() async throws {
        let (e, app, m) = await scannedApps()
        try selectedForPlan(m)
        m.toggleGroup("leftovers")   // keep this one about the two apps
        let bundle = "k1-bundle"
        let accepted = m.selected.subtracting([bundle]).sorted()
        e.script("plan", [Recorded.plan(accepted, rejected: [(bundle, "system-extension", "")])])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(!p.canRun && p.stayingInstalled.map(\.name) == ["Pixel Studio"])
        #expect(p.apps.first { $0.name == "Old Notes" }?.mode == .uninstall)
        await m.confirmPlan()
        #expect({ if case .confirmPlan = m.state { true } else { false } }())
        try await snapshot("48-apps-confirm-bundle-refused", window(app))
    }

    @Test func confirmationWithASharedPart() async throws {
        let clock = TestClock()
        let (e, app, m) = await scannedApps(clock: clock)
        m.openReview(group: "installed-apps")
        m.toggleUninstall(try row(m, "k1"))
        m.toggle(try #require(m.items.first { $0.id == "k1-shared" }))
        let accepted = m.selected.subtracting(["k1-shared"]).sorted()
        e.script("plan", [Recorded.plan(accepted, rejected: [("k1-shared", "shared", "")])])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps.map(\.name) == ["Pixel Studio"])
        #expect(p.shared.map(\.label) == ["Shared by Pixel Studio and Quiet Helper"])
        clock.advance(1)
        try await snapshot("51-apps-confirm-shared-part", window(app))
    }

    // MARK: Result

    @Test func result() async throws {
        let clock = TestClock()
        let (e, app, m) = await scannedApps(clock: clock)
        m.dryRun = false
        m.openReview(group: "installed-apps")
        m.toggleUninstall(try row(m, "k1"))
        m.toggleUninstall(try row(m, "k2"))
        m.toggleReset(try row(m, "k6"))
        let ids = m.selected.sorted()
        e.script("plan", [Recorded.plan(ids)])
        e.script("execute", [
            Recorded.appResult("k1-support", "trashed"), Recorded.appResult("k1-caches", "failed", reason: "trash-failed"),
            Recorded.appResult("k1-preferences", "trashed"), Recorded.appResult("k1-bundle", "skipped", reason: "app-incomplete"),
            Recorded.appResult("k2-support", "trashed"), Recorded.appResult("k2-bundle", "trashed"),
            Recorded.appResult("k6-caches", "trashed"),
            .event(.runDone(RunDoneEvent(requestID: "x",
                summary: SummaryBody(trashed: 5, skipped: 1, failed: 1, trashedBytes: 1_100_000_000),
                freeBefore: FreeBody(raw: 48_200_000_000), freeAfter: FreeBody(raw: 48_200_000_000)))),
        ])
        await m.clean()
        clock.advance(1)
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        let byName = Dictionary(uniqueKeysWithValues: r.apps.map { ($0.name, $0) })
        #expect(byName["Old Notes"]?.headline == "Old Notes was uninstalled and is in the Trash")
        #expect(byName["Pixel Studio"]?.headline == "Pixel Studio was not uninstalled")
        #expect(byName["Quiet Helper"]?.headline == "Quiet Helper was reset: its data is in the Trash")
        try await snapshot("49-apps-result", window(app), tall: true)
    }

    @Test func resultOfAResetThatDidNotFullyWork() async throws {
        let clock = TestClock()
        let (e, app, m) = await scannedApps(clock: clock)
        m.dryRun = false
        m.openReview(group: "installed-apps")
        m.toggleReset(try row(m, "k1"))
        e.script("plan", [Recorded.plan(m.selected.sorted())])
        e.script("execute", [
            Recorded.appResult("k1-support", "trashed"), Recorded.appResult("k1-caches", "failed", reason: "trash-failed"),
            Recorded.appResult("k1-preferences", "trashed"),
            .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 2, failed: 1, trashedBytes: 640_004_000)))),
        ])
        await m.clean()
        clock.advance(1)
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.apps.first?.headline == "Pixel Studio was not fully reset")
        try await snapshot("52-apps-result-not-fully-reset", window(app), tall: true)
    }

    // MARK: The recorded stream

    @Test func theRecordedStreamRendersAsTheAppList() async throws {
        var dir = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
        while !FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/serve/testdata").path), dir.path != "/" {
            dir.deleteLastPathComponent()
        }
        let text = try String(contentsOf: dir.appendingPathComponent("core/serve/testdata/apps.out.jsonl"), encoding: .utf8)
        var steps: [ScreenEngine.Step] = []
        for line in text.split(separator: "\n") where !line.isEmpty {
            var s = String(line)
            s = s.replacingOccurrences(of: "\"$SIZE\"", with: "48000000")
            s = s.replacingOccurrences(of: "\"$DATE\"", with: "\"\(Recorded.ago(20))\"")
            s = s.replacingOccurrences(of: "$HOME", with: Recorded.home).replacingOccurrences(of: "$SYS", with: "/Users/someone/sys")
            s = s.replacingOccurrences(of: "$SESSION", with: "9b8c7d6e5f4a3b21")
            s = s.replacingOccurrences(of: "$APP[0]", with: "k1")
            for n in 0..<6 { s = s.replacingOccurrences(of: "$ITEM[\(n)]", with: "item\(n)") }
            switch try EngineEvent.decode(line: Data(s.utf8)) {
            case .item, .scanDone: steps.append(.event(try EngineEvent.decode(line: Data(s.utf8))))
            default: break
            }
        }
        let (_, app, m) = await scannedApps(steps: steps)
        #expect(m.items.count == 6 && m.appRows.count == 1)
        m.openReview(group: "installed-apps")
        m.toggleUninstall(m.appRows[0])
        m.expandedApps = ["k1"]
        try await snapshot("50-apps-recorded-stream", window(app))
    }

    @Test func appRendersAreRepeatable() async throws {
        let (_, app, m) = await scannedApps()
        m.openReview(group: "installed-apps")
        m.expandedApps = ["k1"]
        let a = try await render("a", window(app)), b = try await render("b", window(app))
        let same = a == b   // not `#expect(a == b)`: a failure would diff the PNG bytes, which is very slow
        #expect(same)
    }
}
