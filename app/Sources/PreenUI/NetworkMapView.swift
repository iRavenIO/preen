import SwiftUI
import PreenKit

/// The world map of the Network screen: the land in a soft colour, and a point at each country an app talks to.
/// A point fades as its strength falls. It draws only what the model hands it.
struct NetworkMapView: View {
    let map: NetMapEvent
    let points: [NetPoint]
    static let maxHeight: CGFloat = 320

    var body: some View {
        // 2:1 to the width, at most `maxHeight` high, in the middle of the page.
        Canvas { ctx, size in
            let fit = NetworkMapMath.fitted(size)
            var c = ctx
            c.translateBy(x: (size.width - fit.width) / 2, y: (size.height - fit.height) / 2)
            draw(in: c, size: fit)
        }
        .aspectRatio(2, contentMode: .fit)
        .frame(maxWidth: Self.maxHeight * 2, maxHeight: Self.maxHeight)
        .frame(maxWidth: .infinity)
        .accessibilityElement()
        .accessibilityLabel(NetworkText.mapLabel(points.count))
        .accessibilityIdentifier("network-map")
    }

    private func draw(in ctx: GraphicsContext, size: CGSize) {
        var land = Path()
        for ring in map.land {
            var first = true
            for pair in ring where pair.count >= 2 {
                let p = NetworkMapMath.project(lon: pair[0], lat: pair[1], in: size)
                if first { land.move(to: p); first = false } else { land.addLine(to: p) }
            }
            if !first { land.closeSubpath() }
        }
        ctx.fill(land, with: .color(Palette.chip), style: FillStyle(eoFill: false))
        for point in points {
            let c = NetworkMapMath.project(lon: point.lon, lat: point.lat, in: size)
            let r = 3 + CGFloat(min(point.count, 6))
            let dot = Path(ellipseIn: CGRect(x: c.x - r, y: c.y - r, width: r * 2, height: r * 2))
            ctx.fill(dot, with: .color(Palette.purple.opacity(point.strength)))
        }
    }
}
