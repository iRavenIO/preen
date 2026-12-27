import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The Maintenance page at the least window size, with made data.
@Suite(.serialized) @MainActor
struct MaintenanceScreenTests {
    private static func event(_ object: [String: Any]) -> ScreenEngine.Step {
        .event(try! EngineEvent.decode(line: try! JSONSerialization.data(withJSONObject: object)))
    }

    /// Fifty made snapshots, one a day.
    private static func state() -> ScreenEngine.Step {
        event(["type": "maintenance_state", "request_id": "x", "spotlight": "on", "note": "",
               "snapshots": (0..<50).map {
                   ["id": "s\($0)", "date": String(format: "2026-%02d-%02d-%02d3000", 10 + $0 / 28, 1 + $0 % 28, $0 % 24)]
               }])
    }

    private func page(helper: Bool = true) async throws -> (AppModel, MaintenanceModel) {
        let e = ScreenEngine()
        var hello = e.helloResult
        hello.capabilities = [maintenanceCapability, "memory"]
        e.helloResult = hello
        e.script("maintenance_state", [Self.state()])
        e.script("maintenance_run", [Self.event(["type": "maintenance_done", "request_id": "x", "task": "dns",
                                                 "state": "done", "message": "The DNS cache is flushed."])])
        e.script("snapshots_delete", [Self.event(["type": "snapshots_delete_done", "request_id": "y", "results": [
            ["id": "s49", "date": "a", "state": "gone", "message": "The snapshot is deleted."],
            ["id": "s48", "date": "b", "state": "still_there", "message": "The snapshot is still there."],
            ["id": "s47", "date": "c", "state": "unknown",
             "message": "Preen does not know whether it was deleted. List the snapshots again."]]])])
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen(AppModel.maintenanceID)
        let m = try #require(app.maintenance)
        m.helperReady = helper
        await m.opened()
        return (app, m)
    }

    /// At the least window size, or `tall`: as high as the whole page, so a picture shows what is below the fold.
    private func shot(_ app: AppModel, _ name: String, tall: Bool = false) throws {
        for dark in [false, true] {
            let framed: AnyView = tall
                ? AnyView(window(app).environment(\.staticFullHeight, true)
                    .environment(\.windowWidth, ScreenPictures.width(Metrics.minWidth))
                    .frame(width: ScreenPictures.width(Metrics.minWidth))
                    .frame(minHeight: Metrics.minHeight).fixedSize(horizontal: false, vertical: true))
                : AnyView(window(app).frame(width: ScreenPictures.width(Metrics.minWidth), height: Metrics.minHeight))
            let r = ImageRenderer(content: framed
                .environment(\.colorScheme, dark ? .dark : .light).preferredColorScheme(dark ? .dark : .light))
            r.scale = 1
            let cg = try #require(r.cgImage)
            #expect(cg.width == Int(ScreenPictures.width(Metrics.minWidth)) && (tall ? cg.height > Int(Metrics.minHeight) : cg.height == Int(Metrics.minHeight)))
            let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
            #expect(png.count > 10_000)
            try ScreenPictures.write(name, dark ? .dark : .light, png)
        }
    }

    @Test func thePageWithFiftySnapshotsAtTheLeastWindowSize() async throws {
        let (app, m) = try await page()
        #expect(m.snapshots.count == 50 && app.maintenanceSelected)
        await m.run(.dns)
        m.toggle(m.snapshots[0].id)
        try shot(app, "maintenance-least")
        try shot(app, "maintenance-page", tall: true)
    }

    @Test func thePageWithoutAHelper() async throws {
        let (app, m) = try await page(helper: false)
        #expect(!m.canRun(.dns) && m.canRun(.launchServices))
        try shot(app, "maintenance-nohelper")
    }

    @Test func theConfirmationAndTheResult() async throws {
        let (app, m) = try await page()
        for s in m.snapshots.prefix(3) { m.toggle(s.id) }
        m.askDelete()
        try await waitUntil("armed") { m.refreshArming(); return m.armed }
        try shot(app, "maintenance-confirm")
        await m.delete()
        #expect(m.report?.count == 3)
        try shot(app, "maintenance-done", tall: true)
    }

    /// The controls named here have a name that VoiceOver can say.
    @Test func theRowsHaveNamesForVoiceOver() async throws {
        let (_, m) = try await page()
        // SwiftUI builds its accessibility tree only for a client; this asks for it in the test's own process.
        _ = NSApplication.shared.perform(Selector(("accessibilitySetValue:forAttribute:")),
                                         with: true, with: "AXEnhancedUserInterface")
        let host = NSHostingView(rootView: MaintenanceView(model: m, openMemory: {}))
        let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: 800, height: 2400), styleMask: [.borderless],
                         backing: .buffered, defer: false)
        w.contentView = host
        w.orderFrontRegardless()
        defer { w.orderOut(nil) }
        host.layoutSubtreeIfNeeded()
        var names: Set<String> = []
        func walk(_ node: Any, _ depth: Int) {
            guard depth < 40, let o = node as? NSObject else { return }
            for key in ["accessibilityLabel", "accessibilityTitle"] where o.responds(to: Selector((key))) {
                if let s = o.value(forKey: key) as? String, !s.isEmpty { names.insert(s) }
            }
            guard o.responds(to: Selector(("accessibilityChildren"))) else { return }
            for c in o.value(forKey: "accessibilityChildren") as? [Any] ?? [] { walk(c, depth + 1) }
        }
        let first = MaintenanceText.date(m.snapshots[0].date)
        for _ in 0..<600 where !names.contains(first) {
            try await Task.sleep(for: .milliseconds(10))
            walk(host, 0)
        }
        for task in MaintenanceTask.allCases { #expect(names.contains(MaintenanceText.button(task)), "\(names)") }
        #expect(names.contains(first), "\(names.sorted())")
        #expect(names.contains(MaintenanceText.memoryButton))
    }
}
