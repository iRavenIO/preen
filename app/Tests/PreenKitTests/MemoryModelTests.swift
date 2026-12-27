import Foundation
import Testing
@testable import PreenKit

/// A clock the test moves by hand. It is both the model's "now" and the
/// ticker behind the two-second refresh and the end of the time to force, so
/// no test waits for a real second.
final class MemoryClock: MemoryTicker, @unchecked Sendable {
    private struct Waiter { var id: Int; var deadline: Date; var c: CheckedContinuation<Void, Error> }
    private let lock = NSLock()
    private var t = Date(timeIntervalSince1970: 1_800_000_000)
    private var waiters: [Waiter] = []
    private var counter = 0

    var date: Date { lock.withLock { t } }
    /// How many tasks are waiting in sleep.
    var sleepers: Int { lock.withLock { waiters.count } }

    func sleep(_ duration: Duration) async throws {
        let seconds = Double(duration.components.seconds) + Double(duration.components.attoseconds) / 1e18
        let id: Int = lock.withLock { counter += 1; return counter }
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
                let early: Bool = lock.withLock {
                    if Task.isCancelled { return true }
                    waiters.append(Waiter(id: id, deadline: t.addingTimeInterval(seconds), c: c))
                    return false
                }
                if early { c.resume(throwing: CancellationError()) }
            }
        } onCancel: {
            let w: Waiter? = lock.withLock {
                guard let i = waiters.firstIndex(where: { $0.id == id }) else { return nil }
                return waiters.remove(at: i)
            }
            w?.c.resume(throwing: CancellationError())
        }
    }

    /// Moves the time on and wakes every sleeper whose time has come.
    func advance(_ seconds: TimeInterval) {
        let due: [Waiter] = lock.withLock {
            t = t.addingTimeInterval(seconds)
            let now = t
            let ready = waiters.filter { $0.deadline <= now }
            waiters.removeAll { $0.deadline <= now }
            return ready
        }
        for w in due { w.c.resume() }
    }
}

// MARK: Builders

func mem(_ gib: Double) -> UInt64 { UInt64(gib * 1_073_741_824) }

func memStats(pressure: String = "normal", free: Double = 0.3) -> MemoryStats {
    MemoryStats(installed: mem(16), app: mem(5.3), wired: mem(2.3), compressed: mem(1.5), cached: mem(3.8),
                free: mem(free), used: mem(9.1), swapUsed: mem(1), swapTotal: mem(2), pressure: pressure)
}

func memRow(_ id: String, _ name: String, bundle: String = "", gib: Double = 0.4, quittable: Bool = true,
            why: String = "") -> MemoryRow {
    MemoryRow(id: id, name: name, bundleID: bundle, footprint: mem(gib), share: gib / 16, quittable: quittable, whyNot: why)
}

let notesRow = memRow("/Applications/Notes.app", "Notes", bundle: "org.example.notes", gib: 0.4)
let otherRow = memRow("/Applications/Other.app", "Other", bundle: "org.example.other", gib: 0.2)
let finderRow = memRow("/System/Library/CoreServices/Finder.app", "Finder", bundle: "com.apple.finder", gib: 0.05,
                       quittable: false, why: "system")
let helperRow = memRow("/Applications/Helper.app", "Helper", bundle: "org.example.helper", gib: 0.05,
                       quittable: false, why: "unknown")

func memStep(_ snapshot: String = "snap1", rows: [MemoryRow]? = nil, stats: MemoryStats = memStats(), unread: Int = 0) -> Step {
    .event(.memory(MemoryEvent(requestID: "x", snapshot: snapshot, taken: "2026-11-14T10:00:00Z", stats: stats,
                               rows: rows ?? [notesRow, otherRow, finderRow, helperRow], unread: unread)))
}

func quitDone(_ state: String, reason: String = "", detail: String = "", name: String = "Notes",
              bundle: String = "org.example.notes", force: Bool = false,
              before: MemoryStats? = memStats(free: 0.3), after: MemoryStats? = memStats(free: 0.7)) -> Step {
    .event(.quitDone(QuitDoneEvent(requestID: "x", state: state, reason: reason, detail: detail, name: name,
                                   bundleID: bundle, force: force, before: before, after: after)))
}

func freeDone(_ state: String, reason: String = "", detail: String = "", exit: Int = 0,
              before: MemoryStats? = memStats(free: 0.3), after: MemoryStats? = memStats(free: 0.5)) -> Step {
    .event(.freeDone(FreeDoneEvent(requestID: "x", state: state, reason: reason, detail: detail, exit: exit,
                                   before: before, after: after)))
}

func engineError(_ code: String, _ message: String = "m") -> Step {
    .event(.error(ErrorEvent(requestID: "x", code: code, message: message)))
}

let memoryHello = HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                             modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: ["memory"])

@MainActor
private func screen(_ e: ScriptedEngine, clock: MemoryClock = MemoryClock(), steps: [Step]? = nil) async -> MemoryModel {
    e.script("memory", steps ?? [memStep()])
    let m = MemoryModel(client: e, now: { clock.date }, ticker: clock)
    m.screenAppeared()
    await waitUntil("the first snapshot") { m.snapshot != nil }
    return m
}

private func quitRequests(_ e: ScriptedEngine) -> [EngineRequest] {
    e.requests.filter { if case .quit = $0 { true } else { false } }
}

private func memoryRequests(_ e: ScriptedEngine) -> Int { e.requests.filter { $0 == .memory }.count }

