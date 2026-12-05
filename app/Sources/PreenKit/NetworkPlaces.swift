import Foundation

/// One blocked request of a place, as its popover names it.
public struct NetBlockedItem: Equatable, Sendable {
    /// The request's host, else its address.
    public var what: String
    /// The app's name; empty when not known.
    public var app: String
    /// When the request was made: the item goes when it is an hour old.
    public var at: Date

    public init(what: String, app: String, at: Date) { self.what = what; self.app = app; self.at = at }
}

/// One place of the live map: the point of the requests to one city, or to one country when the city is not known.
public struct NetPlace: Equatable, Identifiable, Sendable {
    /// "lon,lat", rounded to 0.1 degree.
    public var key: String
    public var name: String
    public var lon: Double
    public var lat: Double
    /// The times of its requests in the last hour, oldest first.
    public var times: [Date]
    /// The names of the apps that called it, newest first, at most five.
    public var apps: [String]
    /// The time of its last request.
    public var last: Date
    /// The times of its blocked requests in the last hour, oldest first.
    public var blocked: [Date]
    /// Its blocked requests, newest first, at most five.
    public var blockedItems: [NetBlockedItem]

    public var id: String { key }

    public init(key: String, name: String, lon: Double, lat: Double, times: [Date] = [], apps: [String] = [], last: Date,
                blocked: [Date] = [], blockedItems: [NetBlockedItem] = []) {
        self.key = key; self.name = name; self.lon = lon; self.lat = lat; self.times = times; self.apps = apps
        self.last = last; self.blocked = blocked; self.blockedItems = blockedItems
    }

    /// True when a request to it was blocked in the last hour: its point and rings are red.
    public var isRed: Bool { !blocked.isEmpty }

    /// The size of its point: 3 plus 2 per doubling of the requests in the last hour, 3 to 14.
    public var radius: Double { NetworkPlaces.radius(requests: times.count) }

    /// How strong its point is at `now`: 1 at a request, a straight fall to 0.15 at 10 minutes, then to 0 at an hour.
    public func strength(at now: Date) -> Double { NetworkPlaces.strength(since: now.timeIntervalSince(last)) }
}

/// One ripple of one request: it waits `delay`, grows from the point to three times its size over `duration`, and
/// fades from 0.5 to 0 as it grows.
public struct NetRing: Equatable, Identifiable, Sendable {
    public var id: Int
    public var place: String
    public var lon: Double
    public var lat: Double
    public var created: Date
    /// Seconds, 0 to 0.4.
    public var delay: Double
    /// Seconds, 1.4 to 2.2.
    public var duration: Double
    public var startRadius: Double
    /// Three times the place's radius.
    public var endRadius: Double

    public static let startOpacity = 0.5

    public var start: Date { created.addingTimeInterval(delay) }
    public var end: Date { start.addingTimeInterval(duration) }

    /// How far it is, 0 to 1, at `now`; nil before it starts and after it ends.
    public func progress(at now: Date) -> Double? {
        let t = now.timeIntervalSince(start)
        guard t >= 0, t <= duration, duration > 0 else { return nil }
        return t / duration
    }

    public func radius(at now: Date) -> Double? {
        progress(at: now).map { startRadius + (endRadius - startRadius) * $0 }
    }

    public func opacity(at now: Date) -> Double? {
        progress(at: now).map { Self.startOpacity * (1 - $0) }
    }
}

/// The places and rings of the live map. Pure: the time and the random source are handed in.
public struct NetworkPlaces: Equatable, Sendable {
    public static let maxRings = 60
    public static let window: TimeInterval = 3600
    public static let fade: TimeInterval = 600
    public static let floor = 0.15
    public static let named = 5
    public static let delays: ClosedRange<Double> = 0...0.4
    public static let durations: ClosedRange<Double> = 1.4...2.2

    public private(set) var places: [String: NetPlace] = [:]
    /// Oldest first.
    public private(set) var rings: [NetRing] = []
    /// The recorder run the places belong to; nil before the first answer.
    public private(set) var epoch: String?
    /// The last `seq` taken: the next `net_live` asks for the requests after it.
    public private(set) var after = 0
    private var nextRing = 0

