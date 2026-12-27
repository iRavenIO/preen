import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Pictures of system items: the results with system groups, a group that needs the
/// helper, the one confirmation with its root part and its disclosure, and the Done
/// screen. Written to PREEN_SCREENS_DIR as the other screen tests do.
@Suite(.serialized) @MainActor
struct RootScreenTests {
    private func scanned(helperReady: Bool, clock: TestClock = TestClock()) async -> (ScreenEngine, AppModel, ModuleModel) {
        let e = ScreenEngine()
        e.script("scan", Recorded.rootScanSteps(helperReady: helperReady))
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0",
            modules: [HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove.")],
            capabilities: ["root-helper"])
        let app = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        let m = app.modules[0]
        await m.scan()
        return (e, app, m)
    }

    @Test func resultsWithSystemGroups() async throws {
        let (_, app, m) = await scanned(helperReady: true)
        #expect(m.groupRows.contains { $0.id == "system-caches" && $0.state == .ok })
        #expect(m.selected == ["a1", "a2", "l1"], "no system item is ticked")
        try await snapshot("root-01-results-system-groups", window(app))
    }

    @Test func resultsWithGroupsThatNeedTheHelper() async throws {
        let (_, app, m) = await scanned(helperReady: false)
        #expect(m.groupRows.filter { $0.state == .needsHelper }.count == 3)
        try await snapshot("root-02-needs-helper-groups", window(app))
    }

    @Test func reviewOfASystemGroupShowsTheSystemLabel() async throws {
        let (_, app, m) = await scanned(helperReady: true)
        m.openReview(group: "system-caches")
        try await snapshot("root-03-review-system-label", window(app))
    }

    private func confirming() async -> (ScreenEngine, AppModel, ModuleModel, TestClock) {
        let clock = TestClock()
        let (e, app, m) = await scanned(helperReady: true, clock: clock)
        for it in m.items where it.isSystem { m.toggle(it) }
        e.script("plan", [Recorded.rootPlanStep()])
        await m.clean()
        clock.advance(1)
        return (e, app, m, clock)
    }

    @Test func theOneConfirmationWithItsRootPart() async throws {
        let (e, app, m, _) = await confirming()
        guard case .confirmRoot(let p) = m.state else { Issue.record("state \(m.state)"); return }
        #expect(p.count == 5 && p.rootCount == 4)
        #expect(p.rootText == "As administrator: 4 items, 621 MB. They go to your Trash. Preen can restore them; the Finder's Put Back cannot.")
        #expect(e.executed.isEmpty, "nothing runs before the yes")
        try await snapshot("root-04-confirm-root-part", window(app))
    }

    @Test func theConfirmationWithWhatWillHappenOpen() async throws {
        let (_, app, m, _) = await confirming()
        guard case .confirmRoot(let p) = m.state else { Issue.record("state \(m.state)"); return }
        // The disclosure opens by the person's click; the picture draws it open over the same results.
        let view = ZStack {
            ResultsView(model: m).disabled(true)
            RootSheetView(model: m, preview: p, stepsOpen: true)
        }
        .environment(\.renderNow, Recorded.now)
        .environment(\.staticRender, true)
        .environment(\.staticFullHeight, true)
        _ = app
        try await snapshot("root-05-confirm-what-will-happen", view)
    }

    @Test func theDoneScreenListsSystemItemsWithTheOthers() async throws {
        let (e, app, m, clock) = await confirming()
        e.script("execute", [
            .event(.result(ResultEvent(requestID: "x", item: "a1", path: Recorded.home + "/Library/Caches/com.example.Browser",
                                       state: "deleted", bytes: 1_840_000_000, dryRun: false))),
            Recorded.rootResult("r1", "trashed"), Recorded.rootResult("r2", "trashed"), Recorded.rootResult("r3", "trashed"),
            Recorded.rootResult("r4", "failed", reason: "no-answer", detail: "the run did not end well"),
            .event(.runDone(RunDoneEvent(requestID: "x",
                summary: SummaryBody(deleted: 1, trashed: 3, failed: 1, freedBytes: 1_840_000_000, trashedBytes: 609_000_000),
                error: ErrorBody(code: "no-answer", message: "The system part of the run failed: the helper did not answer"),
                freeBefore: FreeBody(raw: 48_200_000_000), freeAfter: FreeBody(raw: 50_600_000_000),
                administrator: RootRunPart(trashed: 3, failed: 1, trashedBytes: 609_000_000)))),
        ])
        await m.confirmPlan()
        _ = clock
        guard case .done(let report) = m.state else { Issue.record("state \(m.state)"); return }
        #expect(report.results.filter(\.isSystem).count == 4)
        #expect(report.results.first { $0.itemID == "r4" }?.reasonText == "Preen could not confirm this. Look in the log.")
        try await snapshot("root-06-done-system-items", window(app), tall: true)
    }

    // MARK: The Overview

