import SwiftUI
import PreenKit

/// The world map of the Network screen and of the Firewall screen: the land in a soft colour from latitude 84 to -58,
/// and a point at each place an app talks to. Without the history the points are today's countries. With it they are
/// the places of the recorded requests, sized by their share and fading over the map's window (design 17.6): each is
/// brightest at its centre with a soft glow, breathes like a lamp, sends at most one soft ring every 4 seconds, and
/// the five places called last carry their names. A place with a blocked request in the last hour is red, with red
/// rings. Under the points and above the land lies the red layer of the places the firewall blocks (design 18.4): a
/// country's outline, or a disc for a city or a country without one. It does not breathe or fade. It draws only what
/// the models hand it.
struct NetworkMapView: View {
    let map: NetMapEvent
    var points: [NetPoint] = []
    /// The places and rings of the history; nil without it.
    var places: NetworkPlaces? = nil
    /// True on the Firewall screen: only the places with a blocked request are drawn.
    var onlyBlocked = false
    /// Set by a test to stand for the system's Reduce Motion; nil follows the system.
    var reduceMotionOverride: Bool? = nil
    /// The places the firewall blocks now, and the outlines read so far.
    var geoBlocked: [FwGeoBlocked] = []
    var shapes: [String: NetShape] = [:]
    static let maxHeight: CGFloat = 320
    static let popoverWidth: CGFloat = 220
    /// The map redraws at most this often while a point lives.
    static let frameInterval: TimeInterval = 1.0 / 30
    /// The part of a point's radius that is always filled.
    static let core = 0.35
    /// The glow: its radius over the point's, and its opacity over the point's strength.
    static let glowScale = 2.2
    static let glowOpacity = 0.18

    @Environment(\.accessibilityReduceMotion) private var systemReduceMotion
    @Environment(\.renderNow) private var renderNow
    @Environment(\.staticRender) private var staticRender
    @State private var pointing: NetPlace?
    @State private var pointAt: CGPoint = .zero
    @State private var onScreen = false

    private var reduceMotion: Bool { reduceMotionOverride ?? systemReduceMotion }

    /// The places drawn: all of them, or on the Firewall screen only the red ones.
    private var shown: NetworkPlaces? { onlyBlocked ? places?.onlyBlocked : places }

    /// The rings drawn now: none with Reduce Motion, nor in a still picture.
    private func drawnRings(at now: Date) -> [NetRing] {
        guard let shown, !reduceMotion, !staticRender else { return [] }
        return shown.rings.filter { $0.end >= now }
    }

    /// How far a point has breathed in, 0 to 1: always 1 with Reduce Motion and in a still picture.
    private func breath(_ key: String, at now: Date) -> Double {
        reduceMotion || staticRender ? 1 : NetworkPlaces.breath(key: key, at: now)
    }

    /// True when the map does not redraw by itself: nothing lives, Reduce Motion, a fixed time, or off screen.
    private func paused(at now: Date) -> Bool {
        guard let shown, onScreen, !reduceMotion, !staticRender, renderNow == nil else { return true }
        return !shown.placeAlive(at: now) && !shown.ringAlive(at: now)
    }

