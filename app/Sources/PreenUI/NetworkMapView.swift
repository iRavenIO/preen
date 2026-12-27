import SwiftUI
import PreenKit

/// The world map of the Network screen and of the Firewall screen: the land in a soft colour from latitude 84 to -58,
/// and a point at each place an app talks to. Without the history the points are today's countries. With it they are
/// the places of the recorded requests, sized by their share and fading over the map's window: each is
/// a full dot that breathes and sends at most one soft ring every 4 seconds. A place with a blocked request in the last
/// hour has the blocked sign, always on top, with red rings. A key below the map names both. Under the points and above the land lies the red layer of the places the firewall blocks: a
/// country's outline, or a disc for a city or a country without one. It does not breathe or fade. It draws only what
/// the models hand it.
struct NetworkMapView: View {
    private static let nominal = CGSize(width: 640, height: maxHeight)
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
    /// A quiet line under the map, set when the engine cut the list of blocked places.
    var moreLine: String? = nil
    static let maxHeight: CGFloat = 240
    static let popoverWidth: CGFloat = 220
    /// The map redraws at most this often while a point lives.
    static let frameInterval: TimeInterval = 1.0 / 30
    /// The smallest dot of a connected place, the sign of a blocked one, its line, and the edge around both.
    static let dotSide: CGFloat = 8
    static let signSide: CGFloat = 14
    static let signLine: CGFloat = 2
    static let edge: CGFloat = 1.5

    @Environment(\.accessibilityReduceMotion) private var systemReduceMotion
    @Environment(\.renderNow) private var renderNow
    @Environment(\.staticRender) private var staticRender
    /// Set by a test to draw the map zoomed in on its middle.
    @Environment(\.mapStartZoom) private var startZoom
    /// The size of the map's area, for the buttons below it.
    @State private var area = NetworkMapView.nominal
    @State private var pointing: NetPlace?
    @State private var pointAt: CGPoint = .zero
    @State private var onScreen = false
    /// The person's zoom and place; nil until they change it. Not kept between starts.
    @State private var chosen: MapViewport?
    /// The view at the start of a drag or a pinch.
    @State private var held: MapViewport?
    @FocusState private var focused: Bool
    @State private var grouped = PerCountry()

    /// The places per country, made again only when the places or the countries change.
    private final class PerCountry {
        private var from: NetworkPlaces?
        private var countries: [NetMapCountry] = []
        private var made: NetworkPlaces?

        func of(_ places: NetworkPlaces, _ countries: [NetMapCountry]) -> NetworkPlaces? {
            if from != places || self.countries != countries {
                from = places
                self.countries = countries
                made = places.perCountry(countries: countries)
            }
            return made
        }
    }

    private var reduceMotion: Bool { reduceMotionOverride ?? systemReduceMotion }

    /// The places drawn: all of them, or on the Firewall screen only the red ones.
    private var shown: NetworkPlaces? { onlyBlocked ? places?.onlyBlocked : places }

    private func viewport(_ fit: CGSize) -> MapViewport {
        chosen?.inside(fit) ?? MapViewport().zoomed(to: startZoom, in: fit)
    }

    private var zoom: Double { chosen?.zoom ?? startZoom }

