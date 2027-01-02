import Foundation
import Testing
@testable import PreenKit

// The updates that run by themselves: a scripted engine, made apps and a clock the test sets. No real app is touched
// and no server is asked.

private func event(_ object: [String: Any]) -> Step {
    .event(try! EngineEvent.decode(line: try! JSONSerialization.data(withJSONObject: object)))
}

private func app(_ id: String, _ state: String = "newer", new: String = "2.0", major: Bool = false) -> [String: Any] {
    var o: [String: Any] = ["id": id, "name": "Name \(id)", "path": "/Applications/\(id).app", "version": "1.0", "state": state]
    if state == "newer" { o["new_version"] = new; o["major"] = major }
    return o
}

private func list(_ apps: [[String: Any]]) -> Step {
    event(["type": "updates", "request_id": "x", "apps": apps, "cut": false])
}

private func done(_ id: String, _ state: String = "installed", _ reason: String = "") -> Step {
    event(["type": "update_done", "request_id": "x", "id": id, "state": state, "reason": reason, "version": state == "installed" ? "2.0" : "1.0"])
}

private final class Conditions: UpdateConditions, @unchecked Sendable {
    private let lock = NSLock()
    private var value: UpdateHold?
    var now: UpdateHold? { get { lock.withLock { value } } set { lock.withLock { value = newValue } } }
    func hold() async -> UpdateHold? { now }
}

@MainActor private final class Rig {
    let e = ScriptedEngine()
    let store: MemoryPreferenceStore
    let conditions = Conditions()
    let model: UpdatesModel
    let scans: ScanScheduler
    let auto: AutoUpdates
    var posted: [PostedAlert] = []

    init(_ apps: [[String: Any]], on: Bool = true, store: MemoryPreferenceStore = MemoryPreferenceStore()) {
        self.store = store
        if on {
            var s = ScanSchedules()
            s.appUpdates.frequency = .daily
            s.save(to: store)
        }
        e.script("updates_check", [list(apps)])
        let model = UpdatesModel(client: e, canInstall: true)
        self.model = model
        scans = ScanScheduler(store: store, ticker: MemoryClock())
        auto = AutoUpdates(scans: scans, updates: { model }, conditions: conditions, store: store,
                           now: { Date(timeIntervalSince1970: 1_800_000_000) })
        auto.post = { [weak self] in self?.posted.append($0) }
    }

    /// The installs that were asked for, as "id closed" or "id quit".
    var installs: [String] {
        e.requests.compactMap { if case .updateInstall(let id, _, let closed) = $0 { "\(id) \(closed ? "closed" : "quit")" } else { nil } }
    }
    var checks: Int { e.requests.filter { $0.type == "updates_check" }.count }
}

@Suite(.timeLimit(.minutes(1))) @MainActor
struct AutoUpdatesTests {
    @Test func nothingRunsBeforeTheYes() async {
        let r = Rig([app("a")], on: false)
        #expect(!r.auto.isOn)
        _ = await r.scans.runNow(.appUpdates)
        await r.auto.installReady()
        r.auto.set(true)
        #expect(r.auto.asking && !r.auto.isOn)
        r.auto.back()
        await r.auto.confirm()
        #expect(!r.auto.isOn && r.e.requests.isEmpty)

        r.auto.set(true)
        r.e.script("update_install", [done("a")])
        await r.auto.confirm()
        #expect(r.auto.isOn && r.checks == 1 && r.installs == ["a closed"])
        #expect(r.scans.lastRuns[.appUpdates] != nil && r.scans.schedules.appUpdates.frequency == .daily)
        r.auto.set(false)
        #expect(!r.auto.isOn && !r.auto.asking)
    }

