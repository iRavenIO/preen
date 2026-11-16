// Draws the pictures for the installer window and the disk image window.
// Usage: swift make-installer-art.swift <out folder>
// Writes installer-background.png, installer-background-dark.png (620 by 418 points at 2x),
// dmg-background.png (660 by 400 points) and dmg-background@2x.png.
// The mark is the one make-icon.swift draws (copied here, so the icon's output is unchanged).
import AppKit
import CoreGraphics
import Foundation

let space = CGColorSpace(name: CGColorSpace.sRGB)!

func makeContext(_ w: Int, _ h: Int) -> CGContext {
    CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0,
              space: space, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
}

// Draws Preen's mark in rect, faded by alpha.
func drawMark(_ ctx: CGContext, _ rect: CGRect, alpha: CGFloat) {
    let path = CGPath(roundedRect: rect, cornerWidth: rect.width * 0.225,
                      cornerHeight: rect.width * 0.225, transform: nil)
    ctx.saveGState()
    ctx.setAlpha(alpha)
    ctx.beginTransparencyLayer(auxiliaryInfo: nil)
    ctx.addPath(path)
    ctx.clip()
    let grad = CGGradient(colorsSpace: space, colors: [
        CGColor(red: 0.36, green: 0.16, blue: 0.78, alpha: 1),
        CGColor(red: 0.93, green: 0.30, blue: 0.62, alpha: 1),
    ] as CFArray, locations: [0, 1])!
    ctx.drawLinearGradient(grad, start: CGPoint(x: rect.minX, y: rect.maxY),
                           end: CGPoint(x: rect.maxX, y: rect.minY), options: [])
    ctx.setStrokeColor(CGColor(red: 1, green: 1, blue: 1, alpha: 0.95))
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
    ctx.endTransparencyLayer()
    ctx.restoreGState()
}

// A 2x picture is saved at 144 dpi so that it measures half its pixels in points.
func save(_ ctx: CGContext, _ url: URL, twoX: Bool = false) throws {
    let rep = NSBitmapImageRep(cgImage: ctx.makeImage()!)
    if twoX { rep.size = NSSize(width: ctx.width / 2, height: ctx.height / 2) }
    try rep.representation(using: .png, properties: [:])!.write(to: url)
}

// Installer window: the mark, soft, at the lower left, on a transparent ground.
func installer(dark: Bool) -> CGContext {
    let scale: CGFloat = 2
    let ctx = makeContext(Int(620 * scale), Int(418 * scale))
    let size: CGFloat = 230 * scale
    let margin: CGFloat = -30 * scale  // lets the mark bleed off the corner
    drawMark(ctx, CGRect(x: margin, y: margin, width: size, height: size), alpha: dark ? 0.22 : 0.14)
    return ctx
}

// Disk image window: dark brand gradient, words, and an arrow between the two icon places.
func dmg(scale: CGFloat) -> CGContext {
    let w = 660 * scale, h = 400 * scale
    let ctx = makeContext(Int(w), Int(h))
    let grad = CGGradient(colorsSpace: space, colors: [
        CGColor(red: 0.12, green: 0.07, blue: 0.26, alpha: 1),
        CGColor(red: 0.30, green: 0.10, blue: 0.38, alpha: 1),
    ] as CFArray, locations: [0, 1])!
    ctx.drawLinearGradient(grad, start: CGPoint(x: 0, y: h), end: CGPoint(x: w, y: 0), options: [])

    // Finder coordinates run from the top; the context runs from the bottom.
    func y(_ top: CGFloat) -> CGFloat { (400 - top) * scale }

    // The words, centred, above the icons.
    let gc = NSGraphicsContext(cgContext: ctx, flipped: false)
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = gc
    let text = NSAttributedString(string: "Drag Preen to Applications", attributes: [
        .font: NSFont.systemFont(ofSize: 22 * scale, weight: .semibold),
        .foregroundColor: NSColor.white,
    ])
    let tw = text.size()
    text.draw(at: NSPoint(x: (w - tw.width) / 2, y: y(62) - tw.height / 2))
    NSGraphicsContext.restoreGraphicsState()

    // Two soft, near-white plates behind the icon names. Finder draws those names in dark
    // text, so they need a light ground. The icons are 128 points at x 180 and x 480, y 200,
    // so the names sit at about y 270 to 295 from the top.
    for cx in [CGFloat(180), CGFloat(480)] {
        let plate = CGRect(x: (cx - 100) * scale, y: y(302), width: 200 * scale, height: 36 * scale)
        let path = CGPath(roundedRect: plate, cornerWidth: 12 * scale, cornerHeight: 12 * scale, transform: nil)
        ctx.saveGState()
        ctx.setShadow(offset: CGSize(width: 0, height: -2 * scale), blur: 10 * scale,
                      color: CGColor(red: 0, green: 0, blue: 0, alpha: 0.25))
        ctx.setFillColor(CGColor(red: 0.96, green: 0.95, blue: 0.98, alpha: 0.92))
        ctx.addPath(path)
        ctx.fillPath()
        ctx.restoreGState()
        ctx.setStrokeColor(CGColor(red: 1, green: 1, blue: 1, alpha: 0.35))
        ctx.setLineWidth(1 * scale)
        ctx.addPath(path)
        ctx.strokePath()
    }

    // The arrow from x 180 to x 480 at y 200. It stops short of the icons.
    ctx.setStrokeColor(CGColor(red: 1, green: 1, blue: 1, alpha: 0.75))
    ctx.setLineWidth(5 * scale)
    ctx.setLineCap(.round)
    ctx.setLineJoin(.round)
    let x0 = 260 * scale, x1 = 400 * scale, ay = y(200)
    ctx.move(to: CGPoint(x: x0, y: ay))
    ctx.addLine(to: CGPoint(x: x1, y: ay))
    ctx.move(to: CGPoint(x: x1 - 16 * scale, y: ay + 16 * scale))
    ctx.addLine(to: CGPoint(x: x1, y: ay))
    ctx.addLine(to: CGPoint(x: x1 - 16 * scale, y: ay - 16 * scale))
    ctx.strokePath()
    return ctx
}

guard CommandLine.arguments.count == 2 else {
    FileHandle.standardError.write(Data("usage: make-installer-art.swift <out folder>\n".utf8))
    exit(2)
}
let out = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
try save(installer(dark: false), out.appendingPathComponent("installer-background.png"), twoX: true)
try save(installer(dark: true), out.appendingPathComponent("installer-background-dark.png"), twoX: true)
try save(dmg(scale: 1), out.appendingPathComponent("dmg-background.png"))
try save(dmg(scale: 2), out.appendingPathComponent("dmg-background@2x.png"), twoX: true)
