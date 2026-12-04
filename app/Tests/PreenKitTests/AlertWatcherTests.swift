import Foundation
import Testing
@testable import PreenKit

// The alert watcher: a scripted engine, a fake clock and a poster that only
// records. No real notification is posted and no real permission is asked.

/// Records what the watcher posts; answers the permission questions as told.
final class FakeAlertPoster: AlertPoster, @unchecked Sendable {
    private let lock = NSLock()
    private var _posted: [PostedAlert] = []
    private var _asks = 0
    var allowAnswer = true
    var askAnswer = true

    var posted: [PostedAlert] { lock.withLock { _posted } }
    var asks: Int { lock.withLock { _asks } }

    func allowed() async -> Bool { lock.withLock { allowAnswer } }
    func ask() async -> Bool { lock.withLock { _asks += 1; return askAnswer } }
    func post(_ alert: PostedAlert) async { lock.withLock { _posted.append(alert) } }
}

@MainActor private var watcherKeep: [AnyObject] = []

private let gb: Int64 = 1_000_000_000

private func reading(freeGB: Double = 100, pressure: String? = "normal") -> VitalsEvent {
    VitalsEvent(requestID: "x", disk: VitalsEvent.Disk(total: 500 * gb, free: Int64(freeGB * Double(gb)), freePurgeable: 0),
                pressure: pressure)
}

private func step(_ v: VitalsEvent) -> Step { .event(.vitals(v)) }

@MainActor
private func watcherSetup(_ e: ScriptedEngine, caps: [String] = ["memory", "vitals"], store: MemoryPreferenceStore = MemoryPreferenceStore(),
                          poster: FakeAlertPoster = FakeAlertPoster(), clock: MemoryClock = MemoryClock(),
                          vitals: [Step]? = nil) async -> (AlertWatcher, FakeAlertPoster) {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: caps))
    e.script("vitals", vitals ?? [step(reading())])
    // The app has its own clock, so the only sleeper on `clock` is the watcher's loop.
    let appClock = MemoryClock()
    let app = AppModel(client: e, now: { appClock.date }, memoryTicker: appClock, preferences: Preferences(store: MemoryPreferenceStore()))
    await app.start()
    let w = AlertWatcher(app: app, client: e, poster: poster, store: store, ticker: clock, now: { clock.date })
    watcherKeep.append(app); watcherKeep.append(w)
    return (w, poster)
}

private func vitalsAsks(_ e: ScriptedEngine) -> Int {
    e.requests.filter { if case .vitals = $0 { true } else { false } }.count
}

