import Foundation
import Testing
@testable import PreenKit

// The 30 second loop and the open panel's loop: the open loop feeds the readings while the panel shows.

@MainActor private var loopKeep: [AnyObject] = []

@MainActor
private func loopSetup(_ e: ScriptedEngine, clock: MemoryClock) async -> MenuBarModel {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")],
                                        capabilities: ["memory", "vitals"]))
    e.script("vitals", [.event(.vitals(VitalsEvent(requestID: "x", disk: VitalsEvent.Disk(total: 500, free: 100, freePurgeable: 0))))])
    e.script("memory", [.event(.memory(MemoryEvent(requestID: "x", snapshot: "s", taken: "",
        stats: MemoryStats(installed: 1, app: 0, wired: 0, compressed: 0, cached: 0, free: 0, used: 0, swapUsed: 0, swapTotal: 0, pressure: "normal"),
        rows: [], unread: 0)))])
    let prefs = Preferences(store: MemoryPreferenceStore())
    prefs.menuBarFigure = .disk
    let appClock = MemoryClock()
    let app = AppModel(client: e, now: { appClock.date }, memoryTicker: appClock, preferences: prefs)
    let menu = MenuBarModel(app: app, client: e, ticker: clock, now: { clock.date }, system: FixedSystemState())
    loopKeep.append(app); loopKeep.append(menu)
    await app.start()
    return menu
}

private func loopVitals(_ e: ScriptedEngine) -> Int {
    e.requests.filter { if case .vitals = $0 { true } else { false } }.count
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MenuBarLoopTests {
    @Test func testTheClosedLoopReadsNothingWhileThePanelIsOpen() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        let menu = await loopSetup(e, clock: clock)
        menu.start()
        await waitUntil("the closed reading") { loopVitals(e) == 1 }
        // The request is counted before its answer is in, and a panel that opens in between asks nothing.
        await waitUntil("the closed loop sleeps first") { clock.sleepers == 1 }
        menu.panelAppeared()
        await waitUntil("the open reading") { loopVitals(e) == 2 }
        await waitUntil("both loops sleep") { clock.sleepers == 2 }
        // One turn of each loop: only the open loop reads.
        clock.advance(30)
        await waitUntil("the open reading again") { loopVitals(e) == 3 }
        await waitUntil("both loops sleep again") { clock.sleepers == 2 }
        #expect(loopVitals(e) == 3)
        menu.panelDisappeared()
        menu.stop()
    }

    @Test func testTheClosedLoopReadsAgainAfterThePanelCloses() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        let menu = await loopSetup(e, clock: clock)
        menu.start()
        await waitUntil("the closed reading") { loopVitals(e) == 1 }
        // The request is counted before its answer is in, and a panel that opens in between asks nothing.
        await waitUntil("the closed loop sleeps first") { clock.sleepers == 1 }
        menu.panelAppeared()
        await waitUntil("the open reading") { loopVitals(e) == 2 }
        // While the open reading is in flight the closed loop would skip its turn, so let it end.
        await waitUntil("both loops sleep") { clock.sleepers == 2 }
        menu.panelDisappeared()
        await waitUntil("only the closed loop sleeps") { clock.sleepers == 1 }
        clock.advance(30)
        await waitUntil("the closed reading after the close") { loopVitals(e) == 3 }
        menu.stop()
    }
}
