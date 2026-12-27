import Foundation
import Testing
@testable import PreenKit

// The Maintenance page, with a scripted engine and made snapshots.

private func decode(_ object: [String: Any]) -> EngineEvent {
    try! EngineEvent.decode(line: try! JSONSerialization.data(withJSONObject: object))
}

private func stateEvent(_ dates: [String], spotlight: String = "on", note: String = "") -> EngineEvent {
    decode(["type": "maintenance_state", "request_id": "x", "spotlight": spotlight, "note": note,
            "snapshots": dates.enumerated().map { ["id": "s\($0.offset)", "date": $0.element] }])
}

private func taskDone(_ task: String, _ state: String, _ message: String = "words") -> EngineEvent {
    decode(["type": "maintenance_done", "request_id": "x", "task": task, "state": state, "message": message])
}

private func deleteDone(_ rows: [(String, String, String)]) -> EngineEvent {
    decode(["type": "snapshots_delete_done", "request_id": "x",
            "results": rows.map { ["id": $0.0, "date": "other", "state": $0.1, "message": $0.2] }])
}

private func errorEvent(_ code: String, _ message: String) -> EngineEvent {
    .error(ErrorEvent(requestID: "x", code: code, message: message))
}

private let three = ["2026-12-01-101010", "2026-12-03-090000", "2026-12-02-235959"]

private final class MaintClock: @unchecked Sendable {
    private let lock = NSLock()
    private var t = Date(timeIntervalSince1970: 1_800_000_000)
    var date: Date { lock.withLock { t } }
    func advance(_ s: TimeInterval) { lock.withLock { t += s } }
}

/// A proof that stays open until the test answers it.
private final class HeldCheck: OwnerCheck, @unchecked Sendable {
    private let lock = NSLock()
    private var waiting: CheckedContinuation<OwnerCheckResult, Never>?
    var isWaiting: Bool { lock.withLock { waiting != nil } }
    func confirm(reason: String) async -> OwnerCheckResult {
        await withCheckedContinuation { c in lock.withLock { waiting = c } }
    }
    func answer(_ r: OwnerCheckResult) {
        lock.withLock { () -> CheckedContinuation<OwnerCheckResult, Never>? in
            defer { waiting = nil }
            return waiting
        }?.resume(returning: r)
    }
}

@MainActor
private struct Rig {
    let engine = ScriptedEngine()
    let clock = MaintClock()
    let store = MemoryPreferenceStore()
    let preferences: Preferences
    let owner: FakeOwnerCheck
    let model: MaintenanceModel

    init(_ result: OwnerCheckResult = .approved, dates: [String] = three, spotlight: String = "on",
         helper: Bool = true, check: (any OwnerCheck)? = nil) {
        let engine = engine, clock = clock
        let owner = FakeOwnerCheck(result, probe: {
            engine.requests.filter { $0.type == "maintenance_run" || $0.type == "snapshots_delete" }.count
        })
        self.owner = owner
        preferences = Preferences(store: store)
        engine.script("maintenance_state", [.event(stateEvent(dates, spotlight: spotlight))])
        model = MaintenanceModel(client: engine, ownerCheck: check ?? owner, preferences: preferences,
                                 now: { clock.date })
        model.helperReady = helper
    }

    var sent: [EngineRequest] {
        engine.requests.filter { $0.type == "maintenance_run" || $0.type == "snapshots_delete" }
    }
    var reads: Int { engine.requests.filter { $0.type == "maintenance_state" }.count }

    func run(_ task: MaintenanceTask) async {
        await model.run(task)
        if task == .spotlight { await model.rebuildSpotlight() }
    }

    func confirm(_ ids: [String]) async {
        if !model.loaded { await model.opened() }
        for id in ids { model.toggle(id) }
        model.askDelete()
        clock.advance(1)
    }
}

@MainActor
struct MaintenanceModelTests {
    @Test func nothingIsReadUntilThePageOpens() async {
        let r = Rig()
        #expect(r.engine.requests.isEmpty && !r.model.loaded)
        await r.model.opened()
        #expect(r.reads == 1 && r.model.loaded && r.model.picked.isEmpty)
        #expect(r.model.snapshots.map(\.date) == ["2026-12-03-090000", "2026-12-02-235959", "2026-12-01-101010"])
    }

