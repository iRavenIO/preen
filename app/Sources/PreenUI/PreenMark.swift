import AppKit
import SwiftUI

/// The glyph of the Dock icon: a soft arc and three rising strokes, like a brush
/// sweep. The numbers are those of `Tools/make-icon.swift`, there in a frame with
/// the origin at the bottom left and here flipped to the top left.
///
/// By default the shape is drawn as in the icon: the rect is the whole tile, and
/// the glyph sits in its middle. With `fitted` the glyph itself fills the rect,
/// which is what a lone mark needs. `weight` thickens the strokes for a small size.
struct PreenGlyph: Shape {
    var fitted = false
    var weight: CGFloat = 1

    /// The outline of the glyph for a tile of side 1, centred on the origin.
    private static func unit(weight: CGFloat) -> Path {
        var out = Path()
        // Soft arc: centre a little below the middle (y is down here), a bowl.
        var arc = Path()
        arc.addRelativeArc(center: CGPoint(x: 0, y: 0.04), radius: 0.27,
                           startAngle: .radians(-1.08 * .pi), delta: .radians(-(1.92 - 1.08) * .pi))
        out.addPath(arc.strokedPath(StrokeStyle(lineWidth: 0.075 * weight, lineCap: .round)))
        for (i, h) in [0.20, 0.30, 0.40].enumerated() {
            let x = -0.12 + CGFloat(i) * 0.12
            var line = Path()
            line.move(to: CGPoint(x: x, y: 0.02))
            line.addLine(to: CGPoint(x: x + 0.03, y: 0.02 - CGFloat(h)))
            out.addPath(line.strokedPath(StrokeStyle(lineWidth: 0.06 * weight, lineCap: .round)))
        }
        return out
    }

    func path(in rect: CGRect) -> Path {
        let unit = Self.unit(weight: weight)
        if !fitted {
            let u = rect.width
            return unit.applying(CGAffineTransform(translationX: rect.midX, y: rect.midY).scaledBy(x: u, y: u))
        }
        let b = unit.boundingRect
        let k = min(rect.width / b.width, rect.height / b.height)
        let t = CGAffineTransform(translationX: rect.midX, y: rect.midY).scaledBy(x: k, y: k)
            .translatedBy(x: -b.midX, y: -b.midY)
        return unit.applying(t)
    }
}

/// The glyph for the menu bar, as a template image: macOS tints it like every
/// other item, so it is drawn in black and carries only its shape.
@MainActor
public enum MenuBarGlyph {
    /// The height of the item in points.
    static let height: CGFloat = 18
    /// A little thicker than in the icon, so it holds at this size.
    static let weight: CGFloat = 1.3

    public static let image: NSImage = make()

    private static func make() -> NSImage {
        let side = height
        let view = PreenGlyph(fitted: true, weight: weight).fill(Color.black)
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
