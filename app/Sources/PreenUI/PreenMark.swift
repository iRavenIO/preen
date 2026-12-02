import AppKit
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
