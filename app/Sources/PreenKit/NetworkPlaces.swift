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
    /// The country code of its requests; nil when unknown.
    public var country: String? = nil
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

    /// The times its map counts: every request, or on the Firewall map only the blocked ones.
    func counted(blockedOnly: Bool) -> [Date] { blockedOnly ? blocked : times }

    /// The time of its newest counted request; nil when it has none.
    func newest(blockedOnly: Bool) -> Date? { blockedOnly ? blocked.max() : last }
}

/// One ripple of a place: it waits `delay`, grows from the point to three times its size over `duration`, and
/// fades from 0.5 to 0 as it grows.
public struct NetRing: Equatable, Identifiable, Sendable {
    public var id: Int
    public var place: String
    public var lon: Double
    public var lat: Double
    public var created: Date
    /// Seconds: 0.35 for each ring born before it in the same tick, 0 to 1.75.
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
///
/// How long a point lives and how big it is come from the whole map: one window `W` from the requests
/// per minute of the last five minutes, a strength of `1 - age / W` from a place's newest request, and a radius from
/// its share of the requests within `W`.
public struct NetworkPlaces: Equatable, Sendable {
    public static let maxRings = 60
    /// How long the times of a place and its blocked items are kept: a place is red for an hour.
    public static let held: TimeInterval = 3600
    /// The span the rate of the map is counted over: five minutes.
    public static let rateSpan: TimeInterval = 300
    /// The shortest and the longest window.
    public static let windows: ClosedRange<TimeInterval> = 90...1800
    public static let named = 5
    /// A place sends at most one ring in this many seconds.
    public static let ringEvery: TimeInterval = 4
    /// The rings born in one tick start this many seconds apart.
    public static let ringGap: TimeInterval = 0.35
    /// At most this many rings are born in one tick.
    public static let ringsPerTick = 6
    public static let durations: ClosedRange<Double> = 1.4...2.2

    public private(set) var places: [String: NetPlace] = [:]
    /// Oldest first.
    public private(set) var rings: [NetRing] = []
    /// The recorder run the places belong to; nil before the first answer.
    public private(set) var epoch: String?
    /// The last `seq` taken: the next `net_live` asks for the requests after it.
    public private(set) var after = 0
    /// True for the Firewall map: the window, shares and strengths count only blocked requests.
    public private(set) var blockedOnly = false
    private var nextRing = 0
    /// When each place last sent a ring.
    private var ringAt: [String: Date] = [:]

    public init() {}

    // MARK: The rules of the map, as pure functions

    /// The window `W` in seconds from the requests of the last five minutes: `1800 / max(1, m / 4)` with `m` the
    /// requests per minute, kept between 90 and 1800.
    public static func window(requestsLastFiveMinutes n: Int) -> TimeInterval {
        let m = Double(max(0, n)) / (rateSpan / 60)
        let w = 1800 / max(1, m / 4)
        return min(windows.upperBound, max(windows.lowerBound, w))
    }

    /// `1 - age / window`: 1 at a request, 0 at `window` and after.
    public static func strength(age: TimeInterval, window: TimeInterval) -> Double {
        guard window > 0, age.isFinite else { return 0 }
        if age <= 0 { return 1 }
        return max(0, 1 - age / window)
    }

    /// `2.5 + 7.5 · sqrt(share)` points, the share kept between 0 and 1.
    public static func radius(share: Double) -> Double {
        let s = share.isFinite ? min(1, max(0, share)) : 0
        return 2.5 + 7.5 * s.squareRoot()
    }

    /// The FNV-1a hash (64 bits) of `key`'s UTF-8: stable from run to run, unlike `hashValue`.
    public static func stableHash(_ key: String) -> UInt64 {
        var h: UInt64 = 0xcbf2_9ce4_8422_2325
        for b in key.utf8 { h ^= UInt64(b); h = h &* 0x0000_0100_0000_01b3 }
        return h
    }

    /// How far a point has breathed in at `at`, 0 to 1: two slow sines whose periods (2.3 to 3.7 and 5.1 to 7.9
    /// seconds) and starts come from the key's stable hash, so no two points move in step.
    public static func breath(key: String, at: Date) -> Double {
        let h = stableHash(key)
        func part(_ shift: UInt64) -> Double { Double((h >> shift) & 0xFFFF) / 65535 }
        let p1 = 2.3 + 1.4 * part(0), p2 = 5.1 + 2.8 * part(16)
        let s1 = 2 * Double.pi * part(32), s2 = 2 * Double.pi * part(48)
        let t = at.timeIntervalSinceReferenceDate
        let wave = 0.6 * sin(2 * .pi * t / p1 + s1) + 0.4 * sin(2 * .pi * t / p2 + s2)
        return min(1, max(0, (wave + 1) / 2))
    }

