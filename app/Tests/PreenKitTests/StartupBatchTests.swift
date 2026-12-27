import Foundation
import Testing
@testable import PreenKit

// The batch of the Startup screen: "Remove N Broken Items" under the Broken
// filter, and a list handed over by the Overview.

private func bRow(_ id: String, label: String, kind: String = "agent", scope: String = "user", app: String = "",
                  appName: String = "", programState: String = "missing", broken: Bool = true, change: String = "you",
                  whyNot: String = "", state: String = "ok") -> StartupRowBody {
    StartupRowBody(id: id, kind: kind, scope: scope, label: label, plist: "/Users/t/Library/LaunchAgents/\(label).plist",
                   state: state, app: app, appName: appName, program: "/usr/local/bin/\(label)", programState: programState,
                   starts: ["at load"], enabled: "on", loaded: "no", running: "no", broken: broken,
                   brokenWhy: broken ? "its program is missing" : "", change: change, whyNot: whyNot,
                   locks: whyNot.isEmpty ? [] : [whyNot])
}

private let bRemovable1 = bRow("b1", label: "com.example.alpha")
private let bRemovable2 = bRow("b2", label: "com.example.beta")
/// Broken, but its app is installed: it goes with the app, so it is not for the batch.
private let bWithApp = bRow("b3", label: "com.example.gamma", app: "com.example.gamma.app", appName: "Gamma")
private let bHelper = bRow("b4", label: "com.example.helper", kind: "login-helper", programState: "unknown", change: "nobody")
private let bApple = bRow("b5", label: "com.apple.broken", whyNot: "apple")
private let bDaemon = bRow("b6", label: "com.example.daemon", kind: "daemon", scope: "system", change: "administrator")
private let bFine = bRow("b7", label: "com.example.fine", programState: "present", broken: false)
private let bShared = bRow("b8", label: "com.example.shared", scope: "all-users")
private let bRows = [bRemovable1, bRemovable2, bWithApp, bHelper, bApple, bDaemon, bFine, bShared]

private func bList(_ rows: [StartupRowBody] = bRows) -> Step {
    .event(.startup(StartupEvent(requestID: "x", snapshot: "snap1", taken: "2026-11-15T10:00:00Z", rows: rows)))
}

private func bDone(_ label: String, state: String = "done", reason: String = "") -> [Step] {
    [.event(.startupDone(StartupDoneEvent(requestID: "x", action: "remove", state: state, reason: reason, label: label, kind: "agent",
                                          scope: "user", trashedTo: state == "done" ? "/Users/t/.Trash/\(label).plist" : "")))]
}

@MainActor
private func bShown(_ e: ScriptedEngine, clock: Clock = Clock(), filter: StartupText.Filter = .broken) async -> StartupModel {
    e.script("startup", [bList()])
    let m = StartupModel(client: e, now: { clock.date })
    await m.screenAppeared()
    m.filter = filter
    return m
}

private func bChanges(_ e: ScriptedEngine) -> [EngineRequest] {
    e.requests.filter { if case .startupChange = $0 { true } else { false } }
}

private func bReads(_ e: ScriptedEngine) -> Int { e.requests.filter { $0 == .startup }.count }

