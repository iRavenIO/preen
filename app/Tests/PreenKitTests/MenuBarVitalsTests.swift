import Foundation
import Testing
@testable import PreenKit

// The CPU, Battery, Trash and Network rows of the menu bar panel. The engine is
// a script: nothing here reads the real Mac.

@MainActor private var vitalsKeep: [AnyObject] = []

private func vitalsStats() -> MemoryStats {
    MemoryStats(installed: 16 << 30, app: 5 << 30, wired: 2 << 30, compressed: 1 << 30, cached: 3 << 30,
                free: 1 << 30, used: 9 << 30, swapUsed: 0, swapTotal: 0, pressure: "normal")
}

private func vitalsEvent(cpu: Double? = 12.5, uptime: Int64 = 86_400, battery: VitalsEvent.Battery? = nil,
                         trash: VitalsEvent.Trash? = nil, inBps: Double? = 1_200, outBps: Double? = 300) -> VitalsEvent {
    VitalsEvent(requestID: "x", disk: VitalsEvent.Disk(total: 500_000_000_000, free: 100_000_000_000, freePurgeable: 120_000_000_000),
                cpu: VitalsEvent.CPU(percent: cpu, uptimeSeconds: uptime), battery: battery, trash: trash,
                network: VitalsEvent.Network(inBps: inBps, outBps: outBps))
}

private func vitalsStep(_ v: VitalsEvent = vitalsEvent()) -> Step { .event(.vitals(v)) }

@MainActor
private func vitalsSetup(_ e: ScriptedEngine, caps: [String] = ["memory", "overview", "vitals"],
                         clock: MemoryClock = MemoryClock(), vitals: [Step]? = nil,
                         modules: [String] = ["cleanup"]) async -> (AppModel, MenuBarModel) {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: modules.map { HelloModule(id: $0, title: $0.capitalized) },
                                        capabilities: caps))
    e.script("memory", [.event(.memory(MemoryEvent(requestID: "x", snapshot: "s1", taken: "", stats: vitalsStats())))])
    e.script("vitals", vitals ?? [vitalsStep()])
    let app = AppModel(client: e, now: { clock.date }, memoryTicker: clock, preferences: Preferences(store: MemoryPreferenceStore()))
    let menu = MenuBarModel(app: app, client: e, ticker: clock, now: { clock.date })
    vitalsKeep.append(app); vitalsKeep.append(menu)
    await app.start()
    return (app, menu)
}

private func vitalsAsks(_ e: ScriptedEngine) -> [Bool] {
    e.requests.compactMap { if case .vitals(let t) = $0 { t } else { nil } }
}

private func memoryAsks(_ e: ScriptedEngine) -> Int { e.requests.filter { $0 == .memory }.count }

