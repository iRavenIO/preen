import Foundation
import Testing
@testable import PreenKit

// The owner check that stays valid for a time the person chooses; most tests use one minute. The inner check, the clock and the system state are fakes.

private final class MinuteClock: @unchecked Sendable {
    private let lock = NSLock()
    private var _time: TimeInterval
    init(_ t: TimeInterval) { _time = t }
    var time: TimeInterval {
        get { lock.withLock { _time } }
        set { lock.withLock { _time = newValue } }
    }
    func advance(_ s: TimeInterval) { time += s }
}

private let start = Date(timeIntervalSince1970: 1_800_000_000)

private func make(_ result: OwnerCheckResult = .approved, system: FixedSystemState? = nil)
    -> (OwnerLock, FakeOwnerCheck, MinuteClock) {
    let inner = FakeOwnerCheck(result)
    let clock = MinuteClock(1000)
    let m = OwnerLock(inner: inner, system: system, time: .one, now: { clock.time })
    return (m, inner, clock)
}

/// An inner check that runs `during` while its prompt is open, then answers.
private final class PromptCheck: OwnerCheck, @unchecked Sendable {
    private let lock = NSLock()
    private var _asked = 0
    let during: @Sendable () -> Void
    init(during: @escaping @Sendable () -> Void) { self.during = during }
    var asked: Int { lock.withLock { _asked } }
    func confirm(reason: String) async -> OwnerCheckResult {
        lock.withLock { _asked += 1 }
        during()
        return .approved
    }
}