// MARK: Requests and the sidebar

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MemoryRequestTests {
    @Test func theThreeRequestsEncodeWithTheirFields() throws {
        func text(_ r: EngineRequest) throws -> String { String(decoding: try r.encoded(id: "5"), as: UTF8.self) }
        #expect(try text(.memory) == #"{"request_id":"5","type":"memory"}"#)
        #expect(try text(.free) == #"{"request_id":"5","type":"free"}"#)
        #expect(try text(.quit(snapshot: "s1", row: "/Applications/Notes.app", force: false))
                == #"{"force":false,"request_id":"5","row":"/Applications/Notes.app","snapshot":"s1","type":"quit"}"#)
        #expect(try text(.quit(snapshot: "s1", row: "/Applications/Notes.app", force: true)).contains(#""force":true"#))
    }

    @Test func theSidebarEntryIsThereOnlyWhenTheEngineOffersMemory() async {
        let without = ScriptedEngine()
        let a = AppModel(client: without)
        await a.start()
        #expect(!a.hasMemory && a.memory == nil && a.capabilities.isEmpty)
        a.selectedModuleID = AppModel.memoryID
        #expect(!a.memorySelected)

        let with = ScriptedEngine()
        with.helloResult = .success(memoryHello)
        let b = AppModel(client: with)
        await b.start()
        #expect(b.hasMemory && b.capabilities == ["memory"])
        #expect(b.modules.map(\.id) == ["cleanup"])
        b.selectedModuleID = AppModel.memoryID
        #expect(b.memorySelected && b.selectedModule == nil)
        // Choosing the screen asks nothing of the engine by itself.
        #expect(!with.requests.contains(.memory))
    }

    @Test func aHelloWithOtherCapabilitiesDoesNotShowMemory() async {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t", capabilities: ["future"]))
        let a = AppModel(client: e)
        await a.start()
        #expect(!a.hasMemory)
    }
}

// MARK: The list and the refresh

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MemoryRefreshTests {
    @Test func theFirstReadFillsTheScreen() async {
        let e = ScriptedEngine()
        let m = await screen(e, steps: [memStep(unread: 3)])
        let s = m.snapshot
        #expect(s?.id == "snap1" && s?.rows.count == 4 && s?.unread == 3)
        #expect(s?.stats.pressure == "normal" && s?.stats.installed == mem(16))
        #expect(e.requests == [.memory])
        m.screenLeft()
    }

    @Test func theListIsReadAgainEveryTwoSeconds() async throws {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        clock.advance(1.9)
        #expect(memoryRequests(e) == 1)
        clock.advance(0.1)
        await waitUntil("the second read") { memoryRequests(e) == 2 }
        await waitUntil("the loop sleeps again") { clock.sleepers == 1 }
        clock.advance(2)
        await waitUntil("the third read") { memoryRequests(e) == 3 }
        m.screenLeft()
    }

    @Test func nothingIsReadWhileThePointerIsOverTheList() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        m.setPointerOverList(true)
        // The loop and the watch on how long the list has been paused.
        await waitUntil("both wait") { clock.sleepers == 2 }
        clock.advance(2)
        await waitUntil("the loop sleeps again") { clock.sleepers == 2 }
        clock.advance(2)
        await waitUntil("the loop sleeps once more") { clock.sleepers == 2 }
        #expect(memoryRequests(e) == 1)
        m.setPointerOverList(false)
        await waitUntil("the watch ends") { clock.sleepers == 1 }
        clock.advance(2)
        await waitUntil("the read after the pointer left") { memoryRequests(e) == 2 }
        m.screenLeft()
    }

    @Test func nothingIsReadWhileADialogIsOpenAndTheListUnderItStaysPut() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        m.askToQuit(notesRow)
        #expect(m.dialog == .quit(notesRow))
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        e.script("memory", [memStep("snap2", rows: [otherRow])])
        clock.advance(2)
        await waitUntil("the loop sleeps again") { clock.sleepers == 1 }
        #expect(memoryRequests(e) == 1)
        #expect(m.snapshot?.id == "snap1")
        m.cancelDialog()
        clock.advance(2)
        await waitUntil("the read after the dialog closed") { m.snapshot?.id == "snap2" }
        m.screenLeft()
    }

    @Test func noReadAfterTheScreenIsLeft() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        m.screenLeft()
        await waitUntil("the loop stopped") { clock.sleepers == 0 }
        clock.advance(10)
        await m.refresh()
        #expect(memoryRequests(e) == 1)
        #expect(!m.visible)
    }

    @Test func neverMoreThanOneReadIsInFlight() async {
        let e = ScriptedEngine()
        e.script("memory", [.hold])
        let m = MemoryModel(client: e, now: { Date() }, ticker: MemoryClock())
        m.screenAppeared()
        await waitUntil("the request") { memoryRequests(e) == 1 }
        #expect(m.requestInFlight)
        await m.refresh()
        await m.refresh()
        await m.fetch()
        #expect(memoryRequests(e) == 1)
        e.push(.memory(MemoryEvent(requestID: "x", snapshot: "s", rows: [notesRow])))
        e.finishHeld()
        await waitUntil("the answer") { m.snapshot?.id == "s" }
        await waitUntil("the slot is free") { !m.requestInFlight }
        m.screenLeft()
    }

    @Test func testAReadThatEndsWithNoEventShowsAFailure() async {
        let e = ScriptedEngine()
        e.script("memory", [])
        let m = MemoryModel(client: e, now: { Date() }, ticker: MemoryClock())
        m.screenAppeared()
        await waitUntil("the failure") { m.readFailure != nil }
        #expect(m.readFailure == MemoryText.unread)
        #expect(m.snapshot == nil)
        m.screenLeft()
    }

    @Test func testACancelledReadShowsNoFailure() async {
        let e = ScriptedEngine()
        e.script("memory", [.hold])
        let m = MemoryModel(client: e, now: { Date() }, ticker: MemoryClock())
        m.screenAppeared()
        await waitUntil("the read is out") { e.requests.contains(.memory) }
        m.screenLeft()
        try? await Task.sleep(for: .milliseconds(100))
        #expect(m.readFailure == nil)
    }

    @Test func testAReadWithItsEventShowsNoFailure() async {
        let e = ScriptedEngine()
        let m = await screen(e)
        #expect(m.readFailure == nil && m.snapshot?.id == "snap1")
        m.screenLeft()
    }

    @Test func aFailedReadKeepsTheLastListAndSaysWhy() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.script("memory", [engineError("memory-failed", "no access to the kernel")])
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        clock.advance(2)
        await waitUntil("the failure") { m.readFailure != nil }
        #expect(m.readFailure?.contains("no access to the kernel") == true)
        #expect(m.snapshot?.id == "snap1")
        m.screenLeft()
    }

    @Test func theEngineEndingStopsEveryRequest() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        m.engineDidExit(EngineExit(status: 1))
        #expect(m.engineGone != nil)
        await m.refresh()
        m.askToQuit(notesRow)
        await m.freeUp()
        #expect(e.requests == [.memory])
        #expect(m.dialog == nil && !m.canQuit(notesRow))
    }

    @Test func theRecordedStreamDecodesIntoTheScreen() async throws {
        let text = try recordedMemoryLines("read.out.jsonl")
        var event: MemoryEvent?
        for line in text {
            if case .memory(let m) = try EngineEvent.decode(line: Data(line.utf8)) { event = m }
        }
        let m = try #require(event)
        let e = ScriptedEngine()
        let model = await screen(e, steps: [.event(.memory(m))])
        let rows = try #require(model.snapshot?.rows)
        #expect(rows.map(\.name) == ["Notes", "Other", "Finder", "Terminal", "preen-engine", "Agent", "lone"])
        #expect(rows.filter(\.quittable).map(\.name) == ["Notes", "Other"])
        #expect(model.snapshot?.unread == 3)
        #expect(rows.filter { !$0.quittable }.map { MemoryText.whyNot($0.whyNot) } == [
            "System app", "Part of Preen", "Part of Preen",
            "Background program", "Not an app"])
        #expect(!rows.contains(where: MemoryText.isHeavy))
        model.screenLeft()
    }
}