    /// The places as they are drawn: per country below zoom 3, per city from there on.
    private var drawn: NetworkPlaces? {
        guard let shown, zoom < MapViewport.cityZoom else { return shown }
        return grouped.of(shown, map.countries)
    }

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
        VStack(spacing: Gap.s) {
            mapBody
            // The legend at the left, the buttons at the right, both outside the map.
            HStack(spacing: Gap.m) {
                // Counted at the time the signs are drawn for, so the count fades with them.
                if let renderNow {
                    legend(at: renderNow)
                } else {
                    TimelineView(.periodic(from: .now, by: 1)) { legend(at: $0.date) }
                }
                Spacer(minLength: Gap.s)
                controls(area)
            }
            if let moreLine {
                Text(moreLine).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }

    @ViewBuilder private func legend(at now: Date) -> some View {
        let blocked = blockedShown(at: now)
        if !onlyBlocked || blocked > 0 { key(blocked: blocked) }
    }

    /// How many blocked signs the map draws now.
    private func blockedShown(at now: Date) -> Int {
        return drawn?.live(at: now).filter { $0.isRed && NetworkMapMath.onMap(lat: $0.lat) }.count ?? 0
    }

    @ViewBuilder private var mapBody: some View {
        let now = renderNow ?? Date()
        let places = shown
        // Worked out here, once for the data and the zoom, not in each frame of the timeline.
        let set = drawn
        // The whole width at a fixed height: at zoom 1 the world stands inside it, zoomed it fills it.
        GeometryReader { geo in
            let fit = geo.size
            TimelineView(.animation(minimumInterval: Self.frameInterval, paused: paused(at: now))) { tl in
                canvas(fit, set, tl.date)
            }
            .accessibilityElement()
            .accessibilityChildren {
                List(Self.dotWords(places: places, points: points, now: now), id: \.self) { Text($0) }
            }
            .accessibilityLabel(NetworkText.mapLabel(places?.places.count ?? points.count))
            .accessibilityValue(NetworkText.mapZoom(zoom))
            .accessibilityZoomAction { action in
                zoomBy(action.direction == .zoomIn ? MapViewport.step : 1 / MapViewport.step, fit)
            }
            .accessibilityIdentifier(onlyBlocked ? "firewall-map" : "network-map")
            .onContinuousHover { phase in
                switch phase {
                case .active(let p):
                    let at = renderNow ?? Date()
                    let view = viewport(fit)
                    let inContent = CGPoint(x: p.x - view.offset.width, y: p.y - view.offset.height)
                    let hit = set.flatMap { set in
                        let radii = set.radii(at: at)
                        return NetworkMapMath.hit(inContent, places: set.live(at: at), radius: { radii[$0.key] ?? 0 },
                                                  in: view.content(fit))
                    }
                    pointing = hit
                    if let hit {
                        let c = NetworkMapMath.project(lon: hit.lon, lat: hit.lat, in: view.content(fit))
                        pointAt = CGPoint(x: c.x + view.offset.width, y: c.y + view.offset.height)
                    }
                case .ended:
                    pointing = nil
                }
            }
            // The mouse moves a zoomed map; at zoom 1 there is nothing to move.
            .gesture(DragGesture(minimumDistance: 2)
                .onChanged { g in
                    let start = held ?? viewport(fit)
                    held = start
                    pointing = nil
                    chosen = start.dragged(by: g.translation, in: fit)
                }
                .onEnded { _ in held = nil }, including: zoom > 1 ? .all : .subviews)
            .simultaneousGesture(MagnifyGesture()
                .onChanged { g in
                    let start = held ?? viewport(fit)
                    held = start
                    pointing = nil
                    chosen = start.zoomed(to: start.zoom * g.magnification, around: g.startLocation, in: fit)
                }
                .onEnded { _ in held = nil })
            .onChange(of: fit, initial: true) { _, now in area = now }
            .focusable()
            .focused($focused)
            .focusEffectDisabled(!focused)
            .onKeyPress(characters: CharacterSet(charactersIn: "+=-0")) { press in
                switch press.characters {
                case "-": zoomBy(1 / MapViewport.step, fit)
                case "0": fitAll()
                default: zoomBy(MapViewport.step, fit)
                }
                return .handled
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
        .frame(maxWidth: .infinity)
        .frame(height: Self.maxHeight)
        .background(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).fill(Palette.tile))
        .clipShape(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).strokeBorder(Palette.hairline))
        .onAppear { onScreen = true }
        .onDisappear { onScreen = false }
        .testMark(onlyBlocked ? "firewall-zoom" : "network-zoom", NetworkText.mapZoom(zoom))
        .testMark(onlyBlocked ? "firewall-rings" : "network-rings", "\(drawnRings(at: now).count)")
        .testMark(onlyBlocked ? "firewall-red" : "network-red",
                  places?.all.filter(\.isRed).map(\.key).joined(separator: "|") ?? "")
        .testMark(onlyBlocked ? "firewall-geo" : "network-geo",
                  NetworkMapMath.blockedLayer(geoBlocked: geoBlocked, shapes: shapes, countries: map.countries,
                                              size: CGSize(width: 360, height: 142))
                      .map { "\($0.kind == .shape ? "shape" : "disc"):\($0.key)" }.joined(separator: "|"))
    }

    private func zoomBy(_ factor: Double, _ fit: CGSize) {
        pointing = nil
        let view = viewport(fit)
        chosen = view.zoomed(to: view.zoom * factor, in: fit)
    }

    private func fitAll() {
        pointing = nil
        chosen = MapViewport()
    }

    /// Plus, minus and "Fit" below the map. Nothing moves by itself, so Reduce Motion has nothing to stop.
    private func controls(_ fit: CGSize) -> some View {
        HStack(spacing: Gap.xs) {
            Button { zoomBy(1 / MapViewport.step, fit) } label: { Image(systemName: "minus") }
                .disabled(zoom <= MapViewport.zooms.lowerBound)
                .accessibilityLabel(NetworkText.zoomOut)
            Button { zoomBy(MapViewport.step, fit) } label: { Image(systemName: "plus") }
                .disabled(zoom >= MapViewport.zooms.upperBound)
                .accessibilityLabel(NetworkText.zoomIn)
            Button(NetworkText.zoomFit) { fitAll() }
                .disabled(zoom <= MapViewport.zooms.lowerBound)
        }
        .buttonStyle(ChipButtonStyle())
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

    private func canvas(_ fit: CGSize, _ set: NetworkPlaces?, _ date: Date) -> some View {
        Canvas { ctx, _ in
            var c = ctx
            let view = viewport(fit)
            c.translateBy(x: view.offset.width, y: view.offset.height)
            draw(in: c, size: view.content(fit), places: set, now: renderNow ?? date)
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
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.surfaceDialog))
        .overlay(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).strokeBorder(Palette.hairline, lineWidth: 1))
    }

