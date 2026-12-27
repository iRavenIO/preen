import AppKit
import CoreText
import SwiftUI

/// Schibsted Grotesk Bold, the font of the name, the titles and the large numbers. It is shipped with the app and
/// registered for this process only: nothing is installed on the Mac. When the file cannot be read, the system
/// font in bold stands in, and nothing is said on the screen. The file holds Latin letters only; the system draws
/// every other letter, one by one.
enum BrandFont {
    static let family = "Schibsted Grotesk"
    static let file = "schibsted-grotesk-latin-wght-normal.woff2"
    /// The font is variable: its weight axis (`wght`) and the weight asked for.
    private static let weightAxis = 0x7767_6874
    private static let bold = 700

    /// Read and registered once, at the first font that is asked for. `nil` when it cannot be read.
    // A descriptor never changes after it is made.
    nonisolated(unsafe) private static let face: CTFontDescriptor? = load(locate())

    /// The file among the app's resources. A debug build without an app around it (tests, `swift run`) takes it
    /// from the source folder.
    static func locate() -> URL? {
        let shipped = Bundle.main.resourceURL?.appendingPathComponent("fonts/\(file)")
        if let shipped, FileManager.default.isReadableFile(atPath: shipped.path) { return shipped }
        #if DEBUG
        var app = URL(fileURLWithPath: #filePath)
        for _ in 0..<3 { app.deleteLastPathComponent() }
        return app.appendingPathComponent("Bundle/fonts/\(file)")
        #else
        return nil
        #endif
    }

    static func load(_ url: URL?) -> CTFontDescriptor? {
        guard let url else { return nil }
        // A second registration of the same file fails and changes nothing, so the result is not asked.
        CTFontManagerRegisterFontsForURL(url as CFURL, .process, nil)
        return (CTFontManagerCreateFontDescriptorsFromURL(url as CFURL) as? [CTFontDescriptor])?.first
    }

    /// The bold face at a size, or the system's bold font when there is none. Its digits are proportional: the
    /// font's tabular ones would widen the point and the comma of a figure too.
    static func ctFont(_ size: CGFloat, face: CTFontDescriptor?) -> CTFont {
        guard let face else { return NSFont.systemFont(ofSize: size, weight: .bold) }
        let made = CTFontDescriptorCreateCopyWithVariation(face, weightAxis as CFNumber, CGFloat(bold))
        return CTFontCreateWithFontDescriptor(made, size, nil)
    }

    static func ctFont(_ size: CGFloat) -> CTFont { ctFont(size, face: face) }

    static func font(_ size: CGFloat) -> Font { Font(ctFont(size)) }
}
