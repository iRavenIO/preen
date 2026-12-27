import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The frame of the window: the sidebar and its rail, the bottom bar at the least width, and pictures of the frame.
@Suite(.serialized) @MainActor
struct FrameTests {
    private let recorder = FrameRecorder()

    private func host(_ view: some View, width: CGFloat, height: CGFloat) async throws -> NSWindow {
        _ = NSApplication.shared
        _ = NSApplication.shared.perform(Selector(("accessibilitySetValue:forAttribute:")),
                                         with: true, with: "AXEnhancedUserInterface")
        let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: width, height: height),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: view.frame(width: width, height: height)
            .environment(\.renderNow, Recorded.now).recordingStill(recorder))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        try await settle(w, recorder)
        return w
    }

    private func root(_ app: AppModel) -> some View { RootView(app: app, autoStart: false, staticRender: true) }

    /// The names the screen reader can say.
    private func names(_ node: Any, _ depth: Int = 0, into names: inout Set<String>) {
        guard depth < 40, let o = node as? NSObject else { return }
        for key in ["accessibilityLabel", "accessibilityTitle"] where o.responds(to: Selector((key))) {
            if let s = o.value(forKey: key) as? String, !s.isEmpty { names.insert(s) }
        }
        guard o.responds(to: Selector(("accessibilityChildren"))) else { return }
        for c in o.value(forKey: "accessibilityChildren") as? [Any] ?? [] { self.names(c, depth + 1, into: &names) }
    }

    @Test func underNineHundredTheSidebarIsARail() async throws {
        let (_, app, _) = await overviewScanned()
        for (width, row) in [(Metrics.railBelow - 1, Metrics.railWidth), (Metrics.railBelow, Metrics.sidebarWidth)] {
            let w = try await host(root(app), width: width, height: Metrics.minHeight)
            defer { w.close() }
            let f = try #require(recorder.frames["sidebar:memory"], "no Memory row at \(width)")
            #expect(f.width == row - 2 * Gap.s, "at \(width)")
            #expect(f.height == Metrics.sidebarRow)
        }
        #expect(Metrics.minWidth == 760 && Metrics.minHeight == 560)
    }

    @Test func theNamesOfTheRailAreReadOut() async throws {
        let (_, app, _) = await overviewScanned()
        let w = try await host(root(app), width: Metrics.minWidth, height: 900)
        defer { w.close() }
        var said: Set<String> = []
        let content = try #require(w.contentView)
        for _ in 0..<300 where !said.contains("Memory") {
            try await Task.sleep(for: .milliseconds(10))
            names(content, into: &said)
        }
        for id in app.sidebarOrder {
            let name = ModuleNames.name(for: id, fallback: app.modules.first { $0.id == id }?.title ?? id)
            #expect(said.contains(name), "\(name) is not read out")
        }
        for heading in ModuleNames.layout(available: app.sidebarOrder).compactMap(\.title) {
            #expect(said.contains(heading), "\(heading) is not read out")
        }
    }

    // MARK: The bottom bars

    /// The main button keeps the size it has in a roomy window and lies inside the least one.
    private func whole(_ button: String, _ view: some View, _ name: String) async throws {
        var roomy = CGSize.zero
        for (width, height) in [(CGFloat(1600), CGFloat(900)), (Metrics.minWidth, Metrics.minHeight)] {
            recorder.frames = [:]
            let w = try await host(view, width: width, height: height)
            defer { w.close() }
            let f = try #require(recorder.frames[button], "\(name): no \(button) at \(width)")
            if width == 1600 { roomy = f.size; continue }
            #expect(abs(f.width - roomy.width) < 1 && abs(f.height - roomy.height) < 1, "\(name): \(f.size), not \(roomy)")
            #expect(f.minX >= Metrics.railWidth && f.maxX <= width - Metrics.pageEdge + 1 && f.maxY <= height,
                    "\(name): \(f)")
        }
    }

    private func module(_ id: String, _ e: ScreenEngine) async -> (AppModel, ModuleModel) {
        if id == "applications" {
            e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello)
        }
        let app = AppModel(client: e, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = id
        let m = app.selectedModule!
        await m.scan()
        return (app, m)
    }

    @Test func theMainButtonIsWholeAt760() async throws {
        let (_, app, _) = await overviewScanned(developerMode: true)
        try await whole("overview-main", root(app), "summary")

        let clock = TestClock()
        let (_, done, m) = await overviewScanned(clock: clock)
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        try await whole("overview-back-to-summary", root(done), "overview done")

        let scanning = ScreenEngine()
        scanning.script("overview_scan", Recorded.ovScanningSteps())
        scanning.onCancel([.scanDone(ScanDoneEvent(requestID: "x", state: "cancelled"))])
        let (busy, o) = await overviewWindow(scanning)
        let task = Task { await o.scan() }
        try await waitUntil("scanning") { if case .scanning = o.state { true } else { false } }
        try await whole("overview-stop", root(busy), "overview scanning")
        await o.cancel()
        await task.value

        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        let (cleanup, results) = await module("cleanup", e)
        try await whole("main-button", root(cleanup), "results")
        results.openReview(group: "user-caches")
        try await whole("review-clean", root(cleanup), "review")

        let a = ScreenEngine()
        a.script("scan", Recorded.appsScan())
        let (apps, list) = await module("applications", a)
        list.openReview(group: "installed-apps")
        try await whole("apps-main-button", root(apps), "apps")

        let (extensions, _) = try await ExtensionsScreenTests().page()
        try await whole("extensions-remove", root(extensions), "extensions")

        let f = ScreenEngine()
        f.script("scan", Recorded.filesScan(Recorded.filesMix()))
        f.helloResult = Recorded.filesHello
        let files = AppModel(client: f, preferences: Preferences(store: MemoryPreferenceStore()), home: Recorded.home,
                             ownerCheck: UIOwnerCheck())
        await files.start()
        files.chooseScreen("files")
        files.files!.chooseFolder("\(Recorded.home)/Movies")
        await files.files!.scan()
        try await whole("files-clean", root(files), "files")

        let (protection, _) = await ProtectionScenes.protectionFound()
        try await whole("protection-act", root(protection), "protection")
    }

    // MARK: Pictures

    @Test func picturesOfTheFrame() async throws {
        guard ScreenPictures.folder != nil else { return }
        let start = ScreenEngine()
        let (startApp, _) = await overviewWindow(start)
        let (_, summary, _) = await overviewScanned()
        let clock = TestClock()
        let (_, question, m) = await overviewScanned(clock: clock)
        await m.clean()
        // The bar with the most in it: the switch, the removal choice and a long button.
        let a = ScreenEngine()
        a.script("scan", Recorded.appsScan())
        let (apps, list) = await module("applications", a)
        list.openReview(group: "installed-apps")
        if let row = list.appRows.first(where: { list.uninstallTick($0).enabled }) { list.toggleUninstall(row) }
        try ScreenPictures.keep("frame-bar-apps-760",
                                view: window(apps).frame(width: Metrics.minWidth, height: Metrics.minHeight))
        for width in [CGFloat(760), 900, 1200, 1600] {
            let height: CGFloat = width == 760 ? Metrics.minHeight : 800
            for (name, app) in [("preen-overview", startApp), ("preen-summary", summary), ("preen-question", question)] {
                try ScreenPictures.keep("\(name)-\(Int(width))",
                                        view: window(app).frame(width: width, height: height))
            }
        }
    }
}
