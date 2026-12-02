// Draws the Preen icon and builds an .icns.
// Usage: swift make-icon.swift <output.icns>
import AppKit
import CoreGraphics
import Foundation

/// The raven of iRaven, beak to the left: the mirrored form is Preen's own.
/// The numbers come from `Tools/brand/raven-path.py`, as in Sources/PreenUI/PreenMark.swift. The 430 box of the drawing
/// is 1, the origin is the middle of the bird and y is down.
enum RavenOutline {
    /// The width of the line in the drawing.
    static let stroke: CGFloat = 0.0279
    /// How much of a tile's side the drawing's box takes.
    static let tileShare: CGFloat = 0.82

    /// The open lines of the bird.
    static func strokes() -> CGPath {
        let p = CGMutablePath()
        p.move(to: CGPoint(x: 0.0083, y: 0.2803))
        p.addLine(to: CGPoint(x: 0.0407, y: 0.3137))
        p.addLine(to: CGPoint(x: -0.0116, y: 0.3675))
        p.addLine(to: CGPoint(x: -0.1031, y: 0.3675))
        p.move(to: CGPoint(x: -0.1047, y: 0.2615))
        p.addLine(to: CGPoint(x: -0.0523, y: 0.3145))
        p.addLine(to: CGPoint(x: -0.1047, y: 0.3675))
        p.addLine(to: CGPoint(x: -0.1612, y: 0.3675))
        p.move(to: CGPoint(x: -0.2868, y: 0.0333))
        p.addCurve(to: CGPoint(x: -0.3395, y: 0.0263), control1: CGPoint(x: -0.3040, y: 0.0379), control2: CGPoint(x: -0.3229, y: 0.0359))
        p.addLine(to: CGPoint(x: -0.2908, y: -0.0583))
        p.addLine(to: CGPoint(x: -0.2908, y: -0.0583))
        p.move(to: CGPoint(x: -0.2907, y: -0.0608))
        p.addCurve(to: CGPoint(x: -0.3581, y: -0.0621), control1: CGPoint(x: -0.3076, y: -0.0525), control2: CGPoint(x: -0.3312, y: -0.0473))
        p.addLine(to: CGPoint(x: -0.2785, y: -0.2005))
        p.move(to: CGPoint(x: -0.2885, y: -0.2930))
        p.addCurve(to: CGPoint(x: -0.1850, y: -0.3854), control1: CGPoint(x: -0.2865, y: -0.3469), control2: CGPoint(x: -0.2400, y: -0.3895))
        p.addCurve(to: CGPoint(x: -0.0976, y: -0.3075), control1: CGPoint(x: -0.1416, y: -0.3821), control2: CGPoint(x: -0.1058, y: -0.3502))
        p.addLine(to: CGPoint(x: -0.0470, y: -0.1204))
        p.move(to: CGPoint(x: -0.2781, y: -0.2006))
        p.addLine(to: CGPoint(x: -0.2884, y: -0.2840))
        p.addCurve(to: CGPoint(x: -0.2885, y: -0.2930), control1: CGPoint(x: -0.2886, y: -0.2870), control2: CGPoint(x: -0.2886, y: -0.2900))
        p.move(to: CGPoint(x: -0.0470, y: -0.1204))
        p.addLine(to: CGPoint(x: 0.4488, y: 0.3755))
        p.addLine(to: CGPoint(x: 0.3798, y: 0.3853))
        p.addCurve(to: CGPoint(x: 0.3008, y: 0.3590), control1: CGPoint(x: 0.3508, y: 0.3895), control2: CGPoint(x: 0.3215, y: 0.3797))
        p.addLine(to: CGPoint(x: 0.2619, y: 0.3201))
        p.addLine(to: CGPoint(x: -0.0618, y: 0.2610))
        p.addCurve(to: CGPoint(x: -0.2868, y: 0.0333), control1: CGPoint(x: -0.1787, y: 0.2397), control2: CGPoint(x: -0.2674, y: 0.1473))
        p.move(to: CGPoint(x: -0.1287, y: 0.0610))
        p.addLine(to: CGPoint(x: -0.0342, y: 0.1555))
        p.addCurve(to: CGPoint(x: 0.0676, y: 0.1755), control1: CGPoint(x: -0.0075, y: 0.1822), control2: CGPoint(x: 0.0328, y: 0.1901))
        p.addLine(to: CGPoint(x: 0.1026, y: 0.1608))
        p.move(to: CGPoint(x: -0.0069, y: 0.0513))
        p.addLine(to: CGPoint(x: 0.1097, y: 0.1679))
        p.addCurve(to: CGPoint(x: 0.2115, y: 0.1879), control1: CGPoint(x: 0.1364, y: 0.1946), control2: CGPoint(x: 0.1767, y: 0.2025))
        p.addLine(to: CGPoint(x: 0.2383, y: 0.1766))
        return p
    }

