// Draws the pictures for the installer window and the disk image window.
// Usage: swift make-installer-art.swift <out folder>
// Writes installer-background.png, installer-background-dark.png (620 by 418 points at 2x),
// dmg-background.png (660 by 400 points) and dmg-background@2x.png.
// The shapes come from design/iraven/installer, the colours from design/iraven/tokens/tokens.json.
// The name on the disk image is in Schibsted Grotesk Bold, the font of the name in the app, from the fonts beside them.
import AppKit
import CoreText
import Foundation

func fail(_ words: String, _ status: Int32 = 1) -> Never {
    FileHandle.standardError.write(Data("make-installer-art: \(words)\n".utf8))
    exit(status)
}

/// `design/iraven`, found from this file, `app/Tools/make-installer-art.swift`.
let design = URL(fileURLWithPath: #filePath)
    .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
    .appendingPathComponent("design/iraven")

let tokens = try JSONSerialization.jsonObject(
    with: Data(contentsOf: design.appendingPathComponent("tokens/tokens.json"))) as? [String: Any] ?? [:]

/// The colour at a path of the token file, as "#RRGGBB".
func token(_ path: String...) -> String {
    var value: Any? = tokens
    for key in path { value = (value as? [String: Any])?[key] }
    guard let hex = value as? String, hex.count == 7, hex.hasPrefix("#") else {
        fail("no colour \(path.joined(separator: ".")) in tokens.json")
    }
    return hex.uppercased()
}

/// Replaces `old`, which has to be there: a changed drawing must not pass unseen.
func replace(_ svg: inout String, _ old: String, _ new: String) {
    guard svg.contains(old) else { fail("the drawing has no \(old)") }
    svg = svg.replacingOccurrences(of: old, with: new)
}

/// A drawing of the design, with every colour checked against `allowed`.
func drawing(_ name: String, allowed: [String], change: (inout String) -> Void) throws -> NSImage {
    var svg = try String(contentsOf: design.appendingPathComponent("installer/\(name)"), encoding: .utf8)
    change(&svg)
    for match in svg.matches(of: #/#[0-9A-Fa-f]{6}\b/#) where !allowed.contains(match.output.uppercased()) {
        fail("\(name) has the colour \(match.output), which is not one of its tokens")
    }
    guard let image = NSImage(data: Data(svg.utf8)) else { fail("cannot read \(name)") }
    return image
}

/// Saves the picture at `scale`. At 2x it is marked with 144 dpi, so that it measures half its pixels in points.
func save(_ image: NSImage, _ width: Int, _ height: Int, scale: Int, _ url: URL) throws {
    guard let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: width * scale, pixelsHigh: height * scale,
                                     bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                                     colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)?
        .retagging(with: .sRGB) else { fail("cannot make a picture of \(width) by \(height)") }
    rep.size = NSSize(width: width, height: height)
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    image.draw(in: NSRect(x: 0, y: 0, width: width, height: height))
    NSGraphicsContext.restoreGraphicsState()
    guard let png = rep.representation(using: .png, properties: [:]) else { fail("cannot write \(url.path)") }
    try png.write(to: url)
}

let white = token("brand", "white"), ink = token("brand", "ink"), orange = token("brand", "orange")
let plum = token("brand", "plum")

/// Installer window: the raven at the lower left on a clear ground. The orange band of the drawing is left out:
/// it would lie behind the buttons Go Back and Continue, 7 to 39 points from the bottom.
func installer(_ name: String, line: String) throws -> NSImage {
    try drawing(name, allowed: [line, orange]) {
        replace(&$0, "<rect y=\"388\" width=\"620\" height=\"30\" fill=\"#FF8A5C\"/>", "")
    }
}

