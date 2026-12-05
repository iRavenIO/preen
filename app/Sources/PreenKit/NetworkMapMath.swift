import CoreGraphics
import Foundation

/// Where a place on the world map is drawn. The map is equirectangular: longitude and latitude are straight lines.
/// It shows latitudes 84 to -58 (design 17.6): Antarctica and the far north are left out.
public enum NetworkMapMath {
    /// The northern edge of the map, in degrees.
    public static let latTop = 84.0
    /// The southern edge of the map, in degrees.
    public static let latBottom = -58.0
    /// Width to height: 360 degrees of longitude to 142 of latitude.
    public static let aspect = 360.0 / 142.0

    /// True when `lat` lies on the map: a point outside it is not drawn and not hit.
    public static func onMap(lat: Double) -> Bool { lat.isFinite && lat <= latTop && lat >= latBottom }

    /// The point of `lon`, `lat` (degrees) in a map of `size`: x = (lon + 180) / 360 · w,
    /// y = (latTop − lat) / (latTop − latBottom) · h.
    public static func project(lon: Double, lat: Double, in size: CGSize) -> CGPoint {
        CGPoint(x: (lon + 180) / 360 * size.width, y: (latTop - lat) / (latTop - latBottom) * size.height)
    }

    /// The largest size of `aspect` that fits inside `size`.
    public static func fitted(_ size: CGSize) -> CGSize {
        let w = max(0, min(size.width, size.height * aspect))
        return CGSize(width: w, height: w / aspect)
    }

    /// True when a land ring is drawn: false for a ring whose every latitude is south of the map (Antarctica).
    public static func drawsRing(_ ring: [[Double]]) -> Bool {
        ring.contains { $0.count >= 2 && $0[1] >= latBottom }
    }

    /// Which names to draw, in the order given: a name whose box meets the box of a name already kept, or one of
    /// `avoiding` (the points on the map), is skipped.
    public static func keepLabels(_ boxes: [CGRect], avoiding: [CGRect] = []) -> [Bool] {
        var kept: [CGRect] = []
        return boxes.map { b in
            if kept.contains(where: { $0.intersects(b) }) || avoiding.contains(where: { $0.intersects(b) }) { return false }
            kept.append(b)
            return true
        }
    }

    /// The nearest place to `point` within its full radius `radius(place)` plus `slack`, for pointing at a point. A
    /// place outside the map's latitudes is never hit.
    public static func hit(_ point: CGPoint, places: [NetPlace], radius: (NetPlace) -> Double, in size: CGSize,
                           slack: CGFloat = 4) -> NetPlace? {
        var best: (NetPlace, CGFloat)?
        for p in places where onMap(lat: p.lat) {
            let c = project(lon: p.lon, lat: p.lat, in: size)
            let d = hypot(c.x - point.x, c.y - point.y)
            guard d <= CGFloat(radius(p)) + slack else { continue }
            if best == nil || d < best!.1 { best = (p, d) }
        }
        return best?.0
    }
}