    // MARK: The map at a time

    /// The window of this map at `now`, from its counted requests of the last five minutes.
    public func window(at now: Date) -> TimeInterval {
        var n = 0
        for p in places.values {
            for t in p.counted(blockedOnly: blockedOnly) where now.timeIntervalSince(t) < Self.rateSpan { n += 1 }
        }
        return Self.window(requestsLastFiveMinutes: n)
    }

    /// The counted requests of `place` within `window` of `now`.
    public func count(of place: NetPlace, at now: Date, window: TimeInterval) -> Int {
        place.counted(blockedOnly: blockedOnly).filter { now.timeIntervalSince($0) < window }.count
    }

    /// The counted requests of `place` within the map's window at `now`: the popover's line.
    public func count(of place: NetPlace, at now: Date) -> Int { count(of: place, at: now, window: window(at: now)) }

    /// The share of `place` in the counted requests within the window, 0 to 1.
    public func share(of place: NetPlace, at now: Date) -> Double {
        let w = window(at: now)
        let total = places.values.reduce(0) { $0 + count(of: $1, at: now, window: w) }
        guard total > 0 else { return 0 }
        return Double(count(of: place, at: now, window: w)) / Double(total)
    }

    /// The radius of `place` at `now`, from its share.
    public func radius(of place: NetPlace, at now: Date) -> Double { Self.radius(share: share(of: place, at: now)) }

    /// The radius of every place at `now`, keyed by the place's key: one pass for a whole picture.
    public func radii(at now: Date) -> [String: Double] {
        let w = window(at: now)
        let counts = places.mapValues { count(of: $0, at: now, window: w) }
        let total = counts.values.reduce(0, +)
        return counts.mapValues { Self.radius(share: total > 0 ? Double($0) / Double(total) : 0) }
    }

    /// The strength of `place` at `now`: `1 - age / W` of its newest counted request.
    public func strength(of place: NetPlace, at now: Date) -> Double {
        strength(of: place, at: now, window: window(at: now))
    }

    /// The strength of `place` at `now` in a map whose window is `window`.
    public func strength(of place: NetPlace, at now: Date, window: TimeInterval) -> Double {
        guard let newest = place.newest(blockedOnly: blockedOnly) else { return 0 }
        return Self.strength(age: now.timeIntervalSince(newest), window: window)
    }

    /// The places still drawn at `now`, in a fixed order.
    public func live(at now: Date) -> [NetPlace] {
        let w = window(at: now)
        return all.filter { strength(of: $0, at: now, window: w) > 0 }
    }

    // MARK: Taking the answers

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

    /// The same places with one point per country, at the country's own point: what the map shows below zoom 3.
    /// A place whose country is unknown or has no point stays as it is.
    public func perCountry(countries: [NetMapCountry]) -> NetworkPlaces {
        let table = Dictionary(countries.map { ($0.code.uppercased(), $0) }, uniquingKeysWith: { a, _ in a })
        var out = self
        out.places = [:]
        var moved: [String: NetPlace] = [:]
        for p in all {
            guard let code = p.country, let c = table[code] else {
                out.places[p.key] = p
                continue
            }
            let key = "country:\(code)"
            var g = out.places[key] ?? NetPlace(key: key, name: c.name, lon: c.lon, lat: c.lat, last: p.last)
            g.country = code
            g.times += p.times
            g.blocked += p.blocked
            for app in p.apps where !g.apps.contains(app) && g.apps.count < Self.named { g.apps.append(app) }
            g.blockedItems = Array((g.blockedItems + p.blockedItems).sorted { $0.at > $1.at }.prefix(Self.named))
            g.last = max(g.last, p.last)
            out.places[key] = g
            moved[p.key] = g
        }
        // Sorted once per country, after every place is in.
        for g in Set(moved.values.map(\.key)) {
            out.places[g]?.times.sort()
            out.places[g]?.blocked.sort()
        }
        out.rings = rings.map { r in
            guard let g = moved[r.place] else { return r }
            var r = r
            r.place = g.key
            r.lon = g.lon
            r.lat = g.lat
            return r
        }
        return out
    }

