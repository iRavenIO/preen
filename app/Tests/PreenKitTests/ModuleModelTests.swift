import Foundation
import Testing
@testable import PreenKit

final class Clock: @unchecked Sendable {
    private let lock = NSLock()
    private var t = Date(timeIntervalSince1970: 1_000_000)
    var date: Date { lock.withLock { t } }
    func advance(_ s: TimeInterval) { lock.withLock { t = t.addingTimeInterval(s) } }
}

@MainActor
func makeModel(_ e: ScriptedEngine, clock: Clock = Clock(), groups: [HelloModuleGroup] = [],
               developerMode: Bool = true, supportsPermanentDelete: Bool = false) -> ModuleModel {
    let m = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: groups, client: e, now: { clock.date },
                        preferences: developerMode ? kitDevPrefs() : Preferences(store: MemoryPreferenceStore()),
                        supportsPermanentDelete: supportsPermanentDelete)
    m.ownerCheck = FakeOwnerCheck(.approved)
    return m
}

/// Presses Clean for a real run and answers the question that comes first
/// with its main button, once it is armed.
@MainActor
func cleanReal(_ m: ModuleModel, _ clock: Clock) async {
    await m.clean()
    clock.advance(1)
    await m.confirmClean()
}

/// The same for a model on the real clock: it waits until the button is armed.
@MainActor
func cleanRealWaiting(_ m: ModuleModel) async {
    await m.clean()
    try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 100))
    await m.confirmClean()
}

