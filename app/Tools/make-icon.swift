// Draws the Preen icon from the iRaven drawings and builds an .icns.
// Usage: swift make-icon.swift <output.icns>
//        swift make-icon.swift --raven <output.png> <pixels>   (the bird alone, for the installer)

import AppKit
import Foundation

/// `design/iraven`, found from this file, `app/Tools/make-icon.swift`.
let design = URL(fileURLWithPath: #filePath)
    .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
    .appendingPathComponent("design/iraven")

/// The drawing `name` of the design as a square PNG of px pixels on a clear ground.
func drawing(_ name: String, _ px: Int) throws -> Data {
    let file = design.appendingPathComponent(name)
    guard let image = NSImage(contentsOf: file),
          let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: px, pixelsHigh: px, bitsPerSample: 8,
                                     samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                                     colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0),
          let context = NSGraphicsContext(bitmapImageRep: rep) else {
        throw CocoaError(.fileReadCorruptFile, userInfo: [NSFilePathErrorKey: file.path])
    }
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = context
    image.draw(in: NSRect(x: 0, y: 0, width: px, height: px))
    NSGraphicsContext.restoreGraphicsState()
    guard let png = rep.representation(using: .png, properties: [:]) else {
        throw CocoaError(.fileWriteUnknown)
    }
    return png
}

/// The app icon at px pixels: the small drawing has a thicker line, for 16 and 32 pixels.
func appIcon(_ px: Int) throws -> Data {
    try drawing(px <= 32 ? "icon/preen-small.svg" : "icon/preen.svg", px)
}

let args = CommandLine.arguments
if args.count == 4, args[1] == "--raven", let px = Int(args[3]), px > 0 {
    try drawing("logo/raven-ink-left.svg", px).write(to: URL(fileURLWithPath: args[2]))
    exit(0)
}
guard args.count == 2 else {
    FileHandle.standardError.write(Data("usage: make-icon.swift <output.icns>\n       make-icon.swift --raven <output.png> <pixels>\n".utf8))
    exit(2)
}
let out = URL(fileURLWithPath: CommandLine.arguments[1])
let set = FileManager.default.temporaryDirectory
    .appendingPathComponent("preen-\(getpid()).iconset")
try? FileManager.default.removeItem(at: set)
try FileManager.default.createDirectory(at: set, withIntermediateDirectories: true)
for base in [16, 32, 128, 256, 512] {
    try appIcon(base).write(to: set.appendingPathComponent("icon_\(base)x\(base).png"))
    try appIcon(base * 2).write(to: set.appendingPathComponent("icon_\(base)x\(base)@2x.png"))
}
try FileManager.default.createDirectory(at: out.deletingLastPathComponent(), withIntermediateDirectories: true)
let p = Process()
p.executableURL = URL(fileURLWithPath: "/usr/bin/iconutil")
p.arguments = ["-c", "icns", set.path, "-o", out.path]
try p.run()
p.waitUntilExit()
try? FileManager.default.removeItem(at: set)
exit(p.terminationStatus)