/// A model whose only reading is the given event, without the loop.
@MainActor
private func lines(_ v: VitalsEvent) async -> MenuBarModel {
    let e = ScriptedEngine()
    let (_, menu) = await vitalsSetup(e, vitals: [vitalsStep(v)])
    menu.panelAppeared()
    await waitUntil("the vitals") { menu.vitals != nil }
    menu.panelDisappeared()
    return menu
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MenuBarVitalsTests {
    @Test func decodesVitalsWithNulls() throws {
        let full = #"""
        {"type":"vitals","request_id":"7","memory":{"installed":0,"used":0,"app":0,"wired":0,"compressed":0,"cached":0,"free":0,"swap":0,"pressure":"normal"},"disk":{"total":10,"free":4,"free_purgeable":6},"cpu":{"percent":12.5,"uptime_seconds":86400},"battery":{"present":true,"percent":80,"charging":false,"on_battery":true,"minutes_left":190,"condition":"Normal"},"trash":{"bytes":5,"state":"ok","measured_at":"2026-12-04T09:00:00Z"},"network":{"in_bps":1200,"out_bps":300}}
        """#
        let ev = try EngineEvent.decode(line: Data(full.utf8))
        guard case .vitals(let v) = ev else { Issue.record("not vitals: \(ev)"); return }
        #expect(ev.requestID == "7" && ev.isTerminal)
        #expect(v.disk == VitalsEvent.Disk(total: 10, free: 4, freePurgeable: 6))
        #expect(v.cpu == VitalsEvent.CPU(percent: 12.5, uptimeSeconds: 86_400))
        #expect(v.battery == VitalsEvent.Battery(present: true, percent: 80, charging: false, onBattery: true,
                                                 minutesLeft: 190, condition: "Normal"))
        #expect(v.trash == VitalsEvent.Trash(bytes: 5, state: "ok", measuredAt: "2026-12-04T09:00:00Z"))
        #expect(v.network == VitalsEvent.Network(inBps: 1_200, outBps: 300))

        let nulls = #"""
        {"type":"vitals","request_id":"8","cpu":{"percent":null,"uptime_seconds":60},"battery":{"present":false,"percent":0,"charging":false,"on_battery":false,"minutes_left":null,"condition":""},"trash":null,"network":{"in_bps":null,"out_bps":null}}
        """#
        guard case .vitals(let n) = try EngineEvent.decode(line: Data(nulls.utf8)) else { Issue.record("not vitals"); return }
        #expect(n.cpu?.percent == nil && n.cpu?.uptimeSeconds == 60)
        #expect(n.battery?.present == false && n.battery?.minutesLeft == nil)
        #expect(n.trash == nil)
        #expect(n.network == VitalsEvent.Network(inBps: nil, outBps: nil))

        func text(_ r: EngineRequest) throws -> String { String(decoding: try r.encoded(id: "7"), as: UTF8.self) }
        #expect(try text(.vitals(trash: true)) == #"{"request_id":"7","trash":true,"type":"vitals"}"#)
        #expect(try text(.vitals(trash: false)) == #"{"request_id":"7","type":"vitals"}"#)
    }

    @Test func refreshAsksVitalsOnlyWithCapability() async {
        let without = ScriptedEngine()
        let (app0, menu0) = await vitalsSetup(without, caps: ["memory", "overview"])
        #expect(!app0.hasVitals)
        menu0.panelAppeared()
        await waitUntil("the reading") { menu0.memory != nil }
        menu0.panelDisappeared()
        #expect(vitalsAsks(without).isEmpty)
        #expect(menu0.cpu == nil && menu0.battery == nil && menu0.trash == nil && menu0.network == nil)

        let with = ScriptedEngine()
        let (app1, menu1) = await vitalsSetup(with)
        #expect(app1.hasVitals)
        menu1.panelAppeared()
        await waitUntil("the vitals") { menu1.vitals != nil }
        menu1.panelDisappeared()
        #expect(vitalsAsks(with) == [true])
        // The vitals request follows the memory request.
        let kinds = with.requests.map(\.type).filter { $0 == "memory" || $0 == "vitals" }
        #expect(kinds == ["memory", "vitals"])
    }

    @Test func trashAskedOnOpenThenOnceAMinute() async {
        let e = ScriptedEngine()
        let clock = MemoryClock()
        let (_, menu) = await vitalsSetup(e, clock: clock)
        menu.panelAppeared()
        await waitUntil("the first read") { vitalsAsks(e).count == 1 && clock.sleepers > 0 }
        #expect(vitalsAsks(e) == [true])
        for n in 2...30 {
            clock.advance(2)
            await waitUntil("read \(n)") { vitalsAsks(e).count == n && clock.sleepers > 0 }
        }
        // 58 seconds after the first ask: not yet.
        #expect(vitalsAsks(e).filter { $0 }.count == 1)
        clock.advance(2)
        await waitUntil("read 31") { vitalsAsks(e).count == 31 && clock.sleepers > 0 }
        #expect(vitalsAsks(e).last == true)
        #expect(vitalsAsks(e).filter { $0 }.count == 2)
        clock.advance(2)
        await waitUntil("read 32") { vitalsAsks(e).count == 32 }
        #expect(vitalsAsks(e).last == false)
        menu.panelDisappeared()
    }

    @Test func reopeningAsksTrashAgain() async {
        let e = ScriptedEngine()
        let clock = MemoryClock()
        let (_, menu) = await vitalsSetup(e, clock: clock)
        menu.panelAppeared()
        await waitUntil("the first read") { vitalsAsks(e).count == 1 && clock.sleepers > 0 }
        clock.advance(2)
        // The loop sleeps only once the read is over; a panel reopened before that reads nothing at once.
        await waitUntil("the second read") { vitalsAsks(e).count == 2 && clock.sleepers > 0 }
        #expect(vitalsAsks(e) == [true, false])
        menu.panelDisappeared()
        #expect(menu.lastTrashAsk == nil)
        menu.panelAppeared()
        await waitUntil("the read after reopening") { vitalsAsks(e).count == 3 }
        #expect(vitalsAsks(e).last == true)
        menu.panelDisappeared()
    }

    @Test func reopeningDuringAReadStillAsksTrash() async {
        let e = ScriptedEngine()
        let clock = MemoryClock()
        let answer = vitalsEvent(trash: VitalsEvent.Trash(bytes: 1_200_000_000, state: "ok"))
        let (_, menu) = await vitalsSetup(e, clock: clock, vitals: [vitalsStep(answer)])
        e.scriptEach("memory", [[.hold]])
        menu.panelAppeared()
        await waitUntil("the read in flight") { memoryAsks(e) == 1 }
        // No pause between the two: the first panel's read has not ended yet.
        menu.panelDisappeared()
        menu.panelAppeared()
        // The new loop reads at once when the old read has ended by then, and else at a later turn.
        await waitUntil("the reopened panel reads") {
            guard clock.sleepers == 1 else { return false }
            if memoryAsks(e) >= 2 { return true }
            clock.advance(2)
            return false
        }
        #expect(vitalsAsks(e) == [true], "the closed panel's read asks for nothing more")
        #expect(menu.trash?.headline == "1.20 GB")
        menu.panelDisappeared()
    }

    @Test func vitalsFailureKeepsLastReading() async {
        let e = ScriptedEngine()
        let clock = MemoryClock()
        let first = vitalsEvent(trash: VitalsEvent.Trash(bytes: 1_200_000_000, state: "ok"))
        let (_, menu) = await vitalsSetup(e, clock: clock)
        e.scriptEach("vitals", [[vitalsStep(first)],
                                [.event(.error(ErrorEvent(requestID: "x", code: "vitals-failed", message: "no")))],
                                [.fail(.engine(code: "x", message: "broken pipe"))]])
        menu.panelAppeared()
        await waitUntil("the first read") { menu.vitals != nil && clock.sleepers > 0 }
        #expect(menu.vitals == first)
        clock.advance(2)
        await waitUntil("the error read") { vitalsAsks(e).count == 2 && clock.sleepers > 0 }
        #expect(menu.vitals == first && menu.readFailure == nil)
        clock.advance(2)
        await waitUntil("the failed read") { vitalsAsks(e).count == 3 && clock.sleepers > 0 }
        #expect(menu.vitals == first && menu.readFailure == nil)
        #expect(menu.cpu?.headline == "13%" && menu.trash?.headline == "1.20 GB")
        menu.panelDisappeared()
    }

    @Test func cpuLineMeasuringThenPercent() async {
        let measuring = await lines(vitalsEvent(cpu: nil, uptime: 600))
        #expect(measuring.cpu == MenuCPULine(headline: "Measuring", detail: "Up 10 minutes"))
        let read = await lines(vitalsEvent(cpu: 12.4, uptime: 600))
        #expect(read.cpu?.headline == "12%")
        #expect(MenuBarText.cpu(99.6) == "100%")
        var none = vitalsEvent(); none.cpu = nil
        #expect(await lines(none).cpu == nil)
    }

    @Test func uptimeWords() {
        #expect(MenuBarText.uptime(0) == "Up 0 minutes")
        #expect(MenuBarText.uptime(60) == "Up 1 minute")
        #expect(MenuBarText.uptime(59 * 60) == "Up 59 minutes")
        #expect(MenuBarText.uptime(3_600) == "Up 1 hour 0 minutes")
        #expect(MenuBarText.uptime(3_600 + 60) == "Up 1 hour 1 minute")
        #expect(MenuBarText.uptime(5 * 3_600 + 12 * 60) == "Up 5 hours 12 minutes")
        #expect(MenuBarText.uptime(86_400) == "Up 1 day 0 hours")
        #expect(MenuBarText.uptime(86_400 + 3_600) == "Up 1 day 1 hour")
        #expect(MenuBarText.uptime(2 * 86_400 + 3 * 3_600 + 59) == "Up 2 days 3 hours")
    }

    @Test func batteryHiddenWithoutBattery() async {
        #expect(await lines(vitalsEvent(battery: nil)).battery == nil)
        #expect(await lines(vitalsEvent(battery: VitalsEvent.Battery(present: false, percent: 0))).battery == nil)
    }

    @Test func batteryLineChargingAndTimeLeft() async {
        let onBattery = await lines(vitalsEvent(battery: VitalsEvent.Battery(present: true, percent: 80, onBattery: true,
                                                                            minutesLeft: 190, condition: "Normal")))
        #expect(onBattery.battery == MenuBatteryLine(headline: "80%, on battery", detail: "3 h 10 min left", fraction: 0.8))
        let charging = await lines(vitalsEvent(battery: VitalsEvent.Battery(present: true, percent: 40, charging: true,
                                                                           minutesLeft: 45)))
        #expect(charging.battery == MenuBatteryLine(headline: "40%, charging", detail: "45 min until full", fraction: 0.4))
        let plugged = await lines(vitalsEvent(battery: VitalsEvent.Battery(present: true, percent: 100, minutesLeft: nil)))
        #expect(plugged.battery == MenuBatteryLine(headline: "100%", detail: nil, fraction: 1))
        #expect(MenuBarText.batteryDetail(charging: false, onBattery: true, minutesLeft: 30, condition: "") == "30 min left")
        #expect(MenuBarText.batteryDetail(charging: false, onBattery: true, minutesLeft: nil, condition: "") == nil)
        #expect(MenuBarText.batteryDetail(charging: true, onBattery: false, minutesLeft: 125, condition: "") == "2 h 5 min until full")
    }

    @Test func batteryConditionOnlyWhenNotNormal() {
        #expect(MenuBarText.batteryDetail(charging: false, onBattery: false, minutesLeft: nil, condition: "Normal") == nil)
        #expect(MenuBarText.batteryDetail(charging: false, onBattery: false, minutesLeft: nil, condition: "normal") == nil)
        #expect(MenuBarText.batteryDetail(charging: false, onBattery: false, minutesLeft: nil, condition: "Service Recommended")
                == "Battery condition: Service Recommended")
        #expect(MenuBarText.batteryDetail(charging: false, onBattery: true, minutesLeft: 70, condition: "Service Recommended")
                == "1 h 10 min left. Battery condition: Service Recommended")
        let shown = MenuBarText.batteryDetail(charging: false, onBattery: false, minutesLeft: nil, condition: "Bad\u{202E}x") ?? ""
        #expect(shown.hasPrefix("Battery condition: ") && !shown.contains("\u{202E}"))
    }

    @Test func trashLineStates() async {
        func line(_ t: VitalsEvent.Trash?) async -> MenuTrashLine? { await lines(vitalsEvent(trash: t)).trash }
        #expect(await line(nil) == nil)
        #expect(await line(VitalsEvent.Trash(bytes: 1_200_000_000, state: "ok"))
                == MenuTrashLine(headline: "1.20 GB", canReview: true))
        #expect(await line(VitalsEvent.Trash(bytes: 0, state: "ok")) == MenuTrashLine(headline: "Empty", canReview: false))
        #expect(await line(VitalsEvent.Trash(bytes: 620_000_000, state: "partial"))
                == MenuTrashLine(headline: "At least 620 MB", canReview: true))
        #expect(await line(VitalsEvent.Trash(bytes: 0, state: "no-access"))
                == MenuTrashLine(headline: "Allow Full Disk Access to see the Trash", canReview: false))
        #expect(MenuBarText.review == "Review")
    }

    @Test func networkLineMeasuringThenRates() async {
        #expect(await lines(vitalsEvent(inBps: nil, outBps: 300)).network?.headline == "Measuring")
        #expect(await lines(vitalsEvent(inBps: 1_200, outBps: nil)).network?.headline == "Measuring")
        #expect(await lines(vitalsEvent(inBps: 1_200, outBps: 300)).network?.headline
                == "1.20 KB/s down, 300 bytes/s up")
        var none = vitalsEvent(); none.network = nil
        #expect(await lines(none).network == nil)
    }

    private func liveApp(_ key: String, open: Int) -> NetLiveApp { NetLiveApp(key: key, name: key, lastAt: Date(), open: open) }

    private func netSetup(apps: [NetLiveApp]?, caps: [String]) async -> (AppModel, MenuBarModel) {
        let e = ScriptedEngine()
        if let apps { e.script("net_live", [.event(.netLive(NetLiveEvent(requestID: "x", epoch: "e1", seq: 1, apps: apps)))]) }
        let (app, menu) = await vitalsSetup(e, caps: caps)
        if apps != nil { await app.network?.refreshLive() }
        menu.panelAppeared()
        await waitUntil("the vitals") { menu.vitals != nil }
        menu.panelDisappeared()
        return (app, menu)
    }

    private static let netCaps = ["memory", "overview", "vitals", "network", "network-history"]

    @Test func networkRowCountsAppsWithAConnection() async {
        let apps = [liveApp("a", open: 1), liveApp("a", open: 2), liveApp("b", open: 1), liveApp("c", open: 0)]
        let (_, menu) = await netSetup(apps: apps, caps: Self.netCaps)
        #expect(menu.connectedApps == 2)
        #expect(menu.network?.apps == "2 apps are connected")
    }

    @Test func networkRowTextForZeroOneAndMany() {
        #expect(MenuBarText.networkApps(0) == "No app is connected")
        #expect(MenuBarText.networkApps(1) == "1 app is connected")
        #expect(MenuBarText.networkApps(2) == "2 apps are connected")
        #expect(MenuBarText.networkApps(15) == "15 apps are connected")
        #expect(MenuBarText.networkLabel("x") == "Network, x. Opens the Network screen.")
    }

    @Test func networkRowHasNoCountWhenUnknown() async {
        #expect(MenuBarText.networkApps(nil) == nil)
        let (_, menu) = await netSetup(apps: nil, caps: Self.netCaps)
        #expect(menu.connectedApps == nil)
        #expect(menu.network?.apps == nil)
        let (_, without) = await netSetup(apps: nil, caps: ["memory", "overview", "vitals"])
        #expect(without.network?.apps == nil)
    }

    @Test func networkRowOpensTheNetworkScreen() async {
        let (app, menu) = await netSetup(apps: [], caps: Self.netCaps)
        #expect(menu.network?.opensScreen == true)
        #expect(menu.network?.apps == "No app is connected")
        menu.choose(.memory)
        menu.choose(.network)
        #expect(app.selectedModuleID == AppModel.networkID)
    }

    @Test func networkRowIsPlainWithoutTheNetworkModule() async {
        let (app, menu) = await netSetup(apps: nil, caps: ["memory", "overview", "vitals"])
        #expect(menu.network != nil)
        #expect(menu.network?.opensScreen == false)
        menu.choose(.memory)
        menu.choose(.network)
        #expect(app.selectedModuleID != AppModel.networkID)
    }

    @Test func trashTargetOpensCleanup() async {
        let e = ScriptedEngine()
        let (app, menu) = await vitalsSetup(e)
        menu.choose(.memory)
        #expect(app.selectedModuleID == AppModel.memoryID)
        let before = e.requests.count
        menu.choose(.trash)
        #expect(app.selectedModuleID == "cleanup")
        #expect(e.requests.count == before, "choosing a screen sends nothing")
    }

    @Test func alertLineOpensStorageOrMemory() async {
        var low = vitalsEvent()
        low.disk = VitalsEvent.Disk(total: 500_000_000_000, free: 4_000_000_000, freePurgeable: 0)
        low.pressure = "critical"
        let e = ScriptedEngine()
        let (app, menu) = await vitalsSetup(e, vitals: [vitalsStep(low)])
        let watcher = AlertWatcher(app: app, client: e, poster: FakeAlertPoster(), store: MemoryPreferenceStore(), ticker: MemoryClock())
        vitalsKeep.append(watcher)
        menu.alerts = watcher
        await watcher.feed(low)
        await watcher.feed(low)
        #expect(menu.alertItems.map(\.target) == [.storage, .memory])
        menu.choose(.memory)
        #expect(app.selectedModuleID == AppModel.memoryID)
        menu.choose(.storage)
        #expect(app.selectedModuleID == "cleanup")
        let (withFiles, filesMenu) = await vitalsSetup(ScriptedEngine(), modules: ["cleanup", "files"])
        filesMenu.choose(.storage)
        #expect(withFiles.selectedModuleID == AppModel.filesID)
    }

    private func fwFailed() -> FwState { FwState(requestID: "f", enabled: true, active: false, error: "pf: bad rule") }
    private func fwRunning() -> FwState { FwState(requestID: "f", enabled: true, active: true, error: nil) }
    private func bigTrash(_ bytes: Int64 = 3_000_000_000) -> VitalsEvent.Trash { VitalsEvent.Trash(bytes: bytes, state: "ok") }

    @Test func firewallStoppedHasAPanelLine() async {
        let e = ScriptedEngine()
        let (app, menu) = await vitalsSetup(e)
        let poster = FakeAlertPoster()
        poster.allowAnswer = false
        let watcher = AlertWatcher(app: app, client: e, poster: poster, store: MemoryPreferenceStore(), ticker: MemoryClock())
        vitalsKeep.append(watcher)
        menu.alerts = watcher
        #expect(menu.alertItems.isEmpty && !menu.hasAlert)
        await watcher.feedFirewall(fwFailed())
        #expect(menu.alertItems == [MenuAlertLine(text: "The firewall is off: its rules could not be loaded", target: .firewall)])
        #expect(menu.hasAlert && menu.itemLabel.contains("1 alert"))
        menu.choose(.firewall)
        #expect(app.selectedModuleID == AppModel.overviewID)
        let (withFirewall, firewallMenu) = await vitalsSetup(ScriptedEngine(), caps: ["memory", "overview", "vitals", "firewall"])
        firewallMenu.choose(.firewall)
        #expect(withFirewall.selectedModuleID == AppModel.firewallID)
        // The line goes when the firewall runs again.
        await watcher.feedFirewall(fwRunning())
        #expect(menu.alertItems.isEmpty && !menu.hasAlert)
        // A switch that is off hides the line, and turned on again the condition is looked at anew.
        await watcher.feedFirewall(fwFailed())
        #expect(menu.alertItems.count == 1)
        watcher.settings.firewallStopped = false
        #expect(menu.alertItems.isEmpty && !menu.hasAlert)
    }

    @Test func trashLargeHasAPanelLine() async {
        let e = ScriptedEngine()
        let (app, menu) = await vitalsSetup(e)
        let poster = FakeAlertPoster()
        poster.allowAnswer = false
        let watcher = AlertWatcher(app: app, client: e, poster: poster, store: MemoryPreferenceStore(), ticker: MemoryClock())
        vitalsKeep.append(watcher)
        menu.alerts = watcher
        await watcher.feedTrash(bigTrash())
        #expect(menu.alertItems == [MenuAlertLine(text: "The Trash is large", target: .trash)])
        #expect(menu.hasAlert)
        menu.choose(.trash)
        #expect(app.selectedModuleID == "cleanup")
        // Under the size the line goes.
        await watcher.feedTrash(bigTrash(10))
        #expect(menu.alertItems.isEmpty)
        await watcher.feedTrash(bigTrash())
        #expect(menu.alertItems.count == 1)
        watcher.settings.trashLarge = false
        #expect(menu.alertItems.isEmpty && !menu.hasAlert)
    }

    @Test func hasAlertFollowsTheAlertLines() async {
        var low = vitalsEvent()
        low.disk = VitalsEvent.Disk(total: 500_000_000_000, free: 4_000_000_000, freePurgeable: 0)
        let e = ScriptedEngine()
        let (app, menu) = await vitalsSetup(e, vitals: [vitalsStep(low)])
        #expect(!menu.hasAlert)
        let watcher = AlertWatcher(app: app, client: e, poster: FakeAlertPoster(), store: MemoryPreferenceStore(), ticker: MemoryClock())
        vitalsKeep.append(watcher)
        menu.alerts = watcher
        #expect(!menu.hasAlert)
        await watcher.feed(low)
        #expect(menu.hasAlert == !menu.alertItems.isEmpty)
        #expect(menu.hasAlert)
        await watcher.feed(vitalsEvent())
        #expect(!menu.hasAlert)
    }

    @Test func alertLinesFollowTheWatcher() async {
        var low = vitalsEvent()
        low.disk = VitalsEvent.Disk(total: 500_000_000_000, free: 4_000_000_000, freePurgeable: 0)
        low.pressure = "critical"
        let e = ScriptedEngine()
        let (app, menu) = await vitalsSetup(e, vitals: [vitalsStep(low)])
        #expect(menu.alertLines.isEmpty, "no watcher, no line")
        let poster = FakeAlertPoster()
        let watcher = AlertWatcher(app: app, client: e, poster: poster, store: MemoryPreferenceStore(), ticker: MemoryClock())
        vitalsKeep.append(watcher)
        menu.alerts = watcher
        #expect(menu.alertLines.isEmpty)
        // The panel's own readings reach the watcher: the disk line after one, the memory line after two.
        menu.panelAppeared()
        // The line shows before the notice is posted, so wait for both.
        await waitUntil("the disk line and its notice") { menu.alertLines == ["Disk almost full"] && !poster.posted.isEmpty }
        menu.panelDisappeared()
        #expect(poster.posted.map(\.kind) == [.lowDisk])
        await watcher.feed(low)
        #expect(menu.alertLines == ["Disk almost full", "Memory under pressure"])
        // Only the memory condition holds: only its line.
        var memOnly = low
        memOnly.disk = VitalsEvent.Disk(total: 500_000_000_000, free: 100_000_000_000, freePurgeable: 0)
        await watcher.feed(memOnly)
        #expect(menu.alertLines == ["Memory under pressure"])
        // Both gone: no line.
        var calm = memOnly
        calm.pressure = "normal"
        await watcher.feed(calm)
        #expect(menu.alertLines.isEmpty)
    }

    @Test func alertLinesPutThreatsFirst() async {
        var low = vitalsEvent()
        low.disk = VitalsEvent.Disk(total: 500_000_000_000, free: 4_000_000_000, freePurgeable: 0)
        low.pressure = "critical"
        let e = ScriptedEngine()
        let (app, menu) = await vitalsSetup(e, vitals: [vitalsStep(low)])
        let watcher = AlertWatcher(app: app, client: e, poster: FakeAlertPoster(), store: MemoryPreferenceStore(),
                                   ticker: MemoryClock())
        vitalsKeep.append(watcher)
        menu.alerts = watcher
        await watcher.feed(low)
        await watcher.feed(low)
        await watcher.feedThreats(["k1"])
        #expect(menu.alertLines == ["Preen found harmful items.", "Disk almost full",
                                    "Memory under pressure"])
        // A clean run takes the threat line away and leaves the others.
        await watcher.feedThreats([])
        #expect(menu.alertLines == ["Disk almost full", "Memory under pressure"])
    }
}