    private func overviewWithSystem(clock: TestClock = TestClock()) async -> (ScreenEngine, AppModel, OverviewModel) {
        let e = ScreenEngine()
        e.script("overview_scan", Recorded.rootOverviewScanSteps())
        e.script("overview_plan", Recorded.rootOverviewPlanSteps())
        let (app, m) = await overviewWindow(e, clock: clock)
        await m.scan()
        return (e, app, m)
    }

    @Test func theOverviewSummaryShowsSystemFilesAsWorthALook() async throws {
        let (_, app, m) = await overviewWithSystem()
        #expect(m.cards.last?.kind == .system)
        #expect(m.selectedItems.allSatisfy { !$0.isSystem }, "no system item is ticked")
        try await snapshot("root-07-overview-summary-system", window(app), tall: true)
    }

    @Test func theOverviewConfirmationNamesTheRootPartWithItsDisclosure() async throws {
        let clock = TestClock()
        let (e, app, m) = await overviewWithSystem(clock: clock)
        for it in m.items where it.isSystem { m.toggle(it) }
        await m.clean()
        clock.advance(1); m.refreshArming()
        guard case .confirm(let c) = m.state else { Issue.record("state \(m.state)"); return }
        #expect(c.root?.rootCount == 4 && c.root?.rootText.hasPrefix("As administrator: 4 items, 621 MB.") == true)
        #expect(e.requestTypes.contains("overview_execute") == false, "nothing runs before the yes")
        let view = ZStack {
            OverviewSummaryView(app: app, model: m).disabled(true)
            OverviewConfirmDialog(model: m, confirmation: c, rootStepsOpen: true)
        }
        .environment(\.renderNow, Recorded.now)
        .environment(\.staticRender, true)
        .environment(\.staticFullHeight, true)
        try await snapshot("root-08-overview-confirm-root-part", view)
    }

    // MARK: Restore

    private func done(clock: TestClock = TestClock()) async -> (ScreenEngine, AppModel, ModuleModel) {
        let (e, app, m, c) = await confirming()
        e.script("execute", [
            .event(.result(ResultEvent(requestID: "x", item: "a1", path: Recorded.home + "/Library/Caches/com.example.Browser",
                                       state: "deleted", bytes: 1_840_000_000, dryRun: false))),
            Recorded.rootResult("r1", "trashed"), Recorded.rootResult("r2", "trashed"), Recorded.rootResult("r3", "trashed"),
            Recorded.rootResult("r4", "trashed"),
            .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 1, trashed: 4, freedBytes: 1_840_000_000, trashedBytes: 621_000_000),
                freeBefore: FreeBody(raw: 48_200_000_000), freeAfter: FreeBody(raw: 50_700_000_000),
                administrator: RootRunPart(trashed: 4, trashedBytes: 621_000_000)))),
        ])
        await m.confirmPlan()
        _ = c
        return (e, app, m)
    }

    @Test func theDoneScreenOffersRestoreOnWhatTheHelperMoved() async throws {
        let (_, app, m) = await done()
        guard case .done(let report) = m.state else { Issue.record("state \(m.state)"); return }
        #expect(report.results.filter { app.restores.canOffer($0) }.isEmpty, "no button while the helper is not ready")
        app.restores.helperReady = true
        #expect(report.results.filter { app.restores.canOffer($0) }.map(\.itemID) == ["r1", "r2", "r3", "r4"])
        try await snapshot("root-09-done-restore-button", window(app), tall: true)
    }

    @Test func theRestoreQuestionWithItsStepsAndTheRealRestoreAfterTheYes() async throws {
        let (e, app, m) = await done()
        app.restores.helperReady = true
        e.scriptEach("root_restore", [
            [.event(.rootRestoreDone(RootRestoreDoneEvent(record: "m-r1", dryRun: true, state: "would", restorable: true,
                steps: ["Move com.example.Updater out of your Trash", "Give it back to the system"])))],
            [.event(.rootRestoreDone(RootRestoreDoneEvent(record: "m-r1", dryRun: false, state: "done")))],
        ])
        guard case .done(let report) = m.state, let o = report.results.first(where: { $0.itemID == "r1" }) else { Issue.record("state \(m.state)"); return }
        await app.restores.begin(o)
        guard let q = app.restores.question else { Issue.record("no question"); return }
        #expect(q.title == "Put com.example.Updater back in /Library/Caches?")
        #expect(e.restoreRequests.map(\.dryRun) == [true])
        let view = ZStack {
            DoneView(model: m, report: report).disabled(true)
            RestoreQuestionView(restores: app.restores, question: q, stepsOpen: true)
        }
        .environment(\.renderNow, Recorded.now)
        .environment(\.staticRender, true)
        .environment(\.staticFullHeight, true)
        try await snapshot("root-10-restore-question", view)
        await app.restores.confirm()
        #expect(e.restoreRequests.map(\.dryRun) == [true, false])
        #expect(app.restores.outcome(for: "m-r1") == .putBack)
        #expect(!app.restores.canOffer(o))
        try await snapshot("root-11-done-after-restore", window(app), tall: true)
    }
}