/// Lets the loop run a few turns, each time it is asleep, then stops it.
@MainActor
private func runTurns(_ w: AlertWatcher, _ clock: MemoryClock, turns: Int) async {
    for _ in 0..<turns {
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        clock.advance(30)
    }
    await waitUntil("the loop sleeps") { clock.sleepers == 1 }
    w.stop()
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct AlertWatcherTests {
    @Test func lowDiskPostsOnceAndSetsTheCondition() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        let (w, poster) = await watcherSetup(e, clock: clock, vitals: [step(reading(freeGB: 5))])
        #expect(w.conditionsOn.isEmpty)
        w.start()
        w.start() // a second call starts nothing
        await waitUntil("the first post") { poster.posted.count == 1 }
        await runTurns(w, clock, turns: 2)
        #expect(vitalsAsks(e) == 3)
        #expect(e.requests.contains(.vitals(trash: false)) && !e.requests.contains(.vitals(trash: true)))
        #expect(poster.posted.map(\.kind) == [.lowDisk])
        #expect(poster.posted.first?.target == .cleanup)
        #expect(poster.posted.first?.body == "Your startup disk has 5.0 GB free. Preen can show what takes the space.")
        #expect(w.conditionsOn == [.lowDisk])
    }

    @Test func pressureNeedsTwoCriticalReadings() async {
        let e = ScriptedEngine()
        let (w, poster) = await watcherSetup(e, vitals: [step(reading(pressure: "critical"))])
        await w.look()
        #expect(poster.posted.isEmpty && w.conditionsOn.isEmpty)
        await w.look()
        #expect(poster.posted.map(\.kind) == [.memoryPressure])
        #expect(poster.posted.first?.target == .memory)
        #expect(w.conditionsOn == [.memoryPressure])
    }

    @Test func switchedOffAlertNeverPosts() async {
        let e = ScriptedEngine()
        let (w, poster) = await watcherSetup(e, vitals: [step(reading(freeGB: 3, pressure: "critical"))])
        w.settings.lowDisk = false
        w.settings.memoryPressure = false
        for _ in 0..<4 { await w.look() }
        #expect(poster.posted.isEmpty)
        // The conditions hold whether or not their alert is on.
        #expect(w.conditionsOn == [.lowDisk, .memoryPressure])
        // Turned on again, the crossing already seen is not posted.
        w.settings.lowDisk = true
        await w.look()
        #expect(poster.posted.isEmpty)
    }

    @Test func noVitalsCapabilityAsksNothing() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        let (w, poster) = await watcherSetup(e, caps: ["memory"], clock: clock)
        w.start()
        await runTurns(w, clock, turns: 3)
        #expect(vitalsAsks(e) == 0 && poster.posted.isEmpty)
    }

    @Test func bothSwitchesOffAsksNothing() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        let (w, poster) = await watcherSetup(e, clock: clock, vitals: [step(reading(freeGB: 1))])
        w.settings.lowDisk = false
        w.settings.memoryPressure = false
        w.start()
        await runTurns(w, clock, turns: 3)
        #expect(vitalsAsks(e) == 0 && poster.posted.isEmpty)
        // One switch on again: the next turn asks.
        w.settings.memoryPressure = true
        w.start()
        await waitUntil("a reading") { vitalsAsks(e) == 1 }
        w.stop()
    }

    @Test func engineErrorPostsNothing() async {
        let e = ScriptedEngine()
        let (w, poster) = await watcherSetup(e)
        e.scriptEach("vitals", [
            [step(reading(freeGB: 4))],
            [.event(.error(ErrorEvent(code: "vitals-failed", message: "no")))],
            [.fail(.engine(code: "x", message: "y"))],
        ])
        await w.look()
        #expect(poster.posted.count == 1 && w.conditionsOn == [.lowDisk])
        await w.look()
        await w.look()
        #expect(vitalsAsks(e) == 3)
        #expect(poster.posted.count == 1 && w.conditionsOn == [.lowDisk])
    }

    @Test func stateSurvivesANewWatcher() async {
        let store = MemoryPreferenceStore()
        let e1 = ScriptedEngine()
        let (w1, p1) = await watcherSetup(e1, store: store, vitals: [step(reading(freeGB: 5))])
        await w1.look()
        #expect(p1.posted.count == 1)
        #expect(store.string(forKey: AlertWatcher.stateKey) != nil)

        let e2 = ScriptedEngine()
        let (w2, p2) = await watcherSetup(e2, store: store, vitals: [step(reading(freeGB: 5))])
        await w2.look()
        #expect(p2.posted.isEmpty)
        #expect(w2.conditionsOn == [.lowDisk])

        // A fresh store posts the same crossing: the state, not the poster, kept it quiet.
        let e3 = ScriptedEngine()
        let (w3, p3) = await watcherSetup(e3, vitals: [step(reading(freeGB: 5))])
        await w3.look()
        #expect(p3.posted.count == 1)
    }

    @Test func feedDoesNotAskTheEngine() async {
        let e = ScriptedEngine()
        let (w, poster) = await watcherSetup(e)
        await w.feed(reading(freeGB: 2))
        #expect(vitalsAsks(e) == 0)
        #expect(poster.posted.map(\.kind) == [.lowDisk])
        #expect(w.conditionsOn == [.lowDisk])
        // A reading without a disk part leaves the disk alone.
        await w.feed(VitalsEvent(requestID: "y", pressure: "normal"))
        #expect(poster.posted.count == 1)
    }

    @Test func settingsAreSaved() async {
        let store = MemoryPreferenceStore()
        let (w, _) = await watcherSetup(ScriptedEngine(), store: store)
        #expect(w.settings == AlertSettings())
        w.settings.lowDisk = false
        w.settings.diskThresholdGB = 20
        let saved = AlertSettings.load(from: store)
        #expect(saved.lowDisk == false && saved.memoryPressure && saved.diskThresholdGB == 20)
        let (w2, _) = await watcherSetup(ScriptedEngine(), store: store)
        #expect(w2.settings == w.settings)

        // The threshold is used: 15 GB free is above 10 GB but below 20 GB.
        let (w3, p3) = await watcherSetup(ScriptedEngine())
        await w3.feed(reading(freeGB: 15))
        #expect(p3.posted.isEmpty)
        w3.settings.diskThresholdGB = 20
        await w3.feed(reading(freeGB: 15))
        #expect(p3.posted.map(\.kind) == [.lowDisk])
    }

    @Test func permissionAnswerIsKept() async {
        let poster = FakeAlertPoster()
        poster.askAnswer = false
        poster.allowAnswer = true
        let (w, _) = await watcherSetup(ScriptedEngine(), poster: poster)
        #expect(w.notificationsAllowed == nil)
        await w.askPermission()
        #expect(w.notificationsAllowed == false && poster.asks == 1)
        await w.refreshPermission()
        #expect(w.notificationsAllowed == true && poster.asks == 1)
    }

    @Test func newThreatPostsOnce() async {
        let (w, poster) = await watcherSetup(ScriptedEngine())
        await w.feedThreats(["k1", "k2"])
        #expect(poster.posted.map(\.kind) == [.threatFound])
        #expect(poster.posted.first?.target == .protection)
        #expect(poster.posted.first?.body == "Preen found 2 harmful items. Open Preen to choose what to do.")
        #expect(w.conditionsOn == [.threatFound])
        // A new key on top of the seen ones posts once more, for the new one only.
        await w.feedThreats(["k1", "k2", "k3"])
        #expect(poster.posted.count == 2)
        #expect(poster.posted.last?.body == "Preen found 1 harmful item. Open Preen to choose what to do.")
    }

    @Test func sameThreatDoesNotPostAgain() async {
        let store = MemoryPreferenceStore()
        let (w, poster) = await watcherSetup(ScriptedEngine(), store: store)
        await w.feedThreats(["k1"])
        await w.feedThreats(["k1"])
        #expect(poster.posted.count == 1)
        // A clean run clears the condition; the same item found again later stays quiet.
        await w.feedThreats([])
        #expect(w.conditionsOn.isEmpty)
        await w.feedThreats(["k1"])
        #expect(poster.posted.count == 1 && w.conditionsOn == [.threatFound])
        // The seen keys are saved: a new watcher on the same store stays quiet too.
        let (w2, p2) = await watcherSetup(ScriptedEngine(), store: store)
        await w2.feedThreats(["k1"])
        #expect(p2.posted.isEmpty)
    }

    @Test func threatSwitchOffNeverPosts() async {
        let (w, poster) = await watcherSetup(ScriptedEngine())
        w.settings.threatFound = false
        await w.feedThreats(["k1"])
        #expect(poster.posted.isEmpty)
        // The condition holds whether or not its alert is on.
        #expect(w.conditionsOn == [.threatFound])
        // Turned on again, the item already seen is not posted.
        w.settings.threatFound = true
        await w.feedThreats(["k1"])
        #expect(poster.posted.isEmpty)
    }

    @Test func threatConditionSurvivesAVitalsReading() async {
        let (w, poster) = await watcherSetup(ScriptedEngine())
        await w.feedThreats(["k1"])
        await w.feed(reading(freeGB: 2))
        #expect(w.conditionsOn == [.threatFound, .lowDisk])
        #expect(poster.posted.map(\.kind) == [.threatFound, .lowDisk])
        // A reading with room to spare drops the disk, never the threat.
        await w.feed(reading(freeGB: 100))
        #expect(w.conditionsOn == [.threatFound])
        // Both vitals alerts off: the disk and memory go, the threat stays.
        await w.feed(reading(freeGB: 2))
        w.settings.lowDisk = false
        w.settings.memoryPressure = false
        #expect(w.conditionsOn == [.threatFound])
        // The disk came back above the threshold in between, so the second crossing posted; the threat did not.
        #expect(poster.posted.map(\.kind) == [.threatFound, .lowDisk, .lowDisk])
    }

    @Test func diskConditionSurvivesAThreatFeed() async {
        let (w, poster) = await watcherSetup(ScriptedEngine())
        await w.feed(reading(freeGB: 2))
        #expect(w.conditionsOn == [.lowDisk])
        await w.feedThreats(["k1"])
        #expect(w.conditionsOn == [.lowDisk, .threatFound])
        await w.feedThreats([])
        #expect(w.conditionsOn == [.lowDisk])
        #expect(poster.posted.map(\.kind) == [.lowDisk, .threatFound])
    }

    @Test func vitalsDecodesPressure() throws {
        func decode(_ s: String) throws -> VitalsEvent? {
            if case .vitals(let v) = try EngineEvent.decode(line: Data(s.utf8)) { return v }
            return nil
        }
        let with = try decode(#"{"type":"vitals","request_id":"1","memory":{"installed":1,"used":1,"pressure":"critical"}}"#)
        #expect(with?.pressure == "critical")
        #expect(try decode(#"{"type":"vitals","request_id":"2"}"#)?.pressure == nil)
        #expect(try decode(#"{"type":"vitals","request_id":"3","memory":null}"#)?.pressure == nil)
        #expect(try decode(#"{"type":"vitals","request_id":"4","memory":{"installed":1}}"#)?.pressure == nil)
        let v = reading(freeGB: 7, pressure: "warning")
        let back = try JSONDecoder().decode(VitalsEvent.self, from: try JSONEncoder().encode(v))
        #expect(back == v)
    }
}
