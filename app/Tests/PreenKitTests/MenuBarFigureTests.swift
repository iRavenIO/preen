import Foundation
import Testing
@testable import PreenKit

@MainActor private var figureKeep: [AnyObject] = []

@MainActor
struct MenuBarFigureTests {
    @Test func figureIsNilWhenNothingIsChosen() {
        #expect(MenuBarText.figure(.none, memoryUsedFraction: 0.5, diskFree: 38_000_000_000) == nil)
    }

    @Test func memoryFigureIsAWholePercent() {
        #expect(MenuBarText.figure(.memory, memoryUsedFraction: 0.624, diskFree: nil) == "62%")
        #expect(MenuBarText.figure(.memory, memoryUsedFraction: 1.4, diskFree: nil) == "100%")
        #expect(MenuBarText.figure(.memory, memoryUsedFraction: -1, diskFree: nil) == "0%")
    }

    @Test func diskFigureHasNoDecimals() {
        #expect(MenuBarText.figure(.disk, memoryUsedFraction: nil, diskFree: 38_000_000_000) == "38 GB")
        #expect(MenuBarText.figure(.disk, memoryUsedFraction: nil, diskFree: 38_400_000_000) == "38 GB")
        #expect(MenuBarText.figure(.disk, memoryUsedFraction: nil, diskFree: 5_600_000_000) == "6 GB")
    }

    @Test func figureIsNilWithoutAReading() {
        #expect(MenuBarText.figure(.memory, memoryUsedFraction: nil, diskFree: 1) == nil)
        #expect(MenuBarText.figure(.disk, memoryUsedFraction: 0.5, diskFree: nil) == nil)
    }

    @Test func unknownStoredFigureReadsAsNone() {
        let store = MemoryPreferenceStore()
        #expect(Preferences(store: store).menuBarFigure == .none)
        store.set("bogus", forKey: MenuBarFigure.key)
        #expect(Preferences(store: store).menuBarFigure == .none)
        let p = Preferences(store: store)
        p.menuBarFigure = .disk
        #expect(store.string(forKey: MenuBarFigure.key) == "disk")
        #expect(Preferences(store: store).menuBarFigure == .disk)
    }

    @Test func modelFigureFollowsTheSetting() async {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                            modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: ["memory"]))
        let stats = MemoryStats(installed: 16_000_000_000, app: 0, wired: 0, compressed: 0, cached: 0, free: 0,
                                used: 8_000_000_000, swapUsed: 0, swapTotal: 0, pressure: "normal")
        e.script("memory", [.event(.memory(MemoryEvent(requestID: "x", snapshot: "s", taken: "", stats: stats, rows: [], unread: 0)))])
        let clock = MemoryClock()
        let prefs = Preferences(store: MemoryPreferenceStore())
        let app = AppModel(client: e, now: { clock.date }, memoryTicker: clock, preferences: prefs)
        let menu = MenuBarModel(app: app, client: e, ticker: clock, now: { clock.date })
        figureKeep.append(app); figureKeep.append(menu)
        await app.start()
        #expect(menu.figureText == nil)
        prefs.menuBarFigure = .memory
        #expect(menu.figureText == nil, "no reading yet")
        menu.panelAppeared()
        await menu.refresh()
        menu.panelDisappeared()
        #expect(menu.figureText == "50%")
        prefs.menuBarFigure = .none
        #expect(menu.figureText == nil)
    }

    @Test func accessibilityLabelCountsAlerts() {
        #expect(MenuBarText.itemLabel(alerts: 0) == "Preen")
        #expect(MenuBarText.itemLabel(alerts: 1) == "Preen, 1 alert")
        #expect(MenuBarText.itemLabel(alerts: 2) == "Preen, 2 alerts")
    }

    @Test func itemLabelNamesTheFigure() {
        #expect(MenuBarText.itemLabel(alerts: 0, figure: .memory, figureText: "62%") == "Preen, memory used 62%")
        #expect(MenuBarText.itemLabel(alerts: 0, figure: .disk, figureText: "38 GB") == "Preen, 38 GB free")
        #expect(MenuBarText.itemLabel(alerts: 0, figure: .network, figureText: "\u{2193} 1.20 MB/s") == "Preen, download 1.20 MB/s")
        #expect(MenuBarText.itemLabel(alerts: 1, figure: .memory, figureText: "62%") == "Preen, memory used 62%, 1 alert")
        #expect(MenuBarText.itemLabel(alerts: 3, figure: .disk, figureText: "38 GB") == "Preen, 38 GB free, 3 alerts")
        #expect(MenuBarText.itemLabel(alerts: 0, figure: .memory, figureText: nil) == "Preen")
    }

    @Test func itemLabelSaysStoppedAndNothingElse() {
        #expect(MenuBarText.itemLabel(alerts: 2, figure: .memory, figureText: "62%", stopped: true) == "Preen, stopped")
        #expect(MenuBarText.itemLabel(alerts: 0, stopped: true) == "Preen, stopped")
    }

    @Test func networkFigureShowsTheDownloadRate() {
        #expect(MenuBarText.figure(.network, memoryUsedFraction: nil, diskFree: nil, downloadBps: 1_200_000) == "\u{2193} 1.20 MB/s")
        #expect(MenuBarText.figure(.network, memoryUsedFraction: nil, diskFree: nil, downloadBps: nil) == nil)
    }
}

