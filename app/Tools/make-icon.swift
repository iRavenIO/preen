// Draws the Preen icon and builds an .icns.
// Usage: swift make-icon.swift <output.icns>
import AppKit
import CoreGraphics
import Foundation

func render(_ px: Int) -> Data {
    let s = CGFloat(px)
    let space = CGColorSpace(name: CGColorSpace.sRGB)!
    let ctx = CGContext(data: nil, width: px, height: px, bitsPerComponent: 8, bytesPerRow: 0,
                        space: space, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!

    // Rounded square with the usual margin around it.
    let inset = s * 0.0977
    let rect = CGRect(x: inset, y: inset, width: s - 2 * inset, height: s - 2 * inset)
    let path = CGPath(roundedRect: rect, cornerWidth: rect.width * 0.225,
                      cornerHeight: rect.width * 0.225, transform: nil)
    ctx.saveGState()
    ctx.addPath(path)
    ctx.clip()
    let grad = CGGradient(colorsSpace: space, colors: [
        CGColor(red: 0.36, green: 0.16, blue: 0.78, alpha: 1),
        CGColor(red: 0.93, green: 0.30, blue: 0.62, alpha: 1),
    ] as CFArray, locations: [0, 1])!
    ctx.drawLinearGradient(grad, start: CGPoint(x: rect.minX, y: rect.maxY),
                           end: CGPoint(x: rect.maxX, y: rect.minY), options: [])

    // A soft arc and three rising strokes, like a brush sweep.
    // The same shape is drawn for the app in Sources/PreenUI/PreenMark.swift.
    let white = CGColor(red: 1, green: 1, blue: 1, alpha: 0.95)
    ctx.setStrokeColor(white)
    ctx.setLineCap(.round)
    let cx = rect.midX, cy = rect.midY, u = rect.width
    ctx.setLineWidth(u * 0.075)
    ctx.addArc(center: CGPoint(x: cx, y: cy - u * 0.04), radius: u * 0.27,
               startAngle: .pi * 1.08, endAngle: .pi * 1.92, clockwise: false)
    ctx.strokePath()
    for (i, h) in [0.20, 0.30, 0.40].enumerated() {
        let x = cx - u * 0.12 + CGFloat(i) * u * 0.12
        ctx.setLineWidth(u * 0.06)
        ctx.move(to: CGPoint(x: x, y: cy - u * 0.02))
        ctx.addLine(to: CGPoint(x: x + u * 0.03, y: cy - u * 0.02 + u * CGFloat(h)))
        ctx.strokePath()
    }
    ctx.restoreGState()

    let rep = NSBitmapImageRep(cgImage: ctx.makeImage()!)
    return rep.representation(using: .png, properties: [:])!
}

guard CommandLine.arguments.count == 2 else {
    FileHandle.standardError.write(Data("usage: make-icon.swift <output.icns>\n".utf8))
    exit(2)
}
let out = URL(fileURLWithPath: CommandLine.arguments[1])
let set = FileManager.default.temporaryDirectory
    .appendingPathComponent("preen-\(getpid()).iconset")
try? FileManager.default.removeItem(at: set)
try FileManager.default.createDirectory(at: set, withIntermediateDirectories: true)
for base in [16, 32, 128, 256, 512] {
    try render(base).write(to: set.appendingPathComponent("icon_\(base)x\(base).png"))
    try render(base * 2).write(to: set.appendingPathComponent("icon_\(base)x\(base)@2x.png"))
}
try FileManager.default.createDirectory(at: out.deletingLastPathComponent(), withIntermediateDirectories: true)
let p = Process()
p.executableURL = URL(fileURLWithPath: "/usr/bin/iconutil")
p.arguments = ["-c", "icns", set.path, "-o", out.path]
try p.run()
p.waitUntilExit()
try? FileManager.default.removeItem(at: set)
exit(p.terminationStatus)
