import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Kept files on the Protection page, firewall rules that cannot be read, the day of a blocked request and the menu
/// of a row of Files, in off-screen windows with a scripted engine.
@Suite(.serialized) @MainActor
struct KeptFilesAndRowsScreenTests {
    private let recorder = FrameRecorder()
    private let kept = ProtectKeepEntry(sha256: String(repeating: "a", count: 64), path: "/Users/t/Downloads/tool.app")
    private let rule = ProtectKeepEntry(key: "adware.example:extension-id")

    private func host(_ view: some View, size: NSSize = NSSize(width: 1000, height: 1200)) async throws -> NSWindow {
        _ = NSApplication.shared
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).recordingStill(recorder).preferredColorScheme(.dark))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(350))
        try await settle(w, recorder)
        return w
    }

    private func waitFor(_ what: String, _ cond: () -> Bool) async throws {
        try await waitUntil(what) { cond() }
    }

    private func point(_ w: NSWindow, _ name: String) async throws -> NSPoint {
        try await waitFor(name) { recorder.frames[name] != nil }
        let r = try #require(recorder.frames[name], "\(name) was not drawn")
        let h = try #require(w.contentView?.bounds.height)
        return NSPoint(x: r.midX, y: h - r.midY)
    }

    private func click(_ w: NSWindow, _ name: String) async throws {
        try await Mouse.click(w, at: try await point(w, name), recorder: recorder)
        try await Task.sleep(for: .milliseconds(200))
    }

    private func picture(_ name: String, _ view: some View, height: CGFloat) throws {
        guard ScreenPictures.folder != nil else { return }
        for scheme in [ColorScheme.light, .dark] {
            let look = try #require(NSAppearance(named: scheme == .dark ? .darkAqua : .aqua))
            var image: CGImage?
            look.performAsCurrentDrawingAppearance {
                MainActor.assumeIsolated {
                    let r = ImageRenderer(content: ZStack { Backdrop(); view }.frame(width: 880, height: height)
                        .environment(\.staticRender, true).environment(\.renderNow, Recorded.now)
                        .environment(\.colorScheme, scheme))
                    r.scale = 2
                    // Symbols load lazily: the first drawing may differ from the next.
                    _ = r.cgImage
                    image = r.cgImage
                }
            }
            let png = NSBitmapImageRep(cgImage: try #require(image)).representation(using: .png, properties: [:])
            try ScreenPictures.write(name, scheme == .dark ? .dark : .light, try #require(png))
        }
    }

    private func keepsDone(_ entries: [ProtectKeepEntry], removed: Bool? = nil) -> [ScreenEngine.Step] {
        [.event(.protectIgnoreDone(ProtectIgnoreDoneEvent(requestID: "x", removed: removed, entries: entries)))]
    }

    @Test func keptFilesOfAScanAreListedAndStopBeingKept() async throws {
        let e = ScreenEngine()
        e.scriptEach("protect_ignore", [keepsDone([kept, rule]), keepsDone([rule], removed: true)])
        let (_, m) = await ProtectionScenes.app(e)
        let w = try await host(ProtectionView(model: m)); defer { w.close() }
        try await waitFor("the row") { recorder.marks["found-kept-files"] == "2" }
        #expect(recorder.frames["keep-stop:\(kept.path)"] == nil, "closed at first")
        try await click(w, "found-kept-files")
        _ = try await point(w, "keep-stop:\(kept.path)")
        try await click(w, "keep-stop:\(kept.path)")
        try await waitFor("the line") { recorder.marks["protection-kept-line"] == ProtectText.stoppedKeeping }
        #expect(m.keepList == [rule] && recorder.marks["found-kept-files"] == "1")
        #expect(e.requestTypes.filter { $0 == "protect_ignore" }.count == 2)
    }

    @Test func keptFilesPictures() async throws {
        let e = ScreenEngine()
        e.script("protect_ignore", keepsDone([kept, rule]))
        let (_, m) = await ProtectionScenes.app(e)
        await m.loadKeepList()
        try picture("kept-row", ProtectionView(model: m), height: 900)
        m.showsKept = true
        try picture("kept-open", ProtectionView(model: m), height: 900)
    }

    @Test func noKeptFilesMeansNoRow() async throws {
        let e = ScreenEngine()
        e.script("protect_ignore", keepsDone([]))
        let (_, m) = await ProtectionScenes.app(e)
        let w = try await host(ProtectionView(model: m)); defer { w.close() }
        try await waitFor("the list to be read") { e.requestTypes.contains("protect_ignore") }
        try await Task.sleep(for: .milliseconds(200))
        #expect(recorder.marks["found-kept-files"] == nil && recorder.marks["protection-kept-line"] == nil)
    }

    private func firewall(_ words: String) async -> FirewallModel {
        let e = ScreenEngine()
        e.script("fw_list", [.event(.error(ErrorEvent(requestID: "x", code: "fw-failed",
                                                     message: "The firewall did not answer: " + words)))])
        let m = FirewallModel(client: e, ownerCheck: UIOwnerCheck())
        await m.load()
        return m
    }

    @Test func rulesThatCannotBeReadHaveTheWarningLook() async throws {
        let m = await firewall("the helper said: the firewall rules could not be read")
        let w = try await host(FirewallView(model: m)); defer { w.close() }
        try await waitFor("the banner") { recorder.marks["fw-unreadable"] == "warning" }
    }

    @Test func aHelperThatDoesNotAnswerHasNoWarning() async throws {
        let m = await firewall("the helper did not answer")
        let w = try await host(FirewallView(model: m)); defer { w.close() }
        _ = try await point(w, "firewall-try-again")
        #expect(recorder.marks["fw-unreadable"] == nil)
    }

    private func requests() -> [NetRequest] {
        [0, 1, 4].map { days in
            NetRequest(seq: days + 1, at: Recorded.now.addingTimeInterval(-Double(days) * 86_400),
                       host: "ads.tracker.example", ip: "203.0.113.1", blocked: true)
        }
    }

    @Test func aBlockedRequestOfAnEarlierDaySaysItsDay() async throws {
        let rows = requests()
        let view = VStack(alignment: .leading, spacing: Gap.s) {
            ForEach(rows, id: \.seq) { FirewallBlockedRequestRow(request: $0) }
        }.padding(Gap.xl)
        let w = try await host(view); defer { w.close() }
        try await waitFor("the rows") { recorder.marks["fw-blocked-req:5"] != nil }
        for r in rows {
            let shown = NetworkText.when(r.at, now: Recorded.now)
            #expect(recorder.marks["fw-blocked-req:\(r.seq)"]?.hasPrefix(shown + "|") == true)
        }
        #expect(recorder.marks["fw-blocked-req:2"]?.hasPrefix("Yesterday, ") == true)
        try picture("blocked-requests", view, height: 200)
    }

    /// The titles of the menu a right click at the middle of `name` would open. The menu is not shown.
    private func menu(_ w: NSWindow, _ name: String) async throws -> [String] {
        let p = try await point(w, name)
        let event = try #require(NSEvent.mouseEvent(with: .rightMouseDown, location: p, modifierFlags: [], timestamp: 0,
                                                    windowNumber: w.windowNumber, context: nil, eventNumber: 0,
                                                    clickCount: 1, pressure: 1))
        var view = w.contentView?.hitTest(p)
        while let v = view {
            if let m = v.menu(for: event) { return m.items.map(\.title) }
            view = v.superview
        }
        return []
    }

    @Test func rowsOfLargeFilesAndDuplicatesOfferShowInFinder() async throws {
        let e = ScreenEngine()
        e.helloResult = Recorded.filesHello
        e.script("scan", Recorded.filesScan(Recorded.duplicatesMix(), notes: Recorded.duplicatesNotes))
        let app = AppModel(client: e, preferences: uiDevPrefs(), home: Recorded.home, ownerCheck: UIOwnerCheck())
        await app.start()
        let m = try #require(app.files)
        m.chooseFolder("\(Recorded.home)/Movies")
        await m.scan()
        let large = try await host(FilesView(model: m)); defer { large.close() }
        let first = try #require(m.rows.first)
        #expect(try await menu(large, "files-row:\(first.id)") == ["Copy Path", "Show in Finder"])
        await m.scanDuplicates()
        m.openDuplicateGroup = "g-film"
        try await settle(large, recorder)
        #expect(try await menu(large, "files-dup-row:m2") == ["Copy Path", "Show in Finder"])
    }
}