// Readings for the figure with the panel closed, and while the Mac sleeps.

@MainActor
private func closedSetup(_ e: ScriptedEngine, figure: MenuBarFigure, system: FixedSystemState, clock: MemoryClock,
                         caps: [String] = ["memory", "vitals"]) async -> (AppModel, MenuBarModel) {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: caps))
    e.script("vitals", [.event(.vitals(VitalsEvent(requestID: "x", disk: VitalsEvent.Disk(total: 500, free: 100, freePurgeable: 0))))])
    let prefs = Preferences(store: MemoryPreferenceStore())
    prefs.menuBarFigure = figure
    let appClock = MemoryClock()
    let app = AppModel(client: e, now: { appClock.date }, memoryTicker: appClock, preferences: prefs)
    let menu = MenuBarModel(app: app, client: e, ticker: clock, now: { clock.date }, system: system)
    figureKeep.append(app); figureKeep.append(menu)
    await app.start()
    return (app, menu)
}

private func vitalsCount(_ e: ScriptedEngine) -> Int {
    e.requests.filter { if case .vitals = $0 { true } else { false } }.count
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MenuBarClosedReadingTests {
    @Test func noReadingWhileAsleepOrLocked() async {
        let e = ScriptedEngine(), clock = MemoryClock(), sys = FixedSystemState(false)
        let (_, menu) = await closedSetup(e, figure: .disk, system: sys, clock: clock)
        await menu.readClosed()
        menu.panelAppeared()
        await menu.refresh()
        menu.panelDisappeared()
        #expect(vitalsCount(e) == 0)
        #expect(e.requests.filter { $0 == .memory }.isEmpty)
    }

    @Test func oneReadingOnWake() async {
        let e = ScriptedEngine(), clock = MemoryClock(), sys = FixedSystemState(false)
        _ = await closedSetup(e, figure: .disk, system: sys, clock: clock)
        sys.set(true)
        await waitUntil("the wake reading") { vitalsCount(e) == 1 }
        sys.set(true)
        for _ in 0..<50 { await Task.yield() }
        #expect(vitalsCount(e) == 1)
    }

    @Test func closedPanelReadsForTheFigureEveryThirtySeconds() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        let (_, menu) = await closedSetup(e, figure: .disk, system: FixedSystemState(), clock: clock)
        menu.start()
        menu.start()
        await waitUntil("the first reading") { vitalsCount(e) == 1 }
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        clock.advance(29)
        #expect(vitalsCount(e) == 1)
        clock.advance(1)
        await waitUntil("the second reading") { vitalsCount(e) == 2 }
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        menu.stop()
        #expect(e.requests.contains(.vitals(trash: false)) && !e.requests.contains(.vitals(trash: true)))
        #expect(menu.figureText != nil)
    }

    @Test func closedPanelWithoutAFigureReadsNothing() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        let (_, menu) = await closedSetup(e, figure: .none, system: FixedSystemState(), clock: clock)
        menu.start()
        await waitUntil("the loop sleeps") { clock.sleepers == 1 }
        clock.advance(30)
        await waitUntil("the loop sleeps again") { clock.sleepers == 1 }
        menu.stop()
        #expect(vitalsCount(e) == 0)
    }

    @Test func openPanelRefreshesTheLiveNetworkReading() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("net_live", [.event(.netLive(NetLiveEvent(requestID: "x", epoch: "e1", seq: 1, apps: [])))])
        e.script("memory", [.event(.memory(MemoryEvent(requestID: "x", snapshot: "s", taken: "",
            stats: MemoryStats(installed: 1, app: 0, wired: 0, compressed: 0, cached: 0, free: 0, used: 0, swapUsed: 0, swapTotal: 0, pressure: "normal"),
            rows: [], unread: 0)))])
        let (_, menu) = await closedSetup(e, figure: .none, system: FixedSystemState(), clock: clock,
                                          caps: ["memory", "vitals", "network", "network-history"])
        menu.panelAppeared()
        await waitUntil("the live reading") { menu.connectedApps == 0 }
        menu.panelDisappeared()
        #expect(netLiveCount(e) >= 1)
        let before = netLiveCount(e)
        await menu.refresh()
        #expect(netLiveCount(e) == before, "a closed panel asks nothing")
    }

    @Test func openPanelWithoutNetworkModuleAsksNothingOfIt() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("memory", [.event(.memory(MemoryEvent(requestID: "x", snapshot: "s", taken: "",
            stats: MemoryStats(installed: 1, app: 0, wired: 0, compressed: 0, cached: 0, free: 0, used: 0, swapUsed: 0, swapTotal: 0, pressure: "normal"),
            rows: [], unread: 0)))])
        let (_, menu) = await closedSetup(e, figure: .none, system: FixedSystemState(), clock: clock)
        menu.panelAppeared()
        await waitUntil("a vitals reading") { vitalsCount(e) >= 1 }
        menu.panelDisappeared()
        #expect(netLiveCount(e) == 0)
    }
}