private func reply(_ s: FwState) -> Step { .event(.fwState(s)) }
private func state() -> FwState { FwState(requestID: "x", enabled: true, active: true, rules: [], lists: []) }
private func blocked(_ destination: String) -> FwBlockedGroup {
    let r = NetRequest(seq: 1, at: start, host: destination, ip: "203.0.113.9", direction: "outgoing", blocked: true,
                       name: "Example", app: "com.example.App", blockedList: "malware", blockedRule: nil)
    return FwBlockedGroup(id: "com.example.App\u{1F}\(destination)", appKey: "com.example.App", appName: "Example",
                          destination: destination, countries: [], count: 1, newest: start, newestSeq: 1,
                          blockers: ["list:malware"], recent: [r])
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OwnerLockTests {
    @Test func testSecondCheckInsideMinuteAsksNothing() async {
        let (m, inner, clock) = make()
        #expect(await m.confirm(reason: "a") == .approved)
        clock.advance(59)
        #expect(await m.confirm(reason: "b") == .approved)
        #expect(inner.reasons == ["a"])
    }

    @Test func testAfterMinuteAsksAgain() async {
        let (m, inner, clock) = make()
        _ = await m.confirm(reason: "a")
        clock.advance(60)
        #expect(await m.confirm(reason: "b") == .approved)
        #expect(inner.reasons == ["a", "b"])
    }

    @Test func testReuseDoesNotExtendMinute() async {
        let (m, inner, clock) = make()
        _ = await m.confirm(reason: "a")
        clock.advance(40)
        _ = await m.confirm(reason: "b")
        clock.advance(25)
        _ = await m.confirm(reason: "c")
        #expect(inner.reasons == ["a", "c"], "65 seconds after the success, the reuse at 40 changed nothing")
    }

    @Test func testClockBackwardsAsksAgain() async {
        let (m, inner, clock) = make()
        _ = await m.confirm(reason: "a")
        clock.advance(-5)
        _ = await m.confirm(reason: "b")
        #expect(inner.reasons == ["a", "b"])
    }

    private func endsMinute(_ system: FixedSystemState) async {
        let (m, inner, _) = make(system: system)
        _ = await m.confirm(reason: "a")
        system.set(false)
        system.set(true)
        _ = await m.confirm(reason: "b")
        #expect(inner.reasons == ["a", "b"])
    }

    @Test func testSleepEndsMinute() async { await endsMinute(FixedSystemState(true)) }
    @Test func testScreensSleepEndMinute() async { await endsMinute(FixedSystemState(true)) }
    @Test func testLockEndsMinute() async { await endsMinute(FixedSystemState(true)) }

    @Test func testNotAwakeAsksEvenWithoutAChange() async {
        let system = FixedSystemState(true)
        let (m, inner, _) = make(system: system)
        _ = await m.confirm(reason: "a")
        system.set(false)
        _ = await m.confirm(reason: "b")
        #expect(inner.reasons == ["a", "b"])
    }

    @Test func testFailedCheckStartsNoMinute() async { await startsNone(.refused) }
    @Test func testCancelledCheckStartsNoMinute() async { await startsNone(.cancelled) }
    @Test func testUnavailableCheckStartsNoMinute() async { await startsNone(.unavailable) }

    private func startsNone(_ result: OwnerCheckResult) async {
        let (m, inner, _) = make(result)
        #expect(await m.confirm(reason: "a") == result)
        #expect(await m.confirm(reason: "b") == result)
        #expect(inner.reasons == ["a", "b"])
    }

    @Test func testFailureClearsAnEarlierMinute() async {
        let (m, inner, clock) = make()
        _ = await m.confirm(reason: "a")
        clock.advance(61)
        inner.result = .cancelled
        _ = await m.confirm(reason: "b")
        inner.result = .approved
        clock.advance(-30)
        _ = await m.confirm(reason: "c")
        #expect(inner.reasons == ["a", "b", "c"])
    }

    @Test func testEndClearsTheMinute() async {
        let (m, inner, _) = make()
        _ = await m.confirm(reason: "a")
        m.end()
        _ = await m.confirm(reason: "b")
        #expect(inner.reasons == ["a", "b"])
    }

    @Test func testSecondAllowInsideMinuteAsksNothing() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(state())])
        e.script("fw_change", [reply(state())])
        let (check, inner, _) = make()
        let fw = FirewallModel(client: e, ownerCheck: check)
        fw.now = { start }
        await fw.load()
        #expect(await fw.allow(blocked("one.example"), stop: 0) == .done)
        #expect(await fw.allow(blocked("two.example"), stop: 0) == .done)
        #expect(inner.reasons == [OwnerText.firewallAllowFor])
    }

    @Test func testYesDuringLockStoresNoMinute() async {
        let system = FixedSystemState(true)
        let inner = PromptCheck { system.set(false); system.set(true) }
        let m = OwnerLock(inner: inner, system: system, time: .one, now: { 1000 })
        _ = await m.confirm(reason: "a")
        _ = await m.confirm(reason: "b")
        #expect(inner.asked == 2, "the lock came during the prompt, so no minute started")
    }

    @Test func testYesWhileNotAwakeStoresNoMinute() async {
        let system = FixedSystemState(false)
        let inner = PromptCheck {}
        let m = OwnerLock(inner: inner, system: system, time: .one, now: { 1000 })
        _ = await m.confirm(reason: "a")
        system.set(true)
        _ = await m.confirm(reason: "b")
        #expect(inner.asked == 2)
    }

    @Test func testEndDuringPromptStoresNoMinute() async {
        let box = MinuteBox()
        let inner = PromptCheck { box.check?.end() }
        let m = OwnerLock(inner: inner, system: nil, time: .one, now: { 1000 })
        box.check = m
        _ = await m.confirm(reason: "a")
        _ = await m.confirm(reason: "b")
        #expect(inner.asked == 2)
    }

    @Test func aStepBackOfTheClockEndsTheMinute() async {
        // The minute reads only the monotonic clock it is given. With the default clock
        // (system uptime) two checks in a row ask once, and the injected clock decides the end.
        let inner = PromptCheck {}
        let m = OwnerLock(inner: inner, system: nil, time: .one)
        _ = await m.confirm(reason: "a")
        _ = await m.confirm(reason: "b")
        #expect(inner.asked == 1)
        let clock = MinuteClock(1000)
        let n = OwnerLock(inner: inner, system: nil, time: .one, now: { clock.time })
        _ = await n.confirm(reason: "c")
        clock.advance(-30)
        _ = await n.confirm(reason: "d")
        #expect(inner.asked == 3, "a step back never keeps the minute")
        clock.advance(59)
        _ = await n.confirm(reason: "e")
        #expect(inner.asked == 3)
        clock.advance(2)
        _ = await n.confirm(reason: "f")
        #expect(inner.asked == 4)
    }

    @Test func testModelsShareOneCheck() async {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                            modules: [HelloModule(id: "cleanup", title: "Cleanup")],
                                            capabilities: ["protect", "protect-root", firewallCapability]))
        e.script("fw_list", [reply(state())])
        e.script("fw_change", [reply(state())])
        let id = "cccccccccccccccc"
        let entry = ProtectQuarantineEntry(id: id, time: "2026-12-03T10:20:30Z", family: "Adload", path: "/Library/y/one",
                                           size: 100, root: true)
        let listed = [Step.event(.protectQuarantine(ProtectQuarantineEvent(requestID: "x", entries: [entry])))]
        e.script("protect_quarantine", [Step.event(.protectQuarantine(ProtectQuarantineEvent(requestID: "x", entries: [])))])
        e.script("protect_root_quarantine", listed)
        let dry = ProtectRestoreDoneEvent(requestID: "x", record: id, dryRun: true, done: false, reason: nil, line: "",
                                          restored: ["r"], left: [])
        e.script("protect_root_restore", [.event(.protectRestoreDone(dry))])
        let (check, inner, _) = make()
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: check)
        await app.start()
        // Every model the app builds holds the app's own check, not a default one.
        let same: (any OwnerCheck) -> Bool = { ($0 as AnyObject) === (check as AnyObject) }
        #expect(same(app.restores.ownerCheck))
        #expect(!app.modules.isEmpty)
        for m in app.modules { #expect(same(m.ownerCheck)) }
        if let memory = app.memory { #expect(same(memory.ownerCheck)) }
        if let startup = app.startup { #expect(same(startup.ownerCheck)) }
        if let overview = app.overview { #expect(same(overview.ownerCheck)) }
        let q = try! #require(app.protection).quarantine
        #expect(same(q.ownerCheck))
        q.helperReady = true
        let fw = try! #require(app.firewall)
        fw.now = { start }
        await fw.load()
        await q.load()
        #expect(await fw.allow(blocked("one.example"), stop: 0) == .done)
        await q.begin(q.entries[0])
        let real = ProtectRestoreDoneEvent(requestID: "x", record: id, dryRun: false, done: true, reason: nil, line: "",
                                           restored: ["r"], left: [])
        e.script("protect_root_restore", [.event(.protectRestoreDone(real))])
        await q.confirm()
        #expect(inner.reasons == [OwnerText.firewallAllowFor], "the restore reused the firewall's check")
        #expect(q.notice == nil)
    }
}

private final class MinuteBox: @unchecked Sendable {
    var check: OwnerLock?
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OwnerLockModelTests {
    private func model(_ result: OwnerCheckResult = .approved, system: FixedSystemState? = nil, kept: String? = nil)
        -> (OwnerLockModel, OwnerLock, FakeOwnerCheck, MinuteClock, MemoryPreferenceStore) {
        let inner = FakeOwnerCheck(result), clock = MinuteClock(1000), store = MemoryPreferenceStore()
        store.set(kept, forKey: OwnerLockModel.key)
        let check = OwnerLock(inner: inner, system: system, time: OwnerLockModel.stored(in: store), now: { clock.time })
        return (OwnerLockModel(check: check, store: store, now: { start }), check, inner, clock, store)
    }

    @Test func aKeptTimeIsReadAndAnUnknownOneIsFiveMinutes() {
        for (kept, want) in [(nil, .five), ("0", .everyTime), ("1", .one), ("60", .hour), ("600", .five), ("-1", .five),
                             ("x", .five)] as [(String?, OwnerLockTime)] {
            #expect(model(kept: kept).0.time == want, "\(kept ?? "nil")")
        }
    }

    @Test func everyTimeAsksForEachActionAndCannotBeUnlocked() async {
        let (m, check, inner, _, _) = model(kept: "0")
        #expect(await check.confirm(reason: "a") == .approved)
        #expect(await check.confirm(reason: "b") == .approved)
        #expect(inner.reasons == ["a", "b"])
        m.refresh()
        #expect(m.openUntil == nil && !m.canUnlock)
        await m.unlock()
        #expect(inner.reasons == ["a", "b"], "there is nothing to unlock")
    }

    @Test func unlockHoldsForTheChosenTime() async {
        let (m, check, inner, clock, _) = model()
        await m.unlock()
        #expect(m.openUntil == start.addingTimeInterval(300))
        clock.advance(299)
        #expect(await check.confirm(reason: "a") == .approved)
        #expect(inner.reasons == [OwnerText.unlock(.five)])
        clock.advance(1)
        m.refresh()
        #expect(m.openUntil == nil)
        _ = await check.confirm(reason: "b")
        #expect(inner.reasons == [OwnerText.unlock(.five), "b"])
    }

    @Test func lockNowAsksAgain() async {
        let (m, check, inner, _, _) = model()
        await m.unlock()
        m.lockNow()
        #expect(m.openUntil == nil)
        _ = await check.confirm(reason: "a")
        #expect(inner.reasons.last == "a")
    }

    @Test func aRefusedUnlockStaysLockedAndSaysSo() async {
        let (m, _, _, _, _) = model(.cancelled)
        await m.unlock()
        #expect(m.openUntil == nil && m.line == OwnerText.notApproved && !m.asking)
    }

    @Test func aLongerTimeAsksAlsoWhileUnlocked() async {
        let (m, _, inner, clock, store) = model()
        await m.unlock()
        clock.advance(100)
        inner.result = .refused
        await m.choose(.hour)
        #expect(m.time == .five && store.string(forKey: OwnerLockModel.key) == nil)
        #expect(m.openUntil == nil, "a refusal locks")
        #expect(m.line == OwnerText.notApproved)
        inner.result = .approved
        await m.choose(.hour)
        #expect(m.time == .hour && store.string(forKey: OwnerLockModel.key) == "60" && m.line == nil)
        #expect(m.openUntil == start.addingTimeInterval(3600))
        #expect(inner.reasons == [OwnerText.unlock(.five), OwnerText.longerLock, OwnerText.longerLock])
    }

    @Test func aShorterTimeHoldsAtOnceAndAsksNothing() async {
        let (m, check, inner, clock, store) = model()
        await m.unlock()
        clock.advance(90)
        await m.choose(.one)
        #expect(m.time == .one && m.openUntil == nil && store.string(forKey: OwnerLockModel.key) == "1")
        #expect(inner.reasons.count == 1)
        _ = await check.confirm(reason: "a")
        #expect(inner.reasons.last == "a")
    }

    @Test func aLockedScreenLocksPreen() async {
        let system = FixedSystemState(true)
        let (m, check, _, _, _) = model(system: system)
        await m.unlock()
        #expect(m.openUntil != nil)
        system.set(false)
        #expect(check.remaining() == 0)
        for _ in 0..<6000 where m.openUntil != nil { try? await Task.sleep(for: .milliseconds(10)) }
        #expect(m.openUntil == nil, "the window hears of it")
    }

    @Test func aProofOfAnActionShowsAsUnlocked() async {
        let (m, check, _, _, _) = model()
        _ = await check.confirm(reason: "a")
        for _ in 0..<6000 where m.openUntil == nil { try? await Task.sleep(for: .milliseconds(10)) }
        #expect(m.openUntil == start.addingTimeInterval(300))
    }
}
