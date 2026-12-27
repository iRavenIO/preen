import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The rules every page keeps, on the Large Files screen: nothing wider than the window, the main button whole, names
/// for the controls, and longer words.
@Suite(.serialized) @MainActor
struct FilesPagesTests {
    private func page(_ items: [ItemBody], developer: Bool = false, clock: TestClock? = nil) async throws -> (ScreenEngine, AppModel, FilesModel) {
        let e = ScreenEngine()
        e.helloResult = Recorded.filesHello
        e.script("scan", Recorded.filesScan(items, notes: Recorded.duplicatesNotes))
        let app = AppModel(client: e, now: { clock?.date ?? Recorded.now }, preferences: Preferences(store: MemoryPreferenceStore()),
                           home: Recorded.home, ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen("files")
        app.files!.preferences.developerMode = developer
        app.files!.chooseFolder("\(Recorded.home)/Movies")
        await app.files!.scan()
        return (e, app, app.files!)
    }

    private func frames(_ app: AppModel, width: CGFloat, until: String, long: Bool) async throws -> [String: CGRect] {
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
        for width in [Metrics.minWidth, 900, 1600] {
            for long in [false, true] {
                let found = try await frames(app, width: width, until: button, long: long)
                for (name, f) in found where name.hasPrefix("files-") {
                    #expect(f.minX >= -0.5 && f.maxX <= width + 0.5, "\(name) at \(width), long \(long): \(f)")
                }
                let main = try #require(found[button])
                #expect(main.width > 40 && main.maxY <= Metrics.minHeight, "\(main) at \(width)")
            }
        }
    }

    private func keepLong(_ name: String, _ app: AppModel) throws {
        let width = ScreenPictures.width(Metrics.minWidth)
        try ScreenPictures.keep(name, view: window(app).longWords().frame(width: width, height: Metrics.minHeight))
    }

    @Test func theListsFitTheWindow() async throws {
        let (_, app, m) = try await page(Recorded.filesMix())
        m.toggle(try #require(m.items.first { m.canSelect($0) }))
        try await checkWidths(app, "files-clean")
        try keepLong("long-files-list", app)

        let (_, downloads, d) = try await page(Recorded.downloadsMix())
        d.list = .downloads
        try await checkWidths(downloads, "files-clean")
        try keepLong("long-files-downloads", downloads)

        let (_, copies, c) = try await page(Recorded.duplicatesMix())
        await c.scanDuplicates()
        c.openDuplicateGroup = "g-film"
        try await checkWidths(copies, "files-clean")
        try keepLong("long-files-duplicates", copies)
    }

    @Test func theSizesAndTheStartFitTheWindow() async throws {
        let e = ScreenEngine()
        e.helloResult = Recorded.filesHello
        e.script("scan", Recorded.sizesScan())
        let app = AppModel(client: e, now: { Recorded.now }, preferences: Preferences(store: MemoryPreferenceStore()),
                           home: Recorded.home, ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen("files")
        let m = app.files!
        m.chooseFolder(Recorded.home)
        try await checkWidths(app, "files-scan")
        try keepLong("long-files-start", app)
        await m.scan()
        await m.scanSizes()
        m.preferences.sizesView = .list
        try await checkWidths(app, "files-back")
        try keepLong("long-files-sizes", app)
        m.preferences.sizesView = .map
        try await checkWidths(app, "files-back")
        try keepLong("long-files-map", app)
    }

    @Test func theQuestionFitsTheWindow() async throws {
        let (e, app, m) = try await page(Recorded.filesMix())
        for id in ["film", "zip"] { m.toggle(try #require(m.items.first { $0.id == id })) }
        e.script("plan", [Recorded.filesPlan(["film", "zip"], onDisk: 5_020_000_000, frees: 5_020_000_000)])
        await m.clean()
        try await checkWidths(app, "files-confirm")
        try keepLong("long-files-confirm", app)
    }

    @Test func theButtonSaysWhatItDoesWithItsSize() {
        #expect(FilesText.trashButton(count: 0, bytes: 0, dryRun: false) == "Move to Trash")
        #expect(FilesText.trashButton(count: 0, bytes: 0, dryRun: true) == "Dry Run")
        #expect(FilesText.trashButton(count: 2, bytes: 2_190_000_000, dryRun: false) == "Move \(SizeText.format(2_190_000_000)) to Trash")
        #expect(FilesText.trashButton(count: 2, bytes: 2_190_000_000, dryRun: true) == "Dry Run \(SizeText.format(2_190_000_000))")
    }

    @Test func aDryRunOffersTheRealOne() async throws {
        let clock = TestClock()
        let (e, app, m) = try await page(Recorded.filesMix(), developer: true, clock: clock)
        m.dryRun = true
        m.toggle(try #require(m.items.first { $0.id == "film" }))
        e.script("plan", [Recorded.filesPlan(["film"], onDisk: 4_200_000_000, frees: 4_200_000_000)])
        e.script("execute", Recorded.filesRun(["film"], dry: true))
        await m.clean()
        clock.advance(1); m.refreshArming()
        await m.confirm()
        guard case .done(let report) = m.state else { Issue.record("\(m.state)"); return }
        #expect(report.dryRun)
        try await snapshot("files-05c-done-dry-run", window(app))
    }

    /// The controls of the list and of the map say their names.
    @Test func controlsHaveNames() async throws {
        let (_, _, m) = try await page(Recorded.filesMix())
        let found = try await names(FilesListView(model: m), until: "Move to Trash")
        for name in ["Back", "Move to Trash", "Holiday 2023.mov"] { #expect(found.contains(name), "\(name): \(found.sorted())") }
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
        for _ in 0..<600 where !found.contains(until) {
            try await Task.sleep(for: .milliseconds(10))
            walk(host, 0)
        }
        return found
    }
}
