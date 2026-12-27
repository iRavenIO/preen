import AppKit
import SwiftUI
import Testing
@testable import PreenUI

/// The pictures the screen tests keep. With PREEN_SCREENS_DIR set every scene is written twice, as NAME-light.png and
/// NAME-dark.png. Without it nothing is drawn or written here. PREEN_SCREENS_WIDTH sets the width of whole windows.
@MainActor
enum ScreenPictures {
    enum Look: String, CaseIterable {
        case light, dark
        var scheme: ColorScheme { self == .dark ? .dark : .light }
        var appearance: NSAppearance.Name { self == .dark ? .darkAqua : .aqua }
    }

    static var folder: URL? {
        ProcessInfo.processInfo.environment["PREEN_SCREENS_DIR"].flatMap { $0.isEmpty ? nil : URL(fileURLWithPath: $0) }
    }

    /// The width to draw a whole window at: PREEN_SCREENS_WIDTH, else the test's own.
    static func width(_ standard: CGFloat) -> CGFloat {
        ProcessInfo.processInfo.environment["PREEN_SCREENS_WIDTH"].flatMap(Double.init).map { CGFloat($0) } ?? standard
    }

    /// The size to draw a page of a window at, in an NSWindow: with PREEN_SCREENS_WIDTH set, that window less its
    /// sidebar. The smallest page keeps its own size.
    static func page(_ standard: NSSize) -> NSSize {
        let window = width(0)
        guard window > 0, standard.width > Metrics.minWidth - Metrics.railWidth else { return standard }
        return NSSize(width: window - Metrics.sidebar(in: window), height: standard.height)
    }

    /// Writes one picture already drawn in `look`. A name that ends in -light or -dark keeps one such ending.
    static func write(_ name: String, _ look: Look, _ png: Data, into folder: URL? = ScreenPictures.folder) throws {
        guard let folder else { return }
        var base = name
        for ending in Look.allCases.map({ "-\($0.rawValue)" }) where base.hasSuffix(ending) {
            base.removeLast(ending.count)
        }
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        try png.write(to: folder.appendingPathComponent("\(base)-\(look.rawValue).png"))
    }

    /// Draws the view in both looks and writes both. The view must not set a color scheme of its own.
    static func keep(_ name: String, view: some View, scale: CGFloat = 1, into folder: URL? = ScreenPictures.folder) throws {
        guard let folder else { return }
        for look in Look.allCases {
            var image: CGImage?
            try #require(NSAppearance(named: look.appearance)).performAsCurrentDrawingAppearance {
                MainActor.assumeIsolated {
                    let r = ImageRenderer(content: view.environment(\.colorScheme, look.scheme)
                        .preferredColorScheme(look.scheme))
                    r.scale = scale
                    // Symbols load lazily: the first drawing may differ from the next.
                    _ = r.cgImage
                    image = r.cgImage
                }
            }
            let cg = try #require(image, "no image for \(name)")
            let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
            try write(name, look, png, into: folder)
        }
    }
}

@Suite @MainActor
struct ScreenPicturesTests {
    @Test func everySceneIsDrawnInBothLooks() throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("preen-looks-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: folder) }
        let view = Color(nsColor: .windowBackgroundColor).frame(width: 40, height: 40)
        try ScreenPictures.keep("small-dark", view: view, into: folder)
        #expect(try FileManager.default.contentsOfDirectory(atPath: folder.path).sorted()
            == ["small-dark.png", "small-light.png"])
        func ground(_ look: String) throws -> CGFloat {
            let data = try Data(contentsOf: folder.appendingPathComponent("small-\(look).png"))
            let pixel = try #require(NSBitmapImageRep(data: data)?.colorAt(x: 20, y: 20)?.usingColorSpace(.sRGB))
            return pixel.brightnessComponent
        }
        #expect(try ground("light") - ground("dark") > 0.5)
    }
}