@MainActor
@Suite(.timeLimit(.minutes(2))) struct StartupBatchTests {
    @Test func theButtonCountsOnlyTheRemovableBrokenRowsOfTheBrokenFilter() async {
        let e = ScriptedEngine()
        let m = await bShown(e, filter: .all)
        // Under any other filter there is no batch.
        #expect(m.removableBrokenRows.isEmpty && m.batchButtonTitle == nil)
        m.filter = .broken
        // A row with an app installed, a login helper, a locked row, a daemon, a row that is not broken and a
        // row for all users are listed on screen and never part of the batch.
        #expect(Set(m.removableBrokenRows.map(\.id)) == ["b1", "b2"])
        #expect(m.batchButtonTitle == "Remove 2 Broken Items")
        m.search = "alpha"
        #expect(m.removableBrokenRows.map(\.id) == ["b1"] && m.batchButtonTitle == "Remove 1 Broken Item")
        m.search = "daemon"
        #expect(m.removableBrokenRows.isEmpty && m.batchButtonTitle == nil)
        m.askRemoveBroken()
        #expect(m.batchPending == nil)
    }

    @Test func oneConfirmationListsEachRowByNameAndProgramAndSendsNothing() async {
        let clock = Clock()
        let e = ScriptedEngine()
        let m = await bShown(e, clock: clock)
        m.askRemoveBroken()
        let b = m.batchPending
        #expect(b?.rows.count == 2 && b?.title == "Remove 2 broken startup items?" && b?.button == "Remove 2 Broken Items")
        let lines = b?.lines ?? []
        #expect(lines.contains("com.example.alpha: /usr/local/bin/com.example.alpha"))
        #expect(lines.contains("com.example.beta: /usr/local/bin/com.example.beta"))
        #expect(!lines.joined().contains("gamma") && !lines.joined().contains("apple"))
        #expect(lines.contains { $0.contains("put it back") && $0.contains("checks each item again") })
        // Nothing is asked of the engine before the yes, and the yes is armed a moment later.
        #expect(bChanges(e).isEmpty && !m.canConfirmBatch && !m.canAsk)
        await m.confirmRemoveBroken()
        #expect(bChanges(e).isEmpty && m.batchPending != nil)
        // Leaving the screen does not close it: the question blocks the sidebar, so leaving never meets it.
        m.screenLeft()
        #expect(m.batchPending != nil && bChanges(e).isEmpty)
    }

    @Test func confirmingSendsOneRemovePerRowAndNothingForTheOthers() async throws {
        let clock = Clock()
        let e = ScriptedEngine()
        let m = await bShown(e, clock: clock)
        e.scriptEach("startup_change", [bDone("com.example.alpha"), bDone("com.example.beta")])
        m.askRemoveBroken()
        clock.advance(1)
        m.refreshArming()
        await m.confirmRemoveBroken()
        let sent = bChanges(e)
        #expect(sent == [.startupChange(snapshot: "snap1", row: "b1", action: .remove, dryRun: false),
                         .startupChange(snapshot: "snap1", row: "b2", action: .remove, dryRun: false)])
        #expect(m.batchOutcomes.map(\.state) == ["done", "done"] && m.batchOutcomes.map(\.rowID) == ["b1", "b2"])
        #expect(m.batchOutcomes[0].text == "com.example.alpha was moved to your Trash.")
        // The list is read again at the end, and the screen is free.
        #expect(bReads(e) == 2 && m.activity == .idle && m.batchPending == nil && m.notice == nil)
        // No request names a path or a label.
        for r in sent {
            let line = String(decoding: try r.encoded(id: "1"), as: UTF8.self)
            #expect(!line.contains("/Users"))
        }
    }

    @Test func aRowThatChangedIsReportedAndTheNextRowStillRuns() async {
        let clock = Clock()
        let e = ScriptedEngine()
        let m = await bShown(e, clock: clock)
        e.scriptEach("startup_change", [bDone("com.example.alpha", state: "refused", reason: "changed"), bDone("com.example.beta")])
        m.askRemoveBroken()
        clock.advance(1)
        m.refreshArming()
        await m.confirmRemoveBroken()
        #expect(bChanges(e).count == 2)
        #expect(m.batchOutcomes.map(\.state) == ["refused", "done"])
        #expect(m.batchOutcomes[0].text.hasPrefix("com.example.alpha was not changed."))
        #expect(m.notice == "1 item was not as it was listed and was left alone. The list below is read again.")
    }

    @Test func stoppingStopsBeforeTheNextRowAndTheRowInFlightFinishes() async {
        let clock = Clock()
        let e = ScriptedEngine()
        let m = await bShown(e, clock: clock)
        e.scriptEach("startup_change", [bDone("com.example.alpha"), bDone("com.example.beta")])
        e.gateStartupChange()
        m.askRemoveBroken()
        clock.advance(1)
        m.refreshArming()
        let t = Task { await m.confirmRemoveBroken() }
        await waitUntil { if case .removingBroken(0, 2, _) = m.activity { true } else { false } }
        m.stopBatch()
        e.releaseStartupChange()
        await finish(t)
        #expect(bChanges(e).count == 1)
        #expect(m.batchOutcomes.map(\.state) == ["done", "not-run"])
        #expect(m.batchOutcomes[1].text == "com.example.beta was not reached: the batch was stopped before it.")
        #expect(m.activity == .idle && bReads(e) == 2)
    }

    @Test func aListThatIsOutOfDateEndsTheBatchAtOnce() async {
        let clock = Clock()
        let e = ScriptedEngine()
        let m = await bShown(e, clock: clock)
        e.scriptEach("startup_change", [[.event(.error(ErrorEvent(requestID: "x", code: "unknown-snapshot", message: "old")))]])
        m.askRemoveBroken()
        clock.advance(1)
        m.refreshArming()
        await m.confirmRemoveBroken()
        #expect(bChanges(e).count == 1)
        #expect(m.batchOutcomes.map(\.state) == ["refused", "not-run"])
        #expect(m.notice == StartupText.outOfDateRead)
    }

    @Test func theEngineExitingMidBatchSendsNoMoreRows() async {
        let clock = Clock()
        let e = ScriptedEngine()
        let m = await bShown(e, clock: clock)
        e.scriptEach("startup_change", [[.hold]])
        m.askRemoveBroken()
        clock.advance(1)
        m.refreshArming()
        let t = Task { await m.confirmRemoveBroken() }
        await waitUntil { if case .removingBroken = m.activity { true } else { false } }
        // The activity is set before the first request goes out, and the engine must end after it.
        await waitUntil("the first request") { bChanges(e).count == 1 }
        e.exitEngine(EngineExit(status: 2))
        m.engineDidExit(EngineExit(status: 2))
        await finish(t)
        #expect(bChanges(e).count == 1)
        #expect(m.batchOutcomes.map(\.state) == ["failed", "not-run"])
        #expect(m.engineGone != nil)
    }

    @Test func aListFromTheOverviewIsShownWithNoReadAndOnlyOnce() async {
        let e = ScriptedEngine()
        let m = StartupModel(client: e, now: { Date(timeIntervalSince1970: 1_000_000) })
        let list = OverviewStartupList(snapshot: "ov-snap", taken: "2026-11-15T10:00:00Z", rows: bRows)
        #expect(m.adopt(snapshot: list, at: Date(timeIntervalSince1970: 1_000_000), openOnBroken: true))
        #expect(m.snapshot?.id == "ov-snap" && m.filter == .broken && m.total == 8 && m.fromOverviewAt != nil)
        await m.screenAppeared()
        #expect(e.requests.isEmpty)
        #expect(Set(m.removableBrokenRows.map(\.id)) == ["b1", "b2"])
        // Without the option it opens on All.
        #expect(m.adopt(snapshot: list, at: Date(), openOnBroken: false) && m.filter == .all)
        // A confirmation that waits keeps the list it is about: a hand-over is refused.
        m.filter = .broken
        m.askRemoveBroken()
        #expect(!m.adopt(snapshot: OverviewStartupList(snapshot: "other"), at: Date()) && m.snapshot?.id == "ov-snap")
    }

    @Test func aRowWithALockButNoReasonStaysOutOfTheBatch() async {
        var locked = bRow("b9", label: "com.example.locked")
        locked.locks = ["loaded"]
        #expect(locked.whyNot.isEmpty && !locked.locks.isEmpty)
        #expect(StartupModel.isBatchRemovable(bRemovable1) && !StartupModel.isBatchRemovable(locked))
        let e = ScriptedEngine()
        e.script("startup", [bList([bRemovable1, locked])])
        let m = StartupModel(client: e, now: { Date(timeIntervalSince1970: 1_000_000) })
        await m.screenAppeared()
        m.filter = .broken
        #expect(m.removableBrokenRows.map(\.id) == ["b1"] && m.batchButtonTitle == "Remove 1 Broken Item")
    }

    @Test func aReadWhileTheBatchWaitsForTheYesKeepsTheListItIsAbout() async throws {
        let clock = Clock()
        let e = ScriptedEngine()
        let m = await bShown(e, clock: clock)
        m.askRemoveBroken()
        #expect(m.batchPending?.rows.map(\.id) == ["b1", "b2"])
        // A fresh list arrives while the question is open.
        e.script("startup", [.event(.startup(StartupEvent(requestID: "x", snapshot: "snap2", taken: "2026-11-15T11:00:00Z",
                                                          rows: [bRemovable1])))])
        await m.load()
        #expect(m.snapshot?.id == "snap1" && m.total == 8)
        #expect(m.batchPending?.rows.map(\.id) == ["b1", "b2"])
        // The yes is about the list it was asked on: the requests name its snapshot and both rows.
        e.scriptEach("startup_change", [bDone("com.example.alpha"), bDone("com.example.beta")])
        clock.advance(1)
        m.refreshArming()
        await m.confirmRemoveBroken()
        #expect(bChanges(e) == [.startupChange(snapshot: "snap1", row: "b1", action: .remove, dryRun: false),
                                .startupChange(snapshot: "snap1", row: "b2", action: .remove, dryRun: false)])
        // After the batch the screen shows what the engine says now.
        #expect(m.snapshot?.id == "snap2")
    }

    @Test func aListHandedOverToAScreenThatIsAlreadyShowingDoesNotSkipTheNextRead() async {
        let e = ScriptedEngine()
        e.script("startup", [bList()])
        let m = StartupModel(client: e, now: { Date(timeIntervalSince1970: 1_000_000) })
        await m.screenAppeared()
        #expect(bReads(e) == 1)
        let list = OverviewStartupList(snapshot: "ov-snap", taken: "2026-11-15T10:00:00Z", rows: [bRemovable1])
        #expect(m.adopt(snapshot: list, at: Date()) && m.snapshot?.id == "ov-snap")
        // The screen is left and comes back: the Overview's list stays, with no read. Refresh reads.
        m.screenLeft()
        e.script("startup", [bList([bRemovable1, bRemovable2])])
        await m.screenAppeared()
        #expect(bReads(e) == 1 && m.snapshot?.id == "ov-snap")
        await m.load()
        #expect(bReads(e) == 2 && m.snapshot?.id == "snap1" && m.total == 2 && m.fromOverviewAt == nil)
    }

    @Test func aBatchThatIsGoingCountsAsBusyAsARealRunAndIsStoppedOnQuit() async throws {
        let clock = Clock()
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                            modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: ["startup"]))
        let a = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()))
        await a.start()
        let s = try #require(a.startup)
        #expect(!a.anyBusy && a.quitDecision == .quitNow && a.closingLastWindowQuits)
        e.script("startup", [bList()])
        await s.screenAppeared()
        s.filter = .broken
        e.scriptEach("startup_change", [bDone("com.example.alpha"), bDone("com.example.beta")])
        e.gateStartupChange()
        s.askRemoveBroken()
        clock.advance(1)
        s.refreshArming()
        let batch = Task { await s.confirmRemoveBroken() }
        await waitUntil("the batch") { if case .removingBroken(0, 2, _) = s.activity { true } else { false } }
        #expect(a.anyBusy && a.quitDecision == .askToStop && !a.closingLastWindowQuits)
        // Quitting stops the batch before its next row and waits for the row that is being changed.
        let quit = Task { await a.stopForQuit(limit: .seconds(30)) }
        await waitUntil("the quit begins") { a.quitting }
        #expect(a.quitting && s.isRemovingBroken)
        e.releaseStartupChange()
        await finish(batch)
        await finish(quit)
        #expect(bChanges(e).count == 1 && !s.isRemovingBroken)
        #expect(s.batchOutcomes.map(\.state) == ["done", "not-run"])
        #expect(!a.anyBusy)
    }
}
