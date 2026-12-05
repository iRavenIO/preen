import SwiftUI
import PreenKit

/// The world map of the Network screen: the land in a soft colour, and a point at each place an app talks to.
/// Without the history the points are today's countries. With it they are the places of the recorded requests:
/// each grows with its requests in the last hour and fades to nothing over an hour, each new request sends one soft
/// ring, and the five places called last carry their names. A place with a blocked request in the last hour is red,
/// with red rings. It draws only what the model hands it.
struct NetworkMapView: View {
    let map: NetMapEvent
    var points: [NetPoint] = []
    /// The places and rings of the history; nil without it.
    var places: NetworkPlaces? = nil
    /// True on the Firewall screen: only the places with a blocked request are drawn.
    var onlyBlocked = false
    /// Set by a test to stand for the system's Reduce Motion; nil follows the system.
    var reduceMotionOverride: Bool? = nil
    static let maxHeight: CGFloat = 320
    static let popoverWidth: CGFloat = 220
    /// How often the map is drawn again while a place fades and no ring moves.
    static let fadeRedraw: TimeInterval = 30

    @Environment(\.accessibilityReduceMotion) private var systemReduceMotion
    @Environment(\.renderNow) private var renderNow
    @Environment(\.staticRender) private var staticRender
    @State private var pointing: NetPlace?
    @State private var pointAt: CGPoint = .zero

    private var reduceMotion: Bool { reduceMotionOverride ?? systemReduceMotion }

    /// The places drawn: all of them, or on the Firewall screen only the red ones.
    private var shown: NetworkPlaces? { onlyBlocked ? places?.onlyBlocked : places }

    /// The rings drawn now: none with Reduce Motion, nor in a still picture.
    private func drawnRings(at now: Date) -> [NetRing] {
        guard let shown, !reduceMotion, !staticRender else { return [] }
        return shown.rings.filter { $0.end >= now }
    }

    var body: some View {
        let now = renderNow ?? Date()
        let animating = !drawnRings(at: now).isEmpty
        let fading = !animating && renderNow == nil && !staticRender && shown?.placeAlive(at: now) == true
        let places = shown
        // 2:1 to the width, at most `maxHeight` high, in the middle of the page.
        GeometryReader { geo in
            let fit = NetworkMapMath.fitted(geo.size)
            let origin = CGPoint(x: (geo.size.width - fit.width) / 2, y: (geo.size.height - fit.height) / 2)
            Group {
                if fading {
                    // No ring moves: draw again now and then, so the fading points are seen to fade.
                    TimelineView(.periodic(from: now, by: Self.fadeRedraw)) { tl in canvas(fit, origin, tl.date) }
                } else {
                    TimelineView(.animation(paused: !animating)) { tl in canvas(fit, origin, tl.date) }
                }
            }
            .onContinuousHover { phase in
                switch phase {
                case .active(let p):
                    let local = CGPoint(x: p.x - origin.x, y: p.y - origin.y)
                    let hit = places.flatMap { NetworkMapMath.hit(local, places: $0.all, in: fit) }
                    pointing = hit
                    if let hit {
                        let c = NetworkMapMath.project(lon: hit.lon, lat: hit.lat, in: fit)
                        pointAt = CGPoint(x: c.x + origin.x, y: c.y + origin.y)
                    }
                case .ended:
                    pointing = nil
                }
            }
            .overlay(alignment: .topLeading) {
                if let p = pointing {
                    popover(p).offset(x: min(max(0, pointAt.x + 12), max(0, geo.size.width - Self.popoverWidth)),
                                      y: min(max(0, pointAt.y + 8), max(0, geo.size.height - (p.isRed ? 190 : 90))))
                        .allowsHitTesting(false)
                }
            }
        }
        .aspectRatio(2, contentMode: .fit)
        .frame(maxWidth: Self.maxHeight * 2, maxHeight: Self.maxHeight)
        .frame(maxWidth: .infinity)
        .accessibilityElement()
        .accessibilityLabel(NetworkText.mapLabel(places?.places.count ?? points.count))
        .accessibilityIdentifier(onlyBlocked ? "firewall-map" : "network-map")
        .testMark(onlyBlocked ? "firewall-rings" : "network-rings", "\(drawnRings(at: now).count)")
        .testMark(onlyBlocked ? "firewall-named" : "network-named", places?.named.map(\.name).joined(separator: "|") ?? "")
        .testMark(onlyBlocked ? "firewall-red" : "network-red",
                  places?.all.filter(\.isRed).map(\.key).joined(separator: "|") ?? "")
    }

