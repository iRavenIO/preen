import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The list pages (Apps, Extensions, Updates) at the least and at a wide window: the main button is whole, no control
/// is wider than the window, the controls have names, and the search and sort act. Made data only.
@Suite(.serialized) @MainActor
struct ListPagesTests {
    private func apps() async throws -> (AppModel, ModuleModel) {
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello)
        let app = AppModel(client: e, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = "applications"
        let m = try #require(app.selectedModule)
        await m.scan()
        m.openReview(group: "installed-apps")
        return (app, m)
    }

    private func extensions() async throws -> (AppModel, ModuleModel) { try await ExtensionsScreenTests().page() }

    private func updates() async throws -> (AppModel, UpdatesModel) {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "s")], capabilities: [updatesCheckCapability, updateInstallCapability])
        func row(_ id: String, _ name: String, _ state: String, _ size: Int) -> [String: Any] {
            ["id": id, "name": name, "path": "/Applications/\(id).app", "version": "1.0", "new_version": "2.0",
             "source": state == "store" ? "store" : "sparkle", "state": state, "size": size]
        }
        let list: [String: Any] = ["type": "updates", "request_id": "x", "cut": false, "checked_at": "", "apps": [
            row("a", "Reader", "newer", 12_000_000), row("b", "Writer of very long letters to every person", "newer", 90_000_000),
            row("g", "Notes", "store", 1_000_000)]]
        e.script("updates_check", [.event(try EngineEvent.decode(line: JSONSerialization.data(withJSONObject: list)))])
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen(updatesPageID)
        let m = try #require(app.updates)
        await m.check()
        return (app, m)
    }

    /// Lays the window out off screen and returns where its parts are.
    private func frames(_ app: AppModel, width: CGFloat, until: String, long: Bool = false) async throws -> [String: CGRect] {
        _ = NSApplication.shared
        let recorder = FrameRecorder()
        let root = window(app).environment(\.frameRecorder, recorder).environment(\.windowWidth, width)
        let view = long ? AnyView(root.longWords()) : AnyView(root)
        let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: width, height: Metrics.minHeight),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.contentView = NSHostingView(rootView: view.frame(width: width, height: Metrics.minHeight))
        w.orderFrontRegardless()
        defer { w.orderOut(nil) }
        try await waitUntil(until) { recorder.frames[until] != nil }
        try await settle(w, recorder)
        return recorder.frames
    }

    private func checkWidths(_ app: AppModel, _ button: String) async throws {
        for width in [Metrics.minWidth, 1600] {
            for long in [false, true] {
                let found = try await frames(app, width: width, until: button, long: long)
                for (name, f) in found {
                    #expect(f.minX >= -0.5 && f.maxX <= width + 0.5, "\(name) at \(width), long \(long): \(f)")
                }
                let main = try #require(found[button])
                #expect(main.width > 40 && main.maxX <= width && main.maxY <= Metrics.minHeight, "\(main) at \(width)")
            }
        }
    }

    @Test func appsFitTheWindow() async throws {
        let (app, m) = try await apps()
        m.expandedApps = [try #require(m.appRows.first).id]
        try await checkWidths(app, "apps-main-button")
    }

    @Test func extensionsFitTheWindow() async throws {
        let (app, m) = try await extensions()
        m.toggle(try #require(m.items.first { m.canSelect($0) }))
        try await checkWidths(app, "extensions-remove")
    }

    @Test func updatesFitTheWindow() async throws {
        let (app, _) = try await updates()
        try await checkWidths(app, "updates-check")
    }

    @Test func updatesAreSearchedAndSorted() async throws {
        let (_, m) = try await updates()
        #expect(m.shown(.newer).map(\.id) == ["a", "b"])
        m.sort = .size
        #expect(m.shown(.newer).map(\.id) == ["b", "a"])
        m.query = "read"
        #expect(m.shown(.newer).map(\.id) == ["a"])
        m.query = "nothing"
        #expect(m.shown(.newer).isEmpty && m.shown(.store).isEmpty)
        #expect(m.rows(.newer).first?.source == "sparkle")
    }

    @Test func picturesWithLongWords() async throws {
        let width = ScreenPictures.width(Metrics.minWidth)
        for (name, app) in [("long-apps-long", try await apps().0), ("long-extensions-long", try await extensions().0),
                            ("long-updates-long", try await updates().0)] {
            try ScreenPictures.keep(name, view: window(app).longWords().frame(width: width, height: Metrics.minHeight))
        }
    }

    /// The buttons, ticks and fields of the Apps and Updates pages have names that VoiceOver can say.
    @Test func controlsHaveNames() async throws {
        let (_, m) = try await apps()
        let appNames = try await names(AppsReviewView(model: m), until: "Uninstall")
        for row in m.appRows {
            #expect(appNames.contains("Reset \(row.name)") && appNames.contains("Uninstall \(row.name)"), "\(appNames.sorted())")
        }
        let (_, u) = try await updates()
        let updateNames = try await names(UpdatesView(model: u), until: "Update Reader")
        #expect(updateNames.contains("Update Reader"), "\(updateNames.sorted())")
    }

    private func names(_ view: some View, until: String) async throws -> Set<String> {
        _ = NSApplication.shared.perform(Selector(("accessibilitySetValue:forAttribute:")),
                                         with: true, with: "AXEnhancedUserInterface")
        let host = NSHostingView(rootView: view)
        let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: 900, height: 2400), styleMask: [.borderless],
                         backing: .buffered, defer: false)
        w.contentView = host
        w.orderFrontRegardless()
        defer { w.orderOut(nil) }
        host.layoutSubtreeIfNeeded()
        var found: Set<String> = []
        func walk(_ node: Any, _ depth: Int) {
            guard depth < 40, let o = node as? NSObject else { return }
            for key in ["accessibilityLabel", "accessibilityTitle"] where o.responds(to: Selector((key))) {
                if let s = o.value(forKey: key) as? String, !s.isEmpty { found.insert(s) }
            }
            guard o.responds(to: Selector(("accessibilityChildren"))) else { return }
            for c in o.value(forKey: "accessibilityChildren") as? [Any] ?? [] { walk(c, depth + 1) }
        }
        for _ in 0..<600 where !found.contains(where: { $0.hasPrefix(until) }) {
            try await Task.sleep(for: .milliseconds(10))
            walk(host, 0)
        }
        return found
    }
}
