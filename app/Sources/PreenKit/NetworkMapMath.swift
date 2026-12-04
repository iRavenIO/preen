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
}