    private func canvas(_ fit: CGSize, _ origin: CGPoint, _ date: Date) -> some View {
        Canvas { ctx, _ in
            var c = ctx
            c.translateBy(x: origin.x, y: origin.y)
            draw(in: c, size: fit, now: renderNow ?? date)
        }
    }

    /// The small quiet box of the place pointed at: its name, its requests in the last hour, its apps.
    private func popover(_ p: NetPlace) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(DisplayText.safe(p.name)).font(Typo.caption).foregroundStyle(Palette.text).lineLimit(1)
            Text(NetworkText.requestsLastHour(p.times.count)).font(Typo.caption).foregroundStyle(Palette.secondary)
            if !p.apps.isEmpty {
                Text(p.apps.map { DisplayText.safe($0) }.joined(separator: ", ")).font(Typo.caption)
                    .foregroundStyle(Palette.secondary).lineLimit(2)
            }
            if p.isRed {
                Text(NetworkText.blocked).font(Typo.captionStrong).foregroundStyle(Palette.blocked)
                ForEach(Array(p.blockedItems.enumerated()), id: \.offset) { _, item in
                    Text(NetworkText.blockedItem(item)).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .lineLimit(1).truncationMode(.middle)
                }
            }
        }
        .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
        .frame(maxWidth: Self.popoverWidth, alignment: .leading)
        .fixedSize(horizontal: false, vertical: true)
        .background(RoundedRectangle(cornerRadius: 8, style: .continuous).fill(Palette.row))
        .overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(Palette.hairline, lineWidth: 1))
    }

    private func draw(in ctx: GraphicsContext, size: CGSize, now: Date) {
        let drawn = shown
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
        guard let places = drawn else {
            for point in points {
                let c = NetworkMapMath.project(lon: point.lon, lat: point.lat, in: size)
                let r = 3 + CGFloat(min(point.count, 6))
                let dot = Path(ellipseIn: CGRect(x: c.x - r, y: c.y - r, width: r * 2, height: r * 2))
                ctx.fill(dot, with: .color(Palette.purple.opacity(point.strength)))
            }
            return
        }
        for p in places.all {
            let c = NetworkMapMath.project(lon: p.lon, lat: p.lat, in: size)
            let r = CGFloat(p.radius)
            let dot = Path(ellipseIn: CGRect(x: c.x - r, y: c.y - r, width: r * 2, height: r * 2))
            let tint = p.isRed ? Palette.blocked : Palette.purple
            ctx.fill(dot, with: .color(tint.opacity(p.strength(at: now))))
        }
        for ring in drawnRings(at: now) {
            guard let rr = ring.radius(at: now), let o = ring.opacity(at: now) else { continue }
            let c = NetworkMapMath.project(lon: ring.lon, lat: ring.lat, in: size)
            let r = CGFloat(rr)
            let circle = Path(ellipseIn: CGRect(x: c.x - r, y: c.y - r, width: r * 2, height: r * 2))
            let tint = places.places[ring.place]?.isRed == true ? Palette.blocked : Palette.purple
            ctx.stroke(circle, with: .color(tint.opacity(o)), lineWidth: 1.5)
        }
        // The names of the five places called last, next to their points, never over another name.
        let named = places.named
        let texts = named.map { p in
            ctx.resolve(Text(DisplayText.safe(p.name)).font(Typo.caption).foregroundColor(Palette.secondary))
        }
        let boxes: [CGRect] = zip(named, texts).map { p, t in
            let c = NetworkMapMath.project(lon: p.lon, lat: p.lat, in: size)
            let s = t.measure(in: CGSize(width: 240, height: 40))
            return CGRect(x: c.x + CGFloat(p.radius) + 4, y: c.y - s.height / 2, width: s.width, height: s.height)
        }
        for (i, keep) in NetworkMapMath.keepLabels(boxes).enumerated() where keep {
            ctx.draw(texts[i], in: boxes[i])
        }
    }
}