/// The lines of a recorded stream of the engine, with the placeholders filled.
func recordedMemoryLines(_ file: String, from path: String = #filePath) throws -> [String] {
    var dir = URL(fileURLWithPath: path).deletingLastPathComponent()
    for _ in 0..<10 {
        let candidate = dir.appendingPathComponent("core/serve/testdata/memory/\(file)")
        if FileManager.default.fileExists(atPath: candidate.path) {
            let text = try String(contentsOf: candidate, encoding: .utf8)
            return text.split(separator: "\n").map {
                String($0).replacingOccurrences(of: "\"$DATE\"", with: "\"2026-11-14T10:00:00Z\"")
                    .replacingOccurrences(of: "$HOME", with: "/Users/test")
            }
        }
        dir.deleteLastPathComponent()
    }
    throw TimedOut(what: "the recorded stream \(file)")
}

// MARK: Quit

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MemoryQuitTests {
    private func ask(_ m: MemoryModel, _ row: MemoryRow, _ clock: MemoryClock) {
        m.askToQuit(row)
        clock.advance(ModuleModel.armAfter)
    }

    @Test func onlyRowsTheEngineMarksQuittableHaveAQuit() async {
        let e = ScriptedEngine()
        let m = await screen(e)
        #expect(m.canQuit(notesRow) && !m.canQuit(finderRow) && !m.canQuit(helperRow))
        m.askToQuit(finderRow)
        m.askToQuit(helperRow)
        #expect(m.dialog == nil)
        #expect(MemoryText.whyNot(helperRow.whyNot) == "Preen cannot check it")
        m.screenLeft()
    }

    @Test func theConfirmationNamesTheAppAndIsArmedAMomentLater() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        m.askToQuit(notesRow)
        #expect(MemoryText.quitTitle("Notes") == "Quit Notes?" && MemoryText.quitDetail == "It may ask you to save.")
        #expect(!m.canConfirm)
        await m.confirmDialog()
        #expect(quitRequests(e).isEmpty && m.dialog != nil)
        clock.advance(ModuleModel.armAfter)
        #expect(m.canConfirm)
        m.cancelDialog()
        #expect(m.dialog == nil && quitRequests(e).isEmpty)
        m.screenLeft()
    }

    @Test func aQuitNamesTheSnapshotOnScreenAndTheRowAndNothingElse() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.script("quit", [quitDone("quit")])
        ask(m, notesRow, clock)
        await m.confirmDialog()
        #expect(quitRequests(e) == [.quit(snapshot: "snap1", row: "/Applications/Notes.app", force: false)])
        #expect(m.outcome?.state == "quit" && m.outcome?.text == "Notes quit.")
        #expect(m.forceOffer == nil && m.availableForce == nil)
        #expect(m.activity == .idle)
        m.screenLeft()
    }

    @Test func theWaitingStateShowsWhileTheEngineWaits() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.gateQuit()
        e.script("quit", [.hold])
        ask(m, notesRow, clock)
        let task = Task { await m.confirmDialog() }
        // Held back before it is sent: the model is sending, and nothing waits for the app.
        await waitUntil("sending") { m.activity == .sending }
        #expect(quitRequests(e).isEmpty && !m.refreshAllowed)
        e.releaseQuit()
        await waitUntil("the request") { !quitRequests(e).isEmpty }
        await waitUntil("waiting") { m.activity == .quitting(name: "Notes", force: false) }
        #expect(!m.refreshAllowed)
        e.push(.quitDone(QuitDoneEvent(requestID: "x", state: "quit", name: "Notes")))
        e.finishHeld()
        await finish(task, "the quit")
        #expect(m.activity == .idle && m.outcome?.state == "quit")
        m.screenLeft()
    }

    @Test func beforeAndAfterAreTheEnginesFigures() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.script("quit", [quitDone("quit", before: memStats(free: 0.3), after: memStats(free: 0.7))])
        ask(m, notesRow, clock)
        await m.confirmDialog()
        #expect(m.outcome?.before?.free == mem(0.3) && m.outcome?.after?.free == mem(0.7))
        m.screenLeft()
    }

    @Test func everyOutcomeIsInTheEnginesWords() async {
        let cases: [(Step, String, String)] = [
            (quitDone("gone", reason: "already-gone", before: nil, after: nil), "gone",
             "Notes was no longer open, so nothing was asked."),
            (quitDone("refused", reason: "not-quittable", detail: "system", before: nil, after: nil), "refused",
             "Notes did not quit. Preen does not quit this one."),
            (quitDone("failed", reason: "not-sent", detail: "the system took no request", before: nil, after: nil), "failed",
             "Notes did not quit. macOS took no request for this app. The system took no request."),
            (quitDone("still-running", detail: "the app is still running; it may be asking to save"), "still-running",
             "Notes is still open. It may be asking to save."),
        ]
        for (step, state, text) in cases {
            let clock = MemoryClock()
            let e = ScriptedEngine()
            let m = await screen(e, clock: clock)
            e.script("quit", [step])
            ask(m, notesRow, clock)
            await m.confirmDialog()
            #expect(m.outcome?.state == state && m.outcome?.text == text, "\(state): \(m.outcome?.text ?? "")")
            m.screenLeft()
        }
    }

    @Test func aListThatWasOutOfDateIsSaidSoAndRefreshedAndNothingIsAsked() async {
        for code in ["unknown-snapshot", "unknown-row"] {
            let clock = MemoryClock()
            let e = ScriptedEngine()
            let m = await screen(e, clock: clock)
            e.script("quit", [engineError(code)])
            e.script("memory", [memStep("snap2", rows: [otherRow])])
            ask(m, notesRow, clock)
            await m.confirmDialog()
            #expect(m.notice == MemoryText.outOfDate, "\(code)")
            #expect(m.outcome == nil && m.forceOffer == nil)
            #expect(m.snapshot?.id == "snap2", "the list was refreshed after \(code)")
            #expect(quitRequests(e).count == 1)
            m.screenLeft()
        }
    }

    @Test func aRefusalBecauseTheRowChangedKeepsItsSentenceAndRefreshes() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.script("quit", [quitDone("refused", reason: "changed", detail: "process 100 started at another time",
                                   before: nil, after: nil)])
        e.script("memory", [memStep("snap2", rows: [otherRow])])
        ask(m, notesRow, clock)
        await m.confirmDialog()
        #expect(m.outcome?.text.contains(MemoryText.reasonSentences["changed"]!) == true)
        #expect(m.snapshot?.id == "snap2")
        m.screenLeft()
    }

    @Test func aQuitThatCouldNotBeAnsweredSaysSoAndOffersNoForce() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.script("quit", [.fail(.engineExited(EngineExit(status: 1)))])
        ask(m, notesRow, clock)
        await m.confirmDialog()
        #expect(m.notice?.contains("did not get an answer") == true)
        #expect(m.outcome == nil && m.forceOffer == nil && m.activity == .idle)
        m.screenLeft()
    }

    @Test func aQuitGoesOutAtOnceAndDropsTheReadThatWasInFlight() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.script("memory", [.hold])
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        clock.advance(2)
        await waitUntil("the second read") { memoryRequests(e) == 2 }
        #expect(m.requestInFlight)
        e.script("quit", [quitDone("quit")])
        e.script("memory", [memStep("snap3")])
        ask(m, notesRow, clock)
        // The read is still unanswered; the quit does not wait for it.
        await m.confirmDialog()
        #expect(quitRequests(e) == [.quit(snapshot: "snap1", row: "/Applications/Notes.app", force: false)])
        #expect(m.outcome?.state == "quit")
        #expect(m.snapshot?.id == "snap3", "the list was read again after the quit")
        // The old read answers late: its answer is ignored.
        e.push(.memory(MemoryEvent(requestID: "x", snapshot: "snap2", rows: [otherRow])))
        e.finishHeld()
        for _ in 0..<50 { await Task.yield() }
        #expect(m.snapshot?.id == "snap3")
        m.screenLeft()
    }

    @Test func theQuitNamesTheSnapshotThatWasOnScreenWhenItWasConfirmed() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.script("memory", [.hold])
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        clock.advance(2)
        await waitUntil("the second read") { memoryRequests(e) == 2 }
        e.script("quit", [quitDone("quit")])
        e.script("memory", [memStep("snap3")])
        e.gateQuit()
        ask(m, notesRow, clock)
        let task = Task { await m.confirmDialog() }
        await waitUntil("sending") { m.activity == .sending }
        // A newer list arrives from the read that was in flight while the quit is on its way.
        e.push(.memory(MemoryEvent(requestID: "x", snapshot: "snap2", rows: [otherRow])))
        for _ in 0..<50 { await Task.yield() }
        #expect(m.snapshot?.id == "snap1")
        e.releaseQuit()
        await finish(task, "the quit")
        #expect(quitRequests(e) == [.quit(snapshot: "snap1", row: "/Applications/Notes.app", force: false)])
        e.finishHeld()
        m.screenLeft()
    }

    @Test func theScreenWaitsForTheAppOnlyAfterTheRequestWasSent() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.gateQuit()
        e.script("quit", [.hold])
        ask(m, notesRow, clock)
        let task = Task { await m.confirmDialog() }
        await waitUntil("sending") { m.activity == .sending }
        #expect(quitRequests(e).isEmpty)
        e.releaseQuit()
        await waitUntil("waiting") { m.activity == .quitting(name: "Notes", force: false) }
        #expect(quitRequests(e).count == 1)
        e.push(.quitDone(QuitDoneEvent(requestID: "x", state: "quit", name: "Notes")))
        e.finishHeld()
        await finish(task, "the quit")
        m.screenLeft()
    }

    @Test func aSecondConfirmWhileTheQuitIsUnderWaySendsNothing() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.script("quit", [.hold])
        ask(m, notesRow, clock)
        let task = Task { await m.confirmDialog() }
        await waitUntil("waiting") { m.activity == .quitting(name: "Notes", force: false) }
        await m.confirmDialog()
        await m.confirmDialog()
        #expect(quitRequests(e).count == 1)
        e.push(.quitDone(QuitDoneEvent(requestID: "x", state: "quit", name: "Notes")))
        e.finishHeld()
        await finish(task, "the quit")
        m.screenLeft()
    }

    @Test func aReadThatLandsWhileADialogIsOpenIsIgnored() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.script("memory", [.hold])
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        clock.advance(2)
        await waitUntil("the second read") { memoryRequests(e) == 2 }
        m.askToQuit(notesRow)
        e.push(.memory(MemoryEvent(requestID: "x", snapshot: "snap2", rows: [otherRow])))
        e.finishHeld()
        await waitUntil("the read is over") { !m.requestInFlight }
        #expect(m.snapshot?.id == "snap1" && m.snapshot?.rows.count == 4)
        #expect(m.dialog == .quit(notesRow))
        m.screenLeft()
    }

    @Test func staleAndChangedRefusalsAreShownAndTheListIsReadAgain() async {
        for reason in ["stale", "changed"] {
            let clock = MemoryClock()
            let e = ScriptedEngine()
            let m = await screen(e, clock: clock)
            e.script("quit", [quitDone("refused", reason: reason, detail: "the list is out of date: look again",
                                       before: nil, after: nil)])
            e.script("memory", [memStep("snap2", rows: [otherRow])])
            ask(m, notesRow, clock)
            await m.confirmDialog()
            #expect(m.outcome?.text.contains(MemoryText.reasonSentences[reason]!) == true)
            #expect(m.snapshot?.id == "snap2", "\(reason)")
            m.screenLeft()
        }
        // Any other refusal does not read the list again by itself.
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.script("quit", [quitDone("refused", reason: "not-quittable", detail: "system", before: nil, after: nil)])
        e.script("memory", [memStep("snap2", rows: [otherRow])])
        e.gateQuit()
        ask(m, notesRow, clock)
        let refused = Task { await m.confirmDialog() }
        await waitUntil("the quit to be held") { m.activity == .sending }
        // With the screen left, only the refusal itself could read the list again.
        m.screenLeft()
        let before = memoryRequests(e)
        e.releaseQuit()
        await finish(refused)
        #expect(memoryRequests(e) == before)
    }

    @Test func aStaleRefusalReadsTheListEvenIfTheScreenWasLeftMeanwhile() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.script("quit", [.hold])
        ask(m, notesRow, clock)
        let task = Task { await m.confirmDialog() }
        await waitUntil("waiting") { m.activity == .quitting(name: "Notes", force: false) }
        m.screenLeft()
        e.script("memory", [memStep("snap2", rows: [otherRow])])
        e.push(.quitDone(QuitDoneEvent(requestID: "x", state: "refused", reason: "stale", detail: "the list is out of date: look again", name: "Notes")))
        e.finishHeld()
        await finish(task, "the quit")
        #expect(m.snapshot?.id == "snap2")
    }

    @Test func aRowThatIsNotOnTheListCannotBeAskedAbout() async {
        let e = ScriptedEngine()
        let m = await screen(e)
        m.askToQuit(memRow("/Applications/Gone.app", "Gone"))
        #expect(m.dialog == nil)
        m.screenLeft()
    }

    @Test func aSecondDialogDoesNotOpenOverTheFirst() async {
        let e = ScriptedEngine()
        let m = await screen(e)
        m.askToQuit(notesRow)
        m.askToQuit(otherRow)
        #expect(m.dialog == .quit(notesRow))
        #expect(!m.canQuit(otherRow))
        m.screenLeft()
    }

    @Test func leavingTheScreenClosesAnOpenDialogAndSendsNothing() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        m.askToQuit(notesRow)
        clock.advance(ModuleModel.armAfter)
        #expect(m.canConfirm)
        m.screenLeft()
        #expect(m.dialog == nil && !m.canConfirm)
        m.screenAppeared()
        await m.confirmDialog()
        #expect(quitRequests(e).isEmpty)
        m.screenLeft()
    }

    @Test func quitIsOffRightAfterAStaleAnswerWhileTheListIsReadAgain() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.script("quit", [engineError("unknown-snapshot")])
        e.script("memory", [.hold])
        ask(m, notesRow, clock)
        let task = Task { await m.confirmDialog() }
        await waitUntil("the second read") { m.activity == .rereading }
        #expect(!m.canQuit(notesRow))
        m.askToQuit(notesRow)
        #expect(m.dialog == nil)
        e.push(.memory(MemoryEvent(requestID: "x", snapshot: "snap2", rows: [notesRow])))
        e.finishHeld()
        await finish(task, "the quit")
        #expect(m.activity == .idle && m.canQuit(notesRow) && m.snapshot?.id == "snap2")
        m.screenLeft()
    }

    @Test func theListSaysItIsPausedAfterTenSecondsUnderThePointer() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        m.setPointerOverList(true)
        await waitUntil("the watch") { clock.sleepers == 2 }
        clock.advance(9)
        #expect(!m.listPausedLong)
        clock.advance(1)
        await waitUntil("the line shows") { m.listPausedLong }
        m.setPointerOverList(false)
        #expect(!m.listPausedLong)
        m.setPointerOverList(true)
        m.screenLeft()
        #expect(!m.listPausedLong && !m.pointerOverList)
    }
}

