import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The Extensions page at the least window size, with made plug-ins and extensions.
@Suite(.serialized) @MainActor
struct ExtensionsScreenTests {
    private static let long = String(repeating: "Averyveryveryverylongname", count: 7)
    private static let hostile = "Invoice\u{202E}gpj.exe\nSecond line\u{0007}"

    private static func row(_ id: String, _ kind: String, _ name: String, app: String = "", browser: String = "",
                            profile: String = "", state: String = "on", canSwitch: Bool = false, flag: String = "") -> [String: Any] {
        ["id": id, "kind": kind, "name": name, "version": "3.2.1", "developer": "ABCDE12345: Example Software Ltd",
         "app": app, "browser": browser, "profile": profile, "state": state, "can_switch": canSwitch, "flag": flag]
    }

    static var rows: [[String: Any]] {
        [row("q", "quick-look", "Markdown preview", app: "/Applications/Reader.app", canSwitch: true),
         row("f", "finder", "Cloud badges", app: "/Applications/Reader.app", state: "off", canSwitch: true),
         row("s", "share", "Send to notes", app: "/Applications/Notes Helper.app", state: "unknown", canSwitch: true),
         row("c1", "browser", "Ad blocker", browser: "Chrome", profile: "Profile 1", state: "unknown"),
         row("c2", "browser", "Coupon finder", browser: "Chrome", profile: "Profile 1", state: "unknown", flag: "adware"),
         row("w", "browser", "Password filler", app: "/Applications/Vault.app", browser: "Safari")]
    }

    private static func plugIn(_ id: String, _ name: String, _ kind: String = "quick-look", all: Bool = false,
                               needsHelper: Bool = false) -> ItemBody {
        let folder = all ? "/Library/QuickLook" : "/Users/example/Library/QuickLook"
        var i = ItemBody(id: id, path: "\(folder)/\(id).qlgenerator", rule: "extensions.plug-ins", module: "extensions",
                         group: "plug-ins", title: "Plug-ins", risk: "never-auto", remove: "trash", sizeOnDisk: 3_400_000,
                         blocked: needsHelper ? "needs-admin" : "", label: name, needsHelper: needsHelper)
        i.kind = kind; i.version = "1.4"; i.developer = "Not signed"
        return i
    }

    static var plugIns: [ItemBody] {
        [plugIn("p1", "Video thumbnails"), plugIn("p2", "Old printer pane", "preference-pane"),
         plugIn("p3", "Sound driver", "audio-driver", all: true, needsHelper: true)]
    }

    private static func event(_ object: [String: Any]) -> ScreenEngine.Step {
        .event(try! EngineEvent.decode(line: try! JSONSerialization.data(withJSONObject: object)))
    }