    @Test func onlyAClosedAppThatIsIncludedIsUpdated() async {
        let r = Rig([app("a"), app("big", major: true), app("out"), app("same", "current"), app("busy")])
        await r.model.check()
        r.auto.leaveOut(r.model.rows.first { $0.id == "out" }!)
        r.e.scriptEach("update_install", [[done("a")], [done("busy", "unchanged", "open")]])
        #expect(await r.scans.runNow(.appUpdates))
        #expect(r.installs == ["a closed", "busy closed"])
        #expect(r.auto.history.map(\.path) == ["/Applications/a.app"] && r.auto.history[0].from == "1.0" && r.auto.history[0].to == "2.0")
        #expect(r.auto.ready.map(\.path) == ["/Applications/busy.app"])
        #expect(r.posted.count == 1 && r.posted[0].buttons == [.quitAndInstall, .later] && r.posted[0].body.contains("Name busy"))
        // Kept for the next start.
        let again = AutoUpdates(scans: ScanScheduler(store: r.store), updates: { nil }, conditions: r.conditions, store: r.store)
        #expect(again.history == r.auto.history && again.ready == r.auto.ready && again.leftOut == r.auto.leftOut && again.isOn)
        r.auto.takeIn("/Applications/out.app")
        #expect(r.auto.leftOut.isEmpty)
    }

    @Test func aVersionIsNamedOnceAndLaterIsKept() async {
        let r = Rig([app("a")])
        r.e.script("update_install", [done("a", "unchanged", "open")])
        _ = await r.scans.runNow(.appUpdates)
        r.auto.later()
        #expect(r.auto.offered.isEmpty && r.auto.ready.count == 1)
        _ = await r.scans.runNow(.appUpdates)
        #expect(r.posted.count == 1 && r.auto.offered.isEmpty && r.auto.ready.count == 1)
        r.e.script("updates_check", [list([app("a", new: "3.0")])])
        _ = await r.scans.runNow(.appUpdates)
        #expect(r.posted.count == 2 && r.auto.offered.map(\.version) == ["3.0"])
        // The app updated itself: nothing waits any more.
        r.e.script("updates_check", [list([app("a", "current")])])
        _ = await r.scans.runNow(.appUpdates)
        #expect(r.auto.ready.isEmpty && r.posted.count == 2)
    }

    @Test func itWaitsForPowerAndConnection() async {
        let r = Rig([app("a")])
        for why in [UpdateHold.offline, .metered, .battery] {
            r.conditions.now = why
            #expect(await r.scans.runNow(.appUpdates) == false)
            #expect(r.auto.hold == why && r.e.requests.isEmpty && r.scans.lastRuns[.appUpdates] == nil)
        }
        r.conditions.now = nil
        r.e.script("update_install", [done("a")])
        #expect(await r.scans.runNow(.appUpdates))
        #expect(r.auto.hold == nil && r.installs == ["a closed"])
    }

    @Test func aFailureIsTriedTheNextDayAndStandsInTheListOnce() async {
        let r = Rig([app("a"), app("b")])
        r.e.script("update_install", [done("a", "unchanged", "team")])
        r.e.scriptEach("update_install", [[done("a", "unchanged", "team")], [done("b")]])
        #expect(await r.scans.runNow(.appUpdates))
        #expect(r.installs == ["a closed", "b closed"])
        r.e.script("updates_check", [list([app("a")])])
        #expect(await r.scans.runNow(.appUpdates))
        #expect(r.installs.count == 3 && r.auto.history.map(\.state) == ["unchanged", "installed"])
        #expect(UpdatesText.entry(r.auto.history[0]).contains("another developer"))
    }

    @Test func aProxyAndARefusalOfMacOSEndTheRun() async {
        let r = Rig([app("a"), app("b")])
        r.e.script("update_install", [done("a", "unchanged", "app-management")])
        #expect(await r.scans.runNow(.appUpdates))
        #expect(r.installs == ["a closed"], "macOS would refuse the next one too")
        r.e.script("updates_check", [.event(.error(ErrorEvent(requestID: "x", code: "updates-proxy", message: "m")))])
        #expect(await r.scans.runNow(.appUpdates))
        #expect(r.installs.count == 1 && r.model.problem == UpdatesText.proxy)
    }

