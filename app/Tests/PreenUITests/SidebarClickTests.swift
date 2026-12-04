import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Clicks the sidebar in a real (off-screen) window, the way a person does:
/// a mouse down and a mouse up at one point of a row.
@Suite(.serialized) @MainActor
struct SidebarClickTests {
    private static let size = NSSize(width: Metrics.sidebarWidth, height: 600)
    private let recorder = FrameRecorder()

    private func ready() async -> AppModel {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.fourModules)
        let app = AppModel(client: e, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        return app
    }

    /// A window far off every screen, so a test run shows nothing.
    private func window(_ app: AppModel) -> NSWindow {
        _ = NSApplication.shared
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: Self.size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: Sidebar(app: app, plain: true).frame(width: Self.size.width, height: Self.size.height)
            .environment(\.frameRecorder, recorder))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        return w
    }

    /// `x` and `y` are from the top left of the sidebar.
    private func click(_ w: NSWindow, x: CGFloat, y: CGFloat) async throws {
        let p = NSPoint(x: x, y: Self.size.height - y)
        for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
            let e = try #require(NSEvent.mouseEvent(with: type, location: p, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                                    windowNumber: w.windowNumber, context: nil, eventNumber: 0, clickCount: 1, pressure: type == .leftMouseDown ? 1 : 0))
            w.sendEvent(e)
            try await Task.sleep(for: .milliseconds(50))
        }
    }

    /// Where a row is, from the top left of the sidebar, as the row reports it.
    private func rowFrame(_ id: String) throws -> CGRect {
        try #require(recorder.frames["sidebar:\(id)"], "the row \(id) was not drawn")
    }

    @Test func launchIsNotBusy() async {
        let app = await ready()
        #expect(app.selectedModuleID == "cleanup")
        #expect(!app.anyBusy)
    }

    @Test func clickOnTheTitleChoosesTheModule() async throws {
        let app = await ready()
        let w = window(app); defer { w.close() }
        try await Task.sleep(for: .milliseconds(100))
        let row = try rowFrame("developer")
        try await click(w, x: row.minX + 30, y: row.midY)
        #expect(app.selectedModuleID == "developer")
    }

    @Test func clickBesideTheTitleChoosesTheModule() async throws {
        // The row's centre and its right part are past the end of a short title.
        let app = await ready()
        let w = window(app); defer { w.close() }
        try await Task.sleep(for: .milliseconds(100))
        let dev = try rowFrame("developer"), ai = try rowFrame("ai-models"), vm = try rowFrame("virtual-machines")
        try await click(w, x: dev.midX + 10, y: dev.midY)
        #expect(app.selectedModuleID == "developer")
        try await click(w, x: ai.maxX - 8, y: ai.midY)
        #expect(app.selectedModuleID == "ai-models")
        try await click(w, x: vm.maxX - 8, y: vm.midY)
        #expect(app.selectedModuleID == "virtual-machines")
        // The corners of a row take the click as well as its middle.
        try await click(w, x: dev.minX + 2, y: dev.minY + 2)
        #expect(app.selectedModuleID == "developer")
    }

    /// The sidebar with every section: Space, Speed (Memory and Startup) and For Developers.
    private func readyWithEverything() async -> AppModel {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.fourModules,
                                   capabilities: ["memory", "startup"])
        let app = AppModel(client: e, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        return app
    }

    @Test func aRowUnderEachSectionTakesAClickAnywhereInIt() async throws {
        let app = await readyWithEverything()
        let w = window(app); defer { w.close() }
        try await Task.sleep(for: .milliseconds(150))
        // One row of each section: Space, Speed (two), For Developers.
        for id in ["developer", "memory", "startup", "cleanup", "ai-models"] {
            let row = try rowFrame(id)
            // The tile, the middle, and the empty right end of the row.
            for x in [row.minX + 12, row.midX, row.maxX - 6] {
                app.selectedModuleID = id == "cleanup" ? "developer" : "cleanup"
                try await click(w, x: x, y: row.midY)
                #expect(app.selectedModuleID == id, "a click at x=\(x) on the row \(id) did not choose it")
            }
        }
        #expect(app.memory != nil && app.startup != nil)
    }

    @Test func theSidebarShowsTheOwnersNamesInSections() async throws {
        let app = await readyWithEverything()
        let ids = app.modules.map(\.id) + [AppModel.memoryID, AppModel.startupID]
        let layout = ModuleNames.layout(available: ids)
        #expect(layout.map(\.title) == ["Space", "Speed", "For Developers"])
        #expect(layout.flatMap(\.ids) == ["cleanup", "memory", "startup", "developer", "virtual-machines", "ai-models"])
        #expect(ModuleNames.name(for: "developer", fallback: "Developer") == "Code and Builds")
    }
}