    /// "<n> requests in the last <W> min", counted as the map counts them.
    private func countLine(_ p: NetPlace, now: Date) -> String {
        guard let set = drawn else { return NetworkText.requestsWithin(p.times.count, window: 0) }
        return NetworkText.requestsWithin(set.count(of: p, at: now), window: set.window(at: now))
    }

    private func draw(in ctx: GraphicsContext, size: CGSize, places: NetworkPlaces?, now: Date) {
        var land = Path()
        for ring in map.land where NetworkMapMath.drawsRing(ring) {
            var first = true
            for pair in ring where pair.count >= 2 {
                let p = NetworkMapMath.project(lon: pair[0], lat: pair[1], in: size)
                if first { land.move(to: p); first = false } else { land.addLine(to: p) }
            }
            if !first { land.closeSubpath() }
        }
        ctx.fill(land, with: .color(Palette.hairline), style: FillStyle(eoFill: false))
        if !geoBlocked.isEmpty {
            Self.drawBlocked(NetworkMapMath.blockedLayer(geoBlocked: geoBlocked, shapes: shapes, countries: map.countries,
                                                         size: size), in: ctx)
        }
        guard let places else {
            for point in points where NetworkMapMath.onMap(lat: point.lat) {
                let c = NetworkMapMath.project(lon: point.lon, lat: point.lat, in: size)
                dot(ctx, at: c, radius: 3 + Double(min(point.count, 6)), strength: point.strength)
            }
            return
        }
        let w = places.window(at: now)
        let radii = places.radii(at: now)
        let live = places.live(at: now).filter { NetworkMapMath.onMap(lat: $0.lat) }
        for p in live where !p.isRed {
            let c = NetworkMapMath.project(lon: p.lon, lat: p.lat, in: size)
            let r = radii[p.key] ?? NetworkPlaces.radius(share: 0)
            let strength = places.strength(of: p, at: now, window: w)
            dot(ctx, at: c, radius: r * (0.45 + 0.55 * breath(p.key, at: now)), strength: strength)
        }
        for ring in places.rings.filter({ $0.end >= now && !reduceMotion && !staticRender }) where NetworkMapMath.onMap(lat: ring.lat) {
            guard let rr = ring.radius(at: now), let o = ring.opacity(at: now) else { continue }
            let c = NetworkMapMath.project(lon: ring.lon, lat: ring.lat, in: size)
            let r = CGFloat(rr)
            let circle = Path(ellipseIn: CGRect(x: c.x - r, y: c.y - r, width: r * 2, height: r * 2))
            let tint = places.places[ring.place]?.isRed == true ? Palette.blocked : Palette.data1
            ctx.stroke(circle, with: .color(tint.opacity(o)), lineWidth: 1.5)
        }
        // The signs come last: nothing covers what was blocked.
        for p in live where p.isRed {
            blockedSpot(ctx, at: NetworkMapMath.project(lon: p.lon, lat: p.lat, in: size))
        }
        // The map draws no place names: the box shown on pointing at a place names it.
    }

