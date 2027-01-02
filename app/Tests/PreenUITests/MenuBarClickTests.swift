import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Clicks every button of the panel in a real (off-screen) window, the way a
/// person does: a mouse down and a mouse up at one point, through hit testing.
/// Each point is found from the frame the control reports. The engine is a
/// script, so nothing is scanned, freed or removed on the Mac that runs the tests.
/// A menu bar item cannot be shown off-screen; the panel is hosted in a plain window.
@Suite(.serialized) @MainActor
struct MenuBarClickTests {
    private let recorder = FrameRecorder()

    private func host<V: View>(_ view: V) async throws -> NSWindow {
        TestApp.start()
        let rec = recorder
        let size = NSSize(width: 400, height: 900)
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        let hv = NSHostingView(rootView: ZStack(alignment: .top) { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).recordingStill(rec).preferredColorScheme(.dark))
        w.contentView = hv
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        try await settle(w, recorder)
        return w
    }

    private func frame(_ w: NSWindow, _ name: String) -> NSRect? {
        guard let f = recorder.frames[name], let h = w.contentView?.bounds.height else { return nil }
        return NSRect(x: f.minX, y: h - f.maxY, width: f.width, height: f.height)
    }

    private func click(_ w: NSWindow, at p: NSPoint) async throws {
        try await Mouse.click(w, at: p, recorder: recorder)
    }

    private func centre(_ r: NSRect) -> NSPoint { NSPoint(x: r.midX, y: r.midY) }

    private func press(_ w: NSWindow, _ name: String) async throws {
        let f = try #require(frame(w, name), "\(name) was not drawn")
        try await click(w, at: centre(f))
        try await Task.sleep(for: .milliseconds(150))
    }

    /// The panel in a window, on a scripted engine.
    private func panel(_ e: ScreenEngine = ScreenEngine(), scanned: Bool = true, pressure: String = "normal")
        async throws -> (NSWindow, AppModel, MenuBarModel, MenuActionLog) {
        let (app, menu) = try await menuBarScene(e, pressure: pressure, scanned: scanned, age: 60)
        let log = MenuActionLog()
        let w = try await host(MenuBarPanel(model: menu, actions: log.actions))
        return (w, app, menu, log)
    }

    private let bannedTypes: Set<String> = ["plan", "execute", "quit", "quit_decision", "startup_change", "permissions_reset",
                                            "ignore", "roots", "overview_plan", "overview_execute", "scan"]

    private struct NoHold: UpdateConditions { func hold() async -> UpdateHold? { nil } }

