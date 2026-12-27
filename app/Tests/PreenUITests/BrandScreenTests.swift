import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

@MainActor
private func brandPicture(_ name: String, _ view: some View, scale: CGFloat) throws -> Data {
    let r = ImageRenderer(content: view.environment(\.staticRender, true))
    r.scale = scale
    let cg = try #require(r.cgImage, "no image")
    let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
    #expect(png.count > 1_000, "\(name) looks empty (\(png.count) bytes)")
    try ScreenPictures.keep(name, view: view.environment(\.staticRender, true), scale: scale)
    return png
}

/// The brand mark, the menu bar glyph and the app icon, off-screen. The item itself in the
/// menu bar cannot be drawn here: its strip is drawn the way macOS tints it.
@Suite(.serialized) @MainActor
struct BrandScreenTests {
    @Test(arguments: [ColorScheme.light, .dark]) func theMarkAtThreeSizes(_ scheme: ColorScheme) throws {
        let row = HStack(alignment: .center, spacing: 32) {
            BrandRaven(glyph: PreenGlyph(fitted: true, weight: 1.2)).frame(width: 28, height: 28)
            BrandRaven().frame(width: 64, height: 64)
            BrandRaven().frame(width: 128, height: 128)
        }
        .padding(32)
        .background(Palette.base)
        .environment(\.colorScheme, scheme)
        _ = try brandPicture("brand-01-mark-\(scheme == .dark ? "dark" : "light")", row, scale: 2)
    }

    @Test func theMarkLooksLeft() {
        let r = CGRect(x: 0, y: 0, width: 300, height: 300)
        let g = PreenGlyph(fitted: true)
        let all = g.path(in: r).boundingRect
        let beak = g.beak(in: r).boundingRect
        #expect(beak.maxX < all.minX + all.width / 3, "beak \(beak), bird \(all)")
    }

