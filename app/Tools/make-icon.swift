// Draws the Preen icon and builds an .icns.
// Usage: swift make-icon.swift <output.icns>
//        swift make-icon.swift --raven <output.png> <pixels>   (the bird alone, for the installer)
import AppKit
import CoreImage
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

    /// The colour behind the line, as `raven.svg` paints it: a cyan disc with a
    /// violet blob over it, both blurred, seen through the bird. Returns the
    /// picture and the part of the drawing it covers (units as above, y down).
    static func field(pixelsPerUnit d: CGFloat) -> (image: CGImage, rect: CGRect)? {
        // From the svg's colour group to the drawing: its own transform, then
        // the bird's middle, the 430 box and the mirror.
        let mid = CGPoint(x: 215.0005, y: 216.9603)
        let pivot = CGPoint(x: 238.762, y: -16.565)
        let toUnits = CGAffineTransform(scaleX: 2.4, y: 2.4)
            .concatenating(CGAffineTransform(translationX: -pivot.x, y: -pivot.y))
            .concatenating(CGAffineTransform(rotationAngle: -94 * .pi / 180))
            .concatenating(CGAffineTransform(translationX: pivot.x - mid.x, y: pivot.y - mid.y))
            .concatenating(CGAffineTransform(scaleX: -1 / 430, y: 1 / 430))
        // The blur of the file, 52.5, in the box's own units: this is how the
        // published pictures of the raven were made, and what Aviary shows.
        let sigma = 52.5 / 430

        let cyan = CGPath(ellipseIn: CGRect(x: -250, y: -250, width: 500, height: 500), transform: nil)
        let violet = CGMutablePath()
        violet.move(to: CGPoint(x: 113.242, y: -295.384))
        violet.addCurve(to: CGPoint(x: 289.742, y: -118.884), control1: CGPoint(x: 210.720, y: -295.384),
                        control2: CGPoint(x: 289.742, y: -216.362))
        violet.addCurve(to: CGPoint(x: 113.242, y: 57.616), control1: CGPoint(x: 289.742, y: -21.406),
                        control2: CGPoint(x: 210.720, y: 57.616))
        violet.addCurve(to: CGPoint(x: 7.952, y: -3.015), control1: CGPoint(x: 69.294, y: 57.616),
                        control2: CGPoint(x: 38.846, y: 23.559))
        violet.addCurve(to: CGPoint(x: -63.258, y: -118.884), control1: CGPoint(x: -29.679, y: -35.384),
                        control2: CGPoint(x: -63.258, y: -65.353))
        violet.addCurve(to: CGPoint(x: 113.242, y: -295.384), control1: CGPoint(x: -63.258, y: -216.362),
                        control2: CGPoint(x: 15.764, y: -295.384))
        violet.closeSubpath()

        // Paint well beyond the bird, so the blur has colour on every side.
        let paint = CGRect(x: -2.6, y: -2.6, width: 5.2, height: 5.2)
        let side = Int((paint.width * d).rounded())
        let space = CGColorSpace(name: CGColorSpace.sRGB)!
        guard let ctx = CGContext(data: nil, width: side, height: side, bitsPerComponent: 8, bytesPerRow: 0,
                                  space: space, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)
        else { return nil }
        // Row 0 of the picture is the top, as y down in the drawing.
        ctx.translateBy(x: 0, y: CGFloat(side))
        ctx.scaleBy(x: d, y: -d)
        ctx.translateBy(x: -paint.minX, y: -paint.minY)
        ctx.concatenate(toUnits)
        func hex(_ v: UInt32) -> CGColor {
            CGColor(colorSpace: space, components: [CGFloat((v >> 16) & 0xFF) / 255,
                                                    CGFloat((v >> 8) & 0xFF) / 255, CGFloat(v & 0xFF) / 255, 1])!
        }
        ctx.addPath(cyan)
        ctx.setFillColor(hex(0x4BE1EC))
        ctx.fillPath()
        ctx.addPath(violet)
        ctx.setFillColor(hex(0xCB5EEE))
        ctx.fillPath()
        guard let sharp = ctx.makeImage() else { return nil }

        // Keep the part around the bird. Core Image counts rows from the bottom.
        let keep = CGRect(x: -0.6, y: -0.6, width: 1.2, height: 1.2)
        let px = CGRect(x: (keep.minX - paint.minX) * d, y: (paint.maxY - keep.maxY) * d,
                        width: keep.width * d, height: keep.height * d).integral
        let blurred = CIImage(cgImage: sharp).applyingGaussianBlur(sigma: sigma * d)
        let ci = CIContext(options: [.workingColorSpace: space, .outputColorSpace: space])
        guard let out = ci.createCGImage(blurred, from: px, format: .RGBA8, colorSpace: space) else { return nil }
        return (out, keep)
    }
}

