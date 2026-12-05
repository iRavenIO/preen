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
    if let dir = ProcessInfo.processInfo.environment["PREEN_SCREENS_DIR"], !dir.isEmpty {
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try png.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
    }
    return png
}

/// The brand mark and the menu bar glyph, off-screen. The item itself in the
/// menu bar cannot be drawn here: its strip is drawn the way macOS tints it.
@Suite(.serialized) @MainActor
struct BrandScreenTests {
    @Test func theMarkAtThreeSizes() throws {
        let row = HStack(alignment: .center, spacing: 32) {
            BrandMark(side: 28, breathes: false)
            BrandMark(side: 64, breathes: false)
            BrandMark(side: 128, breathes: false)
        }
        .padding(32)
        .background(Color(red: 0.067, green: 0.051, blue: 0.102))
        _ = try brandPicture("brand-01-mark", row, scale: 2)
    }

    @Test func theMenuBarGlyphIsATemplateImageOfTheRightHeight() {
        let image = MenuBarGlyph.image
        #expect(image.isTemplate)
        #expect(image.size.height == 18)
        #expect(image.representations.first.map { $0.pixelsHigh >= 36 } == true)
    }

    /// The glyph is Aviary's picture with left and right swapped: each pixel's alpha is the source's at the
    /// mirrored column.
    @Test func theMenuBarGlyphIsAviarysPictureMirrored() throws {
        let source = try #require(MenuBarGlyph.sources.first)
        let data = try #require(Data(base64Encoded: source, options: .ignoreUnknownCharacters))
        let plain = try #require(NSBitmapImageRep(data: data))
        let flipped = try #require(MenuBarGlyph.mirrored(source))
        #expect(flipped.pixelsWide == plain.pixelsWide && flipped.pixelsHigh == plain.pixelsHigh)
        var inked = 0
        for y in 0..<plain.pixelsHigh {
            for x in 0..<plain.pixelsWide {
                let a = plain.colorAt(x: x, y: y)?.alphaComponent ?? 0
                let b = flipped.colorAt(x: plain.pixelsWide - 1 - x, y: y)?.alphaComponent ?? 0
                #expect(abs(a - b) < 0.02)
                if a > 0.5 { inked += 1 }
            }
        }
        #expect(inked > 20)
        #expect(MenuBarGlyph.image.representations.count == 2)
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
