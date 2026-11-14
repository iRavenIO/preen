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

    private func ready() async -> AppModel {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.fourModules)
        let app = AppModel(client: e)
        await app.start()
        return app
    }

    /// A window far off every screen, so a test run shows nothing.
    private func window(_ app: AppModel) -> NSWindow {
        _ = NSApplication.shared
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: Self.size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: Sidebar(app: app, plain: true).frame(width: Self.size.width, height: Self.size.height))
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

    /// Where a row's centre is, from the top of the sidebar.
    /// Measured on the running app: rows are 38 points high with 8 between.
    private func rowY(_ index: Int) -> CGFloat { 85 + CGFloat(index) * 46 }

    @Test func launchIsNotBusy() async {
        let app = await ready()
        #expect(app.selectedModuleID == "cleanup")
        #expect(!app.anyBusy)
    }

    @Test func clickOnTheTitleChoosesTheModule() async throws {
        let app = await ready()
        let w = window(app); defer { w.close() }
        try await Task.sleep(for: .milliseconds(100))
        try await click(w, x: 50, y: rowY(1))
        #expect(app.selectedModuleID == "developer")
    }

    @Test func clickBesideTheTitleChoosesTheModule() async throws {
        // The row's centre and its right part are past the end of a short title.
        let app = await ready()
        let w = window(app); defer { w.close() }
        try await Task.sleep(for: .milliseconds(100))
        try await click(w, x: Metrics.sidebarWidth / 2 + 10, y: rowY(1))
        #expect(app.selectedModuleID == "developer")
        try await click(w, x: Metrics.sidebarWidth - 24, y: rowY(3))
        #expect(app.selectedModuleID == "ai-models")
        try await click(w, x: Metrics.sidebarWidth - 24, y: rowY(2))
        #expect(app.selectedModuleID == "virtual-machines")
    }
}