    public init() {}

    /// 3 + 2 · log2(requests), at least 3 and at most 14.
    public static func radius(requests: Int) -> Double {
        guard requests > 1 else { return 3 }
        return min(14, max(3, 3 + 2 * log2(Double(requests))))
    }

    /// 1 at a request, falling in a straight line to 0.15 at 10 minutes, then in a straight line to 0 at an hour,
    /// and 0 after.
    public static func strength(since seconds: TimeInterval) -> Double {
        if seconds <= 0 { return 1 }
        if seconds >= window { return 0 }
        if seconds >= fade { return floor * (window - seconds) / (window - fade) }
        return 1 - (1 - floor) * seconds / fade
    }

    /// What a blocked request is named by: its host, else its address.
    public static func blockedWhat(_ r: NetRequest) -> String {
        if let t = r.host?.trimmingCharacters(in: .whitespaces), !t.isEmpty { return DisplayText.safe(t) }
        return DisplayText.safe(r.ip)
    }

    /// What blocked a request, as its own quiet text; nil when the engine does not say or it says the same as
    /// `blockedWhat`.
    public static func blockedBy(_ r: NetRequest) -> String? {
        guard let t = r.blockedBy?.trimmingCharacters(in: .whitespaces), !t.isEmpty else { return nil }
        let by = DisplayText.safe(t)
        return by == blockedWhat(r) ? nil : by
    }

    /// The key of a point: "lon,lat" rounded to 0.1 degree.
    public static func key(lon: Double, lat: Double) -> String {
        String(format: "%.1f,%.1f", (lon * 10).rounded() / 10, (lat * 10).rounded() / 10)
    }

    /// Where a request goes on the map: its own point when it has one, else its country's label point. Nil when it
    /// has neither.
    public static func locate(_ r: NetRequest, countries: [String: NetMapCountry])
        -> (key: String, name: String, lon: Double, lat: Double)? {
        let country = r.country.flatMap { countries[$0.uppercased()] }
        let given = r.place?.trimmingCharacters(in: .whitespaces)
        if let lon = r.lon, let lat = r.lat, (-180...180).contains(lon), (-90...90).contains(lat) {
            let lo = (lon * 10).rounded() / 10, la = (lat * 10).rounded() / 10
            let name = (given?.isEmpty == false ? given : nil) ?? country?.name ?? r.countryName ?? ""
            return (key(lon: lo, lat: la), name, lo, la)
        }
        guard let c = country else { return nil }
        let name = (given?.isEmpty == false ? given : nil) ?? c.name
        return (key(lon: c.lon, lat: c.lat), name, c.lon, c.lat)
    }

    /// Forgets every place and ring and starts again from 0: the history was cleared.
    public mutating func reset() {
        places = [:]
        rings = []
        epoch = nil
        after = 0
    }

    /// Takes one `net_live` answer. A new epoch clears the places and starts again from 0: its events are not
    /// taken, the next answer (after 0) fills the places. The answer to `after` 0 fills them without rings.
    public mutating func take(_ live: NetLiveEvent, countries: [NetMapCountry], now: Date, random: () -> Double) {
        if let e = epoch, e != live.epoch {
            reset()
            epoch = live.epoch
            return
        }
        epoch = live.epoch
        add(live, countries: countries, first: after == 0, now: now, random: random)
        after = max(0, live.seq)
    }

