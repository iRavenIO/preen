import AppKit
import CoreGraphics
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

// Pictures of the Similar photos page at the default and the least window size. The pictures are drawn here and
// handed to the page through its loader, so no file is opened.

private func drawn(_ seed: Int) -> CGImage {
    let c = CGContext(data: nil, width: 299, height: 224, bitsPerComponent: 8, bytesPerRow: 0,
                      space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
    c.setFillColor(CGColor(red: 0.2 + 0.2 * CGFloat(seed % 4), green: 0.45, blue: 0.7, alpha: 1))
    c.fill(CGRect(x: 0, y: 0, width: 299, height: 224))
    c.setFillColor(CGColor(red: 0.95, green: 0.8, blue: 0.3, alpha: 1))
    c.fillEllipse(in: CGRect(x: 60 + seed * 7, y: 60, width: 90, height: 90))
    return c.makeImage()!
}

private func picture(_ id: String, _ name: String, live: Bool = false, locked: String = "") -> ItemBody {
    var f = FilesFields()
    f.kind = "image"; f.live = live; f.locked = locked; f.modified = "2026-01-01T00:00:00Z"
    f.fileID = PictureFileID(device: 1, inode: 1, size: 3_000_000, ctimeNs: 1)
    return ItemBody(id: id, path: "\(Recorded.home)/Pictures/\(name)", rule: "files.similar-photos", module: "files",
                    group: "similar-photos", title: name, risk: "never-auto", remove: "trash", preselected: false,
                    sizeOnDisk: 3_000_000, nominalSize: 3_000_000, lastUsed: f.modified, files: f)
}

@Suite(.serialized) @MainActor
struct FilesSimilarScreenTests {
    private let longName = "A very long name of a holiday picture that goes on and on and on, taken in the summer of 2023.heic"

    private func page() async throws -> (AppModel, FilesModel) {
        let e = ScreenEngine()
        var hello = Recorded.filesHello
        hello.capabilities = [similarPhotosCapability]
        e.helloResult = hello
        let items = [picture("a", longName, live: true), picture("b", "IMG_0002.jpg"), picture("c", "IMG_0003.jpg", locked: "locked"),
                     picture("d", "IMG_0004.png"), picture("e", "IMG_0005.png"), picture("f", "IMG_0006.jpg"),
                     picture("g", "IMG_0007.jpg")]
        e.script("scan", Recorded.filesScan(items, notes: []))
        let app = AppModel(client: e, now: { Recorded.now }, preferences: Preferences(store: MemoryPreferenceStore()),
                           home: Recorded.home, ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen("files")
        let m = app.files!
        m.chooseFolder("\(Recorded.home)/Pictures")
        await m.scan()
        m.list = .similar
        m.pictureLoad = { drawn(Int($0.id.unicodeScalars.first!.value) % 5) }
        m.thumbnails = PictureThumbnails(load: m.pictureLoad)
        return (app, m)
    }

    private func results(_ m: FilesModel) async throws {
        m.similarGroups = [
            // Two sets of equal files in one group, and one picture of its own.
            PictureGroup(members: [("a", 1), ("b", 1), ("f", 2), ("g", 2), ("c", 0)].map {
                PictureMember(id: $0.0, pixelWidth: 4032, pixelHeight: 3024, sameFile: $0.1 > 0, sameSet: $0.1)
            }),
            PictureGroup(members: ["d", "e"].map { PictureMember(id: $0, pixelWidth: 1200, pixelHeight: 900, sameFile: false) }),
        ]
        m.items = m.items.map { var i = $0; if i.id == "a" { i.files.synced = "icloud" }; return i }
        m.similarFailures = [.cloudOnly: 2, .unreadable: 1]
        m.similarStage = .result
        for item in m.similarItems { m.thumbnails.want(try #require(PictureInput(item))) }
        try await waitUntil("the small pictures") { m.thumbnails.isIdle }
    }

    /// Draws the page at a window size; when PREEN_SCREENS_DIR is set, keeps the picture.
    private func shot(_ app: AppModel, _ name: String, width: CGFloat, height: CGFloat, dark: Bool) throws -> Data {
        let r = ImageRenderer(content: window(app).frame(width: width, height: height)
            .environment(\.colorScheme, dark ? .dark : .light).preferredColorScheme(dark ? .dark : .light))
        r.scale = 1
        let cg = try #require(r.cgImage)
        #expect(cg.width == Int(width) && cg.height == Int(height))
        let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
        try ScreenPictures.keep(name, view: window(app).frame(width: width, height: height))
        return png
    }

    @Test func theResultInBothLooks() async throws {
        let (app, m) = try await page()
        try await results(m)
        m.toggleSimilar("b")
        for dark in [true, false] {
            let look = dark ? "dark" : "light"
            #expect(try shot(app, "similar-\(look)", width: ScreenPictures.width(1100), height: 900, dark: dark).count > 10_000)
            #expect(try shot(app, "similar-least-\(look)", width: Metrics.minWidth, height: Metrics.minHeight, dark: dark).count > 10_000)
        }
    }

    @Test func nothingIsWiderThanTheLeastWindow() async throws {
        let (app, m) = try await page()
        try await results(m)
        let recorder = FrameRecorder()
        _ = NSApplication.shared
        let size = NSSize(width: Metrics.minWidth, height: Metrics.minHeight)
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        defer { w.close() }
        let host = NSHostingView(rootView: window(app).frame(width: size.width, height: size.height).recordingStill(recorder))
        w.contentView = host
        w.orderFrontRegardless()
        host.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        try await settle(w, recorder)
        let seen = recorder.frames.filter { $0.key.hasPrefix("files-") }
        #expect(seen.keys.contains("files-sim-row:a") && seen.keys.contains("files-list:similar") && seen.keys.contains("files-clean"))
        for (name, f) in seen {
            #expect(f.minX >= -0.5 && f.maxX <= size.width + 0.5, "\(name) is off the window: \(f)")
        }
    }

    @Test func theLastPictureHasNoTick() async throws {
        let (_, m) = try await page()
        try await results(m)
        m.selectAllButSuggested(m.similarGroups[1])
        #expect(m.similarTicked == ["e"] && !m.canTickSimilar("d") && !m.canTickSimilar("c"))
    }

    @Test func theOtherStagesDraw() async throws {
        let (app, m) = try await page()
        for (name, stage) in [("start", SimilarStage.notStarted), ("comparing", .comparing(done: 3, total: 40)),
                              ("empty", .empty), ("cancelled", .cancelled), ("failed", .failed("It did not finish."))] {
            m.similarStage = stage
            #expect(try shot(app, "similar-\(name)", width: Metrics.minWidth, height: Metrics.minHeight, dark: true).count > 10_000)
        }
        m.offersSimilar = false
        m.similarStage = .notStarted
        #expect(try shot(app, "similar-old-engine", width: Metrics.minWidth, height: Metrics.minHeight, dark: true).count > 10_000)
    }
}