// MARK: Force Quit

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MemoryForceTests {
    /// A screen after a quit that left Other running.
    private func stayed(_ clock: MemoryClock, _ e: ScriptedEngine) async -> MemoryModel {
        let m = await screen(e, clock: clock)
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        e.script("quit", [quitDone("still-running", detail: "the app is still running; it may be asking to save",
                                   name: "Other", bundle: "org.example.other")])
        m.askToQuit(otherRow)
        clock.advance(ModuleModel.armAfter)
        await m.confirmDialog()
        // The loop and the end of the time to force are both waiting on the clock.
        await waitUntil("both waits are registered") { clock.sleepers == 2 }
        return m
    }

    @Test func forceIsNeverOfferedFirst() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        #expect(m.availableForce == nil)
        m.askToForce()
        #expect(m.dialog == nil)
        e.script("quit", [quitDone("quit")])
        m.askToQuit(notesRow)
        clock.advance(ModuleModel.armAfter)
        await m.confirmDialog()
        #expect(m.availableForce == nil)
        m.screenLeft()
    }

    @Test func forceIsOfferedForTheRowThatStayedRunning() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await stayed(clock, e)
        #expect(m.outcome?.state == "still-running")
        #expect(m.availableForce?.rowID == "/Applications/Other.app")
        m.screenLeft()
    }

    @Test func forceHasItsOwnDialogWithItsOwnWordsAndTheSameArmingDelay() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await stayed(clock, e)
        m.askToForce()
        #expect(m.dialog == .force(otherRow))
        #expect(MemoryText.forceTitle("Other") == "Force Quit Other?")
        #expect(MemoryText.forceDetail.contains("Unsaved work in it is lost"))
        #expect(MemoryText.forceDetail != MemoryText.quitDetail)
        await m.confirmDialog()
        #expect(quitRequests(e).count == 1)   // not armed yet: only the first quit went out
        clock.advance(ModuleModel.armAfter)
        e.script("quit", [quitDone("quit", name: "Other", bundle: "org.example.other", force: true)])
        await m.confirmDialog()
        #expect(quitRequests(e).last == .quit(snapshot: "snap1", row: "/Applications/Other.app", force: true))
        #expect(m.outcome?.force == true && m.outcome?.state == "quit")
        #expect(m.availableForce == nil && m.forceOffer == nil)
        m.screenLeft()
    }

    @Test func forceEndsTwoMinutesAfterTheResult() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await stayed(clock, e)
        clock.advance(119)
        #expect(m.availableForce != nil)
        clock.advance(1)
        await waitUntil("the offer ends") { m.forceOffer == nil }
        #expect(m.availableForce == nil)
        m.askToForce()
        #expect(m.dialog == nil)
        // The app is asked to quit again, and then force is offered again.
        e.script("quit", [quitDone("still-running", detail: "d", name: "Other", bundle: "org.example.other")])
        m.askToQuit(otherRow)
        clock.advance(ModuleModel.armAfter)
        await m.confirmDialog()
        #expect(m.availableForce != nil)
        m.screenLeft()
    }

    @Test func timeThatRunsOutWhileTheDialogIsOpenSendsNothing() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await stayed(clock, e)
        m.askToForce()
        clock.advance(121)
        await waitUntil("the offer ends") { m.forceOffer == nil }
        await m.confirmDialog()
        #expect(quitRequests(e).count == 1 && m.dialog == nil)
        #expect(m.notice?.contains("no longer offered") == true)
        m.screenLeft()
    }

    @Test func forceGoesAwayWhenTheAppLeavesTheList() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await stayed(clock, e)
        e.script("memory", [memStep("snap2", rows: [notesRow, finderRow])])
        await m.fetch()
        #expect(m.snapshot?.id == "snap2")
        #expect(m.availableForce == nil && m.forceOffer == nil)
        m.screenLeft()
    }

    @Test func aForceThatLeavesTheAppRunningOffersNothingMore() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await stayed(clock, e)
        m.askToForce()
        clock.advance(ModuleModel.armAfter)
        e.script("quit", [quitDone("still-running", detail: "d", name: "Other", bundle: "org.example.other", force: true)])
        await m.confirmDialog()
        #expect(m.outcome?.text.contains("after the request to force quit") == true)
        #expect(m.availableForce == nil)
        m.screenLeft()
    }

    @Test func aForceTheEngineRefusesIsShownAsTheEnginesRefusal() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await stayed(clock, e)
        m.askToForce()
        clock.advance(ModuleModel.armAfter)
        e.script("quit", [quitDone("refused", reason: "force-not-allowed",
                                   detail: "ask the app to quit normally first, and force only if it stays running",
                                   name: "Other", bundle: "org.example.other", force: true, before: nil, after: nil)])
        await m.confirmDialog()
        #expect(m.outcome?.state == "refused" && m.outcome?.text.contains(MemoryText.reasonSentences["force-not-allowed"]!) == true
                && m.outcome?.text.contains("force-not-allowed") == false)
        #expect(m.availableForce == nil)
        m.screenLeft()
    }

    @Test func noForceForSeveralAppsAtOnce() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await stayed(clock, e)
        // A second app that stays running replaces the offer: one at a time.
        e.script("quit", [quitDone("still-running", detail: "d")])
        m.askToQuit(notesRow)
        clock.advance(ModuleModel.armAfter)
        await m.confirmDialog()
        #expect(m.availableForce?.rowID == "/Applications/Notes.app")
        m.askToForce()
        #expect(m.dialog == .force(notesRow))
        m.screenLeft()
    }
}