    /// Each pixel is compared with a swatch of the colour drawn in the same look.
    @Test func theLineIsTextAndTheBeakTheAccentInBothLooks() throws {
        let side: CGFloat = 430
        let rect = CGRect(x: 0, y: 0, width: side, height: side)
        let glyph = PreenGlyph(fitted: true)
        func bitmap(_ view: some View, _ scheme: ColorScheme) throws -> NSBitmapImageRep {
            let r = ImageRenderer(content: view.frame(width: side, height: side).environment(\.colorScheme, scheme))
            r.scale = 1
            return NSBitmapImageRep(cgImage: try #require(r.cgImage))
        }
        func same(_ a: NSBitmapImageRep, _ b: NSBitmapImageRep, _ p: CGPoint) -> Bool {
            guard let x = a.colorAt(x: Int(p.x), y: Int(p.y)), let y = b.colorAt(x: Int(p.x), y: Int(p.y)) else {
                return false
            }
            return x.alphaComponent > 0.99 && abs(x.redComponent - y.redComponent) < 0.03
                && abs(x.greenComponent - y.greenComponent) < 0.03 && abs(x.blueComponent - y.blueComponent) < 0.03
        }
        // A point on the line (the start of the first stroke) and one inside the beak.
        let t = glyph.place(in: rect)
        let onLine = CGPoint(x: 0.0083, y: 0.2803).applying(t)
        let inBeak = CGPoint(x: -0.3900, y: -0.3080).applying(t)
        #expect(glyph.beak(in: rect).contains(inBeak))
        var lines: [NSColor] = []
        for scheme in [ColorScheme.light, .dark] {
            let mark = try bitmap(BrandRaven(), scheme)
            let text = try bitmap(Rectangle().fill(Palette.text), scheme)
            // Filled the way the mark fills it: a style can depend on the shape it fills.
            let accent = try bitmap(Canvas { ctx, _ in
                ctx.fill(glyph.beak(in: rect), with: .style(Palette.accent))
            }, scheme)
            #expect(same(mark, text, onLine), "the line in \(scheme)")
            #expect(same(mark, accent, inBeak), "the beak in \(scheme)")
            lines.append(try #require(mark.colorAt(x: Int(onLine.x), y: Int(onLine.y))))
        }
        #expect(lines[0] != lines[1], "both looks drew the same line")
    }

    @Test func theMenuBarGlyphIsATemplateImageOfTheRightHeight() {
        let image = MenuBarGlyph.image
        #expect(image.isTemplate)
        #expect(image.size.height == 18)
        #expect(image.representations.first.map { $0.pixelsHigh >= 36 } == true)
    }

    @Test func theMenuBarGlyphLooksLeft() throws {
        let rep = try #require(MenuBarGlyph.image.representations.compactMap { $0 as? NSBitmapImageRep }
            .first { $0.pixelsWide == 36 })
        #expect(MenuBarGlyph.image.representations.count == 2)
        // The head is up and to the left: the top quarter holds more ink on the left than on the right.
        var left = 0.0, right = 0.0
        for y in 0..<9 {
            for x in 0..<36 {
                let a = Double(rep.colorAt(x: x, y: y)?.alphaComponent ?? 0)
                if x < 18 { left += a } else { right += a }
            }
        }
        #expect(left > right * 2 && left > 5, "left \(left), right \(right)")
    }

    @Test func theMenuBarGlyphOnALightAndADarkStrip() throws {
        func strip(_ tint: Color, _ back: Color) -> some View {
            HStack(spacing: 14) {
                Image(nsImage: MenuBarGlyph.image).renderingMode(.template).foregroundStyle(tint)
                Image(systemName: "wifi").foregroundStyle(tint)
                Image(systemName: "battery.100").foregroundStyle(tint)
            }
            .font(.system(size: 14))
            .padding(.horizontal, 14).frame(width: 150, height: 28)
            .background(back)
        }
        let both = VStack(spacing: 0) {
            strip(.black, Color(white: 0.92))
            strip(.white, Color(white: 0.16))
        }
        _ = try brandPicture("brand-02-menubar", both, scale: 4)
    }

    /// Runs `make-icon.swift` into a temporary folder and reads the pictures back from the .icns.
    @Test func theMadeIconHasTheSizesTheBundleNeeds() throws {
        let app = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent()
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("preen-icon-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let out = dir.appendingPathComponent("Preen.icns")
        let swift = Process()
        swift.executableURL = URL(fileURLWithPath: "/usr/bin/xcrun")
        swift.arguments = ["swift", "-module-cache-path", app.appendingPathComponent(".build/icon-module-cache").path,
                           app.appendingPathComponent("Tools/make-icon.swift").path, out.path]
        try swift.run()
        let end = ContinuousClock.now + .seconds(120)
        while swift.isRunning && ContinuousClock.now < end { Thread.sleep(forTimeInterval: 0.1) }
        if swift.isRunning {
            swift.terminate()
            Issue.record("the icon was not made in 120 s")
        }
        swift.waitUntilExit()
        #expect(swift.terminationStatus == 0)
        let image = try #require(NSImage(contentsOf: out))
        #expect(Set(image.representations.map(\.pixelsWide)) == [16, 32, 64, 128, 256, 512, 1024])
        if let keep = ProcessInfo.processInfo.environment["PREEN_SCREENS_DIR"], !keep.isEmpty {
            for rep in image.representations.compactMap({ $0 as? NSBitmapImageRep }) {
                let png = try #require(rep.representation(using: .png, properties: [:]))
                try png.write(to: URL(fileURLWithPath: keep).appendingPathComponent("icon-\(rep.pixelsWide).png"))
            }
        }
    }

    @Test func theGlyphFillsItsRectWhenFitted() {
        // The drawn line reaches half its width past the centre line.
        let g = PreenGlyph(fitted: true)
        let r = CGRect(x: 0, y: 0, width: 100, height: 100)
        let half = g.lineWidth(in: r) / 2
        let b = g.path(in: r).boundingRect.insetBy(dx: -half, dy: -half)
        #expect(abs(b.midX - 50) < 0.5 && abs(b.midY - 50) < 0.5)
        #expect(max(b.width, b.height) > 99)
    }
}