    @Test func quitAndInstallAsksTheAppsAndSaysWhoStayed() async {
        let r = Rig([app("a"), app("b")])
        r.e.scriptEach("update_install", [[done("a", "unchanged", "open")], [done("b", "unchanged", "open")]])
        _ = await r.scans.runNow(.appUpdates)
        #expect(r.auto.ready.count == 2 && r.posted.count == 1)
        r.e.scriptEach("update_install", [[done("a")], [done("b", "unchanged", "still-running")]])
        // The person asked, so a low battery does not hold it.
        r.conditions.now = .battery
        await r.auto.quitAndInstall()
        #expect(r.installs.suffix(2) == ["a quit", "b quit"] && r.checks == 1)
        #expect(r.auto.ready.map(\.name) == ["Name b"] && r.auto.history.map(\.name) == ["Name a"])
        #expect(r.posted.count == 2 && r.posted[1].buttons.isEmpty && r.posted[1].body.hasPrefix("Name b did not quit"))
        #expect(r.auto.note == r.posted[1].body && !r.auto.working)
    }

    @Test func whatIsReadyIsInstalledWhenTheAppEnds() async {
        let r = Rig([app("a"), app("b")])
        r.e.scriptEach("update_install", [[done("a", "unchanged", "open")], [done("b", "unchanged", "open")]])
        _ = await r.scans.runNow(.appUpdates)
        await r.auto.appEnded("/Applications/other.app", wait: .zero)
        #expect(r.installs.count == 2)
        r.e.scriptEach("update_install", [[done("a")], [done("b", "unchanged", "open")]])
        await r.auto.appEnded("/Applications/a.app", wait: .zero)
        #expect(r.installs.suffix(2) == ["a closed", "b closed"] && r.auto.ready.map(\.name) == ["Name b"])
        #expect(r.posted.count == 1)
    }

    /// After a restart of the Mac the engine knows no row, so the list is read again first.
    @Test func whatIsReadyIsInstalledAfterARestart() async {
        let first = Rig([app("a")])
        first.e.script("update_install", [done("a", "unchanged", "open")])
        _ = await first.scans.runNow(.appUpdates)
        let r = Rig([app("new-id")], store: first.store)
        r.e.script("updates_check", [list([app("a")])])
        r.e.script("update_install", [done("a")])
        #expect(r.auto.ready.count == 1)
        await r.auto.installReady()
        #expect(r.checks == 1 && r.installs == ["a closed"] && r.auto.ready.isEmpty && r.auto.history.count == 1)
        r.auto.set(false)
        await r.auto.installReady()
        #expect(r.checks == 1)
    }

    @Test func itNeverRunsBesideThePerson() async {
        let r = Rig([app("a")])
        await r.model.check()
        r.model.ask("a")
        #expect(await r.scans.runNow(.appUpdates) == false)
        #expect(r.installs.isEmpty && r.checks == 1)
    }

    @Test func theBatteryLimit() {
        #expect(SystemUpdateConditions.hold(percent: 29, onBattery: true, lowPower: false) == .battery)
        #expect(SystemUpdateConditions.hold(percent: 30, onBattery: true, lowPower: false) == nil)
        #expect(SystemUpdateConditions.hold(percent: 90, onBattery: true, lowPower: true) == .battery)
        #expect(SystemUpdateConditions.hold(percent: 5, onBattery: false, lowPower: true) == nil)
    }

    /// A value saved before the updates had a schedule keeps the person's times.
    @Test func olderSchedulesAreKept() {
        let store = MemoryPreferenceStore()
        store.set(#"{"protectionQuick":{"frequency":"weekly","hour":7,"minute":5,"weekday":3}}"#, forKey: ScanSchedules.storeKey)
        let s = ScanSchedules.load(from: store)
        #expect(s.protectionQuick == ScheduleSetting(.weekly, hour: 7, minute: 5, weekday: 3))
        #expect(s.appUpdates.frequency == .off && s.agentCheck == ScanSchedules().agentCheck)
    }
}