/// The outline of a word in Schibsted Grotesk Bold, starting at `x` on the line `y` of a drawing. The system's bold
/// font stands in when the font file cannot be read, as in the app.
func outline(_ word: String, size: CGFloat, x: CGFloat, y: CGFloat) -> String {
    let file = design.appendingPathComponent("fonts/schibsted-grotesk-latin-wght-normal.woff2")
    var font: CTFont = NSFont.systemFont(ofSize: size, weight: .bold)
    if let face = (CTFontManagerCreateFontDescriptorsFromURL(file as CFURL) as? [CTFontDescriptor])?.first {
        // The font is variable: 0x77676874 is its weight axis, `wght`.
        let bold = CTFontDescriptorCreateCopyWithVariation(face, 0x7767_6874 as CFNumber, 700)
        font = CTFontCreateWithFontDescriptor(bold, size, nil)
    } else {
        FileHandle.standardError.write(Data("make-installer-art: cannot read \(file.lastPathComponent), using the system font\n".utf8))
    }
    let line = CTLineCreateWithAttributedString(NSAttributedString(string: word, attributes: [.font: font]))
    var path = ""
    for run in CTLineGetGlyphRuns(line) as? [CTRun] ?? [] {
        let count = CTRunGetGlyphCount(run)
        var glyphs = [CGGlyph](repeating: 0, count: count), places = [CGPoint](repeating: .zero, count: count)
        CTRunGetGlyphs(run, CFRange(), &glyphs)
        CTRunGetPositions(run, CFRange(), &places)
        for (glyph, place) in zip(glyphs, places) {
            // A drawing counts downwards, a font upwards.
            func at(_ p: CGPoint) -> String { "\(Double(x + place.x + p.x)) \(Double(y - place.y - p.y))" }
            CTFontCreatePathForGlyph(font, glyph, nil)?.applyWithBlock { e in
                let p = e.pointee.points
                switch e.pointee.type {
                case .moveToPoint: path += "M\(at(p[0]))"
                case .addLineToPoint: path += "L\(at(p[0]))"
                case .addQuadCurveToPoint: path += "Q\(at(p[0])) \(at(p[1]))"
                case .addCurveToPoint: path += "C\(at(p[0])) \(at(p[1])) \(at(p[2]))"
                case .closeSubpath: path += "Z"
                @unknown default: break
                }
            }
        }
    }
    guard !path.isEmpty else { fail("cannot draw the word \(word)") }
    return path
}

/// Disk image window: plum, the name, the raven and the arrow between the two places of dmg-layout.sh.
/// Two colours of the drawing are not tokens and take the nearest one. Finder writes the names under the icons in
/// black or in white: on the plate both have a contrast of 4.5 to 1 or more.
/// The drawing holds the name in another font, so it is drawn anew at the same place and size.
func diskImage() throws -> NSImage {
    let circle = token("colour", "preen", "light", "data-1"), plate = token("colour", "preen", "dark", "data-2")
    return try drawing("preen-dmg.svg", allowed: [plum, circle, plate, white, orange]) {
        replace(&$0, "#7D4A9B", circle)
        replace(&$0, "#856A98", plate)
        guard let name = $0.firstRange(of: #/<g fill="#FFFFFF" transform="translate\(28 70\).*?<\/g>/#.dotMatchesNewlines()) else {
            fail("the drawing has no name")
        }
        $0.replaceSubrange(name, with: "<path fill=\"\(white)\" d=\"\(outline("Preen", size: 46, x: 28, y: 70))\"/>")
    }
}

guard CommandLine.arguments.count == 2 else {
    fail("usage: make-installer-art.swift <out folder>", 2)
}
let out = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
try save(installer("preen-pkg-light.svg", line: ink), 620, 418, scale: 2, out.appendingPathComponent("installer-background.png"))
try save(installer("preen-pkg-dark.svg", line: white), 620, 418, scale: 2, out.appendingPathComponent("installer-background-dark.png"))
let window = try diskImage()
try save(window, 660, 400, scale: 1, out.appendingPathComponent("dmg-background.png"))
try save(window, 660, 400, scale: 2, out.appendingPathComponent("dmg-background@2x.png"))
