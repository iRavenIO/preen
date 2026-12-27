import AppKit
import CoreText
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The type: the shipped font, the smallest size, and names written as they are.
@MainActor
struct TypeTests {
    private static let app = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()

    private static func line(_ text: String, _ font: CTFont) -> CTLine {
        CTLineCreateWithAttributedString(NSAttributedString(string: text, attributes: [
            NSAttributedString.Key(kCTFontAttributeName as String): font]))
    }

    private static func width(_ text: String, _ font: CTFont) -> Double {
        CTLineGetTypographicBounds(line(text, font), nil, nil, nil)
    }

    @Test func theTitleFontIsThere() throws {
        let font = BrandFont.ctFont(27)
        #expect(CTFontCopyFamilyName(font) as String == BrandFont.family)
        let variation = try #require(CTFontCopyVariation(font) as? [Int: Double])
        #expect(variation.values.contains(700), "\(variation)")
    }

    /// The brand's tabular digits widen the point too ("18 . 3"), so no text in that font asks for them.
    @Test func noFigureInTheBrandFontIsMonospaced() throws {
        let brand = try NSRegularExpression(pattern:
            #"Typo\.(hero|heroUnit|display|title|dialogTitle|tileFigure|tileUnit|brand)\b[^\n]*(\n[ \t]*\.[^\n]*)*?"#
            + #"\.monospacedDigit\(\)"#)
        let folder = Self.app.appendingPathComponent("Sources/PreenUI")
        var read = 0
        for file in try FileManager.default.contentsOfDirectory(atPath: folder.path) where file.hasSuffix(".swift") {
            read += 1
            let source = try String(contentsOf: folder.appendingPathComponent(file), encoding: .utf8)
            #expect(brand.firstMatch(in: source, range: NSRange(source.startIndex..., in: source)) == nil, "\(file)")
        }
        #expect(read > 50)
    }

    @Test func theNoticesHoldTheFontLicence() throws {
        let licence = try String(contentsOf: Self.app.appendingPathComponent("Bundle/fonts/schibsted-grotesk-LICENSE.txt"),
                                 encoding: .utf8).replacingOccurrences(of: "\r", with: "")
        let notices = try String(contentsOf: Self.app.deletingLastPathComponent()
            .appendingPathComponent("THIRD-PARTY-NOTICES"), encoding: .utf8)
        #expect(notices.contains(licence.trimmingCharacters(in: .whitespacesAndNewlines)))
    }

    @Test func aMissingFontGivesTheSystemBold() {
        #expect(BrandFont.load(nil) == nil)
        #expect(BrandFont.load(Self.app.appendingPathComponent("Bundle/fonts/none.woff2")) == nil)
        let font = BrandFont.ctFont(27, face: nil)
        #expect(CTFontCopyFamilyName(font) as String != BrandFont.family)
        #expect(CTFontGetSymbolicTraits(font).contains(.traitBold))
    }

    @Test(arguments: ["سلام دنیا", "Καλημέρα", "Preen سلام Καλημέρα"])
    func lettersOutsideLatinAreDrawn(_ text: String) throws {
        let runs = try #require(CTLineGetGlyphRuns(Self.line(text, BrandFont.ctFont(27))) as? [CTRun])
        #expect(!runs.isEmpty)
        for run in runs {
            var glyphs = [CGGlyph](repeating: 0, count: CTRunGetGlyphCount(run))
            CTRunGetGlyphs(run, CFRange(), &glyphs)
            #expect(!glyphs.contains(0), "a missing glyph in \(text)")
            let used = (CTRunGetAttributes(run) as NSDictionary)[kCTFontAttributeName as String] as! CTFont
            #expect(CTFontCopyPostScriptName(used) as String != "LastResort")
        }
    }

    @Test func noTextIsSmallerThan12() throws {
        let theme = try String(contentsOf: Self.app.appendingPathComponent("Sources/PreenUI/Theme.swift"), encoding: .utf8)
        let start = try #require(theme.range(of: "enum Typo {"))
        let end = try #require(theme.range(of: "/// A symbol beside text.", range: start.upperBound..<theme.endIndex))
        let expression = try NSRegularExpression(pattern: #"static let (\w+) = .*?(?:size: |BrandFont\.font\()([0-9.]+)"#)
        let lines = theme[start.upperBound..<end.lowerBound].split(separator: "\n").map(String.init)
            .filter { $0.contains("static let") }
        #expect(lines.count > 20)
        for code in lines {
            let match = try #require(expression.firstMatch(in: code, range: NSRange(code.startIndex..., in: code)),
                                     "no size read in \(code)")
            let size = try #require(Range(match.range(at: 2), in: code).flatMap { Double(code[$0]) })
            #expect(size >= 12, "\(code)")
        }
        for size in IconSize.allCases { #expect(size.points >= 12, "\(size)") }
    }

    @Test func noNameInCapitals() throws {
        let raw = try NSRegularExpression(pattern:
            #"textCase\(\.uppercase\)|\.uppercased\(\)|\.tracking\(|\.kerning\(|design: *\.rounded|smallCaps"#)
        var found: [String] = []
        for target in ["Sources/PreenUI", "Sources/Preen"] {
            let folder = Self.app.appendingPathComponent(target)
            for file in try FileManager.default.contentsOfDirectory(atPath: folder.path).sorted()
            where file.hasSuffix(".swift") {
                let source = try String(contentsOf: folder.appendingPathComponent(file), encoding: .utf8)
                for code in source.split(separator: "\n").map(String.init) {
                    // The single letter of an app's stand-in icon stays a capital.
                    if file == "AppIcon.swift" && code.contains("String(letter).uppercased()") { continue }
                    if raw.firstMatch(in: code, range: NSRange(code.startIndex..., in: code)) != nil {
                        found.append("\(file): \(code.trimmingCharacters(in: .whitespaces))")
                    }
                }
            }
        }
        #expect(found.isEmpty, "\(found.joined(separator: "\n"))")
    }

    private func picture(_ name: String, _ view: some View, dir: String) async throws {
        for scheme in [ColorScheme.light, .dark] {
            let before = NSApplication.shared.appearance
            NSApplication.shared.appearance = NSAppearance(named: scheme == .dark ? .darkAqua : .aqua)
            defer { NSApplication.shared.appearance = before }
            let framed = view.environment(\.colorScheme, scheme).frame(width: 1100, height: 820)
            // Symbols and fonts load lazily: a few renders before the one that is kept.
            var image: CGImage?
            for _ in 0..<5 {
                image = ImageRenderer(content: framed).cgImage
                try await Task.sleep(for: .milliseconds(30))
            }
            let cg = try #require(image, "no image for \(name)")
            let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
            let file = "\(name)-\(scheme == .dark ? "dark" : "light").png"
            try png.write(to: URL(fileURLWithPath: dir).appendingPathComponent(file))
        }
    }

    /// The pictures to look at beside the reference; only when `PREEN_SCREENS_DIR` is set.
    @Test func pictures() async throws {
        guard let dir = ProcessInfo.processInfo.environment["PREEN_SCREENS_DIR"], !dir.isEmpty else { return }
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)

        let (_, app, _) = await overviewScanned()
        try await picture("type-summary", window(app), dir: dir)

        let clock = TestClock()
        let (_, done, m) = await overviewScanned(clock: clock)
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        try await picture("type-done", window(done), dir: dir)

        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello)
        let apps = AppModel(client: e, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await apps.start()
        apps.selectedModuleID = "applications"
        let module = try #require(apps.selectedModule)
        await module.scan()
        module.openReview(group: "installed-apps")
        try await picture("type-apps", window(apps), dir: dir)
    }
}
