import Foundation
import Testing
@testable import PreenKit

@Suite struct NetworkPlacesTests {
    let t0 = Date(timeIntervalSince1970: 1_764_600_000)
    let countries = [NetMapCountry(code: "US", name: "United States", lon: -98, lat: 39),
                     NetMapCountry(code: "DE", name: "Germany", lon: 10.4, lat: 51.1)]

    func req(_ seq: Int, at: Date, country: String? = "US", place: String? = nil, lon: Double? = nil,
             lat: Double? = nil) -> NetRequest {
        NetRequest(seq: seq, at: at, host: "h\(seq).example", ip: "10.0.0.\(seq % 250)", country: country,
                   countryName: nil, place: place, lon: lon, lat: lat)
    }

    func live(_ seq: Int, epoch: String = "e1", events: [NetRequest] = [], apps: [NetLiveApp] = []) -> NetLiveEvent {
        NetLiveEvent(epoch: epoch, seq: seq, apps: apps, events: events)
    }

    /// An event names its app, so a place names it though the app's last five requests do not hold it.
    @Test func anEventNamesItsAppOnTheMap() {
        var first = req(1, at: t0, lon: -118.2, lat: 34.0)
        first.name = "Mail"
        var p = NetworkPlaces()
        p.take(live(1, events: [first]), countries: countries, now: t0, random: { 0.5 })
        #expect(p.places.values.first?.apps == ["Mail"])
    }

