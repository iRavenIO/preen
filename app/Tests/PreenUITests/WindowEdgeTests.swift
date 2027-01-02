import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The window as the app opens it: with a title bar that is there but not seen. What stands at its edges.
@Suite(.serialized) @MainActor
struct WindowEdgeTests {
    private let recorder = FrameRecorder()

    /// A window with the hidden title bar of the app, so the system gives its content a safe area at the top.
    private func window(_ view: some View, width: CGFloat = 1100, height: CGFloat = 740, look: NSAppearance.Name = .aqua) async throws -> NSWindow {
        TestApp.start()
        let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: width, height: height),
                         styleMask: [.titled, .closable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
        w.titlebarAppearsTransparent = true
        w.titleVisibility = .hidden
        w.isReleasedWhenClosed = false
        w.appearance = NSAppearance(named: look)
        w.contentView = NSHostingView(rootView: view.environment(\.renderNow, Recorded.now).recordingStill(recorder))
        w.setContentSize(NSSize(width: width, height: height))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(400))
        try await settle(w, recorder)
        return w
    }

    private func picture(_ w: NSWindow) throws -> NSBitmapImageRep {
        let v = try #require(w.contentView)
        let rep = try #require(v.bitmapImageRepForCachingDisplay(in: v.bounds))
        v.cacheDisplay(in: v.bounds, to: rep)
        return rep
    }

    /// The page in its scroll view, drawn alone over white and at its place in the window: on macOS 26 `cacheDisplay`
    /// leaves the content of this scroll view out of the picture of the window, though the screen shows it.
    private func pagePicture(_ w: NSWindow) throws -> (rep: NSBitmapImageRep, origin: NSPoint) {
        var page: NSView?
        func walk(_ v: NSView) {
            if let d = (v as? NSScrollView)?.documentView, d.frame.width > (page?.frame.width ?? 0) { page = d }
            v.subviews.forEach(walk)
        }
        let content = try #require(w.contentView)
        walk(content)
        let v = try #require(page, "the page has no scroll view")
        let rep = try #require(v.bitmapImageRepForCachingDisplay(in: v.bounds))
        let context = try #require(NSGraphicsContext(bitmapImageRep: rep))
        NSGraphicsContext.saveGraphicsState()
        NSGraphicsContext.current = context
        NSColor.white.setFill()
        NSRect(origin: .zero, size: rep.size).fill()
        context.flushGraphics()
        NSGraphicsContext.restoreGraphicsState()
        v.cacheDisplay(in: v.bounds, to: rep)
        let f = v.convert(v.bounds, to: nil)
        return (rep, NSPoint(x: f.minX, y: content.bounds.height - f.maxY))
    }

    private func colour(_ rep: NSBitmapImageRep, _ x: CGFloat, _ y: CGFloat) -> NSColor? {
        let scale = CGFloat(rep.pixelsWide) / rep.size.width
        return rep.colorAt(x: Int(x * scale), y: Int(y * scale))?.usingColorSpace(.sRGB)
    }

    /// The first line, from the top, that is not the ground of its column; nil when nothing is drawn there.
    private func firstInk(_ rep: NSBitmapImageRep, x: ClosedRange<CGFloat>, from top: CGFloat = 0) throws -> CGFloat? {
        let ground = try #require(colour(rep, x.lowerBound, top + 1))
        for y in stride(from: top, to: min(300, rep.size.height), by: 1) {
            for px in stride(from: x.lowerBound, through: x.upperBound, by: 1) {
                guard let c = colour(rep, px, y) else { continue }
                if abs(c.redComponent - ground.redComponent) + abs(c.greenComponent - ground.greenComponent)
                    + abs(c.blueComponent - ground.blueComponent) > 0.6 { return y }
            }
        }
        return nil
    }

    @Test func thePageAndTheRavenBeginAtTheTopOfTheWindow() async throws {
        let (_, app, _) = await overviewScanned()
        app.chooseScreen(AppModel.memoryID)
        let w = try await window(RootView(app: app, autoStart: false))
        defer { w.close() }
        #expect((w.contentView?.safeAreaInsets.top ?? 0) > 20, "the window has a title bar")
        let brand = try #require(recorder.frames["brand"])
        #expect(brand.minY == 36 && brand.maxY == 66, "\(brand)")
        let title = try #require(recorder.frames["page-title"])
        #expect(title.minY == 48 && title.minX == Metrics.sidebarWidth + 32, "\(title)")
        // Nothing of the window stands above the title, and the page itself begins with it.
        #expect(try firstInk(picture(w), x: 260...330) ?? 48 >= 48)
        let page = try pagePicture(w)
        let first = try firstInk(page.rep, x: (260 - page.origin.x)...(330 - page.origin.x))
        let ink = try #require(first, "nothing drawn")
        #expect((48...81).contains(ink + page.origin.y), "the title is drawn at \(ink + page.origin.y)")
        // With the way back above it: that line begins at 48, the title 24 under it.
        app.chooseScreen(AppModel.startupID)
        try await settle(w, recorder)
        try await Task.sleep(for: .milliseconds(400))
        #expect(recorder.frames["back-to-overview"]?.minY.rounded() == 48)
        #expect(abs((recorder.frames["page-title"]?.minY ?? 0) - 104) < 0.6)
    }

    @Test func theHintOfTheSearchFieldIsTheQuietText() async throws {
        for (look, want) in [(NSAppearance.Name.aqua, NSColor(srgbRed: 0x6C / 255, green: 0x5A / 255, blue: 0x76 / 255, alpha: 1)),
                             (.darkAqua, nil)] as [(NSAppearance.Name, NSColor?)] {
            let view = SearchField(prompt: "IIIIIIII", text: .constant("")).frame(width: 240).padding(20).background(Palette.field)
            let w = try await window(view, width: 280, height: 100, look: look)
            defer { w.close() }
            let rep = try picture(w)
            let f = try #require(recorder.frames["search-hint"], "the hint is drawn by the window")
            // The strongest pixel of the strokes: the colour of the ink.
            let ground = try #require(colour(rep, f.maxX + 30, f.midY))
            var best = ground, most: CGFloat = 0
            for x in stride(from: f.minX, to: f.maxX, by: 0.5) {
                guard let c = colour(rep, x, f.midY) else { continue }
                let d = abs(c.greenComponent - ground.greenComponent)
                if d > most { most = d; best = c }
            }
            func light(_ c: NSColor) -> Double {
                func l(_ v: CGFloat) -> Double { v <= 0.03928 ? Double(v) / 12.92 : pow((Double(v) + 0.055) / 1.055, 2.4) }
                return 0.2126 * l(c.redComponent) + 0.7152 * l(c.greenComponent) + 0.0722 * l(c.blueComponent)
            }
            let pair = [light(best), light(ground)].sorted()
            #expect((pair[1] + 0.05) / (pair[0] + 0.05) > 3.8, "\(look): the hint can be read, \(best)")
            if let want { #expect(abs(best.greenComponent - want.greenComponent) < 0.12, "\(best)") }
        }
    }

    /// In a real window the page knows that more follows, so its last points above the bar fade; without more they do not.
    @Test func aLongPageFadesAboveTheBar() async throws {
        for (rows, fades) in [(40, true), (3, false)] {
            let page = VStack(spacing: 0) {
                Scroller { VStack(spacing: 0) { ForEach(0..<rows, id: \.self) { _ in Color.black.frame(height: 40) } } }
                Color.white.frame(height: 40)
            }
            .background(Color.white)
            let w = try await window(page, width: 300, height: 400)
            defer { w.close() }
            #expect(recorder.marks["scroll-fade"] == (fades ? "false true" : "false false"), "\(recorder.marks)")
        }
        #expect(ScrollFadeMath.depth == 24)
    }

    /// One bar, 64 high, on every page; a word never breaks. Only where its buttons need a line of their own, narrower
    /// than any page, the bar is higher, and the main button keeps its height and lies wholly inside it.
    @Test func theBarIsAlwaysAsHigh() async throws {
        for width in [500.0, 760, 1200] {
            let bar = BottomBar(first: "9 items, 2 startup items and 3 threats selected", second: "Free space: 182 GB and some more words",
                                help: "214 GB with purgeable") {
                Button("Start Over") {}.buttonStyle(PillButtonStyle(prominent: false))
                Button("Clean 18.5 GB and 5 More Items") {}.buttonStyle(PillButtonStyle()).recordFrame("bar-main")
            }
            let w = try await window(VStack { Spacer(); bar }, width: width, height: 200)
            defer { w.close() }
            let whole = try #require(recorder.frames["bottom-bar"], "at \(width)")
            let main = try #require(recorder.frames["bar-main"], "at \(width)")
            if width < 760 {
                #expect(whole.height > Metrics.bottomBar, "at \(width)")
                #expect(whole.contains(main), "at \(width): \(main) in \(whole)")
            } else {
                #expect(whole.height == Metrics.bottomBar, "at \(width)")
            }
            #expect(main.height == Metrics.control, "at \(width)")
        }
    }

    /// The words of the main button do not fit: the buttons stand one above the other, as wide as the dialog.
    @Test func longDialogButtonsStandOneAboveTheOther() async throws {
        for (title, stacked) in [("Clean", false), ("Clean 18.5 GB, remove 2 startup items and quarantine 3 threats", true)] {
            let view = DialogButtons {
                Button("Cancel") {}.buttonStyle(PillButtonStyle(prominent: false)).recordFrame("back")
            } main: {
                Button(title) {}.buttonStyle(PillButtonStyle()).recordFrame("main")
            }
            let w = try await window(view.frame(width: 480), width: 520, height: 200)
            defer { w.close() }
            let back = try #require(recorder.frames["back"]), main = try #require(recorder.frames["main"])
            #expect(back.height == 32 && main.height == 32)
            #expect(stacked ? main.maxY < back.minY && main.width == 480 && back.width == 480 : main.minY == back.minY && abs(main.maxX - back.minX - 480) < 1, "\(back) \(main)")
        }
    }

    /// While the full scan runs, a module's page has no button to press: it says why, under the title, over the quiet picture.
    @Test func theStartPageWaitsForTheFullScan() async throws {
        let page = StartView(moduleID: "cleanup", title: "Junk Files", summary: "Clear out caches.", waiting: OverviewText.fullScanRunning,
                             buttonFrame: "wait-scan", buttonMark: ("module-scan", "off"), start: { Issue.record("a scan was started") })
        let w = try await window(page, width: 860, height: 740)
        defer { w.close() }
        #expect(recorder.marks["module-scan"] == "off")
        #expect(recorder.frames["wait-scan"] == nil, "there is no button")
        try await snapshot("start-waiting", page.environment(\.staticRender, true))
    }
}