// MARK: Free up

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MemoryFreeTests {
    @Test func needingAnAdministratorIsAStatementNotAnError() async {
        let e = ScriptedEngine()
        let m = await screen(e)
        e.script("free", [freeDone("refused", reason: "needs-root", detail: "emptying the file cache needs the engine to run as root",
                                   exit: -1, before: nil, after: nil)])
        await m.freeUp()
        #expect(e.requests.contains(.free))
        #expect(m.freeOutcome?.kind == .needsAdmin)
        #expect(m.freeOutcome?.text.contains("needs an administrator") == true)
        #expect(m.notice == nil && m.readFailure == nil)
        #expect(m.activity == .idle)
        m.screenLeft()
    }

    @Test func aDoneFreeShowsBeforeAndAfterAndSaysItIsTemporary() async {
        let e = ScriptedEngine()
        let m = await screen(e)
        e.script("free", [freeDone("done")])
        await m.freeUp()
        let o = m.freeOutcome
        #expect(o?.kind == .done && o?.text == "The file cache was emptied.")
        #expect(o?.before?.free == mem(0.3) && o?.after?.free == mem(0.5))
        #expect(MemoryText.temporary == "This is temporary: macOS fills the cache again as you work.")
        m.screenLeft()
    }

    @Test func aDoneFreeWithoutFiguresSaysTheyCouldNotBeRead() async {
        let e = ScriptedEngine()
        let m = await screen(e)
        e.script("free", [freeDone("done", before: nil, after: nil)])
        await m.freeUp()
        #expect(m.freeOutcome?.text == "The file cache was emptied. The memory figures before and after could not be read.")
        m.screenLeft()
    }

    @Test func aFreeThatFailedSaysWhy() async {
        let e = ScriptedEngine()
        let m = await screen(e)
        e.script("free", [freeDone("failed", reason: "exit-status", detail: "purge ended with status 1", exit: 1,
                                   before: nil, after: nil)])
        await m.freeUp()
        #expect(m.freeOutcome?.kind == .notEmptied)
        #expect(m.freeOutcome?.text == "The file cache was not emptied. The tool ended with an error. Purge ended with status 1.")
        m.screenLeft()
    }

    @Test func aFreeCannotBeSentWhileADialogIsOpen() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        m.askToQuit(notesRow)
        await m.freeUp()
        #expect(!e.requests.contains(.free))
        m.screenLeft()
    }

    @Test func aFreeCannotBeSentWhileAQuitWaits() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await screen(e, clock: clock)
        e.script("quit", [.hold])
        m.askToQuit(notesRow)
        clock.advance(ModuleModel.armAfter)
        let task = Task { await m.confirmDialog() }
        await waitUntil("waiting") { m.activity == .quitting(name: "Notes", force: false) }
        await m.freeUp()
        #expect(!e.requests.contains(.free))
        e.push(.quitDone(QuitDoneEvent(requestID: "x", state: "quit", name: "Notes")))
        e.finishHeld()
        await finish(task, "the quit")
        m.screenLeft()
    }

    @Test func twoQuickClicksOnFreeUpSendOneRequest() async {
        let e = ScriptedEngine()
        let m = await screen(e)
        e.gateFree()
        e.script("free", [.hold])
        let first = Task { await m.freeUp() }
        await waitUntil("the free is being sent") { m.activity == .sending }
        // The second click comes before the first request has reached the engine.
        await m.freeUp()
        #expect(!e.requests.contains(.free))
        e.releaseFree()
        await waitUntil("the free is under way") { m.activity == .freeing }
        await m.freeUp()
        #expect(e.requests.filter { $0 == .free }.count == 1)
        e.push(.freeDone(FreeDoneEvent(requestID: "x", state: "done", exit: 0)))
        e.finishHeld()
        await finish(first, "the free")
        #expect(m.activity == .idle && m.freeOutcome?.kind == .done)
        m.screenLeft()
    }

    @Test func theAdministratorTextDoesNotPromiseAHelper() {
        for t in [MemoryText.needsAdmin, MemoryText.freeHelp] {
            #expect(t.contains("needs an administrator") && !t.contains("sudo preen"))
            #expect(!t.lowercased().contains("helper") && !t.contains("will"))
        }
    }
}