    @Test func placeFromCoordinates() throws {
        let table = Dictionary(uniqueKeysWithValues: countries.map { ($0.code, $0) })
        let spot = try #require(NetworkPlaces.locate(req(1, at: t0, place: "Los Angeles", lon: -118.243, lat: 34.052),
                                                     countries: table))
        #expect(spot.key == "-118.2,34.1" && spot.name == "Los Angeles")
        #expect(spot.lon == -118.2 && spot.lat == 34.1)
        // Two requests within 0.1 degree share one place.
        var p = NetworkPlaces()
        p.take(live(2, events: [req(1, at: t0, lon: -118.24, lat: 34.05), req(2, at: t0, lon: -118.21, lat: 34.08)]),
               countries: countries, now: t0, random: { 0.5 })
        #expect(p.places.count == 1 && p.places.values.first?.times.count == 2)
    }

    @Test func placeFallsBackToCountry() throws {
        let table = Dictionary(uniqueKeysWithValues: countries.map { ($0.code, $0) })
        let spot = try #require(NetworkPlaces.locate(req(1, at: t0, country: "de"), countries: table))
        #expect(spot.name == "Germany" && spot.lon == 10.4 && spot.lat == 51.1)
        #expect(spot.key == NetworkPlaces.key(lon: 10.4, lat: 51.1))
        // A point out of range is not a point: the country stands for it.
        let bad = try #require(NetworkPlaces.locate(req(2, at: t0, country: "DE", lon: 400, lat: 10), countries: table))
        #expect(bad.name == "Germany")
    }

    @Test func noPlaceWithoutEither() {
        let table = Dictionary(uniqueKeysWithValues: countries.map { ($0.code, $0) })
        #expect(NetworkPlaces.locate(req(1, at: t0, country: nil), countries: table) == nil)
        #expect(NetworkPlaces.locate(req(2, at: t0, country: "ZZ"), countries: table) == nil)
        var p = NetworkPlaces()
        p.take(live(2, events: [req(1, at: t0, country: nil), req(2, at: t0, country: "ZZ")]), countries: countries,
               now: t0, random: { 0.5 })
        #expect(p.places.isEmpty)
    }

    @Test func testWindowFromRate() throws {
        // W = 1800 / max(1, m / 4) seconds, kept between 90 and 1800; m per minute over five minutes.
        let table: [(perMinute: Int, window: TimeInterval)] = [(0, 1800), (4, 1800), (40, 180), (80, 90), (400, 90)]
        for row in table {
            #expect(NetworkPlaces.window(requestsLastFiveMinutes: row.perMinute * 5) == row.window, "\(row.perMinute)")
        }
        #expect(NetworkPlaces.window(requestsLastFiveMinutes: -3) == 1800)
        // The map counts its requests of the last five minutes.
        var p = NetworkPlaces()
        let busy = (1...200).map { req($0, at: t0.addingTimeInterval(-Double($0))) }
        let old = (201...300).map { req($0, at: t0.addingTimeInterval(-400)) }
        p.take(live(300, events: busy + old), countries: countries, now: t0, random: { 0.5 })
        #expect(p.window(at: t0) == 180, "200 in five minutes is 40 a minute")
    }

    @Test func testStrengthFallsToZeroAtWindow() throws {
        #expect(NetworkPlaces.strength(age: 0, window: 600) == 1)
        #expect(NetworkPlaces.strength(age: -5, window: 600) == 1)
        #expect(abs(NetworkPlaces.strength(age: 150, window: 600) - 0.75) < 1e-9)
        #expect(NetworkPlaces.strength(age: 600, window: 600) == 0)
        #expect(NetworkPlaces.strength(age: 9_999, window: 600) == 0)
        var last = 1.0
        for a in stride(from: 0.0, through: 2000, by: 25) {
            let v = NetworkPlaces.strength(age: a, window: 1800)
            #expect(v <= last && v >= 0)
            last = v
        }
        // A quiet map keeps a point for 30 minutes; at 0 it is pruned.
        var p = NetworkPlaces()
        p.take(live(1, events: [req(1, at: t0)]), countries: countries, now: t0, random: { 0.5 })
        let place = try #require(p.places.values.first)
        #expect(abs(p.strength(of: place, at: t0.addingTimeInterval(900)) - 0.5) < 1e-9)
        p.prune(now: t0.addingTimeInterval(1799))
        #expect(p.places.count == 1)
        p.prune(now: t0.addingTimeInterval(1800))
        #expect(p.places.isEmpty)
    }

    @Test func testRadiusFromShare() throws {
        #expect(NetworkPlaces.radius(share: 0) == 2.5)
        #expect(NetworkPlaces.radius(share: 1) == 10)
        #expect(NetworkPlaces.radius(share: 0.25) == 6.25)
        #expect(NetworkPlaces.radius(share: 4) == 10 && NetworkPlaces.radius(share: -1) == 2.5)
        #expect(NetworkPlaces.radius(share: .nan) == 2.5)
        // Shares of the requests within the window: 3 of 4 and 1 of 4.
        var p = NetworkPlaces()
        let us = (1...3).map { req($0, at: t0) }
        p.take(live(4, events: us + [req(4, at: t0, country: "DE")]), countries: countries, now: t0, random: { 0.5 })
        let usPlace = try #require(p.places[NetworkPlaces.key(lon: -98, lat: 39)])
        let dePlace = try #require(p.places[NetworkPlaces.key(lon: 10.4, lat: 51.1)])
        #expect(abs(p.share(of: usPlace, at: t0) - 0.75) < 1e-9)
        #expect(abs(p.radius(of: dePlace, at: t0) - 6.25) < 1e-9)
        #expect(p.radii(at: t0)[dePlace.key] == p.radius(of: dePlace, at: t0))
        #expect(p.count(of: usPlace, at: t0) == 3)
    }

    @Test func testFirewallMapCountsOnlyBlocked() throws {
        var p = NetworkPlaces()
        // 400 requests that went through to the US in the last minute, and two blocked to Germany.
        var events = (1...400).map { req($0, at: t0.addingTimeInterval(-10)) }
        events.append(NetRequest(seq: 401, at: t0.addingTimeInterval(-100), host: "a.example", ip: "203.0.113.1",
                                 country: "DE", blocked: true))
        events.append(NetRequest(seq: 402, at: t0.addingTimeInterval(-100), host: "b.example", ip: "203.0.113.2",
                                 country: "US", blocked: true))
        p.take(live(402, events: events), countries: countries, now: t0, random: { 0.5 })
        #expect(p.window(at: t0) == 90, "the Network map is busy")
        let red = p.onlyBlocked
        #expect(red.blockedOnly && red.window(at: t0) == 1800, "the Firewall map counts two")
        let de = try #require(red.places[NetworkPlaces.key(lon: 10.4, lat: 51.1)])
        let us = try #require(red.places[NetworkPlaces.key(lon: -98, lat: 39)])
        #expect(abs(red.share(of: de, at: t0) - 0.5) < 1e-9 && abs(red.share(of: us, at: t0) - 0.5) < 1e-9)
        #expect(abs(red.strength(of: de, at: t0) - (1 - 100.0 / 1800)) < 1e-9, "from its newest blocked request")
        #expect(red.count(of: us, at: t0) == 1)
        // On the Network map Germany's only request is older than W: it is not drawn there, but the Firewall map
        // keeps it.
        #expect(p.strength(of: de, at: t0) == 0)
        #expect(!p.live(at: t0).contains { $0.key == de.key })
        #expect(p.places[de.key] != nil && red.live(at: t0).contains { $0.key == de.key })
    }

    @Test func testBreathStaysInRangeAndDiffersByKey() {
        let keys = (0..<40).map { NetworkPlaces.key(lon: Double($0) * 7.3 - 140, lat: Double($0 % 9) * 6) }
        for k in keys {
            for i in 0..<120 {
                let b = NetworkPlaces.breath(key: k, at: t0.addingTimeInterval(Double(i) * 0.25))
                #expect(b >= 0 && b <= 1)
            }
        }
        // At one moment the points are not in step.
        let now = keys.map { NetworkPlaces.breath(key: $0, at: t0) }
        #expect(Set(now.map { ($0 * 1000).rounded() }).count > 30)
        // Over time one point moves.
        let one = (0..<40).map { NetworkPlaces.breath(key: keys[0], at: t0.addingTimeInterval(Double($0) * 0.2)) }
        #expect((one.max() ?? 0) - (one.min() ?? 0) > 0.3)
    }

    @Test func testBreathIsStableForAKey() {
        // FNV-1a over UTF-8, not `hashValue`: the same from run to run.
        #expect(NetworkPlaces.stableHash("") == 0xcbf2_9ce4_8422_2325)
        #expect(NetworkPlaces.stableHash("a") == 0xaf63_dc4c_8601_ec8c)
        let k = "13.4,52.5"
        let at = t0.addingTimeInterval(12.345)
        #expect(abs(NetworkPlaces.breath(key: k, at: at) - 0.6959969718251635) < 1e-9)
    }

    @Test func testOneRingPerPlacePerFourSeconds() {
        var p = NetworkPlaces()
        p.take(live(1), countries: countries, now: t0, random: { 0.5 })
        p.take(live(3, events: [req(2, at: t0), req(3, at: t0)]), countries: countries, now: t0, random: { 0.5 })
        #expect(p.rings.count == 1, "two requests to one place in one tick: one ring")
        p.take(live(4, events: [req(4, at: t0.addingTimeInterval(2))]), countries: countries,
               now: t0.addingTimeInterval(2), random: { 0.5 })
        #expect(p.rings.filter { $0.created == t0.addingTimeInterval(2) }.isEmpty, "2 seconds later: none")
        p.take(live(5, events: [req(5, at: t0.addingTimeInterval(4))]), countries: countries,
               now: t0.addingTimeInterval(4), random: { 0.5 })
        #expect(p.rings.filter { $0.created == t0.addingTimeInterval(4) }.count == 1, "4 seconds later: one")
        // Another place is not held back by the first.
        p.take(live(6, events: [req(6, at: t0.addingTimeInterval(5), country: "DE"), req(7, at: t0.addingTimeInterval(5))]),
               countries: countries, now: t0.addingTimeInterval(5), random: { 0.5 })
        #expect(p.rings.filter { $0.created == t0.addingTimeInterval(5) }.map(\.place)
                == [NetworkPlaces.key(lon: 10.4, lat: 51.1)])
    }

    @Test func testRingsOfATickAreStaggered() {
        var p = NetworkPlaces()
        p.take(live(1), countries: countries, now: t0, random: { 0.5 })
        let events = (1...4).map { req($0, at: t0, lon: Double($0 * 10), lat: 10) }
        p.take(live(4, events: events), countries: countries, now: t0, random: { 0.5 })
        #expect(p.rings.count == 4)
        #expect(p.rings.map(\.delay) == [0, 0.35, 0.7, 0.35 * 3])
        let order = p.rings.map(\.place)
        #expect(order == order.sorted { NetworkPlaces.stableHash($0) < NetworkPlaces.stableHash($1) },
                "in the order of the keys' hash, not of the requests")
        // The same places in another order give the same order.
        var q = NetworkPlaces()
        q.take(live(1), countries: countries, now: t0, random: { 0.5 })
        q.take(live(4, events: events.reversed()), countries: countries, now: t0, random: { 0.5 })
        #expect(q.rings.map(\.place) == order)
        for r in p.rings {
            #expect(NetworkPlaces.durations.contains(r.duration) && r.endRadius == r.startRadius * 3)
            #expect(r.startRadius == p.radius(of: p.places[r.place]!, at: t0))
        }
    }

    @Test func testAtMostSixRingsPerTick() {
        var p = NetworkPlaces()
        p.take(live(1), countries: countries, now: t0, random: { 0.5 })
        let events = (1...10).map { req($0, at: t0, lon: Double($0 * 10), lat: 10) }
        p.take(live(10, events: events), countries: countries, now: t0, random: { 0.5 })
        #expect(p.rings.count == 6)
        #expect(p.rings.last?.delay == 0.35 * 5)
        // The four left out may send theirs in the next tick.
        let later = t0.addingTimeInterval(1)
        p.take(live(20, events: (11...20).map { req($0, at: later, lon: Double(($0 - 10) * 10), lat: 10) }),
               countries: countries, now: later, random: { 0.5 })
        #expect(p.rings.filter { $0.created == later }.count == 4)
    }

    @Test func fiveNewestAreNamed() {
        var p = NetworkPlaces()
        let events = (0..<8).map { i in
            req(i + 1, at: t0.addingTimeInterval(Double(i)), place: "City \(i)", lon: Double(i * 10), lat: 0)
        }
        p.take(live(8, events: events), countries: countries, now: t0.addingTimeInterval(10), random: { 0.5 })
        #expect(p.places.count == 8)
        #expect(p.named.map(\.name) == ["City 7", "City 6", "City 5", "City 4", "City 3"])
    }

    @Test func ringTimesWithinRanges() {
        var p = NetworkPlaces()
        p.take(live(1), countries: countries, now: t0, random: { 0.5 })
        let values: [Double] = [0, 1, 0.25, 0.75, 1.7, -3, .nan, 0.5]
        var i = 0
        let source: () -> Double = { defer { i += 1 }; return values[i % values.count] }
        let events = (1...6).map { req($0, at: t0, lon: Double($0), lat: 10) }
        p.take(live(6, events: events), countries: countries, now: t0, random: source)
        #expect(p.rings.count == 6)
        for r in p.rings {
            #expect(NetworkPlaces.durations.contains(r.duration), "duration \(r.duration)")
            #expect(r.endRadius == r.startRadius * 3)
            #expect(r.opacity(at: r.start) == 0.5)
            #expect(r.opacity(at: r.start.addingTimeInterval(r.duration * 0.99)).map { $0 < 0.01 } == true)
            #expect(r.opacity(at: r.end.addingTimeInterval(0.01)) == nil)
            #expect(r.progress(at: r.start.addingTimeInterval(-0.01)) == nil)
        }
        #expect(p.rings[0].delay == 0 && p.rings[0].duration == 1.4)
    }

    @Test func atMostSixtyRings() {
        var p = NetworkPlaces()
        p.take(live(1), countries: countries, now: t0, random: { 0.5 })
        // Fifteen ticks a tenth of a second apart, six new places each: 90 rings born, none ended yet.
        for tick in 0..<15 {
            let at = t0.addingTimeInterval(Double(tick) / 10)
            let events = (0..<6).map { j in req(tick * 6 + j + 1, at: at, lon: Double(tick * 6 + j) - 60, lat: 5) }
            p.take(live(tick * 6 + 6, events: events), countries: countries, now: at, random: { 0.5 })
        }
        #expect(p.rings.count == 60)
        #expect(p.rings.first?.id == 30, "the oldest go first")
        // Ended rings are let go.
        p.prune(now: t0.addingTimeInterval(10))
        #expect(p.rings.isEmpty)
    }

    @Test func firstAnswerFillsWithoutRings() {
        var p = NetworkPlaces()
        let app = NetLiveApp(key: "com.apple.Safari", name: "Safari", bundleID: "com.apple.Safari", lastAt: t0,
                             requests: 2, recent: [req(5, at: t0, place: "Berlin", lon: 13.4, lat: 52.5),
                                                   req(4, at: t0.addingTimeInterval(-60), country: "US")])
        p.take(live(5, apps: [app]), countries: countries, now: t0, random: { 0.5 })
        #expect(p.rings.isEmpty)
        #expect(p.after == 5 && p.epoch == "e1")
        #expect(Set(p.places.values.map(\.name)) == ["Berlin", "United States"])
        #expect(p.places.values.allSatisfy { $0.apps == ["Safari"] })
        // The next answer brings rings.
        p.take(live(6, events: [req(6, at: t0, place: "Berlin", lon: 13.4, lat: 52.5)]), countries: countries,
               now: t0, random: { 0.5 })
        #expect(p.rings.count == 1 && p.after == 6)
        #expect(p.places[NetworkPlaces.key(lon: 13.4, lat: 52.5)]?.times.count == 2)
    }

    @Test func newEpochStartsAgain() {
        var p = NetworkPlaces()
        p.take(live(3, events: [req(3, at: t0, lon: 1, lat: 1)]), countries: countries, now: t0, random: { 0.5 })
        #expect(p.after == 3 && !p.places.isEmpty)
        p.take(live(1, epoch: "e2", events: [req(1, at: t0, lon: 2, lat: 2)]), countries: countries, now: t0,
               random: { 0.5 })
        #expect(p.places.isEmpty && p.rings.isEmpty)
        #expect(p.after == 0 && p.epoch == "e2")
        // The next answer, after 0, fills without rings.
        p.take(live(2, epoch: "e2", events: [req(1, at: t0, lon: 2, lat: 2), req(2, at: t0, lon: 2, lat: 2)]),
               countries: countries, now: t0, random: { 0.5 })
        #expect(p.places.count == 1 && p.rings.isEmpty && p.after == 2)
    }
}