    func page(items: [ItemBody] = plugIns, rows: [[String: Any]] = rows, note: String = "",
                      helper: Bool = false, notes: [NoteBody] = []) async throws -> (AppModel, ModuleModel) {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "s"),
            HelloModule(id: "extensions", title: "Extensions", summary: "s")], capabilities: [extensionsCapability, protectCapability])
        e.script("scan", items.map { .event(.item(ItemEvent(requestID: "x", item: $0))) } + [
            .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", notes: notes,
                groups: [GroupBody(id: "plug-ins", title: "Plug-ins", rules: [], items: items.count, size: 0)], free: FreeBody())))])
        e.script("extensions_list", [Self.event(["type": "extensions_list", "request_id": "x", "extensions": rows, "note": note])])
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen("extensions")
        let m = try #require(app.modules.first { $0.isExtensions })
        await m.scan()
        await m.helperReadinessChanged(ready: helper)
        await m.extensionsList?.readList()
        return (app, m)
    }

    /// At the least window size, or `tall`: as high as the whole page, so a picture shows what is below the fold.
    private func shot(_ app: AppModel, _ name: String, tall: Bool = false) throws {
        for dark in [false, true] {
            let framed: AnyView = tall
                ? AnyView(window(app).environment(\.staticFullHeight, true).environment(\.windowWidth, ScreenPictures.width(Metrics.minWidth)).frame(width: ScreenPictures.width(Metrics.minWidth))
                    .frame(minHeight: Metrics.minHeight).fixedSize(horizontal: false, vertical: true))
                : AnyView(window(app).frame(width: ScreenPictures.width(Metrics.minWidth), height: Metrics.minHeight))
            let r = ImageRenderer(content: framed
                .environment(\.colorScheme, dark ? .dark : .light).preferredColorScheme(dark ? .dark : .light))
            r.scale = 1
            let cg = try #require(r.cgImage)
            #expect(cg.width == Int(ScreenPictures.width(Metrics.minWidth)) && (tall ? cg.height >= Int(Metrics.minHeight) : cg.height == Int(Metrics.minHeight)))
            let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
            #expect(png.count > 10_000)
            try ScreenPictures.write(name, dark ? .dark : .light, png)
        }
    }

    @Test func theFullPageWithANoteAndAFlag() async throws {
        let (app, m) = try await page(note: "Some extensions of apps could not be read.")
        #expect(m.items.count == 3 && m.selected.isEmpty && m.extensionsList?.rows.count == 6)
        try shot(app, "extensions-least")
        try shot(app, "extensions-full", tall: true)
    }

    @Test func thePageWithNothingFound() async throws {
        let (app, _) = try await page(items: [], rows: [])
        try shot(app, "extensions-empty")
    }

    @Test func thePageWithAReadyHelperAndASelection() async throws {
        let (app, m) = try await page(items: [Self.plugIn("p1", "Video thumbnails")], helper: true)
        m.toggle(m.items[0])
        #expect(m.selectedCount == 1)
        try shot(app, "extensions-selected")
    }

    @Test func longAndHostileNames() async throws {
        let (app, m) = try await page(
            items: [Self.plugIn("p1", Self.long), Self.plugIn("p2", Self.hostile)],
            rows: [Self.row("q", "quick-look", Self.long, app: "/Applications/\(Self.long).app", canSwitch: true),
                   Self.row("c", "browser", Self.hostile, browser: "Chrome", profile: Self.long, state: "unknown", flag: "malware")])
        #expect(!ExtensionsText.plugInName(m.items[1]).contains("\u{202E}"))
        #expect(m.extensionsList?.rows.last?.name.contains("\n") == false)
        try shot(app, "extensions-names", tall: true)
    }

    @Test func fiveHundredRows() async throws {
        let (app, m) = try await page(
            items: (0..<250).map { Self.plugIn("p\($0)", "Plug-in \($0)") },
            rows: (0..<250).map { Self.row("q\($0)", "quick-look", "Extension \($0)", app: "/Applications/A\($0 / 10).app", canSwitch: true) })
        #expect(m.items.count == 250 && m.extensionsList?.rows.count == 250)
        try shot(app, "extensions-500")
    }

    @Test func theConfirmationStatesTheNote() async throws {
        let e = "Sound may stop until you log out and in again."
        let preview = PrivacyPreview(plan: PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: [AcceptedBody(item: "p1", action: "trash", notes: [e])]),
            items: ["p1": Self.plugIn("p1", "Video thumbnails")], permanent: false, ownerNames: [], plugIns: true)
        #expect(preview.title == "Remove this plug-in?" && preview.notes.map(\.text) == [e])
        let (_, m) = try await page()
        let r = ImageRenderer(content: PrivacySheetView(model: m, preview: preview)
            .frame(width: ScreenPictures.width(Metrics.minWidth), height: Metrics.minHeight))
        r.scale = 1
        #expect(r.cgImage != nil)
    }

    private static var reviewed: [ItemBody] {
        var blocked = plugIn("b1", "Somebody else's driver", "audio-driver", all: true)
        blocked.blocked = "owner-unexpected"; blocked.blockedBy = "It belongs to another account."
        return [plugIn("p1", "Video thumbnails"), blocked]
    }

    private static var reviewedRows: [[String: Any]] {
        [row("d", "quick-look", "Never chosen", app: "/Applications/Reader.app", state: "default", canSwitch: true),
         row("q", "quick-look", "Markdown preview", app: "/Applications/Reader.app", canSwitch: true),
         row("w", "browser", "Page tools", app: "/Applications/Vault.app", browser: "Safari", state: "unknown")]
    }

    /// The names VoiceOver can say and the marks of the page as it is drawn in a window.
    private func drawn(_ app: AppModel, _ m: ModuleModel, until: String) async throws -> (names: Set<String>, marks: [String: String]) {
        _ = NSApplication.shared.perform(Selector(("accessibilitySetValue:forAttribute:")),
                                         with: true, with: "AXEnhancedUserInterface")
        let recorder = FrameRecorder()
        let host = NSHostingView(rootView: ExtensionsView(model: m, app: app).environment(\.frameRecorder, recorder))
        let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: 800, height: 2400), styleMask: [.borderless],
                         backing: .buffered, defer: false)
        w.contentView = host
        w.orderFrontRegardless()
        defer { w.orderOut(nil) }
        host.layoutSubtreeIfNeeded()
        var names: Set<String> = []
        func walk(_ node: Any, _ depth: Int) {
            guard depth < 40, let o = node as? NSObject else { return }
            for key in ["accessibilityLabel", "accessibilityTitle", "accessibilityValue"] where o.responds(to: Selector((key))) {
                if let s = o.value(forKey: key) as? String, !s.isEmpty { names.insert(s) }
            }
            guard o.responds(to: Selector(("accessibilityChildren"))) else { return }
            for c in o.value(forKey: "accessibilityChildren") as? [Any] ?? [] { walk(c, depth + 1) }
        }
        for _ in 0..<600 where !names.contains(until) {
            try await Task.sleep(for: .milliseconds(10))
            walk(host, 0)
        }
        return (names, recorder.marks)
    }

    @Test func aDefaultRowABlockedRowAndASafariRow() async throws {
        let (app, m) = try await page(items: Self.reviewed, rows: Self.reviewedRows, helper: true)
        let (names, marks) = try await drawn(app, m, until: "Turn On Never chosen")
        for want in ["Turn On Never chosen", "Turn Off Never chosen", ExtensionsText.notSet, "Show App Vault",
                     "It belongs to another account.", "Markdown preview, Quick Look"] {
            #expect(names.contains(want), "\(want): \(names.sorted())")
        }
        #expect(!names.contains("Never chosen, Quick Look"))
        #expect(marks["ext-switch:d"] == "default", "\(marks)")
        #expect(marks["ext-state:w"] == nil && !names.contains(ExtensionsText.notKnown))
        try shot(app, "extensions-more-full", tall: true)
        try shot(app, "extensions-more-least")
    }

    @Test func rowsThatCannotBeReadAreCountedAndLongNamesAreCut() async throws {
        let long = String(repeating: "\u{6F22}", count: 200)
        var broken = Self.row("x", "finder", "x"); broken["id"] = 7
        let (app, m) = try await page(items: [], rows: [Self.row("q", "quick-look", long, app: "/Applications/R.app", canSwitch: true), broken])
        #expect(m.extensionsList?.rows.count == 1 && m.extensionsList?.dropped == 1)
        let (_, marks) = try await drawn(app, m, until: "Show app R")
        #expect(marks["extensions-dropped"] == "1", "\(marks)")
        try shot(app, "extensions-more-long")
    }

    /// A note about a folder that was not read stands in place of "nothing was found".
    @Test func theEmptyLineNeedsNoRowAndNoNote() async throws {
        let (app, m) = try await page(items: [], rows: [])
        let (_, empty) = try await drawn(app, m, until: "Scan Again")
        #expect(empty["extensions-plugins"] == "empty", "\(empty)")
        let (app2, noted) = try await page(items: [], rows: [], notes: [NoteBody(rule: "extensions.plug-ins", path: "/Library/QuickLook", reason: "no-access")])
        let (_, marks) = try await drawn(app2, noted, until: "Scan Again")
        #expect(noted.listedNotes.count == 1 && marks["extensions-plugins"] == nil, "\(marks)")
        #expect(marks["extensions-no-access"] == ExtensionsText.plugInsNeedAccess, "\(marks)")
        try shot(app2, "extensions-more-note")
    }

    /// The controls named here have a name that VoiceOver can say.
    @Test func theRowsHaveNamesForVoiceOver() async throws {
        let (app, m) = try await page()
        // SwiftUI builds its accessibility tree only for a client; this asks for it in the test's own process.
        _ = NSApplication.shared.perform(Selector(("accessibilitySetValue:forAttribute:")),
                                         with: true, with: "AXEnhancedUserInterface")
        let host = NSHostingView(rootView: ExtensionsView(model: m, app: app))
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
        for _ in 0..<600 where !names.contains("Markdown preview, Quick Look") {
            try await Task.sleep(for: .milliseconds(10))
            walk(host, 0)
        }
        for want in ["Markdown preview, Quick Look", "Check Again Send to notes", "Show App Reader", "Video thumbnails"] {
            #expect(names.contains(want), "\(want): \(names.sorted())")
        }
    }
}
