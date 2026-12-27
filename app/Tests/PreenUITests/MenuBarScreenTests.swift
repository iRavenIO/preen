import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Draws the panel at its own width, twice as sharp as the window's pictures, and
/// writes it to PREEN_SCREENS_DIR when that is set.
@MainActor
private func menuDraw(_ view: some View, width: CGFloat, scheme: ColorScheme) throws -> Data {
    let framed = view.frame(width: width).fixedSize(horizontal: false, vertical: true).preferredColorScheme(scheme)
    let r = ImageRenderer(content: framed)
    r.scale = 2
    let cg = try #require(r.cgImage, "no image")
    return try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
}

@MainActor
private func menuSnapshot(_ name: String, _ view: some View, width: CGFloat = MenuBarPanel.width,
                          scheme: ColorScheme = .dark) async throws {
    var last = try menuDraw(view, width: width, scheme: scheme)
    var run = 1
    for _ in 0..<30 {
        try await Task.sleep(for: .milliseconds(20))
        let next = try menuDraw(view, width: width, scheme: scheme)
        let same = next == last
        run = same ? run + 1 : 1
        last = next
        if run >= 3 { break }
    }
    #expect(last.count > 5_000, "\(name) looks empty (\(last.count) bytes)")
    try ScreenPictures.keep(name, view: view.environment(\.staticRender, true).environment(\.staticFullHeight, true).frame(width: width).fixedSize(horizontal: false, vertical: true),
                                scale: 2)
}

/// A poster that posts nothing and is never allowed, as when the person said no.
private struct QuietPoster: AlertPoster {
    func allowed() async -> Bool { false }
    func ask() async -> Bool { false }
    func post(_ alert: PostedAlert) async {}
}

/// Pictures of the panel under the menu bar item, one for each state. They are
/// off-screen: the item itself in the menu bar cannot be drawn here.
@Suite(.serialized) @MainActor
struct MenuBarScreenTests {
    @Test func beforeTheHelperHasAnswered() async throws {
        let (_, menu) = try await menuBarScene(ScreenEngine(), start: false)
        #expect(menu.engine == .starting)
        try await menuSnapshot("menu-01-starting", menuBarView(menu, MenuActionLog()))
    }

    @Test func theHelperHasStopped() async throws {
        let (app, menu) = try await menuBarScene(ScreenEngine())
        app.memory?.engineDidExit(EngineExit(status: 1))
        #expect(menu.engine == .stopped(EngineText.stopped))
        try await menuSnapshot("menu-02-stopped", menuBarView(menu, MenuActionLog()))
    }

    @Test func memoryNormalAndNoScanYet() async throws {
        let (_, menu) = try await menuBarScene(ScreenEngine())
        #expect(menu.memory?.pressureWord == "Normal" && menu.scan?.title == "No scan yet")
        try await menuSnapshot("menu-03-normal-no-scan", menuBarView(menu, MenuActionLog()))
    }

    @Test func memoryRaisedWithAFreshScan() async throws {
        let (_, menu) = try await menuBarScene(ScreenEngine(), pressure: "warning", scanned: true, age: 240)
        #expect(menu.memory?.pressureWord == "Raised" && menu.scan?.old == false)
        try await menuSnapshot("menu-04-raised-fresh-scan", menuBarView(menu, MenuActionLog()))
    }

    @Test func memoryHighWithAnOldScan() async throws {
        let (_, menu) = try await menuBarScene(ScreenEngine(), pressure: "critical", scanned: true, age: 3 * 3600)
        #expect(menu.memory?.pressureWord == "High" && menu.scan?.old == true)
        try await menuSnapshot("menu-05-high-old-scan", menuBarView(menu, MenuActionLog()))
    }

    @Test func afterFreeUp() async throws {
        let e = ScreenEngine()
        e.script("free", [Recorded.freeDone("done")])
        let (_, menu) = try await menuBarScene(e, scanned: true, age: 60)
        await menu.freeUp()
        guard case .done = menu.free else { Issue.record("not done: \(menu.free)"); return }
        try await menuSnapshot("menu-06-freed", menuBarView(menu, MenuActionLog()))
    }

    @Test func freeUpNeedsTheHelper() async throws {
        let e = ScreenEngine()
        e.script("free", [Recorded.freeDone("refused", reason: "needs-root", detail: "needs root")])
        let (_, menu) = try await menuBarScene(e)
        await menu.freeUp()
        #expect(menu.free == .needsHelper)
        try await menuSnapshot("menu-07-needs-helper", menuBarView(menu, MenuActionLog()))
    }

