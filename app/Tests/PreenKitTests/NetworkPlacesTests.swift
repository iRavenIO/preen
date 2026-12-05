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

    @Test func radiusGrowsWithRequests() {
        #expect(NetworkPlaces.radius(requests: 0) == 3)
        #expect(NetworkPlaces.radius(requests: 1) == 3)
        #expect(NetworkPlaces.radius(requests: 2) == 5)
        #expect(NetworkPlaces.radius(requests: 4) == 7)
        #expect(NetworkPlaces.radius(requests: 16) == 11)
        var last = 0.0
        for n in 1...40 { let r = NetworkPlaces.radius(requests: n); #expect(r >= last); last = r }
    }

    @Test func radiusNeverPastFourteen() {
        #expect(NetworkPlaces.radius(requests: 64) == 14)
        #expect(NetworkPlaces.radius(requests: 1_000_000) == 14)
        // Only the last hour counts.
        var p = NetworkPlaces()
        let old = (0..<100).map { req($0 + 1, at: t0.addingTimeInterval(-4000)) }
        p.take(live(101, events: old + [req(101, at: t0)]), countries: countries, now: t0, random: { 0.5 })
        #expect(p.places.count == 1 && p.places.values.first?.radius == 3)
    }

    @Test func strengthFallsToFloor() {
        // Design section 16: to 0.15 at 10 minutes, then to 0 at an hour.
        #expect(NetworkPlaces.strength(since: 0) == 1)
        #expect(abs(NetworkPlaces.strength(since: 300) - 0.575) < 1e-9)
        #expect(abs(NetworkPlaces.strength(since: 600) - 0.15) < 1e-9)
        #expect(NetworkPlaces.strength(since: 7200) == 0)
        let place = NetPlace(key: "k", name: "n", lon: 0, lat: 0, last: t0)
        #expect(place.strength(at: t0) == 1 && abs(place.strength(at: t0.addingTimeInterval(600)) - 0.15) < 1e-9)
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
        let events = (1...20).map { req($0, at: t0, lon: Double($0), lat: 10) }
        p.take(live(20, events: events), countries: countries, now: t0, random: source)
        #expect(p.rings.count == 20)
        for r in p.rings {
            #expect(NetworkPlaces.delays.contains(r.delay), "delay \(r.delay)")
            #expect(NetworkPlaces.durations.contains(r.duration), "duration \(r.duration)")
            #expect(r.endRadius == r.startRadius * 3)
            #expect(r.opacity(at: r.start) == 0.5)
            #expect(r.opacity(at: r.start.addingTimeInterval(r.duration * 0.99)).map { $0 < 0.01 } == true)
            #expect(r.opacity(at: r.end.addingTimeInterval(0.01)) == nil)
            #expect(r.progress(at: r.start.addingTimeInterval(-0.01)) == nil)
        }
        #expect(p.rings[0].delay == 0 && p.rings[0].duration == 2.2)
    }

    @Test func atMostSixtyRings() {
        var p = NetworkPlaces()
        p.take(live(1), countries: countries, now: t0, random: { 0.5 })
        let events = (1...90).map { req($0, at: t0, lon: Double($0 % 30), lat: 5) }
        p.take(live(90, events: events), countries: countries, now: t0, random: { 0.5 })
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