    var body: some View {
        let now = renderNow ?? Date()
        let places = shown
        // `aspect` to the width, at most `maxHeight` high, in the middle of the page.
        GeometryReader { geo in
            let fit = NetworkMapMath.fitted(geo.size)
            let origin = CGPoint(x: (geo.size.width - fit.width) / 2, y: (geo.size.height - fit.height) / 2)
            TimelineView(.animation(minimumInterval: Self.frameInterval, paused: paused(at: now))) { tl in
                canvas(fit, origin, tl.date)
            }
            .onContinuousHover { phase in
                switch phase {
                case .active(let p):
                    let local = CGPoint(x: p.x - origin.x, y: p.y - origin.y)
                    let at = renderNow ?? Date()
                    let hit = places.flatMap { set in
                        let radii = set.radii(at: at)
                        return NetworkMapMath.hit(local, places: set.live(at: at), radius: { radii[$0.key] ?? 0 }, in: fit)
                    }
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
                    popover(p, now: renderNow ?? Date())
                        .offset(x: min(max(0, pointAt.x + 12), max(0, geo.size.width - Self.popoverWidth)),
                                y: min(max(0, pointAt.y + 8), max(0, geo.size.height - (p.isRed ? 190 : 90))))
                        .allowsHitTesting(false)
                }
            }
        }
        .aspectRatio(NetworkMapMath.aspect, contentMode: .fit)
        .frame(maxWidth: Self.maxHeight * NetworkMapMath.aspect, maxHeight: Self.maxHeight)
        .frame(maxWidth: .infinity)
        .onAppear { onScreen = true }
        .onDisappear { onScreen = false }
        .accessibilityElement()
        .accessibilityLabel(NetworkText.mapLabel(places?.places.count ?? points.count))
        .accessibilityIdentifier(onlyBlocked ? "firewall-map" : "network-map")
        .testMark(onlyBlocked ? "firewall-rings" : "network-rings", "\(drawnRings(at: now).count)")
        .testMark(onlyBlocked ? "firewall-red" : "network-red",
                  places?.all.filter(\.isRed).map(\.key).joined(separator: "|") ?? "")
        .testMark(onlyBlocked ? "firewall-geo" : "network-geo",
                  NetworkMapMath.blockedLayer(geoBlocked: geoBlocked, shapes: shapes, countries: map.countries,
                                              size: CGSize(width: 360, height: 142))
                      .map { "\($0.kind == .shape ? "shape" : "disc"):\($0.key)" }.joined(separator: "|"))
    }

    /// The red layer, shared by both maps: the fill at 22% with the even-odd rule, and a thin line at 55%.
    static func drawBlocked(_ layer: [BlockedShape], in ctx: GraphicsContext) {
        let fill = Palette.blocked.opacity(NetworkMapMath.blockedFill)
        let line = Palette.blocked.opacity(NetworkMapMath.blockedLine)
        for b in layer {
            var path = Path()
            switch b.kind {
            case .shape:
                for ring in b.rings where ring.count >= 3 {
                    path.move(to: ring[0])
                    for p in ring.dropFirst() { path.addLine(to: p) }
                    path.closeSubpath()
                }
            case .disc:
                path.addEllipse(in: CGRect(x: b.center.x - b.radius, y: b.center.y - b.radius,
                                           width: b.radius * 2, height: b.radius * 2))
            }
            ctx.fill(path, with: .color(fill), style: FillStyle(eoFill: true))
            ctx.stroke(path, with: .color(line), lineWidth: 0.75)
        }
    }

    private func canvas(_ fit: CGSize, _ origin: CGPoint, _ date: Date) -> some View {
        Canvas { ctx, _ in
            var c = ctx
            c.translateBy(x: origin.x, y: origin.y)
            c.clip(to: Path(CGRect(origin: .zero, size: fit)))
            draw(in: c, size: fit, now: renderNow ?? date)
        }
    }

    /// The small quiet box of the place pointed at: its name, its requests within the map's window, its apps.
    private func popover(_ p: NetPlace, now: Date) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(DisplayText.safe(p.name)).font(Typo.caption).foregroundStyle(Palette.text).lineLimit(1)
            Text(countLine(p, now: now)).font(Typo.caption).foregroundStyle(Palette.secondary)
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

    /// "<n> requests in the last <W> min", counted as the map counts them.
    private func countLine(_ p: NetPlace, now: Date) -> String {
        guard let set = shown else { return NetworkText.requestsWithin(p.times.count, window: 0) }
        return NetworkText.requestsWithin(set.count(of: p, at: now), window: set.window(at: now))
    }