    @Test func aScanIsRunningSoFreeUpWaits() async throws {
        let e = ScreenEngine()
        e.script("overview_scan", Recorded.ovScanningSteps())
        let (app, menu) = try await menuBarScene(e)
        let t = Task { await app.overview?.scan() }
        try await waitUntil("the scan runs") { if case .scanning = app.overview?.state { true } else { false } }
        #expect(menu.free == .waiting(MenuBarText.waits) && menu.scan?.title == "A scan is running")
        #expect(menu.fullScanRuns, "the button shows the scan, it starts none")
        try await menuSnapshot("menu-08-scan-running", menuBarView(menu, MenuActionLog()))
        e.finishHeld(); await t.value
    }

    @Test func menuPanelVitals() async throws {
        let v = VitalsEvent(requestID: "x", cpu: VitalsEvent.CPU(percent: 12.4, uptimeSeconds: 2 * 86_400 + 3 * 3_600),
                            battery: VitalsEvent.Battery(present: true, percent: 80, onBattery: true, minutesLeft: 190, condition: "Normal"),
                            trash: VitalsEvent.Trash(bytes: 1_200_000_000, state: "ok"),
                            network: VitalsEvent.Network(inBps: 1_200_000, outBps: 300_000))
        let (_, menu) = try await menuBarScene(ScreenEngine(), scanned: true, age: 240, vitals: v)
        #expect(menu.cpu?.headline == "12%")
        #expect(menu.battery?.headline == "80%, on battery" && menu.battery?.detail == "3 h 10 min left")
        #expect(menu.network?.headline == "1.20 MB/s down, 300 KB/s up")
        #expect(menu.trash == MenuTrashLine(headline: "1.20 GB", canReview: true))
        try await menuSnapshot("menu-03-vitals", menuBarView(menu, MenuActionLog()))
    }

    @Test func menuPanelAlerts() async throws {
        let e = ScreenEngine()
        let (app, menu) = try await menuBarScene(e, pressure: "critical", scanned: true, age: 240)
        let watcher = AlertWatcher(app: app, client: e, poster: QuietPoster(), store: MemoryPreferenceStore(), ticker: StillTicker())
        menu.alerts = watcher
        let low = VitalsEvent(requestID: "x", disk: VitalsEvent.Disk(total: 500_000_000_000, free: 6_000_000_000), pressure: "critical")
        await watcher.feed(low)
        await watcher.feed(low)
        #expect(menu.alertLines == [MenuBarText.alertLowDisk, MenuBarText.alertMemoryPressure])
        try await menuSnapshot("menu-04-alerts", menuBarView(menu, MenuActionLog()))
    }

    @Test func settingsAlerts() async throws {
        let e = ScreenEngine()
        let (app, _) = try await menuBarScene(e, start: false)
        let watcher = AlertWatcher(app: app, client: e, poster: QuietPoster(), store: MemoryPreferenceStore(), ticker: StillTicker())
        await watcher.askPermission()
        #expect(watcher.settings.lowDisk && watcher.settings.diskThresholdGB == 10 && watcher.settings.memoryPressure)
        #expect(watcher.notificationsAllowed == false)
        let view = SettingsView(preferences: app.preferences, app: app, alerts: watcher).background(Color(nsColor: .windowBackgroundColor))
        try await menuSnapshot("settings-02-alerts", view, width: SettingsView.width, scheme: .light)
    }

    @Test func settingsScans() async throws {
        let (app, _) = try await menuBarScene(ScreenEngine(), start: false)
        let store = MemoryPreferenceStore()
        var x = ScanSchedules()
        x.cleanupSize = ScheduleSetting(.weekly, hour: 12, minute: 0, weekday: 2)
        x.save(to: store)
        ScanSchedules.saveLastRuns([.cleanupSize: Date(timeIntervalSince1970: 1_796_385_600)], to: store)
        let scans = ScanScheduler(store: store, ticker: StillTicker())
        scans.setRunner(.cleanupSize) { true }
        #expect(scans.hasRunner(.cleanupSize) && !scans.hasRunner(.protectionQuick) && !scans.hasRunner(.agentCheck))
        let view = SettingsView(preferences: app.preferences, app: app, scans: scans).background(Color(nsColor: .windowBackgroundColor))
        try await menuSnapshot("settings-03-scans", view, width: SettingsView.width, scheme: .light)
    }

    @Test func theSettingInTheSettingsWindow() async throws {
        let (app, _) = try await menuBarScene(ScreenEngine(), start: false)
        // The Settings window follows the system's look; it is drawn in the light one here.
        let view = SettingsView(preferences: app.preferences, app: app).background(Color(nsColor: .windowBackgroundColor))
        try await menuSnapshot("menu-09-settings", view, width: SettingsView.width, scheme: .light)
    }
}