private func netLiveCount(_ e: ScriptedEngine) -> Int {
    e.requests.filter { if case .netLive = $0 { true } else { false } }.count
}

// Old readings and a stopped helper show no figure.

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MenuBarFigureFreshnessTests {
    private func memoryStep() -> Step {
        let stats = MemoryStats(installed: 16_000_000_000, app: 0, wired: 0, compressed: 0, cached: 0, free: 0,
                                used: 8_000_000_000, swapUsed: 0, swapTotal: 0, pressure: "normal")
        return .event(.memory(MemoryEvent(requestID: "x", snapshot: "s", taken: "", stats: stats, rows: [], unread: 0)))
    }

    private func read(_ menu: MenuBarModel) async {
        await menu.readClosed()
    }

    @Test func figureIsNilWhenTheEngineIsStopped() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("memory", [memoryStep()])
        let (_, menu) = await closedSetup(e, figure: .memory, system: FixedSystemState(), clock: clock)
        await read(menu)
        #expect(menu.figureText == "50%")
        e.exitEngine(EngineExit(status: 7))
        await waitUntil("the model notices") { menu.engine != .ready }
        #expect(menu.figureText == nil)
        #expect(menu.itemLabel == "Preen, stopped")
    }

    @Test func figureIsNilWhenTheReadingIsOlderThanNinetySeconds() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("memory", [memoryStep()])
        let (_, menu) = await closedSetup(e, figure: .memory, system: FixedSystemState(), clock: clock)
        await read(menu)
        clock.advance(90)
        #expect(menu.figureText == "50%")
        clock.advance(1)
        #expect(menu.figureText == nil)
    }

    @Test func figureComesBackWithAFreshReading() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        let (_, menu) = await closedSetup(e, figure: .disk, system: FixedSystemState(), clock: clock)
        await read(menu)
        #expect(menu.figureText != nil)
        clock.advance(120)
        #expect(menu.figureText == nil)
        await read(menu)
        #expect(menu.figureText != nil)
    }

    private func networkSetup(_ e: ScriptedEngine, clock: MemoryClock, caps: [String]) async -> (AppModel, MenuBarModel) {
        let r = await closedSetup(e, figure: .network, system: FixedSystemState(), clock: clock, caps: caps)
        e.script("vitals", [.event(.vitals(VitalsEvent(requestID: "x", network: VitalsEvent.Network(inBps: 1_200_000, outBps: 5))))])
        return r
    }

    @Test func networkFigureIsNilWithoutTheNetworkModule() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        let (_, menu) = await networkSetup(e, clock: clock, caps: ["memory", "vitals"])
        await read(menu)
        #expect(menu.figureText == nil)
        let e2 = ScriptedEngine()
        let (_, menu2) = await networkSetup(e2, clock: clock, caps: ["memory", "vitals", "network", "network-history"])
        await read(menu2)
        #expect(menu2.figureText == "\u{2193} 1.20 MB/s")
        #expect(menu2.itemLabel == "Preen, download 1.20 MB/s")
    }

    @Test func closedPanelAsksForRatesOnlyForTheNetworkFigure() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        let (_, withFigure) = await networkSetup(e, clock: clock, caps: ["memory", "vitals", "network", "network-history"])
        await read(withFigure)
        #expect(vitalsCount(e) == 1)
        #expect(e.requests.contains(.vitals(trash: false)))
        let e2 = ScriptedEngine()
        let (_, without) = await closedSetup(e2, figure: .none, system: FixedSystemState(), clock: clock,
                                             caps: ["memory", "vitals", "network", "network-history"])
        await read(without)
        #expect(vitalsCount(e2) == 0)
    }
}