    /// Forgets every place and ring and starts again from 0: the history was cleared.
    public mutating func reset() {
        places = [:]
        rings = []
        epoch = nil
        after = 0
        ringAt = [:]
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
        var touched: [String] = []
        for r in requests.sorted(by: { ($0.at, $0.seq) < ($1.at, $1.seq) }) where taken.insert(r.seq).inserted {
            guard let spot = Self.locate(r, countries: table) else { continue }
            var p = places[spot.key] ?? NetPlace(key: spot.key, name: spot.name, lon: spot.lon, lat: spot.lat, last: r.at)
            if r.place?.trimmingCharacters(in: .whitespaces).isEmpty == false || p.name.isEmpty { p.name = spot.name }
            if let code = r.country?.uppercased(), !code.isEmpty { p.country = code }
            if now.timeIntervalSince(r.at) < Self.held { p.times.append(r.at) }
            if let app = appOf[r.seq] ?? r.name, !app.isEmpty {
                p.apps.removeAll { $0 == app }
                p.apps.insert(app, at: 0)
                if p.apps.count > Self.named { p.apps.removeLast(p.apps.count - Self.named) }
            }
            if r.blocked {
                if now.timeIntervalSince(r.at) < Self.held { p.blocked.append(r.at) }
                let app = appOf[r.seq] ?? r.name ?? ""
                p.blockedItems.insert(NetBlockedItem(what: Self.blockedWhat(r), app: app, at: r.at), at: 0)
                if p.blockedItems.count > Self.named { p.blockedItems.removeLast(p.blockedItems.count - Self.named) }
            }
            p.last = max(p.last, r.at)
            places[spot.key] = p
            if !touched.contains(spot.key) { touched.append(spot.key) }
        }
        if !first { ring(touched, now: now, random: random) }
        prune(now: now)
    }

    /// The rings of one tick: one for each place called in it that sent none in the last 4 seconds, in the order of
    /// the keys' stable hash, the i-th starting `i · 0.35` seconds late, at most 6.
    private mutating func ring(_ keys: [String], now: Date, random: () -> Double) {
        let due = keys.filter { k in ringAt[k].map { now.timeIntervalSince($0) >= Self.ringEvery } ?? true }
        let order = due.sorted { (Self.stableHash($0), $0) < (Self.stableHash($1), $1) }.prefix(Self.ringsPerTick)
        let radii = radii(at: now)
        for (i, k) in order.enumerated() {
            guard let p = places[k] else { continue }
            let r = radii[k] ?? Self.radius(share: 0)
            let duration = Self.durations.lowerBound
                + (Self.durations.upperBound - Self.durations.lowerBound) * Self.unit(random())
            rings.append(NetRing(id: nextRing, place: k, lon: p.lon, lat: p.lat, created: now,
                                 delay: Double(i) * Self.ringGap, duration: duration, startRadius: r, endRadius: r * 3))
            nextRing += 1
            ringAt[k] = now
        }
    }

    /// Lets go of the places at strength 0, the times older than an hour and the rings that have ended; keeps at
    /// most 60 rings, the newest. A red place is kept while it lives on the Network map or on the Firewall map,
    /// whose window counts only the blocked requests.
    public mutating func prune(now: Date) {
        var red = self
        red.blockedOnly = true
        let w = window(at: now), wRed = red.window(at: now)
        for (k, var p) in places {
            let alive = strength(of: p, at: now, window: w) > 0
                || (p.isRed && red.strength(of: p, at: now, window: wRed) > 0)
            if !alive { places[k] = nil; ringAt[k] = nil; continue }
            let kept = p.times.filter { now.timeIntervalSince($0) < Self.held }
            let held = p.blocked.filter { now.timeIntervalSince($0) < Self.held }
            let items = p.blockedItems.filter { now.timeIntervalSince($0.at) < Self.held }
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

    /// The same places with only the red ones kept, and only the rings of those: the Firewall screen's map. Its
    /// window, shares and strengths count only the blocked requests.
    public var onlyBlocked: NetworkPlaces {
        var c = self
        c.blockedOnly = true
        c.places = places.filter { $0.value.isRed }
        c.rings = rings.filter { c.places[$0.place] != nil }
        return c
    }

    /// True while a place is still drawn at `now`: the map redraws so its fade is seen.
    public func placeAlive(at now: Date) -> Bool {
        let w = window(at: now)
        return places.values.contains { strength(of: $0, at: now, window: w) > 0 }
    }

    /// True while a ring has not ended at `now`.
    public func ringAlive(at now: Date) -> Bool { rings.contains { $0.end >= now } }

    private static func unit(_ v: Double) -> Double { v.isFinite ? min(1, max(0, v)) : 0 }
}
