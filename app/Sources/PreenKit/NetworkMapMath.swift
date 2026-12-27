import CoreGraphics
import Foundation

/// One piece of the red layer of blocked places: a country's outline, or a disc for a city or for a
/// country without a shape. Points are in the map's own coordinates.
public struct BlockedShape: Equatable, Sendable {
    public enum Kind: Equatable, Sendable { case shape, disc }
    public var kind: Kind
    /// "country:CC" or "city:CC/Name", as `FwGeoBlocked.id`.
    public var key: String
    /// The rings of a shape, each a closed list of points; empty for a disc.
    public var rings: [[CGPoint]]
    /// The centre and radius of a disc; zero for a shape.
    public var center: CGPoint
    public var radius: CGFloat

    public init(kind: Kind, key: String, rings: [[CGPoint]] = [], center: CGPoint = .zero, radius: CGFloat = 0) {
        self.kind = kind; self.key = key; self.rings = rings; self.center = center; self.radius = radius
    }
}

/// Where a place on the world map is drawn. The map is equirectangular: longitude and latitude are straight lines.
/// It shows latitudes 84 to -58: Antarctica and the far north are left out.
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

    /// The radius of a blocked city's disc, in points.
    public static let blockedDisc: CGFloat = 9
    /// The opacity of the red fill and of its thin line.
    public static let blockedFill = 0.22
    public static let blockedLine = 0.55

    /// The red layer of `geoBlocked` in a map of `size`: a country with a shape is its rings; a city is a disc at its
    /// point; a country without a shape is a disc at its point from `countries`. A place with no point on the map is
    /// left out. Pure: the drawing is the map's.
    public static func blockedLayer(geoBlocked: [FwGeoBlocked], shapes: [String: NetShape], countries: [NetMapCountry],
                                    size: CGSize) -> [BlockedShape] {
        var out: [BlockedShape] = []
        var seen = Set<String>()
        for g in geoBlocked where seen.insert(g.id).inserted {
            if g.kind == "city" {
                guard let lon = g.lon, let lat = g.lat, lon.isFinite, onMap(lat: lat) else { continue }
                out.append(disc(g.id, lon: lon, lat: lat, size: size))
                continue
            }
            let code = g.code.uppercased()
            if let shape = shapes[code] {
                let rings: [[CGPoint]] = shape.rings.compactMap { flat in
                    var pts: [CGPoint] = []
                    var i = 0
                    while i + 1 < flat.count {
                        let lon = flat[i], lat = flat[i + 1]
                        if lon.isFinite && lat.isFinite { pts.append(project(lon: lon, lat: lat, in: size)) }
                        i += 2
                    }
                    return pts.count >= 3 ? pts : nil
                }
                if !rings.isEmpty {
                    out.append(BlockedShape(kind: .shape, key: g.id, rings: rings))
                    continue
                }
            }
            guard let c = countries.first(where: { $0.code.uppercased() == code }), onMap(lat: c.lat) else { continue }
            out.append(disc(g.id, lon: c.lon, lat: c.lat, size: size))
        }
        return out
    }

    private static func disc(_ key: String, lon: Double, lat: Double, size: CGSize) -> BlockedShape {
        BlockedShape(kind: .disc, key: key, center: project(lon: lon, lat: lat, in: size), radius: blockedDisc)
    }
}

/// What part of the world map is seen: the zoom and where the zoomed map stands in its frame. The frame is the map
/// at zoom 1; the map is `zoom` times as large, and `offset` is its top left corner there, never leaving a gap.
public struct MapViewport: Equatable, Sendable {
    public static let zooms: ClosedRange<Double> = 1...8
    /// From this zoom on the points are per city; below it per country.
    public static let cityZoom = 3.0
    /// What one press of plus or minus multiplies or divides the zoom by.
    public static let step = 2.0

    public private(set) var zoom: Double = 1
    public private(set) var offset: CGSize = .zero
    /// The frame `offset` is in points of; zero before there was one.
    private var frame: CGSize = .zero

    public init() {}

    /// The same view: the frame it was last held in does not count.
    public static func == (a: MapViewport, b: MapViewport) -> Bool { a.zoom == b.zoom && a.offset == b.offset }

    public var showsCities: Bool { zoom >= Self.cityZoom }

    /// The size of the map in a frame of `fit`: at zoom 1 the whole world inside it.
    public func content(_ fit: CGSize) -> CGSize {
        let world = NetworkMapMath.fitted(fit)
        return CGSize(width: world.width * zoom, height: world.height * zoom)
    }

    /// The zoom `to`, within 1 and 8, with the spot of the map under `anchor` (a point of the frame) staying there.
    public func zoomed(to: Double, around anchor: CGPoint? = nil, in fit: CGSize) -> MapViewport {
        let z = to.isFinite ? min(Self.zooms.upperBound, max(Self.zooms.lowerBound, to)) : zoom
        let a = anchor ?? CGPoint(x: fit.width / 2, y: fit.height / 2)
        var v = inside(fit)
        let o = v.offset
        v.zoom = z
        v.offset = CGSize(width: a.x - (a.x - o.width) * z / zoom, height: a.y - (a.y - o.height) * z / zoom)
        return v.inside(fit)
    }

    /// Moved by `delta`, stopping at the edges. At zoom 1 nothing moves.
    public func dragged(by delta: CGSize, in fit: CGSize) -> MapViewport {
        var v = inside(fit)
        v.offset = CGSize(width: v.offset.width + delta.width, height: v.offset.height + delta.height)
        return v.inside(fit)
    }

    /// The same view held inside a frame of `fit`: a map smaller than the frame stands in its middle, a larger one
    /// covers it. After the frame changed, the same spot of the map stays in the middle.
    public func inside(_ fit: CGSize) -> MapViewport {
        var v = self
        let size = content(fit)
        var o = offset
        if frame.width > 0, frame.height > 0, frame != fit, fit.width > 0, fit.height > 0 {
            let was = content(frame)
            o = CGSize(width: fit.width / 2 - (frame.width / 2 - o.width) / was.width * size.width,
                       height: fit.height / 2 - (frame.height / 2 - o.height) / was.height * size.height)
        }
        if fit.width > 0, fit.height > 0 { v.frame = fit }
        func held(_ offset: CGFloat, _ room: CGFloat, _ length: CGFloat) -> CGFloat {
            length <= room + 0.5 ? (room - length) / 2 : min(0, max(room - length, offset))
        }
        v.offset = CGSize(width: held(o.width, fit.width, size.width), height: held(o.height, fit.height, size.height))
        return v
    }
}