    @Test func theStartOfTheAppAndTheOverviewSendNoMaintenanceRequest() async {
        let engine = ScriptedEngine()
        engine.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                                 capabilities: [maintenanceCapability, overviewCapability]))
        let app = AppModel(client: engine, preferences: Preferences(store: MemoryPreferenceStore()),
                           ownerCheck: FakeOwnerCheck(.approved))
        await app.start()
        #expect(app.hasMaintenance && app.sidebarOrder.contains("maintenance"))
        engine.script("overview", [])
        await app.overview?.scan()
        #expect(!engine.requests.contains { $0.type.hasPrefix("maintenance") || $0.type == "snapshots_delete" })
    }

    @Test func withoutTheCapabilityThereIsNoPage() async {
        let app = AppModel(client: ScriptedEngine(), preferences: Preferences(store: MemoryPreferenceStore()))
        await app.start()
        #expect(app.maintenance == nil && !app.sidebarOrder.contains("maintenance"))
    }

    @Test func eachTaskWithEachResult() async {
        for task in MaintenanceTask.allCases {
            for state in ["done", "failed", "refused", "unknown"] {
                let r = Rig()
                r.engine.script("maintenance_run", [.event(taskDone(task.rawValue, state, "the \(state) words"))])
                await r.model.opened()
                await r.run(task)
                #expect(r.sent == [.maintenanceRun(task: task)])
                #expect(r.model.results[task]?.message == "the \(state) words")
                #expect(r.model.results[task]?.state.rawValue == state)
                #expect((r.model.lastRun(task) != nil) == (state == "done"), "\(task) \(state)")
                #expect(Preferences(store: r.store).maintenanceRuns[task] == r.model.lastRun(task))
                #expect(r.owner.asked == (task == .launchServices ? 0 : 1))
                if task != .launchServices { #expect(r.owner.probes == [0], "nothing sent before the proof") }
            }
        }
    }

    @Test func aRefusedOrCancelledProofSendsNothing() async {
        for result in [OwnerCheckResult.refused, .cancelled, .unavailable] {
            let r = Rig(result)
            await r.model.opened()
            await r.run(.dns)
            await r.run(.spotlight)
            #expect(r.sent.isEmpty && r.model.question == nil && r.model.lines[.dns] == result.line)
            await r.confirm(["s0", "s1"])
            await r.model.delete()
            #expect(r.sent.isEmpty && r.model.picked == ["s0", "s1"] && r.model.snapshotLine == result.line)
        }
    }

    @Test func nothingIsSentWhileTheProofIsOpenAndASecondClickAddsNothing() async {
        let held = HeldCheck()
        let r = Rig(check: held)
        r.engine.script("maintenance_run", [.event(taskDone("dns", "done"))])
        await r.model.opened()
        let t = Task { await r.model.run(.dns) }
        await waitUntil { held.isWaiting }
        await r.model.run(.dns)
        await r.model.run(.launchServices)
        #expect(r.sent.isEmpty && !r.model.canRun(.launchServices))
        held.answer(.approved)
        await t.value
        #expect(r.sent == [.maintenanceRun(task: .dns)])
    }

    @Test func oneTaskAtATimeAndLeavingKeepsIt() async {
        let r = Rig()
        r.engine.script("maintenance_run", [.hold])
        await r.model.opened()
        let t = Task { await r.model.run(.launchServices) }
        await waitUntil { r.sent.count == 1 }
        await r.model.run(.launchServices)
        await r.model.run(.dns)
        r.model.toggle("s0")
        #expect(r.model.running == .launchServices && r.model.picked.isEmpty)
        #expect(MaintenanceTask.allCases.allSatisfy { !r.model.canRun($0) })
        // The page is opened again while it runs: nothing is read over it.
        await r.model.opened()
        #expect(r.reads == 1 && r.sent.count == 1)
        r.engine.push(taskDone("launch-services", "done"))
        r.engine.finishHeld()
        await t.value
        #expect(r.model.running == nil && r.model.lastRun(.launchServices) != nil)
    }

    @Test func quittingWhileATaskRunsAsksAndWaits() async {
        let engine = ScriptedEngine()
        engine.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                                 capabilities: [maintenanceCapability]))
        engine.script("maintenance_run", [.hold])
        let app = AppModel(client: engine, preferences: Preferences(store: MemoryPreferenceStore()))
        await app.start()
        let m = app.maintenance!
        let t = Task { await m.run(.launchServices) }
        await waitUntil { engine.requests.contains { $0.type == "maintenance_run" } }
        #expect(app.quitDecision == .askToStop && app.anyBusy && app.canSwitchScreen)
        #expect(app.quitAlertText == MaintenanceText.quitTask)
        app.beginQuit()
        let ended = EndFlag()
        let stop = Task { await app.stopForQuit(); ended.set = true }
        for _ in 0..<50 { await Task.yield() }
        #expect(!ended.set, "the quit waits for the task")
        engine.push(taskDone("launch-services", "done"))
        engine.finishHeld()
        await stop.value
        #expect(ended.set)
        await t.value
        #expect(!m.isRunning)
    }

    private func deleting(_ r: Rig) async -> Task<Void, Never> {
        r.engine.script("snapshots_delete", [.hold])
        await r.confirm(["s0", "s1", "s2"])
        let t = Task { await r.model.delete() }
        await waitUntil { r.model.deleting && r.sent.count == 1 }
        return t
    }

    private func cancels(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { $0.type == "cancel" } }

    @Test func stopTwiceSendsOneCancelAndTheAnswerIsStillShown() async {
        let r = Rig()
        let t = await deleting(r)
        await r.model.cancel()
        await r.model.cancel()
        await waitUntil { !self.cancels(r.engine).isEmpty }
        #expect(cancels(r.engine).count == 1 && r.model.stopping && r.model.deleting)
        r.engine.push(deleteDone([("s1", "gone", ""), ("s2", "gone", ""), ("s0", "still_there", "")]))
        r.engine.finishHeld()
        await t.value
        #expect(r.model.report?.map(\.state) == [.gone, .gone, .stillThere] && !r.model.stopping)
        await r.model.cancel()
        #expect(cancels(r.engine).count == 1, "Stop after the answer sends nothing")
    }

    @Test func quittingDuringADeletionCancelsItOnceAndWaits() async {
        let engine = ScriptedEngine()
        engine.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                                 capabilities: [maintenanceCapability]))
        engine.script("maintenance_state", [.event(stateEvent(three))])
        engine.script("snapshots_delete", [.hold])
        let app = AppModel(client: engine, preferences: Preferences(store: MemoryPreferenceStore()),
                           ownerCheck: FakeOwnerCheck(.approved))
        await app.start()
        let m = app.maintenance!
        m.helperReady = true
        await m.opened()
        m.toggle("s0")
        m.askDelete()
        await waitUntil { m.refreshArming(); return m.armed }
        let t = Task { await m.delete() }
        await waitUntil { engine.id(of: "snapshots_delete") != nil }
        #expect(app.quitAlertText == MaintenanceText.quitSnapshots)
        app.beginQuit()
        let ended = EndFlag()
        let stop = Task { await app.stopForQuit(); ended.set = true }
        await waitUntil { !self.cancels(engine).isEmpty }
        for _ in 0..<50 { await Task.yield() }
        #expect(!ended.set && m.deleting, "the quit waits for the answer")
        engine.push(deleteDone([("s0", "gone", "")]))
        engine.finishHeld()
        await stop.value
        #expect(ended.set)
        await t.value
        // The one cancel names the deletion.
        #expect(cancels(engine) == [.cancel(target: engine.id(of: "snapshots_delete") ?? "")] && !m.isRunning)
    }

    @Test func partialKeepsTheLastRunAndIsForLaunchServicesOnly() async {
        let r = Rig()
        r.engine.script("maintenance_run", [.event(taskDone("launch-services", "partial", "some apps"))])
        await r.model.opened()
        await r.run(.launchServices)
        #expect(r.model.results[.launchServices]?.state == .partial && r.model.lastRun(.launchServices) != nil)
        let line = #"{"type":"maintenance_done","request_id":"1","task":"dns","state":"partial","message":""}"#
        #expect(throws: (any Error).self) { try EngineEvent.decode(line: Data(line.utf8)) }
    }

    @Test func aBusyHelperKeepsThePicks() async {
        let r = Rig()
        let words = "The helper is busy with another job. Nothing was deleted."
        r.engine.script("snapshots_delete", [.event(errorEvent("busy", words))])
        await r.confirm(["s0"])
        await r.model.delete()
        #expect(r.model.picked == ["s0"] && r.model.snapshotLine == words && r.reads == 1)
    }

    @Test func aQuitWhileTheProofIsOpenSendsNothing() async {
        let held = HeldCheck()
        let r = Rig(check: held)
        await r.model.opened()
        let t = Task { await r.model.run(.dns) }
        await waitUntil { held.isWaiting }
        r.model.withdraw()
        held.answer(.approved)
        await t.value
        #expect(r.sent.isEmpty && !r.model.isBusy)
    }

    @Test func spotlightOffOrUnknownCannotBePressed() async {
        for (state, words) in [("off", MaintenanceText.spotlightOff), ("unknown", MaintenanceText.spotlightUnknown)] {
            let r = Rig(spotlight: state)
            await r.model.opened()
            await r.run(.spotlight)
            #expect(!r.model.canRun(.spotlight) && r.model.spotlightReason == words)
            #expect(r.sent.isEmpty && r.owner.asked == 0 && r.model.question == nil)
            #expect(r.model.canRun(.dns))
        }
    }

    @Test func spotlightAsksOnceAndBackSendsNothing() async {
        let r = Rig()
        await r.model.opened()
        await r.model.run(.spotlight)
        #expect(r.model.question == .spotlight && r.owner.asked == 0 && r.sent.isEmpty)
        r.model.back()
        await r.model.rebuildSpotlight()
        #expect(r.sent.isEmpty && r.owner.asked == 0)
    }

    @Test func withoutAHelperOnlyLaunchServicesRuns() async {
        let r = Rig(helper: false)
        r.engine.script("maintenance_run", [.event(taskDone("launch-services", "done"))])
        await r.model.opened()
        await r.run(.dns)
        await r.run(.spotlight)
        await r.confirm(["s0"])
        #expect(!r.model.canDelete && r.model.question == nil && r.sent.isEmpty && r.owner.asked == 0)
        await r.run(.launchServices)
        #expect(r.sent == [.maintenanceRun(task: .launchServices)])
    }

    @Test func errorsOfATaskAreNeverDone() async {
        let cases: [(EngineEvent, String)] = [
            (errorEvent("no-helper", "x"), MaintenanceText.noHelper),
            (errorEvent("busy", "a maintenance task is running"), "a maintenance task is running")]
        for (event, words) in cases {
            let r = Rig()
            r.engine.script("maintenance_run", [.event(event)])
            await r.model.opened()
            await r.run(.dns)
            #expect(r.model.lines[.dns] == words && r.model.lastRun(.dns) == nil)
        }
        let old = Rig()
        old.engine.script("maintenance_run", [.event(errorEvent("maintenance-failed", "The helper is older than this Preen."))])
        await old.model.opened()
        await old.run(.dns)
        #expect(old.model.results[.dns] == MaintenanceResult(state: .failed, message: "The helper is older than this Preen."))
        // The stream ends with no answer.
        let lost = Rig()
        lost.engine.script("maintenance_run", [])
        await lost.model.opened()
        await lost.run(.dns)
        #expect(lost.model.results[.dns] == MaintenanceResult(state: .unknown, message: MaintenanceText.lost))
        #expect(lost.model.lastRun(.dns) == nil && !lost.model.isBusy)
    }

    @Test func exactlyThePickedSnapshotsOnceAfterTheProof() async {
        let r = Rig()
        r.engine.script("snapshots_delete", [.hold])
        await r.confirm(["s0", "s2"])
        #expect(r.model.question == .snapshots && !r.model.armed)
        let t = Task { await r.model.delete() }
        await waitUntil { r.sent.count == 1 }
        await r.model.delete()
        // Newest first, as shown.
        #expect(r.sent == [.snapshotsDelete(ids: ["s2", "s0"])])
        #expect(r.owner.probes == [0] && r.owner.reasons == [OwnerText.deleteSnapshots(2)])
        r.engine.push(deleteDone([("s2", "gone", "The snapshot is deleted.")]))
        r.engine.finishHeld()
        await t.value
        #expect(r.model.report?.map(\.state) == [.gone, .unknown])
        #expect(r.model.report?.map(\.date) == ["2026-12-02-235959", "2026-12-01-101010"])
        #expect(r.reads == 2 && r.model.picked.isEmpty)
    }

    @Test func aDeleteBeforeTheArmingTimeSendsNothing() async {
        let r = Rig()
        await r.model.opened()
        r.model.toggle("s0"); r.model.askDelete()
        await r.model.delete()
        #expect(r.sent.isEmpty && r.owner.asked == 0 && r.model.question == .snapshots)
    }

    @Test func eachSnapshotStateAndAMixedResult() async {
        let r = Rig()
        r.engine.script("snapshots_delete", [.event(deleteDone([("s1", "gone", ""), ("s2", "still_there", ""),
                                                                ("s0", "not_listed", "")]))])
        await r.confirm(["s0", "s1", "s2"])
        await r.model.delete()
        let rows = r.model.report!
        #expect(rows.map(\.state) == [.gone, .stillThere, .notListed])
        let words = rows.map(MaintenanceText.result)
        #expect(words == ["The snapshot is deleted.", "The snapshot is still there.", "It was not in the list any more."])
        #expect(rows.filter { $0.state != .gone }.allSatisfy { !MaintenanceText.result($0).contains("is deleted") })
        #expect(MaintenanceText.summary(gone: 1, of: 3) == "Deleted 1 of 3 snapshots.")
    }

    @Test func errorsOfADeletion() async {
        let cases: [(String, String, Bool)] = [
            ("no-helper", MaintenanceText.snapshotsNoHelper, true),
            ("busy", "a maintenance task is running", true),
            ("unknown-local-snapshot", MaintenanceText.noLongerCurrent, false),
            ("maintenance-failed", "a maintenance task is running", false)]
        for (code, words, keeps) in cases {
            let r = Rig()
            r.engine.script("snapshots_delete", [.event(errorEvent(code, "a maintenance task is running"))])
            await r.confirm(["s0"])
            await r.model.delete()
            #expect(r.model.snapshotLine == words && r.model.report == nil, "\(code)")
            #expect(r.model.picked == (keeps ? ["s0"] : []), "\(code)")
            #expect(r.reads == (keeps ? 1 : 2), "\(code)")
        }
        let lost = Rig()
        lost.engine.script("snapshots_delete", [])
        await lost.confirm(["s0"])
        await lost.model.delete()
        #expect(lost.model.snapshotLine == MaintenanceText.snapshotsLost && lost.model.report == nil)
        #expect(lost.reads == 2 && !lost.model.isBusy)
    }

    @Test func theFiftyFirstPickIsRefused() async {
        let r = Rig(dates: (0..<60).map { String(format: "2026-12-01-10%02d00", $0) })
        await r.model.opened()
        for i in 0..<51 { r.model.toggle("s\(i)") }
        #expect(r.model.picked.count == 50 && !r.model.picked.contains("s50"))
    }

    @Test func aListTooOldIsReadAgain() async {
        let r = Rig()
        await r.confirm(["s0"])
        r.clock.advance(snapshotListLife)
        await r.model.delete()
        #expect(r.sent.isEmpty && r.owner.asked == 0 && r.model.stale && r.model.picked.isEmpty)
        #expect(r.model.question == nil)
        r.model.toggle("s0")
        #expect(r.model.picked.isEmpty)
        await r.model.load()
        #expect(!r.model.stale && r.reads == 2)
    }

    @Test func aProofThatTakesTooLongSendsNothing() async {
        let held = HeldCheck()
        let r = Rig(check: held)
        await r.confirm(["s0"])
        let t = Task { await r.model.delete() }
        await waitUntil { held.isWaiting }
        r.clock.advance(snapshotListLife)
        held.answer(.approved)
        await t.value
        #expect(r.sent.isEmpty && r.model.stale && !r.model.isBusy)
    }

    @Test func onlyOneReadRunsAtATime() async {
        let r = Rig()
        r.engine.script("maintenance_state", [.hold])
        let t = Task { await r.model.load() }
        await waitUntil { r.reads == 1 }
        #expect(r.model.reading && !r.model.canRun(.spotlight))
        await r.model.load()
        #expect(r.reads == 1, "one read at a time")
        r.engine.push(stateEvent(three))
        r.engine.finishHeld()
        await t.value
        #expect(r.model.loaded && !r.model.reading)
    }

    @Test func anEmptyListAndAnUnreadableOne() async {
        let empty = Rig(dates: [])
        await empty.model.opened()
        #expect(empty.model.loaded && empty.model.snapshots.isEmpty && empty.model.note.isEmpty)
        let noted = Rig()
        noted.engine.script("maintenance_state", [.event(stateEvent([], note: MaintenanceText.unreadable))])
        await noted.model.opened()
        #expect(noted.model.note == MaintenanceText.unreadable)
        let failed = Rig()
        failed.engine.script("maintenance_state", [])
        await failed.model.opened()
        #expect(!failed.model.loaded && failed.model.note == MaintenanceText.unreadable && failed.model.spotlight == .unknown)
    }

    @Test func theDateIsShownAsItStands() {
        let en = Locale(identifier: "en_GB")
        let seen = [["2026-12-31-235959", "2026-03-29-023000", "2026-10-25-023000"].map {
            MaintenanceText.date($0, locale: en)
        }]
        #expect(seen[0][0].contains("31 December 2026") && seen[0][0].contains("23:59:59"))
        #expect(seen[0][1].contains("29 March 2026") && seen[0][1].contains("02:30:00"))
        #expect(MaintenanceText.date("soon", locale: en) == "soon")
    }

    @Test func theWordsOfTheConfirmation() {
        #expect(MaintenanceText.noUndo == "This cannot be undone. Files that are only in these snapshots are gone for good. Backups on your Time Machine disk stay.")
        #expect(MaintenanceText.everyDisk.contains("every mounted disk"))
        #expect(MaintenanceText.deleteButton(1) == "Delete 1 Snapshot" && MaintenanceText.deleteButton(3) == "Delete 3 Snapshots")
    }
}
