import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Memory, Startup, Maintenance and Permissions as pages: the widths, the names of the controls and the words of a quit.
@Suite(.serialized) @MainActor
struct ToolPagesScreenTests {
    private let recorder = FrameRecorder()

    private func memory() async -> (AppModel, MemoryModel, ScreenEngine, TestClock) {
        let e = ScreenEngine()
        let clock = TestClock()
        e.helloResult = Recorded.memoryHello
        e.script("memory", [Recorded.memEvent()])
        let app = AppModel(client: e, now: { clock.date }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.memoryID
        await app.memory!.fetch()
        return (app, app.memory!, e, clock)
    }

    private func startup() async -> (AppModel, StartupModel) {
        let e = ScreenEngine()
        e.helloResult = Recorded.startupHello
        e.script("startup", [Recorded.startupEvent()])
        let app = AppModel(client: e, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.startupID
        await app.startup!.load()
        return (app, app.startup!)
    }

    private func maintenance() async throws -> (AppModel, MaintenanceModel) {
        let e = ScreenEngine()
        var hello = e.helloResult
        hello.capabilities = [maintenanceCapability, "memory"]
        e.helloResult = hello
        let state: [String: Any] = ["type": "maintenance_state", "request_id": "x", "spotlight": "on", "note": "",
                                    "snapshots": (1...9).map { ["id": "s\($0)", "date": "2026-12-0\($0)-093000"] }]
        e.script("maintenance_state", [.event(try EngineEvent.decode(line: JSONSerialization.data(withJSONObject: state)))])
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen(AppModel.maintenanceID)
        let m = try #require(app.maintenance)
        m.helperReady = true
        await m.opened()
        m.toggle(m.snapshots[0].id)
        return (app, m)
    }

    private func host(_ app: AppModel, width: CGFloat, height: CGFloat = Metrics.minHeight) async throws -> NSWindow {
        _ = NSApplication.shared
        _ = NSApplication.shared.perform(Selector(("accessibilitySetValue:forAttribute:")),
                                         with: true, with: "AXEnhancedUserInterface")
        let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: width, height: height),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: RootView(app: app, autoStart: false, staticRender: true)
            .frame(width: width, height: height).environment(\.renderNow, Recorded.now).recordingStill(recorder))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        try await settle(w, recorder)
        return w
    }

    private func controls(_ node: Any, _ depth: Int = 0, into found: inout [String]) {
        guard depth < 40, let o = node as? NSObject else { return }
        func text(_ key: String) -> String {
            o.responds(to: Selector((key))) ? (o.value(forKey: key) as? String ?? "") : ""
        }
        let role = text("accessibilityRole")
        if role == "AXButton" || role == "AXCheckBox" {
            found.append(text("accessibilityLabel") + text("accessibilityTitle"))
        }
        guard o.responds(to: Selector(("accessibilityChildren"))) else { return }
        for c in o.value(forKey: "accessibilityChildren") as? [Any] ?? [] { controls(c, depth + 1, into: &found) }
    }

    /// Nothing marked is wider than the window, the main button is there, and every control has a name.
    private func check(_ app: AppModel, main: String) async throws {
        for width in [Metrics.minWidth, 1600] {
            recorder.frames = [:]
            let w = try await host(app, width: width)
            defer { w.close() }
            let button = try #require(recorder.frames[main], "\(main) at \(width): \(recorder.frames.keys.sorted())")
            #expect(button.minX >= Metrics.railWidth && button.maxX <= width - Metrics.pageEdge + 1
                    && button.minY >= 0, "\(main) at \(width): \(button)")
            for (key, f) in recorder.frames { #expect(f.minX >= 0 && f.maxX <= width + 1, "\(key) at \(width): \(f)") }
            var found: [String] = []
            let content = try #require(w.contentView)
            for _ in 0..<100 where found.isEmpty {
                try await Task.sleep(for: .milliseconds(10))
                controls(content, into: &found)
            }
            #expect(!found.isEmpty && !found.contains(""), "\(main) at \(width): \(found)")
        }
    }

    private func pictures(_ name: String, _ app: AppModel) throws {
        for width in [CGFloat(760), 1200] {
            try ScreenPictures.keep("tools-\(name)-\(Int(width))", view: window(app).environment(\.staticFullHeight, true)
                .environment(\.windowWidth, width).frame(width: width).frame(minHeight: Metrics.minHeight)
                .fixedSize(horizontal: false, vertical: true))
        }
    }

    @Test func memoryPage() async throws {
        let (app, _, _, _) = await memory()
        try await check(app, main: "memory-free")
        try pictures("memory", app)
    }

    @Test func startupPageAndItsBrokenItems() async throws {
        let (app, m) = await startup()
        try await check(app, main: "startup-refresh")
        try pictures("startup", app)

        // Broken items first, whatever kind they are.
        recorder.frames = [:]
        let w = try await host(app, width: 1200, height: 3000)
        let broken = Set(try #require(m.snapshot).rows.filter(\.broken).map { "startup-row:\($0.id)" })
        let rows = recorder.frames.filter { $0.key.hasPrefix("startup-row:") }
        let lowestBroken = try #require(rows.filter { broken.contains($0.key) }.values.map(\.maxY).max())
        let highestOther = try #require(rows.filter { !broken.contains($0.key) }.values.map(\.minY).min())
        #expect(lowestBroken <= highestOther)
        w.contentView = nil
        w.close()

        m.filter = .broken
        try await check(app, main: "startup-batch")
        try pictures("startup-broken", app)
        m.filter = .all
        m.search = "no such item"
        try pictures("startup-nothing", app)
    }

    @Test func maintenancePage() async throws {
        let (app, _) = try await maintenance()
        try await check(app, main: "snapshots-delete")
        try pictures("maintenance", app)
    }

    @Test func theRowSaysWhatAQuitFreesAndWhatCameOfIt() async throws {
        #expect(MemoryText.quitFrees == "Quitting an app frees about what it uses.")
        #expect(MemoryText.rowResult(state: "quit", free: 1_181_116_006) == "Quit. 1.1 GB is free now.")
        #expect(MemoryText.rowResult(state: "quit", free: nil) == "Quit.")
        #expect(MemoryText.rowResult(state: "still-running", free: nil) == "It did not quit.")
        #expect(MemoryText.rowResult(state: "refused", free: nil) == nil)

        let (app, m, e, clock) = await memory()
        #expect(m.availableForce == nil)   // Force Quit is not the first offer.
        e.script("quit", [Recorded.quitDone("quit", row: Recorded.editor)])
        e.script("memory", [.event(.memory(MemoryEvent(requestID: "x", snapshot: "snap2", taken: "2026-12-24T10:00:00Z",
                                                        stats: Recorded.memStats(pressure: "normal", free: 2.0),
                                                        rows: [Recorded.browser, Recorded.notes], unread: 0)))])
        m.askToQuit(Recorded.editor)
        clock.advance(1)
        await m.confirmDialog()
        await m.fetch()
        #expect(m.outcome?.state == "quit" && m.snapshot?.rows.contains { $0.id == Recorded.editor.id } == false)
        try pictures("memory-quit", app)
    }
}