    /// An update that waits for an open app: the panel names it until the person says Later.
    @Test func theLineOfAReadyUpdate() async throws {
        let store = MemoryPreferenceStore()
        store.set(#"[{"path":"/Applications/b.app","name":"Writer","version":"2.0","told":true,"later":false}]"#, forKey: AutoUpdates.readyKey)
        let auto = AutoUpdates(scans: ScanScheduler(store: store), updates: { nil }, conditions: NoHold(), store: store)
        let (app, menu) = try await menuBarScene(ScreenEngine(), pressure: "normal", scanned: true, age: 60)
        app.autoUpdates = auto
        let w = try await host(MenuBarPanel(model: menu, actions: MenuActionLog().actions))
        defer { w.close() }
        #expect(recorder.marks["menu:updates"]?.contains("Writer") == true && frame(w, "menu:updates-install") != nil)
        try await press(w, "menu:updates-later")
        #expect(auto.offered.isEmpty && auto.ready.count == 1)
    }

    @Test func fullScanOpensTheWindowOnTheOverviewAndScansIt() async throws {
        let e = ScreenEngine()
        e.script("overview_scan", Recorded.ovScanSteps())
        let (w, app, menu, log) = try await panel(e, scanned: false)
        defer { w.close(); menu.panelDisappeared() }
        app.chooseScreen(AppModel.memoryID)
        try await press(w, "menu:full-scan")
        try await waitUntil("the scan to finish") { app.overview?.state == .summary }
        #expect(log.windows == 1 && log.settings == 0 && log.quits == 0)
        #expect(app.selectedModuleID == AppModel.overviewID)
        #expect(e.requestTypes.filter { $0 == "overview_scan" }.count == 1)
        #expect(!e.requestTypes.contains("free") && !e.requestTypes.contains("overview_execute"))
    }

    @Test func openPreenOpensTheWindowOnTheOverviewWithoutAnyRequest() async throws {
        let e = ScreenEngine()
        let (w, app, menu, log) = try await panel(e, scanned: false)
        defer { w.close(); menu.panelDisappeared() }
        app.chooseScreen(AppModel.memoryID)
        let before = e.requestTypes.count
        try await press(w, "menu:open")
        #expect(log.windows == 1 && log.settings == 0)
        #expect(app.selectedModuleID == AppModel.overviewID)
        #expect(e.requestTypes.count == before)
    }

    @Test func theMemoryRowOpensTheWindowOnMemoryWhereverItIsClicked() async throws {
        let (w, app, menu, log) = try await panel()
        defer { w.close(); menu.panelDisappeared() }
        let f = try #require(frame(w, "menu:memory-row"))
        // The blank space between the name and the pressure, not the words.
        try await click(w, at: NSPoint(x: f.midX - 10, y: f.midY))
        #expect(log.windows == 1)
        #expect(app.selectedModuleID == AppModel.memoryID)
    }

    @Test func theDiskRowOpensTheWindowOnCleanup() async throws {
        let (w, app, menu, log) = try await panel()
        defer { w.close(); menu.panelDisappeared() }
        let f = try #require(frame(w, "menu:disk-row"))
        // The right edge of the row, well past the words.
        try await click(w, at: NSPoint(x: f.maxX - 30, y: f.midY))
        #expect(log.windows == 1)
        #expect(app.selectedModuleID == "cleanup")
    }

    @Test func theScanRowOpensTheWindowOnTheOverview() async throws {
        let (w, app, menu, log) = try await panel()
        defer { w.close(); menu.panelDisappeared() }
        app.chooseScreen(AppModel.memoryID)
        let f = try #require(frame(w, "menu:scan-row"))
        try await click(w, at: NSPoint(x: f.maxX - 30, y: f.midY))
        #expect(log.windows == 1)
        #expect(app.selectedModuleID == AppModel.overviewID)
    }

    @Test func settingsOpensTheSettingsWindowAndNotTheMainOne() async throws {
        let (w, app, menu, log) = try await panel()
        defer { w.close(); menu.panelDisappeared() }
        app.chooseScreen(AppModel.memoryID)
        try await press(w, "menu:settings")
        #expect(log.settings == 1 && log.windows == 0)
        #expect(app.selectedModuleID == AppModel.memoryID)
    }

    @Test func quitPreenAsksTheHostToQuit() async throws {
        let (w, _, menu, log) = try await panel()
        defer { w.close(); menu.panelDisappeared() }
        try await press(w, "menu:quit")
        #expect(log.quits == 1 && log.windows == 0 && log.settings == 0)
    }

    @Test func freeUpSendsTheFreeRequestAndNothingElse() async throws {
        let e = ScreenEngine()
        e.script("free", [Recorded.freeDone("done")])
        let (w, _, menu, log) = try await panel(e)
        defer { w.close(); menu.panelDisappeared() }
        let before = e.requestTypes.count
        try await press(w, "menu:free-up")
        try await waitUntil("the free line") { if case .done = menu.free { true } else { false } }
        let sent = Array(e.requestTypes.dropFirst(before))
        #expect(sent.filter { $0 == "free" }.count == 1, "sent \(sent)")
        #expect(Set(sent).isSubset(of: ["free", "memory"]), "sent \(sent)")
        #expect(Set(sent).isDisjoint(with: bannedTypes))
        #expect(log.windows == 0 && log.settings == 0)
    }

    @Test func freeUpIsDeadWhileAScanRuns() async throws {
        let e = ScreenEngine()
        e.script("overview_scan", Recorded.ovScanningSteps())
        let (app, menu) = try await menuBarScene(e)
        let log = MenuActionLog()
        let w = try await host(MenuBarPanel(model: menu, actions: log.actions))
        defer { w.close(); menu.panelDisappeared() }
        let t = Task { await app.overview?.scan() }
        try await waitUntil("the scan runs") { if case .scanning = app.overview?.state { true } else { false } }
        try await Task.sleep(for: .milliseconds(300))
        let before = e.requestTypes.count
        try await press(w, "menu:free-up")
        #expect(e.requestTypes.count == before)
        e.finishHeld(); await t.value
    }

    @Test func setUpHelperOpensSettings() async throws {
        let e = ScreenEngine()
        e.script("free", [Recorded.freeDone("refused", reason: "needs-root", detail: "needs root")])
        let (w, _, menu, log) = try await panel(e)
        defer { w.close(); menu.panelDisappeared() }
        try await press(w, "menu:free-up")
        try await waitUntil("the helper line") { menu.free == .needsHelper }
        try await Task.sleep(for: .milliseconds(300))
        try await press(w, "menu:set-up-helper")
        #expect(log.settings == 1 && log.windows == 0)
    }

    @Test func restartBringsTheHelperBack() async throws {
        let e = ScreenEngine()
        let (app, menu) = try await menuBarScene(e)
        app.memory?.engineDidExit(EngineExit(status: 1))
        let log = MenuActionLog()
        let w = try await host(MenuBarPanel(model: menu, actions: log.actions))
        defer { w.close(); menu.panelDisappeared() }
        #expect(menu.engine == .stopped(EngineText.stopped))
        try await press(w, "menu:restart")
        try await waitUntil("the helper to be back") { menu.engine == .ready }
        #expect(log.windows == 0 && log.settings == 0 && log.quits == 0)
    }

    @Test func fullScanIsOffWhileTheHelperIsStopped() async throws {
        let e = ScreenEngine()
        let (app, menu) = try await menuBarScene(e)
        app.memory?.engineDidExit(EngineExit(status: 1))
        let log = MenuActionLog()
        let w = try await host(MenuBarPanel(model: menu, actions: log.actions))
        defer { w.close(); menu.panelDisappeared() }
        let before = e.requestTypes.count
        if frame(w, "menu:full-scan") != nil { try await press(w, "menu:full-scan") }
        #expect(log.windows == 0 && e.requestTypes.count == before)
    }
}