/// A scan of a mixed set: safe preselected, review, never-auto, partial, blocked.
@MainActor
func scanned(_ e: ScriptedEngine = ScriptedEngine(), clock: Clock = Clock()) async -> (ModuleModel, ScriptedEngine, Clock) {
    e.script("scan", scanSteps([
        item("a", size: 100), item("b", size: 200),
        item("r", risk: "review", size: 50, pre: false),
        item("n", group: "g2", risk: "never-auto", size: 1000, pre: false),
        item("p", size: 10, pre: false, partial: true),
        item("q", size: 20, pre: false, blocked: "owner-running", by: "Safari"),
        item("u", size: 30, pre: false, blocked: "owner-unknown"),
    ], groups: [group("g1", items: 6, size: 410), group("g2", items: 1, size: 1000)]))
    let m = makeModel(e, clock: clock)
    await m.scan()
    return (m, e, clock)
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct ScanTests {
    @Test func scanCollectsAndPreselects() async {
        let (m, e, _) = await scanned()
        #expect(m.state == .results)
        #expect(m.items.count == 7)
        #expect(m.selected == ["a", "b"])
        #expect(m.selectedCount == 2)
        #expect(m.selectedSize == 300)
        #expect(m.free.raw == 1000)
        #expect(m.scanFinishedAt != nil)
        #expect(e.requests == [.scan(modules: ["cleanup"])])
    }

    @Test func scanningStateShowsProgress() async {
        let e = ScriptedEngine()
        e.script("scan", [.event(.progress(ProgressEvent(requestID: "x", items: 5, bytes: 50))), .hold])
        let m = makeModel(e)
        let t = Task { await m.scan() }
        await waitUntil { m.state == .scanning(items: 5, bytes: 50) }
        #expect(m.state == .scanning(items: 5, bytes: 50))
        e.push(.item(ItemEvent(requestID: "x", item: item("a", size: 7))))
        await waitUntil { m.state == .scanning(items: 1, bytes: 7) }
        #expect(m.state == .scanning(items: 1, bytes: 7))
        e.push(scanDone(state: "finished"))
        e.finishHeld()
        await finish(t)
        #expect(m.state == .results)
    }

    @Test func cancelDuringScanKeepsNothing() async {
        let e = ScriptedEngine()
        e.script("scan", [.event(.item(ItemEvent(requestID: "x", item: item("a")))), .hold])
        e.onCancel = [scanDone(state: "cancelled")]
        let m = makeModel(e)
        let t = Task { await m.scan() }
        await waitUntil { m.state == .scanning(items: 1, bytes: 100) }
        await m.cancel()
        await finish(t)
        #expect(m.state == .start)
        #expect(m.items.isEmpty)
        #expect(m.selected.isEmpty)
        #expect(m.scanFinishedAt == nil)
        #expect(e.requests.contains(.cancel(target: "c1")))
    }

    @Test func groupRowsUseTitleFallbacks() async {
        let e = ScriptedEngine()
        e.script("scan", scanSteps([item("a", group: "g1"), item("b", group: "g3")], groups: [
            group("g1", title: "From scan", items: 1, size: 100),
            group("g2", title: nil, items: 0, size: 0, state: "empty"),
            group("g3", title: nil, items: 1, size: 100),
            group("g4", title: nil, items: 0, size: 0, state: "no-access"),
        ]))
        let m = makeModel(e, groups: [HelloModuleGroup(id: "g2", title: "From hello")])
        await m.scan()
        let rows = m.groupRows
        #expect(rows.map(\.title) == ["From scan", "From hello", "g3", "g4"])
        #expect(rows[1].state == .empty)
        #expect(rows[3].state == .noAccess)
        #expect(rows[3].stateText == "Needs Full Disk Access")
        #expect(rows[0].selectedSize == 100)
        #expect(rows[0].size == 100)
        #expect(rows[0].itemCount == 1)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct SelectionTests {
    @Test func canSelectRulesAndReasons() async {
        let (m, _, _) = await scanned()
        func it(_ id: String) -> ItemBody { m.items.first { $0.id == id }! }
        #expect(m.canSelect(it("a")))
        #expect(m.canSelect(it("r")))
        #expect(m.canSelect(it("n")))
        #expect(!m.canSelect(it("p")))
        #expect(!m.canSelect(it("q")))
        #expect(!m.canSelect(it("u")))
        #expect(m.unselectableReason(it("a")) == nil)
        #expect(m.unselectableReason(it("p")) == "Part of this could not be read")
        #expect(m.unselectableReason(it("q")) == "Safari is open. Quit it to clean this.")
        #expect(m.unselectableReason(it("u")) == "Preen cannot tell whether its app is open")
        m.toggle(it("p")); m.toggle(it("q"))
        #expect(!m.selected.contains("p") && !m.selected.contains("q"))
    }

    @Test func reviewItemsCanBeTicked() async {
        let (m, _, _) = await scanned()
        let r = m.items.first { $0.id == "r" }!
        m.toggle(r)
        #expect(m.selected.contains("r"))
        #expect(m.selectedSize == 350)
        m.toggle(r)
        #expect(!m.selected.contains("r"))
    }

    @Test func groupToggleOnOffMixed() async {
        let (m, _, _) = await scanned()
        // g1 selectable: a, b, r. a and b are ticked.
        #expect(m.tick(forGroup: "g1") == .mixed)
        m.toggleGroup("g1")
        #expect(m.tick(forGroup: "g1") == .on)
        #expect(m.selected == ["a", "b", "r"])
        m.toggleGroup("g1")
        #expect(m.tick(forGroup: "g1") == .off)
        #expect(m.selected.isEmpty)
        m.toggleGroup("g1")
        #expect(m.tick(forGroup: "g1") == .on)
        // Unselectable items stay out.
        #expect(!m.selected.contains("p"))
        m.toggle(m.items.first { $0.id == "a" }!)
        #expect(m.groupRows.first { $0.id == "g1" }?.tick == .mixed)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct CleanTests {
    @Test func dryRunPlanExecuteDone() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a", "b"], rejected: [RejectedBody(item: "r", reason: "ignored", detail: "on the list")])])
        e.script("execute", [
            result("a", "deleted", bytes: 100), result("b", "skipped", reason: "changed"),
            runDone(SummaryBody(deleted: 1, trashed: 0, skipped: 1, failed: 0, freedBytes: 100, dryRun: true),
                    before: FreeBody(raw: 5, withPurgeable: 6), after: FreeBody(raw: 105, withPurgeable: 106)),
        ])
        await m.clean()
        #expect(e.requests.contains(.plan(session: "s1", items: ["a", "b"], confirmed: [:])))
        #expect(e.requests.contains(.execute(plan: "p1", dryRun: true)))
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.deleted == 1 && r.skipped == 1 && r.trashed == 0 && r.failed == 0)
        #expect(r.freedBytes == 100)
        #expect(r.dryRun)
        #expect(r.results.count == 2)
        #expect(r.resultsByState.map(\.state) == ["deleted"] && r.leftAlone.count == 2)
        #expect(r.rejections == [Rejection(itemID: "r", path: "/Users/t/r", title: "T r", reason: "ignored", detail: "on the list")])
        #expect(r.freeBefore?.raw == 5)
        #expect(r.freeAfter?.raw == 105)
    }

    @Test func dryRunOffIsPassedThrough() async {
        let (m, e, clock) = await scanned()
        m.dryRun = false
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [result("a", "deleted", bytes: 100, dry: false), runDone(SummaryBody(deleted: 1, freedBytes: 100))])
        await cleanReal(m, clock)
        #expect(e.requests.contains(.execute(plan: "p1", dryRun: false)))
        guard case .done(let r) = m.state else { Issue.record("not done"); return }
        #expect(!r.dryRun)
        // The engine sent no free space: the scan's free space is the only "before".
        #expect(r.freeAfter == nil)
        #expect(r.freeBefore?.raw == 1000)
        #expect(r.warning == nil)
    }

    @Test func runningStateStreamsResults() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a", "b"])])
        e.script("execute", [result("a", "deleted"), .hold])
        let t = Task { await m.clean() }
        await waitUntil { m.state == .running(done: 1, total: 2, current: "/Users/t/a", dryRun: true) }
        #expect(m.state == .running(done: 1, total: 2, current: "/Users/t/a", dryRun: true))
        e.push(.result(ResultEvent(requestID: "x", item: "b", path: "/Users/t/b", state: "trashed", dryRun: true)))
        await waitUntil { m.state == .running(done: 2, total: 2, current: "/Users/t/b", dryRun: true) }
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 1, trashed: 1, dryRun: true))))
        e.finishHeld()
        await finish(t)
        guard case .done(let r) = m.state else { Issue.record("not done"); return }
        #expect(r.results.map(\.state) == ["deleted", "trashed"])
    }

    @Test func nothingAcceptedEndsWithoutExecute() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: [], rejected: [RejectedBody(item: "a", reason: "owner-running")])])
        await m.clean()
        guard case .done(let r) = m.state else { Issue.record("not done"); return }
        #expect(r.rejections.count == 1)
        #expect(!e.requests.contains { $0.type == "execute" })
    }

    @Test func expiredScanAsksForNewScan() async {
        let (m, e, clock) = await scanned()
        clock.advance(15 * 60 + 1)
        await m.clean()
        #expect(m.state == .needsNewScan)
        #expect(!e.requests.contains { $0.type == "plan" })
    }

    @Test func exactlyAtTheLimitIsStillFine() async {
        let (m, e, clock) = await scanned()
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [runDone(SummaryBody(deleted: 1, dryRun: true))])
        clock.advance(15 * 60)
        await m.clean()
        #expect(e.requests.contains { $0.type == "plan" })
    }

    @Test func startOverAfterExpiryAllowsNewScan() async {
        let (m, _, clock) = await scanned()
        clock.advance(2000)
        await m.clean()
        #expect(m.state == .needsNewScan)
        await m.scan()
        #expect(m.state == .results)
    }

    @Test func neverAutoQueueYesAndNo() async {
        let (m, e, clock) = await scanned()
        e.script("scan", scanSteps([item("a"), item("n1", group: "g2", risk: "never-auto", size: 500, pre: false),
                                    item("n2", group: "g2", risk: "never-auto", size: 700, pre: false)],
                                   groups: [group("g1", items: 1, size: 100), group("g2", items: 2, size: 1200)]))
        await m.scan()
        m.toggleGroup("g2")
        #expect(m.selected == ["a", "n1", "n2"])
        e.script("plan", [planReady(accepted: ["a", "n1"])])
        e.script("execute", [runDone(SummaryBody(deleted: 2, dryRun: true))])
        await m.clean()
        // Nothing is sent until the one question is answered, and its switches start off.
        #expect(!e.requests.contains { $0.type == "plan" })
        #expect(m.pendingConfirmations.map(\.itemID) == ["n1", "n2"])
        #expect(m.pendingConfirmations.first?.size == 500)
        #expect(m.askOn.isEmpty && m.cleanPrompt?.count == 1)
        clock.advance(1)
        m.setAsk("n1", on: true)
        #expect(m.cleanPrompt?.count == 2 && !e.requests.contains { $0.type == "plan" })
        await m.confirmClean()
        #expect(m.confirmed == ["n1": true])
        #expect(!m.selected.contains("n2"))
        #expect(e.requests.contains(.plan(session: "s1", items: ["a", "n1"], confirmed: ["n1": true])))
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
    }

    @Test func decliningEverythingSendsNothing() async {
        let (m, e, clock) = await scanned()
        m.toggleGroup("g1") // tick r too
        for i in m.items where m.isSelected(i) { m.toggle(i) }
        m.toggleGroup("g2")
        await m.clean()
        clock.advance(1)
        #expect(m.pendingConfirmations.count == 1)
        await m.answerConfirmation(itemID: "n", yes: false)
        #expect(m.state == .results)
        #expect(m.selected.isEmpty)
        #expect(!e.requests.contains { $0.type == "plan" })
    }

    @Test func expiryWhileConfirmingIsCaught() async {
        let (m, e, clock) = await scanned()
        m.toggleGroup("g2")
        await m.clean()
        clock.advance(16 * 60)
        await m.answerConfirmation(itemID: "n", yes: true)
        #expect(m.state == .needsNewScan)
        #expect(!e.requests.contains { $0.type == "plan" })
    }

    @Test func cancelConfirmationsSendsNothing() async {
        let (m, e, _) = await scanned()
        m.toggleGroup("g2")
        await m.clean()
        m.cancelConfirmations()
        #expect(m.pendingConfirmations.isEmpty)
        #expect(m.state == .results)
        #expect(!e.requests.contains { $0.type == "plan" })
    }

    @Test func reviewStateCanClean() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a", "b"])])
        e.script("execute", [runDone(SummaryBody(deleted: 2, dryRun: true))])
        m.openReview(group: "g1")
        #expect(m.state == .review(group: "g1"))
        m.closeReview()
        #expect(m.state == .results)
        m.openReview(group: "g1")
        await m.clean()
        guard case .done = m.state else { Issue.record("not done"); return }
        m.startOver()
        #expect(m.state == .start)
        #expect(m.items.isEmpty)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct IgnoreTests {
    @Test func ignoreRemovesItem() async {
        let (m, e, _) = await scanned()
        e.script("ignore", [.event(.ignore(IgnoreEvent(requestID: "x", module: "cleanup", paths: ["/Users/t/a"])))])
        let a = m.items.first { $0.id == "a" }!
        await m.addToIgnore(a)
        #expect(e.requests.contains(.ignore(op: .add, module: "cleanup", path: "/Users/t/a")))
        #expect(!m.items.contains { $0.id == "a" })
        #expect(!m.selected.contains("a"))
        #expect(m.state == .results)
        let row = m.groupRows.first { $0.id == "g1" }!
        #expect(row.itemCount == 5)
        #expect(row.size == 310)
    }

    @Test func ignoreErrorFails() async {
        let (m, e, _) = await scanned()
        e.script("ignore", [errorStep("cannot write the list")])
        let before = m.state
        await m.addToIgnore(m.items[0])
        #expect(m.state == before)
        #expect(m.notice == "The item was not added to the ignore list. cannot write the list")
        #expect(m.items.count == 7)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FailureTests {
    @Test func errorDuringScan() async {
        let e = ScriptedEngine()
        e.log = ["boom"]
        e.script("scan", [errorStep("scan broke")])
        let m = makeModel(e)
        await m.scan()
        #expect(m.state == .failed(message: "scan broke", logTail: ["boom"]))
    }

    @Test func errorDuringPlan() async {
        let (m, e, _) = await scanned()
        e.script("plan", [errorStep("no such session")])
        await m.clean()
        #expect(m.state == .failed(message: "no such session", logTail: []))
        #expect(!e.requests.contains { $0.type == "execute" })
    }

    @Test func errorDuringRun() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [errorStep("plan used")])
        await m.clean()
        #expect(m.state == .failed(message: "plan used", logTail: []))
    }

    @Test func exitDuringScanFails() async {
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let m = makeModel(e)
        let t = Task { await m.scan() }
        await waitUntil { if case .scanning = m.state { true } else { false } }
        // The app hears of the exit first; the client then ends the open stream.
        await m.engineDidExit(EngineExit(status: 3))
        e.exitEngine(EngineExit(status: 3))
        await finish(t)
        guard case .failed(let msg, _) = m.state else { Issue.record("\(m.state)"); return }
        #expect(msg.contains("Preen's helper stopped unexpectedly"))
        #expect(m.state == .failed(message: msg, logTail: []))
    }

    @Test func streamExitDuringScanFails() async {
        let e = ScriptedEngine()
        e.script("scan", [.fail(.engineExited(EngineExit(status: 9, bySignal: true)))])
        let m = makeModel(e)
        await m.scan()
        guard case .failed(let msg, _) = m.state else { Issue.record("\(m.state)"); return }
        #expect(msg.contains("stopped by the system"))
    }

    @Test func exitDuringRunIsInterrupted() async {
        let (m, e, _) = await scanned()
        e.log = ["panic: x"]
        e.script("plan", [planReady(accepted: ["a", "b"])])
        e.script("execute", [result("a", "deleted"), .hold])
        let t = Task { await m.clean() }
        await waitUntil { if case .running(1, _, _, _) = m.state { true } else { false } }
        await m.engineDidExit(EngineExit(status: 1))
        e.exitEngine(EngineExit(status: 1))
        await finish(t)
        guard case .interrupted(let msg, let tail, let outcomes, _) = m.state else { Issue.record("\(m.state)"); return }
        #expect(msg.contains("interrupted"))
        #expect(msg.contains("log"))
        #expect(tail == ["panic: x"])
        // What was already done stays visible.
        #expect(outcomes.map(\.itemID) == ["a"] && outcomes.first?.state == "deleted")
        // Nothing resumes by itself, and no cancel goes to an engine that is gone.
        #expect(e.requests.filter { $0.type == "execute" }.count == 1)
        #expect(!e.requests.contains { $0.type == "cancel" })
    }

    @Test func streamExitDuringRunIsInterrupted() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [result("a", "deleted"), .fail(.engineExited(EngineExit(status: 1)))])
        await m.clean()
        guard case .interrupted = m.state else { Issue.record("\(m.state)"); return }
    }

    @Test func exitInIdleStatesFails() async {
        let e = ScriptedEngine()
        let m = makeModel(e)
        await m.engineDidExit(EngineExit(status: 2))
        guard case .failed = m.state else { Issue.record("start: \(m.state)"); return }

        let (r, _, _) = await scanned()
        await r.engineDidExit(EngineExit(status: 2))
        guard case .failed = r.state else { Issue.record("results: \(r.state)"); return }

        let (v, _, _) = await scanned()
        v.openReview(group: "g1")
        await v.engineDidExit(EngineExit(status: 2))
        guard case .failed = v.state else { Issue.record("review: \(v.state)"); return }

        let (x, _, clock) = await scanned()
        clock.advance(3600)
        await x.clean()
        await x.engineDidExit(EngineExit(status: 2))
        guard case .failed = x.state else { Issue.record("expired: \(x.state)"); return }
    }

    @Test func requestedStopIsNotAFailure() async {
        let (m, _, _) = await scanned()
        await m.engineDidExit(EngineExit(status: 0, requested: true))
        #expect(m.state == .results)
    }

    @Test func requestFailsToOpenAfterExit() async {
        let e = ScriptedEngine()
        e.failOpen(.engineExited(EngineExit(status: 1)))
        let m = makeModel(e)
        await m.scan()
        guard case .failed = m.state else { Issue.record("\(m.state)"); return }
    }

    @Test func startOverFromFailedAllowsRescan() async {
        let e = ScriptedEngine()
        e.script("scan", [errorStep("x")])
        let m = makeModel(e)
        await m.scan()
        m.startOver()
        #expect(m.state == .start)
        e.script("scan", scanSteps([item("a")], groups: [group("g1", items: 1, size: 100)]))
        await m.scan()
        #expect(m.state == .results)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct AppModelTests {
    @Test func helloBuildsModulesAndAsksStatus() async {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "1.2",
            modules: [HelloModule(id: "cleanup", title: "Cleanup", summary: "x", groups: [HelloModuleGroup(id: "g", title: "G")])]))
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "denied")))])
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        #expect(app.state == .ready)
        #expect(app.engineVersion == "1.2")
        #expect(app.modules.map(\.id) == ["cleanup"])
        #expect(app.modules[0].helloGroups.first?.title == "G")
        #expect(app.selectedModuleID == "cleanup")
        #expect(app.selectedModule === app.modules[0])
        #expect(app.access == .denied)
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "granted")))])
        await app.recheckAccess()
        #expect(app.access == .granted)
        await app.shutdown()
    }

    @Test func oldEngineWithoutModulesOrStatusStillWorks() async {
        let e = ScriptedEngine()
        e.script("status", [errorStep("unknown request")])
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        #expect(app.state == .ready)
        #expect(app.modules.map(\.id) == ["cleanup"])
        #expect(app.access == .unknown)
        await app.shutdown()
    }

    @Test func helloMismatchFails() async {
        let e = ScriptedEngine()
        e.helloResult = .failure(.protocolMismatch(app: 1, engine: 2))
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        guard case .failed(let msg) = app.state else { Issue.record("\(app.state)"); return }
        #expect(msg.contains("do not match"))
        #expect(app.modules.isEmpty)
    }

    @Test func helloLaunchFailureFails() async {
        let e = ScriptedEngine()
        e.helloResult = .failure(.launchFailed("no such file"))
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        guard case .failed(let msg) = app.state else { Issue.record("\(app.state)"); return }
        #expect(msg.contains("no such file"))
    }

    @Test func engineExitReachesModules() async {
        let e = ScriptedEngine()
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        e.exitEngine(EngineExit(status: 7))
        await waitUntil { if case .failed = app.modules[0].state { true } else { false } }
        guard case .failed(let msg, _) = app.modules[0].state else { Issue.record("\(app.modules[0].state)"); return }
        #expect(msg.contains("Preen's helper stopped unexpectedly") && msg.contains("Restart"))
        await app.shutdown()
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct RunEndTests {
    /// The plan is c2 and the execute c3: the scan was c1.
    let runID = "c3"

    @Test func scriptedExitEndsHeldStreams() async throws {
        // The hang: a held stream that nothing finished. The scripted engine
        // now ends open streams on exit, as EngineClient does.
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let call = try await e.scan(modules: ["cleanup"])
        e.exitEngine(EngineExit(status: 5))
        await #expect(throws: EngineError.engineExited(EngineExit(status: 5))) { try await collect(call) }
        await #expect(throws: EngineError.engineExited(EngineExit(status: 5))) { try await e.status() }
    }

    @Test func scriptedPushBeforeTheHeldStreamOpensIsKept() async throws {
        // A model shows its waiting state before its request reaches the
        // engine, so a test may push before the held stream exists.
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let p = EngineEvent.progress(ProgressEvent(requestID: "x", items: 1, bytes: 1))
        e.push(p)
        e.push(scanDone(state: "finished"))
        e.finishHeld()
        e.push(scanDone(state: "cancelled"))
        let first = try await e.scan(modules: ["cleanup"])
        #expect(try await collect(first) == [p, scanDone(state: "finished")])
        // What came after the end waits for the next held stream.
        let second = try await e.scan(modules: ["cleanup"])
        e.finishHeld()
        #expect(try await collect(second) == [scanDone(state: "cancelled")])
    }

    @Test func runDoneWithErrorIsDoneWithWarning() async {
        let (m, e, clock) = await scanned()
        m.dryRun = false
        e.script("plan", [planReady(accepted: ["a", "b"])])
        e.script("execute", [
            result("a", "deleted", bytes: 100, dry: false),
            runDone(SummaryBody(deleted: 1, freedBytes: 100), before: FreeBody(raw: 5), after: FreeBody(raw: 105),
                    error: ErrorBody(code: "io", message: "The disk went away.")),
        ])
        await cleanReal(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.deleted == 1 && r.results.count == 1)
        #expect(r.error == ErrorBody(code: "io", message: "The disk went away."))
        #expect(r.warning?.contains("The disk went away.") == true)
        #expect(r.freeBefore == FreeBody(raw: 5) && r.freeBefore?.withPurgeable == nil)
        #expect(r.freeAfter?.raw == 105)
    }

    @Test func errorEventOnExecuteIsTerminal() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [errorStep("engine busy"), result("a", "deleted")])
        await m.clean()
        #expect(m.state == .failed(message: "engine busy", logTail: []))
        #expect(!e.requests.contains { $0.type == "cancel" })
    }

    @Test func cancelWhilePlanningRunsNothing() async {
        let (m, e, _) = await scanned()
        e.script("plan", [.hold])
        let t = Task { await m.clean() }
        await waitUntil("the plan request") { e.requests.contains { $0.type == "plan" } }
        await m.cancel()
        // The plan cannot be cancelled, so nothing is sent for it.
        #expect(!e.requests.contains { $0.type == "cancel" })
        e.push(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "a", action: "delete")],
                                         rejected: [RejectedBody(item: "b", reason: "owner-running")])))
        e.finishHeld()
        await finish(t)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.cancelledBeforeRun)
        #expect(r.results.isEmpty && r.deleted == 0)
        #expect(r.rejections.map(\.itemID) == ["b"])
        #expect(r.warning?.contains("Cancelled before anything ran") == true)
        #expect(!e.requests.contains { $0.type == "execute" })
    }

    @Test func cancelDuringRunSendsCancelForTheRun() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a", "b"])])
        e.script("execute", [result("a", "deleted"), .hold])
        e.onCancel = [.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 1, dryRun: true)))]
        let t = Task { await m.clean() }
        await waitUntil("the first result") { if case .running(1, _, _, _) = m.state { true } else { false } }
        await m.cancel()
        await finish(t)
        #expect(e.requests.contains(.cancel(target: runID)))
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(!r.cancelledBeforeRun && r.deleted == 1)
    }

    private func expectInterrupted(_ m: ModuleModel, _ e: ScriptedEngine, cancel: Bool, outcomes: [String] = [],
                                   sourceLocation: SourceLocation = #_sourceLocation) {
        guard case .interrupted(let msg, _, let done, let dry) = m.state else {
            Issue.record("not interrupted: \(m.state)", sourceLocation: sourceLocation); return
        }
        #expect(done.map(\.itemID) == outcomes, sourceLocation: sourceLocation)
        if dry {
            #expect(msg.contains("Nothing was removed."), sourceLocation: sourceLocation)
            #expect(!msg.contains("may already have been removed"), sourceLocation: sourceLocation)
        } else {
            #expect(msg.contains("may already have been removed"), sourceLocation: sourceLocation)
        }
        #expect(msg.contains("Preen's log"), sourceLocation: sourceLocation)
        #expect(e.requests.contains(.cancel(target: runID)) == cancel, sourceLocation: sourceLocation)
    }

    @Test func badLineDuringRunIsInterruptedAndCancels() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a", "b"])])
        e.script("execute", [result("a", "deleted"), .fail(.badEvent("not json"))])
        await m.clean()
        expectInterrupted(m, e, cancel: true, outcomes: ["a"])
    }

    @Test func writeFailureDuringRunIsInterruptedAndCancels() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [.fail(.writeFailed("broken pipe"))])
        await m.clean()
        expectInterrupted(m, e, cancel: true)
    }

    @Test func runEndingWithoutSummaryIsInterruptedAndCancels() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a", "b"])])
        e.script("execute", [result("a", "deleted")])
        await m.clean()
        expectInterrupted(m, e, cancel: true, outcomes: ["a"])
    }

    @Test func engineGoneDuringRunIsInterruptedWithoutCancel() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [result("a", "deleted"), .fail(.engineExited(EngineExit(status: 1)))])
        await m.clean()
        expectInterrupted(m, e, cancel: false, outcomes: ["a"])
    }

    @Test func errorAfterResultsIsInterruptedWithOutcomes() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a", "b"])])
        e.script("execute", [result("a", "deleted"), result("b", "trashed"), errorStep("disk gone")])
        await m.clean()
        expectInterrupted(m, e, cancel: true, outcomes: ["a", "b"])
        guard case .interrupted(let msg, _, let done, let dry) = m.state else { return }
        #expect(msg.hasPrefix("disk gone"))
        #expect(done.map(\.state) == ["deleted", "trashed"])
    }

    @Test func executeRefusedBeforeWritingFails() async {
        for refusal in [EngineError.helloRequired, .notStarted] {
            let (m, e, _) = await scanned()
            e.script("plan", [planReady(accepted: ["a"])])
            e.failOpen("execute", refusal)
            await m.clean()
            guard case .failed = m.state else { Issue.record("\(refusal): \(m.state)"); continue }
            #expect(!e.requests.contains { $0.type == "cancel" })
        }
    }

    @Test func executeOpenFailuresThatMayHaveReachedTheEngineInterrupt() async {
        for err in [EngineError.writeFailed("broken pipe"), .badEvent("x"), .engineExited(EngineExit(status: 1))] {
            let (m, e, _) = await scanned()
            e.script("plan", [planReady(accepted: ["a"])])
            e.failOpen("execute", err)
            await m.clean()
            // No run id came back, so there is nothing to cancel by id.
            expectInterrupted(m, e, cancel: false)
        }
    }

    @Test func badLineWhilePlanningFailsSinceNothingRan() async {
        let (m, e, _) = await scanned()
        e.script("plan", [.fail(.badEvent("not json"))])
        await m.clean()
        guard case .failed = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(!e.requests.contains { $0.type == "execute" })
    }

    @Test func dryRunChangesOnlyOnStartResultsAndReview() async {
        let e = ScriptedEngine()
        let m0 = makeModel(e)
        #expect(m0.dryRun && m0.canChangeDryRun)
        m0.dryRun = false
        #expect(!m0.dryRun)

        let (m, se, _) = await scanned()
        #expect(m.setDryRun(false) && !m.dryRun)
        m.openReview(group: "g1")
        #expect(m.setDryRun(true) && m.dryRun)
        se.script("plan", [planReady(accepted: ["a"])])
        se.script("execute", [.hold])
        let t = Task { await m.clean() }
        await waitUntil("the execute request") { se.requests.contains { $0.type == "execute" } }
        #expect(!m.canChangeDryRun)
        m.dryRun = false
        #expect(m.dryRun)
        #expect(!m.setDryRun(false))
        #expect(m.state == .running(done: 0, total: 1, current: "", dryRun: true))
        se.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 1, dryRun: true))))
        se.finishHeld()
        await finish(t)
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        m.dryRun = false
        #expect(m.dryRun)
        #expect(se.requests.contains(.execute(plan: "p1", dryRun: true)))
    }

    @Test func dryRunSwitchIsLockedWhileConfirming() async {
        let (m, _, _) = await scanned()
        m.toggleGroup("g2")
        await m.clean()
        #expect(m.currentConfirmation != nil)
        #expect(!m.setDryRun(false) && m.dryRun)
    }

    @Test func resultWithOtherDryRunIsInterrupted() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a", "b"])])
        e.script("execute", [result("a", "deleted", dry: false), .hold])
        await m.clean()
        expectInterrupted(m, e, cancel: true)
        guard case .interrupted(let msg, _, _, _) = m.state else { return }
        #expect(msg.contains("A dry run was asked for"))
    }

    @Test func summaryWithOtherDryRunIsInterrupted() async {
        let (m, e, clock) = await scanned()
        m.dryRun = false
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [result("a", "deleted", dry: false), runDone(SummaryBody(deleted: 1, dryRun: true))])
        await cleanReal(m, clock)
        // The real result that came first stays visible.
        expectInterrupted(m, e, cancel: true, outcomes: ["a"])
        guard case .interrupted(let msg, _, _, _) = m.state else { return }
        #expect(msg.contains("A real run was asked for"))
    }

    @Test func engineExitAfterDoneKeepsTheReport() async {
        let (m, e, clock) = await scanned()
        m.dryRun = false
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [result("a", "deleted", bytes: 100, dry: false), runDone(SummaryBody(deleted: 1, freedBytes: 100))])
        await cleanReal(m, clock)
        guard case .done(let report) = m.state else { Issue.record("not done: \(m.state)"); return }
        e.exitEngine(EngineExit(status: 2))
        await m.engineDidExit(EngineExit(status: 2))
        #expect(m.state == .done(report))
        #expect(m.notice?.contains("restart it to scan again") == true)
        // The next scan goes to the engine as usual; this one has gone.
        await m.scan()
        guard case .failed(let msg, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(msg.contains("Preen's helper stopped unexpectedly"))
        #expect(m.notice == nil)
    }

    @Test func exitWhilePlanningFailsSinceNothingRan() async {
        let (m, e, _) = await scanned()
        e.script("plan", [.hold])
        let t = Task { await m.clean() }
        await waitUntil("the plan request") { e.requests.contains { $0.type == "plan" } }
        await m.engineDidExit(EngineExit(status: 6))
        e.exitEngine(EngineExit(status: 6))
        await finish(t)
        guard case .failed(let msg, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(msg.contains("Preen's helper stopped unexpectedly"))
    }
}

@MainActor @Test func oldPhotoLibrarySaysTheEnginesWords() {
    let m = ModuleModel(id: "cleanup", title: "Junk", summary: "s", groups: [], client: ScriptedEngine(),
                        now: { Date() }, preferences: kitDevPrefs())
    var i = item("o", pre: false, blocked: "old-library", by: "Left from Aperture. Remove it in the Finder.")
    i.note = "It may free little."
    #expect(!m.canSelect(i))
    #expect(m.unselectableReason(i) == "Left from Aperture. Remove it in the Finder. It may free little.")
}