// MARK: The words

@Suite struct MemoryTextTests {
    @Test func theBarHasNoPartWithoutAName() {
        func stats(free: UInt64) -> MemoryStats {
            MemoryStats(installed: 16 << 30, app: 5 << 30, wired: 2 << 30, compressed: 1 << 30, cached: 4 << 30, free: free)
        }
        // Little is free: the rest has its own name.
        #expect(MemoryText.other(stats(free: 500 << 20)) == (4 << 30) - (500 << 20))
        #expect(MemoryText.freeBytes(stats(free: 500 << 20)) == 500 << 20)
        // From 1000 MB on the figure of "Free" holds the rest, and the bar draws the same.
        #expect(MemoryText.other(stats(free: 2 << 30)) == nil && MemoryText.freeBytes(stats(free: 2 << 30)) == 4 << 30)
        #expect(MemoryText.other(MemoryStats(installed: 1 << 30, app: 1 << 30)) == nil)
    }

    @Test func sizesAreBinaryLikeTheCommandLine() {
        #expect(MemoryText.size(17_179_869_184) == "16.0 GB")
        #expect(MemoryText.size(344_064_000) == "328 MB")
        #expect(MemoryText.size(512) == "512 B")
        // From 1000 of a unit on the next one: never "1001.4 MB", nor "1000 MB" by rounding.
        #expect(MemoryText.size(1_050_044_006) == "1.0 GB" && MemoryText.size((999 << 20) + (700 << 10)) == "1.0 GB")
        #expect(MemoryText.size(999 << 20) == "999 MB")
        // "Free" follows from the figures shown, so that they add up to the total; far from the reading it is the reading.
        func stats(free: UInt64) -> MemoryStats {
            let g = Double(1 << 30)
            return MemoryStats(installed: UInt64(14.94 * g), app: UInt64(5.45 * g + 9), wired: UInt64(2.25 * g + 9),
                               compressed: UInt64(1.45 * g + 9), cached: UInt64(4.15 * g + 9), free: free, used: 0, swapUsed: 0,
                               swapTotal: 0, pressure: "normal")
        }
        #expect(MemoryText.free(stats(free: UInt64(1.64 * Double(1 << 30)))) == "1.4 GB")
        #expect(MemoryText.free(stats(free: 5 << 30)) == "5.0 GB" && MemoryText.free(stats(free: 922 << 20)) == "922 MB")
        #expect(MemoryText.size(512_020_685, of: 2_040_109_466) == "0.5 GB of 1.9 GB")
        #expect(MemoryText.size(0, of: 0) == "0 B of 0 B" && MemoryText.size(0, of: 2 << 30) == "0 B of 2.0 GB")
        #expect(MemoryText.share(0.0244140625) == "2.4%")
    }