    /// The beak: filled, and outlined like the rest.
    static func beak() -> CGPath {
        let p = CGMutablePath()
        p.move(to: CGPoint(x: -0.2853, y: -0.2553))
        p.addLine(to: CGPoint(x: -0.4488, y: -0.2827))
        p.addLine(to: CGPoint(x: -0.4201, y: -0.3200))
        p.addCurve(to: CGPoint(x: -0.3695, y: -0.3469), control1: CGPoint(x: -0.4079, y: -0.3358), control2: CGPoint(x: -0.3895, y: -0.3456))
        p.addLine(to: CGPoint(x: -0.2642, y: -0.3540))
        p.closeSubpath()
        return p
    }
}

func render(_ px: Int) -> Data {
    let s = CGFloat(px)
    let space = CGColorSpace(name: CGColorSpace.sRGB)!
    let ctx = CGContext(data: nil, width: px, height: px, bitsPerComponent: 8, bytesPerRow: 0,
                        space: space, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!

    // Rounded square with the usual margin around it, in the deep navy of the brand.
    let inset = s * 0.0977
    let rect = CGRect(x: inset, y: inset, width: s - 2 * inset, height: s - 2 * inset)
    let tile = CGPath(roundedRect: rect, cornerWidth: rect.width * 0.225,
                      cornerHeight: rect.width * 0.225, transform: nil)
    ctx.addPath(tile)
    ctx.setFillColor(CGColor(red: 0.071, green: 0.075, blue: 0.192, alpha: 1))
    ctx.fillPath()

    // The raven, beak to the left. The same outline is drawn for the app in
    // Sources/PreenUI/PreenMark.swift. A small icon gets a thicker line.
    let weight: CGFloat = px <= 32 ? 2.4 : (px <= 64 ? 1.8 : 1.25)
    let u = rect.width * RavenOutline.tileShare
    var place = CGAffineTransform(translationX: rect.midX, y: rect.midY).scaledBy(x: u, y: -u)
    // The bird is drawn in white on a mask, and the gradient shows through it.
    let gray = CGColorSpaceCreateDeviceGray()
    let mask = CGContext(data: nil, width: px, height: px, bitsPerComponent: 8, bytesPerRow: 0,
                         space: gray, bitmapInfo: CGImageAlphaInfo.none.rawValue)!
    mask.setFillColor(gray: 0, alpha: 1)
    mask.fill(CGRect(x: 0, y: 0, width: s, height: s))
    mask.setStrokeColor(gray: 1, alpha: 1)
    mask.setFillColor(gray: 1, alpha: 1)
    mask.setLineCap(.round)
    mask.setLineJoin(.round)
    mask.setLineWidth(RavenOutline.stroke * weight * u)
    let beak = RavenOutline.beak().copy(using: &place)!
    mask.addPath(RavenOutline.strokes().copy(using: &place)!)
    mask.addPath(beak)
    mask.strokePath()
    mask.addPath(beak)
    mask.fillPath()
    ctx.saveGState()
    ctx.clip(to: CGRect(x: 0, y: 0, width: s, height: s), mask: mask.makeImage()!)
    let grad = CGGradient(colorsSpace: space, colors: [
        CGColor(red: 0.796, green: 0.369, blue: 0.933, alpha: 1),
        CGColor(red: 0.294, green: 0.882, blue: 0.925, alpha: 1),
    ] as CFArray, locations: [0, 1])!
    // Violet at the head, cyan at the feet (y is up here).
    ctx.drawLinearGradient(grad, start: CGPoint(x: rect.minX + rect.width * 0.62, y: rect.maxY - rect.height * 0.12),
                           end: CGPoint(x: rect.minX + rect.width * 0.42, y: rect.maxY - rect.height * 0.88),
                           options: [.drawsBeforeStartLocation, .drawsAfterEndLocation])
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