    /// Takes one live answer. The first answer (`first`) fills the places from the apps' recent requests, the
    /// blocked requests and the events, without rings; a later one adds its events, each with one ring.
    public mutating func add(_ live: NetLiveEvent, countries: [NetMapCountry], first: Bool, now: Date,
                             random: () -> Double) {
        let table = Dictionary(countries.map { ($0.code.uppercased(), $0) }, uniquingKeysWith: { a, _ in a })
        var appOf: [Int: String] = [:]
        for a in live.apps { for r in a.recent where appOf[r.seq] == nil { appOf[r.seq] = a.name } }
        var requests = live.events
        if first {
            let seen = Set(requests.map(\.seq))
            for a in live.apps { for r in a.recent where !seen.contains(r.seq) { requests.append(r) } }
            let more = Set(requests.map(\.seq))
            for r in live.blocked where !more.contains(r.seq) { requests.append(r) }
        }
        var taken = Set<Int>()
        for r in requests.sorted(by: { ($0.at, $0.seq) < ($1.at, $1.seq) }) where taken.insert(r.seq).inserted {
            guard let spot = Self.locate(r, countries: table) else { continue }
            var p = places[spot.key] ?? NetPlace(key: spot.key, name: spot.name, lon: spot.lon, lat: spot.lat, last: r.at)
            if r.place?.trimmingCharacters(in: .whitespaces).isEmpty == false || p.name.isEmpty { p.name = spot.name }
            if now.timeIntervalSince(r.at) < Self.window { p.times.append(r.at) }
            if let app = appOf[r.seq], !app.isEmpty {
                p.apps.removeAll { $0 == app }
                p.apps.insert(app, at: 0)
                if p.apps.count > Self.named { p.apps.removeLast(p.apps.count - Self.named) }
            }
            if r.blocked {
                if now.timeIntervalSince(r.at) < Self.window { p.blocked.append(r.at) }
                let app = appOf[r.seq] ?? r.name ?? ""
                p.blockedItems.insert(NetBlockedItem(what: Self.blockedWhat(r), app: app, at: r.at), at: 0)
                if p.blockedItems.count > Self.named { p.blockedItems.removeLast(p.blockedItems.count - Self.named) }
            }
            p.last = max(p.last, r.at)
            places[spot.key] = p
            if !first {
                let delay = Self.delays.lowerBound + (Self.delays.upperBound - Self.delays.lowerBound) * Self.unit(random())
                let duration = Self.durations.lowerBound
                    + (Self.durations.upperBound - Self.durations.lowerBound) * Self.unit(random())
                rings.append(NetRing(id: nextRing, place: spot.key, lon: p.lon, lat: p.lat, created: now, delay: delay,
                                     duration: duration, startRadius: p.radius, endRadius: p.radius * 3))
                nextRing += 1
            }
        }
        prune(now: now)
    }

    /// Lets go of the places at strength 0, the times older than an hour and the rings that have ended; keeps at
    /// most 60 rings, the newest.
    public mutating func prune(now: Date) {
        for (k, var p) in places {
            if p.strength(at: now) <= 0 { places[k] = nil; continue }
            let kept = p.times.filter { now.timeIntervalSince($0) < Self.window }
            let held = p.blocked.filter { now.timeIntervalSince($0) < Self.window }
            let items = p.blockedItems.filter { now.timeIntervalSince($0.at) < Self.window }
            if kept.count != p.times.count || held.count != p.blocked.count || items.count != p.blockedItems.count {
                p.times = kept; p.blocked = held; p.blockedItems = items; places[k] = p
            }
        }
        rings.removeAll { $0.end < now }
        if rings.count > Self.maxRings { rings.removeFirst(rings.count - Self.maxRings) }
    }

    /// The five places with the newest last time: they carry their names on the map.
    public var named: [NetPlace] {
        Array(places.values.sorted { ($0.last, $1.key) > ($1.last, $0.key) }.prefix(Self.named))
    }

    /// Every place, in a fixed order.
    public var all: [NetPlace] { places.values.sorted { $0.key < $1.key } }

    /// The same places with only the red ones kept, and only the rings of those: the Firewall screen's map.
    public var onlyBlocked: NetworkPlaces {
        var c = self
        c.places = places.filter { $0.value.isRed }
        c.rings = rings.filter { c.places[$0.place] != nil }
        return c
    }

    /// True while a place is still drawn at `now`: the map redraws so its fade is seen.
    public func placeAlive(at now: Date) -> Bool { places.values.contains { $0.strength(at: now) > 0 } }

    /// True while a ring has not ended at `now`.
    public func ringAlive(at now: Date) -> Bool { rings.contains { $0.end >= now } }

    private static func unit(_ v: Double) -> Double { v.isFinite ? min(1, max(0, v)) : 0 }
}
