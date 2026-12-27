import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Pictures of a stopped helper, and Startup and Memory: the Done screen as it is
/// (a clean with problems, a clean that went well, a dry run), the one
/// question with its switches, Delete Permanently on, a stopped helper, and the
/// screens whose words changed. Written to PREEN_SCREENS_DIR like the others.
@Suite(.serialized) @MainActor
struct DoneAndQuestionScreenTests {
    private func cleanup(_ e: ScreenEngine, clock: TestClock = TestClock(), developerMode: Bool = false,
                         supportsPermanent: Bool = false) async -> (AppModel, ModuleModel) {
        var hello = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "Caches, logs, old installers and the Trash.")])
        if supportsPermanent { hello.capabilities = ["delete-permanently"] }
        e.helloResult = hello
        let app = AppModel(client: e, now: { clock.date },
                           preferences: developerMode ? uiDevPrefs() : Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        return (app, app.modules[0])
    }

    private func run(_ m: ModuleModel, _ clock: TestClock) async {
        await m.clean()
        clock.advance(1)
        await m.confirmClean()
        for _ in 0..<80 { if case .done = m.state { return }; try? await Task.sleep(for: .milliseconds(25)) }
    }

    private func planWith(_ ids: [String], rejected: [RejectedBody] = []) -> ScreenEngine.Step {
        .event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
                                         accepted: ids.map { AcceptedBody(item: $0, action: "delete") }, rejected: rejected)))
    }

    @Test func doneWithProblems() async throws {
        let e = ScreenEngine(), clock = TestClock()
        e.script("scan", Recorded.scanSteps())
        e.script("plan", [planWith(["a1", "a2", "a3", "a4", "l1", "d1"],
                                   rejected: [RejectedBody(item: "a5", reason: "owner-running", detail: "Mail is running"),
                                              RejectedBody(item: "a6", reason: "partial")])])
        e.script("execute", [
            Recorded.result("a1", "deleted", mb: 1_840, dry: false), Recorded.result("a2", "deleted", mb: 620, dry: false),
            Recorded.result("a3", "skipped", reason: "changed", dry: false), Recorded.result("a4", "trashed", mb: 96, dry: false),
            Recorded.result("l1", "failed", reason: "trash-failed", dry: false), Recorded.result("d1", "deleted", mb: 3_100, dry: false),
            .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 3, trashed: 1, skipped: 1, failed: 1,
                freedBytes: 5_560_000_000, trashedBytes: 96_000_000, dryRun: false),
                freeBefore: FreeBody(raw: 48_200_000_000, withPurgeable: 61_000_000_000),
                freeAfter: FreeBody(raw: 53_700_000_000, withPurgeable: 66_500_000_000))))])
        let (app, m) = await cleanup(e, clock: clock)
        await m.scan()
        await run(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.title == "Clean finished, 1 item failed")
        #expect(!r.leftAlone.contains { $0.text.contains("owner-running") || $0.text.contains("partial") })
        try await snapshot("done-01-done-with-problems", window(app), tall: true)
    }

    @Test func doneThatWentWellAndDoneThatOnlyReachedTheTrash() async throws {
        let e = ScreenEngine(), clock = TestClock()
        e.script("scan", Recorded.scanSteps())
        e.script("plan", [planWith(["a1", "a2"])])
        e.script("execute", [Recorded.result("a1", "deleted", mb: 1_840, dry: false), Recorded.result("a2", "deleted", mb: 620, dry: false),
                             .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 2, freedBytes: 2_460_000_000, dryRun: false))))])
        let (app, m) = await cleanup(e, clock: clock)
        await m.scan()
        await run(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.title == "Cleaned" && r.wentWell)
        try await snapshot("done-02-done-went-well", window(app))

        let e2 = ScreenEngine(), clock2 = TestClock()
        e2.script("scan", Recorded.scanSteps())
        e2.script("plan", [planWith(["a4", "a3"])])
        e2.script("execute", [Recorded.result("a4", "trashed", mb: 96, dry: false), Recorded.result("a3", "trashed", mb: 310, dry: false),
                              .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 2, trashedBytes: 406_000_000, dryRun: false))))])
        let (app2, m2) = await cleanup(e2, clock: clock2)
        await m2.scan()
        await run(m2, clock2)
        guard case .done(let r2) = m2.state else { Issue.record("not done: \(m2.state)"); return }
        #expect(r2.heroLabel == "In the Trash" && r2.title == "Cleaned")
        try await snapshot("done-03-done-only-trash", window(app2))
    }

    @Test func doneDryRun() async throws {
        let e = ScreenEngine(), clock = TestClock()
        e.script("scan", Recorded.scanSteps())
        e.script("plan", [planWith(["a1", "a4"])])
        e.script("execute", [Recorded.result("a1", "deleted", mb: 1_840, dry: true), Recorded.result("a4", "trashed", mb: 96, dry: true),
                             .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 1, trashed: 1, freedBytes: 1_840_000_000, trashedBytes: 96_000_000, dryRun: true))))])
        let (app, m) = await cleanup(e, clock: clock, developerMode: true)
        await m.scan()
        await m.clean()
        for _ in 0..<80 { if case .done = m.state { break }; try await Task.sleep(for: .milliseconds(25)) }
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.title == "Dry run finished" && r.heroLabel == "Would free")
        try await snapshot("done-04-done-dry-run", window(app))
    }

    @Test func resultsWithWhyNotSelectedAndPlainRiskWords() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        let (app, m) = await cleanup(e)
        await m.scan()
        let row = try #require(m.groupRows.first { $0.id == "user-caches" })
        #expect(row.statusLine == "4 of 6 selected, 2.87 GB. 1 waits for Mail to quit. 1 could not be read in full.", "\(row.statusLine)")
        try await snapshot("done-05-results", window(app))
        m.openReview(group: "xcode")
        try await snapshot("done-06-review-risk-words", window(app))
        m.closeReview()
        m.openReview(group: "simulators")
        let asks = try #require(m.items.first { $0.risk == "never-auto" })
        #expect(RiskText.label(asks.risk) == "Asks first")
        try await snapshot("done-06b-review-asks-first", window(app))
    }

    @Test func theOneQuestionWithItsSwitches() async throws {
        let e = ScreenEngine(), clock = TestClock()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.fourModules)
        e.script("scan", Recorded.scan(Recorded.vmItems, Recorded.vmGroups))
        let app = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = "virtual-machines"
        let m = try #require(app.selectedModule)
        await m.scan()
        for id in ["v1", "v2", "v3"] { m.toggle(m.items.first { $0.id == id }!) }
        await m.clean()
        m.setAsk("v2", on: true)
        clock.advance(1)
        m.refreshArming()
        #expect(m.cleanPrompt?.count == 1)
        try await snapshot("done-07-clean-question-switches", window(app))
    }

    @Test func deletePermanentlyOnTheMainButton() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        let (app, m) = await cleanup(e, supportsPermanent: true)
        await m.scan()
        m.setRemoval(.deletePermanently)
        #expect(MainAction.label(m).hasPrefix("Clean "))
        try await snapshot("done-08-results-delete-permanently", window(app))
    }

    @Test func aStoppedHelper() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        let (app, m) = await cleanup(e)
        m.onRestart = {}
        await m.scan()
        await m.engineDidExit(EngineExit(status: 3))
        try await snapshot("done-09-helper-stopped", window(app))
    }

    @Test func aScanThatIsTooOld() async throws {
        let e = ScreenEngine(), clock = TestClock()
        e.script("scan", Recorded.scanSteps())
        let (app, m) = await cleanup(e, clock: clock)
        await m.scan()
        m.toggle(m.items.first { $0.id == "a1" }!)
        clock.advance(enginePlanLimit + 60)
        await m.clean()
        #expect(m.state == .needsNewScan)
        try await snapshot("done-10-scan-too-old", window(app))
    }

    @Test func startupAndMemoryInPlainWords() async throws {
        let e = ScreenEngine()
        e.helloResult = Recorded.startupHello
        e.script("startup", [Recorded.startupEvent()])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.startupID
        await app.startup!.load()
        try await snapshot("done-11-startup", window(app), tall: true)
        let s = try #require(app.startup)
        s.onRestart = {}
        s.engineDidExit(EngineExit(status: 1))
        try await snapshot("done-12-startup-helper-stopped", window(app))
    }

    @Test func memoryInPlainWords() async throws {
        let e = ScreenEngine()
        e.helloResult = Recorded.memoryHello
        e.script("memory", [Recorded.memEvent()])
        e.script("free", [Recorded.freeDone("refused", reason: "needs-root", detail: "emptying the file cache needs the engine to run as root", exit: -1)])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.memoryID
        let m = try #require(app.memory)
        await m.fetch()
        try await snapshot("done-13-memory", window(app), tall: true)
        await m.freeUp()
        try await snapshot("done-14-memory-free-needs-administrator", window(app), tall: true)
    }
}