    @Test func pressureIsInWords() {
        #expect(MemoryText.pressure("normal") == "Normal")
        #expect(MemoryText.pressure("warning") == "Warning")
        #expect(MemoryText.pressure("critical") == "Critical")
    }

    @Test func aRowAboveAFifthIsHeavyAndOneAtAFifthIsNot() {
        #expect(MemoryText.isHeavy(MemoryRow(id: "a", share: 0.21)))
        #expect(!MemoryText.isHeavy(MemoryRow(id: "a", share: 0.2)))
        #expect(!MemoryText.isHeavy(MemoryRow(id: "a", share: 0.05)))
    }

    @Test func theUnreadCountIsWordedAsTheCommandLineWordsIt() {
        #expect(MemoryText.unread(1) == "1 process could not be read, so it is not listed.")
        #expect(MemoryText.unread(3) == "3 processes could not be read, so they are not listed.")
    }

    @Test func theNoteSaysHowTheTwoFiguresAreWorkedOut() {
        #expect(MemoryText.formulas.contains("app memory plus system memory plus compressed memory"))
        #expect(MemoryText.formulas.contains("Cached files are kept"))
    }

    @Test func aForceHasItsOwnWaitingLine() {
        #expect(MemoryText.waitingDetail(force: false) == "It may be asking to save. Preen waits up to ten seconds.")
        let f = MemoryText.waitingDetail(force: true)
        #expect(f == "The app is being forced to end. This takes a few seconds.")
        #expect(!f.contains("save") && !f.contains("ten"))
    }

