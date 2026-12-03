import AppKit
import CoreImage
import SwiftUI

/// The raven of iRaven, beak to the left: the mirrored form is Preen's own.
/// The numbers come from `Tools/brand/raven-path.py`. The 430 box of the drawing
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

/// The glyph of the Dock icon: the raven. `Tools/make-icon.swift` draws the same
/// outline, there in a frame with the origin at the bottom left.
///
/// The shape is the centre line of the bird; `RavenMark` draws it with its
/// width. By default the rect is the whole tile and the glyph sits in its
/// middle. With `fitted` the drawn glyph itself fills the rect, which is what a
/// lone mark needs. `weight` thickens the line for a small size.
struct PreenGlyph: Shape {
    var fitted = false
    var weight: CGFloat = 1

    /// The width of the line in a rect.
    func lineWidth(in rect: CGRect) -> CGFloat { RavenOutline.stroke * weight * scale(in: rect) }

    /// How many points one unit of the drawing is in a rect.
    func scale(in rect: CGRect) -> CGFloat {
        if !fitted { return rect.width * RavenOutline.tileShare }
        let b = Self.centre.boundingRect
        let line = RavenOutline.stroke * weight
        return min(rect.width / (b.width + line), rect.height / (b.height + line))
    }

    private static let centre: Path = {
        var p = Path(RavenOutline.strokes())
        p.addPath(Path(RavenOutline.beak()))
        return p
    }()

    private func place(in rect: CGRect) -> CGAffineTransform {
        let k = scale(in: rect)
        let b = fitted ? Self.centre.boundingRect : .zero
        return CGAffineTransform(translationX: rect.midX, y: rect.midY).scaledBy(x: k, y: k)
            .translatedBy(x: -b.midX, y: -b.midY)
    }

    /// The centre line: the open lines and the beak.
    func path(in rect: CGRect) -> Path { Self.centre.applying(place(in: rect)) }

    /// Where the colour field of `RavenOutline.field` goes in a rect.
    func fieldRect(_ field: CGRect, in rect: CGRect) -> CGRect { field.applying(place(in: rect)) }

    /// The beak alone, which is also filled.
    func beak(in rect: CGRect) -> Path { Path(RavenOutline.beak()).applying(place(in: rect)) }
}

/// The raven drawn with its line: round ends and joins, the beak filled.
struct RavenMark<S: ShapeStyle>: View {
    var glyph = PreenGlyph()
    var style: S

    var body: some View {
        Canvas { ctx, size in
            let rect = CGRect(origin: .zero, size: size)
            let line = StrokeStyle(lineWidth: glyph.lineWidth(in: rect), lineCap: .round, lineJoin: .round)
            ctx.drawLayer { layer in
                layer.stroke(glyph.path(in: rect), with: .color(.black), style: line)
                layer.fill(glyph.beak(in: rect), with: .color(.black))
                layer.blendMode = .sourceIn
                layer.fill(Path(rect), with: .style(style))
            }
        }
    }
}

/// The raven in Aviary's colours: the blurred violet and cyan of `raven.svg`
/// seen through the line. The picture is made once and scaled; the colour is
/// soft, so a small picture is enough at every size.
struct BrandRaven: View {
    var glyph = PreenGlyph(fitted: true)

    nonisolated(unsafe) private static let field = RavenOutline.field(pixelsPerUnit: 160)

    var body: some View {
        Canvas { ctx, size in
            let rect = CGRect(origin: .zero, size: size)
            let line = StrokeStyle(lineWidth: glyph.lineWidth(in: rect), lineCap: .round, lineJoin: .round)
            ctx.drawLayer { layer in
                layer.stroke(glyph.path(in: rect), with: .color(.black), style: line)
                layer.fill(glyph.beak(in: rect), with: .color(.black))
                layer.blendMode = .sourceIn
                if let field = Self.field {
                    layer.draw(Image(decorative: field.image, scale: 1), in: glyph.fieldRect(field.rect, in: rect))
                } else {
                    layer.fill(Path(rect), with: .color(Palette.ravenViolet))
                }
            }
        }
    }
}

/// The glyph for the menu bar, as a template image: macOS tints it like every
/// other item, so it is drawn in black and carries only its shape.
@MainActor
public enum MenuBarGlyph {
    /// The height of the item in points.
    static let height: CGFloat = 18
    /// Thicker than in the icon, so the line holds at this size.
    static let weight: CGFloat = 2.2

    public static let image: NSImage = make()

    private static func make() -> NSImage {
        let side = height
        let view = RavenMark(glyph: PreenGlyph(fitted: true, weight: weight), style: Color.black)
            .frame(width: side - 2, height: side - 2)
            .frame(width: side, height: side)
        let r = ImageRenderer(content: view)
        r.scale = 3
        guard let cg = r.cgImage else {
            let empty = NSImage(size: NSSize(width: side, height: side))
            empty.isTemplate = true
            return empty
        }
        let image = NSImage(cgImage: cg, size: NSSize(width: side, height: side))
        image.isTemplate = true
        return image
    }
}
