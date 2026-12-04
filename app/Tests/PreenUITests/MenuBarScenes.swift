import Foundation
import SwiftUI
@testable import PreenKit
@testable import PreenUI

/// What the panel asked its host to do, counted. Nothing is opened: the host is a recorder.
@MainActor
final class MenuActionLog {
    var windows = 0
    var settings = 0
    var quits = 0

    var actions: MenuBarActions {
        MenuBarActions(openWindow: { [self] in windows += 1 }, openSettings: { [self] in settings += 1 }, quit: { [self] in quits += 1 })
    }
}

/// The panel's models on a scripted engine, in the state a picture or a click needs.
/// `scanned` runs the whole Overview scan first; `age` then moves the clock on by that many seconds.
@MainActor
func menuBarScene(_ e: ScreenEngine, pressure: String = "normal", scanned: Bool = false, age: TimeInterval = 0,
                  clock: TestClock = TestClock(), start: Bool = true, reading: Bool = true,
                  vitals: VitalsEvent? = nil) async throws -> (AppModel, MenuBarModel) {
    e.helloResult = Recorded.overviewHello
    if let vitals {
        e.helloResult.capabilities.append(vitalsCapability)
        e.script("vitals", [.event(.vitals(vitals))])
    }
    e.script("memory", [Recorded.memEvent(pressure: pressure)])
    if scanned { e.script("overview_scan", Recorded.ovScanSteps()) }
    let app = AppModel(client: e, now: { clock.date }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
    let menu = MenuBarModel(app: app, client: e, ticker: StillTicker(), now: { clock.date })
    if start { await app.start() }
    if scanned { await app.overview?.scan() }
    clock.advance(age)
    if reading && start {
        menu.panelAppeared()
        try await waitUntil("the reading") { menu.memory != nil }
        if vitals != nil { try await waitUntil("the vitals") { menu.vitals != nil } }
    }
    return (app, menu)
}

/// The panel alone, as it is drawn under the item.
@MainActor
func menuBarView(_ menu: MenuBarModel, _ log: MenuActionLog) -> some View {
    MenuBarPanel(model: menu, actions: log.actions)
        .environment(\.staticRender, true)
        .environment(\.renderNow, Recorded.now)
}