    @Test func aStillRunningOutcomeSaysItOnce() {
        let q = QuitDoneEvent(requestID: "x", state: "still-running", detail: "the app is still running; it may be asking to save")
        let t = MemoryText.quitOutcome(q, label: "Notes")
        #expect(t == "Notes is still open. It may be asking to save.")
        #expect(t.components(separatedBy: "still").count == 2)
        let bare = QuitDoneEvent(requestID: "x", state: "still-running", detail: "the app is still running")
        #expect(MemoryText.quitOutcome(bare, label: "Notes") == "Notes is still open.")
        let other = QuitDoneEvent(requestID: "x", state: "still-running", detail: "it is busy")
        #expect(MemoryText.quitOutcome(other, label: "Notes") == "Notes is still open. It is busy.")
    }

    @Test func theWordsForRowsWithoutAQuit() {
        #expect(MemoryText.whyNot("not-an-app") == "Not an app")
        #expect(MemoryText.whyNot("background") == "Background program")
        #expect(MemoryText.whyNot("system") == "System app")
        #expect(MemoryText.whyNot("preen") == "Part of Preen")
        #expect(MemoryText.whyNot("other-user") == "Belongs to another user")
        #expect(MemoryText.whyNot("unknown") == "Preen cannot check it")
        #expect(MemoryText.whyNot("") == "Preen cannot check it")
    }
}

// MARK: The client against a stand-in engine

@Suite(.timeLimit(.minutes(2))) struct MemoryClientTests {
    @Test func theClientSendsTheThreeRequestsAndReadsTheirAnswers() async throws {
        let arms = FakeEngine.helloOK + "\n" + #"""
        memory) printf '{"type":"memory","request_id":"%s","snapshot":"s1","taken":"2026-11-14T10:00:00Z","stats":{"installed":100,"pressure":"critical"},"rows":[{"id":"/Applications/A.app","name":"A","footprint":5,"share":0.05,"quittable":true}],"unread":2}\n' "$id";;
        quit) printf '%s\n' "$line" > "$0.quit"; printf '{"type":"quit_done","request_id":"%s","state":"still-running","name":"A","force":false}\n' "$id";;
        free) printf '{"type":"free_done","request_id":"%s","state":"refused","reason":"needs-root","exit":-1}\n' "$id";;
        """#
        let fake = try FakeEngine(arms: arms)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        let m = try await collect(try await client.memory())
        guard case .memory(let snap)? = m.last else { Issue.record("no memory event: \(m)"); return }
        #expect(snap.snapshot == "s1" && snap.stats.pressure == "critical" && snap.unread == 2 && snap.rows.first?.quittable == true)
        let q = try await collect(try await client.quit(snapshot: "s1", row: "/Applications/A.app", force: false))
        guard case .quitDone(let done)? = q.last else { Issue.record("no quit_done: \(q)"); return }
        #expect(done.state == "still-running" && !done.force)
        let f = try await collect(try await client.free())
        guard case .freeDone(let free)? = f.last else { Issue.record("no free_done: \(f)"); return }
        #expect(free.reason == "needs-root" && free.exit == -1)
        let sent = try String(contentsOf: URL(fileURLWithPath: fake.script.path + ".quit"), encoding: .utf8)
        #expect(sent.contains(#""snapshot":"s1""#) && sent.contains(#""row":"/Applications/A.app""#) && sent.contains(#""force":false"#))
        #expect(!sent.contains("pid"))
        try await stop(client)
    }

    @Test func theRequestsAreRefusedBeforeHello() async throws {
        let fake = try FakeEngine(arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client()
        await #expect(throws: EngineError.helloRequired) { try await client.memory() }
        await #expect(throws: EngineError.helloRequired) { try await client.quit(snapshot: "s", row: "r", force: false) }
        await #expect(throws: EngineError.helloRequired) { try await client.free() }
    }
}