    private func draw(in ctx: GraphicsContext, size: CGSize, now: Date) {
        var land = Path()
        for ring in map.land where NetworkMapMath.drawsRing(ring) {
            var first = true
            for pair in ring where pair.count >= 2 {
                let p = NetworkMapMath.project(lon: pair[0], lat: pair[1], in: size)
                if first { land.move(to: p); first = false } else { land.addLine(to: p) }
            }
            if !first { land.closeSubpath() }
        }
        ctx.fill(land, with: .color(Palette.chip), style: FillStyle(eoFill: false))
        if !geoBlocked.isEmpty {
            Self.drawBlocked(NetworkMapMath.blockedLayer(geoBlocked: geoBlocked, shapes: shapes, countries: map.countries,
                                                         size: size), in: ctx)
        }
        guard let places = shown else {
            for point in points where NetworkMapMath.onMap(lat: point.lat) {
                let c = NetworkMapMath.project(lon: point.lon, lat: point.lat, in: size)
                let r = 3 + CGFloat(min(point.count, 6))
                let dot = Path(ellipseIn: CGRect(x: c.x - r, y: c.y - r, width: r * 2, height: r * 2))
                ctx.fill(dot, with: .color(Palette.purple.opacity(point.strength)))
            }
            return
        }
        let w = places.window(at: now)
        let radii = places.radii(at: now)
        let live = places.live(at: now).filter { NetworkMapMath.onMap(lat: $0.lat) }
        for p in live {
            let c = NetworkMapMath.project(lon: p.lon, lat: p.lat, in: size)
            let r = radii[p.key] ?? NetworkPlaces.radius(share: 0)
            let strength = places.strength(of: p, at: now, window: w)
            let b = breath(p.key, at: now)
            let tint = p.isRed ? Palette.blocked : Palette.purple
            spot(ctx, at: c, radius: r, strength: strength, breath: b, tint: tint)
        }
        for ring in drawnRings(at: now) where NetworkMapMath.onMap(lat: ring.lat) {
            guard let rr = ring.radius(at: now), let o = ring.opacity(at: now) else { continue }
            let c = NetworkMapMath.project(lon: ring.lon, lat: ring.lat, in: size)
            let r = CGFloat(rr)
            let circle = Path(ellipseIn: CGRect(x: c.x - r, y: c.y - r, width: r * 2, height: r * 2))
            let tint = places.places[ring.place]?.isRed == true ? Palette.blocked : Palette.purple
            ctx.stroke(circle, with: .color(tint.opacity(o)), lineWidth: 1.5)
        }
        // The map draws no place names (owner's decision): the box shown on pointing at a place names it.
    }

    /// One point: a soft glow of 2.2 times its drawn radius, then the point itself, lit at the strength's opacity to
    /// 35 percent of its radius and fading to clear at its drawn edge, `r · (0.45 + 0.55 · breath)`.
    private func spot(_ ctx: GraphicsContext, at c: CGPoint, radius: Double, strength: Double, breath: Double,
                      tint: Color) {
        guard strength > 0, radius > 0 else { return }
        let drawn = radius * (0.45 + 0.55 * breath)
        let glow = drawn * Self.glowScale
        ctx.fill(Path(ellipseIn: CGRect(x: c.x - glow, y: c.y - glow, width: glow * 2, height: glow * 2)),
                 with: .radialGradient(Gradient(colors: [tint.opacity(Self.glowOpacity * strength), tint.opacity(0)]),
                                       center: c, startRadius: 0, endRadius: glow))
        let core = min(drawn, radius * Self.core)
        let lit = tint.opacity(strength)
        ctx.fill(Path(ellipseIn: CGRect(x: c.x - drawn, y: c.y - drawn, width: drawn * 2, height: drawn * 2)),
                 with: .radialGradient(Gradient(stops: [.init(color: lit, location: 0),
                                                        .init(color: lit, location: core / drawn),
                                                        .init(color: tint.opacity(0), location: 1)]),
                                       center: c, startRadius: 0, endRadius: drawn))
    }
}