/// A colour given as sRGB hex: the values Aviary's icon holds.
func srgb(_ v: UInt32) -> CGColor {
    CGColor(colorSpace: CGColorSpace(name: CGColorSpace.sRGB)!, components: [
        CGFloat((v >> 16) & 0xFF) / 255, CGFloat((v >> 8) & 0xFF) / 255, CGFloat(v & 0xFF) / 255, 1])!
}

/// Draws the raven with its middle at centre, one unit of the drawing being
/// unit points. The same outline is drawn for the app in
/// Sources/PreenUI/PreenMark.swift.
func drawRaven(_ ctx: CGContext, centre: CGPoint, unit u: CGFloat, weight: CGFloat) {
    var place = CGAffineTransform(translationX: centre.x, y: centre.y).scaledBy(x: u, y: -u)
    // The bird is drawn in white on a mask, and the colour shows through it.
    let gray = CGColorSpaceCreateDeviceGray()
    let all = CGRect(x: 0, y: 0, width: ctx.width, height: ctx.height)
    let mask = CGContext(data: nil, width: ctx.width, height: ctx.height, bitsPerComponent: 8, bytesPerRow: 0,
                         space: gray, bitmapInfo: CGImageAlphaInfo.none.rawValue)!
    mask.setFillColor(gray: 0, alpha: 1)
    mask.fill(all)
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
    // Aviary's colour shows through the bird: see `RavenOutline.field`.
    guard let field = RavenOutline.field(pixelsPerUnit: 256) else { return }
    ctx.saveGState()
    ctx.clip(to: all, mask: mask.makeImage()!)
    ctx.interpolationQuality = .high
    ctx.draw(field.image, in: field.rect.applying(place))
    ctx.restoreGState()
}

/// The raven alone on a clear ground, filling a square of px pixels: the
/// installer's pictures use it.
func ravenAlone(_ px: Int) -> Data {
    let s = CGFloat(px)
    let ctx = CGContext(data: nil, width: px, height: px, bitsPerComponent: 8, bytesPerRow: 0,
                        space: CGColorSpace(name: CGColorSpace.sRGB)!,
                        bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
    // The bird is 0.90 by 0.78 units with its line; leave a little room.
    drawRaven(ctx, centre: CGPoint(x: s / 2, y: s / 2), unit: s / 0.95, weight: 1)
    return NSBitmapImageRep(cgImage: ctx.makeImage()!).representation(using: .png, properties: [:])!
}

func render(_ px: Int) -> Data {
    let s = CGFloat(px)
    let space = CGColorSpace(name: CGColorSpace.sRGB)!
    let ctx = CGContext(data: nil, width: px, height: px, bitsPerComponent: 8, bytesPerRow: 0,
                        space: space, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!

    // Rounded square with the usual margin around it: Aviary's dark tile, a
    // little lighter at the top, with a soft shadow under it.
    let inset = s * 0.0977
    let rect = CGRect(x: inset, y: inset, width: s - 2 * inset, height: s - 2 * inset)
    let tile = CGPath(roundedRect: rect, cornerWidth: rect.width * 0.225,
                      cornerHeight: rect.width * 0.225, transform: nil)
    ctx.saveGState()
    ctx.setShadow(offset: CGSize(width: 0, height: -s * 0.008), blur: s * 0.025,
                  color: CGColor(gray: 0, alpha: 0.35))
    ctx.addPath(tile)
    ctx.setFillColor(srgb(0x090C12))
    ctx.fillPath()
    ctx.restoreGState()
    ctx.saveGState()
    ctx.addPath(tile)
    ctx.clip()
    let ground = CGGradient(colorsSpace: space, colors: [
        srgb(0x1C2130), srgb(0x090C12),
    ] as CFArray, locations: [0, 1])!
    ctx.drawLinearGradient(ground, start: CGPoint(x: 0, y: rect.maxY), end: CGPoint(x: 0, y: rect.minY), options: [])
    ctx.restoreGState()

    // The raven, beak to the left. A small icon gets a thicker line; a large
    // one has Aviary's fine line.
    let weight: CGFloat = px <= 32 ? 2.2 : (px <= 64 ? 1.6 : 1.0)
    drawRaven(ctx, centre: CGPoint(x: rect.midX, y: rect.midY), unit: rect.width * RavenOutline.tileShare,
              weight: weight)

    let rep = NSBitmapImageRep(cgImage: ctx.makeImage()!)
    return rep.representation(using: .png, properties: [:])!
}

let args = CommandLine.arguments
if args.count == 4, args[1] == "--raven", let px = Int(args[3]), px > 0 {
    try ravenAlone(px).write(to: URL(fileURLWithPath: args[2]))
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