    /// A place with a blocked request: a ring with a line through it, so that colour is not the only sign. It stands on
    /// the ground, so that no dot below shows through it.
    private func blockedSpot(_ ctx: GraphicsContext, at c: CGPoint) {
        let r = Self.signSide / 2
        ctx.fill(Path(ellipseIn: CGRect(x: c.x - r, y: c.y - r, width: r * 2, height: r * 2)
                          .insetBy(dx: -Self.edge, dy: -Self.edge)), with: .color(Palette.base))
        ctx.stroke(BlockedSign().path(in: CGRect(x: c.x - r, y: c.y - r, width: r * 2, height: r * 2)
                                          .insetBy(dx: Self.signLine / 2, dy: Self.signLine / 2)),
                   with: .color(Palette.blocked), lineWidth: Self.signLine)
    }

    /// What a screen reader reads for the dots: one line per place, and the word for a blocked one.
    static func dotWords(places: NetworkPlaces?, points: [NetPoint], now: Date) -> [String] {
        guard let places else {
            return points.map { "\(DisplayText.safe($0.name)), \($0.count == 1 ? "1 connection" : "\($0.count) connections")" }
        }
        let window = places.window(at: now)
        return places.live(at: now).map { p in
            let words = "\(DisplayText.safe(p.name)), \(NetworkText.requestsWithin(places.count(of: p, at: now), window: window))"
            return p.isRed ? "\(words), \(NetworkText.blocked)" : words
        }
    }

    /// One connected place: a full dot with an edge of the ground around it, so that two that touch stay two.
    private func dot(_ ctx: GraphicsContext, at c: CGPoint, radius: Double, strength: Double) {
        guard strength > 0, radius > 0 else { return }
        let r = max(Self.dotSide / 2, radius)
        let box = CGRect(x: c.x - r, y: c.y - r, width: r * 2, height: r * 2)
        ctx.fill(Path(ellipseIn: box.insetBy(dx: -Self.edge, dy: -Self.edge)), with: .color(Palette.base))
        ctx.fill(Path(ellipseIn: box), with: .color(Palette.data1.opacity(strength)))
    }

    /// The key: what the dot and the sign stand for. The count is that of the signs on the map.
    private func key(blocked: Int) -> some View {
        HStack(spacing: Gap.m) {
            if !onlyBlocked {
                HStack(spacing: Gap.xs) {
                    Circle().fill(Palette.data1).frame(width: Self.dotSide, height: Self.dotSide)
                    Text(NetworkText.keyConnected)
                }
            }
            if blocked > 0 {
                HStack(spacing: Gap.xs) {
                    BlockedSign().stroke(Palette.blocked, lineWidth: Self.signLine)
                        .padding(Self.signLine / 2).frame(width: Self.signSide, height: Self.signSide)
                    Text(NetworkText.keyBlocked(blocked)).monospacedDigit()
                }
            }
        }
        .font(Typo.small).foregroundStyle(Palette.secondary)
        .accessibilityHidden(true)
        .testMark(onlyBlocked ? "firewall-key" : "network-key", "\(blocked)")
    }
}

/// The sign of a blocked place: a ring with a line through it.
struct BlockedSign: Shape {
    func path(in rect: CGRect) -> Path {
        var p = Path(ellipseIn: rect)
        let d = rect.width / 2 * 0.707
        p.move(to: CGPoint(x: rect.midX - d, y: rect.midY + d))
        p.addLine(to: CGPoint(x: rect.midX + d, y: rect.midY - d))
        return p
    }
}

private struct MapStartZoomKey: EnvironmentKey { static let defaultValue = 1.0 }

extension EnvironmentValues {
    /// The zoom a map starts with; 1 unless a test sets it.
    var mapStartZoom: Double {
        get { self[MapStartZoomKey.self] }
        set { self[MapStartZoomKey.self] = newValue }
    }
}
