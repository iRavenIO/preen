import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The disk map of the folder sizes: pictures at the least window size, in both appearances, and what the tiles
/// say they draw. Nothing here asks the Finder for anything.
@Suite(.serialized) @MainActor
struct DiskMapScreenTests {
    private static let gb: Int64 = 1_000_000_000

    private static func node(_ id: Int, _ parent: Int, _ name: String, _ kind: String = "folder", _ size: Int64,
                             cloud: Int64 = 0, partial: Bool = false, entries: Int64 = 1) -> SizeNode {
        SizeNode(id: id, parent: parent, name: name, kind: kind, onDisk: size, logical: size, cloud: cloud,
                 entries: entries, partial: partial)
    }

    private func page(_ nodes: [SizeNode]) async -> (AppModel, FilesModel) {
        let e = ScreenEngine()
        e.helloResult = Recorded.filesHello
        e.script("scan", Recorded.sizesScan(nodes))
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), home: Recorded.home,
                           ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen("files")
        let m = app.files!
        m.chooseFolder(Recorded.home)
        await m.scan()
        await m.scanSizes()
        return (app, m)
    }

    /// The least window, light and dark.
    private func shot(_ app: AppModel, _ name: String) async throws {
        for dark in [false, true] {
            let view = window(app).frame(width: ScreenPictures.width(Metrics.minWidth), height: Metrics.minHeight)
                .environment(\.colorScheme, dark ? .dark : .light).preferredColorScheme(dark ? .dark : .light)
            var png = Data()
            for _ in 0..<3 {
                let r = ImageRenderer(content: view)
                r.scale = 1
                let cg = try #require(r.cgImage)
                #expect(cg.width == Int(ScreenPictures.width(Metrics.minWidth)) && cg.height == Int(Metrics.minHeight))
                png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
                try await Task.sleep(for: .milliseconds(20))
            }
            #expect(png.count > 10_000)
            try ScreenPictures.write(name, dark ? .dark : .light, png)
        }
    }

    /// The page in an off-screen window of the least size, with what its views report.
    private func host(_ m: FilesModel, _ recorder: FrameRecorder) async throws -> NSWindow {
        _ = NSApplication.shared
        let size = NSSize(width: Metrics.minWidth - Metrics.railWidth, height: Metrics.minHeight)
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: ZStack { Backdrop(); FilesView(model: m) }
            .frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).recordingStill(recorder))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        try await settle(w, recorder)
        return w
    }

    private func click(_ w: NSWindow, _ recorder: FrameRecorder, _ name: String) async throws {
        let f = try #require(recorder.frames[name], "\(name) was not found")
        let h = try #require(w.contentView?.bounds.height)
        try await Mouse.click(w, at: NSPoint(x: f.midX, y: h - f.midY), recorder: recorder)
    }

    /// Every tile that says it draws text has room for that text as SwiftUI sets it, and every tile lies in the map.
    private func checkTiles(_ m: FilesModel, _ recorder: FrameRecorder) throws {
        let map = try #require(recorder.frames["files-map"])
        let items = DiskMapCache().page(m, size: map.size).items
        #expect(!items.isEmpty)
        for i in items {
            let mark = try #require(recorder.marks["files-map-tile:\(i.id)"], "no tile \(i.id)")
            let f = try #require(recorder.frames["files-map-tile:\(i.id)"])
            #expect(map.insetBy(dx: -0.5, dy: -0.5).contains(f), "\(i.name): \(f) outside \(map)")
            #expect(mark == "\(i.kind.rawValue) \(DiskMapTileText.fits(i) ? "text" : "colour")")
            guard mark.hasSuffix("text") else { continue }
            let text = NSHostingView(rootView: VStack(alignment: .leading, spacing: 0) {
                Text(verbatim: i.name).font(Typo.tag)
                Text(verbatim: i.figure).font(Typo.small).monospacedDigit()
            }.lineLimit(1).padding(.horizontal, DiskMapTileText.padX).padding(.vertical, DiskMapTileText.padY).fixedSize())
            #expect((text.fittingSize.width <= i.rect.width + 0.5 || i.rect.width >= DiskMapTileText.cutWidth) && text.fittingSize.height <= i.rect.height + 0.5,
                    "\(i.name): \(text.fittingSize) in \(i.rect.size)")
        }
    }

    private func drawn(_ name: String, _ nodes: [SizeNode]) async throws -> (FilesModel, FrameRecorder) {
        let (app, m) = await page(nodes)
        try await shot(app, name)
        let r = FrameRecorder()
        let w = try await host(m, r)
        w.close()
        return (m, r)
    }

    @Test func aTypicalFolder() async throws {
        let (m, r) = try await drawn("diskmap-typical", Recorded.sizesTree())
        try checkTiles(m, r)
        #expect(r.marks["files-size-shown"] == "map")
        #expect(r.marks["files-map-tile:2"] == "folder text", "\(r.marks)")
        #expect(r.marks["files-map-legend"] == "folder package file rest")
        let line = try #require(r.marks["files-map-line"])
        #expect(line.hasPrefix("Home, at least "), "\(line)")
        #expect((r.frames["files-map"]?.height ?? 0) >= 250)
    }

    @Test func oneGiantAndManySmall() async throws {
        let gb = Self.gb
        let small = (0..<200).map { Self.node($0 + 3, 1, "small \($0)", "file", 20_000_000) }
        let (m, r) = try await drawn("diskmap-giant", [Self.node(1, 0, "Home", "folder", 504 * gb),
                                                   Self.node(2, 1, "Backups", "folder", 500 * gb)] + small)
        try checkTiles(m, r)
        #expect(r.marks["files-map-tile:2"] == "folder text")
        #expect(r.marks["files-map-tile:-1"]?.hasPrefix("rest ") == true, "\(r.marks)")
    }

    @Test func deepAndHostileNames() async throws {
        let long = String(repeating: "Averyveryveryverylongname", count: 7)
        let hostile = "Invoice\u{202E}gpj.exe\nSecond line\u{7}"
        var nodes = [Self.node(1, 0, "Home", "folder", 90 * Self.gb)]
        for d in 2...6 { nodes.append(Self.node(d, d - 1, "level \(d) \(long)", "folder", 90 * Self.gb)) }
        nodes += [Self.node(7, 6, hostile, "folder", 50 * Self.gb), Self.node(8, 6, long, "file", 30 * Self.gb),
                  Self.node(9, 6, "a/b", "package", 10 * Self.gb), Self.node(10, 7, "in", "file", 50 * Self.gb)]
        let (app, m) = await page(nodes)
        for _ in 2...6 { m.openSize(try #require(m.shownSizeChildren.first)) }
        try await shot(app, "diskmap-hostile")
        let r = FrameRecorder()
        let w = try await host(m, r)
        w.close()
        try checkTiles(m, r)
        #expect(r.marks["files-map-tile:8"] == "file text", "\(r.marks)")
        let items = DiskMapCache().page(m, size: CGSize(width: 600, height: 300)).items
        #expect(items.allSatisfy { !$0.name.contains("\u{202E}") && !$0.name.contains("\n") })
        #expect(items.first { $0.id == 7 }?.finderPath == nil && items.first { $0.id == 9 }?.finderPath == nil)
    }

    @Test func aPartialFolderWithItemsInICloud() async throws {
        let gb = Self.gb
        let (m, r) = try await drawn("diskmap-partial", [
            Self.node(1, 0, "Home", "folder", 30 * gb, partial: true), Self.node(2, 1, "Photos", "folder", 30 * gb, partial: true),
            Self.node(3, 1, "cloud.mov", "file", 0, cloud: 4 * gb), Self.node(4, 1, "other.mov", "file", 0, cloud: gb),
            Self.node(5, 1, "empty", "file", 0), Self.node(6, 1, "Disk", "folder", 0, partial: true),
            Self.node(7, 1, "", "smaller", 0, cloud: gb, entries: 38)])
        try checkTiles(m, r)
        #expect(r.marks["files-map-notshown"] == "Not on the map: 1 item that takes no extra space, 2 items only in iCloud, "
            + "1 item could not be measured, 38 smaller items take no space on this Mac.", "\(r.marks)")
        #expect(r.marks["files-map-line"]?.contains("at least") == true)
    }

    @Test func aFolderWithNothingOnDiskShowsTheList() async throws {
        let (m, r) = try await drawn("diskmap-empty", [
            Self.node(1, 0, "Home", "folder", 0), Self.node(2, 1, "empty", "file", 0),
            Self.node(3, 1, "cloud.mov", "file", 0, cloud: Self.gb)])
        #expect(r.marks["files-size-shown"] == "list" && r.frames["files-map"] == nil)
        #expect(r.frames["files-size-nomap"] != nil && r.frames["files-size-row:2"] != nil)
        #expect(m.preferences.sizesView == .map)
    }

    @Test func aFolderWithoutItemsSaysItIsEmpty() async throws {
        let (_, r) = try await drawn("diskmap-no-items", [Self.node(1, 0, "Home", "folder", 0)])
        #expect(r.frames["files-map"] == nil && r.frames["files-size-nomap"] == nil)
    }

    @Test func aFolderThatCouldNotBeReadSaysSo() async throws {
        let (_, r) = try await drawn("diskmap-unread", [
            Self.node(1, 0, "Home", "folder", 0, partial: true), Self.node(2, 1, "Disk", "folder", 0, partial: true)])
        #expect(r.marks["files-size-nomap"] == DiskMapText.notMeasured, "\(r.marks)")
    }

    /// VoiceOver hears a button only where a click does something.
    @Test func onlyAFolderThatOpensAndTheRestAreButtons() async throws {
        let (_, m) = await page(Recorded.sizesTree())
        _ = NSApplication.shared.perform(Selector(("accessibilitySetValue:forAttribute:")),
                                         with: true, with: "AXEnhancedUserInterface")
        let r = FrameRecorder()
        let w = try await host(m, r)
        defer { w.close() }
        var roles: [String: String] = [:]
        func walk(_ node: Any, _ depth: Int) {
            guard depth < 40, let o = node as? NSObject else { return }
            if o.responds(to: Selector(("accessibilityLabel"))), o.responds(to: Selector(("accessibilityRole"))),
               let label = o.value(forKey: "accessibilityLabel") as? String, label.contains("of this folder") {
                roles[String(label.prefix { $0 != "," })] = o.value(forKey: "accessibilityRole") as? String ?? ""
            }
            guard o.responds(to: Selector(("accessibilityChildren"))) else { return }
            for c in o.value(forKey: "accessibilityChildren") as? [Any] ?? [] { walk(c, depth + 1) }
        }
        let host = try #require(w.contentView)
        for _ in 0..<600 where roles["Xcode.app"] == nil {
            try await Task.sleep(for: .milliseconds(10))
            walk(host, 0)
        }
        let button = NSAccessibility.Role.button.rawValue
        #expect(roles["Movies"] == button, "\(roles)")
        #expect(roles["38 more items"] == button, "\(roles)")
        #expect(roles["Xcode.app"] != nil && roles["Xcode.app"] != button, "\(roles)")
        #expect(roles["Windows.iso"] != nil && roles["Windows.iso"] != button, "\(roles)")
    }

    @Test func manyChildrenAtTheLeastSize() async throws {
        let many = (0..<5000).map { Self.node($0 + 2, 1, "item \($0)", "folder", Int64(5000 - $0) * 1_000_000) }
        let (m, r) = try await drawn("diskmap-least", [Self.node(1, 0, "Home", "folder", 13 * Self.gb)] + many)
        try checkTiles(m, r)
        #expect(r.marks.keys.filter { $0.hasPrefix("files-map-tile:") }.count <= 60)
    }

    @Test func aClickOpensAFolderAndTheRestShowsTheList() async throws {
        let (_, m) = await page(Recorded.sizesTree())
        let r = FrameRecorder()
        let w = try await host(m, r)
        defer { w.close() }
        try await click(w, r, "files-map-tile:3")
        #expect(m.shownSizeFolder?.name == "Movies")
        try await click(w, r, "files-size-back")
        #expect(m.shownSizeFolder?.name == "Home")
        try await click(w, r, "files-map-tile:4")
        #expect(m.shownSizeFolder?.name == "Home", "a package does not open")
        try await click(w, r, "files-map-tile:-1")
        #expect(m.preferences.sizesView == .map, "the remembered choice stays")
        try await settle(w, r)
        #expect(r.marks["files-size-shown"] == "list")
        m.openSize(try #require(m.shownSizeChildren.first { $0.name == "Movies" }))
        #expect(m.shownSizesView == .map, "another folder shows its map")
        m.sizeGoBack()
        try await settle(w, r)
        try await click(w, r, "files-size-view:list")
        #expect(m.preferences.sizesView == .list)
        try await settle(w, r)
        try await click(w, r, "files-size-view:map")
        #expect(m.shownSizesView == .map)
        #expect(m.preferences.sizesView == .map)
    }

    private func luminance(_ hex: UInt32) -> Double {
        let c = [16, 8, 0].map { shift -> Double in
            let v = Double((hex >> shift) & 0xFF) / 255
            return v <= 0.04045 ? v / 12.92 : pow((v + 0.055) / 1.055, 2.4)
        }
        return 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2]
    }

    @Test func textIsReadableOnEveryTileColour() {
        func contrast(_ a: UInt32, _ b: UInt32) -> Double {
            let l = [luminance(a), luminance(b)].sorted()
            return (l[1] + 0.05) / (l[0] + 0.05)
        }
        for k in DiskMapKind.allCases {
            #expect(contrast(0x24102F, Kind.map(k).groundHex.light) >= 4.5, "\(k) light")
            #expect(contrast(0xF5EFF7, Kind.map(k).groundHex.dark) >= 4.5, "\(k) dark")
        }
    }
}
