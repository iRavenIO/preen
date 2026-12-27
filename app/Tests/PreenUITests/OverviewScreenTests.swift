import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The window as the Overview shows it, built on a scripted engine: nothing
/// here scans, lists or removes anything on the Mac that runs the tests.
@MainActor
func overviewWindow(_ e: ScreenEngine, clock: TestClock = TestClock(), developerMode: Bool = false,
                    denied: Bool = false, hello: HelloEvent = Recorded.overviewHello) async -> (AppModel, OverviewModel) {
    e.helloResult = hello
    if denied {
        e.script("status", [.event(.status(StatusEvent(requestID: "x", version: "0.1.0", fullDiskAccess: "denied", locations: [])))])
    }
    let app = AppModel(client: e, now: { clock.date }, memoryTicker: StillTicker(),
                       preferences: developerMode ? uiDevPrefs() : Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
    await app.start()
    return (app, app.overview!)
}

/// An engine that answers the scan with the whole Overview and the plan with the usual plan.
@MainActor
func overviewScanned(noAccess: Bool = false, clock: TestClock = TestClock(), developerMode: Bool = false)
    async -> (ScreenEngine, AppModel, OverviewModel) {
    let e = ScreenEngine()
    e.script("overview_scan", Recorded.ovScanSteps(noAccess: noAccess))
    e.script("overview_plan", Recorded.ovPlanSteps())
    e.script("overview_execute", Recorded.ovRunSteps(finish: true))
    let (app, m) = await overviewWindow(e, clock: clock, developerMode: developerMode, denied: noAccess)
    await m.scan()
    return (e, app, m)
}

/// The same, with Protection: the scan also finds two threats to quarantine and one to review.
@MainActor
func overviewThreatsScanned(clock: TestClock = TestClock()) async -> (ScreenEngine, AppModel, OverviewModel) {
    let e = ScreenEngine()
    e.script("overview_scan", Recorded.ovScanSteps())
    e.script("overview_plan", Recorded.ovPlanSteps())
    e.script("overview_execute", Recorded.ovRunSteps(finish: true))
    e.script("protect_scan", Recorded.ovThreatScanSteps())
    e.script("protect_plan", Recorded.ovThreatPlanSteps())
    e.script("protect_execute", Recorded.ovThreatRunSteps())
    let (app, m) = await overviewWindow(e, clock: clock, hello: Recorded.overviewThreatsHello)
    await m.scan()
    return (e, app, m)
}

/// Pictures of the Overview, written to the folder named by PREEN_SCREENS_DIR.
@Suite(.serialized) @MainActor
struct OverviewScreenTests {
    @Test func theWindowOpensOnTheOverview() async throws {
        let (app, m) = await overviewWindow(ScreenEngine())
        #expect(app.hasOverview && app.overviewSelected && m.state == .start)
        #expect(app.selectedModuleID == AppModel.overviewID)
        try await snapshot("overview-01-start", window(app))
    }

    @Test func startWithoutAccessSaysSo() async throws {
        let (app, _) = await overviewWindow(ScreenEngine(), denied: true)
        app.continueWithoutAccess()
        #expect(app.access == .denied)
        try await snapshot("overview-01b-start-no-access", window(app))
    }

    @Test func scanning() async throws {
        let e = ScreenEngine()
        e.script("overview_scan", Recorded.ovScanningSteps())
        let (app, m) = await overviewWindow(e)
        let t = Task { await m.scan() }
        try await waitUntil("the third step runs") {
            m.steps.first { $0.id == "virtual-machines" }?.state == .running && m.scanItems >= 12
        }
        try await snapshot("overview-02-scanning", window(app))
        e.finishHeld()
        await t.value
    }

    /// The window's own steps, Malware and Large Files, wait in their rows after the engine's steps.
    @Test func scanningListsTheWindowSteps() async throws {
        let e = ScreenEngine()
        e.script("overview_scan", Recorded.ovScanningSteps())
        let (app, m) = await overviewWindow(e, hello: Recorded.overviewThreatsHello)
        #expect(m.threats != nil)
        let t = Task { await m.scan() }
        try await waitUntil("the third step runs") {
            m.steps.first { $0.id == "virtual-machines" }?.state == .running && m.scanItems >= 12
        }
        let rows = m.scanRows
        let extra = [m.threats != nil ? "protection" : nil, m.largeFiles != nil ? "files" : nil].compactMap { $0 }
        #expect(rows.map(\.id) == m.steps.map(\.id) + extra)
        #expect(rows.suffix(extra.count).allSatisfy { $0.state == .waiting && !$0.canSkip })
        try await snapshot("overview-scanning", window(app), tall: true)
        e.finishHeld()
        await t.value
    }

    @Test func summary() async throws {
        let (_, app, m) = await overviewScanned()
        guard case .summary = m.state else { Issue.record("not at the summary: \(m.state)"); return }
        #expect(m.cards.count == 6 && m.tickedRows.count == 2)
        try await snapshot("overview-03-summary", window(app), tall: true)
    }

    @Test func threatsSummary() async throws {
        let (_, app, m) = await overviewThreatsScanned()
        guard case .summary = m.state else { Issue.record("not at the summary: \(m.state)"); return }
        #expect(m.cards.contains { $0.kind == .threats } && m.threatCount == 2)
        try await snapshot("overview-threats-01-summary", window(app), tall: true)
    }

    @Test func threatsConfirm() async throws {
        let clock = TestClock()
        let (e, app, m) = await overviewThreatsScanned(clock: clock)
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("no confirmation: \(m.state)"); return }
        #expect(c.threats?.count == 2)
        #expect(e.requestTypes.filter { $0.hasSuffix("_plan") } == ["overview_plan", "protect_plan"])
        clock.advance(1)
        m.refreshArming()
        try await snapshot("overview-threats-02-confirm", window(app), tall: true)
    }

    /// The whole summary in one picture: the lower cards are under the edge of a window of the usual height.
    @Test func theLowerCardsAreShort() async throws {
        let (_, app, m) = await overviewThreatsScanned()
        let memory = try #require(m.cards.first { $0.kind == .memory })
        #expect(memory.note == nil && memory.lines.count <= 3 && memory.detail?.hasPrefix("Pressure normal. Swap ") == true)
        let apps = try #require(m.cards.first { $0.kind == .apps })
        #expect(apps.lines.prefix(3).map { $0.text.prefix(while: { $0 != ":" }) } == ["Draft Studio", "Old Photo Tool", "Retired Player"])
        try ScreenPictures.keep("overview-threats-01b-summary-whole", view: window(app).frame(width: ScreenPictures.width(1100), height: 1500))
    }

    @Test func threatsDone() async throws {
        let clock = TestClock()
        let (e, app, m) = await overviewThreatsScanned(clock: clock)
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.threats?.done == 2)
        #expect(e.requestTypes.filter { $0.hasSuffix("_execute") } == ["overview_execute", "protect_execute"])
        #expect(e.protectRunRequests.first?.confirmedCount == nil)
        try await snapshot("overview-threats-03-done", window(app), tall: true)
    }

    @Test func summaryWithoutAccess() async throws {
        let (_, app, m) = await overviewScanned(noAccess: true)
        guard case .summary = m.state else { Issue.record("not at the summary: \(m.state)"); return }
        try await snapshot("overview-08-summary-no-access", window(app), tall: true)
    }

    @Test func confirm() async throws {
        let clock = TestClock()
        let (e, app, m) = await overviewScanned(clock: clock)
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("no confirmation: \(m.state)"); return }
        #expect(c.startup.count == 2 && c.rejectedStorage.count == 1)
        #expect(e.requestTypes.last == "overview_plan")
        clock.advance(1)
        m.refreshArming()
        try await snapshot("overview-04-confirm", window(app))
    }

    @Test func confirmWithItemsThatAskFirst() async throws {
        let clock = TestClock()
        let (e, app, m) = await overviewScanned(clock: clock)
        m.toggle(try #require(m.items.first { $0.id == "v1" }))
        m.toggle(try #require(m.items.first { $0.id == "a1" }))
        e.script("overview_plan", Recorded.ovPlanSteps(asking: ["v1", "a1"]))
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("no confirmation: \(m.state)"); return }
        #expect(c.asks.map(\.itemID) == ["v1", "a1"] && c.startup.count == 2)
        m.setAsk("a1", on: true)
        clock.advance(1)
        m.refreshArming()
        try await snapshot("overview-04b-confirm-with-asks", window(app), tall: true)
    }

    @Test func doneWithFailuresShowsAWarningAndOneCountForLeftAlone() async throws {
        let clock = TestClock()
        let (e, app, m) = await overviewScanned(clock: clock)
        let ready = Recorded.ovItems.filter { $0.preselected && $0.id != "c3" }
        var steps: [ScreenEngine.Step] = []
        for (i, it) in ready.enumerated() {
            let (state, reason) = i == 1 ? ("failed", "remove-failed") : (i == 2 ? ("skipped", "owner-running") : ("deleted", ""))
            steps.append(.event(.result(ResultEvent(requestID: "x", item: it.id, path: it.path, state: state, reason: reason,
                                                    bytes: state == "deleted" ? it.sizeOnDisk : 0, dryRun: false))))
        }
        let rows = Recorded.ovBrokenRows.filter { $0.rowOutcome == .removable }
        for (i, r) in rows.enumerated() {
            steps.append(.event(.startupResult(StartupResultEvent(requestID: "x", snapshot: "snap1", row: r.row, label: r.label,
                                                                  state: i == 0 ? "done" : "refused", reason: i == 0 ? "" : "changed",
                                                                  dryRun: false))))
        }
        let freed = ready.enumerated().filter { ![1, 2].contains($0.offset) }.reduce(Int64(0)) { $0 + $1.element.sizeOnDisk }
        steps.append(.event(.runDone(RunDoneEvent(requestID: "x",
            summary: SummaryBody(deleted: ready.count - 2, skipped: 1, failed: 1, freedBytes: freed, dryRun: false),
            startup: StartupTotals(removed: 1, refused: 1)))))
        e.script("overview_execute", steps)
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(!r.wentWell && OverviewText.doneTitle(r) == "Clean finished, 1 item failed")
        #expect(r.failedStorage.count == 1 && r.leftAloneCount == r.skippedStorage.count + r.storage.rejections.count + r.startupLeftAlone.count + r.startupRejections.count)
        try await snapshot("overview-06b-done-with-failures", window(app), tall: true)
    }

    @Test func running() async throws {
        let clock = TestClock()
        let (e, app, m) = await overviewScanned(clock: clock)
        e.script("overview_execute", Recorded.ovRunSteps(finish: false))
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        let t = Task { await m.confirmPlan() }
        try await waitUntil("the run has results") {
            if case .running(let d, _, _, _) = m.state { return d >= 4 }
            return false
        }
        try await snapshot("overview-05-running", window(app))
        e.finishHeld()
        await t.value
    }

    @Test func done() async throws {
        let clock = TestClock()
        let (_, app, m) = await overviewScanned(clock: clock)
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.startup.count == 2 && r.storage.skipped == 1)
        try await snapshot("overview-06-done", window(app), tall: true)
    }

    @Test func needsNewScan() async throws {
        let clock = TestClock()
        let (_, app, m) = await overviewScanned(clock: clock)
        clock.advance(16 * 60)
        await m.clean()
        #expect(m.state == .needsNewScan(.scanTooOld))
        try await snapshot("overview-07-needs-new-scan", window(app))
    }

    @Test func failed() async throws {
        let e = ScreenEngine()
        e.script("overview_scan", [.event(.error(ErrorEvent(requestID: "x", code: "scan-failed", message: "the disk was busy")))])
        let (app, m) = await overviewWindow(e)
        await m.scan()
        guard case .failed = m.state else { Issue.record("not failed: \(m.state)"); return }
        try await snapshot("overview-07b-failed", window(app))
    }

    @Test func aModuleOpenedFromTheOverviewHasTheLineAndNoCleanButton() async throws {
        let (_, app, m) = await overviewScanned()
        #expect(app.openFromOverview(module: "cleanup") == .opened)
        let c = try #require(app.selectedModule)
        #expect(c.isFromOverview && !c.hasCleanAction && c.fromOverviewLine != nil)
        #expect(m.state == .summary)
        try await snapshot("overview-09-module-from-overview", window(app))
    }

    @Test func theStartupBatchConfirmation() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        e.script("startup", [Recorded.startupEvent(rows: Recorded.ovStartupRows)])
        let (app, _) = await overviewWindow(e, clock: clock)
        app.selectedModuleID = AppModel.startupID
        let su = try #require(app.startup)
        await su.load()
        su.filter = .broken
        #expect(su.batchButtonTitle == "Remove 2 Broken Items")
        su.askRemoveBroken()
        #expect(su.batchPending != nil)
        clock.advance(1)
        su.refreshArming()
        try await snapshot("startup-batch-confirm", window(app))
    }

    @Test func theStartupBatchButtonOnTheBrokenFilter() async throws {
        let e = ScreenEngine()
        e.script("startup", [Recorded.startupEvent(rows: Recorded.ovStartupRows)])
        let (app, _) = await overviewWindow(e)
        app.selectedModuleID = AppModel.startupID
        let su = try #require(app.startup)
        await su.load()
        su.filter = .broken
        try await snapshot("startup-batch-button", window(app))
    }

    @Test func overviewRendersAreRepeatable() async throws {
        let (_, app, _) = await overviewScanned()
        let a = try await render("a", window(app), tall: true), b = try await render("b", window(app), tall: true)
        let same = a == b
        #expect(same)
    }

    @Test func everyStepAndCardHasASymbol() {
        for id in Recorded.ovStepIDs + ["overview"] {
            #expect(CategorySymbol.modules[id] != nil, "no tile for the step \(id)")
        }
        for kind in ["ready", "look", "apps", "leftovers", "memory", "startup"] {
            #expect(CategorySymbol.overviewCards[kind] != nil, "no tile for the card \(kind)")
        }
    }
}
