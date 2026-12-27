import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Pictures of the choice to delete permanently: the choice, the confirmations
/// and the Done screen. Written to PREEN_SCREENS_DIR as the other screen tests do.
@Suite(.serialized) @MainActor
struct PermanentScreenTests {
    private func permWindow(_ e: ScreenEngine, clock: TestClock = TestClock(), developerMode: Bool = false)
        async -> (AppModel, ModuleModel) {
        e.helloResult = Recorded.permHello
        let app = AppModel(client: e, now: { clock.date },
                           preferences: developerMode ? uiDevPrefs() : Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        return (app, app.modules[0])
    }

    private func scanned(clock: TestClock = TestClock(), developerMode: Bool = false)
        async -> (ScreenEngine, AppModel, ModuleModel) {
        let e = ScreenEngine()
        e.script("scan", Recorded.permScanSteps())
        let (app, m) = await permWindow(e, clock: clock, developerMode: developerMode)
        await m.scan()
        return (e, app, m)
    }

    @Test func resultsWithTheChoiceAtTheTrash() async throws {
        let (_, app, m) = await scanned()
        #expect(m.supportsPermanentDelete && m.removal == .trash)
        try await snapshot("60-results-choice-trash", window(app))
    }

    @Test func resultsWithDeletePermanentlyChosen() async throws {
        let (_, app, m) = await scanned()
        #expect(m.setRemoval(.deletePermanently))
        try await snapshot("61-results-choice-permanent", window(app))
    }

    @Test func resultsWithTheChoiceInDeveloperMode() async throws {
        let (_, app, m) = await scanned(developerMode: true)
        #expect(m.showsDryRunSwitch && m.dryRun)
        m.setRemoval(.deletePermanently)
        try await snapshot("62-results-choice-developer-mode", window(app))
    }

    @Test func noChoiceWithoutTheCapability() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.permScanSteps())
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        let m = app.modules[0]
        await m.scan()
        #expect(!m.supportsPermanentDelete)
        try await snapshot("63-results-no-capability", window(app))
    }

    @Test func reviewRowsWhileDeletePermanentlyIsChosen() async throws {
        let (_, app, m) = await scanned()
        m.setRemoval(.deletePermanently)
        m.openReview(group: "xcode")
        try await snapshot("64-review-permanent-rows", window(app))
    }

    @Test func theConfirmation() async throws {
        let clock = TestClock()
        let (e, app, m) = await scanned(clock: clock)
        e.script("plan", [Recorded.permPlanStep()])
        m.setRemoval(.deletePermanently)
        await m.clean()
        guard case .confirmPermanent(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.count == 3 && p.title == "Delete 4 items (2.87 GB) permanently?")
        #expect(!m.canConfirmPlan)
        try await snapshot("65-permanent-confirmation-not-armed", window(app))
        clock.advance(1)
        #expect(m.canConfirmPlan)
        try await snapshot("66-permanent-confirmation", window(app))
    }

    @Test func theNeverAutoCardSaysItStillGoesToTheTrash() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        var items = Recorded.permItems
        items.append(Recorded.permItem("v1", "/Library/Containers/com.example.vm", group: "xcode", mb: 5_400, days: 60,
                                       risk: "never-auto", pre: false))
        e.script("scan", items.map { .event(.item(ItemEvent(requestID: "x", item: $0))) } + [
            .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", groups: Recorded.permGroups, free: FreeBody(raw: 1))))])
        let (app, m) = await permWindow(e, clock: clock)
        await m.scan()
        m.toggle(try #require(m.items.first { $0.id == "v1" }))
        m.setRemoval(.deletePermanently)
        await m.clean()
        #expect(m.pendingConfirmations.first?.itemID == "v1")
        clock.advance(1)
        try await snapshot("67-never-auto-card-permanent", window(app))
    }

    @Test func doneAfterAPermanentRun() async throws {
        let clock = TestClock()
        let (e, app, m) = await scanned(clock: clock)
        e.script("plan", [Recorded.permPlanStep()])
        e.script("execute", [
            Recorded.permResult("c1", "deleted", mb: 1_840),
            Recorded.permResult("p1", "deleted", mb: 620, good: true),
            Recorded.permResult("p2", "deleted", mb: 310, good: true),
            Recorded.permResult("i1", "failed", mb: 40, good: true, reason: "incomplete",
                                detail: "part of it was deleted and cannot be put back; 2 entries are left at the path; the first cause: permission denied"),
            Recorded.permResult("m1", "trashed", mb: 220),
            Recorded.permResult("x1", "trashed", mb: 1_200),
            .event(.runDone(RunDoneEvent(requestID: "x",
                summary: SummaryBody(deleted: 3, trashed: 2, failed: 1, freedBytes: 2_810_000_000, trashedBytes: 1_420_000_000,
                                     deletedPermanently: 2, deletedPermanentlyBytes: 930_000_000),
                freeBefore: FreeBody(raw: 48_200_000_000), freeAfter: FreeBody(raw: 51_010_000_000)))),
        ])
        m.setRemoval(.deletePermanently)
        await m.clean()
        clock.advance(1)
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.deletedPermanently == 2 && !r.partlyDeleted.isEmpty && m.removal == .trash)
        try await snapshot("68-done-permanent", window(app), tall: true)
    }

    @Test func doneAfterADryRunOfAPermanentPlan() async throws {
        let (e, app, m) = await scanned(developerMode: true)
        e.script("plan", [Recorded.permPlanStep()])
        e.script("execute", [
            Recorded.permResult("c1", "deleted", mb: 1_840, dry: true),
            Recorded.permResult("p1", "deleted", mb: 620, good: true, detail: "would delete permanently", dry: true),
            Recorded.permResult("m1", "trashed", mb: 220, dry: true),
            .event(.runDone(RunDoneEvent(requestID: "x",
                summary: SummaryBody(deleted: 2, trashed: 1, freedBytes: 2_460_000_000, trashedBytes: 220_000_000, dryRun: true,
                                     deletedPermanently: 1, deletedPermanentlyBytes: 620_000_000)))),
        ])
        m.setRemoval(.deletePermanently)
        await m.clean()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.dryRun && m.removal == .deletePermanently)
        try await snapshot("69-done-permanent-dry-run", window(app), tall: true)
    }

    // MARK: Applications

    private func appsPermanent(clock: TestClock, bundleForGood: Bool) async throws -> (ScreenEngine, AppModel, ModuleModel) {
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello,
                                   capabilities: ["delete-permanently"])
        let app = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = "applications"
        let m = app.selectedModule!
        await m.scan()
        m.toggleUninstall(try #require(m.appRows.first { $0.id == "k2" }))
        m.setRemoval(.deletePermanently)
        let sel = m.selectedItems
        let acts = sel.map { it in
            AcceptedBody(item: it.id, action: (it.part == "bundle" && !bundleForGood) ? "trash" : "delete-permanently")
        }
        let goodBytes = sel.filter { i in acts.first { $0.item == i.id }?.action == "delete-permanently" }.reduce(Int64(0)) { $0 + $1.sizeOnDisk }
        let trashBytes = sel.reduce(Int64(0)) { $0 + $1.sizeOnDisk } - goodBytes
        let good = acts.filter { $0.action == "delete-permanently" }.count
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: acts,
            removal: "delete-permanently",
            totals: [PlanTotal(action: "delete-permanently", items: good, bytes: goodBytes),
                     PlanTotal(action: "trash", items: acts.count - good, bytes: trashBytes)],
            apps: [PlanAppTotal(key: "k2", name: "Old Notes", deleteItems: good, deleteBytes: goodBytes,
                                trashCount: acts.count - good, trashBytes: trashBytes)])))])
        return (e, app, m)
    }

    @Test func appsConfirmationDeletesForGood() async throws {
        let clock = TestClock()
        let (_, app, m) = try await appsPermanent(clock: clock, bundleForGood: true)
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.isPermanentRun)
        clock.advance(1)
        try await snapshot("70-apps-confirm-permanent", window(app))
    }

    @Test func appsConfirmationWhereTheBundleGoesToTheTrash() async throws {
        let clock = TestClock()
        let (_, app, m) = try await appsPermanent(clock: clock, bundleForGood: false)
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps[0].bundleGoesToTrash)
        clock.advance(1)
        try await snapshot("71-apps-confirm-permanent-bundle-trash", window(app))
    }

    @Test func appsListWithTheChoice() async throws {
        let clock = TestClock()
        let (_, app, m) = try await appsPermanent(clock: clock, bundleForGood: true)
        #expect(m.state == .review(group: "installed-apps"))
        try await snapshot("72-apps-list-permanent", window(app))
        // With the Trash chosen the bar says how the app comes back, in the number of what is selected.
        m.setRemoval(.trash)
        #expect(m.appSelectionLine.hasPrefix("1 app selected, "))
        #expect(m.appRemovalLine == "You can put it back from the Trash.")
        try await snapshot("72b-apps-list-trash", window(app))
    }
}
