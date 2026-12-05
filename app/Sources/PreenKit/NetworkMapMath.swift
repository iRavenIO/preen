import CoreGraphics
import Foundation

/// Where a place on the world map is drawn. The map is equirectangular: longitude and latitude are straight lines.
public enum NetworkMapMath {
    /// The point of `lon`, `lat` (degrees) in a map of `size`: x = (lon + 180) / 360 · w, y = (90 − lat) / 180 · h.
    public static func project(lon: Double, lat: Double, in size: CGSize) -> CGPoint {
        CGPoint(x: (lon + 180) / 360 * size.width, y: (90 - lat) / 180 * size.height)
    }

    /// The largest size of 2 by 1 that fits inside `size`.
    public static func fitted(_ size: CGSize) -> CGSize {
        let w = max(0, min(size.width, size.height * 2))
        return CGSize(width: w, height: w / 2)
    }

    /// Which names to draw, in the order given: a name whose box meets the box of a name already kept is skipped.
    public static func keepLabels(_ boxes: [CGRect]) -> [Bool] {
        var kept: [CGRect] = []
        return boxes.map { b in
            if kept.contains(where: { $0.intersects(b) }) { return false }
            kept.append(b)
            return true
        }
    }

    /// The nearest place to `point` within its radius plus `slack`, for pointing at a point.
    public static func hit(_ point: CGPoint, places: [NetPlace], in size: CGSize, slack: CGFloat = 4) -> NetPlace? {
        var best: (NetPlace, CGFloat)?
        for p in places {
            let c = project(lon: p.lon, lat: p.lat, in: size)
            let d = hypot(c.x - point.x, c.y - point.y)
            guard d <= CGFloat(p.radius) + slack else { continue }
            if best == nil || d < best!.1 { best = (p, d) }
        }
        return best?.0
    }
}
